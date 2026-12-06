package ssalower

import (
	"fmt"
	"slices"
	"sort"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
)

// WebID names a method-local coalesced variable. Zero is reserved.
type WebID uint32

type CoalesceOptions struct {
	// PreserveImmutableThis keeps the receiver out of writable phi and catch webs.
	PreserveImmutableThis bool
	// ImmutableParamSlots lists parameter local slots (such as JLS 15.27.2
	// effectively-final lambda captures) that must not merge with written webs.
	ImmutableParamSlots map[int]bool
}

type WebInfo struct {
	ID             WebID
	CanonicalVar   VarID
	Members        []VarID
	Type           frametransfer.Type
	Width          int
	IsThis         bool
	ParamSlot      int // -1 for webs without a parameter
	PreferredSlot  int // -1 for absent or inconsistent local affinity
	Temporary      bool
	UseCount       int
	DominatorBlock methodir.BlockID
	HasDominator   bool
}

// CoalescedPlan retains the Phase I input. Move and spill operands in the
// output are WebIDs encoded as VarIDs. WebOf omits Phase I scratch variables.
type CoalescedPlan struct {
	Lowered    *Lowered
	WebOf      map[VarID]WebID
	Webs       []WebInfo
	EntryMoves []Move
	Assigns    []EdgeAssign
	Splits     []SplitBlock
	Exception  ExceptionPlan
	Temps      int
	deadStores map[uint16]bool
	livePhis   map[ssabuild.ValueID]bool
}

// IsDeadLocalStore reports whether the particular store's local definition
// reaches no load, increment, incoming local phi operand, or pre-throw spill.
func (p *CoalescedPlan) IsDeadLocalStore(pc uint16) bool {
	return p != nil && p.deadStores[pc]
}

// IsLivePhi reports whether a phi reaches a real instruction use or stack join.
func (p *CoalescedPlan) IsLivePhi(id ssabuild.ValueID) bool {
	return p != nil && p.livePhis[id]
}

func Coalesce(low *Lowered) (*CoalescedPlan, error) {
	return CoalesceWithWorkCounter(low, CoalesceOptions{PreserveImmutableThis: true}, nil)
}

func CoalesceWithOptions(low *Lowered, opt CoalesceOptions) (*CoalescedPlan, error) {
	return CoalesceWithWorkCounter(low, opt, nil)
}

// DestroyCoalesced applies the defaults of both lowering phases.
func DestroyCoalesced(fn *ssabuild.Function) (*CoalescedPlan, error) {
	low, err := Destroy(fn)
	if err != nil {
		return nil, err
	}
	return Coalesce(low)
}

func DestroyCoalescedWithWorkCounter(fn *ssabuild.Function, opt Options, coalesceOpt CoalesceOptions, counter ssabuild.WorkCounter) (*CoalescedPlan, error) {
	low, err := DestroyWithWorkCounter(fn, opt, counter)
	if err != nil {
		return nil, err
	}
	return CoalesceWithWorkCounter(low, coalesceOpt, counter)
}

// analysisFailure unwinds bounded inner traversals immediately. Only this
// private error is recovered at the transaction boundary.
type analysisFailure struct{ err error }

func checked(err error) {
	if err != nil {
		panic(analysisFailure{err})
	}
}

func invalid(format string, args ...any) {
	checked(fmt.Errorf("invalid_input: coalescing: "+format, args...))
}

func CoalesceWithWorkCounter(low *Lowered, opt CoalesceOptions, counter ssabuild.WorkCounter) (plan *CoalescedPlan, err error) {
	defer func() {
		if r := recover(); r != nil {
			if failure, ok := r.(analysisFailure); ok {
				plan, err = nil, failure.err
				return
			}
			panic(r)
		}
	}()
	if low == nil || low.IR == nil || low.SSA == nil || low.SSA.IR != low.IR || low.Values == nil {
		invalid("missing or mismatched lowering input")
	}
	a := coalescer{
		low: low, counter: counter,
		points:   map[uint16]*flowPoint{},
		byBlock:  map[methodir.BlockID]*flowBlock{},
		edges:    map[methodir.EdgeID]*flowEdge{},
		vars:     map[VarID]*webNode{},
		realUsed: varSet{},
		deadPhis: varSet{},
		plan:     &CoalescedPlan{Lowered: low, WebOf: map[VarID]WebID{}, deadStores: map[uint16]bool{}, livePhis: map[ssabuild.ValueID]bool{}},
	}
	a.buildCFG()
	a.dominators()
	a.indexValues()
	a.indexCopies()
	a.solveLiveness()
	a.mergeWebs(opt)
	a.emit()
	return a.plan, nil
}

type varSet map[VarID]bool

