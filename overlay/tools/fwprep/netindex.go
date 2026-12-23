// SPDX-License-Identifier: GPL-3.0-or-later

package main

// The index of an IPSW (docs/lazy-store.md in IpaEngine): every folder, link and file the root
// gets from it, and where the images hold each file's contents. With it a phone makes the empty
// root and fetches any piece of any file without reading the images' file systems, whose
// metadata is about 460 MB of the download. It has names, sizes, modes and offsets, no contents.
//
//	fwprep index [-device MODEL] [-ipsw URL|PATH] [-keys DIR] [-langs en,...] -o INDEX
//	fwprep index -from INDEX [-langs en,...] [-skip LIST] -o SMALLER
//
// The second makes an index with fewer entries from another, and reads nothing else: -skip is
// a list of files and folders to leave out, "root/PATH" lines (tools/slim/recipes/unused.txt).
//
// INDEX is gzip of lines of tab-separated fields:
//
//	ipaengine-index  1
//	ipsw   URL  SIZE
//	image  NAME  PREFIX                                  image 0, 1, ...: its place in the root
//	d  MODE  PATH                                        a folder
//	l  TARGET  PATH                                      a symbolic link
//	h  FIRST  PATH                                       another name of the file FIRST
//	f  MODE  UID  GID  SIZE  IMAGE  METHOD  STREAM  PATH a file
//
// Paths are the root's. METHOD is 0 or a decmpfs type (decmpfs.go), and STREAM the ranges of
// the image's plaintext that hold the contents or the compressed stream: "OFF+LEN,...".

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	apfs "github.com/blacktop/go-apfs"
	"github.com/blacktop/go-apfs/types"
)

const indexMagic = "ipaengine-index\t1"

type netImage struct {
	name   string // the IPSW's member
	prefix string // its place in the root, "" or ending in /
}

type netFile struct {
	mode     uint32 // permission and set-ID bits, as chmod takes them
	uid, gid uint32
	size     int64
	image    int
	method   uint32
	stream   []apfs.Extent
}

// trimIndex writes the index from to out without other languages' folders (langs, unless it is
// empty) and what the list skip names. A file whose first name goes is listed under the others.
func trimIndex(from, langs, skip, out string) error {
	x, err := readIndex(from)
	if err != nil {
		return err
	}
	var keep []string
	if langs != "" {
		keep = strings.Split(langs, ",")
	}
	drop := map[string]bool{}
	if skip != "" {
		b, err := os.ReadFile(skip)
		if err != nil {
			return err
		}
		for _, l := range strings.Split(string(b), "\n") {
			if l = strings.TrimSuffix(strings.TrimRight(l, "\r"), "/"); strings.HasPrefix(l, "root/") {
				drop[l[len("root/"):]] = true
			}
		}
	}
	gone := func(p string) bool {
		for q := p; q != "." && q != "/"; q = path.Dir(q) {
			if drop[q] || otherLanguage(path.Base(q), keep) {
				return true
			}
		}
		return false
	}
	f, err := os.Create(out + ".new")
	if err != nil {
		return err
	}
	defer f.Close()
	z, _ := gzip.NewWriterLevel(f, gzip.BestCompression)
	w := bufio.NewWriterSize(z, 1<<20)
	fmt.Fprintf(w, "%s\nipsw\t%s\t%d\n", indexMagic, x.url, x.size)
	for _, im := range x.images {
		fmt.Fprintf(w, "image\t%s\t%s\n", im.name, im.prefix)
	}
	var dirs, links, files int
	for _, e := range x.dirs {
		if !gone(e.path) {
			fmt.Fprintf(w, "d\t%o\t%s\n", e.mode, indexEscape.Replace(e.path))
			dirs++
		}
	}
	for _, e := range x.links {
		if !gone(e.path) {
			fmt.Fprintf(w, "l\t%s\t%s\n", indexEscape.Replace(e.target), indexEscape.Replace(e.path))
			links++
		}
	}
	first := map[*netFile]string{}
	names := append([]string{}, x.names...)
	for _, e := range x.hard {
		names = append(names, e.path)
	}
	for _, p := range names {
		if gone(p) {
			continue
		}
		files++
		n := x.files[p]
		if f := first[n]; f != "" {
			fmt.Fprintf(w, "h\t%s\t%s\n", indexEscape.Replace(f), indexEscape.Replace(p))
			continue
		}
		first[n] = p
		var stream []string
		for _, s := range n.stream {
			stream = append(stream, fmt.Sprintf("%d+%d", s.Offset, s.Length))
		}
		fmt.Fprintf(w, "f\t%o\t%d\t%d\t%d\t%d\t%d\t%s\t%s\n", n.mode, n.uid, n.gid, n.size, n.image, n.method,
			strings.Join(stream, ","), indexEscape.Replace(p))
	}
	if err := errors.Join(w.Flush(), z.Close(), f.Sync(), f.Close()); err != nil {
		return err
	}
	fmt.Printf("%d folders, %d links, %d files\n", dirs, links, files)
	return os.Rename(out+".new", out)
}

