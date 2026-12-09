package ssabuild

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
)

func TestLongtailWave2TransferOriginsSpillAndShuffle(t *testing.T) {
	// Stack depth 20 exceeds the [16]originValue and [16]Origin stack buffers.
	f := frametransfer.NewFrame(1)
	f.Locals[0] = frametransfer.T(frametransfer.Int)
	origins := make([]Origin, 0, 21)
	origins = append(origins, Origin{Kind: OriginParam, Slot: 0})
	for i := 0; i < 20; i++ {
		f.Stack = append(f.Stack, frametransfer.T(frametransfer.Int))
		origins = append(origins, Origin{Kind: OriginConst, PC: uint16(i + 1)})
	}

	after, out, rec := originStep(t, f, origins, methodir.Instr{PC: 50, Opcode: core.OP_IADD, Local: -1})
	if len(after.Stack) != 19 || len(out) != 20 {
		t.Fatalf("unexpected stack/origin length after IADD: stack=%d origins=%d", len(after.Stack), len(out))
	}
	if len(rec.Uses) != 2 || rec.Uses[0].PC != 19 || rec.Uses[1].PC != 20 {
		t.Fatalf("unexpected IADD uses: %+v", rec.Uses)
	}
	wantRes := Origin{Kind: OriginInstr, PC: 50, Slot: 0}
	if len(rec.Results) != 1 || rec.Results[0] != wantRes || out[len(out)-1] != wantRes {
		t.Fatalf("unexpected IADD result: rec=%+v top=%+v", rec.Results, out[len(out)-1])
	}

	// Verify Build produces identical normalized SSA with Shuffle: false (no RNG alloc) vs Shuffle: true.
	code := []byte{
		core.OP_ILOAD_0, core.OP_IFEQ, 0, 8,
		core.OP_ICONST_1, core.OP_ISTORE_1, core.OP_GOTO, 0, 5,
		core.OP_ICONST_2, core.OP_ISTORE_1,
		core.OP_ILOAD_1, core.OP_IRETURN,
	}
	ir := irOf(t, code, "(I)I", nil)
	fnDet, err := Build(ir, Options{Shuffle: false})
	if err != nil {
		t.Fatalf("Build(Shuffle=false) failed: %v", err)
	}
	fnShuf, err := Build(ir, Options{Shuffle: true, ShuffleSeed: 42})
	if err != nil {
		t.Fatalf("Build(Shuffle=true) failed: %v", err)
	}
	if fnDet.Normalize() != fnShuf.Normalize() {
		t.Fatalf("Shuffle=false vs Shuffle=true mismatch:\n%s\nvs\n%s", fnDet.Normalize(), fnShuf.Normalize())
	}
}
