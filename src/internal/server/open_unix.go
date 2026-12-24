//go:build !windows

package server

import (
	"io/fs"
	"os"
	"syscall"
	"time"
)

const (
	hasNoFollow = true
	noFollow    = syscall.O_NOFOLLOW
	noBlock     = syscall.O_NONBLOCK
)

func hardLinks(fi fs.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 1
}

func setTimes(f *os.File, t time.Time) error {
	tv := syscall.NsecToTimeval(t.UnixNano())
	return syscall.Futimes(int(f.Fd()), []syscall.Timeval{tv, tv})
}
