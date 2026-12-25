package statements

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR21ZeroArgStaticGenericBuilderChainReturnBridge(t *testing.T) {
	meta := map[string]callbinding.Class{
		"java/lang/Object": {Name: "java/lang/Object", Public: true, ParentsComplete: true, MembersComplete: true},
		"demo/Seq":         {Name: "demo/Seq", Public: true, IsInterface: true, Parents: []string{"java/lang/Object"}, ParentsComplete: true, MembersComplete: true},
		"demo/SubSeq":      {Name: "demo/SubSeq", Public: true, IsInterface: true, Parents: []string{"java/lang/Object", "demo/Seq"}, ParentsComplete: true, MembersComplete: true},
		"demo/Other":       {Name: "demo/Other", Public: true, Parents: []string{"java/lang/Object"}, ParentsComplete: true, MembersComplete: true},
	}
	sigs := map[string]map[string]string{
		"demo/Factory": {
			class_context.MethodDescKey("empty", "()Ldemo/SubSeq;"): "<E:Ljava/lang/Object;>()Ldemo/SubSeq<TE;>;",
		},
	}
	seqE := types.NewParameterizedType("demo.Seq", []types.JavaType{types.NewJavaClass("E")})
	seqObj := types.NewParameterizedType("demo.Seq", []types.JavaType{types.NewJavaClass("java.lang.Object")})

	mkCtx := func(retain bool, ret types.JavaType) *class_context.ClassContext {
		return &class_context.ClassContext{
			ClassName:            "demo.Queue",
			RetainUnprovedSource: retain,
			TypeParams:           []string{"E"},
			FunctionType:         types.NewJavaFuncType("remove", nil, ret),
			CurrentMethodDesc:    "(Ljava/lang/Object;)Ldemo/Seq;",
			InvocationMetadata:   func(n string) (callbinding.Class, bool) { c, ok := meta[n]; return c, ok },
			SiblingClassSig:      func(n string) (string, map[string]string, bool) { m, ok := sigs[n]; return "", m, ok },
		}
	}

	rootCall := &values.FunctionCallExpression{
		Object:       values.NewJavaClassValue(types.NewJavaClass("demo.Factory")),
		ClassName:    "demo.Factory",
		FunctionName: "empty",
		Descriptor:   "()Ldemo/SubSeq;",
		Kind:         values.InvokeStatic,
		IsStatic:     true,
		FuncType:     types.NewJavaFuncType("empty", nil, types.NewJavaClass("demo.SubSeq")),
	}
	arg := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))
	arg.Id.SetName("x")
	chainedSubtype := &values.FunctionCallExpression{
		Object:       rootCall,
		ClassName:    "demo.SubSeq",
		FunctionName: "minus",
		Descriptor:   "(Ljava/lang/Object;)Ldemo/SubSeq;",
		Arguments:    []values.JavaValue{arg},
		Kind:         values.InvokeInterface,
		FuncType:     types.NewJavaFuncType("minus", []types.JavaType{types.NewJavaClass("java.lang.Object")}, types.NewJavaClass("demo.SubSeq")),
	}

	// RetainUnprovedSource + provably assignable subtype SubSeq <: Seq -> must bridge.
	retStmt := NewReturnStatement(chainedSubtype)
	rendered := retStmt.String(mkCtx(true, seqE))
	if !strings.Contains(rendered, "return (Seq<E>) (Seq) (") {
		t.Fatalf("expected raw erasure return bridge for 0-arg static generic builder chain subtype, got %q", rendered)
	}

	// Strict Precision mode must stay untouched.
	strictRendered := retStmt.String(mkCtx(false, seqE))
	if strings.Contains(strictRendered, "(Seq<E>)") {
		t.Fatalf("strict Precision mode must not add unproved return bridge, got %q", strictRendered)
	}

	// Seq<Object> return target needs no bridge.
	if bridge, target := zeroArgStaticGenericBuilderChainReturnRawBridge(mkCtx(true, seqObj), chainedSubtype); target != "" || bridge != "" {
		t.Fatalf("Seq<Object> return should not bridge, got (%q, %q)", bridge, target)
	}

	// Non-assignable return type must fail closed.
	chainedOther := &values.FunctionCallExpression{
		Object:       rootCall,
		ClassName:    "demo.SubSeq",
		FunctionName: "toOther",
		Descriptor:   "()Ldemo/Other;",
		Kind:         values.InvokeInterface,
		FuncType:     types.NewJavaFuncType("toOther", nil, types.NewJavaClass("demo.Other")),
	}
	if bridge, target := zeroArgStaticGenericBuilderChainReturnRawBridge(mkCtx(true, seqE), chainedOther); target != "" || bridge != "" {
		t.Fatalf("unrelated return type must not bridge, got (%q, %q)", bridge, target)
	}
}
