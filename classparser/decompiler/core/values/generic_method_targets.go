package values

import (
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

// bindMethodTypeArguments solves only structurally matching generic witnesses.
// It does not guess subtyping or flatten nested invariant wildcards. The method
// variables are a separate namespace from the caller's variables; repeated
// occurrences must agree. Equal wildcard bounds are useful witnesses for
// Function<? super T,? extends R> wrappers without capturing caller wildcards
// inside a second wildcard.
func bindMethodTypeArguments(pattern, actual types.JavaType, variables map[string]bool, bindings map[string]types.JavaType) bool {
	if pattern == nil || actual == nil {
		return false
	}
	if w, ok := pattern.(*types.JavaWildcardType); ok {
		if w == nil || w.Bound == nil {
			return false
		}
		if a, ok := actual.(*types.JavaWildcardType); ok {
			if a == nil || a.Variant != w.Variant || a.Bound == nil {
				return false
			}
			actual = a.Bound
		}
		return bindMethodTypeArguments(w.Bound, actual, variables, bindings)
	}
	if name, variable := types.TypeVariableName(pattern); variable && variables[name] {
		if _, wildcard := actual.(*types.JavaWildcardType); wildcard {
			return false
		}
		if old := bindings[name]; old != nil {
			return reflect.DeepEqual(old.RawType(), actual.RawType())
		}
		bindings[name] = actual.Copy()
		return true
	}
	if p, ok := types.AsParameterizedType(pattern); ok {
		a, ok := types.AsParameterizedType(actual)
		if !ok || !sameErasureClassName(p.RawClassName, a.RawClassName) || len(p.TypeArgs) != len(a.TypeArgs) || len(p.OwnerSegments) != len(a.OwnerSegments) {
			return false
		}
		for k := range p.OwnerSegments {
			ps, as := p.OwnerSegments[k], a.OwnerSegments[k]
			if !sameErasureClassName(ps.BinaryName, as.BinaryName) || len(ps.TypeArgs) != len(as.TypeArgs) {
				return false
			}
			for j := range ps.TypeArgs {
				if !bindMethodTypeArguments(ps.TypeArgs[j], as.TypeArgs[j], variables, bindings) {
					return false
				}
			}
		}
		for i := range p.TypeArgs {
			if !bindMethodTypeArguments(p.TypeArgs[i], a.TypeArgs[i], variables, bindings) {
				return false
			}
		}
		return true
	}
	if pattern.IsArray() && actual.IsArray() {
		return bindMethodTypeArguments(pattern.ElementType(), actual.ElementType(), variables, bindings)
	}
	return reflect.DeepEqual(pattern.RawType(), actual.RawType())
}

// solveBareMethodTypeConstraints is the constraint-solving fallback for a
// method type variable that appears only as a bare formal (`<T> T choose(T,T)`).
// Repeated occurrences accumulate lower bounds and meet at their hierarchy LUB;
// a nested invariant occurrence (`List<T>`) makes the problem non-bare and is
// rejected so the strict structural binder remains authoritative there.
func solveBareMethodTypeConstraints(params []types.JavaType, args []JavaValue, formals []string, ctx *class_context.ClassContext) (map[string]types.JavaType, bool) {
	return solveBareMethodTypeConstraintsQuery(params, args, formals, ctx, newReceiverTypeQuery())
}

func solveBareMethodTypeConstraintsQuery(params []types.JavaType, args []JavaValue, formals []string, ctx *class_context.ClassContext, query *receiverTypeQuery) (map[string]types.JavaType, bool) {
	if len(params) != len(args) || len(params) > 255 || len(formals) == 0 || ctx == nil ||
		ctx.Work != nil && ctx.Work.Charge(workbudget.CounterGraphScans, int64(len(params)+1)*int64(len(formals)+1)) != nil {
		return nil, false
	}
	variables := methodVariableSet(formals)
	occurrences := map[string]int{}
	for _, param := range params {
		if name, bare := bareMethodVariable(param, variables); bare {
			occurrences[name]++
			continue
		}
		// A variable nested in any non-bare position cannot be solved by this
		// fallback: List<String> is not assignable to List<Object>.
		for name := range variables {
			if javaTypeMentionsNames(param, []string{name}) {
				return nil, false
			}
		}
	}
	for name := range variables {
		if occurrences[name] == 0 {
			return nil, false
		}
	}
	bounds := map[string][]types.JavaType{}
	for i, param := range params {
		name, bare := bareMethodVariable(param, variables)
		if !bare || args[i] == nil {
			continue
		}
		if IsNullLiteral(valueUnwrapSlot(args[i])) {
			continue
		}
		actual := sourceArgumentType(ctx, args[i], query)
		if actual == nil || isPrimitiveJavaType(actual) {
			return nil, false
		}
		bounds[name] = append(bounds[name], actual)
	}
	provider := types.SuperTypeProvider(nil)
	if ctx.SiblingSuperTypes != nil {
		provider = ctx.SiblingSuperTypes
	}
	bindings := map[string]types.JavaType{}
	for _, name := range formals {
		lower := bounds[name]
		if len(lower) == 0 {
			return nil, false
		}
		candidate := lower[0].Copy()
		for _, actual := range lower[1:] {
			if typeAcceptsForConstraint(actual, candidate, provider) {
				continue
			}
			next := types.BridgedCommonSuperType(candidate, actual, provider)
			if next == nil || isPrimitiveJavaType(next) || next.IsArray() {
				return nil, false
			}
			candidate = next
		}
		if !isDenotableConstraintType(candidate) || !sourceDenotableJavaType(candidate, ctx) {
			return nil, false
		}
		bindings[name] = candidate
	}
	return bindings, true
}

func valueUnwrapSlot(value JavaValue) JavaValue {
	for i := 0; i < 32; i++ {
		slot, ok := value.(*SlotValue)
		if !ok || slot == nil {
			return value
		}
		value = slot.GetValue()
	}
	return value
}

func isPrimitiveJavaType(t types.JavaType) bool {
	if t == nil {
		return true
	}
	_, primitive := t.RawType().(*types.JavaPrimer)
	return primitive
}

func typeAcceptsForConstraint(actual, candidate types.JavaType, provider types.SuperTypeProvider) bool {
	actualName, ok := types.ClassFQNOf(actual)
	if !ok {
		return false
	}
	candidateName, ok := types.ClassFQNOf(candidate)
	if !ok {
		return false
	}
	return actualName == candidateName || types.IsReferenceSubtypeBridged(actualName, candidateName, provider)
}

func isDenotableConstraintType(t types.JavaType) bool {
	if t == nil || isPrimitiveJavaType(t) || t.IsArray() {
		return false
	}
	_, ok := types.ClassFQNOf(t)
	return ok
}

type receiverTypeQueryResult struct {
	raw  string
	args []types.JavaType
}

// Each query observes one immutable IR/type state. Cache positive and negative
// receiver results only for this operation; reference webs can change types
// between operations, so persistent expression caches would be unsound.
type receiverTypeQuery struct {
	results        map[*FunctionCallExpression]receiverTypeQueryResult
	active         map[*FunctionCallExpression]bool
	inferred       map[*FunctionCallExpression]types.JavaType
	inferredDone   map[*FunctionCallExpression]bool
	inferredActive map[*FunctionCallExpression]bool
	casts          map[*CastExpression]bool
	castResults    map[*CastExpression]types.JavaType
	steps          int
}

func (q *receiverTypeQuery) step() bool {
	if q == nil {
		return false
	}
	q.steps++
	return q.steps <= 512
}

func newReceiverTypeQuery() *receiverTypeQuery {
	return &receiverTypeQuery{
		results:        map[*FunctionCallExpression]receiverTypeQueryResult{},
		active:         map[*FunctionCallExpression]bool{},
		inferred:       map[*FunctionCallExpression]types.JavaType{},
		inferredDone:   map[*FunctionCallExpression]bool{},
		inferredActive: map[*FunctionCallExpression]bool{},
	}
}

func methodSignatureAgrees(ctx *class_context.ClassContext, owner, sig, descriptor string) bool {
	if ctx != nil && owner == ctx.ClassSig && sig == ctx.CurrentMethodSig && descriptor == ctx.CurrentMethodDesc &&
		strings.HasPrefix(ctx.FunctionName, "lambda$") && strings.HasPrefix(sig, "<") &&
		(strings.HasSuffix(sig, ">()") || strings.HasSuffix(sig, ">()V")) {
		// A lambda body can borrow just the enclosing method's formal header.
		// Its physical descriptor describes captured operands and SAM arguments.
		if _, _, err := callbinding.Descriptor(descriptor); err != nil {
			return false
		}
		sig, descriptor = strings.TrimSuffix(sig, "V")+"V", "()V"
	}
	erased, ok := lexicalMethodErasure(ctx, owner, sig)
	return ok && erased == descriptor
}

func lexicalMethodErasure(ctx *class_context.ClassContext, owner, sig string) (string, bool) {
	if ctx == nil || sig == "" || len(owner)+len(sig) > 65535 || len(ctx.LexicalTypeParamSignatures) > 128 || !erasedResultSignatureWork(ctx, sig, owner) {
		return "", false
	}
	if len(ctx.LexicalTypeParamSignatures) == 0 {
		if erased, ok, hit := ctx.LookupLexicalMethodErasure(owner, sig, ""); hit {
			return erased, ok
		}
		erased, _, ok := types.EraseLexicalOwnerMethodSignatureWithThrows([]string{owner}, sig)
		ctx.StoreLexicalMethodErasure(owner, sig, "", erased, ok)
		return erased, ok
	}
	var scopes []types.LexicalTypeScope
	// Context stores the nearest binder first. Erasure builds its environment
	// from the outside in, retaining the declaration scope of dependent bounds.
	canCache := true
	for _, scope := range append([]string{owner}, ctx.LexicalTypeParamSignatures...) {
		if scope == "" || slices.ContainsFunc(scopes, func(s types.LexicalTypeScope) bool { return s.Signature == scope }) {
			continue
		}
		if len(scope) > 65535 || !erasedResultSignatureWork(ctx, scope, "") {
			return "", false
		}
		if strings.IndexByte(scope, 0) >= 0 {
			canCache = false
		}
		scopes = append(scopes, types.LexicalTypeScope{Signature: scope, Method: strings.Contains(scope, "(")})
	}
	slices.Reverse(scopes)
	if canCache && len(scopes) > 0 {
		var keyBuilder strings.Builder
		for i, s := range scopes {
			if i > 0 {
				keyBuilder.WriteByte(0)
			}
			keyBuilder.WriteString(s.Signature)
		}
		scopesKey := keyBuilder.String()
		if erased, ok, hit := ctx.LookupLexicalMethodErasure(owner, sig, scopesKey); hit {
			return erased, ok
		}
		erased, _, ok := types.EraseLexicalScopedMethodSignatureWithThrows(scopes, sig)
		ctx.StoreLexicalMethodErasure(owner, sig, scopesKey, erased, ok)
		return erased, ok
	}
	erased, _, ok := types.EraseLexicalScopedMethodSignatureWithThrows(scopes, sig)
	return erased, ok
}

func currentMethodScopeAgrees(ctx *class_context.ClassContext) bool {
	sig, descriptor := ctx.CurrentMethodSig, ctx.CurrentMethodDesc
	if descriptor != "" {
		return methodSignatureAgrees(ctx, ctx.ClassSig, sig, descriptor)
	}
	_, ok := lexicalMethodErasure(ctx, ctx.ClassSig, sig)
	return ok
}

// InstantiatedReceiverSignature verifies the selected declaration in its original
// scope before substituting the receiver's arguments through its hierarchy.
func (f *FunctionCallExpression) InstantiatedReceiverSignature(ctx *class_context.ClassContext, raw string, args []types.JavaType) ([]types.JavaType, types.JavaType, []string) {
	return f.instantiatedReceiverSignature(ctx, raw, args, nil)
}

func (f *FunctionCallExpression) instantiatedReceiverSignature(ctx *class_context.ClassContext, raw string, args []types.JavaType, declaration func(string, map[string]types.JavaType)) ([]types.JavaType, types.JavaType, []string) {
	if ctx == nil || f == nil || raw == "" || f.Descriptor == "" {
		return nil, nil, nil
	}
	baseLookup := invocationMethodSigLookup(ctx, f.FunctionName, f.Descriptor, len(f.Arguments))
	failed := false
	evidence := func(n string, needMethods bool) (string, string, bool, string, bool, bool) {
		if failed || ctx.Work != nil && ctx.Work.Charge(workbudget.CounterGraphScans, 1) != nil {
			failed = true
			return "", "", false, "", false, false
		}
		owner, exactSig, exactDeclared, aritySig, competing, known := baseLookup(n, true)
		sig := exactSig
		if !exactDeclared {
			sig = aritySig
		}
		if sig != "" && !methodSignatureAgrees(ctx, owner, sig, f.Descriptor) {
			failed = true
			return "", "", false, "", false, false
		}
		if !needMethods {
			return owner, "", false, "", false, known
		}
		return owner, exactSig, exactDeclared, aritySig, competing, known
	}
	params, ret, formals := types.ResolveInstantiatedSignatureWithDeclarationLookup(ctx, evidence, raw, args, f.FunctionName, f.Descriptor, len(f.Arguments), declaration)
	if failed {
		return nil, nil, nil
	}
	return params, ret, formals
}

func (f *FunctionCallExpression) genericMethodSignature(ctx *class_context.ClassContext) ([]types.JavaType, types.JavaType, []string) {
	// Non-generic this-calls also serve legacy overload selection, which
	// supplies its own declaration and accessibility checks.
	if f != nil && ctx != nil && !f.IsStatic && f.isCurrentClass(ctx) {
		if ref, ok := valueUnwrapSlot(f.Object).(*JavaRef); ok && ref != nil && ref.IsThis {
			sig := ctx.MethodSignatureByDesc(f.FunctionName, f.Descriptor)
			if sig != "" && len(types.MethodFormalTypeParamNames(sig)) == 0 {
				_, params, ret := types.ParseMethodSignatureFull(sig, ctx)
				return params, ret, nil
			}
		}
	}
	params, ret, formals, _ := f.genericMethodSignatureQuery(ctx, newReceiverTypeQuery())
	return params, ret, formals
}

type calleeMethodDeclaration struct {
	signature        string
	receiverBindings map[string]types.JavaType
}

func (f *FunctionCallExpression) genericMethodSignatureQuery(ctx *class_context.ClassContext, query *receiverTypeQuery) ([]types.JavaType, types.JavaType, []string, calleeMethodDeclaration) {
	var declaration calleeMethodDeclaration
	if f == nil || ctx == nil || f.Descriptor == "" {
		return nil, nil, nil, declaration
	}
	// The stable JDK factory signatures are absent from a jar's sibling index.
	// Exact descriptors distinguish the optional executor overload.
	if f.IsStatic && sameErasureClassName(f.ClassName, "java.util.concurrent.CompletableFuture") && f.FunctionName == "supplyAsync" &&
		(f.Descriptor == "(Ljava/util/function/Supplier;)Ljava/util/concurrent/CompletableFuture;" ||
			f.Descriptor == "(Ljava/util/function/Supplier;Ljava/util/concurrent/Executor;)Ljava/util/concurrent/CompletableFuture;") {
		v := types.NewJavaTypeVariable("$factoryResult")
		params := []types.JavaType{types.NewParameterizedType("java.util.function.Supplier", []types.JavaType{v})}
		if len(f.Arguments) == 2 {
			params = append(params, types.NewJavaClass("java.util.concurrent.Executor"))
		}
		return params, types.NewParameterizedType("java.util.concurrent.CompletableFuture", []types.JavaType{v}), []string{"$factoryResult"}, declaration
	}
	if f.IsStatic {
		owner, sig := ctx.ClassSig, ""
		if sameErasureClassName(f.ClassName, ctx.ClassName) {
			sig = ctx.MethodSignatureByDesc(f.FunctionName, f.Descriptor)
		}
		if sig == "" {
			owner, sig, _, _ = invocationMethodSignatureEvidence(ctx, strings.ReplaceAll(f.ClassName, ".", "/"), f.FunctionName, f.Descriptor)
		}
		if methodSignatureAgrees(ctx, owner, sig, f.Descriptor) {
			_, params, ret := types.ParseMethodSignatureFull(sig, ctx)
			return params, ret, types.MethodFormalTypeParamNames(sig), calleeMethodDeclaration{signature: sig}
		}
		return nil, nil, nil, declaration
	}
	if ref, ok := UnpackSoltValue(f.Object).(*JavaRef); ok && ref.IsThis {
		if sig := ctx.MethodSignatureByDesc(f.FunctionName, f.Descriptor); f.isCurrentClass(ctx) && methodSignatureAgrees(ctx, ctx.ClassSig, sig, f.Descriptor) {
			_, params, ret := types.ParseMethodSignatureFull(sig, ctx)
			formals := types.MethodFormalTypeParamNames(sig)
			declaration.signature = sig
			if len(formals) > 0 {
				declaration.receiverBindings = make(map[string]types.JavaType)
				callerFormals := types.MethodFormalTypeParamNames(ctx.CurrentMethodSig)
				for _, name := range types.ClassFormalTypeParamNames(ctx.ClassSig) {
					if !slices.Contains(formals, name) && !slices.Contains(callerFormals, name) {
						declaration.receiverBindings[name] = types.NewJavaTypeVariable(name)
					}
				}
			}
			return params, ret, formals, declaration
		}
	}
	// Inspect the declaring owner before recursively solving a receiver chain.
	// Most calls (StringBuilder.append, for example) have no method Signature.
	// Traversing the same inner chain once for a speculative generic wrapper
	// and again for ordinary receiver recovery causes exponential work.
	if ctx.SiblingClassSig == nil && ctx.InvocationMetadata == nil {
		return nil, nil, nil, declaration
	}
	ownerSig, sig, declared, known := invocationMethodSignatureEvidence(ctx, strings.ReplaceAll(f.ClassName, ".", "/"), f.FunctionName, f.Descriptor)
	if !known {
		return nil, nil, nil, declaration
	}
	if declared {
		if !methodSignatureAgrees(ctx, ownerSig, sig, f.Descriptor) {
			return nil, nil, nil, declaration
		}
		if !types.HasClassFormalTypeParams(ownerSig) {
			_, params, ret := types.ParseMethodSignatureFull(sig, ctx)
			return params, ret, types.MethodFormalTypeParamNames(sig), calleeMethodDeclaration{signature: sig}
		}
	}
	raw, args := f.receiverParamTypeArgsQuery(ctx, query)
	if raw == "" && f.Object != nil {
		// A non-generic owner can still declare generic methods. Its exact
		// descriptor is sufficient; a raw GENERIC owner must remain erased.
		if owner, ok := types.RawClassFQN(f.Object.Type()); ok {
			if sig, known := invocationClassSignature(ctx, strings.ReplaceAll(owner, ".", "/")); known && !types.HasClassFormalTypeParams(sig) {
				raw = owner
			}
		}
	}
	if ref, ok := UnpackSoltValue(f.Object).(*JavaRef); ok && ref.IsThis {
		raw = ctx.ClassName
		for _, name := range types.ClassFormalTypeParamNames(ctx.ClassSig) {
			args = append(args, types.NewJavaTypeVariable(name))
		}
	}
	params, ret, formals := f.instantiatedReceiverSignature(ctx, raw, args, func(sig string, receiverBindings map[string]types.JavaType) {
		declaration = calleeMethodDeclaration{sig, receiverBindings}
	})
	return params, ret, formals, declaration
}

func methodVariableSet(names []string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[name] = true
	}
	return set
}

