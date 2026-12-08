package ssabuild

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
)

func TestPackOriginBoundariesAndFallbackBindValues(t *testing.T) {
	// Verify bijective packing across valid range including negative-one catch slots.
	inRange := []Origin{
		{Kind: OriginParam, PC: 0, Slot: 0, Aux: 0},
		{Kind: OriginInstr, PC: 65535, Slot: -1, Aux: 42},
		{Kind: OriginPhi, PC: 120, Slot: 0x3ffffe, Aux: 0x3ffffe},
		{Kind: OriginConst, PC: 7, Slot: 3, Aux: -1},
	}
	seen := make(map[uint64]Origin, len(inRange))
	for _, o := range inRange {
		pk, ok := packOrigin(o)
		if !ok {
			t.Fatalf("expected %+v to pack into uint64", o)
		}
		if prev, dup := seen[pk]; dup {
			t.Fatalf("packed key collision between %+v and %+v", prev, o)
		}
		seen[pk] = o
	}
	// Out-of-range coordinates must cleanly trigger slow-map fallback.
	outRange := []Origin{
		{Kind: OriginInstr, PC: 1, Slot: -2, Aux: 0},
		{Kind: OriginInstr, PC: 1, Slot: 0x3fffff, Aux: 0},
		{Kind: OriginInstr, PC: 1, Slot: 0, Aux: 0x3fffff},
	}
	for _, o := range outRange {
		if _, ok := packOrigin(o); ok {
			t.Fatalf("expected out-of-range %+v to reject uint64 packing", o)
		}
	}

	// Exercise bindValues with shared slices, adjacent changed slices, and out-of-range origins.
	oParam := Origin{Kind: OriginParam, PC: 0, Slot: 0}
	oBig := Origin{Kind: OriginInstr, PC: 10, Slot: 0x400000, Aux: 0}
	oInstr := Origin{Kind: OriginInstr, PC: 12, Slot: 0}
	shared := []Origin{oParam, oBig, oInstr}
	fn := &Function{
		Blocks: []BlockFrame{{
			ID:        0,
			First:     0,
			Reachable: true,
			In:        frametransfer.Frame{Locals: []frametransfer.Type{frametransfer.T(frametransfer.Int)}},
			InOrig:    shared[:2],
			OutOrig:   shared,
		}},
		Instructions: []InstructionValues{
			{PC: 10, BeforeOrigins: shared[:2], Results: []Origin{oBig}},
			{PC: 12, BeforeOrigins: shared, Uses: []Origin{oBig}, Results: []Origin{oInstr}},
		},
		EdgeStates: map[methodir.EdgeID]EdgeState{},
	}
	if err := bindValues(fn, nil); err != nil {
		t.Fatalf("bindValues failed: %v", err)
	}
	if len(fn.Values) != 3 {
		t.Fatalf("expected 3 unique bound values, got %d (%+v)", len(fn.Values), fn.Values)
	}
	if len(fn.Instructions[1].UseIDs) != 1 || fn.Instructions[1].UseIDs[0] != fn.Instructions[0].ResultIDs[0] {
		t.Fatalf("out-of-range origin use/result ID mismatch: def=%v use=%v", fn.Instructions[0].ResultIDs, fn.Instructions[1].UseIDs)
	}
}

func TestSimplifyPhiCopiesSkipsNonPhiAndRewritesAliases(t *testing.T) {
	// Loop where local 1 is copied unchanged across the backedge produces a
	// trivial phi component that simplifyPhiCopies eliminates while leaving
	// non-phi OriginParam / OriginInstr slots intact.
	code := []byte{
		core.OP_ICONST_1, core.OP_ISTORE_1,
		core.OP_ILOAD_0, core.OP_IFEQ, 0, 9, // pc 2 -> 11
		core.OP_IINC, 0, 0xff, // pc 5
		core.OP_GOTO, 0xff, 0xf7, // pc 8 -> 2
		core.OP_ILOAD_1, core.OP_IRETURN, // pc 11
	}
	ir := irOf(t, code, "(I)I", nil)
	fn, err := Build(ir, Options{})
	if err != nil {
		t.Fatalf("ssabuild.Build failed: %v", err)
	}
	if len(fn.Instructions) == 0 || len(fn.Values) == 0 {
		t.Fatalf("expected non-empty SSA instructions/values")
	}
	// Local 1 in the loop should collapse to the original ICONST_1 origin rather than a phi.
	for _, p := range fn.Phis {
		if p.Slot.Local && p.Slot.Index == 1 {
			t.Fatalf("expected trivial loop-invariant phi on local 1 to simplify away, got %+v", p)
		}
	}
}
