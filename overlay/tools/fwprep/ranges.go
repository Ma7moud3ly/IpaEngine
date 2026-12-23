// SPDX-License-Identifier: GPL-3.0-or-later

package main

// fwprep ranges finds the byte ranges of an IPSW that hold a list of the root's files,
// without downloading the files:
//
//	fwprep ranges [-device MODEL] [-ipsw URL|PATH] [-o ranges.json] LIST
//
// LIST has a root-relative path a line, or "SIZE<TAB>PATH". Paths
// under the OS cryptex's place in the root are looked up in the cryptex image, the rest
// in the System volume's. Metadata (the zip directory, AEA headers, APFS trees,
// compression tables) is fetched; file contents are only mapped to the AEA segments
// that hold them. The output has the merged IPSW byte ranges and their total size.

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	apfs "github.com/blacktop/go-apfs"
	"github.com/blacktop/go-apfs/types"

	"idroid/tools/fwprep/aea"
)

// The phone's IPSW on Apple's CDN (Device.java).
const defaultIPSW = "https://updates.cdn-apple.com/2026FallFCS/c88fcdd7-5c0b-4f57-81f3-42fc081327fc/iPhone14,7_27.2.1_24B156_Restore.ipsw"

// Where install puts the OS cryptex in the root (install.go).
var cryptexPrefixes = []string{"private/preboot/Cryptexes/OS/", "System/Volumes/Preboot/Cryptexes/OS/"}

// rangesChunk is go-apfs's decmpfs chunk. A file is read one chunk a call, so a chunk
// that fails to decode does not hide the rest.
const rangesChunk = 64 << 10

var errNotInImage = errors.New("not in the image")

type rangesMember struct {
	Name   string `json:"name"`
	Offset int64  `json:"offset"`
	Size   int64  `json:"size"`
}

type rangesReport struct {
	IPSW          string         `json:"ipsw"`
	IPSWSize      int64          `json:"ipswSize"`
	Device        string         `json:"device"`
	Members       []rangesMember `json:"members"`
	Listed        int            `json:"listed"`
	Found         int            `json:"found"`
	FileBytes     int64          `json:"fileBytes"`     // logical size of the files found
	Missing       []string       `json:"missing"`       // not in the images (made by fwprep, iDroid or iOS)
	Failed        []string       `json:"failed"`        // in an image but unreadable
	MetadataBytes int64          `json:"metadataBytes"` // fetched while looking the files up
	ContentBytes  int64          `json:"contentBytes"`  // segments holding the files' contents
	TotalBytes    int64          `json:"totalBytes"`    // both, merged: the download
	Requests      int            `json:"requests"`
	Ranges        [][2]int64     `json:"ranges"` // [start, end) in the IPSW
}

func rangesCmd(args []string) error {
	fl := flag.NewFlagSet("ranges", flag.ExitOnError)
	device := fl.String("device", phoneDevice, "the device the firmware is for")
	source := fl.String("ipsw", "", "the IPSW: an http(s) URL or a local file (default: the phone's on Apple's CDN)")
	out := fl.String("o", "ranges.json", "the report to write")
	fl.Parse(args)
	if fl.NArg() != 1 {
		usage()
	}
	fw, ok := firmwares[*device]
	if !ok {
		return fmt.Errorf("no firmware known for %s", *device)
	}
	if *source == "" {
		if *device != phoneDevice {
			return fmt.Errorf("-ipsw is needed for %s", *device)
		}
		*source = defaultIPSW
	}
	paths, err := readPathList(fl.Arg(0))
	if err != nil {
		return err
	}

	var base io.ReaderAt
	var size int64
	if strings.HasPrefix(*source, "http://") || strings.HasPrefix(*source, "https://") {
		h, err := openHTTP(*source)
		if err != nil {
			return err
		}
		base, size = h, h.size
	} else {
		f, err := os.Open(*source)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		base, size = f, info.Size()
	}
	if size != fw.ipswSize {
		return fmt.Errorf("wrong IPSW size: %d (expected %d)", size, fw.ipswSize)
	}
	rec := &recorder{ReaderAt: base}
	ipsw, err := parseLocalIPSW(rec, size, fw.members())
	if err != nil {
		return err
	}

	keyDir := filepath.Dir(*out)
	system, err := openVolume(ipsw, fw.systemImage, keyDir)
	if err != nil {
		return err
	}
	volumes := []*volume{system}
	var cryptex *volume
	if fw.cryptexImage != "" {
		if cryptex, err = openVolume(ipsw, fw.cryptexImage, keyDir); err != nil {
			return err
		}
		volumes = append(volumes, cryptex)
	}

	report := rangesReport{IPSW: *source, IPSWSize: size, Device: *device, Listed: len(paths)}
	for _, v := range volumes {
		report.Members = append(report.Members, rangesMember{v.name, v.offset, v.size})
	}
	for i, p := range paths {
		v, rel := system, p
		if cryptex != nil {
			for _, prefix := range cryptexPrefixes {
				if r, ok := strings.CutPrefix(p, prefix); ok {
					v, rel = cryptex, r
					break
				}
			}
		}
		n, err := v.read(rel)
		switch {
		case errors.Is(err, errNotInImage):
			report.Missing = append(report.Missing, p)
		case err != nil:
			report.Failed = append(report.Failed, p)
			fmt.Fprintf(os.Stderr, "%s: %v\n", p, err)
		default:
			report.Found++
			report.FileBytes += n
		}
		if (i+1)%500 == 0 || i+1 == len(paths) {
			fmt.Fprintf(os.Stderr, "%d/%d files, %d requests\n", i+1, len(paths), rec.count())
		}
	}

	metadata := rec.merged()
	var content []span
	for _, v := range volumes {
		content = append(content, v.contentSpans()...)
	}
	content = mergeSpans(content)
	all := mergeSpans(append(slices.Clone(metadata), content...))
	report.MetadataBytes = spanBytes(metadata)
	report.ContentBytes = spanBytes(content)
	report.TotalBytes = spanBytes(all)
	report.Requests = rec.count()
	report.Ranges = make([][2]int64, len(all))
	for i, s := range all {
		report.Ranges[i] = [2]int64{s.Start, s.End}
	}

	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out, append(data, '\n'), 0o644); err != nil {
		return err
	}
	const mb = 1 << 20
	fmt.Printf("files: %d listed, %d found (%.1f MB), %d missing, %d failed\n",
		report.Listed, report.Found, float64(report.FileBytes)/mb, len(report.Missing), len(report.Failed))
	fmt.Printf("download: %.1f MB in %d ranges (metadata %.1f MB, contents %.1f MB), %d requests\n",
		float64(report.TotalBytes)/mb, len(all), float64(report.MetadataBytes)/mb, float64(report.ContentBytes)/mb, report.Requests)
	fmt.Printf("wrote %s\n", *out)
	return nil
}

