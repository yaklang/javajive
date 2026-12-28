package statements

import (
	"fmt"
	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"strings"
)

// A declared supertype return can consume a descriptor-exact factory result.
// Prove the reference widening from declared hierarchy metadata before using
// the existing chain planner at the producer's own erasure. The unchecked
// generic view remains outside that call; overload selection, operand order
// and any original operand checks stay unchanged. Unrelated/narrowing results
// and unavailable hierarchy evidence cannot license this adaptation.
func erasedWidenedReturnChain(ctx *class_context.ClassContext, call *values.FunctionCallExpression) (*values.FunctionCallExpression, bool) {
	if ctx == nil || call == nil || ctx.InvocationMetadata == nil {
		return nil, false
	}
	ft, ok := ctx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil {
		return nil, false
	}
	target, ok := types.AsParameterizedType(ft.ReturnType)
	if !ok || len(target.TypeArgs) == 0 {
		return nil, false
	}
	_, ret, err := callbinding.Descriptor(ctx.CurrentMethodDesc)
	_, produced, producerErr := callbinding.Descriptor(call.Descriptor)
	if err != nil || producerErr != nil || ret == produced ||
		ret != "L"+strings.ReplaceAll(target.RawClassName, ".", "/")+";" ||
		!strings.HasPrefix(produced, "L") ||
		!callbinding.Assignable(produced, ret, ctx.InvocationMetadata) {
		return nil, false
	}
	return call.PlanErasedResultChain(ctx, produced)
}

// A cast already chosen by return lowering suppresses poly target inference.
// Bridge invariant generic types through that SAME return erasure. The extra
// raw cast cannot add a new runtime check or move the existing check, and this
// helper never introduces a cast to a previously uncast poly expression.
func renderExistingReturnCast(ctx *class_context.ClassContext, target, expr string) string {
	if ctx != nil {
		if ft, ok := ctx.FunctionType.(*types.JavaFuncType); ok && ft != nil && ft.ReturnType != nil && target == ft.ReturnType.String(ctx) {
			if p, ok := types.AsParameterizedType(ft.ReturnType); ok && len(p.TypeArgs) > 0 {
				_, ret, err := callbinding.Descriptor(ctx.CurrentMethodDesc)
				raw := strings.ReplaceAll(p.RawClassName, ".", "/")
				if err == nil && ret == "L"+raw+";" {
					return fmt.Sprintf("return (%s) (%s) (%s)", target, ctx.ShortTypeName(strings.ReplaceAll(raw, "/", ".")), expr)
				}
			}
		}
	}
	return fmt.Sprintf("return (%s) (%s)", target, expr)
}

// The return descriptor supplies the raw view, not a guessed payload subtype.
func erasedFactoryReturnCast(ctx *class_context.ClassContext, value values.JavaValue) (string, string) {
	if ctx == nil {
		return "", ""
	}
	ft, ok := ctx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil {
		return "", ""
	}
	returnType := ft.ReturnType
	p, ok := types.AsParameterizedType(returnType)
	if (!ok || len(p.TypeArgs) == 0) && ctx.RetainUnprovedSource && ctx.CurrentMethodSig != "" {
		if _, _, sigRet := types.ParseMethodSignatureFull(ctx.CurrentMethodSig, ctx); sigRet != nil && !sigRet.IsArray() {
			if sp, sok := types.AsParameterizedType(sigRet); sok && len(sp.TypeArgs) > 0 {
				returnType = sigRet
				p, ok = sp, true
			}
		}
	}
	if !ok || len(p.TypeArgs) == 0 {
		return "", ""
	}
	_, ret, e := callbinding.Descriptor(ctx.CurrentMethodDesc)
	if e != nil || len(ret) < 3 || ret[0] != 'L' || ret[len(ret)-1] != ';' {
		return "", ""
	}
	retInternal := ret[1 : len(ret)-1]
	rawNorm := strings.ReplaceAll(strings.ReplaceAll(p.RawClassName, ".", "/"), "$", "/")
	if rawNorm != strings.ReplaceAll(retInternal, "$", "/") {
		return "", ""
	}
	var prove func(values.JavaValue, int) bool
	prove = func(v values.JavaValue, depth int) bool {
		if depth > 32 {
			return false
		}
		if t, ok := values.UnpackSoltValue(v).(*values.TernaryExpression); ok {
			return prove(t.TrueValue, depth+1) && prove(t.FalseValue, depth+1)
		}
		if values.IsNullLiteral(values.UnpackSoltValue(v)) || values.ErasedFactoryReturn(ctx, v, ret) ||
			(ctx.RetainUnprovedSource && values.ErasedFactoryAssignmentView(v, returnType, ctx) != v) {
			return true
		}
		call, ok := values.UnpackSoltValue(v).(*values.FunctionCallExpression)
		if !ok || ctx.InvocationMetadata == nil {
			return false
		}
		_, produced, err := callbinding.Descriptor(call.Descriptor)
		// The new view is a proved widening at the final return edge. It
		// cannot check a payload, change an operand or retarget an inner call.
		return err == nil && callbinding.Assignable(produced, ret, ctx.InvocationMetadata) && values.ErasedZeroInputFactoryResult(ctx, call, produced)
	}
	if !prove(value, 0) {
		return "", ""
	}
	return returnType.String(ctx), ctx.ShortTypeName(strings.ReplaceAll(retInternal, "/", "."))
}

