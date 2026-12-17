"""Lists the files of the iOS root that ikernel's path log (--log path) shows iOS looking up,
as page measurements (the pages tool's JSON) that read each whole file: slim pack -pages
takes it. Sizes come from the full root's tar index (tools/slim/fill_crashes.py makes it).

    python tools/measure/paths.py IKERNEL.LOG SYSTEM.tar.index.json -o PATHS.json
"""
import argparse
import json
import posixpath
import re

PATH = re.compile(r'^path .* -> /data/(?:data|user/0)/[^/]+/files/(root/.+)$')


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('log')
    ap.add_argument('index')
    ap.add_argument('-o', required=True)
    a = ap.parse_args()
    index = json.load(open(a.index, encoding='utf-8'))
    seen = set()
    with open(a.log, encoding='utf-8', errors='replace') as f:
        for line in f:
            m = PATH.match(line.rstrip('\n'))
            if m:
                seen.add(m.group(1))
    used = []
    for name in sorted(seen):
        # Follow links within the root, as the index records them.
        for _ in range(16):
            v = index.get(name)
            if not isinstance(v, str):
                break
            name = 'root' + v if v.startswith('/') else \
                posixpath.normpath(posixpath.join(posixpath.dirname(name), v))
        v = index.get(name)
        if isinstance(v, list) and v[1] > 0:
            used.append({'path': name, 'size': v[1], 'resident': v[1], 'ranges': [[0, v[1]]]})
    total = sum(u['size'] for u in used)
    json.dump({'used': used}, open(a.o, 'w', encoding='utf-8'))
    print(f'{len(seen)} paths looked up, {len(used)} files, {total / 2**20:.1f} MB')


if __name__ == '__main__':
    main()
