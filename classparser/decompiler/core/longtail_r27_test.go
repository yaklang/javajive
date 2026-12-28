package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	utils2 "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR27SpilledStackPrefixLoopBackedgeAndMethodRefReceiver(t *testing.T) {
	// 1. mergeHasBackwardBranchIfNode distinguishes backward loop-latch branches from forward ifs.
	header := &OpCode{Id: 1, CurrentOffset: 20, Instr: &Instruction{OpCode: OP_ALOAD}}
	after := &OpCode{Id: 2, CurrentOffset: 60, Instr: &Instruction{OpCode: OP_RETURN}}
	fwdIf := &OpCode{Id: 3, CurrentOffset: 10, Instr: &Instruction{OpCode: OP_IFEQ}, Target: []*OpCode{header, after}}
	backIf := &OpCode{Id: 4, CurrentOffset: 44, Instr: &Instruction{OpCode: OP_IF_ICMPNE}, Target: []*OpCode{header, after}}
	if mergeHasBackwardBranchIfNode([]*OpCode{fwdIf}) {
		t.Fatal("forward conditional branch must not be classified as backward loop latch")
	}
	if !mergeHasBackwardBranchIfNode([]*OpCode{fwdIf, backIf}) {
		t.Fatal("backward conditional branch targeting earlier offset must be recognized as loop latch")
	}

	// 2. canonicalizeSpilledStackPrefix / proveSpilledStackPrefixWords:
	// Branch A keeps `OP_GETSTATIC Singleton.INSTANCE` directly on the stack prefix;
	// Branch B spills it once into a temporary local `spillTmp` and reloads it beneath the top join value.
	empty := NewEmptyStackEntry()
	singletonType := types.NewJavaClass("demo.Singleton")
	singletonMember := values.NewJavaClassMember("demo/Singleton", "INSTANCE", "Ldemo/Singleton;", singletonType)
	spillTmp := values.NewJavaRef(utils2.NewRootVariableId(), singletonMember, singletonType)
	topA := values.NewJavaLiteral("ok", types.NewJavaClass("java.lang.String"))
	topB := values.NewJavaLiteral("fallback", types.NewJavaClass("java.lang.String"))

	storeOp := &OpCode{Id: 10, CurrentOffset: 14, Instr: &Instruction{OpCode: OP_ASTORE}}
	predA := &OpCode{
		Id:            11,
		CurrentOffset: 18,
		Instr:         &Instruction{OpCode: OP_GOTO},
		StackEntry:    newStackItem(newStackItem(empty, singletonMember), topA),
	}
	predB := &OpCode{
		Id:            12,
		CurrentOffset: 24,
		Instr:         &Instruction{OpCode: OP_ALOAD},
		StackEntry:    newStackItem(newStackItem(empty, spillTmp), topB),
	}
	joinOp := &OpCode{Id: 13, CurrentOffset: 30, Instr: &Instruction{OpCode: OP_INVOKEVIRTUAL}, Source: []*OpCode{predA, predB}}

	makeDecompiler := func(retained bool, extraOps ...*OpCode) *Decompiler {
		ops := append([]*OpCode{storeOp, predA, predB, joinOp}, extraOps...)
		return &Decompiler{
			FunctionContext: &class_context.ClassContext{
				FunctionName:         "configure",
				RetainUnprovedSource: retained,
			},
			opCodes: ops,
			opcodeIdToRef: map[*OpCode][][2]any{
				storeOp: {{spillTmp, singletonMember}},
			},
			slotStoreValue: map[*OpCode]values.JavaValue{
				storeOp: singletonMember,
			},
			stackLifetimeCopies: map[values.JavaValue]*values.JavaRef{},
			constantPoolGetter: func(idx int) values.JavaValue {
				if idx == 7 {
					return singletonMember
				}
				return nil
			},
		}
	}

	strictD := makeDecompiler(false)
	origBase := predB.StackEntry.parent
	if got := strictD.canonicalizeSpilledStackPrefix(joinOp, []*OpCode{predB, predA}, origBase); got != origBase {
		t.Fatal("strict Precision mode must not rewrite spilled stack prefixes")
	}

	retainedD := makeDecompiler(true)
	canon := retainedD.canonicalizeSpilledStackPrefix(joinOp, []*OpCode{predB, predA}, origBase)
	if canon == origBase || canon == nil || canon.value != singletonMember {
		t.Fatalf("expected RetainUnprovedSource to canonicalize spilled singleton prefix, got %#v", canon)
	}

	// Intervening OP_PUTSTATIC to Singleton.INSTANCE before joinOp invalidates singleton immutability.
	putStaticOp := &OpCode{Id: 14, CurrentOffset: 16, Instr: &Instruction{OpCode: OP_PUTSTATIC}, Data: []byte{0, 7}}
	mutatedD := makeDecompiler(true, putStaticOp)
	if words, ok := mutatedD.proveSpilledStackPrefixWords(joinOp, []*OpCode{predB, predA}); ok || len(words) != 0 {
		t.Fatalf("expected intervening OP_PUTSTATIC on Singleton.INSTANCE to reject spilled prefix proof, got %v", words)
	}

	// 3. methodRefReceiverType:
	mtLit := func(desc string) values.JavaValue {
		return values.NewJavaLiteral(desc, types.NewJavaClass("java.lang.invoke.MethodType"))
	}

	// (a) JDK ServiceLoader$Provider::get recovers Function<..., Runnable> with parameterized Provider<Runnable> in both modes.
	providerRaw := types.NewJavaClass("java.util.ServiceLoader$Provider")
	runnableCls := types.NewJavaClass("java.lang.Runnable")
	fnTarget := types.NewParameterizedType("java.util.function.Function", []types.JavaType{providerRaw, runnableCls})
	providerImpl := &values.JavaClassMember{
		Name:        "java/util/ServiceLoader$Provider",
		Member:      "get",
		Description: "()Ljava/lang/Object;",
		RefKind:     RefInvokeInterface,
	}
	instMT := mtLit("(Ljava/util/ServiceLoader$Provider;)Ljava/lang/Runnable;")
	for _, retained := range []bool{false, true} {
		ctx := &class_context.ClassContext{RetainUnprovedSource: retained}
		got := methodRefReceiverType(ctx, fnTarget, providerImpl, instMT, 0)
		pt, ok := types.AsParameterizedType(got)
		if !ok || len(pt.TypeArgs) != 2 {
			t.Fatalf("retained=%v: expected parameterized Function, got %#v", retained, got)
		}
		recvPT, ok := types.AsParameterizedType(pt.TypeArgs[0])
		if !ok || len(recvPT.TypeArgs) != 1 || recvPT.TypeArgs[0].String(ctx) != "Runnable" {
			t.Fatalf("retained=%v: ServiceLoader$Provider::get receiver type = %q, want Provider<Runnable>", retained, got.String(ctx))
		}
	}

	// (b) F-bounded supertype method reference BaseRule::required adapted to Function<ChildRule, ChildRule>
	// parameterizes ChildRule<?, ?> under RetainUnprovedSource only.
	meta := map[string]callbinding.Class{
		"demo/BaseRule": {
			Name:            "demo/BaseRule",
			Signature:       "<T:Ljava/lang/Object;V:Ljava/lang/Object;C::Ldemo/BaseRule<TT;TV;TC;>;>Ljava/lang/Object;",
			Public:          true,
			IsInterface:     true,
			ParentsComplete: true,
			MembersComplete: true,
		},
		"demo/ChildRule": {
			Name:            "demo/ChildRule",
			Signature:       "<A:Ljava/lang/Object;B:Ljava/lang/Object;>Ljava/lang/Object;Ldemo/BaseRule<TA;TB;Ldemo/ChildRule<TA;TB;>;>;",
			Public:          true,
			Parents:         []string{"java/lang/Object", "demo/BaseRule"},
			ParentsComplete: true,
			MembersComplete: true,
		},
		"demo/CustomExtractor": {
			Name:            "demo/CustomExtractor",
			Signature:       "<I:Ljava/lang/Object;O:Ljava/lang/Object;>Ljava/lang/Object;",
			Public:          true,
			IsInterface:     true,
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{Name: "extract", Desc: "(Ljava/lang/Object;)Ljava/lang/Object;", Signature: "(TI;)TO;", Public: true, Generic: true},
			},
		},
	}
	makeMetaCtx := func(retained bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			RetainUnprovedSource: retained,
			InvocationMetadata: func(n string) (callbinding.Class, bool) {
				c, ok := meta[n]
				return c, ok
			},
			SiblingClassSig: func(n string) (string, map[string]string, bool) {
				switch n {
				case "demo/BaseRule":
					return meta[n].Signature, map[string]string{
						class_context.MethodDescKey("required", "()Ldemo/BaseRule;"): "()TC;",
					}, true
				case "demo/ChildRule":
					return meta[n].Signature, nil, true
				default:
					return "", nil, false
				}
			},
		}
	}
	childRaw := types.NewJavaClass("demo.ChildRule")
	subTarget := types.NewParameterizedType("java.util.function.Function", []types.JavaType{childRaw, childRaw})
	baseImpl := &values.JavaClassMember{
		Name:        "demo/BaseRule",
		Member:      "required",
		Description: "()Ldemo/BaseRule;",
		RefKind:     RefInvokeInterface,
	}
	subInst := mtLit("(Ldemo/ChildRule;)Ldemo/ChildRule;")
	strictCtx := makeMetaCtx(false)
	if got := methodRefReceiverType(strictCtx, subTarget, baseImpl, subInst, 0); got.String(strictCtx) != "Function<ChildRule, ChildRule>" {
		t.Fatalf("Precision mode must keep subtype receiver raw, got %q", got.String(strictCtx))
	}
	retCtx := makeMetaCtx(true)
	if got := methodRefReceiverType(retCtx, subTarget, baseImpl, subInst, 0); got.String(retCtx) != "Function<ChildRule<?, ?>, ChildRule>" {
		t.Fatalf("RetainUnprovedSource mode expected wildcarded subtype receiver, got %q", got.String(retCtx))
	}

	// (c) Custom 1-receiver SAM interface recovers Optional<String> receiver under RetainUnprovedSource.
	customSAM := types.NewParameterizedType("demo.CustomExtractor", []types.JavaType{
		types.NewJavaClass("java.util.Optional"),
		types.NewJavaClass("java.lang.String"),
	})
	optGet := &values.JavaClassMember{
		Name:        "java/util/Optional",
		Member:      "get",
		Description: "()Ljava/lang/Object;",
		RefKind:     RefInvokeVirtual,
	}
	optInst := mtLit("(Ljava/util/Optional;)Ljava/lang/String;")
	if got := methodRefReceiverType(strictCtx, customSAM, optGet, optInst, 0); got.String(strictCtx) != "CustomExtractor<Optional, String>" {
		t.Fatalf("Precision mode must not rewrite custom SAM receiver, got %q", got.String(strictCtx))
	}
	if got := methodRefReceiverType(retCtx, customSAM, optGet, optInst, 0); got.String(retCtx) != "CustomExtractor<Optional<String>, String>" {
		t.Fatalf("RetainUnprovedSource expected CustomExtractor<Optional<String>, String>, got %q", got.String(retCtx))
	}
}
