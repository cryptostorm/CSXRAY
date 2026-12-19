#!/bin/bash -x
set -euo pipefail
cd "$(dirname "$(readlink -f "$0")")"

# Android NDK toolchain
: "${ANDROID_NDK_HOME:?Please set ANDROID_NDK_HOME}"

TOOLCHAIN="$ANDROID_NDK_HOME/toolchains/llvm/prebuilt/linux-x86_64"
export PATH="$TOOLCHAIN/bin:$PATH"

# Display build environment
go version
git describe --tags --always --dirty

# ──────────────────────────────────────────────────────────────────
# 1 – build the arch-dependent libxray.so
# ──────────────────────────────────────────────────────────────────
build_core() {
    local GOARCH=$1 CC=$2 OUT=$3

    mkdir -p "$OUT"

    GOOS=android GOARCH="$GOARCH" CC="$CC" CGO_ENABLED=1 \
        go build \
        -tags android \
        -trimpath \
        -buildvcs=false \
        -buildmode=c-shared \
        -ldflags="-s -w -buildid= -checklinkname=0" \
        -o "$OUT/libxray.so" \
        xray_wrapper.go
}

build_core amd64 x86_64-linux-android21-clang  x86_64
build_core arm64 aarch64-linux-android21-clang arm64-v8a

# ──────────────────────────────────────────────────────────────────
# 2 – build JNI shim
#     (xray_jni.c)
# ──────────────────────────────────────────────────────────────────
build_jni() {
    local CC=$1 ABI=$2

    "$CC" -shared -fPIC \
        -I"$TOOLCHAIN/sysroot/usr/include" \
        -o "$ABI/libxray_jni.so" \
        xray_jni.c \
        -L"./$ABI" -lxray -llog -landroid
}

build_jni aarch64-linux-android21-clang arm64-v8a
build_jni x86_64-linux-android21-clang  x86_64

# ──────────────────────────────────────────────────────────────────
# 3 – sanity check and cleanup
# ──────────────────────────────────────────────────────────────────
file */libxray*.so
rm -f */libxray.h