// RetainFunctionalReturnSignature records a factory's complete declaration for
// a use-site view. It does not refine the local declaration or the SAM result:
// callers may deliberately use a raw interface with polluted payloads.
// Only an exact, denotable declaration whose erasure matches the invoke return
// is evidence. Foreign callee variables remain unresolved even when a caller
// variable has the same spelling. No producer is chased through a local .Val.
func (f *FunctionCallExpression) RetainFunctionalReturnSignature(ctx *class_context.ClassContext) {
	if f == nil || ctx == nil || f.FuncType == nil || f.FuncType.ReturnType == nil {
		return
	}
	raw, known := types.RawClassFQN(f.FuncType.ReturnType)
	if !known || !strings.HasPrefix(raw, "java.util.function.") {
		return
	}
	descriptor, err := types.ParseMethodDescriptor(f.Descriptor)
	if err != nil || descriptor.FunctionType() == nil || len(descriptor.FunctionType().ParamTypes) != len(f.Arguments) {
		return
	}
	descriptorRaw, known := types.RawClassFQN(descriptor.FunctionType().ReturnType)
	if !known || !sameErasureClassName(descriptorRaw, raw) {
		return
	}
	params, ret, formals := f.genericMethodSignature(ctx)
	pt, parameterized := types.AsParameterizedType(ret)
	if len(params) != len(f.Arguments) || !parameterized || !sameErasureClassName(pt.RawClassName, raw) || javaTypeMentionsNames(ret, formals) ||
		!sourceDenotableJavaType(ret, ctx) {
		return
	}
	if f.IsStatic {
		ownerSig, _ := invocationClassSignature(ctx, strings.ReplaceAll(f.ClassName, ".", "/"))
		if javaTypeMentionsNames(ret, types.ClassFormalTypeParamNames(ownerSig)) {
			return
		}
	}
	for _, method := range types.MethodFormalTypeParamNames(ctx.CurrentMethodSig) {
		for _, class := range ctx.ClassTypeParams {
			if method == class && javaTypeMentionsNames(ret, []string{class}) {
				return
			}
		}
	}
	for _, arg := range pt.TypeArgs {
		if !accessibleOverloadBound(arg, ctx) {
			return
		}
	}
	f.SourceReturnType = ret.Copy()
}

