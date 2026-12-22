// slim makes a slim iOS root: every folder, link and file of the full root, but only the
// parts iOS was measured to read hold data; the rest of each file is a hole.
//
//	slim pack -tar SYSTEM.tar -pages PAGES.json[,PAGES.json] [-block 1M] [-small 64K] [-exec] -o SLIM.tar
//	slim unpack -C DIR [-listen ADDR] < SLIM.tar
//	slim send -to ADDR SLIM.tar
//	slim scan -C DIR [-min 64K] -o DATA.json
//	slim mirror -url URL -cache FILE -limit MB (mirror.go)
//
// pack reads the full root's tar (as scripts/import-idroid-firmware.sh copies it) and page
// measurements (tools/measure/pages), and writes a tar whose files carry only their data
// ranges: PAX records IPA.size (the file's size) and IPA.map ("off+len,...", the ranges the
// entry's data fills, in order). The dyld cache keeps every -block a measured page lies in;
// other files that were read are whole, and so are unread ones up to -small (and, with -exec,
// unread executables) and fwprep's backups (*.orig), which it reads on the phone. unpack writes such a tar into DIR, with holes for the rest; with -listen
// it takes the tar from one TCP connection (slim send) and answers once all is written.
// scan lists the data ranges (not holes) of the files of DIR/root larger than -min, in the
// page measurements' JSON: pack -pages takes it, to repack what a phone has now.
package main

import (
	"archive/tar"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "pack":
		err = pack(os.Args[2:])
	case "unpack":
		err = unpack(os.Args[2:])
	case "send":
		err = send(os.Args[2:])
	case "scan":
		err = scan(os.Args[2:])
	case "serve":
		err = serve(os.Args[2:])
	case "mirror":
		err = mirror(os.Args[2:])
	case "profile":
		err = profile(os.Args[2:])
	case "thin":
		err = thin(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "slim:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: slim pack -tar SYSTEM.tar -pages PAGES.json[,...] [-block 1M] [-small 64K] [-exec] [-langs en,...] [-skip LIST] [-names] -o SLIM.tar")
	fmt.Fprintln(os.Stderr, "       slim unpack -C DIR [-listen ADDR] < SLIM.tar")
	fmt.Fprintln(os.Stderr, "       slim send -to ADDR SLIM.tar")
	fmt.Fprintln(os.Stderr, "       slim scan -C DIR [-min 64K] -o DATA.json")
	fmt.Fprintln(os.Stderr, "       slim serve -tar SYSTEM.tar [-addr 127.0.0.1:47124]")
	fmt.Fprintln(os.Stderr, "       slim mirror -url URL -cache FILE -limit MB [-addr 127.0.0.1:47125]")
	fmt.Fprintln(os.Stderr, "       slim thin -C DIR")
	fmt.Fprintln(os.Stderr, "       slim profile -o PROFILE FETCH.log...")
	os.Exit(2)
}

type span struct{ off, n int64 }

// readPages gives the measured pages of each file, as 4 KiB page numbers.
func readPages(files string) (map[string]map[int64]bool, error) {
	out := map[string]map[int64]bool{}
	for _, f := range strings.Split(files, ",") {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var r struct {
			Used []struct {
				Path   string     `json:"path"`
				Ranges [][2]int64 `json:"ranges"`
			} `json:"used"`
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		for _, u := range r.Used {
			s := out[u.Path]
			if s == nil {
				s = map[int64]bool{}
				out[u.Path] = s
			}
			for _, rg := range u.Ranges {
				for p := rg[0] / 4096; p < (rg[0]+rg[1]+4095)/4096; p++ {
					s[p] = true
				}
			}
		}
	}
	return out, nil
}

// blocks gives the spans of the blocks of size block that hold a measured page.
func blocks(pages map[int64]bool, block, size int64) []span {
	var starts []int64
	seen := map[int64]bool{}
	for p := range pages {
		if b := p * 4096 / block; !seen[b] {
			seen[b] = true
			starts = append(starts, b)
		}
	}
	sort.Slice(starts, func(i, j int) bool { return starts[i] < starts[j] })
	var out []span
	for _, b := range starts {
		off, end := b*block, min((b+1)*block, size)
		if off >= size {
			continue
		}
		if len(out) > 0 && out[len(out)-1].off+out[len(out)-1].n == off {
			out[len(out)-1].n += end - off
		} else {
			out = append(out, span{off, end - off})
		}
	}
	return out
}

func parseSize(s string) (int64, error) {
	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "K"):
		mult, s = 1<<10, s[:len(s)-1]
	case strings.HasSuffix(s, "M"):
		mult, s = 1<<20, s[:len(s)-1]
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n * mult, err
}

