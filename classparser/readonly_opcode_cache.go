package javaclassparser

import (
	"bytes"
	"encoding/binary"
	"sync/atomic"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

const (
	readOnlyOpcodeCacheSlots      = 256
	readOnlyOpcodeCacheMaxPC      = 2048
	readOnlyOpcodeLargeCacheSlots = 16
	readOnlyOpcodeLargeCacheMaxPC = 32768

	lambdaSummarySmallSlots = 4096
	lambdaSummarySmallMaxPC = 2048
	lambdaSummaryLargeSlots = 128
	lambdaSummaryLargeMaxPC = 65535
)

type cachedReadOnlyOpcodes struct {
	hash      uint64
	raw       []byte
	opcodes   []*core.OpCode
	motionOps []*core.OpCode
	err       error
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
	hash        uint64
	raw         []byte
	motionCount int
	valid       bool
	events      []lambdaSummaryEvent
}

var invalidLambdaOpcodeSummary = &lambdaMethodOpcodeSummary{valid: false}

// readOnlyOpcodeCache and lambdaSummaryCache are bounded, lock-free two-tier
// direct-mapped caches for read-only bytecode scans across lambdas and nested
// member classes. Every hit verifies exact byte equality so in-place mutations
// or hash collisions never observe stale entries.
var (
	readOnlyOpcodeCache      [readOnlyOpcodeCacheSlots]atomic.Pointer[cachedReadOnlyOpcodes]
	readOnlyOpcodeLargeCache [readOnlyOpcodeLargeCacheSlots]atomic.Pointer[cachedReadOnlyOpcodes]

	lambdaSummarySmallCache [lambdaSummarySmallSlots]atomic.Pointer[lambdaMethodOpcodeSummary]
	lambdaSummaryLargeCache [lambdaSummaryLargeSlots]atomic.Pointer[lambdaMethodOpcodeSummary]
)

func fnv64aBytes(b []byte) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	var h uint64 = offset64
	for _, c := range b {
		h ^= uint64(c)
		h *= prime64
	}
	return h
}

func decodeReadOnlyOpcodesCached(code []byte) (opcodes, motionOps []*core.OpCode, ok bool) {
	if len(code) == 0 {
		return nil, nil, false
	}
	var h uint64
	var ptr *atomic.Pointer[cachedReadOnlyOpcodes]
	if len(code) <= readOnlyOpcodeCacheMaxPC {
		h = fnv64aBytes(code)
		ptr = &readOnlyOpcodeCache[h&(readOnlyOpcodeCacheSlots-1)]
	} else if len(code) <= readOnlyOpcodeLargeCacheMaxPC {
		h = fnv64aBytes(code)
		ptr = &readOnlyOpcodeLargeCache[h&(readOnlyOpcodeLargeCacheSlots-1)]
	}
	if ptr != nil {
		if e := ptr.Load(); e != nil && e.hash == h && len(e.raw) == len(code) && bytes.Equal(e.raw, code) {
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
	if ptr != nil {
		rawCopy := make([]byte, len(code))
		copy(rawCopy, code)
		ptr.Store(&cachedReadOnlyOpcodes{
			hash:      h,
			raw:       rawCopy,
			opcodes:   ops,
			motionOps: motion,
			err:       err,
		})
	}
	return ops, motion, err == nil
}

func summarizeLambdaMethodOpcodesCached(code []byte) *lambdaMethodOpcodeSummary {
	if len(code) == 0 || len(code) > lambdaSummaryLargeMaxPC {
		return invalidLambdaOpcodeSummary
	}
	h := fnv64aBytes(code)
	var ptr *atomic.Pointer[lambdaMethodOpcodeSummary]
	if len(code) <= lambdaSummarySmallMaxPC {
		ptr = &lambdaSummarySmallCache[h&(lambdaSummarySmallSlots-1)]
	} else {
		ptr = &lambdaSummaryLargeCache[h&(lambdaSummaryLargeSlots-1)]
	}
	if e := ptr.Load(); e != nil && e.hash == h && len(e.raw) == len(code) && bytes.Equal(e.raw, code) {
		return e
	}
	var events []lambdaSummaryEvent
	motionCount, err := core.ScanBytecodeMotion(code, func(opIndex int, opcode int, pc uint16, isWide bool, data []byte) {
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
				slot:    int32(core.StoreSlotFromRaw(opcode, isWide, data)),
			})
		}
	})
	rawCopy := make([]byte, len(code))
	copy(rawCopy, code)
	entry := &lambdaMethodOpcodeSummary{
		hash:        h,
		raw:         rawCopy,
		motionCount: motionCount,
		valid:       err == nil,
	}
	if err == nil {
		entry.events = events
	}
	ptr.Store(entry)
	return entry
}