// inferredGenericMethodReturn instantiates a generic wrapper's return using
// matching parameterized arguments. Erased words supply no binding, but may agree
// with an independently bound source cast having exactly the original erasure.
func (f *FunctionCallExpression) inferredGenericMethodReturn(ctx *class_context.ClassContext) types.JavaType {
	return f.inferredGenericMethodReturnQuery(ctx, newReceiverTypeQuery())
}

func (f *FunctionCallExpression) inferredGenericMethodReturnQuery(ctx *class_context.ClassContext, query *receiverTypeQuery) (result types.JavaType) {
	if f == nil || ctx == nil || query == nil {
		return nil
	}
	if query.inferredDone[f] {
		return query.inferred[f]
	}
	if query.inferredActive[f] || len(query.inferredActive) >= 64 || !query.step() {
		return nil
	}
	query.inferredActive[f] = true
	defer func() {
		delete(query.inferredActive, f)
		query.inferredDone[f] = true
		query.inferred[f] = result
	}()
	// Only a callee's own method variables can be solved by argument witnesses.
	// An exact original declaration without method formals cannot contribute
	// such a result, even when its declaring class has type parameters. Reject
	// that speculation before recursively resolving the receiver: a raw fluent
	// chain would otherwise solve each prefix here and again in receiver recovery,
	// giving exponential work while ultimately returning the same unknown result.
	if f.Descriptor != "" {
		_, sig, declared, known := invocationDeclarationSignature(ctx, strings.ReplaceAll(f.ClassName, ".", "/"), f.FunctionName, f.Descriptor)
		if known && declared && len(types.MethodFormalTypeParamNames(sig)) == 0 {
			return nil
		}
	}
	params, ret, formals, declaration := f.genericMethodSignatureQuery(ctx, query)
	if ret == nil || len(formals) == 0 || len(params) != len(f.Arguments) {
		return nil
	}
	bindings := map[string]types.JavaType{}
	// A bare-variable method such as `<T> T choose(T,T)` admits multiple lower
	// bounds and meets at their LUB. Try that constraint solve first; nested
	// invariant occurrences fall back to the strict structural binder below.
	if solved, ok := solveBareMethodTypeConstraintsQuery(params, f.Arguments, formals, ctx, query); ok {
		bindings = solved
		if !declaration.acceptsBindings(ctx, formals, bindings) {
			return nil
		}
	} else if !f.bindOtherMethodArguments(ctx, params, formals, -1, bindings, query, declaration) {
		return nil
	}

	// JLS 15.12.2.6: if unchecked conversion is required for any argument
	// (passing a raw generic type to a parameterized formal), javac erases the
	// invocation's return type rather than returning the un-erased type variable.
	if f.hasRawArgumentForParameterizedFormal(ctx, params, query) {
		return nil
	}

	for _, name := range formals {
		if javaTypeMentionsNames(ret, []string{name}) && bindings[name] == nil {
			return nil
		}
	}
	cand := types.SubstituteTypeVars(ret, bindings)
	if !sourceDenotableJavaType(cand, ctx) {
		return nil
	}
	return cand
}

