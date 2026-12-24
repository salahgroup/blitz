package client

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"blitz/internal/proto"
)

const (
	maxInflight  = 512
	inflightMult = 16
	maxRedials   = 5
	partSuffix   = proto.PartSuffix
	maxTasks     = 8 << 20
)

type Progress struct {
	Bytes, TotalBytes atomic.Int64
	Files, TotalFiles atomic.Int64
	Skipped, Reused   atomic.Int64
	ToCheck, Checked  atomic.Int64
	Deleted           atomic.Int64
	current           atomic.Value
}

func (p *Progress) Current() string { s, _ := p.current.Load().(string); return s }

type Packing int

const (
	PackAuto Packing = iota
	PackAlways
	PackNever
)

const farAway = 8 * time.Millisecond

type Options struct {
	Force        bool
	SkipExisting bool
	Checksum     bool
	Compress     Packing
	Delete       bool
	DryRun       bool
	Verify       bool
	Whole        bool
	NoPartial    bool
	Exclude      []string
	Limit        int64
	Log          func(string)

	resume   bool
	pack     bool
	far      bool
	Progress *Progress
}

type FileError struct {
	Path string
	Err  error
}

type FilesError struct{ Files []FileError }

func (e *FilesError) Error() string {
	f := e.Files[0]
	if len(e.Files) == 1 {
		return fmt.Sprintf("%s: %v", f.Path, f.Err)
	}
	return fmt.Sprintf("%d files failed, first one %s: %v", len(e.Files), f.Path, f.Err)
}

type fileJob struct {
	remote, local string
	size          uint64
	mode          uint32
	mtime         int64
	stamp         time.Time

	part    string
	exists  bool
	busy    bool
	twin    bool
	base    uint64
	old     uint64
	prev    *os.File
	ops     []op
	changed atomic.Bool
	over    atomic.Bool

	want, partCuts, oldCuts cuts

	pending atomic.Int32
	failed  atomic.Bool
	started atomic.Bool
	mu      sync.Mutex
	f       *os.File
}

func (j *fileJob) file(open func() (*os.File, error)) (*os.File, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.f == nil {
		f, err := open()
		if err != nil {
			return nil, err
		}
		j.f = f
	}
	return j.f, nil
}

func (j *fileJob) reader() (*os.File, error) {
	return j.file(func() (*os.File, error) { return os.Open(j.local) })
}

func (j *fileJob) closeFile() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.f == nil {
		return nil
	}
	err := j.f.Close()
	j.f = nil
	return err
}

type op struct {
	moves []move
	off   uint64
	n     uint32
}

type task struct {
	j     *fileJob
	ops   []op
	off   uint64
	n     uint32
	last  bool
	end   bool
	again bool
}

type fileFailure struct{ err error }

func (e *fileFailure) Error() string { return e.err.Error() }

func fileErr(err error) error {
	if err == nil {
		return nil
	}
	return &fileFailure{err}
}

type engine struct {
	cfg  *Config
	ctx  context.Context
	q    *queue
	prog *Progress

	send func(s *Session, buf []byte, t task) error
	recv func(s *Session, buf []byte, t task) error
	safe bool
	far  bool
	crew *crew

	mu     sync.Mutex
	errs   []FileError
	netErr error
}

func measure(jobs []*fileJob, chunk int) (uint64, error) {
	total := uint64(0)
	for _, j := range jobs {
		if total += j.size/uint64(chunk) + 1; total > maxTasks {
			return 0, fmt.Errorf("%s: this transfer is too large", j.remote)
		}
	}
	return total, nil
}

func plan(jobs []*fileJob, chunk int, safe, far bool) ([]task, error) {
	total, err := measure(jobs, chunk)
	if err != nil {
		return nil, err
	}
	tasks := make([]task, 0, total)
	for _, j := range jobs {
		before := len(tasks)
		if j.ops == nil {
			for off := uint64(0); off == 0 || off < j.size; off += uint64(chunk) {
				tasks = append(tasks, task{j: j, off: off, n: uint32(min(uint64(chunk), j.size-off))})
			}
		} else {
			tasks = append(tasks, j.split(far)...)
		}
		n := len(tasks) - before
		tasks[before].last = n == 1 && !safe
		j.pending.Store(int32(n))
	}
	return tasks, nil
}

func (j *fileJob) split(far bool) []task {
	limit := uint64(copyBytes)
	if far {
		limit = smallCopy
	}
	send, copied := uint64(0), uint64(0)
	for _, o := range j.ops {
		send += uint64(o.n)
		for _, m := range o.moves {
			copied += uint64(m.n)
		}
	}
	if send <= smallSend && copied <= limit && len(j.ops) <= maxOps {
		return []task{{j: j, ops: j.ops, n: uint32(send)}}
	}
	var l []task
	for i := range j.ops {
		l = append(l, task{j: j, ops: j.ops[i : i+1], n: j.ops[i].n})
	}
	return l
}

