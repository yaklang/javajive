package core

import (
	"reflect"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"

	"github.com/yaklang/javajive/internal/workbudget"
)

// constrainPolyEvaluationSnapshots handles a direct lambda/method-reference
// result that the evaluator materialized before an ARETURN or other constrained
// use. The snapshot has no JVM local store but is an explicit IR
// definition with a stable JavaRef identity, and referenceUseConstraints records
// its exact consumer.  Applying the unique same-erasure generic target here
// restores Java's target typing without inventing information.
func (d *Decompiler) constrainPolyEvaluationSnapshots(uses map[*values.JavaRef][]types.JavaType) {

	for _, op := range d.opCodes {
		for _, snapshot := range d.evaluationSnapshots[op] {
			if snapshot.Ref == nil {
				continue
			}
			poly, admissible := polyFunctionalDefinition(snapshot.Value)
			if !poly || !admissible {
				continue
			}
			rawName, ok := types.RawClassFQN(snapshot.Ref.Type())
			if !ok {
				continue
			}
			target, conflict := uniqueParameterizedConstraint(rawName, uses[snapshot.Ref])
			if target == nil || conflict {
				continue
			}
			target = polyLambdaInputTarget(snapshot.Value, target)
			applyPolyFunctionalTargetWithCtx(d.FunctionContext, snapshot.Ref, target, map[*values.JavaRef]bool{})
			d.tracef("var-fold", "poly snapshot pc=%d ref=%s target=%s", op.CurrentOffset, traceRef(snapshot.Ref, d.FunctionContext), target.String(d.FunctionContext))
		}
	}
}

// webHasOnlyPolyFunctionalDefinitions reports whether every substantive value
// stored into the web is a lambda or method reference.  Those expressions are
// poly expressions in Java: their source type comes from the assignment/use
// target, while the classfile preserves only the erased invokedynamic type.
// Null initializers do not constrain the target and are therefore ignored.
func webHasOnlyPolyFunctionalDefinitions(stores []*OpCode) bool {
	hasPoly := false
	for _, store := range stores {
		if store == nil || len(store.stackConsumed) != 1 {
			return false
		}
		poly, admissible := polyFunctionalDefinition(store.stackConsumed[0])
		if !admissible {
			return false
		}
		hasPoly = hasPoly || poly
	}
	return hasPoly
}

func polyFunctionalDefinition(value values.JavaValue) (poly, admissible bool) {
	return polyFunctionalDefinitionSeen(value, map[*values.JavaRef]bool{})
}

func polyFunctionalDefinitionSeen(value values.JavaValue, seen map[*values.JavaRef]bool) (poly, admissible bool) {
	return polyFunctionalDefinitionWalk(value, seen, map[*values.TernaryExpression]struct{}{}, 0)
}

func polyFunctionalDefinitionWalk(value values.JavaValue, seen map[*values.JavaRef]bool, ternaries map[*values.TernaryExpression]struct{}, depth int) (poly, admissible bool) {
	// A ternary that points at itself, or a DAG of shared ternaries, used to
	// recurse until the goroutine stack died and the whole prepare stopped.
	if depth > 64 {
		return false, false
	}
	value = values.UnpackSoltValue(value)
	if values.IsNullLiteral(value) {
		return false, true
	}
	if ref, ok := value.(*values.JavaRef); ok && ref != nil && ref.Val != nil && ref.Val != value {
		if seen[ref] {
			return false, false
		}
		seen[ref] = true
		return polyFunctionalDefinitionWalk(ref.Val, seen, ternaries, depth+1)
	}
	if custom, ok := value.(*values.CustomValue); ok && custom != nil {
		return custom.Flag == "lambda" || custom.IsMethodRef, custom.Flag == "lambda" || custom.IsMethodRef
	}
	if ternary, ok := value.(*values.TernaryExpression); ok && ternary != nil {
		if _, ok := ternaries[ternary]; ok {
			return false, false
		}
		ternaries[ternary] = struct{}{}
		leftPoly, leftOK := polyFunctionalDefinitionWalk(ternary.TrueValue, seen, ternaries, depth+1)
		rightPoly, rightOK := polyFunctionalDefinitionWalk(ternary.FalseValue, seen, ternaries, depth+1)
		return leftPoly || rightPoly, leftOK && rightOK
	}
	return false, false
}

