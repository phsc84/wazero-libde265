/*
 * de265_shim.h - the interface that DeskSafe calls in libde265.wasm.
 *
 * The module is a WASI reactor (no main). The host (Go, via wazero):
 *   1. calls ds_alloc() to get a buffer and writes the input into it,
 *   2. calls ds_decode() with a buffer for one ds_frame,
 *   3. reads the planes from linear memory,
 *   4. calls ds_frame_free() and ds_free().
 *
 * Input: the NAL units of one picture (for HEIC: the VPS/SPS/PPS arrays
 * from `hvcC`, then the tile's data), each preceded by its length as a
 * 4-byte big-endian number, without start codes.
 *
 * All fields are 32-bit little-endian, so the host can read ds_frame
 * as 15 consecutive int32 values (60 bytes).
 *
 * SPDX-License-Identifier: LGPL-3.0-or-later
 */
#ifndef DE265_SHIM_H
#define DE265_SHIM_H

#include <stdint.h>

#define DS_SHIM_ABI_VERSION 1

/* Return codes of ds_decode. */
enum {
  DS_OK = 0,
  DS_ERR_ALLOC = 1,      /* out of memory */
  DS_ERR_INPUT = 2,      /* malformed length-prefixed input */
  DS_ERR_DECODE = 3,     /* libde265 reported an error; see ds_frame.de265_error */
  DS_ERR_NO_PICTURE = 4, /* input decoded, but no picture came out */
  DS_ERR_TOO_LARGE = 5   /* picture larger than DS_MAX_PIXELS */
};

/* Upper bound for one decoded picture (same as DeskSafe's IM-9 guard). */
#define DS_MAX_PIXELS 100000000u

typedef struct {
  int32_t width[3];   /* per plane: Y, Cb, Cr (Cb/Cr 0 for monochrome) */
  int32_t height[3];
  int32_t stride[3];  /* bytes per row in the copied plane */
  int32_t bits;       /* bits per luma sample (8 or 10 for iPhone) */
  int32_t chroma;     /* de265_chroma: 0 mono, 1 4:2:0, 2 4:2:2, 3 4:4:4 */
  uint32_t plane[3];  /* addresses of the copied planes in linear memory */
  int32_t de265_error;/* libde265 error code when DS_ERR_DECODE */
} ds_frame;

#endif
