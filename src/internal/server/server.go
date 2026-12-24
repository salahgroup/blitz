package server

import (
	"bufio"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"blitz/internal/proto"
	"blitz/internal/tlsutil"
)

type Server struct {
	root      string
	token     string
	allowExec bool
	pool      sync.Pool
	parts     parts
	gate      gate
	exe       string
	upgrading sync.Mutex
}

func New(root, token string, allowExec bool) *Server {
	abs, _ := filepath.Abs(root)
	exe, _ := os.Executable()
	return &Server{
		root: abs, token: token, allowExec: allowExec, exe: exe,
		pool: sync.Pool{New: func() any { b := make([]byte, 0, 1<<20); return &b }},
	}
}

func (s *Server) Root() string { return s.root }

func (s *Server) resolve(p string) string {
	if runtime.GOOS == "windows" {
		p = strings.ReplaceAll(p, "\\", "/")
	}
	clean := path.Clean("/" + p)
	if rel := clean[1:]; runtime.GOOS == "windows" && rel != "" && (!filepath.IsLocal(rel) || proto.BadWindowsName(rel)) {
		return filepath.Join(s.root, "\x00")
	}
	return filepath.Join(s.root, filepath.FromSlash(clean))
}

func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	go func() { <-ctx.Done(); ln.Close() }()
	wait := time.Duration(0)
	for {
		c, err := ln.Accept()
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, net.ErrClosed) {
			return err
		}
		if err != nil {
			wait = min(max(2*wait, 5*time.Millisecond), time.Second)
			log.Printf("accept: %v", err)
			time.Sleep(wait)
			continue
		}
		wait = 0
		go s.handle(c, s.gate.enter(clientKey(c.RemoteAddr()), c))
	}
}

func (s *Server) handle(raw net.Conn, leave func()) {
	defer raw.Close()
	defer leave()
	defer func() {
		if r := recover(); r != nil {
			log.Printf("%s: panic: %v\n%s", raw.RemoteAddr(), r, debug.Stack())
		}
	}()
	tlsutil.Tune(raw)
	raw.SetDeadline(time.Now().Add(15 * time.Second))
	conn := raw.(*tls.Conn)
	if err := conn.Handshake(); err != nil {
		return
	}
	first := bufio.NewReaderSize(conn, 4096)
	hdr := make([]byte, len(proto.Magic)+2)
	if _, err := io.ReadFull(first, hdr); err != nil || string(hdr[:len(proto.Magic)]) != proto.Magic {
		return
	}
	n := int(binary.BigEndian.Uint16(hdr[len(proto.Magic):]))
	if n > maxToken {
		return
	}
	tok := make([]byte, n)
	if _, err := io.ReadFull(first, tok); err != nil {
		return
	}
	if s.token == "" || subtle.ConstantTimeCompare(tok, []byte(s.token)) != 1 {
		time.Sleep(refusalDelay)
		log.Printf("refused %s: wrong token", raw.RemoteAddr())
		conn.Write([]byte{proto.StatusErr})
		return
	}
	if _, err := conn.Write([]byte{proto.StatusOK}); err != nil {
		return
	}
	leave()
	raw.SetDeadline(time.Time{})
	in := &proto.Reader{R: bufio.NewReaderSize(first, 1<<20)}
	out := &proto.Writer{W: bufio.NewWriterSize(conn, 1<<20)}

	for {
		op, err := in.U8()
		if err != nil {
			return
		}
		if err := s.dispatch(op, in, out); err != nil {
			if err == errHangUp {
				return
			}
			if err == errRestart {
				conn.CloseWrite()
				time.Sleep(200 * time.Millisecond)
				s.restart()
			}
			if err != errReplied {
				log.Printf("%s: %v", raw.RemoteAddr(), err)
				return
			}
		}
		if in.R.Buffered() == 0 {
			if out.W.Flush() != nil {
				return
			}
		}
	}
}

const (
	maxToken     = 4096
	refusalDelay = 500 * time.Millisecond
)

var errVital = errors.New("this system folder is protected")

var errReplied = fmt.Errorf("replied with error")

func fail(out *proto.Writer, err error) error {
	out.U8(proto.StatusErr)
	out.Str(err.Error())
	return errReplied
}

