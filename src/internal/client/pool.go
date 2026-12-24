package client

import (
	"time"

	"blitz/internal/proto"
)

const staleAfter = 45 * time.Second

type Pool struct {
	cfg  *Config
	idle chan *Session
	sem  chan struct{}
}

func NewPool(cfg *Config, max int) *Pool {
	return &Pool{cfg: cfg, idle: make(chan *Session, max), sem: make(chan struct{}, max)}
}

func (p *Pool) get() (*Session, error) {
	p.sem <- struct{}{}
	for {
		select {
		case s := <-p.idle:
			if time.Since(s.idle) > staleAfter {
				s.Close()
				continue
			}
			return s, nil
		default:
		}
		s, err := p.cfg.Dial()
		if err != nil {
			<-p.sem
			return nil, err
		}
		return s, nil
	}
}

func (p *Pool) put(s *Session, broken bool) {
	if broken {
		s.Close()
	} else {
		s.idle = time.Now()
		select {
		case p.idle <- s:
		default:
			s.Close()
		}
	}
	<-p.sem
}

func (p *Pool) Do(idempotent bool, fn func(s *Session) error) error {
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		var s *Session
		if s, err = p.get(); err != nil {
			return err
		}
		err = fn(s)
		if err == nil || proto.IsRemote(err) {
			p.put(s, false)
			return err
		}
		p.put(s, true)
		if !idempotent {
			return err
		}
		for {
			select {
			case o := <-p.idle:
				o.Close()
				continue
			default:
			}
			break
		}
	}
	return err
}

func (p *Pool) Close() {
	for {
		select {
		case s := <-p.idle:
			s.Close()
		default:
			return
		}
	}
}
