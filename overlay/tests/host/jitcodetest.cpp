// SPDX-License-Identifier: GPL-3.0-or-later

// kernel/jit_code.cpp on shared memory mapped twice, as WebKit's: one view runs, the other is written.
// Runs on any Linux; what the instructions do is not tested here.
#include <sys/mman.h>

#include <atomic>
#include <cstdio>
#include <cstring>
#include <thread>
#include <vector>

#include "../../kernel/jit_code.h"
#include "../../kernel/plain_forms.h"
#include "../../kernel/vm.h"

namespace idroid { void logf(const char*, ...) {} }  // (lock.h's)

using namespace idroid;

static int fails;
static void check(bool ok, const char* what) {
  printf("  %-72s %s\n", what, ok ? "ok" : "FAIL");
  if (!ok) ++fails;
}

constexpr uint32_t kRetab = 0xd65f0fff, kRet = 0xd65f03c0, kNop = 0xd503201f;
constexpr uint64_t P = vm::kPage;
static uint32_t& at(uint64_t a) { return *reinterpret_cast<uint32_t*>(a); }

// `len` bytes at an address that is a whole guest page's.
static uint64_t map(uint64_t len, int flags) {
  auto p = reinterpret_cast<uint64_t>(mmap(nullptr, len + P, PROT_NONE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0));
  p = vm::round_up(p);
  return reinterpret_cast<uint64_t>(mmap(reinterpret_cast<void*>(p), len, PROT_READ | PROT_WRITE,
                                         flags | MAP_ANONYMOUS | MAP_FIXED, -1, 0));
}
static uint64_t again(uint64_t src, uint64_t len) {
  const uint64_t dst = map(len, MAP_PRIVATE);
  return reinterpret_cast<uint64_t>(mremap(reinterpret_cast<void*>(src), 0, len, MREMAP_MAYMOVE | MREMAP_FIXED,
                                           reinterpret_cast<void*>(dst)));
}
static void protect(uint64_t a, uint64_t len, int prot) { mprotect(reinterpret_cast<void*>(a), len, prot); }
static long mappings() {
  long n = 0;
  FILE* f = fopen("/proc/self/maps", "r");
  for (int c; (c = fgetc(f)) != EOF;) n += c == '\n';
  fclose(f);
  return n;
}

int main() {
  constexpr uint64_t L = 64 * P;
  const uint64_t run = map(L, MAP_SHARED);
  check(!jit_code::contains(run) && !jit_code::rewrite(run, kRetab, kRet), "nothing is known at the start");
  jit_code::note(run, L);
  const uint64_t write = again(run, L);
  jit_code::note_copy(run, write, L);
  for (uint64_t i = 0; i < L; i += 4) at(write + i) = kRetab;
  protect(run, L, PROT_READ);
  check(jit_code::contains(run + L - 4) && !jit_code::contains(run + L), "the range, not more");
  check(jit_code::rewrite(run + 8, kRetab, kRet) && at(run + 8) == kRet && at(write + 8) == kRet,
        "a view that cannot be written is rewritten, in both");
  check(at(run + 4) == kRetab && at(run + 12) == kRetab, "its neighbours stay");
  check(jit_code::rewrite(write + 20, kRetab, kRet) && at(run + 20) == kRet, "by the other view's address too");
  at(write + 24) = kNop;
  check(jit_code::rewrite(run + 24, kRetab, kRet) && at(run + 24) == kNop,
        "the program's own change stays, and the thread goes again");

  const uint64_t other = map(4 * P, MAP_PRIVATE);
  at(other + P) = kRetab;
  jit_code::note(other, 4 * P);
  check(!jit_code::rewrite(other + P, kRetab, kRet) && at(other + P) == kRetab, "private memory is left alone");
  check(!jit_code::contains(other + P) && jit_code::contains(other), "and its page not tried again");

  // New memory at the same address: the kept mapping of the old one must not be written.
  jit_code::rewrite(run + 3 * P, kRetab, kRet);
  jit_code::forget(run + 3 * P, P);
  mmap(reinterpret_cast<void*>(run + 3 * P), P, PROT_READ | PROT_WRITE, MAP_SHARED | MAP_ANONYMOUS | MAP_FIXED, -1, 0);
  jit_code::note(run + 3 * P, P);
  at(run + 3 * P + 4) = kRetab;
  check(jit_code::rewrite(run + 3 * P + 4, kRetab, kRet) && at(run + 3 * P + 4) == kRet &&
            at(write + 3 * P + 4) == kRetab,
        "new memory at an old address is the one that is written");

  const long before = mappings();
  for (uint64_t p = 0; p < L; p += P) jit_code::rewrite(run + p + 64, kRetab, kRet);
  check(mappings() - before <= 16, "no more than 16 mappings are kept");

  // Threads trap on the same and on different instructions while the program writes others.
  for (uint64_t i = 0; i < L; i += 4)
    if (i < 3 * P || i >= 4 * P) at(write + i) = kRetab;
  std::atomic<bool> bad{false};
  std::vector<std::thread> threads;
  for (int t = 0; t < 6; ++t)
    threads.emplace_back([&, t] {
      for (uint64_t k = 0; k < L / 4; ++k) {
        const uint64_t i = (t & 1 ? k : L / 4 - 1 - k) * 4;
        if (i >= 3 * P && i < 4 * P) continue;
        const uint32_t w = __atomic_load_n(&at(run + i), __ATOMIC_ACQUIRE);
        if (t == 5 && i % 64 == 0) __atomic_store_n(&at(write + i), kNop, __ATOMIC_RELEASE);
        else if (w == kRetab && !jit_code::rewrite(run + i, w, kRet)) bad = true;
      }
    });
  for (auto& t : threads) t.join();
  bool all = true;
  for (uint64_t i = 0; i < L; i += 4)
    if (i < 3 * P || i >= 4 * P) all = all && at(run + i) == (i % 64 ? kRet : kNop);
  check(!bad && all, "six threads at once");

  jit_code::forget_all();
  check(!jit_code::contains(run) && !jit_code::rewrite(run, kRetab, kRet), "nothing is known after an exec");
  printf("%s\n", fails ? "FAILED" : "all passed");
  return fails != 0;
}
