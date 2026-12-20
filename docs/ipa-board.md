# ipa-board: a system app of one scene

ipa-board takes SpringBoard's place in app mode. It is iOS's system app (the process
backboardd and FrontBoard work with), launches the one app `/private/var/idroid/app-mode`
names, and shows its scene full screen. There is no Home Screen, Lock Screen, wallpaper,
widgets, notifications, Control Center or Siri.

## Why

In app mode SpringBoard starts at 4.7 s and opens the app at 54.7 s, because it builds its
Home Screen before it handles the open (`tools/measure/timeline-1.md`). ClarityBoard, Apple's
other shell, takes as long and then shows nothing. The app needs 1.4 s from its start to its
first picture.

## What a system app does

From ClarityBoard's imports (it is a system app that is not SpringBoard), in FrontBoard
(`FB`), FrontBoardServices (`FBS`), RunningBoardServices (`RBS`), UIKit and BackBoardServices
(`BKS`):

| Part | Classes and methods |
|---|---|
| Start | `UIApplicationMain` with a `UIApplication` subclass; its job's `UIApplicationInitializationContextFactoryClass` names the class UIKit asks for the system app's own initialization context |
| Display | `FBDisplayManager` `mainConfiguration` (an `FBSDisplayConfiguration`) |
| Launch | `RBSProcessIdentity` `identityForEmbeddedApplicationIdentifier:`; `FBApplicationProcessLaunchTransaction` `initWithProcessIdentity:executionContextProvider:` with an `FBMutableProcessExecutionContext`; `FBProcessManager` |
| Scene | `FBSceneWorkspace` `createScene:` (a block that sets `setIdentifier:`, `setClientIdentity:` from `FBSSceneClientIdentity identityForProcessIdentity:`, `setSpecification:` with `UIApplicationSceneSpecification`, and `configureParameters:` with `UIMutableApplicationSceneSettings`: display configuration, frame, foreground, level, orientation) |
| Showing it | the scene's presenter: `createPresenterWithIdentifier:`, its `presentationView` in a `UIWindow`, `activate` |
| Open requests | `FBSystemService` with a delegate: `canHandleOpenApplicationRequests`, `handleOpenApplicationRequest:withResult:` (how `LSApplicationWorkspace openApplicationWithBundleID:` arrives) |
| App start-up | apps ask the system app for their `UISApplicationInitializationContext` (`applicationInitializationContextForClient:`) |
| Touches | `BKSHIDEventDeliveryManager`, deferring rules to the app's scene |

## Its job

`fwprep job` writes it in app mode in place of `com.apple.SpringBoard`, with SpringBoard's
`MachServices` that apps and daemons reach (`PurpleSystemAppPort`,
`com.apple.frontboard.systemappservices`, `com.apple.frontboard.workspace`,
`com.apple.UIKit.statusbarserver`, `com.apple.springboard.services` and
`com.apple.springboard.backgroundappservices`). A service ipa-board does not answer fails at
once instead of waiting. ipa-launch is no longer needed: ipa-board launches the app itself and
again when it ends.

In app mode the Android app keeps Android's status and navigation bars, and iOS's screen is the
space between them: `Device.phoneDisplay` takes the bars and the camera cutout off the long side
(down to 16:9, which ikernel's `--phone-display` accepts), so the app is not drawn under them.
On the Poco that is 1170x2454@3.

## How it is built

As ipa-launch (`guest/applaunch`): C without the iOS SDK, linking libSystem, reaching
Foundation, UIKit, FrontBoard and the Objective-C runtime through `dlopen` and `dlsym`;
classes made at run time with `objc_allocateClassPair`; blocks with clang's `-fblocks`.
Method signatures come from the cache's Objective-C metadata (a class dump of the frameworks
above).

## Milestones

1. **System app.** ipa-board starts in SpringBoard's job, backboardd takes it as the system
   app, and it shows one color full screen. Measure when that color shows.
2. **The app's scene.** It launches the app and shows its scene; touches reach it.
3. **Open requests and relaunch.** Opening the app again, and launching it again when it ends.
4. **Services.** What apps reach on SpringBoard (status bar, background app services) answers
   or fails at once; measure the app's start against `timeline-1.md`.
5. **Fewer daemons.** With SpringBoard gone, the jobs only it reached are turned off (the
   closure from `tools/measure/timeline.py`).

## Status

Milestones 1 and 2 work on the Poco X3 NFC (warm start, the job list edited by hand).
`overlay/guest/board/ipa-board.c` and its `Info.plist` are installed as
`/System/Library/CoreServices/IPABoard.app`; SpringBoard's job runs it, with only
`PurpleSystemAppPort`, `com.apple.frontboard.systemappservices`,
`com.apple.frontboard.workspace`, `com.apple.UIKit.statusbarserver` and
`com.apple.UIKit.KeyboardManagement.hosted` left in its `MachServices`, and the ipa-launch job
removed. `scripts/build-board.sh` builds it; for now it is signed with SpringBoard's own
entitlements (`ENTITLEMENTS=`), which stay out of the repository: they are kept in
`artifacts/springboard-ent.plist`, which `stage.sh` puts in the tree's `build/`. After
`tools/overlay/build.sh`, from `out/tree` (PowerShell):

```
docker run --rm -v "${PWD}:/work" -w /work -e ENTITLEMENTS=build/springboard-ent.plist -e ANDROID_NDK=/opt/android-sdk/ndk/29.0.14206865 ipa-apk-builder sh scripts/build-board.sh
```

| Point | SpringBoard | ipa-board |
|---|---|---|
| The app starts | 54.7 s | 20.5 s |
| The app's first picture | 56.1 s | 24.9 s |

What it takes:

- `Info.plist`: SpringBoard's bundle ID, `IPABoard` as principal class and
  initialization context factory, no `FBDisplayManagerTransformer` (FrontBoard asserts the
  class is there), and `BSServiceDomains` with FrontBoard's system services and workspace
  `dev.ipa.board` (FrontBoard asserts a `com.apple.frontboard.system-service` domain).
- `+_newApplicationInitializationContext` on the class: UIKit asks the factory for it.
- `BKSDisplaySetSecureMode(NO)` and `-[FBSystemShell readyForInteraction]`: backboardd then
  takes the Apple logo away.
- The scene is shown by `UIRootWindowScenePresentationBinder` (`addScene:`). A plain
  `UIWindow` of the system app's never reaches the display: backboardd's spinner underlay
  stays.
- `notify_post("com.apple.springboard.finishedstartup")`: the Android app waits for it.

Next: milestone 3, then a `fwprep job` change that writes the job in app mode.
