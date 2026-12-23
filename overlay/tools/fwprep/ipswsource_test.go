// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"errors"
	"io"
	"math/rand"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

// remote is a file that counts what is read of it, and fails while down.
type remote struct {
	data  []byte
	reads atomic.Int64
	bytes atomic.Int64
	down  atomic.Bool
}

func (r *remote) ReadAt(p []byte, off int64) (int, error) {
	if r.down.Load() {
		return 0, errors.New("no network")
	}
	r.reads.Add(1)
	r.bytes.Add(int64(len(p)))
	return bytes.NewReader(r.data).ReadAt(p, off)
}

func TestRangeFile(t *testing.T) {
	getRetry = 0
	data := make([]byte, 4<<20)
	rand.New(rand.NewSource(1)).Read(data)
	src := &remote{data: data}
	name := filepath.Join(t.TempDir(), "f")
	r, err := openRangeFile(name, src, int64(len(data)), 0)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rnd := rand.New(rand.NewSource(int64(g)))
			for i := 0; i < 200; i++ {
				off := rnd.Int63n(int64(len(data)))
				p := make([]byte, rnd.Intn(100_000)+1)
				n, err := r.ReadAt(p, off)
				if err != nil && !(err == io.EOF && off+int64(n) == int64(len(data))) {
					t.Errorf("%d+%d: %v", off, len(p), err)
				}
				if !bytes.Equal(p[:n], data[off:off+int64(n)]) {
					t.Errorf("%d+%d: other contents", off, len(p))
				}
			}
		}()
	}
	wg.Wait()
	if got := src.bytes.Load(); got > int64(len(data)) {
		t.Errorf("downloaded %d bytes of a file of %d", got, len(data))
	}
	r.Close()
	// Again without a network: what was read is there, the rest is an error.
	src.down.Store(true)
	if r, err = openRangeFile(name, src, int64(len(data)), 0); err != nil {
		t.Fatal(err)
	}
	for _, k := range r.have {
		p := make([]byte, k.End-k.Start)
		if _, err := r.ReadAt(p, k.Start); err != nil || !bytes.Equal(p, data[k.Start:k.End]) {
			t.Fatalf("%v: %v", k.span, err)
		}
	}
	r.forget(span{0, 1})
	if _, err := r.ReadAt(make([]byte, 1), 0); !errors.As(err, new(*rangeError)) {
		t.Fatalf("a dropped range: %v", err)
	}
}

