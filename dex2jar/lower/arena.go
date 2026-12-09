package lower

import (
	"sync"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/dex2jar/ir"
)

const (
	maxPooledLowerInsns = 16384
	maxPooledLowerRegs  = 4096
	maxPooledLowerBlks  = 8192
	maxPooledLowerOps   = 32768
	maxPooledSharedKeys = 2048
)

func nextPow2AtLeast(n, minCap int) int {
	c := minCap
	if c < 1 {
		c = 1
	}
	for c < n {
		c <<= 1
	}
	return c
}

func allocZeroed[T any](buf []T, n, minCap int) []T {
	if n <= 0 {
		return buf[:0]
	}
	if cap(buf) >= n {
		out := buf[:n]
		clear(out)
		return out
	}
	return make([]T, n, nextPow2AtLeast(n, minCap))
}

func allocZeroedCapped[T any](buf []T, n, minCap, maxCap int) []T {
	if n <= 0 {
		return buf[:0]
	}
	if cap(buf) >= n {
		out := buf[:n]
		clear(out)
		return out
	}
	allocCap := n
	if n <= maxCap {
		allocCap = nextPow2AtLeast(n, minCap)
		if allocCap > maxCap {
			allocCap = maxCap
		}
	}
	return make([]T, n, allocCap)
}

func allocSliceCap[T any](buf []T, n, minCap int) []T {
	if cap(buf) >= n {
		return buf[:0]
	}
	return make([]T, 0, nextPow2AtLeast(n, minCap))
}

func keepOrDrop[T any](s []T, maxCap int) []T {
	clear(s)
	if cap(s) > maxCap {
		return nil
	}
	return s[:0]
}

// methodLowerArena recycles method-scoped backing slices owned by methodLowerer
// for the duration of a single lower() invocation.
type methodLowerArena struct {
	instrBlock         []int
	registerDescriptor []string
	blockLabels        []*classfilebuilder.Label
	addressLabels      []*classfilebuilder.Label
	labelOp            []int
	needsTryLabel      []bool
	insnStartLabel     []*classfilebuilder.Label
	insnThrowEndLabel  []*classfilebuilder.Label
	insnEndLabel       []*classfilebuilder.Label

	registerWidths    []int
	webPinned         []bool
	hasLegacyHome     []bool
	homeSlots         []uint16
	directParamSlots  []int
	paramPrologueSlot []int
	entryDefByReg     []int
	webDefs           []defKindInfo
	ufParent          []int
	webSlots          []uint16
	webAssigned       []bool
	defByInsn         []int
	useSpans          []useWebSpan
	useEntries        []useWebEntry
	webSingleZeroKind []ir.CategoryKind
}

var methodLowerArenaPool = sync.Pool{}

func acquireMethodLowerArena() *methodLowerArena {
	if pooled, ok := methodLowerArenaPool.Get().(*methodLowerArena); ok {
		return pooled
	}
	return &methodLowerArena{}
}

