package client

import (
	"context"
	"io"

	"blitz/internal/proto"
)

func (c *Config) Run(ctx context.Context, dir, cmd string, w io.Writer) (int, error) {
	s, err := c.DialContext(ctx)
	if err != nil {
		return 1, err
	}
	defer s.Close()
	defer context.AfterFunc(ctx, s.Close)()
	if err := s.simple(func() {
		s.out.U8(proto.OpExec)
		s.out.Str(dir)
		s.out.Blob([]byte(cmd))
	}); err != nil {
		return 1, err
	}
	for {
		kind, err := s.in.U8()
		if err != nil {
			if ctx.Err() != nil {
				err = ctx.Err()
			}
			return 1, err
		}
		n, err := s.in.U32()
		if err != nil {
			return 1, err
		}
		if kind == proto.ExecEnd {
			return int(int32(n)), nil
		}
		if _, err := io.CopyN(w, s.in.R, int64(n)); err != nil {
			return 1, err
		}
	}
}
