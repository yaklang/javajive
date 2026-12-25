package values

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR21InstanceofArrayVsNonArrayBridge(t *testing.T) {
	ctxRetain := &class_context.ClassContext{ClassName: "demo.Caller", RetainUnprovedSource: true}
	ctxStrict := &class_context.ClassContext{ClassName: "demo.Caller", RetainUnprovedSource: false}

	dblArr := types.NewJavaArrayType(types.NewJavaPrimer(types.JavaDouble))
	evalType := types.NewJavaClass("demo.Result")
	objType := types.NewJavaClass("java.lang.Object")
	cloneableType := types.NewJavaClass("java.lang.Cloneable")
	serType := types.NewJavaClass("java.io.Serializable")

	mkRef := func(name string, typ types.JavaType) *JavaRef {
		r := NewJavaRef(utils.NewRootVariableId(), nil, typ)
		r.Id.SetName(name)
		return r
	}

	// Non-array class vs array target: illegal in JLS 15.20.2 without Object bridge.
	evalRef := mkRef("res", evalType)
	io1 := NewOriginalInstanceOf(evalRef, dblArr, 12)
	if got := io1.String(ctxRetain); !strings.Contains(got, "((java.lang.Object)(res)) instanceof") {
		t.Fatalf("expected Object bridge for class instanceof array in RetainUnprovedSource, got %q", got)
	}
	if got := io1.String(ctxStrict); strings.Contains(got, "java.lang.Object") {
		t.Fatalf("strict Precision mode must not inject unproved Object bridge, got %q", got)
	}

	// Array operand vs non-array concrete class target: also requires Object bridge.
	arrRef := mkRef("arr", dblArr)
	io2 := NewOriginalInstanceOf(arrRef, evalType, 14)
	if got := io2.String(ctxRetain); !strings.Contains(got, "((java.lang.Object)(arr)) instanceof") {
		t.Fatalf("expected Object bridge for array instanceof class in RetainUnprovedSource, got %q", got)
	}

	// Object / Cloneable / Serializable are legal supertypes of arrays: must NOT bridge.
	for _, legal := range []types.JavaType{objType, cloneableType, serType} {
		if got := NewOriginalInstanceOf(mkRef("x", legal), dblArr, 16).String(ctxRetain); strings.Contains(got, "((java.lang.Object)") {
			t.Fatalf("legal supertype %s instanceof array must not bridge, got %q", legal.String(ctxRetain), got)
		}
		if got := NewOriginalInstanceOf(arrRef, legal, 18).String(ctxRetain); strings.Contains(got, "((java.lang.Object)") {
			t.Fatalf("array instanceof legal supertype %s must not bridge, got %q", legal.String(ctxRetain), got)
		}
	}
}

func TestLongtailR21RetainedErasedParamArgRawBridge(t *testing.T) {
	ctxRetain := &class_context.ClassContext{
		ClassName:            "demo.Holder",
		RetainUnprovedSource: true,
		TypeParams:           []string{"V", "R"},
	}
	ctxStrict := &class_context.ClassContext{
		ClassName:            "demo.Holder",
		RetainUnprovedSource: false,
		TypeParams:           []string{"V", "R"},
	}

	obj := types.NewJavaClass("java.lang.Object")
	erasedFn := types.NewParameterizedType("java.util.function.Function", []types.JavaType{obj, obj})
	concreteFn := types.NewParameterizedType("java.util.function.Function", []types.JavaType{
		types.NewJavaClass("java.lang.String"),
		types.NewJavaClass("java.lang.Integer"),
	})
	wildcardFormal := types.NewParameterizedType("java.util.function.Function", []types.JavaType{
		&types.JavaWildcardType{Variant: "super", Bound: types.NewJavaClass("V")},
		&types.JavaWildcardType{Variant: "extends", Bound: types.NewJavaClass("R")},
	})
	unboundedFormal := types.NewParameterizedType("java.util.function.Function", []types.JavaType{
		&types.JavaWildcardType{Variant: "?"},
		&types.JavaWildcardType{Variant: "?"},
	})

	erasedRef := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.util.function.Function"))
	erasedRef.Id.SetName("fn")
	erasedRef.WebDeclType = erasedFn

	if bridge := retainedErasedParamArgRawBridge(ctxRetain, wildcardFormal, true, erasedRef); bridge != "Function" {
		t.Fatalf("expected raw Function bridge in RetainUnprovedSource, got %q", bridge)
	}
	if bridge := retainedErasedParamArgRawBridge(ctxStrict, wildcardFormal, true, erasedRef); bridge != "" {
		t.Fatalf("strict Precision mode must not bridge erased param arg, got %q", bridge)
	}
	if bridge := retainedErasedParamArgRawBridge(ctxRetain, unboundedFormal, true, erasedRef); bridge != "" {
		t.Fatalf("unbounded wildcard formal does not need bridge, got %q", bridge)
	}

	concreteRef := NewJavaRef(utils.NewRootVariableId(), nil, concreteFn)
	concreteRef.Id.SetName("typedFn")
	if bridge := retainedErasedParamArgRawBridge(ctxRetain, wildcardFormal, true, concreteRef); bridge != "" {
		t.Fatalf("non-erased concrete parameterization must not be bridged, got %q", bridge)
	}
}