// applyPolyFunctionalTarget carries the use-derived target through compiler
// temporaries introduced while preserving invokedynamic evaluation order.  A
// store often consumes `tmp`, where tmp's backing value is the actual lambda;
// later single-use folding removes the store-local and leaves tmp's declaration
// in source.  Refining only the destination web would therefore be correct in
// IR but disappear from the rendered program.  Every traversed ref is a pure
// copy on a path already proven by polyFunctionalDefinition, so assigning the
// same target type preserves identity and runtime erasure.
func applyPolyFunctionalTarget(value values.JavaValue, target types.JavaType, seen map[*values.JavaRef]bool) {
	applyPolyFunctionalTargetWithCtx(nil, value, target, seen)
}

func applyPolyFunctionalTargetWithCtx(ctx *class_context.ClassContext, value values.JavaValue, target types.JavaType, seen map[*values.JavaRef]bool) {
	if value == nil || target == nil {
		return
	}
	value = values.UnpackSoltValue(value)
	if ref, ok := value.(*values.JavaRef); ok && ref != nil {
		if seen[ref] {
			return
		}
		seen[ref] = true
		if poly, admissible := polyFunctionalDefinition(ref); poly && admissible {
			ref.ResetVarType(target.Copy())
			ref.WebDeclType = target.Copy()
			applyPolyFunctionalTargetWithCtx(ctx, ref.Val, target, seen)
		}
		return
	}
	if custom, ok := value.(*values.CustomValue); ok && custom != nil && custom.Flag == "lambda" {
		if !custom.IsMethodRef {
			applyPolyLambdaReturnTargetWithCtx(ctx, custom, target)
		} else if ctx != nil && ctx.RetainUnprovedSource {
			applyPolyMethodRefReturnTargetRetained(ctx, custom, target)
		}
		return
	}
	if ternary, ok := value.(*values.TernaryExpression); ok && ternary != nil {
		applyPolyFunctionalTargetWithCtx(ctx, ternary.TrueValue, target, seen)
		applyPolyFunctionalTargetWithCtx(ctx, ternary.FalseValue, target, seen)
	}
}

func applyPolyLambdaReturnTargetWithCtx(ctx *class_context.ClassContext, lambda *values.CustomValue, target types.JavaType) {
	applyPolyLambdaReturnTarget(lambda, target)
	if lambda == nil || lambda.LambdaReturnTarget != nil || ctx == nil || !ctx.RetainUnprovedSource || ctx.SiblingClassSig == nil || lambda.IsMethodRef || lambda.InstantiatedMtdDesc == "" || target == nil {
		return
	}
	if tv := resolveJarFunctionalReturnTypeVar(ctx, target, lambda.InstantiatedMtdDesc); tv != nil {
		lambda.LambdaReturnTarget = tv
		lambda.LambdaReturnRawBridge = false
	}
}

