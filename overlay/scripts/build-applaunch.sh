#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later

# Builds the app-mode launcher (guest/applaunch, arm64, no iOS SDK) into
# build/guest-applaunch/ipa-launch, ad hoc signed with its entitlements. The app puts it into
# the root's /usr/libexec at every boot (GuestFiles) and fwprep registers its job.
# Needs clang (the NDK's), ld64.lld and rcodesign (tools/apk-builder), or Xcode on a Mac.
set -eu
cd "$(dirname "$0")/.."
O=build/guest-applaunch
mkdir -p "$O"
T="$O/ipa-launch.new"
rm -f "$T" "$O/ipa-launch.o"
trap 'rm -f "$T" "$O/ipa-launch.o"' EXIT
if command -v xcrun >/dev/null 2>&1; then
  xcrun -sdk iphoneos clang -arch arm64 -miphoneos-version-min=15.0 -O2 -Wall guest/applaunch/ipa-launch.c -o "$T"
  codesign -f -s - --entitlements guest/applaunch/entitlements.plist "$T"
else
  CC=${CC:-$ANDROID_NDK/toolchains/llvm/prebuilt/linux-x86_64/bin/clang}
  LD=$(command -v ld64.lld || ls /usr/lib/llvm-*/bin/ld64.lld | tail -1)
  "$CC" -target arm64-apple-ios15.0 -O2 -Wall -fno-stack-protector -c guest/applaunch/ipa-launch.c -o "$O/ipa-launch.o"
  "$LD" -arch arm64 -platform_version ios 15.0 27.0 -fixup_chains -o "$T" "$O/ipa-launch.o" guest/applaunch/libSystem.tbd
  rcodesign sign --entitlements-xml-path guest/applaunch/entitlements.plist "$T"
fi
mv "$T" "$O/ipa-launch"
ls -l "$O/ipa-launch"
