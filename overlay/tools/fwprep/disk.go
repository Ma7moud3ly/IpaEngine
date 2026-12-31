// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// clearHalfMadeDisk deletes iOS's disk (disks/disk0s1, makeDisk) when its formatting did not
// finish: makeDisk's scratch directory is still there, or the image does not have APFS's mark.
// makeDisk keeps any image that is not empty, and iOS starts again and again on one that is not
// formatted: its launchd restarts when fsck fails. The image holds nothing of the user's, whose
// files are in the root. Says whether there is a disk now.
func clearHalfMadeDisk(root string) (bool, error) {
	home := filepath.Dir(root)
	image, scratch := filepath.Join(home, "disks/disk0s1"), filepath.Join(home, "fwprep-scratch")
	_, err := os.Lstat(scratch)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err != nil && diskFormatted(image) {
		return true, nil
	}
	// The image first: without the scratch directory, a disk with the mark would be taken as whole.
	if err := os.Remove(image); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return false, os.RemoveAll(scratch)
}

// diskFormatted says whether an image has the mark of an APFS container.
func diskFormatted(image string) bool {
	f, err := os.Open(image)
	if err != nil {
		return false
	}
	defer f.Close()
	mark := make([]byte, 4)
	_, err = f.ReadAt(mark, 32)
	return err == nil && string(mark) == "NXSB"
}

// repairDisk makes iOS's disk again when there is none, or a half made one. It runs before every
// start, for a phone whose setup was cut off there. An empty ikernel leaves the disk as it is.
func repairDisk(root, ikernel string) error {
	if ikernel == "" {
		return nil
	}
	whole, err := clearHalfMadeDisk(root)
	if err != nil || whole {
		return err
	}
	fmt.Fprintln(os.Stderr, "fwprep: iOS's disk was not formatted: making it again")
	return makeDisk(root, ikernel)
}
