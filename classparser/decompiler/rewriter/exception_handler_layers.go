package rewriter

import (
	"slices"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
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
		if p.strictRanges != nil {
			if assign, ok := x.SourceAssignmentForward(); ok {
				return p.statement(assign, covered, depth+1)
			}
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
	}
	return false
}
