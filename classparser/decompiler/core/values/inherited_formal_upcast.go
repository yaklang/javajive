package values

import (
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// unprovenInheritedFormalUpcast reports that re-casting an argument to the
// descriptor's erased formal would only widen it.
//
// JVMS 4.10.1.9 guarantees the argument's static class is assignable to the
// invoked descriptor's formal. When the receiver's member table is incomplete
// (the method is inherited from a generic parent), the erased formal can be a
// strict supertype of the instantiated formal. Spelling that
// erased supertype as a cast then NARROWS the generic call and javac rejects
// it. Without a checkcast in the bytecode the original source never cast the
// argument, so the faithful source is the uncast value.
//
// Applies only to instance invocations (a static or constructor overload set
// would need the cast to pin the descriptor), only to arguments whose static
// type is an already-declared concrete class (never Object, null, a lambda, or
// an unresolved local).
func (f *FunctionCallExpression) unprovenInheritedFormalUpcast(arg JavaValue, actual, formal *types.JavaClass, ctx *class_context.ClassContext) bool {
	if f == nil || ctx == nil || actual == nil || formal == nil ||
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
	if actual.Name == "java.lang.Object" || f.overloadFamilyProof(ctx) == overloadCompete && !f.inapplicableOverloads(ctx) {
		return false
	}
	switch value := v.(type) {
	case *RefMember, *FunctionCallExpression, *NewExpression:
	case *JavaRef:
		if value == nil {
			return false
		}
		if !(value.IsThis || value.IsParam) {
			if value.WebDeclType == nil && (value.Val == nil || IsNullLiteral(UnpackSoltValue(value.Val))) {
				return false
			}
		}
	default:
		return false
	}
	return provenOverloadWidening(actual.Name, formal.Name, ctx) || actualHierarchyHidden(actual, ctx)
}

// A same-arity rival cannot change lookup if one of its inputs rejects the
// actual operands even in loose invocation context. A poly argument, varargs
// candidate or incomplete hierarchy requires the existing overload pin.
func (f *FunctionCallExpression) inapplicableOverloads(ctx *class_context.ClassContext) bool {
	if ctx == nil || ctx.InvocationMetadata == nil || f.Kind != InvokeVirtual && f.Kind != InvokeInterface {
		return false
	}
	w := callbinding.Witness{Owner: strings.ReplaceAll(f.ClassName, ".", "/"), Name: f.FunctionName, Desc: f.Descriptor}
	family, err := callbinding.FamilyOf(w, ctx.InvocationMetadata)
	if err != nil || !family.Complete || family.Target == nil || family.Proof != callbinding.Compete {
		return false
	}
	args := make([]string, len(f.Arguments))
	for i, arg := range f.Arguments {
		ref, ok := valueUnwrapSlot(arg).(*JavaRef)
		if !ok || ref == nil || ref.CustomValue != nil || ref.StackVar != nil || ref.IsThis {
			return false
		}
		t := ref.Type()
		if source := provedSourceValueType(ctx, ref); source != nil {
			t = source
		}
		raw, known := types.RawClassFQN(t)
		if !known || ctx.IsTypeParam(raw) {
			return false
		}
		args[i] = bindingType(t)
	}
	provider := callbinding.WithReferenceAncestry(ctx.InvocationMetadata, ctx.SiblingSuperTypes, ctx.Work)
	for _, m := range family.Methods {
		if m.Desc == f.Descriptor || m.SourceInaccessible {
			continue
		}
		params, _, err := callbinding.Descriptor(m.Desc)
		if err != nil || m.Varargs || m.Bridge {
			return false
		}
		if applies, known := callbinding.FixedArgumentsApplicable(args, params, provider, ctx.Work); !known || applies {
			return false
		}
	}
	return true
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

// retainedReceiverBoundCastArg recognizes an external/unresolved instance call
// on a parameterized receiver `Recv<..., T, ...>` whose descriptor formal is a
// supertype of an in-scope type variable's erased first bound, fed an argument carrying an original
// bytecode `CHECKCAST Bound`. Because `T` erases to `Bound`, casting the inner
// value to `(T)` preserves the exact runtime `CHECKCAST Bound` while satisfying
// the instantiated receiver formal type.
func (f *FunctionCallExpression) retainedReceiverBoundCastArg(arg JavaValue, formal *types.JavaClass, ctx *class_context.ClassContext) (string, JavaValue) {
	if f == nil || ctx == nil || formal == nil || formal.Name == "java.lang.Object" ||
		f.IsStatic || f.IsSpecialInvoke || f.Object == nil || (f.Kind != InvokeVirtual && f.Kind != InvokeInterface) {
		return "", nil
	}
	ce, ok := UnpackSoltValue(arg).(*CastExpression)
	if !ok || ce == nil || ce.Binding || !ce.OriginalCheckCast || ce.TargetType == nil || ce.Value == nil {
		return "", nil
	}
	castRaw, ok := types.RawClassFQN(ce.TargetType)
	if !ok || castRaw == "" || sameErasureClassName(castRaw, formal.Name) {
		return "", nil
	}
	if f.overloadFamilyProof(ctx) != overloadUnknown {
		return "", nil
	}
	recvRaw, recvArgs := f.receiverParamTypeArgs(ctx)
	if recvRaw == "" || len(recvArgs) == 0 {
		return "", nil
	}
	matched := ""
	for _, ta := range recvArgs {
		name, isTV := bareInScopeTypeVarName(ctx, ta)
		if !isTV {
			continue
		}
		erasure := typeVarFirstBoundErasure(ctx, name)
		if erasure == "" || !sameErasureClassName(erasure, castRaw) {
			continue
		}
		if matched != "" && matched != name {
			return "", nil
		}
		matched = name
	}
	if matched == "" {
		return "", nil
	}
	return matched, ce.Value
}
