package ir

import (
	"fmt"
	"math"

	"github.com/yaklang/javajive/dex2jar/model"
)

// Decode decodes code units exactly, retaining DEX code-unit offsets and
// format widths. Semantic subset validation is performed by Build.
func Decode(code *model.Code, ctx Context) ([]Instruction, error) {
	instructions, _, err := decodeInto(code, ctx, nil, nil)
	return instructions, err
}

// DecodeInto decodes code units into reusable instruction and register backing
// slices, returning the updated slices for subsequent calls.
func DecodeInto(code *model.Code, ctx Context, instrBuf []Instruction, regBuf []uint16) ([]Instruction, []uint16, error) {
	return decodeInto(code, ctx, instrBuf, regBuf)
}

func decodeInto(code *model.Code, ctx Context, instrBuf []Instruction, regBuf []uint16) ([]Instruction, []uint16, error) {
	if code == nil {
		return nil, regBuf, diagnostic(ctx, nil, "code", fmt.Errorf("nil code item"))
	}
	words := code.Instructions
	if uint64(len(words)) > math.MaxUint32 {
		return nil, regBuf, diagnostic(ctx, nil, "code", fmt.Errorf("instruction stream has %d code units; maximum addressable size is %d", len(words), uint64(math.MaxUint32)))
	}
	capHint := len(words)/2 + 4
	if capHint > len(words) {
		capHint = len(words)
	}
	var instructions []Instruction
	if cap(instrBuf) >= capHint {
		instructions = instrBuf[:0]
	} else {
		instructions = make([]Instruction, 0, capHint)
	}
	// Pack small per-instruction register lists into one contiguous backing slab
	// with 3-index caps so append on any instruction cannot alias a neighbor.
	var regSlab []uint16
	if cap(regBuf) >= capHint*2 {
		regSlab = regBuf[:0]
	} else {
		regSlab = make([]uint16, 0, capHint*2)
	}
	pushRegs := func(regs ...uint16) []uint16 {
		start := len(regSlab)
		regSlab = append(regSlab, regs...)
		end := len(regSlab)
		return regSlab[start:end:end]
	}
	for offset := uint32(0); offset < uint32(len(words)); {
		word := words[offset]
		opcode := byte(word)
		if opcode == 0 && word>>8 >= 1 && word>>8 <= 3 {
			// Payloads are data, not executable instructions: skip them and let
			// the switch that references the payload decode its contents.
			width, err := payloadUnits(words, offset, ctx)
			if err != nil {
				return instructions, regSlab, err
			}
			offset += width
			continue
		}
		info, known := opcodeTable[opcode]
		if !known {
			return instructions, regSlab, diagnostic(ctx, &Instruction{Offset: offset, Opcode: opcode, Name: "unknown"}, "", fmt.Errorf("unknown DEX 035 opcode"))
		}
		if uint64(offset)+uint64(info.width) > uint64(len(words)) {
			return instructions, regSlab, diagnostic(ctx, &Instruction{Offset: offset, Opcode: opcode, Name: info.name}, "", fmt.Errorf("truncated %s instruction: need %d code units, have %d", info.format, info.width, uint32(len(words))-offset))
		}
		instruction := Instruction{Offset: offset, Opcode: opcode, Name: info.name, Format: info.format, Width: info.width, Target: -1}
		switch info.format {
		case "10x":
			if word>>8 != 0 {
				return instructions, regSlab, diagnostic(ctx, &instruction, "", fmt.Errorf("reserved high byte is non-zero"))
			}
		case "12x":
			instruction.Regs = pushRegs(uint16((word>>8)&0xf), uint16(word>>12))
		case "11x":
			instruction.Regs = pushRegs(word >> 8)
		case "11n":
			instruction.Regs = pushRegs(uint16((word >> 8) & 0xf))
			instruction.Literal = int64(int8((word>>12)<<4) >> 4)
		case "22x":
			instruction.Regs = pushRegs(word>>8, words[offset+1])
		case "32x":
			if word>>8 != 0 {
				return instructions, regSlab, diagnostic(ctx, &instruction, "", fmt.Errorf("reserved high byte is non-zero"))
			}
			instruction.Regs = pushRegs(words[offset+1], words[offset+2])
		case "21s":
			instruction.Regs = pushRegs(word >> 8)
			instruction.Literal = int64(int16(words[offset+1]))
		case "31i":
			instruction.Regs = pushRegs(word >> 8)
			instruction.Literal = int64(int32(uint32(words[offset+1]) | uint32(words[offset+2])<<16))
		case "51l":
			instruction.Regs = pushRegs(word >> 8)
			instruction.Literal = int64(uint64(words[offset+1]) | uint64(words[offset+2])<<16 | uint64(words[offset+3])<<32 | uint64(words[offset+4])<<48)
		case "21h":
			instruction.Regs = pushRegs(word >> 8)
			if opcode == 0x19 {
				instruction.Literal = int64(int16(words[offset+1])) << 48
			} else {
				instruction.Literal = int64(int32(uint32(words[offset+1]) << 16))
			}
		case "21c":
			instruction.Regs = pushRegs(word >> 8)
			instruction.Index = uint32(words[offset+1])
		case "31c":
			instruction.Regs = pushRegs(word >> 8)
			instruction.Index = uint32(words[offset+1]) | uint32(words[offset+2])<<16
		case "22c":
			instruction.Regs = pushRegs(uint16((word>>8)&0xf), uint16(word>>12))
			instruction.Index = uint32(words[offset+1])
		case "23x":
			w1 := words[offset+1]
			instruction.Regs = pushRegs(word>>8, uint16(byte(w1)), uint16(byte(w1>>8)))
		case "10t":
			instruction.Target = int64(offset) + int64(int8(word>>8))
		case "20t":
			if word>>8 != 0 {
				return instructions, regSlab, diagnostic(ctx, &instruction, "", fmt.Errorf("reserved high byte is non-zero"))
			}
			instruction.Target = int64(offset) + int64(int16(words[offset+1]))
		case "30t":
			if word>>8 != 0 {
				return instructions, regSlab, diagnostic(ctx, &instruction, "", fmt.Errorf("reserved high byte is non-zero"))
			}
			instruction.Target = int64(offset) + int64(int32(uint32(words[offset+1])|uint32(words[offset+2])<<16))
		case "21t":
			instruction.Regs = pushRegs(word >> 8)
			instruction.Target = int64(offset) + int64(int16(words[offset+1]))
		case "22t":
			instruction.Regs = pushRegs(uint16((word>>8)&0xf), uint16(word>>12))
			instruction.Target = int64(offset) + int64(int16(words[offset+1]))
		case "22s":
			instruction.Regs = pushRegs(uint16((word>>8)&0xf), uint16(word>>12))
			instruction.Literal = int64(int16(words[offset+1]))
		case "22b":
			w1 := words[offset+1]
			instruction.Regs = pushRegs(word>>8, uint16(byte(w1)))
			instruction.Literal = int64(int8(w1 >> 8))
		case "35c":
			count := int(word >> 12)
			if count > 5 {
				return instructions, regSlab, diagnostic(ctx, &instruction, "", fmt.Errorf("register count %d exceeds format limit", count))
			}
			instruction.Index = uint32(words[offset+1])
			packed := words[offset+2]
			registers := [5]uint16{uint16(packed & 0xf), uint16((packed >> 4) & 0xf), uint16((packed >> 8) & 0xf), uint16(packed >> 12), uint16((word >> 8) & 0xf)}
			if count > 0 {
				instruction.Regs = pushRegs(registers[:count]...)
			}
		case "3rc":
			count := uint32(word >> 8)
			first := uint32(words[offset+2])
			if first+count > math.MaxUint16+1 {
				return instructions, regSlab, diagnostic(ctx, &instruction, "", fmt.Errorf("register range v%d..v%d overflows v65535", first, first+count-1))
			}
			instruction.Index = uint32(words[offset+1])
			start := len(regSlab)
			for i := uint32(0); i < count; i++ {
				regSlab = append(regSlab, uint16(first+i))
			}
			end := len(regSlab)
			instruction.Regs = regSlab[start:end:end]
		case "31t":
			instruction.Regs = pushRegs(word >> 8)
			instruction.Target = int64(offset) + int64(int32(uint32(words[offset+1])|uint32(words[offset+2])<<16))
			if opcode == 0x2b || opcode == 0x2c {
				targets, keys, firstKey, err := decodeSwitchPayload(words, instruction.Target, offset, opcode == 0x2c)
				if err != nil {
					return instructions, regSlab, diagnostic(ctx, &instruction, "", err)
				}
				instruction.Targets, instruction.Keys, instruction.FirstKey = targets, keys, firstKey
			}
			if opcode == 0x26 {
				data, width, err := decodeFillArrayPayload(words, instruction.Target)
				if err != nil {
					return instructions, regSlab, diagnostic(ctx, &instruction, "", err)
				}
				instruction.Data, instruction.DataWidth = data, width
			}
		case "45cc":
			count := int(word >> 12)
			if count < 1 || count > 5 {
				return instructions, regSlab, diagnostic(ctx, &instruction, "", fmt.Errorf("register count %d is outside 45cc limit 1..5", count))
			}
			instruction.Index = uint32(words[offset+1])
			packed := words[offset+2]
			registers := [5]uint16{uint16(packed & 0xf), uint16((packed >> 4) & 0xf), uint16((packed >> 8) & 0xf), uint16(packed >> 12), uint16((word >> 8) & 0xf)}
			instruction.Regs = pushRegs(registers[:count]...)
			instruction.ProtoIndex = uint32(words[offset+3])
		case "4rcc":
			count := uint32(word >> 8)
			if count < 1 {
				return instructions, regSlab, diagnostic(ctx, &instruction, "", fmt.Errorf("register count %d is below 4rcc minimum 1", count))
			}
			first := uint32(words[offset+2])
			if first+count > math.MaxUint16+1 {
				return instructions, regSlab, diagnostic(ctx, &instruction, "", fmt.Errorf("register range v%d..v%d overflows v65535", first, first+count-1))
			}
			instruction.Index = uint32(words[offset+1])
			instruction.ProtoIndex = uint32(words[offset+3])
			start := len(regSlab)
			for i := uint32(0); i < count; i++ {
				regSlab = append(regSlab, uint16(first+i))
			}
			end := len(regSlab)
			instruction.Regs = regSlab[start:end:end]
		default:
			return instructions, regSlab, diagnostic(ctx, &instruction, "", fmt.Errorf("decoder has no implementation for format %s", info.format))
		}
		if patched, ok := code.PatchedMethods[offset]; ok {
			instruction.Index = patched
		}
		if extra, ok := code.PatchedNullArgs[offset]; ok && extra > 0 {
			instruction.ExtraNullArgs = extra
		}
		instructions = append(instructions, instruction)
		offset += uint32(info.width)
	}
	return instructions, regSlab, nil
}

