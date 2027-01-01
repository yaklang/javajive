package rewriter

import (
	"github.com/samber/lo"
	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/classparser/decompiler/utils"
	utils2 "github.com/yaklang/javajive/internal/utils"
	"golang.org/x/exp/slices"
)

type LoopStatement struct {
	Condition values.JavaValue
	BodyStart *core.Node
}

// Executing a loop also dominates its normal continuation. That does not make
// the continuation part of its body. When choosing which loop must materialize
// jumps before an if/try is consumed, use body membership as well as dominance;
// otherwise an already processed inner loop hides the pending enclosing loop.
func loopOwnsRewriteNode(manager *RewriteManager, loop, node *core.Node) bool {
	return loopOwnsRewriteNodeWith(manager, loop, node, func(dominator, dominated *core.Node) bool {
		return manager.ownsNode(dominator, dominated)
	})
}

// loopOwnsRewriteNodeWith is loopOwnsRewriteNode with a caller-supplied
// dominance query. The rewrite scan passes an indexed query so its repeated
// ownership tests cost tree depth instead of the whole dominated subtree.
func loopOwnsRewriteNodeWith(manager *RewriteManager, loop, node *core.Node, dominates func(dominator, dominated *core.Node) bool) bool {
	if loop == node {
		return true
	}
	if len(loop.Next) == 0 || !dominates(loop, node) {
		return false
	}
	if !manager.LoopRegionReducible || manager.loopBody(loop, loop.Next[0], true).Has(node) {
		return true
	}
	// A successful break arm need not reach any backedge. Its private exit
	// prefix still belongs to this loop until the normal boundary. Structure
	// those transfers before an if on that prefix becomes an opaque container.
	boundary := manager.searchLoopEnd(loop, loop.Next[0], true)
	if boundary == nil || boundary == node {
		return false
	}
	seen := map[*core.Node]bool{}
	pending := []*core.Node{loop.Next[0]}
	for len(pending) > 0 {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if current == nil || current == boundary || current == loop || seen[current] {
			continue
		}
		if len(seen) >= 512 {
			return false
		}
		seen[current] = true
		if current == node {
			return true
		}
		pending = append(pending, current.Next...)
	}
	return false
}

// A bounded retry loop has a condition between its wrapper and try body.
// Structure its successful break before TryRewriter consumes that body; doing
// so afterwards loses the normal exit and incorrectly retries on success.
// Require the other header edge to be the proved loop exit, not another body
// branch. Shared catch entries remain excluded by the caller.
func loopHeaderGuardsTry(manager *RewriteManager, loop, tr *core.Node) bool {
	if manager == nil || loop == nil || tr == nil || len(loop.Next) != 1 {
		return false
	}
	header := loop.Next[0]
	if _, ok := header.Statement.(*statements.ConditionStatement); !ok || len(header.Next) != 2 {
		return false
	}
	var other *core.Node
	if header.Next[0] == tr {
		other = header.Next[1]
	} else if header.Next[1] == tr {
		other = header.Next[0]
	} else {
		return false
	}
	return other != tr && other == manager.searchLoopEnd(loop, header, manager.LoopRegionReducible)
}

func RebuildLoopNode(manager *RewriteManager) error {
	for _, node := range manager.CircleEntryPoint {
		doWhileSt := statements.NewDoWhileStatement(values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)), nil)
		doWhileNode := manager.NewNode(doWhileSt)
		// A try entry can coincide with a natural loop header. If its catches
		// never retry, the protected region encloses the loop and its normal
		// continuation; wrapping the try itself would move that continuation
		// outside the exception table.
		if normal, backedges := protectedTryLoopHeader(manager, node); normal != nil {
			for _, source := range backedges {
				replaceNextInPlace(source, node, doWhileNode)
			}
			replaceNextInPlace(node, normal, doWhileNode)
			doWhileNode.AddNext(normal)
			manager.WhileNode = append(manager.WhileNode, doWhileNode)
			continue
		}
		// Redirect every edge `source -> circleNode` to `source -> doWhileNode` while preserving the
		// edge's index in source.Next. The previous remove-all-source + AddSource approach appended
		// the redirected edge to the end of source.Next; for a bottom-tested loop the loop-condition
		// node is itself a back-edge source, so its branch to circleNode was shoved to index 1,
		// swapping the if's two successors and inverting the reconstructed do-while condition (break
		// and continue landed on the wrong branch). In-place replacement keeps branch polarity.
		for _, n := range slices.Clone(node.Source) {
			replaceNextInPlace(n, node, doWhileNode)
		}
		doWhileNode.AddNext(node)
		manager.WhileNode = append(manager.WhileNode, doWhileNode)
	}
	return nil
}

// replaceNextInPlace rewires the edge node->oldNext to node->newNext while keeping the edge at
// its original index inside node.Next. Position matters: a ConditionStatement's TrueNode()/
// FalseNode() are bound to fixed Next indices computed during graph construction, so appending a
// freshly created break/continue node (the old RemoveNext + AddNext pair) would shift it to the
// other branch and silently invert the loop condition - body and exit swap, producing
// "if (i < n) break; else { body }" instead of "if (i < n) { body } else break;". Replacing in
// place preserves the branch polarity so the reconstructed loop keeps its original semantics.
func replaceNextInPlace(node, oldNext, newNext *core.Node) {
	node.ReplaceSwitchTarget(oldNext, newNext)
	idx := slices.Index(node.Next, oldNext)
	node.RemoveNext(oldNext)
	if idx < 0 || idx > len(node.Next) {
		node.AddNext(newNext)
		return
	}
	node.InsertNextAt(idx, newNext)
}

// outermostEnclosingLoopWithExit returns the outermost ENCLOSING loop (a while-node that dominates
// circleNode, excluding circleNode itself) whose own loop-exit node equals exitNode, or nil if no
// enclosing loop shares that exit. "Outermost" = the one that dominates the others, so a break that
// escapes several stacked loops with the same exit target jumps all the way out. Used to turn a bare
// `break` (which would only leave the innermost loop) into a labeled `break LOOP_n` when the exit
// actually lies outside an enclosing loop. Setting legacy optionis the kill-switch.
func outermostEnclosingLoopWithExit(manager *RewriteManager, preWhileNodes []*core.Node, preWhileNodeEnds map[*core.Node]*core.Node, circleNode, exitNode *core.Node) *core.Node {

	var best *core.Node
	for _, m := range preWhileNodes {
		if m == circleNode {
			continue
		}
		if preWhileNodeEnds[m] != exitNode {
			continue
		}
		if best == nil || manager.ownsNode(m, best) {
			best = m
		}
	}
	return best
}

// asLatchIncExpr reports whether a node is a bare loop-increment latch statement of the form `i++`
// or `i--` (a single int local incremented/decremented by ±1, the iinc javac emits for a for-loop
// step), returning the underlying JavaExpression. Compound steps (`i += k`, AssignStatement) and any
// other statement shape are rejected so only the clean for-step latch is eligible for split-continue
// reconstruction.
func asLatchIncExpr(n *core.Node) (*values.JavaExpression, bool) {
	if n == nil {
		return nil, false
	}
	e, ok := n.Statement.(*values.JavaExpression)
	if !ok {
		return nil, false
	}
	if e.Op != values.INC && e.Op != values.DEC {
		return nil, false
	}
	if len(e.Values) < 2 {
		return nil, false
	}
	return e, true
}

// Several early branches may jump to a shared for-loop step rather than its
// header. If collection treats that step as ordinary fall-through, the branches
// lose their continue and execute the rest of the body. Subdivide each proved
// bypass with a private copy of the nonthrowing local update and a continue.
// Each original path still evaluates the same step once, including computed
// displacements and Java int overflow. The ordinary tail retains its step.
// Require at least two bypass predecessors and one normal predecessor, with
// all copied edges owned by this loop; other loop shapes retain their proofs.
func convertSplitContinueToLatch(manager *RewriteManager, circleNode *core.Node) bool {

	changed := false
	for _, latch := range slices.Clone(circleNode.Source) {
		if latch == circleNode {
			continue
		}
		copyStep, ok := switchLoopLocalStep(latch)
		if !ok {
			continue
		}
		// The latch must be a genuine bottom-of-body step: its sole successor is the loop header and it
		// lives inside the loop body.
		if len(latch.Next) != 1 || latch.Next[0] != circleNode {
			continue
		}
		if !manager.ownsNode(circleNode, latch) {
			continue
		}
		var jumpPreds, fallPreds []*core.Node
		for _, p := range slices.Clone(latch.Source) {
			if p == circleNode {
				continue
			}
			// A predecessor outside the loop body, or an already-encoded transfer
			// (e.g. a forward-region break whose target is the latch), must keep
			// its target intact instead of being redirected to a cloned latch.
			if !manager.ownsNode(circleNode, p) || encodedJumpTo(p, latch) {
				fallPreds = append(fallPreds, p)
				continue
			}
			if p.IsJmp || len(p.Next) >= 2 {
				jumpPreds = append(jumpPreds, p)
			} else {
				fallPreds = append(fallPreds, p)
			}
		}
		if len(jumpPreds) < 2 || len(fallPreds) < 1 {
			continue
		}
		for _, p := range jumpPreds {
			// Preserve the step operands and binder, but give this edge its
			// own statement and sealed transfer to the same loop header.
			incrNode := manager.NewNode(copyStep())
			incrNode.OriginPC, incrNode.HasOriginPC = latch.OriginPC, latch.HasOriginPC
			contNode := manager.NewNode(statements.NewSourceTransferStatement("continue", ""))
			contNode.IsJmp = true
			manager.recordLoopTransfer(contNode, circleNode, "continue", p)
			replaceNextInPlace(p, latch, incrNode)
			incrNode.AddNext(contNode)
			contNode.AddNext(circleNode)
			changed = true
		}
	}
	return changed
}

