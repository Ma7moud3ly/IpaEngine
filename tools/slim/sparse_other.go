//go:build !windows

package main

import "os"

// makeSparse has nothing to do: these file systems make holes by themselves.
func makeSparse(*os.File) error { return nil }
