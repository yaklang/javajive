package core

import (
	"testing"
)

func TestLongtailR29JSRInlineStopsCatchAllBeforeInlinedFinallyAndDropsVacuousSelfHandler(t *testing.T) {
	// Pre-Java-6 try/finally layout with an outer enclosing catch:
	//   0: iconst_1
	//   1: istore_0
	//   2: jsr +12        (target 14, retOff 5)
	//   5: goto +15       (target 20: normal return)
	//   8: astore_1       (catch-any handler for [0, 5) and vacuous self-range [8, 12))
	//   9: jsr +5         (target 14, retOff 12)
	//  12: aload_1
	//  13: athrow         (unconditional transfer immediately preceding subroutine entry!)
	//  14: astore_2       (subroutine entry)
	//  15: iinc 0, 1      (finally body: 3 bytes 15..17)
	//  18: ret 2          (subroutine exit: 2 bytes 18..19)
	//  20: iload_0
	//  21: ireturn
	//  22: astore_3       (outer typed catch covering [0, 20), genuinely enclosing subroutine 14..18)
	//  23: iconst_0
	//  24: ireturn
	codeVacuous := []byte{
		OP_ICONST_1, OP_ISTORE_0,
		OP_JSR, 0, 12,
		OP_GOTO, 0, 15,
		OP_ASTORE_1,
		OP_JSR, 0, 5,
		OP_ALOAD_1,
		OP_ATHROW,
		OP_ASTORE_2,
		OP_IINC, 0, 1,
		OP_RET, 2,
		OP_ILOAD_0,
		OP_IRETURN,
		OP_ASTORE_3,
		OP_ICONST_0,
		OP_IRETURN,
	}

	d := NewDecompiler(codeVacuous, nil)
	d.ExceptionTable = []*ExceptionTableEntry{
		{StartPc: 0, EndPc: 5, HandlerPc: 8, CatchType: 0},   // normal try ending at jsr returnSite
		{StartPc: 8, EndPc: 12, HandlerPc: 8, CatchType: 0},  // vacuous self-handler ending at handler jsr returnSite
		{StartPc: 0, EndPc: 20, HandlerPc: 22, CatchType: 7}, // outer typed catch enclosing subroutine [14..18]
	}
	if err := d.ParseOpcode(); err != nil {
		t.Fatalf("ParseOpcode: %v", err)
	}
	if err := d.inlineJSRSubroutines(); err != nil {
		t.Fatalf("inlineJSRSubroutines: %v", err)
	}
	if len(d.ExceptionTable) != 2 {
		t.Fatalf("expected vacuous self-handler to be pruned leaving 2 entries, got %d: %+v", len(d.ExceptionTable), d.ExceptionTable)
	}
	// Entry 0 (catch-any) must end at the first inlined finally instruction (offset 2: iinc),
	// NOT after the inlined finally body (offset 8: goto).
	catchAny := d.ExceptionTable[0]
	if catchAny.CatchType != 0 || catchAny.StartPc != 0 || catchAny.EndPc != 2 {
		t.Fatalf("expected catch-any range [0, 2) stopping before inlined finally body, got [%d, %d) handler=%d",
			catchAny.StartPc, catchAny.EndPc, catchAny.HandlerPc)
	}
	// Entry 1 (outer typed catch) genuinely enclosed the subroutine and must still span across inlined sites.
	outerTyped := d.ExceptionTable[1]
	if outerTyped.CatchType != 7 || outerTyped.StartPc != 0 || outerTyped.EndPc <= catchAny.HandlerPc {
		t.Fatalf("expected outer typed catch to span across inlined sites, got [%d, %d) handler=%d",
			outerTyped.StartPc, outerTyped.EndPc, outerTyped.HandlerPc)
	}
	if _, err := d.buildSemanticCFG(); err != nil {
		t.Fatalf("buildSemanticCFG on codeVacuous: %v", err)
	}
}

func TestLongtailR29DecodeOpcodesExactPrecountAndSingleDataArena(t *testing.T) {
	// Combine 0-arg, 1-byte, WIDE iload, WIDE iinc, lookupswitch (negative key), and tableswitch.
	code := []byte{
		OP_ICONST_0,   // pc 0 (len 1)
		OP_BIPUSH, 42, // pc 1 (len 2, data 1)
		OP_WIDE, OP_ILOAD, 0, 5, // pc 3 (len 4, data 2)
		OP_WIDE, OP_IINC, 0, 5, 0, 10, // pc 7 (len 6, data 4)
		// pc 13: lookupswitch -> (13+1)%4 == 2 -> 2 pad bytes at 14,15
		OP_LOOKUPSWITCH, 0, 0,
		0, 0, 0, 27, // default +27 -> pc 40
		0, 0, 0, 1, // 1 pair
		0xFF, 0xFF, 0xFF, 0xFB, // key = -5
		0, 0, 0, 27, // target +27 -> pc 40
		// pc 32: tableswitch -> (32+1)%4 == 1 -> 3 pad bytes at 33,34,35
		OP_TABLESWITCH, 0, 0, 0,
		0, 0, 0, 24, // default +24 -> pc 56
		0, 0, 0, 1, // low = 1
		0, 0, 0, 2, // high = 2
		0, 0, 0, 24, // case 1 -> pc 56
		0, 0, 0, 24, // case 2 -> pc 56
		OP_IRETURN, // pc 56
	}
	wantOps, wantData, ok := countDecodedOpcodes(code)
	if !ok || wantOps != 8 || wantData != 7 {
		t.Fatalf("countDecodedOpcodes = (%d, %d, %v), want (8, 7, true)", wantOps, wantData, ok)
	}
	ops, offMap, _, err := decodeOpcodes(code, true)
	if err != nil {
		t.Fatalf("decodeOpcodes: %v", err)
	}
	if len(ops) != wantOps || cap(ops) != wantOps || len(offMap) != wantOps-1 {
		t.Fatalf("decoded len=%d cap=%d map=%d, want exact %d", len(ops), cap(ops), len(offMap), wantOps)
	}
	// Verify 3-index slice isolation: appending to ops[2].Data cannot corrupt ops[3].Data.
	beforeNext := append([]byte(nil), ops[3].Data...)
	if cap(ops[2].Data) != len(ops[2].Data) {
		t.Fatalf("expected 3-index capped operand slice, got len=%d cap=%d", len(ops[2].Data), cap(ops[2].Data))
	}
	_ = append(ops[2].Data, 0xEE)
	for i := range beforeNext {
		if ops[3].Data[i] != beforeNext[i] {
			t.Fatalf("appending to operand slice mutated neighbor: got %v want %v", ops[3].Data, beforeNext)
		}
	}

	// Malformed inputs must fail closed identically.
	for _, bad := range [][]byte{
		{OP_WIDE},
		{OP_WIDE, OP_RETURN},
		{OP_BIPUSH},
		{0xFE},
	} {
		if _, _, ok := countDecodedOpcodes(bad); ok {
			t.Fatalf("expected countDecodedOpcodes(%x) to reject malformed bytecode", bad)
		}
		if _, _, _, err := decodeOpcodes(bad, true); err == nil {
			t.Fatalf("expected decodeOpcodes(%x) to return error", bad)
		}
	}
}
