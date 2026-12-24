//go:build !linux

package server

func findSpot(full string, create, follow bool) (spot, error) { return plainSpot(full, create, follow) }
