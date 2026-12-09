package ir

import (
	"fmt"

	"github.com/yaklang/javajive/dex2jar/model"
)

// demandState is a compact 8-byte pointer-free backward category demand:
// constant refinement never depends on reference descriptors, so dropping
// Descriptor avoids heap pointer scanning and shrinks demandSlab 4x.
type demandState struct {
	allocation uint32
	kind       CategoryKind
	mask       uint8
}

func (d demandState) category() Category {
	return Category{Kind: d.kind, Allocation: d.allocation}
}

func zeroMaskBit(kind CategoryKind) uint8 {
	switch kind {
	case Int:
		return PolyZeroInt
	case Float:
		return PolyZeroFloat
	case Reference:
		return PolyZeroRef
	default:
		return 0
	}
}

func (d demandState) isPolyZero() bool {
	return d.mask&(d.mask-1) != 0
}

func demandSlicesEqual(left, right []demandState) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

type constantRefineScratch struct {
	demandSlab          []demandState
	demandIn            [][]demandState
	protectedHandlers   [][]int
	exceptionEdge       []map[int]bool
	protBlocksOfHandler [][]int
	inQueue             []bool
	worklist            []int
	demands             []demandState
	polyMasks           []uint8
}

func (s *constantRefineScratch) prepare(method *Method, registers int) {
	numBlocks := len(method.Blocks)
	needDemand := numBlocks * registers
	if cap(s.demandSlab) >= needDemand {
		s.demandSlab = s.demandSlab[:needDemand]
		clear(s.demandSlab)
	} else {
		s.demandSlab = make([]demandState, needDemand)
	}
	if cap(s.demandIn) >= numBlocks {
		s.demandIn = s.demandIn[:numBlocks]
	} else {
		s.demandIn = make([][]demandState, numBlocks)
	}
	for index := range s.demandIn {
		s.demandIn[index] = s.demandSlab[index*registers : (index+1)*registers]
	}
	hasProtected := false
	for handler := range method.Blocks {
		if len(method.Blocks[handler].Protected) > 0 {
			hasProtected = true
			break
		}
	}
	s.protectedHandlers = nil
	s.exceptionEdge = nil
	s.protBlocksOfHandler = nil
	if hasProtected {
		protectedHandlers := make([][]int, len(method.Instructions))
		blockOf := method.blockByInstruction
		exceptionEdge := make([]map[int]bool, numBlocks)
		protBlocksOfHandler := make([][]int, numBlocks)
		for handler := range method.Blocks {
			var seenProt map[int]bool
			for _, instructionIndex := range method.Blocks[handler].Protected {
				protectedHandlers[instructionIndex] = append(protectedHandlers[instructionIndex], handler)
				blockIndex := blockOf[instructionIndex]
				if exceptionEdge[blockIndex] == nil {
					exceptionEdge[blockIndex] = make(map[int]bool)
				}
				exceptionEdge[blockIndex][handler] = true
				if seenProt == nil {
					seenProt = make(map[int]bool)
				}
				if !seenProt[blockIndex] {
					seenProt[blockIndex] = true
					protBlocksOfHandler[handler] = append(protBlocksOfHandler[handler], blockIndex)
				}
			}
		}
		s.protectedHandlers = protectedHandlers
		s.exceptionEdge = exceptionEdge
		s.protBlocksOfHandler = protBlocksOfHandler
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
	if cap(s.demands) >= registers {
		s.demands = s.demands[:registers]
		clear(s.demands)
	} else {
		s.demands = make([]demandState, registers)
	}
	if cap(s.polyMasks) >= registers {
		s.polyMasks = s.polyMasks[:registers]
		clear(s.polyMasks)
	} else {
		s.polyMasks = make([]uint8, registers)
	}
}

func (s *constantRefineScratch) resetForPool() {
	if cap(s.demandSlab) > maxPooledIREntrySlab {
		s.demandSlab = nil
	} else {
		clear(s.demandSlab)
		s.demandSlab = s.demandSlab[:0]
	}
	if cap(s.demandIn) > maxPooledIRBlocks {
		s.demandIn = nil
	} else {
		clear(s.demandIn)
		s.demandIn = s.demandIn[:0]
	}
	s.protectedHandlers = nil
	s.exceptionEdge = nil
	s.protBlocksOfHandler = nil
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
	if cap(s.demands) > maxPooledIRBlocks {
		s.demands = nil
	} else {
		clear(s.demands)
		s.demands = s.demands[:0]
	}
	if cap(s.polyMasks) > maxPooledIRBlocks {
		s.polyMasks = nil
	} else {
		s.polyMasks = s.polyMasks[:0]
	}
}

// refineConstants propagates the categories demanded at use sites backwards to
// constant definitions. DEX constants carry raw bits, so only this backward
// pass can tell a long constant from a double constant (or an int from a float,
// or a polymorphic zero constant shared across int/float/reference uses).
func refineConstants(method *Method, file *model.File, scratch *constantRefineScratch) (bool, error) {
	registers := int(method.Code.RegistersSize)
	numBlocks := len(method.Blocks)
	clear(scratch.demandSlab)
	demandIn := scratch.demandIn
	// Exception edges carry the demand observed at the protected instruction, not
	// at the end of the protected block, so they are injected at the instruction
	// during the reverse walk instead of joined from the block exit.
	protectedHandlers := scratch.protectedHandlers
	exceptionEdge := scratch.exceptionEdge
	// Reverse dependency: when a handler's demandIn changes, re-queue every
	// block containing a protected instruction that dispatches to it.
	protBlocksOfHandler := scratch.protBlocksOfHandler
	changed := false
	polyMasks := scratch.polyMasks
	clear(polyMasks)
	anyPoly := false
	demands := scratch.demands

	processBlock := func(blockIndex int, collect bool) error {
		clear(demands)
		// The demand leaving a block is the join of every successor entry.
		for _, successor := range method.Blocks[blockIndex].Successors {
			if exceptionEdge != nil && exceptionEdge[blockIndex][successor] {
				continue
			}
			succIn := demandIn[successor]
			for register := 0; register < registers; register++ {
				if err := joinDemandState(&demands[register], succIn[register]); err != nil {
					instruction := method.Instructions[firstInstruction(method, blockIndex)]
					return diagnostic(method.Context, &instruction, "", fmt.Errorf("v%d has incompatible demanded categories: %w", register, err))
				}
			}
		}
		block := method.Blocks[blockIndex]
		for offset := len(block.Instructions) - 1; offset >= 0; offset-- {
			index := block.Instructions[offset]
			instruction := &method.Instructions[index]
			definition, defined := method.DefinitionAt(index)
			var carry demandState
			if defined {
				carry = demands[definition.Register]
				// The old value of the destination dies here; operands below
				// still refer to it and are added again after the kill.
				demands[definition.Register] = demandState{}
			}
			if instruction.Opcode >= 0x01 && instruction.Opcode <= 0x09 {
				// A move produces the same value as its source, so the demand
				// on the destination is a demand on the source.
				if err := joinDemandState(&demands[instruction.Regs[1]], carry); err != nil {
					return diagnostic(method.Context, instruction, "", fmt.Errorf("v%d: %w", instruction.Regs[1], err))
				}
				if carry.kind == Unknown {
					srcCat := method.CategoryAt(index, instruction.Regs[1])
					switch srcCat.Kind {
					case Int, Float, Long, Double, Reference:
						if err := joinDemand(&demands[instruction.Regs[1]], Category{Kind: srcCat.Kind}); err != nil {
							return diagnostic(method.Context, instruction, "", fmt.Errorf("v%d: %w", instruction.Regs[1], err))
						}
					}
				}
			} else {
				for _, operand := range method.demands[index] {
					if err := joinDemand(&demands[operand.register], operand.category); err != nil {
						return diagnostic(method.Context, instruction, "", fmt.Errorf("v%d: %w", operand.register, err))
					}
				}
			}
			if protectedHandlers != nil {
				for _, handler := range protectedHandlers[index] {
					hIn := demandIn[handler]
					for register := 0; register < registers; register++ {
						demand := hIn[register]
						if demand.kind == Unknown {
							continue
						}
						if err := joinDemandState(&demands[register], demand); err != nil {
							return diagnostic(method.Context, instruction, "", fmt.Errorf("v%d: %w", register, err))
						}
					}
				}
			}
			if defined && carry.kind != Unknown {
				if collect && (carry.isPolyZero() || definition.Category.Allocation == PolyZeroAllocation && carry.mask != 0) {
					if method.PolyZeroDefinitions == nil {
						method.PolyZeroDefinitions = make(map[int]uint8)
					}
					method.PolyZeroDefinitions[index] = carry.mask
				}
				if carry.isPolyZero() {
					isConstZero := instruction.Opcode >= 0x12 && instruction.Opcode <= 0x15 && instruction.Literal == 0
					isPlainMoveOfNull := instruction.Opcode >= 0x01 && instruction.Opcode <= 0x03 && definition.Category.Kind == Null
					if !isConstZero && !isPlainMoveOfNull {
						return diagnostic(method.Context, instruction, "", fmt.Errorf("v%d has incompatible demanded categories", definition.Register))
					}
					if collect {
						polyMasks[definition.Register] |= carry.mask
						anyPoly = true
						if isConstZero {
							resolved := Category{Kind: Null, Allocation: PolyZeroAllocation}
							if resolved != definition.Category {
								if method.constantKinds == nil {
									method.constantKinds = make(map[int]Category)
								}
								if previous, ok := method.constantKinds[index]; !ok || previous != resolved {
									method.constantKinds[index] = resolved
									changed = true
								}
							}
						}
					}
				} else if collect && definition.Category.Kind.isUntyped() {
					if definition.Category.Kind == Null && definition.Category.Allocation == PolyZeroAllocation && carry.mask != 0 {
						polyMasks[definition.Register] |= carry.mask
						anyPoly = true
					} else {
						resolved, err := resolveConstant(definition.Category, carry.category())
						if err != nil {
							return diagnostic(method.Context, instruction, "", err)
						}
						if instruction.Opcode >= 0x12 && instruction.Opcode <= 0x19 && resolved != definition.Category {
							if method.constantKinds == nil {
								method.constantKinds = make(map[int]Category)
							}
							if previous, ok := method.constantKinds[index]; !ok || previous != resolved {
								method.constantKinds[index] = resolved
								changed = true
							}
						}
					}
				}
			}
		}
		return nil
	}

	// Converge demandIn using a backward dirty worklist with zero per-step
	// slice allocations.
	inQueue := scratch.inQueue
	clear(inQueue)
	worklist := scratch.worklist[:0]
	for blockIndex := numBlocks - 1; blockIndex >= 0; blockIndex-- {
		inQueue[blockIndex] = true
		worklist = append(worklist, blockIndex)
	}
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
		if err := processBlock(blockIndex, false); err != nil {
			return false, err
		}
		if !demandSlicesEqual(demandIn[blockIndex], demands) {
			copy(demandIn[blockIndex], demands)
			for _, pred := range method.Blocks[blockIndex].Predecessors {
				if !inQueue[pred] {
					inQueue[pred] = true
					worklist = append(worklist, pred)
				}
			}
			if protBlocksOfHandler != nil {
				for _, protBlock := range protBlocksOfHandler[blockIndex] {
					if !inQueue[protBlock] {
						inQueue[protBlock] = true
						worklist = append(worklist, protBlock)
					}
				}
			}
		}
	}
	scratch.worklist = worklist[:0]
	// One final sweep over the converged demandIn to collect polymorphic zero
	// masks and refined constant kinds cleanly.
	method.PolyZeroDefinitions = nil
	for blockIndex := numBlocks - 1; blockIndex >= 0; blockIndex-- {
		if err := processBlock(blockIndex, true); err != nil {
			return false, err
		}
	}
	if len(demandIn) > 0 {
		for register := 0; register < registers; register++ {
			if demandIn[0][register].isPolyZero() {
				instruction := method.Instructions[firstInstruction(method, 0)]
				return false, diagnostic(method.Context, &instruction, "", fmt.Errorf("v%d has incompatible demanded categories", register))
			}
		}
	}
	if anyPoly {
		out := make([]uint8, registers)
		copy(out, polyMasks)
		method.PolyZeroRegisters = out
	} else {
		method.PolyZeroRegisters = nil
	}
	return changed, nil
}

