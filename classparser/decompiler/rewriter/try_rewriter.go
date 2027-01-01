package rewriter

import (
	"fmt"
	"slices"

	"github.com/samber/lo"
	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/utils"
	"github.com/yaklang/javajive/internal/workbudget"
)

// extractCatchException pulls the caught-exception variable out of a structured catch handler body
// and returns the remaining handler statements. Three handler shapes occur in real bytecode:
//
//  1. astore: body[0] is `<ref> = <exception placeholder>`. A first definition
//     is the catch-local parameter and its store is stripped. An overwrite of
//     an existing method-local definition remains a write from a distinct catch
//     parameter; a direct handler ASTORE must not erase a saved exception.
//  2. pop (an empty catch body): body[0] merely discards the exception placeholder. There is
//     no named variable, so synthesize one (taking the concrete catch type from the placeholder)
//     and drop the discard.
//  3. fully elided: neither of the above. Synthesize a catch variable and keep the whole body so no
//     code is lost.
func (manager *RewriteManager) extractCatchException(body []statements.Statement) (*values.JavaRef, []statements.Statement) {
	if len(body) > 0 {
		if assign, ok := body[0].(*statements.AssignStatement); ok {
			if ref, ok := assign.LeftValue.(*values.JavaRef); ok {
				if cv, ok := core.UnpackSoltValue(assign.JavaValue).(*values.CustomValue); ok && cv.Flag == "exception" {
					if assign.IsFirst {
						return ref, body[1:]
					}
					// The handler ASTORE can overwrite a method-local slot,
					// rather than declare a new catch-local variable. Keep
					// that write after introducing a distinct handler entry
					// definition; stripping it would discard the saved value.
					caught := manager.newCatchExceptionRef(cv.Type())
					copy := *assign
					copy.JavaValue = caught
					copy.IsFirst, copy.IsDeclare = false, false
					rest := make([]statements.Statement, 0, len(body))
					rest = append(rest, &copy)
					rest = append(rest, body[1:]...)
					return caught, rest
				}
			}
		}
	}
	excType := types.JavaType(types.NewJavaClass("Throwable"))
	rest := body
	if len(body) > 0 {
		if expr, ok := body[0].(*statements.ExpressionStatement); ok {
			if cv, ok := core.UnpackSoltValue(expr.Expression).(*values.CustomValue); ok && cv.Flag == "exception" {
				if t := cv.Type(); t != nil {
					excType = t
				}
				rest = body[1:]
			}
		}
	}
	if throwIdx, cv, ok := stackCarriedMonitorCleanupThrow(body); ok {
		if t := cv.Type(); t != nil {
			excType = t
		}
		ref := manager.newCatchExceptionRef(excType)
		cloned := make([]statements.Statement, len(body))
		copy(cloned, body)
		throwCopy := *body[throwIdx].(*statements.CustomStatement)
		throwCopy.ThrownValue = ref
		cloned[throwIdx] = &throwCopy
		return ref, cloned
	}
	return manager.newCatchExceptionRef(excType), rest
}

// stackCarriedMonitorCleanupThrow matches a catch body produced by
// `aload lock; monitorexit; athrow`, where the handler-entry exception stays
// on the operand stack until ATHROW and is not stored into a local slot first.
func stackCarriedMonitorCleanupThrow(body []statements.Statement) (int, *values.CustomValue, bool) {
	if len(body) < 2 {
		return -1, nil, false
	}
	trimmed := finallyWithoutEnd(body)
	if len(trimmed) != 2 {
		return -1, nil, false
	}
	exit, ok := trimmed[0].(*statements.MiddleStatement)
	if !ok || exit == nil || exit.Flag != "monitor_exit" {
		return -1, nil, false
	}
	throwSt, ok := trimmed[1].(*statements.CustomStatement)
	if !ok || throwSt == nil {
		return -1, nil, false
	}
	thrown, ok := throwSt.SourceThrowOperand()
	if !ok {
		return -1, nil, false
	}
	cv, ok := core.UnpackSoltValue(thrown).(*values.CustomValue)
	if !ok || cv == nil || cv.Flag != "exception" || !cv.IsSourceCaught() {
		return -1, nil, false
	}
	for i := range body {
		if body[i] == throwSt {
			return i, cv, true
		}
	}
	return -1, nil, false
}

