package lower

import (
	"math"
	"math/bits"
	"slices"
	"sort"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/dex2jar/ir"
)

const maxPooledWebBitWords = 131072

type paramEntry struct {
	reg      uint16
	jvmLocal uint16
	words    int
	lk       classfilebuilder.LocalKind
}

type useWebSpan struct {
	start uint32
	count uint16
}

type useWebEntry struct {
	root int32
	reg  uint16
}

type webPolyKey struct {
	root int
	kind classfilebuilder.LocalKind
}

func categoryMaskBit(kind ir.CategoryKind, alloc uint32, desc string) (narrowBit uint8, isWide bool) {
	switch kind {
	case ir.Int:
		return ir.PolyZeroInt, false
	case ir.Bits32:
		return 0, false
	case ir.Float:
		return ir.PolyZeroFloat, false
	case ir.Reference, ir.Uninitialized:
		return ir.PolyZeroRef, false
	case ir.Null:
		if desc != "" || (alloc != 0 && alloc != ir.PolyZeroAllocation) {
			return ir.PolyZeroRef, false
		}
		return 0, false
	case ir.Long, ir.Double, ir.Bits64:
		return 0, true
	default:
		return 0, false
	}
}

func hasMultipleNarrowBits(mask uint8) bool {
	return mask&(mask-1) != 0
}

type defKindInfo struct {
	reg         uint16
	width       int
	isEntry     bool
	paramLocal  uint16
	instruction int
}

type webSlotTraits struct {
	sameReg       bool
	hasAllocation bool
	refConflict   bool
	commonDefKind ir.CategoryKind
	commonRefDesc string
}

type webShareKey struct {
	reg  uint16
	kind classfilebuilder.LocalKind
	desc string
}

func (w webSlotTraits) reusableKey(reg uint16, width int, hasWide bool, mask uint8) (webShareKey, bool) {
	if !w.sameReg || w.hasAllocation {
		return webShareKey{}, false
	}
	if width == 1 && !hasWide {
		switch mask {
		case ir.PolyZeroRef:
			if w.refConflict || w.commonRefDesc == "" {
				return webShareKey{}, false
			}
			return webShareKey{reg: reg, kind: classfilebuilder.RefLocal, desc: w.commonRefDesc}, true
		case ir.PolyZeroInt:
			return webShareKey{reg: reg, kind: classfilebuilder.IntLocal}, true
		case ir.PolyZeroFloat:
			return webShareKey{reg: reg, kind: classfilebuilder.FloatLocal}, true
		}
	}
	if width == 2 && hasWide && mask == 0 && (w.commonDefKind == ir.Long || w.commonDefKind == ir.Double) {
		return webShareKey{reg: reg, kind: localKind(w.commonDefKind)}, true
	}
	return webShareKey{}, false
}

// Each immutable bitset stores only the span from its first to last word.
// Thus a singleton definition costs one word regardless of its ID.
type defSet struct {
	base  int
	words []uint64
}

func singleDef(id int) defSet {
	return defSet{base: id / 64, words: []uint64{1 << (uint(id) % 64)}}
}

func (s defSet) each(visit func(int)) {
	for i, word := range s.words {
		for word != 0 {
			visit(64*(s.base+i) + bits.TrailingZeros64(word))
			word &= word - 1
		}
	}
}

func unionDefSets(left, right defSet) defSet {
	if len(left.words) == 0 {
		return right
	}
	if len(right.words) == 0 {
		return left
	}
	if defSetsEqual(left, right) {
		return left
	}
	base := min(left.base, right.base)
	end := max(left.base+len(left.words), right.base+len(right.words))
	words := make([]uint64, end-base)
	copy(words[left.base-base:], left.words)
	for i, word := range right.words {
		words[right.base-base+i] |= word
	}
	return defSet{base: base, words: words}
}

func defSetsEqual(left, right defSet) bool {
	return left.base == right.base && slices.Equal(left.words, right.words)
}

// withoutWide kills definitions whose upper word is overwritten.
func (s defSet) withoutWide(wide []uint64) defSet {
	for i, word := range s.words {
		if word&wide[s.base+i] != 0 {
			words := slices.Clone(s.words)
			for j := i; j < len(words); j++ {
				words[j] &^= wide[s.base+j]
			}
			for len(words) != 0 && words[len(words)-1] == 0 {
				words = words[:len(words)-1]
			}
			if len(words) == 0 {
				return defSet{}
			}
			base := s.base
			for words[0] == 0 {
				base++
				words = words[1:]
			}
			return defSet{base: base, words: words}
		}
	}
	return s
}

func (l *methodLowerer) instructionDefWidth(idx int, reg uint16, defs []uint16) int {
	if len(defs) == 2 && defs[0] == reg && defs[1] == reg+1 {
		return 2
	}
	if def, ok := l.method.DefinitionAt(idx); ok && def.Register == int32(reg) {
		return def.Category.Kind.Words()
	}
	return 1
}

// assignHomes splits disjoint DEX register def-use webs into independent JVM
// locals while falling back cleanly to assignHomesLegacy when disabled or on
// pinned/oversized methods.
func (l *methodLowerer) assignHomes() error {

	if !l.assignWebs() {
		return l.assignHomesLegacy()
	}
	return nil
}