func (s *Server) dispatch(op byte, in *proto.Reader, out *proto.Writer) error {
	switch op {
	case proto.OpTree:
		p, err := in.Str()
		if err != nil {
			return err
		}
		return s.tree(p, out)
	case proto.OpRead, proto.OpReadZ:
		p, err := in.Str()
		if err != nil {
			return err
		}
		off, err := in.U64()
		if err != nil {
			return err
		}
		n, err := in.U32()
		if err != nil {
			return err
		}
		return s.read(p, off, n, op == proto.OpReadZ, out)
	case proto.OpWrite, proto.OpWriteZ:
		p, err := in.Str()
		if err != nil {
			return err
		}
		off, err := in.U64()
		if err != nil {
			return err
		}
		total, err := in.U64()
		if err != nil {
			return err
		}
		mode, err := in.U32()
		if err != nil {
			return err
		}
		flags := byte(0)
		if op == proto.OpWriteZ {
			if flags, err = in.U8(); err != nil {
				return err
			}
		}
		n, err := in.U32()
		if err != nil {
			return err
		}
		if n > proto.MaxChunk {
			return fmt.Errorf("chunk too large")
		}
		bp := s.pool.Get().(*[]byte)
		defer s.pool.Put(bp)
		if cap(*bp) < int(n) {
			*bp = make([]byte, n)
		}
		buf := (*bp)[:n]
		if op == proto.OpWriteZ {
			if err := in.Unpack(buf); err != nil {
				return err
			}
		} else if _, err := io.ReadFull(in.R, buf); err != nil {
			return err
		}
		if err := s.write(p, off, total, mode, flags, buf); err != nil {
			return fail(out, err)
		}
		out.U8(proto.StatusOK)
		return nil
	case proto.OpMkdir:
		p, err := in.Str()
		if err != nil {
			return err
		}
		mode, err := in.U32()
		if err != nil {
			return err
		}
		if err := makeDir(s.resolve(p), fs.FileMode(mode).Perm()|0o700); err != nil {
			return fail(out, err)
		}
		out.U8(proto.StatusOK)
		return nil
	case proto.OpMeta:
		p, err := in.Str()
		if err != nil {
			return err
		}
		mode, err := in.U32()
		if err != nil {
			return err
		}
		mt, err := in.U64()
		if err != nil {
			return err
		}
		if err := s.meta(s.resolve(p), mode, time.Unix(int64(mt), 0)); err != nil {
			return fail(out, err)
		}
		out.U8(proto.StatusOK)
		return nil
	case proto.OpList:
		p, err := in.Str()
		if err != nil {
			return err
		}
		return s.list(p, out)
	case proto.OpStat:
		p, err := in.Str()
		if err != nil {
			return err
		}
		fi, err := os.Stat(s.resolve(p))
		if err != nil {
			return fail(out, err)
		}
		out.U8(proto.StatusOK)
		out.U32(1)
		writeEntry(out, infoEntry(fi.Name(), fi))
		return nil
	case proto.OpRm:
		p, err := in.Str()
		if err != nil {
			return err
		}
		rec, err := in.U8()
		if err != nil {
			return err
		}
		if err := s.remove(s.resolve(p), rec == 1); err != nil {
			return fail(out, err)
		}
		out.U8(proto.StatusOK)
		return nil
	case proto.OpMv:
		a, err := in.Str()
		if err != nil {
			return err
		}
		b, err := in.Str()
		if err != nil {
			return err
		}
		if err := s.move(s.resolve(a), s.resolve(b)); err != nil {
			return fail(out, err)
		}
		out.U8(proto.StatusOK)
		return nil
	case proto.OpFeatures:
		out.U8(proto.StatusOK)
		out.U32(proto.FeatResume | proto.FeatInfo)
		return nil
	case proto.OpInfo:
		return s.info(out)
	case proto.OpUpgrade:
		return s.upgrade(in, out)
	case proto.OpSum:
		return s.sum(in, out)
	case proto.OpCut:
		return s.cut(in, out)
	case proto.OpCopy:
		return s.copy(in, out)
	case proto.OpBase:
		return s.base(in, out)
	case proto.OpKeep:
		p, err := in.Str()
		if err != nil {
			return err
		}
		if err := s.keep(s.resolve(p)); err != nil {
			return fail(out, err)
		}
		out.U8(proto.StatusOK)
		return nil
	case proto.OpHome:
		out.U8(proto.StatusOK)
		out.Str(s.home())
		return nil
	case proto.OpExec:
		dir, err := in.Str()
		if err != nil {
			return err
		}
		n, err := in.U32()
		if err != nil {
			return err
		}
		if n > 1<<20 {
			return fmt.Errorf("command too long")
		}
		cmd := make([]byte, n)
		if _, err := io.ReadFull(in.R, cmd); err != nil {
			return err
		}
		return s.exec(dir, string(cmd), in, out)
	}
	return fmt.Errorf("unknown op %d", op)
}

