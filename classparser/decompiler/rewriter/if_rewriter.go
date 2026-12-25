package rewriter

import (
	"fmt"
	"slices"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	utils2 "github.com/yaklang/javajive/classparser/decompiler/utils"
	"github.com/yaklang/javajive/internal/utils"
)

type rewriterFunc func(statementManager *RewriteManager, node *core.Node) error

func ifBranchNodes(ifNode *core.Node) (trueNode, falseNode *core.Node) {
	if ifNode == nil {
		return nil, nil
	}
	if ifNode.TrueNode != nil {
		trueNode = ifNode.TrueNode()
	}
	if ifNode.FalseNode != nil {
		falseNode = ifNode.FalseNode()
	}
	if trueNode == nil && len(ifNode.Next) > 0 {
		trueNode = ifNode.Next[0]
	}
	if falseNode == nil && len(ifNode.Next) > 1 {
		falseNode = ifNode.Next[1]
	}
	return trueNode, falseNode
}

func IfRewriter(manager *RewriteManager, ifNode *core.Node) error {
	splitSharedFallthroughExpression(manager, ifNode)
	splitSharedLiteralPhiStores(manager, ifNode)
	splitSharedTerminalLeaves(manager, ifNode)
	materializeProtectedCommitExit(manager, ifNode)
	materializeProtectedNormalExit(manager, ifNode)
	// Normalize shared edge blocks first. A shared terminal store can look
	// like a second region exit until its selected edge has its own owner.
	materializeForwardRegionExits(manager, ifNode)
	sealOwnerForwardRegionArmExits(manager, ifNode)
	// A dominated successor can already be outside an enclosing try. Keep
	// its original boundary live before either arm consumes that successor.
	protectedStops := typedProtectedIfCollectionStops(manager, ifNode)
	forwardStops := pendingForwardRegionExits(manager, ifNode)
	trueNode, falseNode := ifBranchNodes(ifNode)
	// Only shared terminal arms below consume the local merge. Decide before
	// detaching successors, while the original predecessor counts are live.
	ifNode.MergeNode = nil
	if trueNode != nil && falseNode != nil && trueNode != falseNode && len(trueNode.Source) > 1 && len(falseNode.Source) > 1 {
		if err := CalcEnd(manager.DominatorMap, ifNode); err != nil {
			return err
		}
	}
	var sharedTarget *core.Node
	if trueNode == falseNode {
		sharedTarget = trueNode
		trueNode = nil
		falseNode = nil
	}
	domNodes := utils2.NodeFilter(ifNode.Next, func(node *core.Node) bool {
		return slices.Contains(manager.DominatorMap[ifNode], node)
	})
	for _, node := range domNodes {
		ifNode.RemoveNext(node)
	}
	ifStatement := statements.NewIfStatement(nil, nil, nil)
	originNodeStatement := ifNode.Statement

	ifStatementNode := manager.NewNode(ifStatement)
	checkIsEndNode := func(node1, node2 *core.Node) bool {
		if node1 == nil || node2 == nil || forwardStops[node1] {
			return false
		}
		endNodes := []*core.Node{}
		core.WalkGraph[*core.Node](node1, func(node *core.Node) ([]*core.Node, error) {
			var next []*core.Node
			for _, n := range node.Next {
				if encodedJumpTo(node, n) || forwardStops[n] {
					continue
				}
				if slices.Contains(manager.DominatorMap[node], n) {
					next = append(next, n)
				}
			}
			if len(next) == 0 {
				endNodes = append(endNodes, node)
			}
			return next, nil
		})
		endNodes = NodeDeduplication(endNodes)
		hasNext := false
		for _, node := range endNodes {
			// Abrupt method exits have no normal successor. They cannot
			// disprove that the remaining paths join the opposite arm.
			terminal := isMethodExitTerminator(node)
			for _, next := range node.Next {
				terminal = terminal && IsEndNode(next)
			}
			if terminal {
				continue
			}
			for _, n := range node.Next {
				if encodedJumpTo(node, n) {
					continue
				}
				hasNext = true
				if n != node2 {
					return false
				}
			}
		}
		if hasNext {
			return true
		}
		return false
	}
	// A branch target reached by any normal path from the opposite arm is a
	// merge continuation after the `if`, never an exclusive body of the other
	// arm — even when `ifNode` itself dominates that target (for instance when
	// `ifNode` is near the method entry and the opposite arm also exits to an
	// unsplit terminator or forward exit).
	armReachesTarget := func(armStart, target *core.Node) bool {
		if armStart == nil || target == nil || armStart == target || forwardStops[armStart] {
			return false
		}
		if !slices.Contains(manager.DominatorMap[ifNode], armStart) {
			return false
		}
		found := false
		core.WalkGraph[*core.Node](armStart, func(node *core.Node) ([]*core.Node, error) {
			if found || node == nil || node == ifNode || node == target || forwardStops[node] {
				return nil, nil
			}
			var next []*core.Node
			for _, n := range node.Next {
				if encodedJumpTo(node, n) {
					continue
				}
				if n == target {
					found = true
					return nil, nil
				}
				if !forwardStops[n] && slices.Contains(manager.DominatorMap[node], n) {
					next = append(next, n)
				}
			}
			return next, nil
		})
		return found
	}
	endNodes := []*core.Node{}
	if checkIsEndNode(trueNode, falseNode) || armReachesTarget(trueNode, falseNode) {
		endNodes = append(endNodes, falseNode)
		falseNode = nil
	}
	if checkIsEndNode(falseNode, trueNode) || armReachesTarget(falseNode, trueNode) {
		endNodes = append(endNodes, trueNode)
		trueNode = nil
	}
	if sharedTarget != nil {
		endNodes = append(endNodes, sharedTarget)
	}
	getBody := func(bodyStartNode, otherArm *core.Node) ([]*core.Node, error) {
		sts := []*core.Node{}
		if !slices.Contains(manager.DominatorMap[ifNode], bodyStartNode) {
			return sts, nil
		}
		err := core.WalkGraph[*core.Node](bodyStartNode, func(node *core.Node) ([]*core.Node, error) {
			if node == ifNode {
				return nil, fmt.Errorf("unbound conditional backedge at node %d", node.Id)
			}
			if node == otherArm || forwardStops[node] {
				endNodes = append(endNodes, node)
				return nil, nil
			}
			if protectedStops[node] && !protectedArmCanOwnReturn(node) {
				endNodes = append(endNodes, node)
				return nil, nil
			}
			err := manager.CheckVisitedNode(node)
			if err != nil {
				// The earlier owner retains this shared continuation. Preserve
				// the edge on the new container without copying its subtree.
				endNodes = append(endNodes, node)
				return nil, nil
			}
			sts = append(sts, node)
			var next []*core.Node
			_, isCond := node.Statement.(*statements.ConditionStatement)
			_, isMiddle := node.Statement.(*statements.MiddleStatement)
			var normalSucc, secondNormalSucc *core.Node
			for _, n := range node.Next {
				if !isCond && !isMiddle && !encodedJumpTo(node, n) && !n.IsCatchStart && !IsEndNode(n) {
					if normalSucc == nil {
						normalSucc = n
					} else if normalSucc != n && secondNormalSucc == nil {
						secondNormalSucc = n
					}
				}
				if !encodedJumpTo(node, n) && !forwardStops[n] && slices.Contains(manager.DominatorMap[node], n) {
					next = append(next, n)
				} else {
					endNodes = append(endNodes, n)
				}
			}
			if len(next) > 0 && secondNormalSucc != nil {
				return nil, &MultipleNormalSuccessorsError{NodeID: node.Id, FirstID: normalSucc.Id, SecondID: secondNormalSucc.Id}
			}
			return next, nil
		})
		if err != nil {
			return nil, err
		}
		return sts, nil
	}
	condition := originNodeStatement.(*statements.ConditionStatement).Condition
	ifStatement.Condition = condition
	ifBodyNodes := []*core.Node{}
	var copied []*core.Node
	// Normal-join extraction above can remove either arm: that path is now a
	// shared continuation, not a second body eligible for shared-body copying.
	if trueNode != nil && falseNode != nil && IsEndNode(ifNode.MergeNode) && len(trueNode.Source) > 1 && len(falseNode.Source) > 1 && !forwardStops[trueNode] && !forwardStops[falseNode] {
		// Only a sealed, single-successor terminal fragment may be duplicated.
		// A path to the header, the other arm or a region frontier has a
		// different owner and must retain its original graph edge.
		seen := map[*core.Node]bool{ifNode: true, falseNode: true}
		for n := trueNode; n != nil && !seen[n] && !protectedStops[n] && !forwardStops[n]; {
			seen[n] = true
			copied = append(copied, n)
			if isMethodExitTerminator(n) {
				break
			}
			if len(n.Next) != 1 || encodedJumpTo(n, n.Next[0]) {
				break
			}
			n = n.Next[0]
		}
		if len(copied) > 0 && isMethodExitTerminator(copied[len(copied)-1]) {
			ifNode.RemoveNext(trueNode)
		} else {
			copied = nil
		}
	}
	if trueNode != nil {
		if len(copied) > 0 {
			ifStatement.IfBody = core.NodesToStatements(copied)
			ifBodyNodes = append(ifBodyNodes, copied...)
		} else {
			ifBody, err := getBody(trueNode, falseNode)
			if err != nil {
				return err
			}
			ifStatement.IfBody = core.NodesToStatements(ifBody)
			ifBodyNodes = append(ifBodyNodes, ifBody...)
		}
	}
	if falseNode != nil {
		elseBody, err := getBody(falseNode, trueNode)
		if err != nil {
			return err
		}
		ifStatement.ElseBody = core.NodesToStatements(elseBody)
		ifBodyNodes = append(ifBodyNodes, elseBody...)
	}
	endNodes = utils2.NodeFilter(endNodes, func(node *core.Node) bool {
		if slices.Contains(ifBodyNodes, node) {
			return false
		}
		return !IsEndNode(node)
	})
	// Never drop an un-emitted method exit terminator (return/throw) from
	// endNodes when another normal fall-through exists: any terminator still
	// present in endNodes was NOT consumed into ifBodyNodes, so discarding its
	// edge silently converts an early return/throw into fall-through to the
	// following statement. Safe shared terminal leaves are cloned into their
	// arm by splitSharedTerminalLeaves before body collection; any remaining
	// unsplit terminator stays on ifStatementNode.Next so structuring fails
	// closed instead of miscompiling.
	manager.replaceStructuredNode(ifNode, ifStatementNode)
	for _, node := range NodeDeduplication(endNodes) {
		ifStatementNode.AddNext(node)
	}
	markEncodedJumps(ifStatementNode, ifBodyNodes)
	propagateHiddenNext(manager, ifStatementNode, ifBodyNodes)
	retargetProtectedIfBoundary(manager.TryNodes, ifNode, ifStatementNode)

	rememberForwardEntry(manager, ifNode, ifStatementNode)
	return finishForwardRegion(manager, ifNode, ifStatementNode)
}

