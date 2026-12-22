package main

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Lazy names (docs/lazy-store.md): files, links and folders of the root that hold no data yet
// are not made on the phone. root.names.gz, beside the root, lists them, and fwprep store
// (names.go) makes each one when iOS first looks for it. A line each, by folder, then name:
//
//	TYPE  MODE  MTIME  SIZE  PATH  TARGET
//
// separated by tabs: TYPE is d, f or l, MODE octal, MTIME in nanoseconds, PATH without root/,
// and TARGET a link's.
const (
	namesFile  = "root.names.gz"
	namesIndex = "root.names.idx" // fwprep store's table of it
)

type lazyName struct {
	kind   byte // 'd', 'f' or 'l'
	mode   uint32
	mtime  time.Time
	size   int64
	path   string
	target string
}

// nameRoots are the folders whose entries can be lazy; nameKeeps, in them, begin the paths that
// fwprep or the Android app read or move themselves: they know nothing of the list.
var (
	nameRoots = []string{"System/Library/", "Library/", "usr/"}
	nameKeeps = []string{"usr/share/zoneinfo.default", "System/Library/AppPlaceholders", "System/Library/xpc",
		"System/Library/Caches/idroid", "System/Library/PrivateFrameworks/AXSpringBoardServerInstance.framework"}
)

// canBeLazy tells whether the entry p (without root/) may be left to the list.
func canBeLazy(p, target string) bool {
	if strings.ContainsAny(p, "\t\r\n") || strings.ContainsAny(target, "\t\r\n") {
		return false
	}
	for _, k := range nameKeeps {
		if strings.HasPrefix(p, k) || strings.HasPrefix(k, p+"/") {
			return false
		}
	}
	for _, r := range nameRoots {
		if strings.HasPrefix(p, r) {
			return true
		}
	}
	return false
}

// encodeNames is root.names.gz's contents.
func encodeNames(names []lazyName) ([]byte, error) {
	key := func(p string) string { return path.Dir(p) + "\x00" + path.Base(p) }
	sort.Slice(names, func(i, j int) bool { return key(names[i].path) < key(names[j].path) })
	var out bytes.Buffer
	z, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		if _, err := fmt.Fprintf(z, "%c\t%o\t%d\t%d\t%s\t%s\n", n.kind, n.mode, n.mtime.UnixNano(), n.size, n.path, n.target); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// thin turns an unpacked root's empty entries into names: it lists the files with no data yet,
// the links, and the folders holding nothing else, then removes them.
//
//	slim thin -C DIR        (DIR/root; iOS must not run)
func thin(args []string) error {
	if len(args) != 2 || args[0] != "-C" {
		usage()
	}
	list := filepath.Join(args[1], namesFile)
	if _, err := os.Lstat(list); err == nil {
		return fmt.Errorf("%s is there already", list)
	}
	root := filepath.Join(args[1], "root")
	var names []lazyName
	// walk lists p's lazy entries, and tells whether p itself can go: nothing in it stays.
	var walk func(p string) (bool, error)
	walk = func(p string) (bool, error) {
		entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			return false, err
		}
		empty := true
		for _, e := range entries {
			q := path.Join(p, e.Name())
			at := filepath.Join(root, filepath.FromSlash(q))
			st, err := os.Lstat(at)
			if err != nil {
				return false, err
			}
			n := lazyName{mode: uint32(st.Mode().Perm()), mtime: st.ModTime(), path: q}
			gone := false
			switch {
			case st.IsDir():
				n.kind = 'd'
				if gone, err = walk(q); err != nil {
					return false, err
				}
				gone = gone && !marked(at)
			case st.Mode()&os.ModeSymlink != 0:
				n.kind = 'l'
				if n.target, err = os.Readlink(at); err != nil {
					return false, err
				}
				gone = true
			case st.Mode().IsRegular():
				n.kind, n.size = 'f', st.Size()
				gone = noData(at, st) && !marked(at)
			}
			if gone && canBeLazy(q, n.target) {
				names = append(names, n)
			} else {
				empty = false
			}
		}
		return empty, nil
	}
	for _, r := range nameRoots {
		if _, err := walk(strings.TrimSuffix(r, "/")); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if len(names) == 0 {
		return errors.New("nothing to list")
	}
	b, err := encodeNames(names)
	if err != nil {
		return err
	}
	// The list is on disk before anything goes.
	f, err := os.OpenFile(list+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	os.Remove(filepath.Join(args[1], namesIndex))
	if err := os.Rename(list+".new", list); err != nil {
		return err
	}
	// Folders after what is in them, and each folder left keeps its time.
	sort.Slice(names, func(i, j int) bool { return names[i].path > names[j].path })
	times := map[string]time.Time{}
	var failed error
	left := 0
	for _, n := range names {
		at := filepath.Join(root, filepath.FromSlash(n.path))
		dir := filepath.Dir(at)
		if _, ok := times[dir]; !ok {
			if st, err := os.Lstat(dir); err == nil {
				times[dir] = st.ModTime()
			}
		}
		if err := os.Remove(at); err != nil {
			left++
			failed = err
		}
	}
	for d, t := range times {
		os.Chtimes(d, t, t) // one that went too: no matter
	}
	fmt.Printf("%d entries are names now (%.1f MB list), %d could not be removed\n", len(names)-left, mb(int64(len(b))), left)
	return failed
}
