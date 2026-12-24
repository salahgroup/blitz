package server

import (
	"io/fs"
	"os"
	"time"
)

const (
	hasNoFollow = false
	noFollow    = 0
	noBlock     = 0
)

func hardLinks(fs.FileInfo) uint64 { return 1 }

func setTimes(f *os.File, t time.Time) error { return os.Chtimes(f.Name(), t, t) }

func idOf(fs.FileInfo) fileID { return fileID{} }

func privateDir(string) bool { return true }
