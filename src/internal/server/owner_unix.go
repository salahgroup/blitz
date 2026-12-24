//go:build !windows

package server

import (
	"os"
	"syscall"
)

func keepOwner(a, b string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	fi, err := os.Lstat(b)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	f, err := openRegular(a, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Chown(int(st.Uid), int(st.Gid))
}

func mine(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid()
}
