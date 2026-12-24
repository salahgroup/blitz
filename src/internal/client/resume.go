package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"blitz/internal/proto"
)

const (
	blockSize = 128 << 10
	sumRange  = 16 << 20
	smallSend = 2 << 20
	smallCopy = 64 << 20
	copyBytes = 8 << 20
	maxOps    = 1024
	copyMoves = 8192
)

var (
	errChanged = errors.New("the file changed during the transfer")
	errTooOld  = errors.New("the server is too old for this option, update it")
	partID     = regexp.MustCompile(`^[0-9a-f]{16}(-kept)?$`)
)

type sum = [sha256.Size]byte

func partOf(name string) (string, bool) {
	rest, ok := strings.CutSuffix(name, partSuffix)
	i := strings.LastIndexByte(rest, '.')
	if !ok || i < 2 || rest[0] != '.' || !partID.MatchString(rest[i+1:]) {
		return "", false
	}
	return rest[1:i], true
}

func (s *Session) askBase(target, part string, mode uint32) {
	s.out.U8(proto.OpBase)
	s.out.Str(target)
	s.out.Str(part)
	s.out.U32(mode)
}

func (s *Session) askKeep(part string) { s.out.U8(proto.OpKeep); s.out.Str(part) }

func (s *Session) readBase() (kind byte, size uint64, err error) {
	if err = s.in.Status(); err != nil {
		return
	}
	if kind, err = s.in.U8(); err != nil {
		return
	}
	size, err = s.in.U64()
	return
}

func sumQueries(path string, size uint64, got func(off uint64, remote []sum, err error)) []query {
	var l []query
	for off := uint64(0); off < size; off += sumRange {
		n := min(sumRange, size-off)
		l = append(l, query{cost: n, send: func(s *Session) {
			s.out.U8(proto.OpSum)
			s.out.Str(path)
			s.out.U64(off)
			s.out.U64(n)
			s.out.U32(blockSize)
		}, recv: func(s *Session) error {
			err := s.in.Status()
			if err != nil && !proto.IsRemote(err) {
				return err
			}
			var list []sum
			if err == nil {
				k, err := s.in.U32()
				if err != nil {
					return err
				}
				if k%sha256.Size != 0 || uint64(k) > (n/blockSize+1)*sha256.Size {
					return errors.New("bad checksum reply")
				}
				list = make([]sum, k/sha256.Size)
				for i := range list {
					if _, err := io.ReadFull(s.in.R, list[i][:]); err != nil {
						return err
					}
				}
			}
			got(off, list, err)
			return nil
		}})
	}
	return l
}

func matches(f io.ReaderAt, off, n uint64, remote []sum) bool {
	buf := make([]byte, blockSize)
	for i, want := range remote {
		at := uint64(i) * blockSize
		if at >= n {
			return false
		}
		b := buf[:min(blockSize, n-at)]
		if k, _ := f.ReadAt(b, int64(off+at)); k != len(b) || sha256.Sum256(b) != want {
			return false
		}
	}
	return uint64(len(remote)) == (n+blockSize-1)/blockSize
}

type cuts [][]proto.Piece

func (c cuts) all(yield func(proto.Piece) bool) {
	for _, l := range c {
		for _, p := range l {
			if !yield(p) {
				return
			}
		}
	}
}

func cutQueries(path string, size uint64, bits uint8) (cuts, []query) {
	out := make(cuts, (size+proto.CutRange-1)/proto.CutRange)
	l := make([]query, 0, len(out))
	for i := range out {
		off := uint64(i) * proto.CutRange
		n := min(proto.CutRange, size-off)
		l = append(l, query{cost: n, send: func(s *Session) {
			s.out.U8(proto.OpCut)
			s.out.Str(path)
			s.out.U64(off)
			s.out.U32(uint32(n))
			s.out.U8(bits)
		}, recv: func(s *Session) error {
			out[i] = nil
			err := s.in.Status()
			if proto.IsRemote(err) {
				return nil
			}
			if err != nil {
				return err
			}
			out[i], err = s.in.Pieces(off, n, bits)
			return err
		}})
	}
	return out, l
}

type cutter struct {
	wg    sync.WaitGroup
	slots chan []byte
	ctx   context.Context
	prog  *Progress
}

func newCutter(ctx context.Context, p *Progress) *cutter {
	c := &cutter{slots: make(chan []byte, max(2, runtime.GOMAXPROCS(0)-1)), ctx: ctx, prog: p}
	for range cap(c.slots) {
		c.slots <- nil
	}
	return c
}

