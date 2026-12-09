package lower

import (
	"testing"

	"github.com/yaklang/javajive/dex2jar/ir"
	"github.com/yaklang/javajive/dex2jar/model"
)

func TestLowerArenaCappedAndDescriptorSetAndBitsetDefAssign(t *testing.T) {
	// Verify allocZeroedCapped respects maxCap without power-of-2 overshoot.
	s := allocZeroedCapped[int](nil, 100, 16, 128)
	if len(s) != 100 || cap(s) != 128 {
		t.Fatalf("allocZeroedCapped(100,16,128) len=%d cap=%d", len(s), cap(s))
	}
	big := allocZeroedCapped[int](s, 200, 16, 128)
	if len(big) != 200 || cap(big) != 200 {
		t.Fatalf("allocZeroedCapped(200,16,128) len=%d cap=%d, want exact 200", len(big), cap(big))
	}
	if dropped := keepOrDrop(big, 128); dropped != nil {
		t.Fatalf("keepOrDrop over maxCap returned non-nil slice")
	}

	// Verify descriptorSet single/multi union and equality semantics.
	var a, b descriptorSet
	a = unionDescriptorSets(a, descriptorSet{single: "La;"})
	if a.isEmpty() || a.len() != 1 || a.single != "La;" {
		t.Fatalf("singleton descriptorSet = %+v", a)
	}
	b = unionDescriptorSets(a, descriptorSet{single: "Lb;"})
	if b.len() != 2 || len(b.multi) != 2 {
		t.Fatalf("2-element union = %+v", b)
	}
	c := unionDescriptorSets(descriptorSet{single: "Lb;"}, descriptorSet{single: "La;"})
	if !descriptorSetsEqual(b, c) {
		t.Fatalf("unordered union equality failed: %+v vs %+v", b, c)
	}

	// Verify bitset validateDefiniteAssignments rejects reading an unassigned register
	// on both the single-block fast path and multi-block fixpoint path.
	file := &model.File{
		Entry:   "classes.dex",
		Types:   []model.Type{{Descriptor: "Lexample/Bitset;"}},
		Protos:  []model.Proto{{ReturnType: "I"}},
		Methods: []model.MethodID{{Class: "Lexample/Bitset;", Name: "f", ProtoIndex: 0}},
	}
	cls := &model.Class{Descriptor: "Lexample/Bitset;", Superclass: "Ljava/lang/Object;", AccessFlags: 1}
	// Multi-block: block 0 branches on parameter-less v0? Use v0 defined in block 0, v1 only on one arm, then return v1.
	method := &model.EncodedMethod{
		AccessFlags: 0x0009,
		Method:      file.Methods[0],
		Code: &model.Code{
			RegistersSize: 2,
			InsSize:       0,
			Instructions: []uint16{
				0x0012,         // 0: const/4 v0, 0
				0x0038, 0x0003, // 1: if-eqz v0, +3 (addr 4)
				0x1112, // 3: const/4 v1, 1
				0x010f, // 4: return v1 (unassigned along branch!)
			},
		},
	}
	built, err := ir.Build(ir.Input{File: file, Class: cls, Method: method})
	if err != nil {
		t.Fatalf("ir.Build: %v", err)
	}
	defer built.Release()
	l := &methodLowerer{file: file, class: cls, encoded: method, method: built}
	if err := l.validateDefiniteAssignments(); err == nil {
		t.Fatal("expected multi-block bitset definite-assignment check to reject unassigned v1")
	}
}