// A synthetic catch entry value has its own identity, independent of any
// method-local slot subsequently written by the first handler instruction.
func (manager *RewriteManager) newCatchExceptionRef(excType types.JavaType) *values.JavaRef {
	if excType == nil {
		excType = types.NewJavaClass("Throwable")
	}
	manager.syntheticCatchVarCounter++
	name := fmt.Sprintf("ex%d", manager.syntheticCatchVarCounter)
	ref := values.NewJavaRef(nil, nil, excType)
	ref.VarUid = name
	ref.CustomValue = values.NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
		return out.WriteString(name)
	}, func() types.JavaType {
		return excType
	})
	return ref
}

// isCatchHandlerBody reports whether a structured body begins with the synthetic
// caught-exception store (`<var> = <exception placeholder>`) that every catch handler
// opens with. The placeholder is the CustomValue tagged Flag=="exception" pushed onto
// the stack at the handler PC (see CalcOpcodeStackInfo). Detecting the handler this way
// instead of by successor position is load-bearing: by the time TryRewriter runs the
// later CFG passes (RemoveGotoStatement, loop/if structuring, node-id regeneration) may
// have reordered the try node's successor list, so node.Next[0] is NOT guaranteed to be
// the try body. When it was the catch handler instead, the old positional assumption fed
// the real try body into the catch slot, where it failed the exception-store check, got
// dropped, and left a try with zero catch handlers -> malformed stub.
func isCatchHandlerBody(body []statements.Statement) bool {
	if len(body) == 0 {
		return false
	}
	if _, _, ok := stackCarriedMonitorCleanupThrow(body); ok {
		return true
	}
	assign, ok := body[0].(*statements.AssignStatement)
	if !ok {
		return false
	}
	if _, ok := assign.LeftValue.(*values.JavaRef); !ok {
		return false
	}
	cv, ok := core.UnpackSoltValue(assign.JavaValue).(*values.CustomValue)
	return ok && cv.Flag == "exception"
}

