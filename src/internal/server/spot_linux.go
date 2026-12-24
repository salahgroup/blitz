package server

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	maxLinks = 40
	openPath = unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC
)

var errForeignLink = errors.New("a link placed by another user leads to files that are not theirs")

type claim struct {
	owner uint32
	left  int
}

func steps(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == '/' })
}

func readLink(fd int) (string, error) {
	b := make([]byte, unix.PathMax)
	n, err := unix.Readlinkat(fd, "", b)
	if err != nil {
		return "", err
	}
	return string(b[:n]), nil
}

func findSpot(full string, create, follow bool) (spot, error) {
	if os.Geteuid() != 0 {
		return plainSpot(full, create, follow)
	}
	dir, base, err := walk(full, create, follow)
	if err != nil {
		if errors.Is(err, errForeignLink) {
			return spot{}, err
		}
		return spot{}, &fs.PathError{Op: "open", Path: full, Err: err}
	}
	p := spot{dir: heldPrefix + strconv.Itoa(dir), release: func() { unix.Close(dir) }}
	if p.dirReal, err = os.Readlink(p.dir); err != nil {
		p.close()
		return spot{}, err
	}
	p.path, p.real = p.dir+"/"+base, filepath.Join(p.dirReal, base)
	return p, nil
}

func walk(full string, create, follow bool) (dir int, base string, err error) {
	cur, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, "", err
	}
	defer func() {
		if err != nil {
			unix.Close(cur)
		}
	}()
	var claims []claim
	settle := func(fd, left int) error {
		for len(claims) > 0 && claims[len(claims)-1].left == left {
			var st unix.Stat_t
			if err := unix.Fstat(fd, &st); err != nil {
				return err
			}
			if st.Uid != claims[len(claims)-1].owner {
				return errForeignLink
			}
			claims = claims[:len(claims)-1]
		}
		return nil
	}
	rest, links := steps(full), 0
	for {
		if err := settle(cur, len(rest)); err != nil {
			return cur, "", err
		}
		if len(rest) == 0 {
			return cur, ".", nil
		}
		name, last := rest[0], len(rest) == 1
		if name == "." {
			rest = rest[1:]
			continue
		}
		if last && !follow && name != ".." {
			return cur, name, nil
		}
		fd, err := unix.Openat(cur, name, openPath, 0)
		if err == unix.ENOENT && (last || create) {
			if len(claims) > 0 {
				return cur, "", errForeignLink
			}
			if last {
				return cur, name, nil
			}
			if err := unix.Mkdirat(cur, name, 0o755); err != nil && err != unix.EEXIST {
				return cur, "", err
			}
			fd, err = unix.Openat(cur, name, openPath, 0)
		}
		if err != nil {
			return cur, "", err
		}
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			unix.Close(fd)
			return cur, "", err
		}
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFLNK:
			to, err := readLink(fd)
			unix.Close(fd)
			if links++; err == nil && links > maxLinks {
				err = unix.ELOOP
			}
			if err != nil {
				return cur, "", err
			}
			rest = rest[1:]
			if st.Uid != 0 {
				claims = append(claims, claim{st.Uid, len(rest)})
			}
			if path.IsAbs(to) {
				top, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
				if err != nil {
					return cur, "", err
				}
				unix.Close(cur)
				cur = top
			}
			rest = append(steps(to), rest...)
		case unix.S_IFDIR:
			if last && name != ".." {
				err := settle(fd, 0)
				unix.Close(fd)
				return cur, name, err
			}
			unix.Close(cur)
			cur, rest = fd, rest[1:]
		default:
			err := error(unix.ENOTDIR)
			if last {
				err = settle(fd, 0)
			}
			unix.Close(fd)
			return cur, name, err
		}
	}
}
