"""Fills holes of IPA Runtime's slim root that iOS hit, from the full root's archive.

Reads files/ikernel.log on the connected phone, takes the addresses of guest crashes (pc
and fault) that lie in the dyld shared cache, and copies the BLOCK of the cache file around
each from the archive into the phone's copy. Then runs `fwprep cache -cpu-only` (the archive's
cache is prepared for the S23's processor). Programs that cannot load (errno 8) are copied
whole. With --pages (the measurements the slim root was packed from) and ikernel's path log
on (`--log` and `path` in files/ikernel.args), every file iOS looks up that the slim root has
as a hole is copied whole too. --data (with --pages) first copies every part of the cache that is
not code (its data mappings, and the data sections in its code mappings) that the slim root
has as a hole. --files REGEX first copies whole the files whose archive path matches;
--from-end skips the log written so far. --image REGEX first copies the code of the cache images whose path matches.
With --watch,
repeats until stopped.

    python tools/slim/fill_crashes.py SYSTEM.tar [--block 4] [--pages A.json,B.json] [--small 64] [--data] [--watch]

An address that crashes again after its block was filled is reported: not a hole.
"""
import argparse, json, mmap, os, re, struct, subprocess, sys, tarfile, tempfile, time

PKG = "ma7moud3ly.ipa.runtime"
DYLD = "root/private/preboot/Cryptexes/OS/System/Library/Caches/com.apple.dyld"
PATHLOG = re.compile(r"^path .* -> /data/(?:data|user/0)/dev\.ipa\.runtime/files/(root/.+)$", re.M)
NOEXEC = re.compile(r"cannot load (\S.*?): errno 8")
CRASH = re.compile(r"guest [a-z ]+\((\S+) pid \d+\): signal (\d+) code \d+ pc (0x[0-9a-f]+)(?:.*?fault (0x[0-9a-f]+))?")
ENV = dict(os.environ, MSYS_NO_PATHCONV="1")


def adb(*args, data=None):
    return subprocess.run(["adb", *args], input=data, capture_output=True, env=ENV, check=True).stdout


def run_as(cmd):
    return adb("exec-out", f"run-as {PKG} sh -c '{cmd}'")


def noncode(m, base, maps):
    """File offsets and sizes of the sections in an executable mapping that are not code."""
    def fo(addr):
        for a, sz, o, _, _ in maps:
            if a <= addr < a + sz:
                return o + addr - a
    for a, sz, o, _, prot in maps:
        if not prot & 4:
            continue
        for p in range(o, o + sz, 4096):
            if m[base + p:base + p + 8] != b"\xcf\xfa\xed\xfe\x0c\x00\x00\x01":
                continue
            ncmds, q = struct.unpack_from("<I", m, base + p + 16)[0], p + 32
            for _ in range(ncmds):
                cmd, csz = struct.unpack_from("<II", m, base + q)
                if cmd == 0x19:  # LC_SEGMENT_64
                    for k in range(struct.unpack_from("<I", m, base + q + 64)[0]):
                        sb = base + q + 72 + 80 * k
                        addr, ssz = struct.unpack_from("<QQ", m, sb + 32)
                        flags = struct.unpack_from("<I", m, sb + 64)[0]
                        x = fo(addr)
                        if ssz and not flags & 0x80000400 and x is not None and o <= x < o + sz:
                            yield x, ssz
                q += csz


