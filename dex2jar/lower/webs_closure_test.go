package lower

import (
	"slices"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/dex2jar/ir"
	"github.com/yaklang/javajive/dex2jar/model"
)

func TestDefinitionBitsAcrossWords(t *testing.T) {
	left := unionDefSets(singleDef(63), singleDef(130))
	right := unionDefSets(singleDef(64), singleDef(192))
	both := unionDefSets(left, right)
	if !defSetsEqual(both, unionDefSets(right, left)) {
		t.Fatal("asymmetric union")
	}
	filtered := both.withoutWide([]uint64{1 << 63, 0, 1 << 2, 1})
	if !defSetsEqual(filtered, singleDef(64)) {
		t.Fatal(filtered)
	}
	var ids []int
	both.each(func(id int) { ids = append(ids, id) })
	if !slices.Equal(ids, []int{63, 64, 130, 192}) {
		t.Fatal(ids)
	}
}

func TestWebHomesAfterPolymorphicZeroAndAllocation(t *testing.T) {
	const owner = "Ldex/WebClosure;"
	file := &model.File{Types: []model.Type{{Descriptor: "I"}, {Descriptor: "Ljava/lang/Object;"}, {Descriptor: "[Ljava/lang/String;"}},
		Protos: []model.Proto{{ReturnType: "I"}, {ReturnType: "V", Parameters: []string{"I", "Ljava/lang/Object;"}, ParameterTypes: []uint32{0, 1}},
			{ReturnType: "V"}, {ReturnType: "V", Parameters: []string{"[Ljava/lang/String;"}, ParameterTypes: []uint32{2}}},
		Methods: []model.MethodID{{Class: owner, Name: "run"}, {Class: owner, Name: "take", ProtoIndex: 1},
			{Class: "Ljava/lang/Object;", Name: "<init>", ProtoIndex: 2}, {Class: owner, Name: "main", ProtoIndex: 3},
			{Class: "Ljava/lang/Object;", Name: "hashCode"}},
	}
	insns := []uint16{
		0x0012, 0x0101, // zero in v0, copied to v1
		0x2071, 1, 0x0011, // take(v1, v1) as both int and Object
		0x0022, 1, 0x0107, // allocate in v0 and copy to v1
		0x1070, 2, 1, // initialize through v1
		0x106e, 4, 0, // use initialized v0
		0x106e, 4, 1, // use initialized v1
	}
	// This exceeds the former 100,000 instruction-by-definition limit.
	for i := 0; i < 340; i++ {
		insns = append(insns, 0x5012)
	}
	insns = append(insns, 0x000f)
	class := &model.Class{Descriptor: owner, Superclass: "Ljava/lang/Object;", AccessFlags: 1,
		DirectMethods: []model.EncodedMethod{
			{Method: file.Methods[0], AccessFlags: 9, Code: &model.Code{RegistersSize: 2, OutsSize: 2, Instructions: insns}},
			{MethodIndex: 1, Method: file.Methods[1], AccessFlags: 9, Code: &model.Code{RegistersSize: 2, InsSize: 2, Instructions: []uint16{0xe}}},
			{MethodIndex: 3, Method: file.Methods[3], AccessFlags: 9, Code: &model.Code{RegistersSize: 3, InsSize: 1, Instructions: []uint16{
				0x0071, 0, 0, 0x000a, 0x5112, 0x1033, 3, 0x000e, 0x0012, 0x0027}}},
		}}
	// Require verification frames as well as verification of the object aliases.
	class.Annotations = []model.Annotation{{Type: "Ldalvik/annotation/NestMembers;", Elements: []model.AnnotationElement{
		{Name: "value", Value: model.EncodedValue{Type: model.ValueArray}}}}}
	method := &class.DirectMethods[0]
	built, err := ir.Build(ir.Input{File: file, Class: class, Method: method})
	if err != nil {
		t.Fatal(err)
	}
	l := methodLowerer{method: built, encoded: method}
	if !l.assignWebs() {
		t.Fatal("medium method fell back to register-wide homes")
	}
	zRef, okRef := l.slotIfCompanion(0, 0, classfilebuilder.RefLocal, true)
	zInt, okInt := l.slotIfCompanion(0, 0, classfilebuilder.IntLocal, true)
	if !okRef || !okInt || zRef == zInt {
		t.Fatal("zero definition lacks distinct int/reference slots")
	}
	object := l.loadSlotAt(6, 0, classfilebuilder.RefLocal)
	integer := l.storeSlotAt(len(built.Instructions)-2, 0, classfilebuilder.IntLocal)
	if object == zRef || integer == zInt || integer == object {
		t.Fatalf("unrelated homes overlap: %d, %d, %d, %d", zRef, zInt, object, integer)
	}
	raw, err := Class(file, class)
	if err != nil {
		t.Fatal(err)
	}
	runMainWithVerify(t, raw, "dex.WebClosure")
}

func TestOuterCatchIncludesHandlerEntryStore(t *testing.T) {
	file, c := catchAllFixture()
	method := &c.DirectMethods[0]
	inner, outer := uint32(4), uint32(6)
	method.Code.Instructions = []uint16{0x0012, 0x0093, 0, 0x000f, 0x010d, 0x0127, 0x010d, 0x5012, 0x000f}
	method.Code.Tries = []model.Try{
		// The outer handler also dispatches from the division, before v1
		// has been stored. Its frame therefore accepts the inner entry PC.
		{StartAddress: 1, InstructionCount: 2, Handler: model.CatchHandler{
			Handlers: []model.TypedHandler{{Type: "Ljava/lang/ArithmeticException;", Address: inner},
				{Type: "Ljava/lang/IllegalArgumentException;", Address: inner}}, CatchAllAddress: &outer}},
		{StartAddress: 4, InstructionCount: 2, Handler: model.CatchHandler{CatchAllAddress: &outer}},
	}
	file.Types = append(file.Types, model.Type{Descriptor: "[Ljava/lang/String;"})
	file.Protos = append(file.Protos, model.Proto{ReturnType: "V", Parameters: []string{"[Ljava/lang/String;"}, ParameterTypes: []uint32{1}})
	file.Methods = append(file.Methods, model.MethodID{Class: c.Descriptor, Name: "main", ProtoIndex: 1})
	c.DirectMethods = append(c.DirectMethods, model.EncodedMethod{MethodIndex: 1, Method: file.Methods[1], AccessFlags: 9,
		Code: &model.Code{RegistersSize: 1, InsSize: 1, Instructions: []uint16{0x0071, 0, 0, 0x000e}}})
	c.Annotations = []model.Annotation{{Type: "Ldalvik/annotation/NestMembers;", Elements: []model.AnnotationElement{
		{Name: "value", Value: model.EncodedValue{Type: model.ValueArray}}}}}
	raw, err := Class(file, c)
	if err != nil {
		t.Fatal(err)
	}
	code := findWave2MethodCode(t, raw, "run")
	if len(code.ExceptionTable) != 4 || code.ExceptionTable[0].HandlerPc != code.ExceptionTable[1].HandlerPc {
		t.Fatalf("exception table: %#v", code.ExceptionTable)
	}
	pc := code.ExceptionTable[0].HandlerPc
	entry := code.ExceptionTable[3]
	op := code.Code[pc]
	if !(op == 0x3a || op >= 0x4b && op <= 0x4e) || pc < entry.StartPc || pc >= entry.EndPc {
		t.Fatalf("handler store at %d (%x) outside [%d,%d)", pc, op, entry.StartPc, entry.EndPc)
	}
	runMainWithVerify(t, raw, "dex.Finally")
}
