package server

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func (s *Server) home() string {
	dir := ""
	if u, err := user.Current(); err == nil {
		dir = u.HomeDir
	}
	rel, err := filepath.Rel(s.root, dir)
	if fi, serr := os.Stat(dir); err != nil || serr != nil || !fi.IsDir() || !filepath.IsLocal(rel) || rel == "." {
		return "/"
	}
	return "/" + filepath.ToSlash(rel)
}

var vital = strings.Fields("/bin /boot /dev /etc /home /lib /lib32 /lib64 /proc /root /run /sbin /sys /usr /usr/bin /usr/lib /usr/lib64 /usr/sbin /var /var/lib")

func (s *Server) isVital(full string) bool {
	at, err := findSpot(full, false, false)
	if err != nil {
		at.real = full
	}
	defer at.close()
	return s.protects(full, at)
}

func (s *Server) protects(full string, at spot) bool {
	root := s.root
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	return full == s.root || at.real == root || slices.Contains(vital, full) || slices.Contains(vital, at.real)
}

func isVirtual(full string) bool {
	return full == "/proc" || full == "/sys" || full == "/dev"
}

func makeDir(full string, mode fs.FileMode) error {
	at, err := findSpot(full, true, true)
	if err != nil {
		return err
	}
	defer at.close()
	err = os.Mkdir(at.path, mode)
	if errors.Is(err, fs.ErrExist) {
		if fi, serr := os.Stat(at.path); serr == nil && fi.IsDir() {
			return nil
		}
	}
	return at.fix(err)
}

func (s *Server) meta(full string, mode uint32, t time.Time) error {
	at, err := findSpot(full, false, !isPart(full))
	if err != nil {
		return err
	}
	defer at.close()
	if mode != 0 && s.protects(full, at) {
		return errVital
	}
	return at.fix(setMeta(at.path, mode, t))
}

func (s *Server) remove(full string, all bool) error {
	at, err := findSpot(full, false, false)
	if err != nil {
		if all && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer at.close()
	if s.protects(full, at) {
		return errVital
	}
	if all {
		return at.fix(os.RemoveAll(at.path))
	}
	if isPart(full) {
		return at.fix(s.parts.abandon(full, func() error { made.drop(at.path); return os.Remove(at.path) }))
	}
	return at.fix(os.Remove(at.path))
}

func (s *Server) move(a, b string) error {
	if !isPart(a) {
		return s.rename(a, b)
	}
	return s.parts.commit(a, func() error { return s.rename(a, b) })
}

func (s *Server) rename(a, b string) error {
	from, err := findSpot(a, false, false)
	if err != nil {
		return err
	}
	defer from.close()
	to, err := findSpot(b, true, false)
	if err != nil {
		return err
	}
	defer to.close()
	if s.protects(a, from) || s.protects(b, to) {
		return errVital
	}
	if !isPart(a) {
		return from.fix(to.fix(os.Rename(from.path, to.path)))
	}
	if isLink(to.path) {
		target, err := findSpot(b, false, true)
		if err == nil {
			defer target.close()
			if s.protects(b, target) {
				err = errVital
			} else if _, serr := os.Lstat(target.path); serr == nil {
				to = target
			}
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			os.Remove(from.path)
			return err
		}
	}
	src := from.path
	if from.dirReal != to.dirReal {
		src = filepath.Join(to.dir, filepath.Base(a))
		err := copyFile(from.path, src)
		os.Remove(from.path)
		if err != nil {
			os.Remove(src)
			return from.fix(to.fix(err))
		}
	}
	err = keepOwner(src, to.path)
	if err == nil {
		made.drop(src)
		err = os.Rename(src, to.path)
	}
	if err != nil {
		os.Remove(src)
	}
	return from.fix(to.fix(err))
}

func copyFile(from, to string) error {
	in, err := openRegular(from, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if is, err := out.Stat(); err == nil {
		made.add(idOf(is))
	}
	if _, err = io.Copy(out, in); err == nil {
		err = out.Chmod(fi.Mode().Perm())
	}
	if err == nil && hasNoFollow {
		err = setTimes(out, fi.ModTime())
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && !hasNoFollow {
		err = os.Chtimes(to, fi.ModTime(), fi.ModTime())
	}
	return err
}
