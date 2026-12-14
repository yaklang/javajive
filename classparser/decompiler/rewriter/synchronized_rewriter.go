package rewriter

import (
	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"golang.org/x/exp/slices"
)

// removeSunkMonitorExit removes the normal monitor exit from the protected try body, including nested try bodies.
func removeSunkMonitorExit(sts []statements.Statement) ([]statements.Statement, bool) {
	for i := 0; i < len(sts); i++ {
		if mv, ok := sts[i].(*statements.MiddleStatement); ok && mv.Flag == "monitor_exit" {
			out := append(append([]statements.Statement{}, sts[:i]...), sts[i+1:]...)
			return out, true
		}
		if tc, ok := sts[i].(*statements.TryCatchStatement); ok {
			if nb, done := removeSunkMonitorExit(tc.TryBody); done {
				tc.TryBody = nb
				return sts, true
			}
		}
	}
	return sts, false
}

func SynchronizeRewriter(manager *RewriteManager, node *core.Node) error {
	entry := node.Statement.(*statements.MiddleStatement)
	// Find the TryCatchStatement following the monitor_enter. In rare cases the
	// monitor_enter may have multiple Next nodes (from CFG restructuring); search
	// all of them for a try-catch node.
	var tryNode *core.Node
	var trySt *statements.TryCatchStatement
	var leadingSts []statements.Statement
	for _, n := range node.Next {
		if tc, ok := n.Statement.(*statements.TryCatchStatement); ok {
			trySt = tc
			tryNode = n
			break
		}
	}
	if trySt == nil {
		leadingSts, tryNode, trySt = collectLeadingTryForMonitor(node)
	}
	if trySt == nil {
		return nil
	}
	val := entry.Data.(values.JavaValue)
	currentNode := tryNode
	var bodySts, otherBody []statements.Statement
	var sourcePrefix []statements.Statement
	foundTop := false
	certified := false
	if len(leadingSts) == 0 {
		if _, owner, known := entry.OriginalMonitor(); known && originalMonitorHandlerClosed(trySt, owner) {
			var valid bool
			bodySts, otherBody, valid = originalMonitorSourceBody(trySt.TryBody, owner)
			if valid {
				foundTop = true
				certified = true
			} else if prefix, held, tail, closed := originalMonitorSingleContinuation(trySt, owner); closed {
				sourcePrefix, bodySts, otherBody = prefix, held, tail
				foundTop, certified = true, true
			} else if prefix, held, tail, closed := originalMonitorContinuations(trySt, owner); closed {
				sourcePrefix, bodySts, otherBody = prefix, held, tail
				foundTop, certified = true, true
			}
		}
	}
	for i := 0; !foundTop && i < len(trySt.TryBody); i++ {
		if v, ok := trySt.TryBody[i].(*statements.MiddleStatement); ok && v.Flag == "monitor_exit" {
			bodySts = trySt.TryBody[:i]
			otherBody = trySt.TryBody[i+1:]
			foundTop = true
			break
		}
	}
	if !foundTop {
		// The normal exits of a waiting loop can each release the same
		// monitor. Prove every break/return releases it; then the loop's
		// continuation belongs outside the synchronized block.
		for i, st := range trySt.TryBody {
			_, owner, known := entry.OriginalMonitor()
			if !known {
				owner = -1
			}
			rewritten, releases, falls, ok := stripMonitorContainer(st, nil, owner, 0)
			if !ok || falls || releases == 0 {
				continue
			}
			bodySts = append(append([]statements.Statement{}, trySt.TryBody[:i]...), rewritten)
			otherBody = trySt.TryBody[i+1:]
			foundTop = true
			break
		}
	}
	if !foundTop {
		// monitor_exit was sunk into a nested try body (synchronized body is itself a try/catch).
		// Strip it in place and keep the entire TryBody as the synchronized body; there is no
		// post-synchronized continuation to hoist out in this shape.
		if nb, done := removeSunkMonitorExit(trySt.TryBody); done {
			bodySts = nb
			otherBody = nil
			foundTop = true
		}
	}
	if !foundTop {
		// Some bytecode compilers close the synthetic catch-all range right before
		// a trailing non-throwing register copy + monitorexit. When no normal
		// release sat inside TryBody, absorb a single-predecessor linear chain
		// directly after tryNode up to the matching monitor_exit.
		_, owner, hasOwner := entry.OriginalMonitor()
		if trailing, exitNode, ok := collectTrailingMonitorExit(currentNode, owner, hasOwner); ok {
			bodySts = append(append([]statements.Statement{}, trySt.TryBody...), trailing...)
			otherBody = nil
			currentNode = exitNode
			foundTop = true
		}
	}
	if !foundTop {
		// Throw-only (or otherwise non-completing) synchronized bodies have no normal-path
		// monitorexit; javac puts the only monitorexit in the synthetic catch-all.
		bodySts = trySt.TryBody
	}
	if len(leadingSts) > 0 {
		bodySts = append(append([]statements.Statement(nil), leadingSts...), bodySts...)
	}
	next := slices.Clone(currentNode.Next)
	source := slices.Clone(node.Source)
	if _, owner, known := entry.OriginalMonitor(); certified && known {
		bodySts = normalizeOriginalMonitorHandlers(bodySts, owner, trySt.Handlers[0].ProtectedRanges)
	}
	synchronizedSource := statements.NewSynchronizedStatement(val, bodySts)
	if certified {
		synchronizedSource = statements.NewSynchronizedStatementFromMonitor(entry, bodySts)
	}
	synNode := manager.NewNode(synchronizedSource)
	headNode := synNode
	for i := len(sourcePrefix) - 1; i >= 0; i-- {
		declaration := manager.NewNode(sourcePrefix[i])
		declaration.AddNext(headNode)
		headNode = declaration
	}
	currentN := synNode
	for _, statement := range otherBody {
		n := manager.NewNode(statement)
		currentN.AddNext(n)
		currentN = n
	}
	nextNode := currentN
	for _, n := range next {
		n.RemoveSource(currentNode)
	}
	for _, n := range next {
		n.AddSource(nextNode)
	}
	for _, n := range source {
		n.ReplaceNext(node, headNode)
	}
	return nil
}

