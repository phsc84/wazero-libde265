# wazero-libde265

[libde265](https://github.com/strukturag/libde265) (HEVC/H.265 decoder) compiled to a WebAssembly module for [wazero](https://wazero.io), with a small C interface for decoding one picture at a time. Built for DeskSafe, which uses it to decode the HEVC tiles of iPhone HEIC photos. The HEIF container is read in Go by DeskSafe; libheif is not used.

## Status

| | |
|---|---|
| Upstream | libde265 `v1.1.3` (`ba62bf4c`), see [`UPSTREAM`](UPSTREAM) |
| Toolchain | wasi-sdk 34 (`wasm32-wasip1`, reactor), no exceptions, no threads, no SIMD |
| Patches | 1 ([`patches/`](patches)) |
| Module size | about 320 KB |
| Verified | In wazero v1.12.0: 8-bit and 10-bit 4:2:0 512×512 tiles (limited and full range) decode bit-exactly like FFmpeg, with the right colour description; malformed input is rejected ([`test/`](test)) |
| Speed | About 14 ms per tile in wazero on a GitHub runner, so about 0.7 s for a 12 MP iPhone photo (48 tiles) |
| Reproducible | Two builds give the same SHA-256 (checked in CI) |

libde265 uses setjmp/longjmp only in ARM-specific code, so the module needs no WebAssembly exception handling.

## Layout

```
upstream/libde265   upstream source, git submodule pinned to a release tag
patches/            numbered patches, each starting with why it is needed
shim/               de265_shim.h/.c: the interface DeskSafe calls
build/              build.sh, Dockerfile (pinned wasi-sdk), docker-build.sh
test/               end-to-end test with wazero against FFmpeg reference hashes
UPSTREAM            tracked upstream: repo, tag, commit, tag pattern
```

## Interface

The module is a WASI reactor exporting `memory`, `_initialize`, `ds_abi_version`, `ds_alloc`, `ds_free`, `ds_decode` and `ds_frame_free`. `ds_decode` takes the NAL units of one picture, each preceded by a 4-byte big-endian length (the form HEIF stores them in), and fills a `ds_frame` with the size, bit depth, chroma format, the colour description from the stream (full range flag, matrix coefficients, primaries, transfer; ABI 2) and copies of the Y, Cb and Cr planes. Details are in [`shim/de265_shim.h`](shim/de265_shim.h).

The module needs no file system, environment or arguments.

## Build

```sh
git clone --recurse-submodules https://github.com/phsc84/wazero-libde265
cd wazero-libde265
build/docker-build.sh               # or: WASI_SDK=/path/to/wasi-sdk build/build.sh
cd test && go mod tidy && go test ./...
```

Output: `out/libde265.wasm`, `out/VERSION`, `out/SHA256SUMS`. Tags `v*` publish these three files as a GitHub release (`.github/workflows/build.yml`).

## Updates

A weekly workflow (`.github/workflows/upstream-check.yml`) opens an issue when libde265 has a newer release or when [OSV.dev](https://osv.dev) lists an advisory for the pinned commit. To update: move the submodule to the new tag, update `UPSTREAM`, check that every patch is still needed, build, test, tag a release.

## Licence

libde265 is licensed under LGPL-3.0. The shim, scripts, tests and patches in this repository are licensed under LGPL-3.0-or-later: [`COPYING.LESSER`](COPYING.LESSER) (LGPL-3.0), which adds permissions to [`COPYING`](COPYING) (GPL-3.0).
