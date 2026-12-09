package ssabuild

import (
	"encoding/binary"
	"fmt"
	"math/rand"
	"slices"
	"sort"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
)

type Options struct {
	Superclass       func(string) (string, bool)
	MaxUpdates       int
	MaxRetainedBytes int64
	Counter          WorkCounter
	LIFO             bool
	Shuffle          bool
	ShuffleSeed      int64
}

func Build(ir *methodir.MethodIR, opt Options) (*Function, error) {
	if ir == nil {
		return nil, fmt.Errorf("invalid_input: nil MethodIR")
	}
	maxUp := opt.MaxUpdates
	if maxUp == 0 {
		maxUp = 1000000
	}
	if maxUp < 0 {
		return nil, fmt.Errorf("invalid_input: negative update budget")
	}
	ctr := opt.Counter
	if ctr == nil {
		ctr = &LimitCounter{Max: uint64(maxUp)}
	}
	mem := newRetainedMemory(opt.MaxRetainedBytes, ctr)
	fn := &Function{IR: ir, Blocks: make([]BlockFrame, len(ir.Blocks)), EdgeStates: make(map[methodir.EdgeID]EdgeState, len(ir.Edges)+1)}
	if len(ir.Blocks) == 0 {
		return fn, nil
	}
	index := make(map[methodir.BlockID]int, len(ir.Blocks))
	blockOf := make(map[uint16]methodir.BlockID, len(ir.Blocks))
	for i, b := range ir.Blocks {
		fn.Blocks[i] = BlockFrame{ID: b.ID, First: b.FirstPC}
		index[b.ID] = i
		blockOf[b.FirstPC] = b.ID
	}
	entryID, ok := blockOf[ir.EntryPC]
	if !ok {
		return nil, fmt.Errorf("invalid_input: missing entry block")
	}
	entry, err := initialFrame(ir)
	if err != nil {
		return nil, err
	}
	if err := entry.Validate(); err != nil {
		return nil, err
	}
	// A distinct edge kind retains method entry independently of all backedges.
	entryEdge := methodir.Edge{ID: methodir.EdgeID{From: methodir.InstrID(ir.EntryPC), To: methodir.InstrID(ir.EntryPC), Kind: EntryEdgeKind}, From: methodir.InstrID(ir.EntryPC), To: methodir.InstrID(ir.EntryPC), Kind: EntryEdgeKind}
	fn.entryEdge = &entryEdge
	incoming := make(map[uint16][]methodir.Edge, len(ir.Blocks))
	incoming[ir.EntryPC] = []methodir.Edge{entryEdge}
	fn.incoming = incoming
	outgoing := make(map[methodir.InstrID][]methodir.Edge, len(ir.Blocks))
	hasExEdge := map[methodir.InstrID]bool{}
	for _, e := range ir.Edges {
		pc := uint16(e.To)
		if _, ok := blockOf[pc]; !ok {
			return nil, fmt.Errorf("invalid_input: edge target is not a block entry")
		}
		incoming[pc] = append(incoming[pc], e)
		outgoing[e.From] = append(outgoing[e.From], e)
		if e.Kind == core.EdgeException {
			hasExEdge[e.From] = true
		}
	}
	for _, edges := range incoming {
		if len(edges) > 1 {
			sort.Slice(edges, func(i, j int) bool { return methodir.CompareEdgeIDLex(edges[i].ID, edges[j].ID) < 0 })
		}
	}
	entryState := EdgeState{Frame: entry.ShareClone(), Origins: ParameterOrigins(entry)}
	if err := mem.replaceState(frametransfer.Frame{}, entryState.Frame, nil, entryState.Origins); err != nil {
		return nil, err
	}
	fn.EdgeStates[entryEdge.ID] = entryState
	pending := make([]methodir.BlockID, 1, len(ir.Blocks))
	pending[0] = entryID
	inQ := make([]bool, len(ir.Blocks))
	inQ[index[entryID]] = true
	var rng *rand.Rand
	if opt.Shuffle {
		rng = rand.New(rand.NewSource(opt.ShuffleSeed))
	}
	records := make([]InstructionValues, len(ir.Instrs))
	recordIndex := make(map[uint16]int, len(ir.Instrs))
	recorded := make([]bool, len(records))
	for i, ins := range ir.Instrs {
		recordIndex[ins.PC] = i
	}
	catchTypes := map[uint16]frametransfer.Type{}
	for pc, classes := range ir.CaughtClasses() {
		catchTypes[pc] = frametransfer.CatchEntryType(classes, opt.Superclass)
	}
	frontier := originFrontier{high: make(map[*Origin]int, len(ir.Blocks)), maxStack: 4}
	if ir.Limits.Present {
		frontier.maxStack = ir.Limits.MaxStack
	}
	for len(pending) > 0 {
		if err := charge(ctr, 1); err != nil {
			return nil, err
		}
		fn.Work++
		qi := 0
		if opt.LIFO {
			qi = len(pending) - 1
		} else if opt.Shuffle && len(pending) > 1 {
			qi = rng.Intn(len(pending))
		}
		bid := pending[qi]
		pending = append(pending[:qi], pending[qi+1:]...)
		bi := index[bid]
		inQ[bi] = false
		b := ir.Blocks[bi]
		var joined frametransfer.Frame
		var origins []Origin
		contributors := 0
		for _, e := range incoming[b.FirstPC] {
			state, available := fn.EdgeStates[e.ID]
			if !available {
				continue
			} // absence is unreachable, never TOP
			fr, og := state.Frame, state.Origins
			contributors++
			if err := charge(ctr, uint64(1+len(og))); err != nil {
				return nil, err
			}
			if contributors == 1 {
				joined = fr.ShareCloneAll()
				origins = og
				continue
			}
			if err := joined.JoinInPlaceShared(&fr); err != nil {
				return nil, err
			}
			if len(origins) != len(og) {
				return nil, fmt.Errorf("invalid_input: origin join shape mismatch")
			}
		}
		if contributors == 0 {
			continue
		}
		// A join is a stable equation while its predecessor equations are
		// being solved. Collapsing equal operands here can make copying
		// cycles alternate between an upstream phi and this join forever.
		// Reachable predecessors only accumulate. Allocate one structural
		// identity per joined word; simplify redundant equations afterward.
		bf := &fn.Blocks[bi]
		if contributors > 1 {
			if bf.Reachable && len(bf.InOrig) == len(origins) {
				origins = bf.InOrig
			}
			origins = joinOrigins(joined, b, origins)
		}
		if bf.Reachable && bf.In.Equal(joined) && originsEqual(bf.InOrig, origins) {
			continue
		}
		cur := joined.ShareCloneAll()
		if err := mem.replaceState(bf.In, joined, bf.InOrig, origins); err != nil {
			return nil, err
		}
		bf.Reachable = true
		bf.In = joined
		bf.InOrig = origins
		curOrig := origins
		for _, iid := range b.InstrIDs {
			if err := charge(ctr, uint64(1+len(curOrig))); err != nil {
				return nil, err
			}
			ins, ok := ir.InstrByID(iid)
			if !ok {
				return nil, fmt.Errorf("invalid_input: missing instr %d", iid)
			}
			beforeOrig := curOrig
			ft := frametransfer.FromIR(ins)
			if loc := effectiveLocal(ins); loc >= 0 {
				ft.Local = loc
			}
			after, ex, err := frametransfer.TransferStepped(&cur, ft, hasExEdge[iid], true)
			if err != nil {
				return nil, err
			}
			afterOrig, record, err := transferOrigins(beforeOrig, cur, after, ins, &frontier)
			if err != nil {
				return nil, err
			}
			record.Before = cur
			record.BeforeOrigins = beforeOrig
			ri := recordIndex[ins.PC]
			if err := mem.replaceRecord(records[ri], record); err != nil {
				return nil, err
			}
			records[ri], recorded[ri] = record, true
			for _, e := range outgoing[iid] {
				if err := charge(ctr, 1); err != nil {
					return nil, err
				}
				var fr frametransfer.Frame
				var og []Origin
				old, exists := fn.EdgeStates[e.ID]
				if e.Kind == core.EdgeException {
					if ex == nil {
						return nil, fmt.Errorf("invalid_input: exception edge from nonthrowing pc %d", ins.PC)
					}
					fr = ex.ShareCloneAll()
					if caught, ok := catchTypes[uint16(e.To)]; ok {
						fr.SetStackSlot(0, caught)
					}
					if err := fr.ValidateStack(); err != nil {
						return nil, err
					}
					caught := Origin{Kind: OriginInstr, PC: ins.PC, Slot: -1, Aux: int(e.To)}
					og = exceptionOrigins(cur, fr, beforeOrig, caught, old.Origins)
					if exists && old.Frame.Equal(fr) && originsEqual(old.Origins, og) {
						continue
					}
				} else {
					if exists && old.Frame.Equal(after) && originsEqual(old.Origins, afterOrig) {
						continue
					}
					fr = after.ShareCloneAll()
					og = afterOrig
				}
				if err := mem.replaceState(old.Frame, fr, old.Origins, og); err != nil {
					return nil, err
				}
				fn.EdgeStates[e.ID] = EdgeState{Frame: fr, Origins: og}
				tb := blockOf[uint16(e.To)]
				tbi := index[tb]
				if !inQ[tbi] {
					inQ[tbi] = true
					pending = append(pending, tb)
				}
			}
			cur = after
			curOrig = afterOrig
		}
		if err := mem.replaceState(bf.Out, cur, bf.OutOrig, curOrig); err != nil {
			return nil, err
		}
		bf.Out, bf.OutOrig = cur, curOrig
	}
	fn.Instructions = records[:0]
	for i, live := range recorded {
		if live {
			fn.Instructions = append(fn.Instructions, records[i])
		}
	}
	clear(records[len(fn.Instructions):])
	if err := assignPhis(fn, ctr); err != nil {
		return nil, err
	}
	if err := simplifyPhiCopiesWithMemory(fn, ctr, mem); err != nil {
		return nil, err
	}
	if err := bindValues(fn, ctr); err != nil {
		return nil, err
	}
	for i := range fn.Instructions {
		fn.Instructions[i].Before.Seal()
	}
	for i := range fn.Blocks {
		fn.Blocks[i].In.Seal()
		fn.Blocks[i].Out.Seal()
	}
	for id, state := range fn.EdgeStates {
		state.Frame.Seal()
		fn.EdgeStates[id] = state
	}
	return fn, nil
}

