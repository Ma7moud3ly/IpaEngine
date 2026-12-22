// SPDX-License-Identifier: GPL-3.0-or-later

#include "names.h"

#include <fcntl.h>
#include <sys/mman.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/un.h>
#include <unistd.h>

#include <cerrno>
#include <cstdint>
#include <cstdio>
#include <cstring>

#include "log.h"
#include "path.h"

namespace idroid::names {
namespace {

// root.names.idx, as names.go writes it: four words (the magic, the number of slots, two of the
// store's own), then the slots, each a path's hash with its low two bits kMissing and kMore.
constexpr uint64_t kMagic = 0x3153454d414e5049ull;  // "IPNAMES1"
constexpr size_t kHeader = 4;
constexpr uint64_t kMissing = 1;  // not made yet
constexpr uint64_t kMore = 2;     // a folder: entries in it are not made yet

const uint64_t* g_slots;
uint64_t g_mask;
char g_sock[sizeof(sockaddr_un::sun_path)];

// The bits of a path, 0 when it is not listed. The store clears them as it makes the entries.
uint64_t bits(const char* rel) {
  uint64_t h = 14695981039346656037ull;
  for (const char* c = rel; *c; ++c) h = (h ^ static_cast<uint8_t>(*c)) * 1099511628211ull;
  h &= ~3ull;
  if (!h) h = 4;
  for (uint64_t i = (h >> 2) & g_mask, n = 0; n <= g_mask; ++n, i = (i + 1) & g_mask) {
    uint64_t v = __atomic_load_n(&g_slots[i], __ATOMIC_ACQUIRE);
    if (!v) return 0;
    if ((v & ~3ull) == h) return v & 3;
  }
  return 0;
}

bool request(const char* verb, const char* host_path) {
  char req[path::kMax + 8], reply[64];
  int n = snprintf(req, sizeof req, "%s %s\n", verb, host_path);
  if (n < 0 || static_cast<size_t>(n) >= sizeof req) return false;
  long got = ask(g_sock, req, static_cast<size_t>(n), reply, sizeof reply);
  if (got >= 3 && !memcmp(reply, "ok\n", 3)) return true;
  logf("ikernel: the store did not make %s (%s): %s", host_path, verb, got < 0 ? "no store" : got ? reply : "no answer");
  return false;
}

// Whether entries of the folder are not made yet.
bool more(const char* host_dir) {
  const char* rel = in_root(host_dir);
  return rel && *rel && (bits(rel) & kMore);
}

}  // namespace

const char* in_root(const char* p) {
  const char* root = path::root();
  size_t n = strlen(root);
  if (!strncmp(p, root, n) && p[n] == '/') return p + n;
  static const char kData[] = "/data/data/", kUser[] = "/data/user/0/";
  const char* other = nullptr;
  size_t skip = 0;
  if (!strncmp(root, kData, sizeof kData - 1)) other = kUser, skip = sizeof kData - 1;
  else if (!strncmp(root, kUser, sizeof kUser - 1)) other = kData, skip = sizeof kUser - 1;
  else return nullptr;
  size_t on = strlen(other), rest = n - skip;
  if (!strncmp(p, other, on) && !strncmp(p + on, root + skip, rest) && p[on + rest] == '/') return p + on + rest;
  return nullptr;
}

long ask(const char* sock, const char* req, size_t n, char* reply, size_t cap) {
  int s = socket(AF_UNIX, SOCK_STREAM | SOCK_CLOEXEC, 0);
  if (s < 0) return -1;
  sockaddr_un a{};
  a.sun_family = AF_UNIX;
  memcpy(a.sun_path, sock, strlen(sock) + 1);
  timeval wait{300, 0};
  setsockopt(s, SOL_SOCKET, SO_RCVTIMEO, &wait, sizeof wait);
  int c;
  while ((c = connect(s, reinterpret_cast<sockaddr*>(&a), sizeof a)) != 0 && errno == EINTR) {}
  if (c != 0 && errno != EISCONN) {
    int e = errno;
    close(s);
    errno = e;
    return -1;
  }
  size_t sent = 0, got = 0;
  while (sent < n) {
    ssize_t w = send(s, req + sent, n - sent, MSG_NOSIGNAL);
    if (w <= 0 && errno != EINTR) break;
    if (w > 0) sent += static_cast<size_t>(w);
  }
  while (sent == n && got < cap - 1) {
    ssize_t r = read(s, reply + got, cap - 1 - got);
    if (r < 0 && errno == EINTR) continue;
    if (r <= 0) break;
    got += static_cast<size_t>(r);
    if (memchr(reply, '\n', got)) break;
  }
  reply[got] = 0;
  close(s);
  return static_cast<long>(got);
}

void start(const char* sock) {
  if (strlen(sock) >= sizeof g_sock) return;
  strcpy(g_sock, sock);
  if (g_slots) return;
  const char* slash = strrchr(path::root(), '/');
  char file[path::kMax];
  int len = slash ? snprintf(file, sizeof file, "%.*s/root.names.idx", static_cast<int>(slash - path::root()), path::root()) : -1;
  if (len < 0 || static_cast<size_t>(len) >= sizeof file) return;
  int fd = open(file, O_RDONLY | O_CLOEXEC);
  if (fd < 0) return;
  struct stat st;
  void* m = MAP_FAILED;
  size_t size = 0;
  if (fstat(fd, &st) == 0 && st.st_size > static_cast<off_t>(kHeader * 8)) {
    size = static_cast<size_t>(st.st_size);
    m = mmap(nullptr, size, PROT_READ, MAP_SHARED, fd, 0);
  }
  close(fd);
  if (m == MAP_FAILED) return;
  auto* w = static_cast<const uint64_t*>(m);
  const uint64_t count = w[1];
  if (w[0] != kMagic || !count || (count & (count - 1)) || size != (kHeader + count) * 8) {
    logf("ikernel: %s is not a table of names", file);
    munmap(m, size);
    return;
  }
  g_mask = count - 1;
  g_slots = w + kHeader;
  path::set_names(make, more);
}

bool make(const char* host_path) {
  if (!g_slots) return false;
  const char* rel = in_root(host_path);
  return rel && (bits(rel) & kMissing) && request("name", host_path);
}

void listing(const char* host_dir) {
  if (g_slots && more(host_dir)) request("list", host_dir);
}

void listing_fd(int fd) {
  if (!g_slots || lseek(fd, 0, SEEK_CUR) != 0) return;
  char link[32], dir[path::kMax];
  snprintf(link, sizeof link, "/proc/self/fd/%d", fd);
  ssize_t n = readlink(link, dir, sizeof dir - 1);
  if (n <= 0) return;
  dir[n] = 0;
  listing(dir);
}

}  // namespace idroid::names
