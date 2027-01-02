// SPDX-License-Identifier: GPL-3.0-or-later

#include "jit_code.h"

#include <sys/mman.h>

#include <atomic>
#include <cerrno>
#include <new>

#include "lock.h"
#include "plain_forms.h"
#include "vm.h"

namespace idroid::jit_code {
namespace {

Lock g_lock;
plain_forms::CodeRanges g_ranges;
std::atomic<int> g_any{0};  // g_ranges.count, read without the lock

// The guest's mapping may allow no writing, so an instruction is written through a mapping of our own, of
// the same shared memory. A page at a time, since the next page may be other memory; the last ones are kept.
struct Window { uint64_t page, ours; };
Window g_windows[16];

Window& window_of(uint64_t page) { return g_windows[page / vm::kPage % 16]; }

void close(Window& w) {
  if (w.ours) munmap(reinterpret_cast<void*>(w.ours), vm::kPage);
  w = {};
}

// Where pc's memory can be written, or null.
uint32_t* writable(uint64_t pc) {
  const uint64_t page = vm::round_down(pc);
  Window& w = window_of(page);
  if (!w.ours || w.page != page) {
    close(w);
    // An old size of 0 maps the pages of a shared mapping a second time.
    void* p = mremap(reinterpret_cast<void*>(page), 0, vm::kPage, MREMAP_MAYMOVE);
    if (p == MAP_FAILED) return nullptr;
    if (mprotect(p, vm::kPage, PROT_READ | PROT_WRITE) != 0) {
      munmap(p, vm::kPage);
      return nullptr;
    }
    w = {page, reinterpret_cast<uint64_t>(p)};
  }
  return reinterpret_cast<uint32_t*>(w.ours + (pc - page));
}

void flush(const void* p) {
  auto* c = const_cast<char*>(static_cast<const char*>(p));
  __builtin___clear_cache(c, c + 4);
}

}  // namespace

void note(uint64_t addr, uint64_t len) {
  Hold hold(g_lock);
  g_ranges.add(addr, addr + len);
  g_any.store(g_ranges.count, std::memory_order_release);
}

void note_copy(uint64_t src, uint64_t dst, uint64_t len) {
  if (!g_any.load(std::memory_order_acquire)) return;
  Hold hold(g_lock);
  g_ranges.copy(src, dst, len);
  g_any.store(g_ranges.count, std::memory_order_release);
}

void forget(uint64_t addr, uint64_t len) {
  if (!g_any.load(std::memory_order_acquire)) return;
  Hold hold(g_lock);
  g_ranges.forget(addr, addr + len);
  for (Window& w : g_windows)
    if (w.ours && addr < w.page + vm::kPage && w.page < addr + len) close(w);
  g_any.store(g_ranges.count, std::memory_order_release);
}

void reset_after_fork() { new (&g_lock) Lock(); }

void forget_all() {
  reset_after_fork();
  for (Window& w : g_windows) close(w);
  g_ranges.count = 0;
  g_any.store(0, std::memory_order_release);
}

bool contains(uint64_t pc) {
  if (!g_any.load(std::memory_order_acquire)) return false;
  Hold hold(g_lock);
  return g_ranges.contains(pc);
}

bool rewrite(uint64_t pc, uint32_t insn, uint32_t plain) {
  if (!g_any.load(std::memory_order_acquire)) return false;
  const int saved_errno = errno;
  Hold hold(g_lock);
  bool done = false;
  if (g_ranges.contains(pc)) {
    const auto* code = reinterpret_cast<const uint32_t*>(pc);
    if (uint32_t* to = writable(pc)) {
      uint32_t was = insn;
      // The program may write its code at the same moment: then its instruction stays.
      __atomic_compare_exchange_n(to, &was, plain, false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE);
      flush(to);
      flush(code);
      done = __atomic_load_n(code, __ATOMIC_ACQUIRE) != insn;
    }
    // Not the same memory after all: these instructions go on being done in software.
    if (!done) {
      const uint64_t page = vm::round_down(pc);
      g_ranges.forget(page, page + vm::kPage);
      close(window_of(page));
    }
  }
  errno = saved_errno;
  return done;
}

}  // namespace idroid::jit_code
