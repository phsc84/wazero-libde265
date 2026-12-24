package wazero

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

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
	wasm, err := os.ReadFile(filepath.Join("..", "..", "out", "libde265.wasm"))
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