// netIndex is a read index. files has a file under each of its names.
type netIndex struct {
	url    string
	size   int64
	images []netImage
	dirs   []netEntry // parents first
	links  []netEntry
	hard   []netEntry
	names  []string // of files, in the index's order, without hard's
	files  map[string]*netFile
}

type netEntry struct {
	path, target string
	mode         uint32
}

var indexEscape = strings.NewReplacer("\\", "\\\\", "\t", "\\t", "\n", "\\n", "\r", "\\r")

func indexUnescape(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	return strings.NewReplacer("\\\\", "\\", "\\t", "\t", "\\n", "\n", "\\r", "\r").Replace(s)
}

// chmodBits is m's permission, set-ID and sticky bits as chmod's number.
func chmodBits(m fs.FileMode) uint32 {
	bits := uint32(m.Perm())
	for _, b := range []struct {
		m fs.FileMode
		n uint32
	}{{fs.ModeSetuid, 0o4000}, {fs.ModeSetgid, 0o2000}, {fs.ModeSticky, 0o1000}} {
		if m&b.m != 0 {
			bits |= b.n
		}
	}
	return bits
}

// otherLanguage tells whether name is a LANG.lproj folder of a language not in langs, as slim
// pack -langs does. nil keeps every language.
func otherLanguage(name string, langs []string) bool {
	l, ok := strings.CutSuffix(name, ".lproj")
	if !ok || l == "Base" || langs == nil {
		return false
	}
	for _, k := range langs {
		if l == k || strings.HasPrefix(l, k+"_") || strings.HasPrefix(l, k+"-") || k == "en" && l == "English" {
			return false
		}
	}
	return true
}

// locator is what the index needs of a volume (go-apfs-locate.patch).
type locator interface {
	ReadDirID(id uint64) ([]apfs.Entry, error)
	Readlink(id uint64) (string, error)
	Locate(id uint64) (*apfs.Location, error)
}

type indexWriter struct {
	w      *bufio.Writer
	langs  []string
	image  int
	prefix string
	filter entryFilter
	first  map[uint64]string
	counts struct{ dirs, links, files, hard int }
	bytes  int64
}

