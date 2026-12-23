<div align="center">

<img src="docs/images/logo.svg" width="128" alt="IpaEngine logo">

# IpaEngine

**Run iOS apps on Android. One tap, one app, about 1.2 GB.**

Import an `.ipa`, tap it, and it opens like any Android app.<br>
**No full iOS. No emulator. No app farm. No TestFlight.** Just the parts of iOS your app uses, running natively on your own phone.

[![License](https://img.shields.io/badge/license-GPL--3.0--or--later-blue.svg)](LICENSE)
![Platform](https://img.shields.io/badge/platform-Android%20arm64-3DDC84?logo=android&logoColor=white)
[![Based on iDroid](https://img.shields.io/badge/based%20on-iDroid%20v0.11.0-34C470)](https://github.com/tiann/iDroid)
![Status](https://img.shields.io/badge/status-work%20in%20progress-orange)

<img src="docs/images/screen-install.png" width="23%" alt="Downloading iOS from Apple's server: 33%, about 5 minutes left">&nbsp;
<img src="docs/images/screen-empty.png" width="23%" alt="The home screen after installing iOS: the engine is off, 1.2 GB of storage, no apps yet">&nbsp;
<img src="docs/images/screen-home.png" width="23%" alt="The home screen: the engine's memory, processor, processes and storage, and two imported apps">&nbsp;
<img src="docs/images/screen-app.png" width="23%" alt="Wonderous, a Flutter app for iPhone, running on a Galaxy S23 Ultra">

</div>

---

## Contents

- [The problem](#the-problem)
- [What's different from iDroid](#whats-different-from-idroid)
- [How IpaEngine works](#how-ipaengine-works)
- [Features](#features)
- [Requirements](#requirements)
- [Status](#status)
- [Structure](#structure)
- [Building](#building)
- [Documentation](#documentation)
- [Credits and license](#credits-and-license)

---

## The problem

[iDroid](https://github.com/tiann/iDroid) runs unmodified iOS natively inside an ordinary Android app. But it runs
*all* of iOS: the Home Screen, widgets, wallpapers, Siri and hundreds of background services. If all you want is one
iOS app, you still pay for the whole phone:

```
iDroid:     download ~11 GB ─▶ unpack, 50 GB free ─▶ boot iOS ─▶ SpringBoard builds the Home Screen ─▶ tap the app ─▶ it opens
IpaEngine:  download 1.5 GB ─▶ boot what the app needs, fetching other parts on first use ─▶ the app opens
```

Most of those gigabytes are never read. On our test phone, booting iOS and running an app touched about 2 GB of a
23 GB system. And most of the wait before an app starts is SpringBoard building a Home Screen nobody sees.

## What's different from iDroid

IpaEngine keeps iDroid's kernel, `ikernel`, and its GPU work, and changes what runs on top of them.

| | iDroid | IpaEngine |
| --- | --- | --- |
| **Download** | ~11 GB | 1.5 GB, then small parts when an app first uses them |
| **Storage** | 50 GB free | 1.2 GB with iOS installed, 1.5 GB with two apps |
| **iOS on the phone** | the whole system, unpacked before the first boot | only the parts iOS has used, fetched the first time it touches them |
| **What starts** | all of iOS | your app and the services it needs: 25 to 28 processes with an app open |
| **Android's limit of 32 child processes** | lifted during setup | can stay on, as with the apps we tested; the home screen warns that bigger ones may close |
| **Memory** | 6 GB of RAM, 8 GB recommended | 4 GB or more (4 GB is not tested yet) |
| **Time until the app starts** (iOS stopped) | 54.7 s, after SpringBoard | 20.5 s, with ipa-board |
| **Installing an app** (iOS running) | about a minute: iOS registers all of its apps again | 2 to 4 s: iOS registers only the new app |
| **Flutter apps** (Wonderous, scrolling) | 8 frames a second, in wide colour | 25 to 32, or 42 with Fast graphics |
| **Siri's speech models** | downloaded in the background (~700 MB) | never downloaded |
| **Languages** | all | English |
| **Opening an app** | from the Home Screen inside iOS | from an Android app list, or its own Android home-screen shortcut |
| **Kernel** | Linux 4.19+ (without pointer authentication) | Linux 4.14+ (without pointer authentication) |

Download, storage and processes are measured on a Galaxy S23 Ultra after a new install; the storage is the size Android
shows, and grows a little as apps use new parts of iOS. Times and frames are measured on a Poco X3 NFC
(Snapdragon 732G, Adreno 618, Linux 4.14); on the S23 Ultra an app shows its first picture 4.8 s after iOS starts.
Install times are for apps of 0.2 to 60 MB, with iDroid's installer and with ours in the same iOS; just after iOS
starts, ours takes longer (16 to 40 s).

How each of these is done, with its numbers: [Optimizations](docs/optimizations.md).

## How IpaEngine works

```mermaid
flowchart LR
    A["Android app<br/>app list · installer · shortcuts"] --> B["ikernel<br/>iDroid's stand-in for XNU"]
    B --> C["ipa-board<br/>in SpringBoard's place"]
    C --> D["Your iOS app"]
    B -- "touches a missing part" --> E["Lazy store"]
    E -- "fetches it once, keeps it" --> F["iOS files<br/>on the phone"]
    F --> B
```

1. **Install a nearly empty iOS.** The app downloads only the parts that apps have been measured to use, straight from
   Apple's server. The rest of iOS is on the phone as holes in sparse files, or as names in a list. Other languages,
   Siri and other files that no app used are left out.
2. **Fetch on first use.** When iOS reads or maps a part that is not there yet, `ikernel` pauses that thread and the
   lazy store fetches the piece (16 KB to 256 KB, small files whole), writes it into the file, and iOS goes on. Each
   part is fetched once and kept. While iOS boots, a profile recorded from real runs is fetched in the background, so
   iOS rarely waits.
3. **Start only what is needed.** 33 of iOS's services are kept, and most of them start only when an app asks. Siri,
   widgets, wallpapers and the rest are off, and helpers that have nothing to do are ended.
4. **Open the app straight away.** `ipa-board`, a small system app of our own, takes SpringBoard's place. It gives your
   app its scene, its display and its touches, and opens it as soon as iOS is up. No Home Screen is built.
5. **Wrap it in Android.** The Android app lists your iOS apps, installs and uninstalls them, pins shortcuts, shows
   iOS's permission questions, and stops iOS.

The design notes behind each step are in [docs/lazy-store.md](docs/lazy-store.md),
[docs/ipa-board.md](docs/ipa-board.md) and [docs/fast-launch.md](docs/fast-launch.md).

## Features

- **A small download.** Tap **Download iOS**: the app gets only the parts it needs from Apple's server, 1.5 GB, with
  progress and Pause. No computer is needed.
- **Install an `.ipa`** with **Import IPA**, or share one to the app. A dialog shows each app's progress, and
  **Cancel** stops an install that iOS has not started yet.
- **Fast installation** (not in iDroid). A small library in the installer, `ipa-register`, registers only the app you
  import, so it is ready in seconds. If that fails, iOS registers every app, as iDroid does.
- **Faster Flutter apps** (not in iDroid). Flutter draws in normal colour in place of wide colour, 3 to 5 times faster
  on a Poco X3 NFC ([how](docs/optimizations.md#6-faster-graphics-in-flutter-apps)).
- **Your iOS apps in an Android list.** Tap one to open it. Its menu pins it to the Android home screen or uninstalls
  it, data included.
- **The engine at a glance.** The home screen shows the memory, processor, processes and storage in use, and which app is
  running. You can close that app, or stop iOS.
- **Home-screen shortcuts** open straight into the app.
- **Permission questions.** When an app asks for the camera or your photos, iOS's question shows as an Android dialog.
- **Android's back** goes back inside the iOS app first. From the app's first screen it brings you to your app list.
- **Stop iOS** from the home screen or the notification when you are done, to save battery and memory.
- **Settings:** light or dark theme, English or Arabic, sharp or fast graphics, battery optimization, stop iOS, and share logs.

## Requirements

| Requirement | Details |
| --- | --- |
| **Processor** | arm64 with LSE atomics |
| **Kernel** | Linux 4.14+ without pointer authentication. With it, Linux 5.13+ or a kernel with PAC key control backported (as iDroid). |
| **Memory** | 4 GB RAM or more. Tested with 6 GB and 12 GB; 4 GB is not tested yet. |
| **Free storage** | 3 GB for the install, plus your apps |
| **GPU** | a GPU iDroid supports ([iDroid's KNOWN-ISSUES.md](https://github.com/tiann/iDroid/blob/main/KNOWN-ISSUES.md#gpu)). The Adreno 618 is tested. |
| **Apps** | unencrypted `.ipa` files. App Store downloads are encrypted and will not run. |
| **Firmware** | iOS 27.2.1 for iPhone 14 (Apple's software, under Apple's license) |

## Status

> **Work in progress.** There is no release APK yet. The app downloads iOS from Apple's server: about 1.5 GB, which
> took 9 minutes over Wi-Fi on a Galaxy S23 Ultra. No computer is needed.

- [x] Lazy store: iOS fetched on first use
- [x] Background prefetch from a recorded profile
- [x] `ipa-board` in SpringBoard's place
- [x] Android app list, installer with progress and Cancel, uninstall, home-screen shortcuts
- [x] Fast installation: only the imported app is registered
- [x] iOS downloaded from Apple's server by the app: no computer needed
- [x] iOS's permission questions as Android dialogs
- [ ] Camera: it starts, but no picture has been checked yet
- [ ] First release APK

Tested on:

| Phone | Chip | Notes |
| --- | --- | --- |
| Poco X3 NFC (Android 12, Linux 4.14) | Snapdragon 732G, Adreno 618 | main test phone: ipa-board, lazy store, installer |
| Galaxy S23 Ultra (Android 17) | Snapdragon 8 Gen 2 | iOS from Apple's server, ipa-board, installer |

## Structure

```
upstream/idroid/    iDroid v0.11.0, untouched (git submodule)
overlay/            IpaEngine's files, laid over iDroid at build time (overlay.lock pins what they replace)
  app/              the Android app: app list, installer, settings, lazy store client
  kernel/           ikernel: faults and reads that wait for the lazy store
  guest/board/      ipa-board, the system app in SpringBoard's place
  guest/applaunch/  ipa-launch, the fallback for a build without ipa-board
  guest/installer/  ipa-register, which registers one app after an import
  tools/fwprep/     firmware preparation: the store, IPSW ranges, Siri and app-mode jobs
tools/              build (overlay/, apk-builder/), slim iOS (slim/), measurements (measure/), phone/, brand/
docs/               design notes
```

Every file is described in [docs/structure.md](docs/structure.md).

## Building

In Git Bash, with Docker:

```
git clone https://github.com/Ma7moud3ly/IpaEngine.git
cd IpaEngine
git submodule update --init
docker build -t ipa-apk-builder tools/apk-builder
sh tools/overlay/prebuilt.sh path/to/iDroid-v0.11.0.apk
sh tools/overlay/build.sh
```

`prebuilt.sh` takes the Mac-built and GPU parts from the APK of the pinned iDroid release, which you download from
iDroid's GitHub releases page. `build.sh` builds `out/ipa-engine.apk`. Install it, open
it and tap **Download iOS**.

## Documentation

| Document | What it covers |
| --- | --- |
| [docs/structure.md](docs/structure.md) | every folder and file, and where to change what |
| [docs/optimizations.md](docs/optimizations.md) | what is smaller and faster than iDroid, how, and by how much |
| [docs/building.md](docs/building.md) | building the APK, app mode, `fwprep ranges` |
| [docs/slim-ios.md](docs/slim-ios.md) | for developers: making a slim iOS on your computer and putting it on the phone |
| [docs/overlay.md](docs/overlay.md) | how the overlay sits on iDroid, every override, moving to a new iDroid release |
| [docs/lazy-store.md](docs/lazy-store.md) | fetching iOS on first use: faults, reads, the store, profiles |
| [docs/ipa-board.md](docs/ipa-board.md) | the system app in SpringBoard's place |
| [docs/fast-launch.md](docs/fast-launch.md) | measuring and cutting the time until the app starts |

## Credits and license

IpaEngine is based on [iDroid](https://github.com/tiann/iDroid) by tiann and contributors, and like iDroid it is free
software under the GNU GPL, version 3 or later ([LICENSE](LICENSE)). It is not made or endorsed by the
iDroid project, Apple or Google.

The logo's Android robot is reproduced or modified from work created and shared by Google and used according to terms
described in the [Creative Commons 3.0 Attribution License](https://creativecommons.org/licenses/by/3.0/).

IpaEngine contains no Apple software. iOS, iPhone and TestFlight are trademarks of Apple Inc.; Android is a trademark of
Google LLC.
