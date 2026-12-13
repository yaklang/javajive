package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestStackCarriedMonitorCleanupCatchAndDispatchFold(t *testing.T) {
	// Bytecode for synchronized(arg0) { return arg1; } using stack-carried
	// exception cleanup (aload_2; monitorexit; athrow):
	//   0: aload_0
	//   1: dup
	//   2: astore_2
	//   3: monitorenter
	//   4: iload_1
	//   5: aload_2
	//   6: monitorexit
	//   7: ireturn
	//   8: aload_2
	//   9: monitorexit
	//  10: athrow
	code := []byte{
		OP_ALOAD_0, OP_DUP, OP_ASTORE_2, OP_MONITORENTER,
		OP_ILOAD_1, OP_ALOAD_2, OP_MONITOREXIT, OP_IRETURN,
		OP_ALOAD_2, OP_MONITOREXIT, OP_ATHROW,
	}
	table := []*ExceptionTableEntry{
		{StartPc: 4, EndPc: 7, HandlerPc: 8, CatchType: 0},
		{StartPc: 8, EndPc: 10, HandlerPc: 8, CatchType: 0},
	}

	d := NewDecompiler(code, nil)
	d.ExceptionTable = table
	if err := d.ParseOpcode(); err != nil {
		t.Fatalf("ParseOpcode: %v", err)
	}
	g, err := d.buildSemanticCFG()
	if err != nil {
		t.Fatalf("buildSemanticCFG: %v", err)
	}
	d.semanticCFG = g

	handler := d.OpcodeByPC(8)
	if handler == nil {
		t.Fatal("missing handler at PC 8")
	}
	if !d.isStackMonitorCleanupCatch(handler) {
		t.Fatal("expected stack-carried monitor cleanup catch-all to be recognized")
	}
	if !d.privateCatchEntry(handler) {
		t.Fatal("expected privateCatchEntry to accept stack-carried monitor cleanup catch-all")
	}

	// Negative case 1: typed catch handler (CatchType != 0) must be rejected.
	dTyped := NewDecompiler(code, nil)
	dTyped.ExceptionTable = []*ExceptionTableEntry{
		{StartPc: 4, EndPc: 7, HandlerPc: 8, CatchType: 1},
		{StartPc: 8, EndPc: 10, HandlerPc: 8, CatchType: 1},
	}
	if err := dTyped.ParseOpcode(); err != nil {
		t.Fatalf("ParseOpcode(typed): %v", err)
	}
	gTyped, err := dTyped.buildSemanticCFG()
	if err != nil {
		t.Fatalf("buildSemanticCFG(typed): %v", err)
	}
	dTyped.semanticCFG = gTyped
	if dTyped.isStackMonitorCleanupCatch(dTyped.OpcodeByPC(8)) {
		t.Fatal("typed catch handler must not be treated as stack-carried monitor cleanup")
	}

	// Negative case 2: handler with a non-exception incoming edge must be rejected.
	edges := append([]SemanticEdge(nil), g.Edges...)
	edges = append(edges, SemanticEdge{From: d.OpcodeByPC(4), To: handler, Kind: EdgeTaken})
	incoming := make(map[*OpCode][]int, len(g.incoming))
	for k, v := range g.incoming {
		incoming[k] = append([]int(nil), v...)
	}
	incoming[handler] = append(incoming[handler], len(edges)-1)
	d.semanticCFG = &SemanticCFG{Edges: edges, incoming: incoming, outgoing: g.outgoing}
	if d.privateCatchEntry(handler) {
		t.Fatal("handler with normal jump incoming edge must be rejected by privateCatchEntry")
	}
	d.semanticCFG = g

	// Full ParseStatement() must not force PerSite dispatch for a reducible
	// method with stack-carried monitor cleanup.
	dFull := NewDecompiler(code, func(int) values.JavaValue { return nil })
	dFull.FunctionContext.IsStatic = true
	dFull.FunctionContext.ClassName, dFull.FunctionContext.FunctionName = "MonitorDemo", "read"
	dFull.FunctionContext.CurrentMethodDesc = "(Ljava/lang/Object;I)I"
	dFull.FunctionType = types.NewJavaFuncType(
		"(Ljava/lang/Object;I)I",
		[]types.JavaType{types.NewJavaClass("java/lang/Object"), types.NewJavaPrimer(types.JavaInteger)},
		types.NewJavaPrimer(types.JavaInteger),
	)
	dFull.ExceptionTable = table
	if err := dFull.ParseStatement(); err != nil {
		t.Fatalf("ParseStatement() failed on stack-carried monitor cleanup: %v", err)
	}
	if in := dFull.StructuringInput(); in != nil && in.PerSite {
		t.Fatal("stack-carried monitor cleanup unexpectedly forced PerSite structuring")
	}
}