type flowBlock struct {
	id         methodir.BlockID
	first      uint16
	points     []*flowPoint
	pred, succ []*flowBlock
	incoming   int // includes synthetic entry
	catch      VarID
	live       varSet // immediately after phi and catch definitions
	idom       *flowBlock
	up         []*flowBlock // binary-lifting ancestors for O(log N) LCA on large CFGs
	rpo, depth int
}

type flowPoint struct {
	block             *flowBlock
	ins               methodir.Instr
	uses, defs        []VarID
	normal, exception []*flowEdge
	spills            []Copy
	spillSlots        []int
}

type flowEdge struct {
	from       *flowPoint
	to         *flowBlock
	copies     []Copy
	localSlots []int
}

type webNode struct {
	WebInfo
	root        VarID
	neighbors   varSet
	written     bool
	copyRelated bool
	scope       *flowBlock
}

type affinity struct {
	Copy
	rank int
}

type coalescer struct {
	low           *Lowered
	counter       ssabuild.WorkCounter
	plan          *CoalescedPlan
	blocks, order []*flowBlock
	byBlock       map[methodir.BlockID]*flowBlock
	points        map[uint16]*flowPoint
	edges         map[methodir.EdgeID]*flowEdge
	entry         *flowEdge
	ids, params   []VarID
	vars          map[VarID]*webNode
	realUsed      varSet
	deadPhis      varSet
	affinities    []affinity
}

func (a *coalescer) work(n int)    { checked(chargeWork(a.counter, uint64(n))) }
func (a *coalescer) sorting(n int) { checked(chargeWork(a.counter, sortWork(n))) }

func (a *coalescer) buildCFG() {
	fn := a.low.SSA
	a.work(len(fn.Blocks))
	for _, b := range fn.Blocks {
		if !b.Reachable {
			continue
		}
		if a.byBlock[b.ID] != nil {
			invalid("duplicate block %d", b.ID)
		}
		block := &flowBlock{id: b.ID, first: b.First}
		a.byBlock[b.ID] = block
		a.blocks = append(a.blocks, block)
	}
	a.sorting(len(a.blocks))
	sort.Slice(a.blocks, func(i, j int) bool { return a.blocks[i].id < a.blocks[j].id })
	a.work(len(fn.IR.Blocks))
	for _, irBlock := range fn.IR.Blocks {
		b := a.byBlock[irBlock.ID]
		if b == nil {
			continue
		}
		if len(irBlock.InstrIDs) == 0 || uint16(irBlock.InstrIDs[0]) != b.first {
			invalid("bad entry for block %d", b.id)
		}
		a.work(len(irBlock.InstrIDs))
		for _, id := range irBlock.InstrIDs {
			ins, ok := fn.IR.InstrByID(id)
			if !ok || ins.PC != uint16(id) || a.points[ins.PC] != nil {
				invalid("invalid instruction %d", id)
			}
			point := &flowPoint{block: b, ins: ins}
			a.points[ins.PC] = point
			b.points = append(b.points, point)
		}
	}
	entryID := methodir.InstrID(fn.IR.EntryPC)
	entryKey := methodir.EdgeID{From: entryID, To: entryID, Kind: ssabuild.EntryEdgeKind}
	if p := a.points[fn.IR.EntryPC]; p != nil && p.block.first == fn.IR.EntryPC {
		if _, ok := fn.EdgeStates[entryKey]; !ok {
			invalid("missing method-entry edge state")
		}
		a.entry = &flowEdge{to: p.block}
		a.edges[entryKey] = a.entry
		p.block.incoming++
	} else if len(fn.IR.Blocks) > 0 {
		invalid("missing reachable entry")
	}
	a.work(len(fn.IR.Edges))
	for _, e := range fn.IR.Edges {
		if _, ok := fn.EdgeStates[e.ID]; !ok {
			continue
		}
		p, q := a.points[uint16(e.From)], a.points[uint16(e.To)]
		if p == nil || q == nil || q.block.first != q.ins.PC || a.edges[e.ID] != nil ||
			e.From != e.ID.From || e.To != e.ID.To || e.Kind != e.ID.Kind {
			invalid("invalid reachable edge %s", e.ID)
		}
		edge := &flowEdge{from: p, to: q.block}
		a.edges[e.ID] = edge
		p.block.succ = append(p.block.succ, q.block)
		q.block.pred = append(q.block.pred, p.block)
		q.block.incoming++
		if e.Kind == core.EdgeException {
			p.exception = append(p.exception, edge)
		} else {
			p.normal = append(p.normal, edge)
		}
	}
	if len(a.edges) != len(fn.EdgeStates) {
		invalid("unrecognized reachable edge state")
	}
}

