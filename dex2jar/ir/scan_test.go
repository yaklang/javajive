package ir

import (
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

func TestScanOpcodeIndicesMatchesDecodeAndZeroAllocs(t *testing.T) {
	// Exercise diverse formats: 10x(nop), 12x(move), 21c(new-instance), 31c(const-string/jumbo),
	// 22c(iget), 35c(invoke-static), 3rc(invoke-static/range), 45cc(invoke-polymorphic),
	// 4rcc(invoke-polymorphic/range), 10x(return-void), plus a packed-switch payload.
	code := &model.Code{
		RegistersSize: 8,
		InsSize:       2,
		OutsSize:      2,
		Instructions: []uint16{
			0x0000,         // 0: nop (10x)
			0x1001,         // 1: move v0, v1 (12x)
			0x0022, 0x0007, // 2: new-instance v0, type@7 (21c)
			0x011b, 0x0002, 0x0001, // 4: const-string/jumbo v1, string@0x10002 (31c)
			0x1052, 0x0009, // 7: iget v0, v1, field@9 (22c)
			0x1071, 0x0005, 0x0000, // 9: invoke-static {v0}, method@5 (35c)
			0x0277, 0x0006, 0x0000, // 12: invoke-static/range {v0..v1}, method@6 (3rc)
			0x10fa, 0x0008, 0x0000, 0x0003, // 15: invoke-polymorphic {v0}, method@8, proto@3 (45cc)
			0x01fb, 0x000a, 0x0000, 0x0004, // 19: invoke-polymorphic/range {v0}, method@10, proto@4 (4rcc)
			0x000e,                                         // 23: return-void (10x)
			0x0100, 0x0001, 0x0000, 0x0000, 0x0000, 0x0000, // 24: packed-switch-payload (size=1)
		},
		PatchedMethods: map[uint32]uint32{9: 42},
	}
	ctx := Context{Entry: "classes.dex", Class: "Ldex/Scan;", Method: "run"}
	decoded, err := Decode(code, ctx)
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	type item struct {
		offset uint32
		op     byte
		index  uint32
	}
	var got []item
	if err := ScanOpcodeIndices(code, ctx, func(offset uint32, opcode byte, index uint32) bool {
		got = append(got, item{offset, opcode, index})
		return true
	}); err != nil {
		t.Fatalf("ScanOpcodeIndices failed: %v", err)
	}
	if len(got) != len(decoded) {
		t.Fatalf("scanned %d instructions, Decode produced %d", len(got), len(decoded))
	}
	for i, ins := range decoded {
		if got[i].offset != ins.Offset || got[i].op != ins.Opcode || got[i].index != ins.Index {
			t.Fatalf("insn %d: scan=%+v decode={%d %x %d}", i, got[i], ins.Offset, ins.Opcode, ins.Index)
		}
	}

	// Verify 3-index regSlab isolation on Decode: appending to one Regs must not clobber neighbor.
	origNext := decoded[2].Regs[0]
	_ = append(decoded[1].Regs, 999)
	if decoded[2].Regs[0] != origNext {
		t.Fatalf("append on decoded[1].Regs mutated neighbor reg: got %d want %d", decoded[2].Regs[0], origNext)
	}

	// Verify early-stop works.
	stopped := 0
	if err := ScanOpcodeIndices(code, ctx, func(uint32, byte, uint32) bool {
		stopped++
		return stopped < 3
	}); err != nil || stopped != 3 {
		t.Fatalf("early stop: count=%d err=%v", stopped, err)
	}

	// Verify zero allocations on steady-state scan.
	if allocs := testing.AllocsPerRun(50, func() {
		_ = ScanOpcodeIndices(code, ctx, func(uint32, byte, uint32) bool { return true })
	}); allocs != 0 {
		t.Fatalf("ScanOpcodeIndices allocated %.1f times per run, want 0", allocs)
	}

	// Verify malformed inputs error consistently with Decode.
	for _, bad := range []*model.Code{
		nil,
		{Instructions: []uint16{0x0100}},                    // truncated payload
		{Instructions: []uint16{0x00ff, 0x0000}},            // valid 21c vs unknown below
		{Instructions: []uint16{0x003e}},                    // unknown opcode
		{Instructions: []uint16{0x0022}},                    // truncated 21c
		{Instructions: []uint16{0x010e}},                    // non-zero reserved high byte on 10x
		{Instructions: []uint16{0x6071, 0x0000, 0x0000}},    // 35c count > 5
		{Instructions: []uint16{0x0277, 0x0000, 0xffff}},    // 3rc register range overflow
		{Instructions: []uint16{0x00fa, 0x0000, 0x0000, 0}}, // 45cc count == 0
		{Instructions: []uint16{0x00fb, 0x0000, 0x0000, 0}}, // 4rcc count == 0
		{Instructions: []uint16{0x02fb, 0x0000, 0xffff, 0}}, // 4rcc range overflow
	} {
		_, decErr := Decode(bad, ctx)
		scanErr := ScanOpcodeIndices(bad, ctx, func(uint32, byte, uint32) bool { return true })
		if (decErr == nil) != (scanErr == nil) {
			t.Fatalf("error parity mismatch for %+v: decode=%v scan=%v", bad, decErr, scanErr)
		}
	}
}
