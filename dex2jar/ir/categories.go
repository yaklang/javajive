package ir

import (
	"fmt"
	"math/bits"

	"github.com/yaklang/javajive/dex2jar/model"
)

// Definition is the category one instruction writes into one register.
type Definition struct {
	Register int32 // -1 when the instruction defines nothing
	Category Category
}

// EffectsAt reports the registers an instruction reads and writes. Allocation
// effects are semantic: new-instance defines its receiver and the constructor
// call consumes the receiver plus its arguments, regardless of how lowering
// later emits them.
func (m *Method) EffectsAt(index int) (uses, defs []uint16) {
	if m == nil || index < 0 || index >= len(m.Instructions) {
		return nil, nil
	}
	instruction := m.Instructions[index]
	if m.allocationNew[index] {
		return nil, []uint16{instruction.Regs[0]}
	}
	if m.allocationCtor[index] {
		return append([]uint16(nil), instruction.Regs...), nil
	}
	return instructionEffects(instruction)
}

// InstructionEffects returns the read and written registers of one decoded instruction.
func InstructionEffects(instruction Instruction) (uses, defs []uint16) {
	return instructionEffects(instruction)
}

// instructionEffects is the per-opcode use/define table shared by liveness,
// definite-assignment and category analysis. A category-2 definition also
// defines the following register, which is how the pair stays assigned.
func instructionEffects(instruction Instruction) (uses, defs []uint16) {
	registers := instruction.Regs
	switch {
	case instruction.Opcode == 0x00 || instruction.Opcode == 0x0e || instruction.Opcode >= 0x28 && instruction.Opcode <= 0x2a:
		return nil, nil
	case instruction.Opcode >= 0x01 && instruction.Opcode <= 0x09:
		uses, defs = []uint16{registers[1]}, []uint16{registers[0]}
	case instruction.Opcode >= 0x0a && instruction.Opcode <= 0x0d:
		// move-result and move-exception store an already-produced value.
		defs = []uint16{registers[0]}
	case instruction.Opcode == 0x0f || instruction.Opcode == 0x10 || instruction.Opcode == 0x11:
		uses = []uint16{registers[0]}
	case instruction.Opcode == 0x1d || instruction.Opcode == 0x1e || instruction.Opcode == 0x27:
		uses = []uint16{registers[0]}
	case instruction.Opcode >= 0x12 && instruction.Opcode <= 0x1c || instruction.Opcode == 0x22:
		defs = []uint16{registers[0]}
	case instruction.Opcode == 0x1f:
		uses, defs = []uint16{registers[0]}, []uint16{registers[0]}
	case instruction.Opcode == 0x20 || instruction.Opcode == 0x21 || instruction.Opcode == 0x23:
		uses, defs = []uint16{registers[1]}, []uint16{registers[0]}
	case instruction.Opcode == 0x24 || instruction.Opcode == 0x25:
		uses = append([]uint16(nil), registers...)
	case instruction.Opcode == 0x26:
		uses = []uint16{registers[0]}
	case instruction.Opcode == 0x2b || instruction.Opcode == 0x2c:
		uses = []uint16{registers[0]}
	case instruction.Opcode >= 0x2d && instruction.Opcode <= 0x31:
		uses, defs = []uint16{registers[1], registers[2]}, []uint16{registers[0]}
	case instruction.Opcode >= 0x32 && instruction.Opcode <= 0x37:
		uses = append([]uint16(nil), registers...)
	case instruction.Opcode >= 0x38 && instruction.Opcode <= 0x3d:
		uses = []uint16{registers[0]}
	case instruction.Opcode >= 0x44 && instruction.Opcode <= 0x4a:
		uses, defs = []uint16{registers[1], registers[2]}, []uint16{registers[0]}
	case instruction.Opcode >= 0x4b && instruction.Opcode <= 0x51:
		uses = []uint16{registers[0], registers[1], registers[2]}
	case instruction.Opcode >= 0x52 && instruction.Opcode <= 0x58:
		uses, defs = []uint16{registers[1]}, []uint16{registers[0]}
	case instruction.Opcode >= 0x59 && instruction.Opcode <= 0x5f:
		uses = []uint16{registers[0], registers[1]}
	case instruction.Opcode >= 0x60 && instruction.Opcode <= 0x66:
		defs = []uint16{registers[0]}
	case instruction.Opcode >= 0x67 && instruction.Opcode <= 0x6d:
		uses = []uint16{registers[0]}
	case isInvoke(instruction.Opcode) || instruction.Opcode >= 0xfa && instruction.Opcode <= 0xfd:
		uses = append([]uint16(nil), registers...)
	case instruction.Opcode == 0xfe || instruction.Opcode == 0xff:
		defs = []uint16{registers[0]}
	case instruction.Opcode >= 0x7b && instruction.Opcode <= 0x8f:
		uses, defs = []uint16{registers[1]}, []uint16{registers[0]}
	case instruction.Opcode >= 0x90 && instruction.Opcode <= 0xaf:
		uses, defs = []uint16{registers[1], registers[2]}, []uint16{registers[0]}
	case instruction.Opcode >= 0xb0 && instruction.Opcode <= 0xcf:
		uses, defs = []uint16{registers[0], registers[1]}, []uint16{registers[0]}
	case instruction.Opcode >= 0xd0 && instruction.Opcode <= 0xe2:
		uses, defs = []uint16{registers[1]}, []uint16{registers[0]}
	default:
		return append([]uint16(nil), registers...), nil
	}
	if wideDefinitionOpcode(instruction.Opcode) && len(defs) == 1 {
		defs = append(defs, defs[0]+1)
	}
	return uses, defs
}

