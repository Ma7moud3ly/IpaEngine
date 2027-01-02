// SPDX-License-Identifier: GPL-3.0-or-later

// kernel/wrapped_surface.h: what of an app's memory reaches the surface made around it.
#include <cstdio>

#include "../../kernel/wrapped_surface.h"

using namespace idroid;

static int fails;
static void check(bool ok, const char* what) {
  printf("  %-60s %s\n", what, ok ? "ok" : "FAIL");
  if (!ok) ++fails;
}

// The app's memory: kPages pages from kBase, where nothing after g_mapped bytes is mapped.
static constexpr uint64_t kBase = 0x100000000, kPages = 4, kSize = kPages * vm::kPage;
static std::vector<uint8_t> g_memory(kSize);
static uint64_t g_mapped = kSize;
static bool read(void* to, uint64_t from, size_t n) {
  if (from < kBase || from + n > kBase + g_mapped) return false;
  memcpy(to, g_memory.data() + (from - kBase), n);
  return true;
}

static std::vector<uint8_t> reply(const std::vector<uint8_t>& pixels) {
  std::vector<uint8_t> r(0x88 + 0x98);
  const uint64_t at = reinterpret_cast<uint64_t>(pixels.data()), room = pixels.size();
  memcpy(r.data(), &at, 8);
  memcpy(r.data() + 0x20, &room, 8);
  return r;
}

int main() {
  for (size_t i = 0; i < kSize; ++i) g_memory[i] = static_cast<uint8_t>(i * 7 + i / 251 + 1) | 1;
  auto same = [](const std::vector<uint8_t>& p, uint64_t offset, uint64_t n) {
    if (memcmp(p.data(), g_memory.data() + offset, n)) return false;
    for (size_t i = n; i < p.size(); ++i)
      if (p[i]) return false;
    return true;
  };
  {
    std::vector<uint8_t> p(kSize);
    check(wrapped_surface::fill(reply(p), kBase, kSize, read) == kSize && same(p, 0, kSize), "all of the memory");
  }
  {
    std::vector<uint8_t> p(kSize);
    check(wrapped_surface::fill(reply(p), kBase, 1000, read) == 1000 && same(p, 0, 1000), "only the size the app gave");
  }
  {
    std::vector<uint8_t> p(vm::kPage);
    check(wrapped_surface::fill(reply(p), kBase, kSize, read) == vm::kPage && same(p, 0, vm::kPage),
          "no more than the surface holds");
  }
  {
    std::vector<uint8_t> p(vm::kPage);
    check(wrapped_surface::fill(reply(p), kBase + 100, 0, read) == vm::kPage && same(p, 100, vm::kPage),
          "no size given: the surface's");
  }
  {
    std::vector<uint8_t> p(kSize);
    g_mapped = 2 * vm::kPage;
    check(wrapped_surface::fill(reply(p), kBase + 100, 0, read) == 2 * vm::kPage - 100 &&
              same(p, 100, 2 * vm::kPage - 100), "memory that ends early: the pages before");
    g_mapped = kSize;
  }
  {
    std::vector<uint8_t> p(kSize);
    check(wrapped_surface::fill(reply(p), 0, kSize, read) == 0 && same(p, 0, 0), "no address: left empty");
    check(wrapped_surface::fill(reply(p), 0x5000, kSize, read) == 0 && same(p, 0, 0), "address not mapped: left empty");
    check(wrapped_surface::fill(reply(p), ~0ull - 10, kSize, read) == 0 && same(p, 0, 0), "address that wraps around: left empty");
    check(wrapped_surface::fill({}, kBase, kSize, read) == 0, "a short reply: nothing");
  }
  printf(fails ? "%d FAILED\n" : "all passed\n", fails);
  return fails != 0;
}
