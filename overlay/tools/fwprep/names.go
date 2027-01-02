// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Lazy names (docs/lazy-store.md in IpaEngine): files, links and folders that are not on the
// phone, not even empty. root.names.gz beside the root lists them (slim writes it), a line each:
//
//	TYPE  MODE  MTIME  SIZE  PATH  TARGET
//
// with tabs between: TYPE d, f or l, MODE octal, MTIME in nanoseconds, PATH without root/, and
// a link's TARGET. The lines are sorted by folder, then name.
//
// The store makes an entry when ikernel meets its name ("name HOSTPATH\n"), and all of a
// folder's before the folder is listed ("list HOSTPATH\n"). An empty file is made with its
// size: one hole, fetched as any other.
//
// root.names.idx tells ikernel (overlay/kernel/names.cpp) which paths to ask for, without a
// request for the others: a hash table of 8-byte slots, the path's FNV-1a hash with the low two
// bits holding nameMissing and nameMore. The store clears a bit once its entries are there; an
// entry iOS deletes later stays deleted.
const (
	namesFile   = "root.names.gz"
	namesIndex  = "root.names.idx"
	namesMagic  = 0x3153454d414e5049 // "IPNAMES1"
	namesHeader = 32                 // the magic, the number of slots, root.names.gz's size and mtime

	nameMissing = 1 // the entry is not made yet
	nameMore    = 2 // a folder: entries in it are not made yet

	namesIdle = time.Minute // the list is dropped from memory after this long
)

type names struct {
	dir  string // the folder of root and root.names.gz
	root string
	log  io.Writer // "MS\tname|list\tPATH\tENTRIES"

	mu    sync.Mutex
	slots []byte // root.names.idx's, mapped
	mask  uint64
	text  []byte // the list, while in use
	lines []uint32
	idle  *time.Timer
}

type nameEntry struct {
	kind   byte
	mode   uint32
	mtime  int64
	size   int64
	path   string
	target string
}

