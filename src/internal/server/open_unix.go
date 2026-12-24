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

func idOf(fi fs.FileInfo) fileID {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return fileID{uint64(st.Dev), uint64(st.Ino)}
	}
	return fileID{}
}

func privateDir(dir string) bool {
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir() && mine(fi) && fi.Mode().Perm()&0o022 == 0
}
