package proto

import (
	"crypto/sha256"
	"encoding/binary"
	"io"
)

const (
	MinBits  = 12
	MaxBits  = 16
	CutRange = 8 << 20
	SumSize  = 20
)

type Piece struct {
	Off uint64
	N   uint32
	Sum [sha256.Size]byte
}

type Key [SumSize]byte

func (p *Piece) Key() Key { return Key(p.Sum[:SumSize]) }

var gear = func() (g [256]uint64) {
	for i := range g {
		h := sha256.Sum256([]byte{'b', 'l', 'i', 't', 'z', byte(i)})
		g[i] = binary.BigEndian.Uint64(h[:])
	}
	return
}()

func BitsFor(size uint64) uint8 {
	bits := uint8(MinBits)
	for size > 32768<<bits && bits < MaxBits {
		bits++
	}
	return bits
}

func boundary(b []byte, bits uint8) int {
	low, high := 1<<bits>>2, min(len(b), 1<<bits<<2)
	if high <= low {
		return high
	}
	mask := (uint64(1)<<bits - 1) << (64 - bits)
	h := uint64(0)
	for _, c := range b[low-64 : low] {
		h = h<<1 + gear[c]
	}
	for i, c := range b[low:high] {
		h = h<<1 + gear[c]
		if h&mask == 0 {
			return low + i + 1
		}
	}
	return high
}

func Cut(f io.ReaderAt, off, n uint64, bits uint8, buf []byte) ([]Piece, error) {
	list := make([]Piece, 0, n>>bits+n>>(bits+1)+1)
	have := buf[:0]
	next, end := off, off+n
	for {
		if room := min(uint64(cap(buf)-len(have)), end-next); room > 0 {
			k, err := f.ReadAt(buf[len(have):len(have)+int(room)], int64(next))
			have = buf[:len(have)+k]
			next += uint64(k)
			if err == io.EOF {
				end = next
			} else if err != nil {
				return nil, err
			}
		}
		if len(have) == 0 {
			return list, nil
		}
		at := 0
		for at < len(have) && (next == end || len(have)-at >= 4<<bits) {
			k := boundary(have[at:], bits)
			list = append(list, Piece{off, uint32(k), sha256.Sum256(have[at : at+k])})
			off += uint64(k)
			at += k
		}
		have = buf[:copy(buf, have[at:])]
	}
}

func (x *Writer) Pieces(l []Piece) {
	x.U32(uint32(len(l)))
	for i := range l {
		x.U32(l[i].N)
		x.W.Write(l[i].Sum[:SumSize])
	}
}

func (x *Reader) Pieces(off, n uint64, bits uint8) ([]Piece, error) {
	k, err := x.U32()
	if err != nil {
		return nil, err
	}
	if uint64(k) > n>>(bits-2)+1 {
		return nil, ErrTooLong
	}
	l := make([]Piece, k)
	end := off + n
	for i := range l {
		if l[i].N, err = x.U32(); err != nil {
			return nil, err
		}
		l[i].Off = off
		if off += uint64(l[i].N); l[i].N == 0 || off > end {
			return nil, ErrTooLong
		}
		if _, err := io.ReadFull(x.R, l[i].Sum[:SumSize]); err != nil {
			return nil, err
		}
	}
	return l, nil
}
