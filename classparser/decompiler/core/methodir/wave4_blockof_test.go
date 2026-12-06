package methodir

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestWave4BlockOfIndexedMatchesLinearScan(t *testing.T) {
	code := []byte{
		byte(core.OP_ILOAD_0),
		byte(core.OP_IFEQ), 0x00, 0x06,
		byte(core.OP_ICONST_1),
		byte(core.OP_IRETURN),
		byte(core.OP_ICONST_0),
		byte(core.OP_IRETURN),
	}
	d := core.NewDecompiler(code, nil)
	if err := d.ParseOpcode(); err != nil {
		t.Fatalf("ParseOpcode: %v", err)
	}
	cfg, err := d.BuildSemanticCFG()
	if err != nil {
		t.Fatalf("BuildSemanticCFG: %v", err)
	}
	ir, err := BuildFromCFG(cfg, MethodMeta{Descriptor: "(I)I"}, d)
	if err != nil {
		t.Fatalf("BuildFromCFG: %v", err)
	}
	if len(ir.instrBlock) != len(ir.Instrs) {
		t.Fatalf("instrBlock len = %d, want %d", len(ir.instrBlock), len(ir.Instrs))
	}
	for _, b := range ir.Blocks {
		for _, id := range b.InstrIDs {
			got, ok := ir.BlockOf(id)
			if !ok || got.ID != b.ID {
				t.Fatalf("BlockOf(%d) = (%d, %v), want (%d, true)", id, got.ID, ok, b.ID)
			}
		}
	}
	if _, ok := ir.BlockOf(InstrID(9999)); ok {
		t.Fatal("expected BlockOf(9999) = false")
	}
}
