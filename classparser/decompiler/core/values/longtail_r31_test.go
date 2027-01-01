package values

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	coreutils "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR31WitnessTypeVarBoundPrimitiveFieldAndVisitChildren(t *testing.T) {
	t.Run("witness_typevar_upper_bound_unwrapped_under_RetainUnprovedSource", func(t *testing.T) {
		ctx := &class_context.ClassContext{
			ClassName:            "p.MyCollector",
			PackageName:          "p",
			ClassTypeParams:      []string{"T", "K", "V", "M"},
			TypeParams:           []string{"T", "K", "V", "M"},
			ClassSig:             "<T:Ljava/lang/Object;K:Ljava/lang/Object;V:Ljava/lang/Object;M::Ljava/util/Map<TK;TV;>;>Ljava/lang/Object;",
			RetainUnprovedSource: true,
			SiblingClassSig: func(internalName string) (string, map[string]string, bool) {
				if internalName == "p/Helper" {
					return "", map[string]string{
						class_context.MethodDescKey("merge", "(Ljava/util/Map;Ljava/lang/Object;Ljava/lang/Object;)V"): "<K:Ljava/lang/Object;V:Ljava/lang/Object;>(Ljava/util/Map<TK;TV;>;TK;TV;)V",
					}, true
				}
				return "", nil, false
			},
		}
		mapArg := NewJavaRef(&coreutils.VariableId{Name: "var1"}, nil, types.NewJavaTypeVariable("M"))
		keyArg := NewJavaRef(&coreutils.VariableId{Name: "var2"}, nil, types.NewJavaClass("java.lang.Object"))
		valArg := NewJavaRef(&coreutils.VariableId{Name: "var3"}, nil, types.NewJavaClass("java.lang.Object"))
		call := &FunctionCallExpression{
			ClassName:    "p.Helper",
			FunctionName: "merge",
			Descriptor:   "(Ljava/util/Map;Ljava/lang/Object;Ljava/lang/Object;)V",
			IsStatic:     true,
			Kind:         InvokeStatic,
			Arguments:    []JavaValue{mapArg, keyArg, valArg},
		}
		gotK := call.genericMethodWitnessArgParamType(1, ctx)
		if gotK == nil || gotK.String(ctx) != "K" {
			t.Fatalf("expected witness arg 1 type K, got %v", gotK)
		}
		gotV := call.genericMethodWitnessArgParamType(2, ctx)
		if gotV == nil || gotV.String(ctx) != "V" {
			t.Fatalf("expected witness arg 2 type V, got %v", gotV)
		}

		// Strict Precision (RetainUnprovedSource=false) must stay unchanged.
		ctx.RetainUnprovedSource = false
		if gotStrict := call.genericMethodWitnessArgParamType(1, ctx); gotStrict != nil {
			t.Fatalf("strict Precision must not unwrap typevar bound, got %v", gotStrict)
		}
	})

	t.Run("primitive_field_type_is_immutable_copy", func(t *testing.T) {
		thisRef := NewJavaRef(&coreutils.VariableId{Name: "this"}, nil, types.NewJavaClass("p.Ctx"))
		thisRef.IsThis = true
		rm := NewRefMember(thisRef, "eof", types.NewJavaPrimer(types.JavaBoolean))
		mutated := rm.Type()
		mutated.ResetType(types.NewJavaPrimer(types.JavaInteger))
		if !isBooleanTyped(rm) {
			t.Fatalf("RefMember primitive boolean type was mutated via returned wrapper")
		}

		cm := NewJavaClassMember("p.Ctx", "FLAG", "Z", types.NewJavaPrimer(types.JavaBoolean))
		cmMut := cm.Type()
		cmMut.ResetType(types.NewJavaPrimer(types.JavaInteger))
		if !isBooleanTyped(cm) {
			t.Fatalf("JavaClassMember primitive boolean type was mutated via returned wrapper")
		}
	})

	t.Run("VisitChildren_and_InspectAccess_match_Children", func(t *testing.T) {
		id1 := &coreutils.VariableId{Name: "a"}
		id2 := &coreutils.VariableId{Name: "b"}
		r1 := NewJavaRef(id1, nil, types.NewJavaPrimer(types.JavaInteger))
		r2 := NewJavaRef(id2, nil, types.NewJavaPrimer(types.JavaInteger))
		bin := NewBinaryExpression(r1, r2, ADD, types.NewJavaPrimer(types.JavaInteger))

		ch, ok1 := Children(bin)
		var visited []JavaValue
		ok2 := VisitChildren(bin, func(v JavaValue) { visited = append(visited, v) })
		if !ok1 || !ok2 || len(ch) != len(visited) || len(visited) != 2 {
			t.Fatalf("VisitChildren mismatch: ok=(%v,%v) len=(%d,%d)", ok1, ok2, len(ch), len(visited))
		}
		acc := InspectAccess(bin)
		if acc.Effects != 0 || !acc.Reads[r1] || !acc.Reads[r2] || len(acc.Writes) != 0 {
			t.Fatalf("InspectAccess unexpected: %+v", acc)
		}
		if !IsPure(bin) || !MayFold(bin) {
			t.Fatalf("pure binary add should be IsPure & MayFold")
		}
	})

	t.Run("DotToSlash_and_ParseMethodDescriptor_presized", func(t *testing.T) {
		if got := types.DotToSlash("java.lang.String"); got != "java/lang/String" {
			t.Fatalf("DotToSlash fast path: %q", got)
		}
		if got := types.DotToSlash("com.example.Foo$Bar"); got != "com/example/Foo$Bar" {
			t.Fatalf("DotToSlash general: %q", got)
		}
		if got := types.DotToSlash("Plain"); got != "Plain" {
			t.Fatalf("DotToSlash no-dot: %q", got)
		}
		ft, err := types.ParseMethodDescriptor("(I[Ljava/lang/String;J[[D)Z")
		if err != nil {
			t.Fatalf("ParseMethodDescriptor: %v", err)
		}
		if got := len(ft.FunctionType().ParamTypes); got != 4 {
			t.Fatalf("param count = %d, want 4", got)
		}
	})
}
