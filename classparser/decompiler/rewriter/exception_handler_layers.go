package rewriter

import (
	"slices"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// The exception table identifies entries. Only a decoded nonthrowing discard
// or reference store with a real fall-through instruction can bridge a gap.
func (m *RewriteManager) SetHandlerEntryInstructions(g *core.SemanticCFG) {
	m.handlerEntryNext = nil
	if len(m.originalHandlers) == 0 || g == nil || g.Err != nil {
		return
	}
	entries := make(map[int]bool, len(m.originalHandlers))
	for _, row := range m.originalHandlers {
		entries[int(row.HandlerPc)] = true
	}
	for i, op := range g.Nodes {
		if i+1 == len(g.Nodes) || op == nil || op.Instr == nil || op.IsCustom || !entries[int(op.CurrentOffset)] {
			continue
		}
		pc := int(op.CurrentOffset)
		size := 1
		switch op.Instr.OpCode {
		case core.OP_ASTORE:
			size = 2
			if op.IsWide {
				size = 4
			}
		case core.OP_ASTORE_0, core.OP_ASTORE_1, core.OP_ASTORE_2, core.OP_ASTORE_3, core.OP_POP:
		default:
			continue
		}
		if next := g.Nodes[i+1]; next != nil && next.Instr != nil && !next.IsCustom && int(next.CurrentOffset) == pc+size {
			if m.handlerEntryNext == nil {
				m.handlerEntryNext = map[int]int{}
			}
			m.handlerEntryNext[pc] = pc + size
		}
	}
}

// Group outer exception-table rows by their covered effects and preserve
// the priority and caught-value bindings of the inner handlers.
func restoreExceptionHandlerLayers(tr *statements.TryCatchStatement) (*statements.TryCatchStatement, bool) {
	return restoreHandlerLayers(tr, nil)
}

func restoreHandlerLayers(tr *statements.TryCatchStatement, entryNext map[int]int) (*statements.TryCatchStatement, bool) {
	if tr == nil || len(tr.Exception) < 2 || len(tr.Exception) > 16 || len(tr.Exception) != len(tr.CatchBodies) || len(tr.Exception) != len(tr.Handlers) {
		return nil, false
	}
	for split := 1; split < len(tr.Handlers); split++ {
		ranges, valid := canonicalHandlerRanges(tr.Handlers[split].ProtectedRanges)
		if !valid {
			continue
		}
		covered := func(pc int) bool { return finallyContains(ranges, pc) }
		matched := true
		for _, outer := range tr.Handlers[split:] {
			other, ok := canonicalHandlerRanges(outer.ProtectedRanges)
			if !ok || !slices.Equal(ranges, other) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		for _, inner := range tr.Handlers[:split] {
			next, inert := entryNext[inner.EntryPC]
			skipEntry := !covered(inner.EntryPC) && inert && covered(next)
			if !covered(inner.EntryPC) && !skipEntry || len(inner.ProtectedRanges) == 0 {
				matched = false
				break
			}
			for _, interval := range inner.ProtectedRanges {
				if skipEntry && interval[0] == inner.EntryPC && interval[1] >= next {
					interval[0] = next
					if interval[0] == interval[1] {
						continue
					}
				}
				if !handlerIntervalCovered(ranges, interval) {
					matched = false
					break
				}
			}
		}
		if !matched {
			continue
		}
		proof := handlerLayerProof{remaining: 512, active: map[statements.Statement]bool{}}
		if !proof.block(tr.TryBody, covered, 0) {
			continue
		}
		for _, body := range tr.CatchBodies[:split] {
			if !proof.block(body, covered, 0) {
				matched = false
				break
			}
		}
		// Java sibling handlers do not catch one another. The proposed outer
		// layer must therefore not erase a raw protection edge between their
		// throwing effects; catch-entry ASTORE self-coverage alone is inert.
		for _, body := range tr.CatchBodies[split:] {
			if !proof.block(body, func(pc int) bool { return !covered(pc) }, 0) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		inner := *tr
		inner.Exception = slices.Clone(tr.Exception[:split])
		inner.CatchBodies = slices.Clone(tr.CatchBodies[:split])
		inner.Handlers = slices.Clone(tr.Handlers[:split])
		// Every recursive prefix has fewer handlers (at most sixteen), so
		// repeated enclosing layers terminate without revisiting a raw tree.
		if nested, ok := restoreHandlerLayers(&inner, entryNext); ok {
			inner = *nested
		}
		outer := *tr
		outer.TryBody = []statements.Statement{&inner}
		outer.Exception = slices.Clone(tr.Exception[split:])
		outer.CatchBodies = slices.Clone(tr.CatchBodies[split:])
		outer.Handlers = slices.Clone(tr.Handlers[split:])
		return &outer, true
	}
	return nil, false
}

func canonicalHandlerRanges(input [][2]int) ([][2]int, bool) {
	if len(input) == 0 || len(input) > 512 {
		return nil, false
	}
	ranges := slices.Clone(input)
	for _, interval := range ranges {
		if interval[0] < 0 || interval[0] >= interval[1] || interval[1] > 65535 {
			return nil, false
		}
	}
	slices.SortFunc(ranges, func(a, b [2]int) int {
		if a[0] != b[0] {
			return a[0] - b[0]
		}
		return a[1] - b[1]
	})
	result := ranges[:0]
	for _, interval := range ranges {
		if len(result) > 0 && interval[0] <= result[len(result)-1][1] {
			if interval[1] > result[len(result)-1][1] {
				result[len(result)-1][1] = interval[1]
			}
		} else {
			result = append(result, interval)
		}
	}
	return result, true
}

func handlerIntervalCovered(ranges [][2]int, interval [2]int) bool {
	if interval[0] < 0 || interval[0] >= interval[1] {
		return false
	}
	for _, outer := range ranges {
		if outer[0] <= interval[0] && interval[1] <= outer[1] {
			return true
		}
	}
	return false
}

type handlerLayerProof struct {
	remaining int
	active    map[statements.Statement]bool
	// A boundary proof must inspect every nested effect and original handler
	// range, even when a nested Throwable catch swallows its own failures.
	// Propagation-only queries leave this nil and retain that narrower shortcut.
	strictRanges func([][2]int) bool
	// Ordinary exception-domain queries do not admit control transfers.
	// A caller with a separate CFG target certificate may validate one exact
	// sealed leaf; no string spelling or public Name grants this permission.
	transfer   func(*statements.CustomStatement) bool
	loopDepth  int
	loopLabels map[string]int
}

func (p *handlerLayerProof) block(body []statements.Statement, covered func(int) bool, depth int) bool {
	if depth > 24 {
		return false
	}
	for _, statement := range body {
		p.remaining--
		if statement == nil || p.remaining < 0 || p.active[statement] {
			return false
		}
		p.active[statement] = true
		ok := p.statement(statement, covered, depth)
		delete(p.active, statement)
		if !ok {
			return false
		}
	}
	return true
}

func (p *handlerLayerProof) statement(statement statements.Statement, covered func(int) bool, depth int) bool {
	switch x := statement.(type) {
	case *statements.ReturnStatement:
		return x != nil && (x.JavaValue == nil || finallyCoveredValue(x.JavaValue, covered))
	case *statements.AssignStatement:
		if x == nil {
			return false
		}
		if local, ok := x.LeftValue.(*values.JavaRef); ok && x.ArrayMember == nil {
			return finallyPureLocal(local) && (x.JavaValue == nil || finallyCoveredValue(x.JavaValue, covered))
		}
		return finallyCoveredAssignment(x, covered)
	case *statements.SourceAssertionStatement:
		condition, call, pc, known := x.SourceAssertionProtocol()
		return known && covered(pc) && finallyCoveredValue(condition, covered) && finallyCoveredValue(call, covered)
	case *statements.ExpressionStatement:
		return x != nil && finallyCoveredValue(x.Expression, covered)
	case *statements.IfStatement:
		return x != nil && finallyCoveredValue(x.Condition, covered) && p.block(x.IfBody, covered, depth+1) && p.block(x.ElseBody, covered, depth+1)
	case *statements.WhileStatement:
		if p.strictRanges == nil || x == nil || !finallyCoveredValue(x.ConditionValue, covered) {
			return false
		}
		p.loopDepth++
		ok := p.block(x.Body, covered, depth+1)
		p.loopDepth--
		return ok
	case *statements.DoWhileStatement:
		if p.strictRanges == nil || x == nil || !finallyCoveredValue(x.ConditionValue, covered) {
			return false
		}
		p.loopDepth++
		if x.Label != "" {
			if p.loopLabels == nil {
				p.loopLabels = map[string]int{}
			}
			p.loopLabels[x.Label]++
		}
		ok := p.block(x.Body, covered, depth+1)
		if x.Label != "" {
			p.loopLabels[x.Label]--
		}
		p.loopDepth--
		return ok
	case *statements.ForStatement:
		if p.strictRanges == nil || x == nil || x.Condition == nil || !finallyCoveredValue(x.Condition.Condition, covered) {
			return false
		}
		if x.InitVar != nil && !p.block([]statements.Statement{x.InitVar}, covered, depth+1) {
			return false
		}
		if x.EndExp != nil && !p.block([]statements.Statement{x.EndExp}, covered, depth+1) {
			return false
		}
		p.loopDepth++
		ok := p.block(x.SubStatements, covered, depth+1)
		p.loopDepth--
		return ok
	case *statements.TryCatchStatement:
		if x == nil || len(x.Exception) == 0 || len(x.Exception) != len(x.CatchBodies) || len(x.Exception) != len(x.Handlers) {
			return false
		}
		if p.strictRanges != nil {
			for _, initializer := range x.EntryInitializers {
				if !p.block([]statements.Statement{initializer}, covered, depth+1) {
					return false
				}
			}
			for _, handler := range x.Handlers {
				if !covered(handler.EntryPC) || !p.strictRanges(handler.ProtectedRanges) {
					return false
				}
			}
		}
		// An internally handled cleanup call cannot propagate to this added
		// outer layer. Require a real Throwable handler protecting every effect
		// and a non-throwing handler body, rather than assuming a printed try is
		// safe. This also preserves cleanup side effects and first-error aliases.
		if p.strictRanges == nil && len(x.Exception) == 1 && x.Exception[0] != nil && x.Exception[0].Type() != nil {
			name := x.Exception[0].Type().String(&class_context.ClassContext{})
			if name == "Throwable" || name == "java.lang.Throwable" {
				rows, valid := canonicalHandlerRanges(x.Handlers[0].ProtectedRanges)
				if valid && p.block(x.CatchBodies[0], func(int) bool { return false }, depth+1) && p.block(x.TryBody, func(pc int) bool { return finallyContains(rows, pc) }, depth+1) {
					return true
				}
			}
		}
		if !p.block(x.TryBody, covered, depth+1) {
			return false
		}
		for _, handler := range x.CatchBodies {
			if !p.block(handler, covered, depth+1) {
				return false
			}
		}
		return true
	case *statements.CustomStatement:
		if x == nil {
			return false
		}
		if assign, ok := x.SourceAssignmentForward(); ok {
			return p.statement(assign, covered, depth+1)
		}
		if x.HasSourceTransfer() {
			if p.transfer != nil && x.SourceTransferOnly() && p.transfer(x) {
				return true
			}
			if p.strictRanges != nil {
				_, label, known := x.SourceTransferProtocol()
				return known && ((label == "" && p.loopDepth > 0) || (label != "" && p.loopLabels[label] > 0))
			}
			return false
		}
		if x.Name == "end" && x.ThrownValue == nil {
			return true
		}
		return x.ThrownValue != nil && x.HasOriginPC && covered(x.OriginPC) && finallyCoveredValue(x.ThrownValue, covered)
	case *statements.MiddleStatement:
		return x != nil && x.Flag == "end" && x.Data == nil
	case *statements.SourceAnchorStatement:
		return x != nil
	}
	return false
}

// restoreInvertedOuterTry corrects inverted nesting produced when a bytecode
// compiler (such as DEX/D8) drops a shadowed outer catch entry from an inner
// try block:
//
//	original bytecode:
//	  row 1: [A_start, A_end) -> H1 (catches E1)
//	  row 2: [B_start, H1_end) -> H2 (catches E2, where E2 <: E1, protecting both B and H1)
//
// Because row 2 starts after row 1's try range, CFG structuring wraps
// `try { B } catch (E2) { H2 }` inside row 1's `try { A; ... } catch (E1) { H1 }`,
// leaving H1 unprotected by H2. When every outer handler E2 is shadowed by an
// inner handler E1, every H1 catch body terminates without falling through into
// B, and H1's throwing effects lie strictly inside row 2's protected range,
// inverting the nesting back to `try { try { A } catch (E1) { H1 } B } catch (E2) { H2 }`
// restores exact JVM exception-table semantics.
func restoreInvertedOuterTry(outer *statements.TryCatchStatement, entryNext map[int]int) (*statements.TryCatchStatement, bool) {
	if outer == nil || len(outer.TryBody) < 2 || len(outer.EntryInitializers) != 0 ||
		len(outer.Handlers) == 0 || len(outer.Handlers) > 16 ||
		len(outer.Exception) != len(outer.Handlers) || len(outer.CatchBodies) != len(outer.Handlers) {
		return nil, false
	}
	// Locate the trailing nested TryCatchStatement, skipping trailing inert markers.
	lastIdx := len(outer.TryBody) - 1
	for lastIdx > 0 {
		switch st := outer.TryBody[lastIdx].(type) {
		case *statements.MiddleStatement:
			if st != nil && st.Flag == "end" && st.Data == nil {
				lastIdx--
				continue
			}
		case *statements.SourceAnchorStatement:
			if st != nil {
				lastIdx--
				continue
			}
		}
		break
	}
	if lastIdx <= 0 {
		return nil, false
	}
	nested, ok := outer.TryBody[lastIdx].(*statements.TryCatchStatement)
	if !ok || nested == nil || len(nested.EntryInitializers) != 0 ||
		len(nested.Handlers) == 0 || len(nested.Handlers) > 16 ||
		len(nested.Exception) != len(nested.Handlers) || len(nested.CatchBodies) != len(nested.Handlers) {
		return nil, false
	}
	prefix := outer.TryBody[:lastIdx]

	outerRanges, ok := uniformCanonicalHandlerRanges(outer.Handlers)
	if !ok {
		return nil, false
	}
	nestedRanges, ok := uniformCanonicalHandlerRanges(nested.Handlers)
	if !ok {
		return nil, false
	}
	if rangesOverlap(outerRanges, nestedRanges) {
		return nil, false
	}
	// Every handler in `nested` must be shadowed by at least one handler in `outer`
	// so placing `prefix` inside `nested` cannot catch any new exception from `prefix`.
	if !handlersShadowAll(outer.Handlers, outer.Exception, nested.Handlers, nested.Exception) {
		return nil, false
	}
	inOuter := func(pc int) bool { return finallyContains(outerRanges, pc) }
	inNested := func(pc int) bool { return finallyContains(nestedRanges, pc) }
	outsideBoth := func(pc int) bool { return !inOuter(pc) && !inNested(pc) }

	// Every handler entry of `outer` must lie inside `nestedRanges` (allowing the
	// standard inert handler-entry ASTORE/POP bridge).
	for _, oh := range outer.Handlers {
		next, inert := entryNext[oh.EntryPC]
		skipEntry := !inNested(oh.EntryPC) && inert && inNested(next)
		if !inNested(oh.EntryPC) && !skipEntry {
			return nil, false
		}
	}
	// Prefix throwing effects must lie inside outerRanges.
	prefixProof := handlerLayerProof{remaining: 512, active: map[statements.Statement]bool{}}
	if !prefixProof.block(prefix, inOuter, 0) {
		return nil, false
	}
	// Every outer catch body must terminate (so it cannot fall through into
	// nested.TryBody after inversion), its throwing effects must lie strictly
	// inside nestedRanges, and at least one catch body must actually contain a
	// throwing effect protected by nestedRanges.
	hasProtectedCatchEffect := false
	for _, body := range outer.CatchBodies {
		if !catchBodyAlwaysTerminates(body, 0) {
			return nil, false
		}
		catchProof := handlerLayerProof{remaining: 512, active: map[statements.Statement]bool{}}
		if !catchProof.block(body, inNested, 0) {
			return nil, false
		}
		if !hasProtectedCatchEffect {
			inertProof := handlerLayerProof{remaining: 512, active: map[statements.Statement]bool{}}
			if !inertProof.block(body, func(int) bool { return false }, 0) {
				hasProtectedCatchEffect = true
			}
		}
	}
	if !hasProtectedCatchEffect {
		return nil, false
	}
	// nested.TryBody throwing effects must lie inside nestedRanges, and
	// nested.CatchBodies throwing effects must lie outside both ranges.
	nestedTryProof := handlerLayerProof{remaining: 512, active: map[statements.Statement]bool{}}
	if !nestedTryProof.block(nested.TryBody, inNested, 0) {
		return nil, false
	}
	for _, body := range nested.CatchBodies {
		nestedCatchProof := handlerLayerProof{remaining: 512, active: map[statements.Statement]bool{}}
		if !nestedCatchProof.block(body, outsideBoth, 0) {
			return nil, false
		}
	}

	inner := *outer
	inner.TryBody = slices.Clone(prefix)
	inner.Exception = slices.Clone(outer.Exception)
	inner.CatchBodies = slices.Clone(outer.CatchBodies)
	inner.Handlers = slices.Clone(outer.Handlers)

	inverted := *nested
	inverted.TryBody = make([]statements.Statement, 0, 1+len(nested.TryBody))
	inverted.TryBody = append(inverted.TryBody, &inner)
	inverted.TryBody = append(inverted.TryBody, nested.TryBody...)
	if further, ok := restoreInvertedOuterTry(&inverted, entryNext); ok {
		return further, true
	}
	return &inverted, true
}

func uniformCanonicalHandlerRanges(handlers []statements.CatchHandler) ([][2]int, bool) {
	if len(handlers) == 0 {
		return nil, false
	}
	first, ok := canonicalHandlerRanges(handlers[0].ProtectedRanges)
	if !ok {
		return nil, false
	}
	for _, h := range handlers[1:] {
		other, ok := canonicalHandlerRanges(h.ProtectedRanges)
		if !ok || !slices.Equal(first, other) {
			return nil, false
		}
	}
	return first, true
}

func rangesOverlap(a, b [][2]int) bool {
	for _, ra := range a {
		for _, rb := range b {
			if ra[0] < rb[1] && rb[0] < ra[1] {
				return true
			}
		}
	}
	return false
}

func catchRefTypeNames(ref *values.JavaRef) ([]string, bool) {
	if ref == nil || ref.Type() == nil {
		return nil, false
	}
	var collect func(types.JavaType) ([]string, bool)
	collect = func(t types.JavaType) ([]string, bool) {
		if t == nil {
			return nil, false
		}
		if u, ok := t.(*types.JavaMultiCatchType); ok {
			var out []string
			for _, alt := range u.Types {
				part, ok := collect(alt)
				if !ok {
					return nil, false
				}
				out = append(out, part...)
			}
			return out, len(out) > 0
		}
		if raw := t.RawType(); raw != nil {
			if u, ok := raw.(*types.JavaMultiCatchType); ok {
				return collect(u)
			}
		}
		name, ok := types.RawClassFQN(t)
		if !ok || name == "" {
			return nil, false
		}
		return []string{name}, true
	}
	return collect(ref.Type())
}

func handlersShadowAll(innerHandlers []statements.CatchHandler, innerRefs []*values.JavaRef, outerHandlers []statements.CatchHandler, outerRefs []*values.JavaRef) bool {
	var innerCovered []string
	innerCatchAll := false
	for i, h := range innerHandlers {
		if h.CatchAll {
			innerCatchAll = true
			continue
		}
		names, ok := catchRefTypeNames(innerRefs[i])
		if !ok {
			return false
		}
		for _, n := range names {
			if n == "java.lang.Throwable" {
				innerCatchAll = true
			}
			innerCovered = append(innerCovered, n)
		}
	}
	if innerCatchAll {
		return true
	}
	for j, oh := range outerHandlers {
		if oh.CatchAll {
			return false
		}
		names, ok := catchRefTypeNames(outerRefs[j])
		if !ok {
			return false
		}
		for _, outerType := range names {
			shadowed := false
			for _, innerType := range innerCovered {
				if outerType == innerType || types.IsReferenceSubtypeBridged(outerType, innerType, nil) {
					shadowed = true
					break
				}
			}
			if !shadowed {
				return false
			}
		}
	}
	return true
}

func catchBodyAlwaysTerminates(body []statements.Statement, depth int) bool {
	if depth > 16 || len(body) == 0 {
		return false
	}
	for i := len(body) - 1; i >= 0; i-- {
		st := body[i]
		switch x := st.(type) {
		case *statements.MiddleStatement:
			if x != nil && x.Flag == "end" && x.Data == nil {
				continue
			}
			return false
		case *statements.SourceAnchorStatement:
			if x != nil {
				continue
			}
			return false
		case *statements.ReturnStatement:
			return x != nil
		case *statements.CustomStatement:
			if x == nil {
				return false
			}
			if x.Name == "end" && x.ThrownValue == nil {
				continue
			}
			return x.ThrownValue != nil && x.HasOriginPC && x.LoopTransferKind == ""
		case *statements.IfStatement:
			if x == nil || len(x.ElseBody) == 0 {
				return false
			}
			return catchBodyAlwaysTerminates(x.IfBody, depth+1) && catchBodyAlwaysTerminates(x.ElseBody, depth+1)
		case *statements.TryCatchStatement:
			if x == nil || len(x.CatchBodies) == 0 {
				return false
			}
			if !catchBodyAlwaysTerminates(x.TryBody, depth+1) {
				return false
			}
			for _, cb := range x.CatchBodies {
				if !catchBodyAlwaysTerminates(cb, depth+1) {
					return false
				}
			}
			return true
		default:
			return false
		}
	}
	return false
}