func (s *Server) tree(p string, out *proto.Writer) error {
	full := s.resolve(p)
	info, err := os.Stat(full)
	if err != nil {
		return fail(out, err)
	}
	var list []proto.Entry
	if !info.IsDir() {
		list = append(list, infoEntry(".", info))
	} else {
		err = filepath.WalkDir(full, func(fp string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) && fp != full {
				return nil
			}
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(full, fp)
			if rel == "." {
				return nil
			}
			if isVirtual(fp) {
				return fs.SkipDir
			}
			fi, err := d.Info()
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if !fi.IsDir() && !fi.Mode().IsRegular() {
				return nil
			}
			list = append(list, infoEntry(filepath.ToSlash(rel), fi))
			return nil
		})
		if err != nil {
			return fail(out, err)
		}
	}
	out.U8(proto.StatusOK)
	out.U32(uint32(len(list)))
	for _, e := range list {
		writeEntry(out, e)
	}
	return nil
}

func writeEntry(out *proto.Writer, e proto.Entry) {
	out.Str(e.Rel)
	out.U64(e.Size)
	out.U32(e.Mode)
	out.U64(uint64(e.Mtime))
	if e.IsDir {
		out.U8(1)
	} else {
		out.U8(0)
	}
}

func infoEntry(name string, fi fs.FileInfo) proto.Entry {
	return proto.Entry{Rel: name, Size: uint64(fi.Size()), Mode: uint32(fi.Mode().Perm()), Mtime: fi.ModTime().Unix(), IsDir: fi.IsDir()}
}

func (s *Server) list(p string, out *proto.Writer) error {
	dir := s.resolve(p)
	items, err := os.ReadDir(dir)
	if err != nil {
		return fail(out, err)
	}
	var list []proto.Entry
	for _, d := range items {
		fi, err := d.Info()
		if err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			fi, err = os.Stat(filepath.Join(dir, d.Name()))
		}
		if err != nil || (!fi.IsDir() && !fi.Mode().IsRegular()) {
			continue
		}
		list = append(list, infoEntry(d.Name(), fi))
	}
	out.U8(proto.StatusOK)
	out.U32(uint32(len(list)))
	for _, e := range list {
		writeEntry(out, e)
	}
	return nil
}

func (s *Server) read(p string, off uint64, n uint32, pack bool, out *proto.Writer) error {
	if n > proto.MaxChunk {
		return fail(out, fmt.Errorf("chunk too large"))
	}
	f, err := openRegular(s.resolve(p), os.O_RDONLY, 0)
	if err != nil {
		return fail(out, err)
	}
	defer f.Close()
	bp := s.pool.Get().(*[]byte)
	defer s.pool.Put(bp)
	if cap(*bp) < int(n) {
		*bp = make([]byte, n)
	}
	buf := (*bp)[:n]
	got, err := f.ReadAt(buf, int64(off))
	if err != nil && err != io.EOF {
		return fail(out, err)
	}
	out.U8(proto.StatusOK)
	if pack {
		out.U32(uint32(got))
		out.Pack(buf[:got])
	} else {
		out.Blob(buf[:got])
	}
	return nil
}

func (s *Server) write(p string, off, total uint64, mode uint32, flags byte, data []byte) error {
	full := s.resolve(p)
	return s.parts.write(full, func() error {
		at, err := findSpot(full, true, !isPart(full))
		if err != nil {
			return err
		}
		defer at.close()
		return at.fix(writeChunk(at.path, off, total, mode, flags, data))
	})
}

func openPart(full string, total uint64, mode uint32, flags byte) (*os.File, error) {
	if mode == 0 {
		mode = 0o644
	}
	create := os.O_CREATE
	if flags&proto.PartExists != 0 {
		create = 0
	}
	f, err := openRegular(full, create|os.O_WRONLY, fs.FileMode(mode).Perm()|0o200)
	if err != nil {
		return nil, err
	}
	if st, err := f.Stat(); err == nil && total != proto.NoResize && uint64(st.Size()) != total {
		if err := f.Truncate(int64(total)); err != nil {
			f.Close()
			return nil, err
		}
	}
	return f, nil
}

func writeChunk(full string, off, total uint64, mode uint32, flags byte, data []byte) error {
	f, err := openPart(full, total, mode, flags)
	if err != nil {
		return err
	}
	_, err = f.WriteAt(data, int64(off))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
