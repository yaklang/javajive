package statements

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestWildcardFieldReadAssignedToParameterizedFieldRawBridge(t *testing.T) {
	ctx := &class_context.ClassContext{
		ClassName:       "example.Holder",
		ClassTypeParams: []string{"T"},
		TypeParams:      []string{"T"},
		FieldSignatures: map[string]string{
			"left":  "Lexample/Holder$Sink<TT;>;",
			"EMPTY": "Lexample/Holder$Sink<*>;",
		},
	}

	thisRef := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("example.Holder"))
	thisRef.IsThis = true
	sinkRaw := types.NewJavaClass("example.Holder$Sink")
	left := values.NewRefMember(thisRef, "left", sinkRaw)
	empty := values.NewJavaClassMember("example.Holder", "EMPTY", "Lexample/Holder$Sink;", sinkRaw)

	// Precision mode must remain invariant (no raw bridge).
	ctx.RetainUnprovedSource = false
	if got := wildcardObjectAssignRawBridge(ctx, left, empty); got != "" {
		t.Fatalf("precision mode wildcardObjectAssignRawBridge = %q, want empty", got)
	}

	// RetainUnprovedSource mode recovers EMPTY's wildcard field signature and bridges via raw Sink.
	ctx.RetainUnprovedSource = true
	if got := wildcardObjectAssignRawBridge(ctx, left, empty); got != "Holder$Sink" {
		t.Fatalf("retained mode wildcardObjectAssignRawBridge = %q, want Holder$Sink", got)
	}
}

func TestErasedArrayFactoryFieldStoreChain(t *testing.T) {
	ctx := &class_context.ClassContext{
		ClassName:       "example.Container",
		ClassTypeParams: []string{"K", "V"},
		TypeParams:      []string{"K", "V"},
		FieldSignatures: map[string]string{
			"elements": "Ljava/util/List<TK;>;",
			"iterator": "Ljava/util/Iterator<Ljava/util/Map$Entry<TK;TV;>;>;",
			"names":    "Ljava/util/List<Ljava/lang/String;>;",
		},
	}

	thisRef := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("example.Container"))
	thisRef.IsThis = true

	asListDesc := "([Ljava/lang/Object;)Ljava/util/List;"
	asListMT, err := types.ParseMethodDescriptor(asListDesc)
	if err != nil {
		t.Fatal(err)
	}
	objArr := values.NewNewArrayExpression(types.NewJavaArrayType(types.NewJavaClass("java.lang.Object")), values.NewJavaLiteral(4, types.NewJavaPrimer(types.JavaInteger)))
	asListCall := values.NewFunctionCallExpression(nil, values.NewJavaClassMember("java.util.Arrays", "asList", asListDesc, asListMT), asListMT.FunctionType())
	asListCall.IsStatic = true
	asListCall.Descriptor = asListDesc
	asListCall.Arguments = []values.JavaValue{objArr}

	iterDesc := "()Ljava/util/Iterator;"
	iterMT, err := types.ParseMethodDescriptor(iterDesc)
	if err != nil {
		t.Fatal(err)
	}
	entryArr := values.NewNewArrayExpression(types.NewJavaArrayType(types.NewJavaClass("java.util.Map$Entry")), values.NewJavaLiteral(0, types.NewJavaPrimer(types.JavaInteger)))
	asListEntries := values.NewFunctionCallExpression(nil, values.NewJavaClassMember("java.util.Arrays", "asList", asListDesc, asListMT), asListMT.FunctionType())
	asListEntries.IsStatic = true
	asListEntries.Descriptor = asListDesc
	asListEntries.Arguments = []values.JavaValue{entryArr}
	iterCall := values.NewFunctionCallExpression(asListEntries, values.NewJavaClassMember("java.util.List", "iterator", iterDesc, iterMT), iterMT.FunctionType())
	iterCall.Descriptor = iterDesc

	leftList := values.NewRefMember(thisRef, "elements", types.NewJavaClass("java.util.List"))
	leftIter := values.NewRefMember(thisRef, "iterator", types.NewJavaClass("java.util.Iterator"))

	// Precision mode must remain invariant.
	ctx.RetainUnprovedSource = false
	if got := parameterizedFieldStoreRawCast(ctx, leftList, asListCall); got != "" {
		t.Fatalf("precision mode List cast = %q, want empty", got)
	}
	if got := parameterizedFieldStoreRawCast(ctx, leftIter, iterCall); got != "" {
		t.Fatalf("precision mode Iterator cast = %q, want empty", got)
	}

	// RetainUnprovedSource mode bridges both via raw List / Iterator.
	ctx.RetainUnprovedSource = true
	if got := parameterizedFieldStoreRawCast(ctx, leftList, asListCall); got != "List" {
		t.Fatalf("retained mode List cast = %q, want List", got)
	}
	if got := parameterizedFieldStoreRawCast(ctx, leftIter, iterCall); got != "Iterator" {
		t.Fatalf("retained mode Iterator cast = %q, want Iterator", got)
	}

	// Matching array element type (String[] into List<String>) does not trigger a spurious bridge.
	strArr := values.NewNewArrayExpression(types.NewJavaArrayType(types.NewJavaClass("java.lang.String")), values.NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger)))
	asListStrings := values.NewFunctionCallExpression(nil, values.NewJavaClassMember("java.util.Arrays", "asList", asListDesc, asListMT), asListMT.FunctionType())
	asListStrings.IsStatic = true
	asListStrings.Descriptor = asListDesc
	asListStrings.Arguments = []values.JavaValue{strArr}
	leftNames := values.NewRefMember(thisRef, "names", types.NewJavaClass("java.util.List"))
	if got := parameterizedFieldStoreRawCast(ctx, leftNames, asListStrings); got != "" {
		t.Fatalf("matching String[] into List<String> got unexpected cast %q", got)
	}
}
