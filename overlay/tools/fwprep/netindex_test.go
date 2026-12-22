// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io/fs"
	"math/rand"
	"strings"
	"testing"

	apfs "github.com/blacktop/go-apfs"
	"github.com/blacktop/go-apfs/types"
)

// fakeVolume is a volume in memory: its image, folders, links and where its files are.
type fakeVolume struct {
	image []byte
	dirs  map[uint64][]apfs.Entry
	links map[uint64]string
	files map[uint64]*apfs.Location
	want  map[uint64][]byte
}

func (v *fakeVolume) ReadDirID(id uint64) ([]apfs.Entry, error) { return v.dirs[id], nil }
func (v *fakeVolume) Readlink(id uint64) (string, error)        { return v.links[id], nil }
func (v *fakeVolume) Locate(id uint64) (*apfs.Location, error) {
	if l := v.files[id]; l != nil {
		return l, nil
	}
	return &apfs.Location{Mode: fs.ModeDir | 0o755}, nil
}

// put stores a stream in the image, in pieces with other bytes between them.
func (v *fakeVolume) put(b []byte, pieces int) (out []apfs.Extent) {
	for i := range pieces {
		part := b[len(b)*i/pieces : len(b)*(i+1)/pieces]
		if len(part) == 0 {
			continue
		}
		v.image = append(v.image, bytes.Repeat([]byte{0xAA}, 100+i)...)
		out = append(out, apfs.Extent{Offset: int64(len(v.image)), Length: int64(len(part))})
		v.image = append(v.image, part...)
	}
	return out
}

func deflate(b []byte) []byte {
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(b)
	w.Close()
	return z.Bytes()
}

func attribute(kind uint32, size int, data []byte) []byte {
	b := binary.LittleEndian.AppendUint32(nil, decmpfsMagic)
	b = binary.LittleEndian.AppendUint32(b, kind)
	return append(binary.LittleEndian.AppendUint64(b, uint64(size)), data...)
}

// fork is a resource fork of kind with b's chunks: zlib's, or stored ones behind marker.
func fork(kind uint32, b []byte, marker byte) []byte {
	var chunks [][]byte
	for at := 0; at < len(b); at += decmpfsChunk {
		c := b[at:min(at+decmpfsChunk, len(b))]
		if kind == 4 {
			chunks = append(chunks, deflate(c))
		} else {
			chunks = append(chunks, append([]byte{marker}, c...))
		}
	}
	var table, data []byte
	if kind == 4 {
		at := 4 + 8*len(chunks)
		for _, c := range chunks {
			table = binary.LittleEndian.AppendUint32(table, uint32(at))
			table = binary.LittleEndian.AppendUint32(table, uint32(len(c)))
			data = append(data, c...)
			at += len(c)
		}
		body := append(binary.LittleEndian.AppendUint32(nil, uint32(len(chunks))), append(table, data...)...)
		area := append(binary.BigEndian.AppendUint32(nil, uint32(len(body))), body...)
		head := make([]byte, 256)
		binary.BigEndian.PutUint32(head, 256)
		binary.BigEndian.PutUint32(head[8:], uint32(len(area)))
		return append(head, area...)
	}
	at := 4 * (len(chunks) + 1)
	for _, c := range chunks {
		table = binary.LittleEndian.AppendUint32(table, uint32(at))
		data = append(data, c...)
		at += len(c)
	}
	return append(binary.LittleEndian.AppendUint32(table, uint32(at)), data...)
}