func TestRangeFileLimit(t *testing.T) {
	const seg = 256 << 10
	data := make([]byte, 16*seg)
	rand.New(rand.NewSource(2)).Read(data)
	src := &remote{data: data}
	name := filepath.Join(t.TempDir(), "f")
	r, err := openRangeFile(name, src, int64(len(data)), 4*seg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadAt(make([]byte, 100), 0); err != nil { // short: stays
		t.Fatal(err)
	}
	var want []span
	for i := int64(1); i < 16; i++ {
		want = append(want, span{i * seg, (i + 1) * seg})
	}
	var got int64
	if err := r.ensure(want[:3], func(n int64) { got += n }); err != nil || got != 3*seg || src.reads.Load() != 2 {
		t.Fatalf("3 segments that touch: %v, %d bytes, %d reads", err, got, src.reads.Load())
	}
	for _, s := range want {
		p := make([]byte, seg)
		if _, err := r.ReadAt(p, s.Start); err != nil || !bytes.Equal(p, data[s.Start:s.End]) {
			t.Fatalf("%v: %v", s, err)
		}
		if r.long > 4*seg {
			t.Fatalf("%d bytes kept, over the limit", r.long)
		}
	}
	reads := src.reads.Load()
	r.ReadAt(make([]byte, 100), 0)
	r.ReadAt(make([]byte, seg), 15*seg)
	if src.reads.Load() != reads {
		t.Error("a range that should be there was downloaded again")
	}
	have := len(r.have)
	r.Close()
	if r, err = openRangeFile(name, src, int64(len(data)), 4*seg); err != nil || len(r.have) != have {
		t.Fatalf("opened again: %v, %d ranges of %d", err, len(r.have), have)
	}
}

// What is held stays over the limit until its last use.
func TestRangeFileHold(t *testing.T) {
	const seg = 256 << 10
	src := &remote{data: make([]byte, 16*seg)}
	r, err := openRangeFile(filepath.Join(t.TempDir(), "f"), src, 16*seg, 2*seg)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	at := func(i int64) span { return span{i * seg, (i + 1) * seg} }
	get := func(i int64) {
		t.Helper()
		if err := r.ensure([]span{at(i)}, nil); err != nil {
			t.Fatal(err)
		}
	}
	r.hold(nil, 0)
	for i := range int64(6) {
		get(i)
	}
	r.hold(map[int64]int{0: 2, at(1).Start: 1, at(2).Start: 1}, 2*seg)
	if r.long != 4*seg {
		t.Fatalf("%d segments kept, not the 3 held and one more", r.long/seg)
	}
	for i := int64(6); i < 12; i++ {
		get(i)
	}
	r.used([]span{at(0), at(1)})
	reads := src.reads.Load()
	get(0)
	get(2)
	if src.reads.Load() != reads {
		t.Error("a held segment was downloaded again")
	}
	r.used([]span{at(0), at(2)})
	r.hold(nil, 2*seg)
	if r.long > 2*seg || len(r.held) != 0 {
		t.Errorf("%d segments kept, %d held at the end", r.long/seg, len(r.held))
	}
}

// madeCache is a small file with the cache's tables: a data mapping with chains of pointers and a
// code mapping.
func madeCache() []byte {
	const pages = 6
	b := make([]byte, (1+pages+2+1)*cachePage)
	copy(b, "dyld_v1  arm64e")
	le.PutUint32(b[0x10:], 0x200)
	le.PutUint32(b[0x14:], 2)
	le.PutUint32(b[0x138:], 0x300)
	le.PutUint32(b[0x13c:], 1)
	data := mapping{addr: 0x180000000, size: pages * cachePage, foff: cachePage}
	code := mapping{addr: 0x190000000, size: 2 * cachePage, foff: (1 + pages) * cachePage, initp: 5}
	for i, m := range []mapping{data, code} {
		e := b[0x200+32*i:]
		le.PutUint64(e, m.addr)
		le.PutUint64(e[8:], m.size)
		le.PutUint64(e[16:], m.foff)
		le.PutUint32(e[28:], m.initp)
	}
	info := uint64((1 + pages + 2) * cachePage)
	e := b[0x300:]
	le.PutUint64(e, data.addr)
	le.PutUint64(e[8:], data.size)
	le.PutUint64(e[16:], data.foff)
	le.PutUint64(e[24:], info)
	le.PutUint64(e[32:], 24+2*pages)
	s := b[info:]
	le.PutUint32(s, 5)
	le.PutUint32(s[4:], cachePage)
	le.PutUint32(s[8:], pages)
	le.PutUint64(s[16:], 0x180000000)
	rnd := rand.New(rand.NewSource(3))
	for p := 0; p < pages; p++ {
		if p == 2 {
			le.PutUint16(s[24+2*p:], pageAttrNoRebase)
			continue
		}
		at := uint64(rnd.Intn(64)) * 8
		le.PutUint16(s[24+2*p:], uint16(at))
		for {
			next := uint64(rnd.Intn(300) + 1)
			if at+next*8+8 > cachePage {
				next = 0
			}
			raw := uint64(rnd.Int63n(1<<34)) | next<<52
			if rnd.Intn(2) == 0 {
				raw |= 1 << 63
			} else {
				raw |= uint64(rnd.Intn(256)) << 34
			}
			le.PutUint64(b[data.foff+uint64(p)*cachePage+at:], raw)
			if next == 0 {
				break
			}
			at += next * 8
		}
	}
	for at := code.foff; at < code.foff+code.size; at += 4 {
		w := rnd.Uint32()
		if rnd.Intn(8) == 0 {
			w = mrsTpidrro | uint32(rnd.Intn(32))
		}
		le.PutUint32(b[at:], w)
	}
	return b
}

// A cache file prepared by pieces is the same as prepared whole.
func TestRawCachePieces(t *testing.T) {
	raw := madeCache()
	whole := bytes.Clone(raw)
	slides, err := slideMappings(whole)
	if err != nil || len(slides) != 1 {
		t.Fatal(err, len(slides))
	}
	if n, err := applySlideV5(whole, slides[0]); err != nil || n == 0 {
		t.Fatal(n, err)
	}
	plain, _ := plainMappings(whole)
	if rewriteTpidrro(whole, plain[1]) == 0 {
		t.Fatal("nothing rewritten")
	}
	c := &rawCache{size: int64(len(raw)), read: func(off, n int64) ([]byte, error) { return bytes.Clone(raw[off : off+n]), nil }}
	rnd := rand.New(rand.NewSource(4))
	for i := 0; i < 2000; i++ {
		off := rnd.Int63n(int64(len(raw)))
		n := min(rnd.Int63n(5*cachePage)+1, int64(len(raw))-off)
		if i%2 == 0 {
			off &^= 4095
			n = min((n+4095)&^4095, int64(len(raw))-off)
		}
		b, err := c.prepared(off, n)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(b, whole[off:off+n]) {
			t.Fatalf("%d+%d: not as the whole file", off, n)
		}
	}
}