func TestScanBytecodeMatchesDecodeAndStopsEarly(t *testing.T) {
	// Covers NOP, regular ops, wide iinc, tableswitch, lookupswitch.
	code := []byte{
		OP_NOP,
		OP_ALOAD_0,
		OP_WIDE, OP_IINC, 0x00, 0x02, 0x00, 0x01, // pc 2, wide iinc slot 2 by 1
		OP_ILOAD_1,                 // pc 8
		OP_TABLESWITCH, 0x00, 0x00, // pc 9, pad 2 -> pos 12
		0x00, 0x00, 0x00, 0x00, // default
		0x00, 0x00, 0x00, 0x01, // low=1
		0x00, 0x00, 0x00, 0x02, // high=2
		0x00, 0x00, 0x00, 0x00, // case 1
		0x00, 0x00, 0x00, 0x00, // case 2
		OP_LOOKUPSWITCH, 0x00, 0x00, 0x00, // pc 32, pad 3 -> pos 36
		0x00, 0x00, 0x00, 0x00, // default
		0x00, 0x00, 0x00, 0x01, // npairs=1
		0x00, 0x00, 0x00, 0x05, // key=5
		0x00, 0x00, 0x00, 0x00, // offset
		OP_RETURN, // pc 52
	}
	decoded, err := DecodeOpcodesReadOnly(code)
	if err != nil {
		t.Fatalf("DecodeOpcodesReadOnly: %v", err)
	}
	// Strip leading synthetic OP_START.
	want := decoded[1:]

	type item struct {
		op   int
		pc   uint16
		wide bool
	}
	var got []item
	if err := ScanBytecode(code, func(opcode int, pc uint16, isWide bool, data []byte) bool {
		got = append(got, item{op: opcode, pc: pc, wide: isWide})
		return true
	}); err != nil {
		t.Fatalf("ScanBytecode: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("ScanBytecode count = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].op != want[i].Instr.OpCode || got[i].pc != want[i].CurrentOffset || got[i].wide != want[i].IsWide {
			t.Fatalf("instr[%d] = %+v, want (op=%d pc=%d wide=%v)", i, got[i], want[i].Instr.OpCode, want[i].CurrentOffset, want[i].IsWide)
		}
	}

	// Early stop must halt scanning cleanly with nil error.
	visited := 0
	if err := ScanBytecode(code, func(opcode int, pc uint16, isWide bool, data []byte) bool {
		visited++
		return visited < 2
	}); err != nil || visited != 2 {
		t.Fatalf("early stop: visited=%d err=%v, want visited=2 err=nil", visited, err)
	}

	// Error cases match DecodeOpcodesReadOnly.
	for _, bad := range [][]byte{
		nil,
		{OP_WIDE},
		{OP_WIDE, OP_RETURN},
		{OP_PUTSTATIC, 0x00},
	} {
		if err := ScanBytecode(bad, nil); err == nil {
			t.Fatalf("ScanBytecode(%x) unexpectedly succeeded", bad)
		}
	}
}
