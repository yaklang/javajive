package frametransfer

import "testing"

func TestJoinInPlaceSharedMatchesJoinFramesAndUnsharesOnce(t *testing.T) {
	base := NewFrame(32)
	for i := 0; i < 32; i++ {
		if err := base.StoreLocal(i, IntConst(int32(i))); err != nil {
			t.Fatal(err)
		}
	}
	base.Stack = []Type{RefOf("java/lang/String")}

	preds := make([]Frame, 12)
	for p := range preds {
		f := base.Clone()
		if err := f.StoreLocal(p, T(Float)); err != nil {
			t.Fatal(err)
		}
		if p%2 == 1 {
			f.Stack[0] = RefOf("java/lang/Integer")
		}
		preds[p] = f
	}

	// Reference result using pairwise JoinFrames.
	want := preds[0].Clone()
	for i := 1; i < len(preds); i++ {
		var err error
		want, err = JoinFrames(want, preds[i])
		if err != nil {
			t.Fatalf("JoinFrames[%d]: %v", i, err)
		}
	}

	// In-place result using JoinInPlaceShared must match identically and keep
	// the same Locals backing array after the first unshare.
	got := preds[0].ShareCloneAll()
	if err := got.JoinInPlaceShared(&preds[1]); err != nil {
		t.Fatalf("JoinInPlaceShared[1]: %v", err)
	}
	firstUnsharedPtr := &got.Locals[0]
	for i := 2; i < len(preds); i++ {
		if err := got.JoinInPlaceShared(&preds[i]); err != nil {
			t.Fatalf("JoinInPlaceShared[%d]: %v", i, err)
		}
		if &got.Locals[0] != firstUnsharedPtr {
			t.Fatalf("JoinInPlaceShared[%d] re-allocated Locals backing slice", i)
		}
	}
	if !got.Equal(want) {
		t.Fatalf("JoinInPlaceShared mismatch:\n got=%+v\nwant=%+v", got, want)
	}
	// Predecessor snapshot must remain untouched.
	if preds[0].Locals[1] != IntConst(1) {
		t.Fatalf("JoinInPlaceShared mutated predecessor frame: %+v", preds[0].Locals[1])
	}
	// Identical shared-slice join is a zero-alloc no-op.
	same := preds[0].ShareCloneAll()
	samePtr := &same.Locals[0]
	if err := same.JoinInPlaceShared(&preds[0]); err != nil {
		t.Fatal(err)
	}
	if &same.Locals[0] != samePtr {
		t.Fatal("identical shared-slice join unexpectedly unshared Locals")
	}
}
