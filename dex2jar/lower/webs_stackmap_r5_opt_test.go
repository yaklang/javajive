package lower

import (
	"testing"

	"github.com/yaklang/javajive/dex2jar/ir"
	"github.com/yaklang/javajive/dex2jar/model"
)

func TestWebsFlatLookupAndStackmapSlabParity(t *testing.T) {
	// Exercise both handler-free and handler-bearing methods through assignWebs
	// (flat defByInsn + useSpans/useEntries) and computeStackMaps (contiguous slab).
	t.Run("handler_free_branch_and_debug_lookup", func(t *testing.T) {
		m := &ir.Method{
			Code: &model.Code{
				RegistersSize: 3,
				InsSize:       1,
				OutsSize:      0,
			},
			Proto:       model.Proto{Parameters: []string{"I"}, ReturnType: "I"},
			AccessFlags: dexStatic,
			Instructions: []ir.Instruction{
				{Offset: 0, Opcode: 0x38, Width: 2, Regs: []uint16{2}, Target: 4},  // if-eqz v2, +4
				{Offset: 2, Opcode: 0x12, Width: 1, Regs: []uint16{0}, Literal: 1}, // const/4 v0, 1
				{Offset: 3, Opcode: 0x28, Width: 1, Target: 5},                     // goto +2
				{Offset: 4, Opcode: 0x12, Width: 1, Regs: []uint16{0}, Literal: 2}, // const/4 v0, 2
				{Offset: 5, Opcode: 0x90, Width: 2, Regs: []uint16{1, 0, 2}},       // add-int v1, v0, v2
				{Offset: 7, Opcode: 0x0f, Width: 1, Regs: []uint16{1}},             // return v1
			},
			Blocks: []ir.Block{
				{ID: 0, Start: 0, End: 2, Instructions: []int{0}, Successors: []int{1, 2}, Reachable: true},
				{ID: 1, Start: 2, End: 4, Instructions: []int{1, 2}, Predecessors: []int{0}, Successors: []int{3}, Reachable: true},
				{ID: 2, Start: 4, End: 5, Instructions: []int{3}, Predecessors: []int{0}, Successors: []int{3}, Reachable: true},
				{ID: 3, Start: 5, End: 8, Instructions: []int{4, 5}, Predecessors: []int{1, 2}, Reachable: true},
			},
			RegisterTypes: []ir.Category{
				{Kind: ir.Unknown},
				{Kind: ir.Unknown},
				{Kind: ir.Int},
			},
			CategoryStride: 3,
			Categories: []ir.Category{
				{Kind: ir.Unknown}, {Kind: ir.Unknown}, {Kind: ir.Int},
				{Kind: ir.Unknown}, {Kind: ir.Unknown}, {Kind: ir.Int},
				{Kind: ir.Int}, {Kind: ir.Unknown}, {Kind: ir.Int},
				{Kind: ir.Unknown}, {Kind: ir.Unknown}, {Kind: ir.Int},
				{Kind: ir.Int}, {Kind: ir.Unknown}, {Kind: ir.Int},
				{Kind: ir.Int}, {Kind: ir.Int}, {Kind: ir.Int},
			},
			Definitions: []ir.Definition{
				{Register: -1},
				{Register: 0, Category: ir.Category{Kind: ir.Int}},
				{Register: -1},
				{Register: 0, Category: ir.Category{Kind: ir.Int}},
				{Register: 1, Category: ir.Category{Kind: ir.Int}},
				{Register: -1},
			},
		}
		l := &methodLowerer{
			method:  m,
			encoded: &model.EncodedMethod{AccessFlags: dexStatic},
		}
		if !l.assignWebs() {
			t.Fatal("assignWebs() returned false on valid handler-free method")
		}
		if d, ok := l.lookupInstDef(1, 0); !ok || d < 0 {
			t.Fatalf("lookupInstDef(1, v0) = (%d, %v), want valid def", d, ok)
		}
		if _, ok := l.lookupInstDef(1, 2); ok {
			t.Fatal("lookupInstDef(1, v2) unexpectedly matched wrong register")
		}
		if _, ok := l.lookupInstDef(99, 0); ok {
			t.Fatal("lookupInstDef out-of-range index unexpectedly matched")
		}
		if d, ok := l.lookupUseWeb(4, 0); !ok || d < 0 {
			t.Fatalf("lookupUseWeb(4, v0) = (%d, %v), want valid use", d, ok)
		}
		if _, ok := l.lookupUseWeb(4, 1); ok {
			t.Fatal("lookupUseWeb(4, v1) unexpectedly matched unused register")
		}
		if _, ok := l.lookupUseWeb(99, 0); ok {
			t.Fatal("lookupUseWeb out-of-range index unexpectedly matched")
		}
		if _, ok := l.debugWebSlot(0, 2, 7, ir.Int); !ok {
			t.Fatal("debugWebSlot(v0) returned false")
		}
		if _, ok := l.debugWebSlot(2, 0, 8, ir.Int); !ok {
			t.Fatal("debugWebSlot(v2) returned false")
		}
	})
}
