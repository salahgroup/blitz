package proto

import (
	"bytes"
	"errors"
	"io"
	"sync"

	"github.com/klauspost/compress/zstd"
)

var ErrPacked = errors.New("damaged compressed data")

const sample = 32 << 10

var (
	zipper = sync.OnceValue(func() *zstd.Encoder {
		e, _ := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest), zstd.WithEncoderCRC(false),
			zstd.WithWindowSize(1<<20), zstd.WithLowerEncoderMem(true))
		return e
	})
	unzipper = sync.OnceValue(func() *zstd.Decoder {
		d, _ := zstd.NewReader(nil, zstd.WithDecoderConcurrency(0), zstd.WithDecoderMaxMemory(MaxChunk),
			zstd.WithDecodeAllCapLimit(true), zstd.WithDecoderLowmem(true))
		return d
	})
	blobs = sync.Pool{New: func() any { b := make([]byte, 0, 1<<20); return &b }}
)

func (x *Writer) Pack(b []byte) {
	bp := blobs.Get().(*[]byte)
	defer blobs.Put(bp)
	out := b
	if len(b) > 128 {
		worth := len(b) <= 4*sample
		if !worth {
			*bp = zipper().EncodeAll(b[len(b)/2:][:sample], (*bp)[:0])
			worth = len(*bp) < sample*9/10
		}
		if worth {
			*bp = zipper().EncodeAll(b, (*bp)[:0])
			if len(*bp) < len(b)*19/20 {
				out = *bp
			}
		}
	}
	x.Blob(out)
}

func (x *Reader) Unpack(dst []byte) error {
	n, err := x.U32()
	if err != nil {
		return err
	}
	if int64(n) > int64(len(dst)) {
		return ErrPacked
	}
	if int(n) == len(dst) {
		_, err := io.ReadFull(x.R, dst)
		return err
	}
	bp := blobs.Get().(*[]byte)
	defer blobs.Put(bp)
	if cap(*bp) < int(n) {
		*bp = make([]byte, n)
	}
	src := (*bp)[:n]
	if _, err := io.ReadFull(x.R, src); err != nil {
		return err
	}
	got, err := unzipper().DecodeAll(src, dst[:0:len(dst)])
	if err != nil || len(got) != len(dst) {
		return ErrPacked
	}
	return nil
}

func DataEnd(f io.ReaderAt, size int64) int64 {
	buf, zero := make([]byte, 1<<20), make([]byte, 1<<20)
	for size > 0 {
		n := min(int64(len(buf)), size)
		if k, err := f.ReadAt(buf[:n], size-n); int64(k) < n && err != nil {
			return size
		}
		if !bytes.Equal(buf[:n], zero[:n]) {
			return size
		}
		size -= n
	}
	return 0
}
