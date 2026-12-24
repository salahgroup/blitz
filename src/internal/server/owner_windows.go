package server

import "os"

func keepOwner(a, b string) error { return nil }

func mine(os.FileInfo) bool { return true }
