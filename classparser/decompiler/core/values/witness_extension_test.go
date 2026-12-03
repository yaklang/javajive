package values

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestGenericWitnessSupertypeFieldArrayAndBoundedEnclosingCast(t *testing.T) {
	t.Run("supertype_projection_and_field_sig", func(t *testing.T) {
		desc := "(Ljava/util/List;Ljava/lang/Object;)Ljava/lang/Object;"
		sig := "<T:Ljava/lang/Object;>(Ljava/util/List<TT;>;TT;)TT;"
		ctx := &class_context.ClassContext{
			ClassName:       "algo.Caller",
			ClassSig:        "<E:Ljava/lang/Object;>Ljava/lang/Object;",
			TypeParams:      []string{"E"},
			ClassTypeParams: []string{"E"},
			FieldSignatures: map[string]string{
				"items": "Ljava/util/ArrayList<TE;>;",
			},
			SiblingClassSig: func(n string) (string, map[string]string, bool) {
				if n == "algo/Helper" {
					return "Ljava/lang/Object;", map[string]string{
						class_context.MethodDescKey("pick", desc): sig,
					}, true
				}
				return "", nil, false
			},
			InvocationMetadata: func(n string) (callbinding.Class, bool) {
				switch n {
				case "java/util/ArrayList":
					return callbinding.Class{
						Name:            "java/util/ArrayList",
						Parents:         []string{"java/util/AbstractList", "java/util/List"},
						ParentsComplete: true,
						Signature:       "<V:Ljava/lang/Object;>Ljava/util/AbstractList<TV;>;Ljava/util/List<TV;>;",
					}, true
				case "java/util/AbstractList":
					return callbinding.Class{
						Name:            "java/util/AbstractList",
						Parents:         []string{"java/lang/Object"},
						ParentsComplete: true,
						Signature:       "<V:Ljava/lang/Object;>Ljava/lang/Object;",
					}, true
				case "java/util/List":
					return callbinding.Class{
						Name:            "java/util/List",
						IsInterface:     true,
						ParentsComplete: true,
						Signature:       "<V:Ljava/lang/Object;>Ljava/lang/Object;",
					}, true
				case "java/lang/Object":
					return callbinding.Class{
						Name:            "java/lang/Object",
						ParentsComplete: true,
					}, true
				}
				return callbinding.Class{}, false
			},
		}
		mt, err := types.ParseMethodDescriptor(desc)
		if err != nil {
			t.Fatal(err)
		}
		f := NewFunctionCallExpression(nil, NewJavaClassMember("algo.Helper", "pick", desc, mt), mt.FunctionType())
		f.IsStatic = true
		f.Descriptor = desc
		thisRef := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("algo.Caller"))
		thisRef.IsThis = true
		fieldItems := NewRefMember(thisRef, "items", types.NewJavaClass("java.util.ArrayList"))
		objArg := NewJavaRef(utils.NewRootVariableId().Next(), nil, types.NewJavaClass("java.lang.Object"))
		f.Arguments = []JavaValue{fieldItems, objArg}

		got := f.genericMethodWitnessArgParamType(1, ctx)
		if got == nil || got.String(ctx) != "E" {
			t.Fatalf("expected E via field sig + supertype projection, got %v", got)
		}

	})

	t.Run("tvar_array_witness", func(t *testing.T) {
		desc := "([Ljava/lang/Object;[Ljava/lang/Object;)V"
		sig := "<T:Ljava/lang/Object;>([TT;[TT;)V"
		ctx := &class_context.ClassContext{
			ClassName:  "algo.ArrCaller",
			TypeParams: []string{"E"},
			SiblingClassSig: func(n string) (string, map[string]string, bool) {
				if n == "algo/ArrHelper" {
					return "Ljava/lang/Object;", map[string]string{
						class_context.MethodDescKey("copy", desc): sig,
					}, true
				}
				return "", nil, false
			},
		}
		mt, err := types.ParseMethodDescriptor(desc)
		if err != nil {
			t.Fatal(err)
		}
		f := NewFunctionCallExpression(nil, NewJavaClassMember("algo.ArrHelper", "copy", desc, mt), mt.FunctionType())
		f.IsStatic = true
		f.Descriptor = desc
		eArr := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaArrayType(types.NewJavaTypeVariable("E")))
		objArr := NewJavaRef(utils.NewRootVariableId().Next(), nil, types.NewJavaArrayType(types.NewJavaClass("java.lang.Object")))
		f.Arguments = []JavaValue{eArr, objArr}

		got := f.genericMethodWitnessArgParamType(1, ctx)
		if got == nil || got.String(ctx) != "E[]" {
			t.Fatalf("expected E[] from T[] witness, got %v", got)
		}

	})

	t.Run("bounded_object_to_enclosing_tvar", func(t *testing.T) {
		desc := "(Lalgo/Deriv;)V"
		sig := "<T::Lalgo/Deriv<TT;>;>(TT;)V"
		ctx := &class_context.ClassContext{
			ClassName:       "algo.DerivedUser",
			ClassSig:        "<D::Lalgo/Deriv<TD;>;>Ljava/lang/Object;",
			ClassTypeParams: []string{"D"},
			TypeParams:      []string{"D"},
			SiblingClassSig: func(n string) (string, map[string]string, bool) {
				if n == "algo/DerivOps" {
					return "Ljava/lang/Object;", map[string]string{
						class_context.MethodDescKey("step", desc): sig,
					}, true
				}
				return "", nil, false
			},
		}
		mt, err := types.ParseMethodDescriptor(desc)
		if err != nil {
			t.Fatal(err)
		}
		f := NewFunctionCallExpression(nil, NewJavaClassMember("algo.DerivOps", "step", desc, mt), mt.FunctionType())
		f.IsStatic = true
		f.Descriptor = desc
		arg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))
		objCls := types.NewJavaClass("java.lang.Object").RawType().(*types.JavaClass)
		expectCls := types.NewJavaClass("algo.Deriv").RawType().(*types.JavaClass)

		if got := f.boundedObjectToEnclosingTypeVarArgCast(0, objCls, expectCls, false, arg, ctx); got != "D" {
			t.Fatalf("expected enclosing bounded type var D, got %q", got)
		}

	})
}
