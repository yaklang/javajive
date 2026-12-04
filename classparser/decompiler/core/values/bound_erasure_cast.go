package values

import (
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// SyntheticBoundErasureTypeVar recognises the CHECKCAST javac inserts whenever
// a generic member returning a type variable `X` is consumed at `X`'s erasure
// (JLS 4.6, JVMS 6.5 checkcast): the call's descriptor returns the declaring
// class's erased bound, while the source expression has type `X`, so javac
// appends `checkcast erasure(X)`.
//
// When the instantiated generic return of the invocation is a type variable
// in scope at the use site and the cast target equals that variable's erased
// first bound, the cast is bookkeeping for the type variable, not a source
// cast. Rendering it as a raw `(Bound)` view destroys `X` (the value can no
// longer feed `foo(X, X)` or declare `X local`). The returned type variable
// replaces the raw cast target; javac re-derives the identical checkcast when
// compiling the uncast `X`-typed expression, so run-time behavior is unchanged.
//
// Only the retained-source (compatibility) mode applies this; the precision
// mode keeps every original CHECKCAST as a visible cast.
func SyntheticBoundErasureTypeVar(ctx *class_context.ClassContext, operand JavaValue, target types.JavaType) types.JavaType {
	if ctx == nil || !ctx.RetainUnprovedSource || operand == nil || target == nil || target.IsArray() {
		return nil
	}
	if _, parameterized := types.AsParameterizedType(target); parameterized {
		return nil
	}
	targetName, ok := types.RawClassFQN(target)
	if !ok || targetName == "" {
		return nil
	}
	call, ok := UnpackSoltValue(operand).(*FunctionCallExpression)
	if !ok || call == nil || call.IsStatic || call.IsSpecialInvoke || call.Object == nil || call.Descriptor == "" ||
		(call.Kind != InvokeVirtual && call.Kind != InvokeInterface) {
		return nil
	}
	raw, args := call.receiverParamTypeArgs(ctx)
	if raw == "" || len(args) == 0 {
		return nil
	}
	var ret types.JavaType
	if ctx.SiblingClassSig != nil {
		var methodFormals []string
		_, ret, methodFormals = types.ResolveInstantiatedSignatureExact(ctx, ctx.SiblingClassSig, raw, args, call.FunctionName, call.Descriptor, len(call.Arguments))
		if len(methodFormals) != 0 {
			return nil
		}
	}
	if ret == nil {
		ret = jdkBoundErasureReturn(raw, call.FunctionName, len(call.Arguments), args)
	}
	if ret == nil {
		return nil
	}
	name, ok := types.TypeVariableName(ret)
	if !ok {
		if jc, isClass := ret.RawType().(*types.JavaClass); isClass && jc != nil {
			name = jc.Name
		}
	}
	if name == "" || !ctx.IsTypeParam(name) {
		return nil
	}
	if erasure := typeVarFirstBoundErasure(ctx, name); erasure == "" || !sameErasureClassName(erasure, targetName) {
		return nil
	}
	return types.NewJavaTypeVariable(name)
}

// jdkBoundErasureReturn is the instantiated generic return of the small set of
// JDK producers whose declared return is exactly their class type argument.
func jdkBoundErasureReturn(raw, method string, argc int, args []types.JavaType) types.JavaType {
	if ret := types.InstantiateJDKMethodReturn(raw, method, argc, args); ret != nil {
		return ret
	}
	if len(args) != 1 {
		return nil
	}
	switch {
	case raw == "java.lang.Class" && method == "cast" && argc == 1,
		raw == "java.util.Optional" && (method == "get" || method == "orElseThrow") && argc == 0,
		raw == "java.util.Optional" && method == "orElse" && argc == 1,
		(raw == "java.util.List" || raw == "java.util.ArrayList" || raw == "java.util.LinkedList") &&
			(method == "get" || method == "remove") && argc == 1,
		(raw == "java.util.Queue" || raw == "java.util.Deque" || raw == "java.util.ArrayDeque") && argc == 0 &&
			(method == "poll" || method == "peek" || method == "remove" || method == "pop" ||
				method == "removeFirst" || method == "removeLast" || method == "getFirst" || method == "getLast"):
		return unwrapExtendsArg(args[0])
	}
	return nil
}

// unwrapExtendsArg is the producer view of a type argument: `? extends B` is
// usable as B; an unbounded or lower-bounded wildcard is only known to be Object.
func unwrapExtendsArg(arg types.JavaType) types.JavaType {
	if arg == nil {
		return nil
	}
	if wildcard, ok := arg.RawType().(*types.JavaWildcardType); ok {
		if wildcard == nil || wildcard.Variant != "extends" || wildcard.Bound == nil {
			return nil
		}
		return wildcard.Bound
	}
	return arg
}

// typeVarFirstBoundErasure resolves the erasure of an in-scope type variable
// from the nearest declaring signature (method scope shadows class scope).
func typeVarFirstBoundErasure(ctx *class_context.ClassContext, name string) string {
	for _, sig := range []string{ctx.CurrentMethodSig, ctx.ClassSig} {
		for _, formal := range types.ClassFormalTypeParamNames(sig) {
			if formal != name {
				continue
			}
			if bound := erasedInvocationBounds(sig)[name]; bound != "" {
				// erasedInvocationBounds yields a JVM descriptor `Lpkg/Name;`.
				trimmed := strings.TrimSuffix(strings.TrimPrefix(bound, "L"), ";")
				return strings.ReplaceAll(trimmed, "/", ".")
			}
			return ""
		}
	}
	return ""
}