// structuredIfOwesLoopBreak reports whether an already structured if is the
// last owner of a loop's normal boundary: loopEnd is one of its successors, it
// is the only successor reached by ordinary control flow, every other
// successor is an abrupt transfer already encoded inside the if, the if is
// owned by the loop, and loopEnd is neither a handler entry nor an enclosing
// loop's header (that edge is a continue, not an exit).
func structuredIfOwesLoopBreak(manager *RewriteManager, circleNode, node, loopEnd *core.Node) bool {
	if manager == nil || loopEnd == nil || node == circleNode || loopEnd.IsCatchStart ||
		!manager.ownsNode(circleNode, node) || !slices.Contains(node.Next, loopEnd) || encodedJumpTo(node, loopEnd) {
		return false
	}
	if slices.Contains(manager.WhileNode, loopEnd) && manager.ownsNode(loopEnd, circleNode) {
		return false
	}
	for _, other := range node.Next {
		if other != loopEnd && !encodedJumpTo(node, other) {
			return false
		}
	}
	return true
}

func LoopJmpRewriter(manager *RewriteManager, circleNode *core.Node) error {
	changed := materializeSwitchLatchContinues(manager, circleNode)
	changed = convertSplitContinueToLatch(manager, circleNode) || changed
	if changed {
		// The two pre-rewrites may have rewritten edges after the caller's
		// loop-analysis cache was filled. convertSplitContinueToLatch does not
		// publish a topology refresh, so drop the persistent base cache too.
		manager.loopCache = nil
		manager.clearLoopBases()
	}
	// The caller's cache already contains this loop when its scan found the
	// exit; reuse it instead of rebuilding the same body here. If a
	// pre-rewrite changed the graph, the cache was just discarded.
	loopEnd := manager.searchLoopEnd(circleNode, circleNode.Next[0], manager.LoopRegionReducible)

	preWhileNodes := utils.NodeFilter(manager.WhileNode, func(node *core.Node) bool {
		return manager.ownsNode(node, circleNode)
	})
	preWhileNodeEnds := map[*core.Node]*core.Node{}
	for _, n := range preWhileNodes {
		preWhileNodeEnds[n] = manager.searchLoopEnd(n, n.Next[0], manager.LoopRegionReducible)
	}
	// The rewrite below inserts break/continue nodes and edges; no analysis
	// answer collected above may be reused after that.
	manager.loopCache = nil
	checkNode := func(node *core.Node) ([]*core.Node, error) {
		if node.IsJmp {
			manager.qualifyLoopTransfer(node, circleNode)
			return nil, nil
		}
		if !manager.ownsNode(circleNode, node) {
			return nil, nil
		}
		// A structured if is already a closed region: its arms carry their own
		// transfers. The one edge it may still owe this loop is its sole normal
		// fall-through when that edge is the loop's boundary and every other
		// edge is an abrupt transfer (a continue). When it does not directly
		// exit the loop, do not rewrite its edges, but continue walking any
		// normal fall-through successor dominated by this loop so downstream
		// loop exits/back-edges after this if are not skipped.
		_, structuredIf := node.Statement.(*statements.IfStatement)
		if structuredIf && !structuredIfOwesLoopBreak(manager, circleNode, node, loopEnd) {
			var nextList []*core.Node
			for _, next := range node.Next {
				if encodedJumpTo(node, next) || next == circleNode || next == loopEnd {
					continue
				}
				if manager.ownsNode(circleNode, next) {
					nextList = append(nextList, next)
				}
			}
			return nextList, nil
		}
		nextList := []*core.Node{}
		allNext := slices.Clone(node.Next)
		for _, next := range allNext {
			// A structured body already emits these transfers on its abrupt
			// paths. Emitting another continue/break here would make that
			// transfer unconditional and discard its normal continuation.
			if encodedJumpTo(node, next) {
				continue
			}
			if structuredIf && next != loopEnd {
				continue
			}
			// An exception-handler entry (catch / finally-desugar / try-with-resources suppress handler)
			// is reached ONLY via the exception edge, never by normal loop control flow. LoopJmpRewriter
			// must not rewrite that edge into a break/continue: doing so deletes the handler from the
			// enclosing try node's successor list, so the later TryRewriter can no longer wrap the loop
			// body in try/catch - the handler is emitted as dangling post-loop code and the
			// caught-exception placeholder leaks as a bare `Exception` token. Keep that entry edge;
			// traverse the handler's normal flow only when this loop dominates its entry.
			//=1.
			if next.IsCatchStart {
				// Keep the exceptional entry edge intact, but a handler entered
				// only from inside this loop still owns normal break/continue
				// edges. Materialize those before a catch/if consumes its body.
				if manager.ownsNode(circleNode, next) {
					nextList = append(nextList, next)
				}
				continue
			}
			if next == circleNode {
				continueNode := manager.NewNode(statements.NewSourceTransferStatement("continue", ""))
				continueNode.IsJmp = true
				continueNode.Statement.(*statements.CustomStatement).Name = "continue"
				manager.recordLoopTransfer(continueNode, circleNode, "continue", node)
				replaceNextInPlace(node, next, continueNode)
				continueNode.AddNext(next)
				continue
			}

			//} else {
			//	return nil, errors.New("loop end node conflict")
			//}

			//var ok bool

			//ok = true

			//if !ok {
			//	return nil, errors.New("loop end node conflict")
			//}

			// When the tight loop-exit search returns an ENCLOSING loop's header (a while-node that
			// dominates circleNode), the edge node->next is a back edge to that outer loop, i.e. a
			// `continue LOOP_n`, never a break. This only became reachable once the reducible-method exit
			// search (excludePreHeader) started reporting the true tight exit: for a nested loop whose inner
			// body falls straight back to the outer header (see TestNestedLoop), loopEnd is now the outer
			// do-while node itself. Skip the plain-break branch here so the labeled-continue handling below
			// (the matched-while-node path) runs and emits `continue LOOP_n` instead of a bare `break`.
			nextIsEnclosingLoopHeader := slices.Contains(manager.WhileNode, next) &&
				manager.ownsNode(next, circleNode)
			if loopEnd != nil && (next == loopEnd && node != circleNode) && !nextIsEnclosingLoopHeader {
				// Shared-exit nested loops: this loop's computed exit (loopEnd) can coincide with an
				// ENCLOSING loop's exit. javac compiles `do { ... while(inner) ... } while(outer)` where the
				// post-test of an inner while is absorbed into the inner do-while(true) body; the only way
				// out of the inner loop then targets a node that is ALSO outside the outer loop. A bare
				// `break` exits only the inner do-while and falls through to the bottom of the outer body,
				// so the outer do-while(true) loops forever and the post-loop code is unreachable (javac:
				// "unreachable statement"). When the exit escapes an enclosing loop, emit a labeled
				// `break LOOP_n` targeting the OUTERMOST loop whose exit is this same node instead.
				if enclosing := outermostEnclosingLoopWithExit(manager, preWhileNodes, preWhileNodeEnds, circleNode, next); enclosing != nil {
					loopNode := enclosing.Statement.(*statements.DoWhileStatement)
					if loopNode.Label == "" {
						loopNode.Label = manager.NewLoopLabel()
					}
					breakNode := manager.NewNode(statements.NewSourceTransferStatement("break", loopNode.Label))
					breakNode.IsJmp = true
					// Mirror the plain-break wiring but hand the exit edge to the ENCLOSING loop: the break
					// leaf flows to the outer loop node, and the outer loop node owns the edge to the shared
					// exit. This lets the outer LoopRewriter pick `next` up as its exit (endNode) so the
					// post-loop code stays reachable, instead of being dropped as "incomplete control flow".
					replaceNextInPlace(node, next, breakNode)
					breakNode.AddNext(enclosing)
					enclosing.AddNext(next)
					continue
				}
				// A switch captures an unlabeled break. Preserve the actual loop target
				// when the exiting edge belongs to a switch nested in this loop.
				breakLabel := ""
				for _, sw := range manager.SwitchNode {
					if manager.ownsNode(circleNode, sw) &&
						(sw == node || manager.ownsNode(sw, node)) {
						loop := circleNode.Statement.(*statements.DoWhileStatement)
						if loop.Label == "" {
							loop.Label = manager.NewLoopLabel()
						}
						breakLabel = loop.Label
						break
					}
				}
				breakNode := manager.NewNode(statements.NewSourceTransferStatement("break", breakLabel))
				replaceNextInPlace(node, next, breakNode)
				breakNode.AddNext(circleNode)
				circleNode.AddNext(next)
				breakNode.IsJmp = true
				if breakLabel == "" {
					breakNode.Statement.(*statements.CustomStatement).Name = "break"
					manager.recordLoopTransfer(breakNode, circleNode, "break", node)
				}
				continue
			}
			if structuredIf {
				continue
			}
			if node != circleNode {
				matched := utils.NodeFilter(manager.WhileNode, func(node *core.Node) bool {
					return node == next
				})
				if len(matched) > 0 {
					if manager.ownsNode(matched[0], circleNode) {
						loopNode := matched[0].Statement.(*statements.DoWhileStatement)
						if loopNode.Label == "" {
							label := manager.NewLoopLabel()
							loopNode.Label = label
						}
						breakNode := manager.NewNode(statements.NewSourceTransferStatement("break", ""))
						breakNode.Statement = statements.NewSourceTransferStatement("continue", loopNode.Label)
						breakNode.IsJmp = true
						replaceNextInPlace(node, next, breakNode)
						breakNode.AddNext(matched[0])
					}
					//} else {
					//	return nil, errors.New("loop end node conflict")
					//}
				} else {
					sealedOuter := false
					for _, n := range manager.WhileNode {
						// Bug O: a labeled `break outer` jumps from inside this (inner) loop to an enclosing
						// loop's exit. Reverse-topological processing structures the inner loop FIRST, so the
						// enclosing do-while still carries only its single wrapper edge (len(Next)==1) at this
						// point; the legacy guard skipped it and the break-outer (plus the assignment right
						// before it) was dropped, leaving the inner loop spinning forever. Relax the guard for
						// reducible methods (preWhileNodeEnds is only populated for genuine enclosing loops, so
						// non-enclosing while-nodes still cannot match). Irreducible methods keep the guard.
						relaxLabelGuard := manager.LoopRegionReducible
						if len(n.Next) < 2 && !relaxLabelGuard {
							continue
						}
						endNode := preWhileNodeEnds[n]
						if endNode == next {
							loopNode := n.Statement.(*statements.DoWhileStatement)
							if loopNode.Label == "" {
								label := manager.NewLoopLabel()
								loopNode.Label = label
							}
							breakNode := manager.NewNode(statements.NewSourceTransferStatement("break", ""))
							breakNode.Statement = statements.NewSourceTransferStatement("break", loopNode.Label)
							breakNode.IsJmp = true
							replaceNextInPlace(node, next, breakNode)
							// The enclosing loop owns its continuation; a jump leaf
							// alone is consumed by the inner branch collector. Keep
							// the original exit as analysis metadata, without adding
							// a synthetic back edge that would absorb the outer body.
							manager.setHideNext(breakNode, endNode)
							n.AddNext(endNode)
							sealedOuter = true
							break
						}
					}
					if !sealedOuter && sealLoopForwardRegionExit(manager, circleNode, loopEnd, node, next) {
						continue
					}
				}
			}
			nextList = append(nextList, next)
		}
		if structuredIf {
			return nil, nil
		}
		return nextList, nil
	}
	times := 0
	err := core.WalkGraph[*core.Node](circleNode.Next[0], func(node *core.Node) ([]*core.Node, error) {
		times++
		//return node.Next, nil
		return checkNode(node)
	})
	if err != nil {
		return err
	}
	_, err = checkNode(circleNode)
	if err != nil {
		return err
	}
	return nil
}
func LoopRewriter(manager *RewriteManager, node *core.Node) error {
	circleNode := node
	loopStart := circleNode.Next[0]
	circleNode.RemoveNext(loopStart)

	body := []statements.Statement{}
	bodyNodes := []*core.Node{}
	endNodes := []*core.Node{}
	// The header edge was just removed, so this body must be recomputed; only
	// the base-traversal scratch is reused.
	circleSet := circleElementSetInto(circleNode, loopStart, manager.DominatorMap, false, &manager.loopScratch)
	err := core.WalkGraph[*core.Node](loopStart, func(node *core.Node) ([]*core.Node, error) {
		if !circleSet.Has(node) {
			endNodes = append(endNodes, node)
			return nil, nil
		}
		err := manager.CheckVisitedNode(node)
		if err != nil {
			// Node was already visited (shared merge point). Skip instead of failing.
			return nil, nil
		}
		body = append(body, node.Statement)
		bodyNodes = append(bodyNodes, node)
		var next []*core.Node
		for _, n := range node.Next {
			if slices.Contains(manager.DominatorMap[node], n) {
				next = append(next, n)
			} else {
				if n != circleNode && !circleSet.Has(n) {
					endNodes = append(endNodes, n)
				}
			}
		}
		return next, nil
	})
	if err != nil {
		return err
	}
	doWhileSt := statements.NewDoWhileStatement(values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)), nil)
	doWhileSt.Label = circleNode.Statement.(*statements.DoWhileStatement).Label
	doWhileSt.Body = append(doWhileSt.Body, body...)
	manager.bindSwitchLoopExits(doWhileSt, circleSet.Has, endNodes)
	//allSource := slices.Clone(node.Source)
	//node.RemoveAllSource()
	//for _, n := range allSource {
	//	n.AddNext(manager.NewNode(doWhileSt))
	//}
	loopNode := manager.NewNode(doWhileSt)
	manager.replaceStructuredNode(circleNode, loopNode)
	bodySet := make(map[*core.Node]bool, len(bodyNodes))
	for _, bn := range bodyNodes {
		bodySet[bn] = true
	}
	endNodes = lo.Filter(endNodes, func(item *core.Node, index int) bool {
		return !IsEndNode(item) && item != circleNode && item != loopNode && !bodySet[item]
	})
	for _, c := range NodeDeduplication(endNodes) {
		loopNode.AddNext(c)
	}
	// An encoded transfer to an enclosing loop remains abrupt after wrapping
	// this loop. Its own break, however, completes the wrapper normally: the
	// old circle node carries that ordinary continuation and must participate
	// in the classification too.
	markEncodedJumps(loopNode, append(bodyNodes, circleNode))
	// A structured do-while loop has at most one normal completion point.
	// Retaining two distinct non-encoded, non-handler normal exits means at least
	// one escaping branch inside the body lost its jump transfer, which would
	// silently turn it into an infinite loop or reorder downstream blocks when
	// absorbed into an enclosing container.
	var normalExit *core.Node
	for _, next := range loopNode.Next {
		if encodedJumpTo(loopNode, next) || next.IsCatchStart || IsEndNode(next) {
			continue
		}
		if normalExit != nil && normalExit != next {
			return &MultipleNormalSuccessorsError{NodeID: loopNode.Id, FirstID: normalExit.Id, SecondID: next.Id}
		}
		normalExit = next
	}
	return nil
}
func getCircleElementSet(circleNode *core.Node, loopStart *core.Node, domTree map[*core.Node][]*core.Node) *utils2.Set[*core.Node] {
	return circleElementSet(circleNode, loopStart, domTree, false)
}

