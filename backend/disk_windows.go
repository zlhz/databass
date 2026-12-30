package main

import "golang.org/x/sys/windows"

func freeBytes(dir string) uint64 {
	var n uint64
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil || windows.GetDiskFreeSpaceEx(p, &n, nil, nil) != nil {
		return 0
	}
	return n
}
func renameSafe(from, to string) error {
	a, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFile(a, b)
}
