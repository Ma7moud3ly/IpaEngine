#!/bin/sh
# Installs a slim iOS root (slim pack) into IpaEngine (ma7moud3ly.ipaengine) on the connected
# phone: unpacks it into the app's data, rewrites the dyld cache for this phone's processor
# (fwprep cache -cpu-only) and makes a new Data volume (fwprep data).
#   tools/slim/install-slim.sh SLIM.tar
# For a root whose missing parts are fetched (docs/lazy-store.md), STORE is the store's source,
# slim serve on this computer: STORE=http://127.0.0.1:47124 tools/slim/install-slim.sh BOOT.tar.
# The phone reaches it through adb reverse; files/store.source makes the app start the store.
# PROFILE (default recipes/boot.profile, from slim profile) becomes files/store.prefetch: the
# store then fetches those ranges ahead of iOS at the first boot. PROFILE=none leaves it out.
set -e
export MSYS_NO_PATHCONV=1  # Git Bash on Windows: keep /data/... paths as they are
PKG=ma7moud3ly.ipaengine
HERE=$(cd "$(dirname "$0")" && pwd)
BIN=$HERE/slim
SEND=$HERE/slim.exe; [ -f "$SEND" ] || SEND=$HERE/slim-host  # this computer's build of slim
PORT=47123
TAR=$1
command -v cygpath >/dev/null && { BIN=$(cygpath -m "$BIN"); [ -n "$TAR" ] && TAR=$(cygpath -m "$TAR"); }
[ -f "$TAR" ] || { echo "usage: install-slim.sh SLIM.tar" >&2; exit 2; }
[ -f "$BIN" ] || { echo "install-slim: build tools/slim/slim (linux/arm64) first" >&2; exit 1; }
DYLD=root/private/preboot/Cryptexes/OS/System/Library/Caches/com.apple.dyld

APK=$(adb shell pm path $PKG | tr -d '\r' | sed -n 's/^package://p' | head -1)
[ -n "$APK" ] || { echo "install-slim: install IpaEngine ($PKG) first" >&2; exit 1; }
LIB=${APK%/base.apk}/lib/arm64
if adb shell run-as $PKG test -e files/root/sbin/launchd; then
  echo "install-slim: $PKG already has iOS: nothing to do" >&2
  exit 0
fi
# An unfinished root from an earlier run goes first.
adb shell am force-stop $PKG
adb shell run-as $PKG sh -c "'rm -rf files/root files/root.new && mkdir -p files'"
NEED=$(( $(stat -c %s "$TAR") / 1048576 + 2500 ))
FREE=$(( $(adb shell df -k /data | tail -1 | awk '{print $4}') / 1024 ))
echo "install-slim: about ${NEED} MB needed, ${FREE} MB free"
[ "$FREE" -gt "$NEED" ] || { echo "install-slim: not enough space" >&2; exit 1; }

adb push -q "$BIN" /data/local/tmp/ipa-slim >/dev/null
adb shell "run-as $PKG sh -c 'cp /data/local/tmp/ipa-slim files/ipa-slim && chmod 755 files/ipa-slim'"
adb shell rm -f /data/local/tmp/ipa-slim

# Over adb forward to a local socket of the unpacker: adb's stdin can end before all of a
# large input arrives, and an app that was never opened may get no TCP.
echo "install-slim: unpacking (several minutes)"
LOG=$(mktemp)
adb shell run-as $PKG files/ipa-slim unpack -C files -listen @ipa-slim < /dev/null > "$LOG" 2>&1 &
UNPACK=$!
until grep -q listening "$LOG"; do
  kill -0 $UNPACK 2>/dev/null || { cat "$LOG" >&2; exit 1; }
  sleep 1
done
adb forward tcp:$PORT localabstract:ipa-slim >/dev/null
"$SEND" send -to 127.0.0.1:$PORT "$TAR" || { cat "$LOG" >&2; exit 1; }
wait $UNPACK
adb forward --remove tcp:$PORT
rm -f "$LOG"
adb shell run-as $PKG test -e files/root/sbin/launchd || { echo "install-slim: the unpack failed" >&2; exit 1; }
if [ -z "$STORE" ] && adb shell run-as $PKG test -e files/root.names.gz; then
  echo "install-slim: this package needs the store: run again with STORE=http://127.0.0.1:47124" >&2
  adb shell run-as $PKG rm -rf files/root files/root.new files/root.names.gz
  exit 1
fi

echo "install-slim: rewriting the dyld cache for this processor"
adb shell "run-as $PKG $LIB/libfwprep.so cache -cpu-only files/$DYLD"
if [ -n "$STORE" ]; then
  PORT_STORE=${STORE##*:}
  adb reverse tcp:$PORT_STORE tcp:$PORT_STORE >/dev/null
  # A new install is idle, and an idle app has no network: not even the store's adb reverse.
  adb shell am set-inactive $PKG false
  adb shell "run-as $PKG sh -c 'echo $STORE > files/store.source'"
  # A store of its own for the Data volume: newfs_apfs's libraries are fetched too.
  adb shell "run-as $PKG sh -c 'cd files && exec $LIB/libfwprep.so store -root \$PWD/root -source $STORE'" > store-install.log 2>&1 &
  STORE_PID=$!
  until adb shell run-as $PKG test -S files/store.sock; do
    kill -0 $STORE_PID 2>/dev/null || { cat store-install.log >&2; exit 1; }
    sleep 1
  done
fi
echo "install-slim: making the Data volume"
adb shell "run-as $PKG sh -c 'cd files && $LIB/libfwprep.so data -root \$PWD/root -ikernel $LIB/libikernel.so'"
if [ -n "$STORE" ]; then
  kill $STORE_PID 2>/dev/null
  adb shell "run-as $PKG pkill -f 'libfwprep.so store'" 2>/dev/null
  adb shell run-as $PKG rm -f files/store.sock files/store.prefetch files/store.prefetch.done
  PROFILE=${PROFILE:-$HERE/recipes/boot.profile}
  if [ "$PROFILE" != none ] && [ -f "$PROFILE" ]; then
    command -v cygpath >/dev/null && PROFILE=$(cygpath -m "$PROFILE")
    adb push -q "$PROFILE" /data/local/tmp/ipa-prefetch >/dev/null
    adb shell "run-as $PKG cp /data/local/tmp/ipa-prefetch files/store.prefetch"
    adb shell rm -f /data/local/tmp/ipa-prefetch
  fi
fi
# Folders of the Data volume that restore makes and fwprep data does not: securityd cannot
# make its keychain without Keychains.
adb shell run-as $PKG sh -c "'mkdir -p files/root/private/var/Keychains && chmod 755 files/root/private/var/Keychains'"
adb shell run-as $PKG touch files/root/.system-volume files/root/private/var/.data-volume
adb shell run-as $PKG rm -f files/ipa-slim
adb shell df -h /data | tail -1
echo "install-slim: done: open IpaEngine"