func joinOrigins(f frametransfer.Frame, block methodir.Block, origins []Origin) []Origin {
	out := origins
	copied := false
	for _, part := range []struct {
		types  []frametransfer.Type
		offset int
	}{{f.Locals, 0}, {f.Stack, len(f.Locals)}} {
		for i, t := range part.types {
			at := part.offset + i
			want := Origin{Kind: OriginPhi, PC: block.FirstPC, Slot: at, Aux: int(block.ID)}
			if t.Kind == frametransfer.Top {
				want = Origin{Kind: OriginTop, Slot: at}
			} else if t.Kind.IsTail() && i > 0 {
				want = out[at-1]
			}
			if want != out[at] {
				if !copied {
					out = slices.Clone(origins)
					copied = true
				}
				out[at] = want
			}
		}
	}
	return out
}

func effectiveLocal(ins methodir.Instr) int {
	acc := core.LocalAccessOf(ins.Opcode)
	if !acc.Read && !acc.Write {
		return -1
	}
	if ins.Local >= 0 {
		return ins.Local
	}
	if acc.Slot >= 0 {
		return acc.Slot
	}

	if ins.Wide && len(ins.Data) >= 2 {
		return int(binary.BigEndian.Uint16(ins.Data))
	}
	if len(ins.Data) > 0 {
		return int(ins.Data[0])
	}
	return -1
}