func applyPolyMethodRefReturnTargetRetained(ctx *class_context.ClassContext, methodRef *values.CustomValue, target types.JavaType) {
	if methodRef == nil || !methodRef.IsMethodRef || methodRef.LambdaReturnTarget != nil || methodRef.InstantiatedMtdDesc == "" ||
		ctx == nil || !ctx.RetainUnprovedSource || len(methodRef.Captures) != 1 || target == nil {
		return
	}
	capVal := values.UnpackSoltValue(methodRef.Captures[0])
	if ce, ok := capVal.(*values.CastExpression); ok && ce != nil && ce.Binding && ce.TargetType != nil {
		if _, parameterized := types.AsParameterizedType(ce.TargetType); parameterized {
			return
		}
		if _, isTV := types.TypeVariableName(ce.TargetType); isTV {
			return
		}
	} else {
		recv, ok := capVal.(*values.JavaRef)
		if !ok || recv == nil {
			return
		}
		if _, parameterized := types.AsParameterizedType(recv.Type()); parameterized {
			return
		}
		if recv.WebDeclType != nil {
			if _, parameterized := types.AsParameterizedType(recv.WebDeclType); parameterized {
				return
			}
			if _, isTV := types.TypeVariableName(recv.WebDeclType); isTV {
				return
			}
		}
	}
	if ctx.SiblingClassSig != nil {
		if tv := resolveJarFunctionalReturnTypeVar(ctx, target, methodRef.InstantiatedMtdDesc); tv != nil {
			methodRef.LambdaReturnTarget = tv
			methodRef.LambdaReturnRawBridge = false
			return
		}
	}
	desired := functionalInterfaceReturnType(target)
	if desired == nil {
		return
	}
	tvName, isTV := types.TypeVariableName(desired)
	if !isTV || !ctx.IsTypeParam(tvName) {
		return
	}
	_, instRetDesc, err := callbinding.Descriptor(methodRef.InstantiatedMtdDesc)
	if err != nil || instRetDesc == "V" || !callbinding.Reference(instRetDesc) {
		return
	}
	instRetTyp, err := types.ParseDescriptor(instRetDesc)
	if err != nil || instRetTyp == nil {
		return
	}
	instRetRaw, ok := types.RawClassFQN(instRetTyp)
	if !ok || instRetRaw == "" {
		return
	}
	erasure := "java.lang.Object"
	for _, sig := range []string{ctx.CurrentMethodSig, ctx.ClassSig} {
		if sig == "" {
			continue
		}
		if b := types.FormalTypeParamBounds(sig)[tvName]; b != nil {
			if raw, hasRaw := types.RawClassFQN(b); hasRaw && raw != "" {
				erasure = raw
				break
			}
		}
	}
	if sameRawTypeName(instRetRaw, erasure) {
		methodRef.LambdaReturnTarget = types.NewJavaTypeVariable(tvName)
		methodRef.LambdaReturnRawBridge = false
	}
}

// resolveJarFunctionalReturnTypeVar recovers a bare in-scope type-variable SAM
// return from a jar-internal parameterized functional interface (e.g.
// `UnaryFn<T>` whose SAM returns `T` erased to `Bound`) when the instantiated
// bootstrap descriptor returns `erasure(T)`. Strictly RetainUnprovedSource.
func resolveJarFunctionalReturnTypeVar(ctx *class_context.ClassContext, target types.JavaType, instDesc string) types.JavaType {
	if ctx == nil || !ctx.RetainUnprovedSource || ctx.SiblingClassSig == nil || target == nil || instDesc == "" {
		return nil
	}
	pt, ok := types.AsParameterizedType(target)
	if !ok || pt == nil || pt.RawClassName == "" || len(pt.TypeArgs) == 0 {
		return nil
	}
	instParams, instRetDesc, err := callbinding.Descriptor(instDesc)
	if err != nil || instRetDesc == "V" || !callbinding.Reference(instRetDesc) {
		return nil
	}
	instRetTyp, err := types.ParseDescriptor(instRetDesc)
	if err != nil || instRetTyp == nil {
		return nil
	}
	instRetRaw, ok := types.RawClassFQN(instRetTyp)
	if !ok || instRetRaw == "" {
		return nil
	}
	_, methods, known := ctx.SiblingClassSig(strings.ReplaceAll(pt.RawClassName, ".", "/"))
	if !known || methods == nil {
		return nil
	}
	matchedName := ""
	for key, sig := range methods {
		if sig == "" || !strings.Contains(key, "(") {
			continue
		}
		idx := strings.IndexByte(key, '(')
		mName, mDesc := key[:idx], key[idx:]
		mParams, _, merr := callbinding.Descriptor(mDesc)
		if merr != nil || len(mParams) != len(instParams) {
			continue
		}
		_, ret, mf := types.ResolveInstantiatedSignatureExact(ctx, ctx.SiblingClassSig, pt.RawClassName, pt.TypeArgs, mName, mDesc, len(instParams))
		if ret == nil || len(mf) != 0 {
			continue
		}
		tvName, isTV := types.TypeVariableName(ret)
		if !isTV {
			if jc, isClass := ret.RawType().(*types.JavaClass); isClass && jc != nil {
				tvName = jc.Name
			}
		}
		if tvName == "" || !ctx.IsTypeParam(tvName) || ctx.RawEraseTypeVar(tvName) {
			continue
		}
		erasure := values.TypeVarFirstBoundErasure(ctx, tvName)
		if erasure == "" || erasure != instRetRaw {
			continue
		}
		if matchedName != "" && matchedName != tvName {
			return nil
		}
		matchedName = tvName
	}
	if matchedName == "" {
		return nil
	}
	return types.NewJavaTypeVariable(matchedName)
}

