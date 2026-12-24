//go:build !windows

package client

import (
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func lockPart(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

func createPart(p string) (*os.File, error) {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err == nil {
		lockPart(f)
	}
	return f, err
}

func stampPart(f *os.File, at time.Time) {
	tv := syscall.NsecToTimeval(at.UnixNano())
	syscall.Futimes(int(f.Fd()), []syscall.Timeval{tv, tv})
}

func ownFolder(dir string) bool {
	fi, err := os.Stat(dir)
	if err != nil || fi.Mode().Perm()&0o022 != 0 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid()
}

func claimPart(from, to string) *os.File {
	if !ownFolder(filepath.Dir(from)) {
		return nil
	}
	f, err := os.OpenFile(from, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	fi, err := f.Stat()
	if err == nil {
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || !fi.Mode().IsRegular() || st.Nlink != 1 || int(st.Uid) != os.Geteuid() {
			err = os.ErrInvalid
		}
	}
	if err == nil {
		err = lockPart(f)
	}
	if err == nil {
		if now, e := os.Lstat(from); e != nil || !os.SameFile(now, fi) {
			err = os.ErrInvalid
		}
	}
	if err == nil {
		f.Chmod(0o600)
		err = os.Rename(from, to)
	}
	if err != nil {
		f.Close()
		return nil
	}
	return f
}