func (a *coalescer) dominators() {
	if a.entry == nil {
		return
	}
	root := a.entry.to
	// Iterative DFS gives CHK its reverse postorder, including exceptional arcs.
	type visit struct {
		b    *flowBlock
		next int
	}
	stack := []visit{{b: root}}
	seen := map[*flowBlock]bool{root: true}
	for len(stack) > 0 {
		a.work(1)
		top := &stack[len(stack)-1]
		if top.next == len(top.b.succ) {
			a.order = append(a.order, top.b)
			stack = stack[:len(stack)-1]
			continue
		}
		b := top.b.succ[top.next]
		top.next++
		if !seen[b] {
			seen[b] = true
			stack = append(stack, visit{b: b})
		}
	}
	if len(a.order) != len(a.blocks) {
		invalid("disconnected reachable block")
	}
	a.work(len(a.order) * 2)
	for i, j := 0, len(a.order)-1; i < j; i, j = i+1, j-1 {
		a.order[i], a.order[j] = a.order[j], a.order[i]
	}
	for i, b := range a.order {
		b.rpo = i
	}
	root.idom = root
	for changed := true; changed; {
		changed = false
		a.work(len(a.order))
		for _, b := range a.order[1:] {
			var dom *flowBlock
			a.work(len(b.pred))
			for _, p := range b.pred {
				if p.idom == nil {
					continue
				}
				if dom == nil {
					dom = p
					continue
				}
				for p != dom {
					a.work(1)
					if p.rpo > dom.rpo {
						p = p.idom
					} else {
						dom = dom.idom
					}
				}
			}
			if dom != b.idom {
				b.idom = dom
				changed = true
			}
		}
	}
	a.work(len(a.order))
	maxDepth := 0
	for _, b := range a.order[1:] {
		b.depth = b.idom.depth + 1
		if b.depth > maxDepth {
			maxDepth = b.depth
		}
	}
	if maxDepth >= 32 {
		levels := 1
		for (1 << levels) <= maxDepth {
			levels++
		}
		a.work(len(a.order) * levels)
		slab := make([]*flowBlock, len(a.order)*levels)
		for i, b := range a.order {
			b.up = slab[i*levels : (i+1)*levels]
			b.up[0] = b.idom
		}
		for k := 1; k < levels; k++ {
			for _, b := range a.order {
				b.up[k] = b.up[k-1].up[k-1]
			}
		}
	}
}

func (a *coalescer) ncd(b, c *flowBlock) *flowBlock {
	if b == nil {
		return c
	}
	if c == nil {
		return b
	}
	if len(b.up) > 0 && len(c.up) == len(b.up) {
		if b.depth < c.depth {
			b, c = c, b
		}
		diff := b.depth - c.depth
		for k := 0; diff > 0; k++ {
			if diff&1 != 0 {
				a.work(1)
				b = b.up[k]
			}
			diff >>= 1
		}
		if b == c {
			return b
		}
		for k := len(b.up) - 1; k >= 0; k-- {
			if b.up[k] != c.up[k] {
				a.work(1)
				b = b.up[k]
				c = c.up[k]
			}
		}
		a.work(1)
		return b.idom
	}
	for b != c {
		a.work(1)
		if b.depth >= c.depth {
			b = b.idom
		} else {
			c = c.idom
		}
	}
	return b
}

func (a *coalescer) node(id VarID) *webNode {
	n := a.vars[id]
	if n == nil {
		invalid("unknown logical variable %d", id)
	}
	return n
}

func (a *coalescer) origin(o ssabuild.Origin) VarID {
	id, err := a.low.Values.Origin(o)
	checked(err)
	a.node(id)
	if o.Kind != ssabuild.OriginPhi && (o.Kind == ssabuild.OriginTop || a.low.Values.Info[id].Origin != o) {
		invalid("incorrect registry origin for variable %d", id)
	}
	return id
}

// -1 means no evidence yet, -2 means conflicting slots. Intrinsic slots
// (parameters, local phis and iinc definitions) take precedence over aliases.
func combineSlots(x, y int) int {
	if x == y || y == -1 {
		return x
	}
	if x == -1 {
		return y
	}
	return -2
}