func initialFrame(ir *methodir.MethodIR) (frametransfer.Frame, error) {
	args, _, _, err := frametransfer.ParseDescriptor(ir.Descriptor)
	if err != nil {
		return frametransfer.Frame{}, err
	}
	slots := 0
	if !ir.IsStatic {
		slots = 1
	}
	for _, a := range args {
		slots += a.Width()
	}
	max := slots
	for _, in := range ir.Instrs {
		loc := effectiveLocal(in)
		if loc < 0 {
			continue
		}
		width := core.LocalAccessOf(in.Opcode).Width
		if width < 1 {
			width = 1
		}
		if loc+width > max {
			max = loc + width
		}
	}
	if max > 65535 {
		return frametransfer.Frame{}, fmt.Errorf("invalid_input: method locals exceed JVM limit")
	}
	var f frametransfer.Frame
	if ir.Limits.Present {
		if max > ir.Limits.MaxLocals {
			return frametransfer.Frame{}, fmt.Errorf("invalid_input: local access/parameters exceed declared max_locals")
		}
		f, err = frametransfer.NewFrameWithLimits(ir.Limits.MaxLocals, ir.Limits.MaxStack)
		if err != nil {
			return frametransfer.Frame{}, err
		}
	} else {
		f = frametransfer.NewFrame(max)
	}
	f.DirectSuperClass = strings.ReplaceAll(ir.Limits.DirectSuperClass, ".", "/")
	f.ThisClass = strings.ReplaceAll(ir.ClassName, ".", "/")
	slot := 0
	if !ir.IsStatic {
		typ := frametransfer.RefOf(f.ThisClass)
		if ir.Name == "<init>" {
			typ = frametransfer.T(frametransfer.UninitThis)
		}
		if err := f.StoreLocal(0, typ); err != nil {
			return frametransfer.Frame{}, err
		}
		slot = 1
	}
	for _, a := range args {
		if err := f.StoreLocal(slot, a); err != nil {
			return frametransfer.Frame{}, err
		}
		slot += a.Width()
	}
	return f, nil
}

