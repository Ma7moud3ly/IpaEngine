package main

import (
	"archive/tar"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackSkip(t *testing.T) {
	d := t.TempDir()
	in, list, pages, out := filepath.Join(d, "in.tar"), filepath.Join(d, "skip"), filepath.Join(d, "pages.json"), filepath.Join(d, "out.tar")
	f, err := os.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	w := tar.NewWriter(f)
	for _, n := range []string{"root/a/", "root/a/siri/", "root/a/siri/x", "root/a/siri/deep/", "root/a/siri/deep/y", "root/a/sirius", "root/a/one", "root/a/two"} {
		h := &tar.Header{Name: n, Mode: 0o644, Typeflag: tar.TypeReg, Size: 3}
		if strings.HasSuffix(n, "/") {
			h.Typeflag, h.Size = tar.TypeDir, 0
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			w.Write([]byte("abc"))
		}
	}
	w.Close()
	f.Close()
	os.WriteFile(list, []byte("root/a/siri\r\nroot/a/one\n\n"), 0o644)
	os.WriteFile(pages, []byte("{}"), 0o644)
	if err := pack([]string{"-tar", in, "-pages", pages, "-skip", list, "-o", out}); err != nil {
		t.Fatal(err)
	}
	f, err = os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var got []string
	for r := tar.NewReader(f); ; {
		h, err := r.Next()
		if err != nil {
			break
		}
		got = append(got, h.Name)
	}
	if s := strings.Join(got, " "); s != "root/a/ root/a/sirius root/a/two" {
		t.Fatalf("kept %s", s)
	}
}
