package server

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"time"
)

var (
	errNotRegular = errors.New("not a regular file")
	errTampered   = errors.New("the temporary file was replaced by another program")
)

func openRegular(full string, flag int, perm fs.FileMode) (*os.File, error) {
	part := isPart(full)
	if part || held(full) {
		flag |= noFollow
	}
	f, err := os.OpenFile(full, flag|noBlock, perm)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = errNotRegular
	}
	if err == nil && part && hardLinks(fi) > 1 {
		err = errTampered
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func openForMeta(full string) (*os.File, error) {
	if isPart(full) {
		return openRegular(full, os.O_WRONLY, 0)
	}
	fi, err := os.Lstat(full)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() && !fi.Mode().IsRegular() {
		return nil, errNotRegular
	}
	return os.OpenFile(full, os.O_RDONLY|noFollow|noBlock, 0)
}

func setMeta(full string, mode uint32, t time.Time) error {
	chmod := runtime.GOOS != "windows" && mode != 0
	if held(full) || isPart(full) && hasNoFollow {
		f, err := openForMeta(full)
		if err == nil {
			defer f.Close()
			if err := setTimes(f, t); err != nil {
				return err
			}
			if chmod {
				return f.Chmod(fs.FileMode(mode).Perm())
			}
			return nil
		}
		if !errors.Is(err, fs.ErrPermission) || os.Geteuid() == 0 {
			return err
		}
	}
	if chmod {
		if err := os.Chmod(full, fs.FileMode(mode).Perm()); err != nil {
			return err
		}
	}
	return os.Chtimes(full, t, t)
}