// loopAnalysisCache memoizes loop bodies and loop-exit searches for one rewrite
// step. The exit search for a container node otherwise rebuilds the same loop
// body several times: ownership, retry ownership, the direct exit comparison and
// LoopJmpRewriter all ask about the same loop. On a loop-heavy class that made
// circleElementSet the dominant cost (tens of millions of node visits).
//
// The cache is only installed around an analysis-only scan (see
// materializeLoopExits) and is dropped before any graph mutation, so a cached
// answer always describes the live CFG. Methods whose loop analysis can mutate
// node state (protected-retry boundaries) keep the cache disabled; see
// loopCacheSafe.
type loopBodyKey struct {
	loop    *core.Node
	start   *core.Node
	exclude bool
}

type loopExitKey struct {
	loop      *core.Node
	start     *core.Node
	reducible bool
}

type loopAnalysisCache struct {
	bodies map[loopBodyKey]*utils2.Set[*core.Node]
	exits  map[loopExitKey]*core.Node
}

func newLoopAnalysisCache() *loopAnalysisCache {
	return &loopAnalysisCache{
		bodies: map[loopBodyKey]*utils2.Set[*core.Node]{},
		exits:  map[loopExitKey]*core.Node{},
	}
}

// loopBaseEntry is an immutable topology-only loop body plus any candidate
// nodes whose protected-retry augmentation can change it.
type loopBaseEntry struct {
	body           *utils2.Set[*core.Node]
	protectedNodes []*core.Node
}

// loopCacheSafe reports whether circleElementSet is a pure function of the
// current graph. Its protected-retry augmentation mutates tr.ProtectedEnd and
// depends on that field on a later call, so reuse is only valid when the method
// has no protected ranges at all.
func (s *RewriteManager) loopCacheSafe() bool {
	if s == nil || s.DominatorMap == nil || len(s.TryNodes) != 0 || len(s.originalHandlers) != 0 {
		return false
	}

	dirty := func(n *core.Node) bool {
		return n != nil && (n.HasProtectedRange || n.SharedProtectedHandler ||
			n.ProtectedEnd != nil || len(n.SharedProtectedRanges) != 0)
	}
	if dirty(s.RootNode) {
		return false
	}
	for parent, children := range s.DominatorMap {
		if dirty(parent) {
			return false
		}
		for _, child := range children {
			if dirty(child) {
				return false
			}
		}
	}
	return true
}