func (a *coalescer) indexValues() {
	fn := a.low.SSA
	a.work(len(a.low.Values.Info))
	for id, info := range a.low.Values.Info {
		if !info.Temporary {
			a.ids = append(a.ids, id)
		}
	}
	a.sorting(len(a.ids))
	sort.Slice(a.ids, func(i, j int) bool { return a.ids[i] < a.ids[j] })
	a.work(len(a.ids))
	for _, id := range a.ids {
		info := a.low.Values.Info[id]
		if id <= 0 || !info.Type.Computational() || info.Width != info.Type.Width() {
			invalid("bad metadata for variable %d", id)
		}
		n := &webNode{root: id, neighbors: varSet{}, WebInfo: WebInfo{CanonicalVar: id, Type: info.Type.DropValue(), Width: info.Width, ParamSlot: -1, PreferredSlot: -1}}
		a.vars[id] = n
		switch info.Origin.Kind {
		case ssabuild.OriginParam:
			if a.entry == nil || info.Origin.Slot < 0 {
				invalid("invalid entry parameter")
			}
			n.ParamSlot = info.Origin.Slot
			n.PreferredSlot = n.ParamSlot
			n.IsThis = n.ParamSlot == 0 && !fn.IR.IsStatic
			n.scope = a.entry.to
			a.params = append(a.params, id)
		case ssabuild.OriginInstr, ssabuild.OriginConst:
			// Slot -1 is a synthetic exception object, defined by catch
			// binding. All other instruction origins have their own PC,
			// including a constant represented only in frame snapshots.
			if info.Origin.Kind == ssabuild.OriginInstr && info.Origin.Slot == -1 {
				continue
			}
			p := a.points[info.Origin.PC]
			if p == nil {
				invalid("missing definition of variable %d", id)
			}
			p.defs = append(p.defs, id)
			n.scope = p.block
			if p.ins.Opcode == core.OP_IINC {
				n.PreferredSlot = p.ins.Local
			}
		}
	}
	seen := map[uint16]bool{}
	results := varSet{}
	a.work(len(fn.Instructions))
	for _, rec := range fn.Instructions {
		p := a.points[rec.PC]
		if p == nil || seen[rec.PC] {
			invalid("unexpected instruction record at %d", rec.PC)
		}
		seen[rec.PC] = true
		acc := core.LocalAccessOf(p.ins.Opcode)
		if (acc.Read || acc.Write) && (p.ins.Local < 0 || p.ins.Local > len(rec.Before.Locals)-acc.Width || len(rec.Uses) != 1) {
			invalid("invalid local access at %d", rec.PC)
		}
		a.work(len(rec.Uses) + len(rec.Results))
		for _, o := range rec.Uses {
			id := a.origin(o)
			n := a.vars[id]
			p.uses = append(p.uses, id)
			n.scope = a.ncd(n.scope, p.block)
			if !acc.Write || acc.Read {
				n.UseCount++
				a.realUsed[id] = true
			}
			if acc.Write && !acc.Read && (o.Kind == ssabuild.OriginConst ||
				o.Kind == ssabuild.OriginInstr && o.Slot >= 0 && a.points[o.PC].ins.Opcode != core.OP_IINC) {
				n.PreferredSlot = combineSlots(n.PreferredSlot, p.ins.Local)
			}
		}
		for _, o := range rec.Results {
			id := a.origin(o)
			if o.PC != rec.PC || (o.Kind != ssabuild.OriginInstr && o.Kind != ssabuild.OriginConst) ||
				a.low.Values.Info[id].Origin != o || results[id] {
				invalid("misplaced result at %d", rec.PC)
			}
			results[id] = true
		}
	}
	if len(seen) != len(a.points) {
		invalid("missing instruction records")
	}
}