// A loop edge already expressed by continue/break is an abrupt exit, just
// like a method return. It must not cause the other arm's return continuation
// to disappear. A target with even one ordinary incoming edge remains a
// genuine fall-through; use the same edge classification as the final node.
func ifHasNormalFallthrough(ends, body []*core.Node) bool {
	view := &core.Node{Next: NodeDeduplication(ends)}
	markEncodedJumps(view, body)
	for _, end := range view.Next {
		if !isMethodExitTerminator(end) && !view.EncodedJumps[end] {
			return true
		}
	}
	return false
}

// A shared expression with the same continuation as the opposite arm is a
// conditional edge block. That arm may be a larger bypassing region. Its other
// incoming edge prevents dominance-based body collection from owning it.
// Split only this edge, retaining one execution on each original path. No
// allocation, invocation or exception is moved across the condition.
func splitSharedFallthroughExpression(manager *RewriteManager, condition *core.Node) {
	left, right := ifBranchNodes(condition)
	if left == nil || right == nil || left == right {
		return
	}
	for _, pair := range [][2]*core.Node{{left, right}, {right, left}} {
		target, continuation := pair[0], pair[1]
		st, ok := target.Statement.(*statements.ExpressionStatement)
		if !ok || st.Expression == nil || len(target.Source) < 2 || len(target.Next) != 1 ||
			!sharedExpressionOtherArmBypassesTarget(continuation, target, target.Next[0]) || target.HideNext != nil || target.IsTryCatch ||
			target.IsCatchStart || target.IsCircle || target.IsInCircle || target.LoopBreak ||
			len(target.EncodedJumps) != 0 || encodedJumpTo(condition, target) ||
			manager.ownsNode(condition, target) ||
			isUnstructuredSwitchCaseEntry(manager, target) ||
			!sameProtectedMembership(manager.RootNode, condition, target) {
			continue
		}
		copy := *st
		edge := manager.NewNode(&copy)
		edge.OriginPC, edge.HasOriginPC = target.OriginPC, target.HasOriginPC
		edge.AddNext(target.Next[0])
		replaceNextInPlace(condition, target, edge)
		manager.refreshDominatorsShared()
		return
	}
}

