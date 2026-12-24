package proto

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode"
)

const (
	Magic = "BLZ1"

	OpTree  = 1
	OpRead  = 2
	OpWrite = 3
	OpMkdir = 4
	OpMeta  = 5
	OpExec  = 6
	OpList  = 7
	OpStat  = 8
	OpRm    = 9
	OpMv    = 10
	OpHome  = 11

	OpFeatures = 12
	OpSum      = 13
	OpBase     = 14
	OpKeep     = 15
	OpReadZ    = 16
	OpWriteZ   = 17
	OpInfo     = 18
	OpUpgrade  = 19
	OpCut      = 20
	OpCopy     = 21

	PartExists = 1

	FeatResume = 1
	FeatInfo   = 2

	BaseNone   = 0
	BasePart   = 1
	BaseBusy   = 2

	MinBlock = 4 << 10
	MaxSums  = 8192

	PartSuffix = ".blitz-part"

	NoResize = ^uint64(0)

	ExecEnd  = 0
	ExecData = 1

	StatusOK  = 0
	StatusErr = 1

	DefaultPort = 7777
	MaxChunk    = 64 << 20

	maxList   = 1 << 30
	entryCost = 64

	maxMessage = 1024
)

type Entry struct {
	Rel   string
	Size  uint64
	Mode  uint32
	Mtime int64
	IsDir bool
}

type Writer struct {
	W *bufio.Writer
	b [8]byte
}

func (x *Writer) U8(v byte) { x.W.WriteByte(v) }
func (x *Writer) U16(v uint16) {
	binary.BigEndian.PutUint16(x.b[:], v)
	x.W.Write(x.b[:2])
}
func (x *Writer) U32(v uint32) {
	binary.BigEndian.PutUint32(x.b[:], v)
	x.W.Write(x.b[:4])
}
func (x *Writer) U64(v uint64) {
	binary.BigEndian.PutUint64(x.b[:], v)
	x.W.Write(x.b[:8])
}
func (x *Writer) Str(s string) {
	s = s[:min(len(s), math.MaxUint16)]
	x.U16(uint16(len(s)))
	x.W.WriteString(s)
}
func (x *Writer) Blob(p []byte) {
	x.U32(uint32(len(p)))
	x.W.Write(p)
}

type Reader struct {
	R *bufio.Reader
	b [8]byte
}

func (x *Reader) U8() (byte, error) { return x.R.ReadByte() }
func (x *Reader) U16() (uint16, error) {
	if _, err := io.ReadFull(x.R, x.b[:2]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(x.b[:2]), nil
}
func (x *Reader) U32() (uint32, error) {
	if _, err := io.ReadFull(x.R, x.b[:4]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(x.b[:4]), nil
}
func (x *Reader) U64() (uint64, error) {
	if _, err := io.ReadFull(x.R, x.b[:8]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint64(x.b[:8]), nil
}
func (x *Reader) Str() (string, error) {
	n, err := x.U16()
	if err != nil {
		return "", err
	}
	p := make([]byte, n)
	_, err = io.ReadFull(x.R, p)
	return string(p), err
}

func (x *Reader) Status() error {
	s, err := x.U8()
	if err != nil {
		return err
	}
	if s == StatusOK {
		return nil
	}
	msg, err := x.Str()
	if err != nil {
		return err
	}
	return &RemoteError{Msg: strings.Clone(msg[:min(len(msg), maxMessage)])}
}

func BadWindowsName(rel string) bool {
	for _, part := range strings.Split(rel, "/") {
		if part != "" && part != "." && strings.TrimRight(part, ". ") != part {
			return true
		}
	}
	return false
}

func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != ' ' && !unicode.IsPrint(r) {
			return unicode.ReplacementChar
		}
		return r
	}, s)
}

func HumanBytes(n float64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	i := 0
	for n >= 1024 && i < len(units)-1 {
		n /= 1024
		i++
	}
	return fmt.Sprintf("%.1f %s", n, units[i])
}

type RemoteError struct{ Msg string }

func (e *RemoteError) Error() string { return "remote: " + e.Msg }

func IsRemote(err error) bool {
	var r *RemoteError
	return errors.As(err, &r)
}

var ErrTooLong = errors.New("the server sent an endless list")

func (x *Reader) Entries() ([]Entry, error) { return x.entries(maxList) }

func (x *Reader) entries(room int) ([]Entry, error) {
	n, err := x.U32()
	if err != nil {
		return nil, err
	}
	list := make([]Entry, 0, min(n, 1024))
	for i := uint32(0); i < n; i++ {
		var e Entry
		if e.Rel, err = x.Str(); err != nil {
			return nil, err
		}
		if e.Size, err = x.U64(); err != nil {
			return nil, err
		}
		if e.Mode, err = x.U32(); err != nil {
			return nil, err
		}
		mt, err := x.U64()
		if err != nil {
			return nil, err
		}
		e.Mtime = int64(mt)
		d, err := x.U8()
		if err != nil {
			return nil, err
		}
		e.IsDir = d == 1
		if room -= len(e.Rel) + entryCost; room < 0 {
			return nil, ErrTooLong
		}
		list = append(list, e)
	}
	return list, nil
}
