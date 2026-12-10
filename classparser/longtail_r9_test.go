package javaclassparser

import (
	"encoding/binary"
	"slices"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

func TestLongtailStubMethodPreservesDeclaredThrows(t *testing.T) {
	b := classfilebuilder.NewClass("example/ThrowingHost", "java/lang/Object", 0x0001).SetVersion(61)
	b.SetClassSignature("<E:Ljava/lang/Throwable;>Ljava/lang/Object;")

	mInit := b.AddMethod(0x0001, "<init>", "()V")
	b.SetMethodExceptions(mInit, []string{"Ljava/io/IOException;"})
	objInit, err := b.Pool().Methodref("java/lang/Object", "<init>", "()V")
	if err != nil {
		t.Fatalf("Methodref: %v", err)
	}
	mInit.Code().Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.INVOKESPECIAL, objInit).Emit(classfilebuilder.RETURN)

	mStep := b.AddMethod(0x0001, "stepIn", "(Ljava/lang/String;)V")
	b.SetMethodExceptions(mStep, []string{"Ljava/io/IOException;", "Ljava/sql/SQLException;"})
	mStep.Code().Emit(classfilebuilder.RETURN)

	mGeneric := b.AddMethod(0x0001, "runChecked", "()V")
	b.SetMethodExceptions(mGeneric, []string{"Ljava/lang/Throwable;"})
	b.SetMethodSignature(mGeneric, "()V^TE;")
	mGeneric.Code().Emit(classfilebuilder.RETURN)

	raw, err := b.Bytes()
	if err != nil {
		t.Fatalf("build class: %v", err)
	}
	obj, err := Parse(raw)
	if err != nil {
		t.Fatalf("parse class: %v", err)
	}
	d := NewClassObjectDumper(obj)
	if _, err := d.DumpClass(); err != nil {
		t.Fatalf("DumpClass: %v", err)
	}

	findMethod := func(name string) *MemberInfo {
		for _, m := range obj.Methods {
			if obj.ConstantPoolManager.GetUtf8(int(m.NameIndex)).Value == name {
				return m
			}
		}
		t.Fatalf("method %s not found", name)
		return nil
	}

	initStub := d.renderStubMethod(findMethod("<init>"), "<init>", "()V", "test reason")
	if initStub == nil || !strings.Contains(initStub.code, "ThrowingHost() throws IOException {") {
		t.Fatalf("constructor stub missing throws clause: %+v", initStub)
	}

	stepStub := d.renderStubMethod(findMethod("stepIn"), "stepIn", "(Ljava/lang/String;)V", "test reason")
	if stepStub == nil || !strings.Contains(stepStub.code, "void stepIn(String var0) throws IOException, SQLException {") {
		t.Fatalf("method stub missing throws clause: %+v", stepStub)
	}

	genStub := d.renderStubMethod(findMethod("runChecked"), "runChecked", "()V", "test reason")
	if genStub == nil || !strings.Contains(genStub.code, "void runChecked() throws E {") {
		t.Fatalf("generic throws stub = %+v, want throws E", genStub)
	}
	imported := d.FuncCtx.GetAllImported()
	if !slices.Contains(imported, "java.io.IOException") || !slices.Contains(imported, "java.sql.SQLException") {
		t.Fatalf("expected IOException and SQLException imports, got: %v", imported)
	}
}

