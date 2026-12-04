package javaclassparser

import (
	"encoding/binary"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

func TestFlatEnumConstantBodyJava11OptionalMethodParameters(t *testing.T) {
	parentBuilder := classfilebuilder.NewClass("demo/J11Enum", "java/lang/Enum", 0x4031)
	enumInit, err := parentBuilder.Pool().Methodref("java/lang/Enum", "<init>", "(Ljava/lang/String;I)V")
	if err != nil {
		t.Fatal(err)
	}
	parentBuilder.AddMethod(0x0002, "<init>", "(Ljava/lang/String;I)V").Code().
		Load(classfilebuilder.RefLocal, 0).
		Load(classfilebuilder.RefLocal, 1).
		Load(classfilebuilder.IntLocal, 2).
		CP(classfilebuilder.INVOKESPECIAL, enumInit).
		Emit(classfilebuilder.RETURN)
	parentObj, err := Parse(mustBuildClass(t, parentBuilder))
	if err != nil {
		t.Fatal(err)
	}
	parentObj.MajorVersion = 55

	bodyBuilder := classfilebuilder.NewClass("demo/J11Enum$1", "demo/J11Enum", 0x4030)
	parentInit, err := bodyBuilder.Pool().Methodref("demo/J11Enum", "<init>", "(Ljava/lang/String;I)V")
	if err != nil {
		t.Fatal(err)
	}
	bodyBuilder.AddMethod(0x0002, "<init>", "(Ljava/lang/String;I)V").Code().
		Load(classfilebuilder.RefLocal, 0).
		Load(classfilebuilder.RefLocal, 1).
		Load(classfilebuilder.IntLocal, 2).
		CP(classfilebuilder.INVOKESPECIAL, parentInit).
		Emit(classfilebuilder.RETURN)
	bodyObj, err := Parse(mustBuildClass(t, bodyBuilder))
	if err != nil {
		t.Fatal(err)
	}
	bodyObj.MajorVersion = 55
	for _, m := range bodyObj.Methods {
		for _, a := range m.Attributes {
			if ca, ok := a.(*CodeAttribute); ok {
				ca.MaxStack = 3
				ca.MaxLocals = 3
			}
		}
	}
	parentNameIdx := sourceBridgePoolString(t, bodyObj, "demo/J11Enum")
	bodyObj.ConstantPool = append(bodyObj.ConstantPool, &ConstantClassInfo{NameIndex: parentNameIdx})
	parentClassIdx := uint16(len(bodyObj.ConstantPool))
	selfClassIdx := bodyObj.ThisClass
	enclosing := make([]byte, 4)
	binary.BigEndian.PutUint16(enclosing[0:2], parentClassIdx)
	nestHost := make([]byte, 2)
	binary.BigEndian.PutUint16(nestHost[0:2], parentClassIdx)
	bodyObj.Attributes = append(bodyObj.Attributes,
		&InnerClassesAttribute{
			Classes: []*InnerClassInfo{{
				InnerClassInfoIndex:   selfClassIdx,
				OuterClassInfoIndex:   0,
				InnerNameIndex:        0,
				InnerClassAccessFlags: 0x4010,
			}},
		},
		&UnparsedAttribute{Name: "EnclosingMethod", Length: 4, Info: enclosing},
		&UnparsedAttribute{Name: "NestHost", Length: 2, Info: nestHost},
	)

	plan := nativeEnumConstantAllocation{
		constant:       "FIRST",
		allocatedClass: "demo/J11Enum$1",
		descriptor:     "(Ljava/lang/String;I)V",
	}
	resolve := func(name string) (*ClassObject, bool) {
		if name == "demo/J11Enum$1" {
			return bodyObj, true
		}
		return nil, false
	}

	got := flatEnumConstantBodyProof(parentObj, plan, 1, nil, resolve, nil)
	if got == nil {
		t.Fatal("expected Java 11 nestmate flat enum body without MethodParameters to prove")
	}
}

func TestRetainLambdaParameterMetadataJava8Fallback(t *testing.T) {
	c := classfilebuilder.NewClass("demo/J8LambdaHost", "java/lang/Object", 0x0021)
	obj, err := Parse(mustBuildClass(t, c))
	if err != nil {
		t.Fatal(err)
	}
	obj.MajorVersion = 52

	dRetained := NewClassObjectDumper(obj)
	dRetained.options = DecompileOptions{Mode: Compatibility, RetainUnprovedSource: true}
	if !dRetained.retainLambdaParameterMetadataAllowed(0x1002) {
		t.Fatal("expected Java 8 Compatibility+RetainUnprovedSource to allow private synthetic lambda metadata")
	}
	if dRetained.retainLambdaParameterMetadataAllowed(0x0001) {
		t.Fatal("expected non-synthetic public method flags to be rejected")
	}

	dPrecision := NewClassObjectDumper(obj)
	dPrecision.options = DecompileOptions{Mode: Precision, RetainUnprovedSource: false}
	if dPrecision.retainLambdaParameterMetadataAllowed(0x1002) {
		t.Fatal("strict Precision accepted unproved lambda parameter metadata")
	}
	dPrecision.options.RetainUnprovedSource = true
	if !dPrecision.retainLambdaParameterMetadataAllowed(0x1002) {
		t.Fatal("retained Precision rejected private synthetic lambda parameter metadata")
	}
	if dPrecision.retainLambdaParameterMetadataAllowed(0x0001) {
		t.Fatal("retained Precision accepted non-synthetic public method flags")
	}
}

func TestEnumPureLiteralExtendedForms(t *testing.T) {
	extCases := []string{
		"java.lang.String.class",
		"int[].class",
		"Boolean.TRUE",
		"Boolean.FALSE",
		"Integer.valueOf(42)",
		"(Long) (42L)",
		"42",
		"null",
		`"ok"`,
	}
	for _, s := range extCases {
		if !isEnumPureLiteral(s) {
			t.Fatalf("expected isEnumPureLiteral(%q) = true", s)
		}
	}
}

func TestRetainedConstructorEscapedScalarPackAndDeclaredThrows(t *testing.T) {
	t.Run("escaped_scalar_local_pack", func(t *testing.T) {
		c := classfilebuilder.NewClass("adv/EscapedScalarPack", "adv/BaseInt", 0x0021)
		c.AddField(0x0002, "total", "I")
		tickRef, err := c.Pool().Methodref("adv/Helper", "tick", "(I)I")
		if err != nil {
			t.Fatal(err)
		}
		superRef, err := c.Pool().Methodref("adv/BaseInt", "<init>", "(II)V")
		if err != nil {
			t.Fatal(err)
		}
		totalField, err := c.Pool().Fieldref("adv/EscapedScalarPack", "total", "I")
		if err != nil {
			t.Fatal(err)
		}
		c.AddMethod(0x0001, "<init>", "(II)V").Code().
			Load(classfilebuilder.IntLocal, 1).
			CP(classfilebuilder.INVOKESTATIC, tickRef).
			Store(classfilebuilder.IntLocal, 3).
			Load(classfilebuilder.RefLocal, 0).
			Load(classfilebuilder.IntLocal, 3).
			Load(classfilebuilder.IntLocal, 2).
			Load(classfilebuilder.IntLocal, 3).
			Emit(classfilebuilder.IADD).
			CP(classfilebuilder.INVOKESPECIAL, superRef).
			Load(classfilebuilder.RefLocal, 0).
			Load(classfilebuilder.IntLocal, 3).
			CP(classfilebuilder.PUTFIELD, totalField).
			Emit(classfilebuilder.RETURN)

		raw := mustBuildClass(t, c)
		on, err := DecompileWithOptions(raw, DecompileOptions{
			Mode:                 Compatibility,
			RetainUnprovedSource: true,
		})
		if err != nil {
			t.Fatalf("DecompileWithOptions ON: %v", err)
		}
		if len(on.StubMethods) != 0 || !strings.Contains(on.Source, "$pack$") || !strings.Contains(on.Source, "this.total =") {
			t.Fatalf("expected scalar escaped local pack without stubs, got stubs=%v:\n%s", on.StubMethods, on.Source)
		}
	})

	t.Run("retained_super_ctor_checked_throws", func(t *testing.T) {
		c := classfilebuilder.NewClass("adv/ThrowsChild", "java/io/ObjectInputStream", 0x0021)
		superRef, err := c.Pool().Methodref("java/io/ObjectInputStream", "<init>", "(Ljava/io/InputStream;)V")
		if err != nil {
			t.Fatal(err)
		}
		c.AddMethod(0x0001, "<init>", "(Ljava/io/InputStream;)V").Code().
			Load(classfilebuilder.RefLocal, 0).
			Load(classfilebuilder.RefLocal, 1).
			CP(classfilebuilder.INVOKESPECIAL, superRef).
			Emit(classfilebuilder.RETURN)
		raw := mustBuildClass(t, c)

		on, err := DecompileWithOptions(raw, DecompileOptions{
			Mode:                 Compatibility,
			RetainUnprovedSource: true,
		})
		if err != nil {
			t.Fatalf("DecompileWithOptions ON: %v", err)
		}
		if len(on.StubMethods) != 0 || !strings.Contains(on.Source, "throws IOException") {
			t.Fatalf("expected throws IOException without stubs, got stubs=%v:\n%s", on.StubMethods, on.Source)
		}

		retained, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision, RetainUnprovedSource: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(retained.StubMethods) != 0 || !strings.Contains(retained.Source, "throws IOException") {
			t.Fatalf("retained Precision lost the superclass constructor throws: stubs=%v\n%s", retained.StubMethods, retained.Source)
		}

		strict, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision, RetainUnprovedSource: false})
		if err != nil {
			t.Fatal(err)
		}
		if len(strict.StubMethods) == 0 {
			t.Fatalf("strict Precision accepted an unproved throws declaration:\n%s", strict.Source)
		}
	})
}
