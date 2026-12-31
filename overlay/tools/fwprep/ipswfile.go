// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// rangeFile reads a large remote file by ranges and keeps what it downloaded in a sparse file
// of the same offsets (docs/lazy-store.md in IpaEngine, "Fetching from Apple"). A range is
// downloaded once: a reader that wants one being downloaded waits for it. Ranges longer than
// keepRange count against limit, and the ones not used for the longest time are dropped (their
// blocks are freed); shorter ones, the images' metadata, stay.
//
// The list of ranges is a text file beside it: "+START END" for a range that is there and
// "-START END" for one dropped, appended as it happens and rewritten when it is opened.
type rangeFile struct {
	src   io.ReaderAt
	size  int64
	limit int64

	mu      sync.RWMutex
	f       *os.File
	log     *os.File
	have    []*keptRange // by start, apart from each other
	flights []*flight
	long    int64 // bytes in ranges longer than keepRange
	held    map[int64]int // uses to come of a range, by its start: it is not dropped before them
	clock   atomic.Int64

	fetched atomic.Int64 // downloaded in this run
}

const keepRange = 64 << 10

type keptRange struct {
	span
	used atomic.Int64
}

type flight struct {
	span
	done chan struct{}
}

func openRangeFile(path string, src io.ReaderAt, size, limit int64) (*rangeFile, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	r := &rangeFile{src: src, size: size, limit: limit, f: f}
	if err := r.readList(path + ".map"); err != nil {
		f.Close()
		return nil, err
	}
	return r, nil
}

// readList reads the list of ranges, then writes it again without what was dropped.
func (r *rangeFile) readList(path string) error {
	kept := map[span]bool{}
	if b, err := os.ReadFile(path); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			var s span
			if n, _ := fmt.Sscanf(strings.TrimLeft(l, "+-"), "%d %d", &s.Start, &s.End); n != 2 ||
				s.Start < 0 || s.End <= s.Start || s.End > r.size {
				continue
			}
			if l[0] == '+' {
				kept[s] = true
			} else {
				delete(kept, s)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	spans := make([]span, 0, len(kept))
	for s := range kept {
		spans = append(spans, s)
	}
	slices.SortFunc(spans, func(a, b span) int { return cmp.Compare(a.Start, b.Start) })
	tmp, err := os.Create(path + ".new")
	if err != nil {
		return err
	}
	w := bufio.NewWriter(tmp)
	at := int64(0)
	for _, s := range spans {
		if s.Start < at {
			continue // over the one before it: a damaged list
		}
		at = s.End
		r.have = append(r.have, &keptRange{span: s})
		if s.End-s.Start > keepRange {
			r.long += s.End - s.Start
		}
		fmt.Fprintf(w, "+%d %d\n", s.Start, s.End)
	}
	if err := errors.Join(w.Flush(), os.Rename(path+".new", path)); err != nil {
		tmp.Close()
		return err
	}
	r.log = tmp
	return nil
}

func (r *rangeFile) Close() error { return errors.Join(r.f.Close(), r.log.Close()) }

// missing are the parts of s that are not there. The caller holds mu.
func (r *rangeFile) missing(s span) []span {
	var out []span
	at := s.Start
	i, _ := slices.BinarySearchFunc(r.have, s.Start, func(k *keptRange, v int64) int {
		if k.End <= v {
			return -1
		}
		return 1
	})
	for ; i < len(r.have) && r.have[i].Start < s.End; i++ {
		if k := r.have[i]; k.Start > at {
			out = append(out, span{at, k.Start})
		}
		at = r.have[i].End
	}
	if at < s.End {
		out = append(out, span{at, s.End})
	}
	return out
}

// has is whether all of s is there.
func (r *rangeFile) has(s span) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.missing(s)) == 0
}

func (r *rangeFile) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= r.size {
		return 0, io.EOF
	}
	s := span{off, min(off+int64(len(p)), r.size)}
	for {
		r.mu.RLock()
		if len(r.missing(s)) == 0 {
			now := r.clock.Add(1)
			for _, k := range r.have {
				if k.Start < s.End && s.Start < k.End {
					k.used.Store(now)
				}
			}
			n, err := r.f.ReadAt(p[:s.End-s.Start], off)
			r.mu.RUnlock()
			if err == nil && n < len(p) {
				err = io.EOF
			}
			return n, err
		}
		r.mu.RUnlock()
		if err := r.ensure([]span{s}, nil); err != nil {
			return 0, err
		}
	}
}

