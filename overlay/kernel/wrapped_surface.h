// SPDX-License-Identifier: GPL-3.0-or-later

// A surface made around memory the app already has: IOSurfaceAddress in what IOSurfaceCreate asks
// for, as Core Image does for a picture from raw pixels. iosurface.cpp gives every surface memory
// of its own, so the app's bytes are copied into it as it is made. What the app writes to its own
// memory later does not reach the surface.
#pragma once

#include <algorithm>
#include <cstdint>
#include <cstring>
#include <vector>

#include "vm.h"

namespace idroid::wrapped_surface {

// Reads the guest's memory, or gives false where it is not mapped (copy_in of trap.h).
using Read = bool (*)(void* to, uint64_t from, size_t n);

// Copies `size` bytes at `from` to `to`; where some are not mapped, the pages before them.
// Returns how many were copied.
inline uint64_t copy(uint8_t* to, uint64_t from, uint64_t size, Read read) {
  if (!size || from + size < from) return 0;
  if (read(to, from, size)) return size;
  uint64_t done = 0;
  while (done < size) {
    const uint64_t at = from + done;
    const uint64_t n = std::min(size - done, vm::kPage - at % vm::kPage);
    if (!read(to + done, at, n)) break;
    done += n;
  }
  return done;
}

// Fills the surface that the create reply describes (reply() in iosurface.cpp) from the app's
// memory at `from`, of which the app gave `size` bytes (0: it did not say).
inline uint64_t fill(const std::vector<uint8_t>& reply, uint64_t from, uint64_t size, Read read) {
  if (!from || reply.size() < 0x28) return 0;
  uint64_t pixels, room;
  memcpy(&pixels, reply.data(), sizeof pixels);
  memcpy(&room, reply.data() + 0x20, sizeof room);
  return copy(reinterpret_cast<uint8_t*>(pixels), from, size ? std::min(size, room) : room, read);
}

}  // namespace idroid::wrapped_surface
