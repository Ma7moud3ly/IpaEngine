// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// flaky is a source that fails with err, until it is nil.
type flaky struct {
	err   atomic.Pointer[error]
	tries atomic.Int64
}

func (f *flaky) String() string { return "flaky" }

func (f *flaky) fetch(name string, off, n int64) ([]byte, error) {
	f.tries.Add(1)
	if e := f.err.Load(); e != nil {
		return nil, *e
	}
	return bytes.Repeat([]byte{7}, int(n)), nil
}

// A request waits for the connection, unless its error is one that stays or its asker goes.
func TestNeedOnline(t *testing.T) {
	defer func(r, m time.Duration) { onlineRetry, onlineMark = r, m }(onlineRetry, onlineMark)
	onlineRetry, onlineMark = 5*time.Millisecond, 5*time.Millisecond
	noNet := fmt.Errorf("failed to read segment data: %w", &rangeError{0, 1, errors.New("connection refused")})
	gone404 := error(&rangeError{0, 1, &statusError{0, 1, 404, "404"}})

	ask := func(err error, waits bool) (*store, *flaky, net.Conn, chan string, string) {
		root := filepath.Join(t.TempDir(), "root")
		os.MkdirAll(root, 0o755)
		p := filepath.Join(root, "f")
		os.WriteFile(p, nil, 0o644)
		os.Truncate(p, 1<<20)
		log, e := os.Create(filepath.Join(root, "../log"))
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { log.Close() })
		src := &flaky{}
		src.err.Store(&err)
		s := &store{roots: []string{root}, source: src, files: map[string]*fileClaims{}, log: log, waits: waits}
		here, there := net.Pipe()
		t.Cleanup(func() { here.Close() })
		served := make(chan string, 1)
		go func() {
			s.serve(there)
			served <- "served"
		}()
		fmt.Fprintf(here, "need 65536 65536 %s\n", p)
		return s, src, here, served, p
	}
	reply := func(c net.Conn) string {
		c.SetReadDeadline(time.Now().Add(10 * time.Second))
		b, _ := io.ReadAll(c)
		return string(b)
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("never: " + what)
			}
		}
	}

	s, src, c, _, p := ask(noNet, true)
	until("tries again", func() bool { return src.tries.Load() > 3 })
	if s.prog.lastErr.Load() == 0 {
		t.Error("the app is not told")
	}
	src.err.Store(nil)
	if got := reply(c); got != "ok\n" || s.prog.lastErr.Load() != 0 {
		t.Errorf("once connected: %q, last error %d", got, s.prog.lastErr.Load())
	}
	if b, _ := os.ReadFile(p); len(b) != 1<<20 || b[65536] != 7 || b[131071] != 7 || b[0] != 0 {
		t.Error("the piece is not in the file")
	}

	if _, src, c, _, _ = ask(gone404, true); reply(c) != fmt.Sprintf("err %d\n", syscall.EIO) || src.tries.Load() != 1 {
		t.Errorf("a file the server does not have: %d tries", src.tries.Load())
	}
	if _, src, c, _, _ = ask(noNet, false); reply(c) != fmt.Sprintf("err %d\n", syscall.EIO) || src.tries.Load() != 1 {
		t.Errorf("an install does not wait: %d tries", src.tries.Load())
	}

	_, src, c, served, _ := ask(noNet, true)
	until("tries again", func() bool { return src.tries.Load() > 1 })
	c.Close()
	select {
	case <-served:
	case <-time.After(10 * time.Second):
		t.Error("goes on for a process that is gone")
	}
}

// A file without contents is one hole, also when it is small enough for F2FS to keep it in its inode.
func TestMakeHole(t *testing.T) {
	for _, size := range []int64{0, 1, 575, 3400, 4096, 5000, inlineMost - 1, inlineMost, 70000} {
		f, err := os.Create(filepath.Join(t.TempDir(), "f"))
		if err != nil {
			t.Fatal(err)
		}
		if err := makeHole(f, size); err != nil {
			t.Fatal(err)
		}
		var want [][2]int64
		if size > 0 {
			want = [][2]int64{{0, size}}
		}
		if got := holes(int(f.Fd()), 0, size); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%d bytes: holes %v", size, got)
		}
		if st, _ := f.Stat(); st.Size() != size || st.Sys().(*syscall.Stat_t).Blocks > 8 {
			t.Errorf("%d bytes: %d bytes, %d blocks", size, st.Size(), st.Sys().(*syscall.Stat_t).Blocks)
		}
		if _, err := f.WriteAt([]byte{1}, 0); err != nil {
			t.Error(err)
		}
		if got := holes(int(f.Fd()), 0, min(size, 1)); len(got) != 0 {
			t.Errorf("%d bytes: still a hole after a write", size)
		}
		f.Close()
	}
}
