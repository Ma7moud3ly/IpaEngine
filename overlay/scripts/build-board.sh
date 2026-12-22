#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later

# Builds app mode's system app (guest/board, arm64, no iOS SDK) into the bundle
# build/guest-board/IPABoard.app (ipa-board and Info.plist), ipa-board ad hoc signed as
# com.apple.springboard with the entitlements in $ENTITLEMENTS (default
# guest/board/entitlements.plist). Needs clang (the NDK's), ld64.lld and rcodesign
# (tools/apk-builder), or Xcode on a Mac.
# Also builds build/guest-board/ipa-back.dylib (guest/board/ipa-back.c), which goes into the app
# itself: arm64 as apps are, ad hoc signed.
set -eu
cd "$(dirname "$0")/.."
O=build/guest-board
ENT=${ENTITLEMENTS:-guest/board/entitlements.plist}
mkdir -p "$O"
T="$O/ipa-board.new" B="$O/ipa-back.new"
BACK=/usr/libexec/ipa-back.dylib
rm -f "$T" "$B" "$O/ipa-board.o" "$O/ipa-back.o"
trap 'rm -f "$T" "$B" "$O/ipa-board.o" "$O/ipa-back.o"' EXIT
if command -v xcrun >/dev/null 2>&1; then
  xcrun -sdk iphoneos clang -arch arm64 -miphoneos-version-min=15.0 -O2 -Wall -fblocks guest/board/ipa-board.c -o "$T"
  codesign -f -s - -i com.apple.springboard --entitlements "$ENT" "$T"
  xcrun -sdk iphoneos clang -arch arm64 -miphoneos-version-min=15.0 -O2 -Wall -fblocks -dynamiclib \
    -install_name "$BACK" guest/board/ipa-back.c -o "$B"
  codesign -f -s - -i ipa-back "$B"
else
  CC=${CC:-$ANDROID_NDK/toolchains/llvm/prebuilt/linux-x86_64/bin/clang}
  LD=$(command -v ld64.lld || ls /usr/lib/llvm-*/bin/ld64.lld | tail -1)
  "$CC" -target arm64-apple-ios15.0 -O2 -Wall -fblocks -fno-stack-protector -c guest/board/ipa-board.c -o "$O/ipa-board.o"
  "$LD" -arch arm64 -platform_version ios 15.0 27.0 -fixup_chains -o "$T" "$O/ipa-board.o" guest/board/libSystem.tbd
  rcodesign sign --binary-identifier com.apple.springboard --entitlements-xml-path "$ENT" "$T"
  "$CC" -target arm64-apple-ios15.0 -O2 -Wall -fblocks -fno-stack-protector -c guest/board/ipa-back.c -o "$O/ipa-back.o"
  "$LD" -dylib -arch arm64 -platform_version ios 15.0 27.0 -fixup_chains -install_name "$BACK" -o "$B" "$O/ipa-back.o" guest/board/libSystem.tbd
  rcodesign sign --binary-identifier ipa-back "$B"
fi
mkdir -p "$O/IPABoard.app"
cp guest/board/Info.plist "$O/IPABoard.app/Info.plist"
mv "$T" "$O/IPABoard.app/ipa-board"
chmod 755 "$B"
mv "$B" "$O/ipa-back.dylib"
ls -l "$O/IPABoard.app/ipa-board" "$O/ipa-back.dylib"
