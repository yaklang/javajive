package ssalower

import (
	"fmt"
	"math/bits"
	"slices"
	"sort"
	"sync"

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

type coalesceScratch struct {
	blockSlab    []flowBlock
	pointSlab    []flowPoint
	pointPtrSlab []*flowPoint
	edgeSlab     []flowEdge
	blkPtrSlab   []*flowBlock
	edgePtrSlab  []*flowEdge
	webSlab      []webNode
	blocks       []*flowBlock
	order        []*flowBlock
	ids          []VarID
	params       []VarID
	affinities   []affinity
	intCounts    []int
	points       map[uint16]*flowPoint
	byBlock      map[methodir.BlockID]*flowBlock
	edges        map[methodir.EdgeID]*flowEdge
	vars         map[VarID]*webNode
}

var coalesceScratchPool = sync.Pool{
	New: func() any {
		return &coalesceScratch{
			points:  make(map[uint16]*flowPoint, 64),
			byBlock: make(map[methodir.BlockID]*flowBlock, 32),
			edges:   make(map[methodir.EdgeID]*flowEdge, 64),
			vars:    make(map[VarID]*webNode, 64),
		}
	},
}

func acquireCoalesceScratch() *coalesceScratch {
	s := coalesceScratchPool.Get().(*coalesceScratch)
	clear(s.points)
	clear(s.byBlock)
	clear(s.edges)
	clear(s.vars)
	s.blocks = s.blocks[:0]
	s.order = s.order[:0]
	s.ids = s.ids[:0]
	s.params = s.params[:0]
	s.affinities = s.affinities[:0]
	return s
}

func releaseCoalesceScratch(s *coalesceScratch) {
	if s == nil || cap(s.pointSlab) > 8192 || cap(s.edgeSlab) > 16384 || cap(s.webSlab) > 8192 ||
		len(s.points) > 8192 || len(s.edges) > 16384 || len(s.vars) > 8192 {
		return
	}
	clear(s.blockSlab)
	s.blockSlab = s.blockSlab[:0]
	clear(s.pointSlab)
	s.pointSlab = s.pointSlab[:0]
	clear(s.pointPtrSlab)
	s.pointPtrSlab = s.pointPtrSlab[:0]
	clear(s.edgeSlab)
	s.edgeSlab = s.edgeSlab[:0]
	clear(s.blkPtrSlab)
	s.blkPtrSlab = s.blkPtrSlab[:0]
	clear(s.edgePtrSlab)
	s.edgePtrSlab = s.edgePtrSlab[:0]
	clear(s.webSlab)
	s.webSlab = s.webSlab[:0]
	clear(s.blocks)
	s.blocks = s.blocks[:0]
	clear(s.order)
	s.order = s.order[:0]
	clear(s.ids)
	s.ids = s.ids[:0]
	clear(s.params)
	s.params = s.params[:0]
	clear(s.affinities)
	s.affinities = s.affinities[:0]
	clear(s.points)
	clear(s.byBlock)
	clear(s.edges)
	clear(s.vars)
	coalesceScratchPool.Put(s)
}

func CoalesceWithWorkCounter(low *Lowered, opt CoalesceOptions, counter ssabuild.WorkCounter) (plan *CoalescedPlan, err error) {
	var scratch *coalesceScratch
	var a coalescer
	defer func() {
		if scratch != nil {
			scratch.blocks = a.blocks
			scratch.order = a.order
			scratch.ids = a.ids
			scratch.params = a.params
			scratch.affinities = a.affinities
			releaseCoalesceScratch(scratch)
		}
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
	nVars := len(low.Values.Info)
	var livePhis map[ssabuild.ValueID]bool
	if len(low.SSA.Phis) > 0 {
		livePhis = make(map[ssabuild.ValueID]bool, len(low.SSA.Phis))
	}
	scratch = acquireCoalesceScratch()
	a = coalescer{
		low: low, counter: counter, scratch: scratch,
		points:     scratch.points,
		byBlock:    scratch.byBlock,
		edges:      scratch.edges,
		vars:       scratch.vars,
		params:     scratch.params,
		affinities: scratch.affinities,
		plan:       &CoalescedPlan{Lowered: low, WebOf: make(map[VarID]WebID, nVars), livePhis: livePhis},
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
	idx        int
	points     []*flowPoint
	pred, succ []*flowBlock
	incoming   int // includes synthetic entry
	catch      VarID
	live       []uint64 // immediately after phi and catch definitions
	liveCount  int
	idom       *flowBlock
	up         []*flowBlock // binary-lifting ancestors for O(log N) LCA on large CFGs
	rpo, depth int
}

type flowPoint struct {
	block             *flowBlock
	ins               *methodir.Instr
	idx               int
	uses, defs        []VarID
	normal, exception []*flowEdge
	spills            []Copy
	spillSlots        []int
	seen              bool
}

type flowEdge struct {
	from       *flowPoint
	to         *flowBlock
	copies     []Copy
	localSlots []int
	seen       bool
	isEx       bool
}

type webNode struct {
	WebInfo
	root        VarID
	neighbors   varSet
	copyBit     int
	written     bool
	copyRelated bool
	hasResult   bool
	realUsed    bool
	deadPhi     bool
	liveVal     bool
	scope       *flowBlock
}

type affinity struct {
	Copy
	rank int
}

type coalescer struct {
	low           *Lowered
	counter       ssabuild.WorkCounter
	scratch       *coalesceScratch
	plan          *CoalescedPlan
	blocks, order []*flowBlock
	byBlock       map[methodir.BlockID]*flowBlock
	points        map[uint16]*flowPoint
	edges         map[methodir.EdgeID]*flowEdge
	entry         *flowEdge
	ids, params   []VarID
	vars          map[VarID]*webNode
	affinities    []affinity
	copyVars      []VarID
	copyCount     int
	copyWords     int
	copyLastMask  uint64
	slotOffset    int
	maxSlot       int
	slotDense     bool
	slotBitMap    map[int]int
	liveWords     int
	liveScratch   []uint64
	pathScratch   []uint64
}

func (a *coalescer) work(n int)    { checked(chargeWork(a.counter, uint64(n))) }
func (a *coalescer) sorting(n int) { checked(chargeWork(a.counter, sortWork(n))) }

func (a *coalescer) buildCFG() {
	fn := a.low.SSA
	a.work(len(fn.Blocks))
	nReachable := 0
	for i := range fn.Blocks {
		if fn.Blocks[i].Reachable {
			nReachable++
		}
	}
	var blockSlab []flowBlock
	if a.scratch != nil {
		if cap(a.scratch.blockSlab) < nReachable {
			a.scratch.blockSlab = make([]flowBlock, nReachable)
		} else {
			a.scratch.blockSlab = a.scratch.blockSlab[:nReachable]
		}
		blockSlab = a.scratch.blockSlab
		if cap(a.scratch.blocks) < nReachable {
			a.blocks = make([]*flowBlock, 0, nReachable)
		} else {
			a.blocks = a.scratch.blocks[:0]
		}
	} else {
		blockSlab = make([]flowBlock, nReachable)
		a.blocks = make([]*flowBlock, 0, nReachable)
	}
	bi := 0
	for i := range fn.Blocks {
		b := &fn.Blocks[i]
		if !b.Reachable {
			continue
		}
		if a.byBlock[b.ID] != nil {
			invalid("duplicate block %d", b.ID)
		}
		block := &blockSlab[bi]
		bi++
		block.id = b.ID
		block.first = b.First
		a.byBlock[b.ID] = block
		a.blocks = append(a.blocks, block)
	}
	a.sorting(len(a.blocks))
	sort.Slice(a.blocks, func(i, j int) bool { return a.blocks[i].id < a.blocks[j].id })
	for i, b := range a.blocks {
		b.idx = i
	}
	nPoints := 0
	for i := range fn.IR.Blocks {
		if a.byBlock[fn.IR.Blocks[i].ID] != nil {
			nPoints += len(fn.IR.Blocks[i].InstrIDs)
		}
	}
	var pointSlab []flowPoint
	var pointPtrSlab []*flowPoint
	if a.scratch != nil {
		if cap(a.scratch.pointSlab) < nPoints {
			a.scratch.pointSlab = make([]flowPoint, nPoints)
		} else {
			a.scratch.pointSlab = a.scratch.pointSlab[:nPoints]
		}
		pointSlab = a.scratch.pointSlab
		if cap(a.scratch.pointPtrSlab) < nPoints {
			a.scratch.pointPtrSlab = make([]*flowPoint, nPoints)
		} else {
			a.scratch.pointPtrSlab = a.scratch.pointPtrSlab[:nPoints]
		}
		pointPtrSlab = a.scratch.pointPtrSlab
	} else {
		pointSlab = make([]flowPoint, nPoints)
		pointPtrSlab = make([]*flowPoint, nPoints)
	}
	pIdx := 0
	a.work(len(fn.IR.Blocks))
	for i := range fn.IR.Blocks {
		irBlock := &fn.IR.Blocks[i]
		b := a.byBlock[irBlock.ID]
		if b == nil {
			continue
		}
		if len(irBlock.InstrIDs) == 0 || uint16(irBlock.InstrIDs[0]) != b.first {
			invalid("bad entry for block %d", b.id)
		}
		a.work(len(irBlock.InstrIDs))
		pStart := pIdx
		b.points = pointPtrSlab[pStart : pStart : pStart+len(irBlock.InstrIDs)]
		for _, id := range irBlock.InstrIDs {
			ins, ok := fn.IR.InstrPtrByID(id)
			if !ok || ins.PC != uint16(id) || a.points[ins.PC] != nil {
				invalid("invalid instruction %d", id)
			}
			point := &pointSlab[pIdx]
			point.idx = pIdx
			pIdx++
			point.block = b
			point.ins = ins
			a.points[ins.PC] = point
			b.points = append(b.points, point)
		}
	}
	nEdgeStates := len(fn.EdgeStates)
	var edgeSlab []flowEdge
	if a.scratch != nil {
		if cap(a.scratch.edgeSlab) < nEdgeStates {
			a.scratch.edgeSlab = make([]flowEdge, nEdgeStates)
		} else {
			a.scratch.edgeSlab = a.scratch.edgeSlab[:nEdgeStates]
		}
		edgeSlab = a.scratch.edgeSlab
	} else {
		edgeSlab = make([]flowEdge, nEdgeStates)
	}
	edgeIdx := 0
	allocEdge := func() *flowEdge {
		if edgeIdx < len(edgeSlab) {
			e := &edgeSlab[edgeIdx]
			edgeIdx++
			return e
		}
		return &flowEdge{}
	}
	entryID := methodir.InstrID(fn.IR.EntryPC)
	entryKey := methodir.EdgeID{From: entryID, To: entryID, Kind: ssabuild.EntryEdgeKind}
	if p := a.points[fn.IR.EntryPC]; p != nil && p.block.first == fn.IR.EntryPC {
		if _, ok := fn.EdgeStates[entryKey]; !ok {
			invalid("missing method-entry edge state")
		}
		a.entry = allocEdge()
		a.entry.to = p.block
		a.edges[entryKey] = a.entry
		p.block.incoming++
	} else if len(fn.IR.Blocks) > 0 {
		invalid("missing reachable entry")
	}
	a.work(len(fn.IR.Edges))
	nLiveEdges := 0
	for i := range fn.IR.Edges {
		e := &fn.IR.Edges[i]
		if _, ok := fn.EdgeStates[e.ID]; !ok {
			continue
		}
		p, q := a.points[uint16(e.From)], a.points[uint16(e.To)]
		if p == nil || q == nil || q.block.first != q.ins.PC || a.edges[e.ID] != nil ||
			e.From != e.ID.From || e.To != e.ID.To || e.Kind != e.ID.Kind {
			invalid("invalid reachable edge %s", e.ID)
		}
		edge := allocEdge()
		edge.from = p
		edge.to = q.block
		edge.isEx = e.Kind == core.EdgeException
		a.edges[e.ID] = edge
		q.block.incoming++
		nLiveEdges++
	}
	if len(a.edges) != len(fn.EdgeStates) {
		invalid("unrecognized reachable edge state")
	}
	if nLiveEdges > 0 {
		edgeStart := 0
		if a.entry != nil {
			edgeStart = 1
		}
		liveEdges := edgeSlab[edgeStart : edgeStart+nLiveEdges]
		countTotal := len(a.blocks)*2 + nPoints*2
		var counts []int
		if a.scratch != nil {
			if cap(a.scratch.intCounts) < countTotal {
				a.scratch.intCounts = make([]int, countTotal)
			} else {
				counts = a.scratch.intCounts[:countTotal]
				clear(counts)
			}
			if counts == nil {
				counts = a.scratch.intCounts[:countTotal]
			}
		} else {
			counts = make([]int, countTotal)
		}
		nb := len(a.blocks)
		succCounts := counts[:nb]
		predCounts := counts[nb : nb*2]
		normalCounts := counts[nb*2 : nb*2+nPoints]
		exCounts := counts[nb*2+nPoints : countTotal]
		for i := range liveEdges {
			edge := &liveEdges[i]
			succCounts[edge.from.block.idx]++
			predCounts[edge.to.idx]++
			if edge.isEx {
				exCounts[edge.from.idx]++
			} else {
				normalCounts[edge.from.idx]++
			}
		}
		var blkPtrSlab []*flowBlock
		if a.scratch != nil {
			if cap(a.scratch.blkPtrSlab) < nLiveEdges*2 {
				a.scratch.blkPtrSlab = make([]*flowBlock, nLiveEdges*2)
			} else {
				a.scratch.blkPtrSlab = a.scratch.blkPtrSlab[:nLiveEdges*2]
			}
			blkPtrSlab = a.scratch.blkPtrSlab
		} else {
			blkPtrSlab = make([]*flowBlock, nLiveEdges*2)
		}
		off := 0
		for i, b := range a.blocks {
			if c := succCounts[i]; c > 0 {
				b.succ = blkPtrSlab[off : off : off+c]
				off += c
			}
			if c := predCounts[i]; c > 0 {
				b.pred = blkPtrSlab[off : off : off+c]
				off += c
			}
		}
		var edgePtrSlab []*flowEdge
		if a.scratch != nil {
			if cap(a.scratch.edgePtrSlab) < nLiveEdges {
				a.scratch.edgePtrSlab = make([]*flowEdge, nLiveEdges)
			} else {
				a.scratch.edgePtrSlab = a.scratch.edgePtrSlab[:nLiveEdges]
			}
			edgePtrSlab = a.scratch.edgePtrSlab
		} else {
			edgePtrSlab = make([]*flowEdge, nLiveEdges)
		}
		eOff := 0
		for i := 0; i < nPoints; i++ {
			if c := normalCounts[i]; c > 0 {
				pointSlab[i].normal = edgePtrSlab[eOff : eOff : eOff+c]
				eOff += c
			}
			if c := exCounts[i]; c > 0 {
				pointSlab[i].exception = edgePtrSlab[eOff : eOff : eOff+c]
				eOff += c
			}
		}
		for i := range liveEdges {
			edge := &liveEdges[i]
			p := edge.from
			p.block.succ = append(p.block.succ, edge.to)
			edge.to.pred = append(edge.to.pred, p.block)
			if edge.isEx {
				p.exception = append(p.exception, edge)
			} else {
				p.normal = append(p.normal, edge)
			}
		}
	}
}

func (a *coalescer) dominators() {
	if a.entry == nil {
		return
	}
	for i, b := range a.blocks {
		b.idx = i
	}
	root := a.entry.to
	// Iterative DFS gives CHK its reverse postorder, including exceptional arcs.
	type visit struct {
		b    *flowBlock
		next int
	}
	if a.scratch != nil && cap(a.scratch.order) >= len(a.blocks) {
		a.order = a.scratch.order[:0]
	} else {
		a.order = make([]*flowBlock, 0, len(a.blocks))
	}
	stack := make([]visit, 1, len(a.blocks))
	stack[0] = visit{b: root}
	seen := make([]bool, len(a.blocks))
	seen[root.idx] = true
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
		if !seen[b.idx] {
			seen[b.idx] = true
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
	nInfo := len(a.low.Values.Info)
	a.work(nInfo)
	if a.scratch != nil && cap(a.scratch.ids) >= nInfo {
		a.ids = a.scratch.ids[:0]
	} else {
		a.ids = make([]VarID, 0, nInfo)
	}
	for id, info := range a.low.Values.Info {
		if !info.Temporary {
			a.ids = append(a.ids, id)
		}
	}
	a.sorting(len(a.ids))
	sort.Slice(a.ids, func(i, j int) bool { return a.ids[i] < a.ids[j] })
	a.work(len(a.ids))
	var webSlab []webNode
	if a.scratch != nil {
		if cap(a.scratch.webSlab) < len(a.ids) {
			a.scratch.webSlab = make([]webNode, len(a.ids))
		} else {
			a.scratch.webSlab = a.scratch.webSlab[:len(a.ids)]
		}
		webSlab = a.scratch.webSlab
	} else {
		webSlab = make([]webNode, len(a.ids))
	}
	for i, id := range a.ids {
		info := a.low.Values.Info[id]
		if id <= 0 || !info.Type.Computational() || info.Width != info.Type.Width() {
			invalid("bad metadata for variable %d", id)
		}
		n := &webSlab[i]
		n.root = id
		n.copyBit = -1
		n.WebInfo = WebInfo{CanonicalVar: id, Type: info.Type.DropValue(), Width: info.Width, ParamSlot: -1, PreferredSlot: -1}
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
	seenCount := 0
	a.work(len(fn.Instructions))
	for i := range fn.Instructions {
		rec := &fn.Instructions[i]
		p := a.points[rec.PC]
		if p == nil || p.seen {
			invalid("unexpected instruction record at %d", rec.PC)
		}
		p.seen = true
		seenCount++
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
				n.realUsed = true
			}
			if acc.Write && !acc.Read && (o.Kind == ssabuild.OriginConst ||
				o.Kind == ssabuild.OriginInstr && o.Slot >= 0 && a.points[o.PC].ins.Opcode != core.OP_IINC) {
				n.PreferredSlot = combineSlots(n.PreferredSlot, p.ins.Local)
			}
		}
		for _, o := range rec.Results {
			id := a.origin(o)
			n := a.vars[id]
			if o.PC != rec.PC || (o.Kind != ssabuild.OriginInstr && o.Kind != ssabuild.OriginConst) ||
				a.low.Values.Info[id].Origin != o || n.hasResult {
				invalid("misplaced result at %d", rec.PC)
			}
			n.hasResult = true
		}
	}
	if seenCount != len(a.points) {
		invalid("missing instruction records")
	}
}

func (a *coalescer) indexCopies() {
	fn := a.low.SSA
	var expected map[uint16]map[VarID]Spill
	var hasCatch map[methodir.BlockID]bool
	if len(a.low.Exception.Catch) > 0 {
		hasCatch = make(map[methodir.BlockID]bool, len(a.low.Exception.Catch))
	}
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
	if len(hasCatch) > 0 {
		for i := range fn.Blocks {
			frame := &fn.Blocks[i]
			if hasCatch[frame.ID] {
				k := len(frame.In.Locals)
				if len(frame.In.Stack) != 1 || len(frame.InOrig) != k+1 || a.origin(frame.InOrig[k]) != a.byBlock[frame.ID].catch {
					invalid("incorrect catch value at block %d", frame.ID)
				}
			}
		}
	}
	a.work(len(fn.Phis))
	var phiOps map[VarID][]VarID
	var localPhiByVar map[VarID]ssabuild.ValueID
	var localPhiSlot map[VarID]int
	if len(fn.Phis) > 0 {
		phiOps = make(map[VarID][]VarID, len(fn.Phis))
		localPhiByVar = make(map[VarID]ssabuild.ValueID, len(fn.Phis))
		localPhiSlot = make(map[VarID]int, len(fn.Phis))
	}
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
			n.realUsed = true
		}
		seen := make(map[methodir.EdgeID]struct{}, len(phi.Operands))
		a.work(len(phi.Operands))
		ops := make([]VarID, 0, len(phi.Operands))
		for _, op := range phi.Operands {
			e := a.edges[op.Edge]
			if _, dup := seen[op.Edge]; e == nil || e.to != b || dup {
				invalid("invalid operand of phi %d", phi.ID)
			}
			seen[op.Edge] = struct{}{}
			state := fn.EdgeStates[op.Edge]
			index := phi.Slot.Index
			if !phi.Slot.Local {
				index += len(state.Frame.Locals)
			}
			if index < 0 || index >= len(state.Origins) || state.Origins[index] != op.Origin {
				invalid("incorrect operand of phi %d", phi.ID)
			}
			src := a.origin(op.Origin)
			ops = append(ops, src)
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
				if expected == nil {
					expected = map[uint16]map[VarID]Spill{}
				}
				if expected[pc] == nil {
					expected[pc] = map[VarID]Spill{}
				}
				expected[pc][dst] = Spill{Handler: b.id, Source: src, Destination: dst, LocalSlot: phi.Slot.Index, Type: phi.Type.DropValue()}
				continue
			}
			e.copies = append(e.copies, Copy{Dst: dst, Src: src})
		}
		phiOps[dst] = ops
	}
	a.work(len(a.ids))
	if len(fn.Phis) > 0 {
		queue := make([]VarID, 0, len(a.ids))
		for _, id := range a.ids {
			n := a.vars[id]
			if n.realUsed {
				n.liveVal = true
				queue = append(queue, id)
			}
		}
		for len(queue) > 0 {
			v := queue[len(queue)-1]
			queue = queue[:len(queue)-1]
			ops := phiOps[v]
			a.work(len(ops))
			for _, src := range ops {
				sn := a.vars[src]
				if !sn.liveVal {
					sn.liveVal = true
					queue = append(queue, src)
				}
			}
		}
		a.work(len(localPhiByVar))
		for dst, pid := range localPhiByVar {
			n := a.vars[dst]
			if n.liveVal {
				a.plan.livePhis[pid] = true
			} else {
				n.deadPhi = true
			}
		}
	}
	pruneEdge := func(e *flowEdge) {
		if len(e.copies) == 0 {
			return
		}
		a.work(len(e.copies))
		kept := e.copies[:0]
		e.localSlots = e.localSlots[:0]
		for _, c := range e.copies {
			if a.vars[c.Dst].deadPhi {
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
			if a.vars[c.Dst].deadPhi {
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
	var splits map[methodir.EdgeID]SplitBlock
	if len(a.low.Splits) > 0 {
		splits = make(map[methodir.EdgeID]SplitBlock, len(a.low.Splits))
	}
	a.work(len(a.low.Splits))
	for _, s := range a.low.Splits {
		if _, ok := splits[s.Edge]; ok {
			invalid("duplicate split")
		}
		splits[s.Edge] = s
	}
	seenEdgeCount := 0
	var catchEntries map[methodir.BlockID]bool
	if len(hasCatch) > 0 {
		catchEntries = make(map[methodir.BlockID]bool, len(hasCatch))
	}
	a.work(len(a.low.Assigns))
	for i := range a.low.Assigns {
		ea := &a.low.Assigns[i]
		e := a.edges[ea.Edge]
		if e == nil || e.from == nil || e.seen || ea.From != ea.Edge.From || ea.To != ea.Edge.To || ea.Kind != ea.Edge.Kind {
			invalid("invalid assignment edge %s", ea.Edge)
		}
		e.seen = true
		seenEdgeCount++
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
	if len(splits) != 0 || seenEdgeCount != expectedEdges {
		invalid("incomplete edge assignments")
	}
	if len(catchEntries) != len(hasCatch) {
		invalid("catch binding without an exceptional predecessor")
	}
}

func (a *coalescer) recordPacket(e *flowEdge, rank int) {
	if len(e.copies) == 0 {
		return
	}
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
	if len(packet) == 0 && len(moves) == 0 {
		return
	}
	state := make(map[VarID]VarID, len(moves))
	dest := make(varSet, len(packet))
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

func bitsetCount(bs []uint64) int {
	n := 0
	for _, w := range bs {
		n += bits.OnesCount64(w)
	}
	return n
}

func (a *coalescer) slotBit(slot int) int {
	if slot < 0 {
		return -1
	}
	if a.slotDense {
		if slot <= a.maxSlot {
			return a.slotOffset + slot
		}
		return -1
	}
	if bit, ok := a.slotBitMap[slot]; ok {
		return bit
	}
	return -1
}

func (a *coalescer) initLivenessBits() {
	a.copyVars = nil
	for _, id := range a.ids {
		n := a.vars[id]
		if n.copyRelated {
			n.copyBit = len(a.copyVars)
			a.copyVars = append(a.copyVars, id)
		} else {
			n.copyBit = -1
		}
	}
	a.copyCount = len(a.copyVars)
	a.copyWords = (a.copyCount + 63) / 64
	if a.copyCount > 0 {
		if rem := a.copyCount & 63; rem != 0 {
			a.copyLastMask = (uint64(1) << uint(rem)) - 1
		} else {
			a.copyLastMask = ^uint64(0)
		}
	}
	maxSlot := -1
	for _, b := range a.blocks {
		for _, p := range b.points {
			acc := core.LocalAccessOf(p.ins.Opcode)
			if acc.Write {
				if s := p.ins.Local + acc.Width - 1; s > maxSlot {
					maxSlot = s
				}
			} else if acc.Read {
				if p.ins.Local > maxSlot {
					maxSlot = p.ins.Local
				}
			}
			for _, e := range p.normal {
				for _, slot := range e.localSlots {
					if slot > maxSlot {
						maxSlot = slot
					}
				}
			}
			for _, slot := range p.spillSlots {
				if slot > maxSlot {
					maxSlot = slot
				}
			}
		}
	}
	a.slotOffset = a.copyCount
	a.maxSlot = maxSlot
	nSlots := 0
	if maxSlot >= 0 && maxSlot <= 512 {
		a.slotDense = true
		nSlots = maxSlot + 1
	} else if maxSlot > 512 {
		a.slotDense = false
		a.slotBitMap = map[int]int{}
		addSlot := func(slot int) {
			if slot < 0 {
				return
			}
			if _, ok := a.slotBitMap[slot]; !ok {
				a.slotBitMap[slot] = a.slotOffset + nSlots
				nSlots++
			}
		}
		for _, b := range a.blocks {
			for _, p := range b.points {
				acc := core.LocalAccessOf(p.ins.Opcode)
				if acc.Write {
					for j := 0; j < acc.Width; j++ {
						addSlot(p.ins.Local + j)
					}
				}
				if acc.Read {
					addSlot(p.ins.Local)
				}
				for _, e := range p.normal {
					for _, slot := range e.localSlots {
						addSlot(slot)
					}
				}
				for _, slot := range p.spillSlots {
					addSlot(slot)
				}
			}
		}
	}
	totalBits := a.copyCount + nSlots
	a.liveWords = (totalBits + 63) / 64
	if a.liveWords > 0 {
		slab := make([]uint64, (len(a.blocks)+2)*a.liveWords)
		w := a.liveWords
		for i, b := range a.blocks {
			b.live = slab[i*w : (i+1)*w]
		}
		a.liveScratch = slab[len(a.blocks)*w : (len(a.blocks)+1)*w]
		a.pathScratch = slab[(len(a.blocks)+1)*w : (len(a.blocks)+2)*w]
	}
}

func (a *coalescer) include(dst, src []uint64) {
	if len(src) == 0 {
		return
	}
	a.work(bitsetCount(src))
	for i := range dst {
		dst[i] |= src[i]
	}
}

func (a *coalescer) conflict(x, y VarID) {
	if x == y || y <= 0 {
		return
	}
	nx, ny := a.vars[x], a.vars[y]
	if !nx.copyRelated || !ny.copyRelated {
		return
	}
	if nx.neighbors == nil {
		nx.neighbors = varSet{}
	}
	if ny.neighbors == nil {
		ny.neighbors = varSet{}
	}
	nx.neighbors[y] = true
	ny.neighbors[x] = true
}

func (a *coalescer) conflictLive(dst VarID, live []uint64, skip VarID) {
	for wi := 0; wi < a.copyWords; wi++ {
		w := live[wi]
		if wi == a.copyWords-1 {
			w &= a.copyLastMask
		}
		for w != 0 {
			tz := bits.TrailingZeros64(w)
			y := a.copyVars[wi*64+tz]
			if y != skip {
				a.conflict(dst, y)
			}
			w &= w - 1
		}
	}
}

// Walk a simultaneous definition backwards. All old sources are read before
// any destination is written. A copy preserves the value of its source even
// when that source stays live. Distinct destinations still need distinct homes.
func (a *coalescer) packet(live []uint64, copies []Copy, graph bool) {
	if len(copies) == 0 {
		return
	}
	if graph {
		a.work(len(copies))
		liveN := bitsetCount(live)
		for i, c := range copies {
			if !a.vars[c.Dst].copyRelated {
				continue
			}
			a.work(liveN + i)
			a.conflictLive(c.Dst, live, c.Src)
			for _, d := range copies[:i] {
				a.conflict(c.Dst, d.Dst)
			}
		}
	}
	a.work(2 * len(copies))
	for _, c := range copies {
		if bit := a.vars[c.Dst].copyBit; bit >= 0 {
			live[bit>>6] &^= 1 << uint(bit&63)
		}
	}
	for _, c := range copies {
		if bit := a.vars[c.Src].copyBit; bit >= 0 {
			live[bit>>6] |= 1 << uint(bit&63)
		}
	}
}

func (a *coalescer) definitions(live []uint64, defs []VarID, graph bool) {
	if len(defs) == 0 {
		return
	}
	if graph {
		a.work(len(defs))
		liveN := bitsetCount(live)
		for i, d := range defs {
			if !a.vars[d].copyRelated {
				continue
			}
			a.work(i + liveN)
			a.conflictLive(d, live, 0)
			for _, other := range defs[:i] {
				a.conflict(d, other)
			}
		}
	}
	a.work(len(defs))
	for _, d := range defs {
		if bit := a.vars[d].copyBit; bit >= 0 {
			live[bit>>6] &^= 1 << uint(bit&63)
		}
	}
}

func (a *coalescer) scanBlock(b *flowBlock, graph bool, live []uint64) {
	clear(live)
	a.work(len(b.points))
	for i := len(b.points) - 1; i >= 0; i-- {
		p := b.points[i]
		a.work(len(p.normal))
		for _, e := range p.normal {
			if len(e.copies) == 0 {
				a.include(live, e.to.live)
				continue
			}
			path := a.pathScratch
			clear(path)
			a.include(path, e.to.live)
			a.packet(path, e.copies, graph)
			a.work(len(e.localSlots))
			for _, slot := range e.localSlots {
				if bit := a.slotBit(slot); bit >= 0 {
					path[bit>>6] |= 1 << uint(bit&63)
				}
			}
			a.include(live, path)
		}
		a.definitions(live, p.defs, graph)
		acc := core.LocalAccessOf(p.ins.Opcode)
		if acc.Write {
			if graph && !acc.Read {
				bit := a.slotBit(p.ins.Local)
				if bit < 0 || (live[bit>>6]&(1<<uint(bit&63))) == 0 {
					if a.plan.deadStores == nil {
						a.plan.deadStores = map[uint16]bool{}
					}
					a.plan.deadStores[p.ins.PC] = true
				}
			}
			for j := 0; j < acc.Width; j++ {
				a.work(1)
				if bit := a.slotBit(p.ins.Local + j); bit >= 0 {
					live[bit>>6] &^= 1 << uint(bit&63)
				}
			}
		}
		if acc.Read {
			if bit := a.slotBit(p.ins.Local); bit >= 0 {
				live[bit>>6] |= 1 << uint(bit&63)
			}
		}
		a.work(len(p.uses))
		for _, v := range p.uses {
			if bit := a.vars[v].copyBit; bit >= 0 {
				live[bit>>6] |= 1 << uint(bit&63)
			}
		}

		// The instruction result exists only on normal completion. The
		// spill packet, however, executes on both outcomes, before its uses.
		a.work(len(p.exception))
		for _, e := range p.exception {
			a.work(bitsetCount(e.to.live))
			if len(live) == 0 {
				continue
			}
			cb := -1
			if e.to.catch != 0 {
				cb = a.vars[e.to.catch].copyBit
			}
			var hadCatch bool
			if cb >= 0 {
				hadCatch = (live[cb>>6] & (1 << uint(cb&63))) != 0
			}
			for wi := range live {
				live[wi] |= e.to.live[wi]
			}
			if cb >= 0 && !hadCatch {
				live[cb>>6] &^= 1 << uint(cb&63)
			}
		}
		a.packet(live, p.spills, graph)
		a.work(len(p.spillSlots))
		for _, slot := range p.spillSlots {
			if bit := a.slotBit(slot); bit >= 0 {
				live[bit>>6] |= 1 << uint(bit&63)
			}
		}
	}
}

func (a *coalescer) solveLiveness() {
	a.initLivenessBits()
	// Monotone gen/kill functions grow sets from empty. Equal cardinality
	// suffices to detect convergence, including on self-loops.
	for changed := true; changed; {
		changed = false
		a.work(len(a.order))
		for i := len(a.order) - 1; i >= 0; i-- {
			b := a.order[i]
			a.scanBlock(b, false, a.liveScratch)
			n := bitsetCount(a.liveScratch)
			if n != b.liveCount {
				changed = true
				b.liveCount = n
			}
			copy(b.live, a.liveScratch)
		}
	}
	a.work(len(a.blocks))
	for _, b := range a.blocks {
		a.scanBlock(b, true, a.liveScratch)
		if b.catch != 0 {
			catchBuf := [1]VarID{b.catch}
			a.definitions(a.liveScratch, catchBuf[:], true)
		}
	}
	if a.entry != nil {
		clear(a.liveScratch)
		a.include(a.liveScratch, a.entry.to.live)
		a.packet(a.liveScratch, a.entry.copies, true)
		a.definitions(a.liveScratch, a.params, true)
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
		if len(right.neighbors) > 0 {
			if left.neighbors == nil {
				left.neighbors = make(varSet, len(right.neighbors))
			}
			a.work(len(right.neighbors))
			for id := range right.neighbors {
				adj := a.vars[id].neighbors
				delete(adj, y)
				adj[x] = true
				left.neighbors[id] = true
			}
			right.neighbors = nil
		}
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
	a.plan.Webs = make([]WebInfo, 0, len(a.ids))
	memberCounts := make([]int, 0, len(a.ids))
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
			memberCounts = append(memberCounts, 0)
			a.plan.WebOf[id] = w.ID
		}
		wid := a.plan.WebOf[root]
		a.plan.WebOf[id] = wid
		memberCounts[wid-1]++
	}
	if len(a.ids) > 0 {
		memberSlab := make([]VarID, len(a.ids))
		off := 0
		for i, cnt := range memberCounts {
			a.plan.Webs[i].Members = memberSlab[off : off : off+cnt]
			off += cnt
		}
		for _, id := range a.ids {
			w := &a.plan.Webs[a.plan.WebOf[id]-1]
			w.Members = append(w.Members, id)
		}
	}
}

func (a *coalescer) schedule(packet []Copy, b *flowBlock) []Move {
	if len(packet) == 0 {
		return nil
	}
	a.work(len(packet))
	var copies []Copy
	for _, c := range packet {
		d, s := a.plan.WebOf[c.Dst], a.plan.WebOf[c.Src]
		if d != s {
			if copies == nil {
				copies = make([]Copy, 0, len(packet))
			}
			copies = append(copies, Copy{VarID(d), VarID(s)})
		}
	}
	if len(copies) == 0 {
		return nil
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
	if len(a.low.Assigns) > 0 {
		p.Assigns = make([]EdgeAssign, 0, len(a.low.Assigns))
	}
	if len(a.low.Splits) > 0 {
		p.Splits = make([]SplitBlock, 0, len(a.low.Splits))
	}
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
	if len(a.low.Exception.Sites) > 0 {
		p.Exception.Sites = make([]SpillSite, 0, len(a.low.Exception.Sites))
	}
	for _, site := range a.low.Exception.Sites {
		point := a.points[site.PC]
		if len(point.spills) == 0 {
			continue
		}
		out := SpillSite{PC: site.PC, Moves: a.schedule(point.spills, point.block)}
		a.work(len(site.Coverage) + len(site.Spills))
		out.Coverage = append([]Range(nil), site.Coverage...)
		out.Spills = make([]Spill, 0, len(site.Spills))
		for _, sp := range site.Spills {
			if a.vars[sp.Destination].deadPhi {
				continue
			}
			sp.Source = VarID(p.WebOf[sp.Source])
			sp.Destination = VarID(p.WebOf[sp.Destination])
			out.Spills = append(out.Spills, sp)
		}
		p.Exception.Sites = append(p.Exception.Sites, out)
	}
	if len(a.low.Exception.Catch) > 0 {
		p.Exception.Catch = make([]CatchBinding, 0, len(a.low.Exception.Catch))
	}
	for _, c := range a.low.Exception.Catch {
		c.Destination = VarID(p.WebOf[c.Destination])
		p.Exception.Catch = append(p.Exception.Catch, c)
	}
}
