#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Edits the header of a thin 64-bit Mach-O in place. Sign the file again afterwards.

macho-edit.py arm64e FILE         marks an arm64 file as arm64e (system ABI)
macho-edit.py weak FILE LIBRARY   links LIBRARY (its install name) weakly, once
"""
import struct
import sys

LC_SEGMENT_64, LC_LOAD_WEAK_DYLIB = 0x19, 0x80000018


def commands(b):
    n, size = struct.unpack_from("<II", b, 16)
    at = 32
    for _ in range(n):
        cmd, length = struct.unpack_from("<II", b, at)
        yield cmd, at, length
        at += length
    if at != 32 + size:
        sys.exit("macho-edit.py: bad load commands")


def arm64e(b):
    struct.pack_into("<I", b, 8, 0x80000002)


def weak(b, library):
    name = library.encode() + b"\0"
    name += bytes(-len(name) % 8)
    first = len(b)
    for cmd, at, length in commands(b):
        if cmd == LC_LOAD_WEAK_DYLIB and bytes(b[at + 24:at + length]) == name:
            return
        if cmd == LC_SEGMENT_64:
            for s in range(at + 72, at + length, 80):
                offset = struct.unpack_from("<I", b, s + 48)[0]
                first = min(first, offset or first)
    n, size = struct.unpack_from("<II", b, 16)
    new = struct.pack("<IIIIII", LC_LOAD_WEAK_DYLIB, 24 + len(name), 24, 2, 0, 0) + name
    end = 32 + size
    if end + len(new) > first or any(b[end:end + len(new)]):
        sys.exit("macho-edit.py: no room for another load command")
    b[end:end + len(new)] = new
    struct.pack_into("<II", b, 16, n + 1, size + len(new))


def main(args):
    if len(args) < 2 or (args[0], len(args)) not in (("arm64e", 2), ("weak", 3)):
        sys.exit(__doc__)
    with open(args[1], "rb") as f:
        b = bytearray(f.read())
    if struct.unpack_from("<II", b) != (0xFEEDFACF, 0x0100000C):
        sys.exit("macho-edit.py: not a thin arm64 Mach-O")
    arm64e(b) if args[0] == "arm64e" else weak(b, args[2])
    with open(args[1], "wb") as f:
        f.write(b)


main(sys.argv[1:])
