#!/bin/sh
# Page-cache use of the iOS root on the phone (PKG: the app, ma7moud3ly.ipa.runtime by default).
#   tools/measure/pages.sh LABEL         one snapshot     -> tools/measure/pages-LABEL.json
#   tools/measure/pages.sh watch LABEL   samples until "pages.sh stop" (at most 15 min)
#   tools/measure/pages.sh stop          ends the watch; it then writes pages-LABEL.json
#   tools/measure/pages.sh clean         removes the tool and its files from the phone
set -e
export MSYS_NO_PATHCONV=1
PKG=${PKG:-ma7moud3ly.ipa.runtime}
HERE=$(cd "$(dirname "$0")" && pwd)
BIN=$HERE/pages/pages
command -v cygpath >/dev/null && BIN=$(cygpath -m "$BIN")  # Git Bash: a Windows path for adb

case "$1" in
clean) adb shell run-as $PKG rm -f files/ipa-pages files/ipa-pages.json files/ipa-pages.stop; exit 0 ;;
stop) adb shell run-as $PKG touch files/ipa-pages.stop; exit 0 ;;
watch) LABEL=$2; ARGS="-watch 15m -stop ipa-pages.stop" ;;
*) LABEL=$1; ARGS= ;;
esac
[ -n "$LABEL" ] || { echo "usage: pages.sh LABEL | watch LABEL | stop | clean" >&2; exit 2; }
adb push -q "$BIN" /data/local/tmp/ipa-pages >/dev/null
adb shell "run-as $PKG sh -c 'cp /data/local/tmp/ipa-pages files/ipa-pages && chmod 755 files/ipa-pages'"
adb shell rm -f /data/local/tmp/ipa-pages
adb shell "run-as $PKG sh -c 'cd files && ./ipa-pages $ARGS -o ipa-pages.json root'"
adb exec-out run-as $PKG cat files/ipa-pages.json > "$HERE/pages-$LABEL.json"
echo "wrote pages-$LABEL.json"
