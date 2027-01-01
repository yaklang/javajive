package statements

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR27ErasedFactoryReturnCastRecoversMethodSigReturn(t *testing.T) {
	meta := map[string]callbinding.Class{
		"demo/Outer$Slot": {
			Name:            "demo/Outer$Slot",
			Signature:       "<S:Ljava/lang/Object;>Ljava/lang/Object;",
			Public:          true,
			ParentsComplete: true,
			MembersComplete: true,
			Methods: []callbinding.Method{
				{
					Name:      "empty",
					Desc:      "()Ldemo/Outer$Slot;",
					Signature: "<S:Ljava/lang/Object;>()Ldemo/Outer$Slot<TS;>;",
					Public:    true,
					Static:    true,
					Generic:   true,
				},
			},
		},
	}

	factoryCall := &values.FunctionCallExpression{
		ClassName:    "demo.Outer$Slot",
		FunctionName: "empty",
		Descriptor:   "()Ldemo/Outer$Slot;",
		Kind:         values.InvokeStatic,
		IsStatic:     true,
		OriginPC:     4,
		HasOriginPC:  true,
	}

	makeCtx := func(retained bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			ClassName:            "demo.Host",
			FunctionName:         "emptySlot",
			CurrentMethodDesc:    "()Ldemo/Outer$Slot;",
			CurrentMethodSig:     "<S:Ljava/lang/Object;>()Ldemo/Outer$Slot<TS;>;",
			FunctionType:         types.NewJavaFuncType("()Ldemo/Outer$Slot;", nil, types.NewJavaClass("demo.Outer.Slot")),
			RetainUnprovedSource: retained,
			InvocationMetadata: func(n string) (callbinding.Class, bool) {
				c, ok := meta[n]
				return c, ok
			},
		}
	}

	// Precision mode keeps FunctionType as-is when ReturnType is raw.
	if target, raw := erasedFactoryReturnCast(makeCtx(false), factoryCall); target != "" || raw != "" {
		t.Fatalf("Precision mode must not synthesize method-sig return cast from raw FunctionType, got (%q, %q)", target, raw)
	}

	// RetainUnprovedSource recovers parameterized return type from CurrentMethodSig
	// and normalizes '$' vs '.' inner-class descriptors.
	target, raw := erasedFactoryReturnCast(makeCtx(true), factoryCall)
	if target == "" || raw == "" {
		t.Fatalf("RetainUnprovedSource expected non-empty (target, raw) cast pair, got (%q, %q)", target, raw)
	}
}