// readPathList reads LIST: a path a line, or "SIZE<TAB>PATH".
func readPathList(name string) ([]string, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var paths []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if size, rest, ok := strings.Cut(line, "\t"); ok {
			if _, err := strconv.ParseInt(size, 10, 64); err == nil {
				line = rest
			}
		}
		if line = strings.Trim(line, "/"); line != "" {
			paths = append(paths, line)
		}
	}
	return paths, sc.Err()
}

// Spans ---------------------------------------------------------------------------------

type span struct{ Start, End int64 } // [Start, End)

// mergeSpans sorts s and joins the spans that overlap or touch.
func mergeSpans(s []span) []span {
	slices.SortFunc(s, func(a, b span) int { return cmp.Compare(a.Start, b.Start) })
	var out []span
	for _, x := range s {
		if n := len(out); n > 0 && x.Start <= out[n-1].End {
			out[n-1].End = max(out[n-1].End, x.End)
			continue
		}
		out = append(out, x)
	}
	return out
}

func spanBytes(s []span) (n int64) {
	for _, x := range s {
		n += x.End - x.Start
	}
	return n
}

// recorder notes the byte ranges read from the IPSW.
type recorder struct {
	io.ReaderAt
	mu    sync.Mutex
	spans []span
	reads int
}

func (r *recorder) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.ReaderAt.ReadAt(p, off)
	if n > 0 {
		r.mu.Lock()
		r.spans = append(r.spans, span{off, off + int64(n)})
		r.reads++
		r.mu.Unlock()
	}
	return n, err
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads
}

func (r *recorder) merged() []span {
	r.mu.Lock()
	defer r.mu.Unlock()
	return mergeSpans(slices.Clone(r.spans))
}

// HTTP ----------------------------------------------------------------------------------

// httpReader reads a file on a web server with byte-range requests, one a ReadAt.
type httpReader struct {
	url    string
	size   int64
	client *http.Client
	once   bool // no retries: the caller's
}

// statusError is an answer that is not the bytes asked for.
type statusError struct {
	off, n int64
	code   int
	status string
}

func (e *statusError) Error() string { return fmt.Sprintf("bytes %d+%d: %s", e.off, e.n, e.status) }

// final is whether asking again is of no use: the server says the file is not there, or not
// for us.
func final(err error) bool {
	var s *statusError
	return errors.As(err, &s) && s.code >= 400 && s.code < 500 &&
		s.code != http.StatusRequestTimeout && s.code != http.StatusTooManyRequests
}

func openHTTP(url string) (*httpReader, error) {
	h := &httpReader{url: url, client: &http.Client{Timeout: 10 * time.Minute}}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Range", "bytes=0-0")
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
	if resp.StatusCode != http.StatusPartialContent {
		return nil, fmt.Errorf("%s: %s (byte ranges are needed)", url, resp.Status)
	}
	_, total, _ := strings.Cut(resp.Header.Get("Content-Range"), "/")
	if h.size, err = strconv.ParseInt(total, 10, 64); err != nil {
		return nil, fmt.Errorf("%s: no size in Content-Range", url)
	}
	return h, nil
}

