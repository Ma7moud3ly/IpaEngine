// SPDX-License-Identifier: GPL-3.0-or-later

// vm_copy into the pages of kernel/plain_pages.h: the bytes, the protection and the refusals, and
// that no file and no list of mappings is read for it. In the staged tree, linked as memobjtest is.
#define main memobjtest_main
#include "memobjtest.cpp"
#undef main

#include <time.h>

#include "../../kernel/plain_pages.h"

static constexpr uint64_t kSrc = 0x402000000ull, kDst = 0x402400000ull, kGap = 0x402900000ull;
static constexpr uint64_t kPicture = 0x24000;  // the whole pages of 240 x 160 pixels

static uint8_t* at(uint64_t a) { return reinterpret_cast<uint8_t*>(a); }
static void room(uint64_t a, uint64_t len, int prot) {
  memobj::on_unmap(a, len);
  if (mmap(at(a), len, prot, MAP_PRIVATE | MAP_ANONYMOUS | MAP_FIXED, -1, 0) == MAP_FAILED) fatal("map %#llx", (unsigned long long)a);
}
// As vm.cpp makes memory for the guest.
static void plain(uint64_t a, uint64_t len) {
  room(a, len, PROT_READ | PROT_WRITE);
  memobj::g_plain.add(a, a + len);
}
static bool filled(uint64_t a, uint64_t len, uint8_t v) {
  for (uint64_t i = 0; i < len; ++i)
    if (at(a)[i] != v) return false;
  return true;
}
static long reads() {
  char text[512] = {};
  long n = -1;
  const int fd = open("/proc/self/io", O_RDONLY | O_CLOEXEC);
  if (fd >= 0 && read(fd, text, sizeof text - 1) > 0)
    if (const char* p = strstr(text, "syscr: ")) n = atol(p + 7);
  close(fd);
  return n;
}

int main() {
  setbuf(stdout, nullptr);
  const char* base = getenv("TMPDIR");
  char root[200];
  snprintf(root, sizeof root, "%s/plaincopytest.XXXXXX", base && *base ? base : "/data/local/tmp");
  if (!mkdtemp(root)) fatal("mkdtemp failed");
  snprintf(path::g_shm_dir, sizeof path::g_shm_dir, "%s/.ikernel-shm", root);
  shm::init();
  memobj::init();

  for (const uint64_t len : {kPicture, uint64_t{64 << 10}, uint64_t{1 << 20}, uint64_t{2 << 20}}) {
    plain(kSrc, len);
    plain(kDst, len);
    memset(at(kSrc), 0x5a, len);
    const long a = reads(), b = reads();
    const int kr = memobj::vm_copy(kSrc, len, kDst);
    const long c = reads();
    char what[96];
    snprintf(what, sizeof what, "%#llx bytes are copied", (unsigned long long)len);
    check(kr == 0 && filled(kDst, len, 0x5a), what);
    check(a >= 0 && c - b == b - a, "  nothing is read for it");
    check(memobj::g_plain.all(kDst, kDst + len) && memobj::g_plain.all(kSrc, kSrc + len), "  both stay plain");
    at(kDst)[1] = 1;
    at(kSrc)[2] = 2;
    check(at(kSrc)[1] == 0x5a && at(kDst)[2] == 0x5a, "  a later write is in its own copy only");
  }
  {
    // A page of the destination was a guard page for a while: its mark is gone, the copy is the same.
    plain(kSrc, kPicture);
    plain(kDst, kPicture);
    memset(at(kSrc), 0x33, kPicture);
    for (const int prot : {PROT_NONE, PROT_READ | PROT_WRITE}) {
      memobj::on_protect(kDst, vm::kPage, prot);
      if (mprotect(at(kDst), vm::kPage, prot)) fatal("mprotect");
      if (prot == PROT_NONE) check(memobj::vm_copy(kSrc, kPicture, kDst) != 0, "a page nobody may write refuses the copy");
    }
    check(!memobj::g_plain.all(kDst, kDst + kPicture) && memobj::vm_copy(kSrc, kPicture, kDst) == 0 &&
          filled(kDst, kPicture, 0x33), "a page that was a guard page takes it");
    memobj::on_protect(kDst + vm::kPage, vm::kPage, PROT_READ);
    if (mprotect(at(kDst + vm::kPage), vm::kPage, PROT_READ)) fatal("mprotect");
    memset(at(kSrc), 0x44, kPicture);
    check(memobj::vm_copy(kSrc, kPicture, kDst) == 2 /*KERN_PROTECTION_FAILURE*/ && filled(kDst, kPicture, 0x33),
          "a read-only page refuses it, and nothing is written");
  }
  {
    // Onto an old snapshot, and from one.
    room(kSrc, 1 << 20, PROT_READ | PROT_WRITE);
    room(kDst, 1 << 20, PROT_READ | PROT_WRITE);
    memset(at(kSrc), 0x61, 1 << 20);
    check(memobj::vm_copy(kSrc, 1 << 20, kDst) == 0 && filled(kDst, 1 << 20, 0x61), "other memory takes a snapshot, as before");
    plain(kGap, 1 << 20);
    check(memobj::vm_copy(kDst, 1 << 20, kGap) == 0 && filled(kGap, 1 << 20, 0x61), "a snapshot is a source");
    plain(kDst + (1 << 20), 1 << 20);
    memset(at(kGap), 0x62, 1 << 20);
    check(memobj::vm_copy(kGap, 1 << 20, kDst + (512 << 10)) == 0 && filled(kDst + (512 << 10), 1 << 20, 0x62) &&
          filled(kDst, 512 << 10, 0x61) && filled(kSrc, 1 << 20, 0x61), "half onto a snapshot changes only its range");
  }
  {
    plain(kDst, kPicture);
    memset(at(kDst), 7, kPicture);
    room(kSrc, kPicture, PROT_NONE);
    check(memobj::vm_copy(kSrc, kPicture, kDst) != 0 && filled(kDst, kPicture, 7), "a source nobody may read fails");
  }
  {
    // The time of one picture, as a game gives 60 a second.
    plain(kSrc, kPicture);
    plain(kDst, kPicture);
    timespec t0, t1;
    clock_gettime(CLOCK_MONOTONIC, &t0);
    bool ok = true;
    for (int i = 0; i < 600; ++i) {
      memset(at(kSrc), i, kPicture);
      ok &= memobj::vm_copy(kSrc, kPicture, kDst) == 0 && at(kDst)[kPicture - 1] == static_cast<uint8_t>(i);
    }
    clock_gettime(CLOCK_MONOTONIC, &t1);
    check(ok, "600 pictures");
    printf("  %.3f ms a picture\n", ((t1.tv_sec - t0.tv_sec) * 1e3 + (t1.tv_nsec - t0.tv_nsec) / 1e6) / 600);
  }
  cleanup_dir(path::g_shm_dir);
  rmdir(root);
  printf("%s\n", g_fail ? "FAILED" : "ALL OK");
  return g_fail != 0;
}