func (f *FunctionCallExpression) hasRawArgumentForParameterizedFormal(ctx *class_context.ClassContext, params []types.JavaType, query *receiverTypeQuery) bool {
	if f == nil || ctx == nil || len(params) != len(f.Arguments) {
		return false
	}
	for j, p := range params {
		if p == nil || p.IsArray() {
			continue
		}
		paramPT, isParam := types.AsParameterizedType(p)
		if !isParam || len(paramPT.TypeArgs) == 0 {
			continue
		}
		arg := f.Arguments[j]
		if isNilJavaValue(arg) || IsNullLiteral(valueUnwrapSlot(arg)) {
			continue
		}
		actual := sourceArgumentType(ctx, arg, query)
		if actual == nil || actual.IsArray() {
			continue
		}
		if _, actualParam := types.AsParameterizedType(actual); actualParam {
			continue
		}
		if _, isTV := bareInScopeTypeVarName(ctx, actual); isTV {
			continue
		}
		actualRaw, ok := types.RawClassFQN(actual)
		if !ok || actualRaw == "" {
			continue
		}
		if sameErasureClassName(actualRaw, paramPT.RawClassName) {
			return true
		}
		if sig, known := invocationClassSignature(ctx, strings.ReplaceAll(actualRaw, ".", "/")); known && len(types.ClassFormalTypeParamNames(sig)) > 0 {
			return true
		}
	}
	return false
}

