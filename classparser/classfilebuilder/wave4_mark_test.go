package classfilebuilder

import "testing"

func TestWave4LabelBoundO1MarkAndDuplicateReject(t *testing.T) {
	cb := NewClass("test/ManyLabels", "java/lang/Object", 0x0001)
	m := cb.AddMethod(0x0009, "run", "()V")
	code := m.Code()
	labels := make([]*Label, 1024)
	for i := range labels {
		labels[i] = code.NewLabel()
		code.Mark(labels[i])
		code.Emit(NOP)
	}
	code.Emit(RETURN)
	if _, err := cb.Bytes(); err != nil {
		t.Fatalf("expected valid class with 1024 unique labels, got: %v", err)
	}

	// Marking the same label twice must still fail deterministically.
	cb2 := NewClass("test/DupLabel", "java/lang/Object", 0x0001)
	m2 := cb2.AddMethod(0x0009, "run", "()V")
	code2 := m2.Code()
	dup := code2.NewLabel()
	code2.Mark(dup)
	code2.Emit(NOP)
	code2.Mark(dup)
	code2.Emit(RETURN)
	if _, err := cb2.Bytes(); err == nil {
		t.Fatal("expected duplicate label Mark to return an error")
	}
}
