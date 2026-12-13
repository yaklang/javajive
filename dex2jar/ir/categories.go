package ir

import (
	"fmt"
	"math"
	"math/bits"
	"sync"

	"github.com/yaklang/javajive/dex2jar/model"
)

const maxPooledCategorySlab = 65536

// Definition is the category one instruction writes into one register.
type Definition struct {
	Register int32 // -1 when the instruction defines nothing
	Category Category
}

var wideRegPairs [256][2]uint16

func init() {
	for i := range wideRegPairs {
		wideRegPairs[i] = [2]uint16{uint16(i), uint16(i + 1)}
	}
}

// EffectsAt reports the registers an instruction reads and writes. Allocation
// effects are semantic: new-instance defines its receiver and the constructor
// call consumes the receiver plus its arguments, regardless of how lowering
// later emits them.
func (m *Method) EffectsAt(index int) (uses, defs []uint16) {
	if m == nil || index < 0 || index >= len(m.Instructions) {
		return nil, nil
	}
	instruction := &m.Instructions[index]
	if m.allocationNew[index] {
		return nil, instruction.Regs[0:1:1]
	}
	if m.allocationCtor[index] {
		return instruction.Regs[:len(instruction.Regs):len(instruction.Regs)], nil
	}
	return instructionEffects(*instruction)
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
		uses, defs = registers[1:2:2], registers[0:1:1]
	case instruction.Opcode >= 0x0a && instruction.Opcode <= 0x0d:
		// move-result and move-exception store an already-produced value.
		defs = registers[0:1:1]
	case instruction.Opcode == 0x0f || instruction.Opcode == 0x10 || instruction.Opcode == 0x11:
		uses = registers[0:1:1]
	case instruction.Opcode == 0x1d || instruction.Opcode == 0x1e || instruction.Opcode == 0x27:
		uses = registers[0:1:1]
	case instruction.Opcode >= 0x12 && instruction.Opcode <= 0x1c || instruction.Opcode == 0x22:
		defs = registers[0:1:1]
	case instruction.Opcode == 0x1f:
		uses, defs = registers[0:1:1], registers[0:1:1]
	case instruction.Opcode == 0x20 || instruction.Opcode == 0x21 || instruction.Opcode == 0x23:
		uses, defs = registers[1:2:2], registers[0:1:1]
	case instruction.Opcode == 0x24 || instruction.Opcode == 0x25:
		uses = registers[:len(registers):len(registers)]
	case instruction.Opcode == 0x26:
		uses = registers[0:1:1]
	case instruction.Opcode == 0x2b || instruction.Opcode == 0x2c:
		uses = registers[0:1:1]
	case instruction.Opcode >= 0x2d && instruction.Opcode <= 0x31:
		uses, defs = registers[1:3:3], registers[0:1:1]
	case instruction.Opcode >= 0x32 && instruction.Opcode <= 0x37:
		uses = registers[:len(registers):len(registers)]
	case instruction.Opcode >= 0x38 && instruction.Opcode <= 0x3d:
		uses = registers[0:1:1]
	case instruction.Opcode >= 0x44 && instruction.Opcode <= 0x4a:
		uses, defs = registers[1:3:3], registers[0:1:1]
	case instruction.Opcode >= 0x4b && instruction.Opcode <= 0x51:
		uses = registers[0:3:3]
	case instruction.Opcode >= 0x52 && instruction.Opcode <= 0x58:
		uses, defs = registers[1:2:2], registers[0:1:1]
	case instruction.Opcode >= 0x59 && instruction.Opcode <= 0x5f:
		uses = registers[0:2:2]
	case instruction.Opcode >= 0x60 && instruction.Opcode <= 0x66:
		defs = registers[0:1:1]
	case instruction.Opcode >= 0x67 && instruction.Opcode <= 0x6d:
		uses = registers[0:1:1]
	case isInvoke(instruction.Opcode) || instruction.Opcode >= 0xfa && instruction.Opcode <= 0xfd:
		uses = registers[:len(registers):len(registers)]
	case instruction.Opcode == 0xfe || instruction.Opcode == 0xff:
		defs = registers[0:1:1]
	case instruction.Opcode >= 0x7b && instruction.Opcode <= 0x8f:
		uses, defs = registers[1:2:2], registers[0:1:1]
	case instruction.Opcode >= 0x90 && instruction.Opcode <= 0xaf:
		uses, defs = registers[1:3:3], registers[0:1:1]
	case instruction.Opcode >= 0xb0 && instruction.Opcode <= 0xcf:
		uses, defs = registers[0:2:2], registers[0:1:1]
	case instruction.Opcode >= 0xd0 && instruction.Opcode <= 0xe2:
		uses, defs = registers[1:2:2], registers[0:1:1]
	default:
		return registers[:len(registers):len(registers)], nil
	}
	if wideDefinitionOpcode(instruction.Opcode) && len(defs) == 1 {
		r := defs[0]
		if int(r) < len(wideRegPairs) {
			defs = wideRegPairs[r][0:2:2]
		} else {
			defs = []uint16{r, r + 1}
		}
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
	if offset < 0 {
		return Category{}
	}
	if len(m.categoryIDs16) > 0 {
		if offset >= len(m.categoryIDs16) {
			return Category{}
		}
		return m.categoryPool[m.categoryIDs16[offset]]
	}
	if len(m.categoryIDs32) > 0 {
		if offset >= len(m.categoryIDs32) {
			return Category{}
		}
		return m.categoryPool[m.categoryIDs32[offset]]
	}
	if offset >= len(m.Categories) {
		return Category{}
	}
	return m.Categories[offset]
}

