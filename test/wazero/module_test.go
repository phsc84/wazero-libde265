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
	abiVersion = 3

	// Returned by ds_decode.
	dsOK       = 0
	dsErrInput = 2
)

// frame is ds_frame in shim/de265_shim.h.
type frame struct {
	Width, Height, Stride                  [3]int32
	Bits, Chroma                           int32
	Plane                                  [3]uint32
	Error                                  int32
	FullRange, Matrix, Primaries, Transfer int32
}

// instance is an instance of the module; it can decode many pictures.
type instance struct {
	mod api.Module
}

func load(t testing.TB) *instance {
	t.Helper()
	ctx := context.Background()
	wasm, err := os.ReadFile(filepath.Join("..", "..", "out", "libde265.wasm"))
	if err != nil {
		t.Fatalf("build the module first (build/build.sh): %v", err)
	}
	rt := wazero.NewRuntime(ctx)
	t.Cleanup(func() { rt.Close(ctx) })
	wasi_snapshot_preview1.MustInstantiate(ctx, rt)
	// No file system, no env, no args: the sandbox of SPEC-thirdparty TP-9.
	mod, err := rt.InstantiateWithConfig(ctx, wasm,
		wazero.NewModuleConfig().WithStartFunctions("_initialize"))
	if err != nil {
		t.Fatal(err)
	}
	in := &instance{mod}
	if v := in.call(t, "ds_abi_version"); v != abiVersion {
		t.Fatalf("ABI version %d, want %d", v, abiVersion)
	}
	return in
}

// call returns the function's result, 0 if it has none.
func (in *instance) call(t testing.TB, name string, args ...uint32) uint32 {
	t.Helper()
	params := make([]uint64, len(args))
	for i, a := range args {
		params[i] = uint64(a)
	}
	r, err := in.mod.ExportedFunction(name).Call(context.Background(), params...)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(r) == 0 {
		return 0
	}
	return uint32(r[0])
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

// decode decodes one picture; the planes are set when rc is dsOK.
func (in *instance) decode(t testing.TB, nals []byte) (rc uint32, f frame, planes [3][]byte) {
	t.Helper()
	mem := in.mod.Memory()
	size := uint32(binary.Size(f))
	nalsPtr := in.call(t, "ds_alloc", uint32(len(nals))+size)
	if nalsPtr == 0 {
		t.Fatal("ds_alloc: out of memory")
	}
	defer in.call(t, "ds_free", nalsPtr)
	framePtr := nalsPtr + uint32(len(nals))
	mem.Write(nalsPtr, nals)

	rc = in.call(t, "ds_decode", nalsPtr, uint32(len(nals)), framePtr)
	raw, _ := mem.Read(framePtr, size)
	if _, err := binary.Decode(raw, binary.LittleEndian, &f); err != nil {
		t.Fatal(err)
	}
	if rc != dsOK {
		return rc, f, planes
	}
	for c := range planes {
		b, ok := mem.Read(f.Plane[c], uint32(f.Stride[c]*f.Height[c]))
		if !ok {
			t.Fatalf("plane %d out of memory range", c)
		}
		planes[c] = bytes.Clone(b)
	}
	in.call(t, "ds_frame_free", framePtr)
	return rc, f, planes
}