func (a *coalescer) indexCopies() {
	fn := a.low.SSA
	expected := map[uint16]map[VarID]Spill{}
	hasCatch := map[methodir.BlockID]bool{}
	a.work(len(a.low.Exception.Catch))
	for _, c := range a.low.Exception.Catch {
		b := a.byBlock[c.Handler]
		if b == nil || b.catch != 0 || c.Type.Kind != frametransfer.Ref {
			invalid("invalid catch binding for block %d", c.Handler)
		}
		n := a.node(c.Destination)
		b.catch = c.Destination
		n.scope = a.ncd(n.scope, b)
		n.written = true
		hasCatch[c.Handler] = true
	}
	a.work(len(fn.Blocks))
	for _, frame := range fn.Blocks {
		if hasCatch[frame.ID] {
			i := len(frame.In.Locals)
			if len(frame.In.Stack) != 1 || len(frame.InOrig) != i+1 || a.origin(frame.InOrig[i]) != a.byBlock[frame.ID].catch {
				invalid("incorrect catch value at block %d", frame.ID)
			}
		}
	}
	a.work(len(fn.Phis))
	phiOps := map[VarID][]VarID{}
	localPhiByVar := map[VarID]ssabuild.ValueID{}
	localPhiSlot := map[VarID]int{}
	for _, phi := range fn.Phis {
		b := a.byBlock[phi.Block]
		if b == nil || phi.Slot.Index < 0 || len(phi.Operands) != b.incoming {
			invalid("incomplete phi %d", phi.ID)
		}
		dst, err := a.low.Values.Phi(phi)
		checked(err)
		n := a.node(dst)
		if n.Type != phi.Type.DropValue() {
			invalid("incorrect type for phi %d", phi.ID)
		}
		n.written = true
		n.scope = a.ncd(n.scope, b)
		if phi.Slot.Local {
			n.PreferredSlot = phi.Slot.Index
			localPhiByVar[dst] = phi.ID
			localPhiSlot[dst] = phi.Slot.Index
		} else {
			a.plan.livePhis[phi.ID] = true
			a.realUsed[dst] = true
		}
		seen := map[methodir.EdgeID]bool{}
		a.work(len(phi.Operands))
		for _, op := range phi.Operands {
			e := a.edges[op.Edge]
			if e == nil || e.to != b || seen[op.Edge] {
				invalid("invalid operand of phi %d", phi.ID)
			}
			seen[op.Edge] = true
			state := fn.EdgeStates[op.Edge]
			index := phi.Slot.Index
			if !phi.Slot.Local {
				index += len(state.Frame.Locals)
			}
			if index < 0 || index >= len(state.Origins) || state.Origins[index] != op.Origin {
				invalid("incorrect operand of phi %d", phi.ID)
			}
			src := a.origin(op.Origin)
			phiOps[dst] = append(phiOps[dst], src)
			if op.Edge.Kind == core.EdgeException {
				if !phi.Slot.Local {
					if b.catch != dst {
						invalid("handler stack phi without binding")
					}
					// The implicit exception object first exists in the handler.
					a.vars[src].scope = a.ncd(a.vars[src].scope, b)
					continue
				}
				pc := e.from.ins.PC
				if expected[pc] == nil {
					expected[pc] = map[VarID]Spill{}
				}
				expected[pc][dst] = Spill{Handler: b.id, Source: src, Destination: dst, LocalSlot: phi.Slot.Index, Type: phi.Type.DropValue()}
				continue
			}
			e.copies = append(e.copies, Copy{Dst: dst, Src: src})
		}
	}
	liveVal := varSet{}
	var queue []VarID
	a.work(len(a.ids))
	for _, id := range a.ids {
		if a.realUsed[id] {
			liveVal[id] = true
			queue = append(queue, id)
		}
	}
	for len(queue) > 0 {
		v := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		ops := phiOps[v]
		a.work(len(ops))
		for _, src := range ops {
			if !liveVal[src] {
				liveVal[src] = true
				queue = append(queue, src)
			}
		}
	}
	a.work(len(localPhiByVar))
	for dst, pid := range localPhiByVar {
		if liveVal[dst] {
			a.plan.livePhis[pid] = true
		} else {
			a.deadPhis[dst] = true
		}
	}
	pruneEdge := func(e *flowEdge) {
		a.work(len(e.copies))
		kept := e.copies[:0]
		e.localSlots = e.localSlots[:0]
		for _, c := range e.copies {
			if a.deadPhis[c.Dst] {
				continue
			}
			kept = append(kept, c)
			if slot, ok := localPhiSlot[c.Dst]; ok {
				e.localSlots = append(e.localSlots, slot)
			}
		}
		e.copies = kept
	}
	a.work(len(a.low.Exception.Sites))
	for _, s := range a.low.Exception.Sites {
		p := a.points[s.PC]
		want := expected[s.PC]
		if p == nil || len(want) == 0 || len(want) != len(s.Spills) {
			invalid("incorrect spills at %d", s.PC)
		}
		a.work(len(s.Spills))
		rawSpills := make([]Copy, 0, len(s.Spills))
		for _, sp := range s.Spills {
			if w, ok := want[sp.Destination]; !ok || w != sp {
				invalid("incorrect spill at %d", s.PC)
			}
			delete(want, sp.Destination)
			c := Copy{Dst: sp.Destination, Src: sp.Source}
			rawSpills = append(rawSpills, c)
			if a.deadPhis[c.Dst] {
				continue
			}
			p.spills = append(p.spills, c)
			p.spillSlots = append(p.spillSlots, sp.LocalSlot)
		}
		delete(expected, s.PC)
		a.checkSchedule(rawSpills, s.Moves)
		for _, c := range p.spills {
			a.recordCopy(c, p.block, 2)
			dst := a.vars[c.Dst]
			dst.scope = a.ncd(dst.scope, p.block)
		}
	}
	if len(expected) != 0 {
		invalid("missing spill site")
	}
	if a.entry != nil {
		a.checkSchedule(a.entry.copies, a.low.EntryMoves)
		pruneEdge(a.entry)
		a.recordPacket(a.entry, 2)
	} else if len(a.low.EntryMoves) != 0 {
		invalid("moves without a method entry")
	}
	splits := map[methodir.EdgeID]SplitBlock{}
	a.work(len(a.low.Splits))
	for _, s := range a.low.Splits {
		if _, ok := splits[s.Edge]; ok {
			invalid("duplicate split")
		}
		splits[s.Edge] = s
	}
	seenEdges := map[methodir.EdgeID]bool{}
	catchEntries := map[methodir.BlockID]bool{}
	a.work(len(a.low.Assigns))
	for _, ea := range a.low.Assigns {
		e := a.edges[ea.Edge]
		if e == nil || e.from == nil || seenEdges[ea.Edge] || ea.From != ea.Edge.From || ea.To != ea.Edge.To || ea.Kind != ea.Edge.Kind {
			invalid("invalid assignment edge %s", ea.Edge)
		}
		seenEdges[ea.Edge] = true
		if ea.Kind == core.EdgeException {
			if !hasCatch[e.to.id] {
				invalid("handler entry mismatch for %s", ea.Edge)
			}
			catchEntries[e.to.id] = true
		}
		rank := 1
		moves := ea.Moves
		if ea.Split {
			s, ok := splits[ea.Edge]
			if !ok || s.ID != ea.SplitID || len(ea.Moves) != 0 || ea.Kind == core.EdgeException ||
				s.From != ea.From || s.To != ea.To || s.Kind != ea.Kind || s.OriginPC != ea.OriginPC || !slices.Equal(s.Coverage, ea.Coverage) {
				invalid("incorrect split for %s", ea.Edge)
			}
			moves = s.Moves
			delete(splits, ea.Edge)
			rank = 2
		}
		a.checkSchedule(e.copies, moves)
		pruneEdge(e)
		a.recordPacket(e, rank)
	}
	expectedEdges := len(a.edges)
	if a.entry != nil {
		expectedEdges--
	}
	if len(splits) != 0 || len(seenEdges) != expectedEdges {
		invalid("incomplete edge assignments")
	}
	if len(catchEntries) != len(hasCatch) {
		invalid("catch binding without an exceptional predecessor")
	}
}