func TryRewriter(manager *RewriteManager, node *core.Node) error {
	materializeHandlerLoopTails(manager, node)
	sealTryForwardRegionExit(manager, node)
	next := make([]*core.Node, len(node.Next))
	copy(next, node.Next)
	tryCatchSt := statements.NewTryCatchStatement(nil, nil)
	tryNode := manager.NewNode(tryCatchSt)
	regionStart := tryNode
	manager.replaceStructuredNode(node, tryNode)
	tryNode.RemoveAllNext()
	var endNodes []*core.Node
	var bodyNodes []*core.Node
	visitedSet := utils.NewSet[*core.Node]()
	getBody := func(startNode, stopAt *core.Node) ([]statements.Statement, error) {
		var sts []statements.Statement
		err := core.WalkGraph[*core.Node](startNode, func(node *core.Node) ([]*core.Node, error) {
			if node == stopAt {
				endNodes = append(endNodes, node)
				return nil, nil
			}
			visitedSet.Add(node)
			err := manager.CheckVisitedNode(node)
			if err != nil {
				// Node was already visited (shared merge point). Skip instead of failing.
				return nil, nil
			}
			sts = append(sts, node.Statement)
			bodyNodes = append(bodyNodes, node)
			var next []*core.Node
			for _, n := range node.Next {
				if !encodedJumpTo(node, n) && slices.Contains(manager.DominatorMap[node], n) {
					next = append(next, n)
				} else {
					if !visitedSet.Has(n) {
						endNodes = append(endNodes, n)
					}
				}
			}
			return next, nil
		})
		if err != nil {
			return nil, err
		}
		return sts, nil
	}

	// Structure every successor's body first, then classify each as the try body or a catch
	// handler by content (handler bodies open with the caught-exception store). The walk order
	// is preserved (it determines which path claims shared merge nodes), so only the labelling
	// changes versus the old positional scheme.
	// Throwable cleanup handlers (including try-with-resources) must not absorb
	// subsequent resources into the protected body. Typed user catches still
	// use the existing region builder, whose folded expression boundaries differ.
	cleanupRegion := false
	handlerCount := 0
	var soleCatchStart *core.Node
	for _, start := range next {
		if !start.IsCatchStart {
			continue
		}
		handlerCount++
		soleCatchStart = start
		if as, ok := start.Statement.(*statements.AssignStatement); ok {
			if cv, ok := core.UnpackSoltValue(as.JavaValue).(*values.CustomValue); ok && cv.Flag == "exception" {
				typ := cv.Type().String(&class_context.ClassContext{})
				if typ == "Throwable" || typ == "java.lang.Throwable" {
					cleanupRegion = true
				}
			}
		} else if start.CatchHandler != nil && start.CatchHandler.CatchAll {
			if ms, ok := start.Statement.(*statements.MiddleStatement); ok && ms.Flag == "monitor_exit" {
				cleanupRegion = true
			}
		}
	}
	// Mixed typed catches plus a finally handler share the normal cleanup tail;
	// stopping only the try arm would detach that tail from the normal path.
	cleanupRegion = cleanupRegion && handlerCount == 1
	var soleCatchNormalExits []*core.Node
	if cleanupRegion && soleCatchStart != nil {
		soleCatchNormalExits = handlerCollectedNormalFrontier(soleCatchStart, manager.DominatorMap)
	}
	bodies := make([][]statements.Statement, len(next))
	for i := range next {
		var stopAt *core.Node
		if cleanupRegion && !next[i].IsCatchStart {
			stopAt = node.ProtectedEnd
			for seen := map[*core.Node]bool{}; stopAt != nil && !seen[stopAt]; {
				seen[stopAt] = true
				if _, jump := stopAt.Statement.(*statements.GOTOStatement); !jump || len(stopAt.Next) != 1 {
					break
				}
				stopAt = stopAt.Next[0]
			}
			// javac excludes the return instruction from its protected range,
			// but the returned expression may contain a protected invocation.
			// Expression folding similarly moves a whole protected expression
			// onto the first emitted statement at the exclusive boundary.
			// Keep that boundary statement inside the try body, but stop at
			// its normal successor instead of clearing the boundary and
			// absorbing subsequent unprotected statements into the handler.
			advancedPastBoundary := false
			if stopAt == next[i] {
				if len(next[i].Next) == 1 && next[i].Next[0] != next[i] && !next[i].Next[0].IsCatchStart &&
					next[i].HasOriginPC && node.HasProtectedRange && next[i].OriginPC >= node.ProtectedEndPC {
					switch next[i].Statement.(type) {
					case *statements.AssignStatement, *statements.ExpressionStatement:
						stopAt = next[i].Next[0]
						for seen := map[*core.Node]bool{}; stopAt != nil && !seen[stopAt]; {
							seen[stopAt] = true
							if _, jump := stopAt.Statement.(*statements.GOTOStatement); !jump || len(stopAt.Next) != 1 {
								break
							}
							stopAt = stopAt.Next[0]
						}
						if stopAt == next[i] {
							stopAt = nil
						} else {
							advancedPastBoundary = true
						}
					default:
						stopAt = nil
					}
				} else {
					stopAt = nil
				}
			}
			if stopAt != nil {
				if _, ret := stopAt.Statement.(*statements.ReturnStatement); ret && !advancedPastBoundary {
					stopAt = nil
				} else if middle, ok := stopAt.Statement.(*statements.MiddleStatement); ok && middle.Flag == "monitor_exit" {
					// The protected range can end before the normal monitor exit. Include the exit marker in the synchronized body.
					stopAt = nil
				} else if exitNode := trailingMonitorExitAtBoundary(stopAt); exitNode != nil {
					// Some bytecode compilers close the catch-all range just before a
					// non-throwing local copy followed by monitor_exit. Advance the
					// try boundary past the monitor_exit so SynchronizeRewriter pairs it.
					if len(exitNode.Next) == 1 {
						stopAt = exitNode.Next[0]
					} else {
						stopAt = nil
					}
				}
			}
			// A non-terminating user `catch (Throwable)` inside an enclosing ECJ
			// `finally` places its normal-exit cleanup copy at ProtectedEnd while
			// the catch arm runs its own inlined cleanup copy to a later shared
			// merge. Stopping only the try arm at ProtectedEnd leaves two normal
			// exits; let both arms collect to their shared post-cleanup merge.
			if stopAt != nil && slices.ContainsFunc(soleCatchNormalExits, func(exit *core.Node) bool { return exit != stopAt }) {
				stopAt = nil
			}
		}
		if stopAt == nil && !cleanupRegion && !next[i].IsCatchStart {
			stopAt = typedEarlyReturnNormalFrontier(node, next[i], next, manager.DominatorMap)
			if stopAt == nil {
				stopAt = typedTryNormalBoundary(node, next[i], next, manager.DominatorMap)
			}
			if stopAt == nil {
				stopAt = typedLoopTryNormalBoundary(manager, node, next[i])
			}
		}
		if region := manager.protectedForwardRegion(node); region != nil && region.protectedEnd != nil && !next[i].IsCatchStart {
			stopAt = region.protectedEnd
		}
		body, err := getBody(next[i], stopAt)
		if err != nil {
			return err
		}
		bodies[i] = body
	}

	var tryBody []statements.Statement
	catchBodies := [][]statements.Statement{}

	// Classify each successor as the try body or a catch handler. Prefer the structural marker
	// set when the try node was built from the exception table (IsCatchStart): it survives
	// successor reordering AND handlers whose body has no leading exception store (empty/pop
	// catches that discard the unused exception). Fall back to the body-content heuristic when
	// no successor carries the marker (e.g. the handler entry node was replaced by an earlier
	// structuring pass).
	haveMarker := false
	for i := range next {
		if next[i].IsCatchStart {
			haveMarker = true
			break
		}
	}
	if haveMarker {
		tryIdx := -1
		for i := range bodies {
			if next[i].IsCatchStart {
				catchBodies = append(catchBodies, bodies[i])
				if next[i].CatchHandler != nil {
					tryCatchSt.Handlers = append(tryCatchSt.Handlers, *next[i].CatchHandler)
				} else {
					tryCatchSt.Handlers = append(tryCatchSt.Handlers, statements.CatchHandler{})
				}
			} else if tryIdx == -1 {
				tryIdx = i
				tryBody = bodies[i]
			} else {
				// More than one non-handler successor: keep the first as the try body and treat
				// the rest as catches so no code is silently dropped.
				catchBodies = append(catchBodies, bodies[i])
				tryCatchSt.Handlers = append(tryCatchSt.Handlers, statements.CatchHandler{})
			}
		}
		if tryIdx == -1 && len(bodies) > 0 {
			tryBody = bodies[0]
		}
		// Each marker-classified successor is a genuine handler, so always materialize a catch
		// variable (synthesizing one for empty/pop handlers). This is what eliminates the
		// "try without catch handler" malformed-try stub.
		for i, body := range catchBodies {
			ref, rest := manager.extractCatchException(body)
			tryCatchSt.Exception = append(tryCatchSt.Exception, ref)
			catchBodies[i] = rest
		}
	} else {
		tryIdx := -1
		for i, body := range bodies {
			if isCatchHandlerBody(body) {
				catchBodies = append(catchBodies, body)
			} else if tryIdx == -1 {
				tryIdx = i
				tryBody = body
			} else {
				// More than one non-handler successor is ambiguous (the normal shape is one try
				// body plus N handlers). Fall back to the original positional interpretation to
				// avoid mis-structuring: treat next[0] as the try body and the rest as catches.
				tryIdx = -2
				break
			}
		}
		if tryIdx == -2 || tryIdx == -1 {
			tryBody = bodies[0]
			catchBodies = catchBodies[:0]
			for i := 1; i < len(bodies); i++ {
				catchBodies = append(catchBodies, bodies[i])
			}
		}
		for i, body := range catchBodies {
			var foundException bool
			if len(body) > 0 {
				if v, ok := body[0].(*statements.AssignStatement); ok {
					if v1, ok := v.LeftValue.(*values.JavaRef); ok {
						rest := body[1:]
						if isCatchHandlerBody(body) {
							// The same handler entry definition rule applies
							// after an earlier pass has replaced its CFG marker.
							v1, rest = manager.extractCatchException(body)
						}
						tryCatchSt.Exception = append(tryCatchSt.Exception, v1)
						catchBodies[i] = rest
						foundException = true
					}
				}
			}
			if !foundException {
				catchBodies[i] = nil
			}
		}
		catchBodies = lo.Filter(catchBodies, func(item []statements.Statement, index int) bool {
			return item != nil
		})
	}
	tryCatchSt.TryBody = append(tryCatchSt.TryBody, tryBody...)
	tryCatchSt.CatchBodies = append(tryCatchSt.CatchBodies, catchBodies...)
	if layered, ok := restoreHandlerLayers(tryCatchSt, manager.handlerEntryNext); ok {
		*tryCatchSt = *layered
	}
	if inverted, ok := restoreInvertedOuterTry(tryCatchSt, manager.handlerEntryNext); ok {
		*tryCatchSt = *inverted
	}
	endNodes = lo.Filter(endNodes, func(item *core.Node, index int) bool {
		return item != tryNode && !IsEndNode(item)
	})
	for _, c := range NodeDeduplication(endNodes) {
		tryNode.AddNext(c)
	}
	markEncodedJumps(tryNode, bodyNodes)
	// A structured try-catch has at most one normal completion point. Retaining
	// two distinct non-encoded normal exits means the try body and a catch
	// handler diverge to different continuations without an explicit transfer.
	var normalExit *core.Node
	for _, nx := range tryNode.Next {
		if encodedJumpTo(tryNode, nx) || nx.IsCatchStart || IsEndNode(nx) {
			continue
		}
		if normalExit != nil && normalExit != nx {
			return &MultipleNormalSuccessorsError{NodeID: tryNode.Id, FirstID: normalExit.Id, SecondID: nx.Id}
		}
		normalExit = nx
	}
	propagateHiddenNext(manager, tryNode, bodyNodes)
	tryCatchSt.EntryInitializers = resourceEntryInitializers(tryNode)
	tail := factorFinallyFallthroughTail(tryCatchSt)
	declaration := prepareTypedResourceFinally(tryCatchSt)
	if declaration == nil && len(tail) == 0 {
		declaration, tail = factorUnprotectedTryTail(node, tryCatchSt)
	}
	if declaration == nil && len(tail) == 0 {
		declaration, tail = factorResourceNormalTail(node, tryCatchSt)
	}
	if declaration != nil || len(tail) > 0 {
		// Preserve the result's method-local identity across the protected
		// prefixes and the unprotected tail, without replaying slot names.
		if declaration != nil {
			declNode := manager.NewNode(declaration)
			regionStart = declNode
			manager.replaceStructuredNode(tryNode, declNode)
			declNode.RemoveAllNext()
			declNode.AddNext(tryNode)
		}
		continuations := slices.Clone(tryNode.Next)
		tryNode.RemoveAllNext()
		last := tryNode
		for _, statement := range tail {
			next := manager.NewNode(statement)
			retargetFactoredStatementBoundary(manager.TryNodes, bodyNodes, next)
			last.AddNext(next)
			last = next
		}
		for _, next := range continuations {
			last.AddNext(next)
		}
	}
	if declaration == nil {
		rememberForwardTryEntry(manager, node, tryNode)
		if len(tail) == 0 {
			retargetProtectedTryBoundary(manager.TryNodes, node, tryNode)
		}
	}
	return finishForwardRegion(manager, node, regionStart)
}