// wideDefinitionOpcode reports whether the destination of an opcode is a
// category-2 value that occupies the following register too.
func wideDefinitionOpcode(opcode byte) bool {
	switch {
	case opcode >= 0x04 && opcode <= 0x06, opcode == 0x0b, opcode >= 0x16 && opcode <= 0x19:
		return true
	case opcode == 0x45, opcode == 0x53, opcode == 0x61:
		return true
	case opcode == 0x7d || opcode == 0x7e || opcode == 0x80:
		return true
	case opcode == 0x81 || opcode == 0x83 || opcode == 0x86 || opcode == 0x88 || opcode == 0x89 || opcode == 0x8b:
		return true
	case opcode >= 0x9b && opcode <= 0xa5 || opcode >= 0xab && opcode <= 0xaf:
		return true
	case opcode >= 0xbb && opcode <= 0xc5 || opcode >= 0xcb && opcode <= 0xcf:
		return true
	default:
		return false
	}
}

// CategoryAt returns the value category of register immediately before the
// indexed instruction executes. A zero Category means "not yet known".
func (m *Method) CategoryAt(index int, register uint16) Category {
	if m == nil || m.CategoryStride <= 0 || index < 0 || index >= len(m.Instructions) {
		return Category{}
	}
	if int(register) >= m.CategoryStride {
		return Category{}
	}
	offset := index*m.CategoryStride + int(register)
	if offset < 0 || offset >= len(m.Categories) {
		return Category{}
	}
	return m.Categories[offset]
}

// DefinitionAt returns the category instruction index writes, if any.
func (m *Method) DefinitionAt(index int) (Definition, bool) {
	if m == nil || index < 0 || index >= len(m.Definitions) {
		return Definition{}, false
	}
	definition := m.Definitions[index]
	if definition.Register < 0 {
		return Definition{}, false
	}
	return definition, true
}

// demand is one concrete category an instruction requires of an operand. It is
// recorded while walking a block and consumed by the backward refinement pass.
type demand struct {
	register uint16
	category Category
}

// blockRun is the local result of walking one basic block during fixpoint.
type blockRun struct {
	states [][]Category
	exit   []Category
}

type walkScratch struct {
	usesBuf    []demand
	defsBuf    []defBinding
	stateBuf   []Category
	untypedPos []int
	touched    []uint16
}

func newWalkScratch(registerCount int) *walkScratch {
	untyped := make([]int, registerCount)
	for i := range untyped {
		untyped[i] = -1
	}
	return &walkScratch{
		usesBuf:    make([]demand, 0, 8),
		defsBuf:    make([]defBinding, 0, 4),
		stateBuf:   make([]Category, registerCount),
		untypedPos: untyped,
		touched:    make([]uint16, 0, 8),
	}
}