// applyPolyLambdaReturnTarget bridges the second half of Java poly-expression
// target typing. Retyping the functional local fixes its declaration and SAM
// parameters, but the reconstructed synthetic body may still return the
// instantiated descriptor's erasure (Object, raw Future, raw Map). When the
// unique target proves a more specific SAM result, retain that result on the
// lambda so its deferred writer can emit the source-equivalent unchecked cast.
// Parameterized results use a raw-erasure bridge to avoid an illegal direct
// cast between invariant instantiations. Kill-switch:
// legacy option.
func applyPolyLambdaReturnTarget(lambda *values.CustomValue, target types.JavaType) {
	if lambda == nil || lambda.IsMethodRef || lambda.InstantiatedMtdDesc == "" || target == nil {
		return
	}
	desired := functionalInterfaceReturnType(target)
	current := functionalInterfaceReturnType(lambda.Type())
	if desired == nil || current == nil || reflect.DeepEqual(desired.RawType(), current.RawType()) {
		return
	}
	methodType, err := types.ParseMethodDescriptor(lambda.InstantiatedMtdDesc)
	if err != nil || methodType == nil || methodType.FunctionType() == nil {
		return
	}
	instantiatedReturn := methodType.FunctionType().ReturnType
	if instantiatedReturn == nil {
		return
	}
	if _, primitive := instantiatedReturn.RawType().(*types.JavaPrimer); primitive {
		return
	}
	if parameterized, ok := types.AsParameterizedType(desired); ok && parameterized != nil {
		instRaw, instOK := types.RawClassFQN(instantiatedReturn)
		if !instOK || instRaw != "java.lang.Object" && !sameRawTypeName(instRaw, parameterized.RawClassName) {
			return
		}
		lambda.LambdaReturnTarget = desired.Copy()
		lambda.LambdaReturnRawBridge = true
		return
	}
	// Bare in-scope type variables and type-variable arrays erase to a reference
	// descriptor. A direct cast is sufficient and preserves the runtime check
	// that javac encoded in the original source path.
	lambda.LambdaReturnTarget = desired.Copy()
	lambda.LambdaReturnRawBridge = false
}

func functionalInterfaceReturnType(typ types.JavaType) types.JavaType {
	parameterized, ok := types.AsParameterizedType(typ)
	if !ok || parameterized == nil {
		return nil
	}
	position, known := lambdaFIReturnPosition[parameterized.RawClassName]
	if !known || position < 0 || position >= len(parameterized.TypeArgs) {
		return nil
	}
	result := parameterized.TypeArgs[position]
	if wildcard, ok := result.(*types.JavaWildcardType); ok {
		if wildcard == nil || wildcard.Variant != "extends" || wildcard.Bound == nil {
			return nil
		}
		result = wildcard.Bound
	}
	return result
}

func sameRawTypeName(left, right string) bool {
	return strings.ReplaceAll(left, "/", ".") == strings.ReplaceAll(right, "/", ".")
}

func (d *Decompiler) polyFunctionalUseTarget(stores []*OpCode, uses map[*values.JavaRef][]types.JavaType) types.JavaType {
	if !webHasOnlyPolyFunctionalDefinitions(stores) {
		return nil
	}
	rawName := ""
	for _, store := range stores {
		if store == nil {
			return nil
		}
		for _, info := range d.opcodeIdToRef[store] {
			ref, ok := info[0].(*values.JavaRef)
			if !ok || ref == nil {
				return nil
			}
			name, ok := types.RawClassFQN(ref.Type())
			if !ok {
				return nil
			}
			if rawName == "" {
				rawName = name
			} else if rawName != name {
				return nil
			}
		}
	}
	if rawName == "" {
		return nil
	}
	target := d.uniqueParameterizedUseConstraint(rawName, stores, uses)
	for _, store := range stores {
		target = polyLambdaInputTarget(store.stackConsumed[0], target)
	}
	return target
}

