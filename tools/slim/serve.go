package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"sync/atomic"
	"time"
)

// serve answers HTTP range requests for the files of a full root's archive: GET /root/PATH
// with a Range header gives those bytes of the file (a link is followed). It needs the
// archive's index (SYSTEM.tar.index.json: each file's data offset and size, each link's
// target), which fill_crashes.py writes. The phone reaches it through adb reverse; fwprep
// store fetches from it.
func serve(args []string) error {
	var in, addr string
	addr = "127.0.0.1:47124"
	for i := 0; i < len(args); i++ {
		next := func() string {
			i++
			if i >= len(args) {
				usage()
			}
			return args[i]
		}
		switch args[i] {
		case "-tar":
			in = next()
		case "-addr":
			addr = next()
		default:
			usage()
		}
	}
	if in == "" {
		usage()
	}
	raw, err := os.ReadFile(in + ".index.json")
	if err != nil {
		return fmt.Errorf("the archive's index: %w (fill_crashes.py writes it)", err)
	}
	var idx map[string]json.RawMessage
	if err := json.Unmarshal(raw, &idx); err != nil {
		return err
	}
	f, err := os.Open(in)
	if err != nil {
		return err
	}
	defer f.Close()
	// A file's [offset, size], or a link's target.
	lookup := func(name string) (off, size int64, ok bool) {
		for range 16 {
			v, found := idx[name]
			if !found {
				// A link among the folders: name through its target.
				if name = throughLink(idx, name); name == "" {
					return 0, 0, false
				}
				continue
			}
			var at [2]int64
			if json.Unmarshal(v, &at) == nil {
				return at[0], at[1], true
			}
			var target string
			if json.Unmarshal(v, &target) != nil {
				return 0, 0, false
			}
			if strings.HasPrefix(target, "/") {
				name = "root" + target
			} else {
				name = path.Clean(path.Join(path.Dir(name), target))
			}
		}
		return 0, 0, false
	}
	var requests, bytes atomic.Int64
	start := time.Now()
	go func() {
		for range time.Tick(10 * time.Second) {
			fmt.Printf("%s: %d requests, %.1f MB\n", time.Since(start).Round(time.Second), requests.Load(), mb(bytes.Load()))
		}
	}()
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		name := path.Clean(strings.TrimPrefix(r.URL.Path, "/"))
		off, size, ok := lookup(name)
		if !ok {
			fmt.Printf("not in the archive: %s\n", name)
			http.NotFound(w, r)
			return
		}
		requests.Add(1)
		w.Header().Set("Content-Type", "application/octet-stream")
		cw := &countWriter{ResponseWriter: w, n: &bytes}
		http.ServeContent(cw, r, path.Base(name), time.Time{}, io.NewSectionReader(f, off, size))
	})
	fmt.Printf("serving %s on %s (%d entries)\n", in, addr, len(idx))
	return http.ListenAndServe(addr, nil)
}

// throughLink is name with its deepest folder that is a link replaced by the link's target,
// or "" when none is.
func throughLink(idx map[string]json.RawMessage, name string) string {
	for dir := path.Dir(name); dir != "." && dir != "/"; dir = path.Dir(dir) {
		var target string
		if v, ok := idx[dir]; ok && json.Unmarshal(v, &target) == nil {
			if strings.HasPrefix(target, "/") {
				target = "root" + target
			} else {
				target = path.Join(path.Dir(dir), target)
			}
			return path.Clean(target + strings.TrimPrefix(name, dir))
		}
	}
	return ""
}

type countWriter struct {
	http.ResponseWriter
	n *atomic.Int64
}

func (c *countWriter) Write(b []byte) (int, error) {
	n, err := c.ResponseWriter.Write(b)
	c.n.Add(int64(n))
	return n, err
}