func (x *indexWriter) dir(v locator, id uint64, rel string) error {
	entries, err := v.ReadDirID(id)
	if err != nil {
		return fmt.Errorf("%s: %w", rel, err)
	}
	if x.filter != nil {
		entries = x.filter(rel, entries)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	for _, e := range entries {
		at := path.Join(rel, e.Name)
		name := indexEscape.Replace(x.prefix + at)
		switch e.Type {
		case uint16(types.DT_DIR):
			if otherLanguage(e.Name, x.langs) {
				continue
			}
			loc, err := v.Locate(e.ID)
			if err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
			x.counts.dirs++
			fmt.Fprintf(x.w, "d\t%o\t%s\n", chmodBits(loc.Mode), name)
			if err := x.dir(v, e.ID, at); err != nil {
				return err
			}
		case uint16(types.DT_LNK):
			if otherLanguage(e.Name, x.langs) {
				continue
			}
			target, err := v.Readlink(e.ID)
			if err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
			x.counts.links++
			fmt.Fprintf(x.w, "l\t%s\t%s\n", indexEscape.Replace(target), name)
		case uint16(types.DT_REG):
			if first := x.first[e.ID]; first != "" {
				x.counts.hard++
				fmt.Fprintf(x.w, "h\t%s\t%s\n", first, name)
				continue
			}
			x.first[e.ID] = name
			loc, err := v.Locate(e.ID)
			if err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
			x.counts.files++
			x.bytes += loc.Size
			var stream []string
			for _, s := range loc.Stream {
				stream = append(stream, fmt.Sprintf("%d+%d", s.Offset, s.Length))
			}
			fmt.Fprintf(x.w, "f\t%o\t%d\t%d\t%d\t%d\t%d\t%s\t%s\n", chmodBits(loc.Mode), loc.UID, loc.GID,
				loc.Size, x.image, loc.Method, strings.Join(stream, ","), name)
			if n := x.counts.files; n%20000 == 0 {
				fmt.Fprintf(os.Stderr, "index: %d files\n", n)
			}
		}
	}
	return nil
}

func indexCmd(args []string) error {
	fl := flag.NewFlagSet("index", flag.ExitOnError)
	device := fl.String("device", phoneDevice, "the device the firmware is for")
	source := fl.String("ipsw", defaultIPSW, "the IPSW: an http(s) URL (slim mirror's) or a local file")
	name := fl.String("url", defaultIPSW, "the IPSW's URL on Apple's CDN, which the index names")
	keys := fl.String("keys", ".", "the folder for the images' keys from Apple's key server")
	langs := fl.String("langs", "", "leave out the .lproj folders of other languages")
	from := fl.String("from", "", "an index to leave entries out of, in place of reading the IPSW")
	skip := fl.String("skip", "", "with -from: a list of files and folders to leave out")
	out := fl.String("o", "", "the index to write")
	fl.Parse(args)
	fw, ok := firmwares[*device]
	if !ok || *out == "" || fl.NArg() != 0 {
		usage()
	}
	if *from != "" {
		return trimIndex(*from, *langs, *skip, *out)
	}
	base, size, err := openIPSW(*source)
	if err != nil {
		return err
	}
	if size != fw.ipswSize {
		return fmt.Errorf("wrong IPSW size: %d (expected %d)", size, fw.ipswSize)
	}
	rec := &recorder{ReaderAt: base}
	ipsw, err := parseLocalIPSW(rec, size, fw.members())
	if err != nil {
		return err
	}
	images := []netImage{{fw.systemImage, ""}}
	if fw.cryptexImage != "" {
		images = append(images, netImage{fw.cryptexImage, cryptexPrefixes[0]})
	}
	f, err := os.Create(*out + ".new")
	if err != nil {
		return err
	}
	defer f.Close()
	z, _ := gzip.NewWriterLevel(f, gzip.BestCompression)
	w := bufio.NewWriterSize(z, 1<<20)
	fmt.Fprintf(w, "%s\nipsw\t%s\t%d\n", indexMagic, *name, size)
	for _, im := range images {
		fmt.Fprintf(w, "image\t%s\t%s\n", im.name, im.prefix)
	}
	for i, im := range images {
		v, err := openVolume(ipsw, im.name, *keys)
		if err != nil {
			return err
		}
		cache := ""
		if i == len(images)-1 {
			cache = iosCacheDir
		}
		x := &indexWriter{w: w, image: i, prefix: im.prefix, first: map[uint64]string{},
			filter: installEntries(i == 0, cache)}
		if *langs != "" {
			x.langs = strings.Split(*langs, ",")
		}
		if err := x.dir(v.fs, types.ROOT_DIR_INO_NUM, ""); err != nil {
			return fmt.Errorf("%s: %w", im.name, err)
		}
		fmt.Printf("%s: %d folders, %d links, %d files (%.1f MB), %d more names; %.1f MB read in all\n", im.name,
			x.counts.dirs, x.counts.links, x.counts.files, float64(x.bytes)/1e6, x.counts.hard,
			float64(spanBytes(rec.merged()))/1e6)
	}
	if err := errors.Join(w.Flush(), z.Close(), f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(*out+".new", *out)
}

// openIPSW opens an IPSW at an http(s) URL or in a local file.
func openIPSW(source string) (io.ReaderAt, int64, error) {
	if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
		h, err := openHTTP(source)
		if err != nil {
			return nil, 0, err
		}
		return h, h.size, nil
	}
	f, err := os.Open(source)
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, info.Size(), nil
}

// Reading -------------------------------------------------------------------------------

func readIndex(name string) (*netIndex, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	x, err := parseIndex(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return x, nil
}

func parseIndex(r io.Reader) (*netIndex, error) {
	z, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(z)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	if !sc.Scan() || sc.Text() != indexMagic {
		return nil, errors.New("not an index of this version")
	}
	x := &netIndex{files: map[string]*netFile{}}
	for n := 2; sc.Scan(); n++ {
		if err := x.line(strings.Split(sc.Text(), "\t")); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if x.url == "" || len(x.images) == 0 {
		return nil, errors.New("no IPSW or images")
	}
	return x, nil
}

func (x *netIndex) line(c []string) error {
	fields := map[string]int{"ipsw": 3, "image": 3, "d": 3, "l": 3, "h": 3, "f": 9}
	if len(c) != fields[c[0]] {
		return fmt.Errorf("bad line %q", strings.Join(c, "\t"))
	}
	last := indexUnescape(c[len(c)-1])
	if len(c[0]) == 1 && !fs.ValidPath(last) {
		return fmt.Errorf("unsafe path %q", last)
	}
	var err error
	number := func(s string, base, bits int) uint64 {
		v, e := strconv.ParseUint(s, base, bits)
		if e != nil && err == nil {
			err = e
		}
		return v
	}
	switch c[0] {
	case "ipsw":
		x.url, x.size = c[1], int64(number(c[2], 10, 63))
	case "image":
		x.images = append(x.images, netImage{c[1], c[2]})
	case "d":
		x.dirs = append(x.dirs, netEntry{path: last, mode: uint32(number(c[1], 8, 12))})
	case "l":
		x.links = append(x.links, netEntry{path: last, target: indexUnescape(c[1])})
	case "h":
		first := x.files[indexUnescape(c[1])]
		if first == nil {
			return fmt.Errorf("%s: another name of no file", last)
		}
		x.files[last] = first
		x.hard = append(x.hard, netEntry{path: last, target: indexUnescape(c[1])})
	case "f":
		f := &netFile{mode: uint32(number(c[1], 8, 12)), uid: uint32(number(c[2], 10, 32)), gid: uint32(number(c[3], 10, 32)),
			size: int64(number(c[4], 10, 63)), image: int(number(c[5], 10, 8)), method: uint32(number(c[6], 10, 32))}
		if c[7] != "" {
			for _, s := range strings.Split(c[7], ",") {
				off, n, ok := strings.Cut(s, "+")
				if !ok {
					return fmt.Errorf("%s: bad range %q", last, s)
				}
				f.stream = append(f.stream, apfs.Extent{Offset: int64(number(off, 10, 62)), Length: int64(number(n, 10, 62))})
			}
		}
		if f.image >= len(x.images) {
			return fmt.Errorf("%s: no image %d", last, f.image)
		}
		x.files[last] = f
		x.names = append(x.names, last)
	}
	return err
}

// extents reads a stream that lies in ranges of an image.
type extents struct {
	image  io.ReaderAt
	ranges []apfs.Extent
}

func (e extents) size() (n int64) {
	for _, r := range e.ranges {
		n += r.Length
	}
	return n
}

func (e extents) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for _, r := range e.ranges {
		if off >= r.Length {
			off -= r.Length
			continue
		}
		want := min(int64(len(p)-n), r.Length-off)
		got, err := e.image.ReadAt(p[n:n+int(want)], r.Offset+off)
		n += got
		if int64(got) < want {
			if err == nil || err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return n, err
		}
		off = 0
		if n == len(p) {
			return n, nil
		}
	}
	return n, io.EOF
}

// read gives [off, off+n) of f's contents, from image, the plaintext of the image it is in.
func (f *netFile) read(image io.ReaderAt, off, n int64) ([]byte, error) {
	if off < 0 || n < 0 || off > f.size || n > f.size-off {
		return nil, fmt.Errorf("[%d, +%d) of a file of %d bytes", off, n, f.size)
	}
	if n == 0 {
		return nil, nil
	}
	s := extents{image, f.stream}
	if f.method == 0 {
		b := make([]byte, n)
		if _, err := s.ReadAt(b, off); err != nil {
			return nil, err
		}
		return b, nil
	}
	if !decmpfsInResource(f.method) {
		attr := make([]byte, s.size())
		if _, err := s.ReadAt(attr, 0); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		kind, size, err := decmpfsHeader(attr)
		if err != nil {
			return nil, err
		}
		if kind != f.method || int64(size) != f.size || size > decmpfsMaxInline {
			return nil, fmt.Errorf("decmpfs type %d of %d bytes where the index has type %d of %d", kind, size, f.method, f.size)
		}
		b, err := decmpfsBlock(kind, attr[16:], int(size))
		if err != nil {
			return nil, err
		}
		return bytes.Clone(b[off : off+n]), nil
	}
	chunks, err := decmpfsChunks(f.method, s, s.size(), uint64(f.size))
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, n)
	for i := off / decmpfsChunk; i*decmpfsChunk < off+n; i++ {
		in := make([]byte, chunks[i][1])
		if _, err := s.ReadAt(in, chunks[i][0]); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		at := i * decmpfsChunk
		b, err := decmpfsBlock(f.method, in, int(min(decmpfsChunk, f.size-at)))
		if err != nil {
			return nil, fmt.Errorf("chunk %d: %w", i, err)
		}
		out = append(out, b[max(off, at)-at:min(off+n, at+int64(len(b)))-at]...)
	}
	return out, nil
}
