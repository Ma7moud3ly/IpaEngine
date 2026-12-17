"""Lists the parts of the dyld shared cache that the slim root keeps, by library: every
library that the programs in ikernel load logs (--log load) or the Mach-O files that
--programs lists (page measurements or slim scan output) link to, and every public
framework and Swift library with the libraries they link to. A library kept keeps all its
segments but __LINKEDIT; one not kept is a hole. The cache's own tables (what lies outside
every library's segments) are kept, and so are the export tries of the kept libraries and the
__LINKEDIT ranges of --linkedit (page measurements or slim scan output). With --code, a kept
library's __TEXT keeps only the ranges these measurements list. The cache's own dyld, which
the dyld file hands over to, is kept whole, and so are the libraries that the programs --whole
lists (page measurements) link to. The output is page
measurements' JSON, for slim pack -pages.

    python tools/slim/keep_libs.py SYSTEM.tar --log IKERNEL.LOG [--log ...] [--programs F.json] [--whole W.json] [--linkedit A.json] [--code B.json] -o KEEP.json
"""
import argparse
import json
import mmap
import posixpath
import re
import struct

DYLD = "root/private/preboot/Cryptexes/OS/System/Library/Caches/com.apple.dyld"
EXEC = re.compile(r"^exec (/\S.*?): fd0 ")
PUBLIC = re.compile(r"^/System/Library/Frameworks/[^/]+\.framework/[^/]+$|^/usr/lib/swift/")
LOADS = (0xC, 0x20, 0x80000018, 0x8000001F, 0x80000023)  # LC_LOAD_DYLIB, _LAZY_, _WEAK_, LC_REEXPORT_DYLIB, _UPWARD_
WHOLE = {"/usr/lib/dyld"}  # kept with all its code
EXPORTS_TRIE, DYLD_INFO_ONLY, SEGMENT_64 = 0x80000033, 0x80000022, 0x19


def load_commands(m, at):
    ncmds = struct.unpack_from("<I", m, at + 16)[0]
    q = at + 32
    for _ in range(ncmds):
        cmd, size = struct.unpack_from("<II", m, q)
        yield cmd, q, size
        q += size


