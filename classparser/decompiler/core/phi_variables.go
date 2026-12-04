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

// unifyReferenceWebs lowers reference joins to one source variable AFTER every
// definition has been simulated. Identity comes from the def-use web; the type
// is solved separately from the actual RHS values. This closes the old path that
// simply abandoned a load when multiple distinct VarUids reached it.
func (d *Decompiler) unifyReferenceWebs() {
	webs := d.slotWebs()
	if webs == nil {
		return
	}
	groups := map[int][]*OpCode{}
	order := []int{}
	owners := map[*values.JavaRef]map[int]bool{}
	uses := d.referenceUseConstraints()
	d.constrainPolyEvaluationSnapshots(uses)
	parameters := d.parameterWebRefs(webs)
	for _, op := range d.opCodes {
		if !isLocalStoreOpcode(op.Instr.OpCode) {
			continue
		}
		web, ok := webs.webOf[op]
		if !ok {
			continue
		}
		infos := d.opcodeIdToRef[op]
		d.tracef("var-fold", "phi store pc=%d web=%d refs=%d consumed=%d", op.CurrentOffset, web, len(infos), len(op.stackConsumed))
		if len(infos) != 1 {
			continue
		}
		ref, ok := infos[0][0].(*values.JavaRef)
		if !ok || ref == nil {
			continue
		}
		if owners[ref] == nil {
			owners[ref] = map[int]bool{}
		}
		owners[ref][web] = true
		if _, ok := groups[web]; !ok {
			order = append(order, web)
		}
		groups[web] = append(groups[web], op)
	}
	// The legacy stack simulator can reuse one ref for distinct, disjoint
	// local webs with identical erasure. Its last store must not parameterize
	// every earlier/later read. Solve those shared declarations before the
	// per-web loop (which correctly refuses to claim a ref owned by two webs).
	d.eraseConflictingSharedWebTypes(groups, order, owners)
	// Copy chains can point forward to a web solved later in bytecode order.
	// Iterate until those declarations stop changing (at most one propagation
	// step per web); a single pass leaves caches typed at a provisional branch.
	for round := 0; round <= len(order)+len(d.evaluationSnapshots); round++ {
		changed := false
		for _, web := range order {
			stores := groups[web]
			param := parameters[web]
			var polyUseTarget types.JavaType

			polyUseTarget = d.polyFunctionalUseTarget(stores, uses)

			d.tracef("var-fold", "phi gate web=%d stores=%d poly-use-target=%v", web, len(stores), polyUseTarget != nil)
			if len(stores) < 2 && param == nil && polyUseTarget == nil {
				if len(stores) != 1 || len(stores[0].stackConsumed) != 1 {
					continue
				}
				switch value := values.UnpackSoltValue(stores[0].stackConsumed[0]).(type) {
				case *values.TernaryExpression:
				case *values.JavaRef:
					// A pure copy gets its declaration from the solved source web,
					// not the first branch observed during DFS simulation. No cast
					// is introduced and the source's earlier Val is not a definition.
					if value == nil || value == d.opcodeIdToRef[stores[0]][0][0] {
						continue
					}
				default:
					continue
				}
			}
			refs := map[*values.JavaRef]bool{}
			valid := true
			var canon *values.JavaRef
			var joined types.JavaType
			parameterizations := map[string]types.JavaType{}
			erased := map[string]bool{}
			for _, store := range stores {
				refs[d.opcodeIdToRef[store][0][0].(*values.JavaRef)] = true
			}
			if param != nil {
				refs[param] = true
				canon = param
			}
			for _, store := range stores {
				ref := d.opcodeIdToRef[store][0][0].(*values.JavaRef)
				parameterAlias := param != nil && param.Id != nil && param.VarUid != "" && ref.Id == param.Id && ref.VarUid == param.VarUid
				if (ref.IsParam && ref != param && !parameterAlias) || len(owners[ref]) != 1 || len(store.stackConsumed) != 1 {
					valid = false
					break
				}
				value := values.UnpackSoltValue(store.stackConsumed[0])
				refs[ref] = true
				if canon == nil {
					canon = ref
				}
				if value == values.JavaNull || values.IsNullLiteral(value) {
					continue
				}
				for _, typ := range d.webStoreDefinitionTypes(value, refs) {
					if typ != nil && d.traceEnabled("var-fold") {
						d.tracef("var-fold", "phi type pc=%d web=%d rhs=%s ref=%s", store.CurrentOffset, web, typ.String(d.FunctionContext), ref.Type().String(d.FunctionContext))
					}
					if typ == nil {
						valid = false
						break
					}
					if primitive, ok := typ.RawType().(*types.JavaPrimer); ok {
						if primitive.Name == types.JavaString {
							typ = types.NewJavaClass("java.lang.String")
						} else {
							valid = false
							break
						}
					}
					if p, ok := typ.RawType().(*types.JavaParameterizedType); ok {
						name := p.RawClassName
						if previous := parameterizations[name]; previous != nil && !reflect.DeepEqual(previous.RawType(), typ.RawType()) {
							erased[name] = true
						}
						parameterizations[name] = typ.Copy()
					}

					if joined == nil {
						joined = typ
						continue
					}
					lub := joinWebTypes(joined, typ, d.FunctionContext.SiblingSuperTypes)
					joined = lub
				}
			}
			d.tracef("var-fold", "phi web=%d stores=%d refs=%d valid=%v", web, len(stores), len(refs), valid)
			if !valid || len(refs) == 0 {
				continue
			}
			if joined == nil {
				joined = types.NewJavaClass("java.lang.Object")
			}
			if name, ok := types.RawClassFQN(joined); ok && erased[name] {
				// Once two invariant parameterizations conflict, a later raw or
				// parameterized definition must not narrow the web again.
				joined = types.NewJavaClass(name)
			}
			joined = d.constrainWebDeclaration(joined, stores, uses)
			if polyUseTarget != nil {
				joined = polyUseTarget.Copy()
			}
			if param != nil {
				// The method signature fixes a parameter's source type. Its entry
				// definition cannot be discarded or narrowed to a branch's value.
				joined = param.Type().Copy()
			}
			if polyUseTarget != nil {
				for _, store := range stores {
					if store != nil && len(store.stackConsumed) == 1 {
						// A parameter web keeps its declared signature type; an ordinary
						// poly web uses the exact unique consumer target proved above.
						target := polyUseTarget
						if param != nil {
							target = joined
						}
						applyPolyFunctionalTargetWithCtx(d.FunctionContext, store.stackConsumed[0], target, map[*values.JavaRef]bool{})
					}
				}
			}
			if d.traceEnabled("var-fold") {
				d.tracef("var-fold", "phi joined web=%d type=%s", web, joined.String(d.FunctionContext))
			}
			// All aliases are retained as objects (existing SlotValues can reference them),
			// but agree on identity and declaration type before statements are constructed.
			identity := canon.SolvedWebIdentity
			if identity == nil && param == nil && len(stores) > 1 {
				// Source naming visits sibling scopes independently. The same
				// solved definition web must keep one binder even when its joined
				// use lies outside the immediate try/if body. A mutable Id alone
				// loses that fact as soon as one arm is renamed. The simulator
				// may already share one ref across all stores; naming clones that
				// ref for each declaration, so counting aliases misses this join.
				identity = canon.Id
			}
			for ref := range refs {
				if ref.WebDeclType == nil || !reflect.DeepEqual(ref.WebDeclType.RawType(), joined.RawType()) {
					changed = true
				}
				ref.Id = canon.Id
				ref.VarUid = canon.VarUid
				if param != nil && !param.IsThis {
					// The solved identity denotes the parameter's declaration as
					// well as its reads and writes. Otherwise declaration recovery
					// invents a second local with the parameter's source name.
					ref.IsParam = param.IsParam
				}
				if param == nil && identity != nil {
					ref.SolvedWebIdentity = identity
				}
				ref.ResetVarType(joined.Copy())
				ref.WebDeclType = joined.Copy()
			}
			if param == nil && len(refs) > 1 && len(refs) <= 64 && (d.Work == nil || d.Work.Charge(workbudget.CounterGraphScans, int64(len(refs))) == nil && d.Work.CheckAlloc(int64(len(d.opCodes))*128+int64(len(refs))*8) == nil) {
				members := make([]*values.JavaRef, 0, len(refs))
				for ref := range refs {
					members = append(members, ref)
				}
				values.MarkOriginalLocalWeb(members)
			}
			if len(refs) > 1 || param != nil {
				for i, store := range stores {
					d.opcodeIdToRef[store][0][1] = i == 0 && param == nil
				}
			}
		}
		if d.refreshReferenceOperandSnapshotTypes() {
			changed = true
		}
		if !changed {
			break
		}
	}

}

