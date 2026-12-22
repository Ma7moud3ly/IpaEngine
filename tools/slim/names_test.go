package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

func readNames(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func tree(t *testing.T, dir string) string {
	t.Helper()
	var out []string
	filepath.Walk(dir, func(p string, _ os.FileInfo, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		if rel, _ := filepath.Rel(dir, p); rel != "." {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return strings.Join(out, " ")
}

const wantNames = `f	644	9000000000	200000	System/Library/F/big	
d	755	9000000000	0	usr/lib/none	
l	777	9000000000	0	usr/lib/z	F
d	755	9000000000	0	usr/lib/none/in	
f	755	9000000000	200000	usr/lib/none/in/x	
`

func TestPackNames(t *testing.T) {
	d := t.TempDir()
	in, pages, out := filepath.Join(d, "in.tar"), filepath.Join(d, "pages.json"), filepath.Join(d, "out.tar")
	f, err := os.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	w := tar.NewWriter(f)
	at := time.Unix(9, 0)
	add := func(name string, size int64) {
		h := &tar.Header{Name: name, Mode: 0o644, Typeflag: tar.TypeReg, Size: size, ModTime: at}
		switch {
		case strings.HasSuffix(name, "/"):
			h.Typeflag, h.Mode = tar.TypeDir, 0o755
		case strings.HasSuffix(name, "/z"):
			h.Typeflag, h.Linkname, h.Mode = tar.TypeSymlink, "F", 0o777
		case strings.HasSuffix(name, "/x"):
			h.Mode = 0o755
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		w.Write(make([]byte, size))
	}
	add("root/", 0)
	add("root/System/", 0)
	add("root/System/Library/", 0)
	add("root/System/Library/F/", 0)
	add("root/System/Library/F/big", 200000)
	add("root/System/Library/F/deep/", 0)
	add("root/System/Library/F/deep/small", 100)
	add("root/Applications/", 0)
	add("root/Applications/A.app/", 0)
	add("root/Applications/A.app/big", 200000)
	add("root/usr/", 0)
	add("root/usr/lib/", 0)
	add("root/usr/lib/none/", 0)
	add("root/usr/lib/none/in/", 0)
	add("root/usr/lib/none/in/x", 200000)
	add("root/usr/lib/z", 0)
	add("root/usr/share/", 0)
	add("root/usr/share/zoneinfo.default/", 0)
	add("root/usr/share/zoneinfo.default/Big", 200000)
	w.Close()
	f.Close()
	os.WriteFile(pages, []byte("{}"), 0o644)
	if err := pack([]string{"-tar", in, "-pages", pages, "-names", "-o", out}); err != nil {
		t.Fatal(err)
	}
	f, err = os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	to := filepath.Join(d, "to")
	os.MkdirAll(to, 0o755)
	os.WriteFile(filepath.Join(to, namesIndex), []byte("another root's"), 0o644)
	if _, err := extract(to, f); err != nil {
		t.Fatal(err)
	}
	const want = "root root.names.gz root/Applications root/Applications/A.app root/Applications/A.app/big root/System " +
		"root/System/Library root/System/Library/F root/System/Library/F/deep root/System/Library/F/deep/small root/usr " +
		"root/usr/lib root/usr/share root/usr/share/zoneinfo.default root/usr/share/zoneinfo.default/Big"
	// usr/lib holds nothing that stays, so it is a name too.
	if got := tree(t, to); got != strings.Replace(want, "root/usr/lib ", "", 1) {
		t.Fatalf("unpacked:\n%s", got)
	}
	if got := readNames(t, filepath.Join(to, namesFile)); got != strings.Replace(wantNames, "d\t755\t9000000000\t0\tusr/lib/none\t", "d\t755\t9000000000\t0\tusr/lib\t\nd\t755\t9000000000\t0\tusr/lib/none\t", 1) {
		t.Fatalf("names:\n%s", got)
	}
}

func TestThin(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("runs on the phone")
	}
	d := t.TempDir()
	root := filepath.Join(d, "root")
	at := time.Unix(9, 0)
	hole := func(p string, mode os.FileMode) {
		p = filepath.Join(root, p)
		os.MkdirAll(filepath.Dir(p), 0o755)
		f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY, mode)
		if err != nil {
			t.Fatal(err)
		}
		f.Truncate(200000)
		f.Close()
		os.Chtimes(p, at, at)
	}
	hole("System/Library/F/big", 0o644)
	hole("usr/lib/none/in/x", 0o755)
	hole("private/var/db/hole", 0o644)
	hole("Applications/A.app/hole", 0o644)
	hole("usr/lib/part", 0o644)
	f, _ := os.OpenFile(filepath.Join(root, "usr/lib/part"), os.O_WRONLY, 0)
	f.WriteAt([]byte("data"), 100000)
	f.Close()
	os.Symlink("F", filepath.Join(root, "usr/lib/z"))
	for _, p := range []string{"usr/lib/none/in", "usr/lib/none", "usr/lib", "System/Library/F"} {
		os.Chtimes(filepath.Join(root, p), at, at)
	}
	os.WriteFile(filepath.Join(root, "System/Library/F/data"), []byte("x"), 0o644)
	os.Chtimes(filepath.Join(root, "System/Library/F"), at, at)
	if err := thin([]string{"-C", d}); err != nil {
		t.Fatal(err)
	}
	const want = "root root.names.gz root/Applications root/Applications/A.app root/Applications/A.app/hole root/System " +
		"root/System/Library root/System/Library/F root/System/Library/F/data root/private root/private/var root/private/var/db " +
		"root/private/var/db/hole root/usr root/usr/lib root/usr/lib/part"
	if got := tree(t, d); got != want {
		t.Fatalf("left:\n%s", got)
	}
	got := readNames(t, filepath.Join(d, namesFile))
	// A link's own time is not set above.
	lines := strings.Split(got, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "l\t") {
			c := strings.Split(l, "\t")
			c[2] = "9000000000"
			lines[i] = strings.Join(c, "\t")
		}
	}
	if got = strings.Join(lines, "\n"); got != wantNames {
		t.Fatalf("names:\n%s", got)
	}
	if st, _ := os.Stat(filepath.Join(root, "usr/lib")); !st.ModTime().Equal(at) {
		t.Fatal("the folder's time changed", st.ModTime())
	}
	if err := thin([]string{"-C", d}); err == nil {
		t.Fatal("a second list over the first")
	}
}
