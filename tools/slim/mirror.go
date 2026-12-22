package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// mirror answers HTTP range requests for one file on a web server (an IPSW on Apple's CDN)
// from a copy on this computer, and downloads only the ranges the copy lacks:
//
//	slim mirror -url URL -cache FILE -limit MB [-addr 127.0.0.1:47125]
//
// FILE has each byte at its own offset, with holes for what was never asked for. FILE.map
// records the ranges it has and every byte ever downloaded into it. -limit is the most that
// may ever be downloaded into FILE, over all runs: a request that would pass it is refused
// (507) with nothing downloaded. -limit 0 downloads nothing: only what FILE has is served.
func mirror(args []string) error {
	var url, cache string
	addr := "127.0.0.1:47125"
	limit := int64(-1)
	for i := 0; i < len(args); i++ {
		next := func() string {
			i++
			if i >= len(args) {
				usage()
			}
			return args[i]
		}
		switch args[i] {
		case "-url":
			url = next()
		case "-cache":
			cache = next()
		case "-addr":
			addr = next()
		case "-limit":
			n, err := strconv.ParseInt(next(), 10, 64)
			if err != nil || n < 0 {
				return errors.New("mirror: -limit is a number of MB, 0 or more")
			}
			limit = n * 1e6
		default:
			usage()
		}
	}
	if url == "" || cache == "" || limit < 0 {
		usage()
	}
	m, err := openMirror(url, cache, limit)
	if err != nil {
		return err
	}
	defer m.file.Close()
	fmt.Printf("mirror: %s on %s\nmirror: has %.1f MB, downloaded %.1f MB so far, limit %.0f MB\n",
		url, addr, float64(m.has())/1e6, float64(m.Downloaded)/1e6, float64(limit)/1e6)
	go func() {
		last := int64(-1)
		for range time.Tick(10 * time.Second) {
			m.mu.Lock()
			n := m.Downloaded
			m.mu.Unlock()
			if n != last && last >= 0 {
				fmt.Printf("mirror: downloaded %.1f of %.0f MB\n", float64(n)/1e6, float64(limit)/1e6)
			}
			last = n
		}
	}()
	return http.ListenAndServe(addr, m)
}

// errLimit is a request that would download more than the limit allows.
var errLimit = errors.New("the download limit is reached")

const (
	mirrorTries = 3
	// mirrorPart is the most one request to the server asks for: what a broken download
	// can waste, and how often FILE.map is written.
	mirrorPart = 8 << 20
)

type mirrorState struct {
	URL        string     `json:"url"`
	Size       int64      `json:"size"`       // the whole file's, once known
	Downloaded int64      `json:"downloaded"` // every byte received, failed tries included
	Have       [][2]int64 `json:"have"`       // [start, end), sorted, not touching
}

type mirrorFile struct {
	mirrorState
	path   string
	file   *os.File
	limit  int64
	client *http.Client

	mu       sync.Mutex
	reserved int64        // asked for and not received yet
	busy     []*mirrorGet // being downloaded
}

type mirrorGet struct {
	lo, hi int64
	done   chan struct{}
}

func openMirror(url, path string, limit int64) (*mirrorFile, error) {
	m := &mirrorFile{path: path, limit: limit, client: &http.Client{Timeout: 10 * time.Minute}}
	m.URL = url
	b, err := os.ReadFile(path + ".map")
	switch {
	case err == nil:
		if err := json.Unmarshal(b, &m.mirrorState); err != nil {
			return nil, fmt.Errorf("%s.map: %w", path, err)
		}
		if m.URL != url {
			return nil, fmt.Errorf("%s holds another file: %s", path, m.URL)
		}
	case !os.IsNotExist(err):
		return nil, err
	default:
		if _, err := os.Stat(path); err == nil {
			return nil, fmt.Errorf("%s is there without its map", path)
		}
	}
	if m.file, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644); err != nil {
		return nil, err
	}
	if err := makeSparse(m.file); err != nil {
		m.file.Close()
		return nil, fmt.Errorf("%s: cannot make it sparse: %w", path, err)
	}
	return m, nil
}

func (m *mirrorFile) has() (n int64) {
	for _, h := range m.Have {
		n += h[1] - h[0]
	}
	return n
}

// save writes FILE.map. Call it with mu held, after the data it records is in FILE.
func (m *mirrorFile) save() error {
	b, err := json.Marshal(&m.mirrorState)
	if err != nil {
		return err
	}
	if err := os.WriteFile(m.path+".map.new", b, 0o644); err != nil {
		return err
	}
	return os.Rename(m.path+".map.new", m.path+".map")
}

// lacking are the parts of [lo, hi) that have does not cover.
func lacking(have [][2]int64, lo, hi int64) [][2]int64 {
	var out [][2]int64
	for _, h := range have {
		if h[1] <= lo {
			continue
		}
		if h[0] >= hi {
			break
		}
		if h[0] > lo {
			out = append(out, [2]int64{lo, h[0]})
		}
		if lo = h[1]; lo >= hi {
			return out
		}
	}
	if lo < hi {
		out = append(out, [2]int64{lo, hi})
	}
	return out
}

// adding is have with [lo, hi), merged.
func adding(have [][2]int64, lo, hi int64) [][2]int64 {
	all := append(append([][2]int64{}, have...), [2]int64{lo, hi})
	sort.Slice(all, func(i, j int) bool { return all[i][0] < all[j][0] })
	out := all[:1]
	for _, h := range all[1:] {
		if k := len(out) - 1; h[0] <= out[k][1] {
			out[k][1] = max(out[k][1], h[1])
		} else {
			out = append(out, h)
		}
	}
	return out
}