func TestIndex(t *testing.T) {
	rnd := rand.New(rand.NewSource(7))
	random := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rnd.Intn(16)) // compresses
		}
		return b
	}
	v := &fakeVolume{dirs: map[uint64][]apfs.Entry{}, links: map[uint64]string{}, files: map[uint64]*apfs.Location{}, want: map[uint64][]byte{}}
	paths := map[string]uint64{}
	next := uint64(100)
	add := func(name string, kind uint32, b, stream []byte, pieces int, mode fs.FileMode) {
		next++
		v.files[next] = &apfs.Location{Mode: mode, UID: 0, GID: 80, Size: int64(len(b)), Method: kind, Stream: v.put(stream, pieces)}
		v.want[next] = b
		v.dirs[10] = append(v.dirs[10], apfs.Entry{Name: name, ID: next, Type: uint16(types.DT_REG)})
		paths["private/preboot/Cryptexes/OS/usr/"+name] = next
	}
	for i, n := range []int{1, 100, 65536, 65537, 300000} {
		b := random(n)
		add(fmt.Sprintf("plain%d", i), 0, b, b, 1+i%3, 0o644)
		add(fmt.Sprintf("zlib%d", i), 4, b, fork(4, b, 0), 1+i, 0o644)
		add(fmt.Sprintf("lzvn%d", i), 8, b, fork(8, b, 6), 1+i%2, 0o644)
		add(fmt.Sprintf("lzfse%d", i), 12, b, fork(12, b, 0), 3, 0o644)
		add(fmt.Sprintf("bitmap%d", i), 14, b, fork(14, b, 0xff), 2, 0o644)
	}
	b := random(3000)
	add("inline zlib", 3, b, attribute(3, len(b), deflate(b)), 1, 0o644)
	add("inline\tstored\\", 9, b, attribute(9, len(b), append([]byte{0xcc}, b...)), 2, fs.ModeSetuid|0o755)
	add("empty", 0, nil, nil, 1, 0o600)
	plain := paths["private/preboot/Cryptexes/OS/usr/plain4"]
	v.dirs[2] = []apfs.Entry{{Name: "usr", ID: 10, Type: uint16(types.DT_DIR)}, {Name: "ar.lproj", ID: 11, Type: uint16(types.DT_DIR)},
		{Name: "en.lproj", ID: 12, Type: uint16(types.DT_DIR)}, {Name: "link", ID: 13, Type: uint16(types.DT_LNK)}}
	v.dirs[11] = []apfs.Entry{{Name: "gone", ID: plain, Type: uint16(types.DT_REG)}}
	v.dirs[12] = []apfs.Entry{{Name: "again", ID: plain, Type: uint16(types.DT_REG)}}
	v.links[13] = "../usr/plain4"

	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	w := bufio.NewWriter(z)
	fmt.Fprintf(w, "%s\nipsw\thttps://example.com/x.ipsw\t123\nimage\tsystem\t\nimage\tos\t%s\n", indexMagic, cryptexPrefixes[0])
	x := &indexWriter{w: w, image: 1, prefix: cryptexPrefixes[0], first: map[uint64]string{}, langs: []string{"en"}}
	if err := x.dir(v, 2, ""); err != nil {
		t.Fatal(err)
	}
	w.Flush()
	z.Close()
	got, err := parseIndex(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if got.url != "https://example.com/x.ipsw" || got.size != 123 || len(got.images) != 2 || len(got.dirs) != 2 ||
		len(got.links) != 1 || got.links[0].target != "../usr/plain4" || len(got.hard) != 1 || len(got.names) != len(paths) {
		t.Fatalf("%+v", got)
	}
	for p := range got.files {
		if strings.Contains(p, "ar.lproj") {
			t.Fatal("kept another language")
		}
	}
	// The two names of plain4, whichever came first, are one file.
	paths["private/preboot/Cryptexes/OS/en.lproj/again"] = plain
	image := bytes.NewReader(v.image)
	for p, id := range paths {
		f := got.files[p]
		if f == nil {
			t.Fatalf("no %q", p)
		}
		want := v.want[id]
		if f.size != int64(len(want)) || f.mode != chmodBits(v.files[id].Mode) || f.image != 1 || f.gid != 80 {
			t.Fatalf("%q: %+v", p, f)
		}
		for i := range 60 {
			lo, hi := int64(0), f.size
			if i > 0 && f.size > 0 {
				lo = rnd.Int63n(f.size)
				hi = lo + rnd.Int63n(f.size-lo) + 1
			}
			b, err := f.read(image, lo, hi-lo)
			if err != nil || !bytes.Equal(b, want[lo:hi]) {
				t.Fatalf("%q [%d,%d): %v", p, lo, hi, err)
			}
		}
		if _, err := f.read(image, 0, f.size+1); err == nil {
			t.Fatalf("%q: read past its end", p)
		}
	}
}

func TestIndexRefusesBadLines(t *testing.T) {
	head := indexMagic + "\nipsw\tu\t1\nimage\ts\t\n"
	for _, body := range []string{"d\t755\t../up\n", "d\t755\t/abs\n", "f\t644\t0\t0\t1\t0\t0\t5+1\ta/../../b\n", "f\t644\t0\t0\t1\t3\t0\t5+1\ta\n",
		"f\t644\t0\t0\t1\t0\t0\t5-1\ta\n", "f\t644\t0\t0\t-1\t0\t0\t5+1\ta\n", "h\tnone\tb\n", "x\ty\tz\n", "d\t755\n"} {
		var out bytes.Buffer
		z := gzip.NewWriter(&out)
		z.Write([]byte(head + body))
		z.Close()
		if _, err := parseIndex(&out); err == nil {
			t.Errorf("took %q", body)
		}
	}
}
