package main

import (
	"os"
	"syscall"
)

// makeSparse lets the file have holes: NTFS otherwise stores zeros for them.
func makeSparse(f *os.File) error {
	const fsctlSetSparse = 0x900c4
	var n uint32
	return syscall.DeviceIoControl(syscall.Handle(f.Fd()), fsctlSetSparse, nil, 0, nil, 0, &n, nil)
}
