// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"compress/gzip"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const testNames = `d	755	1000000005	0	usr/lib/deep	
f	644	1000000007	9000	usr/lib/gone	
f	755	1000000001	70000	usr/lib/tool x	
l	777	1000000002	0	usr/lib/z	tool x
d	555	1000000006	0	usr/lib/deep/er	
f	600	1000000003	5	usr/lib/deep/er/a	
f	600	1000000003	0	usr/lib/deep/er/b	
`

func namesRoot(t *testing.T) (string, *bytes.Buffer) {
	t.Helper()
	d := t.TempDir()
	root := filepath.Join(d, "root")
	// deep/er is made read-only: only root could delete what is in it.
	t.Cleanup(func() { os.Chmod(filepath.Join(root, "usr/lib/deep/er"), 0o755) })
	if err := os.MkdirAll(filepath.Join(root, "usr/lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "usr/lib/kept"), []byte("k"), 0o644)
	os.Chtimes(filepath.Join(root, "usr/lib"), time.Unix(77, 0), time.Unix(77, 0))
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	z.Write([]byte(testNames))
	z.Close()
	if err := os.WriteFile(filepath.Join(d, namesFile), b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, &bytes.Buffer{}
}

func mustOpen(t *testing.T, root string, log *bytes.Buffer) *names {
	t.Helper()
	n, err := openNames(root, log)
	if err != nil || n == nil {
		t.Fatal(n, err)
	}
	return n
}

func entries(t *testing.T, dir string) string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return strings.Join(out, ",")
}

func TestNamesMake(t *testing.T) {
	root, log := namesRoot(t)
	n := mustOpen(t, root, log)
	lib := filepath.Join(root, "usr/lib")
	if err := n.make("usr/lib/tool x"); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(lib, "tool x"))
	if err != nil || st.Size() != 70000 || st.Mode() != 0o755 || st.ModTime().UnixNano() != 1000000001 {
		t.Fatal(st, err)
	}
	if b := st.Sys().(*syscall.Stat_t).Blocks; b != 0 {
		t.Fatalf("%d blocks", b)
	}
	if err := n.make("usr/lib/z"); err != nil {
		t.Fatal(err)
	}
	if l, _ := os.Readlink(filepath.Join(lib, "z")); l != "tool x" {
		t.Fatal(l)
	}
	// A name in folders that are not there either: they come first, one of them read-only.
	if err := n.make("usr/lib/deep/er/a"); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(lib, "deep/er")); err != nil || st.Mode().Perm() != 0o555 || st.ModTime().UnixNano() != 1000000006 {
		t.Fatal(st, err)
	}
	if got := entries(t, filepath.Join(lib, "deep/er")); got != "a" {
		t.Fatal(got)
	}
	if st, _ := os.Stat(lib); st.ModTime().Unix() != 77 {
		t.Fatal("the folder's time changed", st.ModTime())
	}
	for _, p := range []string{"usr/lib/nothing", "usr", "etc/x"} {
		if err := n.make(p); p != "usr" && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(p, err)
		}
	}
	if err := n.make("usr/lib/kept"); err != nil {
		t.Fatal(err)
	}
}

func TestNamesList(t *testing.T) {
	root, log := namesRoot(t)
	n := mustOpen(t, root, log)
	if err := n.list("usr/lib"); err != nil {
		t.Fatal(err)
	}
	if got := entries(t, filepath.Join(root, "usr/lib")); got != "deep,gone,kept,tool x,z" {
		t.Fatal(got)
	}
	if got := entries(t, filepath.Join(root, "usr/lib/deep")); got != "" {
		t.Fatal("made too much:", got)
	}
	if err := n.list("usr/lib/deep/er"); err != nil {
		t.Fatal(err)
	}
	if got := entries(t, filepath.Join(root, "usr/lib/deep/er")); got != "a,b" {
		t.Fatal(got)
	}
	if st, _ := os.Stat(filepath.Join(root, "usr/lib")); st.ModTime().Unix() != 77 {
		t.Fatal("the folder's time changed")
	}
	if strings.Count(log.String(), "\n") != 2 || !strings.Contains(log.String(), "\tlist\tusr/lib\t4\n") {
		t.Fatal(log.String())
	}
}

// An entry iOS deleted stays deleted, also for a store started again.
func TestNamesDeleted(t *testing.T) {
	root, log := namesRoot(t)
	n := mustOpen(t, root, log)
	if err := n.make("usr/lib/gone"); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(root, "usr/lib/gone"))
	n = mustOpen(t, root, log)
	if err := n.make("usr/lib/gone"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := n.list("usr/lib"); err != nil {
		t.Fatal(err)
	}
	if got := entries(t, filepath.Join(root, "usr/lib")); got != "deep,kept,tool x,z" {
		t.Fatal(got)
	}
	// A deleted folder's entries do not bring it back.
	if err := os.Remove(filepath.Join(root, "usr/lib/deep")); err != nil {
		t.Fatal(err)
	}
	if err := n.make("usr/lib/deep/er/a"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	// A new list starts over.
	at := filepath.Join(filepath.Dir(root), namesFile)
	os.Chtimes(at, time.Unix(5, 0), time.Unix(5, 0))
	if err := mustOpen(t, root, log).make("usr/lib/gone"); err != nil {
		t.Fatal(err)
	}
}

func TestNamesBadList(t *testing.T) {
	root, _ := namesRoot(t)
	for _, l := range []string{"f\t644\t1\t1\t../x\t\n", "f\t644\t1\t1\t/x\t\n", "q\t644\t1\t1\tx\t\n", "f\t644\t1\t1\tx\t"} {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		z.Write([]byte(l))
		z.Close()
		os.WriteFile(filepath.Join(filepath.Dir(root), namesFile), b.Bytes(), 0o600)
		if n, err := openNames(root, nil); err == nil {
			t.Fatalf("%q taken: %v", l, n)
		}
	}
	os.Remove(filepath.Join(filepath.Dir(root), namesFile))
	if n, err := openNames(root, nil); n != nil || err != nil {
		t.Fatal(n, err)
	}
}

func TestStoreNameRequests(t *testing.T) {
	root, log := namesRoot(t)
	s := &store{roots: rootNames(root), files: map[string]*fileClaims{}, names: mustOpen(t, root, log)}
	ask := func(line string) string {
		a, b := net.Pipe()
		go s.serve(b)
		a.Write([]byte(line + "\n"))
		r := make([]byte, 64)
		k, _ := a.Read(r)
		return string(r[:k])
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r := ask("name " + root + "/usr/lib/tool x"); r != "ok\n" {
				t.Error(r)
			}
			if r := ask("list " + root + "/usr/lib"); r != "ok\n" {
				t.Error(r)
			}
		}()
	}
	wg.Wait()
	for line, want := range map[string]string{
		"name " + root + "/usr/no": "err 2\n",
		"name /etc/passwd":         "err 22\n",
		"list " + root + "/../..":  "err 22\n",
		"name":                     "err 22\n",
	} {
		if r := ask(line); r != want {
			t.Errorf("%s: %q", line, r)
		}
	}
}
