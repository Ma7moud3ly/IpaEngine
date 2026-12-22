# Building and development

How IpaEngine is built, how iOS gets onto the phone, and the measurement tools. The app is `ma7moud3ly.ipaengine`, built as `out/ipa-engine.apk`.

## Files the app needs

- `all-files.txt`: every file the guest read while booting to the Home Screen and running the test app (`SIZE<TAB>PATH`, relative to the root).
- `app-files.txt`: the files read after the Home Screen, plus the dyld shared cache.
- `ikernel-path.log`: the raw `--log path` log they were made from.

## Runtime APK

The app is iDroid, untouched, as a submodule (`upstream/idroid`), with our files over it (`overlay/`). Package `ma7moud3ly.ipaengine`, named "IpaEngine". It installs next to iDroid.

### Building the APK (Windows, Docker)

In Git Bash, from `ipa-runtime`:

```
git submodule update --init
docker build -t ipa-apk-builder tools/apk-builder
sh tools/overlay/prebuilt.sh prebuilt/v0.11.0/iDroid-v0.11.0.apk
sh tools/overlay/build.sh
```

- `prebuilt.sh` takes the Mac-built and GPU parts from the APK of the pinned iDroid release (now v0.11.0, from its GitHub release page) into `artifacts/`. Run it once for each release.
- `build.sh` builds `out/ipa-engine.apk`.

[overlay.md](overlay.md) covers the layout, the overrides and moving to a new iDroid release (`tools/overlay/sync.sh`).

iDroid's GPU library runs on the Adreno 618 since v0.11.0 (its `16-bit-storage-buffer-access-leaves-the-floor-Adreno.patch`).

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

Install into IpaEngine on the connected phone (Git Bash): `sh tools/slim/install-slim.sh D:/ipa-runtime/ios-slim.tar`. It also rewrites the dyld cache for the phone's processor (`fwprep cache -cpu-only`) and makes the Data volume.

A hole reads as zeros: iOS breaks if it needs a part that was not measured. Fetching those parts from Apple on demand is the next step.

`tools/slim/fill_crashes.py` fills holes on the connected phone from the full archive while iOS runs: programs that cannot load, dyld cache blocks that crash, and (with `--pages` and `--log path` in `files/ikernel.args`) hole files iOS looks up. `--data` copies the cache's non-code parts, `--image REGEX` the code of matching cache images, `--files REGEX` matching files whole; `--watch` keeps going.

To repack with what a phone has now (Git Bash), scan its root, then pack from the scan:

```
adb push tools/slim/slim /data/local/tmp/ipa-slim
adb shell "run-as ma7moud3ly.ipaengine sh -c 'cp /data/local/tmp/ipa-slim files/ipa-slim && chmod 755 files/ipa-slim && files/ipa-slim scan -C files -o files/slim-data.json'"
adb exec-out run-as ma7moud3ly.ipaengine cat files/slim-data.json > D:/ipa-runtime/slim-data.json
tools/slim/slim.exe pack -tar "D:/ipa-runtime/ios-27.2.1-iPhone14,7-system.tar" -pages D:/ipa-runtime/slim-data.json -block 64K -o D:/ipa-runtime/ios-slim.tar
```

`slim scan` lists the data ranges of the root's files over 64K (SEEK_DATA/SEEK_HOLE), in the page measurements' format.

#### App-mode root (app2)

The smallest root that runs one app in app mode: about 4.06 GB of data. `tools/slim/recipes/app2-data.json` lists the byte ranges it keeps (a scan of a working phone), `app2-install.json` what making the Data volume reads. They hold no iOS data, only file names and ranges. Build it from your own full root's archive (Git Bash):

```
tools/slim/slim.exe pack -tar "D:/ipa-runtime/ios-27.2.1-iPhone14,7-system.tar" -pages tools/slim/recipes/app2-data.json,tools/slim/recipes/app2-install.json -block 64K -small 0 -o D:/ipa-runtime/ios-slim-app2.tar
adb shell am force-stop ma7moud3ly.ipaengine
adb shell run-as ma7moud3ly.ipaengine sh -c "'rm -rf files/root files/disks'"
sh tools/slim/install-slim.sh D:/ipa-runtime/ios-slim-app2.tar
```

Then install the app and turn on app mode (below). Holes left can still crash some daemons; `fill_crashes.py` fills them.

`tools/slim/keep_libs.py` lists the dyld cache by whole library instead (the libraries programs and public frameworks link to). It came out larger than app2 and misses libraries loaded at run time.

### App mode (`overlay/guest/applaunch`)

`ipa-launch` runs in iOS from boot. When `/private/var/idroid/app-mode` holds a bundle ID, it opens that app once SpringBoard is up, and opens it again whenever another app or the Home Screen is in front. Without the file it ends at once.

The app's home screen does this: tap an imported IPA to open it (`docs/overlay.md`, "The app's own screens"). By hand, turn it on for an installed app, then restart iOS (Git Bash):

```
adb shell "run-as ma7moud3ly.ipaengine sh -c 'mkdir -p files/root/private/var/idroid && echo com.example.app > files/root/private/var/idroid/app-mode'"
```

Turn it off: `adb shell run-as ma7moud3ly.ipaengine rm files/root/private/var/idroid/app-mode`.

On the phone, app mode runs ipa-board (`overlay/guest/board`, `docs/ipa-board.md`) in SpringBoard's place: it opens the app itself, about 30 s sooner, with no Home Screen. The APK carries it as `IPABoard.app`.

App mode also removes the Home Screen's widgets and wallpapers, some background daemons, and Siri (`appModeDisabledLabels` in `overlay/tools/fwprep/launchd.go`).

In every mode, iOS does not download Siri's speech models (about 700 MB): `com.apple.assetsubscriptiond`, which asks mobileassetd for them, is turned off, and the boot job deletes any that are there (`overlay/tools/fwprep/siri.go`). Dictation has no speech recognition.

### Reusing iDroid's iOS on the same phone

To reuse iDroid's iOS instead of downloading it, install both apps on the phone, then run (Git Bash):

```
sh tools/phone/import-idroid-firmware.sh
```

It copies the System volume and the OS cryptex from iDroid's data into IpaEngine's on the phone, then makes a new Data volume with IpaEngine's `fwprep data`.

Still iDroid's before publishing (TRADEMARKS.md): the icon and boot picture, the app's name in `app/res/values*/strings.xml`, and the update check (`UpdateCheck.java`).

## `fwprep ranges`

`overlay/tools/fwprep/` adds a subcommand to iDroid's fwprep. It finds the byte ranges of the IPSW that hold a list of files, without downloading the files.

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

`ranges.go` and `aea/ranges.go` are in `overlay/tools/fwprep/`; `main.go`'s override adds the command.
