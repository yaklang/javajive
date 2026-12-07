package methodir

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestLongtailWave2EdgeIDLexAndInstrPtr(t *testing.T) {
	edges := []EdgeID{
		{From: 0, To: 1, Kind: core.EdgeFallthrough, CaseValue: 0, HandlerOrder: 0},
		{From: 9, To: 10, Kind: core.EdgeTaken, CaseValue: 0, HandlerOrder: 0},
		{From: 10, To: 2, Kind: core.EdgeCase, CaseValue: -1, HandlerOrder: 0},
		{From: 10, To: 2, Kind: core.EdgeCase, CaseValue: 9, HandlerOrder: 0},
		{From: 10, To: 2, Kind: core.EdgeCase, CaseValue: 10, HandlerOrder: 0},
		{From: 10, To: 2, Kind: core.EdgeException, CaseValue: 0, HandlerOrder: 2},
		{From: 10, To: 2, Kind: core.EdgeException, CaseValue: 0, HandlerOrder: 10},
	}
	for _, a := range edges {
		want := fmt.Sprintf("%d>%d:k%d:c%d:h%d", a.From, a.To, a.Kind, a.CaseValue, a.HandlerOrder)
		if got := a.String(); got != want {
			t.Fatalf("EdgeID.String() = %q, want %q", got, want)
		}
		for _, b := range edges {
			gotCmp := CompareEdgeIDLex(a, b)
			wantCmp := strings.Compare(a.String(), b.String())
			if (gotCmp < 0) != (wantCmp < 0) || (gotCmp > 0) != (wantCmp > 0) {
				t.Fatalf("CompareEdgeIDLex(%+v, %+v) = %d, want sign %d", a, b, gotCmp, wantCmp)
			}
		}
	}

	ir := &MethodIR{
		Instrs:     []Instr{{ID: 4, PC: 4, Opcode: core.OP_ICONST_1}},
		instrIndex: map[InstrID]int{4: 0},
	}
	ptr, ok := ir.InstrPtrByID(4)
	if !ok || ptr != &ir.Instrs[0] {
		t.Fatalf("InstrPtrByID(4) = (%p, %v), want %p", ptr, ok, &ir.Instrs[0])
	}
	if val, ok := ir.InstrByID(4); !ok || val.PC != 4 || val.Opcode != core.OP_ICONST_1 {
		t.Fatalf("InstrByID(4) = (%+v, %v)", val, ok)
	}
	if ptr, ok := ir.InstrPtrByID(99); ok || ptr != nil {
		t.Fatalf("InstrPtrByID(99) = (%p, %v), want (nil, false)", ptr, ok)
	}
}
