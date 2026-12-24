package server

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const heldPrefix = "/proc/self/fd/"

type spot struct {
	path, dir     string
	real, dirReal string
	release       func()
}

func held(p string) bool { return strings.HasPrefix(p, heldPrefix) }

func (p spot) close() {
	if p.release != nil {
		p.release()
	}
}

func (p spot) fix(err error) error {
	show := func(s string) string {
		if held(p.dir) && strings.HasPrefix(s, p.dir+"/") {
			return filepath.Join(p.dirReal, s[len(p.dir):])
		}
		return s
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		pe.Path = show(pe.Path)
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		le.Old, le.New = show(le.Old), show(le.New)
	}
	return err
}

func isLink(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode()&fs.ModeSymlink != 0
}

func plainSpot(full string, create, follow bool) (spot, error) {
	if create {
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return spot{}, err
		}
	}
	if follow && isLink(full) {
		if r, err := filepath.EvalSymlinks(full); err == nil {
			full = r
		}
	}
	dir := filepath.Dir(full)
	p := spot{path: full, dir: dir, real: full, dirReal: dir}
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		p.dirReal, p.real = r, filepath.Join(r, filepath.Base(full))
	}
	return p, nil
}
