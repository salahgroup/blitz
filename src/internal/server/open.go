package server

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

var (
	errNotRegular = errors.New("not a regular file")
	errTampered   = errors.New("the temporary file was replaced by another program")
)

type fileID struct{ dev, ino uint64 }

type register struct {
	mu  sync.Mutex
	ids map[fileID]time.Time
}

const maxMade = 200000

var made register

func (r *register) add(id fileID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ids == nil {
		r.ids = map[fileID]time.Time{}
	}
	if len(r.ids) >= maxMade {
		for k := range r.ids {
			delete(r.ids, k)
			break
		}
	}
	r.ids[id] = time.Now()
}

func (r *register) has(id fileID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.ids[id]
	return ok
}

func (r *register) drop(p string) {
	if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() {
		r.mu.Lock()
		delete(r.ids, idOf(fi))
		r.mu.Unlock()
	}
}

func trusted(full string, fi fs.FileInfo) bool {
	return !hasNoFollow || made.has(idOf(fi)) || privateDir(filepath.Dir(full))
}

func openRegular(full string, flag int, perm fs.FileMode) (*os.File, error) {
	part := isPart(full)
	if part || held(full) {
		flag |= noFollow
	}
	fresh := false
	var f *os.File
	var err error
	if part && flag&os.O_CREATE != 0 {
		f, err = os.OpenFile(full, flag|os.O_EXCL|noBlock, perm)
		fresh = err == nil
		if errors.Is(err, fs.ErrExist) {
			f, err = os.OpenFile(full, flag&^os.O_CREATE|noBlock, 0)
		}
	} else {
		f, err = os.OpenFile(full, flag|noBlock, perm)
	}
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = errNotRegular
	}
	if err == nil && fresh {
		made.add(idOf(fi))
	}
	if err == nil && part && (hardLinks(fi) > 1 || !fresh && !trusted(full, fi)) {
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
