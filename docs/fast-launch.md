# Fast launch: from OS emulator to IPA container

Goal: tapping an app opens it in seconds. iOS runs only what that app uses: no Home Screen, no
widgets, no system apps, no setup.

| Start | Now (Poco X3 NFC) | Target |
|---|---|---|
| Runtime already running | the app comes forward | under 1 s |
| Runtime stopped, root on the phone | the app is the 156th program iOS starts | under 15 s |
| First start after install | ~4 min (the lazy store's prefetch) | under 1 min |

## What a start does today

On a warm start in app mode, launchd starts 159 programs, and the app is number 156. Before it
come SpringBoard's Home Screen and its helpers (PosterBoard, WidgetRenderer, iconservicesagent,
Spotlight), the setup daemon `budd`, iCloud and account daemons (cloudd, akd, amsaccountsd),
Find My, Siri and intelligence daemons, media, location and telephony services. `ipa-launch`
starts at 10 s, then waits until SpringBoard and the app database are ready.

Most of these are jobs that launchd starts at boot or keeps alive, not on demand. Each one is a
process: ikernel's exec, dyld, the cache's faults, and its own start-up work, all competing for
the same cores as the app.

## The container

A container is the app plus the services it really reaches, started in the order it reaches
them. Everything else is off, or left to start on demand.

### 1. Measure (done)

- ikernel `--log time` (`kernel/timeline.h`): a millisecond line for each exec, exit, XPC
  message to launchd naming a service, first message from one process to another's service
  port (a port launchd handed to a job at check-in), and display swaps.
- `tools/measure/timeline.py LOG -app NAME [-o closure.json]`: when the system and the app
  came up, the programs started before the app, and the app's **service closure**.
- First result (`tools/measure/timeline-1.md`): the app starts at 54.7 s and shows its first
  picture 1.4 s later. The 50 s before are SpringBoard building its Home Screen before it
  handles the open that ipa-launch asked for at 6.3 s. The app talks to 9 services directly.

### 2. Keep it warm

The runtime keeps running in the background already ("iOS is running"). The per-app APK's
launcher then only brings the app forward: under 1 s on a second open. Android may kill it
under memory pressure; then it is a cold start.

### 3. Start only the closure (done: `ipaBoardJobs` in `overlay/tools/fwprep/board.go`)

`fwprep job` (the single source of truth for `launchd.plist`) gets a container profile: the
jobs in the app's closure keep their RunAtLoad and KeepAlive, every other boot job becomes
on-demand or disabled. Earlier trims removed 19 daemons from a list of known ones; a container
keeps a list of needed ones instead. A job the app reaches that is off shows in the lookup log,
and the profile adds it.

`ipa-launch` asks for the app as soon as the closure's jobs are up, not after the whole boot.

### 4. A Home Screen of one app

SpringBoard stays (it hosts the app's scene through FrontBoard), without its Home Screen:
no wallpaper posters, widgets, icon rendering, Spotlight, Dock or lock screen; setup (`budd`)
marked done in the Data volume. Most of these are defaults and feature flags SpringBoard reads
at start; the rest are jobs in step 3.

Later, a scene host of our own in place of SpringBoard: one process that gives the app its
scene, display and touches, and takes SpringBoard and its dependents out of the start. This is
the largest change and comes after the measurements show what SpringBoard still costs.

### 5. No system apps

The first start registers 49 system apps (installd, lsd, the data migrator). A container
registers the app alone: the Data volume is made with no system apps in the app database, and
their folders stay holes the store never fetches. This also takes most of the first start's
own work, after the prefetch.

### 6. Each process cheaper

With fewer processes this matters less, but a start still runs 20 or more:

- exec: the cache is reused (`shared cache reused`); measure what is left (seccomp set-up,
  arena attach, dyld's start).
- dyld: closures and prebuilt loaders kept valid (the store keeps file times; keep it so).
- faults: after the first start every piece is on the phone; a fault is a socket round trip
  to the store. Map whole present files without the store, and skip the store when a file has
  no holes left.

## Order

1. Measure (step 1): timeline and service closure of TestIosBuid.
2. Keep warm (step 2): the per-app APK's launcher.
3. Container profile (step 3) from the closure; `ipa-launch` waits only for the closure.
4. SpringBoard without its Home Screen; setup done (step 4).
5. No system apps (step 5).
6. Per-process costs (step 6).
7. A scene host of our own, if SpringBoard still costs seconds.

Each step is measured against step 1's timeline on the Poco and the S23 Ultra.
