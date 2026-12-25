package core

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR18EnumDescCondyTypeSwitchLabels(t *testing.T) {
	cbInvoke := &values.JavaClassMember{
		Name:        "java/lang/invoke/ConstantBootstraps",
		Member:      "invoke",
		Description: "(Ljava/lang/invoke/MethodHandles$Lookup;Ljava/lang/String;Ljava/lang/Class;Ljava/lang/invoke/MethodHandle;[Ljava/lang/Object;)Ljava/lang/Object;",
		RefKind:     RefInvokeStatic,
	}
	classDescOf1 := &values.JavaClassMember{
		Name:        "java/lang/constant/ClassDesc",
		Member:      "of",
		Description: "(Ljava/lang/String;)Ljava/lang/constant/ClassDesc;",
		RefKind:     RefInvokeStatic,
	}
	classDescOf2 := &values.JavaClassMember{
		Name:        "java/lang/constant/ClassDesc",
		Member:      "of",
		Description: "(Ljava/lang/String;Ljava/lang/String;)Ljava/lang/constant/ClassDesc;",
		RefKind:     RefInvokeStatic,
	}
	classDescOfDesc := &values.JavaClassMember{
		Name:        "java/lang/constant/ClassDesc",
		Member:      "ofDescriptor",
		Description: "(Ljava/lang/String;)Ljava/lang/constant/ClassDesc;",
		RefKind:     RefInvokeStatic,
	}
	enumDescOf := &values.JavaClassMember{
		Name:        "java/lang/Enum$EnumDesc",
		Member:      "of",
		Description: "(Ljava/lang/constant/ClassDesc;Ljava/lang/String;)Ljava/lang/Enum$EnumDesc;",
		RefKind:     RefInvokeStatic,
	}
	strLit := func(s string) values.JavaValue {
		return values.NewJavaLiteral(s, types.NewJavaPrimer(types.JavaString))
	}

	// BSM 0: ClassDesc.of("pkg.Dir")
	// BSM 1: ClassDesc.of("pkg", "Vert")
	// BSM 2: ClassDesc.ofDescriptor("Lpkg/Axis;")
	// BSM 3..5: EnumDesc.of(BSM 0..2, constName)
	// BSM 6: self-referential cycle (must fail closed)
	bsms := []*BootstrapMethod{
		{Ref: cbInvoke, Arguments: []values.JavaValue{classDescOf1, strLit("pkg.Dir")}},
		{Ref: cbInvoke, Arguments: []values.JavaValue{classDescOf2, strLit("pkg"), strLit("Vert")}},
		{Ref: cbInvoke, Arguments: []values.JavaValue{classDescOfDesc, strLit("Lpkg/Axis;")}},
		{Ref: cbInvoke, Arguments: []values.JavaValue{enumDescOf, NewCondyValue("_", "Ljava/lang/constant/ClassDesc;", 0, false, ""), strLit("NORTH")}},
		{Ref: cbInvoke, Arguments: []values.JavaValue{enumDescOf, NewCondyValue("_", "Ljava/lang/constant/ClassDesc;", 1, false, ""), strLit("UP")}},
		{Ref: cbInvoke, Arguments: []values.JavaValue{enumDescOf, NewCondyValue("_", "Ljava/lang/constant/ClassDesc;", 2, false, ""), strLit("X_POS")}},
		{Ref: cbInvoke, Arguments: []values.JavaValue{enumDescOf, NewCondyValue("_", "Ljava/lang/constant/ClassDesc;", 6, false, ""), strLit("LOOP")}},
	}

	args := []values.JavaValue{
		NewCondyValue("_", "Ljava/lang/Enum$EnumDesc;", 3, false, ""),
		NewCondyValue("_", "Ljava/lang/Enum$EnumDesc;", 4, false, ""),
		NewCondyValue("_", "Ljava/lang/Enum$EnumDesc;", 5, false, ""),
	}
	labels, err := ParseTypeSwitchLabelsWithBootstraps(args, bsms)
	if err != nil {
		t.Fatalf("ParseTypeSwitchLabelsWithBootstraps: %v", err)
	}
	if len(labels) != 3 {
		t.Fatalf("got %d labels, want 3", len(labels))
	}
	want := [][2]string{{"pkg.Dir", "NORTH"}, {"pkg.Vert", "UP"}, {"pkg.Axis", "X_POS"}}
	for i, w := range want {
		if !labels[i].QualifiedEnum || labels[i].EnumOwner != w[0] || labels[i].Constant != w[1] {
			t.Fatalf("label[%d] = %+v, want QualifiedEnum owner=%q const=%q", i, labels[i], w[0], w[1])
		}
	}

	// Render check: qualified enum comparison uses Owner.CONST without crashing.
	ctx := &class_context.ClassContext{PackageName: "pkg", ClassName: "pkg.SwitchHost"}
	sel := values.NewCustomValue(func(*class_context.ClassContext) string { return "var0" }, func() types.JavaType { return types.NewJavaClass("java.lang.Object") })
	rendered := renderTypeSwitchIndex(sel, nil, labels, types.NewJavaPrimer(types.JavaInteger)).String(ctx)
	if !strings.Contains(rendered, "Dir.NORTH") || !strings.Contains(rendered, "Vert.UP") || !strings.Contains(rendered, "Axis.X_POS") {
		t.Fatalf("expected qualified enum labels in rendered switch index, got:\n%s", rendered)
	}

	// Fail-closed cases: malformed condy, self-referential BSM cycle, out-of-range BSM, wrong condy descriptor.
	badCases := [][]values.JavaValue{
		{NewCondyValue("_", "Ljava/lang/Enum$EnumDesc;", 3, true, "malformed")},
		{NewCondyValue("_", "Ljava/lang/Enum$EnumDesc;", 6, false, "")},
		{NewCondyValue("_", "Ljava/lang/Enum$EnumDesc;", 99, false, "")},
		{NewCondyValue("_", "Ljava/lang/constant/ClassDesc;", 0, false, "")},
	}
	for i, bad := range badCases {
		if _, err := ParseTypeSwitchLabelsWithBootstraps(bad, bsms); err == nil {
			t.Fatalf("bad case %d unexpectedly succeeded", i)
		}
	}
}