func (e *engine) run(jobs []*fileJob) error {
	tasks, err := plan(jobs, e.cfg.Chunk, e.safe, e.far)
	if err != nil {
		return err
	}
	left := int64(0)
	for _, t := range tasks {
		left += int64(t.n)
	}
	reused := e.prog.TotalBytes.Load() - left
	e.prog.Reused.Store(reused)
	e.prog.Bytes.Store(reused)
	e.q = newQueue(tasks)
	defer context.AfterFunc(e.ctx, e.q.close)()

	var wg sync.WaitGroup
	for i := 0; i < min(e.cfg.Conns, len(tasks)); i++ {
		wg.Add(1)
		go func() { defer wg.Done(); e.worker() }()
	}
	wg.Wait()
	if err := e.ctx.Err(); err != nil {
		return err
	}
	if !e.q.finished() {
		return e.netErr
	}
	if len(e.errs) > 0 {
		return &FilesError{e.errs}
	}
	return nil
}

func (e *engine) done(t task, err error) {
	j := t.j
	if err != nil && !j.failed.Swap(true) {
		e.addErr(j, err)
	}
	e.prog.Bytes.Add(int64(t.n))
	if t.end || j.pending.Add(-1) == 0 {
		if !t.end && !t.last && !j.failed.Load() {
			e.q.add(task{j: j, end: true})
		} else {
			j.over.Store(true)
			j.closeFile()
			e.prog.Files.Add(1)
		}
	}
	e.q.complete()
}

func (e *engine) addErr(j *fileJob, err error) {
	var ff *fileFailure
	if errors.As(err, &ff) {
		err = ff.err
	}
	e.mu.Lock()
	e.errs = append(e.errs, FileError{j.remote, err})
	e.mu.Unlock()
}

func (e *engine) worker() {
	fails := 0
	for first := true; ; first = false {
		var s *Session
		var err error
		if first {
			s, err = e.crew.get(e.ctx)
		} else {
			s, err = e.cfg.DialContext(e.ctx)
		}
		if err == nil {
			before := e.prog.Bytes.Load()
			if err = e.serve(s); err == nil {
				return
			}
			if e.prog.Bytes.Load() > before {
				fails = 0
			}
		}
		fails++
		if e.ctx.Err() != nil || e.q.finished() {
			return
		}
		e.mu.Lock()
		e.netErr = err
		e.mu.Unlock()
		if fails >= maxRedials || errors.Is(err, ErrAuth) {
			return
		}
		select {
		case <-time.After(time.Duration(fails*fails) * 300 * time.Millisecond):
		case <-e.ctx.Done():
			return
		}
	}
}

func (e *engine) serve(s *Session) error {
	defer s.Close()
	defer context.AfterFunc(e.ctx, s.Close)()

	var (
		inflight = make(chan task, maxInflight)
		mu       sync.Mutex
		room     = sync.NewCond(&mu)
		flying   int
		broken   error
		maxFly   = inflightMult * e.cfg.Chunk
		wg       sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		buf := make([]byte, e.cfg.Chunk)
		dead := false
		for t := range inflight {
			if dead {
				e.q.putBack(t)
				continue
			}
			err := e.recv(s, buf, t)
			var ff *fileFailure
			if err != nil && !proto.IsRemote(err) && !errors.As(err, &ff) {
				dead = true
				s.Close()
				mu.Lock()
				broken = err
				mu.Unlock()
				room.Broadcast()
				e.q.putBack(t)
				continue
			}
			e.done(t, err)
			mu.Lock()
			flying -= int(t.n)
			mu.Unlock()
			room.Signal()
		}
	}()

	buf := make([]byte, e.cfg.Chunk)
	var sendErr error
	for {
		t, ok := e.q.tryPop()
		if !ok {
			if sendErr = s.out.W.Flush(); sendErr != nil {
				break
			}
			if t, ok = e.q.pop(); !ok {
				break
			}
		}
		if t.j.failed.Load() {
			e.done(t, nil)
			continue
		}
		mu.Lock()
		if flying > 0 && flying+int(t.n) > maxFly || len(inflight) == cap(inflight) {
			mu.Unlock()
			sendErr = s.out.W.Flush()
			mu.Lock()
			for sendErr == nil && broken == nil && flying > 0 && flying+int(t.n) > maxFly {
				room.Wait()
			}
		}
		if sendErr == nil {
			sendErr = broken
		}
		flying += int(t.n)
		mu.Unlock()
		if sendErr != nil {
			e.q.putBack(t)
			break
		}
		t.j.started.Store(true)
		e.prog.current.Store(t.j.remote)
		if err := e.send(s, buf, t); err != nil {
			var ff *fileFailure
			if errors.As(err, &ff) {
				mu.Lock()
				flying -= int(t.n)
				mu.Unlock()
				e.done(t, err)
				continue
			}
			sendErr = err
			e.q.putBack(t)
			break
		}
		inflight <- t
	}
	if sendErr != nil {
		s.Close()
	}
	close(inflight)
	wg.Wait()
	if broken != nil {
		return broken
	}
	return sendErr
}