// Containers and arrays constrain invariant arguments before bare variables.
func (f *FunctionCallExpression) bindOtherMethodArguments(ctx *class_context.ClassContext, params []types.JavaType, formals []string, skip int, bindings map[string]types.JavaType, query *receiverTypeQuery, declaration calleeMethodDeclaration) bool {
	if len(params) != len(f.Arguments) || len(params) > 255 || (query != nil && !query.step()) || ctx.Work != nil && ctx.Work.Charge(workbudget.CounterGraphScans, int64(len(params)+1)*int64(len(formals)+1)) != nil {
		return false
	}
	variables := methodVariableSet(formals)
	for _, barePass := range []bool{false, true} {
		for j, p := range params {
			name, bare := bareMethodVariable(p, variables)
			if j == skip || bare != barePass || !javaTypeMentionsNames(p, formals) {
				continue
			}
			arg := f.Arguments[j]
			if isNilJavaValue(arg) {
				return false
			}
			if skip >= 0 && IsNullLiteral(valueUnwrapSlot(arg)) {
				continue
			}
			actual := sourceArgumentType(ctx, arg, query)
			if actual == nil || bare && isPrimitiveJavaType(actual) {
				return false
			}
			if ctx.RetainUnprovedSource && skip >= 0 && isUntargetedObjectFunctionalSibling(p, arg, actual) {
				continue
			}
			if !bindMethodTypeArguments(p, actual, variables, bindings) && !(bare && f.erasedCallerArgumentAgrees(j, bindings[name], ctx)) {
				return false
			}
		}
	}
	return declaration.acceptsBindings(ctx, formals, bindings)
}

