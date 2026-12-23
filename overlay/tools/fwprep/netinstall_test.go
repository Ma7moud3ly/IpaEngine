// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"compress/gzip"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const smallIndex = indexMagic + `
ipsw	https://example.org/a.ipsw	1000
image	system.aea	
image	cryptex.aea	private/preboot/Cryptexes/OS/
d	755	System
d	755	System/Library
d	755	System/Library/Fonts
d	755	System/Library/Fonts/ar.lproj
d	755	System/Library/xpc
d	555	private
d	700	private/var
d	755	usr
d	755	usr/bin
d	755	usr/libexec
d	755	private/preboot/Cryptexes/OS/System
l	private/var	var
l	../Fonts	System/Library/Fonts/again
f	644	0	0	10	0	0	0+10	System/Library/Fonts/a.ttf
h	System/Library/Fonts/a.ttf	System/Library/Fonts/b.ttf
f	644	0	0	10	0	0	10+10	System/Library/Fonts/ar.lproj/c.strings
f	444	0	0	10	0	0	20+10	System/Library/xpc/launchd.plist
f	4755	0	3	10	0	0	30+10	usr/bin/login
f	755	0	0	70000	0	0	40+70000	usr/libexec/tool
f	644	0	0	5	1	0	50+5	private/preboot/Cryptexes/OS/System/x
`

func writeIndex(t *testing.T, file, text string) {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	z.Write([]byte(text))
	z.Close()
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMakeNetRoot(t *testing.T) {
	dir := t.TempDir()
	writeIndex(t, filepath.Join(dir, "i.gz"), smallIndex)
	ix, err := readIndex(filepath.Join(dir, "i.gz"))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "root.new")
	os.MkdirAll(filepath.Join(root, "left/over"), 0o755)
	if err := makeNetRoot(root, ix, []profilePiece{{"root/usr/libexec/tool", 0, 100}}); err != nil {
		t.Fatal(err)
	}
	var got []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		if p != root {
			i, _ := d.Info()
			r, _ := filepath.Rel(root, p)
			got = append(got, i.Mode().String()+" "+r)
		}
		return nil
	})
	want := `drwxr-xr-x System
drwxr-xr-x System/Library
drwxr-xr-x System/Library/xpc
-rw-r--r-- System/Library/xpc/launchd.plist
drwxr-xr-x private
drwxr-xr-x private/preboot
drwxr-xr-x private/preboot/Cryptexes
drwxr-xr-x private/preboot/Cryptexes/OS
drwxr-xr-x private/preboot/Cryptexes/OS/System
-rw-r--r-- private/preboot/Cryptexes/OS/System/x
drwx------ private/var
drwxr-xr-x usr
drwxr-xr-x usr/bin
urwxr-xr-x usr/bin/login
drwxr-xr-x usr/libexec
-rwxr-xr-x usr/libexec/tool
Lrwxrwxrwx var`
	if g := strings.Join(got, "\n"); g != want {
		t.Errorf("made\n%s\nwant\n%s", g, want)
	}
	owner := make([]byte, 8)
	if n, err := unix.Getxattr(filepath.Join(root, "usr/bin/login"), "user.idroid.owner", owner); err != nil || n != 8 || owner[4] != 3 {
		t.Errorf("owner %v %v", owner[:n], err)
	}
	f, _ := os.Open(filepath.Join(root, "usr/libexec/tool"))
	defer f.Close()
	if h := holes(int(f.Fd()), 0, 70000); len(h) != 1 {
		t.Errorf("holes %v", h)
	}

	// The rest is in the list, as the store reads it.
	var log bytes.Buffer
	n := mustOpen(t, root, &log)
	for _, p := range []string{"System/Library/Fonts", "System/Library/Fonts/b.ttf", "System/Library/Fonts/again",
		"System/Library/Fonts/ar.lproj/c.strings"} {
		if err := n.make(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	if st, err := os.Stat(filepath.Join(root, "System/Library/Fonts/b.ttf")); err != nil || st.Size() != 10 {
		t.Errorf("b.ttf %v %v", st, err)
	}
	if l, _ := os.Readlink(filepath.Join(root, "System/Library/Fonts/again")); l != "../Fonts" {
		t.Errorf("link to %q", l)
	}
}

func TestTrimIndex(t *testing.T) {
	dir := t.TempDir()
	in, out, skip := filepath.Join(dir, "i.gz"), filepath.Join(dir, "o.gz"), filepath.Join(dir, "skip")
	writeIndex(t, in, smallIndex)
	os.WriteFile(skip, []byte("# not used\nroot/System/Library/Fonts/a.ttf\r\nroot/usr/bin\n"), 0o600)
	if err := trimIndex(in, "en", skip, out); err != nil {
		t.Fatal(err)
	}
	x, err := readIndex(out)
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{"System/Library/Fonts/a.ttf": false, "System/Library/Fonts/b.ttf": true,
		"System/Library/Fonts/ar.lproj/c.strings": false, "usr/bin/login": false, "usr/libexec/tool": true,
		"private/preboot/Cryptexes/OS/System/x": true} {
		if (x.files[p] != nil) != want {
			t.Errorf("%s kept: %v", p, !want)
		}
	}
	if len(x.dirs) != 9 || len(x.links) != 2 || x.files["private/preboot/Cryptexes/OS/System/x"].image != 1 {
		t.Errorf("%d folders, %d links", len(x.dirs), len(x.links))
	}
	if b := x.files["System/Library/Fonts/b.ttf"]; b.size != 10 || b.stream[0].Length != 10 {
		t.Errorf("b.ttf %+v", b)
	}
}

// A download is tried again when the server or the network fails, not when the file is gone.
func TestDownloadRetries(t *testing.T) {
	defer func(d time.Duration) { getRetry = d }(getRetry)
	getRetry = time.Millisecond
	for code, want := range map[int]int64{http.StatusNotFound: 1, http.StatusServiceUnavailable: 4, http.StatusTooManyRequests: 4} {
		var asked atomic.Int64
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			asked.Add(1)
			w.WriteHeader(code)
		}))
		r, err := openRangeFile(filepath.Join(t.TempDir(), "f"), &httpReader{url: srv.URL, size: 100, client: srv.Client(), once: true}, 100, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.ReadAt(make([]byte, 10), 0); err == nil || asked.Load() != want {
			t.Errorf("%d: asked %d times, %v", code, asked.Load(), err)
		}
		r.Close()
		srv.Close()
	}
}

func TestDownloadedBefore(t *testing.T) {
	file := filepath.Join(t.TempDir(), totalFile)
	for i, c := range []struct{ left, want int64 }{{1757, 0}, {993, 764}, {10, 1747}, {2000, 0}, {1500, 500}} {
		if got := downloadedBefore(file, c.left); got != c.want {
			t.Errorf("%d: %d left: %d before, want %d", i, c.left, got, c.want)
		}
	}
}
