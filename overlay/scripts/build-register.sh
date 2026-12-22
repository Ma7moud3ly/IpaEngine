#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later

# Builds build/guest-installer/ipa-register.dylib (guest/installer/ipa-register.c, arm64e, no
# iOS SDK), and links the installer beside it, idroid-installd, to it: weakly, so that the
# installer runs without the library too. Signs both ad hoc, the installer with
# guest/installer/entitlements.plist. The app puts them into the root's /usr/libexec at every
# boot (GuestFiles). Needs python3, clang (the NDK's), ld64.lld and rcodesign
# (tools/apk-builder), or Xcode on a Mac.
set -eu
cd "$(dirname "$0")/.."
O=build/guest-installer
NAME=/usr/libexec/ipa-register.dylib
SRC=guest/installer/ipa-register.c
ENT=guest/installer/entitlements.plist
if [ ! -f "$O/idroid-installd" ]; then
  echo "build-register.sh: no $O/idroid-installd"
  exit 0
fi
L="$O/ipa-register.new" I="$O/idroid-installd.new"
trap 'rm -f "$L" "$I" "$O/ipa-register.o"' EXIT
cp "$O/idroid-installd" "$I"
python3 scripts/macho-edit.py weak "$I" "$NAME"
if command -v xcrun >/dev/null 2>&1; then
  xcrun -sdk iphoneos clang -arch arm64e -miphoneos-version-min=17.0 -O2 -Wall -dynamiclib \
    -install_name "$NAME" "$SRC" -o "$L"
  codesign -f -s - -i ipa-register "$L"
  codesign -f -s - -i idroid-installd --entitlements "$ENT" "$I"
else
  CC=${CC:-$ANDROID_NDK/toolchains/llvm/prebuilt/linux-x86_64/bin/clang}
  LD=$(command -v ld64.lld || ls /usr/lib/llvm-*/bin/ld64.lld | tail -1)
  # iDroid runs iOS with pointer signing off, so plain arm64 code is right in an arm64e
  # process; the loader only wants the library marked arm64e.
  "$CC" -target arm64-apple-ios17.0 -O2 -Wall -fno-stack-protector -c "$SRC" -o "$O/ipa-register.o"
  "$LD" -dylib -arch arm64 -platform_version ios 17.0 27.0 -fixup_chains -install_name "$NAME" \
    -o "$L" "$O/ipa-register.o" guest/installer/libSystem.tbd
  python3 scripts/macho-edit.py arm64e "$L"
  rcodesign sign --binary-identifier ipa-register "$L"
  rcodesign sign --binary-identifier idroid-installd --entitlements-xml-path "$ENT" "$I"
fi
chmod 755 "$L" "$I"
mv "$L" "$O/ipa-register.dylib"
mv "$I" "$O/idroid-installd"
ls -l "$O/ipa-register.dylib" "$O/idroid-installd"