// isUntargetedObjectFunctionalSibling reports whether an argument at a
// functional formal position is still an un-targeted poly lambda/local whose
// inferred type arguments are all erased java.lang.Object. Skipping such
// siblings during target-type inference lets a concrete non-poly argument in
// the same call (e.g. a parameterized BinaryOperator<A>) bind shared method
// type variables. Strictly RetainUnprovedSource.
func isUntargetedObjectFunctionalSibling(formal types.JavaType, arg JavaValue, actual types.JavaType) bool {
	fpt, fok := types.AsParameterizedType(formal)
	apt, aok := types.AsParameterizedType(actual)
	if !fok || !aok || !strings.HasPrefix(fpt.RawClassName, "java.util.function.") ||
		!sameErasureClassName(fpt.RawClassName, apt.RawClassName) || len(apt.TypeArgs) == 0 {
		return false
	}
	for _, ta := range apt.TypeArgs {
		if ta == nil {
			return false
		}
		jc, ok := ta.RawType().(*types.JavaClass)
		if !ok || jc == nil || jc.Name != "java.lang.Object" {
			return false
		}
	}
	u := UnpackSoltValue(arg)
	if isWitnessLambdaArg(u) {
		return true
	}
	if ref, ok := u.(*JavaRef); ok && ref != nil && !ref.IsThis && !ref.IsParam && ref.Val != nil {
		return isWitnessLambdaArg(UnpackSoltValue(ref.Val))
	}
	return false
}

func (declaration calleeMethodDeclaration) acceptsBindings(ctx *class_context.ClassContext, formals []string, bindings map[string]types.JavaType) bool {
	if len(bindings) == 0 || declaration.signature == "" {
		return true
	}
	substitutions := bindings
	if len(declaration.receiverBindings) > 0 {
		substitutions = maps.Clone(declaration.receiverBindings)
		maps.Copy(substitutions, bindings)
	}
	bounds := types.DeclaredFormalTypeParamBounds(declaration.signature)
	for _, name := range formals {
		actual := bindings[name]
		if actual == nil || len(bounds[name]) == 0 {
			continue
		}
		word, typed := SourceTypeErasure(actual, ctx)
		if !typed {
			return false
		}
		for _, bound := range bounds[name] {
			head := bound
			for head.IsArray() {
				head = head.ElementType()
			}
			if variable, formal := types.TypeVariableName(head); formal && substitutions[variable] == nil {
				return false
			}
			subBound := types.SubstituteTypeVars(bound, substitutions)
			target, known := SourceTypeErasure(subBound, ctx)
			if !known || !callbinding.Assignable(word, target, boundedAssignableProvider(ctx)) {
				return false
			}
			if _, paramBound := types.AsParameterizedType(subBound); paramBound && !satisfiesParameterizedTypeBound(ctx, actual, subBound, 0) {
				return false
			}
		}
	}
	return true
}