func TestLongtailR18ClinitOwnReadQualificationTracker(t *testing.T) {
	fieldA := &values.JavaClassMember{Name: "example/Holder", Member: "A", Description: "Ljava/lang/Object;"}
	fieldB := &values.JavaClassMember{Name: "example/Holder", Member: "B", Description: "Ljava/lang/Object;"}
	fieldC := &values.JavaClassMember{Name: "example/Holder", Member: "C", Description: "Ljava/lang/Object;"}

	// Bytecode model:
	//   pc 0: putstatic A      (straight-line assigned at pc 0)
	//   pc 3: getstatic A      (after straight-line putstatic A -> bare OK)
	//   pc 6: getstatic B      (forward read before putstatic B at pc 9 -> MUST qualify)
	//   pc 9: putstatic B      (straight-line assigned at pc 9)
	//   pc 12: ifeq -> end     (branch ends straight-line prefix)
	//   pc 15: putstatic C     (conditional assignment -> NOT guaranteed)
	//   pc 18: getstatic C     (read after conditional assignment -> MUST qualify)
	ops := []*OpCode{
		{CurrentOffset: 0, Instr: &Instruction{OpCode: OP_PUTSTATIC}, Data: []byte{0, 1}},
		{CurrentOffset: 3, Instr: &Instruction{OpCode: OP_GETSTATIC}, Data: []byte{0, 1}},
		{CurrentOffset: 6, Instr: &Instruction{OpCode: OP_GETSTATIC}, Data: []byte{0, 2}},
		{CurrentOffset: 9, Instr: &Instruction{OpCode: OP_PUTSTATIC}, Data: []byte{0, 2}},
		{CurrentOffset: 12, Instr: &Instruction{OpCode: OP_IFEQ}, Data: []byte{0, 9}},
		{CurrentOffset: 15, Instr: &Instruction{OpCode: OP_PUTSTATIC}, Data: []byte{0, 3}},
		{CurrentOffset: 18, Instr: &Instruction{OpCode: OP_GETSTATIC}, Data: []byte{0, 3}},
	}
	d := &Decompiler{
		opCodes: ops,
		FunctionContext: &class_context.ClassContext{
			ClassName:    "example.Holder",
			PackageName:  "example",
			FunctionName: "<clinit>",
		},
		constantPoolGetter: func(id int) values.JavaValue {
			switch id {
			case 1:
				return fieldA
			case 2:
				return fieldB
			case 3:
				return fieldC
			}
			return nil
		},
	}

	if d.clinitOwnReadNeedsQualification(fieldA, 3) {
		t.Fatal("straight-line post-assignment read of A should not require qualification")
	}
	if !d.clinitOwnReadNeedsQualification(fieldB, 6) {
		t.Fatal("forward read of B before putstatic B must require qualification")
	}
	if !d.clinitOwnReadNeedsQualification(fieldC, 18) {
		t.Fatal("read of conditionally assigned C must require qualification")
	}

	// Non-<clinit> method never triggers <clinit> forward qualification.
	d.FunctionContext.FunctionName = "other"
	if d.clinitOwnReadNeedsQualification(fieldB, 6) {
		t.Fatal("non-<clinit> method should not trigger clinitOwnReadNeedsQualification")
	}
}
