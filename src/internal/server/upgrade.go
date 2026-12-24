package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"blitz/internal/proto"
	"blitz/internal/version"
)

var (
	errNoUpgrade = errors.New("this server cannot update itself: run install.sh again")
	errRestart   = errors.New("restarting with the new version")
)

const maxProgram = 200 << 20

func (s *Server) upgradable() bool {
	if !canRestart || s.exe == "" {
		return false
	}
	rel, err := filepath.Rel(s.root, s.exe)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	real, err := filepath.EvalSymlinks(s.exe)
	return err == nil && real == s.exe && writable(s.exe) && writable(filepath.Dir(s.exe))
}

func (s *Server) info(out *proto.Writer) error {
	out.U8(proto.StatusOK)
	out.Str(version.Number)
	out.Str(runtime.GOOS + "-" + runtime.GOARCH)
	if s.upgradable() {
		rel, _ := filepath.Rel(s.root, s.exe)
		out.Str("/" + filepath.ToSlash(rel) + ".new")
	} else {
		out.Str("")
	}
	return nil
}

func (s *Server) upgrade(in *proto.Reader, out *proto.Writer) error {
	want := make([]byte, sha256.Size)
	if _, err := io.ReadFull(in.R, want); err != nil {
		return err
	}
	if !s.upgradable() {
		return fail(out, errNoUpgrade)
	}
	s.upgrading.Lock()
	defer s.upgrading.Unlock()
	fresh := s.exe + ".new"
	defer os.Remove(fresh)
	v, err := tryProgram(fresh, want)
	if err != nil {
		return fail(out, err)
	}
	if err := os.Rename(fresh, s.exe); err != nil {
		return fail(out, err)
	}
	out.U8(proto.StatusOK)
	out.Str(v)
	out.W.Flush()
	return errRestart
}

func tryProgram(p string, want []byte) (string, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() || !mine(fi) || hardLinks(fi) != 1 || fi.Size() > maxProgram {
		return "", errNotRegular
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	if got := sha256.Sum256(data); subtle.ConstantTimeCompare(got[:], want) != 1 {
		return "", errors.New("the new version arrived damaged: nothing was changed")
	}
	if err := os.Chmod(p, 0o755); err != nil {
		return "", err
	}
	b, err := runVersion(p)
	for range 5 {
		if err == nil || !strings.Contains(err.Error(), "text file busy") {
			break
		}
		time.Sleep(100 * time.Millisecond)
		b, err = runVersion(p)
	}
	v, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "blitz ")
	if err != nil || !ok || !version.Valid(v) {
		return "", errors.New("the new version does not start on this server: nothing was changed")
	}
	return v, nil
}

func runVersion(p string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, p, "version")
	c.Env = []string{}
	c.WaitDelay = time.Second
	return c.Output()
}
