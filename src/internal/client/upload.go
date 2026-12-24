package client

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"blitz/internal/proto"
)

type Item struct{ Local, Remote string }

func token() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func unixMode(fi fs.FileInfo) uint32 {
	if runtime.GOOS == "windows" {
		return 0
	}
	return uint32(fi.Mode().Perm())
}

func (c *Config) start(ctx context.Context, opt *Options) (*Session, func(), error) {
	if opt.Progress == nil {
		opt.Progress = &Progress{}
	}
	ctl, err := c.DialContext(ctx)
	if err != nil {
		return nil, nil, err
	}
	stop := context.AfterFunc(ctx, ctl.Close)
	return ctl, func() { stop(); ctl.Close() }, nil
}

func ctxErr(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (c *Config) Upload(ctx context.Context, items []Item, opt Options) error {
	ctl, closeCtl, err := c.start(ctx, &opt)
	if err != nil {
		return err
	}
	defer closeCtl()

	var jobs []*fileJob
	var dirs []string
	have := map[string]proto.Entry{}
	add := func(local, remote string, fi fs.FileInfo) {
		jobs = append(jobs, &fileJob{local: local, remote: remote, size: uint64(fi.Size()),
			mode: unixMode(fi), mtime: fi.ModTime().Unix()})
	}
	for _, it := range items {
		st, err := os.Stat(it.Local)
		if err != nil {
			return err
		}
		if !st.IsDir() {
			add(it.Local, it.Remote, st)
			if e, err := ctl.Stat(it.Remote); err == nil {
				have[it.Remote] = e
			} else if !proto.IsRemote(err) {
				return ctxErr(ctx, err)
			}
			continue
		}
		dirs = append(dirs, it.Remote)
		err = filepath.WalkDir(it.Local, func(p string, d fs.DirEntry, err error) error {
			if err == nil {
				err = ctx.Err()
			}
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(it.Local, p)
			if rel == "." {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			remote := path.Join(it.Remote, filepath.ToSlash(rel))
			if fi.IsDir() {
				dirs = append(dirs, remote)
			} else if fi.Mode().IsRegular() {
				add(p, remote, fi)
			}
			return nil
		})
		if err != nil {
			return err
		}
		list, err := ctl.Tree(it.Remote)
		if err != nil && !proto.IsRemote(err) {
			return ctxErr(ctx, err)
		}
		for _, e := range list {
			have[path.Join(it.Remote, e.Rel)] = e
		}
	}
	for _, d := range dirs {
		if e, ok := have[d]; ok && e.IsDir {
			continue
		}
		if err := ctl.Mkdir(d); err != nil {
			return ctxErr(ctx, err)
		}
	}

	id := token()
	jobs = opt.filter(jobs, func(j *fileJob) (size uint64, mtime int64, ok bool) {
		e, ok := have[j.remote]
		if ok && j.mode == 0 {
			j.mode = e.Mode
		}
		return e.Size, e.Mtime, ok
	})
	for _, j := range jobs {
		j.part = path.Join(path.Dir(j.remote), "."+path.Base(j.remote)+"."+id+partSuffix)
	}

	var ctlMu sync.Mutex
	commit := func(s *Session, j *fileJob) {
		s.out.U8(proto.OpMeta)
		s.out.Str(j.part)
		s.out.U32(j.mode)
		s.out.U64(uint64(j.mtime))
		s.out.U8(proto.OpMv)
		s.out.Str(j.part)
		s.out.Str(j.remote)
	}
	committed := func(s *Session) error {
		err := s.in.Status()
		if err != nil && !proto.IsRemote(err) {
			return err
		}
		if err2 := s.in.Status(); err == nil || !proto.IsRemote(err2) && err2 != nil {
			return err2
		}
		return err
	}
	single := func(t task) bool { return uint64(t.n) == t.j.size }

	e := &engine{cfg: c, ctx: ctx, prog: opt.Progress}
	e.send = func(s *Session, buf []byte, t task) error {
		j := t.j
		f, err := j.file(func() (*os.File, error) { return os.Open(j.local) })
		if err != nil {
			return fileErr(err)
		}
		b := buf[:t.n]
		if t.n > 0 {
			if n, err := f.ReadAt(b, int64(t.off)); n < len(b) {
				if err == io.EOF {
					err = fmt.Errorf("the file changed while it was being sent")
				}
				return fileErr(err)
			}
		}
		s.out.U8(proto.OpWrite)
		s.out.Str(j.part)
		s.out.U64(t.off)
		s.out.U64(j.size)
		s.out.U32(j.mode)
		s.out.Blob(b)
		if single(t) {
			commit(s, j)
		}
		return nil
	}
	e.recv = func(s *Session, _ []byte, t task) error {
		err := s.in.Status()
		if err != nil && !proto.IsRemote(err) || !single(t) {
			return err
		}
		if err2 := committed(s); err == nil || err2 != nil && !proto.IsRemote(err2) {
			return err2
		}
		return err
	}
	e.finish = func(j *fileJob) error {
		if j.size <= uint64(c.Chunk) {
			return nil
		}
		ctlMu.Lock()
		defer ctlMu.Unlock()
		do := func() error {
			commit(ctl, j)
			if err := ctl.out.W.Flush(); err != nil {
				return err
			}
			return committed(ctl)
		}
		err := do()
		if err != nil && !proto.IsRemote(err) && ctx.Err() == nil {
			s, derr := c.DialContext(ctx)
			if derr != nil {
				return derr
			}
			ctl.Close()
			*ctl = *s
			err = do()
		}
		return err
	}
	err = e.run(jobs)
	if err != nil {
		c.cleanup(jobs)
	}
	return err
}

func (c *Config) cleanup(jobs []*fileJob) {
	var s *Session
	for _, j := range jobs {
		j.closeFile()
		if !j.started.Load() || j.pending.Load() == 0 && !j.failed.Load() {
			continue
		}
		if s == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var err error
			if s, err = c.DialContext(ctx); err != nil {
				return
			}
			defer s.Close()
			s.conn.SetDeadline(time.Now().Add(20 * time.Second))
		}
		if err := s.Remove(j.part, false); err != nil && !proto.IsRemote(err) {
			return
		}
	}
}

func (o *Options) filter(jobs []*fileJob, existing func(*fileJob) (uint64, int64, bool)) []*fileJob {
	var kept []*fileJob
	var total int64
	for _, j := range jobs {
		size, mtime, ok := existing(j)
		if ok && (o.SkipExisting || !o.Force && size == j.size && mtime == j.mtime) {
			o.Progress.Skipped.Add(1)
			continue
		}
		kept = append(kept, j)
		total += int64(j.size)
	}
	o.Progress.TotalBytes.Store(total)
	o.Progress.TotalFiles.Store(int64(len(kept)))
	return kept
}

func (p *Pool) UploadStream(ctx context.Context, r io.Reader, remote string, mtime int64, onBytes func(int)) error {
	if mtime <= 0 {
		mtime = time.Now().Unix()
	}
	part := path.Join(path.Dir(remote), "."+path.Base(remote)+"."+token()+partSuffix)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	slots := make(chan []byte, p.cfg.Conns)
	for i := 0; i < cap(slots); i++ {
		slots <- nil
	}
	var mode uint32
	off := uint64(0)
	readErr := p.Do(true, func(s *Session) error {
		if e, err := s.Stat(remote); err == nil {
			mode = e.Mode
		} else if !proto.IsRemote(err) {
			return err
		}
		return nil
	})
	for first := true; readErr == nil && ctx.Err() == nil; first = false {
		buf := <-slots
		if buf == nil {
			buf = make([]byte, p.cfg.Chunk)
		}
		n, err := io.ReadFull(r, buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			readErr = err
			break
		}
		if n > 0 || first {
			wg.Add(1)
			go func(at uint64) {
				defer wg.Done()
				if err := p.Do(true, func(s *Session) error { return s.WriteAt(part, at, proto.NoResize, mode, buf[:n]) }); err != nil {
					cancel(err)
				} else if onBytes != nil {
					onBytes(n)
				}
				slots <- buf
			}(off)
			off += uint64(n)
		}
		if err != nil {
			break
		}
	}
	wg.Wait()
	err := readErr
	if err == nil {
		err = context.Cause(ctx)
	}
	if err == nil {
		err = p.Do(false, func(s *Session) error {
			if err := s.SetMeta(part, mode, mtime); err != nil {
				return err
			}
			return s.Rename(part, remote)
		})
	}
	if err != nil {
		p.Do(false, func(s *Session) error { return s.Remove(part, false) })
	}
	return err
}
