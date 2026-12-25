package core

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR19T18BoxedPrimitiveConversionIsInert(t *testing.T) {
	wrappers := []string{
		"java.lang.Boolean",
		"java.lang.Byte",
		"java.lang.Short",
		"java.lang.Character",
		"java.lang.Integer",
		"java.lang.Long",
		"java.lang.Float",
		"java.lang.Double",
	}
	for _, cls := range wrappers {
		ref := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass(cls))
		if !t18ConversionIsInert(ref) {
			t.Fatalf("t18ConversionIsInert(%s) = false, want true", cls)
		}
	}
	for _, cls := range []string{"java.lang.Object", "java.lang.CharSequence", "example.CustomBox"} {
		ref := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass(cls))
		if t18ConversionIsInert(ref) {
			t.Fatalf("t18ConversionIsInert(%s) = true, want false (non-final type may have observable toString)", cls)
		}
	}
	// Array of boxed primitive is not a primitive wrapper and must remain non-inert.
	arrRef := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaArrayType(types.NewJavaClass("java.lang.Integer")))
	if t18ConversionIsInert(arrRef) {
		t.Fatal("t18ConversionIsInert(Integer[]) = true, want false")
	}

	// End-to-end concat dispatch: boxed Integer followed by an effectful call must
	// succeed because Integer conversion is pure and order-independent.
	intVar := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Integer"))
	intVar.Id.SetName("n")
	helperRef := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("example.Helper"))
	helperRef.Id.SetName("helper")
	mt, _ := types.ParseMethodDescriptor("()Ljava/lang/String;")
	effectCall := &values.FunctionCallExpression{
		Object: helperRef, ClassName: "example.Helper", FunctionName: "tag", Descriptor: "()Ljava/lang/String;",
		FuncType: mt.FunctionType(), Kind: values.InvokeVirtual,
	}
	recipe := values.NewJavaLiteral("\u0001:\u0001", t18StringType())
	req := CallSiteRequest{
		Identity:            IdentityMakeConcatWithConstants,
		CallSiteName:        "makeConcatWithConstants",
		CallSiteDescriptor:  "(Ljava/lang/Integer;Ljava/lang/String;)Ljava/lang/String;",
		StaticArgs:          []values.JavaValue{recipe},
		DynamicArgs:         []values.JavaValue{intVar, effectCall},
		TargetSourceVersion: 21,
		ClassMajor:          65,
	}
	res := DispatchInvokeDynamic(req, nil, nil, t18StringType())
	if res.Status != "" {
		t.Fatalf("DispatchInvokeDynamic(Integer + effectCall) failed: status=%q reason=%q", res.Status, res.Reason)
	}
	src := res.Value.String(&class_context.ClassContext{})
	if !strings.Contains(src, "n") || !strings.Contains(src, "tag()") {
		t.Fatalf("unexpected concat output: %s", src)
	}
}

func TestLongtailR19BoundMethodRefTypeVarReceiverErasure(t *testing.T) {
	meta := map[string]callbinding.Class{
		"java/lang/Object": {Name: "java/lang/Object", Public: true, ParentsComplete: true, MembersComplete: true},
		"example/Base":     {Name: "example/Base", Public: true, Parents: []string{"java/lang/Object"}, ParentsComplete: true, MembersComplete: true},
		"example/Sub":      {Name: "example/Sub", Public: true, Parents: []string{"example/Base"}, ParentsComplete: true, MembersComplete: true},
		"example/SuperBox": {Name: "example/SuperBox", Public: true, IsInterface: true, Parents: []string{"java/lang/Object"}, ParentsComplete: true, MembersComplete: true},
		"example/Box":      {Name: "example/Box", Public: true, Parents: []string{"java/lang/Object", "example/SuperBox"}, ParentsComplete: true, MembersComplete: true},
	}
	constant := func(desc string) values.JavaValue {
		return values.NewCustomValue(func(*class_context.ClassContext) string { return desc }, func() types.JavaType { return types.NewJavaClass("java.lang.invoke.MethodType") })
	}

	cases := []struct {
		name           string
		retain         bool
		implOwner      string
		wantErasedCast string
	}{
		{
			name:           "same_owner_retained_erases_bound_tv_receiver",
			retain:         true,
			implOwner:      "example/Box",
			wantErasedCast: "((example.Box)(",
		},
		{
			name:           "supertype_owner_retained_erases_to_owner",
			retain:         true,
			implOwner:      "example/SuperBox",
			wantErasedCast: "((example.SuperBox)(",
		},
		{
			name:           "strict_precision_keeps_receiver_unmodified",
			retain:         false,
			implOwner:      "example/Box",
			wantErasedCast: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := &class_context.ClassContext{
				ClassName:            "example.Caller",
				ClassSig:             "<T:Lexample/Sub;>Ljava/lang/Object;",
				RetainUnprovedSource: tc.retain,
				InvocationMetadata: func(n string) (callbinding.Class, bool) {
					c, ok := meta[n]
					return c, ok
				},
			}
			ctx.TypeParams = []string{"T"}
			impl := &values.JavaClassMember{
				Name:        tc.implOwner,
				Member:      "contains",
				Description: "(Lexample/Base;)Z",
				RefKind:     RefInvokeVirtual,
			}
			if tc.implOwner == "example/SuperBox" {
				impl.RefKind = RefInvokeInterface
			}
			key := class_context.MethodDescKey("contains", impl.Description)
			ctx.SiblingClassSig = func(owner string) (string, map[string]string, bool) {
				if owner == "example/Box" || owner == "example/SuperBox" {
					return "<E:Lexample/Base;>Ljava/lang/Object;", map[string]string{key: "(TE;)Z"}, true
				}
				return "", nil, false
			}
			recvType := types.NewParameterizedType("example.Box", []types.JavaType{types.NewJavaTypeVariable("T")})
			recv := values.NewJavaRef(utils.NewRootVariableId(), nil, recvType)
			recv.Id.SetName("box")
			val := t19MethodRef(
				CallSiteRequest{},
				&Decompiler{FunctionContext: ctx},
				[]values.JavaValue{constant("(Ljava/lang/Object;)Z"), impl, constant("(Lexample/Sub;)Z")},
				impl,
				[]values.JavaValue{recv},
				types.NewParameterizedType("java.util.function.Predicate", []types.JavaType{types.NewJavaClass("example.Sub")}),
			)
			src := val.String(ctx)
			if tc.wantErasedCast == "" {
				if strings.Contains(src, "((example.Box)(") || strings.Contains(src, "((example.SuperBox)(") {
					t.Fatalf("strict precision unexpectedly erased receiver: %s", src)
				}
			} else if !strings.Contains(src, tc.wantErasedCast) {
				t.Fatalf("expected erased receiver cast %q in %q", tc.wantErasedCast, src)
			}
		})
	}
}