func pack(args []string) error {
	var in, pagesArg, out string
	var langs []string
	var skip map[string]bool
	block, small := int64(1<<20), int64(64<<10)
	exec, lazy := false, false
	for i := 0; i < len(args); i++ {
		next := func() string {
			i++
			if i >= len(args) {
				usage()
			}
			return args[i]
		}
		var err error
		switch args[i] {
		case "-tar":
			in = next()
		case "-pages":
			pagesArg = next()
		case "-o":
			out = next()
		case "-block":
			block, err = parseSize(next())
		case "-small":
			small, err = parseSize(next())
		case "-exec":
			exec = true
		case "-names":
			lazy = true
		case "-langs":
			langs = strings.Split(next(), ",")
		case "-skip":
			skip, err = readSkip(next())
		default:
			usage()
		}
		if err != nil {
			return err
		}
	}
	if in == "" || pagesArg == "" || out == "" || block < 4096 || block%4096 != 0 {
		usage()
	}
	pages, err := readPages(pagesArg)
	if err != nil {
		return err
	}
	src, err := os.Open(in)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.Create(out)
	if err != nil {
		return err
	}
	tr, tw := tar.NewReader(src), tar.NewWriter(dst)
	var whole, partial, holes, files, dirs, links, dropped, skipped int
	var kept, size int64
	// With -names, entries without data go to the list; a folder waits until something in it is
	// kept.
	var names []lazyName
	waiting := map[string]*tar.Header{}
	write := func(h *tar.Header) error {
		var up []*tar.Header
		for d := path.Dir(h.Name); d != "." && d != "/"; d = path.Dir(d) {
			if w := waiting[d]; w != nil {
				up = append(up, w)
				delete(waiting, d)
			}
		}
		for i := len(up) - 1; i >= 0; i-- {
			if err := tw.WriteHeader(up[i]); err != nil {
				return err
			}
		}
		return tw.WriteHeader(h)
	}
	canWait := func(h *tar.Header) bool {
		p := strings.TrimSuffix(strings.TrimPrefix(h.Name, "root/"), "/")
		return lazy && strings.HasPrefix(h.Name, "root/") && canBeLazy(p, h.Linkname)
	}
	leave := func(kind byte, h *tar.Header, size int64) {
		names = append(names, lazyName{kind, uint32(h.Mode) & 0o777, h.ModTime, size,
			strings.TrimSuffix(strings.TrimPrefix(h.Name, "root/"), "/"), h.Linkname})
	}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(h.Name, "./")
		if strings.HasPrefix(name, "root/private/var/") || strings.HasPrefix(name, "root/private/xarts/") {
			continue
		}
		if langs != nil && otherLang(name, langs) {
			dropped++
			continue
		}
		if skips(skip, name) {
			skipped++
			continue
		}
		o := &tar.Header{Typeflag: h.Typeflag, Name: name, Linkname: h.Linkname, Mode: h.Mode,
			ModTime: h.ModTime, Format: tar.FormatPAX}
		switch h.Typeflag {
		case tar.TypeDir:
			dirs++
			if canWait(o) {
				waiting[strings.TrimSuffix(name, "/")] = o
			} else if err := write(o); err != nil {
				return err
			}
			continue
		case tar.TypeSymlink:
			links++
			if canWait(o) {
				leave('l', o, 0)
			} else if err := write(o); err != nil {
				return err
			}
			continue
		case tar.TypeReg, tar.TypeRegA:
			o.Typeflag = tar.TypeReg
		default:
			return fmt.Errorf("%s: entry type %q not handled", name, h.Typeflag)
		}
		files++
		size += h.Size
		var spans []span
		p, read := pages[strings.TrimSuffix(name, "/")]
		switch {
		case read && strings.Contains(name, "/com.apple.dyld/"):
			spans = blocks(p, block, h.Size)
		case read, h.Size <= small, exec && h.Mode&0o111 != 0, strings.HasSuffix(name, ".orig"):
			if h.Size > 0 {
				spans = []span{{0, h.Size}}
			}
		}
		var n int64
		var m []string
		for _, s := range spans {
			n += s.n
			m = append(m, fmt.Sprintf("%d+%d", s.off, s.n))
		}
		switch {
		case n == h.Size:
			whole++
			o.Size = h.Size
		default:
			if n == 0 {
				holes++
			} else {
				partial++
			}
			o.Size = n
			o.PAXRecords = map[string]string{"IPA.size": strconv.FormatInt(h.Size, 10), "IPA.map": strings.Join(m, ",")}
		}
		kept += n
		if n == 0 && canWait(o) {
			leave('f', o, h.Size)
			continue
		}
		if err := write(o); err != nil {
			return err
		}
		if n == h.Size {
			if _, err := io.Copy(tw, tr); err != nil {
				return err
			}
			continue
		}
		var at int64
		for _, s := range spans {
			if _, err := io.CopyN(io.Discard, tr, s.off-at); err != nil {
				return err
			}
			if _, err := io.CopyN(tw, tr, s.n); err != nil {
				return err
			}
			at = s.off + s.n
		}
	}
	for _, h := range waiting {
		leave('d', h, 0)
	}
	if lazy {
		b, err := encodeNames(names)
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: namesFile, Mode: 0o600, Size: int64(len(b)),
			ModTime: time.Now(), Format: tar.FormatPAX}); err != nil {
			return err
		}
		if _, err := tw.Write(b); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	fmt.Printf("%d dirs, %d links, %d files (%.1f MB): %d whole, %d partial, %d holes only; data kept %.1f MB\n",
		dirs, links, files, mb(size), whole, partial, holes, mb(kept))
	if lazy {
		fmt.Printf("%d entries only listed in %s\n", len(names), namesFile)
	}
	if langs != nil {
		fmt.Printf("%d entries in other languages' .lproj folders left out\n", dropped)
	}
	if skip != nil {
		fmt.Printf("%d entries of the -skip list left out\n", skipped)
	}
	return nil
}

