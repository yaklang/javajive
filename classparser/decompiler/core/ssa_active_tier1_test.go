package core_test

import (
	"slices"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler"
	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

func TestActiveSSATierOneProductionBridge(t *testing.T) {
	makeMethod := func(code []byte, desc string, pool ...func(int) values.JavaValue) *core.Decompiler {
		var getter func(int) values.JavaValue
		if len(pool) > 0 {
			getter = pool[0]
		}
		d := core.NewDecompiler(code, getter)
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
		d.SSATier = core.SSATier1ExceptionFreeReducible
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
	t.Run("tier three constructors lambdas and anon", func(t *testing.T) {
		for _, tc := range []struct {
			name, owner        string
			captures, receiver bool
		}{
			{"<init>", "Probe", false, false},
			{"lambda$body", "Probe", false, false},
			{"run", "Probe$1", false, false},
			{"run", "Probe", true, false},
			{"run", "Probe", false, true},
		} {
			d := makeMethod([]byte{core.OP_RETURN}, "()V")
			if tc.name == "<init>" {
				super, _ := types.ParseMethodDescriptor("()V")
				d = core.NewDecompiler([]byte{core.OP_ALOAD_0, core.OP_INVOKESPECIAL, 0, 1, core.OP_RETURN}, func(int) values.JavaValue {
					return values.NewJavaClassMember("java/lang/Object", "<init>", "()V", super)
				})
				d.CodeLimits.DirectSuperClass = "java/lang/Object"
				d.FunctionContext.CurrentMethodDesc = "()V"
				d.FunctionType = super.FunctionType()
				d.FunctionContext.IsStatic = false
				d.Work = workbudget.New(nil, workbudget.Limits{})
			}
			d.FunctionContext.ClassName = tc.owner
			d.FunctionContext.FunctionName = tc.name
			if tc.captures {
				d.LambdaCaptureOrderSlots = []int{0}
			}
			d.LambdaReceiverCapture = tc.receiver
			_, err := decompiler.ParseBytesCode(d)
			if err != nil || d.ActiveSSA == nil {
				t.Fatalf("%+v missing tier three plan: active=%v err=%v", tc, d.ActiveSSA != nil, err)
			}
		}
	})
	t.Run("tier three immutable lambda capture slot", func(t *testing.T) {
		// Capture param in slot 0 participates in a loop phi with a written backedge;
		// ImmutableParamSlots must keep the capture param out of the written phi web.
		code := []byte{
			core.OP_ILOAD_0, core.OP_IFLE, 0, 10,
			core.OP_ILOAD_0, core.OP_ICONST_1, core.OP_ISUB, core.OP_ISTORE_0,
			core.OP_GOTO, 255, 248,
			core.OP_ILOAD_0, core.OP_IRETURN,
		}
		d := makeMethod(code, "(I)I")
		d.FunctionContext.FunctionName = "lambda$loop$0"
		d.LambdaCaptureOrderSlots = []int{0}
		_, err := decompiler.ParseBytesCode(d)
		if err != nil || d.ActiveSSA == nil {
			t.Fatalf("lambda capture plan missing: %v", err)
		}
		for _, w := range d.ActiveSSA.Webs {
			if w.ParamSlot == 0 && len(w.Members) > 1 {
				t.Fatalf("immutable lambda capture slot merged into written web: %+v", w)
			}
		}
	})
	t.Run("tier four irreducible cfg admission", func(t *testing.T) {
		// Two-entry irreducible loop: if (p > 0) goto L2; L1: p--; L2: if (p > 0) goto L1; return p;
		code := []byte{
			core.OP_ILOAD_0, core.OP_IFGT, 0, 6,
			core.OP_IINC, 0, 255,
			core.OP_ILOAD_0, core.OP_IFGT, 255, 252,
			core.OP_ILOAD_0, core.OP_IRETURN,
		}
		d := makeMethod(code, "(I)I")
		d.SSATier = core.SSATier3ConstructorsLambdasAnon
		_, _ = decompiler.ParseBytesCode(d)
		if d.ActiveSSA != nil {
			t.Fatal("irreducible CFG was admitted before tier four")
		}
		d = makeMethod(code, "(I)I")
		_, err := decompiler.ParseBytesCode(d)
		if err != nil || d.ActiveSSA == nil || !d.ActiveSSA.LoadReadsPhi[7] {
			t.Fatalf("tier four irreducible SSA plan missing: active=%v err=%v", d.ActiveSSA, err)
		}
	})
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
	t.Run("solved primitive and reference evidence", func(t *testing.T) {
		flag := types.NewJavaPrimer(types.JavaBoolean)
		d := makeMethod([]byte{
			core.OP_ICONST_0, core.OP_ISTORE_1, core.OP_ILOAD_1, core.OP_PUTSTATIC, 0, 1,
			core.OP_ICONST_1, core.OP_ISTORE_1, core.OP_ILOAD_1, core.OP_IRETURN,
		}, "()I", func(int) values.JavaValue {
			return values.NewJavaClassMember("Probe", "flag", "Z", flag)
		})
		_, err := decompiler.ParseBytesCode(d)
		p := d.ActiveSSA
		if err != nil || p == nil {
			t.Fatalf("missing primitive plan: %v", err)
		}
		boolWeb, intWeb := p.StoreWebByPC[1], p.StoreWebByPC[7]
		if boolWeb <= 0 || intWeb <= 0 || boolWeb == intWeb ||
			p.LoadWebByPC[2] != boolWeb || p.LoadWebByPC[8] != intWeb {
			t.Fatalf("unexpected store/load web IDs: stores=%v loads=%v", p.StoreWebByPC, p.LoadWebByPC)
		}
		boolean, integer := p.Webs[boolWeb], p.Webs[intWeb]
		if boolean.IntDescriptor != "Z" || !boolean.ProvenBoolean || boolean.MustBeNonBoolean ||
			integer.IntDescriptor != "I" || integer.ProvenBoolean || !integer.MustBeNonBoolean ||
			!p.BooleanWebs[boolWeb] || p.BooleanWebs[intWeb] || p.NonBooleanWebs[boolWeb] || !p.NonBooleanWebs[intWeb] {
			t.Fatalf("boolean=%+v integer=%+v indexes=%v/%v", boolean, integer, p.BooleanWebs, p.NonBooleanWebs)
		}

		d = makeMethod([]byte{core.OP_ALOAD_0, core.OP_GETFIELD, 0, 1, core.OP_ASTORE_1, core.OP_ALOAD_1, core.OP_ARETURN},
			"(LProbe;)LItem;", func(int) values.JavaValue {
				return values.NewJavaClassMember("Probe", "item", "LItem;", types.NewJavaClass("Item"))
			})
		_, err = decompiler.ParseBytesCode(d)
		p = d.ActiveSSA
		if err != nil || p == nil {
			t.Fatalf("missing reference plan: %v", err)
		}
		receiver, item := p.Webs[p.LoadWebByPC[0]], p.Webs[p.StoreWebByPC[4]]
		if !slices.Equal(receiver.UpperClasses, []string{"Probe"}) || !slices.Equal(item.LowerClasses, []string{"Item"}) ||
			!slices.Equal(item.UpperClasses, []string{"Item"}) || item.IntDescriptor != "" {
			t.Fatalf("receiver=%+v item=%+v", receiver, item)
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