func (s *walkScratch) resetUntyped() {
	for _, r := range s.touched {
		s.untypedPos[r] = -1
	}
	s.touched = s.touched[:0]
}

func (s *walkScratch) setUntyped(r uint16, pos int) {
	if s.untypedPos[r] < 0 {
		s.touched = append(s.touched, r)
	}
	s.untypedPos[r] = pos
}

// walkBlock applies the instruction category constraints in program order.
// Definitions replace the previous lifetime of a register; uses must agree with
// the category already established for that register. When materialize is true,
// per-instruction states, definitions, and demands are written directly into
// method to avoid duplicating the full category table.
func walkBlock(method *Method, file *model.File, allocations []Allocation, blockIndex int, entryState []Category, final bool, needStates bool, materialize bool, scratch *walkScratch) (*blockRun, error) {
	block := method.Blocks[blockIndex]
	stride := len(entryState)
	var run *blockRun
	var stateSlab []Category
	var state []Category
	if materialize {
		state = scratch.stateBuf[:stride]
		copy(state, entryState)
	} else {
		run = &blockRun{}
		if needStates {
			run.states = make([][]Category, len(block.Instructions))
			stateSlab = make([]Category, len(block.Instructions)*stride)
		}
		state = append([]Category(nil), entryState...)
	}
	// A constant has no intrinsic type; it adopts the type of its first use.
	// Track where the current untyped lifetime started so the definition and
	// every intermediate state can be refined retroactively.
	trackUntyped := needStates || materialize
	if trackUntyped {
		scratch.resetUntyped()
	}
	wideHigh := func(register uint16, instruction *Instruction) error {
		if int(register)+1 >= len(state) {
			return diagnostic(method.Context, instruction, "", fmt.Errorf("wide value in v%d requires register v%d", register, register+1))
		}
		state[register+1] = Category{Kind: WideUpper}
		if trackUntyped {
			scratch.untypedPos[register+1] = -1
		}
		return nil
	}
	for position, instructionIndex := range block.Instructions {
		if materialize {
			copy(method.Categories[instructionIndex*stride:(instructionIndex+1)*stride], state)
		} else if needStates {
			row := stateSlab[position*stride : (position+1)*stride]
			copy(row, state)
			run.states[position] = row
		}
		instruction := &method.Instructions[instructionIndex]
		uses, defs, err := instructionConstraints(method, file, instructionIndex, state, allocations, final, scratch.usesBuf, scratch.defsBuf)
		if err != nil {
			return nil, diagnostic(method.Context, instruction, "", err)
		}
		scratch.usesBuf = uses
		scratch.defsBuf = defs
		var record []demand
		if materialize && final && len(uses) > 0 {
			record = make([]demand, 0, len(uses))
		}
		// Operand requirements first: they constrain the values read at this
		// point, including a destination register that is also an operand.
		for _, item := range uses {
			register, category := item.register, item.category
			if category.Kind == Unknown {
				continue
			}
			if materialize && final {
				record = append(record, item)
			}
			// A reference use does not define the register. Preserve the
			// descriptor from its definitions and wait for unresolved loop edges.
			if category.Kind == Reference && (state[register].Kind == Reference || state[register].Kind == Unknown) {
				continue
			}
			merged, _, err := mergeCategory(state[register], category)
			if err != nil {
				if !final {
					// A conflicting use during the fixpoint usually means a
					// predecessor entry is still unresolved. Drop the stale value
					// and let the final walk judge the converged state.
					state[register] = Category{}
					if trackUntyped {
						scratch.untypedPos[register] = -1
					}
					continue
				}
				return nil, diagnostic(method.Context, instruction, "", fmt.Errorf("v%d: %w", register, err))
			}
			if state[register].Kind == Null || (state[register].Kind == Reference && state[register].Descriptor == "") {
				// Keep zero/null constants and untyped-descriptor reference values open
				// across use constraints so refineConstants stays accurate and a non-array
				// null use does not stamp a concrete descriptor before an array/ref join.
				continue
			}
			if trackUntyped && state[register].Kind.isUntyped() && merged.Kind != state[register].Kind {
				if start := scratch.untypedPos[register]; start >= 0 && start < position {
					if materialize {
						for index := start + 1; index <= position; index++ {
							method.Categories[block.Instructions[index]*stride+int(register)] = merged
						}
						method.Definitions[block.Instructions[start]].Category = merged
					} else {
						for index := start + 1; index <= position; index++ {
							run.states[index][register] = merged
						}
					}
					scratch.untypedPos[register] = -1
				}
			}
			state[register] = merged
			if merged.Kind.Words() == 2 {
				if err := wideHigh(register, instruction); err != nil {
					return nil, err
				}
			}
		}
		if materialize && final {
			method.demands[instructionIndex] = record
		}
		definition := Definition{Register: -1}
		for _, def := range defs {
			register, category := def.register, def.category
			if category.Kind == Unknown {
				// The instruction redefined the register but the analysis cannot
				// type the new value yet (for example a move from an unresolved
				// source). The previous lifetime no longer describes it, so clear
				// it instead of keeping a stale category.
				state[register] = Category{}
				if trackUntyped {
					scratch.untypedPos[register] = -1
				}
				continue
			}
			// Redefining a wide register narrowly retires the pair, so a stale
			// high-half marker must not survive into later joins.
			if previous := state[register]; previous.Kind.Words() == 2 && category.Kind.Words() == 1 {
				if int(register)+1 < len(state) && state[register+1].Kind == WideUpper {
					state[register+1] = Category{}
				}
			}
			state[register] = category
			definition = Definition{Register: int32(register), Category: category}
			if trackUntyped {
				if category.Kind.isUntyped() {
					scratch.setUntyped(register, position)
				} else {
					scratch.untypedPos[register] = -1
				}
			}
			if category.Kind.Words() == 2 {
				if err := wideHigh(register, instruction); err != nil {
					return nil, err
				}
			}
		}
		if materialize {
			method.Definitions[instructionIndex] = definition
		}
	}
	if materialize {
		return nil, nil
	}
	run.exit = state
	return run, nil
}