// joinDemand merges one required category into a demand slot.
func joinDemand(slot *demandState, category Category) error {
	if category.Kind == Unknown {
		return nil
	}
	category.Descriptor = ""
	bit := zeroMaskBit(category.Kind)
	if slot.kind == Unknown {
		slot.kind = category.Kind
		slot.allocation = category.Allocation
		slot.mask = bit
		return nil
	}
	if slot.isPolyZero() {
		if bit != 0 {
			slot.mask |= bit
			return nil
		}
		if category.Kind == Null {
			return nil
		}
		return fmt.Errorf("incompatible constant categories %s and %s", slot.kind, category.Kind)
	}
	if bit != 0 && slot.mask != 0 && slot.kind != category.Kind {
		slot.mask |= bit
		slot.kind = Null
		slot.allocation = PolyZeroAllocation
		return nil
	}
	merged, _, err := mergeCategory(slot.category(), category)
	if err != nil {
		return err
	}
	slot.kind = merged.Kind
	slot.allocation = merged.Allocation
	if mergedBit := zeroMaskBit(merged.Kind); mergedBit != 0 {
		slot.mask |= mergedBit
	}
	return nil
}

func joinDemandState(slot *demandState, incoming demandState) error {
	if incoming.kind == Unknown {
		return nil
	}
	if !incoming.isPolyZero() {
		return joinDemand(slot, incoming.category())
	}
	if slot.kind == Unknown || slot.kind == Null {
		*slot = demandState{
			kind:       Null,
			allocation: PolyZeroAllocation,
			mask:       slot.mask | incoming.mask,
		}
		return nil
	}
	if slot.mask != 0 {
		slot.mask |= incoming.mask
		slot.kind = Null
		slot.allocation = PolyZeroAllocation
		return nil
	}
	return fmt.Errorf("incompatible constant categories %s and %s", slot.kind, incoming.kind)
}

