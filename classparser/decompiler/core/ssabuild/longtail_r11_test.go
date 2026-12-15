package ssabuild

import (
	"slices"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
)

func TestSimplifyPhiCopiesWithMemoryRewritesInPlaceZeroClone(t *testing.T) {
	phi := Origin{Kind: OriginPhi}
	param := Origin{Kind: OriginParam, Slot: 2}
	shared := []Origin{phi, param, phi}
	origPtr := &shared[0]
	edge := methodir.EdgeID{Kind: core.EdgeTaken}

	fn := &Function{
		Blocks:       []BlockFrame{{InOrig: shared[:1], OutOrig: shared}},
		Phis:         []Phi{{Slot: SlotKey{Local: true}, Operands: []PhiOperand{{Origin: param}}}},
		Instructions: []InstructionValues{{BeforeOrigins: shared, Uses: shared[1:2], Results: shared[2:]}},
		EdgeStates:   map[methodir.EdgeID]EdgeState{edge: {Origins: shared[:2]}},
	}
	mem := newRetainedMemory(1<<20, nil)
	if err := simplifyPhiCopiesWithMemory(fn, nil, mem); err != nil {
		t.Fatal(err)
	}
	if &fn.Blocks[0].OutOrig[0] != origPtr || &fn.Instructions[0].BeforeOrigins[0] != origPtr {
		t.Fatal("expected Build-owned origin slice to be rewritten in place without cloning")
	}
	want := []Origin{param, param, param}
	if !slices.Equal(fn.Blocks[0].OutOrig, want) ||
		!slices.Equal(fn.Blocks[0].InOrig, []Origin{param}) ||
		!slices.Equal(fn.Instructions[0].Uses, []Origin{param}) ||
		!slices.Equal(fn.Instructions[0].Results, []Origin{param}) ||
		!slices.Equal(fn.EdgeStates[edge].Origins, []Origin{param, param}) ||
		len(fn.Phis) != 0 {
		t.Fatalf("in-place rewrite mismatch: out=%v in=%v phis=%d", fn.Blocks[0].OutOrig, fn.Blocks[0].InOrig, len(fn.Phis))
	}
}
