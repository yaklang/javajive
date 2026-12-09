package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestMethodRefErasedReceiverPrimitiveBoxingAdaptation(t *testing.T) {
	biConsumerMeta := callbinding.Class{
		Name:            "java/util/function/BiConsumer",
		Public:          true,
		IsInterface:     true,
		MembersComplete: true,
		ParentsComplete: true,
		Signature:       "<T:Ljava/lang/Object;U:Ljava/lang/Object;>Ljava/lang/Object;",
		Methods: []callbinding.Method{{
			Name:      "accept",
			Desc:      "(Ljava/lang/Object;Ljava/lang/Object;)V",
			Signature: "(TT;TU;)V",
			Public:    true,
			Generic:   true,
		}},
	}
	consumerMeta := callbinding.Class{
		Name:            "java/util/function/Consumer",
		Public:          true,
		IsInterface:     true,
		MembersComplete: true,
		ParentsComplete: true,
		Signature:       "<T:Ljava/lang/Object;>Ljava/lang/Object;",
		Methods: []callbinding.Method{{
			Name:      "accept",
			Desc:      "(Ljava/lang/Object;)V",
			Signature: "(TT;)V",
			Public:    true,
			Generic:   true,
		}},
	}
	meta := map[string]callbinding.Class{
		biConsumerMeta.Name: biConsumerMeta,
		consumerMeta.Name:   consumerMeta,
	}
	ctx := &class_context.ClassContext{
		ClassName:       "example.PrimitiveMap",
		ClassTypeParams: []string{"K", "V"},
		TypeParams:      []string{"K", "V"},
		SiblingClassSig: func(string) (string, map[string]string, bool) { return "", nil, false },
		InvocationMetadata: func(name string) (callbinding.Class, bool) {
			c, ok := meta[name]
			return c, ok
		},
	}

	makeMT := func(desc string) values.JavaValue {
		return values.NewCustomValue(func(*class_context.ClassContext) string { return desc }, func() types.JavaType {
			return types.NewJavaClass("java.lang.invoke.MethodType")
		})
	}

	tests := []struct {
		name       string
		owner      string
		implDesc   string
		actualDesc string
		recvType   types.JavaType
		wantErase  bool
	}{
		{
			name:       "int-object wildcard second param erases receiver",
			owner:      "java/util/function/BiConsumer",
			implDesc:   "(Ljava/lang/Object;Ljava/lang/Object;)V",
			actualDesc: "(ILjava/lang/Object;)V",
			recvType: types.NewParameterizedType("java.util.function.BiConsumer", []types.JavaType{
				&types.JavaWildcardType{Variant: "super", Bound: types.NewJavaClass("java.lang.Integer")},
				&types.JavaWildcardType{Variant: "super", Bound: types.NewJavaTypeVariable("V")},
			}),
			wantErase: true,
		},
		{
			name:       "object-long wildcard first param erases receiver",
			owner:      "java/util/function/BiConsumer",
			implDesc:   "(Ljava/lang/Object;Ljava/lang/Object;)V",
			actualDesc: "(Ljava/lang/Object;J)V",
			recvType: types.NewParameterizedType("java.util.function.BiConsumer", []types.JavaType{
				&types.JavaWildcardType{Variant: "super", Bound: types.NewJavaTypeVariable("K")},
				&types.JavaWildcardType{Variant: "super", Bound: types.NewJavaClass("java.lang.Long")},
			}),
			wantErase: true,
		},
		{
			name:       "matching boxed int consumer needs no raw cast",
			owner:      "java/util/function/Consumer",
			implDesc:   "(Ljava/lang/Object;)V",
			actualDesc: "(I)V",
			recvType: types.NewParameterizedType("java.util.function.Consumer", []types.JavaType{
				&types.JavaWildcardType{Variant: "super", Bound: types.NewJavaClass("java.lang.Integer")},
			}),
			wantErase: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			impl := &values.JavaClassMember{
				Name:        tc.owner,
				Member:      "accept",
				Description: tc.implDesc,
				RefKind:     RefInvokeInterface,
			}
			recv := values.NewJavaRef(utils.NewRootVariableId(), nil, tc.recvType)
			captured := []values.JavaValue{recv}
			out := methodRefErasedReceiver(ctx, impl, makeMT(tc.actualDesc), captured)
			gotErase := out[0] != recv
			if gotErase != tc.wantErase {
				t.Fatalf("erased = %v, want %v", gotErase, tc.wantErase)
			}
			if gotErase {
				cast, ok := out[0].(*values.CastExpression)
				if !ok || !cast.Binding || cast.Value != recv {
					t.Fatalf("expected binding raw cast wrapping recv, got %T", out[0])
				}
			}
		})
	}
}
