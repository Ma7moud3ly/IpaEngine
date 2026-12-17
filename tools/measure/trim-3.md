# Trim 3 (2026-12-15)

Trims 1 and 2 again (iDroid had been restored), plus five on-demand daemons:

```
com.apple.OTATaskingAgent   com.apple.AppSSODaemon   com.apple.GSSCred
com.apple.captiveagent      com.apple.purplebuddy.budd
```

Then all widgets removed from the Home Screen and Today View in iOS (`IconState.plist`; backup in `SpringBoard.ipa-orig/`).

## Result

| | Trim 2 | Trim 3 | Trim 3, no widgets |
|---|---|---|---|
| Home Screen: processes | 145 | 147 | 144 |
| Home Screen: PSS | 2.40 GB | 2.56 GB | 2.42 GB |
| Idle CPU | low | 0.25 cores | low |

TestIosBuid works. The five daemons no longer start (about 20 MB).

Widgets differ from boot to boot by about 150 MB (News, Photos, Reminders, Siri actions), which hides small trims. Removing them from the Home Screen stops News; the Lock Screen and Photos widgets, chronod and WidgetRenderer still run.

## Where the 2.42 GB goes

| Group | PSS |
|---|---|
| SpringBoard, GPU host, backboardd, audio, launchd, app | 700 MB |
| Daemons iDroid re-enables at every boot (`launchdReenabledLabels`, `accountServiceLabels`) | 713 MB |
| Widgets and wallpapers | 250 MB |
| Everything else | 810 MB |

`disabled.plist` cannot cut the second and third groups: fwprep takes those labels out of it before every boot, and widgets are app extensions. Both need an app mode in the fork's fwprep.

## Files

- `trim3-disabled.plist`: the `disabled.plist` used (179 entries).
- `trim3-home.txt`, `trim3w-home.txt`: `pssKB swapKB pid name` at the Home Screen, with and without widgets.