func boundedAssignableProvider(ctx *class_context.ClassContext) callbinding.Provider {
	if ctx == nil || ctx.InvocationMetadata == nil {
		return nil
	}
	steps := 0
	return func(name string) (callbinding.Class, bool) {
		steps++
		if steps > 256 || ctx.Work != nil && ctx.Work.Charge(workbudget.CounterGraphScans, 1) != nil {
			return callbinding.Class{}, false
		}
		meta, ok := ctx.InvocationMetadata(name)
		if !ok || ctx.Work != nil && ctx.Work.Charge(workbudget.CounterGraphEdges, int64(len(meta.Parents))+1) != nil {
			return callbinding.Class{}, false
		}
		return meta, true
	}
}

func satisfiesParameterizedTypeBound(ctx *class_context.ClassContext, actual, subBound types.JavaType, depth int) bool {
	ptBound, ok := types.AsParameterizedType(subBound)
	if !ok || ctx == nil || actual == nil || depth > 8 {
		return false
	}
	provider := boundedAssignableProvider(ctx)
	if ptActual, ok := types.AsParameterizedType(actual); ok {
		if sameErasureClassName(ptActual.RawClassName, ptBound.RawClassName) {
			return parameterizedTypeSatisfiesBound(ctx, ptActual, ptBound, depth)
		}
		projected, ok := types.ProjectInstantiatedSupertype(ctx, actual, strings.ReplaceAll(ptBound.RawClassName, ".", "/"), provider)
		if !ok || projected == nil {
			return false
		}
		if ptProj, ok := types.AsParameterizedType(projected); ok {
			return parameterizedTypeSatisfiesBound(ctx, ptProj, ptBound, depth)
		}
		return false
	}
	if tvName, ok := bareInScopeTypeVarName(ctx, actual); ok {
		for _, sig := range []string{ctx.CurrentMethodSig, ctx.ClassSig} {
			if sig == "" || !slices.Contains(types.ClassFormalTypeParamNames(sig), tvName) {
				continue
			}
			for _, declared := range types.DeclaredFormalTypeParamBounds(sig)[tvName] {
				if satisfiesParameterizedTypeBound(ctx, declared, subBound, depth+1) {
					return true
				}
			}
			return false
		}
		return false
	}
	if jc, ok := actual.RawType().(*types.JavaClass); ok && jc != nil && !actual.IsArray() && !ctx.IsTypeParam(jc.Name) {
		projected, ok := types.ProjectInstantiatedSupertype(ctx, actual, strings.ReplaceAll(ptBound.RawClassName, ".", "/"), provider)
		if !ok || projected == nil {
			return false
		}
		if ptProj, ok := types.AsParameterizedType(projected); ok {
			return parameterizedTypeSatisfiesBound(ctx, ptProj, ptBound, depth)
		}
		return false
	}
	return false
}

// parameterizedTypeSatisfiesBound checks JLS §4.5.1 type-argument containment
// between two parameterizations of the same generic declaration (`actual` <= `bound`).
func parameterizedTypeSatisfiesBound(ctx *class_context.ClassContext, actual, bound *types.JavaParameterizedType, depth int) bool {
	if actual == nil || bound == nil || !sameErasureClassName(actual.RawClassName, bound.RawClassName) ||
		len(actual.TypeArgs) != len(bound.TypeArgs) || len(actual.OwnerSegments) != len(bound.OwnerSegments) {
		return false
	}
	for k := range bound.OwnerSegments {
		bs, as := bound.OwnerSegments[k], actual.OwnerSegments[k]
		if !sameErasureClassName(bs.BinaryName, as.BinaryName) || len(bs.TypeArgs) != len(as.TypeArgs) {
			return false
		}
		for j := range bs.TypeArgs {
			if !typeArgContainedByBound(ctx, as.TypeArgs[j], bs.TypeArgs[j], depth+1) {
				return false
			}
		}
	}
	for i := range bound.TypeArgs {
		if !typeArgContainedByBound(ctx, actual.TypeArgs[i], bound.TypeArgs[i], depth+1) {
			return false
		}
	}
	return true
}

func typeArgContainedByBound(ctx *class_context.ClassContext, actualArg, boundArg types.JavaType, depth int) bool {
	if actualArg == nil || boundArg == nil || depth > 8 {
		return false
	}
	if w, ok := boundArg.(*types.JavaWildcardType); ok {
		if w == nil {
			return false
		}
		if w.Variant == "" && w.Bound == nil {
			return true
		}
		if w.Variant == "extends" && w.Bound != nil {
			upper := actualArg
			if aw, isWild := actualArg.(*types.JavaWildcardType); isWild {
				if aw == nil {
					return false
				}
				if aw.Variant == "extends" && aw.Bound != nil {
					upper = aw.Bound
				} else {
					upper = types.NewJavaClass("java.lang.Object")
				}
			}
			aw, aok := SourceTypeErasure(upper, ctx)
			bw, bok := SourceTypeErasure(w.Bound, ctx)
			if !aok || !bok || !callbinding.Assignable(aw, bw, boundedAssignableProvider(ctx)) {
				return false
			}
			if _, isParam := types.AsParameterizedType(w.Bound); isParam {
				return satisfiesParameterizedTypeBound(ctx, upper, w.Bound, depth+1)
			}
			return true
		}
		if w.Variant == "super" && w.Bound != nil {
			lower := actualArg
			if aw, isWild := actualArg.(*types.JavaWildcardType); isWild {
				if aw == nil || aw.Variant != "super" || aw.Bound == nil {
					return false
				}
				lower = aw.Bound
			}
			bw, bok := SourceTypeErasure(w.Bound, ctx)
			lw, lok := SourceTypeErasure(lower, ctx)
			if !bok || !lok || !callbinding.Assignable(bw, lw, boundedAssignableProvider(ctx)) {
				return false
			}
			if _, isParam := types.AsParameterizedType(lower); isParam {
				return satisfiesParameterizedTypeBound(ctx, w.Bound, lower, depth+1)
			}
			return true
		}
		return false
	}
	return bindMethodTypeArguments(boundArg, actualArg, nil, map[string]types.JavaType{})
}