// polyLambdaInputTarget retains the input erasure under which a synthetic
// lambda body was decoded, when the consumer explicitly permits a supertype.
// For example, BiFunction<Object, Entry, Entry<K,V>> is accepted by Map's
// BiFunction<? super Object, ? super Entry<K,V>, ? extends Entry<K,V>>.
// Replacing its raw Entry parameter by Entry<K,V> would change the static
// contract of body calls such as entry.setValue(Object), even though the JVM
// descriptor contains no corresponding cast. Only lower-bounded INPUT slots
// with an exactly matching erasure qualify; invariant slots and results do not.
func polyLambdaInputTarget(value values.JavaValue, target types.JavaType) types.JavaType {
	if target == nil {
		return target
	}
	seen := map[*values.JavaRef]bool{}
	var visit func(values.JavaValue)
	visit = func(value values.JavaValue) {
		switch v := values.UnpackSoltValue(value).(type) {
		case *values.JavaRef:
			if v != nil && !seen[v] {
				seen[v] = true
				visit(v.Val)
			}
		case *values.TernaryExpression:
			visit(v.TrueValue)
			visit(v.FalseValue)
		case *values.CustomValue:
			if v == nil || v.Flag != "lambda" || v.IsMethodRef {
				return
			}
			formal, ok := types.AsParameterizedType(target)
			actual, actualOK := types.AsParameterizedType(v.Type())
			if !ok || !actualOK || formal.RawClassName != actual.RawClassName || len(formal.TypeArgs) != len(actual.TypeArgs) {
				return
			}
			var inputs int
			switch formal.RawClassName {
			case "java.util.function.Function", "java.util.function.Consumer", "java.util.function.Predicate":
				inputs = 1
			case "java.util.function.BiFunction", "java.util.function.BiConsumer", "java.util.function.BiPredicate":
				inputs = 2
			}
			args := append([]types.JavaType(nil), formal.TypeArgs...)
			for i := 0; i < inputs && i < len(args); i++ {
				bound, ok := args[i].(*types.JavaWildcardType)
				if !ok || bound == nil || bound.Variant != "super" {
					continue
				}
				parameterized, ok := types.AsParameterizedType(bound.Bound)
				if !ok || actual.TypeArgs[i] == nil {
					continue
				}
				erased, ok := actual.TypeArgs[i].RawType().(*types.JavaClass)
				if ok && erased != nil && sameRawTypeName(erased.Name, parameterized.RawClassName) {
					args[i] = actual.TypeArgs[i].Copy()
				}
			}
			target = types.NewParameterizedType(formal.RawClassName, args)
		}
	}
	visit(value)
	return target
}

// Preserve array rank and component identity at reference joins. A blanket Object
// fallback loses arraylength and array-load verifier facts.
func joinWebTypes(a, b types.JavaType, provider types.SuperTypeProvider) types.JavaType {
	if reflect.DeepEqual(a.RawType(), b.RawType()) {
		return a
	}
	if a.IsArray() && b.IsArray() {
		x, y := a.ElementType(), b.ElementType()
		xp, xok := x.RawType().(*types.JavaPrimer)
		yp, yok := y.RawType().(*types.JavaPrimer)
		if xok || yok {
			if xok && yok && xp.Name == yp.Name {
				return a
			}
			return types.NewJavaClass("java.lang.Object")
		}
		return types.NewJavaArrayType(joinWebTypes(x, y, provider))
	}
	if an, ok := types.RawClassFQN(a); ok {
		if bn, bok := types.RawClassFQN(b); bok && an == bn {
			if reflect.DeepEqual(a.RawType(), b.RawType()) {
				return a
			}
			// Every non-poly definition contributes a constraint. A raw
			// Iterator may contain Entry<E>, so joining it with Iterator<E>
			// cannot make all reads produce E. Preserve erasure; functional
			// poly definitions recover a target separately from their uses.
			return types.NewJavaClass(an)
		}
	}
	lub := types.BridgedCommonSuperType(a, b, provider)
	if lub == nil {
		lub = types.CommonSuperType(a, b)
	}
	if lub == nil {
		lub = types.NewJavaClass("java.lang.Object")
	}
	return lub
}

