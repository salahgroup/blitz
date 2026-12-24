package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"blitz/internal/proto"
)

const partIdle = 15 * time.Second

var errBaseChanged = errors.New("the previous file changed during the transfer")

var partID = regexp.MustCompile(`^[0-9a-f]{16}(-kept)?$`)

func (s *Server) sum(in *proto.Reader, out *proto.Writer) error {
	p, err := in.Str()
	if err != nil {
		return err
	}
	off, err := in.U64()
	if err != nil {
		return err
	}
	n, err := in.U64()
	if err != nil {
		return err
	}
	block, err := in.U32()
	if err != nil {
		return err
	}
	if block < proto.MinBlock || block > proto.MaxChunk || n > uint64(block)*proto.MaxSums {
		return fail(out, errors.New("bad checksum request"))
	}
	f, err := openRegular(s.resolve(p), os.O_RDONLY, 0)
	if err != nil {
		return fail(out, err)
	}
	defer f.Close()
	bp := s.pool.Get().(*[]byte)
	defer s.pool.Put(bp)
	if cap(*bp) < int(block) {
		*bp = make([]byte, block)
	}
	var sums []byte
	for end := off + n; off < end; off += uint64(block) {
		buf := (*bp)[:min(uint64(block), end-off)]
		got, err := f.ReadAt(buf, int64(off))
		if err != nil && err != io.EOF {
			return fail(out, err)
		}
		if got > 0 {
			h := sha256.Sum256(buf[:got])
			sums = append(sums, h[:]...)
		}
		if got < len(buf) {
			break
		}
	}
	out.U8(proto.StatusOK)
	out.Blob(sums)
	return nil
}

func (s *Server) base(in *proto.Reader, out *proto.Writer) error {
	target, err := in.Str()
	if err != nil {
		return err
	}
	part, err := in.Str()
	if err != nil {
		return err
	}
	mode, err := in.U32()
	if err != nil {
		return err
	}
	full, dst := s.resolve(target), s.resolve(part)
	if !isPart(dst) || filepath.Dir(full) != filepath.Dir(dst) {
		return fail(out, errors.New("bad temporary name"))
	}
	kind, err := s.adopt(full, dst)
	size := int64(0)
	if err == nil && kind == proto.BasePart {
		if mode != 0 {
			err = s.meta(dst, mode, time.Now())
		}
		if err == nil {
			size, err = partSize(dst)
		}
	}
	if err != nil {
		return fail(out, err)
	}
	out.U8(proto.StatusOK)
	out.U8(byte(kind))
	out.U64(uint64(size))
	return nil
}

func (s *Server) cut(in *proto.Reader, out *proto.Writer) error {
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
	bits, err := in.U8()
	if err != nil {
		return err
	}
	if n > proto.CutRange || bits < proto.MinBits || bits > proto.MaxBits || off > 1<<62 {
		return fail(out, errors.New("bad checksum request"))
	}
	f, err := openRegular(s.resolve(p), os.O_RDONLY, 0)
	if err != nil {
		return fail(out, err)
	}
	defer f.Close()
	bp := s.pool.Get().(*[]byte)
	defer s.pool.Put(bp)
	l, err := proto.Cut(f, off, uint64(n), bits, (*bp)[:1<<20])
	if err != nil {
		return fail(out, err)
	}
	out.U8(proto.StatusOK)
	out.Pieces(l)
	return nil
}

type move struct {
	from, to uint64
	n        uint32
}

const (
	maxMoves = 16384
	maxPiece = 4 << proto.MaxBits
)

func (s *Server) copy(in *proto.Reader, out *proto.Writer) error {
	src, err := in.Str()
	if err != nil {
		return err
	}
	part, err := in.Str()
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
	flags, err := in.U8()
	if err != nil {
		return err
	}
	count, err := in.U32()
	if err != nil {
		return err
	}
	if count > maxMoves {
		return errors.New("copy too large")
	}
	var moves []move
	for range count {
		var m move
		if m.from, err = in.U64(); err != nil {
			return err
		}
		if m.to, err = in.U64(); err != nil {
			return err
		}
		k, err := in.U32()
		if err != nil {
			return err
		}
		if k > maxMoves || len(moves)+int(k) > maxMoves {
			return errors.New("copy too large")
		}
		for range k {
			if m.n, err = in.U32(); err != nil {
				return err
			}
			if m.n > maxPiece {
				return errors.New("copy too large")
			}
			moves = append(moves, m)
			m.from += uint64(m.n)
			m.to += uint64(m.n)
		}
	}
	want := make([]byte, sha256.Size)
	if _, err := io.ReadFull(in.R, want); err != nil {
		return err
	}
	full, dst := s.resolve(src), s.resolve(part)
	if !isPart(dst) || filepath.Dir(full) != filepath.Dir(dst) {
		return fail(out, errors.New("bad temporary name"))
	}
	if err := s.parts.write(dst, func() error { return s.copyPieces(full, dst, total, mode, flags, moves, want) }); err != nil {
		return fail(out, err)
	}
	out.U8(proto.StatusOK)
	return nil
}

