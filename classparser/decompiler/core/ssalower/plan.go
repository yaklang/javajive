package ssalower

import (
	"fmt"
	"sort"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
)

// Spill reads an already materialized pre-throw local. An emitter must read
// LocalSlot at PC, never re-evaluate the instruction recorded in Source's origin.
// Destination is a dedicated phi local declared outside the protected region.
type Spill struct {
	Handler             methodir.BlockID
	Destination, Source VarID
	LocalSlot           int
	Type                frametransfer.Type
}
type SpillSite struct {
	PC       uint16
	Coverage []Range
	Spills   []Spill
	Moves    []Move
}

// CatchBinding binds a handler's stack value from its catch parameter, which
// exists only AFTER throwing. It must never be used as a pre-throw copy source.
type CatchBinding struct {
	Handler     methodir.BlockID
	Destination VarID
	Type        frametransfer.Type
}
type ExceptionPlan struct {
	Sites []SpillSite
	Catch []CatchBinding
}
type Options struct {
	MaxSpills int
}

func exceptionPlan(fn *ssabuild.Function, values *ValueRegistry, cov map[uint16][]Range, maxSpills int, counter ssabuild.WorkCounter) (ExceptionPlan, error) {
	return exceptionPlanWithPhis(fn, values, cov, maxSpills, nil, counter)
}

func compareEdgeIDOrder(a, b methodir.EdgeID) int {
	if a.From != b.From {
		if a.From < b.From {
			return -1
		}
		return 1
	}
	if a.To != b.To {
		if a.To < b.To {
			return -1
		}
		return 1
	}
	if a.Kind != b.Kind {
		if a.Kind < b.Kind {
			return -1
		}
		return 1
	}
	if a.CaseValue != b.CaseValue {
		if a.CaseValue < b.CaseValue {
			return -1
		}
		return 1
	}
	if a.HandlerOrder != b.HandlerOrder {
		if a.HandlerOrder < b.HandlerOrder {
			return -1
		}
		return 1
	}
	return 0
}

