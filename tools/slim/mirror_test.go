package main

import (
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// source is a web server with one file; it counts the bytes it sends.
type source struct {
	data  []byte
	sent  atomic.Int64
	cut   atomic.Int64 // break off this many answers halfway
	whole bool         // ignore ranges
}

func (s *source) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	lo, hi, ok := oneRange(r.Header.Get("Range"))
	if !ok || s.whole {
		w.Write(s.data)
		return
	}
	hi = min(hi, int64(len(s.data)))
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", lo, hi-1, len(s.data)))
	w.Header().Set("Content-Length", fmt.Sprint(hi-lo))
	w.WriteHeader(http.StatusPartialContent)
	b := s.data[lo:hi]
	if s.cut.Add(-1) >= 0 {
		b = b[:len(b)/2]
	}
	n, _ := w.Write(b)
	s.sent.Add(int64(n))
}

func newSource(t *testing.T, n int) (*source, string) {
	s := &source{data: make([]byte, n)}
	rand.New(rand.NewSource(1)).Read(s.data)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return s, srv.URL
}

func open(t *testing.T, url, path string, limit int64) (*mirrorFile, string) {
	m, err := openMirror(url, path, limit)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m)
	t.Cleanup(func() { srv.Close(); m.file.Close() })
	return m, srv.URL
}

func get(t *testing.T, url string, lo, hi int) (int, []byte) {
	req, _ := http.NewRequest("GET", url, nil)
	if hi > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", lo, hi-1))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestMirrorDownloadsOnce(t *testing.T) {
	s, url := newSource(t, 1<<20)
	path := filepath.Join(t.TempDir(), "f")
	m, at := open(t, url, path, 1<<20)
	want := func(at string, lo, hi int, sent int64) {
		t.Helper()
		code, b := get(t, at, lo, hi)
		if code != 206 || !bytes.Equal(b, s.data[lo:hi]) {
			t.Fatalf("%d-%d: %d, %d bytes", lo, hi, code, len(b))
		}
		if s.sent.Load() != sent {
			t.Fatalf("%d-%d: %d bytes sent, want %d", lo, hi, s.sent.Load(), sent)
		}
	}
	want(at, 1000, 2000, 1000)
	want(at, 1000, 2000, 1000)
	want(at, 1500, 2500, 1500) // only the 500 it lacks
	want(at, 4000, 5000, 2500)
	want(at, 0, 6000, 6000) // the gaps
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if code, b := get(t, at, 100000, 200000); code != 206 || !bytes.Equal(b, s.data[100000:200000]) {
				t.Errorf("at once: %d", code)
			}
		}()
	}
	wg.Wait()
	want(at, 100000, 200000, 106000)
	if m.has() != 106000 || m.Downloaded != 106000 {
		t.Fatalf("has %d, downloaded %d", m.has(), m.Downloaded)
	}
	// Another run on the same file downloads nothing for it, even with no allowance.
	_, again := open(t, url, path, 0)
	want(again, 0, 6000, 106000)
	if code, _ := get(t, again, 300000, 300001); code != 507 || s.sent.Load() != 106000 {
		t.Fatalf("limit 0: %d, %d sent", code, s.sent.Load())
	}
	if _, err := openMirror(url+"/other", path, 0); err == nil {
		t.Fatal("took a file of another URL")
	}
}

func TestMirrorLimit(t *testing.T) {
	s, url := newSource(t, 1<<20)
	path := filepath.Join(t.TempDir(), "f")
	_, at := open(t, url, path, 10000)
	if code, _ := get(t, at, 0, 6000); code != 206 {
		t.Fatal(code)
	}
	code, b := get(t, at, 5000, 10001)
	if code != 507 || !strings.Contains(string(b), "limit") || s.sent.Load() != 6000 {
		t.Fatalf("%d %q, %d sent", code, b, s.sent.Load())
	}
	// Many at once stay under it together.
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			get(t, at, 20000+i*1000, 20000+i*1000+900)
		}()
	}
	wg.Wait()
	if n := s.sent.Load(); n > 10000 || n < 9000 {
		t.Fatalf("%d sent with a limit of 10000", n)
	}
	// It counts over runs.
	_, again := open(t, url, path, 10000)
	if code, _ := get(t, again, 500000, 501000); code != 507 {
		t.Fatal(code)
	}
}

func TestMirrorBrokenDownload(t *testing.T) {
	s, url := newSource(t, 1<<20)
	s.cut.Store(1)
	m, at := open(t, url, filepath.Join(t.TempDir(), "f"), 1<<20)
	start := time.Now()
	code, b := get(t, at, 0, 100000)
	if code != 206 || !bytes.Equal(b, s.data[:100000]) || s.sent.Load() != 100000 || m.Downloaded != 100000 {
		t.Fatalf("%d, %d sent, %d counted", code, s.sent.Load(), m.Downloaded)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("slow")
	}
}

func TestMirrorNeverTheWholeFile(t *testing.T) {
	s, url := newSource(t, 1<<20)
	_, at := open(t, url, filepath.Join(t.TempDir(), "f"), 1<<30)
	if code, _ := get(t, at, 0, 0); code != 416 || s.sent.Load() != 0 {
		t.Fatalf("no range: %d", code)
	}
	s.whole = true
	if code, _ := get(t, at, 0, 100); code != 502 {
		t.Fatalf("a server without ranges: %d", code)
	}
}
