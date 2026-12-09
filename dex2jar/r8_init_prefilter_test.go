package dex2jar

import (
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

func TestR8InitPrefilterAndZeroAllocAncestorCheck(t *testing.T) {
	grand := &model.Class{Descriptor: "La/Grand;", Superclass: "Ljava/lang/Object;"}
	mid := &model.Class{Descriptor: "La/Mid;", Superclass: "La/Grand;"}
	sub := &model.Class{Descriptor: "La/Sub;", Superclass: "La/Mid;"}
	cycA := &model.Class{Descriptor: "La/CycA;", Superclass: "La/CycB;"}
	cycB := &model.Class{Descriptor: "La/CycB;", Superclass: "La/CycA;"}
	hierarchy := map[string]*model.Class{
		grand.Descriptor: grand,
		mid.Descriptor:   mid,
		sub.Descriptor:   sub,
		cycA.Descriptor:  cycA,
		cycB.Descriptor:  cycB,
	}

	// Verify bounded cycle-safe isProperAncestor behavior.
	if !isProperAncestor("La/Sub;", "La/Mid;", hierarchy) {
		t.Fatal("expected Mid to be proper ancestor of Sub")
	}
	if !isProperAncestor("La/Sub;", "La/Grand;", hierarchy) {
		t.Fatal("expected Grand to be proper ancestor of Sub")
	}
	if !isProperAncestor("La/Sub;", "Ljava/lang/Object;", hierarchy) {
		t.Fatal("expected Object to be proper ancestor of Sub")
	}
	if isProperAncestor("La/Sub;", "La/Sub;", hierarchy) {
		t.Fatal("class must not be its own proper ancestor")
	}
	if isProperAncestor("La/Grand;", "La/Sub;", hierarchy) {
		t.Fatal("subclass must not be proper ancestor of superclass")
	}
	if isProperAncestor("La/CycA;", "La/Grand;", hierarchy) {
		t.Fatal("cyclic hierarchy must terminate and return false")
	}

	f := &model.File{
		Types: []model.Type{
			{Descriptor: "La/Sub;"},   // 0
			{Descriptor: "La/Grand;"}, // 1
		},
		Protos: []model.Proto{{ReturnType: "V"}},
		Methods: []model.MethodID{
			{Class: "La/Sub;", Name: "<init>", ProtoIndex: 0},   // 0
			{Class: "La/Mid;", Name: "<init>", ProtoIndex: 0},   // 1
			{Class: "La/Grand;", Name: "<init>", ProtoIndex: 0}, // 2
			{Class: "La/Sub;", Name: "work", ProtoIndex: 0},     // 3
		},
	}

	// Normal new Sub(); Sub.<init>() has no ancestor mismatch -> false.
	sameClassAlloc := &model.Code{Instructions: []uint16{
		0x0022, 0x0000, // new-instance v0, La/Sub;
		0x1070, 0x0000, 0x0000, // invoke-direct {v0}, La/Sub;.<init>()V
		0x000e, // return-void
	}}
	if hasPotentialR8InitCandidate(f, sub, sameClassAlloc, false, hierarchy) {
		t.Fatal("expected exact new-instance + matching <init> to be filtered out")
	}

	// Normal super.<init>() calling direct superclass Mid -> false.
	directSuper := &model.Code{Instructions: []uint16{
		0x1070, 0x0001, 0x0000, // invoke-direct {v0}, La/Mid;.<init>()V
		0x000e,
	}}
	if hasPotentialR8InitCandidate(f, sub, directSuper, true, hierarchy) {
		t.Fatal("expected direct super.<init>() to be filtered out")
	}

	// Constructor calling proper ancestor Grand.<init>() directly -> true.
	skippedSuper := &model.Code{Instructions: []uint16{
		0x1070, 0x0002, 0x0000, // invoke-direct {v0}, La/Grand;.<init>()V
		0x000e,
	}}
	if !hasPotentialR8InitCandidate(f, sub, skippedSuper, true, hierarchy) {
		t.Fatal("expected skipped-superclass constructor call to trigger candidate")
	}

	// Allocation of Sub initialized with Grand.<init>() -> true.
	allocMismatch := &model.Code{Instructions: []uint16{
		0x0022, 0x0000, // new-instance v0, La/Sub;
		0x1070, 0x0002, 0x0000, // invoke-direct {v0}, La/Grand;.<init>()V
		0x000e,
	}}
	if !hasPotentialR8InitCandidate(f, grand, allocMismatch, false, hierarchy) {
		t.Fatal("expected new-instance ancestor <init> mismatch to trigger candidate")
	}

	// Pre-patched method table conservatively returns true.
	patched := &model.Code{Instructions: []uint16{0x000e}, PatchedMethods: map[uint32]uint32{0: 2}}
	if !hasPotentialR8InitCandidate(f, sub, patched, false, hierarchy) {
		t.Fatal("expected PatchedMethods to conservatively return true")
	}

	// Non-<init> call returns false.
	nonInit := &model.Code{Instructions: []uint16{0x1070, 0x0003, 0x0000, 0x000e}}
	if hasPotentialR8InitCandidate(f, sub, nonInit, false, hierarchy) {
		t.Fatal("expected non-<init> invoke-direct to return false")
	}
}
