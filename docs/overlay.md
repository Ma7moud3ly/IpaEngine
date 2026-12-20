# Building on iDroid: the overlay

IPA Runtime is iDroid plus a set of files of its own. iDroid is never edited: it is a git
submodule, and the build copies our files over a copy of it.

```
ipa-runtime/
  upstream/idroid/      iDroid (github.com/tiann/idroid), a submodule pinned to a release (v0.11.0)
  overlay/              our files, at the paths they have in iDroid
  overlay.lock          each overridden iDroid file, with the iDroid version it was made from
  artifacts/            prebuilt parts (not tracked): GPU host and drivers, iOS's daemons
  tools/overlay/        stage.sh, build.sh, check.sh, sync.sh, prebuilt.sh
  out/                  the build (not tracked): out/tree, out/ipa-runtime.apk
```

## Files in overlay/

- **New files**: files iDroid doesn't have (`kernel/lazy.cpp`, `tools/fwprep/store.go`,
  `guest/board/`...). They never conflict with upstream.
- **Overrides**: whole copies of iDroid files, with our changes in them. `overlay.lock`
  lists them. Keep them few, and keep each change in them small: a call into a new file
  (`lazy::on_fault(...)`), not the work itself.

## Building

The Docker image has the Android NDK, SDK, Go and Java. Build it once:

```
docker build -t ipa-apk-builder tools/apk-builder
```

The prebuilt parts come from the APK of the pinned release (its GitHub release page). Fill
`artifacts/` once for each release:

```
sh tools/overlay/prebuilt.sh prebuilt/v0.11.0/iDroid-v0.11.0.apk
```

Pin a release, not a commit between releases: the prebuilt parts have to match the iDroid
they run with, and only a release has an APK.

Build the app (Git Bash):

```
sh tools/overlay/build.sh
```

Steps:
1. `check.sh` refuses overrides made from another iDroid version than the pinned one.
2. `stage.sh` writes `out/tree`: the pinned iDroid, `overlay/` over it, then `artifacts/`
   in its `build/`. It then names the app:
   - `APP_ID` (default `ma7moud3ly.ipa.runtime`) is the installed package. It is also used
     for authorities, intent actions, the GPU socket, the shortcuts' target and `run-as`
     in the device scripts.
   - `APP_NAME` (default `IPA Runtime`) is the launcher's label.
   - The Java classes keep iDroid's package, `dev.idroid.panel`.
3. Docker builds ikernel, `ipa-launch`, fwprep and the APK in `out/tree`.
4. The result is `out/ipa-runtime.apk`, versioned `<our commit>+idroid.<iDroid commit>`.

### Signing

Without settings, `artifacts/debug.keystore` signs the APK: the first build makes it.

To sign with your own key, write `local.properties` at the root (git never tracks it):

```
storeFile=C:/Users/me/keys/release.jks
storePassword=...
keyAlias=release
keyPassword=...
```

`keyPassword` defaults to `storePassword`, and `keyAlias` to the keystore's only key. Write
the path with `/` (a relative one is from the root), or as Android Studio writes it (`C\:\\Users\\...`). The environment
variables `SIGN_KS`, `SIGN_KS_PASS`, `SIGN_ALIAS` and `SIGN_KEY_PASS` win over the file.

An app installs over another only when both are signed with the same key. Moving from the
debug key to yours means uninstalling once, and that deletes the app's data (iOS's root).

## Moving to a new iDroid release

```
sh tools/overlay/sync.sh v0.12.0
sh tools/overlay/prebuilt.sh prebuilt/v0.12.0/iDroid-v0.12.0.apk
```

`sync.sh` moves the submodule, and merges iDroid's changes into each override three ways:
the version the override was made from, the override, and the new version. A clean merge
needs nothing more. A conflict is left in the file between `<<<<<<< overlay` and
`>>>>>>> upstream`. Resolve it, then build: the build refuses files with conflict marks.
Then commit the submodule, `overlay.lock` and `overlay/` together.

Files that disappeared upstream are reported and kept; move their changes to what replaced
them.

## The overrides

| File | Our change |
|---|---|
| `CMakeLists.txt` | Builds `kernel/lazy.cpp` and `kernel/timeline.cpp` into ikernel. |
| `kernel/bsd.cpp` | Lazy store hooks: file opens, reads, mmap, munmap, fork. |
| `kernel/bsd_fs.cpp` | Completes a lazy file before it is copied or renamed. |
| `kernel/bsd_sysctl.cpp` | Fetches missing cache pages read by a copy-in. |
| `kernel/codesign.cpp` | Completes a lazy file's code signature. |
| `kernel/identity.cpp` | Accepts phone screens down to 16:9. |
| `kernel/iokit.cpp` | Timeline: records the first frame shown. |
| `kernel/ipc.cpp` | Timeline: records who sends messages to whom. |
| `kernel/loader.cpp` | Lazy store: maps executables and the dyld cache in pieces. |
| `kernel/log.h` | Adds the `time` log class. |
| `kernel/main.cpp` | Starts the timeline; `--log time`. |
| `kernel/memobj.cpp` | Fetches missing cache pages read by the kernel. |
| `kernel/proc.cpp` | Timeline: exec and exit; lazy store: cache recording. |
| `kernel/signals.cpp` | Fetches a missing cache page on SIGSEGV/SIGBUS. |
| `kernel/trap.cpp` | Retries a syscall that got EFAULT on a missing cache page. |
| `kernel/vm.cpp` | Lazy store: munmap and mprotect keep the cache's holes. |
| `tools/fwprep/main.go` | Adds the `ranges` and `store` commands, and `cache -cpu-only`. |
| `tools/fwprep/cache.go` | `cache -cpu-only`: only the code rewrites for the phone's CPU. Before the boot job adds new code patches, fetches their bytes from the lazy store (`lazypatch.go`). |
| `tools/fwprep/launchd.go` | App mode: one app at boot, with fewer jobs. |
| `scripts/build-apk.sh` | Packs `ipa-launch`; renames the package to `APP_ID`. |
| `app/.../MainActivity.java` | App mode keeps Android's bars. |
| `app/.../Device.java` | App mode: iOS's screen is the space between the bars. |
| `app/.../PhoneDisplay.java` | Screens between the bars, down to 16:9. |
| `app/.../GuestFiles.java` | Starts the lazy store (`LazyStore.java`) before boot. |
| `app/.../Kernel.java` | Turns off iOS's on-disk logs before each boot. |
| `app/.../Setup.java` | Accepts Linux 4.14 on phones without PAuth. |