// A recurrence contributes no new type constraint. In particular, the cached
// type of `x != null ? x : new T()` includes the provisional Object type of x;
// only the concrete arm and the web's other definitions constrain the solution.
// webStoreDefinitionTypes is webDefinitionTypes for one store RHS. A copy of
// `this` inside a generic class has the identity parameterization of that
// class (JLS 8.4.3.1: the type of `this` is C<F1..Fn>), not its erasure; a
// local declared from it must keep the class formals so later uses (method
// references and generic call arguments) stay well-typed.
func (d *Decompiler) webStoreDefinitionTypes(value values.JavaValue, self map[*values.JavaRef]bool) []types.JavaType {
	if caught, ok := values.UnpackSoltValue(value).(*values.CustomValue); ok && caught != nil {
		if _, entry := caught.SourceCaughtExceptionEntry(); entry {
			if union, ok := caught.Type().RawType().(*types.JavaMultiCatchType); ok {
				return union.Types
			}
		}
	}
	if ref, ok := values.UnpackSoltValue(value).(*values.JavaRef); ok && ref != nil && ref.IsThis {
		if this := d.thisParameterizedType(); this != nil {
			return []types.JavaType{this}
		}
	}
	return webDefinitionTypes(value, self)
}

func (d *Decompiler) thisParameterizedType() types.JavaType {
	ctx := d.FunctionContext
	if ctx == nil || ctx.ClassSig == "" || ctx.ClassName == "" || d.FunctionType == nil {
		return nil
	}
	formals := types.ClassFormalTypeParamNames(ctx.ClassSig)
	if len(formals) == 0 {
		return nil
	}
	arguments := make([]types.JavaType, len(formals))
	for index, name := range formals {
		arguments[index] = types.NewJavaTypeVariable(name)
	}
	return types.NewParameterizedType(ctx.ClassName, arguments)
}

// webDefinitionTypes is the type contribution of a stored value.
func webDefinitionTypes(value values.JavaValue, self map[*values.JavaRef]bool) []types.JavaType {
	return webDefinitionTypesWithBudget(value, self, nil)
}

func webDefinitionTypesWithBudget(value values.JavaValue, self map[*values.JavaRef]bool, work *workbudget.Budget) []types.JavaType {
	return webDefinitionTypeLeaves([]values.JavaValue{value}, self, work)
}

func webDefinitionTypeLeaves(roots []values.JavaValue, self map[*values.JavaRef]bool, work *workbudget.Budget) []types.JavaType {
	// A shared decision value is a DAG, not its exponentially expanded source
	// tree. Each leaf identity contributes its static constraint once; equal
	// types do not unify distinct definitions. Keep true-before-false discovery
	// order, and reject cyclic/incomplete graphs rather than inventing a type.
	type frame struct {
		value values.JavaValue
		exit  bool
	}
	var stack []frame
	for i := len(roots) - 1; i >= 0; i-- {
		stack = append(stack, frame{value: roots[i]})
	}
	state := map[values.JavaValue]uint8{}
	var result []types.JavaType
	for len(stack) > 0 {
		last := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		v := last.value
		if v == nil || reflect.ValueOf(v).Kind() == reflect.Pointer && reflect.ValueOf(v).IsNil() {
			return []types.JavaType{nil}
		}
		if last.exit {
			state[v] = 2
			continue
		}
		if state[v] == 1 {
			return []types.JavaType{nil}
		}
		if state[v] == 2 {
			continue
		}
		if len(state) >= 65536 || work != nil && work.Charge(workbudget.CounterGraphScans, 1) != nil {
			return []types.JavaType{nil}
		}
		state[v] = 1
		stack = append(stack, frame{value: v, exit: true})
		if slot, ok := v.(*values.SlotValue); ok {
			stack = append(stack, frame{value: slot.GetValue()})
			continue
		}
		if values.IsNullLiteral(v) {
			continue
		}
		if ref, ok := v.(*values.JavaRef); ok && self[ref] {
			continue
		}
		if ternary, ok := v.(*values.TernaryExpression); ok {
			stack = append(stack, frame{value: ternary.FalseValue}, frame{value: ternary.TrueValue})
			continue
		}
		result = append(result, slotDeclType(v))
	}
	return result
}
