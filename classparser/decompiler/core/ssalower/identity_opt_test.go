package ssalower

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
)

func TestPackValueKeyAndEpochGuardedRegistryRegistration(t *testing.T) {
	// Verify bijective packing in-range and fallback out-of-range.
	keys := []ValueKey{
		{Domain: 0, Kind: 1, PC: 0, Slot: -1, Aux: -1},
		{Domain: 0, Kind: 3, PC: 65535, Slot: 0x1ffffe, Aux: 0x1ffffe},
		{Domain: 1, Kind: 0, PC: 0, Slot: 0, Aux: 123},
	}
	seen := make(map[uint64]ValueKey, len(keys))
	for _, k := range keys {
		pk, ok := packValueKey(k)
		if !ok {
			t.Fatalf("expected %+v to pack", k)
		}
		if prev, dup := seen[pk]; dup {
			t.Fatalf("pack collision: %+v vs %+v", prev, k)
		}
		seen[pk] = k
	}
	if _, ok := packValueKey(ValueKey{Domain: 4}); ok {
		t.Fatal("domain > 3 must fall back")
	}
	if _, ok := packValueKey(ValueKey{Slot: 0x1fffff}); ok {
		t.Fatal("slot out of range must fall back")
	}

	// Build a synthetic Function with:
	// 1) shared clean local frames (triggers O(1) slice-pointer skip),
	// 2) copied local frames with one mutated slot (triggers per-slot skip),
	// 3) UninitNew -> Ref type upgrade on the same origin (must mutate infos and bump epoch),
	// 4) an out-of-range origin (exercises keyIdxSlow fallback).
	o0 := ssabuild.Origin{Kind: ssabuild.OriginParam, PC: 0, Slot: 0}
	oNew := ssabuild.Origin{Kind: ssabuild.OriginInstr, PC: 2, Slot: 0}
	oSlow := ssabuild.Origin{Kind: ssabuild.OriginInstr, PC: 6, Slot: 0x200000}

	tInt := frametransfer.T(frametransfer.Int)
	tUninit := frametransfer.Type{Kind: frametransfer.UninitNew, Class: "Foo", NewPC: 2}
	tRef := frametransfer.Type{Kind: frametransfer.Ref, Class: "Foo"}

	localsA := []frametransfer.Type{tInt, tUninit, tInt}
	origA := []ssabuild.Origin{o0, oNew, oSlow}
	localsB := []frametransfer.Type{tInt, tRef, tInt}
	origB := []ssabuild.Origin{o0, oNew, oSlow}

	fn := &ssabuild.Function{
		Blocks: []ssabuild.BlockFrame{{
			ID:        0,
			First:     0,
			Reachable: true,
			In:        frametransfer.Frame{Locals: localsA},
			InOrig:    origA,
			Out:       frametransfer.Frame{Locals: localsB},
			OutOrig:   origB,
		}},
		Instructions: []ssabuild.InstructionValues{
			{PC: 0, Before: frametransfer.Frame{Locals: localsA}, BeforeOrigins: origA},
			{PC: 2, Before: frametransfer.Frame{Locals: localsA}, BeforeOrigins: origA},
			{PC: 4, Before: frametransfer.Frame{Locals: localsB}, BeforeOrigins: origB},
			{PC: 6, Before: frametransfer.Frame{Locals: localsA}, BeforeOrigins: origA}, // UninitNew after Ref must NOT downgrade Ref
		},
		EdgeStates: map[methodir.EdgeID]ssabuild.EdgeState{},
	}

	var work countingWork
	reg, err := registryForWithCounter(fn, &work)
	if err != nil {
		t.Fatalf("registryForWithCounter failed: %v", err)
	}
	idNew, err := reg.Origin(oNew)
	if err != nil {
		t.Fatalf("missing oNew: %v", err)
	}
	if reg.Info[idNew].Type.Kind != frametransfer.Ref || reg.Info[idNew].Type.Class != "Foo" {
		t.Fatalf("oNew info = %+v, want upgraded Ref(Foo)", reg.Info[idNew])
	}
	idSlow, err := reg.Origin(oSlow)
	if err != nil {
		t.Fatalf("missing out-of-range origin oSlow: %v", err)
	}
	if reg.Info[idSlow].Type.Kind != frametransfer.Int {
		t.Fatalf("oSlow info = %+v, want Int", reg.Info[idSlow])
	}
	if work == 0 {
		t.Fatal("expected non-zero deterministic work charge")
	}
	// Exact budget boundary: Max = work - 1 must fail transactionally.
	exhausted := &ssabuild.LimitCounter{Max: uint64(work) - 1}
	if got, err := registryForWithCounter(fn, exhausted); err == nil || got != nil {
		t.Fatalf("expected budget exhaustion at work-1, got reg=%v err=%v", got, err)
	}
}
