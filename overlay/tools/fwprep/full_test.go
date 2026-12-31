// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// "full" fetches every hole of the cache's files and nothing else, waits for a connection, makes
// way for iOS and the profiles, stops when its connection closes and goes on where it was.
func TestFull(t *testing.T) {
	defer func(r, k time.Duration, sp int64) { fullRetry, fullTick, fullSpare = r, k, sp }(fullRetry, fullTick, fullSpare)
	fullRetry, fullTick, fullSpare = 5*time.Millisecond, 5*time.Millisecond, 0
	defer func(w time.Duration) { fullBusyWait = w }(fullBusyWait)
	fullBusyWait = 0

	defer func(q, p time.Duration) { fullQuiet, fullPatience = q, p }(fullQuiet, fullPatience)
	fullQuiet = 60 * time.Millisecond

	const size = 12<<20 + 100
	root := filepath.Join(t.TempDir(), "root")
	dir := filepath.Join(root, fullDir)
	os.MkdirAll(dir, 0o755)
	first, second, other := filepath.Join(dir, "dyld_shared_cache_arm64e"), filepath.Join(dir, "dyld_shared_cache_arm64e.01"),
		filepath.Join(root, "other")
	for _, p := range []string{first, second, other} {
		if err := errors.Join(os.WriteFile(p, nil, 0o644), os.Truncate(p, size)); err != nil {
			t.Fatal(err)
		}
	}
	had := bytes.Repeat([]byte{1}, 1<<20) // there before
	f, _ := os.OpenFile(first, os.O_RDWR, 0)
	f.WriteAt(had, 2<<20)
	f.Close()
	log, err := os.Create(filepath.Join(root, "../log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	src := &slow{wait: 5 * time.Millisecond}
	s := &store{roots: []string{root}, source: src, files: map[string]*fileClaims{}, words: map[string][]byte{}, log: log,
		cache: &cacheLayout{}} // no code to rewrite
	ask := func() (net.Conn, *bufio.Scanner) {
		here, there := net.Pipe()
		t.Cleanup(func() { here.Close() })
		go s.serve(there)
		fmt.Fprintln(here, "full")
		here.SetDeadline(time.Now().Add(20 * time.Second))
		return here, bufio.NewScanner(here)
	}
	idle := func() {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); s.fullBusy.Load(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("does not stop")
			}
		}
	}

	c, lines := ask()
	var done, total int64
	if !lines.Scan() {
		t.Fatal("no answer")
	}
	if n, _ := fmt.Sscanf(lines.Text(), "progress %d %d", &done, &total); n != 2 || total < 2*size-1<<20-8192 || total > 2*size {
		t.Fatal(lines.Text())
	}
	if _, again := ask(); !again.Scan() || !strings.HasPrefix(again.Text(), "err ") {
		t.Fatal("a second one runs beside it")
	}
	for done == 0 && lines.Scan() {
		fmt.Sscanf(lines.Text(), "progress %d %d", &done, &total)
	}
	c.Close()
	idle()
	_, left, err := s.fullHoles()
	if err != nil || left == 0 || left >= total {
		t.Fatal(left, total, err)
	}

	// iOS's own request and a profile are being fetched: nothing starts.
	s.needing.Add(1)
	s.aheadWaits.Add(1)
	before := src.fetches.Load()
	c, lines = ask()
	time.Sleep(50 * time.Millisecond)
	s.aheadWaits.Add(-1)
	time.Sleep(50 * time.Millisecond)
	if n := src.fetches.Load(); n != before {
		t.Fatal("does not make way", n-before)
	}
	// Nor between two requests of iOS's that follow each other.
	s.needed.Store(time.Now().UnixMilli())
	s.needing.Add(-1)
	time.Sleep(20 * time.Millisecond)
	if n := src.fetches.Load(); n != before {
		t.Fatal("starts between two requests", n-before)
	}
	for lines.Scan() && strings.HasPrefix(lines.Text(), "progress ") {
		if _, err := fmt.Sscanf(lines.Text(), "progress %d %d", &done, &total); err != nil || done > total {
			t.Fatal(lines.Text())
		}
	}
	if lines.Text() != "ok" || total > left {
		t.Fatal(lines.Text(), total, left)
	}
	idle()
	for _, p := range []string{first, second} {
		b, _ := os.ReadFile(p)
		want := bytes.Repeat([]byte{7}, size)
		if p == first {
			copy(want[2<<20:], had)
		}
		if !bytes.Equal(b, want) {
			t.Fatal(p, "is not whole")
		}
	}
	of, _ := os.Open(other)
	defer of.Close()
	if h := holes(int(of.Fd()), 0, size); len(h) != 1 {
		t.Fatal("fetched a file that is not the cache's")
	}
	if n := s.prog.fetched.Load(); n != 0 {
		t.Fatal("in the progress over iOS:", n)
	}
	if c, lines = ask(); !lines.Scan() || lines.Text() != "ok" {
		t.Fatal(lines.Text())
	}

	// Without a connection it says so and tries again; another error ends it.
	noNet := error(&rangeError{0, 1, errors.New("no network")})
	flaky := &flaky{}
	flaky.err.Store(&noNet)
	s.source = flaky
	if err := errors.Join(os.Truncate(second, 0), os.Truncate(second, size)); err != nil {
		t.Fatal(err)
	}
	c, lines = ask()
	for lines.Scan() && lines.Text() != "wait" {
	}
	if lines.Text() != "wait" {
		t.Fatal(lines.Text())
	}
	bad := errors.New("damaged")
	flaky.err.Store(&bad)
	for lines.Scan() && !strings.HasPrefix(lines.Text(), "err ") {
	}
	if lines.Text() != "err 5" {
		t.Fatal(lines.Text())
	}
	idle()

	// Too little space: nothing is fetched.
	fullSpare = 1 << 60
	if c, lines = ask(); !lines.Scan() || lines.Text() != "err 28" {
		t.Fatal(lines.Text())
	}
}