// analyzeCategories computes the value category of every register at every
// instruction. Unlike one category per register, this follows register lifetime
// reuse: a DEX register may hold an int in one part of a method and a reference
// in another, exactly like a JVM local.
func analyzeCategories(method *Method, file *model.File, allocations []Allocation) ([]Category, error) {
	registerCount := int(method.Code.RegistersSize)
	entry := make([]Category, registerCount)
	parameter := int(method.Code.RegistersSize - method.Code.InsSize)
	if method.AccessFlags&dexAccessStatic == 0 {
		if parameter < registerCount {
			entry[parameter] = Category{Kind: Reference, Descriptor: method.Context.Class}
		}
		parameter++
	}
	for _, descriptor := range method.Proto.Parameters {
		if parameter >= registerCount {
			break
		}
		kind, _ := DescriptorCategory(descriptor)
		entry[parameter] = Category{Kind: kind, Descriptor: descriptor}
		words := kind.Words()
		// A category-2 parameter occupies its register and the next one.
		if words == 2 && parameter+1 < registerCount {
			entry[parameter+1] = Category{Kind: WideUpper}
		}
		parameter += words
	}

	// usedBeforeDef drives use-site verification; the live sets decide which
	// categories must flow across block boundaries. A register that is live-in
	// but neither used nor defined in a block still has to carry its category to
	// the successors, otherwise the value would arrive untyped.
	numBlocks := len(method.Blocks)
	words := (registerCount + 63) / 64
	usedBeforeDef := make([]uint64, numBlocks*words)
	definedIn := make([]uint64, numBlocks*words)
	firstDefPos := make([]int32, numBlocks*registerCount)
	for i := range firstDefPos {
		firstDefPos[i] = -1
	}
	for blockIndex, block := range method.Blocks {
		bitBase := blockIndex * words
		defBase := blockIndex * registerCount
		for pos, instructionIndex := range block.Instructions {
			uses, defs := method.EffectsAt(instructionIndex)
			for _, register := range uses {
				if int(register) < registerCount {
					w, mask := int(register)/64, uint64(1)<<(uint(register)%64)
					if definedIn[bitBase+w]&mask == 0 {
						usedBeforeDef[bitBase+w] |= mask
					}
				}
			}
			for _, register := range defs {
				if int(register) < registerCount {
					w, mask := int(register)/64, uint64(1)<<(uint(register)%64)
					if definedIn[bitBase+w]&mask == 0 {
						definedIn[bitBase+w] |= mask
						firstDefPos[defBase+int(register)] = int32(pos)
					}
				}
			}
		}
	}
	// A throwing instruction exposes the register file to its handler, so every
	// register the handler needs before being killed locally is live at entry
	// of the protected block. A prior intra-block definition (firstDef < throwPos)
	// supplies the pre-state seen by protectedStates without pulling from block entry.
	blockOfInstruction := make([]int, len(method.Instructions))
	posInBlock := make([]int, len(method.Instructions))
	for blockIndex := range method.Blocks {
		for pos, instructionIndex := range method.Blocks[blockIndex].Instructions {
			blockOfInstruction[instructionIndex] = blockIndex
			posInBlock[instructionIndex] = pos
		}
	}
	liveIn := make([]uint64, numBlocks*words)
	computeLivenessBits(method, usedBeforeDef, definedIn, liveIn, words)
	for pass := 0; pass <= numBlocks+1; pass++ {
		changed := false
		for handlerIndex := range method.Blocks {
			if !method.Blocks[handlerIndex].Handler {
				continue
			}
			hBase := handlerIndex * words
			for _, instructionIndex := range method.Blocks[handlerIndex].Protected {
				blockIndex := blockOfInstruction[instructionIndex]
				throwPos := int32(posInBlock[instructionIndex])
				bBitBase := blockIndex * words
				bDefBase := blockIndex * registerCount
				for w := 0; w < words; w++ {
					need := (liveIn[hBase+w] | usedBeforeDef[hBase+w]) &^ usedBeforeDef[bBitBase+w]
					for need != 0 {
						bit := bits.TrailingZeros64(need)
						need &= need - 1
						reg := w*64 + bit
						fd := firstDefPos[bDefBase+reg]
						if fd < 0 || throwPos <= fd {
							usedBeforeDef[bBitBase+w] |= uint64(1) << uint(bit)
							changed = true
						}
					}
				}
			}
		}
		if !changed {
			break
		}
		computeLivenessBits(method, usedBeforeDef, definedIn, liveIn, words)
	}
	// propagatedRegs holds the sorted registers whose category must be merged at
	// each block join: everything read before a local definition plus everything
	// that stays live across the block without being redefined.
	propagatedRegs := make([][]uint16, numBlocks)
	for blockIndex := 0; blockIndex < numBlocks; blockIndex++ {
		base := blockIndex * words
		var regs []uint16
		for w := 0; w < words; w++ {
			mask := usedBeforeDef[base+w] | (liveIn[base+w] &^ definedIn[base+w])
			for mask != 0 {
				bit := bits.TrailingZeros64(mask)
				mask &= mask - 1
				regs = append(regs, uint16(w*64+bit))
			}
		}
		propagatedRegs[blockIndex] = regs
	}

	scratch := newWalkScratch(registerCount)
	// Constants are raw bit patterns, so a const instruction only knows its
	// width; the backward refinement pass resolves its interpretation and the
	// forward solution is recomputed until no constant changes kind.
	for pass := 0; pass <= len(method.Instructions)+2; pass++ {
		if _, err := solveCategories(method, file, allocations, entry, registerCount, propagatedRegs, scratch); err != nil {
			return nil, err
		}
		changed, err := refineConstants(method, file)
		if err != nil {
			return nil, err
		}
		if !changed {
			return entry, nil
		}
	}
	return nil, diagnostic(method.Context, nil, "categories", fmt.Errorf("constant category inference did not converge"))
}

