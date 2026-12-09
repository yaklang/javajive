package frametransfer

import "testing"

func TestStoreLocalNoOpPreservesSharedLocals(t *testing.T) {
	base := Frame{
		Locals: []Type{
			Type{Kind: Ref, Class: "java/lang/String"},
			T(Int),
			T(Long),
			T(LongTail),
			T(Top),
		},
	}
	clone := base.ShareCloneAll()

	// No-op width-1 store (same Int) keeps shared backing array.
	if err := clone.StoreLocal(1, T(Int)); err != nil {
		t.Fatalf("noop int store: %v", err)
	}
	if &clone.Locals[0] != &base.Locals[0] {
		t.Fatal("no-op width-1 store unnecessarily unshared Locals")
	}

	// No-op width-2 store (same Long/LongTail) keeps shared backing array.
	if err := clone.StoreLocal(2, T(Long)); err != nil {
		t.Fatalf("noop long store: %v", err)
	}
	if &clone.Locals[0] != &base.Locals[0] {
		t.Fatal("no-op width-2 store unnecessarily unshared Locals")
	}

	// Mutating store (overwriting cat-2 head with width-1 Int) must unshare and invalidate tail.
	if err := clone.StoreLocal(2, T(Int)); err != nil {
		t.Fatalf("overwrite long head with int: %v", err)
	}
	if &clone.Locals[0] == &base.Locals[0] {
		t.Fatal("mutating store failed to unshare Locals")
	}
	if !clone.Locals[2].Equal(T(Int)) || !clone.Locals[3].Equal(T(Top)) {
		t.Fatalf("unexpected clone locals after overwrite: %v", clone.Locals)
	}
	if !base.Locals[2].Equal(T(Long)) || !base.Locals[3].Equal(T(LongTail)) {
		t.Fatalf("base frame was mutated: %v", base.Locals)
	}

	// No-op UninitThis store still sets ThisUninitialized without unsharing.
	uninitBase := Frame{Locals: []Type{T(UninitThis)}}
	uninitClone := uninitBase.ShareCloneAll()
	if err := uninitClone.StoreLocal(0, T(UninitThis)); err != nil {
		t.Fatalf("noop uninitThis store: %v", err)
	}
	if !uninitClone.ThisUninitialized {
		t.Fatal("expected ThisUninitialized=true")
	}
	if &uninitClone.Locals[0] != &uninitBase.Locals[0] {
		t.Fatal("no-op UninitThis store unnecessarily unshared Locals")
	}
}
