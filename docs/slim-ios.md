# Slim iOS from your computer

How to make a slim iOS on your computer and put it on the phone. The phone gets every folder and
file of iOS but almost no contents, and fetches the rest from the computer over USB
([lazy-store.md](lazy-store.md)).

This will be optional once the app can fetch iOS from Apple's servers by itself. That is not ready
yet, so for now this is how iOS gets onto the phone.

## What you need

- `out/ipa-engine.apk`, built as in [building.md](building.md)
- Docker Desktop, Git Bash, Python 3 and adb
- About 25 GB free on the computer
- For step 1 only, a phone where iDroid v0.11.0 has installed iOS 27.2.1 for iPhone 14. It can be
  another phone, and iDroid can be uninstalled once the archive is made.

## Steps

1. Copy iOS from iDroid's data into an archive in `ios/`, which git ignores (Git Bash, from the
   repository's root). It holds Apple's files: keep it to yourself.

   ```
   export MSYS_NO_PATHCONV=1
   mkdir -p ios
   adb exec-out run-as dev.idroid.panel tar cf - -C files --exclude root/private/var --exclude root/private/xarts root > ios/ios-27.2.1-iPhone14,7-system.tar
   python tools/slim/index.py ios/ios-27.2.1-iPhone14,7-system.tar
   ```

2. Build `slim` for the computer and the phone, in PowerShell from `tools\slim`:

   ```
   docker run --rm -v "${PWD}:/src" -w /src -e CGO_ENABLED=0 golang:1.26 sh -c "GOOS=windows GOARCH=amd64 go build -o slim.exe . && GOOS=linux GOARCH=arm64 go build -o slim ."
   ```

3. Pack the root the phone starts with (Git Bash):

   ```
   tools/slim/slim.exe pack -tar ios/ios-27.2.1-iPhone14,7-system.tar -pages tools/slim/recipes/boot.json -block 64K -small 0 -langs en -skip tools/slim/recipes/unused.txt -names -o ios/ios-boot-en.tar
   ```

4. Serve the archive, and leave it running:

   ```
   tools/slim/slim.exe serve -tar ios/ios-27.2.1-iPhone14,7-system.tar
   ```

5. With `out/ipa-engine.apk` installed and the phone on USB, install the root from another window:

   ```
   PROFILE=tools/slim/recipes/app.profile STORE=http://127.0.0.1:47124 sh tools/slim/install-slim.sh ios/ios-boot-en.tar
   ```

6. Open IpaEngine. After the phone was unplugged, run `adb reverse tcp:47124 tcp:47124` again.

## Installing again

`install-slim.sh` does nothing when the phone already has iOS. To start over, delete it first. This
also deletes the iOS apps you imported and their data:

```
adb shell am force-stop ma7moud3ly.ipaengine
adb shell run-as ma7moud3ly.ipaengine sh -c "'rm -rf files/root files/disks'"
```

Then run step 5 again.

## Making an installed iOS smaller

`slim thin` turns the files of an installed iOS that hold no data yet into a list, as `pack -names`
does ([lazy names](lazy-store.md#lazy-names)). The app on the phone must be a build with lazy names,
and must not run meanwhile (Git Bash):

```
export MSYS_NO_PATHCONV=1
adb shell am force-stop ma7moud3ly.ipaengine
adb push tools/slim/slim /data/local/tmp/ipa-slim
adb shell "run-as ma7moud3ly.ipaengine sh -c 'cp /data/local/tmp/ipa-slim files/ipa-slim && chmod 755 files/ipa-slim && files/ipa-slim thin -C files; rm -f files/ipa-slim'"
adb shell rm -f /data/local/tmp/ipa-slim
```

## Measuring what a phone has

`slim scan` lists the data ranges of the root's files on a phone, in the page measurements'
format, for `slim pack -pages`.

## Copying the whole iOS from iDroid instead

If iDroid is already on the phone with iOS installed, its whole iOS can be copied into IpaEngine, with no computer to fetch from afterwards. It needs about 25 GB free on the phone (Git Bash):

```
sh tools/phone/import-idroid-firmware.sh
```

It copies the System volume and the OS cryptex from iDroid's data into IpaEngine's on the phone, then makes a new Data volume with IpaEngine's `fwprep data`. iDroid can be uninstalled afterwards.
