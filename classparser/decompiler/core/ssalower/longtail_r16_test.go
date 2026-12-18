package ssalower

import (
	"reflect"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
)

func TestRegistryLocalsGenDedupMatchesUnoptimizedAndGuardsClonedLocals(t *testing.T) {
	// Method with repeated stack push/pop sequences and local updates across branches:
	//   0: iload_0
	//   1: iconst_1
	//   2: iadd
	//   3: pop          (pop back to 0)
	//   4: iload_0
	//   5: ifeq 13
	//   8: iconst_2
	//   9: istore_1
	//  10: goto 15
	//  13: iconst_3
	//  14: istore_1
	//  15: iload_1
	//  16: iload_0
	//  17: iadd
	//  18: ireturn
	code := []byte{
		core.OP_ILOAD_0,    // 0
		core.OP_ICONST_1,   // 1
		core.OP_IADD,       // 2
		core.OP_POP,        // 3
		core.OP_ILOAD_0,    // 4
		core.OP_IFEQ, 0, 8, // 5..7 -> 13
		core.OP_ICONST_2,   // 8
		core.OP_ISTORE_1,   // 9
		core.OP_GOTO, 0, 5, // 10..12 -> 15
		core.OP_ICONST_3, // 13
		core.OP_ISTORE_1, // 14
		core.OP_ILOAD_1,  // 15
		core.OP_ILOAD_0,  // 16
		core.OP_IADD,     // 17
		core.OP_IRETURN,  // 18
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
		Name:       "pushPopBranches",
		Descriptor: "(I)I",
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
	if fn.MaxLocalsGen == 0 {
		t.Fatal("expected ssabuild.Build to populate MaxLocalsGen > 0")
	}
	// Non-writing instructions inside the entry block (PC 0..5) must share one LocalsGen.
	gen0 := fn.Instructions[0].BeforeLocalsGen
	if gen0 == 0 {
		t.Fatal("expected entry instruction BeforeLocalsGen > 0")
	}
	for _, rec := range fn.Instructions {
		if rec.PC <= 5 && rec.BeforeLocalsGen != gen0 {
			t.Fatalf("pc %d BeforeLocalsGen = %d, want %d (shared across stack-only ops)", rec.PC, rec.BeforeLocalsGen, gen0)
		}
	}

	regFast, err := registryForWithCounter(fn, nil)
	if err != nil {
		t.Fatalf("registryForWithCounter(fast): %v", err)
	}
	// Compare against disabling LocalsGen cache (MaxLocalsGen = 0).
	savedMax := fn.MaxLocalsGen
	fn.MaxLocalsGen = 0
	regFull, err := registryForWithCounter(fn, nil)
	fn.MaxLocalsGen = savedMax
	if err != nil {
		t.Fatalf("registryForWithCounter(full): %v", err)
	}
	if !reflect.DeepEqual(regFast.Info, regFull.Info) {
		t.Fatalf("LocalsGen fast-path registry info diverged from full scan")
	}

	// Guard test: if a caller clones a frame's Locals slice and mutates an entry
	// without clearing BeforeLocalsGen, the backing-pointer guard must detect it.
	cloned := fn.Instructions[4].Before.Clone()
	cloned.Locals[1] = frametransfer.Type{Kind: frametransfer.Float}
	origFrame := fn.Instructions[4].Before
	origOrigins := fn.Instructions[4].BeforeOrigins
	mutOrig := append([]ssabuild.Origin(nil), origOrigins...)
	mutOrig[1] = ssabuild.Origin{Kind: ssabuild.OriginParam, Slot: 77}
	fn.Instructions[4].Before = cloned
	fn.Instructions[4].BeforeOrigins = mutOrig
	regMut, err := registryForWithCounter(fn, nil)
	fn.Instructions[4].Before = origFrame
	fn.Instructions[4].BeforeOrigins = origOrigins
	if err != nil {
		t.Fatalf("registryForWithCounter(mutated clone): %v", err)
	}
	if _, err := regMut.Lookup(OriginKey(ssabuild.Origin{Kind: ssabuild.OriginParam, Slot: 77})); err != nil {
		t.Fatalf("expected pointer guard to detect cloned/mutated Locals slice despite stale LocalsGen: %v", err)
	}
}
