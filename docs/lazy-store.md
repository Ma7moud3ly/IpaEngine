# Lazy store

iOS's files on the phone start incomplete. A part that is missing is fetched the first time iOS touches it, written into the file, and kept. Nothing reads as zeros any more: a missing part waits for its fetch instead.

## Missing means a hole

The root is unpacked from a slim archive, so a file's missing parts are holes (sparse ranges). After install iOS writes only under `private/var` (the Data volume), which the lazy store leaves alone; everywhere else a hole is a part not fetched yet. `lseek(SEEK_HOLE/SEEK_DATA)` finds them; no index is kept on the phone.

A real run of zeros that is a hole is fetched once and written as zeros.

## Parts

```
 iOS process (ikernel)                      store (fwprep store)           source
 ─────────────────────                      ────────────────────           ──────
 dyld cache: holes mapped PROT_NONE
   SIGSEGV in a hole ──── need(file, off) ──▶ fetch the piece ─────────────▶ step 1: the PC (adb reverse)
   wait on the socket                         rewrite code for this CPU      step 2: Apple's IPSW
   ◀──────────── done ──────────────────────  pwrite into the file
   mmap the piece over the hole, go on        reply to every waiter
 other files up to 1 MiB: open() of a file with holes
   ──── need(file, whole) ──▶ … ◀── done; open goes on
 larger files: a read (256 KB pieces), or a fault in a mapping of the file (64 KB)
   ──── need(file, piece) ──▶ … ◀── done; read or access goes on
```

### ikernel (`kernel/lazy.cpp`)

On when `store.sock` (beside the root) answers at boot; otherwise nothing changes.

