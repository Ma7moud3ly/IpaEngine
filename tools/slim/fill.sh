#!/bin/sh
# Copies files whole from the full root's archive into IPA Runtime's slim root on the
# connected phone: for a file iOS needs that the slim root has as a hole.
#   tools/slim/fill.sh SYSTEM.tar /usr/libexec/lockdownd ...   (paths as iOS sees them)
set -e
export MSYS_NO_PATHCONV=1
PKG=ma7moud3ly.ipa.runtime
TAR=$1
shift
[ -f "$TAR" ] && [ $# -gt 0 ] || { echo "usage: fill.sh SYSTEM.tar PATH..." >&2; exit 2; }
T=$(mktemp -d)
for p in "$@"; do
  f=root/${p#/}
  tar xf "$TAR" -C "$T" "$f"
  [ -L "$T/$f" ] && { echo "fill: $p is a link to $(readlink "$T/$f"): give that path" >&2; continue; }
  W=$T/$f
  command -v cygpath >/dev/null && W=$(cygpath -m "$W")
  adb push -q "$W" /data/local/tmp/ipa-fill >/dev/null
  adb shell "run-as $PKG sh -c 'cat /data/local/tmp/ipa-fill > \"files/$f\"'"
  echo "fill: $p ($(stat -c %s "$T/$f") bytes)"
done
adb shell rm -f /data/local/tmp/ipa-fill
rm -rf "$T"
