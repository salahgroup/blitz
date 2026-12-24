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
	if opt.Progress == nil {
		opt.Progress = &Progress{}
	}
	lists := make([][]proto.Entry, len(items))
	fails := make([]error, len(items))
	var first []query
	for i, it := range items {
		first = append(first, query{send: func(s *Session) { s.askTree(it.Remote) }, recv: func(s *Session) error {
			lists[i], fails[i] = s.readTree()
			return onlyLocal(fails[i])
		}})
	}
	work := c.crew(ctx)
	defer work.close()
	if !opt.DryRun {
		work.warm(c.Conns)
	}
	ctl, err := c.start(ctx, &opt, first)
	if err != nil {
		return err
	}
	ctl.Close()

	var jobs []*fileJob
	var bad []FileError
	var gone []extra
	id := token()
	for i, it := range items {
		if fails[i] != nil {
			return fails[i]
		}
		add := func(local, remote string, e proto.Entry) {
			jobs = append(jobs, &fileJob{local: local, remote: remote, size: e.Size, mode: e.Mode, mtime: e.Mtime,
				part: filepath.Join(filepath.Dir(local), "."+filepath.Base(local)+"."+id+partSuffix)})
		}
		list := lists[i]
		if len(list) == 1 && list[0].Rel == "." {
			add(it.Local, it.Remote, list[0])
			continue
		}
		if !opt.DryRun {
			if err := os.MkdirAll(it.Local, 0o755); err != nil {
				return err
			}
		}
		wanted := map[string]bool{}
		for _, e := range list {
			if _, part := partOf(path.Base(e.Rel)); part || opt.excluded(e.Rel, e.IsDir) {
				continue
			}
			wanted[e.Rel] = true
			remote := path.Join(it.Remote, e.Rel)
			local, err := SafeJoin(it.Local, e.Rel)
			if err == nil && e.IsDir && !opt.DryRun {
				err = os.MkdirAll(local, 0o755)
			}
			if err != nil {
				bad = append(bad, FileError{remote, err})
			} else if !e.IsDir {
				add(local, remote, e)
			}
		}
		if opt.Delete {
			if len(wanted) == 0 {
				return errEmptySource
			}
			there := localTree(it.Local)
			for rel, dir := range there {
				if opt.excluded(rel, dir) {
					delete(there, rel)
				}
			}
			for _, x := range extras(there, wanted, nil) {
				gone = append(gone, extra{filepath.Join(it.Local, filepath.FromSlash(x.path)), x.dir})
			}
		}
	}
	var same map[*fileJob]bool
	if opt.compares() {
		same, err = work.sameContent(ctx, jobs, func(j *fileJob) (uint64, bool) {
			fi, err := os.Stat(j.local)
			if err != nil || !fi.Mode().IsRegular() {
				return 0, false
			}
			return uint64(fi.Size()), true
		})
		if err != nil {
			return ctxErr(ctx, err)
		}
	}
	all := jobs
	jobs = opt.filter(jobs, same, func(j *fileJob) (uint64, int64, bool) {
		fi, err := os.Stat(j.local)
		if err != nil {
			return 0, 0, false
		}
		return uint64(fi.Size()), fi.ModTime().Unix(), true
	})
	if opt.DryRun {
		for _, j := range jobs {
			opt.log("receive %s", j.remote)
		}
		opt.announce(gone)
		return nil
	}
	if _, err := measure(jobs, c.Chunk); err != nil {
		return err
	}
	for j, ok := range same {
		if ok {
			tm := time.Unix(j.mtime, 0)
			os.Chtimes(j.local, tm, tm)
		}
	}
	if opt.resume && !opt.NoPartial {
		err = c.downloadBases(ctx, work, &opt, jobs)
	}
	if err == nil {
		err = c.receiveAll(ctx, work, &opt, jobs, bad)
	}
	if err != nil {
		for _, j := range jobs {
			j.closeFile()
			if j.started.Load() && !(j.over.Load() && !j.failed.Load()) && !opt.keeps(c, j) {
				os.Remove(j.part)
			}
		}
		return ctxErr(ctx, err)
	}
	if opt.Verify {
		if err := work.verify(ctx, all); err != nil {
			return ctxErr(ctx, err)
		}
	}
	errs := make([]error, len(gone))
	for i, g := range gone {
		errs[i] = os.Remove(g.path)
	}
	return opt.removed(gone, errs)
}