// A shared one-statement edge block may precede a larger opposite arm.
// Split only when every normal path through that arm reaches the same
// continuation without entering the original shared block. This is edge
// duplication, not hoisting: each original path still executes its effect once.
func sharedExpressionOtherArmBypassesTarget(start, target, continuation *core.Node) bool {
	if start == nil || target == nil || continuation == nil || start == target || continuation == target {
		return false
	}
	states := map[*core.Node]uint8{}
	var visit func(*core.Node, int) bool
	visit = func(node *core.Node, depth int) bool {
		if node == continuation {
			return true
		}
		if node == nil || node == target || depth > 256 || len(states) >= 4096 {
			return false
		}
		if state := states[node]; state != 0 {
			return state == 2
		}
		if len(node.Next) == 0 || node.HideNext != nil || node.IsTryCatch || node.IsCatchStart || node.IsCircle || node.IsInCircle || len(node.EncodedJumps) != 0 || isMethodExitTerminator(node) {
			return false
		}
		states[node] = 1
		for _, next := range node.Next {
			if !visit(next, depth+1) {
				return false
			}
		}
		states[node] = 2
		return true
	}
	return visit(start, 0)
}

func sameProtectedMembership(root, a, b *core.Node) bool {
	if !a.HasOriginPC || !b.HasOriginPC {
		return false
	}
	valid := true
	core.WalkGraph[*core.Node](root, func(node *core.Node) ([]*core.Node, error) {
		// IsTryCatch marks the pre-region anchor used during parsing. The
		// actual synthetic protected owner is MiddleTryStart and carries the
		// half-open range; reading the anchor as that owner loses the witness.
		middle, isMiddle := node.Statement.(*statements.MiddleStatement)
		if node.HasProtectedRange || (isMiddle && middle.Flag == statements.MiddleTryStart) {
			if !node.HasProtectedRange {
				valid = false
				return nil, nil
			}
			contains := func(pc int) bool {
				if len(node.SharedProtectedRanges) == 0 {
					return pc >= node.ProtectedStartPC && pc < node.ProtectedEndPC
				}
				for _, row := range node.SharedProtectedRanges {
					if pc >= int(row.StartPc) && pc < int(row.EndPc) {
						return true
					}
				}
				return false
			}
			valid = valid && contains(a.OriginPC) == contains(b.OriginPC)
		}
		return node.Next, nil
	})
	return valid
}

