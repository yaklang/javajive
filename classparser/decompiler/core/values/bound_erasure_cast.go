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
	return syntheticBoundErasureTypeVarQuery(ctx, operand, target, newReceiverTypeQuery())
}

func syntheticBoundErasureTypeVarQuery(ctx *class_context.ClassContext, operand JavaValue, target types.JavaType, query *receiverTypeQuery) types.JavaType {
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
	if !ok || call == nil || call.Descriptor == "" {
		return nil
	}
	var ret types.JavaType
	if call.IsStatic {
		ret = call.inferredGenericMethodReturnQuery(ctx, query)
	} else {
		if call.IsSpecialInvoke || call.Object == nil || (call.Kind != InvokeVirtual && call.Kind != InvokeInterface) {
			return nil
		}
		raw, args := call.receiverParamTypeArgsQuery(ctx, query)
		if (raw == "" || len(args) == 0) && ctx.ClassName != "" && len(ctx.ClassTypeParams) > 0 {
			if iref, isRef := UnpackSoltValue(call.Object).(*JavaRef); isRef && iref != nil && iref.IsThis {
				raw = ctx.ClassName
				args = make([]types.JavaType, len(ctx.ClassTypeParams))
				for i, p := range ctx.ClassTypeParams {
					args[i] = types.NewJavaTypeVariable(p)
				}
			}
		}
		if raw == "" || len(args) == 0 {
			return nil
		}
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

// RetainedExprTypeVar recovers the bare in-scope type variable produced by an
// expression in RetainUnprovedSource mode (without mutating computational
// types). Used by SSA SlotWeb fixed-point propagation so chained F-bounded
// operations keep their type-variable local declarations across assignments.
func RetainedExprTypeVar(ctx *class_context.ClassContext, v JavaValue) types.JavaType {
	if ctx == nil || !ctx.RetainUnprovedSource || v == nil {
		return nil
	}
	return retainedExprTypeVarQuery(ctx, v, newReceiverTypeQuery())
}

func retainedExprTypeVarQuery(ctx *class_context.ClassContext, v JavaValue, query *receiverTypeQuery) types.JavaType {
	if ctx == nil || !ctx.RetainUnprovedSource || v == nil {
		return nil
	}
	u := UnpackSoltValue(v)
	if u == nil {
		return nil
	}
	switch x := u.(type) {
	case *JavaRef:
		if x == nil || x.IsThis {
			return nil
		}
		if x.WebDeclType != nil {
			if name, ok := bareInScopeTypeVarName(ctx, x.WebDeclType); ok {
				return types.NewJavaTypeVariable(name)
			}
		}
		if declared := recoverParameterGenericType(ctx, x); declared != nil {
			if name, ok := bareInScopeTypeVarName(ctx, declared); ok {
				return types.NewJavaTypeVariable(name)
			}
		}
		if name, ok := bareInScopeTypeVarName(ctx, x.Type()); ok {
			return types.NewJavaTypeVariable(name)
		}
		return nil
	case *CastExpression:
		if x == nil || x.Binding {
			return nil
		}
		if x.typeVarView != nil {
			if name, ok := bareInScopeTypeVarName(ctx, x.typeVarView); ok {
				return types.NewJavaTypeVariable(name)
			}
		}
		if x.OriginalCheckCast {
			return syntheticBoundErasureTypeVarQuery(ctx, x.Value, x.TargetType, query)
		}
		return nil
	case *RefMember:
		if sf := SourceFieldType(ctx, x); sf != nil {
			if name, ok := bareInScopeTypeVarName(ctx, sf); ok {
				return types.NewJavaTypeVariable(name)
			}
		}
		return nil
	case *FunctionCallExpression:
		if x == nil {
			return nil
		}
		var ret types.JavaType
		if inferred := x.inferredGenericMethodReturnQuery(ctx, query); inferred != nil {
			ret = inferred
		}
		if ret == nil && !x.IsStatic && (!x.IsSpecialInvoke || x.isCurrentClass(ctx)) && x.Object != nil {
			if iref, ok := UnpackSoltValue(x.Object).(*JavaRef); ok && iref != nil && iref.IsThis {
				if sig := ctx.MethodSignatureByDesc(x.FunctionName, x.Descriptor); sig != "" && len(types.MethodFormalTypeParamNames(sig)) == 0 {
					if _, _, r := types.ParseMethodSignatureFull(sig, ctx); r != nil {
						ret = r
					}
				}
				if ret == nil && ctx.SiblingClassSig != nil && ctx.ClassName != "" && len(ctx.ClassTypeParams) > 0 {
					recvArgs := make([]types.JavaType, len(ctx.ClassTypeParams))
					for i, p := range ctx.ClassTypeParams {
						recvArgs[i] = types.NewJavaTypeVariable(p)
					}
					_, r, mf := types.ResolveInstantiatedSignatureExact(ctx, ctx.SiblingClassSig, ctx.ClassName, recvArgs, x.FunctionName, x.Descriptor, len(x.Arguments))
					if len(mf) == 0 {
						ret = r
					}
				}
			} else if !x.IsSpecialInvoke {
				if recvRaw, recvArgs := x.receiverParamTypeArgsQuery(ctx, query); recvRaw != "" && len(recvArgs) > 0 {
					if ctx.SiblingClassSig != nil {
						_, r, mf := types.ResolveInstantiatedSignatureExact(ctx, ctx.SiblingClassSig, recvRaw, recvArgs, x.FunctionName, x.Descriptor, len(x.Arguments))
						if len(mf) == 0 {
							ret = r
						}
					}
					if ret == nil {
						ret = jdkBoundErasureReturn(recvRaw, x.FunctionName, len(x.Arguments), recvArgs)
					}
				}
			}
		}
		if ret != nil {
			if name, ok := bareInScopeTypeVarName(ctx, ret); ok {
				// Ensure erasure of the recovered type variable matches the call's JVM descriptor return.
				if callRetRaw, ok := types.RawClassFQN(x.Type()); ok {
					if erasure := typeVarFirstBoundErasure(ctx, name); erasure != "" && sameErasureClassName(erasure, callRetRaw) {
						return types.NewJavaTypeVariable(name)
					}
				}
			}
		}
		return nil
	}
	return nil
}

// TypeVarFirstBoundErasure exposes the erased first bound of an in-scope type variable.
func TypeVarFirstBoundErasure(ctx *class_context.ClassContext, name string) string {
	return typeVarFirstBoundErasure(ctx, name)
}

func bareInScopeTypeVarName(ctx *class_context.ClassContext, t types.JavaType) (string, bool) {
	if ctx == nil || t == nil || t.IsArray() {
		return "", false
	}
	if _, isParam := types.AsParameterizedType(t); isParam {
		return "", false
	}
	if name, ok := types.TypeVariableName(t); ok && ctx.IsTypeParam(name) && !ctx.RawEraseTypeVar(name) {
		return name, true
	}
	if jc, ok := t.RawType().(*types.JavaClass); ok && jc != nil && ctx.IsTypeParam(jc.Name) && !ctx.RawEraseTypeVar(jc.Name) {
		return jc.Name, true
	}
	return "", false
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