// ScanOpcodeIndices walks code units without allocating []Instruction or
// register slices, invoking visit with each instruction's offset, opcode, and
// resolved constant-pool index (including PatchedMethods overrides).
func ScanOpcodeIndices(code *model.Code, ctx Context, visit func(offset uint32, opcode byte, index uint32) bool) error {
	if code == nil {
		return diagnostic(ctx, nil, "code", fmt.Errorf("nil code item"))
	}
	words := code.Instructions
	if uint64(len(words)) > math.MaxUint32 {
		return diagnostic(ctx, nil, "code", fmt.Errorf("instruction stream has %d code units; maximum addressable size is %d", len(words), uint64(math.MaxUint32)))
	}
	hasPatches := len(code.PatchedMethods) > 0
	for offset := uint32(0); offset < uint32(len(words)); {
		word := words[offset]
		opcode := byte(word)
		if opcode == 0 && word>>8 >= 1 && word>>8 <= 3 {
			width, err := payloadUnits(words, offset, ctx)
			if err != nil {
				return err
			}
			offset += width
			continue
		}
		info, known := opcodeTable[opcode]
		if !known {
			return diagnostic(ctx, &Instruction{Offset: offset, Opcode: opcode, Name: "unknown"}, "", fmt.Errorf("unknown DEX 035 opcode"))
		}
		if uint64(offset)+uint64(info.width) > uint64(len(words)) {
			return diagnostic(ctx, &Instruction{Offset: offset, Opcode: opcode, Name: info.name}, "", fmt.Errorf("truncated %s instruction: need %d code units, have %d", info.format, info.width, uint32(len(words))-offset))
		}
		var idx uint32
		switch info.format {
		case "10x", "32x", "20t", "30t":
			if word>>8 != 0 {
				return diagnostic(ctx, &Instruction{Offset: offset, Opcode: opcode, Name: info.name, Format: info.format, Width: info.width}, "", fmt.Errorf("reserved high byte is non-zero"))
			}
		case "21c", "22c":
			idx = uint32(words[offset+1])
		case "31c":
			idx = uint32(words[offset+1]) | uint32(words[offset+2])<<16
		case "35c":
			if int(word>>12) > 5 {
				return diagnostic(ctx, &Instruction{Offset: offset, Opcode: opcode, Name: info.name, Format: info.format, Width: info.width}, "", fmt.Errorf("register count %d exceeds format limit", int(word>>12)))
			}
			idx = uint32(words[offset+1])
		case "3rc":
			if uint32(words[offset+2])+uint32(word>>8) > math.MaxUint16+1 {
				return diagnostic(ctx, &Instruction{Offset: offset, Opcode: opcode, Name: info.name, Format: info.format, Width: info.width}, "", fmt.Errorf("register range overflows v65535"))
			}
			idx = uint32(words[offset+1])
		case "45cc":
			count := int(word >> 12)
			if count < 1 || count > 5 {
				return diagnostic(ctx, &Instruction{Offset: offset, Opcode: opcode, Name: info.name, Format: info.format, Width: info.width}, "", fmt.Errorf("register count %d is outside 45cc limit 1..5", count))
			}
			idx = uint32(words[offset+1])
		case "4rcc":
			count := uint32(word >> 8)
			if count < 1 {
				return diagnostic(ctx, &Instruction{Offset: offset, Opcode: opcode, Name: info.name, Format: info.format, Width: info.width}, "", fmt.Errorf("register count %d is below 4rcc minimum 1", count))
			}
			if uint32(words[offset+2])+count > math.MaxUint16+1 {
				return diagnostic(ctx, &Instruction{Offset: offset, Opcode: opcode, Name: info.name, Format: info.format, Width: info.width}, "", fmt.Errorf("register range overflows v65535"))
			}
			idx = uint32(words[offset+1])
		}
		if hasPatches {
			if patched, ok := code.PatchedMethods[offset]; ok {
				idx = patched
			}
		}
		if !visit(offset, opcode, idx) {
			return nil
		}
		offset += uint32(info.width)
	}
	return nil
}
