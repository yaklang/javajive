package ir

import (
	"fmt"
	"math"
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

func TestCompactCategoryTablePromotionAndAccess(t *testing.T) {
	m := &Method{
		Instructions:   make([]Instruction, 2),
		CategoryStride: 2,
	}
	m.resetCategoryTable(4, 2)
	intern := make(map[Category]uint32, 8)

	// Zero category interns to slot 0 without touching the map.
	if got := m.internCategory(Category{}, intern); got != 0 {
		t.Fatalf("intern(zero) = %d, want 0", got)
	}
	cInt := Category{Kind: Int}
	cLong := Category{Kind: Long}
	idInt := m.internCategory(cInt, intern)
	idLong := m.internCategory(cLong, intern)
	if idInt != 1 || idLong != 2 || m.internCategory(cInt, intern) != idInt {
		t.Fatalf("unexpected intern ids: int=%d long=%d", idInt, idLong)
	}
	m.setCategoryCell(0, idInt)
	m.setCategoryCell(1, idLong)
	if got := m.CategoryAt(0, 0); got != cInt {
		t.Fatalf("CategoryAt(0,0) = %+v, want %+v", got, cInt)
	}
	if got := m.CategoryAt(0, 1); got != cLong {
		t.Fatalf("CategoryAt(0,1) = %+v, want %+v", got, cLong)
	}

	// Exceed uint16 pool capacity to exercise promoteCategoryIDsTo32 and uint32 path.
	for i := len(m.categoryPool); i <= math.MaxUint16+2; i++ {
		cat := Category{Kind: Reference, Descriptor: fmt.Sprintf("LT%d;", i)}
		id := m.internCategory(cat, intern)
		if i == math.MaxUint16+2 {
			m.setCategoryCell(2, id)
		}
	}
	if len(m.categoryIDs16) != 0 || len(m.categoryIDs32) != 4 {
		t.Fatalf("expected uint32 promotion: ids16=%d ids32=%d", len(m.categoryIDs16), len(m.categoryIDs32))
	}
	if got := m.CategoryAt(0, 0); got != cInt {
		t.Fatalf("post-promotion CategoryAt(0,0) = %+v, want %+v", got, cInt)
	}
	wantOverflow := Category{Kind: Reference, Descriptor: fmt.Sprintf("LT%d;", math.MaxUint16+2)}
	if got := m.CategoryAt(1, 0); got != wantOverflow {
		t.Fatalf("post-promotion CategoryAt(1,0) = %+v, want %+v", got, wantOverflow)
	}
	if got := m.CategoryAt(99, 0); got != (Category{}) {
		t.Fatalf("out-of-bounds CategoryAt = %+v, want zero", got)
	}

	// Legacy Categories fallback still works when compact IDs are absent.
	legacy := &Method{
		Instructions:   make([]Instruction, 1),
		CategoryStride: 1,
		Categories:     []Category{{Kind: Float}},
	}
	if got := legacy.CategoryAt(0, 0); got.Kind != Float {
		t.Fatalf("legacy fallback CategoryAt = %+v, want Float", got)
	}
}

func TestCompactDemandStateAndWideRegisterTracking(t *testing.T) {
	// Method with a wide constant (Bits64 -> Double via add-double) and polymorphic
	// zero (const/4 v0, 0 used as both int and reference across branches) exercises
	// multi-pass categorySolverScratch + 8-byte demandState + WideRegisters.
	file := &model.File{
		Types: []model.Type{
			{Descriptor: "LDemo;"},
			{Descriptor: "Ljava/lang/Object;"},
			{Descriptor: "Z"},
			{Descriptor: "D"},
		},
		Protos: []model.Proto{
			{ReturnType: "D", Parameters: []string{"Z", "D"}, ParameterTypes: []uint32{2, 3}},
			{ReturnType: "V", Parameters: []string{"Ljava/lang/Object;"}, ParameterTypes: []uint32{1}},
		},
		Methods: []model.MethodID{
			{Class: "LDemo;", Name: "sink", ProtoIndex: 1},
		},
	}
	cls := &model.Class{Descriptor: "LDemo;", Superclass: "Ljava/lang/Object;"}
	method := &model.EncodedMethod{
		Method:      model.MethodID{Class: "LDemo;", Name: "run", ProtoIndex: 0},
		AccessFlags: 0x0008, // static
		Code: &model.Code{
			RegistersSize: 6, // v0..v2 locals, v3=Z, v4..v5=D
			InsSize:       3,
			OutsSize:      1,
			Instructions: []uint16{
				0x0012,         // 0: const/4 v0, 0
				0x0116, 0x0000, // 1: const-wide/16 v1, 0 (occupies v1,v2)
				0x0338, 0x0005, // 3: if-eqz v3, +5 -> 8
				0x0090, 0x0000, // 5: add-int v0, v0, v0
				0x0428,                 // 7: goto +4 -> 11
				0x1071, 0x0000, 0x0000, // 8: invoke-static {v0}, LDemo;.sink(Ljava/lang/Object;)V
				0x01ab, 0x0401, // 11: add-double v1, v1, v4
				0x0110, // 13: return-wide v1
			},
		},
	}
	built, err := Build(Input{File: file, Class: cls, Method: method, SkipFileValidation: true})
	if err != nil {
		t.Fatalf("ir.Build failed: %v", err)
	}
	if len(built.Categories) != 0 || len(built.categoryIDs16) == 0 {
		t.Fatalf("expected compact categoryIDs16 storage, got Categories=%d ids16=%d", len(built.Categories), len(built.categoryIDs16))
	}
	if !built.WideRegisters[1] || !built.WideRegisters[4] || built.WideRegisters[0] {
		t.Fatalf("unexpected WideRegisters: %v", built.WideRegisters)
	}
	if got := built.CategoryAt(len(built.Instructions)-1, 1).Kind; got != Double {
		t.Fatalf("return-wide v1 category = %s, want Double", got)
	}
	if len(built.PolyZeroRegisters) == 0 || built.PolyZeroRegisters[0]&(PolyZeroInt|PolyZeroRef) != (PolyZeroInt|PolyZeroRef) {
		t.Fatalf("expected polymorphic zero mask on v0, got %v", built.PolyZeroRegisters)
	}
}
