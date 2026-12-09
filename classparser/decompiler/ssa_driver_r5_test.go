package decompiler

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
)

func TestDestinationBindingsDenseAndWorkBudget(t *testing.T) {
	// Branching method with entry param slot 0 and local store/load on slot 1:
	//   0: iload_0
	//   1: ifeq 9
	//   4: iconst_1
	//   5: istore_1
	//   6: goto 11
	//   9: iconst_2
	//  10: istore_1
	//  11: iload_1
	//  12: iload_0
	//  13: iadd
	//  14: ireturn
	code := []byte{
		core.OP_ILOAD_0,
		core.OP_IFEQ, 0, 8,
		core.OP_ICONST_1,
		core.OP_ISTORE_1,
		core.OP_GOTO, 0, 5,
		core.OP_ICONST_2,
		core.OP_ISTORE_1,
		core.OP_ILOAD_1,
		core.OP_ILOAD_0,
		core.OP_IADD,
		core.OP_IRETURN,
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
		Name:       "choose",
		Descriptor: "(I)I",
		Bytecode:   code,
		IsStatic:   true,
	}, d)
	if err != nil {
		t.Fatalf("methodir.BuildFromCFG: %v", err)
	}
	fn, err := ssabuild.Build(ir, ssabuild.Options{})
	if err != nil {
		t.Fatalf("ssabuild.Build: %v", err)
	}
	plan := &core.ActiveSSAPlan{
		StoreWebByPC: map[uint16]int{5: 1, 10: 1},
		LoadWebByPC:  map[uint16]int{0: 0, 11: 1, 12: 0},
	}
	ctr := &ssabuild.LimitCounter{Max: 10000}
	owners, entry, err := destinationBindings(fn, plan, ctr)
	if err != nil {
		t.Fatalf("destinationBindings: %v", err)
	}
	if len(owners) != 5 {
		t.Fatalf("owners len = %d, want 5 (%v)", len(owners), owners)
	}
	// Slot 1 stores at PC 5 and PC 10 both feed load at PC 11 -> single equivalence class, not entry.
	if owners[5] != owners[10] || owners[10] != owners[11] {
		t.Fatalf("slot 1 stores/load not unified: pc5=%d pc10=%d pc11=%d", owners[5], owners[10], owners[11])
	}
	if entry[owners[11]] {
		t.Fatalf("slot 1 web must not be marked as entry parameter")
	}
	// Slot 0 loads at PC 0 and PC 12 read method entry parameter -> unified, distinct from slot 1, and marked entry.
	if owners[0] != owners[12] || owners[0] == owners[11] || !entry[owners[0]] {
		t.Fatalf("slot 0 parameter loads mismatch: pc0=%d pc12=%d pc11=%d entry=%v", owners[0], owners[12], owners[11], entry[owners[0]])
	}
	// Tiny work counter must fail closed.
	if _, _, err := destinationBindings(fn, plan, &ssabuild.LimitCounter{Max: 1}); err == nil {
		t.Fatal("expected work-limit error under Max=1")
	}
}
