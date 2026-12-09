package rewriter

import (
	"slices"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
)

// Only a shared protected successor creates this extra dependency. Keep all
// other branch ordering and each complete dominator subtree intact. A loop's
// transfer/cleanup ownership cannot be established from forward reachability.
func protectedSiblingRewriteOrder(m *RewriteManager, base []*core.Node) []*core.Node {
	if m == nil || m.RootNode == nil || !m.originalHandlersKnown || len(m.originalHandlers) > 512 || len(m.TryNodes) == 0 || len(m.TryNodes) > 256 || len(m.DominatorMap) > 4096 {
		return base
	}
	nodes := []*core.Node{}
	seen := map[*core.Node]bool{}
	todo := []*core.Node{m.RootNode}
	budget := 65536
	for len(todo) > 0 {
		n := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if n == nil || n.HideNext != nil || len(seen) > 4096 {
			return base
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		nodes = append(nodes, n)
		for _, next := range n.Next {
			budget--
			if budget < 0 {
				return base
			}
			todo = append(todo, next)
		}
	}
	parent := map[*core.Node]*core.Node{}
	for n, children := range m.DominatorMap {
		if !seen[n] {
			return base
		}
		for _, child := range children {
			budget--
			if budget < 0 {
				return base
			}
			if child == nil || !seen[child] || parent[child] != nil {
				return base
			}
			parent[child] = n
		}
	}
	if parent[m.RootNode] != nil || len(parent) != len(seen)-1 {
		return base
	}
	containsTry := map[*core.Node]bool{}
	for _, owner := range m.TryNodes {
		if owner != nil {
			budget -= len(owner.Next) * (len(m.originalHandlers) + 1) * (len(owner.SharedProtectedRanges) + 1)
		}
		if budget < 0 {
			return base
		}
		if owner == nil || !seen[owner] || !owner.HasProtectedRange || !pendingTypedTryRowsKnown(m, owner) {
			continue
		}
		for n, depth := owner, 0; n != nil; n, depth = parent[n], depth+1 {
			if depth > 1024 {
				return base
			}
			containsTry[n] = true
		}
	}
	cyclic := cyclicCFGNodes(m.RootNode)
	needs := map[*core.Node]map[*core.Node]map[*core.Node]bool{}
	sameDomain := func(a, b *core.Node) bool {
		if a == nil || b == nil || !a.HasOriginPC || !b.HasOriginPC || a.OriginPC < 0 || a.OriginPC > 65535 || b.OriginPC < 0 || b.OriginPC > 65535 {
			return false
		}
		for _, row := range m.originalHandlers {
			budget--
			if budget < 0 {
				return false
			}
			inside := func(pc int) bool { return pc >= int(row.StartPc) && pc < int(row.EndPc) }
			if inside(a.OriginPC) != inside(b.OriginPC) {
				return false
			}
		}
		return true
	}
	for _, from := range nodes {
		for _, next := range from.Next {
			if cyclic[from] || cyclic[next] || next.IsCatchStart || encodedJumpTo(from, next) || !containsTry[next] {
				continue
			}
			owner := parent[next]
			if owner == nil {
				continue
			}
			if cond, ok := owner.Statement.(*statements.ConditionStatement); !ok || cond == nil || cond.Condition == nil {
				continue
			}
			if !sameDomain(owner, from) || !sameDomain(owner, next) {
				continue
			}
			sibling := from
			for depth := 0; sibling != nil && parent[sibling] != owner; depth++ {
				if depth > 1024 {
					return base
				}
				sibling = parent[sibling]
			}
			if sibling == nil || sibling == next {
				continue
			}
			if needs[owner] == nil {
				needs[owner] = map[*core.Node]map[*core.Node]bool{}
			}
			if needs[owner][sibling] == nil {
				needs[owner][sibling] = map[*core.Node]bool{}
			}
			needs[owner][sibling][next] = true
		}
	}
	if len(needs) == 0 || budget < 0 {
		return base
	}
	selected := map[*core.Node]bool{}
	for _, n := range base {
		selected[n] = true
	}
	type frame struct {
		node   *core.Node
		finish bool
	}
	stack := []frame{{node: m.RootNode}}
	visited := map[*core.Node]bool{}
	out := make([]*core.Node, 0, len(base))
	for len(stack) > 0 {
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := item.node
		if item.finish {
			if selected[n] {
				out = append(out, n)
			}
			continue
		}
		if n == nil || visited[n] || len(visited) > 4096 {
			return base
		}
		visited[n] = true
		children := slices.Clone(m.DominatorMap[n])
		var complete bool
		children, complete = stableProtectedDependencies(children, needs[n], &budget)
		if !complete {
			return base
		}
		stack = append(stack, frame{node: n, finish: true})
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, frame{node: children[i]})
		}
	}
	if len(out) != len(base) || len(visited) != len(seen) {
		return base
	}
	return out
}

