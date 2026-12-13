package javaclassparser

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

func TestLongtailStringNullLiteralReceiverPreserved(t *testing.T) {
	b := classfilebuilder.NewClass("example/NullTextCheck", "java/lang/Object", 0x0001).SetVersion(61)
	m := b.AddMethod(0x0009, "isNullWord", "(Ljava/lang/String;)Z")
	nullStrIdx, err := b.Pool().String("null")
	if err != nil {
		t.Fatalf("String CP: %v", err)
	}
	eqIdx, err := b.Pool().Methodref("java/lang/String", "equals", "(Ljava/lang/Object;)Z")
	if err != nil {
		t.Fatalf("Methodref CP: %v", err)
	}
	c := m.Code()
	c.LDC(nullStrIdx)
	c.Load(classfilebuilder.RefLocal, 0)
	c.CP(classfilebuilder.INVOKEVIRTUAL, eqIdx)
	c.Emit(classfilebuilder.IRETURN)

	raw, err := b.Bytes()
	if err != nil {
		t.Fatalf("build class: %v", err)
	}
	obj, err := Parse(raw)
	if err != nil {
		t.Fatalf("parse class: %v", err)
	}
	d := NewClassObjectDumper(obj)
	d.options.RetainUnprovedSource = true
	src, err := d.DumpClass()
	if err != nil {
		t.Fatalf("DumpClass: %v", err)
	}
	if strings.Contains(src, "((String)(null)).equals") {
		t.Fatalf("String literal \"null\" was miscompiled as null reference receiver:\n%s", src)
	}
	if !strings.Contains(src, `"null".equals(`) {
		t.Fatalf("expected \"null\".equals(...) in output:\n%s", src)
	}
}

func TestLongtailTopLevelTryFinallyConsumesSharedNullReturn(t *testing.T) {
	b := classfilebuilder.NewClass("example/TopLevelFinallyNull", "java/lang/Object", 0x0001).SetVersion(61)
	m := b.AddMethod(0x0009, "run", "(ZLexample/Holder;)Ljava/lang/Object;")
	workIdx, err := b.Pool().Methodref("example/Holder", "work", "()V")
	if err != nil {
		t.Fatalf("Methodref work: %v", err)
	}
	failIdx, err := b.Pool().Methodref("example/Holder", "onError", "(Ljava/lang/Throwable;)V")
	if err != nil {
		t.Fatalf("Methodref onError: %v", err)
	}
	fieldIdx, err := b.Pool().Fieldref("example/Holder", "owner", "Ljava/lang/Thread;")
	if err != nil {
		t.Fatalf("Fieldref owner: %v", err)
	}
	c := m.Code()
	lTryStart := c.NewLabel()
	lTryEnd := c.NewLabel()
	lCatch := c.NewLabel()
	lCatchEnd := c.NewLabel()
	lFinally := c.NewLabel()
	lFinallySkip := c.NewLabel()
	lRet := c.NewLabel()

	// try { holder.work(); }
	c.Mark(lTryStart)
	c.Load(classfilebuilder.RefLocal, 1).CP(classfilebuilder.INVOKEVIRTUAL, workIdx)
	c.Mark(lTryEnd)
	// normal cleanup: if (flag) { holder.owner = null; } goto lRet
	c.Load(classfilebuilder.IntLocal, 0).Branch(classfilebuilder.IFEQ, lRet)
	c.Load(classfilebuilder.RefLocal, 1).Emit(classfilebuilder.ACONST_NULL).CP(classfilebuilder.PUTFIELD, fieldIdx)
	c.Branch(classfilebuilder.GOTO, lRet)

	// catch (Throwable t) { holder.onError(t); }
	c.Mark(lCatch)
	c.Store(classfilebuilder.RefLocal, 2)
	c.Load(classfilebuilder.RefLocal, 1).Load(classfilebuilder.RefLocal, 2).CP(classfilebuilder.INVOKEVIRTUAL, failIdx)
	c.Mark(lCatchEnd)
	// catch cleanup: if (flag) { holder.owner = null; } goto lRet
	c.Load(classfilebuilder.IntLocal, 0).Branch(classfilebuilder.IFEQ, lRet)
	c.Load(classfilebuilder.RefLocal, 1).Emit(classfilebuilder.ACONST_NULL).CP(classfilebuilder.PUTFIELD, fieldIdx)
	c.Branch(classfilebuilder.GOTO, lRet)

	// catch-all: if (flag) { holder.owner = null; } athrow
	c.Mark(lFinally)
	c.Store(classfilebuilder.RefLocal, 3)
	c.Load(classfilebuilder.IntLocal, 0).Branch(classfilebuilder.IFEQ, lFinallySkip)
	c.Load(classfilebuilder.RefLocal, 1).Emit(classfilebuilder.ACONST_NULL).CP(classfilebuilder.PUTFIELD, fieldIdx)
	c.Mark(lFinallySkip)
	c.Load(classfilebuilder.RefLocal, 3).Emit(classfilebuilder.ATHROW)

	// shared return null
	c.Mark(lRet)
	c.Emit(classfilebuilder.ACONST_NULL).Emit(classfilebuilder.ARETURN)

	c.Catch(lTryStart, lTryEnd, lCatch, "java/lang/Throwable")
	c.Catch(lTryStart, lTryEnd, lFinally, "")
	c.Catch(lCatch, lCatchEnd, lFinally, "")

	raw, err := b.Bytes()
	if err != nil {
		t.Fatalf("build class: %v", err)
	}
	obj, err := Parse(raw)
	if err != nil {
		t.Fatalf("parse class: %v", err)
	}
	src, err := NewClassObjectDumper(obj).DumpClass()
	if err != nil {
		t.Fatalf("DumpClass: %v", err)
	}
	if !strings.Contains(src, "finally{") {
		t.Fatalf("expected recovered finally block in:\n%s", src)
	}
	if idx := strings.LastIndex(src, "finally{"); idx >= 0 {
		afterFinally := src[idx:]
		if strings.Contains(afterFinally, "return null;") {
			t.Fatalf("unreachable trailing return null after finally block:\n%s", src)
		}
	}
}