- **Dyld cache.** `map_cache_file` (`kernel/loader.cpp`) maps each file's data runs as now and its holes `PROT_NONE`; a fault fetches its 16 KB page, the unit profiles record. The layout is found once and inherited across fork like the rest of the cache layout.
- **Fault.** A new step in the SIGSEGV chain (`kernel/signals.cpp`, next to `memobj::on_remote_fault`): an address in a `PROT_NONE` cache piece sends `need` to the store over `files/store.sock` and blocks on the reply. It then maps the piece from the file (`MAP_PRIVATE | MAP_FIXED`, the mapping's own protection) and returns, so the instruction runs again. A process whose piece another process already fetched finds data there and only maps it.
- **Other files.** A file of up to 1 MiB with a hole is fetched whole when it is opened (`lazy::opened` in `do_open` and open by ID). A larger one comes in pieces:
  - `read`, `readv`, `pread`, `preadv` fetch the 256 KB pieces they cover first (`lazy::before_read`). A file with all its blocks costs one `fstat`.
  - A mapping of it (`do_mmap`) gets its holes `PROT_NONE`, as the cache does, and a fault fetches the 64 KB piece (`lazy::map_file`). An executable mapping is fetched first, as the TSD rewrite reads all of it.
  - Executables the loader maps (`map_macho`): the header and load commands first, then each segment is mapped with its holes `PROT_NONE` (`lazy::map_code`). The TSD rewrite runs on the parts already there, and on each piece as it comes. dyld comes whole: its svc sites are patched at load.
  - Code signatures (`codesign.cpp`): the header, load commands and the signature blob only (`lazy::complete_signature`); a universal binary whole.
  - Whole, whatever the size: file copies.
  - Not fetched: `aio_read`.
- **Mappings.** Every mapping kept track of (the cache's and other files') is in a table by address, with a state byte a page from a shared pool. `munmap` and a mapping over one take its range out (`lazy::forget`); a new process image keeps only the cache's (`lazy::drop_files`). The fault handler reads the table without a lock (a sequence count), and maps a fetched piece only if the mapping is still there.
- **System calls.** A buffer in a cache hole passed to a system call gives `EFAULT`, not SIGSEGV. A BSD call that fails with `EFAULT` fetches the pieces its arguments point into (a pointer's length taken from the next argument) and goes again (`lazy::fill_args`, `trap.cpp`). `copy_in`, `read_guest_bytes` (Mach messages, `vm_read`) and `memobj::prepare_write` fetch before they fail. A string longer than its piece, or a buffer whose length is not the next argument, can still fail.
- **Re-entry.** A fault in a thread that is fetching (from a signal handler) is not fetched: it would wait for itself.
- **Protection.** After the guest's `mprotect` or `mach_vm_protect`, holes in the range go back to `PROT_NONE` and remember the new protection. Between the two calls another thread could read zeros from a hole there.
- **One fetch at a time** in a process; a second thread at the same piece waits and finds it mapped. A forked child starts unlocked.
- Each fetch is logged with `--log load`: file, offset, length, time.

### Protocol

One request a connection on `store.sock`:

```
need OFFSET LENGTH HOSTPATH\n
```

Decimal numbers; `HOSTPATH` is the file's path on the phone. The store answers `ok\n` once the file has data in that range, or `err ERRNO\n`. A piece is 64 KB of the file (16 KB in the dyld cache), cut to its mapping; a whole file is `need 0 SIZE PATH`.

### Store (`fwprep store`, `tools/fwprep/store.go`)

A host process the app starts before iOS boots (`LazyStore.java`, called first in `GuestFiles.install`) when `files/store.source` holds the source's address. It listens on `files/store.sock`, writes what it prints to `files/store.log`, and its fetches to `files/store-fetch.log` (a line each: time in ms, archive name, offset, length asked, bytes fetched, ms).

- One fetch per piece: requests for a piece already in flight wait for it.
- **Code rewrite.** A piece of the cache's code gets the same rewrite as `fwprep cache -cpu-only` (`rewriteCode` in `tools/fwprep/cache.go`): the instruction sections of the images in an executable mapping, or the stubs of one with no image. The cache's mappings, image list and paths come from the phone's files (the boot set); an image's sections from its load commands, read from the source. `emptySlotCheckAt` reads the words it needs beyond the piece from the source.
- **Write.** `pwrite` into the root's file, then reply.
- **Log.** Every fetch is logged (file, offset, length, time): this is the exact list of what apps use, with no read-ahead.

### Sources

1. **The PC (development).** `slim serve` answers HTTP range requests (`GET /root/PATH`) for the full root's files from `ios-27.2.1-iPhone14,7-system.tar` and its index (`.index.json`, written by `fill_crashes.py`). The phone reaches it through `adb reverse tcp:47124 tcp:47124`.
2. **Apple.** Byte-range requests to the IPSW on Apple's servers, decrypted (AEA) and read through the disk image and APFS, as `fwprep ranges` already maps them (`tools/fwprep/ranges.go`, `localipsw.go`, `udif.go`, `aea/`). The store then needs all of the cache's preparation for a piece, not only the processor rewrite: the slide (`applySlideV5`), `rewriteTpidrro` and the code patches.

## Boot set

What is unpacked at install, before any fetch, and must never be fetched:

- `fwprep data` and boot: `/usr/lib/dyld`, `newfs_apfs` and what they read (`tools/slim/recipes/app2-install.json`).
- In the dyld cache: every header and load-command page; the cache's own tables; the libraries that ikernel patches at map time (`patch_shared_cache_fast_svc`: libsystem_kernel, the cache's dyld, IOKit, libsystem_malloc, libdispatch, libsystem_pthread) and the pages that `idroid-cpu`, `idroid-cpu-apps` and `idroid-restore*` patch.
- The store's own needs: the cache headers, for the rewrite.

`tools/slim/boot_set.py` lists it (`tools/slim/recipes/boot.json`: 3.3 MB of the cache, 21 other files), and `slim pack` builds the root from it; prefetch profiles add to it:

```
python tools/slim/boot_set.py "D:/ipa-runtime/ios-27.2.1-iPhone14,7-system.tar" --loader idroid/kernel/loader.cpp --files tools/slim/recipes/app2-install.json -o tools/slim/recipes/boot.json
tools/slim/slim.exe pack -tar "D:/ipa-runtime/ios-27.2.1-iPhone14,7-system.tar" -pages tools/slim/recipes/boot.json -block 64K -small 0 -o D:/ipa-runtime/ios-boot.tar
tools/slim/slim.exe pack -tar "D:/ipa-runtime/ios-27.2.1-iPhone14,7-system.tar" -pages tools/slim/recipes/boot.json -block 64K -small 0 -langs en -o D:/ipa-runtime/ios-boot-en.tar
```

The root holds 14.2 MB of data; the tar is 535 MB, nearly all of it the headers of 245,299 folders and 256,404 files. `ios-boot-en.tar` (`-langs en`, other languages' `.lproj` folders left out) is 410 MB, with 52,939 folders and 239,056 files. On f2fs each folder takes at least 4 KB.

## Prefetch profiles

The store's log from a run of an app is a profile: the pieces it needed. One profile per kind of app (Swift/UIKit, SwiftUI, Flutter, React Native, KMP). After install, the store fetches the profile's pieces in the background, many at a time, so a first launch rarely waits.

Record mode records what iOS used, not what was fetched. With an empty file `files/store.record`, ikernel covers every page of the root's files and the dyld cache, whether it is there or not. It logs the first use of each 16 KB page, by any process, to `files/store-use.log`; `files/store-use.table` keeps each page logged once. The log has the fetch log's columns, so `slim profile -o app.profile store-use.log` turns it into a profile. Prefetch can stay on while recording: pieces fetched ahead and never used stay out of the log.

`recipes/app.profile` is recorded this way on the Poco, from boots in app mode and CountriesSwiftUI's first launch: 19,355 runs in 6,628 files, 1.11 GB (the dyld cache 673 MB), where `boot.profile` has 2.17 GB (the cache 1.45 GB). A fresh install with it on the Poco, the Data volume kept: root 2.51 GB (the cache 0.70 GB), the app's files 2.69 GB.

## Compression

Pieces stay as written: plain, in the file. Compression on the phone (pieces kept compressed and unpacked into memory on fault) is a later step on top of this one; the fault path is the same, only the store's source becomes a local compressed file.

## Running it

The APK, built in Docker from `idroid/` (PowerShell):

```
docker run --rm -t -v "${PWD}\..:/work" -w /work/idroid -v ipa-gomod:/gomod -v ipa-gocache:/gocache -e GOMODCACHE=/gomod -e GOCACHE=/gocache ipa-apk-builder sh -c "scripts/use-idroid-prebuilt.sh ../prebuilt/idroid-installed.apk && scripts/build-gpu.sh host && scripts/build.sh && scripts/build-applaunch.sh && scripts/build-apk.sh"
```

`scripts/build-gpu.sh host` takes the GPU library from `build/gpu/dist`, built with the Adreno 618 patch (`scripts/build-gpu.sh lib`). Without it the APK carries iDroid's own library, which gives the Adreno 618 no Metal device: the Home Screen draws on the CPU, and apps that need Metal stop at launch.

With that APK and `slim`, in Git Bash:

```
tools/slim/slim.exe serve -tar "D:/ipa-runtime/ios-27.2.1-iPhone14,7-system.tar"
```

Then, in another window, a clean install of the boot root:

```
adb shell am force-stop dev.ipa.runtime
adb shell run-as dev.ipa.runtime sh -c "'rm -rf files/root files/disks'"
STORE=http://127.0.0.1:47124 sh tools/slim/install-slim.sh D:/ipa-runtime/ios-boot.tar
```

`install-slim.sh` runs a store of its own while it makes the Data volume, sets up `adb reverse`, writes `files/store.source`, and copies the prefetch profile (`tools/slim/recipes/boot.profile`, or `PROFILE=FILE`; `PROFILE=none` for none) to `files/store.prefetch`. The `adb reverse` goes when the phone is unplugged: run `adb reverse tcp:47124 tcp:47124` again before opening the app. Turn on app mode as in the README, open the app, and watch `files/store-fetch.log`.

## Steps

1. `boot_set.py` and `slim pack`: a root holding only the boot set (done).
2. ikernel: `PROT_NONE` holes in the cache, the fault step, completion at open, `EFAULT` retry (done).
3. `fwprep store` with the PC source; the PC server (`slim serve`) (done).
4. Test: boot set only, then app mode with TestIosBuid. Every part comes from the PC; the log is the first profile. Boot set: done. The Poco reached the Home Screen from `ios-boot.tar`; install and first boot fetched 2.59 GB (the cache 1.36 GB in 64 KB pieces, 1.23 GB of whole files in 8,845 files). App mode: not yet.
5. Apple source.
6. Profiles and background prefetch (done). `slim profile -o boot.profile FETCH.log...` joins a fetch log's ranges by file, in the order iOS first used them; `recipes/boot.profile` is from the boot and TestIosBuid's first launch (14,940 runs, 2.17 GB). At start the store fetches the profile in 1 MiB pieces, four at a time, while iOS boots; while ikernel's own requests are being fetched, one piece at a time goes on. A range being fetched is claimed, and a fetch overlapping it waits for it. When all of it is there the profile becomes `store.prefetch.done`. Prefetched lines in the fetch log have a seventh column, `prefetch`, which `slim profile` leaves out. On the Poco, the first boot reached the Home Screen in about 4 minutes, from about 8: the prefetch fetched 1.43 GB in 126 s, iOS waited on the network only in the first 100 s, and the rest is iOS's own first start.

## Limits

- A new install is idle, and Android gives an idle app no network, adb reverse included: `install-slim.sh` runs `am set-inactive PKG false`.
- dyld's prebuilt loaders hold each file's mtime: the store keeps a file's times when it writes into it.
- `slim pack -langs en` leaves out other languages' `.lproj` folders (209,708 entries). A fresh install of `ios-boot-en.tar` with `recipes/app.profile` on the Poco, in app mode with ipa-board, the Data volume kept: root 1.83 GB (System 0.47 GB instead of 1.08), the app's files 2.06 GB instead of 2.69, and CountriesSwiftUI opens. The stall at the Apple logo after `budd`, seen once with SpringBoard, did not happen.
- Every ikernel path that opens a file the guest names fetches it first (`lazy::complete`): open, exec, code signatures (`codesign.cpp`), open by ID, file copies.

- A part used for the first time needs the network (step 5 on).
- A fault waits for one fetch: about a round trip plus the piece. Prefetch hides most of them.
- A fault on a page another thread has just fetched is tried again once.
- About 1,400 present runs in the cache at 64 KB pieces for app mode: about 2,800 mappings per process, far below Linux's 65,530.
- The Poco's kernel (4.14) needs nothing new: `PROT_NONE` and SIGSEGV only, no userfaultfd.