def dylib_name(m, q, size):
    off = struct.unpack_from("<I", m, q + 8)[0]
    return m[q + off:q + size].split(b"\0")[0].decode()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("tar")
    ap.add_argument("--log", action="append", default=[])
    ap.add_argument("--programs", action="append", default=[])
    ap.add_argument("--whole", action="append", default=[])
    ap.add_argument("--linkedit", action="append", default=[])
    ap.add_argument("--code", action="append", default=[])
    ap.add_argument("-o", required=True)
    a = ap.parse_args()
    idx = json.load(open(a.tar + ".index.json", encoding="utf-8"))
    f = open(a.tar, "rb")
    m = mmap.mmap(f.fileno(), 0, access=mmap.ACCESS_READ)

    # The cache's mappings: address ranges and where they lie in which file.
    files = {n: v for n, v in idx.items() if n.startswith(DYLD + "/dyld_shared_cache_arm64e")
             and isinstance(v, list)}
    maps = []
    for n, (data, _) in files.items():
        if m[data:data + 7] != b"dyld_v1":
            continue
        mo, mc = struct.unpack_from("<II", m, data + 16)
        for k in range(mc):
            addr, size, fo, _, _ = struct.unpack_from("<QQQII", m, data + mo + 32 * k)
            maps.append((addr, size, fo, n))

    def where(addr):
        for start, size, fo, n in maps:
            if start <= addr < start + size:
                return n, fo + addr - start

    # Every library: its segments and the libraries it links to.
    main_data = files[DYLD + "/dyld_shared_cache_arm64e"][0]
    io, ic = struct.unpack_from("<II", m, main_data + 0x1C0)
    libs = {}
    for k in range(ic):
        addr, _, _, po, _ = struct.unpack_from("<QQQII", m, main_data + io + 32 * k)
        path = m[main_data + po:main_data + po + 1024].split(b"\0")[0].decode()
        n, h = where(addr)
        base = files[n][0]
        segs, deps, trie = [], [], None
        for cmd, q, size in load_commands(m, base + h):
            if cmd == SEGMENT_64:
                name = m[q + 8:q + 24].split(b"\0")[0].decode()
                vm, vs = struct.unpack_from("<QQ", m, q + 24)
                segs.append((name, vm, vs))
            elif cmd in LOADS:
                deps.append(dylib_name(m, q, size))
            elif cmd == EXPORTS_TRIE:
                trie = struct.unpack_from("<II", m, q + 8)
            elif cmd == DYLD_INFO_ONLY:
                trie = struct.unpack_from("<II", m, q + 40)
        libs[path] = (segs, deps, trie)

    # The programs that ran, and the libraries they link to.
    def resolve(name):
        for _ in range(16):
            v = idx.get(name)
            if not isinstance(v, str):
                return name if v else None
            name = "root" + v if v.startswith("/") else \
                posixpath.normpath(posixpath.join(posixpath.dirname(name), v))
        return None

    roots = {p for p in libs if PUBLIC.match(p)}
    programs = set()
    for log in a.log:
        with open(log, encoding="utf-8", errors="replace") as lf:
            for line in lf:
                e = EXEC.match(line)
                if e:
                    programs.add(e.group(1))
    def listed(jsons):
        return {u["path"][4:] for j in jsons for u in json.load(open(j, encoding="utf-8"))["used"]
                if "/com.apple.dyld/" not in u["path"]}

    def links(paths):
        out = set()
        for p in paths:
            n = resolve("root" + p.replace("/var/", "/private/var/", 1) if p.startswith("/var/") else "root" + p)
            if not n or not isinstance(idx.get(n), list) or idx[n][1] < 32 or \
                    struct.unpack_from("<I", m, idx[n][0])[0] != 0xFEEDFACF:
                continue
            out.update(dylib_name(m, q, size) for cmd, q, size in load_commands(m, idx[n][0]) if cmd in LOADS)
        return out

    def closure(names):
        seen, todo = set(), [r for r in names if r in libs]
        while todo:
            p = todo.pop()
            if p not in seen:
                seen.add(p)
                todo.extend(d for d in libs[p][1] if d in libs and d not in seen)
        return seen

    programs |= listed(a.programs)
    whole = closure(WHOLE | links(listed(a.whole)))
    keep = closure(roots | links(programs)) | whole

    # Measured ranges per cache file, for --code.
    measured = {}
    for j in a.code:
        for u in json.load(open(j, encoding="utf-8"))["used"]:
            measured.setdefault(u["path"], []).extend(tuple(r) for r in u["ranges"])
    for rs in measured.values():
        rs.sort()

    def within(n, fo, vs):
        """The measured ranges of file n inside [fo, fo + vs)."""
        out = []
        for o, l in measured.get(n, []):
            lo, hi = max(o, fo), min(o + l, fo + vs)
            if lo < hi:
                out.append((lo, hi - lo))
        return out

    # File ranges: kept libraries' segments, and the cache's tables.
    ranges = {n: [] for n in files}
    covered = {n: [] for n in files}
    linkedit_file = None
    for p, (segs, _, trie) in libs.items():
        for name, vm, vs in segs:
            n, fo = where(vm)
            if name == "__LINKEDIT":
                linkedit_file = n
                if p in keep and trie:
                    ranges[n].append((trie[0], trie[1]))
                continue
            covered[n].append((fo, vs))
            if p in keep:
                if a.code and name == "__TEXT" and p not in whole:
                    ranges[n].extend(within(n, fo, vs))
                    ranges[n].append((fo, min(vs, 1 << 14)))  # the Mach-O header and load commands
                else:
                    ranges[n].append((fo, vs))
    for n, (_, size) in files.items():
        if n == linkedit_file:
            continue
        pos = 0
        for fo, vs in sorted(covered[n]):
            if fo > pos:
                ranges[n].append((pos, fo - pos))
            pos = max(pos, fo + vs)
        if pos < size:
            ranges[n].append((pos, size - pos))
    for j in a.linkedit:
        for u in json.load(open(j, encoding="utf-8"))["used"]:
            if u["path"] == linkedit_file:
                ranges[linkedit_file].extend(tuple(r) for r in u["ranges"])

    used = []
    for n, rs in ranges.items():
        rs = sorted((o, l) for o, l in rs if l > 0)
        merged = []
        for o, l in rs:
            if merged and o <= merged[-1][0] + merged[-1][1]:
                merged[-1][1] = max(merged[-1][1], o + l - merged[-1][0])
            else:
                merged.append([o, l])
        if merged:
            used.append({"path": n, "size": files[n][1], "resident": sum(l for _, l in merged), "ranges": merged})
    json.dump({"used": used}, open(a.o, "w", encoding="utf-8"))
    lib_size = sum(vs for p in keep for name, vm, vs in libs[p][0] if name != "__LINKEDIT")
    total = sum(u["resident"] for u in used)
    print(f"{len(programs)} programs; kept {len(keep)} of {len(libs)} libraries ({lib_size / 2**20:.0f} MB, "
          f"{len(whole)} with all code); "
          f"cache data kept {total / 2**20:.0f} MB")


if __name__ == "__main__":
    main()
