package client

import (
	"fmt"
	"io"
	"time"

	"blitz/internal/proto"
)

const (
	answerTimeout = 30 * time.Second
	listTimeout   = 5 * time.Minute
)

func (s *Session) limit(d time.Duration) { s.conn.SetDeadline(time.Now().Add(d)) }

func (s *Session) unlimited() { s.conn.SetDeadline(time.Time{}) }

func (s *Session) features() (uint32, error) {
	s.limit(answerTimeout)
	defer s.unlimited()
	if err := s.simple(func() { s.out.U8(proto.OpFeatures) }); err != nil {
		return 0, err
	}
	return s.in.U32()
}

func (s *Session) askStat(p string) { s.out.U8(proto.OpStat); s.out.Str(p) }

func (s *Session) readStat() (proto.Entry, error) {
	if err := s.in.Status(); err != nil {
		return proto.Entry{}, err
	}
	l, err := s.in.Entries()
	if err != nil {
		return proto.Entry{}, err
	}
	if len(l) != 1 {
		return proto.Entry{}, fmt.Errorf("bad stat reply")
	}
	return l[0], nil
}

func (s *Session) askTree(p string) { s.out.U8(proto.OpTree); s.out.Str(p) }

func (s *Session) readTree() ([]proto.Entry, error) {
	if err := s.in.Status(); err != nil {
		return nil, err
	}
	return s.in.Entries()
}

func (s *Session) Tree(p string) ([]proto.Entry, error) {
	if err := s.simple(func() { s.out.U8(proto.OpTree); s.out.Str(p) }); err != nil {
		return nil, err
	}
	return s.in.Entries()
}

func (s *Session) Home() (string, error) {
	s.limit(answerTimeout)
	defer s.unlimited()
	if err := s.simple(func() { s.out.U8(proto.OpHome) }); err != nil {
		return "", err
	}
	return s.in.Str()
}

func (s *Session) List(p string) ([]proto.Entry, error) {
	s.limit(answerTimeout)
	defer s.unlimited()
	if err := s.simple(func() { s.out.U8(proto.OpList); s.out.Str(p) }); err != nil {
		return nil, err
	}
	s.limit(listTimeout)
	return s.in.Entries()
}

func (s *Session) Stat(p string) (proto.Entry, error) {
	s.limit(answerTimeout)
	defer s.unlimited()
	s.askStat(p)
	if err := s.out.W.Flush(); err != nil {
		return proto.Entry{}, err
	}
	return s.readStat()
}

func (s *Session) simple(send func()) error {
	send()
	if err := s.out.W.Flush(); err != nil {
		return err
	}
	return s.in.Status()
}

func (s *Session) askRemove(p string, rec bool) {
	s.out.U8(proto.OpRm)
	s.out.Str(p)
	if rec {
		s.out.U8(1)
	} else {
		s.out.U8(0)
	}
}

func (s *Session) Remove(p string, rec bool) error {
	return s.simple(func() { s.askRemove(p, rec) })
}

func (s *Session) Rename(a, b string) error {
	return s.simple(func() { s.out.U8(proto.OpMv); s.out.Str(a); s.out.Str(b) })
}

func (s *Session) askMkdir(p string) { s.out.U8(proto.OpMkdir); s.out.Str(p); s.out.U32(0o755) }

func (s *Session) Mkdir(p string) error { return s.simple(func() { s.askMkdir(p) }) }

func (s *Session) askMeta(p string, mode uint32, mtime int64) {
	s.out.U8(proto.OpMeta)
	s.out.Str(p)
	s.out.U32(mode)
	s.out.U64(uint64(mtime))
}

func (s *Session) SetMeta(p string, mode uint32, mtime int64) error {
	return s.simple(func() { s.askMeta(p, mode, mtime) })
}

func (s *Session) WriteAt(p string, off, total uint64, mode uint32, data []byte) error {
	return s.simple(func() {
		s.out.U8(proto.OpWrite)
		s.out.Str(p)
		s.out.U64(off)
		s.out.U64(total)
		s.out.U32(mode)
		s.out.Blob(data)
	})
}

func (s *Session) ReadAt(p string, off uint64, buf []byte) (int, error) {
	s.out.U8(proto.OpRead)
	s.out.Str(p)
	s.out.U64(off)
	s.out.U32(uint32(len(buf)))
	if err := s.out.W.Flush(); err != nil {
		return 0, err
	}
	if err := s.in.Status(); err != nil {
		return 0, err
	}
	n, err := s.in.U32()
	if err != nil {
		return 0, err
	}
	if int(n) > len(buf) {
		return 0, fmt.Errorf("server sent too much data")
	}
	_, err = io.ReadFull(s.in.R, buf[:n])
	return int(n), err
}
