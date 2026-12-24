package client

import (
	"os"
	"time"

	"golang.org/x/sys/windows"
)

func lockPart(f *os.File) error {
	at := windows.Overlapped{Offset: ^uint32(0) - 1, OffsetHigh: 1<<31 - 1}
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &at)
}

func createPart(p string) (*os.File, error) {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err == nil {
		lockPart(f)
	}
	return f, err
}

func claimPart(from, to string) *os.File {
	f, err := os.OpenFile(from, os.O_RDWR, 0)
	if err != nil {
		return nil
	}
	err = lockPart(f)
	f.Close()
	if err != nil || os.Rename(from, to) != nil {
		return nil
	}
	if f, err = os.OpenFile(to, os.O_RDWR, 0); err != nil {
		return nil
	}
	if lockPart(f) != nil {
		f.Close()
		return nil
	}
	return f
}

func stampPart(*os.File, time.Time) {}