func TestLongtailAnnotationClassLiteralDoesNotDoubleShortenNestedType(t *testing.T) {
	// 1. Class-level annotation referencing nested external type + primitive void.class.
	host := classfilebuilder.NewClass("example/Annotated", "java/lang/Object", 0x0001).SetVersion(61)
	host.AddClassAnnotation(classfilebuilder.Annotation{
		Descriptor: "Lexample/Marker;",
		Elements: []classfilebuilder.AnnotationEntry{
			{Name: "builder", Value: classfilebuilder.AnnotationValue{Kind: classfilebuilder.AnnotationClass, Text: "Ljava/util/stream/Stream$Builder;"}},
			{Name: "ret", Value: classfilebuilder.AnnotationValue{Kind: classfilebuilder.AnnotationClass, Text: "V"}},
		},
	}, true)
	rawHost, err := host.Bytes()
	if err != nil {
		t.Fatalf("build Annotated: %v", err)
	}
	objHost, err := Parse(rawHost)
	if err != nil {
		t.Fatalf("parse Annotated: %v", err)
	}
	srcHost, err := NewClassObjectDumper(objHost).DumpClass()
	if err != nil {
		t.Fatalf("DumpClass(Annotated): %v", err)
	}
	if strings.Contains(srcHost, "import Stream.Builder;") {
		t.Fatalf("bogus double-shortened import in Annotated:\n%s", srcHost)
	}
	if !strings.Contains(srcHost, "import java.util.stream.Stream;") {
		t.Fatalf("missing enclosing import java.util.stream.Stream:\n%s", srcHost)
	}
	if !strings.Contains(srcHost, "Stream.Builder.class") || !strings.Contains(srcHost, "void.class") {
		t.Fatalf("expected Stream.Builder.class and void.class in Annotated:\n%s", srcHost)
	}

	// 2. Annotation interface default returning nested external type.
	anno := classfilebuilder.NewClass("example/Marker", "java/lang/Object", 0x2601).SetVersion(61)
	anno.AddInterface("java/lang/annotation/Annotation")
	mVal := anno.AddMethod(0x0401, "builder", "()Ljava/lang/Class;")
	anno.SetMethodAnnotationDefault(mVal, classfilebuilder.AnnotationValue{
		Kind: classfilebuilder.AnnotationClass,
		Text: "Ljava/util/stream/Stream$Builder;",
	})
	rawAnno, err := anno.Bytes()
	if err != nil {
		t.Fatalf("build Marker: %v", err)
	}
	objAnno, err := Parse(rawAnno)
	if err != nil {
		t.Fatalf("parse Marker: %v", err)
	}
	srcAnno, err := NewClassObjectDumper(objAnno).DumpClass()
	if err != nil {
		t.Fatalf("DumpClass(Marker): %v", err)
	}
	if strings.Contains(srcAnno, "import Stream.Builder;") {
		t.Fatalf("bogus double-shortened import in Marker:\n%s", srcAnno)
	}
	if !strings.Contains(srcAnno, "default Stream.Builder.class") {
		t.Fatalf("expected default Stream.Builder.class in Marker:\n%s", srcAnno)
	}
}

func TestLongtailStaticMethodSkipsEnclosingTypeVarSignature(t *testing.T) {
	b := classfilebuilder.NewClass("example/Box", "java/lang/Object", 0x0011).SetVersion(61)
	b.SetClassSignature("<T:Ljava/lang/Object;>Ljava/lang/Object;")

	// (a) Static helper with out-of-scope enclosing class type variable T (non-Java JVM bytecode pattern).
	mBad := b.AddMethod(0x0019, "getOrNullImpl", "(Ljava/lang/Object;)Ljava/lang/Object;")
	b.SetMethodSignature(mBad, "(Ljava/lang/Object;)TT;")
	mBad.Code().Load(classfilebuilder.RefLocal, 0).Emit(classfilebuilder.ARETURN)

	// (b) Static generic method declaring its own <T> formal parameter must keep <T>.
	mGoodStatic := b.AddMethod(0x0009, "identity", "(Ljava/lang/Object;)Ljava/lang/Object;")
	b.SetMethodSignature(mGoodStatic, "<T:Ljava/lang/Object;>(TT;)TT;")
	mGoodStatic.Code().Load(classfilebuilder.RefLocal, 0).Emit(classfilebuilder.ARETURN)

	// (c) Instance method referencing class-level T must keep T.
	mInst := b.AddMethod(0x0001, "value", "()Ljava/lang/Object;")
	b.SetMethodSignature(mInst, "()TT;")
	mInst.Code().Emit(classfilebuilder.ACONST_NULL).Emit(classfilebuilder.ARETURN)

	raw, err := b.Bytes()
	if err != nil {
		t.Fatalf("build Box: %v", err)
	}
	obj, err := Parse(raw)
	if err != nil {
		t.Fatalf("parse Box: %v", err)
	}
	d := NewClassObjectDumper(obj)
	src, err := d.DumpClass()
	if err != nil {
		t.Fatalf("DumpClass(Box): %v", err)
	}
	if !strings.Contains(src, "public static final Object getOrNullImpl(Object") {
		t.Fatalf("static method with out-of-scope class type var should fall back to Object:\n%s", src)
	}
	if !strings.Contains(src, "public static <T> T identity(T") {
		t.Fatalf("static method declaring own <T> must preserve <T>:\n%s", src)
	}
	if !strings.Contains(src, "public T value()") {
		t.Fatalf("instance method must preserve class type var T:\n%s", src)
	}

	// Stub path must apply the exact same static scope guard.
	for _, m := range obj.Methods {
		if obj.ConstantPoolManager.GetUtf8(int(m.NameIndex)).Value == "getOrNullImpl" {
			stub := d.renderStubMethod(m, "getOrNullImpl", "(Ljava/lang/Object;)Ljava/lang/Object;", "test")
			if stub == nil || !strings.Contains(stub.code, "public static final Object getOrNullImpl(Object") {
				t.Fatalf("static stub with out-of-scope class type var = %+v, want Object", stub)
			}
		}
	}
}