func (l *methodLowerer) assignWebs() bool {
	registerCount := int(l.method.Code.RegistersSize)
	if registerCount == 0 || len(l.method.Blocks) == 0 {
		return false
	}
	if len(l.method.Blocks)*registerCount > 200000 {
		return false
	}

	scratch := acquireWebScratch()
	defer scratch.release()
	arena := l.arena

	var widths []int
	var pinned []bool
	var entryDefByReg []int
	var defs []defKindInfo
	var defByInsn []int
	var ufParent []int
	var useSpans []useWebSpan
	var useEntries []useWebEntry
	var webSlots []uint16
	var webAssigned []bool
	var hasLegacyHome []bool
	var webSingleZeroKind []ir.CategoryKind

	if arena != nil {
		arena.registerWidths = allocZeroed(arena.registerWidths, registerCount, 32)
		widths = arena.registerWidths
		arena.webPinned = allocZeroed(arena.webPinned, registerCount, 32)
		pinned = arena.webPinned
		arena.entryDefByReg = allocZeroed(arena.entryDefByReg, registerCount, 32)
		entryDefByReg = arena.entryDefByReg
	} else {
		widths = make([]int, registerCount)
		pinned = make([]bool, registerCount)
		entryDefByReg = make([]int, registerCount)
	}
	for r := range widths {
		widths[r] = 1
	}
	for r, cat := range l.method.RegisterTypes {
		if r < registerCount && cat.Kind.Words() == 2 {
			widths[r] = 2
		}
	}
	if len(l.method.WideRegisters) > 0 {
		for r, wide := range l.method.WideRegisters {
			if wide && r < registerCount {
				widths[r] = 2
			}
		}
	} else if stride := l.method.CategoryStride; stride > 0 {
		for offset, cat := range l.method.Categories {
			if cat.Kind.Words() == 2 {
				if r := offset % stride; r < registerCount {
					widths[r] = 2
				}
			}
		}
	}

	scratch.unreachableTouched = allocZeroed(scratch.unreachableTouched, registerCount, 32)
	unreachableTouched := scratch.unreachableTouched
	var constructors map[int]*ir.Allocation
	if len(l.method.Allocations) > 0 {
		constructors = make(map[int]*ir.Allocation, len(l.method.Allocations))
		for ai := range l.method.Allocations {
			alloc := &l.method.Allocations[ai]
			for _, site := range alloc.Constructors {
				constructors[site] = alloc
			}
		}
	}

	for _, block := range l.method.Blocks {
		if !block.Reachable {
			for _, idx := range block.Instructions {
				uses, defs := l.method.EffectsAt(idx)
				for _, u := range uses {
					if int(u) < registerCount {
						unreachableTouched[u] = true
					}
				}
				for _, d := range defs {
					if int(d) < registerCount {
						unreachableTouched[d] = true
					}
				}
			}
		}
	}

	// Collect definitions: entry parameter pseudo-defs first, then instruction defs.
	for i := range entryDefByReg {
		entryDefByReg[i] = -1
	}
	paramStart := registerCount - int(l.method.Code.InsSize)
	params := allocSliceCap(scratch.params, len(l.method.Proto.Parameters)+1, 16)
	pReg := paramStart
	jvmLocal := 0
	if l.encoded.AccessFlags&dexStatic == 0 {
		if pReg >= 0 && pReg < registerCount {
			params = append(params, paramEntry{reg: uint16(pReg), jvmLocal: uint16(jvmLocal), words: 1, lk: classfilebuilder.RefLocal})
		}
		pReg++
		jvmLocal++
	}
	for _, descriptor := range l.method.Proto.Parameters {
		words := descriptorWords(descriptor)
		pk := classfilebuilder.RefLocal
		if k, err := fieldKind(descriptor); err == nil {
			pk = localKind(k)
		}
		if pReg >= 0 && pReg+words <= registerCount {
			params = append(params, paramEntry{reg: uint16(pReg), jvmLocal: uint16(jvmLocal), words: words, lk: pk})
		}
		pReg += words
		jvmLocal += words
	}
	scratch.params = params

	if arena != nil {
		defs = allocSliceCap(arena.webDefs, len(params)+len(l.method.Instructions), 64)
		arena.defByInsn = allocZeroed(arena.defByInsn, len(l.method.Instructions), 64)
		defByInsn = arena.defByInsn
	} else {
		defs = make([]defKindInfo, 0, len(params)+len(l.method.Instructions))
		defByInsn = make([]int, len(l.method.Instructions))
	}
	for _, p := range params {
		id := len(defs)
		defs = append(defs, defKindInfo{
			reg:         p.reg,
			width:       p.words,
			isEntry:     true,
			paramLocal:  p.jvmLocal,
			instruction: -1,
		})
		entryDefByReg[p.reg] = id
	}

	for i := range defByInsn {
		defByInsn[i] = -1
	}
	for _, block := range l.method.Blocks {
		if !block.Reachable {
			continue
		}
		for _, idx := range block.Instructions {
			if constructors != nil {
				if _, initializes := constructors[idx]; initializes {
					// Initialization changes the verifier type in place. Every
					// alias retains the reaching definition of its own register.
					continue
				}
			}
			_, effDefs := l.method.EffectsAt(idx)
			var r uint16
			var w int
			if len(effDefs) == 0 {
				def, ok := l.method.DefinitionAt(idx)
				if !ok || def.Register < 0 || int(def.Register) >= registerCount {
					continue
				}
				r, w = uint16(def.Register), def.Category.Kind.Words()
			} else {
				r = effDefs[0]
				w = l.instructionDefWidth(idx, r, effDefs)
			}
			id := len(defs)
			defs = append(defs, defKindInfo{reg: r, width: w, instruction: idx})
			defByInsn[idx] = id
		}
	}
	if arena != nil {
		arena.webDefs = defs
	}
	words := (len(defs) + 63) / 64
	if len(defs) > math.MaxUint16 || int64(len(l.method.Instructions))*int64(words) > 200000 {
		return false
	}
	// Group definitions by register so each register's reaching-def set occupies
	// a tiny contiguous slice of a single flat uint64 slab (typically 1 word per
	// register). This eliminates map-of-bitset allocations and GC scan pressure.
	scratch.regDefCounts = allocZeroed(scratch.regDefCounts, registerCount, 32)
	regDefCounts := scratch.regDefCounts
	for _, def := range defs {
		regDefCounts[def.reg]++
	}
	scratch.regDefs = allocZeroed(scratch.regDefs, registerCount, 32)
	regDefs := scratch.regDefs
	scratch.regDefBacking = allocZeroed(scratch.regDefBacking, len(defs), 64)
	regDefBacking := scratch.regDefBacking
	scratch.regOffset = allocZeroed(scratch.regOffset, registerCount+1, 32)
	regOffset := scratch.regOffset
	regCursor := 0
	for r := 0; r < registerCount; r++ {
		c := regDefCounts[r]
		regDefs[r] = regDefBacking[regCursor : regCursor : regCursor+c]
		regCursor += c
		regOffset[r+1] = regOffset[r] + (c+63)/64
	}
	totalWords := regOffset[registerCount]
	scratch.localBit = allocZeroed(scratch.localBit, len(defs), 64)
	localBit := scratch.localBit
	scratch.regWideMask = allocZeroed(scratch.regWideMask, totalWords, 64)
	regWideMask := scratch.regWideMask
	for id, def := range defs {
		r := def.reg
		bit := len(regDefs[r])
		regDefs[r] = append(regDefs[r], id)
		localBit[id] = bit
		if def.width == 2 {
			regWideMask[regOffset[r]+bit/64] |= 1 << (uint(bit) % 64)
		}
	}

	const (
		passAll        uint8 = 0
		passNarrowOnly uint8 = 1
		passKill       uint8 = 2
	)
	setSingleDef := func(buf []uint64, r uint16, d int) {
		start, end := regOffset[r], regOffset[r+1]
		for w := start; w < end; w++ {
			buf[w] = 0
		}
		bit := localBit[d]
		buf[start+bit/64] = 1 << (uint(bit) % 64)
	}
	clearRegBits := func(buf []uint64, r uint16) {
		start, end := regOffset[r], regOffset[r+1]
		for w := start; w < end; w++ {
			buf[w] = 0
		}
	}
	clearWideBits := func(buf []uint64, r uint16) {
		start, end := regOffset[r], regOffset[r+1]
		for w := start; w < end; w++ {
			buf[w] &^= regWideMask[w]
		}
	}
	transferBits := func(idx int, state []uint64) {
		d := defByInsn[idx]
		if d < 0 {
			return
		}
		base := defs[d].reg
		if base > 0 {
			clearWideBits(state, base-1)
		}
		if defs[d].width == 2 && int(base)+1 < registerCount {
			clearRegBits(state, base+1)
		}
		setSingleDef(state, base, d)
	}

	numBlocks := len(l.method.Blocks)
	singleBlockFast := numBlocks == 1 && len(l.method.Blocks[0].Predecessors) == 0 && !l.method.Blocks[0].Handler
	var reachInSlab []uint64
	var st []uint64
	if singleBlockFast {
		needWords := totalWords * 2
		scratch.bitsSlab = allocZeroed(scratch.bitsSlab, needWords, 512)
		reachInSlab = scratch.bitsSlab[:totalWords]
		st = scratch.bitsSlab[totalWords:needWords]
		for _, p := range params {
			if id := entryDefByReg[p.reg]; id >= 0 {
				setSingleDef(reachInSlab, p.reg, id)
			}
		}
	} else {
		// Precompute exact per-block GEN/PASS transfer functions once before the
		// worklist: out[b][r] = blockGen[b][r] | (in[b][r] & passMask(blockPass[b][r])).
		scratch.blockPassSlab = allocZeroed(scratch.blockPassSlab, numBlocks*registerCount, 512)
		blockPassSlab := scratch.blockPassSlab
		slabWords := numBlocks * totalWords
		needWords := slabWords*3 + totalWords*4
		scratch.bitsSlab = allocZeroed(scratch.bitsSlab, needWords, 512)
		bitsSlab := scratch.bitsSlab
		blockGenSlab := bitsSlab[:slabWords]
		reachInSlab = bitsSlab[slabWords : slabWords*2]
		reachOutSlab := bitsSlab[slabWords*2 : slabWords*3]
		entryState := bitsSlab[slabWords*3 : slabWords*3+totalWords]
		merged := bitsSlab[slabWords*3+totalWords : slabWords*3+totalWords*2]
		outBuf := bitsSlab[slabWords*3+totalWords*2 : slabWords*3+totalWords*3]
		st = bitsSlab[slabWords*3+totalWords*3 : needWords]

		for b, block := range l.method.Blocks {
			if !block.Reachable {
				continue
			}
			pass := blockPassSlab[b*registerCount : (b+1)*registerCount]
			gen := blockGenSlab[b*totalWords : (b+1)*totalWords]
			for _, idx := range block.Instructions {
				d := defByInsn[idx]
				if d < 0 {
					continue
				}
				base := defs[d].reg
				if base > 0 {
					if pass[base-1] == passAll {
						pass[base-1] = passNarrowOnly
					}
					clearWideBits(gen, base-1)
				}
				if defs[d].width == 2 && int(base)+1 < registerCount {
					pass[base+1] = passKill
					clearRegBits(gen, base+1)
				}
				pass[base] = passKill
				setSingleDef(gen, base, d)
			}
		}

		// Precompute exact per-handler entry sources (normal predecessors, static
		// local-def GEN from protected blocks, and per-block IN-state PASS masks).
		type handlerProtSource struct {
			block int
			pass  []uint8
		}
		hasHandlers := false
		for _, block := range l.method.Blocks {
			if block.Handler && block.Reachable {
				hasHandlers = true
				break
			}
		}
		var handlerStaticGen [][]uint64
		var handlerNormalPreds [][]int
		var handlerProtSources [][]handlerProtSource
		var protectedHandlersByBlock [][]int
		if hasHandlers {
			handlerStaticGen = make([][]uint64, numBlocks)
			handlerNormalPreds = make([][]int, numBlocks)
			handlerProtSources = make([][]handlerProtSource, numBlocks)
			protectedHandlersByBlock = make([][]int, numBlocks)
			protectedSeen := make([]map[int]bool, numBlocks)
			addHandlerTarget := func(b, h int) {
				if b < 0 || b >= numBlocks || !l.method.Blocks[b].Reachable {
					return
				}
				if protectedSeen[b] == nil {
					protectedSeen[b] = make(map[int]bool)
				}
				if !protectedSeen[b][h] {
					protectedSeen[b][h] = true
					protectedHandlersByBlock[b] = append(protectedHandlersByBlock[b], h)
				}
			}
			tmpPass := make([]uint8, registerCount)
			tmpGen := make([]uint64, totalWords)
			for blockIdx, block := range l.method.Blocks {
				if !block.Handler || !block.Reachable {
					continue
				}
				for _, pred := range block.Predecessors {
					addHandlerTarget(pred, blockIdx)
				}
				if len(block.Protected) == 0 {
					for _, pred := range block.Predecessors {
						if l.method.Blocks[pred].Reachable {
							handlerNormalPreds[blockIdx] = append(handlerNormalPreds[blockIdx], pred)
						}
					}
					continue
				}
				byBlock := make(map[int]map[int]bool)
				var protBlockOrder []int
				for _, insnIdx := range block.Protected {
					b := l.blockOfInstruction(insnIdx)
					if b < 0 || !l.method.Blocks[b].Reachable {
						continue
					}
					addHandlerTarget(b, blockIdx)
					if byBlock[b] == nil {
						byBlock[b] = make(map[int]bool)
						protBlockOrder = append(protBlockOrder, b)
					}
					byBlock[b][insnIdx] = true
				}
				for _, pred := range block.Predecessors {
					if !l.method.Blocks[pred].Reachable {
						continue
					}
					if byBlock[pred] == nil || l.blockHasNormalEdgeTo(pred, blockIdx) {
						handlerNormalPreds[blockIdx] = append(handlerNormalPreds[blockIdx], pred)
					}
				}
				staticGen := make([]uint64, totalWords)
				for _, b := range protBlockOrder {
					wanted := byBlock[b]
					clear(tmpPass)
					clear(tmpGen)
					accumPass := make([]uint8, registerCount)
					for r := range accumPass {
						accumPass[r] = passKill
					}
					hasInContrib := false
					for _, insnIdx := range l.method.Blocks[b].Instructions {
						if wanted[insnIdx] {
							for w := 0; w < totalWords; w++ {
								staticGen[w] |= tmpGen[w]
							}
							for r := 0; r < registerCount; r++ {
								if tmpPass[r] < accumPass[r] {
									accumPass[r] = tmpPass[r]
									hasInContrib = true
								}
							}
						}
						if d := defByInsn[insnIdx]; d >= 0 {
							base := defs[d].reg
							if base > 0 {
								if tmpPass[base-1] == passAll {
									tmpPass[base-1] = passNarrowOnly
								}
								clearWideBits(tmpGen, base-1)
							}
							if defs[d].width == 2 && int(base)+1 < registerCount {
								tmpPass[base+1] = passKill
								clearRegBits(tmpGen, base+1)
							}
							tmpPass[base] = passKill
							setSingleDef(tmpGen, base, d)
						}
					}
					if hasInContrib {
						handlerProtSources[blockIdx] = append(handlerProtSources[blockIdx], handlerProtSource{
							block: b,
							pass:  accumPass,
						})
					}
				}
				handlerStaticGen[blockIdx] = staticGen
			}
		}

		for _, p := range params {
			if id := entryDefByReg[p.reg]; id >= 0 {
				setSingleDef(entryState, p.reg, id)
			}
		}
		copy(reachInSlab[:totalWords], entryState)

		scratch.inQueue = allocZeroed(scratch.inQueue, numBlocks, 32)
		inQueue := scratch.inQueue
		worklist := allocSliceCap(scratch.worklist, numBlocks, 32)
		for i := range l.method.Blocks {
			if l.method.Blocks[i].Reachable {
				inQueue[i] = true
				worklist = append(worklist, i)
			}
		}
		maxSteps := numBlocks*32 + 512
		steps := 0
		for head := 0; head < len(worklist); head++ {
			steps++
			if steps > maxSteps {
				scratch.worklist = worklist
				return false
			}
			b := worklist[head]
			inQueue[b] = false
			if hasHandlers && l.method.Blocks[b].Handler {
				if sg := handlerStaticGen[b]; sg != nil {
					copy(merged, sg)
				} else {
					clear(merged)
				}
				for _, pred := range handlerNormalPreds[b] {
					predOut := reachOutSlab[pred*totalWords : (pred+1)*totalWords]
					for w := 0; w < totalWords; w++ {
						merged[w] |= predOut[w]
					}
				}
				for _, ps := range handlerProtSources[b] {
					srcIn := reachInSlab[ps.block*totalWords : (ps.block+1)*totalWords]
					for r := 0; r < registerCount; r++ {
						p := ps.pass[r]
						if p == passKill {
							continue
						}
						start, end := regOffset[r], regOffset[r+1]
						if p == passAll {
							for w := start; w < end; w++ {
								merged[w] |= srcIn[w]
							}
						} else {
							for w := start; w < end; w++ {
								merged[w] |= srcIn[w] &^ regWideMask[w]
							}
						}
					}
				}
			} else {
				clear(merged)
				for _, pred := range l.method.Blocks[b].Predecessors {
					if l.method.Blocks[pred].Reachable {
						predOut := reachOutSlab[pred*totalWords : (pred+1)*totalWords]
						for w := 0; w < totalWords; w++ {
							merged[w] |= predOut[w]
						}
					}
				}
			}
			if b == 0 {
				for w := 0; w < totalWords; w++ {
					merged[w] |= entryState[w]
				}
			}
			inSlice := reachInSlab[b*totalWords : (b+1)*totalWords]
			inChanged := false
			for w := 0; w < totalWords; w++ {
				if inSlice[w] != merged[w] {
					inSlice[w] = merged[w]
					inChanged = true
				}
			}
			pass := blockPassSlab[b*registerCount : (b+1)*registerCount]
			gen := blockGenSlab[b*totalWords : (b+1)*totalWords]
			for r := 0; r < registerCount; r++ {
				start, end := regOffset[r], regOffset[r+1]
				switch pass[r] {
				case passAll:
					for w := start; w < end; w++ {
						outBuf[w] = inSlice[w]
					}
				case passNarrowOnly:
					for w := start; w < end; w++ {
						outBuf[w] = inSlice[w] &^ regWideMask[w]
					}
				default:
					for w := start; w < end; w++ {
						outBuf[w] = gen[w]
					}
				}
			}
			outSlice := reachOutSlab[b*totalWords : (b+1)*totalWords]
			outChanged := false
			for w := 0; w < totalWords; w++ {
				if outSlice[w] != outBuf[w] {
					outSlice[w] = outBuf[w]
					outChanged = true
				}
			}
			if outChanged {
				for _, succ := range l.method.Blocks[b].Successors {
					if l.method.Blocks[succ].Reachable && !inQueue[succ] {
						inQueue[succ] = true
						worklist = append(worklist, succ)
					}
				}
			}
			if hasHandlers && (inChanged || outChanged) {
				for _, h := range protectedHandlersByBlock[b] {
					if !inQueue[h] {
						inQueue[h] = true
						worklist = append(worklist, h)
					}
				}
			}
		}
		scratch.worklist = worklist
	}

	// Build Union-Find webs across all instruction uses.
	if arena != nil {
		arena.ufParent = allocZeroed(arena.ufParent, len(defs), 64)
		ufParent = arena.ufParent
	} else {
		ufParent = make([]int, len(defs))
	}
	scratch.webWidth = allocZeroed(scratch.webWidth, len(defs), 64)
	webWidth := scratch.webWidth
	scratch.webHasInstDef = allocZeroed(scratch.webHasInstDef, len(defs), 64)
	webHasInstDef := scratch.webHasInstDef
	scratch.webTraits = allocZeroed(scratch.webTraits, len(defs), 64)
	webTraits := scratch.webTraits
	for i, d := range defs {
		ufParent[i] = i
		webWidth[i] = d.width
		webHasInstDef[i] = !d.isEntry
		webTraits[i].sameReg = true
		if !d.isEntry {
			cat := l.definitionCategoryAt(d.instruction, d.reg)
			webTraits[i].commonDefKind = cat.Kind
			webTraits[i].hasAllocation = cat.Kind == ir.Uninitialized
			if cat.Kind == ir.Reference {
				if cat.Descriptor == "" {
					webTraits[i].refConflict = true
				} else {
					webTraits[i].commonRefDesc = cat.Descriptor
				}
			}
		}
	}
	var ufFind func(int) int
	ufFind = func(x int) int {
		for ufParent[x] != x {
			ufParent[x] = ufParent[ufParent[x]]
			x = ufParent[x]
		}
		return x
	}
	ufUnion := func(a, b int) int {
		ra, rb := ufFind(a), ufFind(b)
		if ra == rb {
			return ra
		}
		if ra > rb {
			ra, rb = rb, ra
		}
		ufParent[rb] = ra
		if webWidth[rb] > webWidth[ra] {
			webWidth[ra] = webWidth[rb]
		}
		if webHasInstDef[rb] {
			webHasInstDef[ra] = true
		}
		aTraits, bTraits := &webTraits[ra], &webTraits[rb]
		aTraits.sameReg = aTraits.sameReg && bTraits.sameReg && defs[ra].reg == defs[rb].reg
		aTraits.hasAllocation = aTraits.hasAllocation || bTraits.hasAllocation
		aTraits.refConflict = aTraits.refConflict || bTraits.refConflict
		if aTraits.commonDefKind != bTraits.commonDefKind {
			aTraits.commonDefKind = ir.Unknown
		}
		if bTraits.commonRefDesc != "" {
			if aTraits.commonRefDesc == "" {
				aTraits.commonRefDesc = bTraits.commonRefDesc
			} else if aTraits.commonRefDesc != bTraits.commonRefDesc {
				aTraits.refConflict = true
			}
		}
		return ra
	}

	if arena != nil {
		arena.useSpans = allocZeroed(arena.useSpans, len(l.method.Instructions), 64)
		useSpans = arena.useSpans
		useEntries = allocSliceCap(arena.useEntries, len(l.method.Instructions)*2, 128)
	} else {
		useSpans = make([]useWebSpan, len(l.method.Instructions))
		useEntries = make([]useWebEntry, 0, len(l.method.Instructions)*2)
	}
	lookupLocalUse := func(index int, reg uint16) (int, bool) {
		sp := useSpans[index]
		end := int(sp.start) + int(sp.count)
		for i := end - 1; i >= int(sp.start); i-- {
			if useEntries[i].reg == reg {
				return int(useEntries[i].root), true
			}
		}
		return 0, false
	}
	for blockIdx, block := range l.method.Blocks {
		if !block.Reachable {
			continue
		}
		copy(st, reachInSlab[blockIdx*totalWords:(blockIdx+1)*totalWords])
		for _, idx := range block.Instructions {
			uses, _ := l.method.EffectsAt(idx)
			if alloc, ok := constructors[idx]; ok && alloc.Fused {
				uses = append(uses, alloc.AliasRegisters...)
			}
			spanStart := len(useEntries)
			prevWide := false
			var prevReg uint16
			for _, u := range uses {
				if prevWide && u == prevReg+1 {
					prevWide = false
					continue
				}
				cat := l.method.CategoryAt(idx, u)
				if cat.Kind == ir.WideUpper {
					prevWide = false
					continue
				}
				prevWide = isWideKind(cat.Kind)
				prevReg = u
				if int(u) >= registerCount || pinned[u] {
					continue
				}
				start, end := regOffset[u], regOffset[u+1]
				root := -1
				uDefs := regDefs[u]
				for w := start; w < end; w++ {
					word := st[w]
					if word == 0 {
						continue
					}
					wordBase := (w - start) * 64
					for word != 0 {
						d := uDefs[wordBase+bits.TrailingZeros64(word)]
						if root < 0 {
							root = d
						} else {
							root = ufUnion(root, d)
						}
						word &= word - 1
					}
				}
				if root < 0 {
					pinned[u] = true
					continue
				}
				root = ufFind(root)
				if w := cat.Kind.Words(); w > webWidth[root] {
					webWidth[root] = w
				}
				useEntries = append(useEntries, useWebEntry{root: int32(root), reg: u})
			}
			if n := len(useEntries) - spanStart; n > 0 {
				useSpans[idx] = useWebSpan{start: uint32(spanStart), count: uint16(n)}
			}
			transferBits(idx, st)
		}
	}
	if arena != nil {
		arena.useEntries = useEntries
	}

	// Collect per-web and per-pinned-register concrete kind masks so untyped
	// zero constants stay consistent with their web and mixed-kind webs or
	// pinned registers get separate JVM locals per LocalKind.
	scratch.webKindMask = allocZeroed(scratch.webKindMask, len(defs), 64)
	webKindMask := scratch.webKindMask
	for idx, mask := range l.method.PolyZeroDefinitions {
		def, ok := l.method.DefinitionAt(idx)
		if ok {
			if d := defByInsn[idx]; d >= 0 && defs[d].reg == uint16(def.Register) {
				webKindMask[ufFind(d)] |= mask
			}
		}
	}
	scratch.webHasWide = allocZeroed(scratch.webHasWide, len(defs), 64)
	webHasWide := scratch.webHasWide
	scratch.webHasBits32 = allocZeroed(scratch.webHasBits32, len(defs), 64)
	webHasBits32 := scratch.webHasBits32
	scratch.pinnedNarrowMask = allocZeroed(scratch.pinnedNarrowMask, registerCount, 32)
	pinnedNarrowMask := scratch.pinnedNarrowMask
	scratch.pinnedHasWide = allocZeroed(scratch.pinnedHasWide, registerCount, 32)
	pinnedHasWide := scratch.pinnedHasWide
	scratch.pinnedHasBits32 = allocZeroed(scratch.pinnedHasBits32, registerCount, 32)
	pinnedHasBits32 := scratch.pinnedHasBits32
	for _, p := range params {
		d := entryDefByReg[p.reg]
		if d < 0 {
			continue
		}
		root := ufFind(d)
		switch p.lk {
		case classfilebuilder.IntLocal:
			webKindMask[root] |= ir.PolyZeroInt
		case classfilebuilder.FloatLocal:
			webKindMask[root] |= ir.PolyZeroFloat
		case classfilebuilder.RefLocal:
			webKindMask[root] |= ir.PolyZeroRef
		case classfilebuilder.LongLocal, classfilebuilder.DoubleLocal:
			webHasWide[root] = true
		}
	}
	recordCat := func(pinnedReg int, defIdx int, hasWeb bool, cat ir.Category) {
		if cat.Kind == ir.Bits32 {
			if hasWeb {
				webHasBits32[ufFind(defIdx)] = true
			} else if pinnedReg >= 0 && pinnedReg < registerCount && pinned[pinnedReg] {
				pinnedHasBits32[pinnedReg] = true
			}
			return
		}
		bit, wide := categoryMaskBit(cat.Kind, cat.Allocation, cat.Descriptor)
		if bit == 0 && !wide {
			return
		}
		if hasWeb {
			root := ufFind(defIdx)
			webKindMask[root] |= bit
			if wide {
				webHasWide[root] = true
			}
			return
		}
		if pinnedReg >= 0 && pinnedReg < registerCount && pinned[pinnedReg] {
			pinnedNarrowMask[pinnedReg] |= bit
			if wide {
				pinnedHasWide[pinnedReg] = true
			}
		}
	}
	for _, block := range l.method.Blocks {
		if !block.Reachable {
			continue
		}
		for _, idx := range block.Instructions {
			_, effDefs := l.method.EffectsAt(idx)
			var defReg int = -1
			if len(effDefs) > 0 {
				defReg = int(effDefs[0])
			} else if def, ok := l.method.DefinitionAt(idx); ok && def.Register >= 0 {
				defReg = int(def.Register)
			}
			if defReg >= 0 && defReg < registerCount {
				cat := l.definitionCategoryAt(idx, uint16(defReg))
				if !pinned[defReg] {
					if d := defByInsn[idx]; d >= 0 && defs[d].reg == uint16(defReg) {
						recordCat(-1, d, true, cat)
					}
				} else {
					recordCat(defReg, 0, false, cat)
				}
			}
			uses, _ := l.method.EffectsAt(idx)
			for _, u := range uses {
				if int(u) >= registerCount {
					continue
				}
				cat := l.method.CategoryAt(idx, u)
				if cat.Kind == ir.WideUpper {
					continue
				}
				if !pinned[u] {
					if d, ok := lookupLocalUse(idx, u); ok {
						recordCat(-1, d, true, cat)
					}
				} else {
					recordCat(int(u), 0, false, cat)
				}
			}
		}
	}
	// A non-zero 32-bit constant (ir.Bits32) defaults to IntLocal when neither
	// Int nor Float was proven anywhere in its web. Ensure the web carries
	// PolyZeroInt so any untyped zero (ir.Null) in the same web materializes as
	// iconst_0/istore rather than aconst_null/astore, and any Ref-mixed web gets
	// companion slots.
	for i := range defs {
		root := ufFind(i)
		if root == i && webHasBits32[root] && webKindMask[root]&(ir.PolyZeroInt|ir.PolyZeroFloat) == 0 {
			webKindMask[root] |= ir.PolyZeroInt
		}
	}
	for r := 0; r < registerCount; r++ {
		if pinned[r] && pinnedHasBits32[r] && pinnedNarrowMask[r]&(ir.PolyZeroInt|ir.PolyZeroFloat) == 0 {
			pinnedNarrowMask[r] |= ir.PolyZeroInt
		}
	}

	// Assign JVM slots to webs and fallback homes for pinned/unreachable registers.
	if arena != nil {
		arena.directParamSlots = allocZeroed(arena.directParamSlots, registerCount, 32)
		l.directParamSlots = arena.directParamSlots
		arena.paramPrologueSlot = allocZeroed(arena.paramPrologueSlot, registerCount, 32)
		l.paramPrologueSlot = arena.paramPrologueSlot
		arena.webSlots = allocZeroed(arena.webSlots, len(defs), 64)
		webSlots = arena.webSlots
		arena.webAssigned = allocZeroed(arena.webAssigned, len(defs), 64)
		webAssigned = arena.webAssigned
	} else {
		l.directParamSlots = make([]int, registerCount)
		l.paramPrologueSlot = make([]int, registerCount)
		webSlots = make([]uint16, len(defs))
		webAssigned = make([]bool, len(defs))
	}
	for i := range l.directParamSlots {
		l.directParamSlots[i] = -1
		l.paramPrologueSlot[i] = -1
	}

	scratch.directParamRootKind = allocZeroed(scratch.directParamRootKind, len(defs), 64)
	directParamRootKind := scratch.directParamRootKind
	scratch.directWideParam = allocZeroed(scratch.directWideParam, registerCount, 32)
	directWideParam := scratch.directWideParam
	next := 0

	// First assign parameter entry webs (direct incoming local if it matches the
	// incoming parameter width and does not alias an <init> receiver slot,
	// otherwise prologue copy into a dedicated home >= homeBase).
	for _, p := range params {
		if pinned[p.reg] {
			continue
		}
		d := entryDefByReg[p.reg]
		if d < 0 {
			continue
		}
		root := ufFind(d)
		if webAssigned[root] {
			continue
		}
		isInitThis := l.encoded.AccessFlags&dexStatic == 0 && p.jvmLocal == 0 && l.encoded.Method.Name == "<init>"
		if webWidth[root] == p.words && !(isInitThis && webHasInstDef[root]) && (!unreachableTouched[p.reg] || widths[p.reg] == p.words) && (p.words == 1 || !unreachableTouched[p.reg+1]) {
			webSlots[root] = p.jvmLocal
			webAssigned[root] = true
			l.directParamSlots[p.reg] = int(p.jvmLocal)
			directParamRootKind[root] = uint8(p.lk) + 1
			if p.words == 2 {
				directWideParam[p.reg] = true
			}
		} else {
			if int(l.homeBase)+next+webWidth[root] > math.MaxUint16 {
				return false
			}
			slot := l.homeBase + uint16(next)
			next += webWidth[root]
			webSlots[root] = slot
			webAssigned[root] = true
			l.paramPrologueSlot[p.reg] = int(slot)
		}
	}

	// Reserve allocation and alias homes after ordinary webs, retaining the
	// slot order of methods where an allocation owns its register throughout.
	// Only the web carrying the uninitialized object needs this reservation.
	ordinary := allocSliceCap(scratch.ordinary, len(defs), 64)
	allocations := allocSliceCap(scratch.allocations, 16, 16)
	for i := range defs {
		root := ufFind(i)
		if root != i || pinned[defs[i].reg] || webAssigned[root] {
			continue
		}
		if webTraits[root].hasAllocation {
			allocations = append(allocations, root)
		} else {
			ordinary = append(ordinary, root)
		}
	}
	scratch.ordinary = ordinary
	scratch.allocations = allocations

	// A use joins all reaching definitions of its register. Distinct ordinary
	// webs of the same register can therefore reuse a home of the same JVM kind.
	// Each new home reserves its entire width, including a wide local's upper word.
	var shared map[webShareKey]uint16
	if len(ordinary)+len(allocations) > 1 {
		if scratch.shared == nil {
			scratch.shared = make(map[webShareKey]uint16, 16)
		}
		shared = scratch.shared
	}
	assignRoot := func(root int) bool {
		key, reusable := webTraits[root].reusableKey(defs[root].reg, webWidth[root], webHasWide[root], webKindMask[root])
		var slot uint16
		var found bool
		if reusable && shared != nil {
			slot, found = shared[key]
		}
		if !reusable || !found {
			if int(l.homeBase)+next+webWidth[root] > math.MaxUint16 {
				return false
			}
			slot = l.homeBase + uint16(next)
			next += webWidth[root]
			if reusable && shared != nil {
				shared[key] = slot
			}
		}
		webSlots[root] = slot
		webAssigned[root] = true
		return true
	}
	for _, root := range ordinary {
		if !assignRoot(root) {
			return false
		}
	}
	for _, root := range allocations {
		if !assignRoot(root) {
			return false
		}
	}

	// Allocate companion 1-word slots for webs that mix multiple narrow LocalKinds
	// or combine wide and narrow operations on the same Union-Find root.
	l.webPolySlots = nil
	l.webPolyMask = nil
	for i := range defs {
		root := ufFind(i)
		if root != i || !webAssigned[root] {
			continue
		}
		mask := webKindMask[root]
		if !hasMultipleNarrowBits(mask) && !(webHasWide[root] && mask != 0) {
			continue
		}
		if l.webPolySlots == nil {
			l.webPolySlots = make(map[webPolyKey]uint16)
			l.webPolyMask = make(map[int]uint8)
		}
		l.webPolyMask[root] = mask
		rawKind := directParamRootKind[root]
		hasDirectKind := rawKind != 0
		directKind := classfilebuilder.LocalKind(rawKind - 1)
		reusedBase := false
		if hasDirectKind && !webHasWide[root] {
			for _, entry := range []struct {
				bit  uint8
				kind classfilebuilder.LocalKind
			}{
				{ir.PolyZeroRef, classfilebuilder.RefLocal},
				{ir.PolyZeroInt, classfilebuilder.IntLocal},
				{ir.PolyZeroFloat, classfilebuilder.FloatLocal},
			} {
				if mask&entry.bit != 0 && entry.kind == directKind {
					l.webPolySlots[webPolyKey{root: root, kind: entry.kind}] = webSlots[root]
					reusedBase = true
				}
			}
		}
		first := !reusedBase && !hasDirectKind && !webHasWide[root]
		for _, entry := range []struct {
			bit  uint8
			kind classfilebuilder.LocalKind
		}{
			{ir.PolyZeroRef, classfilebuilder.RefLocal},
			{ir.PolyZeroInt, classfilebuilder.IntLocal},
			{ir.PolyZeroFloat, classfilebuilder.FloatLocal},
		} {
			if mask&entry.bit == 0 {
				continue
			}
			if _, exists := l.webPolySlots[webPolyKey{root: root, kind: entry.kind}]; exists {
				continue
			}
			var slot uint16
			if first {
				slot = webSlots[root]
				first = false
			} else {
				if int(l.homeBase)+next >= math.MaxUint16 {
					return false
				}
				slot = l.homeBase + uint16(next)
				next++
			}
			l.webPolySlots[webPolyKey{root: root, kind: entry.kind}] = slot
		}
	}

	// Check which pinned registers can still be direct read-only parameters,
	// and allocate homeSlots/polySlots for all pinned or unreachable-only registers.
	anyPinnedOrWide := false
	for r := 0; r < registerCount; r++ {
		if pinned[r] || directWideParam[r] {
			anyPinnedOrWide = true
			break
		}
	}
	var writtenPinned []bool
	if anyPinnedOrWide {
		scratch.writtenPinned = allocZeroed(scratch.writtenPinned, registerCount, 32)
		writtenPinned = scratch.writtenPinned
		for idx := range l.method.Instructions {
			_, effDefs := l.method.EffectsAt(idx)
			for _, r := range effDefs {
				if int(r) < registerCount {
					writtenPinned[r] = true
				}
			}
			if def, ok := l.method.DefinitionAt(idx); ok && def.Register >= 0 && int(def.Register) < registerCount {
				writtenPinned[def.Register] = true
			}
		}
		for _, p := range params {
			if !pinned[p.reg] {
				continue
			}
			if widths[p.reg] == p.words && !writtenPinned[p.reg] && (p.words == 1 || (!writtenPinned[p.reg+1] && widths[p.reg+1] == 1)) {
				l.directParamSlots[p.reg] = int(p.jvmLocal)
				if p.words == 2 {
					directWideParam[p.reg] = true
				}
			}
		}
	}

	l.registerWidths = widths
	if arena != nil {
		arena.homeSlots = allocZeroed(arena.homeSlots, registerCount, 32)
		l.homeSlots = arena.homeSlots
		arena.hasLegacyHome = allocZeroed(arena.hasLegacyHome, registerCount, 32)
		hasLegacyHome = arena.hasLegacyHome
	} else {
		l.homeSlots = make([]uint16, registerCount)
		hasLegacyHome = make([]bool, registerCount)
	}
	for r := 0; r < registerCount; r++ {
		if (!pinned[r] && !unreachableTouched[r]) || l.directParamSlots[r] >= 0 {
			continue
		}
		// Keep upper half free when already covered as a genuine 2-word direct
		// wide param that is never independently written or polymorphic-zero.
		if r > 0 && directWideParam[r-1] && !writtenPinned[r] && (r >= len(l.method.PolyZeroRegisters) || l.method.PolyZeroRegisters[r] == 0) {
			continue
		}
		if int(l.homeBase)+next+widths[r] > math.MaxUint16 {
			return false
		}
		l.homeSlots[r] = uint16(next)
		hasLegacyHome[r] = true
		next += widths[r]
	}
	l.polySlots = nil
	for r := 0; r < registerCount; r++ {
		var polyMask uint8
		if pinned[r] && r < len(l.method.PolyZeroRegisters) {
			polyMask = l.method.PolyZeroRegisters[r]
		}
		if pinned[r] && (hasMultipleNarrowBits(pinnedNarrowMask[r]) || (pinnedNarrowMask[r] != 0 && pinnedHasWide[r])) {
			polyMask |= pinnedNarrowMask[r]
		}
		if polyMask == 0 || l.directParamSlots[r] >= 0 {
			continue
		}
		if !hasLegacyHome[r] {
			if int(l.homeBase)+next+widths[r] > math.MaxUint16 {
				return false
			}
			l.homeSlots[r] = uint16(next)
			hasLegacyHome[r] = true
			next += widths[r]
		}
		if l.polySlots == nil {
			l.polySlots = make(map[polySlotKey]uint16)
		}
		first := widths[r] == 1 && !pinnedHasWide[r]
		for _, entry := range []struct {
			bit  uint8
			kind classfilebuilder.LocalKind
		}{
			{ir.PolyZeroRef, classfilebuilder.RefLocal},
			{ir.PolyZeroInt, classfilebuilder.IntLocal},
			{ir.PolyZeroFloat, classfilebuilder.FloatLocal},
		} {
			if polyMask&entry.bit == 0 {
				continue
			}
			var slot uint16
			if first {
				slot = l.home(uint16(r))
				first = false
			} else {
				if int(l.homeBase)+next >= math.MaxUint16 {
					return false
				}
				slot = l.homeBase + uint16(next)
				next++
			}
			l.polySlots[polySlotKey{reg: uint16(r), kind: entry.kind}] = slot
		}
	}
	if int(l.homeBase)+next > math.MaxUint16 {
		return false
	}

	// Record resolved single narrow kinds for webs and pinned registers whose
	// only concrete uses/defs are Int or Float (and never Wide/Ref/PolyZero),
	// plus resolve untyped zero instructions (const/4..const #0).
	l.webZeroKind = nil
	l.webSingleZeroKind = nil
	l.pinnedZeroKind = nil
	for i := range defs {
		root := ufFind(i)
		if root != i || !webAssigned[root] || webHasWide[root] {
			continue
		}
		if webKindMask[root] == ir.PolyZeroInt || webKindMask[root] == ir.PolyZeroFloat {
			if webSingleZeroKind == nil {
				if arena != nil {
					arena.webSingleZeroKind = allocZeroed(arena.webSingleZeroKind, len(defs), 64)
					webSingleZeroKind = arena.webSingleZeroKind
				} else {
					webSingleZeroKind = make([]ir.CategoryKind, len(defs))
				}
			}
			k := ir.Int
			if webKindMask[root] == ir.PolyZeroFloat {
				k = ir.Float
			}
			webSingleZeroKind[root] = k
		}
	}
	l.webSingleZeroKind = webSingleZeroKind
	for r := 0; r < registerCount; r++ {
		if !pinned[r] || pinnedHasWide[r] {
			continue
		}
		if r < len(l.method.PolyZeroRegisters) && l.method.PolyZeroRegisters[r] != 0 {
			continue
		}
		if pinnedNarrowMask[r] == ir.PolyZeroInt || pinnedNarrowMask[r] == ir.PolyZeroFloat {
			if l.pinnedZeroKind == nil {
				l.pinnedZeroKind = make(map[uint16]ir.CategoryKind)
			}
			k := ir.Int
			if pinnedNarrowMask[r] == ir.PolyZeroFloat {
				k = ir.Float
			}
			l.pinnedZeroKind[uint16(r)] = k
		}
	}
	for _, block := range l.method.Blocks {
		if !block.Reachable {
			continue
		}
		for _, idx := range block.Instructions {
			insn := &l.method.Instructions[idx]
			if insn.Opcode < 0x12 || insn.Opcode > 0x15 || len(insn.Regs) == 0 {
				continue
			}
			r := insn.Regs[0]
			if int(r) >= registerCount {
				continue
			}
			defCat := l.definitionCategoryAt(idx, r)
			isUntypedZero := insn.Literal == 0 && defCat.Kind == ir.Null && defCat.Allocation == 0
			isBits32 := defCat.Kind == ir.Bits32
			if !isUntypedZero && !isBits32 {
				continue
			}
			var k ir.CategoryKind
			if !pinned[r] {
				if d := defByInsn[idx]; d >= 0 && defs[d].reg == r {
					if root := ufFind(d); root < len(l.webSingleZeroKind) {
						k = l.webSingleZeroKind[root]
					}
				}
			} else {
				k = l.pinnedZeroKind[r]
			}
			if isBits32 && k != ir.Int && k != ir.Float {
				continue
			}
			if k != ir.Unknown {
				if l.webZeroKind == nil {
					l.webZeroKind = make(map[int]ir.CategoryKind)
				}
				l.webZeroKind[idx] = k
			}
		}
	}

	// Build sorted offset -> block instructions lookup for emitDebug resolution.
	l.webSplitting = true
	l.webPinned = pinned
	l.hasLegacyHome = hasLegacyHome
	l.webDefs = defs
	l.ufParent = ufParent
	l.webSlots = webSlots
	l.webAssigned = webAssigned
	l.defByInsn = defByInsn
	l.useSpans = useSpans
	l.useEntries = useEntries
	l.entryDefByReg = entryDefByReg
	l.homeLimit = uint16(next)
	return true
}

