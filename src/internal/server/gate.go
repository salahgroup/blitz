package server

import (
	"crypto/tls"
	"net"
	"net/netip"
	"slices"
	"sync"
)

const (
	maxWaiting      = 1024
	maxWaitingPerIP = 256
)

type waiting struct {
	key  string
	conn net.Conn
}

type gate struct {
	mu    sync.Mutex
	queue []*waiting
}

func clientKey(a net.Addr) string {
	ap, err := netip.ParseAddrPort(a.String())
	if err != nil {
		return a.String()
	}
	ip := ap.Addr().Unmap()
	if ip.Is6() {
		p, _ := ip.WithZone("").Prefix(64)
		return p.String()
	}
	return ip.String()
}

func cut(c net.Conn) {
	if t, ok := c.(*tls.Conn); ok {
		c = t.NetConn()
	}
	c.Close()
}

func (g *gate) enter(key string, c net.Conn) (leave func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	same := 0
	for _, w := range g.queue {
		if w.key == key {
			same++
		}
	}
	oldest := -1
	if same >= maxWaitingPerIP {
		oldest = slices.IndexFunc(g.queue, func(w *waiting) bool { return w.key == key })
	} else if len(g.queue) >= maxWaiting {
		oldest = 0
	}
	if oldest >= 0 {
		cut(g.queue[oldest].conn)
		g.queue = slices.Delete(g.queue, oldest, oldest+1)
	}
	me := &waiting{key, c}
	g.queue = append(g.queue, me)
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if i := slices.Index(g.queue, me); i >= 0 {
			g.queue = slices.Delete(g.queue, i, i+1)
		}
	}
}