func nextIRPow2Capped(n, minCap, maxCap int) int {
	if n > maxCap {
		return n
	}
	c := minCap
	for c < n {
		c <<= 1
	}
	if c > maxCap {
		return maxCap
	}
	return c
}

func (m *Method) resetCategoryTable(totalCells, registerCount int) {
	m.Categories = nil
	if cap(m.categoryPool) == 0 {
		m.categoryPool = make([]Category, 1, 32)
	} else {
		clear(m.categoryPool)
		m.categoryPool = m.categoryPool[:1]
		m.categoryPool[0] = Category{}
	}
	m.categoryIDs32 = nil
	if cap(m.categoryIDs16) >= totalCells {
		m.categoryIDs16 = m.categoryIDs16[:totalCells]
		clear(m.categoryIDs16)
	} else {
		m.categoryIDs16 = make([]uint16, totalCells, nextIRPow2Capped(totalCells, 1024, maxPooledIRCatCells))
	}
	if cap(m.WideRegisters) >= registerCount {
		m.WideRegisters = m.WideRegisters[:registerCount]
		clear(m.WideRegisters)
	} else {
		m.WideRegisters = make([]bool, registerCount, nextIRPow2Capped(registerCount, 32, maxPooledIRBlocks))
	}
}

func (m *Method) internCategory(cat Category, intern map[Category]uint32) uint32 {
	if cat == (Category{}) {
		return 0
	}
	if id, ok := intern[cat]; ok {
		return id
	}
	id := uint32(len(m.categoryPool))
	m.categoryPool = append(m.categoryPool, cat)
	intern[cat] = id
	if id > math.MaxUint16 && len(m.categoryIDs32) == 0 && len(m.categoryIDs16) > 0 {
		m.promoteCategoryIDsTo32()
	}
	return id
}

func (m *Method) promoteCategoryIDsTo32() {
	ids32 := make([]uint32, len(m.categoryIDs16))
	for i, id := range m.categoryIDs16 {
		ids32[i] = uint32(id)
	}
	m.categoryIDs32 = ids32
	m.categoryIDs16 = nil
}

func (m *Method) setCategoryCell(offset int, id uint32) {
	if len(m.categoryIDs32) > 0 {
		m.categoryIDs32[offset] = id
	} else {
		m.categoryIDs16[offset] = uint16(id)
	}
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
	states    [][]Category
	stateSlab []Category
	exit      []Category
}

