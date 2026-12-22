"""Writes the index of the full root's archive, SYSTEM.tar.index.json, beside it: each file's
data offset and size, and each link's target. slim serve and boot_set.py read it.

    python tools/slim/index.py SYSTEM.tar
"""
import json
import os
import sys
import tarfile


def index(tar_path):
    """The archive's index; made first if it is not there."""
    out = tar_path + ".index.json"
    if os.path.exists(out):
        with open(out, encoding="utf-8") as f:
            return json.load(f)
    idx = {}
    with tarfile.open(tar_path) as t:
        for m in t:
            if m.isfile():
                idx[m.name] = [m.offset_data, m.size]
            elif m.issym():
                idx[m.name] = m.linkname
    with open(out + ".new", "w", encoding="utf-8") as f:
        json.dump(idx, f)
    os.replace(out + ".new", out)
    return idx


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit("usage: index.py SYSTEM.tar")
    print(f"{len(index(sys.argv[1]))} files and links in {sys.argv[1]}.index.json")