// Shared terminal leaves are not necessarily dominated by an inner condition
// or by the last dominated statement inside one of its arms. Split a selected
// edge before collecting dominated regions, or an abrupt arm loses its return
// or throw. Preserve the operand and original PC; its expression is still
// evaluated once on the selected edge. Nonliteral returns additionally require
// a copy-stable expression and every original exceptional effect to have the
// same handler domain as the incoming branch.
func splitSharedTerminalLeaves(manager *RewriteManager, condition *core.Node) {
	if manager == nil || condition == nil {
		return
	}
	trySplitEdge := func(from, target *core.Node, nestedArm bool) bool {
		if from == nil || target == nil {
			return false
		}
		var terminalCopy statements.Statement
		switch st := target.Statement.(type) {
		case *statements.ReturnStatement:
			if st == nil {
				return false
			}
			value := loopStepOperand(st.JavaValue)
			_, literal := value.(*values.JavaLiteral)
			literal = literal || value == values.JavaNull
			voidOK := st.JavaValue == nil && (!nestedArm || !inRawTryUnprotectedTail(manager, from))
			if voidOK || (manager.splitNormalGraph && st.HasOriginPC && target.HasOriginPC && st.OriginPC == target.OriginPC) || (literal && st.HasOriginPC && target.HasOriginPC &&
				st.OriginPC == target.OriginPC && sameProtectedMembership(manager.RootNode, from, target)) ||
				sharedReturnCanFollowEdge(manager, from, target, st) {
				copy := *st
				terminalCopy = &copy
			}
		case *statements.CustomStatement:
			if st.ThrownValue != nil && st.HasOriginPC && (!nestedArm || sameProtectedMembership(manager.RootNode, from, target)) {
				copy := *st
				terminalCopy = &copy
			}
		}
		if terminalCopy == nil || len(target.Source) < 2 || target.HideNext != nil ||
			target.IsTryCatch || target.IsCatchStart || target.IsCircle || target.IsInCircle ||
			len(target.EncodedJumps) != 0 || encodedJumpTo(from, target) ||
			manager.ownsNode(condition, target) ||
			(nestedArm && manager.ownsNode(from, target)) {
			return false
		}
		for _, next := range target.Next {
			if !IsEndNode(next) {
				return false
			}
		}
		leaf := manager.NewNode(terminalCopy)
		leaf.OriginPC, leaf.HasOriginPC = target.OriginPC, target.HasOriginPC
		for _, next := range target.Next {
			leaf.AddNext(next)
		}
		replaceNextInPlace(from, target, leaf)
		return true
	}

	origTrue, origFalse := ifBranchNodes(condition)
	changed := false
	for _, target := range slices.Clone(condition.Next) {
		if trySplitEdge(condition, target, false) {
			changed = true
		}
	}
	if changed {
		manager.refreshDominatorsShared()
	}

	// Also split shared terminal leaves reached at the tail of a dominated
	// sequential path inside either arm (for example, `if (c) { effect();
	// return; }` where `return;` is shared across sibling arms) — ONLY when
	// the opposite arm has a competing normal continuation (neither targeting
	// the same leaf nor already terminating unconditionally at EndNode).
	trueNode, falseNode := ifBranchNodes(condition)
	if trueNode == falseNode {
		return
	}
	protectedStops := typedProtectedIfCollectionStops(manager, condition)
	forwardStops := pendingForwardRegionExits(manager, condition)
	armExitsOnlyTo := func(armStart, allowedTarget *core.Node) bool {
		if armStart == nil || armStart == allowedTarget {
			return true
		}
		if !manager.ownsNode(condition, armStart) {
			return false
		}
		seen := map[*core.Node]bool{condition: true}
		q := []*core.Node{armStart}
		for len(q) > 0 {
			n := q[0]
			q = q[1:]
			if n == nil || seen[n] || IsEndNode(n) {
				continue
			}
			if n == allowedTarget {
				continue
			}
			if forwardStops[n] || protectedStops[n] {
				return false
			}
			seen[n] = true
			if isMethodExitTerminator(n) {
				allEnd := true
				for _, nx := range n.Next {
					if !IsEndNode(nx) {
						allEnd = false
						break
					}
				}
				if allEnd {
					continue
				}
			}
			for _, nx := range n.Next {
				if nx == nil || IsEndNode(nx) || encodedJumpTo(n, nx) || nx == allowedTarget {
					continue
				}
				if slices.Contains(manager.DominatorMap[n], nx) {
					if !seen[nx] {
						q = append(q, nx)
					}
				} else {
					return false
				}
			}
		}
		return true
	}
	armChanged := false
	walkArm := func(armStart, otherArm, origOtherArm *core.Node) {
		// Only walk an exclusive arm entry (single predecessor: condition).
		// A branch target with multiple predecessors — such as a merge
		// continuation also reached from the opposite arm — belongs after the
		// `if`, not inside this arm, so its outgoing edges must stay untouched.
		if armStart == nil || len(armStart.Source) != 1 || armStart.Source[0] != condition || !manager.ownsNode(condition, armStart) {
			return
		}
		visited := map[*core.Node]bool{condition: true}
		queue := []*core.Node{armStart}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if cur == nil || visited[cur] || cur == otherArm || cur == origOtherArm || IsEndNode(cur) ||
				forwardStops[cur] || protectedStops[cur] ||
				cur.IsTryCatch || cur.IsCatchStart || cur.HasPendingTryDispatch() ||
				cur.HasProtectedRange || cur.IsCircle || cur.IsInCircle || cur.HideNext != nil {
				continue
			}
			if _, isCond := cur.Statement.(*statements.ConditionStatement); isCond {
				continue
			}
			visited[cur] = true
			// Collect normal (non-encoded, non-EndNode) successors of cur.
			var normalSuccs []*core.Node
			for _, nx := range cur.Next {
				if nx == nil || IsEndNode(nx) || encodedJumpTo(cur, nx) {
					continue
				}
				normalSuccs = append(normalSuccs, nx)
			}
			// A sequential statement inside an arm only needs a cloned
			// terminal leaf when that leaf is its sole normal successor AND
			// the opposite arm has a competing normal continuation.
			if len(normalSuccs) == 1 {
				target := normalSuccs[0]
				if target != otherArm && target != origOtherArm &&
					!armExitsOnlyTo(otherArm, target) &&
					!forwardStops[target] && !(protectedStops[target] && !protectedArmCanOwnReturn(target)) &&
					trySplitEdge(cur, target, true) {
					armChanged = true
					continue
				}
			}
			for _, nx := range normalSuccs {
				if !visited[nx] && slices.Contains(manager.DominatorMap[cur], nx) {
					queue = append(queue, nx)
				}
			}
		}
	}
	walkArm(trueNode, falseNode, origFalse)
	walkArm(falseNode, trueNode, origTrue)
	if armChanged {
		manager.refreshDominatorsShared()
	}
}

