// Package test checks the built module (out/libde265.wasm) end to end with
// wazero: it decodes HEVC tiles and compares the planes with reference
// hashes made by an independent decoder (FFmpeg), so a broken build, patch
// or toolchain update shows up as a mismatch.
//
// Run after build/build.sh:  cd test && go test ./...
package test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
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

const (
	dsOK       = 0
	dsErrInput = 2
	frameSize  = 76 // ds_frame: 19 x int32
)

type module struct {
	mod                          api.Module
	alloc, free, decode, frameFr api.Function
}

func load(t testing.TB) *module {
	t.Helper()
	ctx := context.Background()
	wasm, err := os.ReadFile(filepath.Join("..", "out", "libde265.wasm"))
	if err != nil {
		t.Fatalf("build the module first (build/build.sh): %v", err)
	}
	r := wazero.NewRuntime(ctx)
	t.Cleanup(func() { r.Close(ctx) })
	wasi_snapshot_preview1.MustInstantiate(ctx, r)
	// No file system, no env, no args: the sandbox of SPEC-thirdparty TP-9.
	mod, err := r.InstantiateWithConfig(ctx, wasm,
		wazero.NewModuleConfig().WithStartFunctions("_initialize"))
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := mod.ExportedFunction("ds_abi_version").Call(ctx); v[0] != 2 {
		t.Fatalf("ABI version %d, want 2", v[0])
	}
	return &module{
		mod:     mod,
		alloc:   mod.ExportedFunction("ds_alloc"),
		free:    mod.ExportedFunction("ds_free"),
		decode:  mod.ExportedFunction("ds_decode"),
		frameFr: mod.ExportedFunction("ds_frame_free"),
	}
}

// annexBToLengthPrefixed turns a start-code stream into 4-byte length-prefixed
// NAL units, which is how HEIF stores them (and what ds_decode expects).
func annexBToLengthPrefixed(b []byte) []byte {
	var nals [][]byte
	start := -1
	for i := 0; i+3 <= len(b); {
		if b[i] == 0 && b[i+1] == 0 && b[i+2] == 1 {
			if start >= 0 {
				end := i
				if end > start && b[end-1] == 0 { // 4-byte start code
					end--
				}
				nals = append(nals, b[start:end])
			}
			i += 3
			start = i
			continue
		}
		i++
	}
	if start >= 0 {
		nals = append(nals, b[start:])
	}
	var out bytes.Buffer
	for _, n := range nals {
		binary.Write(&out, binary.BigEndian, uint32(len(n)))
		out.Write(n)
	}
	return out.Bytes()
}

func (m *module) run(t testing.TB, in []byte) (rc uint32, frame []int32, planes [3][]byte) {
	t.Helper()
	ctx := context.Background()
	mem := m.mod.Memory()
	res, err := m.alloc.Call(ctx, uint64(len(in)+frameSize))
	if err != nil || res[0] == 0 {
		t.Fatalf("ds_alloc: %v", err)
	}
	inPtr := uint32(res[0])
	framePtr := inPtr + uint32(len(in))
	mem.Write(inPtr, in)
	defer m.free.Call(ctx, uint64(inPtr))

	out, err := m.decode.Call(ctx, uint64(inPtr), uint64(len(in)), uint64(framePtr))
	if err != nil {
		t.Fatalf("ds_decode trapped: %v", err)
	}
	rc = uint32(out[0])
	raw, _ := mem.Read(framePtr, frameSize)
	frame = make([]int32, 19)
	for i := range frame {
		frame[i] = int32(binary.LittleEndian.Uint32(raw[i*4:]))
	}
	if rc == dsOK {
		for c := 0; c < 3; c++ {
			h, stride, p := frame[3+c], frame[6+c], uint32(frame[11+c])
			b, ok := mem.Read(p, uint32(stride*h))
			if !ok {
				t.Fatalf("plane %d out of memory range", c)
			}
			planes[c] = bytes.Clone(b)
		}
		m.frameFr.Call(ctx, uint64(framePtr))
	}
	return rc, frame, planes
}

func TestDecodeMatchesReference(t *testing.T) {
	m := load(t)
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			hevc, err := os.ReadFile(filepath.Join("testdata", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			rc, f, planes := m.run(t, annexBToLengthPrefixed(hevc))
			if rc != dsOK {
				t.Fatalf("ds_decode = %d (de265 error %d)", rc, f[14])
			}
			if f[0] != 512 || f[3] != 512 || f[1] != 256 || f[4] != 256 {
				t.Fatalf("sizes Y %dx%d, Cb %dx%d", f[0], f[3], f[1], f[4])
			}
			if f[9] != tc.bits || f[10] != 1 {
				t.Fatalf("bits %d chroma %d, want %d and 4:2:0", f[9], f[10], tc.bits)
			}
			if f[15] != tc.full || f[16] != tc.matrix {
				t.Fatalf("full_range %d matrix %d, want %d and %d", f[15], f[16], tc.full, tc.matrix)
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
	m := load(t)
	hevc, _ := os.ReadFile(filepath.Join("testdata", "tile8.hevc"))
	good := annexBToLengthPrefixed(hevc)

	for name, in := range map[string][]byte{
		"length beyond end": {0, 0, 1, 0, 0x40, 0x01},
		"trailing bytes":    append(bytes.Clone(good), 0, 0),
		"too short NAL":     {0, 0, 0, 1, 0x40},
	} {
		t.Run(name, func(t *testing.T) {
			if rc, _, _ := m.run(t, in); rc != dsErrInput {
				t.Fatalf("ds_decode = %d, want %d", rc, dsErrInput)
			}
		})
	}

	t.Run("truncated stream", func(t *testing.T) {
		// Cut the last NAL short but keep the framing valid: must fail cleanly
		// or decode something, never trap.
		m.run(t, annexBToLengthPrefixed(hevc[:len(hevc)/2]))
	})
}

// BenchmarkDecodeTile decodes one 512x512 8-bit tile per iteration. A 12 MP
// iPhone photo (4032x3024) has 8x6 = 48 such tiles; the projected time per
// photo is reported as ms/12MP (SPEC-images HS-3: under 1 s).
func BenchmarkDecodeTile(b *testing.B) {
	m := load(b)
	hevc, err := os.ReadFile(filepath.Join("testdata", "tile8.hevc"))
	if err != nil {
		b.Fatal(err)
	}
	in := annexBToLengthPrefixed(hevc)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if rc, _, _ := m.run(b, in); rc != dsOK {
			b.Fatalf("ds_decode = %d", rc)
		}
	}
	b.StopTimer()
	perTile := b.Elapsed() / time.Duration(b.N)
	b.ReportMetric(float64((perTile * 48).Milliseconds()), "ms/12MP")
}
