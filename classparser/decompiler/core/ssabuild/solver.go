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
	maxPC := int(ir.EntryPC)
	for i, b := range ir.Blocks {
		fn.Blocks[i] = BlockFrame{ID: b.ID, First: b.FirstPC}
		if int(b.FirstPC) > maxPC {
			maxPC = int(b.FirstPC)
		}
	}
	denseInstrIDs := true
	for _, ins := range ir.Instrs {
		if ins.ID != methodir.InstrID(ins.PC) {
			denseInstrIDs = false
		}
		if int(ins.PC) > maxPC {
			maxPC = int(ins.PC)
		}
	}
	for _, e := range ir.Edges {
		if int(e.From) > maxPC {
			maxPC = int(e.From)
		}
		if int(e.To) > maxPC {
			maxPC = int(e.To)
		}
	}

	var blockIdxByPC []int32
	var blockIdxMap map[uint16]int
	if maxPC+1 <= len(ir.Blocks)*8+512 {
		blockIdxByPC = make([]int32, maxPC+1)
		for i := range blockIdxByPC {
			blockIdxByPC[i] = -1
		}
		for i, b := range ir.Blocks {
			blockIdxByPC[b.FirstPC] = int32(i)
		}
	} else {
		blockIdxMap = make(map[uint16]int, len(ir.Blocks))
		for i, b := range ir.Blocks {
			blockIdxMap[b.FirstPC] = i
		}
	}
	fn.blockIdxByPC = blockIdxByPC
	fn.blockIdxMap = blockIdxMap

	entryBI := fn.blockIndexAtPC(ir.EntryPC)
	if entryBI < 0 {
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

	var instrIdxByPC []int32
	var recordIndexMap map[uint16]int
	if denseInstrIDs && maxPC+1 <= len(ir.Instrs)*8+512 {
		instrIdxByPC = make([]int32, maxPC+1)
		for i := range instrIdxByPC {
			instrIdxByPC[i] = -1
		}
		for i, ins := range ir.Instrs {
			if instrIdxByPC[ins.PC] != -1 {
				denseInstrIDs = false
			}
			instrIdxByPC[ins.PC] = int32(i)
		}
		if !denseInstrIDs {
			instrIdxByPC = nil
		}
	} else {
		denseInstrIDs = false
	}
	if !denseInstrIDs {
		recordIndexMap = make(map[uint16]int, len(ir.Instrs))
		for i, ins := range ir.Instrs {
			recordIndexMap[ins.PC] = i
		}
	}

	inCount := make([]int32, len(ir.Blocks))
	inCount[entryBI] = 1
	var outCount []int32
	var hasExDense []bool
	var outgoingMap map[methodir.InstrID][]methodir.Edge
	var hasExMap map[methodir.InstrID]bool
	totalDenseOut := 0
	if denseInstrIDs {
		outCount = make([]int32, len(ir.Instrs))
		hasExDense = make([]bool, len(ir.Instrs))
	} else {
		outgoingMap = make(map[methodir.InstrID][]methodir.Edge, len(ir.Blocks))
		hasExMap = map[methodir.InstrID]bool{}
	}
	for _, e := range ir.Edges {
		tbi := fn.blockIndexAtPC(uint16(e.To))
		if tbi < 0 {
			return nil, fmt.Errorf("invalid_input: edge target is not a block entry")
		}
		inCount[tbi]++
		if denseInstrIDs {
			if fi := instrIdxByPC[uint16(e.From)]; fi >= 0 {
				outCount[fi]++
				totalDenseOut++
				if e.Kind == core.EdgeException {
					hasExDense[fi] = true
				}
			}
		} else {
			outgoingMap[e.From] = append(outgoingMap[e.From], e)
			if e.Kind == core.EdgeException {
				hasExMap[e.From] = true
			}
		}
	}
	inOff := make([]int32, len(ir.Blocks)+1)
	for i, c := range inCount {
		inOff[i+1] = inOff[i] + c
	}
	inEdges := make([]methodir.Edge, int(inOff[len(ir.Blocks)]))
	inCur := make([]int32, len(ir.Blocks))
	copy(inCur, inOff[:len(ir.Blocks)])
	inEdges[inCur[entryBI]] = entryEdge
	inCur[entryBI]++

	var outOff []int32
	var outEdges []methodir.Edge
	var outCur []int32
	if denseInstrIDs {
		outOff = make([]int32, len(ir.Instrs)+1)
		for i, c := range outCount {
			outOff[i+1] = outOff[i] + c
		}
		outEdges = make([]methodir.Edge, totalDenseOut)
		outCur = make([]int32, len(ir.Instrs))
		copy(outCur, outOff[:len(ir.Instrs)])
	}
	for _, e := range ir.Edges {
		tbi := fn.blockIndexAtPC(uint16(e.To))
		inEdges[inCur[tbi]] = e
		inCur[tbi]++
		if denseInstrIDs {
			if fi := instrIdxByPC[uint16(e.From)]; fi >= 0 {
				outEdges[outCur[fi]] = e
				outCur[fi]++
			}
		}
	}
	for bi := range ir.Blocks {
		start, end := inOff[bi], inOff[bi+1]
		if end-start > 1 {
			edges := inEdges[start:end]
			sort.Slice(edges, func(i, j int) bool { return methodir.CompareEdgeIDLex(edges[i].ID, edges[j].ID) < 0 })
		}
	}
	fn.inEdges = inEdges
	fn.inOff = inOff

	var nextLocalsGen uint32 = 1
	allocLocalsGen := func() uint32 {
		if nextLocalsGen == 0 {
			return 0
		}
		g := nextLocalsGen
		nextLocalsGen++
		return g
	}
	entryState := EdgeState{Frame: entry.ShareClone(), Origins: ParameterOrigins(entry), LocalsGen: allocLocalsGen()}
	if err := mem.replaceState(frametransfer.Frame{}, entryState.Frame, nil, entryState.Origins); err != nil {
		return nil, err
	}
	fn.EdgeStates[entryEdge.ID] = entryState
	pending := make([]int, 1, len(ir.Blocks))
	pending[0] = entryBI
	pendingHead := 0
	inQ := make([]bool, len(ir.Blocks))
	inQ[entryBI] = true
	var rng *rand.Rand
	if opt.Shuffle {
		rng = rand.New(rand.NewSource(opt.ShuffleSeed))
	}
	var rpoRank []int
	useRPO := !opt.LIFO && !opt.Shuffle && len(ir.Blocks) > 1
	if useRPO {
		rpoRank = computeBlockRPORank(fn, ir, entryBI, denseInstrIDs, instrIdxByPC, outOff, outEdges, outgoingMap)
	}
	pushPending := func(bi int) {
		if !useRPO {
			pending = append(pending, bi)
			return
		}
		pending = append(pending, bi)
		idx := len(pending) - 1
		for idx > 0 {
			parent := (idx - 1) >> 1
			if rpoRank[pending[parent]] <= rpoRank[pending[idx]] {
				break
			}
			pending[parent], pending[idx] = pending[idx], pending[parent]
			idx = parent
		}
	}
	popRPO := func() int {
		top := pending[0]
		last := len(pending) - 1
		pending[0] = pending[last]
		pending = pending[:last]
		idx := 0
		for {
			left := idx*2 + 1
			if left >= len(pending) {
				break
			}
			best := left
			if right := left + 1; right < len(pending) && rpoRank[pending[right]] < rpoRank[pending[left]] {
				best = right
			}
			if rpoRank[pending[idx]] <= rpoRank[pending[best]] {
				break
			}
			pending[idx], pending[best] = pending[best], pending[idx]
			idx = best
		}
		return top
	}
	records := make([]InstructionValues, len(ir.Instrs))
	recorded := make([]bool, len(records))
	var catchTypes map[uint16]frametransfer.Type
	if caughtClasses := ir.CaughtClasses(); len(caughtClasses) > 0 {
		catchTypes = make(map[uint16]frametransfer.Type, len(caughtClasses))
		for pc, classes := range caughtClasses {
			catchTypes[pc] = frametransfer.CatchEntryType(classes, opt.Superclass)
		}
	}
	frontier := originFrontier{high: make(map[*Origin]int, len(ir.Blocks)), maxStack: 4}
	if ir.Limits.Present {
		frontier.maxStack = ir.Limits.MaxStack
	}
	mem.frontierHigh = frontier.high
	for pendingHead < len(pending) {
		if err := charge(ctr, 1); err != nil {
			return nil, err
		}
		fn.Work++
		var bi int
		if opt.LIFO {
			last := len(pending) - 1
			bi = pending[last]
			pending = pending[:last]
		} else if opt.Shuffle {
			qi := 0
			if len(pending) > 1 {
				qi = rng.Intn(len(pending))
			}
			bi = pending[qi]
			pending = append(pending[:qi], pending[qi+1:]...)
		} else if useRPO {
			bi = popRPO()
		} else {
			bi = pending[pendingHead]
			pendingHead++
			if pendingHead == len(pending) {
				pending = pending[:0]
				pendingHead = 0
			} else if pendingHead >= 64 && pendingHead*2 >= len(pending) {
				n := copy(pending, pending[pendingHead:])
				pending = pending[:n]
				pendingHead = 0
			}
		}
		inQ[bi] = false
		b := ir.Blocks[bi]
		var joined frametransfer.Frame
		var origins []Origin
		contributors := 0
		var singleLocalsGen uint32
		inSlice, _ := fn.incomingSlice(b.FirstPC)
		for _, e := range inSlice {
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
				singleLocalsGen = state.LocalsGen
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
		curLocalsGen := singleLocalsGen
		if contributors > 1 || curLocalsGen == 0 {
			curLocalsGen = allocLocalsGen()
		}
		cur := joined.ShareCloneAll()
		if err := mem.replaceState(bf.In, joined, bf.InOrig, origins); err != nil {
			return nil, err
		}
		bf.Reachable = true
		bf.In = joined
		bf.InOrig = origins
		bf.InLocalsGen = curLocalsGen
		curOrig := origins
		for _, iid := range b.InstrIDs {
			if err := charge(ctr, uint64(1+len(curOrig))); err != nil {
				return nil, err
			}
			var ins methodir.Instr
			var ri int
			var hasEx bool
			var outSlice []methodir.Edge
			if denseInstrIDs {
				if int(iid) >= len(instrIdxByPC) || instrIdxByPC[iid] < 0 {
					return nil, fmt.Errorf("invalid_input: missing instr %d", iid)
				}
				ri = int(instrIdxByPC[iid])
				ins = ir.Instrs[ri]
				hasEx = hasExDense[ri]
				outSlice = outEdges[outOff[ri]:outOff[ri+1]]
			} else {
				var ok bool
				ins, ok = ir.InstrByID(iid)
				if !ok {
					return nil, fmt.Errorf("invalid_input: missing instr %d", iid)
				}
				ri = recordIndexMap[ins.PC]
				hasEx = hasExMap[iid]
				outSlice = outgoingMap[iid]
			}
			beforeOrig := curOrig
			ft := frametransfer.FromIR(ins)
			if loc := effectiveLocal(ins); loc >= 0 {
				ft.Local = loc
			}
			after, ex, err := frametransfer.TransferStepped(&cur, ft, hasEx, true)
			if err != nil {
				return nil, err
			}
			afterOrig, record, localsIdentical, err := transferOrigins(beforeOrig, cur, after, ins, &frontier)
			if err != nil {
				return nil, err
			}
			afterLocalsGen := curLocalsGen
			if !localsIdentical || afterLocalsGen == 0 {
				afterLocalsGen = allocLocalsGen()
			}
			record.Before = cur
			record.BeforeOrigins = beforeOrig
			record.BeforeLocalsGen = curLocalsGen
			if err := mem.replaceRecord(records[ri], record); err != nil {
				return nil, err
			}
			records[ri], recorded[ri] = record, true
			for _, e := range outSlice {
				if err := charge(ctr, 1); err != nil {
					return nil, err
				}
				var fr frametransfer.Frame
				var og []Origin
				var edgeGen uint32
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
					if sameBackingLocals(cur.Locals, fr.Locals) && sameLocalOrigins(cur.Locals, fr.Locals) {
						edgeGen = curLocalsGen
					} else {
						edgeGen = allocLocalsGen()
					}
				} else {
					if exists && old.Frame.Equal(after) && originsEqual(old.Origins, afterOrig) {
						continue
					}
					fr = after.ShareCloneAll()
					og = afterOrig
					edgeGen = afterLocalsGen
				}
				if err := mem.replaceState(old.Frame, fr, old.Origins, og); err != nil {
					return nil, err
				}
				fn.EdgeStates[e.ID] = EdgeState{Frame: fr, Origins: og, LocalsGen: edgeGen}
				tbi := fn.blockIndexAtPC(uint16(e.To))
				if !inQ[tbi] {
					inQ[tbi] = true
					pushPending(tbi)
				}
			}
			cur = after
			curOrig = afterOrig
			curLocalsGen = afterLocalsGen
		}
		if err := mem.replaceState(bf.Out, cur, bf.OutOrig, curOrig); err != nil {
			return nil, err
		}
		bf.Out, bf.OutOrig, bf.OutLocalsGen = cur, curOrig, curLocalsGen
		if len(frontier.high) > len(mem.origins)*2+64 {
			for p := range frontier.high {
				if mem.origins[p] == 0 {
					delete(frontier.high, p)
				}
			}
		}
	}
	mem.frontierHigh = nil
	frontier.high = nil
	if nextLocalsGen > 1 {
		fn.MaxLocalsGen = nextLocalsGen - 1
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
	phiCap, opCap := 0, 0
	for i := range fn.Blocks {
		b := &fn.Blocks[i]
		preds, _ := fn.incomingSlice(b.First)
		if !b.Reachable || len(preds) < 2 {
			continue
		}
		nloc := len(b.In.Locals)
		nstack := len(b.In.Stack)
		limit := nloc + nstack
		if len(b.InOrig) < limit {
			limit = len(b.InOrig)
		}
		for slot := 0; slot < limit; slot++ {
			var t frametransfer.Type
			if slot < nloc {
				t = b.In.Locals[slot]
			} else {
				t = b.In.Stack[slot-nloc]
			}
			if t.Kind == frametransfer.Top || t.Kind.IsTail() {
				continue
			}
			if b.InOrig[slot] == (Origin{Kind: OriginPhi, PC: b.First, Slot: slot, Aux: int(b.ID)}) {
				phiCap++
				opCap += len(preds)
			}
		}
	}
	next := ValueID(1)
	var phis []Phi
	var opSlab []PhiOperand
	if phiCap > 0 {
		phis = make([]Phi, 0, phiCap)
		opSlab = make([]PhiOperand, 0, opCap)
	}
	for i := range fn.Blocks {
		b := &fn.Blocks[i]
		if err := charge(ctr, uint64(1+len(b.InOrig))); err != nil {
			return err
		}
		preds, _ := fn.incomingSlice(b.First)
		if !b.Reachable || len(preds) < 2 {
			continue
		}
		nloc := len(b.In.Locals)
		nstack := len(b.In.Stack)
		for slot := 0; slot < nloc+nstack; slot++ {
			sk := SlotKey{Local: slot < nloc, Index: slot}
			if slot >= nloc {
				sk.Index = slot - nloc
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
			isPhi := slot < len(b.InOrig) && b.InOrig[slot] == (Origin{Kind: OriginPhi, PC: b.First, Slot: slot, Aux: int(b.ID)})
			startOff := len(opSlab)
			sorted := true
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
				if idx < 0 || idx >= len(og) {
					return fmt.Errorf("invalid_input: missing reachable phi origin at %d", idx)
				}
				if isPhi {
					if len(opSlab) > startOff && methodir.CompareEdgeIDLex(opSlab[len(opSlab)-1].Edge, e.ID) > 0 {
						sorted = false
					}
					opSlab = append(opSlab, PhiOperand{Edge: e.ID, Origin: og[idx]})
				}
			}
			if !isPhi {
				continue
			}
			endOff := len(opSlab)
			ops := opSlab[startOff:endOff:endOff]
			if !sorted && len(ops) > 1 {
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

// computeBlockRPORank assigns deterministic reverse-postorder ranks from entryBI
// so the SSA fixpoint worklist converges acyclic diamonds in one pass and loops
// in minimal passes, avoiding repeated quadratic frame/origin reallocations.
func computeBlockRPORank(
	fn *Function,
	ir *methodir.MethodIR,
	entryBI int,
	denseInstrIDs bool,
	instrIdxByPC []int32,
	outOff []int32,
	outEdges []methodir.Edge,
	outgoingMap map[methodir.InstrID][]methodir.Edge,
) []int {
	n := len(ir.Blocks)
	rank := make([]int, n)
	for i := range rank {
		rank[i] = n + i
	}
	if entryBI < 0 || entryBI >= n {
		return rank
	}
	seen := make([]bool, n)
	type frame struct {
		bi       int
		instrPos int
		edgePos  int
	}
	stack := make([]frame, 1, n)
	stack[0] = frame{bi: entryBI}
	seen[entryBI] = true
	post := make([]int, 0, n)
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		b := ir.Blocks[top.bi]
		advanced := false
		for top.instrPos < len(b.InstrIDs) {
			iid := b.InstrIDs[top.instrPos]
			var outSlice []methodir.Edge
			if denseInstrIDs {
				if int(iid) < len(instrIdxByPC) && instrIdxByPC[iid] >= 0 {
					ri := instrIdxByPC[iid]
					outSlice = outEdges[outOff[ri]:outOff[ri+1]]
				}
			} else {
				outSlice = outgoingMap[iid]
			}
			for top.edgePos < len(outSlice) {
				e := outSlice[top.edgePos]
				top.edgePos++
				tbi := fn.blockIndexAtPC(uint16(e.To))
				if tbi >= 0 && tbi < n && !seen[tbi] {
					seen[tbi] = true
					stack = append(stack, frame{bi: tbi})
					advanced = true
					break
				}
			}
			if advanced {
				break
			}
			top.instrPos++
			top.edgePos = 0
		}
		if !advanced {
			post = append(post, top.bi)
			stack = stack[:len(stack)-1]
		}
	}
	for i, bi := range post {
		rank[bi] = len(post) - 1 - i
	}
	return rank
}