// Preserve the complete original handler packet. A typed handler can share
// its interval with javac's catch-all cleanup; seeing only one row is not a
// proof that the other handler may be omitted. Compare ranges and dispatch
// entries without relying on generated catch names or successor order.
func pendingTypedTryRowsKnown(m *RewriteManager, owner *core.Node) bool {
	if m == nil || !m.originalHandlersKnown || len(m.originalHandlers) > 512 || owner == nil || !owner.HasProtectedRange || owner.ProtectedStartPC < 0 || owner.ProtectedStartPC >= owner.ProtectedEndPC || owner.ProtectedEndPC > 65535 || len(owner.SharedProtectedRanges) > 512 || len(owner.Next) < 2 || len(owner.Next) > 33 {
		return false
	}
	st, ok := owner.Statement.(*statements.MiddleStatement)
	if !ok || st == nil || st.Flag != statements.MiddleTryStart {
		return false
	}
	expected := map[int]bool{}
	typed := false
	for _, row := range m.originalHandlers {
		if int(row.StartPc) == owner.ProtectedStartPC && int(row.EndPc) == owner.ProtectedEndPC {
			expected[int(row.HandlerPc)] = true
			typed = typed || row.CatchType != 0
		}
	}
	if !typed {
		return false
	}
	actual := map[int]bool{}
	normals := 0
	for _, next := range owner.Next {
		if next == nil {
			return false
		}
		if !next.IsCatchStart {
			normals++
			continue
		}
		h := next.CatchHandler
		if h == nil || !next.HasOriginPC || next.OriginPC != h.EntryPC || !expected[h.EntryPC] || actual[h.EntryPC] || len(h.ProtectedRanges) > 512 {
			return false
		}
		actual[h.EntryPC] = true
		var ranges [][2]int
		all := true
		for _, row := range m.originalHandlers {
			if int(row.HandlerPc) == h.EntryPC {
				ranges = append(ranges, [2]int{int(row.StartPc), int(row.EndPc)})
				all = all && row.CatchType == 0
			}
		}
		original, valid := canonicalHandlerRanges(ranges)
		captured, known := canonicalHandlerRanges(h.ProtectedRanges)
		if !valid || !known || all != h.CatchAll || !slices.Equal(original, captured) {
			return false
		}
	}
	if normals != 1 || len(actual) != len(expected) {
		return false
	}
	// This field records a sole handler's original rows even for a single
	// interval. Every recorded row must have an actual dispatch destination.
	for _, row := range owner.SharedProtectedRanges {
		if !actual[int(row.HandlerPc)] || !slices.Contains(m.originalHandlers, row) {
			return false
		}
	}
	return true
}

func stableProtectedDependencies(base []*core.Node, needs map[*core.Node]map[*core.Node]bool, budget *int) ([]*core.Node, bool) {
	if len(needs) == 0 {
		return base, true
	}
	left := map[*core.Node]bool{}
	for _, n := range base {
		*budget--
		if n == nil || left[n] || *budget < 0 {
			return base, false
		}
		left[n] = true
	}
	for n, deps := range needs {
		if !left[n] {
			return base, false
		}
		for dep := range deps {
			*budget--
			if !left[dep] || *budget < 0 {
				return base, false
			}
		}
	}
	out := make([]*core.Node, 0, len(base))
	for len(out) < len(base) {
		var chosen *core.Node
		for _, n := range base {
			*budget--
			if *budget < 0 {
				return base, false
			}
			if !left[n] {
				continue
			}
			ready := true
			for dependency := range needs[n] {
				*budget--
				if *budget < 0 {
					return base, false
				}
				if left[dependency] {
					ready = false
					break
				}
			}
			if ready {
				chosen = n
				break
			}
		}
		if chosen == nil {
			return base, false
		}
		delete(left, chosen)
		out = append(out, chosen)
	}
	return out, true
}

