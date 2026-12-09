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

func TestCompareEdgeIDLexExhaustiveBoundaryPairs(t *testing.T) {
	u16Vals := []InstrID{0, 1, 9, 10, 11, 99, 100, 999, 1000, 9999, 10000, 65535}
	kinds := []core.EdgeKind{0, 1, 9, 10, 255}
	i32Vals := []int32{-2147483648, -100, -10, -2, -1, 0, 1, 9, 10, 99, 100, 2147483647}
	handlers := []int{-10, -1, 0, 1, 9, 10, 99, 100}

	check := func(a, b EdgeID) {
		t.Helper()
		got := CompareEdgeIDLex(a, b)
		want := strings.Compare(a.String(), b.String())
		if (got < 0) != (want < 0) || (got > 0) != (want > 0) {
			t.Fatalf("CompareEdgeIDLex(%+v, %+v) = %d (str %q vs %q), want sign %d", a, b, got, a.String(), b.String(), want)
		}
	}

	// Differing From
	for _, x := range u16Vals {
		for _, y := range u16Vals {
			check(EdgeID{From: x, To: 1}, EdgeID{From: y, To: 99})
		}
	}
	// Equal From, differing To
	for _, x := range u16Vals {
		for _, y := range u16Vals {
			check(EdgeID{From: 10, To: x, Kind: 1}, EdgeID{From: 10, To: y, Kind: 9})
		}
	}
	// Equal From/To, differing Kind
	for _, x := range kinds {
		for _, y := range kinds {
			check(EdgeID{From: 10, To: 20, Kind: x, CaseValue: -1}, EdgeID{From: 10, To: 20, Kind: y, CaseValue: 10})
		}
	}
	// Equal From/To/Kind, differing CaseValue
	for _, x := range i32Vals {
		for _, y := range i32Vals {
			check(EdgeID{From: 10, To: 20, Kind: 3, CaseValue: x, HandlerOrder: 0}, EdgeID{From: 10, To: 20, Kind: 3, CaseValue: y, HandlerOrder: 10})
		}
	}
	// Equal From/To/Kind/CaseValue, differing HandlerOrder
	for _, x := range handlers {
		for _, y := range handlers {
			check(EdgeID{From: 10, To: 20, Kind: 3, CaseValue: 5, HandlerOrder: x}, EdgeID{From: 10, To: 20, Kind: 3, CaseValue: 5, HandlerOrder: y})
		}
	}
}
