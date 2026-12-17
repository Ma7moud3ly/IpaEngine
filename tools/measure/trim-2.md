# Trim 2 (2026-12-15)

Ten more daemons in `disabled.plist`, on top of trim 1:

```
com.apple.newsd            com.apple.calaccessd        com.apple.mobiletimerd
com.apple.pipelined        com.apple.symptomsd-diag    com.apple.mobilerepaird
com.apple.sosd             com.apple.navd              com.apple.maps.destinationd
com.apple.Maps.mapssyncd
```

`com.apple.geod` was in the batch too and was taken out again: without it `locationd` and `launchd` kept about 1.5 cores busy for as long as iOS ran (a lookup retry loop).

## Result

| | Baseline | Trim 1 | Trim 2 |
|---|---|---|---|
| Home Screen: processes | 185 | 157 | 145 |
| Home Screen: PSS | 2.97 GB | 2.54 GB | 2.40 GB |
| Home Screen: swap | 0.27 GB | 5 MB | 0 |
| App open: PSS | 3.0 GB | 2.69 GB | 2.50 GB |
| Idle CPU | low | low | low |

TestIosBuid opens and works.

The News widget (NewsToday2, NewsScoringService) no longer starts. `symptomsd-diag` (7 MB) still runs although disabled.

## Rule

Check idle CPU after each batch, not only RAM: a disabled service can leave a client retrying its lookup. `cpu.sh` prints `pid name cpuTicks` per process; run it twice 10 s apart and compare.

## Files

- `trim2-disabled.plist`: the `disabled.plist` used.
- `trim2-samples.txt`, `trim2-home.txt`, `trim2-app.txt`: as in `baseline.md`.
- `cpu.sh`: on the phone as `files/ipa-cpu.sh`.
