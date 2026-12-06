package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestAltMetafactoryBridgesGatedOnRetainUnprovedSource(t *testing.T) {
	samType := values.NewCustomValue(func(*class_context.ClassContext) string { return "(Ljava/lang/Object;)Ljava/lang/Object;" }, func() types.JavaType {
		return types.NewJavaClass("java.lang.invoke.MethodType")
	})
	instType := values.NewCustomValue(func(*class_context.ClassContext) string { return "(Ljava/lang/String;)Ljava/lang/String;" }, func() types.JavaType {
		return types.NewJavaClass("java.lang.invoke.MethodType")
	})
	bridgeType := values.NewCustomValue(func(*class_context.ClassContext) string { return "(Ljava/lang/CharSequence;)Ljava/lang/CharSequence;" }, func() types.JavaType {
		return types.NewJavaClass("java.lang.invoke.MethodType")
	})
	impl := &values.JavaClassMember{
		Name:        "demo/Owner",
		Member:      "lambda$run$0",
		Description: "(Ljava/lang/String;)Ljava/lang/String;",
		RefKind:     6,
	}
	intT := types.NewJavaPrimer(types.JavaInteger)
	req := CallSiteRequest{
		Identity:           IdentityLambdaAltMetafactory,
		CallSiteName:       "apply",
		CallSiteDescriptor: "()Ljava/util/function/Function;",
		StaticArgs: []values.JavaValue{
			samType,
			impl,
			instType,
			values.NewJavaLiteral(lambdaFlagBridges, intT),
			values.NewJavaLiteral(1, intT),
			bridgeType,
		},
	}
	resultType := types.NewJavaClass("java.util.function.Function")

	// Strict mode (RetainUnprovedSource=false) must fail closed on explicit bridges.
	strictDecompiler := &Decompiler{
		FunctionContext:      &class_context.ClassContext{ClassName: "demo/Owner"},
		RetainUnprovedSource: false,
	}
	strictRes := t19LambdaAdapter(req, strictDecompiler, nil, resultType)
	if strictRes.Status != "unsupported" {
		t.Fatalf("strict altMetafactory with FLAG_BRIDGES status = %q, want unsupported", strictRes.Status)
	}

	// Retained mode (RetainUnprovedSource=true) must proceed past the FLAG_BRIDGES gate
	// (it only fails later here because no lambda body dumper is attached in this unit test).
	retainedDecompiler := &Decompiler{
		FunctionContext:      &class_context.ClassContext{ClassName: "demo/Owner"},
		RetainUnprovedSource: true,
	}
	retainedRes := t19LambdaAdapter(req, retainedDecompiler, nil, resultType)
	if retainedRes.Reason == "altMetafactory explicit bridge methods require a proven source representation" {
		t.Fatalf("retained altMetafactory with FLAG_BRIDGES should not fail on bridge gate: %+v", retainedRes)
	}
}