func (a *coalescer) recordPacket(e *flowEdge, rank int) {
	b := e.to
	if e.from != nil {
		b = e.from.block
	}
	a.work(len(e.copies))
	for _, c := range e.copies {
		a.recordCopy(c, b, rank)
	}
}

func (a *coalescer) recordCopy(c Copy, b *flowBlock, rank int) {
	src, dst := a.vars[c.Src], a.vars[c.Dst]
	if _, ok := joinWebTypes(dst, src); !ok {
		invalid("incompatible copy %d <- %d", c.Dst, c.Src)
	}
	src.scope = a.ncd(src.scope, b)
	src.UseCount++
	if dst.PreferredSlot >= 0 && dst.PreferredSlot == src.PreferredSlot {
		rank = 0
	}
	if c.Dst != c.Src {
		src.copyRelated = true
		dst.copyRelated = true
		a.affinities = append(a.affinities, affinity{c, rank})
	}
}

// Symbolically execute the Phase I schedule. Its scratch values are local to
// this packet and must never enter the union-find universe.
func (a *coalescer) checkSchedule(packet []Copy, moves []Move) {
	state := map[VarID]VarID{}
	dest := varSet{}
	a.work(len(packet)*2 + len(moves))
	for _, c := range packet {
		if dest[c.Dst] {
			invalid("duplicate copy destination %d", c.Dst)
		}
		dest[c.Dst] = true
	}
	value := func(id VarID) VarID {
		if v, ok := state[id]; ok {
			return v
		}
		a.node(id)
		return id
	}
	for _, m := range moves {
		if m.Tmp {
			if !a.low.Values.Info[m.Dst].Temporary || state[m.Dst] != 0 {
				invalid("invalid schedule scratch %d", m.Dst)
			}
		} else if !dest[m.Dst] {
			invalid("unexpected move destination %d", m.Dst)
		}
		state[m.Dst] = value(m.Src)
	}
	for _, c := range packet {
		if value(c.Dst) != c.Src {
			invalid("schedule disagrees with parallel copy to %d", c.Dst)
		}
	}
}

func joinWebTypes(x, y *webNode) (frametransfer.Type, bool) {
	if x.Width != y.Width {
		return frametransfer.Type{}, false
	}
	t, ok := frametransfer.JoinTypes(x.Type, y.Type)
	return t, ok && t.Computational()
}

// Local-slot demands use negative keys. They follow the same control flow as
// value liveness but have independent kills, even for stores of the same SSA
// value. Only positive keys participate in interference.
func localDemand(slot int) VarID { return -1 - VarID(slot) }

func (a *coalescer) include(dst, src varSet) {
	a.work(len(src))
	for v := range src {
		dst[v] = true
	}
}

func (a *coalescer) conflict(x, y VarID) {
	if x == y || y <= 0 || !a.vars[x].copyRelated || !a.vars[y].copyRelated {
		return
	}
	a.vars[x].neighbors[y] = true
	a.vars[y].neighbors[x] = true
}

// Walk a simultaneous definition backwards. All old sources are read before
// any destination is written. A copy preserves the value of its source even
// when that source stays live. Distinct destinations still need distinct homes.
func (a *coalescer) packet(live varSet, copies []Copy, graph bool) {
	if graph {
		a.work(len(copies))
		for i, c := range copies {
			if !a.vars[c.Dst].copyRelated {
				continue
			}
			a.work(len(live) + i)
			for y := range live {
				if y != c.Src {
					a.conflict(c.Dst, y)
				}
			}
			for _, d := range copies[:i] {
				a.conflict(c.Dst, d.Dst)
			}
		}
	}
	a.work(2 * len(copies))
	for _, c := range copies {
		delete(live, c.Dst)
	}
	for _, c := range copies {
		if a.vars[c.Src].copyRelated {
			live[c.Src] = true
		}
	}
}

