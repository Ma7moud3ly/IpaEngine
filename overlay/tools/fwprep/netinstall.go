// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// net-install makes the root from the index and downloads what the first start needs from
// Apple's IPSW (docs/lazy-store.md in IpaEngine, "Installing from Apple"):
//
//	fwprep net-install -root DIR -ikernel PATH [-source "ipsw [URL]"] [-keep MB]
//
// Beside DIR it needs ios.index.gz (fwprep index), and store.prefetch, the profile of the first
// start. It works in DIR.new, which becomes DIR when everything is there; stopped part way, it
// goes on from there the next time. Its steps on stdout: tables, files, prepare, download, done.
func netInstallCmd(args []string) error {
	fl := flag.NewFlagSet("net-install", flag.ExitOnError)
	root := fl.String("root", "", "the root to make (the app's files/root)")
	ikernel := fl.String("ikernel", "", "ikernel, which runs the firmware's newfs_apfs for the disk")
	source := fl.String("source", "ipsw", "ipsw, or ipsw URL: the same file elsewhere")
	keep := fl.Int64("keep", ipswKeep, "how much of the IPSW to keep, in MB")
	fl.Parse(args)
	if *root == "" || *ikernel == "" || fl.NArg() != 0 || !strings.HasPrefix(*source+" ", "ipsw ") {
		usage()
	}
	r, err := filepath.Abs(*root)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(r); err == nil {
		return fmt.Errorf("%s is there already", r)
	}
	dir, work := filepath.Dir(r), r+".new"
	defer syscall.Umask(syscall.Umask(0o022)) // Android gives its apps' programs 077
	lock, err := os.OpenFile(filepath.Join(dir, "net-install.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.New("another install is running")
	}
	profile := filepath.Join(dir, "store.prefetch")
	ranges, err := readProfile(profile)
	if errors.Is(err, os.ErrNotExist) {
		if _, e := os.Stat(profile + ".done"); e == nil {
			err = nil
		}
	}
	if err != nil {
		return err
	}

	fmt.Println("step tables")
	s, err := openStore(work, *source, filepath.Join(dir, "store-fetch.log"), *keep<<20)
	if err != nil {
		return err
	}
	defer s.close()
	s.ipsw.file.hold(nil, 0) // the preparation's segments stay for the prefetch, which sets the limit

	made := filepath.Join(work, ".system-volume")
	_, err = os.Lstat(made)
	ready := err == nil
	if !ready {
		fmt.Println("step files")
		if err := makeNetRoot(work, s.ipsw.ix, ranges); err != nil {
			return err
		}
	}
	ln, err := s.listen(filepath.Join(dir, "store.sock"))
	if err != nil {
		return err
	}
	defer ln.Close()
	go s.accept(ln)
	if !ready {
		fmt.Println("step prepare")
		if err := s.prepareNetRoot(work, *ikernel); err != nil {
			return err
		}
		if err := os.WriteFile(made, nil, 0o644); err != nil {
			return err
		}
	}

	fmt.Println("step download")
	if len(ranges) > 0 {
		stop := make(chan struct{})
		go func() {
			before := int64(-1)
			for {
				select {
				case <-stop:
					return
				case <-time.After(500 * time.Millisecond):
					t := s.prog.total.Load()
					if t == 0 {
						continue
					}
					if before < 0 {
						before = downloadedBefore(filepath.Join(dir, totalFile), t)
					}
					fmt.Println("progress", before+s.prog.done.Load(), before+t)
				}
			}
		}()
		err := s.prefetchIPSW(profile, ranges)
		close(stop)
		if err != nil {
			return err
		}
	}
	if err := os.Rename(work, r); err != nil {
		return err
	}
	os.Remove(filepath.Join(dir, totalFile))
	fmt.Println("step done")
	return nil
}

// totalFile, beside the root, has the size of the whole download step, for a run that goes on
// after a stop: that one only knows what is left.
const totalFile = "net-install.total"

// downloadedBefore is how much of the download step earlier runs did, with left still to do.
// The first run writes its size to file.
func downloadedBefore(file string, left int64) int64 {
	if b, err := os.ReadFile(file); err == nil {
		if total, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && total >= left {
			return total - left
		}
	}
	os.WriteFile(file, []byte(strconv.FormatInt(left, 10)), 0o600) // without it only the numbers are off
	return 0
}

// Names -----------------------------------------------------------------------------------

// nameRoots are the folders whose entries can be names in root.names.gz (names.go), and
// nameKeeps, in them, begin the paths that fwprep or the Android app read or move themselves:
// they know nothing of the list. tools/slim/names.go has the same.
var (
	nameRoots = []string{"System/Library/", "Library/", "usr/"}
	nameKeeps = []string{"usr/share/zoneinfo.default", "System/Library/AppPlaceholders", "System/Library/xpc",
		"System/Library/Caches/idroid", "System/Library/PrivateFrameworks/AXSpringBoardServerInstance.framework"}
)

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

// hostRead are the files fwprep reads itself, not through ikernel: a hole in one would be
// zeros. They are fetched whole before it does (path.Match patterns, without root/), and so are
// the Data volume's few files.
var hostRead = []string{
	"System/Library/CoreServices/SystemVersion.plist",
	"System/Library/xpc/launchd.plist",
	"System/Library/PrivateFrameworks/CMCapture.framework/*/AVCaptureSession.plist",
	"Applications/*.app/Info.plist",
}

func isHostRead(p string) bool {
	return strings.HasPrefix(p, "private/var/") || slices.ContainsFunc(hostRead, func(m string) bool { ok, _ := path.Match(m, p); return ok })
}

// makeNetRoot makes the root's folders, links and files, the files with their size and no
// contents. An entry that can wait until iOS looks for it goes to root.names.gz instead, unless
// ranges, what is downloaded next, has some of it.
func makeNetRoot(root string, ix *netIndex, ranges []profilePiece) error {
	dir := filepath.Dir(root)
	for _, p := range []string{root, filepath.Join(dir, namesFile), filepath.Join(dir, namesIndex), filepath.Join(dir, totalFile)} {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	defer syscall.Umask(syscall.Umask(0))
	real := map[string]bool{} // what must be there, with the folders it is in
	need := func(p string) {
		for ; p != "." && !real[p]; p = path.Dir(p) {
			real[p] = true
		}
	}
	for _, r := range ranges {
		need(strings.TrimPrefix(r.name, "root/"))
	}
	for p, f := range ix.files {
		if f.mode&0o6000 != 0 || isHostRead(p) || !canBeLazy(p, "") {
			need(p)
		}
	}
	for _, l := range ix.links {
		if !canBeLazy(l.path, l.target) {
			need(l.path)
		}
	}
	for _, d := range ix.dirs {
		if !canBeLazy(d.path, "") {
			need(d.path)
		}
	}
	now := time.Now().UnixNano()
	var names []nameEntry
	total := len(ix.dirs) + len(ix.links) + len(ix.files)
	n := 0
	tick := func() {
		if n++; n%5000 == 0 {
			fmt.Println("progress", n, total)
		}
	}
	host := func(p string) string { return filepath.Join(root, filepath.FromSlash(p)) }
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	for _, im := range ix.images { // where an image goes is no entry of its own
		if err := os.MkdirAll(host(im.prefix), 0o755); err != nil {
			return err
		}
	}
	for _, d := range ix.dirs { // parents first
		tick()
		mode := d.mode | 0o700
		if !real[d.path] {
			names = append(names, nameEntry{'d', mode, now, 0, d.path, ""})
			continue
		}
		err := syscall.Mkdir(host(d.path), mode)
		if errors.Is(err, os.ErrExist) {
			err = syscall.Chmod(host(d.path), mode)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", d.path, err)
		}
	}
	for _, l := range ix.links {
		tick()
		if !real[l.path] {
			names = append(names, nameEntry{'l', 0o777, now, 0, l.path, l.target})
			continue
		}
		if err := os.Symlink(l.target, host(l.path)); err != nil {
			return err
		}
	}
	for p, f := range ix.files {
		tick()
		mode := f.mode | 0o600
		if !real[p] {
			names = append(names, nameEntry{'f', mode, now, f.size, p, ""})
			continue
		}
		if err := makeNetFile(host(p), mode, f); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
	}
	return writeNames(filepath.Join(dir, namesFile), names)
}

// makeNetFile makes a file of one hole, with the owner of a set-ID one as extract keeps it.
func makeNetFile(at string, mode uint32, f *netFile) error {
	out, err := os.OpenFile(at, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := errors.Join(makeHole(out, f.size), out.Close(), syscall.Chmod(at, mode)); err != nil {
		return err
	}
	if mode&0o6000 == 0 {
		return nil
	}
	var owner [8]byte
	binary.LittleEndian.PutUint32(owner[0:4], f.uid)
	binary.LittleEndian.PutUint32(owner[4:8], f.gid)
	return unix.Setxattr(at, "user.idroid.owner", owner[:], 0)
}

// writeNames writes the list, by folder, then name, as names.go reads it.
func writeNames(file string, names []nameEntry) error {
	sort.Slice(names, func(i, j int) bool {
		if a, b := path.Dir(names[i].path), path.Dir(names[j].path); a != b {
			return a < b
		}
		return path.Base(names[i].path) < path.Base(names[j].path)
	})
	f, err := os.Create(file + ".new")
	if err != nil {
		return err
	}
	defer f.Close()
	z := gzip.NewWriter(f)
	w := bufio.NewWriter(z)
	for _, n := range names {
		fmt.Fprintf(w, "%c\t%o\t%d\t%d\t%s\t%s\n", n.kind, n.mode, n.mtime, n.size, n.path, n.target)
	}
	if err := errors.Join(w.Flush(), z.Close(), f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(file+".new", file)
}

// Preparation -----------------------------------------------------------------------------

// prepareNetRoot does what install does once the files are there: the cache's code patches, the
// IOKit registry and the Data volume. The store has to be listening.
func (s *store) prepareNetRoot(root, ikernel string) error {
	if err := s.fetchHostRead(root); err != nil {
		return err
	}
	if err := refreshCachePatches(root); err != nil {
		return fmt.Errorf("shared cache: %w", err)
	}
	fmt.Println("progress 2 4")
	if _, err := ensureDeviceIdentity(root); err != nil {
		return fmt.Errorf("device identity: %w", err)
	}
	tree, err := s.ipsw.ipsw.tree()
	if err != nil {
		return fmt.Errorf("device tree: %w", err)
	}
	file := filepath.Join(filepath.Dir(root), "ios.devicetree")
	if err := os.WriteFile(file, tree, 0o600); err != nil {
		return err
	}
	defer os.Remove(file)
	if err := installRegistry(root, file); err != nil {
		return fmt.Errorf("registry: %w", err)
	}
	fmt.Println("progress 3 4")
	if _, err := clearHalfMadeDisk(root); err != nil {
		return fmt.Errorf("disk: %w", err)
	}
	if err := prepareData(root, ikernel, false, "no"); err != nil {
		return fmt.Errorf("data volume: %w", err)
	}
	// securityd cannot make its keychain without it.
	if err := os.MkdirAll(filepath.Join(root, "private/var/Keychains"), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, "private/var/.data-volume"), nil, 0o644)
}

// fetchHostRead fetches the files of hostRead, and of the dyld cache the main file and the
// others' first page, which has their mappings: the patches are placed by them.
func (s *store) fetchHostRead(root string) error {
	work, err := s.ipsw.batches(hostPieces(s.ipsw.ix))
	if err != nil {
		return err
	}
	for i, w := range work {
		var spans []span
		for _, g := range w.segs {
			spans = append(spans, s.ipsw.source(g))
		}
		if err := s.ipsw.file.ensure(spans, nil); err != nil {
			return err
		}
		for _, p := range w.pieces {
			if _, err := s.fill(s.path(p.name), p.off, p.n, true); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("%s: %w", p.name, err)
			}
		}
		fmt.Println("progress", i+1, 2*len(work))
	}
	return nil
}

func hostPieces(ix *netIndex) []profilePiece {
	var want []profilePiece
	for p, f := range ix.files {
		name := "root/" + p
		switch {
		case isHostRead(p), isCacheFile(name) && path.Base(p) == "dyld_shared_cache_arm64e":
			want = append(want, profilePiece{name, 0, f.size})
		case isCacheFile(name):
			want = append(want, profilePiece{name, 0, min(f.size, cachePage)})
		}
	}
	return want
}
