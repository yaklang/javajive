package core_test

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler"
	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

func TestActiveSSATierOneProductionBridge(t *testing.T) {
	makeMethod := func(code []byte, desc string) *core.Decompiler {
		d := core.NewDecompiler(code, nil)
		d.FunctionContext.ClassName = "Probe"
		d.FunctionContext.FunctionName = "run"
		d.FunctionContext.CurrentMethodDesc = desc
		typ, err := types.ParseMethodDescriptor(desc)
		if err != nil {
			t.Fatal(err)
		}
		d.FunctionType = typ.FunctionType()
		d.FunctionContext.IsStatic = true
		d.Work = workbudget.New(nil, workbudget.Limits{})
		return d
	}
	for _, tc := range []struct {
		name, owner                string
		captures, receiver, active bool
	}{
		{"run", "Probe", false, false, true}, {"<clinit>", "Probe", false, false, true},
		{"<init>", "Probe", false, false, false}, {"lambda$body", "Probe", false, false, false},
		{"run", "Probe$1", false, false, false}, {"run", "Probe$Inner", false, false, true},
		{"run", "Probe", true, false, false}, {"run", "Probe", false, true, false},
	} {
		d := makeMethod([]byte{core.OP_RETURN}, "()V")
		d.FunctionContext.ClassName = tc.owner
		d.FunctionContext.FunctionName = tc.name
		if tc.captures {
			d.LambdaCaptureOrderSlots = []int{0}
		}
		d.LambdaReceiverCapture = tc.receiver
		_, err := decompiler.ParseBytesCode(d)
		if err != nil || (d.ActiveSSA != nil) != tc.active {
			t.Errorf("%+v active=%v err=%v", tc, d.ActiveSSA != nil, err)
		}
	}
	t.Run("identity receiver", func(t *testing.T) {
		d := makeMethod([]byte{core.OP_ALOAD_0, core.OP_ASTORE_0, core.OP_ALOAD_0, core.OP_ARETURN}, "()LProbe;")
		d.FunctionContext.IsStatic = false
		_, err := decompiler.ParseBytesCode(d)
		p := d.ActiveSSA
		if err != nil || p == nil || !p.IsIdentityThisStore(1) || !p.IsThisRead[0] || !p.IsThisRead[2] || p.NeedsReceiverLocal {
			t.Fatalf("receiver plan=%+v err=%v", p, err)
		}
	})
	t.Run("dead writes", func(t *testing.T) {
		d := makeMethod([]byte{core.OP_ICONST_0, core.OP_ISTORE_1, core.OP_ICONST_1, core.OP_ISTORE_1, core.OP_RETURN}, "()V")
		_, err := decompiler.ParseBytesCode(d)
		if err != nil || d.ActiveSSA == nil || !d.ActiveSSA.DeadLocalStorePCs[1] || !d.ActiveSSA.DeadLocalStorePCs[3] {
			t.Fatalf("dead store plan=%+v err=%v", d.ActiveSSA, err)
		}
	})
	t.Run("exception handler", func(t *testing.T) {
		d := makeMethod([]byte{core.OP_ACONST_NULL, core.OP_ATHROW, core.OP_POP, core.OP_RETURN}, "()V")
		d.SSATier = core.SSATier1ExceptionFreeReducible
		d.ExceptionTable = []*core.ExceptionTableEntry{{StartPc: 0, EndPc: 2, HandlerPc: 2}}
		_, _ = decompiler.ParseBytesCode(d)
		if d.ActiveSSA != nil {
			t.Fatal("exception handler was admitted to tier one")
		}
	})
	t.Run("tier two exception lowering", func(t *testing.T) {
		code := []byte{
			core.OP_BIPUSH, 7, core.OP_ISTORE_1,
			core.OP_ICONST_1, core.OP_ILOAD_0, core.OP_IDIV, core.OP_POP,
			core.OP_BIPUSH, 11, core.OP_ISTORE_1,
			core.OP_ICONST_1, core.OP_ILOAD_0, core.OP_IDIV, core.OP_IRETURN,
			core.OP_ASTORE_2, core.OP_ILOAD_1, core.OP_IRETURN,
		}
		d := makeMethod(code, "(I)I")
		d.ExceptionTable = []*core.ExceptionTableEntry{{StartPc: 3, EndPc: 14, HandlerPc: 14}}
		_, err := decompiler.ParseBytesCode(d)
		if err != nil || d.ActiveSSA == nil {
			t.Fatalf("tier two plan missing: %v", err)
		}
		if _, ok := d.ActiveSSA.CatchAtHandlerPC(14); !ok {
			t.Fatalf("missing handler catch binding at 14: %+v", d.ActiveSSA.Exception)
		}
		if _, ok := d.ActiveSSA.SiteAtPC(5); !ok {
			t.Fatalf("missing pre-throw spill site at 5: %+v", d.ActiveSSA.Exception)
		}
		if !d.ActiveSSA.LoadReadsPhi[15] {
			t.Fatalf("handler load at 15 must observe live local phi")
		}
	})
	// Both the initial constant and the backedge value reach the read at PC 6.
	d := makeMethod([]byte{core.OP_ICONST_0, core.OP_ISTORE_1, core.OP_ILOAD_0, core.OP_IFLE, 0, 13, core.OP_ILOAD_1, core.OP_POP, core.OP_ILOAD_0, core.OP_ISTORE_1, core.OP_IINC, 0, 255, core.OP_GOTO, 255, 245, core.OP_RETURN}, "(I)V")
	_, err := decompiler.ParseBytesCode(d)
	if err != nil || d.ActiveSSA == nil {
		t.Fatalf("missing production plan: %v", err)
	}
	p := d.ActiveSSA
	if !p.LoadReadsPhi[6] || p.LoadOriginByPC[6].Kind != ssabuild.OriginPhi || p.Webs[p.LoadWebByPC[6]].VariableID == nil || !p.StoreFeedsPhi[1] || !p.StoreFeedsPhi[9] {
		t.Fatalf("incomplete phi evidence: %+v", p)
	}
	if d.Work.Used(workbudget.CounterAnalysisUpdates) == 0 {
		t.Fatal("analysis work was not charged")
	}
	d = makeMethod([]byte{core.OP_RETURN}, "()V")
	d.MaxAnalysisUpdates = 1
	_, err = decompiler.ParseBytesCode(d)
	if !workbudget.Is(err) || d.ActiveSSA != nil {
		t.Fatalf("budget failure published plan: %v", err)
	}
}
