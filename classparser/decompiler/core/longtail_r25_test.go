package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR25MethodRefErasedReceiverLiftedEnclosingClassTypeParams(t *testing.T) {
	// Flattened inner/method-local class whose classfile Signature has 0 own type
	// parameters (`classSig == ""`), while enclosing formal `N` was lifted onto
	// `ctx.ClassTypeParams` (`class InnerWalk<N>`).
	thisRef := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("sample.InnerWalk"))
	thisRef.IsThis = true

	impl := &values.JavaClassMember{
		Name:        "sample/InnerWalk",
		Member:      "track",
		Description: "(Ljava/lang/Object;)Z",
		RefKind:     RefInvokeVirtual,
	}
	actual := values.NewJavaLiteral("(Ljava/lang/Object;)Z", types.NewJavaClass("java.lang.invoke.MethodType"))

	meta := map[string]callbinding.Class{
		"sample/InnerWalk": {
			Name:            "sample/InnerWalk",
			Signature:       "Ljava/lang/Object;",
			Public:          true,
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "track",
					Desc:      "(Ljava/lang/Object;)Z",
					Signature: "(TN;)Z",
					Public:    true,
					Generic:   true,
				},
			},
		},
		"java/util/function/Predicate": {
			Name:            "java/util/function/Predicate",
			Signature:       "<T:Ljava/lang/Object;>Ljava/lang/Object;",
			Public:          true,
			IsInterface:     true,
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "test",
					Desc:      "(Ljava/lang/Object;)Z",
					Signature: "(TT;)Z",
					Public:    true,
					Generic:   true,
				},
			},
		},
	}

	makeCtx := func(retained bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			ClassName:                  "sample.InnerWalk",
			ClassSig:                   "Ljava/lang/Object;",
			ClassTypeParams:            []string{"N"},
			TypeParams:                 []string{"N"},
			LexicalTypeParamSignatures: []string{"<N:Ljava/lang/Object;>Ljava/lang/Object;"},
			RetainUnprovedSource:       retained,
			SiblingClassSig: func(internal string) (string, map[string]string, bool) {
				if internal == "sample/InnerWalk" {
					return "Ljava/lang/Object;", map[string]string{
						class_context.MethodDescKey("track", "(Ljava/lang/Object;)Z"): "(TN;)Z",
					}, true
				}
				return "", nil, false
			},
			InvocationMetadata: func(n string) (callbinding.Class, bool) {
				c, ok := meta[n]
				return c, ok
			},
		}
	}

	// Precision mode (RetainUnprovedSource=false) remains strictly invariant.
	gotStrict := methodRefErasedReceiver(makeCtx(false), impl, actual, []values.JavaValue{thisRef})
	if len(gotStrict) != 1 || gotStrict[0] != thisRef {
		t.Fatalf("Precision mode must not alter lifted-enclosing methodRef receiver, got %v", gotStrict)
	}

	// RetainUnprovedSource=true wraps `(sample.InnerWalk)(this)` so wildcard `Predicate<? super N>` binds cleanly.
	gotRetain := methodRefErasedReceiver(makeCtx(true), impl, actual, []values.JavaValue{thisRef})
	if len(gotRetain) != 1 {
		t.Fatalf("unexpected captured len: %d", len(gotRetain))
	}
	cast, ok := gotRetain[0].(*values.CastExpression)
	if !ok || !cast.Binding || cast.Value != thisRef {
		t.Fatalf("expected binding CastExpression wrapping thisRef, got %T (%v)", gotRetain[0], gotRetain[0])
	}
}

func TestLongtailR25T18SnapshotPreservesNonParamCastSlotValue(t *testing.T) {
	strType := types.NewJavaClass("java.lang.String")
	innerExpr := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))
	castExpr := &values.CastExpression{
		Value:      innerExpr,
		TargetType: strType,
	}

	// Non-parameter, non-this temporary JavaRef backed by CastExpression keeps its SlotValue
	// so Phase-2 single-use VarFoldRule can fold the temporary into pre-super StringConcatFactory arguments.
	tempRef := values.NewJavaRef(utils.NewRootVariableId(), castExpr, strType)
	tempSlot := values.NewSlotValue(tempRef, strType)
	if got := t18Snapshot(tempSlot); got != tempSlot {
		t.Fatalf("expected t18Snapshot to preserve SlotValue on cast temporary, got %T", got)
	}

	// Parameter or `this` SlotValues continue to unpack immediately.
	paramRef := values.NewJavaRef(utils.NewRootVariableId(), castExpr, strType)
	paramRef.IsParam = true
	paramSlot := values.NewSlotValue(paramRef, strType)
	if got := t18Snapshot(paramSlot); got != paramRef {
		t.Fatalf("expected parameter SlotValue to unpack, got %T", got)
	}

	ownerType := types.NewJavaClass("sample.Owner")
	thisRef := values.NewJavaRef(utils.NewRootVariableId(), castExpr, ownerType)
	thisRef.IsThis = true
	thisSlot := values.NewSlotValue(thisRef, ownerType)
	if got := t18Snapshot(thisSlot); got != thisRef {
		t.Fatalf("expected this SlotValue to unpack, got %T", got)
	}
}

func TestLongtailR25MethodHasCatchOpcodeMemoization(t *testing.T) {
	noCatch := &Decompiler{
		opCodes: []*OpCode{
			{},
			{},
		},
	}
	if noCatch.methodHasCatchOpcode() || noCatch.catchCheckedLen != 2 || noCatch.hasCatchOp {
		t.Fatalf("expected methodHasCatchOpcode=false and cached len=2, got len=%d has=%v", noCatch.catchCheckedLen, noCatch.hasCatchOp)
	}

	withCatch := &Decompiler{
		opCodes: []*OpCode{
			{},
			{IsCatch: true},
		},
	}
	if !withCatch.methodHasCatchOpcode() || withCatch.catchCheckedLen != 2 || !withCatch.hasCatchOp {
		t.Fatalf("expected methodHasCatchOpcode=true and cached len=2, got len=%d has=%v", withCatch.catchCheckedLen, withCatch.hasCatchOp)
	}
}