// A release must leave the outer container. A break of a nested block or a
// continue of any enclosed loop still holds the monitor.
type monitorExitScope struct {
	parent                  *monitorExitScope
	label                   string
	loop, breaks, continues bool
}

func stripMonitorContainer(st statements.Statement, parent *monitorExitScope, owner, depth int) (statements.Statement, int, bool, bool) {
	scope := &monitorExitScope{parent: parent}
	var body []statements.Statement
	var cond values.JavaValue
	var post bool
	switch x := st.(type) {
	case *statements.DoWhileStatement:
		scope.loop, scope.label, body, cond, post = true, x.Label, x.Body, x.ConditionValue, true
		if cond == nil {
			return nil, 0, false, false
		}
	case *statements.WhileStatement:
		scope.loop, body, cond = true, x.Body, x.ConditionValue
		if cond == nil {
			return nil, 0, false, false
		}
	case *statements.ForStatement:
		scope.loop, body = true, x.SubStatements
		if x.Condition != nil {
			cond = x.Condition.Condition
		}
	case *statements.LabeledBlockStatement:
		scope.label, body = x.Label, x.Body
	default:
		return nil, 0, false, false
	}
	body, count, falls, ok := scope.stripReleasedLoopExits(body, false, owner, depth+1)
	if !ok {
		return nil, 0, false, false
	}
	if scope.loop {
		falls = cond != nil && !isUnconditionalMonitorCondition(cond) && (!post || falls || scope.continues)
	}
	// A proved outer break already released. An inner break resumes held.
	falls = falls || (parent != nil && scope.breaks)
	switch x := st.(type) {
	case *statements.DoWhileStatement:
		clone := *x
		clone.Body = body
		st = &clone
	case *statements.WhileStatement:
		clone := *x
		clone.Body = body
		st = &clone
	case *statements.ForStatement:
		clone := *x
		clone.SubStatements = body
		st = &clone
	case *statements.LabeledBlockStatement:
		clone := *x
		clone.Body = body
		st = &clone
	}
	return st, count, falls, true
}

func stripReleasedLoopExits(body []statements.Statement, released bool, depth int) ([]statements.Statement, int, bool) {
	scope := monitorExitScope{loop: true}
	out, count, _, ok := scope.stripReleasedLoopExits(body, released, -1, depth)
	return out, count, ok
}

func (scope *monitorExitScope) stripReleasedLoopExits(body []statements.Statement, released bool, owner, depth int) ([]statements.Statement, int, bool, bool) {
	if depth > 32 || len(body) > 256 {
		return nil, 0, false, false
	}
	out := make([]statements.Statement, 0, len(body))
	count, falls := 0, true
	for _, st := range body {
		if !falls {
			return nil, 0, false, false
		}
		if released {
			switch st.(type) {
			case *statements.ReturnStatement, *statements.CustomStatement:
			default:
				return nil, 0, false, false
			}
		}
		switch x := st.(type) {
		case *statements.MiddleStatement:
			if x == nil || x.Flag != "monitor_exit" || released {
				return nil, 0, false, false
			}
			if _, paired, known := x.OriginalMonitor(); owner >= 0 && (!known || paired != owner) {
				return nil, 0, false, false
			}
			released = true
			count++
			continue
		case *statements.CustomStatement:
			if x == nil {
				return nil, 0, false, false
			}
			kind, label, known := x.SourceTransferProtocol()
			if !known {
				if x.LoopTargetLabel != "" {
					return nil, 0, false, false
				}
				kind = x.Name
			}
			if kind != "break" && kind != "continue" {
				return nil, 0, false, false
			}
			target := scope
			for target != nil {
				if label != "" && label == target.label || label == "" && target.loop {
					break
				}
				target = target.parent
			}
			if target == nil || kind == "continue" && !target.loop || released != (kind == "break" && target.parent == nil) {
				return nil, 0, false, false
			}
			if kind == "break" {
				target.breaks = true
			} else {
				target.continues = true
			}
			released, falls = false, false
		case *statements.ReturnStatement:
			if x == nil || !released || x.JavaValue != nil && !originalMonitorInertOperand(x.JavaValue) {
				return nil, 0, false, false
			}
			released, falls = false, false
		case *statements.IfStatement:
			clone := *x
			var a, b int
			var thenFalls, elseFalls, ok bool
			clone.IfBody, a, thenFalls, ok = scope.stripReleasedLoopExits(x.IfBody, false, owner, depth+1)
			if !ok {
				return nil, 0, false, false
			}
			clone.ElseBody, b, elseFalls, ok = scope.stripReleasedLoopExits(x.ElseBody, false, owner, depth+1)
			if !ok {
				return nil, 0, false, false
			}
			st, falls, count = &clone, thenFalls || elseFalls, count+a+b
		case *statements.AssignStatement, *statements.ExpressionStatement:
		default:
			var n int
			var ok bool
			st, n, falls, ok = stripMonitorContainer(st, scope, owner, depth)
			if !ok {
				return nil, 0, false, false
			}
			count += n
		}
		out = append(out, st)
	}
	return out, count, falls, !released
}

