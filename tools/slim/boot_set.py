"""Lists the boot set: what a root must hold before anything is fetched (docs/lazy-store.md).

In the dyld cache: each file's header and mapping table; the main file's image list and image
paths; the code of the libraries ikernel patches when it maps the cache (fast svc and
tpidr_el0); the pages of the words ikernel writes then (the Metal compositor's, the counter
rate's, and those of the dyld folder's idroid-* files). Other files, whole: what fwprep reads
on Android (System/Library/xpc, the registry, the camera profiles, SystemVersion.plist, the
dyld folder's own files) and the files of --files (page measurements, such as making the
Data volume). The output is page measurements' JSON, for slim pack -pages.

    python tools/slim/boot_set.py SYSTEM.tar --loader overlay/kernel/loader.cpp [--files A.json] -o BOOT.json
"""
import argparse
import json
import mmap
import re
import struct

DYLD = "root/private/preboot/Cryptexes/OS/System/Library/Caches/com.apple.dyld/"
CACHE = re.compile(r"dyld_shared_cache_arm64e(\.\d+(\.dylddata|\.dyldreadonly|\.dyldlinkedit)?)?$")
PAGE = 0x4000
# Libraries whose code ikernel rewrites at map time (patch_shared_cache_fast_svc).
PATCHED = {
    "/usr/lib/system/libsystem_kernel.dylib", "/usr/lib/dyld",
    "/System/Library/Frameworks/IOKit.framework/Versions/A/IOKit",
    "/System/Library/Frameworks/IOKit.framework/IOKit",
    "/usr/lib/system/libsystem_malloc.dylib", "/usr/lib/system/libdispatch.dylib",
    "/usr/lib/system/libsystem_pthread.dylib",
}
# Files fwprep reads on Android, whole (a prefix ending in / is a folder).
HOST_READS = (
    "root/System/Library/xpc/",
    "root/System/Library/Caches/idroid/",
    "root/System/Library/CoreServices/SystemVersion.plist",
    "root/System/Library/MediaCapture/ISP.mediacapture",
    "root/System/Library/PrivateFrameworks/CMCapture.framework/D27/AVCaptureSession.plist",
    "root/System/Library/PrivateFrameworks/CMCapture.framework/J310/AVCaptureSession.plist",
)
WORD_FILES = ("idroid-cpu", "idroid-cpu-apps", "idroid-restore", "idroid-restore-apps")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("tar")
    ap.add_argument("--loader", required=True, help="ikernel's loader.cpp, for the addresses it writes")
    ap.add_argument("--files", action="append", default=[])
    ap.add_argument("-o", required=True)
    a = ap.parse_args()
    idx = json.load(open(a.tar + ".index.json", encoding="utf-8"))
    f = open(a.tar, "rb")
    m = mmap.mmap(f.fileno(), 0, access=mmap.ACCESS_READ)
    ranges = {}

    def add(name, off, length):
        ranges.setdefault(name, []).append((off, length))

    # Cache files: headers and mapping tables; where each address lies.
    maps = []
    cache = {n: v for n, v in idx.items() if n.startswith(DYLD) and isinstance(v, list)
             and CACHE.search(n[len(DYLD):])}
    for n, (data, size) in cache.items():
        if m[data:data + 7] != b"dyld_v1":
            continue
        mo, mc = struct.unpack_from("<II", m, data + 16)
        add(n, 0, max(0x200, mo + 32 * mc))
        for k in range(mc):
            addr, msize, fo, _, _ = struct.unpack_from("<QQQII", m, data + mo + 32 * k)
            maps.append((addr, msize, fo, n))

    def where(addr):
        for start, size, fo, n in maps:
            if start <= addr < start + size:
                return n, fo + addr - start
        return None

    def add_page(addr):
        w = where(addr)
        if w:
            add(w[0], w[1] - w[1] % PAGE, PAGE)

    # The main file's image list and paths.
    main = DYLD + "dyld_shared_cache_arm64e"
    base = cache[main][0]
    io, ic = struct.unpack_from("<II", m, base + 0x1C0)
    add(main, io, 32 * ic)
    lo, hi = None, 0
    for k in range(ic):
        addr, _, _, po, _ = struct.unpack_from("<QQQII", m, base + io + 32 * k)
        path = m[base + po:base + po + 1024].split(b"\0")[0]
        lo = po if lo is None else min(lo, po)
        hi = max(hi, po + len(path) + 1)
        if path.decode() not in PATCHED:
            continue
        # The library's __TEXT, header first.
        w = where(addr)
        n, h = w
        hb = cache[n][0] + h
        ncmds = struct.unpack_from("<I", m, hb + 16)[0]
        q = hb + 32
        for _ in range(ncmds):
            cmd, csize = struct.unpack_from("<II", m, q)
            if cmd == 0x19 and m[q + 8:q + 24].split(b"\0")[0] == b"__TEXT":
                vm, vs = struct.unpack_from("<QQ", m, q + 24)
                tw = where(vm)
                add(tw[0], tw[1], vs)
            q += csize
    add(main, lo, hi - lo)

    # Words ikernel writes into the cache at map time.
    src = open(a.loader, encoding="utf-8").read()
    for fn in ("restore_metal_compositor", "set_counter_rate"):
        body = src[src.index("void %s()" % fn):]
        body = body[:body.index("\n}\n")]
        for addr in re.findall(r"\b0x([0-9A-Fa-f]{9})\b", body):
            add_page(int(addr, 16))
    for wf in WORD_FILES:
        v = idx.get(DYLD + wf)
        if not isinstance(v, list):
            continue
        text = m[v[0]:v[0] + v[1]].decode(errors="replace")
        for line in text.splitlines()[1:]:
            parts = line.split()
            if len(parts) == 2:
                add_page(int(parts[0], 16))

    # Other files, whole.
    whole = {n for n, v in idx.items() if isinstance(v, list) and (
        any(n == p or (p.endswith("/") and n.startswith(p)) for p in HOST_READS) or
        (n.startswith(DYLD) and n not in cache))}
    for j in a.files:
        whole.update(u["path"] for u in json.load(open(j, encoding="utf-8"))["used"]
                     if isinstance(idx.get(u["path"]), list) and not u["path"].startswith(DYLD + "dyld_shared_cache"))
    for n in whole:
        add(n, 0, idx[n][1])

    used = []
    for n, rs in ranges.items():
        merged = []
        for o, l in sorted(rs):
            if merged and o <= merged[-1][0] + merged[-1][1]:
                merged[-1][1] = max(merged[-1][1], o + l - merged[-1][0])
            else:
                merged.append([o, l])
        used.append({"path": n, "size": idx[n][1], "resident": sum(l for _, l in merged), "ranges": merged})
    json.dump({"used": used}, open(a.o, "w", encoding="utf-8"))
    c = sum(u["resident"] for u in used if u["path"] in cache)
    o = sum(u["resident"] for u in used if u["path"] not in cache)
    print(f"boot set: dyld cache {c / 2**20:.1f} MB in {len(cache)} files; "
          f"{len(whole)} other files whole, {o / 2**20:.1f} MB")


if __name__ == "__main__":
    main()