// ensure downloads what is missing of each of want, which must be in order and apart. Those
// that touch are asked for together, and each is kept as a range of its own.
func (r *rangeFile) ensure(want []span, got func(n int64)) error {
	for {
		r.mu.Lock()
		var wait chan struct{}
		var todo []span
		for _, w := range want {
			for _, m := range r.missing(w) {
				busy := false
				for _, f := range r.flights {
					if f.Start < m.End && m.Start < f.End {
						wait, busy = f.done, true
					}
				}
				if !busy {
					todo = append(todo, m)
				}
			}
		}
		if len(todo) == 0 {
			r.mu.Unlock()
			if wait == nil {
				return nil
			}
			<-wait
			continue
		}
		done := make(chan struct{})
		first := len(r.flights)
		for _, t := range todo {
			r.flights = append(r.flights, &flight{t, done})
		}
		mine := slices.Clone(r.flights[first:])
		r.mu.Unlock()
		err := r.download(todo, got)
		r.mu.Lock()
		r.flights = slices.DeleteFunc(r.flights, func(f *flight) bool { return slices.Contains(mine, f) })
		r.mu.Unlock()
		close(done)
		if err != nil {
			return err
		}
	}
}

func (r *rangeFile) download(todo []span, got func(n int64)) error {
	for i := 0; i < len(todo); {
		k := i + 1
		for k < len(todo) && todo[k].Start == todo[k-1].End {
			k++
		}
		b := make([]byte, todo[k-1].End-todo[i].Start)
		if err := r.get(b, todo[i].Start); err != nil {
			return err
		}
		if _, err := r.f.WriteAt(b, todo[i].Start); err != nil {
			return err
		}
		r.fetched.Add(int64(len(b)))
		r.mu.Lock()
		for _, s := range todo[i:k] {
			r.add(s)
		}
		r.trim()
		r.mu.Unlock()
		if got != nil {
			got(int64(len(b)))
		}
		i = k
	}
	return nil
}

// get reads a range from the source, again after a failure: a phone's network comes and goes.
func (r *rangeFile) get(b []byte, off int64) error {
	var err error
	for try := 0; try < 4; try++ {
		if try > 0 {
			time.Sleep(getRetry << (try - 1))
		}
		var n int
		if n, err = r.src.ReadAt(b, off); n == len(b) {
			return nil
		}
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		if final(err) {
			break
		}
	}
	return &rangeError{off, int64(len(b)), err}
}

// rangeError is a range that could not be downloaded.
type rangeError struct {
	off, n int64
	err    error
}

func (e *rangeError) Error() string { return fmt.Sprintf("range %d+%d: %v", e.off, e.n, e.err) }
func (e *rangeError) Unwrap() error { return e.err }

var getRetry = time.Second

func (r *rangeFile) at(start int64) int {
	i, _ := slices.BinarySearchFunc(r.have, start, func(k *keptRange, v int64) int { return cmp.Compare(k.Start, v) })
	return i
}

func (r *rangeFile) add(s span) {
	k := &keptRange{span: s}
	k.used.Store(r.clock.Add(1))
	r.have = slices.Insert(r.have, r.at(s.Start), k)
	if s.End-s.Start > keepRange {
		r.long += s.End - s.Start
	}
	fmt.Fprintf(r.log, "+%d %d\n", s.Start, s.End)
}

func (r *rangeFile) drop(k *keptRange) {
	i := r.at(k.Start)
	r.have = slices.Delete(r.have, i, i+1)
	if k.End-k.Start > keepRange {
		r.long -= k.End - k.Start
	}
	fmt.Fprintf(r.log, "-%d %d\n", k.Start, k.End)
	const punch = 1 | 2 // FALLOC_FL_KEEP_SIZE | FALLOC_FL_PUNCH_HOLE
	// A block shared with the next range stays.
	if lo, hi := (k.Start+4095)&^4095, k.End&^4095; lo < hi {
		syscall.Fallocate(int(r.f.Fd()), punch, lo, hi-lo)
	}
}

// hold sets the limit, and the uses to come of ranges by their start (nil for none).
func (r *rangeFile) hold(uses map[int64]int, limit int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.held, r.limit = uses, limit
	r.trim()
}

// used takes one use of each of the ranges off.
func (r *rangeFile) used(ranges []span) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range ranges {
		if r.held[s.Start]--; r.held[s.Start] <= 0 {
			delete(r.held, s.Start)
		}
	}
}

// trim drops the longest unused ranges until the long ones fit the limit. Those that
// are held stay and do not count: else what was just downloaded would go at once.
func (r *rangeFile) trim() {
	if r.limit <= 0 || r.long <= r.limit {
		return
	}
	var long []*keptRange
	var size int64
	for _, k := range r.have {
		if k.End-k.Start > keepRange && r.held[k.Start] == 0 {
			long = append(long, k)
			size += k.End - k.Start
		}
	}
	if size <= r.limit {
		return
	}
	slices.SortFunc(long, func(a, b *keptRange) int { return cmp.Compare(a.used.Load(), b.used.Load()) })
	for _, k := range long {
		if size <= r.limit*7/8 {
			break
		}
		size -= k.End - k.Start
		r.drop(k)
	}
}

// forget drops what is kept of s: its contents were not what they should be.
func (r *rangeFile) forget(s span) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, k := range slices.Clone(r.have) {
		if k.Start < s.End && s.Start < k.End {
			r.drop(k)
		}
	}
}
