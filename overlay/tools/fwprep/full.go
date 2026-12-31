// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// "full\n" fetches all of the dyld cache, iOS's main files, that the root does not have yet
// (docs/lazy-store.md in IpaEngine, "Full speed"). It goes on while the connection is open, so
// that closing it pauses the download, and answers with lines:
//
//	progress DONE TOTAL    twice a second, in bytes of the download
//	wait                   there is no connection: it tries again by itself
//	ok                     all of it is there
//	err ERRNO              it ended: ENOSPC when the phone would have too little space left
//
// iOS's own requests and the profiles (ahead.go) go before it: an app asks for many pieces one
// after the other, so it waits until iOS has asked for nothing for a while. It stays out of store.progress:
// the app's label over iOS is for what iOS waits for.

const (
	fullWorkers = 3
	fullPiece   = 256 << 10 // of slim serve's
	fullDir     = "private/preboot/Cryptexes/OS/System/Library/Caches/com.apple.dyld"
)

var (
	fullSpare = int64(500 << 20) // left free on the phone
	fullRetry = 3 * time.Second  // between two tries without a connection
	fullTick  = 500 * time.Millisecond

	fullQuiet    = 500 * time.Millisecond // without a request of iOS's before the next piece
	fullPatience = 10 * time.Second       // then one worker goes on all the same

	fullBusyWait = time.Minute
)

func (s *store) full(c net.Conn) {
	gone := make(chan struct{})
	go func() {
		c.Read(make([]byte, 1)) // nothing more is sent: it ends when c does
		close(gone)
	}()
	var out sync.Mutex
	say := func(format string, args ...any) {
		out.Lock()
		defer out.Unlock()
		fmt.Fprintf(c, format+"\n", args...)
	}
	p := &fullRun{gone: gone}
	for t0 := time.Now(); !s.fullBusy.CompareAndSwap(false, true); time.Sleep(10 * time.Millisecond) {
		if time.Since(t0) > fullBusyWait || p.stopped() { // one just paused ends its batches first
			say("err %d", int(syscall.EBUSY))
			return
		}
	}
	defer s.fullBusy.Store(false)
	ended := make(chan struct{})
	var ticks sync.WaitGroup
	ticks.Add(1)
	go func() {
		defer ticks.Done()
		for {
			select {
			case <-ended:
				return
			case <-time.After(fullTick):
				if t := p.total.Load(); t > 0 {
					say("progress %d %d", min(p.done.Load(), t), t)
				}
			}
		}
	}()
	err := s.fetchFull(p, func() { say("wait") })
	close(ended)
	ticks.Wait()
	switch {
	case p.stopped():
	case err != nil:
		fmt.Fprintf(os.Stderr, "store: full: %v\n", err)
		e := syscall.EIO
		errors.As(err, &e)
		say("err %d", int(e))
	default:
		say("ok")
	}
}

type fullRun struct {
	gone        chan struct{}
	done, total atomic.Int64
}

func (p *fullRun) stopped() bool {
	select {
	case <-p.gone:
		return true
	default:
		return false
	}
}

// fetchFull goes round until no hole is left: a round ends when all of it is there, when a
// profile wants the network, or when a fetch failed.
func (s *store) fetchFull(p *fullRun, wait func()) error {
	t0 := time.Now()
	for !p.stopped() {
		if s.aheadWaits.Load() > 0 {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		s.prefetchMu.Lock()
		left, err := s.fullRound(p)
		if left == 0 && err == nil {
			if s.ipsw != nil { // the segments an install kept for this
				s.keep = min(s.keep, ipswKeep<<20)
				s.ipsw.file.hold(nil, s.keep)
			}
			s.prefetchMu.Unlock()
			fmt.Printf("store: full: all there after %.0f s\n", time.Since(t0).Seconds())
			return nil
		}
		s.prefetchMu.Unlock()
		if err == nil {
			continue
		}
		if !offline(err) {
			return err
		}
		fmt.Fprintf(os.Stderr, "store: full: waits for a connection: %v\n", err)
		wait()
		select {
		case <-p.gone:
		case <-time.After(fullRetry):
		}
	}
	return nil
}

// fullRound fetches what is missing, and gives how many bytes of files were when it began.
// The caller holds prefetchMu.
func (s *store) fullRound(p *fullRun) (int64, error) {
	ranges, missing, err := s.fullHoles()
	if err != nil || missing == 0 {
		return missing, err
	}
	dir := s.roots[0]
	if free, err := freeSpace(dir); err != nil || free < missing+fullSpare {
		return missing, errors.Join(err, syscall.ENOSPC)
	}
	work, err := s.fullWork(ranges)
	if err != nil {
		return missing, err
	}
	var left int64
	uses := map[int64]int{}
	for _, w := range work {
		left += w.bytes
		for _, u := range w.uses {
			uses[u.Start]++
		}
	}
	if p.total.Load() == 0 {
		p.total.Store(left)
	}
	p.done.Store(max(0, p.total.Load()-left))
	if s.ipsw != nil {
		s.ipsw.file.hold(uses, s.keep)
		defer s.ipsw.file.hold(nil, s.keep)
	}
	var next atomic.Int64
	var failed atomic.Pointer[error]
	var wg sync.WaitGroup
	for w := range fullWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t0 := time.Now()
			for failed.Load() == nil && s.aheadWaits.Load() == 0 && !p.stopped() {
				if s.iosAsks() && (w > 0 || time.Since(t0) < fullPatience) {
					time.Sleep(5 * time.Millisecond)
					continue
				}
				i := next.Add(1) - 1
				if i >= int64(len(work)) {
					return
				}
				if err := s.fullFetch(work[i], p); err != nil {
					failed.CompareAndSwap(nil, &err)
				}
				t0 = time.Now()
			}
		}()
	}
	wg.Wait()
	if e := failed.Load(); e != nil {
		return missing, *e
	}
	return missing, nil
}