// readSkip reads a list of files and folders, one path a line (recipes/unused.txt).
func readSkip(file string) (map[string]bool, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	skip := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSuffix(strings.TrimRight(l, "\r"), "/"); l != "" {
			skip[l] = true
		}
	}
	return skip, nil
}

// skips tells whether name, or a folder it is in, is in skip.
func skips(skip map[string]bool, name string) bool {
	if skip == nil {
		return false
	}
	for name = strings.TrimSuffix(name, "/"); name != ""; {
		if skip[name] {
			return true
		}
		i := strings.LastIndexByte(name, '/')
		if i < 0 {
			break
		}
		name = name[:i]
	}
	return false
}

// otherLang tells whether name is in a LANG.lproj folder of a language not in langs. Base is
// always kept; "en" keeps en, en_GB, en-GB and English.
func otherLang(name string, langs []string) bool {
	for _, c := range strings.Split(name, "/") {
		l, ok := strings.CutSuffix(c, ".lproj")
		if !ok || l == "Base" {
			continue
		}
		keep := false
		for _, k := range langs {
			if l == k || strings.HasPrefix(l, k+"_") || strings.HasPrefix(l, k+"-") || k == "en" && l == "English" {
				keep = true
				break
			}
		}
		if !keep {
			return true
		}
	}
	return false
}

