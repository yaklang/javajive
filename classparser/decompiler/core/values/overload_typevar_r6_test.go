package values

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestOverloadSlotDiffersSkipsInapplicableVarargsArrayForNonArrayArg(t *testing.T) {
	setMeta := callbinding.Class{
		Name:            "java/util/Set",
		Public:          true,
		IsInterface:     true,
		MembersComplete: true,
		ParentsComplete: true,
		Methods: []callbinding.Method{
			{Name: "of", Desc: "(Ljava/lang/Object;)Ljava/util/Set;", Static: true, Public: true, Generic: true},
			{Name: "of", Desc: "([Ljava/lang/Object;)Ljava/util/Set;", Static: true, Public: true, Generic: true, Varargs: true},
		},
	}
	strMeta := callbinding.Class{
		Name:            "java/lang/String",
		Public:          true,
		MembersComplete: true,
		ParentsComplete: true,
		Methods: []callbinding.Method{
			{Name: "valueOf", Desc: "(Ljava/lang/Object;)Ljava/lang/String;", Static: true, Public: true},
			{Name: "valueOf", Desc: "(Ljava/lang/String;)Ljava/lang/String;", Static: true, Public: true},
		},
	}
	meta := map[string]callbinding.Class{
		setMeta.Name: setMeta,
		strMeta.Name: strMeta,
	}
	ctx := &class_context.ClassContext{
		ClassName: "example.Caller",
		InvocationMetadata: func(name string) (callbinding.Class, bool) {
			c, ok := meta[name]
			return c, ok
		},
	}

	makeStaticCall := func(owner, name, desc string, arg JavaValue) *FunctionCallExpression {
		mt, err := types.ParseMethodDescriptor(desc)
		if err != nil {
			t.Fatalf("ParseMethodDescriptor(%q): %v", desc, err)
		}
		m := &JavaClassMember{Name: owner, Member: name, Description: desc, JavaType: mt}
		call := NewFunctionCallExpression(nil, m, mt.FunctionType())
		call.IsStatic = true
		call.Kind = InvokeStatic
		call.Descriptor = desc
		call.Arguments = []JavaValue{arg}
		return call
	}

	// Non-array argument to Set.of(E) must NOT emit an (Object) cast that breaks E inference.
	scalarArg := NewCustomValue(func(*class_context.ClassContext) string { return "StandardOpenOption.READ" }, func() types.JavaType {
		return types.NewJavaClass("java.nio.file.StandardOpenOption")
	})
	scalarCall := makeStaticCall("java.util.Set", "of", "(Ljava/lang/Object;)Ljava/util/Set;", scalarArg)
	if got := scalarCall.renderArgAt(0, ctx); got != "StandardOpenOption.READ" {
		t.Fatalf("Set.of(scalar) arg = %q, want StandardOpenOption.READ without (Object) cast", got)
	}

	// Array argument to Set.of(E) MUST retain (Object) so varargs Set.of(E...) does not steal it.
	arrayArg := NewCustomValue(func(*class_context.ClassContext) string { return "opts" }, func() types.JavaType {
		return types.NewJavaArrayType(types.NewJavaClass("java.nio.file.StandardOpenOption"))
	})
	arrayCall := makeStaticCall("java.util.Set", "of", "(Ljava/lang/Object;)Ljava/util/Set;", arrayArg)
	if got := arrayCall.renderArgAt(0, ctx); !strings.Contains(got, "(Object)") {
		t.Fatalf("Set.of(array) arg = %q, want (Object) overload pin", got)
	}

	// Competing non-array overload (String.valueOf(Object) vs String.valueOf(String)) MUST retain (Object).
	strArg := NewCustomValue(func(*class_context.ClassContext) string { return "s" }, func() types.JavaType {
		return types.NewJavaClass("java.lang.String")
	})
	strCall := makeStaticCall("java.lang.String", "valueOf", "(Ljava/lang/Object;)Ljava/lang/String;", strArg)
	if got := strCall.renderArgAt(0, ctx); !strings.Contains(got, "(Object)") {
		t.Fatalf("String.valueOf((Object) s) arg = %q, want (Object) overload pin", got)
	}
}

func TestSameClassMethodTypeVarArrayParamCast(t *testing.T) {
	desc := "([Ljava/lang/Object;)I"
	mt, err := types.ParseMethodDescriptor(desc)
	if err != nil {
		t.Fatal(err)
	}
	thisRef := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("example.GenericBox"))
	thisRef.IsThis = true

	objArr := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaArrayType(types.NewJavaClass("java.lang.Object")))
	objArr.Id.SetName("values")

	member := &JavaClassMember{Name: "example.GenericBox", Member: "position", Description: desc, JavaType: mt}
	call := NewFunctionCallExpression(thisRef, member, mt.FunctionType())
	call.Descriptor = desc
	call.IsSpecialInvoke = true
	call.Arguments = []JavaValue{objArr}

	ctx := &class_context.ClassContext{
		ClassName:       "example.GenericBox",
		ClassSig:        "<T:Ljava/lang/Object;>Ljava/lang/Object;",
		ClassTypeParams: []string{"T"},
		TypeParams:      []string{"T"},
		MethodSignatures: map[string]string{
			class_context.MethodSigKey("position", 1): "([TT;)I",
			class_context.MethodSigKey("bounded", 1):  "([TT;)I",
		},
	}

	if got := call.renderArgAt(0, ctx); got != "(T[])(values)" {
		t.Fatalf("same-class T[] param render = %q, want (T[])(values)", got)
	}

	// Mismatched erasure (bounded T extends Number -> [Ljava/lang/Number;) must NOT synthesize a runtime checkcast from Object[].
	boundedDesc := "([Ljava/lang/Number;)I"
	bmt, err := types.ParseMethodDescriptor(boundedDesc)
	if err != nil {
		t.Fatal(err)
	}
	boundedMember := &JavaClassMember{Name: "example.GenericBox", Member: "bounded", Description: boundedDesc, JavaType: bmt}
	boundedCall := NewFunctionCallExpression(thisRef, boundedMember, bmt.FunctionType())
	boundedCall.Descriptor = boundedDesc
	boundedCall.IsSpecialInvoke = true
	boundedCall.Arguments = []JavaValue{objArr}

	if got := boundedCall.renderArgAt(0, ctx); strings.Contains(got, "(T[])") {
		t.Fatalf("mismatched array erasure must not emit (T[]) cast, got %q", got)
	}
}

func TestSlotValueResetPreservesPrimitiveCallReturnType(t *testing.T) {
	desc := "(ILjava/io/StringWriter;)Z"
	mt, err := types.ParseMethodDescriptor(desc)
	if err != nil {
		t.Fatal(err)
	}
	member := &JavaClassMember{Name: "example.Translator", Member: "translate", Description: desc, JavaType: mt}
	call := NewFunctionCallExpression(nil, member, mt.FunctionType())
	call.Descriptor = desc
	call.HasOriginPC = true
	call.OriginPC = 11

	// Reused local slot initially had provisional int type; folding a boolean-returning
	// call into that slot must NOT overwrite the call's JVM boolean return type.
	slot := NewSlotValue(nil, types.NewJavaPrimer(types.JavaInteger))
	slot.ResetValue(call)

	gotPrim, ok := call.Type().RawType().(*types.JavaPrimer)
	if !ok || gotPrim.Name != types.JavaBoolean {
		t.Fatalf("call return type after SlotValue.ResetValue = %v, want boolean", call.Type())
	}
	if !OriginalBooleanStackWord(slot) {
		t.Fatalf("slot folding boolean call must remain OriginalBooleanStackWord")
	}
}
