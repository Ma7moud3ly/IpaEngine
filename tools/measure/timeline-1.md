# Timeline 1 (2026-12-18)

Poco X3 NFC, app mode (TestIosBuid), warm start (root on the phone), `ikernel.args` = `--log`,
`time` (one argument a line). `timeline-app.txt` and `closure-app.json` are this run's output of:

    python tools/measure/timeline.py ikernel.log -app TestIosBuid -o closure-app.json

## When

| Point | Seconds from ikernel's start |
|---|---|
| launchd | 0.01 |
| SpringBoard | 4.65 |
| ipa-launch (asks lsd to open the app) | 5.07 |
| backboardd | 5.20 |
| first picture (Home Screen) | 14.5 |
| **TestIosBuid starts** | **54.7** |
| it looks up the render server | 55.2 |
| first picture after that | 56.1 |

The app is up 1.4 s after it starts. The 50 s before it are SpringBoard's own start: it asks for
the open at 6.3 s, and SpringBoard launches the app only once it has set up its Home Screen,
widgets, posters, notifications, accounts, Siri suggestions and accessibility (its last lookups
before the app, from 52 to 54 s: Spotlight, mobile assets, accounts, posters, AXSpringBoardServer).

## Who the app talks to

The app sends to 9 services directly: logd, notifyd, cfprefsd, backboardd, SpringBoard,
runningboardd, InputUI, intelligencecontextd, lsd.

Following service ports from there gives 84 programs, because SpringBoard reaches almost every
daemon. 65 of the 147 programs started before the app are not reached at all (early boot tasks,
Find My, App Store, posters, widgets, budd, contacts, iconservicesagent, ...): see the end of
`timeline-app.txt`.

## What this means for the plan

- The wait is SpringBoard's start, not launchd's job count. A container start needs SpringBoard
  to launch the app before it builds its Home Screen, or a scene host that does not build one.
- The services SpringBoard reaches are a closure of SpringBoard, not of the app. The app's own
  closure (its 9 services and what they reach without SpringBoard) is the start set to aim for.
