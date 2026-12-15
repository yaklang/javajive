package decompiler

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestBuildActiveSSAStagedReleasePreservesLocalBindings(t *testing.T) {
	// Branching + loop method exercising buildActiveSSA end-to-end after
	// releasing low/co/ts and per-instruction frame/origin payloads prior to
	// destinationBindings.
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
		core.OP_ISTORE_1,
		core.OP_IINC, 0, 0xff,
		core.OP_ILOAD_0,
		core.OP_IFGT, 0xff, 0xf8,
		core.OP_ILOAD_1,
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
	plan, err := buildActiveSSA(core.ShadowIRRequest{
		CFG:        cfg,
		Limits:     core.CodeLimits{Present: true, MaxLocals: 8, MaxStack: 4},
		ClassName:  "Example",
		MethodName: "loopSum",
		Descriptor: "(I)I",
		Bytecode:   code,
		IsStatic:   true,
		D:          d,
	})
	if err != nil {
		t.Fatalf("buildActiveSSA: %v", err)
	}
	if plan == nil {
		t.Fatal("buildActiveSSA returned nil plan")
	}
	// PC 5 and PC 10 both store slot 1 before joining into the loop; PC 14 updates slot 1.
	w5, ok5 := plan.StoreWebByPC[5]
	w10, ok10 := plan.StoreWebByPC[10]
	w14, ok14 := plan.StoreWebByPC[14]
	w22, ok22 := plan.LoadWebByPC[22]
	if !ok5 || !ok10 || !ok14 || !ok22 {
		t.Fatalf("expected webs at pc 5,10,14,22; got ok=%v,%v,%v,%v", ok5, ok10, ok14, ok22)
	}
	if w5 != w10 || w10 != w14 || w14 != w22 {
		t.Fatalf("expected unified slot-1 web across branch+loop: %d %d %d %d", w5, w10, w14, w22)
	}
}