// collectLeadingTryForMonitor scans a bounded single-predecessor chain of
// non-throwing pure local assignments immediately after monitor_enter to reach
// the synthetic catch-all TryCatchStatement (e.g. aconst_null; astore N emitted
// before the try range start).
func collectLeadingTryForMonitor(enterNode *core.Node) ([]statements.Statement, *core.Node, *statements.TryCatchStatement) {
	if enterNode == nil || len(enterNode.Next) != 1 {
		return nil, nil, nil
	}
	var leading []statements.Statement
	cur := enterNode.Next[0]
	for steps := 0; steps < 8 && cur != nil; steps++ {
		if len(cur.Source) != 1 {
			return nil, nil, nil
		}
		if tc, ok := cur.Statement.(*statements.TryCatchStatement); ok {
			if steps == 0 {
				return nil, nil, nil
			}
			return leading, cur, tc
		}
		if cur.IsCatchStart || len(cur.Next) != 1 {
			return nil, nil, nil
		}
		switch st := cur.Statement.(type) {
		case *statements.GOTOStatement, *statements.SourceAnchorStatement:
			cur = cur.Next[0]
		case *statements.AssignStatement:
			if st == nil || st.ArrayMember != nil || st.JavaValue == nil {
				return nil, nil, nil
			}
			if _, isRef := values.UnpackSoltValue(st.LeftValue).(*values.JavaRef); !isRef {
				return nil, nil, nil
			}
			if eff, _ := values.InspectValue(st.JavaValue); eff != 0 {
				return nil, nil, nil
			}
			leading = append(leading, st)
			cur = cur.Next[0]
		default:
			return nil, nil, nil
		}
	}
	return nil, nil, nil
}

// collectTrailingMonitorExit scans a single-predecessor linear continuation
// immediately after a synchronized try node for a matching monitor_exit left
// outside the exception range by non-throwing tail instructions.
func collectTrailingMonitorExit(tryNode *core.Node, owner int, hasOwner bool) ([]statements.Statement, *core.Node, bool) {
	if tryNode == nil || len(tryNode.Next) != 1 {
		return nil, nil, false
	}
	var trailing []statements.Statement
	cur := tryNode.Next[0]
	for steps := 0; steps < 16 && cur != nil; steps++ {
		if len(cur.Source) != 1 {
			return nil, nil, false
		}
		if ms, ok := cur.Statement.(*statements.MiddleStatement); ok && ms != nil {
			if ms.Flag == "monitor_exit" {
				if hasOwner {
					if _, paired, known := ms.OriginalMonitor(); known && paired != owner {
						return nil, nil, false
					}
				}
				return trailing, cur, true
			}
			if ms.Flag == "monitor_enter" {
				return nil, nil, false
			}
			if len(cur.Next) != 1 {
				return nil, nil, false
			}
			cur = cur.Next[0]
			continue
		}
		if _, isGoto := cur.Statement.(*statements.GOTOStatement); isGoto {
			if len(cur.Next) != 1 {
				return nil, nil, false
			}
			cur = cur.Next[0]
			continue
		}
		switch cur.Statement.(type) {
		case *statements.AssignStatement, *statements.ExpressionStatement:
			if len(cur.Next) != 1 {
				return nil, nil, false
			}
			trailing = append(trailing, cur.Statement)
			cur = cur.Next[0]
		default:
			return nil, nil, false
		}
	}
	return nil, nil, false
}

// Only a literal true loop can leave through the proved transfers. A normal
// condition-false edge has no monitor-release evidence in the loop body.
func isUnconditionalMonitorCondition(cond values.JavaValue) bool {
	literal, ok := values.UnpackSoltValue(cond).(*values.JavaLiteral)
	if !ok || literal == nil || literal.Type() == nil {
		return false
	}
	value, ok := literal.Data.(bool)
	return ok && value
}
