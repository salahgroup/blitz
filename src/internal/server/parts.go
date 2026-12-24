package server

import (
	"errors"
	"strings"
	"sync"
	"time"

	"blitz/internal/proto"
)

const (
	partMemory   = 10 * time.Minute
	maxAbandoned = 10000
	maxPath      = 4096
)

var errAbandoned = errors.New("this upload was cancelled")

type parts struct {
	mu        sync.RWMutex
	abandoned map[string]time.Time
}

func isPart(full string) bool { return strings.HasSuffix(full, proto.PartSuffix) }

func (p *parts) write(full string, do func() error) error {
	if !isPart(full) {
		return do()
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if _, gone := p.abandoned[full]; gone {
		return errAbandoned
	}
	return do()
}

func (p *parts) abandon(full string, remove func() error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	for k, at := range p.abandoned {
		if now.Sub(at) > partMemory {
			delete(p.abandoned, k)
		}
	}
	if p.abandoned == nil {
		p.abandoned = map[string]time.Time{}
	}
	if len(p.abandoned) < maxAbandoned && len(full) <= maxPath {
		p.abandoned[full] = now
	}
	return remove()
}