// loopBody returns the loop body, reusing the current analysis cache when one is
// installed. A nil manager or cache preserves the previous recompute behavior.
func (s *RewriteManager) loopBody(loop, start *core.Node, excludePreHeader bool) *utils2.Set[*core.Node] {
	if s == nil {
		return circleElementSet(loop, start, nil, excludePreHeader)
	}
	key := loopBodyKey{loop: loop, start: start, exclude: excludePreHeader}
	if s.loopCache != nil {
		// Analysis-only scan: the final set is safe to share because the method
		// has no protected retry boundaries.
		if body, ok := s.loopCache.bodies[key]; ok {
			return body
		}
		body := circleElementSetWithDomInto(loop, start, s.DominatorMap, s.currentDominateIndex(), excludePreHeader, &s.loopScratch)
		s.loopCache.bodies[key] = body
		return body
	}
	if s.loopBases == nil {
		return circleElementSetWithDomInto(loop, start, s.DominatorMap, s.currentDominateIndex(), excludePreHeader, &s.loopScratch)
	}
	// Protected methods keep the final set uncached because the augmentation
	// mutates ProtectedEnd, but the topology-only base body is immutable and
	// can be reused across rewrite steps.
	entry, ok := s.loopBases[key]
	if !ok {
		body := circleBaseBodyWithDomInto(loop, start, s.DominatorMap, s.currentDominateIndex(), excludePreHeader, &s.loopScratch)
		entry = loopBaseEntry{body: body, protectedNodes: collectProtectedRetryNodes(body)}
		s.loopBases[key] = entry
	}
	return augmentCircleBodyWithNodes(entry.body, loop, entry.protectedNodes)
}

// currentDominateIndex returns the cached child->parent query for the current
// DominatorMap. Topology refreshes invalidate it; callers must therefore not
// retain it across refreshDominatorsShared.
func (s *RewriteManager) currentDominateIndex() *utils.DominateIndex {
	if s == nil || s.DominatorMap == nil || s.domMapVersion == 0 {
		return nil
	}
	if s.domIndex == nil {
		s.domIndex = utils.NewDominateIndex(s.DominatorMap)
		s.domIndexVersion = s.domMapVersion
		return s.domIndex
	}
	if s.domIndexVersion != s.domMapVersion {
		s.domIndex.Reset(s.DominatorMap)
		s.domIndexVersion = s.domMapVersion
	}
	return s.domIndex
}

func (s *RewriteManager) ownsNode(loop, node *core.Node) bool {
	if s == nil {
		return false
	}
	if index := s.currentDominateIndex(); index != nil {
		return index.IsDominate(loop, node)
	}
	return utils.IsDominate(s.DominatorMap, loop, node)
}

// nodeLive reports whether a node belongs to the current statement dominator
// snapshot. It avoids rebuilding the dominator's node set for every
// exclusive-terminal test; nil means the caller must build its own live set.
func (s *RewriteManager) nodeLive() func(*core.Node) bool {
	if s == nil || s.dominance == nil || s.dominance.snapshot == nil || s.dominance.root != s.RootNode {
		return nil
	}
	index := s.dominance.snapshot.index
	return func(n *core.Node) bool {
		if n == nil {
			return false
		}
		_, ok := index[n]
		return ok
	}
}

func (s *RewriteManager) clearLoopBases() {
	if s != nil && s.loopBases != nil {
		clear(s.loopBases)
	}
}

// invalidateLoopBasesAfterTopology keeps cached base bodies whose loop region
// was untouched. For a reducible method the body is contained in the loop
// header's dominator subtree, so a change outside that subtree and its
// immediate adjacency cannot alter the body. Added or removed nodes and
// irreducible methods invalidate conservatively.
func (s *RewriteManager) invalidateLoopBasesAfterTopology(state *statementDominanceState) {
	if s == nil || s.loopBases == nil || state == nil || !state.topologyChanged || len(s.loopBases) == 0 {
		return
	}
	if state.diff.addedOrRemoved || !s.LoopRegionReducible || s.DominatorMap == nil {
		clear(s.loopBases)
		return
	}
	index := utils.NewDominateIndex(s.DominatorMap)
	for key := range s.loopBases {
		loop := key.loop
		if loop == nil {
			delete(s.loopBases, key)
			continue
		}
		invalid := false
		for _, changed := range state.diff.changed {
			if changed == loop || index.IsDominate(loop, changed) {
				invalid = true
				break
			}
		}
		if !invalid {
			for _, neighbor := range state.diff.neighbors {
				if neighbor == loop || index.IsDominate(loop, neighbor) {
					invalid = true
					break
				}
			}
		}
		if invalid {
			delete(s.loopBases, key)
		}
	}
}

// searchLoopEnd returns the loop's normal exit, reusing the current analysis
// cache when one is installed.
func (s *RewriteManager) searchLoopEnd(loop, start *core.Node, reducible bool) *core.Node {
	if s == nil {
		return searchCircleEndNode(loop, start, nil, reducible)
	}
	if s.loopCache == nil {
		// No memo, but still reuse the manager's base-traversal scratch.
		return searchCircleEndNodeInBody(loop, start, s.loopBody(loop, start, reducible), s.DominatorMap, reducible, s.nodeLive(), &s.switchOnly)
	}
	key := loopExitKey{loop: loop, start: start, reducible: reducible}
	if end, ok := s.loopCache.exits[key]; ok {
		return end
	}
	end := searchCircleEndNodeInBody(loop, start, s.loopBody(loop, start, reducible), s.DominatorMap, reducible, s.nodeLive(), &s.switchOnly)
	s.loopCache.exits[key] = end
	return end
}

func (manager *RewriteManager) bindSwitchLoopExits(doWhileSt *statements.DoWhileStatement, contains func(*core.Node) bool, endNodes []*core.Node) {
	for transfer, e := range manager.switchBreaks {
		if !contains(e.owner) || !slices.Contains(endNodes, e.destination) {
			continue
		}
		if doWhileSt.Label == "" {
			doWhileSt.Label = manager.NewLoopLabel()
		}
		transfer.RetargetSourceTransfer("break", doWhileSt.Label)
		delete(manager.switchBreaks, transfer)
	}
}

// circleElementSet computes the loop body for the loop whose header is circleNode (its original header
// retained as loopStart). It reverse-BFS's from the back-edge sources (nodes whose Next includes
// circleNode), stopping at circleNode, so post-loop code is excluded.
//
// excludePreHeader controls SEED selection. The default (false) seeds from EVERY predecessor of
// circleNode — the historical behavior, kept verbatim for the loop BODY because real-world IRREDUCIBLE
// loops (e.g. ant CBZip2OutputStream.hbMakeCodeLengths) depend on that over-approximation and collapse
// ("has circle") if any seed is dropped. When excludePreHeader is true (used ONLY by the exit/loopEnd
// search of a REDUCIBLE method, see searchCircleEndNode) it drops genuine pre-header FORWARD entry edges
// so the exit of a reducible nested loop is computed from the tight body instead of leaking into the
// enclosing loop.
func circleElementSet(circleNode *core.Node, loopStart *core.Node, domTree map[*core.Node][]*core.Node, excludePreHeader bool) *utils2.Set[*core.Node] {
	return circleElementSetInto(circleNode, loopStart, domTree, excludePreHeader, nil)
}

// loopElementScratch reuses the index map, node slices, successor buffer, and
// CSR reverse-adjacency slab across one method's loop-body queries. The returned
// set never aliases scratch storage, so cached bodies stay independent. Only a
// single RewriteManager uses a scratch instance, and rewriter analysis is sequential.
type loopElementScratch struct {
	index      map[*core.Node]int
	nodes      []*core.Node
	incoming   []int
	discovered []bool
	edgeFrom   []int
	edgeTo     []int
	revOffsets []int
	revEdges   []int
	succBuf    []*core.Node
	stackIdx   []int
	bfsQueue   []int
}

func (s *loopElementScratch) reset() {
	if s.index == nil {
		s.index = make(map[*core.Node]int, 64)
		s.nodes = make([]*core.Node, 0, 64)
		s.incoming = make([]int, 0, 64)
		s.discovered = make([]bool, 0, 64)
	} else {
		clear(s.index)
		s.nodes = s.nodes[:0]
		s.incoming = s.incoming[:0]
		s.discovered = s.discovered[:0]
	}
	s.edgeFrom = s.edgeFrom[:0]
	s.edgeTo = s.edgeTo[:0]
	s.stackIdx = s.stackIdx[:0]
	s.bfsQueue = s.bfsQueue[:0]
}

