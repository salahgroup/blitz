package server

import (
	"errors"
	"strings"
	"sync"
	"time"

	"blitz/internal/proto"
)

const (
	partMemory   = time.Hour
	maxAbandoned = 10000
	maxPath      = 4096
)

var errSpoiled = errors.New("this upload is incomplete: the previous file was kept")

var errAbandoned = errors.New("this upload was cancelled")

type parts struct {
	mu        sync.RWMutex
	abandoned map[string]time.Time
	spoiled   map[string]time.Time
}

func isPart(full string) bool { return strings.HasSuffix(full, proto.PartSuffix) }

func (p *parts) write(full string, do func() error) error {
	if !isPart(full) {
		return do()
	}
	err := p.locked(full, do)
	if err != nil && err != errAbandoned {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.spoiled = remember(p.spoiled, full)
	}
	return err
}

func (p *parts) locked(full string, do func() error) error {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if _, gone := p.abandoned[full]; gone {
		return errAbandoned
	}
	return do()
}

func (p *parts) commit(full string, do func() error) error {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if _, bad := p.spoiled[full]; bad {
		return errSpoiled
	}
	return do()
}

func remember(m map[string]time.Time, full string) map[string]time.Time {
	now := time.Now()
	if len(m)%256 == 255 || len(m) >= maxAbandoned {
		for k, at := range m {
			if len(m) >= maxAbandoned || now.Sub(at) > partMemory {
				delete(m, k)
			}
		}
	}
	if m == nil {
		m = map[string]time.Time{}
	}
	if len(full) <= maxPath {
		m[full] = now
	}
	return m
}

func (p *parts) abandon(full string, remove func() error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.abandoned = remember(p.abandoned, full)
	return remove()
}
