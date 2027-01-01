package rewriter

import (
	"fmt"
	"reflect"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

type declarationBlock struct {
	body   *[]statements.Statement
	parent declarationPoint
	depth  int
	before map[int][]statements.Statement
	remove map[int]bool
}

type declarationPoint struct {
	block *declarationBlock
	index int
}

func (p declarationPoint) common(q declarationPoint, earliest bool) declarationPoint {
	if p.block == nil {
		return q
	}
	for p.block.depth > q.block.depth {
		p = p.block.parent
	}
	for q.block.depth > p.block.depth {
		q = q.block.parent
	}
	for p.block != q.block {
		p = p.block.parent
		q = q.block.parent
	}
	if (q.index < p.index) == earliest {
		return q
	}
	return p
}

type localOccurrence struct {
	point declarationPoint
	store *statements.AssignStatement
}

type localDeclaration struct {
	at, last    declarationPoint
	ref         *values.JavaRef
	stores      []localOccurrence
	embedded    bool
	conflicting bool
}

// Collect occurrences against the original lists. Apply insertions together so
// placing one variable cannot invalidate another variable's lexical position.
func placeLocalDeclarations(root *[]statements.Statement, firstName int, params []*values.JavaRef, ctx *class_context.ClassContext) {
	if root == nil {
		return
	}
	bound := map[*utils.VariableId]bool{}
	for _, p := range params {
		if p != nil {
			bound[p.Id] = true
		}
	}
	locals := map[*utils.VariableId]*localDeclaration{}
	var order []*localDeclaration
	var blocks []*declarationBlock
	var dispatchers []declarationPoint
	type catchEntry struct {
		slot **values.JavaRef
		body *[]statements.Statement
		at   declarationPoint
	}
	var handlers []catchEntry
	type opaqueSite struct {
		leaf opaqueLeaf
		at   declarationPoint
	}
	var opaqueSites []opaqueSite
	shared := map[values.JavaValue]*valueFlowMemo{}
	blockOf := map[*[]statements.Statement]*declarationBlock{}
	localFor := func(ref *values.JavaRef, at declarationPoint) *localDeclaration {
		if ref == nil || ref.Id == nil || ref.IsParam || ref.IsThis || ref.CustomValue != nil || ref.StackVar != nil {
			return nil
		}
		if ref.SolvedWebIdentity != nil {
			ref.Id = ref.SolvedWebIdentity
		}
		local := locals[ref.Id]
		if local == nil {
			local = &localDeclaration{ref: ref}
			locals[ref.Id] = local
			order = append(order, local)
		}
		if ref.SolvedWebIdentity == nil && local.ref != ref && local.ref.Type() != nil && ref.Type() != nil && !reflect.DeepEqual(local.ref.Type().RawType(), ref.Type().RawType()) {
			local.conflicting = true
		}
		local.at = local.at.common(at, true)
		local.last = local.last.common(at, false)
		return local
	}
	walkValue := func(v values.JavaValue, at declarationPoint) {
		stack := []values.JavaValue{v}
		seen := map[values.JavaValue]bool{}
		for len(stack) > 0 {
			v = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if v == nil {
				continue
			}
			if seen[v] {
				shared[v] = nil
				continue
			}
			seen[v] = true
			if ref, ok := v.(*values.JavaRef); ok {
				localFor(ref, at)
				if ref == nil || (ref.CustomValue == nil && ref.StackVar == nil) {
					continue
				}
			}
			if ref, _ := localWriteOperands(v); ref != nil {
				if local := localFor(ref, at); local != nil {
					local.embedded = true
				}
			}
			if cv, ok := v.(*values.CustomValue); ok && cv != nil && cv.CapturesKnown {
				stack = append(stack, cv.Captures...)
			} else {
				known := values.VisitChildren(v, func(child values.JavaValue) {
					stack = append(stack, child)
				})
				if !known {
					opaqueSites = append(opaqueSites, opaqueSite{v, at})
				}
			}
		}
	}
	var visit func(*[]statements.Statement, declarationPoint)
	visit = func(body *[]statements.Statement, parent declarationPoint) {
		block := &declarationBlock{body: body, parent: parent, before: map[int][]statements.Statement{}, remove: map[int]bool{}}
		if parent.block != nil {
			block.depth = parent.block.depth + 1
		}
		blocks = append(blocks, block)
		blockOf[body] = block
		for i, st := range *body {
			at := declarationPoint{block, i}
			if loop, ok := st.(*statements.DoWhileStatement); ok && loop.IrreducibleDispatch {
				dispatchers = append(dispatchers, at)
			}
			var head func(statements.Statement)
			head = func(st statements.Statement) {
				if as, _ := unwrapAssignStatement(st); as != nil {
					if as.ArrayMember == nil {
						if ref, ok := values.UnpackSoltValue(as.LeftValue).(*values.JavaRef); ok {
							if local := localFor(ref, at); local != nil {
								local.stores = append(local.stores, localOccurrence{at, as})
								local.ref = ref
							}
						}
					}
					walkValue(as.LeftValue, at)
					walkValue(as.JavaValue, at)
					if as.ArrayMember != nil {
						walkValue(as.ArrayMember, at)
					}
					return
				}
				if loop, ok := st.(*statements.ForStatement); ok {
					head(loop.InitVar)
					head(loop.EndExp)
				}
				if assertion, ok := st.(*statements.SourceAssertionStatement); ok {
					if cond, call, _, known := assertion.SourceAssertionProtocol(); known {
						walkValue(cond, at)
						for _, arg := range call.Arguments {
							walkValue(arg, at)
						}
					}
				}
				if custom, ok := st.(*statements.CustomStatement); ok && custom != nil && !custom.HasSourceTransfer() {
					if _, sealed := custom.SourceThrowOperand(); !sealed && custom.StringFunc != nil {
						opaqueSites = append(opaqueSites, opaqueSite{custom, at})
					}
				}
				for _, v := range statementHeadValues(st) {
					walkValue(v, at)
				}
			}
			head(st)
			if tr, ok := st.(*statements.TryCatchStatement); ok {
				for n, ex := range tr.Exception {
					if ex != nil && n < len(tr.CatchBodies) {
						handlers = append(handlers, catchEntry{&tr.Exception[n], &tr.CatchBodies[n], at})
					}
				}
			}
			for _, child := range childStatementLists(st) {
				visit(child, at)
			}
		}
	}
	visit(root, declarationPoint{})
	if len(order) == 0 {
		return
	}
	flow := newAssignmentFlow(order)
	flow.shared = shared
	// Resolve hidden captures once, after every identity is available. They
	// affect both the declaration's lexical scope and the flow at the read.
	for _, site := range opaqueSites {
		for _, i := range flow.opaqueIndices(site.leaf) {
			local := order[i]
			local.at = local.at.common(site.at, true)
			local.last = local.last.common(site.at, false)
		}
	}
	for n, handler := range handlers {
		ex := *handler.slot
		local := locals[ex.Id]
		if local == nil {
			continue
		}
		body := blockOf[handler.body]
		owner := local.at.block
		for owner != nil && owner != body {
			owner = owner.parent.block
		}
		if owner == body {
			bound[ex.Id] = true
			continue
		}
		// A catch formal ends at the closing brace. Preserve its value with a
		// real entry copy when the original JVM local survives the handler.
		caught := values.NewJavaRef(utils.NewRootVariableId(), nil, ex.Type().Copy())
		caught.Id.SetName(fmt.Sprintf("caught%d", n))
		*handler.slot = caught
		copy := statements.NewAssignStatementPreserveSourceType(ex, caught, false)
		body.before[0] = append(body.before[0], copy)
		flow.catchStores[caught] = flow.index[ex.Id]
		local.embedded = true
		local.at = local.at.common(handler.at, true)
		local.last = local.last.common(handler.at, false)
	}
	unassignedReads := flow.analyze(*root)
	reassigned := flow.reassigned
	for index, local := range order {
		ref := local.ref
		if local.conflicting || len(local.stores) == 0 && !local.embedded {
			continue
		}
		if bound[ref.Id] {
			for _, occ := range local.stores {
				occ.store.IsFirst = false
			}
			continue
		}
		if firstName >= 0 && (ref.Id.Name == "" || generatedLocalNameRe.MatchString(ref.Id.Name)) {
			ref.Id.SetName(fmt.Sprintf("var%d", firstName))
			firstName++
		}
		at := local.at
		needDefault := false
		for _, site := range dispatchers {
			loop := (*site.block.body)[site.index].(*statements.DoWhileStatement)
			if at.common(site, true) == site && flow.dispatchReads[loop].has(index) {
				at = site
				needDefault = true
			}
		}
		var binder *statements.AssignStatement
		st := (*at.block.body)[at.index]
		first, _ := unwrapAssignStatement(st)
		if loop, ok := st.(*statements.ForStatement); ok && local.at == local.last {
			first, _ = unwrapAssignStatement(loop.InitVar)
		}
		for _, occ := range local.stores {
			as := occ.store
			if binder == nil && occ.point == at && as == first && !valueReferencesIdentity(as.JavaValue, ref.Id) {
				binder = as
				as.IsFirst = !as.IsDeclare
			} else if as.IsDeclare && as.JavaValue == nil {
				occ.point.block.remove[occ.point.index] = true
			} else {
				as.IsFirst = false
				as.IsDeclare = false
				as.Final = false
			}
		}
		if ctx != nil {
			if ref.SolvedWebIdentity == nil && ref.WebDeclType == nil {
				local.inferSyntheticType(*root, ctx)
			} else if ref.IsStackMergePhi() {
				local.refineTypeFromUses(*root, ctx)
			}
		}
		if binder != nil && (len(local.stores) > 1 && !binder.IsDeclare ||
			(local.embedded || len(local.stores) > 1) && reassigned.has(index)) {
			binder.Final = false
		}
		if (binder == nil || binder.IsDeclare && binder.JavaValue == nil) && ref.Type() != nil {
			decl := statements.NewDeclareStatement(ref)
			if needDefault || unassignedReads.has(index) {
				decl = statements.NewAssignStatement(ref, defaultInitializerForType(ref.Type()), true)
			}
			if binder == nil {
				at.block.before[at.index] = append(at.block.before[at.index], decl)
			} else if decl.JavaValue != nil {
				binder.IsFirst, binder.IsDeclare, binder.Final = true, false, false
				binder.JavaValue = decl.JavaValue
			}
		}
	}
	for _, block := range blocks {
		if len(block.before) == 0 && len(block.remove) == 0 {
			continue
		}
		var placed []statements.Statement
		for i, st := range *block.body {
			placed = append(placed, block.before[i]...)
			if !block.remove[i] {
				placed = append(placed, st)
			}
		}
		placed = append(placed, block.before[len(*block.body)]...)
		*block.body = placed
	}
}

func (local *localDeclaration) inferSyntheticType(sts []statements.Statement, ctx *class_context.ClassContext) {
	ref := local.ref
	if ref.Type() == nil || ref.Type().IsArray() || isPrimitiveType(ref.Type()) {
		return
	}
	var candidate types.JavaType
	for _, occ := range local.stores {
		v := occ.store.JavaValue
		if v == nil || values.IsNullLiteral(v) || v == values.JavaNull {
			continue
		}
		t := v.Type()
		if t == nil || t.IsArray() || isPrimitiveType(t) {
			return
		}
		if candidate == nil {
			candidate = t
		} else {
			candidate = types.BridgedCommonSuperType(candidate, t, ctx.SiblingSuperTypes)
			if candidate == nil {
				return
			}
		}
	}
	uses := collectRefUses(sts, ref, ctx)
	if candidate != nil && !typeFQNEquals(candidate, ref.Type()) && candidateAcceptedByUses(candidate, uses, ctx.SiblingSuperTypes) {
		ref.ResetVarType(candidate.Copy())
		return
	}
	local.refineTypeFromUsesWithList(uses, ctx)
}

func (local *localDeclaration) refineTypeFromUses(sts []statements.Statement, ctx *class_context.ClassContext) {
	ref := local.ref
	if ref == nil || ref.Type() == nil || ref.Type().IsArray() || isPrimitiveType(ref.Type()) {
		return
	}
	if _, parameterized := types.AsParameterizedType(ref.Type()); parameterized {
		return
	}
	if _, isTV := types.TypeVariableName(ref.Type()); isTV {
		return
	}
	uses := collectRefUses(sts, ref, ctx)
	local.refineTypeFromUsesWithList(uses, ctx)
}

func (local *localDeclaration) refineTypeFromUsesWithList(uses []refUse, ctx *class_context.ClassContext) {
	ref := local.ref
	if ref == nil || ref.Type() == nil || candidateAcceptedByUses(ref.Type(), uses, ctx.SiblingSuperTypes) {
		return
	}
	for _, use := range uses {
		if use.expected == nil || use.expected.IsArray() || isPrimitiveType(use.expected) {
			continue
		}
		if !storesAcceptedByType(local.stores, use.expected, ctx.SiblingSuperTypes) {
			continue
		}
		if candidateAcceptedByUses(use.expected, uses, ctx.SiblingSuperTypes) {
			ref.ResetVarType(use.expected.Copy())
			return
		}
	}
}

func storesAcceptedByType(stores []localOccurrence, target types.JavaType, provider types.SuperTypeProvider) bool {
	hasNonNull := false
	for _, occ := range stores {
		v := occ.store.JavaValue
		if v == nil || values.IsNullLiteral(v) || v == values.JavaNull {
			continue
		}
		t := v.Type()
		if t == nil || t.IsArray() || isPrimitiveType(t) {
			return false
		}
		if !typeAcceptsValueWithProvider(t, target, provider) {
			return false
		}
		hasNonNull = true
	}
	return hasNonNull
}

func candidateAcceptedByUses(candidate types.JavaType, uses []refUse, provider types.SuperTypeProvider) bool {
	if candidate == nil {
		return false
	}
	objectType := types.NewJavaClass("java.lang.Object")
	numberType := types.NewJavaClass("java.lang.Number")
	for _, use := range uses {
		switch use.kind {
		case refUseWrite, refUseInstanceOf, refUseCast, refUseMonitor, refUseStringConcat:
			// No member surface required.
		case refUseAssignmentValue, refUseCallArgument, refUseReturn, refUseNewArrayElement:
			if !typeAcceptsValueWithProvider(candidate, use.expected, provider) {
				return false
			}
		case refUseEquality:
			if use.expected != nil && isPrimitiveType(use.expected) {
				return false
			}
		case refUseCallReceiver:
			switch {
			case typeFQNEquals(candidate, objectType):
				if !callReceiverObjectSafe(use.owner, use.member) {
					return false
				}
			case typeFQNEquals(candidate, numberType):
				if !callReceiverNumberSafe(use.owner, use.member) {
					return false
				}
			default:
				// A non-Object/Number receiver needs its exact member surface; the
				// old declaration may have been the only proof for that member.
				return false
			}
		default:
			// Field/array receivers, array length, switch selectors, throw,
			// numeric comparisons, ternary arms, lambda captures and opaque
			// values all require a more specific source shape.
			return false
		}
	}
	return true
}
