package client

import (
	"context"
	"errors"
	"sync"
	"time"

	"blitz/internal/proto"
)

type arrival struct {
	s   *Session
	err error
}

type crew struct {
	c    *Config
	ctx  context.Context
	stop context.CancelFunc
	mu   sync.Mutex
	due  int
	ch   chan arrival
}

func (c *Config) crew(ctx context.Context) *crew {
	ctx, stop := context.WithCancel(ctx)
	return &crew{c: c, ctx: ctx, stop: stop, ch: make(chan arrival, 2*c.Conns)}
}

func (w *crew) warm(n int) {
	w.mu.Lock()
	n = min(n, w.c.Conns) - w.due
	w.due += max(n, 0)
	w.mu.Unlock()
	for range n {
		go func() {
			s, err := w.c.dial(w.ctx, true)
			if err == nil {
				if err = s.out.W.Flush(); err != nil {
					s.Close()
				}
			}
			w.ch <- arrival{s, err}
		}()
	}
}

func (w *crew) get(ctx context.Context) (*Session, error) {
	w.mu.Lock()
	ready := w.due > 0
	if ready {
		w.due--
	}
	w.mu.Unlock()
	if ready {
		if a := <-w.ch; a.err == nil || ctx.Err() != nil || errors.Is(a.err, ErrAuth) {
			return a.s, a.err
		}
	}
	return w.c.DialContext(ctx)
}

func (w *crew) put(s *Session) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.due >= w.c.Conns || w.ctx.Err() != nil {
		s.Close()
		return
	}
	w.due++
	w.ch <- arrival{s: s}
}

func (w *crew) close() {
	w.stop()
	w.mu.Lock()
	n := w.due
	w.due = 0
	w.mu.Unlock()
	go func() {
		for range n {
			if a := <-w.ch; a.s != nil {
				a.s.Close()
			}
		}
	}()
}

type query struct {
	cost   uint64
	send   func(*Session)
	recv   func(*Session) error
	modern bool
}

const (
	askCost  = proto.CutRange
	askCount = 64
)

func (s *Session) exchange(l []query) error {
	sent := make(chan error, 1)
	go func() {
		for _, q := range l {
			q.send(s)
		}
		sent <- s.out.W.Flush()
	}()
	for _, q := range l {
		if err := q.recv(s); err != nil {
			s.Close()
			<-sent
			return err
		}
	}
	return <-sent
}

func (w *crew) ask(ctx context.Context, l []query) error {
	var batches [][]query
	for len(l) > 0 {
		k, cost := 0, uint64(0)
		for k < len(l) && k < askCount && (k == 0 || cost+l[k].cost <= askCost) {
			cost += l[k].cost
			k++
		}
		batches = append(batches, l[:k])
		l = l[k:]
	}
	if len(batches) == 0 {
		return nil
	}
	work := make(chan []query, len(batches))
	for _, b := range batches {
		work <- b
	}
	close(work)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	for range min(w.c.Conns, len(batches)) {
		wg.Go(func() {
			var s *Session
			defer func() {
				if s != nil {
					w.put(s)
				}
			}()
			for b := range work {
				for fails := 0; ; {
					var err error
					if s == nil {
						s, err = w.get(ctx)
					}
					if err == nil {
						halt := context.AfterFunc(ctx, s.Close)
						err = s.exchange(b)
						if !halt() || err != nil {
							s.Close()
							s = nil
						}
						if err == nil {
							break
						}
					}
					fails++
					if ctx.Err() != nil {
						return
					}
					if fails >= maxRedials || errors.Is(err, ErrAuth) {
						cancel(err)
						return
					}
					select {
					case <-time.After(time.Duration(fails*fails) * 300 * time.Millisecond):
					case <-ctx.Done():
					}
				}
			}
		})
	}
	wg.Wait()
	return context.Cause(ctx)
}

func (s *Session) many(l []query) error {
	const window = 256
	for len(l) > 0 {
		k := min(window, len(l))
		if err := s.exchange(l[:k]); err != nil {
			return err
		}
		l = l[k:]
	}
	return nil
}
