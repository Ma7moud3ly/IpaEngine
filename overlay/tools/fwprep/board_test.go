// SPDX-License-Identifier: GPL-3.0-or-later

package main

import "testing"

func TestIPABoardJobs(t *testing.T) {
	job := func(label string) map[string]any { return map[string]any{"Label": label} }
	doc := func() map[string]any {
		return map[string]any{"LaunchDaemons": map[string]any{
			"a": job("com.apple.backboardd"), "b": job("com.apple.powerd"),
			"c": job("com.apple.SpringBoard"), "d": job("com.apple.remindd"),
		}}
	}
	for board, want := range map[bool]string{true: "ac", false: "abc"} {
		d := doc()
		pruneAppMode(d, board)
		got := ""
		for _, k := range []string{"a", "b", "c", "d"} {
			if _, ok := d["LaunchDaemons"].(map[string]any)[k]; ok {
				got += k
			}
		}
		if got != want {
			t.Errorf("board %v: %s stay, want %s", board, got, want)
		}
	}
}
