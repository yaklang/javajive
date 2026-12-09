package ir

import (
	"fmt"
	"sort"

	"github.com/yaklang/javajive/dex2jar/model"
)

// MayThrow reports whether a DEX opcode can transfer control to an exception
// handler. Moves, numeric/null constants, comparisons, branches, switches,
// returns, unary casts/negations, and non-div/rem integer/float binary ops cannot.
func MayThrow(opcode byte) bool {
	switch {
	case opcode == 0x00:
		return false
	case opcode >= 0x01 && opcode <= 0x19:
		return false
	case opcode >= 0x28 && opcode <= 0x3d:
		return false
	case opcode >= 0x7b && opcode <= 0x8f:
		return false
	case opcode >= 0x90 && opcode <= 0xe2:
		switch opcode {
		case 0x93, 0x94, 0x9e, 0x9f, 0xb3, 0xb4, 0xbe, 0xbf, 0xd3, 0xd4, 0xdb, 0xdc:
			return true
		default:
			return false
		}
	default:
		return true
	}
}

func mayThrow(opcode byte) bool {
	return MayThrow(opcode)
}

func isGoto(opcode byte) bool { return opcode >= 0x28 && opcode <= 0x2a }
func isIf(opcode byte) bool   { return opcode >= 0x32 && opcode <= 0x3d }
func isSwitch(opcode byte) bool {
	return opcode == 0x2b || opcode == 0x2c
}
func isBranch(opcode byte) bool {
	return isGoto(opcode) || isIf(opcode)
}
func isTerminal(opcode byte) bool {
	return opcode >= 0x0e && opcode <= 0x11 || opcode == 0x27
}

// handlerSite is one DEX try item: a protected instruction range and the
// handlers the verifier may transfer control to.
type handlerSite struct {
	start, end uint32
	targets    []handlerTarget
}

type handlerTarget struct {
	address   uint32
	catchType string
}

func findInsnByOffset(instructions []Instruction, offset uint32) (int, bool) {
	idx := sort.Search(len(instructions), func(i int) bool {
		return instructions[i].Offset >= offset
	})
	if idx < len(instructions) && instructions[idx].Offset == offset {
		return idx, true
	}
	return -1, false
}

func findBlockByOffset(blocks []Block, offset uint32) (int, bool) {
	idx := sort.Search(len(blocks), func(i int) bool {
		return blocks[i].Start >= offset
	})
	if idx < len(blocks) && blocks[idx].Start == offset {
		return idx, true
	}
	return -1, false
}

// handlerSites validates the try table and returns its protected ranges.
func handlerSites(code *model.Code, instructions []Instruction, codeUnits uint32, ctx Context) ([]handlerSite, error) {
	if code == nil || len(code.Tries) == 0 {
		return nil, nil
	}
	sites := make([]handlerSite, 0, len(code.Tries))
	for index, try := range code.Tries {
		start := try.StartAddress
		end := uint64(start) + uint64(try.InstructionCount)
		if try.InstructionCount == 0 {
			return nil, diagnostic(ctx, nil, "try", fmt.Errorf("try item %d has an empty protected range", index))
		}
		if end > uint64(codeUnits) {
			return nil, diagnostic(ctx, nil, "try", fmt.Errorf("try item %d covers [%d,%d), outside code units [0,%d)", index, start, end, codeUnits))
		}
		if _, ok := findInsnByOffset(instructions, start); !ok {
			return nil, diagnostic(ctx, nil, "try", fmt.Errorf("try item %d starts at %d, which is not an instruction boundary", index, start))
		}
		if uint32(end) != codeUnits {
			if _, ok := findInsnByOffset(instructions, uint32(end)); !ok {
				return nil, diagnostic(ctx, nil, "try", fmt.Errorf("try item %d ends at %d, which is not an instruction boundary", index, end))
			}
		}
		site := handlerSite{start: start, end: uint32(end)}
		for _, handler := range try.Handler.Handlers {
			if _, ok := findInsnByOffset(instructions, handler.Address); !ok {
				return nil, diagnostic(ctx, nil, "try", fmt.Errorf("try item %d handler address %d is not an instruction boundary", index, handler.Address))
			}
			if handler.Type == "" || handler.Type[0] != 'L' || handler.Type[len(handler.Type)-1] != ';' {
				return nil, diagnostic(ctx, nil, "try", fmt.Errorf("try item %d handler type %q is not an object descriptor", index, handler.Type))
			}
			site.targets = append(site.targets, handlerTarget{address: handler.Address, catchType: handler.Type})
		}
		if try.Handler.CatchAllAddress != nil {
			address := *try.Handler.CatchAllAddress
			if _, ok := findInsnByOffset(instructions, address); !ok {
				return nil, diagnostic(ctx, nil, "try", fmt.Errorf("try item %d catch-all address %d is not an instruction boundary", index, address))
			}
			site.targets = append(site.targets, handlerTarget{address: address})
		}
		if len(site.targets) == 0 {
			return nil, diagnostic(ctx, nil, "try", fmt.Errorf("try item %d has no handlers", index))
		}
		sites = append(sites, site)
	}
	return sites, nil
}

