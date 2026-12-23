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
	"com.apple.SBUserNotification", // iOS's questions, such as whether the app may use the camera
}

// ipaBoardJobs are the daemons that stay when app mode runs ipa-board: what an app uses. Each
// is a process, and Android 12 on stops an app's child processes beyond 32. The first group
// starts with iOS or with any app, the second when an app asks for it.
//
// Off, because every app would start them: com.apple.logd and logd_helper (logd does not run
// without it), com.apple.mobilegestalt.xpc (backboardd waits about 5 s for it at each start),
// com.apple.usernotificationsd, com.apple.accountsd, com.apple.geod, com.apple.nehelper,
// com.apple.UserEventAgent-System, com.apple.powerd, com.apple.fseventsd.
var ipaBoardJobs = map[string]bool{
	"com.apple.SpringBoard":              true, // runs ipa-board
	"com.apple.backboardd":               true,
	"com.apple.runningboardd":            true,
	"com.apple.notifyd":                  true,
	"com.apple.distnoted.xpc.daemon":     true,
	"com.apple.cfprefsd.xpc.daemon":      true,
	"com.apple.configd":                  true,
	"com.apple.containermanagerd":        true,
	"com.apple.containermanagerd.system": true,
	"com.apple.mobile.usermanagerd":      true,
	"com.apple.mobile.keybagd":           true,
	"com.apple.MobileFileIntegrity":      true,
	"com.apple.lsd":                      true,
	"com.apple.lsd.system":               true,
	"com.apple.fontservicesd":            true,
	"com.apple.InputUI":                  true,
	"com.apple.locationd":                true, // also turns the screen with the phone

	"com.apple.tccd":                           true,
	"com.apple.securityd":                      true,
	"com.apple.trustd":                         true,
	"com.apple.nsurlsessiond":                  true,
	"com.apple.mDNSResponder.reloaded":         true,
	"com.apple.audiomxd":                       true,
	"com.apple.mediaplaybackd":                 true,
	"com.apple.videocodecd":                    true,
	"com.apple.cameracaptured":                 true,
	"com.apple.pasteboard.pasted":              true,
	"com.apple.iconservices.iconservicesagent": true,
	"com.apple.contactsd":                      true,
	"com.apple.coreservicesd":                  true,
	"com.apple.assetsd":                        true, // the photo library
	"com.apple.mobile.installd":                true,
	"com.apple.installcoordinationd":           true,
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