// solveCategories runs the forward category fixpoint and materializes the
// per-instruction states, definitions and operand demands.
func solveCategories(method *Method, file *model.File, allocations []Allocation, entry []Category, registerCount int, propagatedRegs [][]uint16, scratch *walkScratch) ([][]Category, error) {
	numBlocks := len(method.Blocks)
	protected := make([]map[int]bool, numBlocks)
	blockNeedsStates := make([]bool, numBlocks)
	for index := range method.Blocks {
		if len(method.Blocks[index].Protected) == 0 {
			continue
		}
		set := make(map[int]bool, len(method.Blocks[index].Protected))
		for _, instructionIndex := range method.Blocks[index].Protected {
			set[instructionIndex] = true
		}
		protected[index] = set
		for _, pred := range method.Blocks[index].Predecessors {
			if pred >= 0 && pred < numBlocks {
				blockNeedsStates[pred] = true
			}
		}
	}
	entries := make([][]Category, numBlocks)
	entrySlab := make([]Category, numBlocks*registerCount)
	for index := range entries {
		entries[index] = entrySlab[index*registerCount : (index+1)*registerCount]
	}
	if numBlocks > 0 {
		copy(entries[0], entry)
	}

	// Cache walkBlock results per predecessor so each block is re-walked only
	// when its entry state actually changes, and drive convergence via a dirty
	// worklist instead of sweeping all blocks on every pass.
	blockRuns := make([]*blockRun, numBlocks)
	blockRunValid := make([]bool, numBlocks)
	getBlockRun := func(p int) (*blockRun, error) {
		if blockRunValid[p] {
			return blockRuns[p], nil
		}
		run, err := walkBlock(method, file, allocations, p, entries[p], false, blockNeedsStates[p], false, scratch)
		if err != nil {
			return nil, err
		}
		blockRuns[p] = run
		blockRunValid[p] = true
		return run, nil
	}

	blockJoinErr := make([]error, numBlocks)
	inQueue := make([]bool, numBlocks)
	worklist := make([]int, 0, numBlocks)
	for i := 1; i < numBlocks; i++ {
		inQueue[i] = true
		worklist = append(worklist, i)
	}
	next := make([]Category, registerCount)
	type predecessorRun struct {
		index     int
		run       *blockRun
		exception []Category
	}
	var runs []predecessorRun
	maxSteps := (numBlocks + 2) * (numBlocks + 1)
	if maxSteps < 64 {
		maxSteps = 64
	}
	steps := 0
	for len(worklist) > 0 && steps < maxSteps {
		steps++
		blockIndex := worklist[0]
		worklist = worklist[1:]
		inQueue[blockIndex] = false

		copy(next, entries[blockIndex])
		registers := propagatedRegs[blockIndex]
		runs = runs[:0]
		for _, predecessor := range method.Blocks[blockIndex].Predecessors {
			if !method.Blocks[predecessor].Reachable {
				// Dead code may fall through into a live block; its register
				// state is not part of any real path.
				continue
			}
			run, err := getBlockRun(predecessor)
			if err != nil {
				return nil, err
			}
			entryRun := predecessorRun{index: predecessor, run: run}
			if protected[blockIndex] != nil {
				// A handler observes the register file as it was when the
				// protected instruction started, so use those pre-states
				// instead of the protected block's exit state.
				entryRun.exception, err = protectedStates(method, run, predecessor, protected[blockIndex], registerCount, registers)
				if err != nil {
					instruction := &method.Instructions[firstInstruction(method, blockIndex)]
					return nil, diagnostic(method.Context, instruction, "", err)
				}
			}
			runs = append(runs, entryRun)
		}
		var localJoinErr error
		for _, register := range registers {
			merged := Category{}
			conflict := false
			for _, predecessor := range runs {
				incoming := predecessor.run.exit[register]
				if predecessor.exception != nil {
					// An exception edge observes the protected instruction's
					// pre-state, never the block exit; an untyped register is
					// simply unknown at the throw point.
					incoming = predecessor.exception[register]
				}
				if incoming.Kind == Unknown {
					continue
				}
				result, _, err := mergeCategory(merged, incoming)
				if err != nil {
					// A conflict during the fixpoint can come from a predecessor
					// that has not converged yet. Record it and retry with the
					// register unknown; only a conflict that persists at
					// convergence is a real type error.
					if localJoinErr == nil {
						instruction := &method.Instructions[firstInstruction(method, blockIndex)]
						localJoinErr = diagnostic(method.Context, instruction, "", fmt.Errorf("v%d has incompatible categories at a control-flow join: %w", register, err))
					}
					conflict = true
					break
				}
				merged = result
			}
			if conflict {
				merged = Category{}
			}
			next[register] = merged
		}
		blockJoinErr[blockIndex] = localJoinErr
		if !sameCategories(entries[blockIndex], next) {
			copy(entries[blockIndex], next)
			blockRunValid[blockIndex] = false
			for _, succ := range method.Blocks[blockIndex].Successors {
				if succ > 0 && succ < numBlocks && !inQueue[succ] {
					inQueue[succ] = true
					worklist = append(worklist, succ)
				}
			}
		}
	}
	for _, err := range blockJoinErr {
		if err != nil {
			return nil, err
		}
	}

	// Materialize per-instruction states, definitions and demands directly into
	// method, reusing buffers across constant/allocation refinement passes.
	stride := registerCount
	method.CategoryStride = stride
	totalCells := len(method.Instructions) * stride
	if len(method.Categories) == totalCells {
		clear(method.Categories)
	} else {
		method.Categories = make([]Category, totalCells)
	}
	if len(method.Definitions) != len(method.Instructions) {
		method.Definitions = make([]Definition, len(method.Instructions))
	}
	if len(method.demands) == len(method.Instructions) {
		clear(method.demands)
	} else {
		method.demands = make([][]demand, len(method.Instructions))
	}
	for index := range method.Definitions {
		method.Definitions[index] = Definition{Register: -1}
	}
	for blockIndex := range method.Blocks {
		if _, err := walkBlock(method, file, allocations, blockIndex, entries[blockIndex], method.Blocks[blockIndex].Reachable, true, true, scratch); err != nil {
			return nil, err
		}
		method.Blocks[blockIndex].Entry = entries[blockIndex]
	}
	return entries, nil
}

