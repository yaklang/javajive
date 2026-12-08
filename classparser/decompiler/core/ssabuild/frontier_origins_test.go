package ssabuild

import (
	"slices"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestMonotonicStackFrontierPreservesSnapshotsAndSharesBacking(t *testing.T) {
	// Push 4 operands in sequence on a method with 48 locals, combine them,
	// store, then push again so we exercise both monotonic frontier growth
	// and fresh-backing fallback when popping and re-pushing a different value.
	code := []byte{
		core.OP_ILOAD_0,
		core.OP_ILOAD_1,
		core.OP_ICONST_2,
		core.OP_ICONST_3,
		core.OP_IADD,
		core.OP_IADD,
		core.OP_IADD,
		core.OP_ISTORE_0,
		core.OP_ILOAD_0,
		core.OP_IRETURN,
	}
	ir := irOf(t, code, "(II)I", nil)
	ir.Limits = core.CodeLimits{Present: true, MaxLocals: 48, MaxStack: 6}
	fn := ssaOf(t, ir)

	byPC := make(map[uint16]InstructionValues, len(fn.Instructions))
	for _, r := range fn.Instructions {
		byPC[r.PC] = r
	}
	// PC 1 (after iload_0), PC 2 (after iload_1), PC 3 (after iconst_2), PC 4 (after iconst_3)
	// are consecutive monotonic pushes and must share the same frontier backing array.
	r1, r2, r3, r4 := byPC[1], byPC[2], byPC[3], byPC[4]
	if len(r1.BeforeOrigins) != 49 || len(r2.BeforeOrigins) != 50 || len(r3.BeforeOrigins) != 51 || len(r4.BeforeOrigins) != 52 {
		t.Fatalf("unexpected stack origin lengths: %d %d %d %d",
			len(r1.BeforeOrigins), len(r2.BeforeOrigins), len(r3.BeforeOrigins), len(r4.BeforeOrigins))
	}
	if &r1.BeforeOrigins[0] != &r2.BeforeOrigins[0] || &r2.BeforeOrigins[0] != &r3.BeforeOrigins[0] || &r3.BeforeOrigins[0] != &r4.BeforeOrigins[0] {
		t.Fatalf("monotonic stack pushes did not share frontier (blocks=%d caps=%d,%d,%d,%d ptrs=%p,%p,%p,%p)",
			len(ir.Blocks), cap(r1.BeforeOrigins), cap(r2.BeforeOrigins), cap(r3.BeforeOrigins), cap(r4.BeforeOrigins),
			&r1.BeforeOrigins[0], &r2.BeforeOrigins[0], &r3.BeforeOrigins[0], &r4.BeforeOrigins[0])
	}
	// Verify every retained snapshot has its exact operand origins intact.
	wantTop4 := []Origin{
		{Kind: OriginParam, Slot: 0},
		{Kind: OriginParam, Slot: 1},
		{Kind: OriginInstr, PC: 2},
		{Kind: OriginInstr, PC: 3},
	}
	if !slices.Equal(r4.BeforeOrigins[48:], wantTop4) {
		t.Fatalf("r4 stack origins = %+v, want %+v", r4.BeforeOrigins[48:], wantTop4)
	}
	// PC 5 is after first iadd (PC 4): stack shrinks from 4 to 3 with a new top
	// origin (PC 4), so it must NOT clobber r4's snapshot at slot 50.
	r5 := byPC[5]
	if r5.BeforeOrigins[50] != (Origin{Kind: OriginInstr, PC: 4}) {
		t.Fatalf("r5 top origin = %+v, want PC 4", r5.BeforeOrigins[50])
	}
	if r4.BeforeOrigins[50] != (Origin{Kind: OriginInstr, PC: 2}) {
		t.Fatalf("r5 mutated r4 snapshot: got %+v, want PC 2", r4.BeforeOrigins[50])
	}
}
