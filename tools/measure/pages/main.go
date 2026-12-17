// pages reports which parts of files are in Linux's page cache (mincore), without reading
// them. After a restart, that is what has been read since.
//
//	pages [-o pages.json] [-evict] [-watch MAX] [-stop FILE] PATH...
//
// -evict first drops the files' pages from the cache (fadvise DONTNEED; pages in use stay)
// and says how much is left, so that what follows is what has been read since.
//
// PATH is a file or a directory (walked; symlinks are not followed). With -watch, it samples
// again and again until MAX has passed or FILE exists, and reports every page seen resident
// in any sample (Android drops pages under memory pressure, so one sample misses some). The
// JSON lists every file with such pages and their byte ranges; stdout gets the totals.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

// Files at least this large stay mapped between samples.
const keepMapped = 32 << 20

type entry struct {
	path string
	size int64
	m    []byte // the mapping, for a large file
	seen []byte // per page: 1 once resident in any sample
}

type file struct {
	Path     string     `json:"path"`
	Size     int64      `json:"size"`
	Resident int64      `json:"resident"`
	Ranges   [][2]int64 `json:"ranges"` // [offset, length]
}

type report struct {
	PageSize      int    `json:"pageSize"`
	Samples       int    `json:"samples"`
	Seconds       int    `json:"seconds"`
	Files         int    `json:"files"`
	Bytes         int64  `json:"bytes"`
	ResidentFiles int    `json:"residentFiles"`
	Resident      int64  `json:"resident"`
	Errors        int    `json:"errors"`
	Used          []file `json:"used"`
}

var (
	page = os.Getpagesize()
	vec  []byte
)

func main() {
	out := flag.String("o", "pages.json", "output file")
	watch := flag.Duration("watch", 0, "keep sampling for at most this long")
	stop := flag.String("stop", "", "with -watch: stop once this file exists")
	evict := flag.Bool("evict", false, "drop the files' pages from the cache first")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: pages [-o pages.json] [-evict] [-watch MAX] [-stop FILE] PATH...")
		os.Exit(2)
	}
	r := report{PageSize: page, Used: []file{}}
	var files []*entry
	for _, root := range flag.Args() {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				r.Errors++
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				r.Errors++
				return nil
			}
			r.Files++
			r.Bytes += info.Size()
			if info.Size() > 0 {
				files = append(files, &entry{path: p, size: info.Size()})
			}
			return nil
		})
	}
	if *stop != "" {
		os.Remove(*stop)
	}
	if *evict {
		var left int64
		for _, e := range files {
			e.drop()
			left += e.resident()
		}
		fmt.Printf("evicted %d files; %.1f MB still resident\n", len(files), mb(left))
	}
	start := time.Now()
	var union int64
	for {
		var now int64
		for _, e := range files {
			got, added := e.sample()
			now += got
			union += added
		}
		r.Samples++
		if *watch == 0 {
			break
		}
		t := time.Since(start)
		fmt.Printf("%5.0fs  resident now %7.1f MB  seen %7.1f MB\n", t.Seconds(), mb(now), mb(union))
		if t >= *watch {
			break
		}
		if _, err := os.Stat(*stop); *stop != "" && err == nil {
			break
		}
		time.Sleep(time.Second)
	}
	r.Seconds = int(time.Since(start).Seconds())
	for _, e := range files {
		if f := e.report(); f.Resident > 0 {
			r.ResidentFiles++
			r.Resident += f.Resident
			r.Used = append(r.Used, f)
		}
	}
	b, _ := json.Marshal(r)
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%d files (%.1f MB), %d with resident pages (%.1f MB), %d samples, %d errors\n",
		r.Files, mb(r.Bytes), r.ResidentFiles, mb(r.Resident), r.Samples, r.Errors)
}

// sample asks mincore which pages of the file are resident now. It returns their bytes and
// the bytes of those not seen before.
func (e *entry) sample() (now, added int64) {
	m := e.m
	if m == nil {
		fd, err := os.Open(e.path)
		if err != nil {
			return 0, 0
		}
		defer fd.Close()
		m, err = syscall.Mmap(int(fd.Fd()), 0, int(e.size), syscall.PROT_READ, syscall.MAP_SHARED)
		if err != nil {
			return 0, 0
		}
		if e.size >= keepMapped {
			e.m = m
		} else {
			defer syscall.Munmap(m)
		}
	}
	n := int((e.size + int64(page) - 1) / int64(page))
	if cap(vec) < n {
		vec = make([]byte, n)
	}
	v := vec[:n]
	if _, _, errno := syscall.Syscall(syscall.SYS_MINCORE, uintptr(unsafe.Pointer(&m[0])),
		uintptr(e.size), uintptr(unsafe.Pointer(&v[0]))); errno != 0 {
		return 0, 0
	}
	for i, b := range v {
		if b&1 == 0 {
			continue
		}
		now += int64(page)
		if e.seen == nil {
			e.seen = make([]byte, n)
		}
		if e.seen[i] == 0 {
			e.seen[i] = 1
			added += int64(page)
		}
	}
	return now, added
}

// drop asks the kernel to drop the file's clean pages from the cache.
func (e *entry) drop() {
	fd, err := os.Open(e.path)
	if err != nil {
		return
	}
	defer fd.Close()
	const dontNeed = 4 // POSIX_FADV_DONTNEED
	syscall.Syscall6(syscall.SYS_FADVISE64, fd.Fd(), 0, 0, dontNeed, 0, 0)
}

// resident is the bytes of the file's pages in the cache now, without recording them.
func (e *entry) resident() int64 {
	seen := e.seen
	e.seen = nil
	now, _ := e.sample()
	e.seen = seen
	return now
}

// report gives the byte ranges of the pages seen.
func (e *entry) report() file {
	f := file{Path: e.path, Size: e.size}
	for i := 0; i < len(e.seen); i++ {
		if e.seen[i] == 0 {
			continue
		}
		j := i
		for j < len(e.seen) && e.seen[j] != 0 {
			j++
		}
		off, end := int64(i)*int64(page), min(int64(j)*int64(page), e.size)
		f.Ranges = append(f.Ranges, [2]int64{off, end - off})
		f.Resident += end - off
		i = j
	}
	return f
}

func mb(n int64) float64 { return float64(n) / (1 << 20) }
