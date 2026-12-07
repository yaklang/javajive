package lower

import (
	"bytes"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/dex2jar/ir"
	"github.com/yaklang/javajive/dex2jar/model"
)

// TestMonomorphicBits32CopyConvertsLiveSlot verifies that emitBits32Copy never
// reads an uninitialized or stale opposite-kind companion slot when the move
// source holds a monomorphic Int or Float value and also has a companion slot
// for the other 32-bit kind.
func TestMonomorphicBits32CopyConvertsLiveSlot(t *testing.T) {
	t.Run("int-source-with-float-companion", func(t *testing.T) {
		builder := classfilebuilder.NewClass("dex/MonomorphicIntMove", "java/lang/Object", 0x0001)
		method := builder.AddMethod(0x0009, "f", "()V")
		code := method.Code()

		insn := ir.Instruction{Offset: 0, Opcode: 0x01, Regs: []uint16{1, 0}}
		m := &ir.Method{
			Instructions:   []ir.Instruction{insn},
			CategoryStride: 2,
			Categories: []ir.Category{
				{Kind: ir.Int},
				{Kind: ir.Unknown},
			},
			Definitions: []ir.Definition{
				{Register: 1, Category: ir.Category{Kind: ir.Bits32}},
			},
		}
		l := &methodLowerer{
			method:  m,
			builder: builder,
			code:    code,
			index:   0,
			polySlots: map[polySlotKey]uint16{
				{reg: 0, kind: classfilebuilder.IntLocal}:   10,
				{reg: 0, kind: classfilebuilder.FloatLocal}: 11, // uninitialized at this PC
				{reg: 1, kind: classfilebuilder.IntLocal}:   12,
				{reg: 1, kind: classfilebuilder.FloatLocal}: 13,
			},
			registerDescriptor: []string{"", ""},
		}

		if err := l.emitBits32Copy(&insn, 0, 13, ir.Int, classfilebuilder.FloatLocal, classfilebuilder.IntLocal); err != nil {
			t.Fatalf("emitBits32Copy failed: %v", err)
		}
		code.Emit(classfilebuilder.RETURN)
		raw, err := builder.Bytes()
		if err != nil {
			t.Fatalf("builder.Bytes failed: %v", err)
		}
		if !bytes.Contains(raw, []byte("intBitsToFloat")) {
			t.Fatalf("expected Float.intBitsToFloat conversion for monomorphic ir.Int source")
		}
		// Must load slot 10 (ILOAD 10 = 0x15 0x0a), NOT slot 11 (FLOAD 11 = 0x17 0x0b).
		if bytes.Contains(raw, []byte{0x17, 0x0b}) {
			t.Fatalf("emitted forbidden fload 11 on uninitialized FloatLocal companion slot")
		}
		if !bytes.Contains(raw, []byte{0x15, 0x0a}) {
			t.Fatalf("expected iload 10 on live IntLocal slot")
		}
	})

	t.Run("float-source-with-int-companion", func(t *testing.T) {
		builder := classfilebuilder.NewClass("dex/MonomorphicFloatMove", "java/lang/Object", 0x0001)
		method := builder.AddMethod(0x0009, "f", "()V")
		code := method.Code()

		insn := ir.Instruction{Offset: 0, Opcode: 0x01, Regs: []uint16{1, 0}}
		m := &ir.Method{
			Instructions:   []ir.Instruction{insn},
			CategoryStride: 2,
			Categories: []ir.Category{
				{Kind: ir.Float},
				{Kind: ir.Unknown},
			},
			Definitions: []ir.Definition{
				{Register: 1, Category: ir.Category{Kind: ir.Bits32}},
			},
		}
		l := &methodLowerer{
			method:  m,
			builder: builder,
			code:    code,
			index:   0,
			polySlots: map[polySlotKey]uint16{
				{reg: 0, kind: classfilebuilder.IntLocal}:   10, // uninitialized at this PC
				{reg: 0, kind: classfilebuilder.FloatLocal}: 11,
				{reg: 1, kind: classfilebuilder.IntLocal}:   12,
				{reg: 1, kind: classfilebuilder.FloatLocal}: 13,
			},
			registerDescriptor: []string{"", ""},
		}

		if err := l.emitBits32Copy(&insn, 0, 12, ir.Float, classfilebuilder.IntLocal, classfilebuilder.FloatLocal); err != nil {
			t.Fatalf("emitBits32Copy failed: %v", err)
		}
		code.Emit(classfilebuilder.RETURN)
		raw, err := builder.Bytes()
		if err != nil {
			t.Fatalf("builder.Bytes failed: %v", err)
		}
		if !bytes.Contains(raw, []byte("floatToRawIntBits")) {
			t.Fatalf("expected Float.floatToRawIntBits conversion for monomorphic ir.Float source")
		}
		// Must load slot 11 (FLOAD 11 = 0x17 0x0b), NOT slot 10 (ILOAD 10 = 0x15 0x0a).
		if bytes.Contains(raw, []byte{0x15, 0x0a}) {
			t.Fatalf("emitted forbidden iload 10 on uninitialized IntLocal companion slot")
		}
		if !bytes.Contains(raw, []byte{0x17, 0x0b}) {
			t.Fatalf("expected fload 11 on live FloatLocal slot")
		}
	})

	t.Run("stackmap-transfer-ignores-uninit-opposite-companion", func(t *testing.T) {
		insn := ir.Instruction{Offset: 0, Opcode: 0x01, Regs: []uint16{1, 0}}
		m := &ir.Method{
			Instructions:   []ir.Instruction{insn},
			Blocks:         []ir.Block{{ID: 0, Start: 0, Reachable: true, Instructions: []int{0}}},
			CategoryStride: 2,
			Categories: []ir.Category{
				{Kind: ir.Int},
				{Kind: ir.Unknown},
			},
			Definitions: []ir.Definition{
				{Register: 1, Category: ir.Category{Kind: ir.Bits32}},
			},
		}
		l := &methodLowerer{
			method:          m,
			delegationIndex: -1,
			hierarchy:       map[string]*model.Class{},
			polySlots: map[polySlotKey]uint16{
				{reg: 0, kind: classfilebuilder.IntLocal}:   0,
				{reg: 0, kind: classfilebuilder.FloatLocal}: 1,
				{reg: 1, kind: classfilebuilder.IntLocal}:   2,
				{reg: 1, kind: classfilebuilder.FloatLocal}: 3,
			},
		}
		frame := slotFrame{
			{vt: classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyInt}},
			topSlotEntry(), // Float companion of v0 is Top (uninitialized)
			topSlotEntry(),
			topSlotEntry(),
		}
		l.transferSlotFrame(0, 0, frame, nil, nil)
		if frame[2].vt.Tag != classfilebuilder.VerifyInt {
			t.Fatalf("dst IntLocal slot 2 = %+v, want VerifyInt", frame[2].vt)
		}
		if frame[3].vt.Tag != classfilebuilder.VerifyFloat {
			t.Fatalf("dst FloatLocal slot 3 = %+v, want VerifyFloat", frame[3].vt)
		}
	})
}
