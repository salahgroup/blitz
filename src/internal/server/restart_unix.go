//go:build !windows

package server

import (
	"log"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const canRestart = true

func writable(p string) bool { return unix.Access(p, unix.W_OK) == nil }

func (s *Server) restart() {
	log.Print("restarting with the new version")
	err := syscall.Exec(s.exe, os.Args, append(os.Environ(), "BLITZ_TOKEN="+s.token))
	log.Fatalf("restart: %v", err)
}