func (d *Decompiler) eraseConflictingSharedWebTypes(groups map[int][]*OpCode, order []int, owners map[*values.JavaRef]map[int]bool) {
	definitions := map[*values.JavaRef][]types.JavaType{}
	refs := []*values.JavaRef{}
	for _, web := range order {
		for _, store := range groups[web] {
			ref := d.opcodeIdToRef[store][0][0].(*values.JavaRef)
			if ref.IsParam || len(owners[ref]) < 2 || len(store.stackConsumed) != 1 {
				continue
			}
			if _, seen := definitions[ref]; !seen {
				refs = append(refs, ref)
			}
			definitions[ref] = append(definitions[ref], webDefinitionTypes(store.stackConsumed[0], map[*values.JavaRef]bool{ref: true})...)
		}
	}
	for _, ref := range refs {
		var joined types.JavaType
		for _, typ := range definitions[ref] {
			if typ == nil {
				continue
			}
			if joined == nil {
				joined = typ
			} else {
				joined = joinWebTypes(joined, typ, d.FunctionContext.SiblingSuperTypes)
			}
		}
		// This repair only erases conflicting generic arguments of the same
		// declaration; unrelated classes still need proper web separation.
		current, parameterized := types.AsParameterizedType(ref.Type())
		raw, ok := types.RawClassFQN(joined)
		_, stillParameterized := types.AsParameterizedType(joined)
		if parameterized && ok && !stillParameterized && sameRawTypeName(raw, current.RawClassName) {
			ref.ResetVarType(joined.Copy())
			ref.WebDeclType = joined.Copy()
		}
	}
}

// constrainPolyEvaluationSnapshots handles a direct lambda/method-reference
// result that the evaluator materialized before an ARETURN or other constrained
// use.  Such a temporary has no JVM local-store web, so unifyReferenceWebs cannot
// discover it through groups.  The snapshot is nevertheless an explicit IR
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
		ctx == nil || !ctx.RetainUnprovedSource || ctx.SiblingClassSig == nil || len(methodRef.Captures) != 1 || target == nil {
		return
	}
	recv, ok := values.UnpackSoltValue(methodRef.Captures[0]).(*values.JavaRef)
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
	if tv := resolveJarFunctionalReturnTypeVar(ctx, target, methodRef.InstantiatedMtdDesc); tv != nil {
		methodRef.LambdaReturnTarget = tv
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