func (a *coalescer) definitions(live varSet, defs []VarID, graph bool) {
	if graph {
		a.work(len(defs))
		for i, d := range defs {
			if !a.vars[d].copyRelated {
				continue
			}
			a.work(i + len(live))
			for y := range live {
				a.conflict(d, y)
			}
			for _, other := range defs[:i] {
				a.conflict(d, other)
			}
		}
	}
	a.work(len(defs))
	for _, d := range defs {
		delete(live, d)
	}
}

func (a *coalescer) scanBlock(b *flowBlock, graph bool) varSet {
	live := varSet{}
	a.work(len(b.points))
	for i := len(b.points) - 1; i >= 0; i-- {
		p := b.points[i]
		a.work(len(p.normal))
		for _, e := range p.normal {
			if len(e.copies) == 0 {
				a.include(live, e.to.live)
				continue
			}
			path := varSet{}
			a.include(path, e.to.live)
			a.packet(path, e.copies, graph)
			a.work(len(e.localSlots))
			for _, slot := range e.localSlots {
				path[localDemand(slot)] = true
			}
			a.include(live, path)
		}
		a.definitions(live, p.defs, graph)
		acc := core.LocalAccessOf(p.ins.Opcode)
		if acc.Write {
			if graph && !acc.Read && !live[localDemand(p.ins.Local)] {
				a.plan.deadStores[p.ins.PC] = true
			}
			for j := 0; j < acc.Width; j++ {
				a.work(1)
				delete(live, localDemand(p.ins.Local+j))
			}
		}
		if acc.Read {
			live[localDemand(p.ins.Local)] = true
		}
		a.work(len(p.uses))
		for _, v := range p.uses {
			if a.vars[v].copyRelated {
				live[v] = true
			}
		}

		// The instruction result exists only on normal completion. The
		// spill packet, however, executes on both outcomes, before its uses.
		a.work(len(p.exception))
		for _, e := range p.exception {
			a.work(len(e.to.live))
			for v := range e.to.live {
				if v != e.to.catch {
					live[v] = true
				}
			}
		}
		a.packet(live, p.spills, graph)
		a.work(len(p.spillSlots))
		for _, slot := range p.spillSlots {
			live[localDemand(slot)] = true
		}
	}
	return live
}

func (a *coalescer) solveLiveness() {
	// Monotone gen/kill functions grow sets from empty. Equal cardinality
	// suffices to detect convergence, including on self-loops.
	for changed := true; changed; {
		changed = false
		a.work(len(a.order))
		for i := len(a.order) - 1; i >= 0; i-- {
			b := a.order[i]
			in := a.scanBlock(b, false)
			if len(in) != len(b.live) {
				changed = true
			}
			b.live = in
		}
	}
	a.work(len(a.blocks))
	for _, b := range a.blocks {
		live := a.scanBlock(b, true)
		if b.catch != 0 {
			a.definitions(live, []VarID{b.catch}, true)
		}
	}
	if a.entry != nil {
		live := varSet{}
		a.include(live, a.entry.to.live)
		a.packet(live, a.entry.copies, true)
		a.definitions(live, a.params, true)
	}
}

func (a *coalescer) root(id VarID) VarID {
	for a.vars[id].root != id {
		a.work(1)
		n := a.vars[id]
		n.root = a.vars[n.root].root
		id = n.root
	}
	return id
}