func (a *methodLowerArena) release() {
	if a == nil {
		return
	}
	a.instrBlock = keepOrDrop(a.instrBlock, maxPooledLowerInsns)
	a.registerDescriptor = keepOrDrop(a.registerDescriptor, maxPooledLowerRegs)
	a.blockLabels = keepOrDrop(a.blockLabels, maxPooledLowerBlks)
	a.addressLabels = keepOrDrop(a.addressLabels, maxPooledLowerInsns)
	a.labelOp = keepOrDrop(a.labelOp, maxPooledLowerOps)
	a.needsTryLabel = keepOrDrop(a.needsTryLabel, maxPooledLowerInsns)
	a.insnStartLabel = keepOrDrop(a.insnStartLabel, maxPooledLowerInsns)
	a.insnThrowEndLabel = keepOrDrop(a.insnThrowEndLabel, maxPooledLowerInsns)
	a.insnEndLabel = keepOrDrop(a.insnEndLabel, maxPooledLowerInsns)

	a.registerWidths = keepOrDrop(a.registerWidths, maxPooledLowerRegs)
	a.webPinned = keepOrDrop(a.webPinned, maxPooledLowerRegs)
	a.hasLegacyHome = keepOrDrop(a.hasLegacyHome, maxPooledLowerRegs)
	a.homeSlots = keepOrDrop(a.homeSlots, maxPooledLowerRegs)
	a.directParamSlots = keepOrDrop(a.directParamSlots, maxPooledLowerRegs)
	a.paramPrologueSlot = keepOrDrop(a.paramPrologueSlot, maxPooledLowerRegs)
	a.entryDefByReg = keepOrDrop(a.entryDefByReg, maxPooledLowerRegs)
	a.webDefs = keepOrDrop(a.webDefs, maxPooledLowerInsns)
	a.ufParent = keepOrDrop(a.ufParent, maxPooledLowerInsns)
	a.webSlots = keepOrDrop(a.webSlots, maxPooledLowerInsns)
	a.webAssigned = keepOrDrop(a.webAssigned, maxPooledLowerInsns)
	a.defByInsn = keepOrDrop(a.defByInsn, maxPooledLowerInsns)
	a.useSpans = keepOrDrop(a.useSpans, maxPooledLowerInsns)
	a.useEntries = keepOrDrop(a.useEntries, maxPooledLowerOps)
	a.webSingleZeroKind = keepOrDrop(a.webSingleZeroKind, maxPooledLowerInsns)

	methodLowerArenaPool.Put(a)
}

// webScratch recycles transient work buffers used only while assignWebs runs.
type webScratch struct {
	unreachableTouched  []bool
	params              []paramEntry
	regDefCounts        []int
	regDefs             [][]int
	regDefBacking       []int
	regOffset           []int
	localBit            []int
	regWideMask         []uint64
	blockPassSlab       []uint8
	bitsSlab            []uint64
	inQueue             []bool
	worklist            []int
	webWidth            []int
	webHasInstDef       []bool
	webTraits           []webSlotTraits
	webKindMask         []uint8
	webHasWide          []bool
	webHasBits32        []bool
	pinnedNarrowMask    []uint8
	pinnedHasWide       []bool
	pinnedHasBits32     []bool
	directParamRootKind []uint8
	directWideParam     []bool
	writtenPinned       []bool
	ordinary            []int
	allocations         []int
	shared              map[webShareKey]uint16
}

var webScratchPool = sync.Pool{}

func acquireWebScratch() *webScratch {
	if pooled, ok := webScratchPool.Get().(*webScratch); ok {
		return pooled
	}
	return &webScratch{}
}

func (s *webScratch) release() {
	if s == nil {
		return
	}
	s.unreachableTouched = keepOrDrop(s.unreachableTouched, maxPooledLowerRegs)
	s.params = keepOrDrop(s.params, 512)
	s.regDefCounts = keepOrDrop(s.regDefCounts, maxPooledLowerRegs)
	s.regDefs = keepOrDrop(s.regDefs, maxPooledLowerRegs)
	s.regDefBacking = keepOrDrop(s.regDefBacking, maxPooledLowerInsns)
	s.regOffset = keepOrDrop(s.regOffset, maxPooledLowerRegs)
	s.localBit = keepOrDrop(s.localBit, maxPooledLowerInsns)
	s.regWideMask = keepOrDrop(s.regWideMask, maxPooledLowerInsns)
	s.blockPassSlab = keepOrDrop(s.blockPassSlab, maxPooledWebBitWords)
	s.bitsSlab = keepOrDrop(s.bitsSlab, maxPooledWebBitWords)
	s.inQueue = keepOrDrop(s.inQueue, maxPooledLowerBlks)
	s.worklist = keepOrDrop(s.worklist, maxPooledLowerBlks)
	s.webWidth = keepOrDrop(s.webWidth, maxPooledLowerInsns)
	s.webHasInstDef = keepOrDrop(s.webHasInstDef, maxPooledLowerInsns)
	s.webTraits = keepOrDrop(s.webTraits, maxPooledLowerInsns)
	s.webKindMask = keepOrDrop(s.webKindMask, maxPooledLowerInsns)
	s.webHasWide = keepOrDrop(s.webHasWide, maxPooledLowerInsns)
	s.webHasBits32 = keepOrDrop(s.webHasBits32, maxPooledLowerInsns)
	s.pinnedNarrowMask = keepOrDrop(s.pinnedNarrowMask, maxPooledLowerRegs)
	s.pinnedHasWide = keepOrDrop(s.pinnedHasWide, maxPooledLowerRegs)
	s.pinnedHasBits32 = keepOrDrop(s.pinnedHasBits32, maxPooledLowerRegs)
	s.directParamRootKind = keepOrDrop(s.directParamRootKind, maxPooledLowerInsns)
	s.directWideParam = keepOrDrop(s.directWideParam, maxPooledLowerRegs)
	s.writtenPinned = keepOrDrop(s.writtenPinned, maxPooledLowerRegs)
	s.ordinary = keepOrDrop(s.ordinary, maxPooledLowerInsns)
	s.allocations = keepOrDrop(s.allocations, maxPooledLowerRegs)
	if s.shared != nil {
		if len(s.shared) > maxPooledSharedKeys {
			s.shared = nil
		} else {
			clear(s.shared)
		}
	}
	webScratchPool.Put(s)
}

