package client

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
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
	trip time.Duration
}

func (c *Config) Dial() (*Session, error) { return c.DialContext(context.Background()) }

type greeter struct {
	net.Conn
	met bool
}

func (g *greeter) meet() error {
	if g.met {
		return nil
	}
	var b [1]byte
	if _, err := io.ReadFull(g.Conn, b[:]); err != nil {
		return err
	}
	if b[0] != proto.StatusOK {
		return ErrAuth
	}
	g.met = true
	return nil
}

func (g *greeter) Read(p []byte) (int, error) {
	if err := g.meet(); err != nil {
		return 0, err
	}
	return g.Conn.Read(p)
}

func (c *Config) DialContext(ctx context.Context) (*Session, error) {
	s, err := c.dial(ctx, false)
	return s, err
}

func (c *Config) dial(ctx context.Context, eager bool) (*Session, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	raw, err := (&net.Dialer{}).DialContext(ctx, "tcp", c.Addr)
	if err != nil {
		return nil, err
	}
	conn := tls.Client(raw, tlsutil.ClientTLS(c.Addr, c.Pin))
	start := time.Now()
	if err := conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, err
	}
	g := &greeter{Conn: conn}
	s := &Session{conn: conn, trip: time.Since(start),
		in:  &proto.Reader{R: bufio.NewReaderSize(g, 256<<10)},
		out: &proto.Writer{W: bufio.NewWriterSize(conn, 256<<10)}}
	s.out.W.WriteString(proto.Magic)
	s.out.Str(c.Token)
	if eager {
		return s, nil
	}
	conn.SetDeadline(time.Now().Add(dialTimeout))
	if err = s.out.W.Flush(); err == nil {
		err = g.meet()
	}
	if err != nil {
		conn.Close()
		return nil, err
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