func (s *loopElementScratch) reachabilitySuccessors(node *core.Node) []*core.Node {
	if node.HideNext == nil && len(node.ExtraHideNext) == 0 {
		return node.Next
	}
	out := append(s.succBuf[:0], node.Next...)
	if node.HideNext != nil && !slices.Contains(out, node.HideNext) {
		out = append(out, node.HideNext)
	}
	for _, h := range node.ExtraHideNext {
		if h != nil && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	s.succBuf = out
	return out
}

// circleElementSetInto is circleElementSet with optional reused scratch storage.
func circleElementSetInto(circleNode *core.Node, loopStart *core.Node, domTree map[*core.Node][]*core.Node, excludePreHeader bool, scratch *loopElementScratch) *utils2.Set[*core.Node] {
	return circleElementSetWithDomInto(circleNode, loopStart, domTree, nil, excludePreHeader, scratch)
}

func circleElementSetWithDomInto(circleNode *core.Node, loopStart *core.Node, domTree map[*core.Node][]*core.Node, domIndex *utils.DominateIndex, excludePreHeader bool, scratch *loopElementScratch) *utils2.Set[*core.Node] {
	return augmentCircleBody(circleBaseBodyWithDomInto(circleNode, loopStart, domTree, domIndex, excludePreHeader, scratch), circleNode)
}

// circleBaseBodyInto builds the loop body from topology alone. Protected-retry
// boundaries are applied separately so this result can be cached and shared:
// only the augmentation mutates ProtectedEnd.
func circleBaseBodyInto(circleNode *core.Node, loopStart *core.Node, domTree map[*core.Node][]*core.Node, excludePreHeader bool, scratch *loopElementScratch) *utils2.Set[*core.Node] {
	return circleBaseBodyWithDomInto(circleNode, loopStart, domTree, nil, excludePreHeader, scratch)
}

func circleBaseBodyWithDomInto(circleNode *core.Node, loopStart *core.Node, domTree map[*core.Node][]*core.Node, domIndex *utils.DominateIndex, excludePreHeader bool, scratch *loopElementScratch) *utils2.Set[*core.Node] {
	if scratch == nil {
		scratch = &loopElementScratch{}
	}
	sc := scratch
	sc.reset()
	// Step 1: collect all nodes reachable from loopStart and record edges once
	// into flat scratch slices so reverse CSR adjacency requires zero per-node
	// heap allocations and zero repeat successor materializations.
	indexOf := func(node *core.Node) int {
		if index, ok := sc.index[node]; ok {
			return index
		}
		index := len(sc.nodes)
		sc.index[node] = index
		sc.nodes = append(sc.nodes, node)
		sc.incoming = append(sc.incoming, 0)
		sc.discovered = append(sc.discovered, false)
		return index
	}
	startIndex := indexOf(loopStart)
	sc.discovered[startIndex] = true
	sc.stackIdx = append(sc.stackIdx[:0], startIndex)
	for len(sc.stackIdx) > 0 {
		u := sc.stackIdx[len(sc.stackIdx)-1]
		sc.stackIdx = sc.stackIdx[:len(sc.stackIdx)-1]
		succs := sc.reachabilitySuccessors(sc.nodes[u])
		for _, next := range succs {
			nextIndex := indexOf(next)
			sc.incoming[nextIndex]++
			sc.edgeFrom = append(sc.edgeFrom, u)
			sc.edgeTo = append(sc.edgeTo, nextIndex)
			if !sc.discovered[nextIndex] {
				sc.discovered[nextIndex] = true
				sc.stackIdx = append(sc.stackIdx, nextIndex)
			}
		}
	}
	n := len(sc.nodes)
	m := len(sc.edgeTo)
	if cap(sc.revOffsets) < n+1 {
		sc.revOffsets = make([]int, n+1)
	} else {
		sc.revOffsets = sc.revOffsets[:n+1]
	}
	if cap(sc.revEdges) < m {
		sc.revEdges = make([]int, m)
	} else {
		sc.revEdges = sc.revEdges[:m]
	}
	sc.revOffsets[0] = 0
	for i := 0; i < n; i++ {
		sc.revOffsets[i+1] = sc.revOffsets[i] + sc.incoming[i]
		sc.incoming[i] = sc.revOffsets[i]
	}
	for e := 0; e < m; e++ {
		target := sc.edgeTo[e]
		pos := sc.incoming[target]
		sc.revEdges[pos] = sc.edgeFrom[e]
		sc.incoming[target] = pos + 1
	}

	// Step 2: find back-edge sources — reachable nodes whose successors include
	// circleNode, i.e. exactly the reverse-CSR neighbors of circleIndex.
	visited := sc.discovered
	for i := range visited {
		visited[i] = false
	}
	queue := sc.bfsQueue[:0]
	circleIndex, circleIndexed := sc.index[circleNode]
	if circleIndexed {
		visited[circleIndex] = true
	}
	// Dominance antisymmetry (Cooper/Harvey/Kennedy; Dragon book 9.6): a node m != h
	// that strictly dominates the header h lies on every entry path to h, so it is an
	// enclosing construct or earlier code and can never belong to the body of the loop
	// headed by h, reducible or not.
	var strictDominatorsOfHeader map[*core.Node]struct{}
	hasStrictDomFilter := false
	isStrictDominator := func(candidate *core.Node) bool {
		if domTree == nil || excludePreHeader || candidate == circleNode {
			return false
		}
		if domIndex != nil {
			return domIndex.IsDominate(candidate, circleNode)
		}
		if strictDominatorsOfHeader == nil {
			parent := make(map[*core.Node]*core.Node, len(domTree))
			for dominator, dominated := range domTree {
				for _, child := range dominated {
					parent[child] = dominator
				}
			}
			strictDominatorsOfHeader = map[*core.Node]struct{}{}
			for up, steps := parent[circleNode], 0; up != nil && steps <= len(parent); up, steps = parent[up], steps+1 {
				if up == circleNode {
					break
				}
				strictDominatorsOfHeader[up] = struct{}{}
			}
		}
		_, ok := strictDominatorsOfHeader[candidate]
		return ok
	}
	dominates := func(a, b *core.Node) bool {
		if domIndex != nil {
			return domIndex.IsDominate(a, b)
		}
		return utils.IsDominate(domTree, a, b)
	}
	if circleIndexed {
		for _, index := range sc.revEdges[sc.revOffsets[circleIndex]:sc.revOffsets[circleIndex+1]] {
			if index == circleIndex || visited[index] {
				continue
			}
			node := sc.nodes[index]
			if excludePreHeader && !dominates(circleNode, node) {
				// Drop forward pre-header entry edges on reducible CFGs so reverse
				// reachability does not leak through the pre-header into an outer loop.
				continue
			}
			if domTree != nil && !excludePreHeader && !dominates(circleNode, node) {
				hasStrictDomFilter = true
				if isStrictDominator(node) {
					continue
				}
			}
			visited[index] = true
			queue = append(queue, index)
		}
	}
	for head := 0; head < len(queue); head++ {
		u := queue[head]
		for _, pred := range sc.revEdges[sc.revOffsets[u]:sc.revOffsets[u+1]] {
			if pred == circleIndex || visited[pred] {
				continue
			}
			if hasStrictDomFilter && isStrictDominator(sc.nodes[pred]) {
				continue
			}
			visited[pred] = true
			queue = append(queue, pred)
		}
	}
	// Publish the closure as the cached set. The queue length is the exact
	// result size (minus the header itself), so the set map is allocated once
	// with the right capacity instead of growing from a guess.
	result := make(map[*core.Node]struct{}, len(queue)+1)
	result[circleNode] = struct{}{}
	for _, index := range queue {
		result[sc.nodes[index]] = struct{}{}
	}
	return utils2.NewSetFromMap(result)
}

func nodeIsProtectedRetryCandidate(n *core.Node) bool {
	if n == nil {
		return false
	}
	if n.HasProtectedRange || n.SharedProtectedHandler || n.ProtectedEnd != nil || len(n.SharedProtectedRanges) != 0 {
		return true
	}
	if middle, ok := n.Statement.(*statements.MiddleStatement); ok && middle != nil && middle.Flag == statements.MiddleTryStart {
		return true
	}
	return false
}

// collectProtectedRetryNodes extracts the typically 0–2 nodes in body that can
// participate in protected-retry augmentation, sorted by Node.Id for determinism.
func collectProtectedRetryNodes(body *utils2.Set[*core.Node]) []*core.Node {
	if body == nil {
		return nil
	}
	var out []*core.Node
	body.ForEach(func(n *core.Node) {
		if nodeIsProtectedRetryCandidate(n) {
			out = append(out, n)
		}
	})
	for i := 1; i < len(out); i++ {
		cur := out[i]
		j := i - 1
		for j >= 0 && out[j].Id > cur.Id {
			out[j+1] = out[j]
			j--
		}
		out[j+1] = cur
	}
	return out
}

// loopBodyHasProtectedRetry reports whether any body node can participate in
// the protected-retry augmentation. The augmentation is a no-op otherwise.
func loopBodyHasProtectedRetry(body *utils2.Set[*core.Node]) bool {
	has := false
	body.ForEachWhile(func(n *core.Node) bool {
		if nodeIsProtectedRetryCandidate(n) {
			has = true
			return false
		}
		return true
	})
	return has
}

func cloneNodeSetWithList(src *utils2.Set[*core.Node]) (*utils2.Set[*core.Node], []*core.Node) {
	return src.CloneWithList()
}

// augmentCircleBody applies the protected-retry paths on a private copy when
// needed. The base set stays immutable and cacheable; running the augmentation
// every query preserves its ProtectedEnd side effects.
func augmentCircleBody(base *utils2.Set[*core.Node], circleNode *core.Node) *utils2.Set[*core.Node] {
	return augmentCircleBodyWithNodes(base, circleNode, collectProtectedRetryNodes(base))
}

func augmentCircleBodyIf(base *utils2.Set[*core.Node], circleNode *core.Node, protected bool) *utils2.Set[*core.Node] {
	if !protected {
		return base
	}
	return augmentCircleBodyWithNodes(base, circleNode, collectProtectedRetryNodes(base))
}

func augmentCircleBodyWithNodes(base *utils2.Set[*core.Node], circleNode *core.Node, protectedNodes []*core.Node) *utils2.Set[*core.Node] {
	if len(protectedNodes) == 0 {
		return base
	}
	finalSet := base
	cloned := false
	addNode := func(node *core.Node) {
		if finalSet.Has(node) {
			return
		}
		if !cloned {
			finalSet = base.Clone()
			cloned = true
		}
		finalSet.Add(node)
	}
	// A retry may return to the header only through its catch. The synthetic
	// try node represents exceptional edges at region entry, so reverse reachability
	// alone omits the successful protected path. Include that path up to the
	// exception table's exclusive end; otherwise the first protected store is
	// mistaken for the loop exit and moved outside the handler.
	for _, tr := range protectedNodes {
		if closed := protectedRetryClosedRegion(tr, circleNode, finalSet); closed != nil {
			for _, node := range closed.path {
				addNode(node)
			}
			if closed.continuation != nil {
				tr.ProtectedEnd = closed.continuation
			}
			continue
		}
		if monitorPath := protectedMonitorLoopExitNodes(tr, circleNode, finalSet); len(monitorPath) > 0 {
			for _, node := range monitorPath {
				addNode(node)
			}
			continue
		}

		end := tr.ProtectedEnd
		if end == nil {
			continue
		}
		for seen := map[*core.Node]bool{}; end != nil && !seen[end]; {
			seen[end] = true
			if _, jump := end.Statement.(*statements.GOTOStatement); !jump || len(end.Next) != 1 {
				break
			}
			end = end.Next[0]
		}
		if !hasPrivateRetryHandler(tr, finalSet) {
			continue
		}
		if tr.SharedProtectedHandler {
			if path, boundaries := splitRetryProtectedFrontiers(tr, circleNode); len(boundaries) > 1 {
				for _, node := range path {
					addNode(node)
				}
				continue
			}
		}
		if path, boundary := protectedRetryBranchPrefix(tr, circleNode); boundary != nil {
			tr.ProtectedEnd = boundary
			for _, n := range path {
				addNode(n)
			}
			continue
		}
		var path []*core.Node
		reachedEnd := false
		seen := map[*core.Node]bool{}
		var visit func(*core.Node)
		visit = func(n *core.Node) {
			if n == end {
				// The return PC is outside the protected interval, but folded
				// operand calls can still belong entirely to this private try.
				if protectedRetryFoldedReturn(tr, n) {
					path = append(path, n)
				}
				reachedEnd = true
				return
			}
			if n == nil || n == circleNode || n.IsCatchStart || seen[n] {
				return
			}
			seen[n] = true
			path = append(path, n)
			for _, next := range loopAnalysisSuccessors(n) {
				visit(next)
			}
		}
		for _, next := range tr.Next {
			if !next.IsCatchStart {
				visit(next)
			}
		}
		if !reachedEnd {
			// Boolean/if reduction can remove the old exclusive-end node.
			// Re-establish only a private straight-line protected prefix from
			// original PC witnesses, then retain its current boundary for later
			// break/continue materialization. IDs and dangling pointers are not
			// evidence that a throwing store lies outside the retry's try.
			if prefix, boundary := protectedRetryPrefix(tr, circleNode); boundary != nil {
				tr.ProtectedEnd = boundary
				path, reachedEnd = prefix, true
			}
		}
		if reachedEnd {
			for _, n := range path {
				addNode(n)
			}
		}
	}
	return finalSet
}

func protectedRetryPrefix(tr, header *core.Node) ([]*core.Node, *core.Node) {
	if tr == nil || !tr.HasProtectedRange || tr.ProtectedStartPC < 0 || tr.ProtectedEndPC <= tr.ProtectedStartPC {
		return nil, nil
	}
	var first *core.Node
	for _, next := range tr.Next {
		if next != nil && !next.IsCatchStart {
			if first != nil {
				return nil, nil
			}
			first = next
		}
	}
	var prefix []*core.Node
	previous, pc := tr, tr.ProtectedStartPC-1
	for current := first; len(prefix) < 32; {
		if current == nil || current == header || current.IsCatchStart || current.IsJmp || !current.HasOriginPC || current.OriginPC <= pc {
			return nil, nil
		}
		if current.OriginPC >= tr.ProtectedEndPC {
			if len(prefix) != 0 {
				return prefix, current
			}
			return nil, nil
		}
		if current.OriginPC < tr.ProtectedStartPC || len(current.Source) != 1 || current.Source[0] != previous || len(current.Next) != 1 {
			return nil, nil
		}
		switch current.Statement.(type) {
		case *statements.AssignStatement, *statements.ExpressionStatement:
		default:
			return nil, nil
		}
		prefix = append(prefix, current)
		previous, pc, current = current, current.OriginPC, current.Next[0]
	}
	return nil, nil
}

// A private retry can leave the protected range from several conditional
// branches. Reverse reachability from its catch misses those successful paths.
// Prove the entire acyclic protected subgraph by original PCs, including each
// branch and its operands' statement, and require every normal exit to reach
// the same unprotected continuation. No foreign entry, nested container,
// unwitnessed statement, back edge or unresolved exit is admitted.
func protectedRetryBranchPrefix(tr, header *core.Node) ([]*core.Node, *core.Node) {
	if tr == nil || !tr.HasProtectedRange || tr.ProtectedStartPC < 0 || tr.ProtectedEndPC <= tr.ProtectedStartPC {
		return nil, nil
	}
	ranges := tr.SharedProtectedRanges
	endPC := tr.ProtectedEndPC
	if tr.SharedProtectedHandler {
		if len(ranges) < 2 || len(ranges) > 32 {
			return nil, nil
		}
		handler, catchType := ranges[0].HandlerPc, ranges[0].CatchType
		previousEnd := tr.ProtectedStartPC
		for _, row := range ranges {
			if row.HandlerPc != handler || row.CatchType != catchType || int(row.StartPc) < previousEnd || row.EndPc <= row.StartPc {
				return nil, nil
			}
			previousEnd = int(row.EndPc)
		}
		if int(ranges[0].StartPc) != tr.ProtectedStartPC {
			return nil, nil
		}
		endPC = previousEnd
	}
	covered := func(pc int) bool {
		if !tr.SharedProtectedHandler {
			return pc >= tr.ProtectedStartPC && pc < endPC
		}
		for _, row := range ranges {
			if pc >= int(row.StartPc) && pc < int(row.EndPc) {
				return true
			}
		}
		return false
	}
	var first *core.Node
	for _, next := range tr.Next {
		if next != nil && !next.IsCatchStart {
			if first != nil {
				return nil, nil
			}
			first = next
		}
	}

	state := map[*core.Node]int{}
	var path []*core.Node
	var boundary *core.Node
	var visit func(*core.Node) bool
	visit = func(n *core.Node) bool {
		if n == nil || n == header || n.IsCatchStart || n.IsJmp || !n.HasOriginPC {
			return false
		}
		if n.OriginPC >= endPC {
			seen := map[*core.Node]bool{}
			for {
				if _, jump := n.Statement.(*statements.GOTOStatement); !jump {
					break
				}
				if seen[n] || len(n.Next) != 1 {
					return false
				}
				seen[n] = true
				n = n.Next[0]
				if n == nil || n == header || n.IsCatchStart || !n.HasOriginPC || n.OriginPC < endPC {
					return false
				}
			}
			if boundary != nil && boundary != n {
				return false
			}
			boundary = n
			return true
		}
		if n.OriginPC < tr.ProtectedStartPC || state[n] == 1 || len(state) >= 32 {
			return false
		}
		if state[n] == 2 {
			return true
		}
		if !covered(n.OriginPC) {
			if _, transfer := n.Statement.(*statements.GOTOStatement); !transfer {
				return false
			}
		}
		switch n.Statement.(type) {
		case *statements.ConditionStatement:
			if len(n.Next) != 2 {
				return false
			}
		case *statements.AssignStatement, *statements.ExpressionStatement, *statements.GOTOStatement:
			if len(n.Next) != 1 {
				return false
			}
		default:
			return false
		}
		state[n] = 1
		path = append(path, n)
		for _, next := range n.Next {
			if !visit(next) {
				return false
			}
		}
		state[n] = 2
		return true
	}
	if !visit(first) || boundary == nil || len(path) == 0 {
		return nil, nil
	}
	for _, n := range path {
		for _, source := range n.Source {
			if source != tr && state[source] != 2 {
				return nil, nil
			}
		}
	}

	return path, boundary
}

func hasPrivateRetryHandler(tr *core.Node, body *utils2.Set[*core.Node]) bool {
	for _, next := range tr.Next {
		if next != nil && next.IsCatchStart && body.Has(next) {
			// A shared finally cleanup may coexist with a private retry catch;
			// a retry handler with alternate entries cannot prove this region.
			if !hasSharedCatchEntry(tr) || (!next.SharedProtectedHandler &&
				len(next.Source) == 1 && next.Source[0] == tr) {
				return true
			}
			if len(next.Source) == 1 && next.Source[0] == tr {
				if splitRetryHandlerOwnershipClosed(tr, next) {
					if _, boundaries := splitRetryProtectedFrontiers(tr, nil); len(boundaries) > 1 {
						return true
					}
				}
				if _, boundary := protectedRetryBranchPrefix(tr, nil); boundary != nil {
					return true
				}
			}
		}
	}
	return false
}

func protectedRetryContinuations(body *utils2.Set[*core.Node], header *core.Node) map[*core.Node]bool {
	// A loop with no protected region cannot have a retry continuation. Check
	// the body in place instead of materializing body.List() (a body-sized
	// allocation on every exit query) just to discover that.
	hasProtected := false
	body.ForEachWhile(func(n *core.Node) bool {
		if n != nil && (n.HasProtectedRange || n.SharedProtectedHandler ||
			n.ProtectedEnd != nil || len(n.SharedProtectedRanges) != 0) {
			hasProtected = true
			return false
		}
		return true
	})
	if !hasProtected {
		return nil
	}
	exits := map[*core.Node]bool{}
	body.ForEachWhile(func(tr *core.Node) bool {
		if closed := protectedRetryClosedRegion(tr, header, body); closed != nil && closed.continuation != nil && !body.Has(closed.continuation) {
			exits[closed.continuation] = true
			return true
		}
		if !hasPrivateRetryHandler(tr, body) {
			return true
		}
		prefix, boundary := protectedRetryPrefix(tr, header)
		if branch, exit := protectedRetryBranchPrefix(tr, header); exit != nil {
			prefix, boundary = branch, exit
		}
		if boundary == nil || body.Has(boundary) {
			return true
		}
		complete := true
		for _, node := range prefix {
			complete = complete && body.Has(node)
		}
		if complete {
			exits[boundary] = true
		}
		return true
	})
	return exits
}

func loopAnalysisSuccessors(node *core.Node) []*core.Node {
	if node.HideNext != nil && len(node.Next) == 0 {
		return []*core.Node{node.HideNext}
	}
	return node.Next
}

// loopReachabilitySuccessors extends loopAnalysisSuccessors with propagated
// ExtraHideNext targets from absorbed break leaves so enclosing-loop body
// discovery (circleBaseBodyInto) continues to see paths returning to the loop
// header via a switch merge without exposing already-structured inner breaks as
// rewritable direct exits in searchCircleEndNodeInBody.
func loopReachabilitySuccessors(node *core.Node) []*core.Node {
	if node.HideNext == nil && len(node.ExtraHideNext) == 0 {
		return node.Next
	}
	if len(node.Next) == 0 && len(node.ExtraHideNext) == 0 {
		return []*core.Node{node.HideNext}
	}
	out := make([]*core.Node, 0, len(node.Next)+1+len(node.ExtraHideNext))
	out = append(out, node.Next...)
	if node.HideNext != nil && !slices.Contains(out, node.HideNext) {
		out = append(out, node.HideNext)
	}
	for _, h := range node.ExtraHideNext {
		if h != nil && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// isReducibleCFG reports whether the (pristine) CFG rooted at root is a reducible flow graph, using the
// Dragon-book characterization: partition edges into back edges and forward edges, where a back edge is
// any m->s whose head s DOMINATES its tail m; the graph is reducible iff the remaining forward edges
// form a DAG (removing the back edges leaves no cycle).
//
// We must NOT approximate "back edge" by bytecode/Id order: node Id is a per-node ordinal that does not
// honour control-flow topology — control-flow SINKS like the synthetic `end` node and early `return`
// nodes get LOW Ids even though every edge into them is a forward edge to a terminal. An Id-based
// "retreating edge" test therefore flags e.g. `return var -> end` as retreating and, because `end` does
// not dominate the return, misreports a perfectly reducible nested loop with an early return (Sieve of
// Eratosthenes guarded by `if (n < 2) return 0;`) as irreducible. Dominance-based back-edge detection
// avoids that entirely.
//
// Must be called BEFORE RebuildLoopNode so every node is an original node and the dominator relation is
// not yet perturbed by do-while wrappers or break/continue edges.
func isReducibleCFG(root *core.Node, domTree map[*core.Node][]*core.Node) bool {
	allNodes := []*core.Node{}
	seen := map[*core.Node]bool{}
	core.WalkGraph[*core.Node](root, func(n *core.Node) ([]*core.Node, error) {
		if !seen[n] {
			seen[n] = true
			allNodes = append(allNodes, n)
		}
		return n.Next, nil
	})
	// forward = every edge except back edges (head dominates tail; this also covers self loops because a
	// node always dominates itself).
	domIndex := utils.NewDominateIndex(domTree)
	forward := map[*core.Node][]*core.Node{}
	for _, m := range allNodes {
		for _, s := range m.Next {
			if domIndex.IsDominate(s, m) {
				continue
			}
			forward[m] = append(forward[m], s)
		}
	}
	// Iterative three-colour DFS cycle detection over the forward subgraph (iterative to avoid blowing
	// the stack on large methods). A grey-target edge means a remaining cycle => irreducible.
	const (
		white = 0
		grey  = 1
		black = 2
	)
	color := map[*core.Node]int{}
	type frame struct {
		node *core.Node
		idx  int
	}
	for _, start := range allNodes {
		if color[start] != white {
			continue
		}
		color[start] = grey
		stack := []frame{{start, 0}}
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			succ := forward[top.node]
			if top.idx < len(succ) {
				s := succ[top.idx]
				top.idx++
				switch color[s] {
				case grey:
					return false
				case white:
					color[s] = grey
					stack = append(stack, frame{s, 0})
				}
			} else {
				color[top.node] = black
				stack = stack[:len(stack)-1]
			}
		}
	}
	return true
}

func searchCircleEndNode(circleNode *core.Node, loopStart *core.Node, domTree map[*core.Node][]*core.Node, reducible bool) *core.Node {
	// For a reducible method, use the pre-header-excluding body so a nested loop's exit is computed from
	// its tight body (Bug Q): with the legacy over-approximated body, the reverse-BFS leaks through this
	// loop's exit into the enclosing loop, making the only out-node the OUTER exit, so the inner loop
	// never gets its `else{break}` and becomes a non-terminating do-while(true). Irreducible methods keep
	// the legacy body to avoid collapsing the loop. The LOOP BODY itself always stays on the legacy path
	// (getCircleElementSet); only this exit search prunes pre-headers.
	return searchCircleEndNodeInBody(circleNode, loopStart, circleElementSet(circleNode, loopStart, domTree, reducible), domTree, reducible, nil, nil)
}

// searchCircleEndNodeInBody is searchCircleEndNode with a caller-supplied loop
// body, so the analysis cache can reuse one body across the exit query, the
// ownership query, and the retry-continuation query.
func searchCircleEndNodeInBody(circleNode *core.Node, loopStart *core.Node, elementSet *utils2.Set[*core.Node], domTree map[*core.Node][]*core.Node, reducible bool, live func(*core.Node) bool, only *switchOnlyCache) *core.Node {
	outNodes := []*core.Node{}
	elementSet.ForEach(func(node *core.Node) {
		for _, n := range loopAnalysisSuccessors(node) {
			if !elementSet.Has(n) {
				// An exception-handler entry (catch / finally-desugar / try-with-resources suppress
				// handler) is reached ONLY via the exception edge, never as a normal loop exit. Counting
				// it as an out-edge fabricates a spurious second exit for a loop whose body contains a
				// try-start: the generic multi-exit merge below then collapses the real fall-out exit and
				// the handler into their shared post-dominator (typically the method's `return`), so
				// loopEnd is wrong, the normal exit edge never becomes a `break`, and the loop degrades to
				// a non-terminating do-while(true) with the post-loop continuation absorbed into the body
				// (Bug U second form: try-with-resources + finally whose body is a loop). Exclude handler
				// edges so the tight fall-out exit is found.=1.
				if n.IsCatchStart {
					continue
				}
				outNodes = append(outNodes, n)
			}
		}
	})
	outNodes = NodeDeduplication(outNodes)
	if len(outNodes) == 0 {
		return nil
	}
	if len(outNodes) == 1 {
		// A private original throw is an abrupt arm, even when it is the
		// only boundary of an otherwise nonterminating loop. It has no
		// normal continuation that can be expressed by a generated break.
		if reducible && originalLoopThrowLeaf(outNodes[0]) && exclusiveTerminalLoopBranchWithLive(outNodes[0], circleNode, domTree, live) {
			return nil
		}
		return outNodes[0]
	}
	// Bug O — multi-exit loop: a nested loop that carries a labeled break/continue to an enclosing loop
	// has more than one out-edge (its own fall-out exit PLUS the secondary jump that escapes outward).
	// The generic merge below collapses those exits into their common post-dominator, which for
	// `for{ for{ if(..) continue outer; if(..){found=..; break outer;} } }` is the method's return, not
	// the inner loop's real exit — so the inner loop loses its fall-out target and the break-outer's
	// preceding assignment is dropped. Prefer the loop HEADER's own exit edge: the unique successor of
	// the header (loopStart) that lies OUTSIDE the tight loop body is the canonical while-style fall-out
	// exit, and the remaining out-edges are then correctly classified as labeled break/continue by
	// LoopJmpRewriter. Gated on a reducible method (the header is well-defined) and only when there is
	// genuine multi-exit ambiguity, so single-exit loops are byte-for-byte unchanged.
	if reducible {
		// Exit-specific effects precede a shared continuation. The
		// header's first effect is not the loop boundary: lifting it after
		// the loop imposes that effect on the other successful exit too.
		if shared := ownedSharedLoopExit(outNodes, circleNode, domTree); shared != nil {
			return shared
		}
		var nonTerminalOut []*core.Node
		for _, out := range outNodes {
			if IsEndNode(out) || exclusiveTerminalLoopBranchWithLive(out, circleNode, domTree, live) {
				continue
			}
			nonTerminalOut = append(nonTerminalOut, out)
		}
		if len(nonTerminalOut) >= 2 && len(nonTerminalOut) < len(outNodes) {
			if shared := ownedSharedLoopExitWithOptions(nonTerminalOut, circleNode, domTree, true); shared != nil {
				return shared
			}
		}
		var headerOut []*core.Node
		for _, n := range loopStart.Next {
			if n.IsCatchStart {
				continue
			}
			if !elementSet.Has(n) {
				headerOut = append(headerOut, n)
			}
		}
		// A successful nested search may return directly at its header's
		// false edge, while mismatch continues an outer loop through its
		// step. Keep that terminal arm inline; the step is the actual normal
		// continuation. Picking the return loses the outer-continue edge.
		if len(NodeDeduplication(headerOut)) == 1 {
			// A throwing header guard is an inline terminal arm when a
			// successful body exits to a shared normal continuation. Choosing
			// the throw as the loop boundary lifts the remaining candidate
			// checks (and their back edges) outside the loop.
			normalAlternative := false
			throwingHeader := terminalRegionOnlyThrows(headerOut[0])
			for _, out := range outNodes {
				if throwingHeader && out != headerOut[0] && !IsEndNode(out) && !exclusiveTerminalLoopBranchWithLive(out, circleNode, domTree, live) && loopExitCannotResumeOwner(out, circleNode) {
					normalAlternative = true
					break
				}
			}
			privateTerminal := exclusiveTerminalLoopBranchWithLive(headerOut[0], circleNode, domTree, live)
			if !privateTerminal || (!originalLoopThrowLeaf(headerOut[0]) && !normalAlternative && !hasEnclosingLoopContinuation(outNodes, circleNode, domTree)) {
				return headerOut[0]
			}
		}
	}
	// Early returns and terminal switch bodies are inline alternatives to a
	// loop continuation. Requiring a continuation to post-dominate them loses
	// ordinary breaks whenever a loop can also return early. Conversely, a
	// terminal case shared by fall-through labels must remain inside switch,
	// rather than becoming an enclosing-loop break that skips its effects.
	inlineCases := map[*core.Node]bool{}
	elementSet.ForEach(func(sw *core.Node) {
		middle, ok := sw.Statement.(*statements.MiddleStatement)
		if !ok || middle.Flag != statements.MiddleSwitch {
			return
		}
		jumpOnly, ok := only.targets(sw, middle)
		if !ok {
			return
		}
		for target, only := range jumpOnly {
			if target == sw.MergeNode && (sw.SwitchEmptyCaseMerge || sw.SwitchEmptyDefaultMerge) {
				continue
			}
			if !only {
				inlineCases[target] = true
			}
		}
	})
	var continuations []*core.Node
	protectedExits := map[*core.Node]bool{}
	if reducible {
		protectedExits = protectedRetryContinuations(elementSet, circleNode)
	}
	for _, out := range outNodes {
		if inlineCases[out] || IsEndNode(out) {
			continue
		}
		// A return shared by distinct branches can itself be the normal
		// continuation. A single-path return is already an inline terminal.
		// A retry catch's back edge is exceptional; the successful protected
		// prefix falls out normally at the exception table's exclusive end.
		// Its sole return may contain a downstream call outside that handler.
		// Keeping it as an inline early return absorbs that call into the try
		// and retries downstream exceptions. Only the private PC-proved path
		// may override the ordinary terminal-arm rule.
		if exclusiveTerminalLoopBranchWithLive(out, circleNode, domTree, live) && !protectedExits[out] {
			continue
		}
		continuations = append(continuations, out)
	}
	if len(continuations) == 0 {
		return nil
	}
	if len(continuations) == 1 {
		return continuations[0]
	}
	common := commonLoopExit(continuations)
	if reducible && common != nil && utils.IsDominate(domTree, common, circleNode) {
		// An enclosing loop header dominates this loop and can never serve as
		// its normal break target. Exclude private arms whose only exit resumes
		// that enclosing loop so the real post-loop continuation stays visible.
		var normal []*core.Node
		for _, out := range continuations {
			if exclusiveEnclosingTransferBranchWithLive(out, circleNode, domTree, live) {
				continue
			}
			normal = append(normal, out)
		}
		if len(normal) == 1 {
			return normal[0]
		}
		if len(normal) > 1 && len(normal) < len(continuations) {
			if refined := commonLoopExit(normal); refined != nil && !utils.IsDominate(domTree, refined, circleNode) {
				return refined
			}
		}
	}
	return common
}

// Shared handler entries describe split protected intervals, not one lexical
// try body. Leave those regions to the existing shared-handler structurer.
func hasSharedCatchEntry(node *core.Node) bool {
	if node.SharedProtectedHandler {
		return true
	}
	for _, next := range node.Next {
		if next.IsCatchStart && len(next.Source) > 1 {
			return true
		}
	}
	return false
}

func loopHasProvedProtectedRetry(manager *RewriteManager, loop *core.Node) bool {
	if len(loop.Next) == 0 {
		return false
	}
	body := manager.loopBody(loop, loop.Next[0], true)
	proved := false
	body.ForEachWhile(func(tr *core.Node) bool {
		if hasPrivateRetryHandler(tr, body) {
			if _, boundary := protectedRetryBranchPrefix(tr, loop); boundary != nil {
				proved = true
				return false
			}
		}
		return true
	})
	return proved
}

// A private retry's successful continuation can be structured before its try.
// Materialize that loop's exit before an if at this boundary consumes it; the
// continuation is outside the cyclic body but still owns the incoming exit.
func protectedRetryContinuationOwnsRewriteNode(manager *RewriteManager, loop, node *core.Node) bool {
	if loop == nil || node == nil || len(loop.Next) != 1 {
		return false
	}
	body := manager.loopBody(loop, loop.Next[0], true)
	return protectedRetryContinuations(body, loop)[node]
}

func protectedTryLoopHeader(manager *RewriteManager, node *core.Node) (*core.Node, []*core.Node) {
	if manager == nil || node == nil || !manager.LoopRegionReducible || !node.HasProtectedRange || node.ProtectedEndPC <= node.ProtectedStartPC {
		return nil, nil
	}
	middle, ok := node.Statement.(*statements.MiddleStatement)
	if !ok || middle.Flag != statements.MiddleTryStart {
		return nil, nil
	}
	var normal *core.Node
	handlers := []*core.Node{}
	for _, next := range node.Next {
		if next.IsCatchStart {
			handlers = append(handlers, next)
		} else if normal == nil {
			normal = next
		} else {
			return nil, nil
		}
	}
	if normal == nil || len(handlers) == 0 {
		return nil, nil
	}
	// A bounded walk proves that no handler reaches the loop header. Retrying
	// catches require the existing per-iteration try layout instead.
	seen := map[*core.Node]bool{}
	queue := append([]*core.Node{}, handlers...)
	for len(queue) > 0 {
		n := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if n == node {
			return nil, nil
		}
		if n == nil || seen[n] {
			continue
		}
		seen[n] = true
		if len(seen) > 512 {
			return nil, nil
		}
		queue = append(queue, n.Next...)
	}
	var backedges []*core.Node
	for _, source := range node.Source {
		if manager.ownsNode(node, source) {
			backedges = append(backedges, source)
		}
	}
	if len(backedges) == 0 {
		return nil, nil
	}
	return normal, backedges
}

// Loop passes can materialize an outer transfer before discovering its lexical
// placement inside an inner loop. Preserve the target identity at creation;
// a later inner pass qualifies that same transfer instead of interpreting its
// printed break/continue as an exit of the innermost loop.
type loopTransfer struct {
	target *core.Node
	kind   string
}

func (manager *RewriteManager) recordLoopTransfer(node, target *core.Node, kind string, sources ...*core.Node) {
	if manager.loopTransfers == nil {
		manager.loopTransfers = map[*core.Node]loopTransfer{}
	}
	manager.loopTransfers[node] = loopTransfer{target, kind}
	if len(sources) == 1 {
		// Qualify before a container captures the statement pointer. An
		// enclosing-header transfer keeps that exact destination even when
		// a preceding inner loop also dominates its continuation.
		for _, inner := range manager.WhileNode {
			if inner != target && manager.ownsNode(target, inner) && manager.ownsNode(inner, sources[0]) {
				manager.qualifyTargetTransfer(node, target, kind)
				break
			}
		}
	}

}
func (manager *RewriteManager) qualifyLoopTransfer(node, current *core.Node) {
	transfer, ok := manager.loopTransfers[node]
	if !ok || transfer.target == current || !manager.ownsNode(transfer.target, current) || !manager.ownsNode(current, node) {
		return
	}
	manager.qualifyTargetTransfer(node, transfer.target, transfer.kind)
}
func (manager *RewriteManager) qualifyTargetTransfer(node, target *core.Node, kind string) {
	loop, ok := target.Statement.(*statements.DoWhileStatement)
	if !ok || loop == nil {
		return
	}
	original, ok := node.Statement.(*statements.CustomStatement)
	if !ok || original == nil || original.ThrownValue != nil {
		return
	}
	if loop.Label == "" {
		loop.Label = manager.NewLoopLabel()
	}
	copy := *original
	copy.Name = ""
	copy.LoopTransferKind, copy.LoopTargetLabel = kind, loop.Label
	copy.StringFunc = func(*class_context.ClassContext) string { return kind + " " + loop.Label }
	copy.RetargetSourceTransfer(kind, loop.Label)
	node.Statement = &copy
}