type walkScratch struct {
	usesBuf    []demand
	defsBuf    []defBinding
	stateBuf   []Category
	stateIDs   []uint32
	stateIDs16 []uint16
	catIntern  map[Category]uint32
	untypedPos []int
	touched    []uint16
}

func (s *walkScratch) prepare(registerCount int) {
	if s.usesBuf == nil {
		s.usesBuf = make([]demand, 0, 8)
	} else {
		s.usesBuf = s.usesBuf[:0]
	}
	if s.defsBuf == nil {
		s.defsBuf = make([]defBinding, 0, 4)
	} else {
		s.defsBuf = s.defsBuf[:0]
	}
	if cap(s.stateBuf) >= registerCount {
		s.stateBuf = s.stateBuf[:registerCount]
	} else {
		s.stateBuf = make([]Category, registerCount)
	}
	if cap(s.stateIDs) >= registerCount {
		s.stateIDs = s.stateIDs[:registerCount]
	} else {
		s.stateIDs = make([]uint32, registerCount)
	}
	if cap(s.stateIDs16) >= registerCount {
		s.stateIDs16 = s.stateIDs16[:registerCount]
	} else {
		s.stateIDs16 = make([]uint16, registerCount)
	}
	if s.catIntern == nil {
		s.catIntern = make(map[Category]uint32, 8)
	} else {
		clear(s.catIntern)
	}
	if cap(s.untypedPos) >= registerCount {
		s.untypedPos = s.untypedPos[:registerCount]
		for i := range s.untypedPos {
			s.untypedPos[i] = -1
		}
	} else {
		s.untypedPos = make([]int, registerCount)
		for i := range s.untypedPos {
			s.untypedPos[i] = -1
		}
	}
	if s.touched == nil {
		s.touched = make([]uint16, 0, 8)
	} else {
		s.touched = s.touched[:0]
	}
}

