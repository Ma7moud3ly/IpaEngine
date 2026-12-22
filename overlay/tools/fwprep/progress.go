package main

import (
	"fmt"
	"os"
	"sync/atomic"
	"time"
)

// storeProgress is what the lazy store has done, for the app's progress dialog. Twice a second,
// when it changed, it is written to store.progress beside the root as one line:
//
//	DONE TOTAL FETCHED LASTERROR ENDED
//
// DONE and TOTAL are the prefetch's bytes (done counts pieces already there), FETCHED every
// byte fetched since the store started, LASTERROR the Unix time in ms of the last failed fetch
// (0: none), ENDED 1 once the prefetch has stopped.
type storeProgress struct {
	path                                 string
	done, total, fetched, lastErr, ended atomic.Int64
}

func (p *storeProgress) failed() { p.lastErr.Store(time.Now().UnixMilli()) }

func (p *storeProgress) run() {
	last := ""
	for range time.Tick(500 * time.Millisecond) {
		line := fmt.Sprintf("%d %d %d %d %d\n", p.done.Load(), p.total.Load(), p.fetched.Load(),
			p.lastErr.Load(), p.ended.Load())
		if line == last {
			continue
		}
		tmp := p.path + ".tmp"
		if err := os.WriteFile(tmp, []byte(line), 0o644); err == nil && os.Rename(tmp, p.path) == nil {
			last = line
		}
	}
}
