#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later

# Copies iOS from an installed iDroid (dev.idroid.panel) into IPA Runtime (ma7moud3ly.ipa.runtime)
# on the connected phone, without downloading it again. The System volume and the OS cryptex
# (about 21 GB) go from one app's data to the other's in a pipe on the phone; the Data volume
# (private/var) is made new by IPA Runtime's own fwprep, as a firmware install makes it.
# Both apps must be installed and debuggable (run-as). Needs about 25 GB free on the phone.
#   tools/phone/import-idroid-firmware.sh
set -e
export MSYS_NO_PATHCONV=1  # Git Bash on Windows: keep /data/... paths as they are
FROM=dev.idroid.panel
TO=ma7moud3ly.ipa.runtime
HOME_TO=/data/user/0/$TO/files

APK=$(adb shell pm path $TO | tr -d '\r' | sed -n 's/^package://p' | head -1)
[ -n "$APK" ] || { echo "import: install IPA Runtime ($TO) first" >&2; exit 1; }
LIB=${APK%/base.apk}/lib/arm64
adb shell run-as $FROM test -e files/root/sbin/launchd ||
  { echo "import: $FROM has no iOS installed (or is not debuggable)" >&2; exit 1; }
if adb shell run-as $TO test -e files/root/sbin/launchd; then
  echo "import: $TO already has iOS: nothing to do" >&2
  exit 0
fi

adb shell am force-stop $FROM
adb shell am force-stop $TO
adb shell run-as $TO sh -c "'rm -rf files/root && mkdir -p files'"

echo "import: copying the System volume and the OS cryptex (several minutes)"
adb shell "run-as $FROM tar cf - -C files --exclude root/private/var --exclude root/private/xarts root | run-as $TO tar xf - -C files"
adb shell run-as $TO test -e files/root/sbin/launchd || { echo "import: the copy failed" >&2; exit 1; }

echo "import: making the Data volume"
adb shell run-as $TO sh -c "'cd files && $LIB/libfwprep.so data -root $HOME_TO/root -ikernel $LIB/libikernel.so'"
adb shell run-as $TO touch files/root/.system-volume files/root/private/var/.data-volume

echo "import: done: open IPA Runtime"
