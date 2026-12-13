package ssabuild

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestBuildDenseCSRandSparsePCFallbackEquivalence(t *testing.T) {
	// 1. Dense CSR path with a fan-out switch exceeding 64 pending entries to
	// exercise FIFO queue compaction, plus equivalence across FIFO, LIFO, and Shuffle.
	const arms = 80
	// Layout:
	//   pc 0: iload_0
	//   pc 1: tableswitch (pad 2, default, low=0, high=arms-1, arms offsets)
	//   arms: iconst_1; ireturn (2 bytes each)
	//   default: iconst_0; ireturn
	switchStart := 1
	pad := (4 - ((switchStart + 1) % 4)) % 4
	headerEnd := switchStart + 1 + pad + 12 + arms*4
	code := make([]byte, headerEnd+arms*2+2)
	code[0] = core.OP_ILOAD_0
	code[1] = core.OP_TABLESWITCH
	pos := switchStart + 1 + pad
	defaultPC := headerEnd + arms*2
	putI32 := func(at int, v int32) {
		code[at] = byte(v >> 24)
		code[at+1] = byte(v >> 16)
		code[at+2] = byte(v >> 8)
		code[at+3] = byte(v)
	}
	putI32(pos, int32(defaultPC-switchStart))
	putI32(pos+4, 0)
	putI32(pos+8, int32(arms-1))
	for i := 0; i < arms; i++ {
		armPC := headerEnd + i*2
		putI32(pos+12+i*4, int32(armPC-switchStart))
		code[armPC] = core.OP_ICONST_1
		code[armPC+1] = core.OP_IRETURN
	}
	code[defaultPC] = core.OP_ICONST_0
	code[defaultPC+1] = core.OP_IRETURN

	ir := irOf(t, code, "(I)I", nil)
	fnFIFO, err := Build(ir, Options{})
	if err != nil {
		t.Fatalf("Build(FIFO): %v", err)
	}
	fnLIFO, err := Build(ir, Options{LIFO: true})
	if err != nil {
		t.Fatalf("Build(LIFO): %v", err)
	}
	fnShuffle, err := Build(ir, Options{Shuffle: true, ShuffleSeed: 7})
	if err != nil {
		t.Fatalf("Build(Shuffle): %v", err)
	}
	want := fnFIFO.Normalize()
	if fnLIFO.Normalize() != want || fnShuffle.Normalize() != want {
		t.Fatal("FIFO/LIFO/Shuffle normalized SSA mismatch")
	}
	in := fnFIFO.Incoming(uint16(defaultPC))
	inCtr, err := fnFIFO.IncomingWithCounter(uint16(defaultPC), nil)
	if err != nil || len(in) != 1 || len(inCtr) != 1 || in[0].ID != inCtr[0].ID {
		t.Fatalf("Incoming mismatch: in=%+v inCtr=%+v err=%v", in, inCtr, err)
	}

	// 2. Sparse high-PC MethodIR via a single large tableswitch whose cases all
	// target one return block (3 instructions, maxPC=616 > 3*8+512), exercising
	// the blockIdxMap fallback cleanly.
	const sparseCases = 150
	sparseRetPC := 1 + 1 + 2 + 12 + sparseCases*4
	sparseCode := make([]byte, sparseRetPC+1)
	sparseCode[0] = core.OP_ILOAD_0
	sparseCode[1] = core.OP_TABLESWITCH
	putSparseI32 := func(at int, v int32) {
		sparseCode[at] = byte(v >> 24)
		sparseCode[at+1] = byte(v >> 16)
		sparseCode[at+2] = byte(v >> 8)
		sparseCode[at+3] = byte(v)
	}
	putSparseI32(4, int32(sparseRetPC-1))
	putSparseI32(8, 0)
	putSparseI32(12, int32(sparseCases-1))
	for i := 0; i < sparseCases; i++ {
		putSparseI32(16+i*4, int32(sparseRetPC-1))
	}
	sparseCode[sparseRetPC] = core.OP_RETURN
	sparse := irOf(t, sparseCode, "(I)V", nil)
	fnSparse, err := Build(sparse, Options{})
	if err != nil {
		t.Fatalf("Build(sparse): %v", err)
	}
	if fnSparse.blockIdxByPC != nil || fnSparse.blockIdxMap == nil {
		t.Fatal("expected sparse high-PC MethodIR to use blockIdxMap fallback")
	}
	if len(fnSparse.Incoming(uint16(sparseRetPC))) != sparseCases+1 || len(fnSparse.Incoming(0)) != 1 {
		t.Fatalf("unexpected sparse incoming counts: pc0=%d ret=%d", len(fnSparse.Incoming(0)), len(fnSparse.Incoming(uint16(sparseRetPC))))
	}
}
