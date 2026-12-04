package values

import (
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// unprovenInheritedFormalUpcast reports that re-casting an argument to the
// descriptor's erased formal would only widen it.
//
// JVMS 4.10.1.9 guarantees the argument's static class is assignable to the
// invoked descriptor's formal. When the receiver's member table is incomplete
// (the method is inherited from a hidden/external generic parent such as
// `Parent<M extends Bound>.set(M)`), the erased formal (`Matrix`) can be a
// strict supertype of the real source formal (`M := DMatrixD1`). Spelling that
// erased supertype as a cast then NARROWS the generic call and javac rejects
// it. Without a checkcast in the bytecode the original source never cast the
// argument, so the faithful source is the uncast value.
//
// Applies only to instance invocations (a static or constructor overload set
// would need the cast to pin the descriptor), only to arguments whose static
// type is an already-declared concrete class (never Object, null, a lambda, or
// an unresolved local), and only in the compatibility (retain-unproved) mode.
func (f *FunctionCallExpression) unprovenInheritedFormalUpcast(arg JavaValue, actual, formal *types.JavaClass, ctx *class_context.ClassContext) bool {
	if f == nil || ctx == nil || !ctx.RetainUnprovedSource || actual == nil || formal == nil ||
		f.IsSpecialInvoke || f.IsStatic || f.FunctionName == "<init>" ||
		(f.Kind != InvokeVirtual && f.Kind != InvokeInterface) ||
		formal.Name == "java.lang.Object" {
		return false
	}
	v := UnpackSoltValue(arg)
	if v == nil || isWitnessLambdaArg(v) {
		return false
	}
	if IsNullLiteral(v) {
		// An untyped null cannot re-bind a non-competing family; the cast could
		// only narrow a generic formal. Unknown families are recorded unproven.
		switch f.overloadFamilyProof(ctx) {
		case overloadUnique:
			return true
		case overloadUnknown:
			f.noteUnknownOverloadFamily(ctx)
			return true
		}
		return false
	}
	if actual.Name == "java.lang.Object" || f.overloadFamilyProof(ctx) != overloadUnknown {
		return false
	}
	switch value := v.(type) {
	case *RefMember, *FunctionCallExpression, *NewExpression:
	case *JavaRef:
		if value == nil {
			return false
		}
		if !(value.IsThis || value.IsParam) {
			if value.Val == nil || IsNullLiteral(UnpackSoltValue(value.Val)) {
				return false
			}
		}
	default:
		return false
	}
	return provenOverloadWidening(actual.Name, formal.Name, ctx) || actualHierarchyHidden(actual, ctx)
}

// actualHierarchyHidden is true when the hierarchy of the actual class cannot
// be inspected (external, unresolved), so no edge can disprove the
// JVM-verified assignment.
func actualHierarchyHidden(actual *types.JavaClass, ctx *class_context.ClassContext) bool {
	if ctx == nil || ctx.InvocationMetadata == nil {
		return true
	}
	meta, known := ctx.InvocationMetadata(strings.ReplaceAll(actual.Name, ".", "/"))
	return !known || !meta.ParentsComplete
}
