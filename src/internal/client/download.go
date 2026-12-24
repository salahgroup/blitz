package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"blitz/internal/proto"
)

func SafeJoin(dir, rel string) (string, error) {
	p := filepath.FromSlash(rel)
	if !filepath.IsLocal(p) || strings.ContainsRune(rel, 0) || filepath.ToSlash(p) != rel || runtime.GOOS == "windows" && proto.BadWindowsName(rel) {
		return "", fmt.Errorf("the name %q is not allowed on this computer", rel)
	}
	return filepath.Join(dir, p), nil
}

func (c *Config) Download(ctx context.Context, items []Item, opt Options) error {
	ctl, closeCtl, err := c.start(ctx, &opt)
	if err != nil {
		return err
	}
	defer closeCtl()

	var jobs []*fileJob
	var bad []FileError
	for _, it := range items {
		list, err := ctl.Tree(it.Remote)
		if err != nil {
			return ctxErr(ctx, err)
		}
		add := func(local, remote string, e proto.Entry) {
			jobs = append(jobs, &fileJob{local: local, remote: remote, size: e.Size, mode: e.Mode, mtime: e.Mtime})
		}
		if len(list) == 1 && list[0].Rel == "." {
			add(it.Local, it.Remote, list[0])
			continue
		}
		if err := os.MkdirAll(it.Local, 0o755); err != nil {
			return err
		}
		for _, e := range list {
			remote := path.Join(it.Remote, e.Rel)
			local, err := SafeJoin(it.Local, e.Rel)
			if err == nil && e.IsDir {
				err = os.MkdirAll(local, 0o755)
			}
			if err != nil {
				bad = append(bad, FileError{remote, err})
			} else if !e.IsDir {
				add(local, remote, e)
			}
		}
	}
	id := token()
	jobs = opt.filter(jobs, func(j *fileJob) (uint64, int64, bool) {
		fi, err := os.Stat(j.local)
		if err != nil {
			return 0, 0, false
		}
		return uint64(fi.Size()), fi.ModTime().Unix(), true
	})
	for _, j := range jobs {
		j.part = filepath.Join(filepath.Dir(j.local), "."+filepath.Base(j.local)+"."+id+partSuffix)
	}

	e := &engine{cfg: c, ctx: ctx, prog: opt.Progress, errs: bad}
	e.send = func(s *Session, _ []byte, t task) error {
		s.out.U8(proto.OpRead)
		s.out.Str(t.j.remote)
		s.out.U64(t.off)
		s.out.U32(t.n)
		return nil
	}
	e.recv = func(s *Session, buf []byte, t task) error {
		if err := s.in.Status(); err != nil {
			return err
		}
		n, err := s.in.U32()
		if err != nil {
			return err
		}
		if int(n) > len(buf) {
			return errors.New("the server sent too much data")
		}
		if _, err := io.ReadFull(s.in.R, buf[:n]); err != nil {
			return err
		}
		if n != t.n {
			return fileErr(errors.New("the file changed while it was being read"))
		}
		j := t.j
		f, err := j.file(func() (*os.File, error) {
			f, err := os.OpenFile(j.part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err == nil {
				if err = f.Truncate(int64(j.size)); err != nil {
					f.Close()
				}
			}
			return f, err
		})
		if err == nil {
			_, err = f.WriteAt(buf[:n], int64(t.off))
		}
		return fileErr(err)
	}
	e.finish = func(j *fileJob) error {
		if err := j.closeFile(); err != nil {
			return err
		}
		if runtime.GOOS != "windows" {
			os.Chmod(j.part, os.FileMode(j.mode).Perm()|0o200)
		}
		tm := time.Unix(j.mtime, 0)
		os.Chtimes(j.part, tm, tm)
		return os.Rename(j.part, j.local)
	}
	err = e.run(jobs)
	if err != nil {
		for _, j := range jobs {
			j.closeFile()
			if j.started.Load() {
				os.Remove(j.part)
			}
		}
	}
	return err
}