func (a *coalescer) mergeWebs(opt CoalesceOptions) {
	a.sorting(len(a.affinities))
	sort.Slice(a.affinities, func(i, j int) bool {
		x, y := a.affinities[i], a.affinities[j]
		if x.rank != y.rank {
			return x.rank < y.rank
		}
		if x.Dst != y.Dst {
			return x.Dst < y.Dst
		}
		return x.Src < y.Src
	})
	a.work(len(a.affinities))
	for _, c := range a.affinities {
		x, y := a.root(c.Dst), a.root(c.Src)
		if x > y {
			x, y = y, x
		}
		left, right := a.vars[x], a.vars[y]
		immutableConflict := (opt.PreserveImmutableThis && (left.IsThis && right.written || right.IsThis && left.written)) ||
			(opt.ImmutableParamSlots[left.ParamSlot] && right.written) ||
			(opt.ImmutableParamSlots[right.ParamSlot] && left.written)
		if x == y || left.neighbors[y] || immutableConflict {
			continue
		}
		t, ok := joinWebTypes(left, right)
		if !ok {
			continue
		}
		// Contract both ends of every incident edge. Future checks always
		// consult representatives, including conflicts inherited transitively.
		a.work(len(right.neighbors))
		for id := range right.neighbors {
			adj := a.vars[id].neighbors
			delete(adj, y)
			adj[x] = true
			left.neighbors[id] = true
		}
		right.neighbors = nil
		right.root = x
		left.Type = t
		left.IsThis = left.IsThis || right.IsThis
		left.written = left.written || right.written
		left.UseCount += right.UseCount
		left.scope = a.ncd(left.scope, right.scope)
		left.PreferredSlot = combineSlots(left.PreferredSlot, right.PreferredSlot)
		if right.ParamSlot >= 0 {
			left.ParamSlot = right.ParamSlot
		}
	}
	a.work(len(a.ids))
	for _, id := range a.ids {
		root := a.root(id)
		if root == id {
			n := a.vars[id]
			w := n.WebInfo
			w.ID = WebID(len(a.plan.Webs) + 1)
			if n.scope != nil {
				w.HasDominator = true
				w.DominatorBlock = n.scope.id
			}
			if w.PreferredSlot < 0 {
				w.PreferredSlot = -1
			}
			a.plan.Webs = append(a.plan.Webs, w)
			a.plan.WebOf[id] = w.ID
		}
		wid := a.plan.WebOf[root]
		a.plan.WebOf[id] = wid
		w := &a.plan.Webs[wid-1]
		w.Members = append(w.Members, id)
	}
}

func (a *coalescer) schedule(packet []Copy, b *flowBlock) []Move {
	a.work(len(packet))
	var copies []Copy
	for _, c := range packet {
		d, s := a.plan.WebOf[c.Dst], a.plan.WebOf[c.Src]
		if d != s {
			copies = append(copies, Copy{VarID(d), VarID(s)})
		}
	}
	next := len(a.plan.Webs)
	moves, err := sequentializeChecked(copies, func() VarID { next++; return VarID(next) }, a.counter)
	checked(err)
	a.work(len(moves))
	for _, m := range moves {
		if m.Tmp {
			src := a.plan.Webs[m.Src-1]
			a.plan.Webs = append(a.plan.Webs, WebInfo{ID: WebID(m.Dst), Type: src.Type, Width: src.Width, Temporary: true, ParamSlot: -1, PreferredSlot: -1, HasDominator: true, DominatorBlock: b.id})
			a.plan.Temps++
		}
		for _, id := range [2]VarID{m.Src, m.Dst} {
			w := &a.plan.Webs[id-1]
			scope := a.ncd(a.byBlock[w.DominatorBlock], b)
			w.DominatorBlock = scope.id
			w.HasDominator = true
		}
		if a.plan.Webs[m.Src-1].Temporary {
			a.plan.Webs[m.Src-1].UseCount++
		}
	}
	return moves
}

func (a *coalescer) emit() {
	p := a.plan
	if a.entry != nil {
		p.EntryMoves = a.schedule(a.entry.copies, a.entry.to)
	}
	a.work(len(a.low.Assigns))
	for _, ea := range a.low.Assigns {
		e := a.edges[ea.Edge]
		moves := a.schedule(e.copies, e.from.block)
		a.work(len(ea.Coverage))
		ea.Coverage = append([]Range(nil), ea.Coverage...)
		if ea.Split && len(moves) > 0 {
			ea.SplitID = len(p.Splits) + 1
			a.work(len(ea.Coverage))
			p.Splits = append(p.Splits, SplitBlock{ID: ea.SplitID, Edge: ea.Edge, From: ea.From, To: ea.To, Kind: ea.Kind, Moves: moves, Coverage: append([]Range(nil), ea.Coverage...), OriginPC: ea.OriginPC})
		} else {
			ea.Split = false
			ea.SplitID = 0
			ea.Moves = moves
		}
		p.Assigns = append(p.Assigns, ea)
	}
	a.work(len(a.low.Exception.Sites) + len(a.low.Exception.Catch))
	for _, site := range a.low.Exception.Sites {
		point := a.points[site.PC]
		if len(point.spills) == 0 {
			continue
		}
		out := SpillSite{PC: site.PC, Moves: a.schedule(point.spills, point.block)}
		a.work(len(site.Coverage) + len(site.Spills))
		out.Coverage = append([]Range(nil), site.Coverage...)
		for _, sp := range site.Spills {
			if a.deadPhis[sp.Destination] {
				continue
			}
			sp.Source = VarID(p.WebOf[sp.Source])
			sp.Destination = VarID(p.WebOf[sp.Destination])
			out.Spills = append(out.Spills, sp)
		}
		p.Exception.Sites = append(p.Exception.Sites, out)
	}
	for _, c := range a.low.Exception.Catch {
		c.Destination = VarID(p.WebOf[c.Destination])
		p.Exception.Catch = append(p.Exception.Catch, c)
	}
}