func inRawTryUnprotectedTail(manager *RewriteManager, node *core.Node) bool {
	if manager == nil || node == nil || len(manager.TryNodes) == 0 {
		return false
	}
	if len(manager.TryNodes) > 256 || manager.DominatorMap == nil || !node.HasOriginPC {
		return true
	}
	for _, owner := range manager.TryNodes {
		if owner == nil {
			continue
		}
		middle, isRawTry := owner.Statement.(*statements.MiddleStatement)
		if !isRawTry || middle == nil || middle.Flag != statements.MiddleTryStart {
			continue
		}
		hasCatchAll := false
		for _, nx := range owner.Next {
			if nx != nil && nx.IsCatchStart && (nx.CatchHandler == nil || nx.CatchHandler.CatchAll) {
				hasCatchAll = true
				break
			}
		}
		if !hasCatchAll || !manager.ownsNode(owner, node) {
			continue
		}
		if !owner.HasProtectedRange || owner.ProtectedStartPC < 0 || owner.ProtectedStartPC >= owner.ProtectedEndPC || owner.ProtectedEndPC > 65536 || len(owner.SharedProtectedRanges) > 512 {
			return true
		}
		covered := node.OriginPC >= owner.ProtectedStartPC && node.OriginPC < owner.ProtectedEndPC
		if len(owner.SharedProtectedRanges) > 0 {
			covered = false
			for _, row := range owner.SharedProtectedRanges {
				if row.StartPc >= row.EndPc {
					return true
				}
				covered = covered || (node.OriginPC >= int(row.StartPc) && node.OriginPC < int(row.EndPc))
			}
		}
		if !covered {
			return true
		}
	}
	return false
}

