package client

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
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

func (c *Config) start(ctx context.Context, opt *Options, l []query) (*Session, error) {
	feats := uint32(0)
	hello := query{send: func(s *Session) { s.out.U8(proto.OpFeatures) }, recv: func(s *Session) (err error) {
		if err = s.in.Status(); err == nil {
			feats, err = s.in.U32()
		}
		return err
	}}
	s, err := c.dial(ctx, true)
	if err == nil {
		halt := context.AfterFunc(ctx, s.Close)
		err = s.exchange(append([]query{hello}, l...))
		halt()
	}
	if err != nil {
		if s == nil || ctx.Err() != nil || errors.Is(err, ErrAuth) {
			return nil, ctxErr(ctx, err)
		}
		s.Close()
		feats = 0
		if s, err = c.DialContext(ctx); err != nil {
			return nil, ctxErr(ctx, err)
		}
		var old []query
		for _, q := range l {
			if !q.modern {
				old = append(old, q)
			}
		}
		halt := context.AfterFunc(ctx, s.Close)
		err = s.exchange(old)
		halt()
		if err != nil {
			s.Close()
			return nil, ctxErr(ctx, err)
		}
	}
	opt.resume = feats&proto.FeatResume != 0
	opt.far = s.trip >= farAway
	opt.pack = opt.resume && (opt.Compress == PackAlways || opt.Compress == PackAuto && opt.far)
	if !opt.resume && (opt.Checksum || opt.Verify) {
		s.Close()
		return nil, errTooOld
	}
	return s, nil
}

func ctxErr(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

type line struct {
	c   *Config
	ctx context.Context
	mu  sync.Mutex
	s   *Session
}

func (l *line) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.s.Close()
}

func (l *line) many(q func() []query) error {
	l.mu.Lock()
	s := l.s
	l.mu.Unlock()
	err := s.many(q())
	if err != nil && l.ctx.Err() == nil {
		s.Close()
		if s, err = l.c.DialContext(l.ctx); err != nil {
			return err
		}
		l.mu.Lock()
		l.s = s
		l.mu.Unlock()
		if l.ctx.Err() != nil {
			s.Close()
		}
		err = s.many(q())
	}
	return err
}

type source struct {
	Item
	dir    bool
	entry  proto.Entry
	list   []proto.Entry
	err    error
	base   *fileJob
	job    *fileJob
	wanted map[string]bool
	links  map[string]bool
}