func (s *Server) copyPieces(full, dst string, total uint64, mode uint32, flags byte, moves []move, want []byte) error {
	from, err := findSpot(full, false, true)
	if err != nil {
		return err
	}
	defer from.close()
	r, err := openRegular(from.path, os.O_RDONLY, 0)
	if err != nil {
		return from.fix(err)
	}
	defer r.Close()
	to, err := findSpot(dst, true, false)
	if err != nil {
		return err
	}
	defer to.close()
	w, err := openPart(to.path, total, mode, flags)
	if err != nil {
		return to.fix(err)
	}
	defer w.Close()
	bp := s.pool.Get().(*[]byte)
	defer s.pool.Put(bp)
	all := sha256.New()
	for _, m := range moves {
		b := (*bp)[:m.n]
		if _, err := io.ReadFull(io.NewSectionReader(r, int64(m.from), int64(m.n)), b); err != nil {
			return errBaseChanged
		}
		h := sha256.Sum256(b)
		all.Write(h[:])
		if _, err := w.WriteAt(b, int64(m.to)); err != nil {
			return to.fix(err)
		}
	}
	if subtle.ConstantTimeCompare(all.Sum(nil), want) != 1 {
		return errBaseChanged
	}
	return w.Close()
}

func partSize(part string) (int64, error) {
	at, err := findSpot(part, false, false)
	if err != nil {
		return 0, err
	}
	defer at.close()
	f, err := openRegular(at.path, os.O_RDONLY, 0)
	if err != nil {
		return 0, at.fix(err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return proto.DataEnd(f, fi.Size()), nil
}

func (s *Server) adopt(full, dst string) (int, error) {
	at, err := findSpot(dst, false, false)
	if errors.Is(err, fs.ErrNotExist) {
		return proto.BaseNone, nil
	}
	if err != nil {
		return 0, err
	}
	defer at.close()
	if fi, err := os.Lstat(at.path); err == nil && fi.Mode().IsRegular() && mine(fi) && hardLinks(fi) == 1 && trusted(at.path, fi) {
		return proto.BasePart, nil
	}
	items, err := os.ReadDir(at.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return proto.BaseNone, nil
	}
	if err != nil {
		return 0, at.fix(err)
	}
	type found struct {
		name string
		at   time.Time
	}
	var best found
	var old []string
	busy := false
	for _, d := range items {
		id, named := strings.CutPrefix(d.Name(), "."+filepath.Base(full)+".")
		id, part := strings.CutSuffix(id, proto.PartSuffix)
		if !named || !part || !partID.MatchString(id) {
			continue
		}
		fi, err := d.Info()
		if err != nil || !fi.Mode().IsRegular() || !mine(fi) || hardLinks(fi) > 1 || !trusted(at.path, fi) {
			continue
		}
		if !strings.HasSuffix(id, "-kept") && time.Since(fi.ModTime()) < partIdle {
			busy = true
			continue
		}
		if best.name == "" || fi.ModTime().After(best.at) {
			if best.name != "" {
				old = append(old, best.name)
			}
			best = found{d.Name(), fi.ModTime()}
		} else {
			old = append(old, d.Name())
		}
	}
	dir := filepath.Dir(full)
	for _, n := range old {
		s.parts.abandon(filepath.Join(dir, n), func() error { return os.Remove(filepath.Join(at.dir, n)) })
	}
	if best.name == "" {
		if busy {
			return proto.BaseBusy, nil
		}
		return proto.BaseNone, nil
	}
	err = s.parts.abandon(filepath.Join(dir, best.name), func() error {
		if _, err := os.Lstat(at.path); err == nil {
			return fs.ErrExist
		}
		return os.Rename(filepath.Join(at.dir, best.name), at.path)
	})
	if err != nil {
		return proto.BaseNone, nil
	}
	now := time.Now()
	return proto.BasePart, at.fix(setMeta(at.path, 0, now))
}

func (s *Server) keep(full string) error {
	if !isPart(full) {
		return errors.New("bad temporary name")
	}
	at, err := findSpot(full, false, false)
	if err != nil {
		return err
	}
	defer at.close()
	return at.fix(s.parts.abandon(full, func() error {
		return os.Rename(at.path, strings.TrimSuffix(at.path, proto.PartSuffix)+"-kept"+proto.PartSuffix)
	}))
}