func unpack(args []string) error {
	var dirArg, listen string
	for i := 0; i+1 < len(args); i += 2 {
		switch args[i] {
		case "-C":
			dirArg = args[i+1]
		case "-listen":
			listen = args[i+1]
		default:
			usage()
		}
	}
	if dirArg == "" || len(args)%2 != 0 {
		usage()
	}
	dir, err := filepath.Abs(dirArg)
	if err != nil {
		return err
	}
	if listen == "" {
		summary, err := extract(dir, os.Stdin)
		if err == nil {
			fmt.Println(summary)
		}
		return err
	}
	// One connection from slim send: the tar, then this side's answer once all is written.
	// "@name" is an abstract Unix socket (adb forward tcp:PORT localabstract:name), which no
	// network firewall rule applies to; anything else is a TCP address.
	network := "tcp"
	if strings.HasPrefix(listen, "@") {
		network = "unix"
	}
	ln, err := net.Listen(network, listen)
	if err != nil {
		return err
	}
	fmt.Println("listening on", listen)
	conn, err := ln.Accept()
	ln.Close()
	if err != nil {
		return err
	}
	defer conn.Close()
	summary, err := extract(dir, conn)
	if err != nil {
		fmt.Fprintf(conn, "error: %v\n", err)
		return err
	}
	fmt.Println(summary)
	fmt.Fprintf(conn, "ok: %s\n", summary)
	return nil
}

// send sends file to a slim unpack -listen at addr and prints its answer.
func send(args []string) error {
	if len(args) != 3 || args[0] != "-to" {
		usage()
	}
	f, err := os.Open(args[2])
	if err != nil {
		return err
	}
	defer f.Close()
	conn, err := net.Dial("tcp", args[1])
	if err != nil {
		return err
	}
	defer conn.Close()
	start := time.Now()
	n, err := io.Copy(conn, f)
	if err != nil {
		return err
	}
	fmt.Printf("sent %.1f MB in %.0fs; waiting for the phone\n", mb(n), time.Since(start).Seconds())
	answer, _ := io.ReadAll(conn)
	fmt.Print(string(answer))
	if !strings.HasPrefix(string(answer), "ok:") {
		return fmt.Errorf("the phone did not confirm")
	}
	return nil
}

// extract writes the slim tar from in into dir.
func extract(dir string, in io.Reader) (string, error) {
	// Another root's: this one brings its own, or has none.
	os.Remove(filepath.Join(dir, namesFile))
	os.Remove(filepath.Join(dir, namesIndex))
	tr := tar.NewReader(in)
	type stamp struct {
		path string
		mode os.FileMode
		t    time.Time
	}
	var dirTimes []stamp
	var files, dirs, links int
	var data int64
	start := time.Now()
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		path := filepath.Join(dir, h.Name)
		if path != dir && !strings.HasPrefix(path, dir+string(filepath.Separator)) {
			return "", fmt.Errorf("%s: outside %s", h.Name, dir)
		}
		mode := os.FileMode(h.Mode).Perm()
		switch h.Typeflag {
		case tar.TypeDir:
			dirs++
			if err := os.MkdirAll(path, 0o700); err != nil {
				return "", err
			}
			os.Chmod(path, 0o700) // its own mode once its entries are in
			dirTimes = append(dirTimes, stamp{path, mode, h.ModTime})
		case tar.TypeSymlink:
			links++
			os.Remove(path)
			if err := os.Symlink(h.Linkname, path); err != nil {
				return "", err
			}
		case tar.TypeReg, tar.TypeRegA:
			files++
			n, err := writeFile(path, h, tr)
			if err != nil {
				return "", fmt.Errorf("%s: %w", h.Name, err)
			}
			data += n
			if err := os.Chmod(path, mode); err != nil {
				return "", err
			}
			os.Chtimes(path, h.ModTime, h.ModTime)
		default:
			return "", fmt.Errorf("%s: entry type %q not handled", h.Name, h.Typeflag)
		}
		if (files+dirs+links)%50000 == 0 {
			fmt.Printf("%6.0fs  %d entries, %.1f MB\n", time.Since(start).Seconds(), files+dirs+links, mb(data))
		}
	}
	for i := len(dirTimes) - 1; i >= 0; i-- {
		d := dirTimes[i]
		if err := os.Chmod(d.path, d.mode); err != nil {
			return "", err
		}
		os.Chtimes(d.path, d.t, d.t)
	}
	return fmt.Sprintf("%d dirs, %d links, %d files, %.1f MB written", dirs, links, files, mb(data)), nil
}

