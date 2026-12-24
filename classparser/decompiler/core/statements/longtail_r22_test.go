package statements

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR22RetainedErasedStaticFactoryReturn(t *testing.T) {
	meta := map[string]callbinding.Class{
		"demo/Entry": {
			Name:            "demo/Entry",
			Public:          true,
			IsInterface:     true,
			MembersComplete: true,
			ParentsComplete: true,
			Parents:         []string{"java/lang/Object"},
			Signature:       "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;",
			Methods: []callbinding.Method{
				{
					Name:      "of",
					Desc:      "(Ljava/lang/Object;Ljava/lang/Object;)Ldemo/Entry;",
					Signature: "<K:Ljava/lang/Object;V:Ljava/lang/Object;>(TK;TV;)Ldemo/Entry<TK;TV;>;",
					Public:    true,
					Static:    true,
					Generic:   true,
				},
			},
		},
		"java/lang/Object": {Name: "java/lang/Object", Public: true, MembersComplete: true, ParentsComplete: true},
	}

	retType := types.NewParameterizedType("demo.Entry", []types.JavaType{
		types.NewJavaClass("java.lang.Long"),
		types.NewJavaTypeVariable("V"),
	})
	mkCtx := func(retain bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			ClassName:            "demo.Node",
			TypeParams:           []string{"V"},
			CurrentMethodDesc:    "(J)Ldemo/Entry;",
			FunctionType:         &types.JavaFuncType{ReturnType: retType},
			RetainUnprovedSource: retain,
			InvocationMetadata: func(name string) (callbinding.Class, bool) {
				c, ok := meta[name]
				return c, ok
			},
		}
	}

	keyArg := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Long"))
	keyArg.Id.SetName("k")
	objArg := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))
	objArg.Id.SetName("val")
	call := &values.FunctionCallExpression{
		ClassName:    "demo.Entry",
		FunctionName: "of",
		Descriptor:   "(Ljava/lang/Object;Ljava/lang/Object;)Ldemo/Entry;",
		Kind:         values.InvokeStatic,
		IsStatic:     true,
		Object:       values.NewJavaClassValue(types.NewJavaClass("demo.Entry")),
		Arguments:    []values.JavaValue{keyArg, objArg},
		FuncType: &types.JavaFuncType{
			ParamTypes: []types.JavaType{types.NewJavaClass("java.lang.Object"), types.NewJavaClass("java.lang.Object")},
			ReturnType: types.NewJavaClass("demo.Entry"),
		},
		HasOriginPC: true,
		OriginPC:    42,
	}

	retStmt := &ReturnStatement{JavaValue: call, HasOriginPC: true, OriginPC: 45}
	if got := retStmt.String(mkCtx(true)); got != "return (Entry<Long, V>) (Entry) (Entry.of(k,val))" {
		t.Fatalf("expected raw-bridged Entry return in RetainUnprovedSource, got %q", got)
	}
	if got := retStmt.String(mkCtx(false)); got != "return Entry.of(k,val)" {
		t.Fatalf("Precision mode must not inject raw bridge on static factory return, got %q", got)
	}
}
