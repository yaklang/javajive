package core

import "slices"

// ifNodesFormSingleDecisionTree reports whether one of the candidate
// conditions can reach every other candidate and every incoming merge
// predecessor before the merge. Nested ternary / short-circuit chains have
// such a root. Independent switch-arm conditions do not — even when only one
// arm contains a conditional — because the switch dispatcher separates sibling
// arms, so no arm's condition can reach the other arms' edges into the merge.
func ifNodesFormSingleDecisionTree(ifNodes []*OpCode, merge *OpCode) bool {
	if len(ifNodes) == 0 || merge == nil || len(ifNodes) > 128 || len(merge.Source) == 0 {
		return false
	}
	wanted := make(map[*OpCode]bool, len(ifNodes))
	for _, node := range ifNodes {
		if node == nil {
			return false
		}
		wanted[node] = true
	}
	for _, root := range ifNodes {
		seen := map[*OpCode]bool{}
		pending := []*OpCode{root}
		found := 0
		for len(pending) > 0 && len(seen) < 4096 {
			node := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if node == nil || node.Instr == nil || seen[node] || node == merge || node.CurrentOffset >= merge.CurrentOffset {
				continue
			}
			seen[node] = true
			if wanted[node] {
				found++
			}
			pending = append(pending, node.Target...)
		}
		if found != len(wanted) {
			continue
		}
		allSourcesReached := true
		for _, pred := range merge.Source {
			if pred == nil || !seen[pred] {
				allSourcesReached = false
				break
			}
		}
		if allSourcesReached {
			return true
		}
	}
	return false
}

// acyclicPhiHasProtectedJoin reports whether the merge or one of its incoming
// edges sits inside an exception table row. Such a join may already be owned by
// the protected stack-store lowering.
func (d *Decompiler) acyclicPhiHasProtectedJoin(merge *OpCode) bool {
	if d == nil || merge == nil {
		return true
	}
	inside := func(code *OpCode) bool {
		if code == nil {
			return true
		}
		for _, entry := range d.ExceptionTable {
			if code.CurrentOffset >= entry.StartPc && code.CurrentOffset < entry.EndPc {
				return true
			}
		}
		return false
	}
	if inside(merge) {
		return true
	}
	for _, source := range merge.Source {
		if inside(source) {
			return true
		}
	}
	return false
}

// commonSwitchAncestor reports whether every incoming edge of the merge is
// reachable from one switch opcode. Switch expression joins inside a try body
// are safe to materialize because each edge belongs to a case arm; an arbitrary
// protected normal/catch merge is not.
func (d *Decompiler) commonSwitchAncestor(merge *OpCode) bool {
	if merge == nil || len(merge.Source) < 2 || len(merge.Source) > 512 {
		return false
	}
	var common map[*OpCode]bool
	for _, pred := range merge.Source {
		found := map[*OpCode]bool{}
		seen := map[*OpCode]bool{}
		pending := []*OpCode{pred}
		for steps := 0; len(pending) > 0 && steps < 4096; steps++ {
			node := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if node == nil || node.Instr == nil || seen[node] || node == merge {
				continue
			}
			seen[node] = true
			for _, source := range node.Source {
				if source == nil || source.Instr == nil || source == merge {
					continue
				}
				if IsSwitchOpcode(source.Instr.OpCode) {
					found[source] = true
				}
				pending = append(pending, source)
			}
		}
		if common == nil {
			common = found
		} else {
			for candidate := range common {
				if !found[candidate] {
					delete(common, candidate)
				}
			}
		}
		if len(common) == 0 {
			return false
		}
	}
	return len(common) > 0
}

func (d *Decompiler) methodHasCatchOpcode() bool {
	if d == nil {
		return true
	}
	if len(d.ExceptionTable) > 0 {
		return true
	}
	if len(d.opCodes) == 0 {
		// Synthetic unit tests may construct bare OpCode graphs without populating d.opCodes.
		return true
	}
	first := d.opCodes[0]
	if d.catchCheckedLen == len(d.opCodes) && d.catchCheckedFirst == first {
		return d.hasCatchOp
	}
	found := false
	for _, op := range d.opCodes {
		if op != nil && op.IsCatch {
			found = true
			break
		}
	}
	d.catchCheckedLen = len(d.opCodes)
	d.catchCheckedFirst = first
	d.hasCatchOp = found
	return found
}

