#!/usr/bin/env bash
# Builds libde265.wasm: libde265 (upstream/libde265 + patches/) and the shim
# (shim/) as a WASI preview 1 reactor module, compiled with wasi-sdk.
#
# Usage:  build/build.sh            (needs WASI_SDK, cmake, make, git)
#         build/docker-build.sh     (same, inside the pinned container)
#
# Output: out/libde265.wasm, out/VERSION, out/SHA256SUMS
set -euo pipefail

NAME=libde265
. "$(dirname "$0")/common.sh"

# Same flags for library and shim. No exceptions, no threads, no SIMD:
# libde265 needs none of them (it uses setjmp only in ARM-specific code).
CFLAGS_COMMON="-O2 -fno-exceptions -ffunction-sections -fdata-sections"

start
unpack_submodule libde265

echo "== configure and build libde265 (static)"
cmake -S "$WORK/src" -B "$WORK/build" \
  -DCMAKE_TOOLCHAIN_FILE="$WASI_SDK/share/cmake/wasi-sdk-p1.cmake" \
  -DWASI_SDK_PREFIX="$WASI_SDK" \
  -DCMAKE_BUILD_TYPE=Release \
  -DBUILD_SHARED_LIBS=OFF \
  -DENABLE_SDL=OFF -DENABLE_SIMD=OFF \
  -DENABLE_DECODER=OFF -DENABLE_ENCODER=OFF \
  -DCMAKE_C_FLAGS="$CFLAGS_COMMON" \
  -DCMAKE_CXX_FLAGS="$CFLAGS_COMMON" >/dev/null
cmake --build "$WORK/build" -j"$JOBS" >/dev/null

echo "== link libde265.wasm (reactor)"
"$WASI_SDK/bin/clang" --target=wasm32-wasip1 $CFLAGS_COMMON \
  -DLIBDE265_STATIC_BUILD \
  -I "$WORK/src" -I "$WORK/build" -I "$ROOT/shim" \
  -c "$ROOT/shim/de265_shim.c" -o "$WORK/shim.o"
"$WASI_SDK/bin/clang++" --target=wasm32-wasip1 $CFLAGS_COMMON \
  -mexec-model=reactor \
  -DHAVE_CONFIG_H -DLIBDE265_STATIC_BUILD \
  -I "$WORK/src" -I "$WORK/build" -I "$ROOT/shim" \
  -std=c++17 "$ROOT/shim/de265_complete.cc" \
  "$WORK/shim.o" \
  "$WORK/build/libde265/libde265.a" \
  -Wl,--gc-sections -Wl,--strip-all \
  -o "$OUT/$NAME.wasm"

finish "libde265 $(submodule_version libde265)" "$CFLAGS_COMMON, wasm32-wasip1, reactor"
