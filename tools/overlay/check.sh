#!/bin/sh
# check.sh: whether every override in overlay/ was made from the upstream version that
# upstream/idroid pins now (overlay.lock). An override made from another version would undo
# upstream's changes to that file: tools/overlay/sync.sh merges them in.
set -e
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
cd "$ROOT"
[ -f upstream/idroid/CMakeLists.txt ] || { echo "check.sh: no iDroid in upstream/idroid: run git submodule update --init" >&2; exit 1; }
pin=$(git -C upstream/idroid rev-parse HEAD)
stale=0
grep -v '^#' overlay.lock | while IFS="$(printf '\t')" read -r path blob; do
  [ "$path" = base ] && continue
  now=$(git -C upstream/idroid rev-parse "$pin:$path" 2>/dev/null || echo gone)
  if [ "$now" != "$blob" ]; then
    echo "check.sh: $path changed upstream since its override was made" >&2
    echo stale
  fi
done | grep -q stale && stale=1
if grep -rl '^<<<<<<< overlay' overlay >&2; then
  echo "check.sh: these overrides have merge conflicts left (sync.sh)" >&2
  exit 1
fi
if [ "$stale" = 1 ]; then
  echo "check.sh: run tools/overlay/sync.sh to merge upstream's changes into the overrides" >&2
  exit 1
fi
