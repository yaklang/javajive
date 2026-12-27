package values

import (
	"fmt"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// jdkFixedObjectParamSubtypes lists non-generic JDK classes whose inherited
// parameterization fixes all type arguments to java.lang.Object (for example,
// Properties extends Hashtable<Object, Object> / Map<Object, Object>). Passing
// such a value to a concrete/wildcard parameterized supertype formal (such as
// Map<? extends String, ? extends String>) fails in javac without an unchecked
// raw supertype bridge `(Map)(val)`.
var jdkFixedObjectParamSubtypes = map[string]bool{
	"java.util.Properties": true,
}

func isPlatformSubtypeOf(sub, sup string) bool {
	if sub == "" || sup == "" || sub == sup {
		return false
	}
	visited := map[string]bool{sub: true}
	queue := []string{sub}
	for len(queue) > 0 && len(visited) <= 64 {
		cur := queue[0]
		queue = queue[1:]
		parents, ok := types.KnownPlatformSuperTypes(cur)
		if !ok {
			continue
		}
		for _, p := range parents {
			if p == sup {
				return true
			}
			if !visited[p] {
				visited[p] = true
				queue = append(queue, p)
			}
		}
	}
	return false
}

// isNonGenericFixedObjectSubtype reports whether rawSrc is a non-generic class
// provably assignable to targetRaw whose inherited parameterization fixes
// Object type arguments (making direct conversion to a constrained
// parameterization of targetRaw fail in javac without a raw supertype bridge).
func isNonGenericFixedObjectSubtype(funcCtx *class_context.ClassContext, rawSrc, targetRaw string) bool {
	if rawSrc == "" || targetRaw == "" || rawSrc == targetRaw {
		return false
	}
	if jdkFixedObjectParamSubtypes[rawSrc] && isPlatformSubtypeOf(rawSrc, targetRaw) {
		return true
	}
	if funcCtx == nil || funcCtx.InvocationMetadata == nil {
		return false
	}
	srcInternal := strings.ReplaceAll(rawSrc, ".", "/")
	targetInternal := strings.ReplaceAll(targetRaw, ".", "/")
	if !callbinding.Assignable("L"+srcInternal+";", "L"+targetInternal+";", funcCtx.InvocationMetadata) {
		return false
	}
	cs, known := invocationClassSignature(funcCtx, srcInternal)
	if !known || cs == "" || len(types.ClassFormalTypeParamNames(cs)) != 0 {
		return false
	}
	sup, ifaces := types.ParseClassSignatureSupers(cs)
	candidates := make([]types.JavaType, 0, 1+len(ifaces))
	if sup != nil {
		candidates = append(candidates, sup)
	}
	candidates = append(candidates, ifaces...)
	for _, cand := range candidates {
		pt, ok := types.AsParameterizedType(cand)
		if !ok || pt == nil || len(pt.TypeArgs) == 0 {
			continue
		}
		candInternal := strings.ReplaceAll(pt.RawClassName, ".", "/")
		if candInternal != targetInternal && !callbinding.Assignable("L"+candInternal+";", "L"+targetInternal+";", funcCtx.InvocationMetadata) {
			continue
		}
		allObject := true
		for _, ta := range pt.TypeArgs {
			if !isJavaLangObjectType(ta) {
				allObject = false
				break
			}
		}
		if allObject {
			return true
		}
	}
	return false
}

// retainedErasedMethodParamRawBridge bridges a partially-erased parameterized
// operand (e.g. `BiFunction<Object, Void, Object>` or `BiFunction<Long, Object, Object>`)
// passed to a generic instance method whose formal mentions a method type
// variable (e.g. `<U> mapValues(BiFunction<K, V, U>)`, where resolvedParamType
// declines because `U` is not in scope at the call site). When at least one
// `Object` type argument of the operand corresponds to a non-Object class/concrete
// argument of the callee formal, casting through the shared raw erasure
// (`(BiFunction)(arg)`) restores unchecked convertibility at zero runtime
// checkcast cost. Strictly RetainUnprovedSource.
func (f *FunctionCallExpression) retainedErasedMethodParamRawBridge(i int, arg JavaValue, funcCtx *class_context.ClassContext) string {
	if f == nil || funcCtx == nil || !funcCtx.RetainUnprovedSource || f.IsStatic || f.Object == nil || arg == nil || i < 0 || i >= len(f.Arguments) {
		return ""
	}
	if isWitnessLambdaArg(UnpackSoltValue(arg)) || IsNullLiteral(UnpackSoltValue(arg)) {
		return ""
	}
	ps, _, err := callbinding.Descriptor(f.Descriptor)
	if err != nil || i >= len(ps) || !strings.HasPrefix(ps[i], "L") {
		return ""
	}
	srcType := arg.Type()
	if ref, isRef := UnpackSoltValue(arg).(*JavaRef); isRef && ref != nil && ref.WebDeclType != nil {
		srcType = ref.WebDeclType
	}
	paramRaw := strings.ReplaceAll(ps[i][1:len(ps[i])-1], "/", ".")
	apt, okA := types.AsParameterizedType(srcType)
	fixedObjSub := false
	if okA && apt != nil {
		if apt.RawClassName != paramRaw || len(apt.TypeArgs) == 0 {
			return ""
		}
		hasObjectArg := false
		for _, ta := range apt.TypeArgs {
			if isJavaLangObjectType(ta) {
				hasObjectArg = true
				break
			}
		}
		if !hasObjectArg {
			return ""
		}
	} else if srcType != nil && !srcType.IsArray() {
		if rawSrc, okRaw := types.RawClassFQN(srcType); okRaw && isNonGenericFixedObjectSubtype(funcCtx, rawSrc, paramRaw) {
			fixedObjSub = true
		} else {
			return ""
		}
	} else {
		return ""
	}
	if f.overloadFamilyProof(funcCtx) == overloadCompete {
		return ""
	}
	owner := strings.ReplaceAll(f.ClassName, ".", "/")
	_, classSig, sig := erasedInvocationDeclaration(funcCtx, owner, f.FunctionName, f.Descriptor)
	if sig == "" {
		return ""
	}
	methodFormals := types.MethodFormalTypeParamNames(sig)
	methodFormalSet := make(map[string]bool, len(methodFormals))
	for _, mf := range methodFormals {
		methodFormalSet[mf] = true
	}
	_, params, _ := types.ParseMethodSignatureFull(sig, funcCtx)
	if i >= len(params) || params[i] == nil {
		return ""
	}
	fpt, okF := types.AsParameterizedType(params[i])
	if !okF || fpt == nil || fpt.RawClassName != paramRaw || len(fpt.TypeArgs) == 0 {
		return ""
	}
	if !fixedObjSub && len(fpt.TypeArgs) != len(apt.TypeArgs) {
		return ""
	}
	// Substitute receiver type arguments for class formals when available.
	sigma := map[string]types.JavaType{}
	classFormals := types.ClassFormalTypeParamNames(classSig)
	_, recvArgs := f.receiverParamTypeArgs(funcCtx)
	for idx := 0; idx < len(classFormals) && idx < len(recvArgs); idx++ {
		if !methodFormalSet[classFormals[idx]] && recvArgs[idx] != nil {
			sigma[classFormals[idx]] = recvArgs[idx]
		}
	}
	for k, fta := range fpt.TypeArgs {
		if !fixedObjSub && !isJavaLangObjectType(apt.TypeArgs[k]) {
			continue
		}
		if fta == nil {
			continue
		}
		if len(sigma) > 0 {
			fta = types.SubstituteTypeVars(fta, sigma)
		}
		if isJavaLangObjectType(fta) {
			continue
		}
		if wc, isWC := fta.(*types.JavaWildcardType); isWC && (wc.Variant == "?" || wc.Variant == "") && wc.Bound == nil {
			continue
		}
		// Skip slots whose formal is a bare method type parameter (inference can
		// simply instantiate U = Object without mismatch).
		if tv, okTV := types.TypeVariableName(fta); okTV && methodFormalSet[tv] {
			continue
		}
		if jc, okJC := fta.RawType().(*types.JavaClass); okJC && jc != nil && methodFormalSet[jc.Name] {
			continue
		}
		return types.NewJavaClass(paramRaw).String(funcCtx)
	}
	return ""
}

// retainedBoundedZeroArgFactoryRawBridge bridges a zero-argument static generic
// factory whose type parameter carries a non-Object upper bound (such as
// `Comparator.<T extends Comparable<? super T>>naturalOrder()`) when passed to
// a parameterized formal whose type argument is an unconstrained type variable
// (`Comparator<K>` where `K extends Object`). Casting through the shared raw
// erasure (`(Comparator)(Comparator.naturalOrder())`) avoids an inference-bound
// failure in javac at zero runtime checkcast cost. Strictly RetainUnprovedSource.
func (f *FunctionCallExpression) retainedBoundedZeroArgFactoryRawBridge(i int, argType types.JavaType, resolvedGeneric bool, arg JavaValue, funcCtx *class_context.ClassContext) string {
	if f == nil || funcCtx == nil || !funcCtx.RetainUnprovedSource || arg == nil || i < 0 || i >= len(f.Arguments) {
		return ""
	}
	call, ok := UnpackSoltValue(arg).(*FunctionCallExpression)
	if !ok || call == nil || !call.IsStatic || call.Kind != InvokeStatic || len(call.Arguments) != 0 {
		return ""
	}
	ps, _, err := callbinding.Descriptor(f.Descriptor)
	_, callRet, callErr := callbinding.Descriptor(call.Descriptor)
	if err != nil || callErr != nil || i >= len(ps) || !strings.HasPrefix(ps[i], "L") || ps[i] != callRet {
		return ""
	}
	// Resolve the static factory's generic Signature to inspect its method bounds.
	callOwner := strings.ReplaceAll(call.ClassName, ".", "/")
	_, _, callSig := erasedInvocationDeclaration(funcCtx, callOwner, call.FunctionName, call.Descriptor)
	if callSig == "" {
		return ""
	}
	callBounds := erasedInvocationBounds(callSig)
	if len(callBounds) == 0 {
		return ""
	}
	boundedFormals := map[string]string{}
	for name, boundDesc := range callBounds {
		if boundDesc != "" && boundDesc != "Ljava/lang/Object;" {
			boundedFormals[name] = boundDesc
		}
	}
	if len(boundedFormals) == 0 {
		return ""
	}
	_, _, callDeclaredRet := types.ParseMethodSignatureFull(callSig, funcCtx)
	callRetPT, okCR := types.AsParameterizedType(callDeclaredRet)
	if !okCR || callRetPT == nil || len(callRetPT.TypeArgs) == 0 {
		return ""
	}
	// Determine the expected formal parameterized type at slot i of f.
	var formalPT *types.JavaParameterizedType
	if resolvedGeneric && argType != nil {
		if pt, okPT := types.AsParameterizedType(argType); okPT {
			formalPT = pt
		}
	}
	if formalPT == nil {
		fOwner := strings.ReplaceAll(f.ClassName, ".", "/")
		var fSig string
		if f.FunctionName == "<init>" {
			if _, methods, known := invocationSignatureEvidence(funcCtx, fOwner); known {
				fSig = methods[class_context.MethodDescKey(f.FunctionName, f.Descriptor)]
			}
			if fSig == "" && funcCtx.SiblingCtorSig != nil {
				fSig, _ = funcCtx.SiblingCtorSig(fOwner, len(f.Arguments))
			}
		} else {
			_, _, fSig = erasedInvocationDeclaration(funcCtx, fOwner, f.FunctionName, f.Descriptor)
		}
		if fSig != "" {
			_, fParams, _ := types.ParseMethodSignatureFull(fSig, funcCtx)
			if i < len(fParams) && fParams[i] != nil {
				if pt, okPT := types.AsParameterizedType(fParams[i]); okPT {
					formalPT = pt
				}
			}
		}
	}
	if formalPT == nil || formalPT.RawClassName != callRetPT.RawClassName || len(formalPT.TypeArgs) != len(callRetPT.TypeArgs) {
		return ""
	}
	if f.overloadFamilyProof(funcCtx) == overloadCompete {
		return ""
	}
	for idx, cra := range callRetPT.TypeArgs {
		if cra == nil || formalPT.TypeArgs[idx] == nil {
			continue
		}
		tvName, isTV := types.TypeVariableName(cra)
		if !isTV {
			if jc, okJC := cra.RawType().(*types.JavaClass); okJC && jc != nil && boundedFormals[jc.Name] != "" {
				tvName, isTV = jc.Name, true
			}
		}
		boundDesc := boundedFormals[tvName]
		if !isTV || boundDesc == "" {
			continue
		}
		targetArg := formalPT.TypeArgs[idx]
		// Check whether targetArg is an unconstrained type variable (bound == Object)
		// or a type not provably assignable to boundDesc.
		targetTV, isTargetTV := types.TypeVariableName(targetArg)
		if !isTargetTV {
			if jc, okJC := targetArg.RawType().(*types.JavaClass); okJC && jc != nil && funcCtx.IsTypeParam(jc.Name) {
				targetTV, isTargetTV = jc.Name, true
			}
		}
		if isTargetTV {
			targetBound := "Ljava/lang/Object;"
			for _, sig := range []string{funcCtx.CurrentMethodSig, funcCtx.ClassSig} {
				if sig == "" {
					continue
				}
				if b := types.ClassFormalTypeParamErasures(sig)[targetTV]; b != "" {
					targetBound = "L" + strings.ReplaceAll(b, ".", "/") + ";"
					break
				}
			}
			if targetBound != boundDesc && (funcCtx.InvocationMetadata == nil || !callbinding.Assignable(targetBound, boundDesc, funcCtx.InvocationMetadata)) {
				return types.NewJavaClass(callRetPT.RawClassName).String(funcCtx)
			}
		}
	}
	return ""
}

// retainedErasedObjectArgReceiverRawCast handles an instance invocation on a
// parameterized receiver (e.g. `Map<V, Map<V, E>> out`) whose JVM descriptor
// returns `Ljava/lang/Object;` and passes a non-null `Object`-typed sentinel
// (e.g. `DEFAULT = new Object()`) into a formal instantiated to a parameterized
// type (`Map<V, E>`). Casting the sentinel argument to `(Map<V, E>)` would
// throw ClassCastException at runtime; viewing the receiver raw
// (`((Map)(this.out)).get(k, DEFAULT)`) preserves exact bytecode semantics with
// zero runtime checkcast cost. Strictly RetainUnprovedSource.
func (f *FunctionCallExpression) retainedErasedObjectArgReceiverRawCast(funcCtx *class_context.ClassContext) string {
	if f == nil || funcCtx == nil || !funcCtx.RetainUnprovedSource || f.IsStatic || f.IsSpecialInvoke ||
		f.FunctionName == "<init>" || f.Object == nil ||
		(f.Kind != InvokeVirtual && f.Kind != InvokeInterface) || funcCtx.InvocationMetadata == nil {
		return ""
	}
	if funcCtx.SourceGenericInvocationBound != nil && funcCtx.SourceGenericInvocationBound(f) {
		return ""
	}
	ps, ret, err := callbinding.Descriptor(f.Descriptor)
	if err != nil || (ret != "Ljava/lang/Object;" && ret != "V") || len(ps) == 0 || len(ps) != len(f.Arguments) {
		return ""
	}
	raw, recvArgs := f.receiverParamTypeArgs(funcCtx)
	implicitLambdaReceiver := false
	if (raw == "" || len(recvArgs) == 0) && ret == "V" && len(funcCtx.ImplicitLambdaParamIDs) > 0 {
		if ref, isRef := UnpackSoltValue(f.Object).(*JavaRef); isRef && ref != nil && ref.Id != nil && funcCtx.ImplicitLambdaParamIDs[ref.Id] {
			implicitLambdaReceiver = true
		}
	}
	if !implicitLambdaReceiver && (raw == "" || len(recvArgs) == 0) {
		return ""
	}
	owner := strings.ReplaceAll(f.ClassName, ".", "/")
	declaring, classSig, sig := erasedInvocationDeclaration(funcCtx, owner, f.FunctionName, f.Descriptor)
	if declaring == "" || sig == "" || strings.Contains(sig, "^") {
		return ""
	}
	recvDesc := bindingType(f.Object.Type())
	if !callbinding.Assignable(recvDesc, "L"+declaring+";", funcCtx.InvocationMetadata) {
		return ""
	}
	declMeta, known := funcCtx.InvocationMetadata(declaring)
	if !known || !declMeta.Public {
		return ""
	}
	kind := callbinding.Virtual
	if f.Kind == InvokeInterface {
		kind = callbinding.Interface
	}
	family, ferr := callbinding.FamilyOf(callbinding.Witness{Owner: declaring, Name: f.FunctionName, Desc: f.Descriptor, Kind: kind}, funcCtx.InvocationMetadata)
	if ferr != nil || !family.Complete || family.Proof != callbinding.Unique || family.Target == nil || !family.Target.Public || family.Target.Static || family.Target.Bridge {
		return ""
	}
	if implicitLambdaReceiver {
		classFormals := types.ClassFormalTypeParamNames(classSig)
		if len(classFormals) == 0 || len(types.MethodFormalTypeParamNames(sig)) != 0 {
			return ""
		}
		classFormalSet := make(map[string]bool, len(classFormals))
		for _, cf := range classFormals {
			classFormalSet[cf] = true
		}
		_, sigParams, _ := types.ParseMethodSignatureFull(sig, funcCtx)
		if len(sigParams) != len(ps) {
			return ""
		}
		for i, arg := range f.Arguments {
			if ps[i] != "Ljava/lang/Object;" || arg == nil || sigParams[i] == nil {
				continue
			}
			if IsNullLiteral(UnpackSoltValue(arg)) || isWitnessLambdaArg(UnpackSoltValue(arg)) {
				continue
			}
			if !valueMentionsAnyFormal(sigParams[i], classFormalSet) {
				continue
			}
			srcType := arg.Type()
			if ref, isRef := UnpackSoltValue(arg).(*JavaRef); isRef && ref != nil && ref.WebDeclType != nil {
				srcType = ref.WebDeclType
			}
			if isJavaLangObjectType(srcType) {
				return strings.ReplaceAll(declaring, "/", ".")
			}
		}
		return ""
	}
	inst, _, methodFormals := types.ResolveInstantiatedSignatureExact(
		funcCtx,
		func(n string) (string, map[string]string, bool) { return invocationSignatureEvidence(funcCtx, n) },
		raw, recvArgs, f.FunctionName, f.Descriptor, len(ps),
	)
	if len(inst) != len(ps) || len(methodFormals) != 0 {
		return ""
	}
	for i, arg := range f.Arguments {
		if ps[i] != "Ljava/lang/Object;" || arg == nil || inst[i] == nil {
			continue
		}
		if IsNullLiteral(UnpackSoltValue(arg)) || isWitnessLambdaArg(UnpackSoltValue(arg)) {
			continue
		}
		_, isParam := types.AsParameterizedType(inst[i])
		wildcardRejectsObject := false
		if ret == "V" && types.IsWildcardType(inst[i]) {
			if wc, okW := inst[i].(*types.JavaWildcardType); okW && wc != nil {
				wildcardRejectsObject = wc.Variant != "super" || wc.Bound == nil || !isJavaLangObjectType(wc.Bound)
			}
		}
		if !isParam && !wildcardRejectsObject {
			continue
		}
		srcType := arg.Type()
		if ref, isRef := UnpackSoltValue(arg).(*JavaRef); isRef && ref != nil && ref.WebDeclType != nil {
			srcType = ref.WebDeclType
		}
		if isJavaLangObjectType(srcType) {
			return strings.ReplaceAll(declaring, "/", ".")
		}
	}
	return ""
}

func valueMentionsAnyFormal(t types.JavaType, formals map[string]bool) bool {
	if t == nil {
		return false
	}
	if tv, ok := types.TypeVariableName(t); ok && formals[tv] {
		return true
	}
	if jc, ok := t.RawType().(*types.JavaClass); ok && jc != nil && formals[jc.Name] {
		return true
	}
	if pt, ok := types.AsParameterizedType(t); ok && pt != nil {
		for _, ta := range pt.TypeArgs {
			if valueMentionsAnyFormal(ta, formals) {
				return true
			}
		}
	}
	if wc, ok := t.(*types.JavaWildcardType); ok && wc != nil && wc.Bound != nil {
		return valueMentionsAnyFormal(wc.Bound, formals)
	}
	if t.IsArray() {
		return valueMentionsAnyFormal(t.ElementType(), formals)
	}
	return false
}

func argIsRawOrLambdaOperand(arg JavaValue) bool {
	if arg == nil {
		return false
	}
	cur := UnpackSoltValue(arg)
	for depth := 0; depth < 8; depth++ {
		if isWitnessLambdaArg(cur) {
			return true
		}
		ce, ok := cur.(*CastExpression)
		if !ok || ce == nil || ce.Value == nil {
			break
		}
		cur = UnpackSoltValue(ce.Value)
	}
	return false
}

// retainedDisambiguateGenericStaticOverload resolves JLS §15.12.2.5 ambiguity
// between a static generic overload pair such as
// `<V> Iterable<V> m(V, Function<V, Iterable<V>>)` and
// `<V> Iterable<V> m(Iterable<V>, Function<V, Iterable<V>>)` when the bytecode
// selects the container overload (`Iterable<V>`) while a sibling argument is an
// erased/raw functional operand (`(Function)(...)`). Passing an explicit
// `<java.lang.Void>` type witness with exact descriptor-raw argument casts makes
// the scalar `V` overload strictly inapplicable (no non-null reference of a
// distinct type is assignable to final class `java.lang.Void`) while every
// parameterized slot accepts its raw erasure via zero-cost unchecked conversion.
// If the declared return type mentions a substituted method type variable, the
// result is immediately widened to its exact JVM return descriptor so downstream
// consumers never observe `Void`. Strictly RetainUnprovedSource.
func (f *FunctionCallExpression) retainedDisambiguateGenericStaticOverload(funcCtx *class_context.ClassContext) string {
	if f == nil || funcCtx == nil || !funcCtx.RetainUnprovedSource || !f.IsStatic ||
		f.Kind != InvokeStatic || f.IsSpecialInvoke || f.FunctionName == "<init>" ||
		len(f.Arguments) < 2 || funcCtx.InvocationMetadata == nil {
		return ""
	}
	if funcCtx.SourceGenericInvocationBound != nil && funcCtx.SourceGenericInvocationBound(f) {
		return ""
	}
	ps, ret, err := callbinding.Descriptor(f.Descriptor)
	if err != nil || len(ps) != len(f.Arguments) {
		return ""
	}
	owner := strings.ReplaceAll(f.ClassName, ".", "/")
	family, ferr := callbinding.FamilyOf(callbinding.Witness{Owner: owner, Name: f.FunctionName, Desc: f.Descriptor, Kind: callbinding.Static}, funcCtx.InvocationMetadata)
	if ferr != nil || !family.Complete || family.Proof != callbinding.Compete || family.Target == nil ||
		!family.Target.Static || family.Target.Bridge || family.Target.Varargs || !family.Target.Generic {
		return ""
	}
	sig := family.Target.Signature
	if sig == "" {
		_, _, sig = erasedInvocationDeclaration(funcCtx, owner, f.FunctionName, f.Descriptor)
	}
	if sig == "" || !strings.HasPrefix(sig, "<") {
		return ""
	}
	methodFormals := types.MethodFormalTypeParamNames(sig)
	if len(methodFormals) == 0 {
		return ""
	}
	bounds := erasedInvocationBounds(sig)
	formalSet := make(map[string]bool, len(methodFormals))
	for _, mf := range methodFormals {
		if bounds[mf] != "Ljava/lang/Object;" {
			return ""
		}
		formalSet[mf] = true
	}
	_, params, retType := types.ParseMethodSignatureFull(sig, funcCtx)
	if len(params) != len(ps) {
		return ""
	}
	// Every parameter mentioning a method formal must be a parameterized type
	// (never a bare type variable `V` or array `V[]`) whose erasure matches ps[j],
	// so raw casting arg j satisfies `Param<Void>` by unchecked conversion.
	paramMentionsFormal := make([]bool, len(params))
	for j, p := range params {
		if p == nil || !valueMentionsAnyFormal(p, formalSet) {
			continue
		}
		pt, okPT := types.AsParameterizedType(p)
		if !okPT || pt == nil || p.IsArray() || "L"+strings.ReplaceAll(pt.RawClassName, ".", "/")+";" != ps[j] {
			return ""
		}
		paramMentionsFormal[j] = true
	}
	// Check for a competing same-arity static overload with Object (erased bare
	// type var) at some container slot k where target expects LContainer<V>;.
	containerSlot := -1
	for _, m := range family.Methods {
		if m.Desc == f.Descriptor || !m.Static || m.Bridge || m.Varargs {
			continue
		}
		rps, _, rerr := callbinding.Descriptor(m.Desc)
		if rerr != nil || len(rps) != len(ps) {
			continue
		}
		for k := range ps {
			if rps[k] == "Ljava/lang/Object;" && paramMentionsFormal[k] &&
				strings.HasPrefix(ps[k], "L") && ps[k] != "Ljava/lang/Object;" && ps[k] != "Ljava/lang/Void;" {
				containerSlot = k
				break
			}
		}
		if containerSlot >= 0 {
			break
		}
	}
	if containerSlot < 0 {
		return ""
	}
	// Require at least one other formal-mentioning argument to be a raw/lambda
	// operand (the trigger for JLS §15.12.2.5 unchecked overload ambiguity).
	hasAmbiguousSibling := false
	for j, arg := range f.Arguments {
		if j == containerSlot || !paramMentionsFormal[j] {
			continue
		}
		if argIsRawOrLambdaOperand(arg) {
			hasAmbiguousSibling = true
			break
		}
	}
	if !hasAmbiguousSibling {
		return ""
	}
	// Verify every argument to be raw-cast is provably assignable to ps[j].
	for j, arg := range f.Arguments {
		if !paramMentionsFormal[j] {
			continue
		}
		if arg == nil || IsNullLiteral(UnpackSoltValue(arg)) {
			return ""
		}
	}
	// Build qualified explicit-witness static invocation.
	witnesses := make([]string, len(methodFormals))
	for idx := range witnesses {
		witnesses[idx] = "java.lang.Void"
	}
	ownerStr := types.NewJavaClass(strings.ReplaceAll(owner, "/", ".")).String(funcCtx)
	args := make([]string, len(f.Arguments))
	for j := range f.Arguments {
		argStr := f.renderArgAt(j, funcCtx)
		if paramMentionsFormal[j] {
			rawClass := types.NewJavaClass(strings.ReplaceAll(ps[j][1:len(ps[j])-1], "/", ".")).String(funcCtx)
			prefix := "(" + rawClass + ")("
			if !strings.HasPrefix(argStr, prefix) {
				argStr = fmt.Sprintf("(%s)(%s)", rawClass, argStr)
			}
		}
		args[j] = argStr
	}
	callStr := fmt.Sprintf("%s.<%s>%s(%s)", ownerStr, strings.Join(witnesses, ","), class_context.SafeIdentifier(f.FunctionName), strings.Join(args, ","))
	if retType != nil && valueMentionsAnyFormal(retType, formalSet) && strings.HasPrefix(ret, "L") {
		rawRet := types.NewJavaClass(strings.ReplaceAll(ret[1:len(ret)-1], "/", ".")).String(funcCtx)
		return fmt.Sprintf("((%s)(%s))", rawRet, callStr)
	}
	return callStr
}

// resolveRetainedFormalParamType resolves the instantiated parameterized formal
// type at argument slot i of f (using argType when already resolved, otherwise
// querying f's instantiated generic signature). Strictly RetainUnprovedSource.
func (f *FunctionCallExpression) resolveRetainedFormalParamType(i int, argType types.JavaType, resolvedGeneric bool, funcCtx *class_context.ClassContext) (types.JavaType, *types.JavaParameterizedType) {
	if resolvedGeneric && argType != nil {
		if pt, ok := types.AsParameterizedType(argType); ok && pt != nil && len(pt.TypeArgs) > 0 {
			return argType, pt
		}
	}
	if f == nil || funcCtx == nil || !funcCtx.RetainUnprovedSource || f.FunctionName == "<init>" {
		return nil, nil
	}
	params, _, methodFormals, _ := f.genericMethodSignatureQuery(funcCtx, newReceiverTypeQuery())
	if i < 0 || i >= len(params) || params[i] == nil {
		return nil, nil
	}
	if len(methodFormals) > 0 && javaTypeMentionsNames(params[i], methodFormals) {
		return nil, nil
	}
	pt, ok := types.AsParameterizedType(params[i])
	if !ok || pt == nil || len(pt.TypeArgs) == 0 {
		return nil, nil
	}
	return params[i], pt
}

func retainedParamHasConstrainedArg(pt *types.JavaParameterizedType) bool {
	if pt == nil || len(pt.TypeArgs) == 0 {
		return false
	}
	for _, ta := range pt.TypeArgs {
		if ta == nil || isJavaLangObjectType(ta) {
			continue
		}
		if wc, isWC := ta.(*types.JavaWildcardType); isWC && (wc.Variant == "?" || wc.Variant == "") && wc.Bound == nil {
			continue
		}
		return true
	}
	return false
}

// retainedErasedStaticFactoryArgBridge detects a static generic factory call
// (e.g. `Box.of(objVal)`) passed as an argument to a parameterized formal
// (`Box<V>`) where an erased `Object` operand conflicts with the non-Object
// target type argument (`V`) via JLS §18.5.2 inference. Casting through the
// shared raw erasure breaks the contradictory inference constraint at zero
// runtime checkcast cost; wrapping back to the denotable target type avoids
// unchecked return-type erasure on the enclosing invocation (JLS §15.12.2.6).
// Strictly RetainUnprovedSource.
func (f *FunctionCallExpression) retainedErasedStaticFactoryArgBridge(i int, argType types.JavaType, resolvedGeneric bool, arg JavaValue, funcCtx *class_context.ClassContext) (string, string) {
	if f == nil || funcCtx == nil || !funcCtx.RetainUnprovedSource || arg == nil || i < 0 || i >= len(f.Arguments) {
		return "", ""
	}
	call, ok := UnpackSoltValue(arg).(*FunctionCallExpression)
	if !ok || call == nil || !call.IsStatic || call.Kind != InvokeStatic || call.IsSpecialInvoke || len(call.Arguments) == 0 {
		return "", ""
	}
	if funcCtx.SourceGenericInvocationBound != nil && funcCtx.SourceGenericInvocationBound(call) {
		return "", ""
	}
	formalType, formalPT := f.resolveRetainedFormalParamType(i, argType, resolvedGeneric, funcCtx)
	if formalPT == nil || !retainedParamHasConstrainedArg(formalPT) {
		return "", ""
	}
	cps, callRet, callErr := callbinding.Descriptor(call.Descriptor)
	if callErr != nil || len(cps) != len(call.Arguments) || !strings.HasPrefix(callRet, "L") {
		return "", ""
	}
	formalRawDesc := "L" + strings.ReplaceAll(formalPT.RawClassName, ".", "/") + ";"
	if callRet != formalRawDesc && (funcCtx.InvocationMetadata == nil || !callbinding.Assignable(callRet, formalRawDesc, funcCtx.InvocationMetadata)) {
		return "", ""
	}
	callOwner := strings.ReplaceAll(call.ClassName, ".", "/")
	_, _, callSig := erasedInvocationDeclaration(funcCtx, callOwner, call.FunctionName, call.Descriptor)
	if callSig == "" {
		return "", ""
	}
	methodFormals := types.MethodFormalTypeParamNames(callSig)
	if len(methodFormals) == 0 {
		return "", ""
	}
	formalSet := make(map[string]bool, len(methodFormals))
	for _, mf := range methodFormals {
		formalSet[mf] = true
	}
	_, callParams, callDeclaredRet := types.ParseMethodSignatureFull(callSig, funcCtx)
	if len(callParams) != len(call.Arguments) || callDeclaredRet == nil {
		return "", ""
	}
	declPT, ok := types.AsParameterizedType(callDeclaredRet)
	if !ok || declPT == nil {
		return "", ""
	}
	if strings.ReplaceAll(declPT.RawClassName, ".", "/") != strings.ReplaceAll(formalPT.RawClassName, ".", "/") {
		if funcCtx.InvocationMetadata == nil {
			return "", ""
		}
		projected, proved := types.ProjectInstantiatedSupertype(funcCtx, callDeclaredRet, formalPT.RawClassName, funcCtx.InvocationMetadata)
		if !proved {
			return "", ""
		}
		declPT, ok = types.AsParameterizedType(projected)
		if !ok || declPT == nil {
			return "", ""
		}
	}
	if len(declPT.TypeArgs) != len(formalPT.TypeArgs) {
		return "", ""
	}
	constrained := map[string]bool{}
	for idx, dta := range declPT.TypeArgs {
		if dta == nil || formalPT.TypeArgs[idx] == nil {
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
		fta := formalPT.TypeArgs[idx]
		if isJavaLangObjectType(fta) {
			continue
		}
		if wc, isWC := fta.(*types.JavaWildcardType); isWC && (wc.Variant == "?" || wc.Variant == "") && wc.Bound == nil {
			continue
		}
		constrained[tvName] = true
	}
	if len(constrained) == 0 {
		return "", ""
	}
	hasErasedConflict := false
	for idx, cp := range callParams {
		if cp == nil || cps[idx] != "Ljava/lang/Object;" {
			continue
		}
		tvName, isTV := types.TypeVariableName(cp)
		if !isTV {
			if jc, okJC := cp.RawType().(*types.JavaClass); okJC && jc != nil && formalSet[jc.Name] {
				tvName, isTV = jc.Name, true
			}
		}
		if !isTV || !constrained[tvName] {
			continue
		}
		ca := call.Arguments[idx]
		if ca == nil || IsNullLiteral(UnpackSoltValue(ca)) {
			continue
		}
		srcType := ca.Type()
		if ref, isRef := UnpackSoltValue(ca).(*JavaRef); isRef && ref != nil && ref.WebDeclType != nil {
			srcType = ref.WebDeclType
		}
		if isJavaLangObjectType(srcType) {
			hasErasedConflict = true
			break
		}
	}
	if !hasErasedConflict {
		return "", ""
	}
	rawStr := types.NewJavaClass(formalPT.RawClassName).String(funcCtx)
	if sourceDenotableJavaType(formalType, funcCtx) {
		return formalPT.String(funcCtx), rawStr
	}
	return "", rawStr
}

// retainedErasedStaticFactoryChainArgBridge detects a chained invocation
// `Factory.empty(...).step(...)` passed to a parameterized formal `Node<K, V>`
// where the root static factory declares at least one method type parameter
// appearing in its return type but unconstrained by its arguments. Because JLS
// §18.5.2 target typing does not reach the receiver of `.step(...)`, javac
// defaults the unconstrained parameter to `Object`, causing an invariant type
// mismatch at the outer argument slot. Bridging through the shared raw erasure
// restores unchecked convertibility at zero runtime checkcast cost.
// Strictly RetainUnprovedSource.
func (f *FunctionCallExpression) retainedErasedStaticFactoryChainArgBridge(i int, argType types.JavaType, resolvedGeneric bool, arg JavaValue, funcCtx *class_context.ClassContext) (string, string) {
	if f == nil || funcCtx == nil || !funcCtx.RetainUnprovedSource || arg == nil || i < 0 || i >= len(f.Arguments) {
		return "", ""
	}
	outerCall, ok := UnpackSoltValue(arg).(*FunctionCallExpression)
	if !ok || outerCall == nil || outerCall.IsStatic || outerCall.Object == nil {
		return "", ""
	}
	formalType, formalPT := f.resolveRetainedFormalParamType(i, argType, resolvedGeneric, funcCtx)
	if formalPT == nil || !retainedParamHasConstrainedArg(formalPT) {
		return "", ""
	}
	_, outerRet, retErr := callbinding.Descriptor(outerCall.Descriptor)
	if retErr != nil || !strings.HasPrefix(outerRet, "L") {
		return "", ""
	}
	formalRawDesc := "L" + strings.ReplaceAll(formalPT.RawClassName, ".", "/") + ";"
	if outerRet != formalRawDesc && (funcCtx.InvocationMetadata == nil || !callbinding.Assignable(outerRet, formalRawDesc, funcCtx.InvocationMetadata)) {
		return "", ""
	}
	// Walk receiver chain to find a root static generic factory call.
	cur := outerCall.Object
	var rootCall *FunctionCallExpression
	for depth := 0; depth < 16 && cur != nil; depth++ {
		c, isCall := UnpackSoltValue(cur).(*FunctionCallExpression)
		if !isCall || c == nil {
			return "", ""
		}
		if c.IsStatic && c.Kind == InvokeStatic {
			rootCall = c
			break
		}
		if c.Object == nil {
			return "", ""
		}
		cur = c.Object
	}
	if rootCall == nil {
		return "", ""
	}
	rootOwner := strings.ReplaceAll(rootCall.ClassName, ".", "/")
	_, _, rootSig := erasedInvocationDeclaration(funcCtx, rootOwner, rootCall.FunctionName, rootCall.Descriptor)
	if rootSig == "" {
		return "", ""
	}
	rootFormals := types.MethodFormalTypeParamNames(rootSig)
	if len(rootFormals) == 0 {
		return "", ""
	}
	_, rootParams, rootRet := types.ParseMethodSignatureFull(rootSig, funcCtx)
	if rootRet == nil {
		return "", ""
	}
	// Check whether at least one method formal appears in rootRet without
	// appearing in any parameter of rootCall (unconstrained by arguments).
	hasUnconstrained := false
	for _, mf := range rootFormals {
		one := map[string]bool{mf: true}
		if !valueMentionsAnyFormal(rootRet, one) {
			continue
		}
		inParam := false
		for _, rp := range rootParams {
			if valueMentionsAnyFormal(rp, one) {
				inParam = true
				break
			}
		}
		if !inParam {
			hasUnconstrained = true
			break
		}
	}
	if !hasUnconstrained {
		return "", ""
	}
	rawStr := types.NewJavaClass(formalPT.RawClassName).String(funcCtx)
	if sourceDenotableJavaType(formalType, funcCtx) {
		return formalPT.String(funcCtx), rawStr
	}
	return "", rawStr
}

// retainedBoundedMethodTypeVarArgCast recovers a denotable upper-bound cast for
// an erased `Object` argument passed to an instance method whose formal parameter
// is a bare method-level type variable bounded by a class/enclosing type variable
// (e.g. `<M extends K> V get(M)`). Under JLS §18.5.2, passing `Object` fails
// inference (`Object` violates upper bound `K`), whereas casting to the
// substituted in-scope bound (`(K)(arg)` or `(T)(arg)`) satisfies the bound at
// zero runtime checkcast cost. Strictly RetainUnprovedSource.
func (f *FunctionCallExpression) retainedBoundedMethodTypeVarArgCast(i int, arg JavaValue, funcCtx *class_context.ClassContext) string {
	if f == nil || funcCtx == nil || !funcCtx.RetainUnprovedSource || f.IsStatic || f.Object == nil ||
		f.FunctionName == "<init>" || arg == nil || i < 0 || i >= len(f.Arguments) {
		return ""
	}
	if IsNullLiteral(UnpackSoltValue(arg)) || isWitnessLambdaArg(UnpackSoltValue(arg)) {
		return ""
	}
	ps, _, err := callbinding.Descriptor(f.Descriptor)
	if err != nil || i >= len(ps) || ps[i] != "Ljava/lang/Object;" {
		return ""
	}
	srcType := arg.Type()
	if ref, isRef := UnpackSoltValue(arg).(*JavaRef); isRef && ref != nil && ref.WebDeclType != nil {
		srcType = ref.WebDeclType
	}
	if !isJavaLangObjectType(srcType) {
		return ""
	}
	var recvRaw string
	var recvArgs []types.JavaType
	if ref, isRef := UnpackSoltValue(f.Object).(*JavaRef); isRef && ref != nil && ref.IsThis {
		if funcCtx.ClassName == "" {
			return ""
		}
		formals := types.ClassFormalTypeParamNames(funcCtx.ClassSig)
		recvRaw = funcCtx.ClassName
		recvArgs = make([]types.JavaType, len(formals))
		for idx, n := range formals {
			recvArgs[idx] = types.NewJavaTypeVariable(n)
		}
	} else {
		recvRaw, recvArgs = f.receiverParamTypeArgs(funcCtx)
	}
	if recvRaw == "" {
		return ""
	}
	provider := func(name string) (string, map[string]string, bool) {
		return invocationSignatureEvidence(funcCtx, name)
	}
	var declSig string
	var declSigma map[string]types.JavaType
	_, _, methodFormals := types.ResolveInstantiatedSignatureWithDeclaration(
		funcCtx, provider, recvRaw, recvArgs, f.FunctionName, f.Descriptor, len(f.Arguments),
		func(sig string, sigma map[string]types.JavaType) {
			declSig = sig
			declSigma = sigma
		},
	)
	if declSig == "" || len(methodFormals) == 0 {
		return ""
	}
	formalSet := make(map[string]bool, len(methodFormals))
	for _, mf := range methodFormals {
		formalSet[mf] = true
	}
	_, rawParams, _ := types.ParseMethodSignatureFull(declSig, funcCtx)
	if i >= len(rawParams) || rawParams[i] == nil || rawParams[i].IsArray() {
		return ""
	}
	tvName, isTV := types.TypeVariableName(rawParams[i])
	if !isTV {
		if jc, okJC := rawParams[i].RawType().(*types.JavaClass); okJC && jc != nil && formalSet[jc.Name] {
			tvName, isTV = jc.Name, true
		}
	}
	if !isTV || !formalSet[tvName] {
		return ""
	}
	bounds := types.DeclaredFormalTypeParamBounds(declSig)[tvName]
	if len(bounds) != 1 || bounds[0] == nil || isJavaLangObjectType(bounds[0]) {
		return ""
	}
	if valueMentionsAnyFormal(bounds[0], formalSet) {
		return ""
	}
	subBound := types.SubstituteTypeVars(bounds[0], declSigma)
	if subBound == nil || subBound.IsArray() || types.IsWildcardType(subBound) || isJavaLangObjectType(subBound) {
		return ""
	}
	// Require a bare in-scope type variable whose erasure is java.lang.Object
	// (matching ps[i] == Ljava/lang/Object;) so the cast never adds a runtime checkcast.
	bjc, okB := subBound.RawType().(*types.JavaClass)
	if !okB || bjc == nil || !funcCtx.IsTypeParam(bjc.Name) {
		return ""
	}
	if erased, known := SourceTypeErasure(subBound, funcCtx); !known || erased != "Ljava/lang/Object;" {
		return ""
	}
	return bjc.Name
}

// retainedParameterizedOverloadPinCast upgrades a raw overload-pinning cast
// (e.g. `(Container)(this)`) to the exact instantiated generic formal
// (`(Container<E>)(this)`) when the argument's static source type provably
// projects to that exact parameterized supertype. Using the parameterized
// widening cast preserves overload disambiguation while avoiding JLS §15.12.2.6
// unchecked-conversion erasure of the invocation's return type.
// Strictly RetainUnprovedSource.
func (f *FunctionCallExpression) retainedParameterizedOverloadPinCast(i int, param types.JavaType, funcCtx *class_context.ClassContext) string {
	if f == nil || funcCtx == nil || !funcCtx.RetainUnprovedSource || param == nil ||
		f.FunctionName == "<init>" || funcCtx.InvocationMetadata == nil || i < 0 || i >= len(f.Arguments) {
		return ""
	}
	paramRaw, okRaw := types.RawClassFQN(param)
	if !okRaw || paramRaw == "" || paramRaw == "java.lang.Object" {
		return ""
	}
	params, _, methodFormals, _ := f.genericMethodSignatureQuery(funcCtx, newReceiverTypeQuery())
	if i >= len(params) || params[i] == nil {
		return ""
	}
	if len(methodFormals) > 0 && javaTypeMentionsNames(params[i], methodFormals) {
		return ""
	}
	formalPT, okF := types.AsParameterizedType(params[i])
	if !okF || formalPT == nil || len(formalPT.TypeArgs) == 0 || !sameErasureClassName(formalPT.RawClassName, paramRaw) {
		return ""
	}
	if !sourceDenotableJavaType(params[i], funcCtx) {
		return ""
	}
	arg := f.Arguments[i]
	if arg == nil || IsNullLiteral(UnpackSoltValue(arg)) {
		return ""
	}
	var argSrc types.JavaType
	if ref, isRef := UnpackSoltValue(arg).(*JavaRef); isRef && ref != nil && ref.IsThis && funcCtx.ClassName != "" {
		if len(funcCtx.ClassTypeParams) > 0 {
			cArgs := make([]types.JavaType, len(funcCtx.ClassTypeParams))
			for idx, p := range funcCtx.ClassTypeParams {
				cArgs[idx] = types.NewJavaTypeVariable(p)
			}
			argSrc = types.NewParameterizedType(funcCtx.ClassName, cArgs)
		} else {
			argSrc = types.NewJavaClass(funcCtx.ClassName)
		}
	} else {
		argSrc = sourceArgumentType(funcCtx, arg, newReceiverTypeQuery())
	}
	if argSrc == nil || argSrc.IsArray() {
		return ""
	}
	argRaw, okA := types.RawClassFQN(argSrc)
	if !okA || argRaw == "" {
		return ""
	}
	if sameErasureClassName(argRaw, formalPT.RawClassName) {
		if argSrc.String(funcCtx) == formalPT.String(funcCtx) {
			return formalPT.String(funcCtx)
		}
		return ""
	}
	projected, proved := types.ProjectInstantiatedSupertype(funcCtx, argSrc, formalPT.RawClassName, funcCtx.InvocationMetadata)
	if !proved || projected == nil {
		return ""
	}
	if projected.String(funcCtx) == formalPT.String(funcCtx) {
		return formalPT.String(funcCtx)
	}
	return ""
}
