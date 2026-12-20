// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// lazyPiece is the cache's piece in ikernel's lazy store (kernel/lazy.cpp): a page with a hole
// left in it is still fetched when touched.
const lazyPiece = 16 << 10

// fetchPatchTargets fetches from the lazy store (store.sock beside the root, docs/lazy-store.md
// in IPA Runtime) the bytes of the cache in dir that the code patches check and write, where
// they are still holes. A hole reads as zeros: its check fails, and a patch written into it
// leaves the rest of its block zeros the store never fetches. A cache with no holes there
// needs no store.
func fetchPatchTargets(root, dir string) error {
	selectCodePatches(dir)
	all, err := filepath.Glob(filepath.Join(dir, "dyld_shared_cache_arm64e*"))
	if err != nil {
		return err
	}
	sock := filepath.Join(filepath.Dir(root), "store.sock")
	for _, p := range all {
		if !cacheFileName.MatchString(filepath.Base(p)) {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		if err := fetchFilePatchTargets(abs, sock); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(p), err)
		}
	}
	return nil
}

// fetchFilePatchTargets fetches the holes under the code patches in the cache file path.
func fetchFilePatchTargets(path, sock string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	b, err := syscall.Mmap(int(f.Fd()), 0, int(info.Size()), syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return err
	}
	defer syscall.Munmap(b)
	if !strings.HasPrefix(string(b[:7]), "dyld_v1") {
		return nil
	}
	maps, err := plainMappings(b)
	if err != nil {
		return err
	}
	// The patches made in the cache (activePatches) and those for the CPU alone, which
	// saveCPUFile checks in their own file (codePatches).
	var todo []codePatch
	for _, p := range activePatches {
		if p.cpuSubcache == "" {
			todo = append(todo, p)
		}
	}
	for _, p := range codePatches {
		if p.cpuSubcache != "" && filepath.Base(path) == "dyld_shared_cache_arm64e"+p.cpuSubcache {
			todo = append(todo, p)
		}
	}
	for _, p := range todo {
		for _, m := range maps {
			if p.addr < m.addr || p.addr >= m.addr+m.size {
				continue
			}
			at := int64(m.foff + p.addr - m.addr)
			off := at &^ (lazyPiece - 1)
			end := (at + int64(max(len(p.words), len(p.expect)))*4 + lazyPiece - 1) &^ (lazyPiece - 1)
			if len(holes(int(f.Fd()), off, end)) > 0 {
				if err := askStore(sock, path, off, end-off); err != nil {
					return fmt.Errorf("patch at %#x: %w", p.addr, err)
				}
			}
			break
		}
	}
	return nil
}

// askStore asks the store on sock for [off, off+n) of path, as ikernel does.
func askStore(sock, path string, off, n int64) error {
	c, err := net.DialTimeout("unix", sock, 5*time.Second)
	if err != nil {
		return fmt.Errorf("not fetched yet, and no lazy store: %w", err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err := fmt.Fprintf(c, "need %d %d %s\n", off, n, path); err != nil {
		return err
	}
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		return err
	}
	if line != "ok\n" {
		return fmt.Errorf("the lazy store answered %q", strings.TrimSpace(line))
	}
	return nil
}