func TestLongtailCrossUnitCanonicalRecordAccessorRewrite(t *testing.T) {
	// Build a standalone final java.lang.Record `example/Outer$Pair` with two components:
	// - `a` (I): canonical 5-byte `aload_0; getfield a; ireturn` public accessor
	// - `b` (I): non-canonical accessor returning constant 99 (must NOT rewrite getfield to b())
	rec := classfilebuilder.NewClass("example/Outer$Pair", "java/lang/Record", 0x0011).SetVersion(61)
	rec.AddField(0x0012, "a", "I")
	rec.AddField(0x0012, "b", "I")

	mustIdx := func(idx uint16, err error) uint16 {
		t.Helper()
		if err != nil {
			t.Fatalf("constant pool: %v", err)
		}
		return idx
	}

	mA := rec.AddMethod(0x0001, "a", "()I")
	fARef := mustIdx(rec.Pool().Fieldref("example/Outer$Pair", "a", "I"))
	mA.Code().Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.GETFIELD, fARef).Emit(classfilebuilder.IRETURN)

	mB := rec.AddMethod(0x0001, "b", "()I")
	mB.Code().Byte(classfilebuilder.BIPUSH, 99).Emit(classfilebuilder.IRETURN)

	// Build JVM Record attribute payload using constant pool utf8 indices.
	nameA := mustIdx(rec.Pool().UTF8("a"))
	descI := mustIdx(rec.Pool().UTF8("I"))
	nameB := mustIdx(rec.Pool().UTF8("b"))
	recPayload := make([]byte, 2+2*6)
	binary.BigEndian.PutUint16(recPayload[0:2], 2)
	binary.BigEndian.PutUint16(recPayload[2:4], nameA)
	binary.BigEndian.PutUint16(recPayload[4:6], descI)
	binary.BigEndian.PutUint16(recPayload[6:8], 0)
	binary.BigEndian.PutUint16(recPayload[8:10], nameB)
	binary.BigEndian.PutUint16(recPayload[10:12], descI)
	binary.BigEndian.PutUint16(recPayload[12:14], 0)
	rec.AddClassAttribute("Record", recPayload)

	rawRec, err := rec.Bytes()
	if err != nil {
		t.Fatalf("build record: %v", err)
	}

	// Build a sibling class `example/Outer` that reads both private fields via getfield.
	outer := classfilebuilder.NewClass("example/Outer", "java/lang/Object", 0x0001).SetVersion(61)
	mRead := outer.AddMethod(0x0009, "readBoth", "(Lexample/Outer$Pair;)I")
	oARef := mustIdx(outer.Pool().Fieldref("example/Outer$Pair", "a", "I"))
	oBRef := mustIdx(outer.Pool().Fieldref("example/Outer$Pair", "b", "I"))
	mRead.Code().
		Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.GETFIELD, oARef).
		Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.GETFIELD, oBRef).
		Emit(classfilebuilder.IADD).Emit(classfilebuilder.IRETURN)
	rawOuter, err := outer.Bytes()
	if err != nil {
		t.Fatalf("build outer: %v", err)
	}

	objOuter, err := Parse(rawOuter)
	if err != nil {
		t.Fatalf("parse outer: %v", err)
	}
	d := NewClassObjectDumper(objOuter)
	resolveBytes := func(name string) ([]byte, bool) {
		switch name {
		case "example/Outer$Pair":
			return rawRec, true
		case "example/Outer":
			return rawOuter, true
		default:
			return nil, false
		}
	}
	d.declarationResolver = resolveBytes
	d.foldSiblingResolver = resolveBytes

	check := d.buildCanonicalRecordAccessor()
	if check == nil {
		t.Fatal("buildCanonicalRecordAccessor returned nil")
	}
	if !check("example/Outer$Pair", "a", "I") {
		t.Fatal("expected canonical 5-byte record accessor `a` to return true")
	}
	if check("example/Outer$Pair", "b", "I") {
		t.Fatal("expected non-canonical overridden record accessor `b` to return false")
	}

	src, err := d.DumpClass()
	if err != nil {
		t.Fatalf("DumpClass(Outer): %v", err)
	}
	if !strings.Contains(src, "var0.a()") {
		t.Fatalf("expected canonical record component read to render as var0.a(), got:\n%s", src)
	}
	if strings.Contains(src, "var0.b()") || !strings.Contains(src, "var0.b") {
		t.Fatalf("expected non-canonical record component read to keep field access var0.b, got:\n%s", src)
	}
}
