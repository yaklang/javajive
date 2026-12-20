package decompiler

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
)

func TestDestinationBindingsMultiSlotAndWideReclamation(t *testing.T) {
	// Static method (IJ)J:
	//   slot 0: int param
	//   slot 1..2: long param
	//   slot 3..4: wide long local written on two branches and read after merge
	//   slot 5: int local written in a loop
	// Bytecode:
	//   0: iload_0
	//   1: ifeq 10
	//   4: lload_1
	//   5: lstore_3
	//   6: goto 13
	//  10: lconst_1
	//  11: lstore_3
	//  12: nop
	//  13: lload_3
	//  14: lload_1
	//  15: ladd
	//  16: lreturn
	code := []byte{
		core.OP_ILOAD_0,    // 0
		core.OP_IFEQ, 0, 9, // 1..3 -> 10
		core.OP_LLOAD_1,    // 4
		core.OP_LSTORE_3,   // 5
		core.OP_GOTO, 0, 7, // 6..8 -> 13
		core.OP_NOP,      // 9
		core.OP_LCONST_1, // 10
		core.OP_LSTORE_3, // 11
		core.OP_NOP,      // 12
		core.OP_LLOAD_3,  // 13
		core.OP_LLOAD_1,  // 14
		core.OP_LADD,     // 15
		core.OP_LRETURN,  // 16
	}
	d := core.NewDecompiler(code, nil)
	d.FunctionContext.IsStatic = true
	if err := d.ParseOpcode(); err != nil {
		t.Fatalf("ParseOpcode: %v", err)
	}
	cfg, err := d.BuildSemanticCFG()
	if err != nil {
		t.Fatalf("BuildSemanticCFG: %v", err)
	}
	ir, err := methodir.BuildFromCFG(cfg, methodir.MethodMeta{
		ClassName:  "Example",
		Name:       "wideMerge",
		Descriptor: "(IJ)J",
		Bytecode:   code,
		IsStatic:   true,
	}, d)
	if err != nil {
		t.Fatalf("BuildFromCFG: %v", err)
	}
	fn, err := ssabuild.Build(ir, ssabuild.Options{})
	if err != nil {
		t.Fatalf("ssabuild.Build: %v", err)
	}
	plan := &core.ActiveSSAPlan{
		StoreWebByPC: map[uint16]int{5: 10, 11: 10},
		LoadWebByPC:  map[uint16]int{0: 1, 4: 2, 13: 10, 14: 2},
	}
	owners, entry, err := destinationBindings(fn, plan, &ssabuild.LimitCounter{Max: 10000})
	if err != nil {
		t.Fatalf("destinationBindings: %v", err)
	}
	if owners[5] != owners[11] || owners[11] != owners[13] {
		t.Fatalf("wide local slot 3 stores/load not unified: pc5=%d pc11=%d pc13=%d", owners[5], owners[11], owners[13])
	}
	if entry[owners[13]] {
		t.Fatal("slot 3 local must not be marked as entry parameter")
	}
	if owners[4] != owners[14] || !entry[owners[4]] {
		t.Fatalf("wide param slot 1 loads mismatch: pc4=%d pc14=%d entry=%v", owners[4], owners[14], entry[owners[4]])
	}
	if !entry[owners[0]] || owners[0] == owners[4] || owners[0] == owners[13] || owners[4] == owners[13] {
		t.Fatalf("distinct slots collided: pc0=%d pc4=%d pc13=%d", owners[0], owners[4], owners[13])
	}
	if _, _, err := destinationBindings(fn, plan, &ssabuild.LimitCounter{Max: 1}); err == nil {
		t.Fatal("expected work budget failure under Max=1")
	}
}
