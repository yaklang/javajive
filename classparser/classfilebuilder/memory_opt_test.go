package classfilebuilder

import (
	"bytes"
	"testing"
)

func TestClassReleaseAndLabelChunkReuseDeterministic(t *testing.T) {
	var nilLabel *Label
	if got := nilLabel.ID(); got != -1 {
		t.Fatalf("nil Label.ID() = %d, want -1", got)
	}

	build := func() []byte {
		c := NewClass("example/Reuse", "java/lang/Object", ACC_PUBLIC|ACC_SUPER)
		defer c.Release()
		c.SetVersion(VersionJava7)

		// Straight-line method (fast calculateFrames path).
		m1 := c.AddMethod(ACC_PUBLIC|ACC_STATIC, "straight", "(II)I")
		code1 := m1.Code()
		code1.Load(IntLocal, 0).Load(IntLocal, 1).Emit(IADD).Emit(IRETURN)

		// Branch + >48 labels exercising inline labels and multiple pooled labelChunks.
		m2 := c.AddMethod(ACC_PUBLIC|ACC_STATIC, "manyLabels", "(I)I")
		code2 := m2.Code()
		labels := make([]*Label, 60)
		for i := range labels {
			labels[i] = code2.NewLabel()
			if labels[i].ID() != i {
				t.Fatalf("label[%d].ID() = %d, want %d", i, labels[i].ID(), i)
			}
		}
		code2.Load(IntLocal, 0).Branch(IFEQ, labels[59])
		for i := 0; i < 59; i++ {
			code2.Mark(labels[i])
			code2.Byte(BIPUSH, i).Emit(POP)
		}
		code2.Load(IntLocal, 0).Emit(IRETURN)
		code2.Mark(labels[59])
		code2.Byte(BIPUSH, 7).Emit(IRETURN)

		// TableSwitch + LookupSwitch exercising switchPayload assembly.
		m3 := c.AddMethod(ACC_PUBLIC|ACC_STATIC, "switches", "(I)I")
		code3 := m3.Code()
		t0, t1, tDef := code3.NewLabel(), code3.NewLabel(), code3.NewLabel()
		code3.Load(IntLocal, 0).TableSwitch(0, tDef, t0, t1)
		code3.Mark(t0).Byte(BIPUSH, 10).Emit(IRETURN)
		code3.Mark(t1).Byte(BIPUSH, 20).Emit(IRETURN)
		code3.Mark(tDef).Byte(BIPUSH, 30).Emit(IRETURN)

		m4 := c.AddMethod(ACC_PUBLIC|ACC_STATIC, "lookup", "(I)I")
		code4 := m4.Code()
		l0, l1, lDef := code4.NewLabel(), code4.NewLabel(), code4.NewLabel()
		code4.Load(IntLocal, 0).LookupSwitch(lDef, []int32{1, 100}, l0, l1)
		code4.Mark(l0).Byte(BIPUSH, 1).Emit(IRETURN)
		code4.Mark(l1).Byte(BIPUSH, 2).Emit(IRETURN)
		code4.Mark(lDef).Byte(BIPUSH, 3).Emit(IRETURN)

		raw, err := c.Bytes()
		if err != nil {
			t.Fatalf("Bytes(): %v", err)
		}
		return raw
	}

	baseline := build()
	for i := 0; i < 12; i++ {
		got := build()
		if !bytes.Equal(got, baseline) {
			t.Fatalf("iteration %d produced different class bytes (%d vs %d)", i, len(got), len(baseline))
		}
	}
}