func (c *Config) receiveAll(ctx context.Context, work *crew, opt *Options, jobs []*fileJob, bad []FileError) error {
	slow := opt.throttle()
	large := func(j *fileJob) bool { return j.size > uint64(c.Chunk) }
	ask := func(s *Session, j *fileJob, off uint64, n uint32) {
		if opt.pack {
			s.out.U8(proto.OpReadZ)
		} else {
			s.out.U8(proto.OpRead)
		}
		s.out.Str(j.remote)
		s.out.U64(off)
		s.out.U32(n)
	}
	read := func(s *Session, j *fileJob, buf []byte, off uint64, want uint32) (failed, broken error) {
		if err := s.in.Status(); err != nil {
			if proto.IsRemote(err) {
				return err, nil
			}
			return nil, err
		}
		n, err := s.in.U32()
		if err != nil {
			return nil, err
		}
		if int64(n) > int64(len(buf)) {
			return nil, errors.New("the server sent too much data")
		}
		if opt.pack {
			err = s.in.Unpack(buf[:n])
		} else {
			_, err = io.ReadFull(s.in.R, buf[:n])
		}
		if err != nil {
			return nil, err
		}
		if n != want {
			j.changed.Store(true)
			return fileErr(errChanged), nil
		}
		f, err := j.file(func() (*os.File, error) {
			f, err := createPart(j.part)
			if err == nil {
				if err = f.Truncate(int64(j.size)); err != nil {
					f.Close()
				}
			}
			return f, err
		})
		if err == nil {
			_, err = f.WriteAt(buf[:n], int64(off))
		}
		return fileErr(err), nil
	}
	seal := func(j *fileJob) error {
		j.mu.Lock()
		f := j.f
		j.mu.Unlock()
		if f == nil {
			return errChanged
		}
		if fi, err := f.Stat(); err != nil || uint64(fi.Size()) != j.size {
			if err := f.Truncate(int64(j.size)); err != nil {
				return err
			}
		}
		if runtime.GOOS != "windows" {
			f.Chmod(os.FileMode(j.mode).Perm() | 0o200)
			stampPart(f, time.Unix(j.mtime, 0))
		}
		if err := j.closeFile(); err != nil {
			return err
		}
		if runtime.GOOS == "windows" {
			tm := time.Unix(j.mtime, 0)
			os.Chtimes(j.part, tm, tm)
		}
		return os.Rename(j.part, j.local)
	}
	check := func(s *Session, j *fileJob, ok bool) error {
		if large(j) {
			now, err := s.readStat()
			if err != nil {
				return err
			}
			if ok && (now.Size != j.size || now.Mtime != j.mtime) {
				j.changed.Store(true)
				return fileErr(errChanged)
			}
		}
		if !ok {
			return nil
		}
		return fileErr(seal(j))
	}
	e := &engine{cfg: c, ctx: ctx, prog: opt.Progress, errs: bad, crew: work, far: opt.far}
	e.send = func(s *Session, _ []byte, t task) error {
		if err := slow.wait(ctx, s, int(t.n)); err != nil {
			return err
		}
		if t.ops == nil && !t.end {
			ask(s, t.j, t.off, t.n)
		}
		for _, o := range t.ops {
			ask(s, t.j, o.off, o.n)
		}
		if (t.last || t.end) && large(t.j) {
			s.askStat(t.j.remote)
		}
		return nil
	}
	e.recv = func(s *Session, buf []byte, t task) error {
		var bad error
		take := func(off uint64, n uint32) error {
			failed, broken := read(s, t.j, buf, off, n)
			if bad == nil {
				bad = failed
			}
			return broken
		}
		if t.ops == nil && !t.end {
			if err := take(t.off, t.n); err != nil {
				return err
			}
		}
		for _, o := range t.ops {
			if err := take(o.off, o.n); err != nil {
				return err
			}
		}
		if t.last || t.end {
			if err := check(s, t.j, bad == nil); err != nil && (bad == nil || !proto.IsRemote(err) && !isFile(err)) {
				return err
			}
		}
		return bad
	}
	return e.run(jobs)
}

func isFile(err error) bool { var f *fileFailure; return errors.As(err, &f) }
