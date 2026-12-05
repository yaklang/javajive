package lower

import (
	"testing"

	"github.com/yaklang/javajive/dex2jar/ir"
	"github.com/yaklang/javajive/dex2jar/model"
)

func TestSequentialWebSlotReuse(t *testing.T) {
	const owner, object, str = "Ldex/WebSlots;", "Ljava/lang/Object;", "Ljava/lang/String;"
	file := &model.File{Strings: []string{"a", "b"}, Types: []model.Type{{Descriptor: object}}}
	valueOf := func(param string) uint16 {
		m := stageATestMethod(file, str, "valueOf", str, []string{param}, dexPublic|dexStatic, nil)
		return uint16(m.MethodIndex)
	}
	refCall, intCall, longCall := valueOf(object), valueOf("I"), valueOf("J")
	doubleCall, floatCall := valueOf("D"), valueOf("F")
	ctor := stageATestMethod(file, object, "<init>", "V", nil, dexPublic, nil)
	var words []uint16
	for i := 0; i < 500; i++ {
		words = append(words, 0x001a, uint16(i%2), 0x1071, refCall, 0) // const-string v0; valueOf(v0)
	}
	for i := 0; i < 3; i++ {
		words = append(words,
			0x3012, 0x1071, intCall, 0, // const/4 v0, #3
			0x0281, 0x2071, longCall, 0x0032, // int-to-long v2, v0
			0x0283, 0x2071, doubleCall, 0x0032, // int-to-double v2, v0
			0x0082, 0x1071, floatCall, 0, // int-to-float v0, v0
		)
	}
	words = append(words,
		0x0022, 0, // new-instance v0, Object
		0x1312, 0x0338, 3, 0x0000, // branch with the uninitialized object live and an int in v3
		0x1070, uint16(ctor.MethodIndex), 0,
		0x1071, refCall, 0, 0x000e,
	)
	main := stageATestMethod(file, owner, "main", "V", []string{"[Ljava/lang/String;"}, dexPublic|dexStatic,
		&model.Code{RegistersSize: 5, InsSize: 1, OutsSize: 2, Instructions: words})
	class := &model.Class{Descriptor: owner, Superclass: object, AccessFlags: dexPublic, DirectMethods: []model.EncodedMethod{main}}
	// Select a classfile version that requires stack map frames at the branch target.
	class.Annotations = []model.Annotation{{Type: "Ldalvik/annotation/NestMembers;", Elements: []model.AnnotationElement{
		{Name: "value", Value: model.EncodedValue{Type: model.ValueArray}}}}}
	raw, err := Class(file, class)
	if err != nil {
		t.Fatal(err)
	}
	code := findWave2MethodCode(t, raw, "main")
	if code.MaxLocals > 12 {
		t.Fatalf("MaxLocals = %d, want <= 12", code.MaxLocals)
	}
	t.Logf("MaxLocals = %d", code.MaxLocals)
	stageAVerifyJava(t, map[string][]byte{"dex/WebSlots": raw}, "public class Driver { public static void main(String[] a) { dex.WebSlots.main(a); } }\n")

	built, err := ir.Build(ir.Input{File: file, Class: class, Method: &main})
	if err != nil {
		t.Fatal(err)
	}
	l := methodLowerer{method: built, encoded: &main, homeBase: 1}
	if !l.assignWebs() {
		t.Fatal("expected web slot assignment")
	}
	type home struct {
		reg  uint16
		kind ir.CategoryKind
	}
	homes := make(map[home]uint16)
	occupied := make(map[uint16]home)
	for idx, insn := range built.Instructions {
		def, ok := built.DefinitionAt(idx)
		if !ok || insn.Opcode == 0x70 { // initialization changes the verifier type in place
			continue
		}
		key := home{uint16(def.Register), def.Category.Kind}
		slot := l.storeSlotAt(idx, key.reg, localKind(key.kind))
		if prior, ok := homes[key]; ok && prior != slot {
			t.Fatalf("v%d %s uses slots %d and %d", key.reg, key.kind, prior, slot)
		}
		homes[key] = slot
		for word := slot; word < slot+uint16(key.kind.Words()); word++ {
			if prior, ok := occupied[word]; ok && prior != key {
				t.Fatalf("slot %d shared by %v and %v", word, prior, key)
			}
			occupied[word] = key
		}
	}
	for _, key := range []home{{0, ir.Reference}, {0, ir.Int}, {0, ir.Float}, {0, ir.Uninitialized}, {2, ir.Long}, {2, ir.Double}, {3, ir.Int}} {
		if _, ok := homes[key]; !ok {
			t.Errorf("missing home for v%d %s", key.reg, key.kind)
		}
	}
}

func TestWebSlotReuseExcludesRawConstantsAndJoinedAllocation(t *testing.T) {
	const owner, object = "Ldex/WebJoin;", "Ljava/lang/Object;"
	file := &model.File{Strings: []string{"s"}, Types: []model.Type{{Descriptor: object}}}
	ctor := stageATestMethod(file, object, "<init>", "V", nil, dexPublic, nil)
	choose := stageATestMethod(file, owner, "choose", object, []string{"Z"}, dexPublic|dexStatic,
		&model.Code{RegistersSize: 3, InsSize: 1, OutsSize: 1, Instructions: []uint16{
			0x0012, 0x0012, // two unused zeros in v0
			0x0016, 7, 0x0016, 8, // two unused raw wide constants in v0:v1
			0x001a, 0, 0x001a, 0, // two ordinary strings, the second reaches the return
			0x0238, 7, // if-eqz v2, return
			0x0022, 0, 0x1070, uint16(ctor.MethodIndex), 0, // new Object on the other path
			0x0011, // return-object v0
		}})
	class := &model.Class{Descriptor: owner, Superclass: object, AccessFlags: dexPublic, DirectMethods: []model.EncodedMethod{choose}}
	built, err := ir.Build(ir.Input{File: file, Class: class, Method: &choose})
	if err != nil {
		t.Fatal(err)
	}
	l := methodLowerer{method: built, encoded: &choose, homeBase: 1}
	if !l.assignWebs() {
		t.Fatal("expected web slot assignment")
	}
	occupied := make(map[uint16]int)
	for idx, kind := range []ir.CategoryKind{ir.Null, ir.Null, ir.Bits64, ir.Bits64, ir.Reference, ir.Reference} {
		def, ok := built.DefinitionAt(idx)
		if !ok || def.Category.Kind != kind {
			t.Fatalf("definition %d = %v, want %s", idx, def, kind)
		}
		slot := l.storeSlotAt(idx, 0, localKind(kind))
		for word := slot; word < slot+uint16(kind.Words()); word++ {
			if prev, ok := occupied[word]; ok {
				t.Fatalf("definitions %d and %d share slot %d", prev, idx, word)
			}
			occupied[word] = idx
		}
	}
	refKind := localKind(ir.Reference)
	joined := l.storeSlotAt(5, 0, refKind)
	if l.storeSlotAt(7, 0, refKind) != joined || l.loadSlotAt(9, 0, refKind) != joined {
		t.Fatal("string, allocation and return must agree on the joined web's dedicated slot")
	}
}