func (c *cutter) cut(f io.ReaderAt, size uint64, bits uint8) cuts {
	out := make(cuts, (size+proto.CutRange-1)/proto.CutRange)
	c.prog.ToCheck.Add(int64(size))
	c.wg.Go(func() {
		for i := range out {
			buf := <-c.slots
			if c.ctx.Err() != nil {
				c.slots <- buf
				return
			}
			c.wg.Go(func() {
				if buf == nil {
					buf = make([]byte, 1<<20)
				}
				off := uint64(i) * proto.CutRange
				n := min(proto.CutRange, size-off)
				out[i], _ = proto.Cut(f, off, n, bits, buf)
				c.prog.Checked.Add(int64(n))
				c.slots <- buf
			})
		}
	})
	return out
}

func (c *cutter) wait() {
	c.wg.Wait()
	c.prog.ToCheck.Store(0)
	c.prog.Checked.Store(0)
}

type move struct {
	from, to uint64
	n        uint32
	sum      sum
}

func diff(size, chunk uint64, want, part, base cuts) (ops []op) {
	there := map[uint64]proto.Piece{}
	for p := range part.all {
		there[p.Off] = p
	}
	known := map[proto.Key]proto.Piece{}
	for p := range base.all {
		if _, ok := known[p.Key()]; !ok {
			known[p.Key()] = p
		}
	}
	var moves []move
	moved := uint32(0)
	flush := func() {
		if len(moves) > 0 {
			ops = append(ops, op{moves: moves})
			moves, moved = nil, 0
		}
	}
	lit := op{}
	missing := func(off uint64, n uint64) {
		for n > 0 {
			if lit.n > 0 && lit.off+uint64(lit.n) == off && uint64(lit.n) < chunk {
				k := min(n, chunk-uint64(lit.n))
				lit.n += uint32(k)
				off, n = off+k, n-k
				continue
			}
			if lit.n > 0 {
				ops = append(ops, lit)
			}
			lit = op{off: off}
			k := min(n, chunk)
			lit.n = uint32(k)
			off, n = off+k, n-k
		}
	}
	at := uint64(0)
	for p := range want.all {
		if p.Off != at {
			missing(at, p.Off-at)
		}
		at = p.Off + uint64(p.N)
		if q, ok := there[p.Off]; ok && q.N == p.N && q.Key() == p.Key() {
			continue
		}
		if q, ok := known[p.Key()]; ok && q.N == p.N {
			moves = append(moves, move{q.Off, p.Off, p.N, p.Sum})
			if moved += p.N; len(moves) == copyMoves || moved >= copyBytes {
				flush()
			}
			continue
		}
		missing(p.Off, uint64(p.N))
	}
	if at < size {
		missing(at, size-at)
	}
	flush()
	if lit.n > 0 || len(ops) == 0 {
		ops = append(ops, lit)
	}
	return ops
}

func digest(moves []move) []byte {
	h := sha256.New()
	for i := range moves {
		h.Write(moves[i].sum[:])
	}
	return h.Sum(nil)
}