// Zero arguments do not make an invocation a generic poly factory. A fixed
// declaration such as Container<?> make() cannot infer Container<T> from the
// enclosing return target. Use its exact static declaration and identical JVM
// result erasure to restore the unchecked source view. Genuine method-formal
// factories retain target inference; missing or ambiguous bindings fail closed.
// No call operand, dispatch tuple, origin or payload check is changed.
func fixedParameterizedFactoryReturn(ctx *class_context.ClassContext, call *values.FunctionCallExpression) bool {
	if ctx == nil || call == nil || ctx.InvocationMetadata == nil || ctx.SiblingClassSig == nil || !call.IsStatic || call.Kind != values.InvokeStatic || call.IsSpecialInvoke || len(call.Arguments) != 0 || !call.HasOriginPC {
		return false
	}
	ft, ok := ctx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil {
		return false
	}
	target, ok := types.AsParameterizedType(ft.ReturnType)
	if !ok || ft.ReturnType.IsArray() || len(target.TypeArgs) == 0 {
		return false
	}
	ps, produced, err := callbinding.Descriptor(call.Descriptor)
	_, ret, consumerErr := callbinding.Descriptor(ctx.CurrentMethodDesc)
	raw := "L" + strings.ReplaceAll(target.RawClassName, ".", "/") + ";"
	if err != nil || consumerErr != nil || len(ps) != 0 || produced != ret || ret != raw {
		return false
	}
	owner := strings.ReplaceAll(call.ClassName, ".", "/")
	family, err := callbinding.FamilyOf(callbinding.Witness{Owner: owner, Name: call.FunctionName, Desc: call.Descriptor, Kind: callbinding.Static}, ctx.InvocationMetadata)
	if err != nil || !family.Complete || family.Proof != callbinding.Unique || family.Target == nil || !family.Target.Static || family.Target.Bridge || family.Target.Varargs {
		return false
	}
	// Direct declaration evidence prevents an inherited name/arity match from
	// borrowing another producer's Signature. The descriptor remains part of key.
	meta, known := ctx.InvocationMetadata(owner)
	if !known || meta.Name != owner || !meta.MembersComplete {
		return false
	}
	matches := 0
	for _, method := range meta.Methods {
		if method.Name != call.FunctionName {
			continue
		}
		parameters, _, err := callbinding.Descriptor(method.Desc)
		if err != nil {
			return false
		}
		if len(parameters) == 0 {
			if method.Desc != call.Descriptor || !method.Static {
				return false
			}
			matches++
		}
	}
	if matches != 1 {
		return false
	}
	_, signatures, known := ctx.SiblingClassSig(owner)
	if !known {
		return false
	}
	signature := signatures[class_context.MethodDescKey(call.FunctionName, call.Descriptor)]
	if !fixedFactoryResultSignature(signature) || len(types.MethodFormalTypeParamNames(signature)) != 0 || len(types.TypeVarRefsInMethodSig(signature)) != 0 {
		return false
	}
	_, parameters, source := types.ParseMethodSignatureFull(signature, ctx)
	declared, ok := types.AsParameterizedType(source)
	return ok && !source.IsArray() && len(parameters) == 0 && len(declared.TypeArgs) > 0 && strings.ReplaceAll(declared.RawClassName, ".", "/") == strings.ReplaceAll(target.RawClassName, ".", "/") && source.String(ctx) != ft.ReturnType.String(ctx)
}

// The legacy Signature parser accepts a valid prefix. Bound this proof to one
// complete reference result with no trailing token or throws-variable scope.
func fixedFactoryResultSignature(signature string) bool {
	if len(signature) > 4096 || !strings.HasPrefix(signature, "()L") {
		return false
	}
	depth := 0
	for i := 2; i < len(signature); i++ {
		switch signature[i] {
		case '<':
			depth++
			if depth > 32 {
				return false
			}
		case '>':
			depth--
			if depth < 0 {
				return false
			}
		case ';':
			if depth == 0 {
				return i == len(signature)-1
			}
		}
	}
	return false
}