func (s *walkScratch) resetForPool() {
	if cap(s.usesBuf) > 256 {
		s.usesBuf = nil
	} else {
		clear(s.usesBuf)
		s.usesBuf = s.usesBuf[:0]
	}
	if cap(s.defsBuf) > 64 {
		s.defsBuf = nil
	} else {
		clear(s.defsBuf)
		s.defsBuf = s.defsBuf[:0]
	}
	if cap(s.stateBuf) > maxPooledIRBlocks {
		s.stateBuf = nil
	} else {
		clear(s.stateBuf)
		s.stateBuf = s.stateBuf[:0]
	}
	if cap(s.stateIDs) > maxPooledIRBlocks {
		s.stateIDs = nil
	} else {
		s.stateIDs = s.stateIDs[:0]
	}
	if cap(s.stateIDs16) > maxPooledIRBlocks {
		s.stateIDs16 = nil
	} else {
		s.stateIDs16 = s.stateIDs16[:0]
	}
	if len(s.catIntern) > 256 {
		s.catIntern = nil
	} else {
		clear(s.catIntern)
	}
	if cap(s.untypedPos) > maxPooledIRBlocks {
		s.untypedPos = nil
	} else {
		s.untypedPos = s.untypedPos[:0]
	}
	if cap(s.touched) > maxPooledIRBlocks {
		s.touched = nil
	} else {
		s.touched = s.touched[:0]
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
func walkBlock(method *Method, file *model.File, allocations []Allocation, blockIndex int, entryState []Category, final bool, needStates bool, materialize bool, scratch *walkScratch, reuseRun *blockRun, exitBuf []Category) (*blockRun, error) {
	block := method.Blocks[blockIndex]
	stride := len(entryState)
	var run *blockRun
	var stateSlab []Category
	var state []Category
	var stateIDs []uint32
	var stateIDs16 []uint16
	if materialize {
		state = scratch.stateBuf[:stride]
		copy(state, entryState)
		stateIDs = scratch.stateIDs[:stride]
		stateIDs16 = scratch.stateIDs16[:stride]
		for r, cat := range entryState {
			id := method.internCategory(cat, scratch.catIntern)
			stateIDs[r] = id
			stateIDs16[r] = uint16(id)
			if cat.Kind.Words() == 2 {
				method.WideRegisters[r] = true
			}
		}
	} else {
		run = reuseRun
		if run == nil {
			run = &blockRun{}
		}
		if needStates {
			needed := len(block.Instructions) * stride
			if cap(run.states) >= len(block.Instructions) {
				run.states = run.states[:len(block.Instructions)]
			} else {
				run.states = make([][]Category, len(block.Instructions))
			}
			if cap(run.stateSlab) >= needed {
				stateSlab = run.stateSlab[:needed]
				clear(stateSlab)
			} else {
				stateSlab = make([]Category, needed)
				run.stateSlab = stateSlab
			}
		}
		if len(exitBuf) == stride {
			state = exitBuf
			copy(state, entryState)
		} else {
			state = append([]Category(nil), entryState...)
		}
	}
	setState := func(reg uint16, cat Category) {
		state[reg] = cat
		if materialize {
			id := method.internCategory(cat, scratch.catIntern)
			stateIDs[reg] = id
			stateIDs16[reg] = uint16(id)
			if cat.Kind.Words() == 2 {
				method.WideRegisters[reg] = true
			}
		}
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
		setState(register+1, Category{Kind: WideUpper})
		if trackUntyped {
			scratch.untypedPos[register+1] = -1
		}
		return nil
	}
	for position, instructionIndex := range block.Instructions {
		if materialize {
			if len(method.categoryIDs32) > 0 {
				copy(method.categoryIDs32[instructionIndex*stride:(instructionIndex+1)*stride], stateIDs)
			} else {
				copy(method.categoryIDs16[instructionIndex*stride:(instructionIndex+1)*stride], stateIDs16)
			}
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
		demandStart := len(method.demandSlab)
		// Operand requirements first: they constrain the values read at this
		// point, including a destination register that is also an operand.
		for _, item := range uses {
			register, category := item.register, item.category
			if category.Kind == Unknown {
				continue
			}
			if materialize && final {
				method.demandSlab = append(method.demandSlab, item)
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
					setState(register, Category{})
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
						mergedID := method.internCategory(merged, scratch.catIntern)
						if merged.Kind.Words() == 2 {
							method.WideRegisters[register] = true
						}
						for index := start + 1; index <= position; index++ {
							method.setCategoryCell(block.Instructions[index]*stride+int(register), mergedID)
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
			setState(register, merged)
			if merged.Kind.Words() == 2 {
				if err := wideHigh(register, instruction); err != nil {
					return nil, err
				}
			}
		}
		if materialize && final && len(method.demandSlab) > demandStart {
			method.demands[instructionIndex] = method.demandSlab[demandStart:len(method.demandSlab)]
		}
		definition := Definition{Register: -1}
		for _, def := range defs {
			register, category := def.register, def.category
			if category.Kind == Unknown {
				// The instruction redefined the register but the analysis cannot
				// type the new value yet (for example a move from an unresolved
				// source). The previous lifetime no longer describes it, so clear
				// it instead of keeping a stale category.
				setState(register, Category{})
				if trackUntyped {
					scratch.untypedPos[register] = -1
				}
				continue
			}
			// Redefining a wide register narrowly retires the pair, so a stale
			// high-half marker must not survive into later joins.
			if previous := state[register]; previous.Kind.Words() == 2 && category.Kind.Words() == 1 {
				if int(register)+1 < len(state) && state[register+1].Kind == WideUpper {
					setState(register+1, Category{})
				}
			}
			setState(register, category)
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

type irAnalyzeArena struct {
	usedBeforeDef  []uint64
	definedIn      []uint64
	liveIn         []uint64
	firstDefPos    []int32
	posInBlock     []int
	propRegsSlab   []uint16
	propagatedRegs [][]uint16
	walk           walkScratch
	solver         categorySolverScratch
	constRefine    constantRefineScratch
}

var irAnalyzeArenaPool = sync.Pool{
	New: func() any { return &irAnalyzeArena{} },
}

func (a *irAnalyzeArena) release() {
	if cap(a.usedBeforeDef) > maxPooledIREntrySlab {
		a.usedBeforeDef = nil
	} else {
		a.usedBeforeDef = a.usedBeforeDef[:0]
	}
	if cap(a.definedIn) > maxPooledIREntrySlab {
		a.definedIn = nil
	} else {
		a.definedIn = a.definedIn[:0]
	}
	if cap(a.liveIn) > maxPooledIREntrySlab {
		a.liveIn = nil
	} else {
		a.liveIn = a.liveIn[:0]
	}
	if cap(a.firstDefPos) > maxPooledIREntrySlab {
		a.firstDefPos = nil
	} else {
		a.firstDefPos = a.firstDefPos[:0]
	}
	if cap(a.posInBlock) > maxPooledIRInsns {
		a.posInBlock = nil
	} else {
		a.posInBlock = a.posInBlock[:0]
	}
	if cap(a.propRegsSlab) > maxPooledIREntrySlab {
		a.propRegsSlab = nil
	} else {
		a.propRegsSlab = a.propRegsSlab[:0]
	}
	if cap(a.propagatedRegs) > maxPooledIRBlocks {
		a.propagatedRegs = nil
	} else {
		clear(a.propagatedRegs)
		a.propagatedRegs = a.propagatedRegs[:0]
	}
	a.walk.resetForPool()
	a.solver.resetForPool()
	a.constRefine.resetForPool()
	irAnalyzeArenaPool.Put(a)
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

	arena := irAnalyzeArenaPool.Get().(*irAnalyzeArena)
	defer arena.release()

	// usedBeforeDef drives use-site verification; the live sets decide which
	// categories must flow across block boundaries. A register that is live-in
	// but neither used nor defined in a block still has to carry its category to
	// the successors, otherwise the value would arrive untyped.
	numBlocks := len(method.Blocks)
	var propagatedRegs [][]uint16
	if numBlocks > 1 || (numBlocks == 1 && len(method.Blocks[0].Predecessors) > 0) {
		words := (registerCount + 63) / 64
		bwSize := numBlocks * words
		if cap(arena.usedBeforeDef) >= bwSize {
			arena.usedBeforeDef = arena.usedBeforeDef[:bwSize]
			clear(arena.usedBeforeDef)
		} else {
			arena.usedBeforeDef = make([]uint64, bwSize)
		}
		if cap(arena.definedIn) >= bwSize {
			arena.definedIn = arena.definedIn[:bwSize]
			clear(arena.definedIn)
		} else {
			arena.definedIn = make([]uint64, bwSize)
		}
		usedBeforeDef := arena.usedBeforeDef
		definedIn := arena.definedIn

		hasHandler := false
		for bi := range method.Blocks {
			if method.Blocks[bi].Handler {
				hasHandler = true
				break
			}
		}
		var firstDefPos []int32
		if hasHandler {
			fdSize := numBlocks * registerCount
			if cap(arena.firstDefPos) >= fdSize {
				firstDefPos = arena.firstDefPos[:fdSize]
			} else {
				firstDefPos = make([]int32, fdSize)
				arena.firstDefPos = firstDefPos
			}
			for i := range firstDefPos {
				firstDefPos[i] = -1
			}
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
							if hasHandler {
								firstDefPos[defBase+int(register)] = int32(pos)
							}
						}
					}
				}
			}
		}
		if cap(arena.liveIn) >= bwSize {
			arena.liveIn = arena.liveIn[:bwSize]
			clear(arena.liveIn)
		} else {
			arena.liveIn = make([]uint64, bwSize)
		}
		liveIn := arena.liveIn
		computeLivenessBits(method, usedBeforeDef, definedIn, liveIn, words)
		if hasHandler {
			// A throwing instruction exposes the register file to its handler, so every
			// register the handler needs before being killed locally is live at entry
			// of the protected block. A prior intra-block definition (firstDef < throwPos)
			// supplies the pre-state seen by protectedStates without pulling from block entry.
			blockOfInstruction := method.blockByInstruction
			if cap(arena.posInBlock) >= len(method.Instructions) {
				arena.posInBlock = arena.posInBlock[:len(method.Instructions)]
			} else {
				arena.posInBlock = make([]int, len(method.Instructions))
			}
			posInBlock := arena.posInBlock
			for blockIndex := range method.Blocks {
				for pos, instructionIndex := range method.Blocks[blockIndex].Instructions {
					posInBlock[instructionIndex] = pos
				}
			}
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
		}
		// propagatedRegs holds the sorted registers whose category must be merged at
		// each block join: everything read before a local definition plus everything
		// that stays live across the block without being redefined.
		if cap(arena.propagatedRegs) >= numBlocks {
			propagatedRegs = arena.propagatedRegs[:numBlocks]
		} else {
			propagatedRegs = make([][]uint16, numBlocks)
			arena.propagatedRegs = propagatedRegs
		}
		propSlab := arena.propRegsSlab[:0]
		for blockIndex := 0; blockIndex < numBlocks; blockIndex++ {
			base := blockIndex * words
			start := len(propSlab)
			for w := 0; w < words; w++ {
				mask := usedBeforeDef[base+w] | (liveIn[base+w] &^ definedIn[base+w])
				for mask != 0 {
					bit := bits.TrailingZeros64(mask)
					mask &= mask - 1
					propSlab = append(propSlab, uint16(w*64+bit))
				}
			}
			end := len(propSlab)
			propagatedRegs[blockIndex] = propSlab[start:end:end]
		}
		arena.propRegsSlab = propSlab
	}

	arena.walk.prepare(registerCount)
	arena.solver.prepare(method, registerCount)
	arena.constRefine.prepare(method, registerCount)
	// Constants are raw bit patterns, so a const instruction only knows its
	// width; the backward refinement pass resolves its interpretation and the
	// forward solution is recomputed until no constant changes kind.
	for pass := 0; pass <= len(method.Instructions)+2; pass++ {
		if _, err := solveCategories(method, file, allocations, entry, registerCount, propagatedRegs, &arena.walk, &arena.solver); err != nil {
			return nil, err
		}
		changed, err := refineConstants(method, file, &arena.constRefine)
		if err != nil {
			return nil, err
		}
		if !changed {
			return entry, nil
		}
	}
	return nil, diagnostic(method.Context, nil, "categories", fmt.Errorf("constant category inference did not converge"))
}

type categorySolverScratch struct {
	protected        []map[int]bool
	blockNeedsStates []bool
	entries          [][]Category
	entrySlab        []Category
	exitSlab         []Category
	blockRuns        []*blockRun
	blockRunValid    []bool
	blockJoinErr     []error
	inQueue          []bool
	worklist         []int
	next             []Category
}

func (s *categorySolverScratch) resetForPool() {
	s.protected = nil
	if cap(s.blockNeedsStates) > maxPooledIRBlocks {
		s.blockNeedsStates = nil
	} else {
		s.blockNeedsStates = s.blockNeedsStates[:0]
	}
	if cap(s.entries) > maxPooledIRBlocks {
		s.entries = nil
	} else {
		clear(s.entries)
		s.entries = s.entries[:0]
	}
	s.entrySlab = nil
	if cap(s.exitSlab) > maxPooledCategorySlab {
		s.exitSlab = nil
	} else {
		clear(s.exitSlab)
		s.exitSlab = s.exitSlab[:0]
	}
	if cap(s.blockRuns) > maxPooledIRBlocks {
		s.blockRuns = nil
	} else {
		for i := range s.blockRuns {
			if run := s.blockRuns[i]; run != nil {
				run.exit = nil
				if cap(run.states) > maxPooledIRInsns {
					run.states = nil
				} else {
					clear(run.states)
					run.states = run.states[:0]
				}
				if cap(run.stateSlab) > maxPooledIREntrySlab {
					run.stateSlab = nil
				} else {
					clear(run.stateSlab)
					run.stateSlab = run.stateSlab[:0]
				}
			}
		}
		s.blockRuns = s.blockRuns[:0]
	}
	if cap(s.blockRunValid) > maxPooledIRBlocks {
		s.blockRunValid = nil
	} else {
		s.blockRunValid = s.blockRunValid[:0]
	}
	if cap(s.blockJoinErr) > maxPooledIRBlocks {
		s.blockJoinErr = nil
	} else {
		clear(s.blockJoinErr)
		s.blockJoinErr = s.blockJoinErr[:0]
	}
	if cap(s.inQueue) > maxPooledIRBlocks {
		s.inQueue = nil
	} else {
		s.inQueue = s.inQueue[:0]
	}
	if cap(s.worklist) > maxPooledIRBlocks {
		s.worklist = nil
	} else {
		s.worklist = s.worklist[:0]
	}
	if cap(s.next) > maxPooledIRBlocks {
		s.next = nil
	} else {
		clear(s.next)
		s.next = s.next[:0]
	}
}

func (s *categorySolverScratch) prepare(method *Method, registerCount int) {
	numBlocks := len(method.Blocks)
	s.protected = nil
	if cap(s.blockNeedsStates) >= numBlocks {
		s.blockNeedsStates = s.blockNeedsStates[:numBlocks]
		clear(s.blockNeedsStates)
	} else {
		s.blockNeedsStates = make([]bool, numBlocks)
	}
	for index := range method.Blocks {
		if len(method.Blocks[index].Protected) == 0 {
			continue
		}
		if s.protected == nil {
			s.protected = make([]map[int]bool, numBlocks)
		}
		set := make(map[int]bool, len(method.Blocks[index].Protected))
		for _, instructionIndex := range method.Blocks[index].Protected {
			set[instructionIndex] = true
		}
		s.protected[index] = set
		for _, pred := range method.Blocks[index].Predecessors {
			if pred >= 0 && pred < numBlocks {
				s.blockNeedsStates[pred] = true
			}
		}
	}
	if cap(s.entries) >= numBlocks {
		s.entries = s.entries[:numBlocks]
	} else {
		s.entries = make([][]Category, numBlocks)
	}
	slabSize := numBlocks * registerCount
	if cap(method.blockEntrySlab) >= slabSize {
		method.blockEntrySlab = method.blockEntrySlab[:slabSize]
		clear(method.blockEntrySlab)
	} else {
		method.blockEntrySlab = make([]Category, slabSize)
	}
	s.entrySlab = method.blockEntrySlab
	for index := range s.entries {
		s.entries[index] = s.entrySlab[index*registerCount : (index+1)*registerCount]
	}
	hasBlock0Loop := numBlocks > 0 && len(method.Blocks[0].Predecessors) > 0
	if numBlocks <= 1 && !hasBlock0Loop {
		s.blockRuns = s.blockRuns[:0]
		s.blockRunValid = s.blockRunValid[:0]
		s.blockJoinErr = s.blockJoinErr[:0]
		s.inQueue = s.inQueue[:0]
		s.worklist = s.worklist[:0]
		return
	}
	if cap(s.exitSlab) >= slabSize {
		s.exitSlab = s.exitSlab[:slabSize]
		clear(s.exitSlab)
	} else {
		s.exitSlab = make([]Category, slabSize)
	}
	if cap(s.blockRuns) >= numBlocks {
		s.blockRuns = s.blockRuns[:numBlocks]
	} else {
		s.blockRuns = make([]*blockRun, numBlocks)
	}
	if cap(s.blockRunValid) >= numBlocks {
		s.blockRunValid = s.blockRunValid[:numBlocks]
		clear(s.blockRunValid)
	} else {
		s.blockRunValid = make([]bool, numBlocks)
	}
	if cap(s.blockJoinErr) >= numBlocks {
		s.blockJoinErr = s.blockJoinErr[:numBlocks]
		clear(s.blockJoinErr)
	} else {
		s.blockJoinErr = make([]error, numBlocks)
	}
	if cap(s.inQueue) >= numBlocks {
		s.inQueue = s.inQueue[:numBlocks]
		clear(s.inQueue)
	} else {
		s.inQueue = make([]bool, numBlocks)
	}
	if cap(s.worklist) < numBlocks {
		s.worklist = make([]int, 0, numBlocks)
	} else {
		s.worklist = s.worklist[:0]
	}
	if cap(s.next) >= registerCount {
		s.next = s.next[:registerCount]
		clear(s.next)
	} else {
		s.next = make([]Category, registerCount)
	}
}

// solveCategories runs the forward category fixpoint and materializes the
// per-instruction states, definitions and operand demands.
func solveCategories(method *Method, file *model.File, allocations []Allocation, entry []Category, registerCount int, propagatedRegs [][]uint16, scratch *walkScratch, solver *categorySolverScratch) ([][]Category, error) {
	numBlocks := len(method.Blocks)
	protected := solver.protected
	blockNeedsStates := solver.blockNeedsStates
	entries := solver.entries
	clear(solver.entrySlab)
	if numBlocks > 0 {
		copy(entries[0], entry)
	}
	hasBlock0Loop := numBlocks > 0 && len(method.Blocks[0].Predecessors) > 0

	if numBlocks > 1 || hasBlock0Loop {
		// Cache walkBlock results per predecessor so each block is re-walked only
		// when its entry state actually changes, and drive convergence via a dirty
		// worklist instead of sweeping all blocks on every pass.
		blockRuns := solver.blockRuns
		blockRunValid := solver.blockRunValid
		clear(blockRunValid)
		exitSlab := solver.exitSlab
		getBlockRun := func(p int) (*blockRun, error) {
			if blockRunValid[p] {
				return blockRuns[p], nil
			}
			exitBuf := exitSlab[p*registerCount : (p+1)*registerCount]
			run, err := walkBlock(method, file, allocations, p, entries[p], false, blockNeedsStates[p], false, scratch, blockRuns[p], exitBuf)
			if err != nil {
				return nil, err
			}
			blockRuns[p] = run
			blockRunValid[p] = true
			return run, nil
		}

		blockJoinErr := solver.blockJoinErr
		clear(blockJoinErr)
		inQueue := solver.inQueue
		clear(inQueue)
		worklist := solver.worklist[:0]
		for i := 1; i < numBlocks; i++ {
			inQueue[i] = true
			worklist = append(worklist, i)
		}
		if hasBlock0Loop {
			inQueue[0] = true
			worklist = append(worklist, 0)
		}
		next := solver.next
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
				if protected != nil && protected[blockIndex] != nil {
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
				if blockIndex == 0 {
					// Block 0 is entered from the method entry with initial parameter
					// categories in addition to any loop back-edges targeting PC 0.
					merged = entry[register]
				}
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
					if succ >= 0 && succ < numBlocks && !inQueue[succ] {
						inQueue[succ] = true
						worklist = append(worklist, succ)
					}
				}
			}
		}
		solver.worklist = worklist[:0]
		for _, err := range blockJoinErr {
			if err != nil {
				return nil, err
			}
		}
	}

	// Materialize per-instruction states, definitions and demands directly into
	// method, reusing compact pointer-free buffers across refinement passes.
	stride := registerCount
	method.CategoryStride = stride
	totalCells := len(method.Instructions) * stride
	method.resetCategoryTable(totalCells, registerCount)
	clear(scratch.catIntern)
	if cap(method.Definitions) >= len(method.Instructions) {
		method.Definitions = method.Definitions[:len(method.Instructions)]
	} else {
		method.Definitions = make([]Definition, len(method.Instructions))
	}
	if cap(method.demands) >= len(method.Instructions) {
		method.demands = method.demands[:len(method.Instructions)]
		clear(method.demands)
	} else {
		method.demands = make([][]demand, len(method.Instructions))
	}
	if cap(method.demandSlab) < len(method.Instructions)*2 {
		method.demandSlab = make([]demand, 0, len(method.Instructions)*2)
	} else {
		method.demandSlab = method.demandSlab[:0]
	}
	for index := range method.Definitions {
		method.Definitions[index] = Definition{Register: -1}
	}
	for blockIndex := range method.Blocks {
		if _, err := walkBlock(method, file, allocations, blockIndex, entries[blockIndex], method.Blocks[blockIndex].Reachable, true, true, scratch, nil, nil); err != nil {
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
