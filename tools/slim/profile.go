package main

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

// profile makes a prefetch profile from fwprep store's fetch logs: the ranges iOS fetched, one
// line each ("NAME\tOFFSET\tLENGTH"), the overlapping and adjacent ones of a file joined, in
// the order iOS first used them. A store given the profile fetches them ahead of iOS. Lines the
// store fetched ahead (a seventh column, "prefetch") are left out. A profile among the logs is
// joined with them.
func profile(args []string) error {
	var out string
	var logs []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-o":
			i++
			if i >= len(args) {
				usage()
			}
			out = args[i]
		default:
			logs = append(logs, args[i])
		}
	}
	if out == "" || len(logs) == 0 {
		usage()
	}
	type piece struct{ lo, hi, t int64 }
	files := map[string][]piece{}
	for _, l := range logs {
		f, err := os.Open(l)
		if err != nil {
			return err
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			c := strings.Split(sc.Text(), "\t")
			if len(c) == 3 { // a profile's line: before the logs', in its own order
				c = []string{strconv.Itoa(len(files)), c[0], c[1], c[2], "", ""}
			}
			if len(c) < 6 || len(c) > 6 && c[6] == "prefetch" {
				continue
			}
			t, err1 := strconv.ParseInt(c[0], 10, 64)
			off, err2 := strconv.ParseInt(c[2], 10, 64)
			n, err3 := strconv.ParseInt(c[3], 10, 64)
			if err1 != nil || err2 != nil || err3 != nil || n <= 0 {
				continue
			}
			files[c[1]] = append(files[c[1]], piece{off, off + n, t})
		}
		f.Close()
		if err := sc.Err(); err != nil {
			return err
		}
	}
	type run struct {
		name   string
		lo, hi int64
		t      int64
	}
	var runs []run
	var total int64
	for name, ps := range files {
		sort.Slice(ps, func(i, j int) bool { return ps[i].lo < ps[j].lo })
		cur := run{name, ps[0].lo, ps[0].hi, ps[0].t}
		for _, p := range ps[1:] {
			if p.lo <= cur.hi {
				cur.hi = max(cur.hi, p.hi)
				cur.t = min(cur.t, p.t)
				continue
			}
			runs = append(runs, cur)
			cur = run{name, p.lo, p.hi, p.t}
		}
		runs = append(runs, cur)
	}
	sort.SliceStable(runs, func(i, j int) bool {
		if runs[i].t != runs[j].t {
			return runs[i].t < runs[j].t
		}
		if runs[i].name != runs[j].name {
			return runs[i].name < runs[j].name
		}
		return runs[i].lo < runs[j].lo
	})
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	for _, r := range runs {
		fmt.Fprintf(w, "%s\t%d\t%d\n", r.name, r.lo, r.hi-r.lo)
		total += r.hi - r.lo
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Printf("%s: %d runs in %d files, %.1f MB\n", out, len(runs), len(files), float64(total)/(1<<20))
	return nil
}
