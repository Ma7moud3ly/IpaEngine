# Trim 1 (2026-12-15)

Nine more daemons in the root's `private/var/db/com.apple.xpc.launchd/disabled.plist` (no rebuild; `fwprep job` keeps extra entries). The original is on the phone as `disabled.plist.ipa-orig`.

```
com.apple.cameracaptured        com.apple.intelligenceflowd     com.apple.atc
com.apple.itunescloudd          com.apple.safetyalertsd         com.apple.findmy.findmybeaconingd
com.apple.biomesyncd            com.apple.callhistoryd          com.apple.icloudmailagent
```

## Result

| | Baseline | Trim 1 |
|---|---|---|
| Home Screen: processes | 185 | 157 |
| Home Screen: PSS | 2.97 GB | 2.54 GB |
| Home Screen: swap | 0.27 GB | 5 MB |
| Boot CPU until settled | ~120 CPU-s | ~85 CPU-s |
| Boot settled | ~25 s | ~19 s |
| App open: PSS | 3.0 GB | 2.69 GB |
| TestIosBuid | 55 MB | 61 MB |

TestIosBuid opens and works.

Besides the nine, most widget extensions (Maps, Weather, Music, Screen Time, Stocks, Calendar, Tips), BackgroundShortcutRunner and their helper daemons did not start. Whether the trim causes this is not confirmed.

## Limits found

- `launchdCoreKeepLabels` holds about 200 MB; most RAM is on-demand daemons and widgets.
- fwprep's own notes: disabling `bluetoothd`, `wifid`, `WirelessRadioManager`, `PerfPowerServices`, `seld`, `aonsensed` breaks the Home Screen.
- `launchdReenabledLabels` (and `accountServiceLabels`) are taken out of `disabled.plist` before every boot. Disabling them needs a change in fwprep.

## Files

- `trim1-disabled.plist`: the `disabled.plist` used.
- `trim1-samples.txt`, `trim1-home.txt`, `trim1-app.txt`: as in `baseline.md`.