func exceptionPlanWithPhis(fn *ssabuild.Function, values *ValueRegistry, cov map[uint16][]Range, maxSpills int, phisByBlock map[methodir.BlockID][]ssabuild.Phi, counter ssabuild.WorkCounter) (ExceptionPlan, error) {
	fail := func(format string, args ...any) (ExceptionPlan, error) {
		return ExceptionPlan{}, fmt.Errorf("unsupported: exception phi: "+format, args...)
	}
	if maxSpills <= 0 {
		return fail("positive spill budget required")
	}
	if err := chargeWork(counter, uint64(len(fn.IR.Edges))); err != nil {
		return ExceptionPlan{}, err
	}
	var seenEdge map[methodir.EdgeID]struct{}
	var exEdgeFrom map[methodir.EdgeID]uint16
	var handlers map[methodir.BlockID]bool
	var prevID methodir.EdgeID
	for i, e := range fn.IR.Edges {
		if err := chargeWork(counter, 1); err != nil {
			return ExceptionPlan{}, err
		}
		if seenEdge != nil {
			if _, ok := seenEdge[e.ID]; ok {
				return fail("duplicate edge %s", e.ID)
			}
			seenEdge[e.ID] = struct{}{}
		} else if i > 0 {
			cmp := compareEdgeIDOrder(prevID, e.ID)
			if cmp == 0 {
				return fail("duplicate edge %s", e.ID)
			}
			if cmp > 0 {
				seenEdge = make(map[methodir.EdgeID]struct{}, len(fn.IR.Edges))
				for j := 0; j < i; j++ {
					seenEdge[fn.IR.Edges[j].ID] = struct{}{}
				}
				if _, ok := seenEdge[e.ID]; ok {
					return fail("duplicate edge %s", e.ID)
				}
				seenEdge[e.ID] = struct{}{}
			}
		}
		prevID = e.ID
		if e.Kind != core.EdgeException {
			continue
		}
		if _, ok := fn.EdgeStates[e.ID]; !ok {
			continue
		}
		b, ok := fn.IR.BlockOf(e.To)
		if !ok {
			return fail("handler block missing")
		}
		if handlers == nil {
			handlers = make(map[methodir.BlockID]bool)
			exEdgeFrom = make(map[methodir.EdgeID]uint16)
		}
		handlers[b.ID] = true
		exEdgeFrom[e.ID] = uint16(e.From)
	}
	if len(handlers) == 0 {
		for range fn.Instructions {
			if err := chargeWork(counter, 1); err != nil {
				return ExceptionPlan{}, err
			}
		}
		if err := chargeWork(counter, uint64(len(fn.Blocks))+sortWork(len(fn.Blocks))); err != nil {
			return ExceptionPlan{}, err
		}
		for range fn.Blocks {
			if err := chargeWork(counter, 1); err != nil {
				return ExceptionPlan{}, err
			}
		}
		return ExceptionPlan{}, nil
	}
	out := ExceptionPlan{}
	sites := map[uint16]*SpillSite{}
	siteSpills := map[uint16]map[VarID]Spill{}
	before := make(map[uint16]*ssabuild.InstructionValues, len(fn.Instructions))
	for i := range fn.Instructions {
		if err := chargeWork(counter, 1); err != nil {
			return ExceptionPlan{}, err
		}
		v := &fn.Instructions[i]
		before[v.PC] = v
	}
	count := 0
	// Iterate blocks and phis in deterministic order, never a map traversal.
	if err := chargeWork(counter, uint64(len(fn.Blocks))+sortWork(len(fn.Blocks))); err != nil {
		return ExceptionPlan{}, err
	}
	handlerBlocks := make([]*ssabuild.BlockFrame, 0, len(handlers))
	nonHandlerCount := 0
	for i := range fn.Blocks {
		b := &fn.Blocks[i]
		if handlers[b.ID] {
			handlerBlocks = append(handlerBlocks, b)
		} else {
			nonHandlerCount++
		}
	}
	sort.Slice(handlerBlocks, func(i, j int) bool { return handlerBlocks[i].ID < handlerBlocks[j].ID })
	if nonHandlerCount > 0 {
		for i := 0; i < nonHandlerCount; i++ {
			if err := chargeWork(counter, 1); err != nil {
				return ExceptionPlan{}, err
			}
		}
	}
	for _, b := range handlerBlocks {
		if err := chargeWork(counter, 1); err != nil {
			return ExceptionPlan{}, err
		}
		// Normal predecessors populate the same phi using their normal edge
		// schedules. Only exceptional predecessors read a pre-throw frame.
		incoming, err := fn.IncomingWithCounter(b.First, counter)
		if err != nil {
			return ExceptionPlan{}, err
		}
		if len(b.In.Stack) != 1 || b.In.Stack[0].Kind != frametransfer.Ref || len(b.InOrig) != len(b.In.Locals)+1 {
			return fail("handler %d lacks one typed catch stack value", b.ID)
		}
		catchID, err := values.Origin(b.InOrig[len(b.In.Locals)])
		if err != nil {
			return ExceptionPlan{}, err
		}
		if err := chargeWork(counter, 1); err != nil {
			return ExceptionPlan{}, err
		}
		out.Catch = append(out.Catch, CatchBinding{Handler: b.ID, Destination: catchID, Type: b.In.Stack[0].DropValue()})
		var phis []ssabuild.Phi
		if phisByBlock != nil {
			phis = phisByBlock[b.ID]
		} else {
			phis, err = fn.PhisOfWithCounter(b.ID, counter)
			if err != nil {
				return ExceptionPlan{}, err
			}
		}
		for _, p := range phis {
			if err := chargeWork(counter, 1); err != nil {
				return ExceptionPlan{}, err
			}
			if err := chargeWork(counter, uint64(len(incoming))); err != nil {
				return ExceptionPlan{}, err
			}
			expected := make(map[methodir.EdgeID]bool, len(incoming))
			for _, e := range incoming {
				if err := chargeWork(counter, 1); err != nil {
					return ExceptionPlan{}, err
				}
				if _, ok := fn.EdgeStates[e.ID]; ok {
					expected[e.ID] = true
				}
			}
			if len(expected) == 0 || len(p.Operands) != len(expected) {
				return fail("phi %d missing predecessor operand", p.ID)
			}
			used := make(map[methodir.EdgeID]bool, len(p.Operands))
			for _, op := range p.Operands {
				if err := chargeWork(counter, 1); err != nil {
					return ExceptionPlan{}, err
				}
				if !expected[op.Edge] || used[op.Edge] {
					return fail("phi %d operand/edge mismatch", p.ID)
				}
				used[op.Edge] = true
				state := fn.EdgeStates[op.Edge]
				slot := p.Slot.Index
				if !p.Slot.Local {
					slot += len(state.Frame.Locals)
				}
				if slot < 0 || slot >= len(state.Origins) || state.Origins[slot] != op.Origin {
					return fail("phi %d operand does not match edge snapshot", p.ID)
				}
			}
			dst, err := values.Phi(p)
			if err != nil {
				return ExceptionPlan{}, err
			}
			if !p.Slot.Local {
				if p.Slot.Index != 0 || dst != catchID {
					return fail("phi %d is not catch binding", p.ID)
				}
				continue
			}
			if !spillType(p.Type) {
				return fail("phi %d has uninitialized or noncomputational type", p.ID)
			}
			for _, op := range p.Operands {
				if err := chargeWork(counter, 1); err != nil {
					return ExceptionPlan{}, err
				}
				pc, isEx := exEdgeFrom[op.Edge]
				if !isEx {
					continue
				}
				state := fn.EdgeStates[op.Edge]
				pre, ok := before[pc]
				slot := p.Slot.Index
				if !ok || slot < 0 || slot >= len(pre.Before.Locals) || slot >= len(pre.BeforeOrigins) || slot >= len(state.Frame.Locals) || slot >= len(state.Origins) {
					return fail("PC %d lacks pre-throw local snapshot", pc)
				}
				typ := pre.Before.Locals[slot]
				if !compatibleExceptionSpillType(p.Type, typ) || !state.Frame.Locals[slot].DropValue().Equal(typ.DropValue()) {
					return fail("PC %d local %d requires type conversion or initialization", pc, slot)
				}
				if pre.BeforeOrigins[slot] != op.Origin || state.Origins[slot] != op.Origin {
					return fail("PC %d operand is not before-state local %d", pc, slot)
				}
				src, err := values.Origin(op.Origin)
				if err != nil {
					return ExceptionPlan{}, err
				}
				site := sites[pc]
				if site == nil {
					coverage, err := rangesForPCWithCounter(cov, pc, counter)
					if err != nil {
						return ExceptionPlan{}, err
					}
					site = &SpillSite{PC: pc, Coverage: coverage}
					sites[pc] = site
					siteSpills[pc] = map[VarID]Spill{}
				}
				if existing, duplicate := siteSpills[pc][dst]; duplicate {
					if existing.Source != src || existing.LocalSlot != slot {
						return fail("PC %d conflicting destination %d", pc, dst)
					}
					continue
				}
				if count >= maxSpills {
					return fail("spill budget exceeded")
				}
				count++
				spill := Spill{Handler: b.ID, Destination: dst, Source: src, LocalSlot: slot, Type: p.Type.DropValue()}
				if err := chargeWork(counter, 1); err != nil {
					return ExceptionPlan{}, err
				}
				site.Spills = append(site.Spills, spill)
				siteSpills[pc][dst] = spill
			}
		}
	}
	if err := chargeWork(counter, uint64(len(sites))*2+sortWork(len(sites))); err != nil {
		return ExceptionPlan{}, err
	}
	pcs := make([]int, 0, len(sites))
	for pc := range sites {
		pcs = append(pcs, int(pc))
	}
	sort.Ints(pcs)
	for _, pc := range pcs {
		if err := chargeWork(counter, 1); err != nil {
			return ExceptionPlan{}, err
		}
		s := sites[uint16(pc)]
		if err := chargeWork(counter, sortWork(len(s.Spills))+uint64(len(s.Spills))); err != nil {
			return ExceptionPlan{}, err
		}
		sort.Slice(s.Spills, func(i, j int) bool { return s.Spills[i].Destination < s.Spills[j].Destination })
		copies := make([]Copy, 0, len(s.Spills))
		for _, sp := range s.Spills {
			if err := chargeWork(counter, 1); err != nil {
				return ExceptionPlan{}, err
			}
			copies = append(copies, Copy{Dst: sp.Destination, Src: sp.Source})
		}
		moves, err := values.sequentializeWithCounter(copies, counter)
		if err != nil {
			return ExceptionPlan{}, err
		}
		s.Moves = moves
		out.Sites = append(out.Sites, *s)
	}
	return out, nil
}
func spillType(t frametransfer.Type) bool {
	return t.Computational() && t.Kind != frametransfer.UninitNew && t.Kind != frametransfer.UninitThis
}

func compatibleExceptionSpillType(phiType, preType frametransfer.Type) bool {
	if !spillType(phiType) || !spillType(preType) {
		return false
	}
	joined, ok := frametransfer.JoinTypes(phiType.DropValue(), preType.DropValue())
	return ok && joined.DropValue().Equal(phiType.DropValue())
}
