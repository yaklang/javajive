package frametransfer

import (
	"reflect"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestSealedFrameAndEagerClone(t *testing.T) {
	f := NewFrame(2)
	snapshot := f.ShareClone()
	snapshot.Seal()
	clone := snapshot.Clone()
	if !reflect.DeepEqual(snapshot, clone) || clone.localsShared || &clone.Locals[0] == &snapshot.Locals[0] {
		t.Fatal("snapshot and eager clone must be structurally equal and independent")
	}
	locals := clone.Locals
	if err := clone.StoreLocal(0, T(Float)); err != nil || locals[0] != T(Float) {
		t.Fatalf("eager clone copied again on a store: %v", err)
	}
	if err := snapshot.StoreLocal(0, T(Int)); err != nil || f.Locals[0].Kind != Top {
		t.Fatalf("sealed store changed a predecessor: %v", err)
	}
}

func TestReadOnlyStepsAllocateNoLocals(t *testing.T) {
	f, other := NewFrame(1600), NewFrame(1600)
	if n := testing.AllocsPerRun(20, func() {
		out, ex, err := TransferStepped(&f, Instr{Op: core.OP_INVOKESTATIC, Desc: "()V"}, false, true)
		if err != nil || ex != nil {
			t.Fatalf("step: %v %v", ex, err)
		}
		if _, err := JoinFramesTrusted(&out, &other); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("read-only step and unchanged join allocated %v times", n)
	}
}

func TestSharedFrameStoresAndJoins(t *testing.T) {
	a := NewFrame(4)
	if err := a.StoreLocal(1, T(Long)); err != nil {
		t.Fatal(err)
	}
	a.Stack = []Type{IntConst(1)}
	snapshot := a.Clone()
	b := a.ShareClone()
	if &a.Locals[0] != &b.Locals[0] || &a.Stack[0] == &b.Stack[0] {
		t.Fatal("unexpected snapshot backing")
	}
	joined, err := JoinFramesTrusted(&a, &b)
	if err != nil || &joined.Locals[0] != &a.Locals[0] {
		t.Fatalf("unchanged join did not share locals: %v", err)
	}
	// Overwrite the tail, invalidating the head only in a.
	if err := a.StoreLocal(2, T(Float)); err != nil {
		t.Fatal(err)
	}
	if a.Locals[1].Kind != Top || !b.Equal(snapshot) || !joined.Equal(snapshot) {
		t.Fatal("pair invalidation escaped its frame")
	}
	mixed, err := JoinFramesTrusted(&b, &a)
	if err != nil || mixed.Locals[1].Kind != Top || mixed.Locals[2].Kind != Top || !b.Equal(snapshot) {
		t.Fatalf("changed join corrupted its predecessor: %v", err)
	}
	if err := joined.StoreLocal(0, IntConst(2)); err != nil {
		t.Fatal(err)
	}
	joined.Stack[0] = T(Null)
	if !b.Equal(snapshot) {
		t.Fatal("writing the join changed a captured frame")
	}
	clone := b.Clone()
	clone.Locals[0], clone.Stack[0] = T(Int), T(Float)
	public, err := JoinFrames(b, b)
	if err != nil {
		t.Fatal(err)
	}
	public.Locals[1] = T(Top)
	if !b.Equal(snapshot) {
		t.Fatal("direct writes escaped an eager frame")
	}
}

func TestSteppedConstructorAliasesAndExceptionDemand(t *testing.T) {
	site := UninitAt(17)
	site.Class = "C"
	f := NewFrame(4)
	f.Locals[0], f.Locals[2] = site, site
	f.Stack = []Type{site}
	snapshot := f.Clone()
	call := Instr{Op: core.OP_INVOKESPECIAL, Class: "C", Name: "<init>", Desc: "()V"}
	out, ex, err := TransferStepped(&f, call, true, true)
	if err != nil || ex == nil {
		t.Fatalf("missing constructor exception state: %v", err)
	}
	for _, i := range []int{0, 2} {
		if out.Locals[i] != RefOf("C") || ex.Locals[i].Kind != Top {
			t.Fatalf("incorrect constructor receiver at slot %d", i)
		}
	}
	if !f.Equal(snapshot) {
		t.Fatal("constructor changed incoming aliases")
	}
	plainCall := Instr{Op: core.OP_INVOKESTATIC, Desc: "()V"}
	out, ex, err = TransferStepped(&f, plainCall, false, true)
	if err != nil || ex != nil || &f.Locals[0] != &out.Locals[0] {
		t.Fatalf("unprotected call: ex=%v err=%v", ex, err)
	}
	f = NewFrame(4)
	f.Stack = []Type{site}
	out, ex, err = TransferStepped(&f, call, true, true)
	if err != nil || ex == nil || &out.Locals[0] != &f.Locals[0] || &ex.Locals[0] != &f.Locals[0] {
		t.Fatalf("constructor without local aliases copied locals: %v", err)
	}
	if err := f.StoreLocal(0, T(Int)); err != nil || out.Locals[0].Kind != Top || ex.Locals[0].Kind != Top {
		t.Fatalf("write to predecessor escaped into successors: %v", err)
	}
	// The original value API also permits direct writes to any result.
	out, ex, err = Transfer(f, plainCall)
	if err != nil || ex == nil {
		t.Fatal(err)
	}
	out.Locals[0] = T(Float)
	ex.Locals[0] = T(Double)
	if f.Locals[0] != T(Int) || out.Locals[0] != T(Float) {
		t.Fatal("public transfer results share writable locals")
	}
}

func TestSteppedInputValidationAndRecovery(t *testing.T) {
	f := Frame{Locals: []Type{T(LongTail)}}
	if _, _, err := TransferStepped(&f, Instr{Op: core.OP_NOP}, false, false); err == nil {
		t.Fatal("untrusted step accepted invalid locals")
	}
	if _, _, err := Transfer(f, Instr{Op: core.OP_NOP}); err == nil {
		t.Fatal("public transfer accepted invalid locals")
	}
	if _, ex, err := TransferStepped(nil, Instr{}, false, true); err == nil || ex != nil {
		t.Fatal("step did not recover invalid input")
	}
}