// resolveConstant turns an open constant category into the category its uses
// demand. A constant that is never typed keeps its raw width.
func resolveConstant(category, demand Category) (Category, error) {
	switch category.Kind {
	case Null:
		switch demand.Kind {
		case Int, Float:
			// The zero constant is 32 bits and fits int, float and reference readings.
			return demand, nil
		case Reference:
			// Keep reference null constants untyped by class/interface descriptor so
			// later control-flow joins (e.g., merging null with an array) do not
			// inherit an unrelated non-array reference descriptor.
			return Category{Kind: Reference}, nil
		case Bits32:
			// A move chain left the interpretation open; the raw zero bits are
			// an int constant.
			return Category{Kind: Int}, nil
		case Unknown, Null:
			return category, nil
		}
	case Bits32:
		switch demand.Kind {
		case Int, Float:
			return demand, nil
		case Unknown, Bits32:
			return category, nil
		}
	case Bits64:
		switch demand.Kind {
		case Long, Double:
			return demand, nil
		case Unknown, Bits64:
			return category, nil
		}
	}
	return Category{}, fmt.Errorf("constant of width %s is used as %s", category.Kind, demand.Kind)
}

// constantCategory returns the category a constant instruction defines. The
// width is fixed by the opcode; constantKinds records the interpretation the
// backward refinement derived from use sites.
func (m *Method) constantCategory(index int, fallback Category) Category {
	if refined, ok := m.constantKinds[index]; ok {
		return refined
	}
	return fallback
}
