// SPDX-License-Identifier: GPL-3.0-or-later

// Code that programs write while they run (MAP_JIT memory: WebKit's JavaScript), on a processor without
// pointer authentication. Such code is full of authenticated calls and returns. The first trap of each
// puts its plain form there, so that it does not trap again (docs/optimizations.md).
#pragma once

#include <cstdint>

namespace idroid::jit_code {

// MAP_JIT memory was mapped at [addr, addr + len), shared.
void note(uint64_t addr, uint64_t len);
// The memory at src is at dst too: WebKit writes its code at one address and runs it at the other.
void note_copy(uint64_t src, uint64_t dst, uint64_t len);
// The memory goes, or becomes something else.
void forget(uint64_t addr, uint64_t len);
// A new program (exec); and a fork's child.
void forget_all();
void reset_after_fork();

// After a trap on `insn` at pc: true when `plain` is there now, or another thread changed the instruction
// meanwhile, and the thread is to run it again. Signal-safe.
bool rewrite(uint64_t pc, uint32_t insn, uint32_t plain);
// Whether pc is in such memory.
bool contains(uint64_t pc);

}  // namespace idroid::jit_code
