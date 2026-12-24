//go:build !linux

package server

import "os"

func Harden() { os.Unsetenv("BLITZ_TOKEN") }
