package client

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"time"

	"blitz/internal/proto"
	"blitz/internal/version"
)

type ServerInfo struct {
	Version string
	System  string
	Upgrade string
}

func (s *Session) Info() (ServerInfo, error) {
	var i ServerInfo
	f, err := s.features()
	if err != nil {
		return i, err
	}
	if f&proto.FeatInfo == 0 {
		return i, nil
	}
	s.limit(answerTimeout)
	defer s.unlimited()
	if err := s.simple(func() { s.out.U8(proto.OpInfo) }); err != nil {
		return i, err
	}
	for _, p := range []*string{&i.Version, &i.System, &i.Upgrade} {
		if *p, err = s.in.Str(); err != nil {
			return i, err
		}
	}
	if !version.Valid(i.Version) {
		i.Version = ""
	}
	return i, nil
}

func (c *Config) Info(ctx context.Context) (ServerInfo, error) {
	s, err := c.DialContext(ctx)
	if err != nil {
		return ServerInfo{}, err
	}
	defer s.Close()
	defer context.AfterFunc(ctx, s.Close)()
	i, err := s.Info()
	if err != nil && ctx.Err() == nil && !proto.IsRemote(err) && !errors.Is(err, os.ErrDeadlineExceeded) {
		return ServerInfo{}, nil
	}
	return i, err
}

func (c *Config) Upgrade(ctx context.Context, program string, p *Progress) (string, error) {
	i, err := c.Info(ctx)
	if err != nil {
		return "", err
	}
	if i.Upgrade == "" {
		return "", errors.New("this server cannot update itself: run install.sh again")
	}
	f, err := os.Open(program)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	if err := c.Upload(ctx, []Item{{Local: program, Remote: i.Upgrade}}, Options{Force: true, Whole: true, Progress: p}); err != nil {
		return "", err
	}
	s, err := c.DialContext(ctx)
	if err != nil {
		return "", err
	}
	defer s.Close()
	defer context.AfterFunc(ctx, s.Close)()
	if err := s.simple(func() { s.out.U8(proto.OpUpgrade); s.out.W.Write(h.Sum(nil)) }); err != nil {
		return "", err
	}
	want, err := s.in.Str()
	if err != nil {
		return "", err
	}
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end) && ctx.Err() == nil; {
		time.Sleep(500 * time.Millisecond)
		if i, err := c.Info(ctx); err == nil && i.Version == want {
			return want, nil
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return "", errors.New("the server was updated but does not answer yet")
}