// acyclicPhiHasCatchAncestor reports whether any incoming edge is produced on a
// catch-handler path belonging to an unclosed try/catch spanning this join.
// Such a merge is owned by the protected stack-store lowering; a synthetic edge
// assignment would be dropped or reordered by the try/catch structurer.
// Earlier completed try/catch blocks preceding the join's dominating fork (or
// an enclosing catch block containing the entire fork-join region) do not own
// this merge and must not disable stack-phi lowering.
func acyclicPhiHasCatchAncestor(merge *OpCode) bool {
	if merge == nil || len(merge.Source) < 2 || len(merge.Source) > 512 {
		return true
	}
	anyCatch := false
	ancByPred := make([]map[*OpCode]bool, len(merge.Source))
	var common map[*OpCode]bool
	for i, pred := range merge.Source {
		if pred == nil || pred.Instr == nil {
			return true
		}
		anc := map[*OpCode]bool{}
		seen := map[*OpCode]bool{}
		pending := []*OpCode{pred}
		steps := 0
		for len(pending) > 0 {
			if steps >= 4096 {
				return true
			}
			steps++
			node := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if node == nil || node.Instr == nil || seen[node] || node == merge {
				continue
			}
			seen[node] = true
			if node.CurrentOffset < merge.CurrentOffset {
				anc[node] = true
			}
			if node.IsCatch {
				anyCatch = true
			}
			pending = append(pending, node.Source...)
		}
		ancByPred[i] = anc
		if common == nil {
			common = make(map[*OpCode]bool, len(anc))
			for k, v := range anc {
				common[k] = v
			}
		} else {
			for candidate := range common {
				if !anc[candidate] {
					delete(common, candidate)
				}
			}
		}
	}
	if !anyCatch {
		return false
	}
	if len(common) == 0 {
		return true
	}
	candidates := make([]*OpCode, 0, len(common))
	for node := range common {
		candidates = append(candidates, node)
	}
	slices.SortFunc(candidates, func(a, b *OpCode) int {
		if a.CurrentOffset != b.CurrentOffset {
			return int(b.CurrentOffset) - int(a.CurrentOffset)
		}
		return b.Id - a.Id
	})
	limit := len(candidates)
	if limit > 32 {
		limit = 32
	}
	isClosedInnerCatch := func(catchNode, dom *OpCode) bool {
		if catchNode == nil || len(catchNode.Source) == 0 {
			return false
		}
		for _, src := range catchNode.Source {
			if src == nil || src.Instr == nil || !src.IsTryCatchParent || len(src.CatchNode) == 0 ||
				src.CurrentOffset <= dom.CurrentOffset || src.CurrentOffset >= merge.CurrentOffset {
				return false
			}
			ownerPredIdx := -1
			for i, anc := range ancByPred {
				if anc[src] {
					if ownerPredIdx >= 0 {
						return false
					}
					ownerPredIdx = i
				}
			}
			if ownerPredIdx < 0 {
				return false
			}
			ownerPred := merge.Source[ownerPredIdx]
			matchedHandler := false
			for _, cn := range src.CatchNode {
				if cn == nil || cn.OpCode == nil ||
					cn.OpCode.CurrentOffset <= dom.CurrentOffset || cn.OpCode.CurrentOffset >= merge.CurrentOffset {
					return false
				}
				if cn.OpCode == catchNode {
					matchedHandler = true
				}
				if (ownerPred.CurrentOffset >= cn.StartIndex && ownerPred.CurrentOffset < cn.EndIndex) ||
					(merge.CurrentOffset >= cn.StartIndex && merge.CurrentOffset < cn.EndIndex) {
					return false
				}
			}
			if !matchedHandler {
				return false
			}
		}
		return true
	}
	for _, dom := range candidates[:limit] {
		if dom.IsCatch || dom.IsTryCatchParent {
			continue
		}
		seen := map[*OpCode]bool{}
		pending := make([]*OpCode, len(merge.Source))
		copy(pending, merge.Source)
		closed := true
		steps := 0
		for len(pending) > 0 {
			if steps >= 4096 {
				closed = false
				break
			}
			steps++
			node := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if node == nil || node.Instr == nil || seen[node] || node == merge || node == dom {
				continue
			}
			if len(node.Source) == 0 || (node.IsCatch && !isClosedInnerCatch(node, dom)) {
				closed = false
				break
			}
			seen[node] = true
			pending = append(pending, node.Source...)
		}
		if closed {
			return false
		}
	}
	return true
}
