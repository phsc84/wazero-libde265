# wazero-libde265

[libde265](https://github.com/strukturag/libde265) (HEVC/H.265 decoder) compiled to a WebAssembly module for [wazero](https://wazero.io), with a standard toolchain (wasi-sdk) and stripped down to decoding one picture at a time. Built for [DeskSafe](https://github.com/phsc84/DeskSafe), which uses it to decode the HEVC tiles of iPhone HEIC photos. The HEIF container is read in Go by DeskSafe; libheif is not used.

## Status

| | |
|---|---|
| Upstream | libde265 `v1.1.3` (`ba62bf4c`), see [`UPSTREAM.env`](UPSTREAM.env) |
| Toolchain | wasi-sdk 34 (`wasm32-wasip1`, WASI reactor), no compiler fork |
| setjmp/longjmp | Not needed (libde265 uses it only in ARM-specific code): no exception handling, no threads, no SIMD |
| Stripped to | The decoder library and a small C interface ([`shim/`](shim), ABI 3); no tools, no encoder, no SDL |
| Patches | 1 ([`patches/`](patches)): unused `<signal.h>` includes. Upstream: none found (checked 2026-12-10); kept as this fork's own patch, no upstream pull request planned |
| Module size | About 320 KB |
| Verified | In wazero v1.12.0 ([`test/wazero`](test/wazero)): 8-bit and 10-bit 4:2:0 512×512 tiles (limited and full range) decode bit-exactly like FFmpeg, with the right colour description; malformed input is rejected, and a picture of which a part is missing is reported |
| Speed | About 11 ms per 512×512 tile in wazero on a GitHub runner, so about 0.5 s for a 12 MP iPhone photo (48 tiles) |
| Reproducible | Two builds give the same SHA-256 (checked in CI) |

**Runtime requirement:** none beyond wazero's core features; the module works with any wazero release.

## Layout

```
upstream/libde265   upstream source, git submodule pinned to a release tag
patches/            numbered patches, each starting with why it is needed
shim/               de265_shim.h/.c: the interface DeskSafe calls;
                    de265_complete.cc: whether all of a picture was decoded
build/              build.sh, common.sh (the same in all wazero forks), docker-build.sh,
                    Dockerfile (pinned wasi-sdk)
test/wazero/        tiles decoded in wazero (Go module) against FFmpeg
                    reference hashes
UPSTREAM.env        tracked upstream: repo, tag, commit, tag pattern
```

## How it is built

- CMake cross-compiles the static library with wasi-sdk's toolchain file; the command-line decoder, the encoder, SDL and SIMD are switched off.
- `-O2 -fno-exceptions`, with unused functions removed at link time (`--gc-sections`, `--strip-all`).
- The shim is linked with the library into a reactor (`-mexec-model=reactor`) that exports only the shim's functions and `memory`.

## Usage

The module is a WASI reactor exporting `memory`, `_initialize`, `ds_abi_version`, `ds_alloc`, `ds_free`, `ds_decode` and `ds_frame_free`. `ds_decode` takes the NAL units of one picture, each preceded by a 4-byte big-endian length (the form HEIF stores them in), and fills a `ds_frame` with the size, bit depth, chroma format, the colour description from the stream (full range flag, matrix coefficients, primaries, transfer) and copies of the Y, Cb and Cr planes; `de265_error` says whether a part of the picture is wrong or missing. Details are in [`shim/de265_shim.h`](shim/de265_shim.h). `ds_decode` keeps no state between calls, so one instance can decode many pictures.

The module needs no file system, environment or arguments. In wazero, instantiate it with `WithStartFunctions("_initialize")` and check `ds_abi_version` (currently 3).

## Build

```sh
git clone --recurse-submodules https://github.com/phsc84/wazero-libde265
cd wazero-libde265
build/docker-build.sh               # or: WASI_SDK=/path/to/wasi-sdk build/build.sh
cd test/wazero && go test ./...
```

A build takes well under a minute. Output: `out/libde265.wasm`, `out/VERSION`, `out/SHA256SUMS`.

## Releases

A release `v*` publishes `libde265.wasm`, `VERSION` and `SHA256SUMS`. Push a tag, or create the release in the GitHub UI: either way, `.github/workflows/build.yml` builds twice, checks that the SHA-256 matches, runs the tests and attaches the three files.

## Updates

A weekly workflow (`.github/workflows/upstream-check.yml`) opens an issue when libde265 has a newer release or when [OSV.dev](https://osv.dev) lists an advisory for the pinned commit. Dependabot keeps the GitHub Actions, the Go test module and the build image up to date. To update libde265: move the submodule to the new tag, update `UPSTREAM.env`, check that every patch is still needed, build, test, create a release.

## Credit

None taken over: the build, the shim and the tests are written for this repository.

## Licence

libde265 is licensed under LGPL-3.0. The shim, scripts, tests and patches in this repository are licensed under LGPL-3.0-or-later as well. LGPL-3.0 is written as a set of additional permissions on top of GPL-3.0, so both texts belong together: [`COPYING.LESSER`](COPYING.LESSER) (LGPL-3.0) and [`COPYING`](COPYING) (GPL-3.0).
