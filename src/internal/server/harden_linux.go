package server

import (
	"os"
	"syscall"
)

func Harden() {
	os.Unsetenv("BLITZ_TOKEN")
	syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0)
}
