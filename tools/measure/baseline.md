# Baseline (2026-12-15)

Stock iDroid, iOS 27.2.1, Galaxy S23 Ultra, clean boot (no `ikernel.args`).

## Boot

| Point | Time from kernel start |
|---|---|
| SpringBoard running | 3 s |
| Process count settled (~187) | 25 s |

## Memory (PSS, shared pages counted once)

| State | Processes | PSS | Swap |
|---|---|---|---|
| Home Screen, idle | 186 | 3.1 GB | 0.27 GB |
| TestIosBuid open | 185 | 3.0 GB | 0.26 GB |

Opening the app adds about 160 MB:

| Process | Home | App open |
|---|---|---|
| TestIosBuid | – | 55 MB |
| libgpuhost.so | 318 MB | 389 MB |
| backboardd | 63 MB | 83 MB |
| SpringBoard | 208 MB | 215 MB |
| splashboardd | – | 5 MB |

The total did not rise because background daemons shrank meanwhile.

## Files

- `sample.sh`: one sample of the app's processes: `time nproc rssKB pssKB swapPssKB cpuTicks springboard app`. Runs on the phone with `run-as dev.idroid.panel sh files/ipa-sample.sh`.
- `baseline-samples.txt`: samples during boot and app launch.
- `baseline-home.txt`, `baseline-app.txt`: per process `pssKB swapPssKB pid name`, sorted.