func CalcEnd1(domTree map[*core.Node][]*core.Node, ifNode *core.Node) error {
	trueNode := ifNode.TrueNode()
	falseNode := ifNode.FalseNode()

	// 获取从trueNode出发可以到达的所有节点和路径
	trueNodeSet := utils.NewSet[*core.Node]()
	trueNodePaths := make(map[*core.Node][][]*core.Node)
	trueNodePaths[trueNode] = [][]*core.Node{{trueNode, trueNode}}
	core.WalkGraph[*core.Node](trueNode, func(node *core.Node) ([]*core.Node, error) {
		next := []*core.Node{}
		for _, n := range node.Next {
			if n != ifNode {
				next = append(next, n)
				// 记录到达n的所有路径
				if len(trueNodePaths[node]) == 0 {
					trueNodePaths[n] = append(trueNodePaths[n], []*core.Node{node, n})
				} else {
					for _, path := range trueNodePaths[node] {
						newPath := append(append([]*core.Node{}, path...), n)
						trueNodePaths[n] = append(trueNodePaths[n], newPath)
					}
				}
			}
		}
		trueNodeSet.Add(node)
		return next, nil
	})

	// 获取从falseNode出发可以到达的所有节点和路径
	falseNodeSet := utils.NewSet[*core.Node]()
	falseNodePaths := make(map[*core.Node][][]*core.Node)
	falseNodePaths[falseNode] = [][]*core.Node{{falseNode, falseNode}}
	core.WalkGraph[*core.Node](falseNode, func(node *core.Node) ([]*core.Node, error) {
		next := []*core.Node{}
		for _, n := range node.Next {
			if n != ifNode {
				next = append(next, n)
				// 记录到达n的所有路径
				if len(falseNodePaths[node]) == 0 {
					falseNodePaths[n] = append(falseNodePaths[n], []*core.Node{node, n})
				} else {
					for _, path := range falseNodePaths[node] {
						newPath := append(append([]*core.Node{}, path...), n)
						falseNodePaths[n] = append(falseNodePaths[n], newPath)
					}
				}
			}
		}
		falseNodeSet.Add(node)
		return next, nil
	})

	// 找到所有true和false分支路径都经过的节点中最近的一个
	var mergeNode *core.Node
	minDepth := -1
	for node := range trueNodePaths {
		if falseNodePaths[node] != nil {
			depth := len(trueNodePaths[node][0])
			if minDepth == -1 || depth < minDepth {
				minDepth = depth
				mergeNode = node
			}
		}
	}
	ifNode.MergeNode = mergeNode
	return nil
}
func __CalcEnd(domTree map[*core.Node][]*core.Node, ifNode *core.Node) error {
	ifNode.MergeNode = nil
	trueNode := ifNode.TrueNode()
	falseNode := ifNode.FalseNode()

	// 获取从trueNode和falseNode出发可以到达的所有节点
	trueNodeSet := utils.NewSet[*core.Node]()
	falseNodeSet := utils.NewSet[*core.Node]()

	// 遍历true分支可达的所有节点
	if trueNode != nil {
		err := core.WalkGraph[*core.Node](trueNode, func(node *core.Node) ([]*core.Node, error) {
			if node == ifNode {
				return nil, nil
			}
			trueNodeSet.Add(node)
			return node.Next, nil
		})
		if err != nil {
			return err
		}
	}

	// 遍历false分支可达的所有节点
	if falseNode != nil {
		err := core.WalkGraph[*core.Node](falseNode, func(node *core.Node) ([]*core.Node, error) {
			if node == ifNode {
				return nil, nil
			}
			falseNodeSet.Add(node)
			return node.Next, nil
		})
		if err != nil {
			return err
		}
	}

	// 找出两个分支都经过的节点中,最先被访问到的那个节点作为汇聚点
	var mergeNode *core.Node
	minDepth := -1

	// 遍历true分支节点 (sortNodesByID: Set.List() 的 map 顺序随机, 下面以最短深度选汇聚点, 深度相等时
	// 先访问者胜出, 不排序会让同一 if 的 merge 节点在不同 run 间漂移 -> 非确定性结构化)
	for _, node := range sortNodesByID(trueNodeSet.List()) {
		if falseNodeSet.Has(node) {
			// 计算该节点到ifNode的最短路径长度
			depth := 0
			current := node
			for current != nil && current != ifNode {
				depth++
				if len(current.Source) > 0 {
					current = current.Source[0]
				} else {
					current = nil
				}
			}

			// 更新最短路径的汇聚点
			if minDepth == -1 || depth < minDepth {
				minDepth = depth
				mergeNode = node
			}
		}
	}

	ifNode.MergeNode = mergeNode
	return nil
}
func CalcEnd(_ map[*core.Node][]*core.Node, ifNode *core.Node) error {
	if ifNode == nil {
		return nil
	}
	ifNode.MergeNode = nil
	a, b := ifBranchNodes(ifNode)
	if a == nil || b == nil {
		return nil
	}
	// A closed two-edge diamond has exactly the two entries and their join
	// as immediate children, even if the join leads into a loop.
	if len(ifNode.Next) == 2 && a != b && a != ifNode && b != ifNode &&
		(a == ifNode.Next[0] && b == ifNode.Next[1] || a == ifNode.Next[1] && b == ifNode.Next[0]) &&
		len(a.Next) == 1 && len(b.Next) == 1 && a.Next[0] == b.Next[0] &&
		a.Next[0] != ifNode && a.Next[0] != a && a.Next[0] != b {
		ifNode.MergeNode = a.Next[0]
		return nil
	}
	var graph statementGraphSnapshot
	graph.build(ifNode)
	// Paths through the head again begin a new decision. Cutting these edges
	// preserves rooted dominance and gives the reachability queries that boundary.
	for i, row := range graph.succs {
		kept := row[:0]
		for _, next := range row {
			if next != 0 {
				kept = append(kept, next)
			}
		}
		graph.succs[i] = kept
	}
	parents := immediateDominators(graph.succs, reverseEdges(graph.succs), 0)
	var children []*core.Node
	for i := 1; i < len(parents); i++ {
		if parents[i] == 0 {
			children = append(children, graph.nodes[i])
			if len(children) > 3 {
				return nil
			}
		}
	}
	for _, child := range children {
		if len(children) == 3 {
			if child == a || child == b {
				continue
			}
		} else if a == ifNode || b == ifNode || !graph.CanReach(a, child) || !graph.CanReach(b, child) {
			continue
		}
		ifNode.MergeNode = child
		break
	}
	return nil
}
