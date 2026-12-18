#!/usr/bin/env python3
"""Timeline and service closure of a start, from ikernel's --log time lines.

  python timeline.py ikernel.log -app TestIosBuid [-o closure.json] [-until SECONDS]

Prints when the system and the app came up, every program started before the app, and the
app's service closure: the processes whose launchd service ports the app sends to, and the
ones those send to in turn (-all: by any message, callbacks to clients included).
-o writes the closure as JSON. Times are seconds from ikernel's start.
"""
import argparse
import collections
import json
import os
import sys


def parse(path):
    events = []
    with open(path, "rb") as f:
        for raw in f:
            if not raw.startswith(b"T "):
                continue
            parts = raw.decode("utf-8", "replace").rstrip("\n").split(" ", 3)
            if len(parts) < 4:
                continue
            # exec and look keep the rest of the line (a path, a name) whole.
            keep = {"exec": 2, "look": 3}.get(parts[2], 0)
            rest = parts[3].split(" ", keep - 1) if keep else parts[3].split()
            events.append((int(parts[1]), parts[2], rest))
    events.sort(key=lambda e: e[0])
    return events


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("log")
    ap.add_argument("-app", required=True, help="the app's program name, as in its path")
    ap.add_argument("-o", help="write the closure as JSON here")
    ap.add_argument("-until", type=float, help="only events up to this many seconds")
    ap.add_argument("-all", action="store_true", help="follow every message, not only to service ports")
    a = ap.parse_args()

    events = parse(a.log)
    if not events:
        sys.exit("no timeline lines (start ikernel with --log time)")
    t0 = next((t for t, k, _ in events if k == "start"), events[0][0])
    sec = lambda t: (t - t0) / 1000.0
    if a.until is not None:
        events = [e for e in events if sec(e[0]) <= a.until]

    prog = {}             # pid -> program now
    execs = []            # (time, pid, path)
    exits = {}            # (pid, path) -> time
    looks = collections.defaultdict(list)   # path -> [(time, routine, name)]
    edges = collections.defaultdict(dict)   # path -> {path: (time, kind)}
    swaps = []
    for t, kind, rest in events:
        if kind == "exec":
            pid, path = int(rest[0]), rest[1]
            prog[pid] = path
            execs.append((t, pid, path))
        elif kind == "exit":
            pid = int(rest[0])
            exits[(pid, prog.get(pid, "?"))] = t
        elif kind == "look":
            pid, routine = int(rest[0]), rest[1]
            name = rest[2] if len(rest) > 2 else ""
            looks[prog.get(pid, f"pid {pid}")].append((t, routine, name))
        elif kind == "send":
            frm, to = prog.get(int(rest[0])), prog.get(int(rest[1]))
            kind = rest[2] if len(rest) > 2 else "?"
            if frm and to and (a.all or kind == "svc") and to not in edges[frm]:
                edges[frm][to] = (t, kind)
        elif kind == "swap":
            swaps.append((t, int(rest[0])))

    base = lambda p: os.path.basename(p)
    app_exec = next(((t, p) for t, _, p in execs if base(p) == a.app or p.endswith("/" + a.app)), None)
    first = lambda name: next((t for t, _, p in execs if base(p) == name), None)

    print("start")
    for name in ("launchd", "SpringBoard", "backboardd", "ipa-launch"):
        t = first(name)
        if t is not None:
            print(f"  {sec(t):7.2f}  {name}")
    if swaps:
        print(f"  {sec(swaps[0][0]):7.2f}  first picture on the display")
    if not app_exec:
        print(f"  the app ({a.app}) was not started")
        return
    t_app, app = app_exec
    print(f"  {sec(t_app):7.2f}  {a.app} starts")
    ca = next((t for t, _, n in looks.get(app, []) if n == "com.apple.CARenderServer"), None)
    if ca:
        print(f"  {sec(ca):7.2f}  {a.app} looks up the render server")
    after = [t for t, _ in swaps if t >= (ca or t_app)]
    if after:
        print(f"  {sec(after[0]):7.2f}  first picture after that")

    before = [(t, p) for t, _, p in execs if t < t_app]
    seen, uniq = set(), []
    for t, p in before:
        if p not in seen:
            seen.add(p)
            uniq.append((t, p))

    # The closure: programs reached from the app by messages, breadth first.
    reach = {app: (t_app, None, "")}
    queue = collections.deque([app])
    while queue:
        p = queue.popleft()
        for q, (t, kind) in sorted(edges.get(p, {}).items(), key=lambda kv: kv[1][0]):
            if q not in reach:
                reach[q] = (t, p, kind)
                queue.append(q)

    print(f"\n{len(uniq)} programs started before the app, {len(reach) - 1} in its closure")
    print("\nclosure (first message, from, kind):")
    for q, (t, by, kind) in sorted(reach.items(), key=lambda kv: kv[1][0]):
        if q == app:
            continue
        print(f"  {sec(t):7.2f}  {base(q):32s} <- {base(by)} ({kind})")
    print("\nstarted before the app, not in the closure:")
    out = [(t, p) for t, p in uniq if p not in reach]
    for t, p in out:
        print(f"  {sec(t):7.2f}  {base(p)}")
    print(f"\n{len(out)} of {len(uniq)} programs before the app are outside its closure")

    if a.o:
        closure = []
        for q, (t, by, kind) in sorted(reach.items(), key=lambda kv: kv[1][0]):
            closure.append({
                "path": q,
                "reached": round(sec(t), 3),
                "from": by,
                "kind": kind,
                "names": sorted({n for _, _, n in looks.get(q, [])}),
            })
        with open(a.o, "w") as f:
            json.dump({
                "app": app,
                "app_start": round(sec(t_app), 3),
                "closure": closure,
                "outside": [p for _, p in out],
            }, f, indent=1)


if __name__ == "__main__":
    main()
