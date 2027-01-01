package ssabuild

import (
	"fmt"
	"slices"
)

// simplifyPhiCopies solves copying SCCs after the frame/origin fixed point.
// A component whose only external input is one value denotes that same value,
// including mutually recursive copies. Two external identities remain distinct
// even when their types or runtime values happen to be equal. No predecessor
// edge or computational instruction is removed.
func simplifyPhiCopies(fn *Function, ctr WorkCounter) error {
	return simplifyPhiCopiesWithMemory(fn, ctr, nil)
}

func simplifyPhiCopiesWithMemory(fn *Function, ctr WorkCounter, mem *retainedMemory) error {
	nPhis := len(fn.Phis)
	if nPhis == 0 {
		return nil
	}
	denseBlocks := true
	for i := range fn.Blocks {
		if err := charge(ctr, 1); err != nil {
			return err
		}
		if int(fn.Blocks[i].ID) != i {
			denseBlocks = false
		}
	}
	var blocksMap map[int]*BlockFrame
	if !denseBlocks {
		blocksMap = make(map[int]*BlockFrame, len(fn.Blocks))
		for i := range fn.Blocks {
			b := &fn.Blocks[i]
			blocksMap[int(b.ID)] = b
		}
	}
	lookupBlock := func(id int) (*BlockFrame, bool) {
		if denseBlocks {
			if id < 0 || id >= len(fn.Blocks) {
				return nil, false
			}
			return &fn.Blocks[id], true
		}
		b, ok := blocksMap[id]
		return b, ok
	}
	origins := make([]Origin, nPhis)
	indexFast := make(map[uint64]int, nPhis)
	var indexSlow map[Origin]int
	lookupIndex := func(o Origin) (int, bool) {
		if pk, ok := packOrigin(o); ok {
			j, found := indexFast[pk]
			return j, found
		}
		j, found := indexSlow[o]
		return j, found
	}
	totalOperands := 0
	for i, p := range fn.Phis {
		if err := charge(ctr, 1); err != nil {
			return err
		}
		b, ok := lookupBlock(int(p.Block))
		if !ok {
			return fmt.Errorf("invalid_input: missing phi block")
		}
		slot := p.Slot.Index
		if !p.Slot.Local {
			slot += len(b.In.Locals)
		}
		o := Origin{Kind: OriginPhi, PC: b.First, Slot: slot, Aux: int(p.Block)}
		if pk, ok := packOrigin(o); ok {
			if _, duplicate := indexFast[pk]; duplicate {
				return fmt.Errorf("invalid_input: duplicate phi equation")
			}
			indexFast[pk] = i
		} else {
			if indexSlow == nil {
				indexSlow = make(map[Origin]int, 4)
			}
			if _, duplicate := indexSlow[o]; duplicate {
				return fmt.Errorf("invalid_input: duplicate phi equation")
			}
			indexSlow[o] = i
		}
		origins[i] = o
		totalOperands += len(p.Operands)
	}
	// Build flat CSR forward/reverse adjacency in one operand scan + scatter,
	// avoiding 2*len(Phis) individual adjacency slices while keeping identical
	// edge order and WorkCounter charges.
	type phiEdge struct{ from, to int32 }
	edges := make([]phiEdge, 0, totalOperands)
	fwdCount := make([]int32, nPhis)
	revCount := make([]int32, nPhis)
	for i, p := range fn.Phis {
		for _, operand := range p.Operands {
			if err := charge(ctr, 1); err != nil {
				return err
			}
			if operand.Origin.Kind != OriginPhi {
				continue
			}
			j, known := lookupIndex(operand.Origin)
			if !known {
				return fmt.Errorf("invalid_input: undefined phi input %s", operand.Origin.Key())
			}
			edges = append(edges, phiEdge{from: int32(i), to: int32(j)})
			fwdCount[i]++
			revCount[j]++
		}
	}
	fwdOff := make([]int32, nPhis+1)
	revOff := make([]int32, nPhis+1)
	for i := 0; i < nPhis; i++ {
		fwdOff[i+1] = fwdOff[i] + fwdCount[i]
		revOff[i+1] = revOff[i] + revCount[i]
	}
	fwdAdj := make([]int32, len(edges))
	revAdj := make([]int32, len(edges))
	copy(fwdCount, fwdOff[:nPhis])
	copy(revCount, revOff[:nPhis])
	for _, e := range edges {
		fwdAdj[fwdCount[e.from]] = e.to
		fwdCount[e.from]++
		revAdj[revCount[e.to]] = e.from
		revCount[e.to]++
	}
	// Iterative Kosaraju traversal avoids a call-stack dependency on adversarial
	// bytecode. Every vertex/edge visit shares the original analysis budget.
	type visit struct{ node, next int }
	seen := make([]bool, nPhis)
	order := make([]int, 0, nPhis)
	stack := make([]visit, 0, 16)
	for start := 0; start < nPhis; start++ {
		if seen[start] {
			continue
		}
		seen[start] = true
		stack = append(stack[:0], visit{node: start})
		for len(stack) != 0 {
			if err := charge(ctr, 1); err != nil {
				return err
			}
			top := &stack[len(stack)-1]
			base := int(fwdOff[top.node])
			deg := int(fwdOff[top.node+1]) - base
			if top.next == deg {
				order = append(order, top.node)
				stack = stack[:len(stack)-1]
				continue
			}
			next := int(fwdAdj[base+top.next])
			top.next++
			if !seen[next] {
				seen[next] = true
				stack = append(stack, visit{node: next})
			}
		}
	}
	component := make([]int, nPhis)
	for i := range component {
		component[i] = -1
	}
	sccMembers := make([]int, 0, nPhis)
	groupOff := make([]int32, 1, nPhis+1)
	pending := make([]int, 0, 16)
	numGroups := 0
	for at := len(order) - 1; at >= 0; at-- {
		start := order[at]
		if component[start] >= 0 {
			continue
		}
		id := numGroups
		numGroups++
		component[start] = id
		pending = append(pending[:0], start)
		for len(pending) > 0 {
			if err := charge(ctr, 1); err != nil {
				return err
			}
			n := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			sccMembers = append(sccMembers, n)
			for _, next32 := range revAdj[revOff[n]:revOff[n+1]] {
				if err := charge(ctr, 1); err != nil {
					return err
				}
				next := int(next32)
				if component[next] < 0 {
					component[next] = id
					pending = append(pending, next)
				}
			}
		}
		groupOff = append(groupOff, int32(len(sccMembers)))
	}
	var aliasesFast map[uint64]Origin
	var aliasesSlow map[Origin]Origin
	aliasCount := 0
	lookupAlias := func(o Origin) (Origin, bool) {
		if o.Kind != OriginPhi {
			return Origin{}, false
		}
		if pk, ok := packOrigin(o); ok {
			r, found := aliasesFast[pk]
			return r, found
		}
		r, found := aliasesSlow[o]
		return r, found
	}
	resolve := func(o Origin) Origin {
		if replacement, known := lookupAlias(o); known {
			return replacement // dependency components were already resolved
		}
		return o
	}
	// Reverse component order visits inputs before their users. Each alias is
	// stored with its final representative, so rewriting uses is linear.
	for id := numGroups - 1; id >= 0; id-- {
		var external Origin
		have, different := false, false
		members := sccMembers[groupOff[id]:groupOff[id+1]]
		for _, n := range members {
			for _, operand := range fn.Phis[n].Operands {
				if err := charge(ctr, 1); err != nil {
					return err
				}
				o := operand.Origin
				if o.Kind == OriginPhi {
					if j, known := lookupIndex(o); known && component[j] == id {
						continue
					}
					o = resolve(o)
				}
				if !have {
					external, have = o, true
				} else if o != external {
					different = true
				}
			}
		}
		if !have {
			return fmt.Errorf("invalid_input: phi cycle has no incoming value")
		}
		if !different {
			for _, n := range members {
				orig := origins[n]
				aliasCount++
				if pk, ok := packOrigin(orig); ok {
					if aliasesFast == nil {
						aliasesFast = make(map[uint64]Origin, nPhis)
					}
					aliasesFast[pk] = external
				} else {
					if aliasesSlow == nil {
						aliasesSlow = make(map[Origin]Origin, 4)
					}
					aliasesSlow[orig] = external
				}
			}
		}
	}
	// When called from Build (mem != nil), every origin slice in fn is
	// Build-owned and alias replacements are already flattened to final
	// representatives (idempotent across overlapping sub-slices), so rewriting
	// in place avoids cloning gigabytes of unchanged/aliased slices while
	// preserving exact sharing and retained memory. Direct callers (mem == nil)
	// keep copy-on-write isolation for external snapshots.
	var rewrittenLen map[*Origin]int
	var rewritten map[*Origin][]Origin
	if aliasCount > 0 {
		if mem != nil {
			rewrittenLen = make(map[*Origin]int)
		} else {
			rewritten = make(map[*Origin][]Origin)
		}
	}
	rewrite := func(field *[]Origin) error {
		list := *field
		if len(list) == 0 {
			return nil
		}
		if err := charge(ctr, uint64(len(list))); err != nil {
			return err
		}
		if aliasCount == 0 {
			return nil
		}
		first := &list[0]
		if mem != nil {
			prev := rewrittenLen[first]
			if prev >= len(list) {
				return nil
			}
			for i := prev; i < len(list); i++ {
				o := list[i]
				if o.Kind != OriginPhi {
					continue
				}
				if replacement, ok := lookupAlias(o); ok {
					list[i] = replacement
				}
			}
			rewrittenLen[first] = len(list)
			return nil
		}
		out := rewritten[first]
		if len(out) < len(list) {
			out = nil
			for i, o := range list {
				if o.Kind != OriginPhi {
					continue
				}
				if replacement, ok := lookupAlias(o); ok {
					if out == nil {
						out = slices.Clone(list)
					}
					out[i] = replacement
				}
			}
			if out == nil {
				return nil
			}
			rewritten[first] = out
		}
		*field = out[:len(list)]
		return nil
	}
	for i := range fn.Blocks {
		if err := rewrite(&fn.Blocks[i].InOrig); err != nil {
			return err
		}
		if err := rewrite(&fn.Blocks[i].OutOrig); err != nil {
			return err
		}
	}
	for i := range fn.Instructions {
		r := &fn.Instructions[i]
		if err := rewrite(&r.BeforeOrigins); err != nil {
			return err
		}
		if err := rewrite(&r.Uses); err != nil {
			return err
		}
		if err := rewrite(&r.Results); err != nil {
			return err
		}
	}
	for id, state := range fn.EdgeStates {
		if err := rewrite(&state.Origins); err != nil {
			return err
		}
		fn.EdgeStates[id] = state
	}
	retained := fn.Phis[:0]
	for i, p := range fn.Phis {
		if _, removed := lookupAlias(origins[i]); removed {
			continue
		}
		for j := range p.Operands {
			if err := charge(ctr, 1); err != nil {
				return err
			}
			p.Operands[j].Origin = resolve(p.Operands[j].Origin)
		}
		p.ID = ValueID(len(retained) + 1)
		retained = append(retained, p)
	}
	fn.Phis = retained
	return nil
}