// ParameterOrigins labels the initialized slots of the entry frame.
func ParameterOrigins(f frametransfer.Frame) []Origin {
	n := len(f.Locals) + len(f.Stack)
	out := make([]Origin, n)
	for i := 0; i < n; i++ {
		var t frametransfer.Type
		if i < len(f.Locals) {
			t = f.Locals[i]
		} else {
			t = f.Stack[i-len(f.Locals)]
		}
		if t.Kind.IsTail() && i > 0 {
			out[i] = out[i-1]
		} else if t.Kind == frametransfer.Top {
			out[i] = Origin{Kind: OriginTop, Slot: i}
		} else {
			out[i] = Origin{Kind: OriginParam, Slot: i}
		}
	}
	return out
}

func originsEqual(a, b []Origin) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0] || slices.Equal(a, b))
}

func exceptionOrigins(before, handler frametransfer.Frame, origins []Origin, caught Origin, old []Origin) []Origin {
	n := len(handler.Locals)
	unchanged := sameLocalOrigins(before.Locals, handler.Locals)
	if unchanged && len(old) == n+1 && old[n] == caught && originsEqual(origins[:n], old[:n]) {
		return old
	}
	out := make([]Origin, n+1)
	copy(out[:n], origins)
	if !unchanged {
		for i, t := range handler.Locals {
			if t.Kind == frametransfer.Top {
				out[i] = Origin{Kind: OriginTop, Slot: i}
			}
		}
	}
	out[n] = caught
	return out
}

func assignPhis(fn *Function, ctr WorkCounter) error {
	type key struct {
		b methodir.BlockID
		s SlotKey
	}
	next := ValueID(1)
	var phis []Phi
	for _, b := range fn.Blocks {
		if err := charge(ctr, uint64(1+len(b.InOrig))); err != nil {
			return err
		}
		preds := fn.incoming[b.First]
		if !b.Reachable || len(preds) < 2 {
			continue
		}
		nloc := len(b.In.Locals)
		nstack := len(b.In.Stack)
		for i := 0; i < nloc+nstack; i++ {
			sk := SlotKey{Local: i < nloc, Index: i}
			if i >= nloc {
				sk.Index = i - nloc
			}
			var t frametransfer.Type
			if sk.Local {
				t = b.In.Locals[sk.Index]
			} else {
				t = b.In.Stack[sk.Index]
			}
			if t.Kind == frametransfer.Top || t.Kind.IsTail() {
				continue
			}
			var ops []PhiOperand
			for _, e := range preds {
				if err := charge(ctr, 1); err != nil {
					return err
				}
				state, available := fn.EdgeStates[e.ID]
				if !available {
					continue
				}
				fr, og := state.Frame, state.Origins
				idx := sk.Index
				if !sk.Local {
					idx = len(fr.Locals) + sk.Index
				}
				var o Origin
				if idx >= 0 && idx < len(og) {
					o = og[idx]
				} else {
					return fmt.Errorf("invalid_input: missing reachable phi origin at %d", idx)
				}
				ops = append(ops, PhiOperand{Edge: e.ID, Origin: o})
			}
			if b.InOrig[i] != (Origin{Kind: OriginPhi, PC: b.First, Slot: i, Aux: int(b.ID)}) {
				continue
			}
			if len(ops) > 1 {
				sort.Slice(ops, func(i, j int) bool { return methodir.CompareEdgeIDLex(ops[i].Edge, ops[j].Edge) < 0 })
			}
			p := Phi{ID: next, Block: b.ID, Slot: sk, Type: t.DropValue(), Operands: ops}
			next++
			phis = append(phis, p)
		}
	}
	sort.Slice(phis, func(i, j int) bool {
		if phis[i].Block != phis[j].Block {
			return phis[i].Block < phis[j].Block
		}
		if phis[i].Slot.Local != phis[j].Slot.Local {
			return phis[i].Slot.Local
		}
		return phis[i].Slot.Index < phis[j].Slot.Index
	})
	for i := range phis {
		phis[i].ID = ValueID(i + 1)
	}
	fn.Phis = phis
	return nil
}