func bareMethodVariable(t types.JavaType, variables map[string]bool) (string, bool) {
	if t == nil {
		return "", false
	}
	if name, ok := types.TypeVariableName(t); ok && variables[name] {
		return name, true
	}
	return "", false
}

// Agreement with an already planned source cast, not new inference. The same
// caller variable must be selected by the renderer's original witnesses. Both
// argument and target erasures must equal the exact original invoke word, so
// no payload narrowing or new CHECKCAST is introduced. Callee and caller bound
// scopes remain separate; contradictory or missing declarations refuse proof.
func (f *FunctionCallExpression) erasedCallerArgumentAgrees(i int, bound types.JavaType, ctx *class_context.ClassContext) bool {
	if f == nil || ctx == nil || bound == nil || i < 0 || i >= len(f.Arguments) || f.Arguments[i] == nil {
		return false
	}
	caller, ok := bound.RawType().(*types.JavaClass)
	if !ok || caller == nil || !ctx.IsTypeParam(caller.Name) {
		return false
	}
	planned := f.genericMethodWitnessArgParamType(i, ctx)
	if planned == nil || !reflect.DeepEqual(planned.RawType(), bound.RawType()) {
		return false
	}
	owner, signature, _, known := invocationMethodSignatureEvidence(ctx, strings.ReplaceAll(f.ClassName, ".", "/"), f.FunctionName, f.Descriptor)
	if sameErasureClassName(f.ClassName, ctx.ClassName) {
		owner, signature, known = ctx.ClassSig, ctx.MethodSignatureByDesc(f.FunctionName, f.Descriptor), true
	}
	if !known || signature == "" || len(owner)+len(signature) > 65535 || ctx.Work != nil && ctx.Work.Charge(workbudget.CounterGraphScans, int64(len(owner)+len(signature))+1) != nil {
		return false
	}
	if !methodSignatureAgrees(ctx, owner, signature, f.Descriptor) {
		return false
	}
	descriptor, err := types.ParseMethodDescriptor(f.Descriptor)
	if err != nil || descriptor.FunctionType() == nil || len(descriptor.FunctionType().ParamTypes) != len(f.Arguments) {
		return false
	}
	expected := bindingType(descriptor.FunctionType().ParamTypes[i])
	source, sourceOK := SourceTypeErasure(bound, ctx)
	actual, actualOK := SourceTypeErasure(f.Arguments[i].Type(), ctx)
	return expected != "" && sourceOK && actualOK && source == expected && actual == expected
}

// FunctionalReturnArgumentTargets propagates an invariant result target back
// through a generic factory to its functional arguments. For example, returning
// CompletableFuture<Map<K,V>> from supplyAsync fixes U=Map<K,V>, hence the
// materialized supplier's target. Only variables confined to functional
// arguments are eligible, so an unrelated value argument cannot be coerced to
// satisfy the return context. The caller further requires poly definitions.
func (f *FunctionCallExpression) FunctionalReturnArgumentTargets(expected types.JavaType, ctx *class_context.ClassContext) map[int]types.JavaType {
	if ctx == nil || !sourceDenotableJavaType(expected, ctx) {
		return nil
	}
	params, ret, formals, declaration := f.genericMethodSignatureQuery(ctx, newReceiverTypeQuery())
	if ret == nil || len(formals) == 0 || len(params) != len(f.Arguments) {
		return nil
	}
	bindings := map[string]types.JavaType{}
	if !bindMethodTypeArguments(ret, expected, methodVariableSet(formals), bindings) || !declaration.acceptsBindings(ctx, formals, bindings) {
		return nil
	}
	out := map[int]types.JavaType{}
	for i, p := range params {
		if !javaTypeMentionsNames(p, formals) {
			continue
		}
		pt, ok := types.AsParameterizedType(p)
		if !ok || !strings.HasPrefix(pt.RawClassName, "java.util.function.") {
			return nil
		}
		for _, name := range formals {
			if javaTypeMentionsNames(p, []string{name}) && bindings[name] == nil {
				return nil
			}
		}
		target := types.SubstituteTypeVars(p, bindings)
		if !sourceDenotableJavaType(target, ctx) || f.FuncType == nil || i >= len(f.FuncType.ParamTypes) {
			return nil
		}
		descriptorRaw, _ := types.RawClassFQN(f.FuncType.ParamTypes[i])
		if !sameErasureClassName(descriptorRaw, pt.RawClassName) {
			return nil
		}
		out[i] = target
	}
	return out
}
