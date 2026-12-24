/*
 * de265_complete.cc - tells whether libde265 decoded all of a picture.
 *
 * When the data of a picture ends too early, or its end marker shows up in
 * damaged data, libde265 leaves the rest as it is and reports nothing. Its
 * interface doesn't tell, so this looks at the blocks it noted.
 *
 * SPDX-License-Identifier: LGPL-3.0-or-later
 */
#include "libde265/image.h"

/* Every coding block notes its size in its first unit; those of a complete
 * picture cover it exactly. */
extern "C" int ds_picture_complete(const struct de265_image *img) {
  const seq_parameter_set &sps = img->get_sps();
  const int w = sps.PicWidthInMinCbsY, h = sps.PicHeightInMinCbsY;
  uint64_t covered = 0;
  for (int y = 0; y < h; y++)
    for (int x = 0; x < w; x++) {
      int size = img->get_log2CbSize_cbUnits(x, y);
      if (size) covered += (uint64_t)1 << (2 * size);
    }
  return covered == ((uint64_t)w * h) << (2 * sps.Log2MinCbSizeY);
}
