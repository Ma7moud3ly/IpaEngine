# ipa-board: a system app of one scene

ipa-board takes SpringBoard's place in app mode. It is iOS's system app (the process
backboardd and FrontBoard work with), launches the one app `/private/var/idroid/app-mode`
names, and shows its scene full screen. There is no Home Screen, Lock Screen, wallpaper,
widgets, notifications, Control Center or Siri.

When app-mode holds `-` (no app imported yet), ipa-board starts and opens nothing, so iOS
can install the first IPA.

When `/private/var/idroid/ls-rebuild` exists (the Android app writes it after an uninstall),
ipa-board rebuilds Launch Services' database on a thread, which drops the deleted app, then
deletes the file. On the Poco this takes about 75 s and runs while the app is open.

ipa-board reads the FIFO `/private/var/idroid/app-open`. At a byte it reads app-mode again; if
that names another app, it ends the one that runs (`FBApplicationProcess killForReason:`),
waits up to 3 s for it to be gone, and launches the other with a new scene. iOS keeps running.

The byte `B` in that FIFO is Android's back; see [Back](#back). The bytes `1` to `4` say how the
phone is held; see [Turning](#turning).

When the app ends by itself, ipa-board launches it again after 1 s, with a new scene. After 5 runs in a
row that each ended within 60 s, or never drew, it stops trying. `/private/var/tmp/ipa-board.log` has
each end with FrontBoard's reason.

An app has 3 minutes (`kLaunchS`) to draw its first picture, because iOS's files it needs may still be
downloading; then FrontBoard ends it. iOS's own limit is 10 to 20 s. ipa-board sets it with a
watchdog policy of its own (`IPABoardWatchdog`, `FBProcessManager setDefaultWatchdogPolicy:`), which
answers with iOS's policy for every other process and once the app has drawn.

ipa-board posts `com.apple.springboard.finishedstartup`, which takes the Android app's start
screen away, when the app's scene has content (`FBScene contentState`), 190 s after the app's
launch if it has none by then, or when it stops trying. It posts it once for each app opened.

## Questions

iOS asks whether an app may use the camera, the microphone, the photos or the location with an
alert that SpringBoard shows. ipa-board receives it and the Android app shows it:

1. ipa-board takes the Mach service `com.apple.SBUserNotification` and writes the alert's texts
   to `/private/var/idroid/ask-N` (N from 0 to 7).
2. `AskDialog.java` shows them as an Android dialog while IpaEngine is on the screen, writes the
   button to `answer-N` (0 default, 1 alternate, 2 other, 3 none) and the byte `A` to `app-open`.
3. ipa-board sends the button to the daemon that asked, and deletes both files.

Back on an alert with one button presses it. On any other it opens IpaEngine's home without an
answer, and the alert shows again when an app is opened.

The dialog also goes away when iOS takes the alert back or its time is over. Only the texts and up
to three buttons are shown: no pictures, maps or text fields.

### Notifications

Whether an app may send notifications is not such an alert. `usernotificationsd` passes the app's
request to SpringBoard (`com.apple.usernotifications.usernotificationservice`), which asks and keeps
the answer. Without SpringBoard the app gets an error, and an app that waits for an answer stays on
that screen. So `ipa-back.dylib` answers in the app's own process
(`requestNotifications` in `guest/board/ipa-back.c`):

- `requestAuthorizationWithOptions:completionHandler:` shows an alert in the app, once. Back is
  Don't Allow. A request with the provisional option is allowed without a question.
- `getNotificationSettingsWithCompletionHandler:` gives settings that match the answer.
- The app's own defaults keep a yes. A no is kept until the app ends: there is no Settings app to
  change it in.

It is the question only. The app's notifications are not shown, and push does not work.

iOS's own notification server (`BBServer` and `UNSUserNotificationServer`) can also run in ipa-board,
with `usernotificationsd` as one more process:
[pull request 12](https://github.com/Ma7moud3ly/IpaEngine/pull/12) has the code.

## Turning

An app is shown in the orientations it supports. The app turns its own picture inside a scene that
stays portrait, as on an iPhone, and Android's window turns with it:

1. ipa-board writes the orientations the app can be shown in to `/private/var/idroid/app-turns`: a
   number with the bit `1 << n` for each (1 portrait, 2 upside down, 3 and 4 landscape). They are
   those of its `Info.plist` until `ipa-back.dylib`, in the app's own process, says which its front
   screen supports (the state of the notification `ma7moud3ly.ipaengine.turns`), and are written
   again when that changes.
2. `AppTurn.java` turns the window and writes `1` to `4` to `app-open`: how the phone is held then.
3. ipa-board gives that to the scene (`setDeviceOrientation:`), and the app turns.

| The app supports | Android's window |
|---|---|
| Portrait | stays portrait |
| Landscape | stays landscape, either way round if the app allows both |
| Both | turns with the phone; stays as it is when Android's rotation is locked |

While the window is landscape, Android's status bar is hidden; a swipe from the top edge shows it.

## Links

A link the app opens outside itself, such as a film's page or a phone number, is opened by Android:
in the site's Android app if there is one, or in the browser. iOS here has no Safari, Phone or Mail,
and the app got an error (`LSApplicationWorkspaceErrorDomain` 115).

1. `ipa-back.dylib` takes `openURL:` and `openURL:options:completionHandler:` in the app
   (`openLink`), and writes the link to `/private/var/idroid/open-link`.
2. `AppLink.java` reads it while the app is on the screen, deletes the file, and opens the link.

Only `http`, `https`, `mailto`, `tel` and `sms` links. `canOpenURL:` says yes to them. Another iOS
app's own scheme stays iOS's, and fails as before.

## Clipboard

Android and the iOS app share plain text, up to 100,000 characters.

- **Android to iOS:** when the app comes on the screen, `AppClipboard.java` writes Android's text to
  `/private/var/idroid/clip-in` and the byte `C` to `app-open`. ipa-board tells the app (the notification
  `ma7moud3ly.ipaengine.clip`), and `ipa-back.dylib` puts the text on iOS's clipboard (`takeClip`).
- **iOS to Android:** when the app copies text, `ipa-back.dylib` writes it to `clip-out` (`copied`), and
  `AppClipboard.java` puts it on Android's clipboard, unless that has something newer.

Both files start with a line with the app's bundle ID, and are deleted once read. iOS lets an app read only
the text it put on the clipboard itself, so each app that comes on the screen gets Android's text again, and
can paste it without iOS's paste question. After an app copies something else, such as a picture, `clip-out`
has no text, and Android's older text stays out of iOS.

## Photos and files

Where an app shows iOS's picker, Android's opens instead:

| The app shows | Android opens |
|---|---|
| `PHPickerViewController`, or `UIImagePickerController` for the library | the photo picker; before Android 13, the file picker |
| `UIDocumentPickerViewController`, to open | the file picker |
| `UIDocumentPickerViewController`, to save | "Save as"; for several files, the choice of a folder |

1. The app's picker comes on screen unseen. `ipa-back.dylib` (`pickerAppeared`) writes a request to
   `/private/var/idroid/pick`: a number, what is asked for, how many at most, and the types.
2. `AppPicker.java` opens Android's picker, copies what the user picks into `picked/`, and writes
   the paths to `pick-answer`.
3. `ipa-back.dylib` moves the copies into the app's `tmp` and gives them to the app through the
   picker's delegate. Closing Android's picker counts as a cancel.

The app gets only what the user picks, and Android asks for no permission. Photos in `tmp` are deleted when the app
starts again; files stay.

- Image, video, audio and PDF types limit what Android shows. With any other type, all files can be picked.
- `allowsEditing` gives the picture as it is, not cropped.
- A picked photo has no `assetIdentifier`.
- Left to iOS: the camera, a picker for folders, and an app's own view of the photo library, which is empty.

## Camera

ipa-board puts the app into the main display's layout (`FBMainDisplayLayoutPublisher addElement:`).
cameracaptured gives the camera only to an app that is in it, and stops the session of any other as
one in the background. On the Galaxy S23 Ultra a camera app starts its camera; a picture is not
checked yet.

## Back

In app mode, a back from either edge or the back button goes to the iOS app first:

1. `AppBack.java` writes `B` into `app-open` and waits for the answer in the FIFO
   `/private/var/idroid/app-back`.
2. ipa-board posts the notification `ma7moud3ly.ipaengine.back`.
3. `ipa-back.dylib`, which ikernel inserts into the app's own process, goes back one step and
   posts the answer. If none comes in 1.2 s, ipa-board answers `N`.

| Answer | Meaning | Android |
|---|---|---|
| `D` | The app went back | does nothing |
| `S` | The app takes iOS's back swipe | swipes in from the left edge |
| `N` | The app shows its first screen, or did not answer | opens IpaEngine's app list |

A step is the first of these that applies:

- close the keyboard;
- press an alert's Cancel button (an alert without one stays);
- go back a page in a web view that allows back swipes;
- Flutter: `popRoute`; the app calls `SystemNavigator.pop` when it has no route to pop;
- Compose Multiplatform: its back gesture, while the app handles back (`S`);
- end a search, or pop a navigation controller (UIKit and SwiftUI);
- dismiss a sheet or a full-screen view, unless the app does not allow it;
- go back a page in any other web view.

Two backs within 0.8 s open IpaEngine's app list from any screen (`backInApp` in
`MainActivity.java`): some apps take every back and stay where they are. The app keeps running.

A back that reaches a busy app more than 1 s late is dropped. On IpaEngine's app list, back leaves
IpaEngine.

Screens an app draws with its own navigation, such as a JavaScript one, count as the first
screen.

## Colour in Flutter apps

`ipa-back.dylib` answers `false` when Flutter asks for `FLTEnableWideGamut` and the app's
`Info.plist` does not set it. Flutter then draws in 8-bit colour, as iOS's screen here does. An
app that sets the key keeps its own choice.

How it works and what it gives: [optimizations.md](optimizations.md#6-faster-graphics-in-flutter-apps).

## Keyboard

The app draws iOS's on-screen keyboard in its own process, once UIKit's keyboard arbiter says the
app has the keyboard's focus. The arbiter runs in `/Applications/InputUI.app`. `kbd`
(`com.apple.TextInput.kbd`) has the keyboard's words and settings; iOS starts it when one of them asks.

- `startKeyboard` runs once at ipa-board's start. It sends orientation and system events to
  ipa-board and the other keys to the keyboard's focus
  (`BKSHIDEventDeliveryManager dispatchDiscreteEventsForReason:withRules:`), and starts InputUI
  through `_UIKeyboardArbiterHost launchAdvisorWithOmniscientDelegate:sceneDelegate:`.
- `updateFocus` runs when the scene's process connects or its content changes. Once the scene has
  content, it makes a deferring rule to the app's pid and the token of the scene's name
  (`identityToken stringRepresentation`), and selects it with
  `changeSelectionPath:target:basis:ignoreModalities:`. The arbiter finds the app by that name.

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

`fwprep job` writes it in app mode in place of `com.apple.SpringBoard`, with the `MachServices`
that ipa-board answers (`ipaBoardServices` in `board.go`; listed under [Status](#status)). Any other
of SpringBoard's services fails at once instead of waiting. ipa-launch is no longer needed: ipa-board launches the app itself and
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

Milestones 1, 2 and 5 are done, and 3 but for open requests from other apps. It runs on the Poco X3 NFC
and the Galaxy S23 Ultra. `tools/overlay/build.sh` builds
`overlay/guest/board/ipa-board.c` and its `Info.plist` into `IPABoard.app`
(`scripts/build-board.sh`), signed with `overlay/guest/board/entitlements.plist`, and the APK
carries it. On a phone the app installs it as `/System/Library/CoreServices/IPABoard.app`. In
app mode, `fwprep job` (`overlay/tools/fwprep/board.go`, `launchd.go`):

- points SpringBoard's job at ipa-board, with only `PurpleSystemAppPort`,
  `com.apple.frontboard.systemappservices`, `com.apple.frontboard.workspace`,
  `com.apple.UIKit.statusbarserver`, `com.apple.UIKit.KeyboardManagement.hosted` and
  `com.apple.SBUserNotification` left in its `MachServices`, and the names in `ipaBoardHeld` added:
  services that are off. `answerAs` answers each request to `com.apple.geod` (`locationd` waits for it) and
  to `com.apple.coremedia.endpointmanager.xpc`, `airplayd`'s (`audiomxd` waits for it when an app stops
  looking for speakers), with an empty dictionary; requests to the others stay unread;
- removes the ipa-launch job;
- renames `AXSpringBoardServerInstance.framework` to `….ipa-board-off`. Accessibility loads it
  into the system app when the app comes to the foreground, and it links SpringBoardUI, which
  throws in a process with SpringBoard's bundle ID. With app mode off, the job renames it back
  and SpringBoard runs again.

`ENTITLEMENTS=path/to/plist tools/overlay/build.sh` signs ipa-board with another list.

| Point | SpringBoard | ipa-board |
|---|---|---|
| The app starts | 54.7 s | 20.5 s |
| The app's first picture | 56.1 s | 24.9 s |

Both on the Poco. On the Galaxy S23 Ultra the first picture comes 4.8 s after iOS starts.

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

Milestone 3's relaunch works on the Poco: an `FBProcessManager` observer
(`processManager:didRemoveProcess:`) tells that the app ended, and a killed app was asked to
the foreground again 1.1 s later and took touches.

Switching to another app through `app-open` works on the Poco: the other app is usually on
the screen 2 to 3 s after the tap (about 50 s when iOS restarted), and takes touches. Some starts
take 7 s or more, mostly soon after iOS has started.

iOS's on-screen keyboard works on the Poco: typing, suggestions and autocorrect. The first time it
opens after iOS starts, keys can take several seconds to show, and a back in that time opens
IpaEngine's app list.

Next: milestone 3's open requests.