// retainedErasedStaticFactoryReturn detects a returned static generic factory
// call whose erased Object argument conflicts with a non-Object return type
// argument in the enclosing method's parameterized return (e.g. returning
// `Pair.of(key, this.values[i])` where `this.values` is `Object[]` from a
// method returning `Pair<Long, V>`). Bridging through the shared raw return
// erasure (`(Pair<Long, V>) (Pair) (Pair.of(...))`) breaks the contradictory
// inference constraint at zero runtime checkcast cost. Strictly RetainUnprovedSource.
func retainedErasedStaticFactoryReturn(ctx *class_context.ClassContext, call *values.FunctionCallExpression) bool {
	if ctx == nil || !ctx.RetainUnprovedSource || call == nil || !call.IsStatic ||
		call.Kind != values.InvokeStatic || call.IsSpecialInvoke || len(call.Arguments) == 0 {
		return false
	}
	if ctx.SourceGenericInvocationBound != nil && ctx.SourceGenericInvocationBound(call) {
		return false
	}
	ft, ok := ctx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil || ft.ReturnType.IsArray() {
		return false
	}
	target, ok := types.AsParameterizedType(ft.ReturnType)
	if !ok || target == nil || len(target.TypeArgs) == 0 {
		return false
	}
	ps, produced, err := callbinding.Descriptor(call.Descriptor)
	_, ret, retErr := callbinding.Descriptor(ctx.CurrentMethodDesc)
	raw := "L" + strings.ReplaceAll(target.RawClassName, ".", "/") + ";"
	if err != nil || retErr != nil || len(ps) != len(call.Arguments) || ret != raw {
		return false
	}
	if produced != ret && (ctx.InvocationMetadata == nil || !callbinding.Assignable(produced, ret, ctx.InvocationMetadata)) {
		return false
	}
	owner := strings.ReplaceAll(call.ClassName, ".", "/")
	sig := ""
	if ctx.SiblingClassSig != nil {
		if _, methods, known := ctx.SiblingClassSig(owner); known {
			sig = methods[class_context.MethodDescKey(call.FunctionName, call.Descriptor)]
		}
	}
	if sig == "" && ctx.InvocationMetadata != nil {
		if meta, known := ctx.InvocationMetadata(owner); known {
			for _, m := range meta.Methods {
				if m.Name == call.FunctionName && m.Desc == call.Descriptor && m.Static {
					sig = m.Signature
					break
				}
			}
		}
	}
	if sig == "" {
		return false
	}
	methodFormals := types.MethodFormalTypeParamNames(sig)
	if len(methodFormals) == 0 {
		return false
	}
	formalSet := make(map[string]bool, len(methodFormals))
	for _, name := range methodFormals {
		formalSet[name] = true
	}
	_, params, declaredRet := types.ParseMethodSignatureFull(sig, ctx)
	if len(params) != len(call.Arguments) || declaredRet == nil {
		return false
	}
	declPT, ok := types.AsParameterizedType(declaredRet)
	if !ok || declPT == nil {
		return false
	}
	if strings.ReplaceAll(declPT.RawClassName, ".", "/") != strings.ReplaceAll(target.RawClassName, ".", "/") {
		if ctx.InvocationMetadata == nil {
			return false
		}
		projected, proved := types.ProjectInstantiatedSupertype(ctx, declaredRet, target.RawClassName, ctx.InvocationMetadata)
		if !proved {
			return false
		}
		declPT, ok = types.AsParameterizedType(projected)
		if !ok || declPT == nil {
			return false
		}
	}
	if len(declPT.TypeArgs) != len(target.TypeArgs) {
		return false
	}
	constrainedFormals := map[string]bool{}
	for idx, dta := range declPT.TypeArgs {
		if dta == nil || target.TypeArgs[idx] == nil {
			continue
		}
		tvName, isTV := types.TypeVariableName(dta)
		if !isTV {
			if jc, okJC := dta.RawType().(*types.JavaClass); okJC && jc != nil && formalSet[jc.Name] {
				tvName, isTV = jc.Name, true
			}
		}
		if !isTV || !formalSet[tvName] {
			continue
		}
		tta := target.TypeArgs[idx]
		if wc, isWC := tta.(*types.JavaWildcardType); isWC && (wc.Variant == "?" || wc.Variant == "") && wc.Bound == nil {
			continue
		}
		if rawArg, okRaw := types.RawClassFQN(tta); okRaw && rawArg == "java.lang.Object" {
			continue
		}
		constrainedFormals[tvName] = true
	}
	if len(constrainedFormals) == 0 {
		return false
	}
	for i, p := range params {
		if p == nil || ps[i] != "Ljava/lang/Object;" {
			continue
		}
		tvName, isTV := types.TypeVariableName(p)
		if !isTV {
			if jc, okJC := p.RawType().(*types.JavaClass); okJC && jc != nil && formalSet[jc.Name] {
				tvName, isTV = jc.Name, true
			}
		}
		if !isTV || !constrainedFormals[tvName] {
			continue
		}
		arg := call.Arguments[i]
		if arg == nil || values.IsNullLiteral(values.UnpackSoltValue(arg)) {
			continue
		}
		srcType := arg.Type()
		if ref, isRef := values.UnpackSoltValue(arg).(*values.JavaRef); isRef && ref != nil && ref.WebDeclType != nil {
			srcType = ref.WebDeclType
		}
		if srcType == nil || srcType.IsArray() {
			continue
		}
		if rawSrc, okRaw := types.RawClassFQN(srcType); okRaw && rawSrc == "java.lang.Object" {
			return true
		}
	}
	return false
}
