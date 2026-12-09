package utils

import "testing"

func TestVariableIdZeroAllocAndCycleParity(t *testing.T) {
	root := NewRootVariableId()
	if got := root.Id(); got != -1 {
		t.Fatalf("root.Id() = %d, want -1", got)
	}
	cur := root
	for i := 0; i < 32; i++ {
		cur = cur.Next()
		if got := cur.Id(); got != i {
			t.Fatalf("depth %d: Id() = %d, want %d", i+1, got, i)
		}
		wantStr := "var" + string(rune('0'+i))
		if i < 10 && cur.String() != wantStr {
			t.Fatalf("depth %d: String() = %q, want %q", i+1, cur.String(), wantStr)
		}
	}
	if cur.String() != "var31" {
		t.Fatalf("cur.String() = %q, want var31", cur.String())
	}
	cur.SetName("named")
	if cur.String() != "named" {
		t.Fatalf("named String() = %q, want named", cur.String())
	}

	// Acyclic traversal must not allocate.
	if allocs := testing.AllocsPerRun(50, func() {
		if cur.Id() != 31 {
			t.Fatal("unexpected id")
		}
	}); allocs != 0 {
		t.Fatalf("VariableId.Id() allocated %v times on acyclic chain, want 0", allocs)
	}

	// Self-loop and multi-node cycles must terminate and match visited-set depth-1 parity.
	self := &VariableId{}
	self.parent = self
	if got := self.Id(); got != 0 {
		t.Fatalf("self-loop Id() = %d, want 0", got)
	}
	a := &VariableId{}
	b := &VariableId{parent: a}
	c := &VariableId{parent: b}
	a.parent = c
	if got := c.Id(); got != 2 {
		t.Fatalf("3-cycle Id() = %d, want 2", got)
	}
	// Stem leading into a 2-cycle: stem -> x -> y -> x (3 distinct nodes => 2).
	x := &VariableId{}
	y := &VariableId{parent: x}
	x.parent = y
	stem := &VariableId{parent: x}
	if got := stem.Id(); got != 2 {
		t.Fatalf("stem+2-cycle Id() = %d, want 2", got)
	}
}
