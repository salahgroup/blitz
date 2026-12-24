package client

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"blitz/internal/proto"
	"blitz/internal/tlsutil"
)

var ErrAuth = errors.New("authentication refused (wrong token?)")

const dialTimeout = 12 * time.Second

type Config struct {
	Addr  string
	Token string
	Pin   string
	Conns int
	Chunk int
}

type Session struct {
	conn net.Conn
	in   *proto.Reader
	out  *proto.Writer
	idle time.Time
}

func (c *Config) Dial() (*Session, error) { return c.DialContext(context.Background()) }

func (c *Config) DialContext(ctx context.Context) (*Session, error) {
	d := &tls.Dialer{NetDialer: &net.Dialer{Timeout: dialTimeout}, Config: tlsutil.ClientTLS(c.Addr, c.Pin)}
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	conn, err := d.DialContext(ctx, "tcp", c.Addr)
	if err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Now().Add(dialTimeout))
	s := &Session{conn: conn,
		in:  &proto.Reader{R: bufio.NewReaderSize(conn, 256<<10)},
		out: &proto.Writer{W: bufio.NewWriterSize(conn, 256<<10)}}
	s.out.W.WriteString(proto.Magic)
	s.out.Str(c.Token)
	if err := s.out.W.Flush(); err != nil {
		conn.Close()
		return nil, err
	}
	st, err := s.in.U8()
	if err != nil {
		conn.Close()
		return nil, err
	}
	if st != proto.StatusOK {
		conn.Close()
		return nil, ErrAuth
	}
	conn.SetDeadline(time.Time{})
	return s, nil
}

func (s *Session) Close() { s.conn.Close() }

func (c *Config) Normalize(chunkMiB int) error {
	addr, err := NormalizeAddr(c.Addr)
	if err != nil {
		return err
	}
	c.Addr = addr
	if c.Conns < 1 || c.Conns > 64 {
		return fmt.Errorf("the number of connections must be between 1 and 64")
	}
	if chunkMiB < 1 || chunkMiB > 32 {
		return fmt.Errorf("the chunk size must be between 1 and 32 MiB")
	}
	c.Chunk = chunkMiB << 20
	return nil
}

func NormalizeAddr(addr string) (string, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "", fmt.Errorf("the server address is missing")
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(strings.Trim(addr, "[]"), fmt.Sprint(proto.DefaultPort))
	}
	return addr, nil
}