// When a conditional owner's sibling branch exits both to a sibling continuation
// containing an unstructured loop/switch and to another forward target outside
// that branch, structuring the continuation subtree first lets
// materializeForwardRegionExits certify the enclosing forward region on the
// first pass instead of failing on raw loops/switches in the sibling arm.
func forwardSiblingRewriteOrder(m *RewriteManager, base []*core.Node) []*core.Node {
	if m == nil || m.RootNode == nil || !m.originalHandlersKnown || len(m.originalHandlers) > 512 ||
		(len(m.WhileNode) == 0 && len(m.SwitchNode) == 0) || len(m.IfNodes) < 2 || len(m.DominatorMap) > 4096 {
		return base
	}
	nodes := []*core.Node{}
	seen := map[*core.Node]bool{}
	todo := []*core.Node{m.RootNode}
	budget := 65536
	for len(todo) > 0 {
		n := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if n == nil || len(seen) > 4096 {
			return base
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		nodes = append(nodes, n)
		for _, next := range n.Next {
			budget--
			if budget < 0 {
				return base
			}
			todo = append(todo, next)
		}
	}
	parent := map[*core.Node]*core.Node{}
	for n, children := range m.DominatorMap {
		if !seen[n] {
			return base
		}
		for _, child := range children {
			budget--
			if budget < 0 {
				return base
			}
			if child == nil || !seen[child] || parent[child] != nil {
				return base
			}
			parent[child] = n
		}
	}
	if parent[m.RootNode] != nil || len(parent) != len(seen)-1 {
		return base
	}
	containsLoopOrSwitch := map[*core.Node]bool{}
	markAncestors := func(list []*core.Node) bool {
		for _, item := range list {
			if item == nil || !seen[item] {
				continue
			}
			for n, depth := item, 0; n != nil; n, depth = parent[n], depth+1 {
				if depth > 1024 {
					return false
				}
				if containsLoopOrSwitch[n] {
					break
				}
				containsLoopOrSwitch[n] = true
			}
		}
		return true
	}
	if !markAncestors(m.WhileNode) || !markAncestors(m.SwitchNode) {
		return base
	}
	cyclic := cyclicCFGNodes(m.RootNode)
	sameDomain := func(a, b *core.Node) bool {
		if a == nil || b == nil || !a.HasOriginPC || !b.HasOriginPC || a.OriginPC < 0 || a.OriginPC > 65535 || b.OriginPC < 0 || b.OriginPC > 65535 {
			return false
		}
		for _, row := range m.originalHandlers {
			budget--
			if budget < 0 {
				return false
			}
			inside := func(pc int) bool { return pc >= int(row.StartPc) && pc < int(row.EndPc) }
			if inside(a.OriginPC) != inside(b.OriginPC) {
				return false
			}
		}
		return true
	}
	// First collect candidate (owner, sibling -> next) pairs where next is a
	// dominator sibling containing an unstructured loop or switch, and track all
	// non-end external exit targets of each candidate sibling.
	type ownerSibling struct {
		owner, sibling *core.Node
	}
	candidateDeps := map[ownerSibling]map[*core.Node]bool{}
	for _, from := range nodes {
		for _, next := range from.Next {
			if cyclic[from] || cyclic[next] || from.HideNext != nil || next.HideNext != nil || next.IsCatchStart || IsEndNode(next) || encodedJumpTo(from, next) || !containsLoopOrSwitch[next] {
				continue
			}
			owner := parent[next]
			if owner == nil || owner.HideNext != nil {
				continue
			}
			if cond, ok := owner.Statement.(*statements.ConditionStatement); !ok || cond == nil || cond.Condition == nil {
				continue
			}
			if !sameDomain(owner, from) || !sameDomain(owner, next) {
				continue
			}
			sibling := from
			for depth := 0; sibling != nil && parent[sibling] != owner; depth++ {
				if depth > 1024 {
					return base
				}
				sibling = parent[sibling]
			}
			if sibling == nil || sibling == next {
				continue
			}
			key := ownerSibling{owner, sibling}
			if candidateDeps[key] == nil {
				candidateDeps[key] = map[*core.Node]bool{}
			}
			candidateDeps[key][next] = true
		}
	}
	if len(candidateDeps) == 0 || budget < 0 {
		return base
	}
	// Require each dependent sibling to also exit to at least one distinct
	// forward target outside its own dominator subtree (the multi-exit bypass
	// pattern that requires an enclosing forward region on owner).
	siblingExits := map[ownerSibling]map[*core.Node]bool{}
	for _, from := range nodes {
		if cyclic[from] {
			continue
		}
		// Walk up from's dominator chain to check any candidate (owner, sibling)
		// enclosing from.
		for sib, depth := from, 0; sib != nil && depth < 1024; sib, depth = parent[sib], depth+1 {
			owner := parent[sib]
			if owner == nil {
				break
			}
			key := ownerSibling{owner, sib}
			if candidateDeps[key] == nil {
				continue
			}
			for _, next := range from.Next {
				budget--
				if budget < 0 {
					return base
				}
				if next == nil || IsEndNode(next) || next.IsCatchStart || encodedJumpTo(from, next) {
					continue
				}
				// Check whether next lies outside sib's dominator subtree.
				inSib := false
				for cur, d := next, 0; cur != nil && d < 1024; cur, d = parent[cur], d+1 {
					if cur == sib {
						inSib = true
						break
					}
				}
				if !inSib {
					if siblingExits[key] == nil {
						siblingExits[key] = map[*core.Node]bool{}
					}
					siblingExits[key][next] = true
				}
			}
		}
	}
	needs := map[*core.Node]map[*core.Node]map[*core.Node]bool{}
	for key, deps := range candidateDeps {
		exits := siblingExits[key]
		if len(exits) < 2 {
			continue
		}
		if needs[key.owner] == nil {
			needs[key.owner] = map[*core.Node]map[*core.Node]bool{}
		}
		if needs[key.owner][key.sibling] == nil {
			needs[key.owner][key.sibling] = map[*core.Node]bool{}
		}
		for dep := range deps {
			needs[key.owner][key.sibling][dep] = true
		}
	}
	if len(needs) == 0 || budget < 0 {
		return base
	}
	selected := map[*core.Node]bool{}
	minBasePos := map[*core.Node]int{}
	for idx, n := range base {
		selected[n] = true
		for cur, depth := n, 0; cur != nil && depth < 1024; cur, depth = parent[cur], depth+1 {
			if prev, exists := minBasePos[cur]; !exists || idx < prev {
				minBasePos[cur] = idx
			}
		}
	}
	basePosOf := func(n *core.Node) int {
		if pos, ok := minBasePos[n]; ok {
			return pos
		}
		return len(base)
	}
	type frame struct {
		node   *core.Node
		finish bool
	}
	stack := []frame{{node: m.RootNode}}
	visited := map[*core.Node]bool{}
	out := make([]*core.Node, 0, len(base))
	for len(stack) > 0 {
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := item.node
		if item.finish {
			if selected[n] {
				out = append(out, n)
			}
			continue
		}
		if n == nil || visited[n] || len(visited) > 4096 {
			return base
		}
		visited[n] = true
		children := slices.Clone(m.DominatorMap[n])
		slices.SortStableFunc(children, func(a, b *core.Node) int {
			return basePosOf(a) - basePosOf(b)
		})
		var complete bool
		children, complete = stableProtectedDependencies(children, needs[n], &budget)
		if !complete {
			return base
		}
		stack = append(stack, frame{node: n, finish: true})
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, frame{node: children[i]})
		}
	}
	if len(out) != len(base) || len(visited) != len(seen) {
		return base
	}
	return out
}