func (c *Config) Upload(ctx context.Context, items []Item, opt Options) error {
	if opt.Progress == nil {
		opt.Progress = &Progress{}
	}
	id := token()
	partName := func(remote string) string {
		return path.Join(path.Dir(remote), "."+path.Base(remote)+"."+id+partSuffix)
	}
	var jobs []*fileJob
	var dirs []string
	add := func(local, remote string, fi fs.FileInfo) *fileJob {
		j := &fileJob{local: local, remote: remote, size: uint64(fi.Size()), part: partName(remote),
			mode: unixMode(fi), mtime: fi.ModTime().Unix(), stamp: fi.ModTime()}
		jobs = append(jobs, j)
		return j
	}
	var sources []*source
	var first []query
	for _, it := range items {
		st, err := os.Stat(it.Local)
		if err != nil {
			return err
		}
		x := &source{Item: it, dir: st.IsDir()}
		sources = append(sources, x)
		if x.dir {
			first = append(first, query{send: func(s *Session) { s.askTree(it.Remote) }, recv: func(s *Session) error {
				x.list, x.err = s.readTree()
				return onlyLocal(x.err)
			}})
		} else {
			first = append(first, query{send: func(s *Session) { s.askStat(it.Remote) }, recv: func(s *Session) error {
				x.entry, x.err = s.readStat()
				return onlyLocal(x.err)
			}})
			if st.Size() > int64(c.Chunk) && !opt.NoPartial && !opt.DryRun {
				x.base = &fileJob{}
				first = append(first, query{modern: true, send: func(s *Session) { s.askBase(it.Remote, partName(it.Remote), unixMode(st)) }, recv: x.base.adopted})
			}
		}
	}
	work := c.crew(ctx)
	defer work.close()
	ctl := &line{c: c, ctx: ctx}
	ready := make(chan error, 1)
	go func() {
		var err error
		ctl.s, err = c.start(ctx, &opt, first)
		ready <- err
	}()
	scan := func() error {
		for _, x := range sources {
			if !x.dir {
				st, err := os.Stat(x.Local)
				if err != nil {
					return err
				}
				x.job = add(x.Local, x.Remote, st)
				continue
			}
			dirs = append(dirs, x.Remote)
			x.wanted, x.links = map[string]bool{}, map[string]bool{}
			err := filepath.WalkDir(x.Local, func(p string, d fs.DirEntry, err error) error {
				if err == nil {
					err = ctx.Err()
				}
				if err != nil {
					return err
				}
				rel, _ := filepath.Rel(x.Local, p)
				if rel == "." {
					return nil
				}
				rel = filepath.ToSlash(rel)
				if _, part := partOf(path.Base(rel)); part || opt.excluded(rel, d.IsDir()) {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				fi, err := d.Info()
				if err != nil {
					return err
				}
				x.wanted[rel] = true
				remote := path.Join(x.Remote, rel)
				if fi.IsDir() {
					dirs = append(dirs, remote)
				} else if fi.Mode().IsRegular() {
					add(p, remote, fi)
				} else {
					x.links[rel] = true
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
		return nil
	}
	scanErr := scan()
	if scanErr == nil && !opt.DryRun {
		work.warm(connsFor(jobs, c.Chunk))
	}
	err := <-ready
	if err != nil {
		return err
	}
	defer ctl.close()
	defer context.AfterFunc(ctx, ctl.close)()
	if scanErr != nil {
		return scanErr
	}

	have := map[string]proto.Entry{}
	parts := map[string]bool{}
	var gone []extra
	for _, x := range sources {
		if !x.dir {
			if x.err == nil {
				have[x.Remote] = x.entry
			}
			if x.base != nil {
				parts[x.Remote] = x.base.busy
				x.job.exists, x.job.base = x.base.exists, x.base.base
				x.job.started.Store(x.base.exists)
			}
			continue
		}
		there := map[string]bool{}
		for _, e := range x.list {
			p := path.Join(x.Remote, e.Rel)
			have[p] = e
			if n, ok := partOf(path.Base(p)); ok {
				parts[path.Join(path.Dir(p), n)] = true
			}
			if e.Rel != "." && !opt.excluded(e.Rel, e.IsDir) {
				there[e.Rel] = e.IsDir
			}
		}
		if opt.Delete {
			if len(x.wanted) == 0 {
				return errEmptySource
			}
			if there["etc"] && there["usr"] && !x.wanted["etc"] && !x.wanted["usr"] {
				return errWholeSystem
			}
			for _, g := range extras(there, x.wanted, x.links) {
				gone = append(gone, extra{path.Join(x.Remote, g.path), g.dir})
			}
		}
	}
	var same map[*fileJob]bool
	if opt.compares() {
		same, err = work.sameContent(ctx, jobs, func(j *fileJob) (uint64, bool) { e, ok := have[j.remote]; return e.Size, ok && !e.IsDir })
		if err != nil {
			return ctxErr(ctx, err)
		}
	}
	all := jobs
	for _, j := range jobs {
		e, ok := have[j.remote]
		j.twin = ok && e.Size == j.size && e.Mtime == j.mtime
	}
	jobs = opt.filter(jobs, same, func(j *fileJob) (size uint64, mtime int64, ok bool) {
		e, ok := have[j.remote]
		if ok && j.mode == 0 {
			j.mode = e.Mode
		}
		return e.Size, e.Mtime, ok
	})
	if opt.DryRun {
		for _, j := range jobs {
			opt.log("send %s", j.remote)
		}
		opt.announce(gone)
		return nil
	}

	if _, err := measure(jobs, c.Chunk); err != nil {
		return err
	}
	var side []query
	var dirErr error
	for _, d := range dirs {
		if e, ok := have[d]; ok && e.IsDir {
			continue
		}
		side = append(side, query{send: func(s *Session) { s.askMkdir(d) }, recv: func(s *Session) error {
			err := s.in.Status()
			if err != nil && dirErr == nil {
				dirErr = &FilesError{[]FileError{{d, err}}}
			}
			return onlyLocal(err)
		}})
	}
	for j, ok := range same {
		if e := have[j.remote]; ok && e.Mtime != j.mtime {
			side = append(side, query{send: func(s *Session) { s.askMeta(j.remote, 0, j.mtime) },
				recv: func(s *Session) error { return onlyLocal(s.in.Status()) }})
		}
	}
	used := map[*fileJob]bool{}
	for _, j := range jobs {
		used[j] = true
	}
	for _, x := range sources {
		if x.job != nil && x.job.exists && !used[x.job] {
			side = append(side, query{send: func(s *Session) { s.askKeep(x.job.part) }, recv: func(s *Session) error { return onlyLocal(s.in.Status()) }})
		}
	}
	sideErr := make(chan error, 1)
	go func() { sideErr <- ctl.many(func() []query { dirErr = nil; return side }) }()
	resume := opt.resume && !opt.NoPartial
	if resume {
		err = c.uploadBases(ctx, work, &opt, jobs, have, parts)
	}
	if err == nil {
		err = c.sendAll(ctx, work, &opt, jobs)
	}
	if serr := <-sideErr; err == nil && serr != nil {
		err = serr
	}
	if dirErr != nil {
		err = dirErr
	}
	if err != nil {
		c.cleanup(jobs, &opt)
		return ctxErr(ctx, err)
	}
	if opt.Verify {
		if err := work.verify(ctx, all); err != nil {
			return ctxErr(ctx, err)
		}
	}
	errs := make([]error, len(gone))
	told := make([]bool, len(gone))
	tries := 0
	err = ctl.many(func() (l []query) {
		tries++
		for i, g := range gone {
			if !told[i] {
				l = append(l, query{send: func(s *Session) { s.askRemove(g.path, tries > 1 && !g.dir) }, recv: func(s *Session) error {
					errs[i] = s.in.Status()
					told[i] = onlyLocal(errs[i]) == nil
					return onlyLocal(errs[i])
				}})
			}
		}
		return l
	})
	if err != nil {
		return ctxErr(ctx, err)
	}
	return opt.removed(gone, errs)
}

func onlyLocal(err error) error {
	if proto.IsRemote(err) {
		return nil
	}
	return err
}

func connsFor(jobs []*fileJob, chunk int) int {
	n := uint64(0)
	for _, j := range jobs {
		if n += j.size/uint64(chunk) + 1; n > 64 {
			break
		}
	}
	return int(min(n, 64))
}

func (c *Config) sendAll(ctx context.Context, work *crew, opt *Options, jobs []*fileJob) error {
	slow := opt.throttle()
	ask := func(s *Session, t task) {
		s.out.U8(proto.OpMeta)
		s.out.Str(t.j.part)
		s.out.U32(t.j.mode)
		s.out.U64(uint64(t.j.mtime))
		s.out.U8(proto.OpMv)
		s.out.Str(t.j.part)
		s.out.Str(t.j.remote)
		if t.again {
			s.askRemove(t.j.part, false)
			s.askStat(t.j.remote)
		}
	}
	answer := func(s *Session, t task) error {
		var bad error
		for range 2 {
			err := s.in.Status()
			if err != nil && !proto.IsRemote(err) {
				return err
			}
			if bad == nil {
				bad = err
			}
		}
		if t.again {
			if err := onlyLocal(s.in.Status()); err != nil {
				return err
			}
			e, err := s.readStat()
			if err != nil && !proto.IsRemote(err) {
				return err
			}
			if err == nil && bad != nil && !t.j.twin && e.Size == t.j.size && e.Mtime == t.j.mtime {
				return nil
			}
		}
		return bad
	}
	intact := func(j *fileJob) error {
		if fi, err := os.Stat(j.local); err != nil || uint64(fi.Size()) != j.size || !fi.ModTime().Equal(j.stamp) {
			j.changed.Store(true)
			return fileErr(errChanged)
		}
		return nil
	}
	put := func(s *Session, j *fileJob, off uint64, b []byte) {
		if opt.pack || j.exists {
			s.out.U8(proto.OpWriteZ)
		} else {
			s.out.U8(proto.OpWrite)
		}
		s.out.Str(j.part)
		s.out.U64(off)
		s.out.U64(j.size)
		s.out.U32(j.mode)
		if opt.pack || j.exists {
			s.out.U8(j.flags())
			s.out.U32(uint32(len(b)))
			if opt.pack {
				s.out.Pack(b)
				return
			}
		}
		s.out.Blob(b)
	}
	read := func(j *fileJob, b []byte, off uint64) error {
		f, err := j.reader()
		if err != nil || len(b) == 0 {
			return fileErr(err)
		}
		if n, err := f.ReadAt(b, int64(off)); n < len(b) {
			if err == io.EOF {
				err = errChanged
				j.changed.Store(true)
			}
			return fileErr(err)
		}
		return nil
	}
	e := &engine{cfg: c, ctx: ctx, prog: opt.Progress, crew: work, safe: !opt.resume, far: opt.far}
	e.send = func(s *Session, buf []byte, t task) error {
		j := t.j
		if t.end {
			if err := intact(j); err != nil {
				return err
			}
			ask(s, t)
			return nil
		}
		if err := slow.wait(ctx, s, int(t.n)); err != nil {
			return err
		}
		if t.ops == nil {
			if err := read(j, buf[:t.n], t.off); err != nil {
				return err
			}
			put(s, j, t.off, buf[:t.n])
		} else {
			if int(t.n) > len(buf) {
				buf = make([]byte, t.n)
			}
			at := 0
			for _, o := range t.ops {
				if err := read(j, buf[at:at+int(o.n)], o.off); err != nil {
					return err
				}
				at += int(o.n)
			}
			if t.last {
				if err := intact(j); err != nil {
					return err
				}
			}
			at = 0
			for _, o := range t.ops {
				if o.moves != nil {
					s.askCopy(j, o.moves)
				} else {
					put(s, j, o.off, buf[at:at+int(o.n)])
					at += int(o.n)
				}
			}
		}
		if t.last {
			ask(s, t)
		}
		return nil
	}
	e.recv = func(s *Session, _ []byte, t task) error {
		if t.end {
			return answer(s, t)
		}
		var bad error
		for range max(1, len(t.ops)) {
			err := s.in.Status()
			if err != nil && !proto.IsRemote(err) {
				return err
			}
			if bad == nil {
				bad = err
			}
		}
		if t.last {
			err := answer(s, t)
			if err == nil || !proto.IsRemote(err) || bad == nil {
				return err
			}
		}
		return bad
	}
	return e.run(jobs)
}

func (j *fileJob) flags() byte {
	if j.exists {
		return proto.PartExists
	}
	return 0
}

func (s *Session) askCopy(j *fileJob, moves []move) {
	s.out.U8(proto.OpCopy)
	s.out.Str(j.remote)
	s.out.Str(j.part)
	s.out.U64(j.size)
	s.out.U32(j.mode)
	s.out.U8(j.flags())
	var runs [][]move
	for i, at := 0, 0; i < len(moves); i++ {
		if next := i + 1; next == len(moves) || moves[next].from != moves[i].from+uint64(moves[i].n) || moves[next].to != moves[i].to+uint64(moves[i].n) {
			runs = append(runs, moves[at:next])
			at = next
		}
	}
	s.out.U32(uint32(len(runs)))
	for _, r := range runs {
		s.out.U64(r[0].from)
		s.out.U64(r[0].to)
		s.out.U32(uint32(len(r)))
		for i := range r {
			s.out.U32(r[i].n)
		}
	}
	s.out.W.Write(digest(moves))
}

func (c *Config) cleanup(jobs []*fileJob, o *Options) {
	var l []query
	for _, j := range jobs {
		j.closeFile()
		if !j.started.Load() || j.over.Load() && !j.failed.Load() {
			continue
		}
		l = append(l, query{send: func(s *Session) {
			if o.keeps(c, j) {
				s.askKeep(j.part)
			} else {
				s.askRemove(j.part, false)
			}
		}, recv: func(s *Session) error { return onlyLocal(s.in.Status()) }})
	}
	if len(l) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := c.DialContext(ctx)
	if err != nil {
		return
	}
	defer s.Close()
	s.conn.SetDeadline(time.Now().Add(8 * time.Second))
	s.many(l)
}

var errWholeSystem = errors.New("this would delete a whole system: nothing was done")

var errEmptySource = errors.New("the source folder is empty: nothing was deleted")

func (o *Options) keeps(c *Config, j *fileJob) bool {
	return o.resume && !o.NoPartial && j.size > uint64(c.Chunk) && (!j.failed.Load() || j.changed.Load())
}

func (o *Options) throttle() *throttle { return &throttle{rate: float64(o.Limit)} }

func (o *Options) compares() bool { return o.Checksum && !o.Force && !o.SkipExisting }

func (o *Options) filter(jobs []*fileJob, same map[*fileJob]bool, existing func(*fileJob) (uint64, int64, bool)) []*fileJob {
	var kept []*fileJob
	var total int64
	for _, j := range jobs {
		size, mtime, ok := existing(j)
		if ok && (o.SkipExisting || same != nil && same[j] || same == nil && !o.Force && size == j.size && mtime == j.mtime) {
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