// trailingMonitorExitAtBoundary checks whether a protected-range boundary
// consists of a short linear sequence of non-throwing local/expression steps
// leading directly into a monitor_exit node.
func trailingMonitorExitAtBoundary(start *core.Node) *core.Node {
	cur := start
	for steps := 0; steps < 8 && cur != nil; steps++ {
		if ms, ok := cur.Statement.(*statements.MiddleStatement); ok && ms != nil {
			if ms.Flag == "monitor_exit" {
				return cur
			}
			if ms.Flag == "monitor_enter" {
				return nil
			}
			if len(cur.Next) != 1 {
				return nil
			}
			cur = cur.Next[0]
			continue
		}
		if _, isGoto := cur.Statement.(*statements.GOTOStatement); isGoto {
			if len(cur.Next) != 1 {
				return nil
			}
			cur = cur.Next[0]
			continue
		}
		switch cur.Statement.(type) {
		case *statements.AssignStatement, *statements.ExpressionStatement:
			if len(cur.Next) != 1 {
				return nil
			}
			cur = cur.Next[0]
		default:
			return nil
		}
	}
	return nil
}

func isDanglingCaughtExceptionDiscard(st statements.Statement) bool {
	expr, ok := st.(*statements.ExpressionStatement)
	if !ok || expr == nil {
		return false
	}
	cv, ok := core.UnpackSoltValue(expr.Expression).(*values.CustomValue)
	return ok && cv != nil && cv.Flag == "exception"
}