func (l *methodLowerer) lookupInstDef(index int, register uint16) (int, bool) {
	if index >= 0 && index < len(l.defByInsn) {
		if d := l.defByInsn[index]; d >= 0 && l.webDefs[d].reg == register {
			return d, true
		}
	}
	return 0, false
}

func (l *methodLowerer) lookupUseWeb(index int, register uint16) (int, bool) {
	if index >= 0 && index < len(l.useSpans) {
		sp := l.useSpans[index]
		end := int(sp.start) + int(sp.count)
		for i := end - 1; i >= int(sp.start); i-- {
			if l.useEntries[i].reg == register {
				return int(l.useEntries[i].root), true
			}
		}
	}
	return 0, false
}

func (l *methodLowerer) ufFindRoot(x int) int {
	for l.ufParent[x] != x {
		l.ufParent[x] = l.ufParent[l.ufParent[x]]
		x = l.ufParent[x]
	}
	return x
}

func (l *methodLowerer) loadSlotAt(index int, register uint16, kind classfilebuilder.LocalKind) uint16 {
	if l.webSplitting && int(register) < len(l.webPinned) && !l.webPinned[register] {
		if d, ok := l.lookupUseWeb(index, register); ok {
			root := l.ufFindRoot(d)
			if kind != classfilebuilder.LongLocal && kind != classfilebuilder.DoubleLocal {
				if slot, exists := l.webPolySlots[webPolyKey{root: root, kind: kind}]; exists {
					return slot
				}
			}
			if l.webAssigned[root] {
				return l.webSlots[root]
			}
		}
	}
	return l.slotFor(register, kind)
}

