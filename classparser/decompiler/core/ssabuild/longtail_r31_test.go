package ssabuild

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
)

func TestLongtailR31CSRPhiCopiesAndBindValuesScannedPrefix(t *testing.T) {
	t.Run("csr_kosaraju_collapses_cyclic_copy_scc_and_self_loops", func(t *testing.T) {
		p0 := Origin{Kind: OriginParam, Slot: 0}
		phi1 := Origin{Kind: OriginPhi, PC: 10, Slot: 0, Aux: 1}
		phi2 := Origin{Kind: OriginPhi, PC: 20, Slot: 0, Aux: 2}
		phi3 := Origin{Kind: OriginPhi, PC: 30, Slot: 0, Aux: 3}
		e1 := methodir.EdgeID{From: 0, To: 1}
		e2 := methodir.EdgeID{From: 2, To: 1}
		e3 := methodir.EdgeID{From: 1, To: 2}
		e4 := methodir.EdgeID{From: 2, To: 2}
		e5 := methodir.EdgeID{From: 2, To: 3}
		e6 := methodir.EdgeID{From: 3, To: 3}

		fn := &Function{
			Blocks: []BlockFrame{
				{ID: 1, First: 10, Reachable: true, In: frametransfer.NewFrame(1), InOrig: []Origin{phi1}, OutOrig: []Origin{phi1}},
				{ID: 2, First: 20, Reachable: true, In: frametransfer.NewFrame(1), InOrig: []Origin{phi2}, OutOrig: []Origin{phi2}},
				{ID: 3, First: 30, Reachable: true, In: frametransfer.NewFrame(1), InOrig: []Origin{phi3}, OutOrig: []Origin{phi3}},
			},
			Phis: []Phi{
				// phi1 <-> phi2 form a 2-cycle whose sole external operand is p0.
				{ID: 1, Block: 1, Slot: SlotKey{Local: true, Index: 0}, Operands: []PhiOperand{{Edge: e1, Origin: p0}, {Edge: e2, Origin: phi2}}},
				{ID: 2, Block: 2, Slot: SlotKey{Local: true, Index: 0}, Operands: []PhiOperand{{Edge: e3, Origin: phi1}, {Edge: e4, Origin: phi2}}},
				// phi3 depends on phi2 and itself -> also collapses to p0.
				{ID: 3, Block: 3, Slot: SlotKey{Local: true, Index: 0}, Operands: []PhiOperand{{Edge: e5, Origin: phi2}, {Edge: e6, Origin: phi3}}},
			},
			Instructions: []InstructionValues{
				{PC: 30, BeforeOrigins: []Origin{phi3}, Uses: []Origin{phi3}},
			},
			EdgeStates: map[methodir.EdgeID]EdgeState{
				e1: {Origins: []Origin{phi1}},
			},
		}
		if err := simplifyPhiCopiesWithMemory(fn, nil, nil); err != nil {
			t.Fatalf("simplifyPhiCopiesWithMemory: %v", err)
		}
		if len(fn.Phis) != 0 {
			t.Fatalf("expected all redundant cyclic phis eliminated, remaining=%d", len(fn.Phis))
		}
		if fn.Instructions[0].Uses[0] != p0 || fn.Instructions[0].BeforeOrigins[0] != p0 {
			t.Fatalf("expected instruction origins rewritten to p0, got uses=%v before=%v", fn.Instructions[0].Uses, fn.Instructions[0].BeforeOrigins)
		}
		if fn.Blocks[2].InOrig[0] != p0 || fn.EdgeStates[e1].Origins[0] != p0 {
			t.Fatalf("expected block and edge origins rewritten to p0")
		}
	})

	t.Run("bindValues_handles_shared_growing_origin_slices", func(t *testing.T) {
		p0 := Origin{Kind: OriginParam, Slot: 0}
		i1 := Origin{Kind: OriginInstr, PC: 1}
		i2 := Origin{Kind: OriginInstr, PC: 2}
		backing := []Origin{p0, i1, i2}
		fn := &Function{
			Blocks: []BlockFrame{
				{ID: 0, First: 0, Reachable: true, InOrig: backing[:1], OutOrig: backing[:3]},
			},
			Instructions: []InstructionValues{
				{PC: 1, BeforeOrigins: backing[:1], Results: []Origin{i1}},
				{PC: 2, BeforeOrigins: backing[:2], Uses: []Origin{i1}, Results: []Origin{i2}},
				{PC: 3, BeforeOrigins: backing[:3], Uses: []Origin{i2}},
			},
			EdgeStates: map[methodir.EdgeID]EdgeState{},
		}
		if err := bindValues(fn, nil); err != nil {
			t.Fatalf("bindValues: %v", err)
		}
		if len(fn.Values) != 3 {
			t.Fatalf("expected 3 bound values (p0, i1, i2), got %d: %+v", len(fn.Values), fn.Values)
		}
		if len(fn.Instructions[2].UseIDs) != 1 || fn.Instructions[2].UseIDs[0] == 0 {
			t.Fatalf("expected non-zero UseID for i2, got %+v", fn.Instructions[2].UseIDs)
		}
	})
}