// iosAsks tells whether iOS waits for a piece, or did just now.
func (s *store) iosAsks() bool {
	return s.needing.Load() > 0 || time.Since(time.UnixMilli(s.needed.Load())) < fullQuiet
}

func (s *store) fullFetch(w *ipswWork, p *fullRun) error {
	if free, err := freeSpace(s.roots[0]); err == nil && free < fullSpare/2 {
		return syscall.ENOSPC // something else filled the phone
	}
	if s.ipsw != nil {
		var spans []span
		for _, g := range w.segs {
			spans = append(spans, s.ipsw.source(g))
		}
		var got int64
		if err := s.ipsw.file.ensure(spans, func(n int64) { got += n; p.done.Add(n) }); err != nil {
			return err
		}
		p.done.Add(w.bytes - got) // what was there already
	}
	for _, r := range w.pieces {
		if _, err := s.fillQuietly(s.path(r.name), r.off, r.n); err != nil {
			return fmt.Errorf("%s @%d+%d: %w", r.name, r.off, r.n, err)
		}
		if s.ipsw == nil {
			p.done.Add(r.n)
		}
	}
	if s.ipsw != nil {
		s.ipsw.file.used(w.uses)
	}
	return nil
}

// fullWork puts the ranges in batches: in the IPSW's order, or one by one from slim serve. What
// an install kept of the IPSW is no part of a batch's bytes.
func (s *store) fullWork(ranges []profilePiece) ([]*ipswWork, error) {
	if s.ipsw != nil {
		work, err := s.ipsw.batches(ranges)
		if err != nil {
			return nil, err
		}
		for _, w := range work {
			for _, g := range w.segs {
				if at := s.ipsw.source(g); s.ipsw.file.has(at) {
					w.bytes -= at.End - at.Start
				}
			}
		}
		return work, nil
	}
	var out []*ipswWork
	for _, r := range ranges {
		for at := r.off; at < r.off+r.n; at += fullPiece {
			n := min(fullPiece, r.off+r.n-at)
			out = append(out, &ipswWork{bytes: n, pieces: []profilePiece{{r.name, at, n}}})
		}
	}
	return out, nil
}

// fullHoles are the holes of the cache's files, and their bytes.
func (s *store) fullHoles() ([]profilePiece, int64, error) {
	files, err := filepath.Glob(filepath.Join(s.roots[0], fullDir, "dyld_shared_cache_arm64e*"))
	if err != nil {
		return nil, 0, err
	}
	var out []profilePiece
	var missing int64
	for _, p := range files {
		if !cacheFileName.MatchString(filepath.Base(p)) {
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			return nil, 0, err
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, 0, err
		}
		for _, h := range holes(int(f.Fd()), 0, st.Size()) {
			out = append(out, profilePiece{"root" + strings.TrimPrefix(p, s.roots[0]), h[0], h[1] - h[0]})
			missing += h[1] - h[0]
		}
		f.Close()
	}
	if len(files) == 0 {
		return nil, 0, syscall.ENOENT
	}
	return out, missing, nil
}

func freeSpace(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}
