// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
)

// ipaBoardExe is app mode's system app (guest/board in IpaEngine), which the app installs.
const ipaBoardExe = "System/Library/CoreServices/IPABoard.app/ipa-board"

// ipaBoardServices are the Mach services SpringBoard's job keeps when it runs ipa-board.
var ipaBoardServices = []string{
	"PurpleSystemAppPort",
	"com.apple.frontboard.systemappservices",
	"com.apple.frontboard.workspace",
	"com.apple.UIKit.statusbarserver",
	"com.apple.UIKit.KeyboardManagement.hosted",
}

// ipaBoardHidden are what accessibility loads into the system app that ipa-board must not
// load: AXSpringBoardServerInstance (accessibility's server in SpringBoard) links
// SpringBoardUI, which throws in a process with SpringBoard's bundle ID. Accessibility loads
// it as a bundle, so it is not found without its folder. Each is kept beside its place under
// the name with hiddenSuffix.
var ipaBoardHidden = []string{
	"System/Library/PrivateFrameworks/AXSpringBoardServerInstance.framework",
}

const hiddenSuffix = ".ipa-board-off"

// ipaBoard says whether app mode runs ipa-board in SpringBoard's place: app mode is on and
// ipa-board is in the root.
func ipaBoard(root string) bool {
	if !appMode(root) {
		return false
	}
	_, err := os.Stat(filepath.Join(root, ipaBoardExe))
	return err == nil
}

// syncIPABoardBundles hides ipaBoardHidden while ipa-board runs and puts them back when it
// does not.
func syncIPABoardBundles(root string) error {
	hide := ipaBoard(root)
	for _, rel := range ipaBoardHidden {
		on, off := filepath.Join(root, rel), filepath.Join(root, rel+hiddenSuffix)
		from, to := off, on
		if hide {
			from, to = on, off
		}
		if _, err := os.Lstat(from); os.IsNotExist(err) {
			continue
		}
		if _, err := os.Lstat(to); err == nil {
			continue
		}
		if err := os.Rename(from, to); err != nil {
			return err
		}
	}
	return nil
}