func (h *httpReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("negative offset")
	}
	if off >= h.size {
		return 0, io.EOF
	}
	n := int(min(int64(len(p)), h.size-off))
	var err error
	for try := range 4 {
		if try > 0 {
			time.Sleep(time.Duration(try) * 2 * time.Second)
		}
		if err = h.fetch(p[:n], off); err == nil || h.once || final(err) {
			break
		}
	}
	if err != nil {
		return 0, err
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (h *httpReader) fetch(p []byte, off int64) error {
	if len(p) == 0 {
		return nil
	}
	req, err := http.NewRequest(http.MethodGet, h.url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+int64(len(p))-1))
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		return &statusError{off, int64(len(p)), resp.StatusCode, resp.Status}
	}
	_, err = io.ReadFull(resp.Body, p)
	return err
}

// Volumes -------------------------------------------------------------------------------

// volume is an APFS image of the IPSW, open for lookups.
type volume struct {
	name    string
	offset  int64       // of the member in the IPSW
	size    int64       // of the member
	archive *aea.Reader // nil for a plain image
	plain   *dryReader
	fs      *apfs.Reader
	buf     []byte
}

func openVolume(ipsw *localIPSW, name, keyDir string) (*volume, error) {
	section, size, err := ipsw.section(name)
	if err != nil {
		return nil, err
	}
	offset, err := ipsw.members[name].DataOffset()
	if err != nil {
		return nil, err
	}
	v := &volume{name: name, offset: offset, size: size, buf: make([]byte, rangesChunk)}
	plain, plainSize := section, size
	magic := make([]byte, 4)
	if _, err := section.ReadAt(magic, 0); err == nil && string(magic) == "AEA1" {
		key, err := archiveKey(section, size, filepath.Join(keyDir, name+".key"))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if v.archive, err = aea.NewReader(section, size, key, 256<<20); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		plain, plainSize = v.archive, v.archive.Size()
	}
	v.plain = &dryReader{ReaderAt: plain, size: plainSize}
	if v.fs, err = apfs.OpenReader(v.plain, plainSize); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return v, nil
}

// read looks path up and notes the plaintext ranges holding its contents, without
// reading them. It returns the file's size.
func (v *volume) read(path string) (int64, error) {
	e, err := v.fs.Lookup(path)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", errNotInImage, err)
	}
	switch e.Type {
	case uint16(types.DT_REG):
	case uint16(types.DT_LNK):
		_, err := v.fs.Readlink(e.ID)
		return 0, err
	default:
		return 0, nil
	}
	f, err := v.fs.OpenFileID(e.ID)
	if err != nil {
		return 0, err
	}
	v.plain.dry = true
	defer func() { v.plain.dry = false }()
	for off := int64(0); off < f.Size; off += rangesChunk {
		readDry(f, v.buf[:min(rangesChunk, f.Size-off)], off)
	}
	return f.Size, nil
}

// readDry reads a chunk of a file over a dry source. Its data is filler, so decoding it
// fails, or may panic; either is ignored, as the ranges it read are all that is wanted.
func readDry(f io.ReaderAt, p []byte, off int64) {
	defer func() { recover() }()
	f.ReadAt(p, off)
}

// contentSpans are the IPSW byte ranges holding the plaintext read dry: the AEA segments
// that hold it, or the plaintext itself in a plain image.
func (v *volume) contentSpans() []span {
	var out []span
	for _, s := range mergeSpans(v.plain.spans) {
		if v.archive == nil {
			out = append(out, span{v.offset + s.Start, v.offset + s.End})
			continue
		}
		step := v.archive.SegmentSize()
		for seg := s.Start / step * step; seg < s.End; seg += step {
			if off, n, ok := v.archive.SourceSpan(seg); ok {
				out = append(out, span{v.offset + off, v.offset + off + n})
			}
		}
	}
	return mergeSpans(out)
}

// dryReader is an image's plaintext. While dry is false it reads through; while true it
// notes the range asked for and fills it with 0xff, which go-apfs takes as a stored
// (uncompressed) chunk of an LZFSE, LZBITMAP or zlib file, so most chunks skip a decoder.
type dryReader struct {
	io.ReaderAt
	size  int64
	dry   bool
	spans []span // plaintext ranges asked for while dry
}

func (d *dryReader) ReadAt(p []byte, off int64) (int, error) {
	if !d.dry {
		return d.ReaderAt.ReadAt(p, off)
	}
	if off < 0 || off >= d.size {
		return 0, io.EOF
	}
	n := min(int64(len(p)), d.size-off)
	if k := len(d.spans); k > 0 && d.spans[k-1].End == off {
		d.spans[k-1].End = off + n
	} else {
		d.spans = append(d.spans, span{off, off + n})
	}
	for i := range p[:n] {
		p[i] = 0xff
	}
	if n < int64(len(p)) {
		return int(n), io.EOF
	}
	return int(n), nil
}
