package client

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

func CheckPatterns(l []string) error {
	for _, p := range l {
		if _, err := path.Match(strings.Trim(p, "/"), "x"); err != nil || strings.Trim(p, "/ ") == "" {
			return fmt.Errorf("%q is not a valid exclusion", p)
		}
	}
	return nil
}

func (o *Options) excluded(rel string, dir bool) bool {
	if len(o.Exclude) == 0 || rel == "." {
		return false
	}
	parts := strings.Split(rel, "/")
	for i := range parts {
		here, isDir := strings.Join(parts[:i+1], "/"), dir || i < len(parts)-1
		for _, p := range o.Exclude {
			if strings.HasSuffix(p, "/") && !isDir {
				continue
			}
			q := strings.TrimSuffix(p, "/")
			if strings.Contains(q, "/") {
				if ok, _ := path.Match(strings.TrimPrefix(q, "/"), here); ok {
					return true
				}
			} else if ok, _ := path.Match(q, parts[i]); ok {
				return true
			}
		}
	}
	return false
}

func (o *Options) log(format string, a ...any) {
	if o.Log != nil {
		o.Log(fmt.Sprintf(format, a...))
	}
}

type extra struct {
	path string
	dir  bool
}

func below(p string, links map[string]bool) bool {
	for ; p != "." && p != "/"; p = path.Dir(p) {
		if links[p] {
			return true
		}
	}
	return false
}

func extras(have, wanted, links map[string]bool) []extra {
	fold := map[string]bool{}
	for p := range wanted {
		for ; p != "." && p != "/" && !fold[strings.ToLower(p)]; p = path.Dir(p) {
			fold[strings.ToLower(p)] = true
		}
	}
	var l []extra
	for p, dir := range have {
		if _, part := partOf(path.Base(p)); !part && !fold[strings.ToLower(p)] && !below(p, links) {
			l = append(l, extra{p, dir})
		}
	}
	sort.Slice(l, func(a, b int) bool {
		if l[a].dir != l[b].dir {
			return !l[a].dir
		}
		return l[a].path > l[b].path
	})
	return l
}

func (o *Options) announce(l []extra) {
	for _, e := range l {
		o.log("delete %s", e.path)
		o.Progress.Deleted.Add(1)
	}
}

func (o *Options) removed(l []extra, errs []error) error {
	var bad []FileError
	for i, e := range l {
		if errs[i] == nil {
			o.Progress.Deleted.Add(1)
		} else if !e.dir {
			bad = append(bad, FileError{e.path, errs[i]})
		}
	}
	if len(bad) > 0 {
		return &FilesError{bad}
	}
	return nil
}

func localTree(root string) map[string]bool {
	have := map[string]bool{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if rel, _ := filepath.Rel(root, p); rel != "." && (d.IsDir() || d.Type().IsRegular()) {
			have[filepath.ToSlash(rel)] = d.IsDir()
		}
		return nil
	})
	return have
}

func (w *crew) sameContent(ctx context.Context, jobs []*fileJob, size func(*fileJob) (uint64, bool)) (map[*fileJob]bool, error) {
	var mu sync.Mutex
	good := map[*fileJob]int{}
	need := map[*fileJob]int{}
	var l []query
	for _, j := range jobs {
		n, ok := size(j)
		if !ok || n != j.size {
			continue
		}
		seen := map[uint64]bool{}
		q := sumQueries(j.remote, n, func(off uint64, r []sum, err error) {
			if err != nil {
				return
			}
			f, err := os.Open(j.local)
			if err != nil {
				return
			}
			defer f.Close()
			if matches(f, off, min(sumRange, n-off), r) {
				mu.Lock()
				defer mu.Unlock()
				if !seen[off] {
					seen[off] = true
					good[j]++
				}
			}
		})
		need[j] = len(q)
		l = append(l, q...)
	}
	w.warm(len(l))
	if err := w.ask(ctx, l); err != nil {
		return nil, err
	}
	same := map[*fileJob]bool{}
	for j, n := range need {
		same[j] = good[j] == n
	}
	return same, nil
}

func (w *crew) verify(ctx context.Context, jobs []*fileJob) error {
	same, err := w.sameContent(ctx, jobs, func(j *fileJob) (uint64, bool) { return j.size, true })
	if err != nil {
		return err
	}
	var bad []FileError
	for _, j := range jobs {
		if !same[j] {
			bad = append(bad, FileError{j.remote, errors.New("the copy is different from the original")})
		}
	}
	if len(bad) > 0 {
		return &FilesError{bad}
	}
	return nil
}

type throttle struct {
	mu   sync.Mutex
	rate float64
	next time.Time
}

func (t *throttle) wait(ctx context.Context, s *Session, n int) error {
	if t.rate <= 0 {
		return nil
	}
	t.mu.Lock()
	now := time.Now()
	if t.next.Before(now) {
		t.next = now
	}
	at := t.next
	t.next = t.next.Add(time.Duration(float64(n) / t.rate * float64(time.Second)))
	t.mu.Unlock()
	if time.Until(at) <= 0 {
		return nil
	}
	if err := s.out.W.Flush(); err != nil {
		return err
	}
	select {
	case <-time.After(time.Until(at)):
	case <-ctx.Done():
	}
	return nil
}