// writeFile writes an entry's data at the offsets its IPA.map gives, with IPA.size as the
// file's size, or, without them, as a plain file.
func writeFile(path string, h *tar.Header, r io.Reader) (int64, error) {
	os.Remove(path)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	sizeRec, ok := h.PAXRecords["IPA.size"]
	if !ok {
		n, err := io.Copy(f, r)
		return n, err
	}
	size, err := strconv.ParseInt(sizeRec, 10, 64)
	if err != nil {
		return 0, err
	}
	var n int64
	if m := h.PAXRecords["IPA.map"]; m != "" {
		for _, s := range strings.Split(m, ",") {
			off, l, ok := strings.Cut(s, "+")
			if !ok {
				return n, fmt.Errorf("bad IPA.map %q", s)
			}
			o, err1 := strconv.ParseInt(off, 10, 64)
			k, err2 := strconv.ParseInt(l, 10, 64)
			if err1 != nil || err2 != nil {
				return n, fmt.Errorf("bad IPA.map %q", s)
			}
			if _, err := f.Seek(o, io.SeekStart); err != nil {
				return n, err
			}
			w, err := io.CopyN(f, r, k)
			n += w
			if err != nil {
				return n, err
			}
		}
	}
	return n, f.Truncate(size)
}

// scan writes the data ranges of DIR/root's regular files larger than -min (SEEK_DATA and
// SEEK_HOLE), private/var and private/xarts left out, as {"used":[{"path","ranges"}]}.
func scan(args []string) error {
	var dirArg, out string
	min := int64(64 << 10)
	for i := 0; i+1 < len(args); i += 2 {
		var err error
		switch args[i] {
		case "-C":
			dirArg = args[i+1]
		case "-o":
			out = args[i+1]
		case "-min":
			min, err = parseSize(args[i+1])
		default:
			usage()
		}
		if err != nil {
			return err
		}
	}
	if dirArg == "" || out == "" || len(args)%2 != 0 {
		usage()
	}
	type used struct {
		Path   string     `json:"path"`
		Ranges [][2]int64 `json:"ranges"`
	}
	var list []used
	var data int64
	root := filepath.Join(dirArg, "root")
	err := filepath.Walk(root, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dirArg, path)
		rel = filepath.ToSlash(rel)
		if fi.IsDir() && (rel == "root/private/var" || rel == "root/private/xarts") {
			return filepath.SkipDir
		}
		if !fi.Mode().IsRegular() || fi.Size() <= min {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		var rs [][2]int64
		for off := int64(0); off < fi.Size(); {
			start, err := f.Seek(off, 3) // SEEK_DATA
			if err != nil {
				break // ENXIO: no data past off
			}
			end, err := f.Seek(start, 4) // SEEK_HOLE
			if err != nil {
				return fmt.Errorf("%s: %w", rel, err)
			}
			rs = append(rs, [2]int64{start, end - start})
			data += end - start
			off = end
		}
		if len(rs) > 0 {
			list = append(list, used{rel, rs})
		}
		return nil
	})
	if err != nil {
		return err
	}
	b, err := json.Marshal(map[string][]used{"used": list})
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, b, 0o644); err != nil {
		return err
	}
	fmt.Printf("%d files with data over %d bytes, %.1f MB of data\n", len(list), min, mb(data))
	return nil
}

func mb(n int64) float64 { return float64(n) / (1 << 20) }
