# SPDX-License-Identifier: GPL-3.0-or-later
# A Linux build environment for the Android app: JDK, Go, CMake, the Android SDK and NDK,
# lld and rcodesign.
# The parts that need a Mac or the GPU toolchain come from an iDroid APK
# (scripts/use-idroid-prebuilt.sh). Building the image accepts the Android SDK licenses.
#   docker build -t ipa-apk-builder tools/apk-builder
FROM eclipse-temurin:21-jdk-noble

ARG GO_VERSION=1.26.0
ARG CMDLINE_TOOLS=13114758
ARG BUILD_TOOLS=37.0.0
ARG NDK_VERSION=29.0.14206865

RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends \
      build-essential cmake ninja-build zip unzip patch zlib1g-dev python3 git curl ca-certificates \
    && rm -rf /var/lib/apt/lists/*
RUN curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz" | tar -C /usr/local -xz
ENV PATH=/usr/local/go/bin:$PATH

ENV ANDROID_HOME=/opt/android-sdk
RUN mkdir -p "$ANDROID_HOME/cmdline-tools" \
 && curl -fsSLo /tmp/tools.zip "https://dl.google.com/android/repository/commandlinetools-linux-${CMDLINE_TOOLS}_latest.zip" \
 && unzip -q /tmp/tools.zip -d "$ANDROID_HOME/cmdline-tools" \
 && mv "$ANDROID_HOME/cmdline-tools/cmdline-tools" "$ANDROID_HOME/cmdline-tools/latest" \
 && rm /tmp/tools.zip
RUN yes | "$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager" --licenses >/dev/null \
 && "$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager" \
      "platforms;android-37.0" "build-tools;${BUILD_TOOLS}" "ndk;${NDK_VERSION}" >/dev/null
ENV ANDROID_NDK=$ANDROID_HOME/ndk/$NDK_VERSION

# rustup, for the GPU library (scripts/build-gpu.sh lib). The toolchain reims-vgpu names is
# installed on first use; keep RUSTUP_HOME and CARGO_HOME in Docker volumes between runs.
RUN curl -fsSL https://sh.rustup.rs | RUSTUP_HOME=/opt/rustup CARGO_HOME=/opt/cargo \
      sh -s -- -y -q --profile minimal --default-toolchain none --no-modify-path
ENV PATH=/opt/cargo/bin:$PATH RUSTUP_AUTO_INSTALL=1

# lld and rcodesign, to link and sign iOS binaries built here (scripts/build-applaunch.sh).
# New tools go at the end: a changed layer makes Docker run every layer after it again.
ARG RCODESIGN=0.29.0
RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends lld \
    && rm -rf /var/lib/apt/lists/*
RUN curl -fsSL "https://github.com/indygreg/apple-platform-rs/releases/download/apple-codesign%2F${RCODESIGN}/apple-codesign-${RCODESIGN}-x86_64-unknown-linux-musl.tar.gz" \
      | tar -xz -C /usr/local/bin --strip-components=1 --wildcards '*/rcodesign'

# The checkout is mounted from the host, owned by another user.
RUN git config --global --add safe.directory '*'
WORKDIR /work