def fill_data(tar_path, idx, pages):
    """Copies, in 64 KiB pieces, the parts of the cache that are not code and that the slim
    root has as holes: its data mappings and the data sections inside its code mappings."""
    unit, kept = 1 << 16, 1 << 20  # the slim root keeps 1 MiB blocks
    used = {}
    for f in pages.split(","):
        for u in json.load(open(f, encoding="utf-8"))["used"]:
            s = used.setdefault(u["path"].rsplit("/", 1)[1], set())
            for o, n in u["ranges"]:
                for blk in range(o // kept, (o + n - 1) // kept + 1):
                    s.update(range(blk * kept // unit, (blk + 1) * kept // unit))
    total = 0
    with open(tar_path, "rb") as f:
        m = mmap.mmap(f.fileno(), 0, access=mmap.ACCESS_READ)
        for name, v in sorted(idx.items()):
            if not name.startswith(f"{DYLD}/dyld_shared_cache_arm64e") or not isinstance(v, list):
                continue
            base, size = v
            n = name.rsplit("/", 1)[1]
            if m[base:base + 7] != b"dyld_v1":
                continue
            moff, mcnt = struct.unpack_from("<II", m, base + 16)
            maps = [struct.unpack_from("<QQQII", m, base + moff + 32 * k) for k in range(mcnt)]
            want = set()
            for _, sz, o, _, prot in maps:
                if not prot & 4:
                    want.update(range(o // unit, (o + sz - 1) // unit + 1))
            for x, sz in noncode(m, base, maps):
                want.update(range(x // unit, (x + sz - 1) // unit + 1))
            want -= used.get(n, set())
            if not want:
                continue
            blob, script, at = [], [], 0
            for b in sorted(want):
                if b - 1 in want:
                    continue
                e = b
                while e + 1 in want:
                    e += 1
                start, end = b * unit, min((e + 1) * unit, size)
                blob.append(m[base + start:base + end])
                script.append(f"dd if=/data/local/tmp/ipa-blk of=files/{DYLD}/{n} bs=65536 "
                              f"skip={at} seek={b} count={e - b + 1} conv=notrunc 2>/dev/null")
                at += e - b + 1
                total += end - start
            with tempfile.TemporaryDirectory() as t:
                open(os.path.join(t, "b"), "wb").write(b"".join(blob))
                open(os.path.join(t, "s"), "w", newline="\n").write("\n".join(script) + "\n")
                adb("push", "-q", os.path.join(t, "b"), "/data/local/tmp/ipa-blk")
                adb("push", "-q", os.path.join(t, "s"), "/data/local/tmp/ipa-blk.sh")
            run_as("sh /data/local/tmp/ipa-blk.sh")
            adb("shell", "rm", "-f", "/data/local/tmp/ipa-blk", "/data/local/tmp/ipa-blk.sh")
            if want:
                print(f"filled {n}: {len(want) * unit >> 20} MiB of data")
    print(f"data filled: {total >> 20} MiB")


def fill_images(tar_path, idx, pattern):
    """Copies the __TEXT segment of every cache image whose path matches PATTERN."""
    unit = 1 << 16
    with open(tar_path, "rb") as f:
        m = mmap.mmap(f.fileno(), 0, access=mmap.ACCESS_READ)
        amap = []
        for name, v in idx.items():
            if name.startswith(f"{DYLD}/dyld_shared_cache_arm64e") and isinstance(v, list) \
                    and m[v[0]:v[0] + 7] == b"dyld_v1":
                mo, mc = struct.unpack_from("<II", m, v[0] + 16)
                for k in range(mc):
                    a, sz, fo, _, _ = struct.unpack_from("<QQQII", m, v[0] + mo + 32 * k)
                    amap.append((a, sz, fo, name.rsplit("/", 1)[1], v[0]))

        def at(addr):
            for a, sz, fo, n, base in amap:
                if a <= addr < a + sz:
                    return n, base, fo + addr - a

        main = idx[f"{DYLD}/dyld_shared_cache_arm64e"][0]
        io, ic = struct.unpack_from("<II", m, main + 0x1c0)
        want = {}
        for k in range(ic):
            addr, _, _, po, _ = struct.unpack_from("<QQQII", m, main + io + 32 * k)
            path = m[main + po:main + po + 1024].split(b"\0")[0].decode()
            if not re.search(pattern, path):
                continue
            n, base, h = at(addr)
            q = h + 32
            for _ in range(struct.unpack_from("<I", m, base + h + 16)[0]):
                cmd, csz = struct.unpack_from("<II", m, base + q)
                if cmd == 0x19 and m[base + q + 8:base + q + 15] == b"__TEXT\0":
                    vs = struct.unpack_from("<Q", m, base + q + 32)[0]
                    want.setdefault(n, set()).update(range(h // unit, (h + vs - 1) // unit + 1))
                    print(f"image {path}: {vs >> 20} MiB in {n}")
                q += csz
        total = 0
        for n, units in sorted(want.items()):
            base, size = idx[f"{DYLD}/{n}"]
            blob, script, at_ = [], [], 0
            for b in sorted(units):
                if b - 1 in units:
                    continue
                e = b
                while e + 1 in units:
                    e += 1
                start, end = b * unit, min((e + 1) * unit, size)
                blob.append(m[base + start:base + end])
                script.append(f"dd if=/data/local/tmp/ipa-blk of=files/{DYLD}/{n} bs=65536 "
                              f"skip={at_} seek={b} count={e - b + 1} conv=notrunc 2>/dev/null")
                at_ += e - b + 1
                total += end - start
            with tempfile.TemporaryDirectory() as t:
                open(os.path.join(t, "b"), "wb").write(b"".join(blob))
                open(os.path.join(t, "s"), "w", newline="\n").write("\n".join(script) + "\n")
                adb("push", "-q", os.path.join(t, "b"), "/data/local/tmp/ipa-blk")
                adb("push", "-q", os.path.join(t, "s"), "/data/local/tmp/ipa-blk.sh")
            run_as("sh /data/local/tmp/ipa-blk.sh")
            adb("shell", "rm", "-f", "/data/local/tmp/ipa-blk", "/data/local/tmp/ipa-blk.sh")
        print(f"images filled: {total >> 20} MiB")


def mappings():
    names = run_as(f"cd files/{DYLD}; ls dyld_shared_cache_arm64e*").decode().split()
    heads = run_as(f"cd files/{DYLD}; for f in $(ls dyld_shared_cache_arm64e*); do dd if=$f bs=4096 count=1 2>/dev/null; done")
    out = []
    for i, n in enumerate(names):
        h = heads[i * 4096:(i + 1) * 4096]
        if not h.startswith(b"dyld_v1"):
            continue
        off, cnt = struct.unpack_from("<II", h, 16)
        for k in range(cnt):
            a, sz, fo, _, _ = struct.unpack_from("<QQQII", h, off + 32 * k)
            out.append((n, a, sz, fo))
    return out


def index(tar_path):
    """Each file's data offset and size in the archive, and each link's target (kept beside it)."""
    cache = tar_path + ".index.json"
    if os.path.exists(cache):
        return json.load(open(cache))
    idx = {}
    with tarfile.open(tar_path) as t:
        for m in t:
            if m.isfile():
                idx[m.name] = [m.offset_data, m.size]
            elif m.issym():
                idx[m.name] = m.linkname
    json.dump(idx, open(cache, "w"))
    return idx


def resolve(idx, name):
    """The archive's regular file for a path, through links."""
    for _ in range(16):
        v = idx.get(name)
        if isinstance(v, list) or v is None:
            return name if v else None
        name = os.path.normpath(os.path.join(os.path.dirname(name), v)).replace("\\", "/") \
            if not v.startswith("/") else "root" + v
    return None


def push(buf, dest, seek=None):
    with tempfile.NamedTemporaryFile(delete=False) as t:
        t.write(buf)
    try:
        adb("push", "-q", t.name, "/data/local/tmp/ipa-blk")
        if seek is None:
            run_as(f"cat /data/local/tmp/ipa-blk > \"files/{dest}\"")
        else:
            run_as(f"dd if=/data/local/tmp/ipa-blk of=files/{dest} bs=65536 seek={seek} conv=notrunc 2>/dev/null")
        adb("shell", "rm", "-f", "/data/local/tmp/ipa-blk")
    finally:
        os.unlink(t.name)


def read(tar_path, off, n):
    with open(tar_path, "rb") as f:
        f.seek(off)
        return f.read(n)


def fill(tar_path, idx, name, block_no, block):
    data_off, size = idx[f"{DYLD}/{name}"]
    start = block_no * block
    push(read(tar_path, data_off + start, min(block, size - start)), f"{DYLD}/{name}", start >> 16)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("tar")
    ap.add_argument("--block", type=int, default=4, help="MiB")
    ap.add_argument("--watch", action="store_true")
    ap.add_argument("--pages", help="the page measurements the slim root was packed from")
    ap.add_argument("--files", help="regex: copy whole the archive's files whose path matches")
    ap.add_argument("--from-end", action="store_true", help="skip what the log holds already")
    ap.add_argument("--image", help="regex: copy the code of the cache images whose path matches")
    ap.add_argument("--data", action="store_true", help="fill the cache's data mappings first")
    ap.add_argument("--small", type=int, default=64, help="KiB: files up to this were packed whole")
    a = ap.parse_args()
    block = a.block << 20
    idx = index(a.tar)
    lib = adb("shell", "pm", "path", PKG).decode().strip().removeprefix("package:").rsplit("/", 1)[0] + "/lib/arm64"
    if a.image:
        fill_images(a.tar, idx, a.image)
    if a.data or a.image:
        if a.data:
            fill_data(a.tar, idx, a.pages)
        print(adb("shell", f"run-as {PKG} {lib}/libfwprep.so cache -cpu-only files/{DYLD}").decode().strip())
    if a.files:
        for n, v in sorted(idx.items()):
            if isinstance(v, list) and re.search(a.files, n):
                push(read(a.tar, v[0], v[1]), n)
                print(f"filled {n[4:]} whole ({v[1]} bytes)")
    maps = mappings()
    filled, reported, seen = set(), set(), 0
    if a.from_end:
        seen = int(run_as("stat -c %s files/ikernel.log").strip() or 0)
    holes = set()
    if a.pages:
        measured = set()
        for f in a.pages.split(","):
            measured.update(u["path"] for u in json.load(open(f, encoding="utf-8"))["used"])
        holes = {n for n, v in idx.items() if isinstance(v, list) and v[1] > a.small << 10
                 and n not in measured and f"{DYLD}/" not in n}
        print(f"{len(holes)} files are holes in the slim root")
    while True:
        try:
            size = int(run_as("stat -c %s files/ikernel.log").strip() or 0)
            if size < seen:
                seen = 0  # a new boot's log
            new = run_as(f"tail -c +{seen + 1} files/ikernel.log")
            seen += len(new)
            new = new.decode("utf-8", "replace")
            for f in sorted(set(PATHLOG.findall(new)) & holes - filled):
                filled.add(f)
                off, size = idx[f]
                push(read(a.tar, off, size), f)
                print(f"filled {f[4:]} whole ({size} bytes): looked up")
            for path in sorted(set(NOEXEC.findall(new)) - filled):
                f = resolve(idx, "root" + path)
                filled.add(path)
                if f is None:
                    print(f"not in the archive: {path}")
                    continue
                off, size = idx[f]
                push(read(a.tar, off, size), f)
                print(f"filled {path} whole ({size} bytes)")
            todo = {}
            for m in CRASH.finditer(new):
                proc, sig, pc, fault = m.group(1), m.group(2), int(m.group(3), 16), m.group(4)
                for addr in {pc, int(fault, 16) if fault else pc}:
                    for n, base, sz, fo in maps:
                        if base <= addr < base + sz:
                            key = (n, (fo + addr - base) // block)
                            if key in filled:
                                if (proc, pc) not in reported:
                                    reported.add((proc, pc))
                                    print(f"again after filling: {proc} signal {sig} pc {pc:#x} ({n})")
                            else:
                                todo[key] = proc
            for (n, b), proc in sorted(todo.items()):
                fill(a.tar, idx, n, b, block)
                filled.add((n, b))
                print(f"filled {n} block {b} ({a.block} MiB) for {proc}")
            if todo:
                out = adb("shell", f"run-as {PKG} {lib}/libfwprep.so cache -cpu-only files/{DYLD}").decode().strip()
                print(f"{len(filled)} blocks filled so far; {out}")
            sys.stdout.flush()
        except subprocess.CalledProcessError:
            if not a.watch:
                raise
            print("phone not reachable; waiting")
            subprocess.run(["adb", "wait-for-device"], env=ENV)
            continue
        if not a.watch:
            break
        time.sleep(10)


if __name__ == "__main__":
    main()
