/*
 * de265_shim.c - minimal decode-one-picture interface over libde265.
 * See de265_shim.h for the contract with the host.
 *
 * SPDX-License-Identifier: LGPL-3.0-or-later
 */
#include "de265_shim.h"

#include <stdlib.h>
#include <string.h>

#include <libde265/de265.h>

#define EXPORT(name) __attribute__((export_name(name)))

_Static_assert(sizeof(ds_frame) == 76, "ds_frame must be 19 x int32");

/* In de265_complete.cc. */
int ds_picture_complete(const struct de265_image *img);

/* What went wrong with a picture that came out all the same: the first of
 * libde265's warnings that is about its content, 0 for none. */
static int32_t damage(de265_decoder_context *ctx, const struct de265_image *img) {
  for (;;) {
    de265_error w = de265_get_warning(ctx);
    switch (w) {
      case DE265_OK:
        return ds_picture_complete(img) ? 0 : DE265_WARNING_PREMATURE_END_OF_SLICE_SEGMENT;
      case DE265_WARNING_NO_WPP_CANNOT_USE_MULTITHREADING:
      case DE265_WARNING_NUMBER_OF_THREADS_LIMITED_TO_MAXIMUM:
      case DE265_WARNING_SPS_MISSING_CANNOT_DECODE_SEI:
      case DE265_WARNING_MAX_NUMBER_OF_SEI_MESSAGES_EXCEEDED:
        break;
      default:
        return w;
    }
  }
}

/* Upper bound for decode iterations, so a hostile stream can't spin forever. */
#define DS_MAX_DECODE_STEPS 100000

EXPORT("ds_abi_version")
int32_t ds_abi_version(void) { return DS_ABI_VERSION; }

EXPORT("ds_alloc")
void *ds_alloc(uint32_t size) { return malloc(size); }

EXPORT("ds_free")
void ds_free(void *p) { free(p); }

EXPORT("ds_frame_free")
void ds_frame_free(ds_frame *f) {
  if (!f) return;
  for (int c = 0; c < 3; c++) {
    free((void *)(uintptr_t)f->plane[c]);
    f->plane[c] = 0;
  }
}

static int copy_planes(const struct de265_image *img, ds_frame *f) {
  int chroma = de265_get_chroma_format(img);
  int planes = (chroma == de265_chroma_mono) ? 1 : 3;

  f->chroma = chroma;
  f->bits = de265_get_bits_per_pixel(img, 0);
  f->full_range = de265_get_image_full_range_flag(img);
  f->matrix_coefficients = de265_get_image_matrix_coefficients(img);
  f->colour_primaries = de265_get_image_colour_primaries(img);
  f->transfer_characteristics = de265_get_image_transfer_characteristics(img);

  for (int c = 0; c < planes; c++) {
    int w = de265_get_image_width(img, c);
    int h = de265_get_image_height(img, c);
    int bpp = de265_get_bits_per_pixel(img, c);
    if (w <= 0 || h <= 0 || bpp <= 0 || bpp > 16) return DS_ERR_DECODE;
    if ((uint64_t)w * (uint64_t)h > DS_MAX_PIXELS) return DS_ERR_TOO_LARGE;

    int bytes = (bpp + 7) / 8;
    size_t row = (size_t)w * (size_t)bytes;
    int src_stride = 0;
    const uint8_t *src = de265_get_image_plane(img, c, &src_stride);
    if (!src || src_stride < 0 || (size_t)src_stride < row) return DS_ERR_DECODE;

    uint8_t *dst = malloc(row * (size_t)h);
    if (!dst) return DS_ERR_ALLOC;
    for (int y = 0; y < h; y++) {
      memcpy(dst + (size_t)y * row, src + (size_t)y * (size_t)src_stride, row);
    }
    f->width[c] = w;
    f->height[c] = h;
    f->stride[c] = (int32_t)row;
    f->plane[c] = (uint32_t)(uintptr_t)dst;
  }
  return DS_OK;
}

EXPORT("ds_decode")
int32_t ds_decode(const uint8_t *in, uint32_t len, ds_frame *f) {
  if (!f) return DS_ERR_INPUT;
  memset(f, 0, sizeof *f);
  if (!in && len) return DS_ERR_INPUT;

  de265_decoder_context *ctx = de265_new_decoder();
  if (!ctx) return DS_ERR_ALLOC;
  /* No worker threads are started: decoding runs on the calling thread. */

  int32_t rc = DS_OK;
  uint32_t pos = 0;
  while (len - pos >= 4) {
    uint32_t n = ((uint32_t)in[pos] << 24) | ((uint32_t)in[pos + 1] << 16) |
                 ((uint32_t)in[pos + 2] << 8) | (uint32_t)in[pos + 3];
    pos += 4;
    if (n < 2 || n > len - pos) { rc = DS_ERR_INPUT; goto out; }
    de265_error err = de265_push_NAL(ctx, in + pos, (int)n, 0, NULL);
    if (!de265_isOK(err)) { f->de265_error = err; rc = DS_ERR_DECODE; goto out; }
    pos += n;
  }
  if (pos != len) { rc = DS_ERR_INPUT; goto out; }

  {
    de265_error err = de265_flush_data(ctx);
    if (!de265_isOK(err)) { f->de265_error = err; rc = DS_ERR_DECODE; goto out; }
  }

  const struct de265_image *img = NULL;
  int more = 1;
  for (int step = 0; more && !img && step < DS_MAX_DECODE_STEPS; step++) {
    more = 0;
    de265_error err = de265_decode(ctx, &more);
    if (err != DE265_OK && err != DE265_ERROR_WAITING_FOR_INPUT_DATA) {
      f->de265_error = err;
      rc = DS_ERR_DECODE;
      goto out;
    }
    img = de265_get_next_picture(ctx);
  }
  if (!img) { rc = DS_ERR_NO_PICTURE; goto out; }

  f->de265_error = damage(ctx, img);
  rc = copy_planes(img, f);
  de265_release_next_picture(ctx);
  if (rc != DS_OK) ds_frame_free(f);

out:
  de265_free_decoder(ctx);
  return rc;
}
