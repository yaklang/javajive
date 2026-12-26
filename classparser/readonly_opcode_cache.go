package javaclassparser

import (
	"bytes"
	"encoding/binary"
	"hash/maphash"
	"sync/atomic"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

const (
	readOnlyOpcodeCacheSets       = 64
	readOnlyOpcodeCacheWays       = 4
	readOnlyOpcodeCacheMaxPC      = 4096
	readOnlyOpcodeLargeCacheSlots = 16
	readOnlyOpcodeLargeCacheMaxPC = 65535

	lambdaSummarySmallSets  = 1024
	lambdaSummarySmallWays  = 4
	lambdaSummarySmallMaxPC = 2048
	lambdaSummaryLargeSlots = 128
	lambdaSummaryLargeMaxPC = 65535
)

var readOnlyCacheHashSeed = maphash.MakeSeed()

type cachedReadOnlyOpcodes struct {
	hash      uint64
	raw       []byte
	opcodes   []*core.OpCode
	motionOps []*core.OpCode
	err       error
}

type readOnlyOpcodeCacheSet struct {
	ways [readOnlyOpcodeCacheWays]atomic.Pointer[cachedReadOnlyOpcodes]
	next atomic.Uint32
}

type lambdaSummaryEventKind uint8

const (
	lambdaSummaryEventLDC lambdaSummaryEventKind = iota + 1
	lambdaSummaryEventInvoke
	lambdaSummaryEventIndy
	lambdaSummaryEventWrite
)

// lambdaSummaryEvent records one bytecode instruction relevant to lambda
// exclusive-use scanning (LDC, invoke*, invokedynamic, or local write).
// It contains no pointers so cached slices do not add GC scan work.
type lambdaSummaryEvent struct {
	opIndex int32
	slot    int32
	pc      uint16
	cpIndex uint16
	opcode  uint8
	kind    lambdaSummaryEventKind
	bad     bool
}

type lambdaMethodOpcodeSummary struct {
	hash               uint64
	raw                []byte
	motionCount        int
	totalOps           int
	switchCaseWork     int
	valid              bool
	branchTargetsValid bool
	boundaries         []uint64
	events             []lambdaSummaryEvent
}

func (s *lambdaMethodOpcodeSummary) hasBoundary(pc int) bool {
	if s == nil || pc < 0 {
		return false
	}
	word := pc >> 6
	if word >= len(s.boundaries) {
		return false
	}
	return s.boundaries[word]&(uint64(1)<<uint(pc&63)) != 0
}

type lambdaSummaryCacheSet struct {
	ways [lambdaSummarySmallWays]atomic.Pointer[lambdaMethodOpcodeSummary]
	next atomic.Uint32
}

var invalidLambdaOpcodeSummary = &lambdaMethodOpcodeSummary{valid: false}

// readOnlyOpcodeCache and lambdaSummaryCache are bounded, lock-free two-tier
// caches for read-only bytecode scans across lambdas and nested member
// classes. Every hit verifies exact byte equality so in-place mutations or
// hash collisions never observe stale entries.
var (
	readOnlyOpcodeCache      [readOnlyOpcodeCacheSets]readOnlyOpcodeCacheSet
	readOnlyOpcodeLargeCache [readOnlyOpcodeLargeCacheSlots]atomic.Pointer[cachedReadOnlyOpcodes]

	lambdaSummarySmallCache [lambdaSummarySmallSets]lambdaSummaryCacheSet
	lambdaSummaryLargeCache [lambdaSummaryLargeSlots]atomic.Pointer[lambdaMethodOpcodeSummary]
)

func hashReadOnlyBytes(b []byte) uint64 {
	return maphash.Bytes(readOnlyCacheHashSeed, b)
}

func decodeReadOnlyOpcodesCached(code []byte) (opcodes, motionOps []*core.OpCode, ok bool) {
	if len(code) == 0 {
		return nil, nil, false
	}
	var h uint64
	var set *readOnlyOpcodeCacheSet
	var largePtr *atomic.Pointer[cachedReadOnlyOpcodes]
	if len(code) <= readOnlyOpcodeCacheMaxPC {
		h = hashReadOnlyBytes(code)
		set = &readOnlyOpcodeCache[h&(readOnlyOpcodeCacheSets-1)]
		for i := 0; i < readOnlyOpcodeCacheWays; i++ {
			if e := set.ways[i].Load(); e != nil && e.hash == h && len(e.raw) == len(code) && bytes.Equal(e.raw, code) {
				return e.opcodes, e.motionOps, e.err == nil
			}
		}
	} else if len(code) <= readOnlyOpcodeLargeCacheMaxPC {
		h = hashReadOnlyBytes(code)
		largePtr = &readOnlyOpcodeLargeCache[h&(readOnlyOpcodeLargeCacheSlots-1)]
		if e := largePtr.Load(); e != nil && e.hash == h && len(e.raw) == len(code) && bytes.Equal(e.raw, code) {
			return e.opcodes, e.motionOps, e.err == nil
		}
	}
	ops, err := core.DecodeOpcodesReadOnly(code)
	var motion []*core.OpCode
	if err == nil {
		motion = make([]*core.OpCode, 0, len(ops))
		for index, op := range ops {
			if index == 0 && op != nil && op.Instr != nil && op.Instr.OpCode == core.OP_START {
				continue
			}
			if op != nil && op.Instr != nil && op.Instr.OpCode != core.OP_NOP {
				motion = append(motion, op)
			}
		}
	}
	if set != nil || largePtr != nil {
		rawCopy := make([]byte, len(code))
		copy(rawCopy, code)
		entry := &cachedReadOnlyOpcodes{
			hash:      h,
			raw:       rawCopy,
			opcodes:   ops,
			motionOps: motion,
			err:       err,
		}
		if set != nil {
			way := int((set.next.Add(1) - 1) & (readOnlyOpcodeCacheWays - 1))
			set.ways[way].Store(entry)
		} else {
			largePtr.Store(entry)
		}
	}
	return ops, motion, err == nil
}

func summarizeLambdaMethodOpcodesCached(code []byte) *lambdaMethodOpcodeSummary {
	if len(code) == 0 || len(code) > lambdaSummaryLargeMaxPC {
		return invalidLambdaOpcodeSummary
	}
	h := hashReadOnlyBytes(code)
	small := len(code) <= lambdaSummarySmallMaxPC
	var set *lambdaSummaryCacheSet
	var largePtr *atomic.Pointer[lambdaMethodOpcodeSummary]
	if small {
		set = &lambdaSummarySmallCache[h&(lambdaSummarySmallSets-1)]
		for i := 0; i < lambdaSummarySmallWays; i++ {
			if e := set.ways[i].Load(); e != nil && e.hash == h && len(e.raw) == len(code) && bytes.Equal(e.raw, code) {
				return e
			}
		}
	} else {
		largePtr = &lambdaSummaryLargeCache[h&(lambdaSummaryLargeSlots-1)]
		if e := largePtr.Load(); e != nil && e.hash == h && len(e.raw) == len(code) && bytes.Equal(e.raw, code) {
			return e
		}
	}

	var events []lambdaSummaryEvent
	boundaries := make([]uint64, (len(code)+63)>>6)
	var pendingTargets []int
	branchTargetsValid := true
	totalOps := 0
	motionCount := 0
	switchCaseWork := 0

	err := core.ScanBytecode(code, func(opcode int, pc uint16, isWide bool, data []byte) bool {
		totalOps++
		boundaries[pc>>6] |= uint64(1) << uint(pc&63)
		switch opcode {
		case core.OP_GOTO, core.OP_GOTO_W, core.OP_JSR, core.OP_JSR_W,
			core.OP_IFEQ, core.OP_IFNE, core.OP_IFLT, core.OP_IFGE, core.OP_IFGT, core.OP_IFLE,
			core.OP_IF_ICMPEQ, core.OP_IF_ICMPNE, core.OP_IF_ICMPLT, core.OP_IF_ICMPGE, core.OP_IF_ICMPGT, core.OP_IF_ICMPLE,
			core.OP_IF_ACMPEQ, core.OP_IF_ACMPNE, core.OP_IFNULL, core.OP_IFNONNULL:
			if branchTargetsValid {
				width := 2
				if opcode == core.OP_GOTO_W || opcode == core.OP_JSR_W {
					width = 4
				}
				target, berr := core.BranchTarget(int(pc), data, width, len(code))
				if berr != nil {
					branchTargetsValid = false
				} else {
					pendingTargets = append(pendingTargets, target)
				}
			}
		case core.OP_TABLESWITCH:
			pad := 0
			if overflow := (pc + 1) % 4; overflow != 0 {
				pad = int(4 - overflow)
			}
			base := int(pc) + 1 + pad
			if base+12 > len(code) {
				branchTargetsValid = false
			} else {
				sw := code[base:]
				defOff := int32(binary.BigEndian.Uint32(sw[0:4]))
				lowVal := int32(binary.BigEndian.Uint32(sw[4:8]))
				highVal := int32(binary.BigEndian.Uint32(sw[8:12]))
				n := int(int64(highVal) - int64(lowVal) + 1)
				switchCaseWork += n
				if branchTargetsValid {
					if n <= 0 || 12+n*4 > len(sw) {
						branchTargetsValid = false
					} else {
						defTarget := int(int32(int64(defOff) + int64(pc)))
						pendingTargets = append(pendingTargets, defTarget)
						for i := 0; i < n; i++ {
							off := binary.BigEndian.Uint32(sw[12+i*4 : 16+i*4])
							t := int(int32(uint32(pc) + off))
							pendingTargets = append(pendingTargets, t)
						}
					}
				}
			}
		case core.OP_LOOKUPSWITCH:
			pad := 0
			if overflow := (pc + 1) % 4; overflow != 0 {
				pad = int(4 - overflow)
			}
			base := int(pc) + 1 + pad
			if base+8 > len(code) {
				branchTargetsValid = false
			} else {
				sw := code[base:]
				defOff := int32(binary.BigEndian.Uint32(sw[0:4]))
				pairN := int(int32(binary.BigEndian.Uint32(sw[4:8])))
				switchCaseWork += pairN
				if branchTargetsValid {
					if pairN < 0 || 8+pairN*8 > len(sw) {
						branchTargetsValid = false
					} else {
						defTarget := int(int32(int64(defOff) + int64(pc)))
						pendingTargets = append(pendingTargets, defTarget)
						for i := 0; i < pairN; i++ {
							off := int32(binary.BigEndian.Uint32(sw[8+i*8+4 : 8+i*8+8]))
							t := int(int32(int64(off) + int64(pc)))
							pendingTargets = append(pendingTargets, t)
						}
					}
				}
			}
		}
		if opcode == core.OP_NOP {
			return true
		}
		opIndex := motionCount
		motionCount++
		switch opcode {
		case core.OP_LDC, core.OP_LDC_W, core.OP_LDC2_W:
			ev := lambdaSummaryEvent{opIndex: int32(opIndex), kind: lambdaSummaryEventLDC}
			if len(data) == 1 {
				ev.cpIndex = uint16(data[0])
			} else if len(data) == 2 {
				ev.cpIndex = binary.BigEndian.Uint16(data)
			} else {
				ev.bad = true
			}
			events = append(events, ev)
		case core.OP_INVOKESTATIC, core.OP_INVOKEVIRTUAL, core.OP_INVOKEINTERFACE, core.OP_INVOKESPECIAL:
			ev := lambdaSummaryEvent{opIndex: int32(opIndex), kind: lambdaSummaryEventInvoke, opcode: uint8(opcode)}
			if opcode == core.OP_INVOKEINTERFACE {
				if len(data) != 4 || data[3] != 0 {
					ev.bad = true
				} else {
					ev.cpIndex = binary.BigEndian.Uint16(data[:2])
				}
			} else {
				if len(data) != 2 {
					ev.bad = true
				} else {
					ev.cpIndex = binary.BigEndian.Uint16(data[:2])
				}
			}
			events = append(events, ev)
		case core.OP_INVOKEDYNAMIC:
			ev := lambdaSummaryEvent{opIndex: int32(opIndex), kind: lambdaSummaryEventIndy, pc: pc}
			if len(data) != 4 || data[2] != 0 || data[3] != 0 {
				ev.bad = true
			} else {
				ev.cpIndex = binary.BigEndian.Uint16(data[:2])
			}
			events = append(events, ev)
		}
		if core.LocalAccessOf(opcode).Write {
			events = append(events, lambdaSummaryEvent{
				opIndex: int32(opIndex),
				kind:    lambdaSummaryEventWrite,
				opcode:  uint8(opcode),
				slot:    int32(core.StoreSlotFromRaw(opcode, isWide, data)),
			})
		}
		return true
	})

	if err == nil && branchTargetsValid {
		for _, t := range pendingTargets {
			if t < 0 || t >= len(code) || boundaries[t>>6]&(uint64(1)<<uint(t&63)) == 0 {
				branchTargetsValid = false
				break
			}
		}
	}

	rawCopy := make([]byte, len(code))
	copy(rawCopy, code)
	entry := &lambdaMethodOpcodeSummary{
		hash:               h,
		raw:                rawCopy,
		motionCount:        motionCount,
		totalOps:           totalOps,
		switchCaseWork:     switchCaseWork,
		valid:              err == nil,
		branchTargetsValid: err == nil && branchTargetsValid,
	}
	if err == nil {
		entry.boundaries = boundaries
		entry.events = events
	}
	if small {
		slot := -1
		for i := 0; i < lambdaSummarySmallWays; i++ {
			if set.ways[i].Load() == nil {
				slot = i
				break
			}
		}
		if slot < 0 {
			slot = int(set.next.Add(1) & (lambdaSummarySmallWays - 1))
		}
		set.ways[slot].Store(entry)
	} else {
		largePtr.Store(entry)
	}
	return entry
}