// ensure downloads what FILE lacks of [lo, hi). It checks the limit for all of it first.
func (m *mirrorFile) ensure(ctx context.Context, lo, hi int64) error {
	for {
		m.mu.Lock()
		need := lacking(m.Have, lo, hi)
		if len(need) == 0 {
			m.mu.Unlock()
			return nil
		}
		var wait *mirrorGet
		for _, g := range m.busy {
			for _, n := range need {
				if g.lo < n[1] && n[0] < g.hi {
					wait = g
				}
			}
		}
		if wait != nil {
			m.mu.Unlock()
			select {
			case <-wait.done:
			case <-ctx.Done():
				return ctx.Err()
			}
			continue
		}
		var total int64
		for _, n := range need {
			total += n[1] - n[0]
		}
		if m.Downloaded+m.reserved+total > m.limit {
			err := fmt.Errorf("%w: %.1f MB downloaded, %.1f MB more asked for, limit %.0f MB", errLimit,
				float64(m.Downloaded+m.reserved)/1e6, float64(total)/1e6, float64(m.limit)/1e6)
			m.mu.Unlock()
			return err
		}
		m.reserved += total
		var gets []*mirrorGet
		for _, n := range need {
			g := &mirrorGet{n[0], n[1], make(chan struct{})}
			gets = append(gets, g)
			m.busy = append(m.busy, g)
		}
		m.mu.Unlock()

		var failed error
		for _, g := range gets {
			if failed == nil {
				failed = m.get(g.lo, g.hi)
			}
			m.mu.Lock()
			m.reserved -= g.hi - g.lo
			for i, b := range m.busy {
				if b == g {
					m.busy = append(m.busy[:i], m.busy[i+1:]...)
					break
				}
			}
			m.mu.Unlock()
			close(g.done)
		}
		return failed
	}
}

// get downloads [lo, hi) in parts. A try that breaks off keeps what it received, and the next
// asks only for the rest.
func (m *mirrorFile) get(lo, hi int64) error {
	var err error
	for tries := 0; lo < hi && tries < mirrorTries; {
		n, e := m.part(lo, min(lo+mirrorPart, hi))
		lo += n
		if e != nil {
			err = e
			if tries++; tries < mirrorTries {
				time.Sleep(time.Duration(tries) * time.Second)
			}
		}
	}
	if lo < hi {
		return err
	}
	return nil
}

// part downloads [lo, hi) with one request, and gives how much of it is now in FILE.
func (m *mirrorFile) part(lo, hi int64) (int64, error) {
	req, err := http.NewRequest(http.MethodGet, m.URL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", lo, hi-1))
	resp, err := m.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	// Never the whole file: a server without ranges answers 200 with all of it.
	if resp.StatusCode != http.StatusPartialContent {
		return 0, fmt.Errorf("bytes %d-%d: %s (byte ranges are needed)", lo, hi-1, resp.Status)
	}
	var from, to, size int64
	if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &from, &to, &size); err != nil ||
		from != lo || to != hi-1 {
		return 0, fmt.Errorf("bytes %d-%d: the server sent %q", lo, hi-1, resp.Header.Get("Content-Range"))
	}
	m.mu.Lock()
	known := m.Size
	m.mu.Unlock()
	if known != 0 && known != size {
		return 0, fmt.Errorf("the file on the server changed: %d bytes, was %d", size, known)
	}
	b := make([]byte, hi-lo)
	n, readErr := io.ReadFull(resp.Body, b)
	_, writeErr := m.file.WriteAt(b[:n], lo)
	if writeErr == nil {
		writeErr = m.file.Sync()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Size = size
	m.Downloaded += int64(n)
	if writeErr != nil {
		m.save()
		return 0, writeErr
	}
	if n > 0 {
		m.Have = adding(m.Have, lo, lo+int64(n))
	}
	if err := m.save(); err != nil {
		return int64(n), err
	}
	return int64(n), readErr
}

func (m *mirrorFile) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	lo, hi, ok := oneRange(r.Header.Get("Range"))
	if !ok {
		// Without a range it would be the whole file.
		http.Error(w, "one byte range is needed", http.StatusRequestedRangeNotSatisfiable)
		return
	}
	m.mu.Lock()
	size := m.Size
	m.mu.Unlock()
	if size > 0 {
		if lo >= size {
			http.Error(w, "past the end", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		hi = min(hi, size)
	}
	if err := m.ensure(r.Context(), lo, hi); err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, errLimit) {
			status = http.StatusInsufficientStorage
		}
		fmt.Printf("mirror: %v\n", err)
		http.Error(w, err.Error(), status)
		return
	}
	m.mu.Lock()
	size = m.Size
	m.mu.Unlock()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(hi-lo, 10))
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", lo, hi-1, size))
	w.WriteHeader(http.StatusPartialContent)
	io.Copy(w, io.NewSectionReader(m.file, lo, hi-lo))
}

// oneRange reads "bytes=A-B" as [A, B+1).
func oneRange(h string) (lo, hi int64, ok bool) {
	spec, found := strings.CutPrefix(h, "bytes=")
	a, b, dash := strings.Cut(spec, "-")
	if !found || !dash {
		return 0, 0, false
	}
	lo, err1 := strconv.ParseInt(a, 10, 64)
	last, err2 := strconv.ParseInt(b, 10, 64)
	return lo, last + 1, err1 == nil && err2 == nil && lo >= 0 && last >= lo && last < 1<<62
}
