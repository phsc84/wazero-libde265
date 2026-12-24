// Package wazero checks the built module (out/libde265.wasm) end to end with
// wazero: it decodes HEVC tiles and compares the planes with reference
// hashes made by an independent decoder (FFmpeg), so a broken build, patch
// or toolchain update shows up as a mismatch.
//
// Run after build/build.sh:  cd test/wazero && go test ./...
package wazero

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Reference: `ffmpeg -i tileN.hevc -f rawvideo -pix_fmt yuv420p[10le]`, SHA-256
// over Y, Cb and Cr planes in that order.
// The tiles carry a VUI colour description: tile8 and tile10 limited range
// BT.709, tile8full full range BT.601 (matrix 6), like iPhone photos.
var cases = []struct {
	file         string
	bits         int32
	full, matrix int32
	sha256       string
}{
	{"tile8.hevc", 8, 0, 1, "c5f17c0c48e8306912f3336defd74e6e488f4415c38f6fcee5fe84481b84996a"},
	{"tile10.hevc", 10, 0, 1, "ebf3abb02031bbb23b58dad498498ca28b0049097f7a8bed3aefb88e510d4c6a"},
	{"tile8full.hevc", 8, 1, 6, "a14f119ca96c4c6cdaa5cca8e8c44460df047b26f0cfa549aae638eb31ac6268"},
}

func TestDecodeMatchesReference(t *testing.T) {
	in := load(t)
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			hevc, err := os.ReadFile(filepath.Join("testdata", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			rc, f, planes := in.decode(t, annexBToLengthPrefixed(hevc))
			if rc != dsOK || f.Error != 0 {
				t.Fatalf("ds_decode = %d (de265 error %d)", rc, f.Error)
			}
			if f.Width != [3]int32{512, 256, 256} || f.Height != f.Width {
				t.Fatalf("widths %d, heights %d", f.Width, f.Height)
			}
			if f.Bits != tc.bits || f.Chroma != 1 {
				t.Fatalf("bits %d chroma %d, want %d and 4:2:0", f.Bits, f.Chroma, tc.bits)
			}
			if f.FullRange != tc.full || f.Matrix != tc.matrix {
				t.Fatalf("full_range %d matrix %d, want %d and %d", f.FullRange, f.Matrix, tc.full, tc.matrix)
			}
			h := sha256.New()
			for _, p := range planes {
				h.Write(p)
			}
			if got := hex.EncodeToString(h.Sum(nil)); got != tc.sha256 {
				t.Fatalf("planes differ from reference\n got %s\nwant %s", got, tc.sha256)
			}
		})
	}
}

func TestMalformedInput(t *testing.T) {
	in := load(t)
	hevc, _ := os.ReadFile(filepath.Join("testdata", "tile8.hevc"))
	good := annexBToLengthPrefixed(hevc)

	for name, nals := range map[string][]byte{
		"length beyond end": {0, 0, 1, 0, 0x40, 0x01},
		"trailing bytes":    append(bytes.Clone(good), 0, 0),
		"too short NAL":     {0, 0, 0, 1, 0x40},
	} {
		t.Run(name, func(t *testing.T) {
			if rc, _, _ := in.decode(t, nals); rc != dsErrInput {
				t.Fatalf("ds_decode = %d, want %d", rc, dsErrInput)
			}
		})
	}

	t.Run("truncated stream", func(t *testing.T) {
		// Cut the last NAL short but keep the framing valid: must fail cleanly
		// or say that the picture is damaged, never trap.
		if rc, f, _ := in.decode(t, annexBToLengthPrefixed(hevc[:len(hevc)/2])); rc == dsOK && f.Error == 0 {
			t.Fatal("half a tile counts as a whole one")
		}
	})
}

// TestDamageReported: a tile of which a part is gone, as after a bad copy, is reported as damaged.
func TestDamageReported(t *testing.T) {
	in := load(t)
	for _, tc := range cases {
		hevc, err := os.ReadFile(filepath.Join("testdata", tc.file))
		if err != nil {
			t.Fatal(err)
		}
		const steps = 100
		reported := map[string]int{}
		for i := range steps {
			at := 300 + i*(len(hevc)-4400)/steps
			for name, end := range map[string]int{"rest gone": len(hevc), "4 KB gone": at + 4096} {
				b := bytes.Clone(hevc)
				clear(b[at:end])
				if rc, f, _ := in.decode(t, annexBToLengthPrefixed(b)); rc != dsOK || f.Error != 0 {
					reported[name]++
				}
			}
		}
		t.Logf("%s: %v of %d", tc.file, reported, steps)
		if reported["rest gone"] < steps || reported["4 KB gone"] < steps*9/10 {
			t.Errorf("%s: %v of %d reported", tc.file, reported, steps)
		}
	}
}

// BenchmarkDecodeTile decodes one 512x512 8-bit tile per iteration. A 12 MP
// iPhone photo (4032x3024) has 8x6 = 48 such tiles; the projected time per
// photo is reported as ms/12MP (SPEC-images HS-3: under 1 s).
func BenchmarkDecodeTile(b *testing.B) {
	in := load(b)
	hevc, err := os.ReadFile(filepath.Join("testdata", "tile8.hevc"))
	if err != nil {
		b.Fatal(err)
	}
	nals := annexBToLengthPrefixed(hevc)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if rc, _, _ := in.decode(b, nals); rc != dsOK {
			b.Fatalf("ds_decode = %d", rc)
		}
	}
	b.StopTimer()
	perTile := b.Elapsed() / time.Duration(b.N)
	b.ReportMetric(float64((perTile * 48).Milliseconds()), "ms/12MP")
}
