package values

import (
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// LowerBoundedTargetCast restores the source input type of a lower capture.
// The wildcard itself cannot be named in a cast. Its lower bound is usable
// in both invocation and assignment contexts.
func LowerBoundedTargetCast(ctx *class_context.ClassContext, target types.JavaType, value JavaValue) types.JavaType {
	cast, _ := lowerCaptureArgument(ctx, target, value)
	return cast
}

func lowerCaptureArgument(ctx *class_context.ClassContext, target types.JavaType, value JavaValue) (types.JavaType, bool) {
	if ctx == nil || target == nil || isNilJavaValue(value) {
		return nil, false
	}
	wildcard, ok := target.RawType().(*types.JavaWildcardType)
	if !ok || wildcard == nil || wildcard.Variant != "super" || !sourceDenotableWildcard(wildcard, ctx) {
		return nil, false
	}
	if IsNullLiteral(valueUnwrapSlot(value)) {
		return nil, true
	}
	actual := sourceArgumentType(ctx, value, newReceiverTypeQuery())
	bound := wildcard.Bound
	if actual == nil || types.IsWildcardType(actual) {
		return nil, false
	}
	if actual.String(ctx) == bound.String(ctx) {
		return nil, true
	}
	from, fromKnown := SourceTypeErasure(actual, ctx)
	to, toKnown := SourceTypeErasure(bound, ctx)
	formal, variable := bareInScopeTypeVarName(ctx, bound)
	if from == "Ljava/lang/Object;" && variable && !toKnown {
		return bound, true
	}
	if !fromKnown || !toKnown || !callbinding.Reference(from) || !callbinding.Reference(to) {
		return nil, false
	}
	if variable && sourceVariableExtends(ctx, actual, formal) {
		return nil, true
	}
	provider := boundedAssignableProvider(ctx)
	_, parameterized := types.AsParameterizedType(bound)
	assignable := func(from, to string) bool {
		return callbinding.Assignable(from, to, provider) ||
			strings.HasPrefix(from, "L") && strings.HasPrefix(to, "L") &&
				types.IsReferenceSubtypeBridged(strings.ReplaceAll(callbinding.Name(from), "/", "."), strings.ReplaceAll(callbinding.Name(to), "/", "."), ctx.SiblingSuperTypes)
	}
	if !variable && !parameterized && assignable(from, to) {
		return nil, true
	}
	if assignable(to, from) {
		return bound, true
	}
	return nil, false
}

func sourceVariableExtends(ctx *class_context.ClassContext, actual types.JavaType, target string) bool {
	name, ok := bareInScopeTypeVarName(ctx, actual)
	if !ok {
		return false
	}
	scopes := append([]string{ctx.CurrentMethodSig, ctx.ClassSig}, ctx.LexicalTypeParamSignatures...)
	if len(scopes) > 130 {
		return false
	}
	bounds := make([]map[string]types.JavaType, len(scopes))
	targetScope := -1
	for i, signature := range scopes {
		if len(signature) > 65535 || !erasedResultSignatureWork(ctx, signature, "") {
			return false
		}
		bounds[i] = types.FormalTypeParamBounds(signature)
		if _, declared := bounds[i][target]; declared && targetScope < 0 {
			targetScope = i
		}
	}
	scope := 0
	for steps := 0; ok && steps < 32; steps++ {
		for scope < len(bounds) && bounds[scope][name] == nil {
			scope++
		}
		if scope == len(bounds) {
			return false
		}
		if name == target {
			return scope == targetScope
		}
		// A bound resolves outward from its own declaration scope.
		name, ok = bareInScopeTypeVarName(ctx, bounds[scope][name])
	}
	return false
}

// Preserve the substituted wildcard until the input's capture is classified.
// The ordinary parameter resolver intentionally projects or rejects captures.
func (f *FunctionCallExpression) captureInputFormals(ctx *class_context.ClassContext) (string, []types.JavaType) {
	if ctx == nil || f == nil || f.IsStatic || f.bindingPlanned || f.Object == nil ||
		f.IsSpecialInvoke || (f.Kind != InvokeVirtual && f.Kind != InvokeInterface) ||
		len(f.Arguments) == 0 || len(f.Arguments) > 255 {
		return "", nil
	}
	raw, args := f.receiverParamTypeArgs(ctx)
	hasWildcard := false
	for _, arg := range args {
		hasWildcard = hasWildcard || types.IsWildcardType(arg)
	}
	if !hasWildcard {
		return "", nil
	}
	params, _, methodFormals := f.InstantiatedReceiverSignature(ctx, raw, args)
	if len(params) != len(f.Arguments) {
		return "", nil
	}
	for i, param := range params {
		if javaTypeMentionsNames(param, methodFormals) {
			params[i] = nil
		}
	}
	return raw, params
}

func upperCapture(typ types.JavaType) bool {
	if typ == nil {
		return false
	}
	w, ok := typ.RawType().(*types.JavaWildcardType)
	return ok && w != nil && (w.Variant == "extends" || w.Variant == "")
}

func (f *FunctionCallExpression) captureInputConflict(params []types.JavaType) bool {
	for i, param := range params {
		arg := f.Arguments[i]
		if upperCapture(param) && !isNilJavaValue(arg) && !IsNullLiteral(valueUnwrapSlot(arg)) {
			return true
		}
	}
	return false
}

func (f *FunctionCallExpression) planWildcardReceiverWrite(ctx *class_context.ClassContext) (*FunctionCallExpression, bool) {
	raw, params := f.captureInputFormals(ctx)
	if raw == "" || ctx.InvocationMetadata == nil || !f.captureInputConflict(params) {
		return nil, false
	}
	w := f.sourceOverloadWitness()
	owner, known := ctx.InvocationMetadata(w.Owner)
	metadata := boundedAssignableProvider(ctx)
	if !known || owner.Name != w.Owner || !owner.Public || owner.IsInterface != (f.Kind == InvokeInterface) ||
		!callbinding.Assignable("L"+strings.ReplaceAll(raw, ".", "/")+";", "L"+w.Owner+";", metadata) {
		return nil, false
	}
	physical, _, err := callbinding.Descriptor(f.Descriptor)
	if err != nil || len(physical) != len(params) {
		return nil, false
	}
	target, rivals, complete := callbinding.SourceOverloads(w, w.Owner, strings.ReplaceAll(ctx.ClassName, ".", "/"), len(params), ctx.InvocationMetadata, ctx.Work)
	if target == nil || !complete {
		return nil, false
	}
	out := f.Clone()
	for i, token := range physical {
		arg := f.Arguments[i]
		if isNilJavaValue(arg) || isWitnessLambdaArg(arg) {
			return nil, false
		}
		actual := erasedInvocationArgumentType(arg, token)
		if !callbinding.Assignable(actual, token, metadata) &&
			(callbinding.Reference(token) || !callbinding.PrimitiveWidening(actual, token)) {
			return nil, false
		}
		pin := false
		for _, rival := range rivals {
			pin = pin || !rival.Expanded && rival.Parameters[i] != token
		}
		if pin && actual != token {
			typ, err := types.ParseDescriptor(token)
			if err != nil {
				return nil, false
			}
			out.Arguments[i] = &CastExpression{Value: arg, TargetType: typ, Binding: true, OriginPC: f.OriginPC}
		}
	}
	out.Object = &CastExpression{Value: f.Object, TargetType: types.NewJavaClass(strings.ReplaceAll(w.Owner, "/", ".")), Binding: true, OriginPC: f.OriginPC}
	out.bindingPlanned = true
	return out, true
}