// dropDanglingCaughtExceptionDiscards removes orphaned statement-level caught
// exception placeholders (`Exception;` from JVM/DEX handler exception pops) left
// outside structured catch headers. AssignStatement, ThrowStatement, and other
// expressions are left untouched.
func dropDanglingCaughtExceptionDiscards(sts *[]statements.Statement) {
	if sts == nil {
		return
	}
	list := *sts
	out := make([]statements.Statement, 0, len(list))
	for _, st := range list {
		if isDanglingCaughtExceptionDiscard(st) {
			continue
		}
		switch s := st.(type) {
		case *statements.IfStatement:
			dropDanglingCaughtExceptionDiscards(&s.IfBody)
			dropDanglingCaughtExceptionDiscards(&s.ElseBody)
		case *statements.ForStatement:
			dropDanglingCaughtExceptionDiscards(&s.SubStatements)
		case *statements.WhileStatement:
			dropDanglingCaughtExceptionDiscards(&s.Body)
		case *statements.DoWhileStatement:
			dropDanglingCaughtExceptionDiscards(&s.Body)
		case *statements.SynchronizedStatement:
			dropDanglingCaughtExceptionDiscards(&s.Body)
		case *statements.TryCatchStatement:
			dropDanglingCaughtExceptionDiscards(&s.TryBody)
			for i := range s.CatchBodies {
				dropDanglingCaughtExceptionDiscards(&s.CatchBodies[i])
			}
		case *statements.SwitchStatement:
			for i := range s.Cases {
				dropDanglingCaughtExceptionDiscards(&s.Cases[i].Body)
			}
		}
		out = append(out, st)
	}
	*sts = out
}

// handlerCollectedNormalFrontier computes the exact non-encoded normal exit
// nodes that TryRewriter's dominator-guided body collector contributes for a
// catch handler entry. Genuine cleanup/rethrow handlers return nil.
func handlerCollectedNormalFrontier(start *core.Node, dom map[*core.Node][]*core.Node) []*core.Node {
	if start == nil || dom == nil {
		return nil
	}
	visited := map[*core.Node]bool{start: true}
	queue := []*core.Node{start}
	var candidates []*core.Node
	for len(queue) > 0 && len(visited) < 512 {
		cur := queue[0]
		queue = queue[1:]
		for _, n := range cur.Next {
			if n == nil || encodedJumpTo(cur, n) {
				continue
			}
			if slices.Contains(dom[cur], n) {
				if !visited[n] {
					visited[n] = true
					queue = append(queue, n)
				}
			} else if !visited[n] && !n.IsCatchStart && !IsEndNode(n) {
				candidates = append(candidates, n)
			}
		}
	}
	var exits []*core.Node
	seenExit := map[*core.Node]bool{}
	for _, n := range candidates {
		if !visited[n] && !seenExit[n] {
			seenExit[n] = true
			exits = append(exits, n)
		}
	}
	return exits
}
