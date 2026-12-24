package server

import (
	"sync"

	"blitz/internal/proto"
)

type frames struct {
	mu     sync.Mutex
	out    *proto.Writer
	header bool
}

func (f *frames) head() {
	if !f.header {
		f.header = true
		f.out.U8(proto.StatusOK)
	}
}

func (f *frames) started() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.head()
	f.out.W.Flush()
}

func (f *frames) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.head()
	f.out.U8(proto.ExecData)
	f.out.Blob(p)
	return len(p), f.out.W.Flush()
}

func (f *frames) end(code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.head()
	f.out.U8(proto.ExecEnd)
	f.out.U32(uint32(int32(code)))
	f.out.W.Flush()
}
