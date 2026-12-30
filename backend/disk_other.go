//go:build !windows && !linux

package main

import "os"

func freeBytes(string) uint64 { return 0 }
func renameSafe(from, to string) error {
	if err := os.Link(from, to); err != nil {
		return err
	}
	return os.Remove(from)
}