// protectedStates joins, for every register, the pre-instruction categories of
// the protected instructions that live in one predecessor block. It returns nil
// when the block protects nothing for the handler.
func protectedStates(method *Method, run *blockRun, predecessor int, protected map[int]bool, registers int, propagate []uint16) ([]Category, error) {
	joined := make([]Category, registers)
	found := false
	for offset, instructionIndex := range method.Blocks[predecessor].Instructions {
		if !protected[instructionIndex] {
			continue
		}
		found = true
		// Only registers that the join needs can conflict here; a register the
		// handler never reads is not part of the handler entry state.
		for _, register := range propagate {
			incoming := run.states[offset][register]
			if incoming.Kind == Unknown {
				continue
			}
			merged, _, err := mergeCategory(joined[register], incoming)
			if err != nil {
				return nil, fmt.Errorf("v%d has incompatible exception states: %w", register, err)
			}
			joined[register] = merged
		}
	}
	if !found {
		return nil, nil
	}
	return joined, nil
}

// computeLivenessBits runs backward live-variable analysis over bitset slabs.
func computeLivenessBits(method *Method, usedBeforeDef, definedIn, liveIn []uint64, words int) {
	numBlocks := len(method.Blocks)
	clear(liveIn)
	if words == 0 {
		return
	}
	for pass := 0; pass <= numBlocks+1; pass++ {
		changed := false
		for blockIndex := numBlocks - 1; blockIndex >= 0; blockIndex-- {
			base := blockIndex * words
			for w := 0; w < words; w++ {
				var out uint64
				for _, successor := range method.Blocks[blockIndex].Successors {
					out |= liveIn[successor*words+w]
				}
				in := usedBeforeDef[base+w] | (out &^ definedIn[base+w])
				if liveIn[base+w] != in {
					liveIn[base+w] = in
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
}

func firstInstruction(method *Method, blockIndex int) int {
	if len(method.Blocks[blockIndex].Instructions) == 0 {
		return 0
	}
	return method.Blocks[blockIndex].Instructions[0]
}

func sameCategories(left, right []Category) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
