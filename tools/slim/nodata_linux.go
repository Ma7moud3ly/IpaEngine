package main

import (
	"os"
	"strings"
	"syscall"
)

// noData tells whether the file is one hole, or empty, and has no other name.
func noData(_ string, st os.FileInfo) bool {
	s, ok := st.Sys().(*syscall.Stat_t)
	return ok && s.Blocks == 0 && s.Nlink == 1
}

// marked tells whether iOS or IpaEngine gave the entry attributes (user.*), which the list
// does not keep.
func marked(p string) bool {
	b := make([]byte, 4096)
	n, err := syscall.Listxattr(p, b)
	if err != nil {
		return err == syscall.ERANGE
	}
	return strings.Contains("\x00"+string(b[:n]), "\x00user.")
}
