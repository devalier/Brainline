package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// lock makes sure only one Brainline uses a data folder.
func lock(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	p, err := syscall.UTF16PtrFromString(filepath.Join(dir, "lock"))
	if err != nil {
		return nil, err
	}
	// Opened without sharing: a second Brainline can't open it.
	h, err := syscall.CreateFile(p, syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, fmt.Errorf("another Brainline is already using %s", dir)
	}
	return func() { syscall.CloseHandle(h) }, nil
}
