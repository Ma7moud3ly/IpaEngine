// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A disk whose formatting was cut off is made again; a whole one stays as it is.
func TestRepairDisk(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for ikernel is a shell script")
	}
	formatted := string(make([]byte, 32)) + "NXSB old"
	for name, c := range map[string]struct {
		image   string // "" for none
		scratch bool
		again   bool
	}{
		"whole":               {formatted, false, false},
		"cut off, no mark":    {string(make([]byte, 4096)), false, true},
		"cut off, with mark":  {formatted, true, true},
		"cut off, too short":  {"x", false, true},
		"none":                {"", false, true},
		"none, but a scratch": {"", true, true},
	} {
		home := t.TempDir()
		image, scratch := filepath.Join(home, "disks/disk0s1"), filepath.Join(home, "fwprep-scratch")
		if err := os.MkdirAll(filepath.Dir(image), 0o755); err != nil {
			t.Fatal(err)
		}
		if c.image != "" {
			if err := os.WriteFile(image, []byte(c.image), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if c.scratch {
			if err := os.MkdirAll(filepath.Join(scratch, "x"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		// Formats as newfs_apfs does: writes the mark into the image.
		ikernel := filepath.Join(home, "ikernel")
		script := "#!/bin/sh\nprintf 'NXSB new' | dd of='" + image + "' bs=1 seek=32 conv=notrunc 2>/dev/null\n"
		if err := os.WriteFile(ikernel, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := repairDisk(filepath.Join(home, "root"), ikernel); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		mark := make([]byte, 8)
		f, err := os.Open(image)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		f.ReadAt(mark, 32)
		f.Close()
		want := "NXSB old"
		if c.again {
			want = "NXSB new"
		}
		if string(mark) != want {
			t.Errorf("%s: the disk has %q, want %q", name, mark, want)
		}
		if _, err := os.Stat(scratch); err == nil {
			t.Errorf("%s: the scratch directory stays", name)
		}
	}
}

// Without ikernel nothing can format a disk, so none is deleted.
func TestRepairDiskNoKernel(t *testing.T) {
	home := t.TempDir()
	image := filepath.Join(home, "disks/disk0s1")
	os.MkdirAll(filepath.Dir(image), 0o755)
	os.WriteFile(image, []byte("half made"), 0o644)
	if err := repairDisk(filepath.Join(home, "root"), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(image); err != nil {
		t.Error(err)
	}
}
