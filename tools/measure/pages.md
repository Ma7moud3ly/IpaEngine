# What iOS reads: boot, Home Screen, one app

Galaxy S23 Ultra, iDroid's iOS 27.2.1 root, untrimmed daemons. Restart, then iDroid boot, Home Screen, test app open (about 100 s).
Measured with `pages` (mincore), sampled while it ran: the dyld cache every second, the other files every 5 s (the first pass took 80 s).
Results: `pages-watch-dyld.json`, `pages-watch-all.json`.

| Part | Files read | Their size | Read |
|---|---|---|---|
| dyld cache | 84 | 5,960 MB | 1,465 MB (25%) |
| Other iOS files | 6,500 | 1,219 MB | 576 MB |
| `private/var` | 4,026 | 910 MB | 238 MB |
| **Total** | 10,610 | 8,089 MB | **2,279 MB** |

- The iOS root has 271,182 files, 22.8 GB.
- At 64 KiB granularity (APFS compression chunks), the dyld cache part is 1,748 MB.
- Includes Android's read-ahead, so slightly over. Small files read and dropped during the first 80 s pass are missed, so "Other" is slightly under.
- Single snapshots undercount: Android drops pages under memory pressure (480 MB between the Home Screen and app snapshots).