func TestLongtailEnumConstantInlineGenericVarargsArray(t *testing.T) {
	b := classfilebuilder.NewClass("example/Kind", "java/lang/Enum", 0x4031).SetVersion(61)
	b.SetClassSignature("Ljava/lang/Enum<Lexample/Kind;>;")
	b.AddField(0x4019, "ALPHA", "Lexample/Kind;")
	b.AddField(0x101a, "$VALUES", "[Lexample/Kind;")
	b.AddField(0x0012, "items", "Ljava/util/List;")

	enumSuper, err := b.Pool().Methodref("java/lang/Enum", "<init>", "(Ljava/lang/String;I)V")
	if err != nil {
		t.Fatalf("Methodref Enum.<init>: %v", err)
	}
	itemsFld, err := b.Pool().Fieldref("example/Kind", "items", "Ljava/util/List;")
	if err != nil {
		t.Fatalf("Fieldref items: %v", err)
	}
	ctor := b.AddMethod(0x0002, "<init>", "(Ljava/lang/String;ILjava/util/List;)V")
	ctor.Code().
		Load(classfilebuilder.RefLocal, 0).Load(classfilebuilder.RefLocal, 1).Load(classfilebuilder.IntLocal, 2).
		CP(classfilebuilder.INVOKESPECIAL, enumSuper).
		Load(classfilebuilder.RefLocal, 0).Load(classfilebuilder.RefLocal, 3).CP(classfilebuilder.PUTFIELD, itemsFld).
		Emit(classfilebuilder.RETURN)

	kindCls, err := b.Pool().Class("example/Kind")
	if err != nil {
		t.Fatalf("Class Kind: %v", err)
	}
	strCls, err := b.Pool().Class("java/lang/String")
	if err != nil {
		t.Fatalf("Class String: %v", err)
	}
	alphaName, err := b.Pool().String("ALPHA")
	if err != nil {
		t.Fatalf("String ALPHA: %v", err)
	}
	elemA, err := b.Pool().String("a")
	if err != nil {
		t.Fatalf("String a: %v", err)
	}
	asList, err := b.Pool().Methodref("java/util/Arrays", "asList", "([Ljava/lang/Object;)Ljava/util/List;")
	if err != nil {
		t.Fatalf("Methodref Arrays.asList: %v", err)
	}
	selfCtor, err := b.Pool().Methodref("example/Kind", "<init>", "(Ljava/lang/String;ILjava/util/List;)V")
	if err != nil {
		t.Fatalf("Methodref Kind.<init>: %v", err)
	}
	alphaFld, err := b.Pool().Fieldref("example/Kind", "ALPHA", "Lexample/Kind;")
	if err != nil {
		t.Fatalf("Fieldref ALPHA: %v", err)
	}
	valuesFld, err := b.Pool().Fieldref("example/Kind", "$VALUES", "[Lexample/Kind;")
	if err != nil {
		t.Fatalf("Fieldref $VALUES: %v", err)
	}

	valuesClone, err := b.Pool().Methodref("[Lexample/Kind;", "clone", "()Ljava/lang/Object;")
	if err != nil {
		t.Fatalf("Methodref clone: %v", err)
	}
	arrCls, err := b.Pool().Class("[Lexample/Kind;")
	if err != nil {
		t.Fatalf("Class [Lexample/Kind;: %v", err)
	}
	enumValueOf, err := b.Pool().Methodref("java/lang/Enum", "valueOf", "(Ljava/lang/Class;Ljava/lang/String;)Ljava/lang/Enum;")
	if err != nil {
		t.Fatalf("Methodref Enum.valueOf: %v", err)
	}
	valuesHelper, err := b.Pool().Methodref("example/Kind", "$values", "()[Lexample/Kind;")
	if err != nil {
		t.Fatalf("Methodref $values: %v", err)
	}

	b.AddMethod(0x0009, "values", "()[Lexample/Kind;").Code().
		CP(classfilebuilder.GETSTATIC, valuesFld).CP(classfilebuilder.INVOKEVIRTUAL, valuesClone).CP(classfilebuilder.CHECKCAST, arrCls).Emit(classfilebuilder.ARETURN)
	b.AddMethod(0x0009, "valueOf", "(Ljava/lang/String;)Lexample/Kind;").Code().
		LDC(kindCls).Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.INVOKESTATIC, enumValueOf).CP(classfilebuilder.CHECKCAST, kindCls).Emit(classfilebuilder.ARETURN)
	b.AddMethod(0x100a, "$values", "()[Lexample/Kind;").Code().
		Emit(classfilebuilder.ICONST_1).CP(classfilebuilder.ANEWARRAY, kindCls).
		Emit(classfilebuilder.DUP).Emit(classfilebuilder.ICONST_0).CP(classfilebuilder.GETSTATIC, alphaFld).Emit(classfilebuilder.AASTORE).
		Emit(classfilebuilder.ARETURN)

	clinit := b.AddMethod(0x0008, "<clinit>", "()V")
	clinit.Code().
		CP(classfilebuilder.NEW, kindCls).Emit(classfilebuilder.DUP).
		LDC(alphaName).Emit(classfilebuilder.ICONST_0).
		Emit(classfilebuilder.ICONST_1).CP(classfilebuilder.ANEWARRAY, strCls).
		Emit(classfilebuilder.DUP).Emit(classfilebuilder.ICONST_0).LDC(elemA).Emit(classfilebuilder.AASTORE).
		CP(classfilebuilder.INVOKESTATIC, asList).
		CP(classfilebuilder.INVOKESPECIAL, selfCtor).
		CP(classfilebuilder.PUTSTATIC, alphaFld).
		CP(classfilebuilder.INVOKESTATIC, valuesHelper).
		CP(classfilebuilder.PUTSTATIC, valuesFld).
		Emit(classfilebuilder.RETURN)

	raw, err := b.Bytes()
	if err != nil {
		t.Fatalf("build enum: %v", err)
	}
	obj, err := Parse(raw)
	if err != nil {
		t.Fatalf("parse enum: %v", err)
	}
	src, err := NewClassObjectDumper(obj).DumpClass()
	if err != nil {
		t.Fatalf("DumpClass(enum): %v", err)
	}
	if strings.Contains(src, "ALPHA = new Kind(") {
		t.Fatalf("enum constant ALPHA was left in static block instead of hoisted:\n%s", src)
	}
	if !strings.Contains(src, "ALPHA(Arrays.asList(") {
		t.Fatalf("expected hoisted enum constant ALPHA(Arrays.asList(...)):\n%s", src)
	}
}
