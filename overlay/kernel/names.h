// SPDX-License-Identifier: GPL-3.0-or-later

// Lazy names (docs/lazy-store.md in IpaEngine): files, links and folders of the root that are
// not on the phone, not even empty. The store lists them in root.names.idx beside the root
// (overlay/tools/fwprep/names.go), which every process maps: a path that is not there is looked
// up in it, without a system call, and only a listed one is asked for.
#pragma once
#include <cstddef>

namespace idroid::names {

// The store at the socket sock runs: maps the table, if there is one.
void start(const char* sock);

// The host path is not there, or may not be: true if it was listed and the store made it.
bool make(const char* host_path);
// Before a folder is read: the store makes what is listed in it.
void listing(const char* host_dir);
// The same for a descriptor of it, at its start.
void listing_fd(int fd);

// A path of the root without the root ("/System/..."), or null for any other. An app's folder
// is both /data/data/PKG and /data/user/0/PKG.
const char* in_root(const char* host_path);

// Sends a request line to the store and waits for the answer, NUL-terminated in reply: its
// length, or -1 when there is no store. Only system calls.
long ask(const char* sock, const char* req, size_t n, char* reply, size_t cap);

}  // namespace idroid::names
