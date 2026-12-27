package ssabuild

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
)

func TestLongtailR26AssignPhisPreSizedSlabAndNonPhiZeroWaste(t *testing.T) {
	// Diamond CFG with 3 locals + 1 stack join so some slots are unchanged (non-phi)
	// and one stack slot + one local slot form genuine phis.
	code := []byte{
		core.OP_ILOAD_0,    // 0
		core.OP_ILOAD_1,    // 1
		core.OP_ISTORE_2,   // 2
		core.OP_IFEQ, 0, 8, // 3..5 -> 11
		core.OP_ICONST_4,   // 6
		core.OP_ISTORE_2,   // 7
		core.OP_ICONST_1,   // 8
		core.OP_GOTO, 0, 4, // 9..11 -> 13
		core.OP_ICONST_0, // 11? Wait: 3+8=11, 9+4=13 -> fix offsets:
	}
	_ = code
	diamond := []byte{
		core.OP_ILOAD_1,    // 0
		core.OP_ISTORE_2,   // 1
		core.OP_ILOAD_0,    // 2
		core.OP_IFEQ, 0, 9, // 3..5 -> 12
		core.OP_ICONST_4,   // 6
		core.OP_ISTORE_2,   // 7
		core.OP_ICONST_1,   // 8
		core.OP_GOTO, 0, 4, // 9..11 -> 13
		core.OP_ICONST_0, // 12
		core.OP_ILOAD_2,  // 13 (merge: stack s0 = 1/0, local l2 = 4/param1)
		core.OP_IADD,     // 14
		core.OP_IRETURN,  // 15
	}
	d := core.NewDecompiler(diamond, nil)
	d.FunctionContext.IsStatic = true
	if err := d.ParseOpcode(); err != nil {
		t.Fatalf("ParseOpcode: %v", err)
	}
	cfg, err := d.BuildSemanticCFG()
	if err != nil {
		t.Fatalf("BuildSemanticCFG: %v", err)
	}
	ir, err := methodir.BuildFromCFG(cfg, methodir.MethodMeta{
		ClassName:  "PhiSlabSpec",
		Name:       "eval",
		Descriptor: "(II)I",
		Bytecode:   diamond,
		IsStatic:   true,
	}, d)
	if err != nil {
		t.Fatalf("BuildFromCFG: %v", err)
	}
	fn, err := Build(ir, Options{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(fn.Phis) != 2 {
		t.Fatalf("expected 2 live phis (l2 and s0), got %d", len(fn.Phis))
	}
	for i, p := range fn.Phis {
		if p.ID != ValueID(i+1) {
			t.Fatalf("phi[%d].ID = %d, want %d", i, p.ID, i+1)
		}
		if len(p.Operands) != 2 || cap(p.Operands) != len(p.Operands) {
			t.Fatalf("phi[%d] operands len=%d cap=%d, want 2/2 full-slice-capped", i, len(p.Operands), cap(p.Operands))
		}
	}

	// Non-phi slot with truncated incoming EdgeState.Origins must still fail closed with invalid_input.
	e0 := methodir.EdgeID{From: 1, To: 10, Kind: core.EdgeFallthrough}
	e1 := methodir.EdgeID{From: 5, To: 10, Kind: core.EdgeTaken}
	badFn := &Function{
		Blocks: []BlockFrame{{
			Reachable: true,
			ID:        1,
			First:     10,
			In:        frametransfer.Frame{Locals: []frametransfer.Type{{Kind: frametransfer.Int}}},
			InOrig:    []Origin{{Kind: OriginParam, Slot: 0}}, // NOT OriginPhi
		}},
		EdgeStates: map[methodir.EdgeID]EdgeState{
			e0: {Frame: frametransfer.Frame{Locals: []frametransfer.Type{{Kind: frametransfer.Int}}}, Origins: []Origin{{Kind: OriginParam, Slot: 0}}},
			e1: {Frame: frametransfer.Frame{Locals: []frametransfer.Type{{Kind: frametransfer.Int}}}, Origins: nil}, // missing origin!
		},
		inEdges:     []methodir.Edge{{ID: e0, From: 1, To: 10}, {ID: e1, From: 5, To: 10}},
		inOff:       []int32{0, 2},
		blockIdxMap: map[uint16]int{10: 0},
	}
	if err := assignPhis(badFn, nil); err == nil {
		t.Fatal("assignPhis must fail closed when a reachable predecessor lacks a non-phi slot origin")
	}
}