type refValidateArena struct {
	slab     []descriptorSet
	in       []referenceState
	out      []referenceState
	inQueue  []bool
	worklist []int
}

var refValidateArenaPool = sync.Pool{}

func acquireRefValidateArena() *refValidateArena {
	if pooled, ok := refValidateArenaPool.Get().(*refValidateArena); ok {
		return pooled
	}
	return &refValidateArena{}
}

func (a *refValidateArena) release() {
	if a == nil {
		return
	}
	a.slab = keepOrDrop(a.slab, maxPooledRefStateSets)
	a.in = keepOrDrop(a.in, maxPooledLowerBlks)
	a.out = keepOrDrop(a.out, maxPooledLowerBlks)
	a.inQueue = keepOrDrop(a.inQueue, maxPooledLowerBlks)
	a.worklist = keepOrDrop(a.worklist, maxPooledLowerBlks)
	refValidateArenaPool.Put(a)
}

var defAssignSlabPool = sync.Pool{}

type stackMapArena struct {
	slab            []slotEntry
	in              []slotFrame
	visited         []bool
	inQueue         []bool
	worklist        []int
	resolvedSlab    []slotEntry
	resolvedLocals  []slotFrame
	resolvedTarget  []int
	resolvedVisited []bool
	resolvedOwned   []bool
	blockEmitsBytes []bool
	targetBlocks    []bool
	handlerBlocks   []bool
}

var stackMapArenaPool = sync.Pool{}

func acquireStackMapArena() *stackMapArena {
	if pooled, ok := stackMapArenaPool.Get().(*stackMapArena); ok {
		return pooled
	}
	return &stackMapArena{}
}

func (a *stackMapArena) release() {
	if a == nil {
		return
	}
	a.slab = keepOrDrop(a.slab, maxPooledStackMapSlots)
	a.in = keepOrDrop(a.in, maxPooledLowerBlks)
	a.visited = keepOrDrop(a.visited, maxPooledLowerBlks)
	a.inQueue = keepOrDrop(a.inQueue, maxPooledLowerBlks)
	a.worklist = keepOrDrop(a.worklist, maxPooledLowerBlks)
	a.resolvedSlab = keepOrDrop(a.resolvedSlab, maxPooledStackMapSlots)
	a.resolvedLocals = keepOrDrop(a.resolvedLocals, maxPooledLowerBlks)
	a.resolvedTarget = keepOrDrop(a.resolvedTarget, maxPooledLowerBlks)
	a.resolvedVisited = keepOrDrop(a.resolvedVisited, maxPooledLowerBlks)
	a.resolvedOwned = keepOrDrop(a.resolvedOwned, maxPooledLowerBlks)
	a.blockEmitsBytes = keepOrDrop(a.blockEmitsBytes, maxPooledLowerBlks)
	a.targetBlocks = keepOrDrop(a.targetBlocks, maxPooledLowerBlks)
	a.handlerBlocks = keepOrDrop(a.handlerBlocks, maxPooledLowerBlks)
	stackMapArenaPool.Put(a)
}
