package frametransfer

import (
	"reflect"
	"testing"
)

func TestLongtailWave2StackShareCloneCoW(t *testing.T) {
	f := NewFrame(2)
	if err := f.push(T(Int)); err != nil {
		t.Fatal(err)
	}
	if err := f.push(RefOf("java/lang/Object")); err != nil {
		t.Fatal(err)
	}

	snap := f.ShareCloneAll()
	if &snap.Locals[0] != &f.Locals[0] || &snap.Stack[0] != &f.Stack[0] {
		t.Fatal("ShareCloneAll must share both Locals and Stack backing initially")
	}

	// Popping then pushing on f must unshare Stack without mutating snap.
	if _, err := f.popValue(); err != nil {
		t.Fatal(err)
	}
	if err := f.push(RefOf("java/lang/String")); err != nil {
		t.Fatal(err)
	}
	if snap.Stack[1] != RefOf("java/lang/Object") {
		t.Fatalf("push mutated shared snapshot stack: got %+v", snap.Stack[1])
	}

	// SetStackSlot unshares on change without mutating predecessor.
	s2 := snap.ShareCloneAll()
	s2.SetStackSlot(1, RefOf("java/lang/Throwable"))
	if snap.Stack[1] != RefOf("java/lang/Object") || s2.Stack[1] != RefOf("java/lang/Throwable") {
		t.Fatalf("SetStackSlot isolation broken: snap=%+v s2=%+v", snap.Stack[1], s2.Stack[1])
	}

	// JoinFramesShared shares stack when unchanged and unshares when joined type widens.
	same, err := JoinFramesShared(&snap, &snap)
	if err != nil || &same.Stack[0] != &snap.Stack[0] {
		t.Fatalf("unchanged JoinFramesShared did not share stack: err=%v", err)
	}
	joined, err := JoinFramesShared(&s2, &f)
	if err != nil || joined.Stack[1] != RefOf("java/lang/Object") || s2.Stack[1] != RefOf("java/lang/Throwable") {
		t.Fatalf("changed JoinFramesShared corrupted input: joined=%+v s2=%+v err=%v", joined.Stack, s2.Stack, err)
	}

	// Seal + Clone remain structurally equal with independent writable stack backing.
	snap.Seal()
	clone := snap.Clone()
	if !reflect.DeepEqual(snap, clone) || &clone.Stack[0] == &snap.Stack[0] {
		t.Fatal("sealed frame and eager clone must be structurally equal with independent stack")
	}
}