func (c *Config) uploadBases(ctx context.Context, w *crew, o *Options, jobs []*fileJob, have map[string]proto.Entry, parts map[string]bool) error {
	var l []*fileJob
	var adopt []query
	for _, j := range jobs {
		e, exists := have[j.remote]
		if j.size <= uint64(c.Chunk) {
			continue
		}
		if exists && !e.IsDir && !o.Whole {
			j.old = min(e.Size, 4*j.size)
		}
		if parts[j.remote] {
			adopt = append(adopt, query{cost: 1 << 20, send: func(s *Session) { s.askBase(j.remote, j.part, j.mode) }, recv: j.adopted})
		}
		if j.old > 0 || parts[j.remote] || j.exists {
			l = append(l, j)
		}
	}
	for try := 0; len(adopt) > 0; try++ {
		if err := w.ask(ctx, adopt); err != nil {
			return err
		}
		var again []query
		for _, j := range l {
			if j.busy && try < 9 {
				again = append(again, query{cost: 1 << 20, send: func(s *Session) { s.askBase(j.remote, j.part, j.mode) }, recv: j.adopted})
			}
		}
		if adopt = again; len(adopt) > 0 {
			select {
			case <-time.After(2 * time.Second):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	cut := newCutter(ctx, o.Progress)
	defer cut.wait()
	var ask []query
	for _, j := range l {
		if j.base == 0 && j.old == 0 {
			continue
		}
		f, err := j.reader()
		if err != nil {
			continue
		}
		bits := proto.BitsFor(j.size)
		limit := j.size
		if j.old == 0 {
			limit = min(j.size, (j.base+proto.CutRange-1)/proto.CutRange*proto.CutRange)
		}
		var a, b []query
		j.partCuts, a = cutQueries(j.part, min(j.base, j.size), bits)
		j.oldCuts, b = cutQueries(j.remote, j.old, bits)
		ask = append(append(ask, a...), b...)
		j.want = cut.cut(f, limit, bits)
	}
	err := w.ask(ctx, ask)
	cut.wait()
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return err
	}
	for _, j := range l {
		if j.want != nil {
			j.ops = diff(j.size, uint64(c.Chunk), j.want, j.partCuts, j.oldCuts)
		}
		j.want, j.partCuts, j.oldCuts = nil, nil, nil
	}
	return nil
}

func (j *fileJob) adopted(s *Session) error {
	kind, size, err := s.readBase()
	if err != nil && !proto.IsRemote(err) {
		return err
	}
	j.busy = err == nil && kind == proto.BaseBusy
	if err == nil && kind == proto.BasePart {
		j.exists, j.base = true, size
		j.started.Store(true)
	}
	return nil
}

func (c *Config) downloadBases(ctx context.Context, w *crew, o *Options, jobs []*fileJob) error {
	var l []*fileJob
	dirs := map[string][]string{}
	cut := newCutter(ctx, o.Progress)
	defer cut.wait()
	var ask []query
	defer func() {
		for _, j := range l {
			if j.prev != nil {
				j.prev.Close()
			}
		}
	}()
	for _, j := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if j.size <= uint64(c.Chunk) {
			continue
		}
		dir := filepath.Dir(j.local)
		names, ok := dirs[dir]
		if !ok {
			items, _ := os.ReadDir(dir)
			for _, d := range items {
				if _, ok := partOf(d.Name()); ok {
					names = append(names, d.Name())
				}
			}
			dirs[dir] = names
		}
		bits := proto.BitsFor(j.size)
		if f := adoptLocal(j, dir, names); f != nil {
			j.f, j.exists = f, true
			j.started.Store(true)
			if fi, err := f.Stat(); err == nil {
				j.base = min(uint64(proto.DataEnd(f, fi.Size())), j.size)
				j.partCuts = cut.cut(f, j.base, bits)
			}
		}
		if !o.Whole {
			if f, err := os.Open(j.local); err == nil {
				if fi, err := f.Stat(); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
					j.prev, j.old = f, min(uint64(fi.Size()), 4*j.size)
					j.oldCuts = cut.cut(f, j.old, bits)
				} else {
					f.Close()
				}
			}
		}
		if j.base == 0 && j.old == 0 {
			continue
		}
		l = append(l, j)
		limit := min(j.size, 2*max(j.base, j.old)+4*proto.CutRange)
		if j.old == 0 {
			limit = min(j.size, (j.base+proto.CutRange-1)/proto.CutRange*proto.CutRange)
		}
		var q []query
		j.want, q = cutQueries(j.remote, limit, bits)
		ask = append(ask, q...)
	}
	err := w.ask(ctx, ask)
	cut.wait()
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return err
	}
	for _, j := range l {
		if err := j.assemble(ctx, uint64(c.Chunk)); err != nil {
			return err
		}
	}
	return nil
}

func (j *fileJob) assemble(ctx context.Context, chunk uint64) error {
	ops := diff(j.size, chunk, j.want, j.partCuts, j.oldCuts)
	j.want, j.partCuts, j.oldCuts = nil, nil, nil
	buf := make([]byte, 4<<proto.MaxBits)
	keep := ops[:0:0]
	for _, x := range ops {
		if x.moves == nil {
			keep = append(keep, x)
			continue
		}
		if j.f == nil {
			f, err := createPart(j.part)
			if err != nil {
				return nil
			}
			j.f = f
			j.started.Store(true)
		}
		for _, m := range x.moves {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			b := buf[:m.n]
			_, err := io.ReadFull(io.NewSectionReader(j.prev, int64(m.from), int64(m.n)), b)
			if h := sha256.Sum256(b); err == nil && bytes.Equal(h[:proto.SumSize], m.sum[:proto.SumSize]) {
				if _, err = j.f.WriteAt(b, int64(m.to)); err == nil {
					continue
				}
			}
			keep = append(keep, op{off: m.to, n: m.n})
		}
	}
	if len(keep) == 0 {
		keep = append(keep, op{})
	}
	j.ops = keep
	return nil
}

func adoptLocal(j *fileJob, dir string, names []string) *os.File {
	var best os.FileInfo
	for _, n := range names {
		if base, _ := partOf(n); base != filepath.Base(j.local) {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(dir, n)); err == nil && fi.Mode().IsRegular() && (best == nil || fi.ModTime().After(best.ModTime())) {
			best = fi
		}
	}
	if best == nil {
		return nil
	}
	return claimPart(filepath.Join(dir, best.Name()), j.part)
}