// openNames maps the table of the names listed beside root, made from root.names.gz the first
// time. Without a list it is nil.
func openNames(root string, log io.Writer) (*names, error) {
	n := &names{dir: filepath.Dir(root), root: root, log: log}
	st, err := os.Stat(filepath.Join(n.dir, namesFile))
	if os.IsNotExist(err) {
		os.Remove(filepath.Join(n.dir, namesIndex))
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	size, mtime := uint64(st.Size()), uint64(st.ModTime().UnixNano())
	if err := n.mapIndex(size, mtime); err == nil {
		return n, nil
	}
	if err := n.makeIndex(size, mtime); err != nil {
		return nil, err
	}
	return n, n.mapIndex(size, mtime)
}

func (n *names) mapIndex(size, mtime uint64) error {
	f, err := os.OpenFile(filepath.Join(n.dir, namesIndex), os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	h := make([]byte, namesHeader)
	if _, err := io.ReadFull(f, h); err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		return err
	}
	le := binary.LittleEndian
	count := le.Uint64(h[8:])
	if le.Uint64(h) != namesMagic || le.Uint64(h[16:]) != size || le.Uint64(h[24:]) != mtime ||
		count == 0 || count&(count-1) != 0 || uint64(st.Size()) != namesHeader+count*8 {
		return errors.New("another list's index")
	}
	b, err := syscall.Mmap(int(f.Fd()), 0, int(st.Size()), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		return err
	}
	n.slots, n.mask = b[namesHeader:], count-1
	return nil
}

func (n *names) makeIndex(size, mtime uint64) error {
	if err := n.load(); err != nil {
		return err
	}
	count := uint64(1024)
	for count < uint64(len(n.lines))*2 {
		count *= 2
	}
	b := make([]byte, namesHeader+count*8)
	le := binary.LittleEndian
	le.PutUint64(b, namesMagic)
	le.PutUint64(b[8:], count)
	le.PutUint64(b[16:], size)
	le.PutUint64(b[24:], mtime)
	t := names{slots: b[namesHeader:], mask: count - 1}
	set := func(p string, bit uint64) {
		at, _ := t.slot(p)
		le.PutUint64(t.slots[at:], nameHash(p)|le.Uint64(t.slots[at:])&3|bit)
	}
	last := ""
	for i := range n.lines {
		e, err := n.entry(i)
		if err != nil {
			return err
		}
		set(e.path, nameMissing)
		if d := path.Dir(e.path); d != last {
			set(d, nameMore)
			last = d
		}
	}
	file := filepath.Join(n.dir, namesIndex)
	if err := os.WriteFile(file+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".new", file)
}

// nameHash is the hash of the path p, given without root/, as ikernel sees it: "/" + p.
func nameHash(p string) uint64 {
	h := uint64(14695981039346656037)
	add := func(c byte) { h = (h ^ uint64(c)) * 1099511628211 }
	add('/')
	for i := 0; i < len(p); i++ {
		add(p[i])
	}
	if h &^= 3; h == 0 {
		h = 4
	}
	return h
}

// slot is the offset of p's slot, or of the empty one where it would go, and its bits.
func (n *names) slot(p string) (int, uint64) {
	h := nameHash(p)
	for i := h >> 2 & n.mask; ; i = (i + 1) & n.mask {
		v := binary.LittleEndian.Uint64(n.slots[i*8:])
		if v == 0 || v&^3 == h {
			return int(i * 8), v & 3
		}
	}
}

func (n *names) clear(p string, bit uint64) {
	at, bits := n.slot(p)
	if bits&bit != 0 {
		n.slots[at] &^= byte(bit) // the lowest byte, in one write
	}
}

// load reads the list into memory, for namesIdle after its last use.
func (n *names) load() error {
	if n.idle != nil {
		n.idle.Stop()
	}
	n.idle = time.AfterFunc(namesIdle, func() {
		n.mu.Lock()
		n.text, n.lines = nil, nil
		n.mu.Unlock()
	})
	if n.text != nil {
		return nil
	}
	f, err := os.Open(filepath.Join(n.dir, namesFile))
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	text, err := io.ReadAll(z)
	if err != nil {
		return err
	}
	var lines []uint32
	for at := 0; at < len(text); {
		lines = append(lines, uint32(at))
		end := bytes.IndexByte(text[at:], '\n')
		if end < 0 {
			return errors.New(namesFile + ": cut off")
		}
		at += end + 1
	}
	n.text, n.lines = text, lines
	return nil
}

func (n *names) entry(i int) (nameEntry, error) {
	l := n.text[n.lines[i]:]
	l = l[:bytes.IndexByte(l, '\n')]
	c := strings.Split(string(l), "\t")
	bad := fmt.Errorf("%s: line %d: %q", namesFile, i+1, l)
	if len(c) != 6 || len(c[0]) != 1 || !strings.Contains("dfl", c[0]) {
		return nameEntry{}, bad
	}
	mode, err1 := strconv.ParseUint(c[1], 8, 12)
	mtime, err2 := strconv.ParseInt(c[2], 10, 64)
	size, err3 := strconv.ParseInt(c[3], 10, 64)
	p := c[4]
	if err1 != nil || err2 != nil || err3 != nil || size < 0 || p == "" || p[0] == '/' || path.Clean(p) != p ||
		strings.HasPrefix(p, "../") || p == ".." || p == "." {
		return nameEntry{}, bad
	}
	return nameEntry{c[0][0], uint32(mode), mtime, size, p, c[5]}, nil
}

// after tells whether line i comes at or after the entry base of folder dir.
func (n *names) after(i int, dir, base string) bool {
	e, err := n.entry(i)
	if err != nil {
		return false
	}
	if d := path.Dir(e.path); d != dir {
		return d > dir
	}
	return path.Base(e.path) >= base
}

func (n *names) search(dir, base string) int {
	return sort.Search(len(n.lines), func(i int) bool { return n.after(i, dir, base) })
}

// make makes the entry at p (without root/) if it is listed and not made yet; an entry that is
// there already is left alone. Anything else is ENOENT.
func (n *names) make(p string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.makeOne(p); err != nil {
		return err
	}
	n.note("name", p, 1)
	return nil
}

func (n *names) makeOne(p string) error {
	if _, bits := n.slot(p); bits&nameMissing == 0 {
		_, err := os.Lstat(n.host(p))
		return err
	}
	if err := n.load(); err != nil {
		return err
	}
	dir := path.Dir(p)
	i := n.search(dir, path.Base(p))
	if i == len(n.lines) {
		return syscall.ENOENT
	}
	e, err := n.entry(i)
	if err != nil {
		return err
	}
	if e.path != p {
		return syscall.ENOENT
	}
	if _, err := os.Lstat(n.host(dir)); errors.Is(err, os.ErrNotExist) {
		if err := n.makeOne(dir); err != nil {
			return err // iOS deleted the folder: what was in it is gone too
		}
	}
	return n.inFolder(dir, func() error { return n.create(e) })
}

// list makes every entry of the folder p that is not made yet.
func (n *names) list(p string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, bits := n.slot(p); bits&nameMore == 0 {
		return nil
	}
	if _, err := os.Lstat(n.host(p)); errors.Is(err, os.ErrNotExist) {
		if err := n.makeOne(p); err != nil {
			return err
		}
	}
	if err := n.load(); err != nil {
		return err
	}
	made := 0
	err := n.inFolder(p, func() error {
		for i := n.search(p, ""); i < len(n.lines); i++ {
			e, err := n.entry(i)
			if err != nil {
				return err
			}
			if path.Dir(e.path) != p {
				break
			}
			if _, bits := n.slot(e.path); bits&nameMissing == 0 {
				continue
			}
			if err := n.create(e); err != nil {
				return err
			}
			made++
		}
		return nil
	})
	if err != nil {
		return err
	}
	n.clear(p, nameMore)
	n.note("list", p, made)
	return nil
}

func (n *names) host(p string) string { return filepath.Join(n.root, filepath.FromSlash(p)) }

func (n *names) note(what, p string, made int) {
	if n.log != nil {
		fmt.Fprintf(n.log, "%d\t%s\t%s\t%d\n", time.Now().UnixMilli(), what, p, made)
	}
}

// inFolder runs fn, which makes entries in the folder dir, and gives dir its times back. A
// folder that is not writable is made so meanwhile.
func (n *names) inFolder(dir string, fn func() error) error {
	d := n.host(dir)
	var st syscall.Stat_t
	if err := syscall.Stat(d, &st); err != nil {
		return err
	}
	if st.Mode&0o200 == 0 {
		if err := syscall.Chmod(d, st.Mode&0o7777|0o700); err != nil {
			return err
		}
		defer syscall.Chmod(d, st.Mode&0o7777)
	}
	err := fn()
	return errors.Join(err, syscall.UtimesNano(d, []syscall.Timespec{st.Atim, st.Mtim}))
}

// create makes the entry and clears its bit. A file gets its size, mode and times before its
// name: iOS never sees half of it.
func (n *names) create(e nameEntry) error {
	at := n.host(e.path)
	if _, err := os.Lstat(at); err == nil {
		n.clear(e.path, nameMissing)
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	times := []syscall.Timespec{syscall.NsecToTimespec(e.mtime), syscall.NsecToTimespec(e.mtime)}
	var err error
	switch e.kind {
	case 'l':
		err = os.Symlink(e.target, at)
	case 'd':
		if err = syscall.Mkdir(at, 0o700); err == nil {
			err = errors.Join(syscall.Chmod(at, e.mode), syscall.UtimesNano(at, times))
		}
	default:
		tmp := filepath.Join(n.dir, "root.names.new")
		os.Remove(tmp)
		var f *os.File
		if f, err = os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err != nil {
			return err
		}
		err = errors.Join(makeHole(f, e.size), f.Close())
		if err == nil {
			err = errors.Join(syscall.Chmod(tmp, e.mode), syscall.UtimesNano(tmp, times))
		}
		if err == nil {
			err = os.Rename(tmp, at)
		}
	}
	if err != nil {
		return err
	}
	n.clear(e.path, nameMissing)
	return nil
}
