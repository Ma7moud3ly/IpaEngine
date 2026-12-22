//go:build !linux

package main

import "os"

// thin runs on the phone.
func noData(string, os.FileInfo) bool { return false }
func marked(string) bool              { return true }
