# IPA Runtime

Run an unencrypted `.ipa` on Android, built on [iDroid](https://github.com/tiann/idroid) (GPL-3.0).

## Files the app needs

- `all-files.txt`: every file the guest read while booting to the Home Screen and running the test app (`SIZE<TAB>PATH`, relative to the root).
- `app-files.txt`: the files read after the Home Screen, plus the dyld shared cache.
- `ikernel-path.log`: the raw `--log path` log they were made from.

## Runtime APK

`idroid/` is the fork, on branch `ipa-runtime`: package `dev.ipa.runtime`, named "IPA Runtime". It installs next to iDroid.

### Building the APK (Windows, Docker)

The Mac-built and GPU parts come from iDroid v0.9's APK (`prebuilt/idroid-installed.apk`, pulled from the S23); the rest builds in Docker. In PowerShell, from `ipa-runtime\idroid`:

```
docker build -t ipa-apk-builder tools/apk-builder
docker run --rm -t -v "${PWD}\..:/work" -w /work/idroid -v ipa-gomod:/gomod -v ipa-gocache:/gocache -e GOMODCACHE=/gomod -e GOCACHE=/gocache ipa-apk-builder sh -c "scripts/use-idroid-prebuilt.sh ../prebuilt/idroid-installed.apk && scripts/build.sh && scripts/build-applaunch.sh && scripts/build-apk.sh"
```

The Docker volumes `ipa-gomod` and `ipa-gocache` keep Go's downloads and build cache between runs (`ipa-rustup` and `ipa-cargo` below do the same for Rust).

The APK is `build/apk/idroid.apk`. Keep `build/debug.keystore`: later builds must be signed with it to install over this one.

To build the GPU library and host from source with this tree's patches (`idroid/gpu/patches`), instead of iDroid's prebuilt ones (the guest bundle and Turnip still come from the APK):

```
docker run --rm -t -v "${PWD}\..:/work" -w /work/idroid -v ipa-gomod:/gomod -v ipa-gocache:/gocache -e GOMODCACHE=/gomod -e GOCACHE=/gocache -v ipa-rustup:/rustup -v ipa-cargo:/cargo -e RUSTUP_HOME=/rustup -e CARGO_HOME=/cargo ipa-apk-builder sh -c "scripts/use-idroid-prebuilt.sh ../prebuilt/idroid-installed.apk && scripts/gpu-sources.sh reims-vgpu metal2vulkan libadrenotools && (cd work/src/reims-vgpu && rustup target add aarch64-linux-android) && scripts/build-gpu.sh lib host && scripts/build.sh && scripts/build-applaunch.sh && scripts/build-apk.sh"
```

`metal2vulkan/storageBuffer16BitAccess-leaves-the-floor-Adreno-618.patch` makes 16-bit buffer access optional, the one feature Turnip on the Adreno 618 lacks.

### Slim iOS root (`tools/slim`)

For phones without room for the full root (24 GB). Every folder, link and file is there, but only what iOS was measured to read (`tools/measure/pages.md`) holds data; the rest are holes. About 6.5 GB on the phone.

Build both binaries, in PowerShell from `tools\slim`:

```
docker run --rm -v "${PWD}:/src" -w /src -e CGO_ENABLED=0 golang:1.26 sh -c "GOOS=windows GOARCH=amd64 go build -o slim.exe . && GOOS=linux GOARCH=arm64 go build -o slim ."
```

Pack on the PC, from the full root's archive:

```
.\slim.exe pack -tar D:\ipa-runtime\ios-27.2.1-iPhone14,7-system.tar -pages ..\measure\pages-watch-all.json,..\measure\pages-watch-dyld.json -o D:\ipa-runtime\ios-slim.tar
```

Options: `-block` (dyld cache granularity, default 1M), `-small` (unread files kept whole up to this size, default 64K), `-exec` (keep unread executables whole).

Install into IPA Runtime on the connected phone (Git Bash): `sh tools/slim/install-slim.sh D:/ipa-runtime/ios-slim.tar`. It also rewrites the dyld cache for the phone's processor (`fwprep cache -cpu-only`) and makes the Data volume.

A hole reads as zeros: iOS breaks if it needs a part that was not measured. Fetching those parts from Apple on demand is the next step.

`tools/slim/fill_crashes.py` fills holes on the connected phone from the full archive while iOS runs: programs that cannot load, dyld cache blocks that crash, and (with `--pages` and `--log path` in `files/ikernel.args`) hole files iOS looks up. `--data` copies the cache's non-code parts, `--image REGEX` the code of matching cache images, `--files REGEX` matching files whole; `--watch` keeps going.

To repack with what a phone has now (Git Bash), scan its root, then pack from the scan:

```
adb push tools/slim/slim /data/local/tmp/ipa-slim
adb shell "run-as dev.ipa.runtime sh -c 'cp /data/local/tmp/ipa-slim files/ipa-slim && chmod 755 files/ipa-slim && files/ipa-slim scan -C files -o files/slim-data.json'"
adb exec-out run-as dev.ipa.runtime cat files/slim-data.json > D:/ipa-runtime/slim-data.json
tools/slim/slim.exe pack -tar "D:/ipa-runtime/ios-27.2.1-iPhone14,7-system.tar" -pages D:/ipa-runtime/slim-data.json -block 64K -o D:/ipa-runtime/ios-slim.tar
```

`slim scan` lists the data ranges of the root's files over 64K (SEEK_DATA/SEEK_HOLE), in the page measurements' format.

#### App-mode root (app2)

The smallest root that runs one app in app mode: about 4.06 GB of data. `tools/slim/recipes/app2-data.json` lists the byte ranges it keeps (a scan of a working phone), `app2-install.json` what making the Data volume reads. They hold no iOS data, only file names and ranges. Build it from your own full root's archive (Git Bash):

```
tools/slim/slim.exe pack -tar "D:/ipa-runtime/ios-27.2.1-iPhone14,7-system.tar" -pages tools/slim/recipes/app2-data.json,tools/slim/recipes/app2-install.json -block 64K -small 0 -o D:/ipa-runtime/ios-slim-app2.tar
adb shell am force-stop dev.ipa.runtime
adb shell run-as dev.ipa.runtime sh -c "'rm -rf files/root files/disks'"
sh tools/slim/install-slim.sh D:/ipa-runtime/ios-slim-app2.tar
```

Then install the app and turn on app mode (below). Holes left can still crash some daemons; `fill_crashes.py` fills them.

`tools/slim/keep_libs.py` lists the dyld cache by whole library instead (the libraries programs and public frameworks link to). It came out larger than app2 and misses libraries loaded at run time.

### App mode (`idroid/guest/applaunch`)

`ipa-launch` runs in iOS from boot. When `/private/var/idroid/app-mode` holds a bundle ID, it opens that app once SpringBoard is up, and opens it again whenever another app or the Home Screen is in front. Without the file it ends at once.

Turn it on for an installed app, then restart iOS (Git Bash):

```
adb shell "run-as dev.ipa.runtime sh -c 'mkdir -p files/root/private/var/idroid && echo com.example.app > files/root/private/var/idroid/app-mode'"
```

Turn it off: `adb shell run-as dev.ipa.runtime rm files/root/private/var/idroid/app-mode`.

### Reusing iDroid's iOS on the same phone

To reuse iDroid's iOS instead of downloading it, install both apps on the phone, then run (Git Bash, from `idroid/`):

```
sh scripts/import-idroid-firmware.sh
```

It copies the System volume and the OS cryptex from iDroid's data into IPA Runtime's on the phone, then makes a new Data volume with IPA Runtime's `fwprep data`.

Still iDroid's before publishing (TRADEMARKS.md): the icon and boot picture, the app's name in `app/res/values*/strings.xml`, and the update check (`UpdateCheck.java`).

## `fwprep ranges`

`tools/fwprep/` adds a subcommand to iDroid's fwprep. It finds the byte ranges of the IPSW that hold a list of files, without downloading the files.

```
fwprep ranges [-device MODEL] [-ipsw URL|PATH] [-o ranges.json] LIST
```

- `LIST`: one path a line, or `SIZE<TAB>PATH` (as in `all-files.txt`).
- `-ipsw`: an http(s) URL (read with Range requests) or a local IPSW. Default: the iPhone14,7 IPSW on Apple's CDN.
- Paths under `private/preboot/Cryptexes/OS/` are looked up in the OS cryptex, the rest in the System volume.
- The zip directory, AEA headers and APFS metadata are fetched. File contents are only mapped to the AEA segments that hold them.

Output (`ranges.json`):

| Field | Meaning |
|---|---|
| `ranges` | merged `[start, end)` byte ranges of the IPSW |
| `totalBytes` | their total: the download size |
| `metadataBytes` / `contentBytes` | fetched for lookups / segments holding the files |
| `missing` | paths not in the images (made by fwprep, iDroid or iOS) |
| `failed` | paths in an image that could not be read |

### Add to an iDroid checkout

1. Copy `tools/fwprep/ranges.go` and `tools/fwprep/aea/ranges.go` into the same places.
2. In `tools/fwprep/main.go`, add to the `switch`:

   ```go
   case "ranges":
   	err = rangesCmd(os.Args[2:])
   ```

3. Build with `tools/fwprep/with-apfs.sh build`, as `scripts/build-fwprep.sh` does.
