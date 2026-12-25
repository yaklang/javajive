package rewriter

import "github.com/yaklang/javajive/classparser/decompiler/core"

func encodedJumpTo(node, target *core.Node) bool {
	if node.EncodedJumps[target] {
		return true
	}
	if node.IsJmp {
		head := renderHead(node.Statement)
		return head == "break" || head == "continue"
	}
	return false
}

// A container can leave via an encoded continue and also complete normally.
// Its CFG retains both edges for enclosing-loop analysis. Record which targets
// have ONLY abrupt entries, so a later if does not mistake them for normal
// fall-through and place a shared continuation in only one branch.
func markEncodedJumps(owner *core.Node, body []*core.Node) {
	inside := make(map[*core.Node]bool, len(body))
	for _, node := range body {
		inside[node] = true
	}
	normal, abrupt := map[*core.Node]bool{}, map[*core.Node]bool{}
	for _, node := range body {
		for _, next := range node.Next {
			if inside[next] {
				continue
			}
			if encodedJumpTo(node, next) {
				abrupt[next] = true
			} else {
				normal[next] = true
			}
		}
	}
	owner.EncodedJumps = nil
	for _, next := range owner.Next {
		if abrupt[next] && !normal[next] {
			if owner.EncodedJumps == nil {
				owner.EncodedJumps = map[*core.Node]bool{}
			}
			owner.EncodedJumps[next] = true
		}
	}
}

// propagateHiddenNext preserves semantic jump destinations carried by absorbed
// break leaves (HideNext) on the structured container so enclosing-loop body
// analysis continues to see paths back into the loop via a switch merge or
// outer-loop continuation.
func propagateHiddenNext(manager *RewriteManager, owner *core.Node, body []*core.Node) {
	if owner == nil || len(body) == 0 {
		return
	}
	inside := make(map[*core.Node]bool, len(body)+1)
	inside[owner] = true
	for _, node := range body {
		if node != nil {
			inside[node] = true
		}
	}
	seen := make(map[*core.Node]bool, len(owner.Next)+2)
	for _, next := range owner.Next {
		seen[next] = true
	}
	if owner.HideNext != nil {
		seen[owner.HideNext] = true
	}
	for _, extra := range owner.ExtraHideNext {
		seen[extra] = true
	}
	addTarget := func(target *core.Node) {
		if target == nil || inside[target] || seen[target] || IsEndNode(target) {
			return
		}
		seen[target] = true
		owner.ExtraHideNext = append(owner.ExtraHideNext, target)
		manager.registerHideNextNode(owner)
	}
	for _, node := range body {
		if node == nil {
			continue
		}
		addTarget(node.HideNext)
		for _, extra := range node.ExtraHideNext {
			addTarget(extra)
		}
	}
}
