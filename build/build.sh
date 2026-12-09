#!/usr/bin/env bash
# Builds libde265.wasm: libde265 (upstream/libde265 + patches/) and the shim
# (shim/) as a WASI preview 1 reactor module, compiled with wasi-sdk.
#
# Usage:  build/build.sh            (needs WASI_SDK, cmake, make, git)
#         build/docker-build.sh     (same, inside the pinned container)
#
# Output: out/libde265.wasm, out/VERSION, out/SHA256SUMS
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WASI_SDK="${WASI_SDK:-/opt/wasi-sdk}"
WORK="${WORK:-$ROOT/work}"
OUT="${OUT:-$ROOT/out}"
JOBS="${JOBS:-$(nproc)}"

CC="$WASI_SDK/bin/clang"
CXX="$WASI_SDK/bin/clang++"
[ -x "$CXX" ] || { echo "wasi-sdk not found in $WASI_SDK (set WASI_SDK)" >&2; exit 1; }

# Same flags for library and shim. No exceptions, no threads, no SIMD:
# libde265 needs none of them (it uses setjmp only in ARM-specific code).
CFLAGS_COMMON="-O2 -fno-exceptions -ffunction-sections -fdata-sections"

rm -rf "$WORK" "$OUT"
mkdir -p "$WORK" "$OUT"

echo "== copy upstream and apply patches"
git -C "$ROOT/upstream/libde265" archive --format=tar HEAD | tar -x -C "$WORK" --one-top-level=src
for p in "$ROOT"/patches/*.patch; do
  [ -e "$p" ] || continue
  echo "   $(basename "$p")"
  patch -d "$WORK/src" -p1 --forward --batch --quiet < "$p"
done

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
"$CXX" --target=wasm32-wasip1 $CFLAGS_COMMON \
  -mexec-model=reactor \
  -I "$WORK/src" -I "$WORK/build" -I "$ROOT/shim" \
  -x c "$ROOT/shim/de265_shim.c" -x none \
  "$WORK/build/libde265/libde265.a" \
  -Wl,--gc-sections -Wl,--strip-all \
  -o "$OUT/libde265.wasm"

echo "== VERSION and SHA256SUMS"
{
  echo "upstream: libde265 $(git -C "$ROOT/upstream/libde265" describe --tags --exact-match 2>/dev/null || echo untagged) ($(git -C "$ROOT/upstream/libde265" rev-parse HEAD))"
  echo "fork: $(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo unknown) ($(git -C "$ROOT" rev-parse --verify -q HEAD || echo none))"
  echo "toolchain: $(cat "$WASI_SDK/VERSION" | head -1 | sed 's/^/wasi-sdk /')"
  echo "flags: $CFLAGS_COMMON, wasm32-wasip1, reactor"
  echo "patches: $(ls "$ROOT"/patches/*.patch 2>/dev/null | wc -l)"
} > "$OUT/VERSION"
(cd "$OUT" && sha256sum libde265.wasm > SHA256SUMS)

cat "$OUT/VERSION"
cat "$OUT/SHA256SUMS"
ls -l "$OUT/libde265.wasm"
