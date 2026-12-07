package typesolve

import "testing"

func TestLongtailWave2VariableSmallSeenPromotion(t *testing.T) {
	var v variable
	bounds := []bound{
		{direction: lower, class: "java/lang/Object"},
		{direction: lower, class: "java/lang/String"},
		{direction: upper, class: "java/lang/CharSequence"},
		{direction: lower, integer: IntByte},
		{direction: family, integer: IntConflictNumeric},
		{ordinary: true},
	}
	for i, b := range bounds {
		if v.hasSeen(b) {
			t.Fatalf("bound %d unexpectedly seen before insertion", i)
		}
		if !v.markSeen(b) {
			t.Fatalf("bound %d first markSeen returned false", i)
		}
		if v.markSeen(b) {
			t.Fatalf("bound %d duplicate markSeen returned true", i)
		}
		if !v.hasSeen(b) {
			t.Fatalf("bound %d missing after markSeen", i)
		}
		if i < len(v.smallSeen) && v.seen != nil {
			t.Fatalf("promoted to map too early at count %d", i+1)
		}
		if i >= len(v.smallSeen) && v.seen == nil {
			t.Fatalf("failed to promote to map at count %d", i+1)
		}
	}
	for i, b := range bounds {
		if !v.hasSeen(b) {
			t.Fatalf("bound %d lost after map promotion", i)
		}
	}
	if v.hasSeen(bound{null: true}) {
		t.Fatal("uninserted bound reported as seen")
	}
}
