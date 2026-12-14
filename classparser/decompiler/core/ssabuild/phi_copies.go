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
	if len(fn.Phis) == 0 {
		return nil
	}
	blocks := make(map[int]*BlockFrame, len(fn.Blocks))
	for i := range fn.Blocks {
		if err := charge(ctr, 1); err != nil {
			return err
		}
		b := &fn.Blocks[i]
		blocks[int(b.ID)] = b
	}
	origins := make([]Origin, len(fn.Phis))
	index := map[Origin]int{}
	for i, p := range fn.Phis {
		if err := charge(ctr, 1); err != nil {
			return err
		}
		b, ok := blocks[int(p.Block)]
		if !ok {
			return fmt.Errorf("invalid_input: missing phi block")
		}
		slot := p.Slot.Index
		if !p.Slot.Local {
			slot += len(b.In.Locals)
		}
		o := Origin{Kind: OriginPhi, PC: b.First, Slot: slot, Aux: int(p.Block)}
		if _, duplicate := index[o]; duplicate {
			return fmt.Errorf("invalid_input: duplicate phi equation")
		}
		origins[i], index[o] = o, i
	}
	forward, reverse := make([][]int, len(fn.Phis)), make([][]int, len(fn.Phis))
	for i, p := range fn.Phis {
		for _, operand := range p.Operands {
			if err := charge(ctr, 1); err != nil {
				return err
			}
			if operand.Origin.Kind != OriginPhi {
				continue
			}
			j, known := index[operand.Origin]
			if !known {
				return fmt.Errorf("invalid_input: undefined phi input %s", operand.Origin.Key())
			}
			forward[i] = append(forward[i], j)
			reverse[j] = append(reverse[j], i)
		}
	}
	// Iterative Kosaraju traversal avoids a call-stack dependency on adversarial
	// bytecode. Every vertex/edge visit shares the original analysis budget.
	type visit struct{ node, next int }
	seen := make([]bool, len(fn.Phis))
	order := make([]int, 0, len(fn.Phis))
	for start := range fn.Phis {
		if seen[start] {
			continue
		}
		seen[start] = true
		stack := []visit{{node: start}}
		for len(stack) != 0 {
			if err := charge(ctr, 1); err != nil {
				return err
			}
			top := &stack[len(stack)-1]
			if top.next == len(forward[top.node]) {
				order = append(order, top.node)
				stack = stack[:len(stack)-1]
				continue
			}
			next := forward[top.node][top.next]
			top.next++
			if !seen[next] {
				seen[next] = true
				stack = append(stack, visit{node: next})
			}
		}
	}
	component := make([]int, len(fn.Phis))
	for i := range component {
		component[i] = -1
	}
	groups := [][]int{}
	for at := len(order) - 1; at >= 0; at-- {
		start := order[at]
		if component[start] >= 0 {
			continue
		}
		id := len(groups)
		component[start] = id
		pending, members := []int{start}, []int{}
		for len(pending) > 0 {
			if err := charge(ctr, 1); err != nil {
				return err
			}
			n := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			members = append(members, n)
			for _, next := range reverse[n] {
				if err := charge(ctr, 1); err != nil {
					return err
				}
				if component[next] < 0 {
					component[next] = id
					pending = append(pending, next)
				}
			}
		}
		groups = append(groups, members)
	}
	aliases := map[Origin]Origin{}
	var aliasesFast map[uint64]Origin
	var aliasesSlow map[Origin]Origin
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
		if o.Kind != OriginPhi {
			return o
		}
		if replacement, known := aliases[o]; known {
			return replacement // dependency components were already resolved
		}
		return o
	}
	// Reverse component order visits inputs before their users. Each alias is
	// stored with its final representative, so rewriting uses is linear.
	for id := len(groups) - 1; id >= 0; id-- {
		var external Origin
		have, different := false, false
		for _, n := range groups[id] {
			for _, operand := range fn.Phis[n].Operands {
				if err := charge(ctr, 1); err != nil {
					return err
				}
				o := operand.Origin
				if o.Kind == OriginPhi {
					if j, known := index[o]; known && component[j] == id {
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
			for _, n := range groups[id] {
				orig := origins[n]
				aliases[orig] = external
				if pk, ok := packOrigin(orig); ok {
					if aliasesFast == nil {
						aliasesFast = make(map[uint64]Origin, len(fn.Phis))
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
	if len(aliases) > 0 {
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
		if len(aliases) == 0 {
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
		for _, list := range []*[]Origin{&r.BeforeOrigins, &r.Uses, &r.Results} {
			if err := rewrite(list); err != nil {
				return err
			}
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
		if _, removed := aliases[origins[i]]; removed {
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