func (l *methodLowerer) storeSlotAt(index int, register uint16, kind classfilebuilder.LocalKind) uint16 {
	if l.webSplitting && int(register) < len(l.webPinned) && !l.webPinned[register] {
		if d, ok := l.lookupInstDef(index, register); ok {
			root := l.ufFindRoot(d)
			if kind != classfilebuilder.LongLocal && kind != classfilebuilder.DoubleLocal {
				if slot, exists := l.webPolySlots[webPolyKey{root: root, kind: kind}]; exists {
					return slot
				}
			}
			if l.webAssigned[root] {
				return l.webSlots[root]
			}
		}
	}
	return l.slotFor(register, kind)
}

// debugWebSlot locates a concrete JVM local slot for DEX debug local range [start, end).
// Returns (slot, true) if an exact active web or pinned home owns the local.
func (l *methodLowerer) debugWebSlot(register uint16, start, end uint32, kind ir.CategoryKind) (uint16, bool) {
	if !l.webSplitting {
		return l.slotFor(register, localKind(kind)), true
	}
	if int(register) >= len(l.webPinned) {
		return 0, false
	}
	if l.webPinned[register] {
		if l.directParamSlots[register] >= 0 || (int(register) < len(l.hasLegacyHome) && l.hasLegacyHome[register]) {
			return l.slotFor(register, localKind(kind)), true
		}
		return 0, false
	}
	// Check defs and uses by instruction offset, including defs immediately preceding the debug
	// local's start.
	insns := l.method.Instructions
	firstIdx := sort.Search(len(insns), func(i int) bool {
		return insns[i].End() >= start
	})
	for i := firstIdx; i < len(insns) && insns[i].Offset < end; i++ {
		if insns[i].End() == start || (insns[i].Offset >= start && insns[i].Offset < end) {
			if d, ok := l.lookupInstDef(i, register); ok {
				root := l.ufFindRoot(d)
				if l.webAssigned[root] {
					return l.webSlots[root], true
				}
			}
		}
		if insns[i].Offset >= start && insns[i].Offset < end {
			if d, ok := l.lookupUseWeb(i, register); ok {
				root := l.ufFindRoot(d)
				if l.webAssigned[root] {
					return l.webSlots[root], true
				}
			}
		}
	}
	if start == 0 {
		if d := l.entryDefByReg[register]; d >= 0 {
			root := l.ufFindRoot(d)
			if l.webAssigned[root] {
				return l.webSlots[root], true
			}
		}
	}
	return 0, false
}

func (l *methodLowerer) blockHasNormalEdgeTo(pred, target int) bool {
	insns := l.method.Blocks[pred].Instructions
	if len(insns) == 0 {
		return false
	}
	last := l.method.Instructions[insns[len(insns)-1]]
	targetStart := l.method.Blocks[target].Start
	switch {
	case last.Opcode >= 0x28 && last.Opcode <= 0x2a:
		return last.Target >= 0 && uint32(last.Target) == targetStart
	case last.Opcode >= 0x32 && last.Opcode <= 0x3d:
		if last.Target >= 0 && uint32(last.Target) == targetStart {
			return true
		}
		return pred+1 == target
	case last.Opcode == 0x2b || last.Opcode == 0x2c:
		for _, caseTarget := range last.Targets {
			if caseTarget >= 0 && uint32(caseTarget) == targetStart {
				return true
			}
		}
		return pred+1 == target
	case last.Opcode >= 0x0e && last.Opcode <= 0x11 || last.Opcode == 0x27:
		return false
	default:
		return pred+1 == target
	}
}