func buildBlocks(instructions []Instruction, codeUnits uint32, ctx Context, sites []handlerSite) ([]Block, error) {
	blocks, _, err := buildBlocksInto(instructions, codeUnits, ctx, sites, nil, nil)
	return blocks, err
}

func buildBlocksInto(instructions []Instruction, codeUnits uint32, ctx Context, sites []handlerSite, blocksBuf []Block, insnIndexBuf []int) ([]Block, []int, error) {
	if len(instructions) == 0 {
		return blocksBuf[:0], insnIndexBuf, diagnostic(ctx, nil, "code", fmt.Errorf("empty instruction stream"))
	}
	n := len(instructions)
	var isLeader []bool
	var leaderStack [64]bool
	if n <= len(leaderStack) {
		isLeader = leaderStack[:n]
	} else {
		isLeader = make([]bool, n)
	}
	isLeader[0] = true
	for _, site := range sites {
		if idx, ok := findInsnByOffset(instructions, site.start); ok {
			isLeader[idx] = true
		}
		if site.end < codeUnits {
			if idx, ok := findInsnByOffset(instructions, site.end); ok {
				isLeader[idx] = true
			}
		}
		for _, target := range site.targets {
			if idx, ok := findInsnByOffset(instructions, target.address); ok {
				isLeader[idx] = true
			}
		}
	}
	for index := range instructions {
		instruction := &instructions[index]
		if isBranch(instruction.Opcode) {
			if instruction.Target < 0 || instruction.Target >= int64(codeUnits) {
				return blocksBuf[:0], insnIndexBuf, diagnostic(ctx, instruction, "", fmt.Errorf("branch target %d is outside code units [0,%d)", instruction.Target, codeUnits))
			}
			target := uint32(instruction.Target)
			targetIdx, ok := findInsnByOffset(instructions, target)
			if !ok {
				return blocksBuf[:0], insnIndexBuf, diagnostic(ctx, instruction, "", fmt.Errorf("branch target %d is not an instruction boundary", target))
			}
			if target == instruction.Offset {
				return blocksBuf[:0], insnIndexBuf, diagnostic(ctx, instruction, "", fmt.Errorf("zero-offset branch is invalid"))
			}
			isLeader[targetIdx] = true
			if index+1 < n {
				isLeader[index+1] = true
			}
		}
		if isSwitch(instruction.Opcode) {
			if index+1 >= n {
				return blocksBuf[:0], insnIndexBuf, diagnostic(ctx, instruction, "", fmt.Errorf("switch has no fall-through instruction"))
			}
			for _, target := range instruction.Targets {
				if target < 0 || target >= int64(codeUnits) {
					return blocksBuf[:0], insnIndexBuf, diagnostic(ctx, instruction, "", fmt.Errorf("switch target %d is outside code units [0,%d)", target, codeUnits))
				}
				targetIdx, ok := findInsnByOffset(instructions, uint32(target))
				if !ok {
					return blocksBuf[:0], insnIndexBuf, diagnostic(ctx, instruction, "", fmt.Errorf("switch target %d is not an instruction boundary", target))
				}
				isLeader[targetIdx] = true
			}
			// The instruction after the switch is the default case.
			isLeader[index+1] = true
		}
		if isTerminal(instruction.Opcode) && index+1 < n {
			isLeader[index+1] = true
		}
	}
	blockCount := 0
	for _, flag := range isLeader {
		if flag {
			blockCount++
		}
	}
	if cap(insnIndexBuf) < n {
		insnIndexBuf = make([]int, n)
	}
	insnIndexSlab := insnIndexBuf[:n]
	for i := range insnIndexSlab {
		insnIndexSlab[i] = i
	}
	var blocks []Block
	if cap(blocksBuf) >= blockCount {
		blocks = blocksBuf[:blockCount]
		clear(blocks)
	} else {
		blocks = make([]Block, blockCount)
	}
	bIdx := 0
	for first := 0; first < n; {
		next := first + 1
		for next < n && !isLeader[next] {
			next++
		}
		start := instructions[first].Offset
		end := codeUnits
		if next < n {
			end = instructions[next].Offset
		}
		blocks[bIdx] = Block{
			ID:           bIdx,
			Start:        start,
			End:          end,
			Instructions: insnIndexSlab[first:next:next],
		}
		bIdx++
		first = next
	}
	if blockCount == 1 && len(sites) == 0 && isTerminal(instructions[n-1].Opcode) {
		blocks[0].Reachable = true
		return blocks, insnIndexSlab, nil
	}

	addSuccessor := func(block *Block, successor int) {
		for _, existing := range block.Successors {
			if existing == successor {
				return
			}
		}
		block.Successors = append(block.Successors, successor)
	}
	for index := range blocks {
		block := &blocks[index]
		last := instructions[block.Instructions[len(block.Instructions)-1]]
		if isBranch(last.Opcode) {
			targetBlock, _ := findBlockByOffset(blocks, uint32(last.Target))
			addSuccessor(block, targetBlock)
			if isIf(last.Opcode) && index+1 < len(blocks) {
				addSuccessor(block, index+1)
			}
		} else if isSwitch(last.Opcode) {
			for _, target := range last.Targets {
				targetBlock, _ := findBlockByOffset(blocks, uint32(target))
				addSuccessor(block, targetBlock)
			}
			if index+1 < len(blocks) {
				addSuccessor(block, index+1)
			}
		} else if !isTerminal(last.Opcode) && index+1 < len(blocks) {
			addSuccessor(block, index+1)
		}
	}
	// Exception dispatch is an edge from every protected block to each handler
	// entry. Protected ranges align with block boundaries because their start
	// and end offsets are leaders.
	if len(sites) > 0 {
		for _, site := range sites {
			for _, target := range site.targets {
				blockIndex, _ := findBlockByOffset(blocks, target.address)
				blocks[blockIndex].Handler = true
			}
		}
		recorded := make(map[int]map[int]bool, len(sites))
		for _, site := range sites {
			for index := range blocks {
				if blocks[index].Start < site.start || blocks[index].Start >= site.end {
					continue
				}
				// Only a block with a potentially throwing instruction can dispatch
				// to the handler. A block of moves or returns inside the protected
				// range does not create an exception edge.
				throwing := false
				for _, instructionIndex := range blocks[index].Instructions {
					instruction := instructions[instructionIndex]
					if instruction.Offset >= site.start && instruction.Offset < site.end && mayThrow(instruction.Opcode) {
						throwing = true
						break
					}
				}
				if !throwing {
					continue
				}
				for _, target := range site.targets {
					handler, _ := findBlockByOffset(blocks, target.address)
					addSuccessor(&blocks[index], handler)
					if recorded[handler] == nil {
						recorded[handler] = make(map[int]bool)
					}
					for _, instructionIndex := range blocks[index].Instructions {
						instruction := instructions[instructionIndex]
						// Only instructions that can throw dispatch to the handler.
						// Merging the state of a return or a move would describe a
						// register value the handler never observes.
						if instruction.Offset >= site.start && instruction.Offset < site.end && mayThrow(instruction.Opcode) {
							recorded[handler][instructionIndex] = true
						}
					}
				}
			}
		}
		for handler, set := range recorded {
			for instructionIndex := range set {
				blocks[handler].Protected = append(blocks[handler].Protected, instructionIndex)
			}
			sort.Ints(blocks[handler].Protected)
		}
	}
	// Reachability follows every edge, including exception dispatch, so handler
	// blocks are live. Only reachable code must end in a terminator; a trailing
	// dead block is emitted as unverifiable dead code rather than rejected.
	var reachable []bool
	var reachStack [64]bool
	if len(blocks) <= len(reachStack) {
		reachable = reachStack[:len(blocks)]
	} else {
		reachable = make([]bool, len(blocks))
	}
	var queue []int
	var queueStack [64]int
	if len(blocks) <= len(queueStack) {
		queue = queueStack[:0]
	} else {
		queue = make([]int, 0, len(blocks))
	}
	reachable[0] = true
	queue = append(queue, 0)
	for head := 0; head < len(queue); head++ {
		current := queue[head]
		for _, successor := range blocks[current].Successors {
			if !reachable[successor] {
				reachable[successor] = true
				queue = append(queue, successor)
			}
		}
	}
	for index := range blocks {
		blocks[index].Reachable = reachable[index]
		if !reachable[index] {
			continue
		}
		block := &blocks[index]
		last := instructions[block.Instructions[len(block.Instructions)-1]]
		if !isBranch(last.Opcode) && !isSwitch(last.Opcode) && !isTerminal(last.Opcode) && index+1 >= len(blocks) {
			return blocks, insnIndexSlab, diagnostic(ctx, &last, "", fmt.Errorf("reachable execution may fall off end of code"))
		}
	}
	for index := range blocks {
		for _, successor := range blocks[index].Successors {
			blocks[successor].Predecessors = append(blocks[successor].Predecessors, index)
		}
	}
	return blocks, insnIndexSlab, nil
}
