package core

import (
	"fmt"
	"reflect"
	"slices"
	"sort"

	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

// ConstructorDelegationPC returns the proved unique super()/this() PC, or -1.
func (d *Decompiler) ConstructorDelegationPC() int {
	return d.constructorDelegationOffset()
}

// HasElidedImplicitSuperAt reports whether pc is an implicit zero-arg super()
// delegation elided by statement emission outside any exception handler.
func (d *Decompiler) HasElidedImplicitSuperAt(pc int) bool {
	if d == nil || pc < 0 || d.FunctionContext == nil || d.FunctionContext.FunctionName != "<init>" ||
		d.FunctionContext.RetainImplicitConstructorCalls || d.HasDeferredIrreducibleControlFlow() {
		return false
	}
	op := d.opcodeAtOffset(pc)
	if op == nil || op.Instr == nil || op.Instr.OpCode != OP_INVOKESPECIAL || len(d.handlersAt(op)) != 0 {
		return false
	}
	call := d.invokeFuncCall[op]
	if call == nil || !call.IsSpecialInvoke || call.FunctionName != "<init>" || len(call.Arguments) != 0 ||
		d.FunctionContext.IsOwnClassOwner(call.ClassName) {
		return false
	}
	ref, ok := values.UnpackSoltValue(call.Object).(*values.JavaRef)
	return ok && ref != nil && ref.IsThis
}

// constructorDelegationOffset returns the unique reachable invokespecial that
// initializes this, provided every later reachable PC has initialized this.
func (d *Decompiler) constructorDelegationOffset() int {
	if d == nil || d.FunctionContext == nil || d.FunctionContext.FunctionName != "<init>" {
		return -1
	}
	if d.constructorDelegationKnown {
		return d.constructorDelegationPC
	}
	d.constructorDelegationKnown = true
	d.constructorDelegationPC = d.proveConstructorDelegation()
	return d.constructorDelegationPC
}

// A switch expression leaves its selected value on the operand stack at the
// join shared by every arm. The same shape appears in ordinary conditional
// expression joins that are not ternary diamonds (for example a switch whose
// cases all push a value and fall through to one `return`). The first-source
// stack snapshot used for ordinary statement merges is not a value merge: it
// would silently return only one arm's value. Materialize the joined word in a
// synthetic local and write the incoming edge value before the transfer, so the
// consumer after the join reads the selected arm.
//
// This is deliberately narrower than general JVM stack-map reconstruction:
// only a forward, acyclic join whose sources have exactly one successor and a
// provably unchanged stack prefix is admitted. Loop backedges and
// exception-handler edges stay on the existing conservative path. A protected
// try body is allowed because each new store is emitted at its original
// predecessor PC, inside the same handler coverage as the value it carries.
func (d *Decompiler) prepareAcyclicStackMergeSlot(merge *OpCode, sources []*OpCode, sim *StackSimulationImpl) *values.SlotValue {
	if d == nil || merge == nil || sim == nil || len(sources) == 0 || len(merge.Source) < 2 ||
		merge.Instr == nil || sim.Size() == 0 || merge.IsCatch || merge.IsTryCatchParent || IsSwitchOpcode(merge.Instr.OpCode) {
		return nil
	}
	// Constructor prefixes (the super()/this() call and its arguments) cannot
	// declare or assign a synthetic local before the delegation. A non-ternary
	// stack join there (for example a switch expression used as a delegation
	// argument) has no representable statement form, so fail the method closed
	// instead of emitting cases that silently lose their value. Joins in the
	// constructor body are ordinary locals and use the normal phi path.
	if d.FunctionContext != nil && d.FunctionContext.FunctionName == "<init>" {
		if delegation := d.constructorDelegationOffset(); delegation < 0 || int(merge.CurrentOffset) <= delegation {
			d.pendingConstructorPrefixMerges = append(d.pendingConstructorPrefixMerges, merge)
			return nil
		}
	}
	if d.acyclicPhiHasProtectedJoin(merge) && !d.commonSwitchAncestor(merge) {
		// A protected normal/catch merge belongs to the established protected
		// stack-store lowering. Only a switch expression join (every edge from
		// one switch) is safe to materialize here.
		return nil
	}
	if d.methodHasCatchOpcode() && acyclicPhiHasCatchAncestor(merge) {
		// One incoming edge comes from a catch handler. The try structurer
		// owns that merge; do not synthesize edge stores.
		return nil
	}
	baseOffset := merge.CurrentOffset
	for _, source := range merge.Source {
		if source == nil || source.Instr == nil ||
			source.CurrentOffset >= baseOffset || len(source.Target) != 1 || source.Target[0] != merge ||
			source.IsCatch || source.IsTryCatchParent {
			return nil
		}
	}
	top := sim.Peek()
	if top == nil || top.Type() == nil {
		return nil
	}
	return values.NewSlotValue(top, top.Type())
}

// lowerAcyclicStackMerges runs after stack simulation, when every opcode has a
// simulator and the outgoing edge assignment can be represented as a statement.
// Deeper merges are processed first so a nested switch expression resolves to a
// real local before an enclosing join consumes it.
func (d *Decompiler) lowerAcyclicStackMerges(candidates map[*OpCode]*values.SlotValue) {
	d.verifyConstructorPrefixStackMerges()
	if len(candidates) == 0 {
		return
	}
	merges := make([]*OpCode, 0, len(candidates))
	for merge := range candidates {
		merges = append(merges, merge)
	}
	sort.Slice(merges, func(i, j int) bool {
		if merges[i].CurrentOffset != merges[j].CurrentOffset {
			return merges[i].CurrentOffset > merges[j].CurrentOffset
		}
		return merges[i].Id > merges[j].Id
	})
	for _, merge := range merges {
		slot := candidates[merge]
		d.lowerAcyclicStackPhi(merge, slot)
	}
}

func (d *Decompiler) lowerAcyclicStackPhi(merge *OpCode, slot *values.SlotValue) bool {
	if d == nil || merge == nil || slot == nil || len(merge.Source) < 2 || len(merge.Source) > 512 ||
		merge.Instr == nil || merge.IsCatch || merge.IsTryCatchParent {
		return false
	}
	sim := d.opcodeToSimulateStack[merge]
	if sim == nil {
		return false
	}
	prefix := merge.Source[0].StackEntry
	if prefix == nil {
		return false
	}
	prefix = prefix.parent
	incoming := make(map[*OpCode]values.JavaValue, len(merge.Source))
	var first values.JavaValue
	allSame := true
	var typ types.JavaType
	provider := types.SuperTypeProvider(nil)
	if d.FunctionContext != nil {
		provider = d.FunctionContext.SiblingSuperTypes
	}
	hasBooleanArm := false
	if slotType := slot.Type(); slotType != nil {
		if primer, ok := slotType.RawType().(*types.JavaPrimer); ok && primer.Name == types.JavaBoolean {
			hasBooleanArm = true
		}
	}
	for _, pred := range merge.Source {
		if pred == nil || pred.Instr == nil || pred.StackEntry == nil || pred.StackEntry.parent == nil ||
			pred.CurrentOffset >= merge.CurrentOffset || len(pred.Target) != 1 || pred.Target[0] != merge ||
			pred.IsCatch || pred.IsTryCatchParent {
			return false
		}
		if !d.sameStackLifetimePrefix(prefix, pred.StackEntry.parent) {
			return false
		}
		value := pred.StackEntry.value
		if value == nil || value.Type() == nil {
			return false
		}
		incoming[pred] = value
		unwrapped := values.OriginalStackLifetimeUse(value)
		if first == nil {
			first = value
		} else if unwrapped == nil || unwrapped != values.OriginalStackLifetimeUse(first) {
			allSame = false
		}
		if u := values.UnpackSoltValue(value); u == values.JavaNull || values.IsNullLiteral(u) {
			continue
		}
		if incomingType := values.TernaryArmRValueType(value); incomingType != nil {
			if primer, ok := incomingType.RawType().(*types.JavaPrimer); ok && primer.Name == types.JavaBoolean {
				hasBooleanArm = true
			}
		}
	}
	if allSame {
		// Every edge carries the same already-evaluated word; no phi is needed.
		return false
	}
	if hasBooleanArm {
		coerced := make(map[*OpCode]values.JavaValue, len(incoming))
		allBool := true
		for _, pred := range merge.Source {
			v := incoming[pred]
			actual, ok := v.Type().RawType().(*types.JavaPrimer)
			if !ok || (actual.Name != types.JavaBoolean && actual.Name != types.JavaInteger) {
				allBool = false
				break
			}
			if actual.Name == types.JavaInteger {
				lit, isLit := values.UnpackSoltValue(v).(*values.JavaLiteral)
				if !isLit {
					allBool = false
					break
				}
				n, isInt := lit.Data.(int)
				if !isInt || (n != 0 && n != 1) {
					allBool = false
					break
				}
				v = values.NewJavaLiteral(n != 0, types.NewJavaPrimer(types.JavaBoolean))
			}
			coerced[pred] = v
		}
		if allBool {
			incoming = coerced
			typ = types.NewJavaPrimer(types.JavaBoolean)
		}
	}
	if typ == nil {
		for _, pred := range merge.Source {
			value := incoming[pred]
			// Null is assignable to every reference type and contributes no
			// declaration type. A switch expression such as
			// `case 0 -> null; case 1 -> "one"` must use the non-null arm type,
			// not Object (which would make the shared return ill-typed).
			if u := values.UnpackSoltValue(value); u == values.JavaNull || values.IsNullLiteral(u) {
				continue
			}
			incomingType := values.TernaryArmRValueType(value)
			if incomingType == nil {
				return false
			}
			incomingType = incomingType.Copy()
			if primer, ok := incomingType.RawType().(*types.JavaPrimer); ok && primer.Name == types.JavaString {
				incomingType = types.NewJavaClass("java.lang.String")
			}
			if typ == nil {
				typ = incomingType
			} else if !reflect.DeepEqual(typ.RawType(), incomingType.RawType()) {
				typ = joinStackPhiTypes(typ, incomingType, provider)
			}
			if typ == nil {
				return false
			}
		}
	}
	if typ == nil {
		// Every incoming value is null. Any reference declaration can hold it;
		// Object is the least-specific legal sink.
		typ = types.NewJavaClass("java.lang.Object")
	}
	if evidence, known := stackPhiEvidence(d, merge); known && !stackPhiKindMatches(typ, evidence) {
		d.unsupportedStackJoin = fmt.Sprintf("ssa stack join type mismatch at pc %d", merge.CurrentOffset)
		return false
	}
	ref := sim.NewVar(values.NewJavaLiteral(nil, typ))
	ref.ResetVarType(typ)
	ref.WebDeclType = typ.Copy()
	ref.MarkStackMergePhi()
	slot.TmpType = typ.Copy()
	slot.ResetValue(ref)
	if d.effectfulStackPhiEdges == nil {
		d.effectfulStackPhiEdges = map[*OpCode]*statements.AssignStatement{}
	}
	for pred, value := range incoming {
		assign := statements.NewAssignStatement(ref, value, false)
		assign.OriginPC, assign.HasOriginPC = int(pred.CurrentOffset), true
		d.effectfulStackPhiEdges[pred] = assign
		if incomingRef, ok := values.UnpackSoltValue(value).(*values.JavaRef); ok && incomingRef != nil {
			d.disFoldRef = append(d.disFoldRef, incomingRef)
		}
		if pred.Instr != nil && pred.Instr.OpCode == OP_CHECKCAST {
			for _, produced := range pred.stackProduced {
				if producer, ok := values.UnpackSoltValue(produced).(*values.JavaRef); ok && producer != nil {
					d.disFoldRef = append(d.disFoldRef, producer)
				}
			}
		}
	}
	d.disFoldRef = append(d.disFoldRef, ref)
	return true
}

// lowerForcedAcyclicStackPhi materializes a forced stack-phi merge onto its
// incoming forward edges when ternary expression collapse overflowed and
// lowerClosedStackPhi declined because an arm contains an internal loop or a
// closed single-arm try/catch. Unlike ternary collapse, edge materialization
// keeps the entire statement CFG intact and requires only proved post-delegation
// placement, matching handler coverage at every incoming edge, no unclosed catch
// ancestor, strictly forward single-target incoming edges, and an unchanged
// stack lifetime prefix (primitive-only in strict Precision mode).
func (d *Decompiler) lowerForcedAcyclicStackPhi(merge *OpCode, slot *values.SlotValue) bool {
	if d == nil || merge == nil || slot == nil || len(merge.Source) < 2 || len(merge.Source) > 512 ||
		merge.Instr == nil || merge.IsCatch || IsSwitchOpcode(merge.Instr.OpCode) {
		return false
	}
	if d.FunctionContext != nil && d.FunctionContext.FunctionName == "<init>" {
		if delegation := d.constructorDelegationOffset(); delegation < 0 || int(merge.CurrentOffset) <= delegation {
			return false
		}
	}
	if merge.IsTryCatchParent {
		if merge.TryNode == nil || merge.TryNode.CurrentOffset <= merge.CurrentOffset {
			return false
		}
		for _, cn := range merge.CatchNode {
			if cn == nil || cn.OpCode == nil || cn.OpCode.CurrentOffset <= merge.CurrentOffset {
				return false
			}
		}
	}
	if d.methodHasCatchOpcode() && acyclicPhiHasCatchAncestor(merge) {
		return false
	}
	sim := d.opcodeToSimulateStack[merge]
	if sim == nil {
		return false
	}
	firstPred := merge.Source[0]
	if firstPred == nil || firstPred.StackEntry == nil {
		return false
	}
	prefix := firstPred.StackEntry.parent
	domain := d.handlersAt(merge)
	incoming := make(map[*OpCode]values.JavaValue, len(merge.Source))
	hasBooleanArm := false
	for _, slotType := range []types.JavaType{slot.Type(), slot.TmpType} {
		if slotType != nil {
			if primer, ok := slotType.RawType().(*types.JavaPrimer); ok && primer.Name == types.JavaBoolean {
				hasBooleanArm = true
			}
		}
	}
	minPredOffset := merge.CurrentOffset
	prefixMatches := true
	for _, pred := range merge.Source {
		if pred == nil || pred.Instr == nil || pred.StackEntry == nil || pred.StackEntry.parent == nil ||
			pred.CurrentOffset >= merge.CurrentOffset || len(pred.Target) != 1 || pred.Target[0] != merge ||
			pred.IsCatch || pred.IsTryCatchParent || d.effectfulStackPhiEdges[pred] != nil {
			return false
		}
		if !slices.EqualFunc(domain, d.handlersAt(pred), func(i, j int) bool {
			a, b := d.ExceptionTable[i], d.ExceptionTable[j]
			return a.HandlerPc == b.HandlerPc && a.CatchType == b.CatchType
		}) {
			return false
		}
		if prefixMatches && !d.sameStackLifetimePrefix(prefix, pred.StackEntry.parent) {
			prefixMatches = false
		}
		value := pred.StackEntry.value
		if value == nil || value.Type() == nil {
			return false
		}
		if prefix != nil && prefix.parent != nil && (d.FunctionContext == nil || !d.FunctionContext.RetainUnprovedSource) {
			primitive, ok := value.Type().RawType().(*types.JavaPrimer)
			if !ok || primitive.Name == types.JavaString || primitive.Name == types.JavaVoid {
				return false
			}
		}
		if pred.CurrentOffset < minPredOffset {
			minPredOffset = pred.CurrentOffset
		}
		incoming[pred] = value
		if u := values.UnpackSoltValue(value); u == values.JavaNull || values.IsNullLiteral(u) {
			continue
		}
		if incomingType := values.TernaryArmRValueType(value); incomingType != nil {
			if primer, ok := incomingType.RawType().(*types.JavaPrimer); ok && primer.Name == types.JavaBoolean {
				hasBooleanArm = true
			}
		}
	}
	if !prefixMatches {
		if d.FunctionContext == nil || !d.FunctionContext.RetainUnprovedSource {
			return false
		}
		canonWords, ok := d.proveSpilledStackPrefixWords(merge, merge.Source)
		if !ok {
			return false
		}
		for _, w := range canonWords {
			if ref, isRef := values.UnpackSoltValue(w).(*values.JavaRef); isRef && ref != nil {
				d.disFoldRef = append(d.disFoldRef, ref)
			}
		}
	}
	var typ types.JavaType
	provider := types.SuperTypeProvider(nil)
	if d.FunctionContext != nil {
		provider = d.FunctionContext.SiblingSuperTypes
	}
	if hasBooleanArm {
		coerced := make(map[*OpCode]values.JavaValue, len(incoming))
		allBool := true
		for _, pred := range merge.Source {
			v := incoming[pred]
			actual, ok := v.Type().RawType().(*types.JavaPrimer)
			if !ok || (actual.Name != types.JavaBoolean && actual.Name != types.JavaInteger) {
				allBool = false
				break
			}
			if actual.Name == types.JavaInteger {
				lit, isLit := values.UnpackSoltValue(v).(*values.JavaLiteral)
				if !isLit {
					allBool = false
					break
				}
				n, isInt := lit.Data.(int)
				if !isInt || (n != 0 && n != 1) {
					allBool = false
					break
				}
				v = values.NewJavaLiteral(n != 0, types.NewJavaPrimer(types.JavaBoolean))
			}
			coerced[pred] = v
		}
		if allBool {
			incoming = coerced
			typ = types.NewJavaPrimer(types.JavaBoolean)
		}
	}
	if typ == nil {
		for _, pred := range merge.Source {
			value := incoming[pred]
			if u := values.UnpackSoltValue(value); u == values.JavaNull || values.IsNullLiteral(u) {
				continue
			}
			incomingType, valid := d.closedStackPhiValueType(value, provider)
			if !valid {
				return false
			}
			if incomingType == nil {
				continue
			}
			if primer, ok := incomingType.RawType().(*types.JavaPrimer); ok && primer.Name == types.JavaString {
				incomingType = types.NewJavaClass("java.lang.String")
			}
			if typ == nil {
				typ = incomingType
			} else if !reflect.DeepEqual(typ.RawType(), incomingType.RawType()) {
				typ = joinStackPhiTypes(typ, incomingType, provider)
			}
			if typ == nil {
				return false
			}
		}
	}
	if typ == nil {
		typ = types.NewJavaClass("java.lang.Object")
	}
	if evidence, known := stackPhiEvidence(d, merge); known && !stackPhiKindMatches(typ, evidence) {
		d.unsupportedStackJoin = fmt.Sprintf("ssa stack join type mismatch at pc %d", merge.CurrentOffset)
		return false
	}
	ref := sim.NewVar(values.NewJavaLiteral(nil, typ))
	ref.ResetVarType(typ)
	ref.WebDeclType = typ.Copy()
	ref.MarkStackMergePhi()
	slot.TmpType = typ.Copy()
	slot.ResetValue(ref)
	if d.effectfulStackPhiEdges == nil {
		d.effectfulStackPhiEdges = map[*OpCode]*statements.AssignStatement{}
	}
	for _, pred := range merge.Source {
		value := incoming[pred]
		assign := statements.NewAssignStatement(ref, value, false)
		assign.OriginPC, assign.HasOriginPC = int(pred.CurrentOffset), true
		d.effectfulStackPhiEdges[pred] = assign
		if incomingRef, ok := values.UnpackSoltValue(value).(*values.JavaRef); ok && incomingRef != nil {
			d.disFoldRef = append(d.disFoldRef, incomingRef)
		}
	}
	d.disFoldRef = append(d.disFoldRef, ref)
	seenCastWalk := map[*OpCode]bool{}
	pendingCastWalk := make([]*OpCode, len(merge.Source))
	copy(pendingCastWalk, merge.Source)
	for steps := 0; len(pendingCastWalk) > 0 && steps < 512; steps++ {
		op := pendingCastWalk[len(pendingCastWalk)-1]
		pendingCastWalk = pendingCastWalk[:len(pendingCastWalk)-1]
		if op == nil || op.Instr == nil || seenCastWalk[op] || op == merge || op.CurrentOffset >= merge.CurrentOffset {
			continue
		}
		seenCastWalk[op] = true
		if op.Instr.OpCode == OP_CHECKCAST {
			for _, produced := range op.stackProduced {
				if producer, ok := values.UnpackSoltValue(produced).(*values.JavaRef); ok && producer != nil {
					d.disFoldRef = append(d.disFoldRef, producer)
				}
			}
		}
		if op.CurrentOffset >= minPredOffset {
			pendingCastWalk = append(pendingCastWalk, op.Source...)
		}
	}
	return true
}

func (d *Decompiler) verifyConstructorPrefixStackMerges() {
	if d == nil || len(d.pendingConstructorPrefixMerges) == 0 || d.unsupportedConstructorPrefix != "" {
		return
	}
	var initCounts map[*values.NewExpression]int
	for _, merge := range d.pendingConstructorPrefixMerges {
		if merge == nil || len(merge.Source) < 2 {
			continue
		}
		first := merge.Source[0]
		if first == nil || first.StackEntry == nil {
			d.unsupportedConstructorPrefix = "constructor prefix stack join cannot be expressed before super()/this()"
			return
		}
		for item, steps := first.StackEntry, 0; item != nil && item.parent != nil; item, steps = item.parent, steps+1 {
			if steps > 512 || (d.Work != nil && d.Work.Charge(workbudget.CounterGraphScans, 1) != nil) {
				d.unsupportedConstructorPrefix = "constructor prefix stack join cannot be expressed before super()/this()"
				return
			}
			if ne, ok := values.UnpackSoltValue(item.value).(*values.NewExpression); ok && ne != nil && !ne.IsArray() {
				if initCounts == nil {
					initCounts = map[*values.NewExpression]int{}
					for _, call := range d.invokeFuncCall {
						if d.Work != nil && d.Work.Charge(workbudget.CounterGraphScans, 1) != nil {
							d.unsupportedConstructorPrefix = "constructor prefix stack join cannot be expressed before super()/this()"
							return
						}
						if call != nil && call.IsSpecialInvoke && call.FunctionName == "<init>" {
							if target, ok := values.UnpackSoltValue(call.Object).(*values.NewExpression); ok && target != nil {
								initCounts[target]++
							}
						}
					}
				}
				if initCounts[ne] > 1 {
					d.unsupportedConstructorPrefix = "constructor prefix stack join cannot be expressed before super()/this()"
					return
				}
			}
		}
		for _, pred := range merge.Source[1:] {
			if (d.Work != nil && d.Work.Charge(workbudget.CounterGraphScans, 1) != nil) ||
				pred == nil || pred.StackEntry == nil || !d.sameStackLifetimePrefix(first.StackEntry, pred.StackEntry) {
				d.unsupportedConstructorPrefix = "constructor prefix stack join cannot be expressed before super()/this()"
				return
			}
		}
	}
}

func stackPhiEvidence(d *Decompiler, merge *OpCode) (StackPhiEvidence, bool) {
	if d == nil || merge == nil || StackPhiEvidenceProvider == nil {
		return StackPhiEvidence{}, false
	}
	return StackPhiEvidenceProvider(d, merge)
}

func stackPhiKindMatches(typ types.JavaType, evidence StackPhiEvidence) bool {
	if typ == nil {
		return false
	}
	_, primitive := typ.RawType().(*types.JavaPrimer)
	switch evidence.Kind {
	case StackPhiPrimitive:
		return primitive
	case StackPhiReference, StackPhiNull:
		return !primitive
	default:
		return true
	}
}

// joinStackPhiTypes joins two distinct incoming types at a JVM operand-stack
// phi. For sub-int numeric primitives (byte/short/char/int — all sharing the
// JVM int verification category), apply exact JLS widening so mixed arms such
// as `char` + `bipush` int literals widen cleanly instead of failing the phi
// and silently losing case arms. Reference and array types delegate to
// BridgedCommonSuperType.
func joinStackPhiTypes(a, b types.JavaType, provider types.SuperTypeProvider) types.JavaType {
	if a == nil || b == nil {
		return nil
	}
	pa, aPrim := a.RawType().(*types.JavaPrimer)
	pb, bPrim := b.RawType().(*types.JavaPrimer)
	if aPrim && bPrim && pa != nil && pb != nil {
		isIntegralNumeric := func(name string) bool {
			switch name {
			case types.JavaByte, types.JavaShort, types.JavaChar, types.JavaInteger:
				return true
			default:
				return false
			}
		}
		if isIntegralNumeric(pa.Name) && isIntegralNumeric(pb.Name) {
			if pa.Name == pb.Name {
				return a.Copy()
			}
			if (pa.Name == types.JavaByte && pb.Name == types.JavaShort) ||
				(pa.Name == types.JavaShort && pb.Name == types.JavaByte) {
				return types.NewJavaPrimer(types.JavaShort)
			}
			return types.NewJavaPrimer(types.JavaInteger)
		}
		return nil
	}
	return types.BridgedCommonSuperType(a, b, provider)
}

// mergeHasBackwardBranchIfNode reports whether any conditional branch associated
// with a candidate stack-phi merge carries a backward or self-loop jump target.
// Java value ternaries are strictly acyclic expressions, so a merge routed by a
// loop backedge can never collapse into `?:` and should lower directly to edge
// assignments on the initial pass instead of burning forced-retry attempts.
func mergeHasBackwardBranchIfNode(ifNodes []*OpCode) bool {
	for _, ifNode := range ifNodes {
		if ifNode == nil {
			continue
		}
		for _, target := range ifNode.Target {
			if target != nil && target.CurrentOffset <= ifNode.CurrentOffset {
				return true
			}
		}
	}
	return false
}

func (d *Decompiler) canonicalizeSpilledStackPrefix(merge *OpCode, sources []*OpCode, base *StackItem) *StackItem {
	if d == nil || merge == nil || base == nil || base.parent == nil || len(sources) < 2 ||
		d.FunctionContext == nil || !d.FunctionContext.RetainUnprovedSource {
		return base
	}
	allSame := true
	for _, s := range sources[1:] {
		if s == nil || s.StackEntry == nil || !d.sameStackLifetimePrefix(base, s.StackEntry.parent) {
			allSame = false
			break
		}
	}
	if allSame {
		return base
	}
	canonWords, ok := d.proveSpilledStackPrefixWords(merge, sources)
	if !ok || len(canonWords) == 0 {
		return base
	}
	cur := NewEmptyStackEntry()
	for _, w := range canonWords {
		itemVal := w
		if ref, isRef := values.UnpackSoltValue(w).(*values.JavaRef); isRef && ref != nil {
			d.disFoldRef = append(d.disFoldRef, ref)
			itemVal = values.NewStackLifetimeUseView(ref)
		}
		cur = newStackItem(cur, itemVal)
	}
	return cur
}

// proveSpilledStackPrefixWords proves under RetainUnprovedSource that every
// incoming branch to merge carries the exact same pre-branch operand-stack
// prefix, even when one or more branches temporarily spilled the existing stack
// prefix into single-assignment local temporaries (such as Kotlin K2's
// `astore tmp ... aload tmp; swap` around an inlined `takeUnless` or `require`).
func (d *Decompiler) proveSpilledStackPrefixWords(merge *OpCode, sources []*OpCode) ([]values.JavaValue, bool) {
	if d == nil || merge == nil || len(sources) < 2 || len(sources) > 64 {
		return nil, false
	}
	cols := make([][]values.JavaValue, len(sources))
	depth := -1
	for i, s := range sources {
		if s == nil || s.StackEntry == nil || s.StackEntry.parent == nil || s.CurrentOffset >= merge.CurrentOffset {
			return nil, false
		}
		var rev []values.JavaValue
		for item, steps := s.StackEntry.parent, 0; item != nil && item.parent != nil; item, steps = item.parent, steps+1 {
			if steps >= 64 || item.value == nil {
				return nil, false
			}
			rev = append(rev, item.value)
		}
		if len(rev) == 0 {
			return nil, false
		}
		if depth == -1 {
			depth = len(rev)
		} else if depth != len(rev) {
			return nil, false
		}
		for l, r := 0, len(rev)-1; l < r; l, r = l+1, r-1 {
			rev[l], rev[r] = rev[r], rev[l]
		}
		cols[i] = rev
	}
	if depth <= 0 {
		return nil, false
	}

	writeCount := map[string]int{}
	singleStore := map[string]*OpCode{}
	for op, entries := range d.opcodeIdToRef {
		if op == nil || op.CurrentOffset >= merge.CurrentOffset {
			continue
		}
		for _, entry := range entries {
			ref, ok := entry[0].(*values.JavaRef)
			if !ok || ref == nil {
				continue
			}
			writeCount[ref.VarUid]++
			if writeCount[ref.VarUid] == 1 {
				singleStore[ref.VarUid] = op
			} else {
				singleStore[ref.VarUid] = nil
			}
		}
	}
	iincTouchedSlots := map[int]bool{}
	putStaticNames := map[string]bool{}
	putFieldNames := map[string]bool{}
	for _, op := range d.opCodes {
		if op == nil || op.Instr == nil || op.CurrentOffset >= merge.CurrentOffset {
			continue
		}
		switch op.Instr.OpCode {
		case OP_IINC:
			if op.IsWide {
				iincTouchedSlots[int(Convert2bytesToInt(op.Data))] = true
			} else if len(op.Data) > 0 {
				iincTouchedSlots[int(op.Data[0])] = true
			}
		case OP_PUTSTATIC:
			if len(op.Data) >= 2 && d.constantPoolGetter != nil {
				if member, ok := d.constantPoolGetter(int(Convert2bytesToInt(op.Data))).(*values.JavaClassMember); ok && member != nil {
					putStaticNames[member.Member] = true
				}
			}
		case OP_PUTFIELD:
			if len(op.Data) >= 2 && d.constantPoolGetter != nil {
				if member, ok := d.constantPoolGetter(int(Convert2bytesToInt(op.Data))).(*values.JavaClassMember); ok && member != nil {
					putFieldNames[member.Member] = true
				}
			}
		}
	}

	normalizeWord := func(v values.JavaValue) values.JavaValue {
		if v == nil {
			return nil
		}
		if saved := d.stackLifetimeCopies[v]; saved != nil {
			v = saved
		}
		if orig := values.OriginalStackLifetimeUse(v); orig != nil {
			v = orig
		}
		if saved := d.stackLifetimeCopies[v]; saved != nil {
			v = saved
		}
		return values.UnpackSoltValue(v)
	}
	sameWord := func(a, b values.JavaValue) bool {
		if a == nil || b == nil {
			return false
		}
		ar, aIsRef := a.(*values.JavaRef)
		br, bIsRef := b.(*values.JavaRef)
		if aIsRef || bIsRef {
			return aIsRef && bIsRef && ar != nil && br != nil && ar.VarUid == br.VarUid
		}
		return a == b
	}
	refTouchedByIinc := func(ref *values.JavaRef) bool {
		if ref == nil || len(iincTouchedSlots) == 0 {
			return false
		}
		if slot, ok := ref.OriginalParameterSlot(); ok && iincTouchedSlots[slot] {
			return true
		}
		if st := singleStore[ref.VarUid]; st != nil && st.Instr != nil {
			if iincTouchedSlots[GetStoreIdx(st)] {
				return true
			}
		}
		return false
	}

	type chainStep struct {
		val        values.JavaValue
		spillStore *OpCode
	}
	buildChain := func(raw values.JavaValue) []chainStep {
		cur := normalizeWord(raw)
		if cur == nil {
			return nil
		}
		steps := []chainStep{{val: cur}}
		for hop := 0; hop < 6; hop++ {
			ref, ok := cur.(*values.JavaRef)
			if !ok || ref == nil || ref.IsThis || ref.IsParam || ref.IsStackMergePhi() ||
				writeCount[ref.VarUid] != 1 || refTouchedByIinc(ref) {
				break
			}
			storeOp := singleStore[ref.VarUid]
			if storeOp == nil {
				storeOp = d.refToCreatingStore[ref]
			}
			if storeOp == nil || storeOp.CurrentOffset >= merge.CurrentOffset {
				break
			}
			rhs := d.slotStoreValue[storeOp]
			if rhs == nil {
				rhs = ref.Val
			}
			next := normalizeWord(rhs)
			if next == nil || sameWord(next, cur) {
				break
			}
			firstSpill := steps[len(steps)-1].spillStore
			if firstSpill == nil || storeOp.CurrentOffset < firstSpill.CurrentOffset {
				firstSpill = storeOp
			}
			steps = append(steps, chainStep{val: next, spillStore: firstSpill})
			cur = next
		}
		return steps
	}

	canon := make([]values.JavaValue, depth)
	for j := 0; j < depth; j++ {
		firstVal := cols[0][j]
		if saved := d.stackLifetimeCopies[firstVal]; saved != nil {
			firstVal = saved
		}
		directEqual := firstVal != nil
		for i := 1; directEqual && i < len(cols); i++ {
			other := cols[i][j]
			if saved := d.stackLifetimeCopies[other]; saved != nil {
				other = saved
			}
			if other != firstVal {
				directEqual = false
			}
		}
		if directEqual {
			canon[j] = cols[0][j]
			continue
		}

		chains := make([][]chainStep, len(cols))
		for i := range cols {
			chains[i] = buildChain(cols[i][j])
			if len(chains[i]) == 0 {
				return nil, false
			}
		}
		var chosen values.JavaValue
		for _, candStep := range chains[0] {
			cand := candStep.val
			presentAll := true
			directOnSomeBranch := false
			minSpillOffset := merge.CurrentOffset
			for i := range chains {
				foundIdx := -1
				for k, st := range chains[i] {
					if sameWord(cand, st.val) {
						foundIdx = k
						if st.spillStore != nil && st.spillStore.CurrentOffset < minSpillOffset {
							minSpillOffset = st.spillStore.CurrentOffset
						}
						break
					}
				}
				if foundIdx < 0 {
					presentAll = false
					break
				}
				if foundIdx == 0 {
					directOnSomeBranch = true
				}
			}
			if !presentAll {
				continue
			}
			if candRef, isRef := cand.(*values.JavaRef); isRef && candRef != nil {
				if refTouchedByIinc(candRef) || writeCount[candRef.VarUid] > 1 {
					continue
				}
				if writeCount[candRef.VarUid] == 1 {
					candStore := singleStore[candRef.VarUid]
					if candStore == nil {
						candStore = d.refToCreatingStore[candRef]
					}
					if candStore == nil || candStore.CurrentOffset >= minSpillOffset {
						continue
					}
				}
				chosen = candRef
				break
			}
			if !directOnSomeBranch {
				continue
			}
			switch v := cand.(type) {
			case *values.JavaLiteral, *values.JavaClassValue:
				chosen = cand
			case *values.JavaClassMember:
				if v != nil && !putStaticNames[v.Member] {
					chosen = cand
				}
			case *values.RefMember:
				if v != nil {
					if _, isClass := values.UnpackSoltValue(v.Object).(*values.JavaClassValue); isClass {
						if !putStaticNames[v.Member] {
							chosen = cand
						}
					} else if objRef, isObjRef := normalizeWord(v.Object).(*values.JavaRef); isObjRef && objRef != nil &&
						!refTouchedByIinc(objRef) && writeCount[objRef.VarUid] <= 1 && !putFieldNames[v.Member] {
						chosen = cand
					}
				}
			}
			if chosen != nil {
				break
			}
		}
		if chosen == nil {
			return nil, false
		}
		canon[j] = chosen
	}
	return canon, true
}
