package javaclassparser

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

func TestLongtailForStatementSynchronizedPrefixAndNoMonitorLeak(t *testing.T) {
	// Models a for-loop containing a synchronized block whose bytecode emits
	// a pure local null-init (`aconst_null; astore`) between `monitorenter`
	// and the synthetic catch-all `tryStart`. Previously this missed pairing
	// in SynchronizeRewriter AND leaked bare `monitor_enter;` because
	// ForStatement bypassed statementListToString.
	b := classfilebuilder.NewClass("example/SyncLoop", "java/lang/Object", 0x0001).SetVersion(61)
	b.AddField(0x0012, "lock", "Ljava/lang/Object;")
	lockFld, err := b.Pool().Fieldref("example/SyncLoop", "lock", "Ljava/lang/Object;")
	if err != nil {
		t.Fatalf("Fieldref lock: %v", err)
	}
	stepM, err := b.Pool().Methodref("example/SyncLoop", "step", "(ILjava/lang/Object;)V")
	if err != nil {
		t.Fatalf("Methodref step: %v", err)
	}

	m := b.AddMethod(0x0001, "runAll", "(I)V")
	c := m.Code()
	lHead := c.NewLabel()
	lDone := c.NewLabel()
	lTryStart := c.NewLabel()
	lTryEnd := c.NewLabel()
	lCatch := c.NewLabel()
	lCatchEnd := c.NewLabel()

	// int i = 0;
	c.Emit(classfilebuilder.ICONST_0).Store(classfilebuilder.IntLocal, 2)
	c.Mark(lHead)
	c.Load(classfilebuilder.IntLocal, 2).Load(classfilebuilder.IntLocal, 1).Branch(classfilebuilder.IF_ICMPGE, lDone)

	// synchronized (this.lock) { Object tmp = null; step(i, tmp); }
	c.Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.GETFIELD, lockFld)
	c.Emit(classfilebuilder.DUP).Store(classfilebuilder.RefLocal, 3)
	c.Emit(classfilebuilder.MONITORENTER)
	// Pure local assignment before tryStart (DEX/Kotlin pattern).
	c.Emit(classfilebuilder.ACONST_NULL).Store(classfilebuilder.RefLocal, 4)

	c.Mark(lTryStart)
	c.Load(classfilebuilder.RefLocal, 0).Load(classfilebuilder.IntLocal, 2).Load(classfilebuilder.RefLocal, 4)
	c.CP(classfilebuilder.INVOKEVIRTUAL, stepM)
	c.Load(classfilebuilder.RefLocal, 3).Emit(classfilebuilder.MONITOREXIT)
	c.Mark(lTryEnd)

	// i++; goto lHead;
	c.IInc(2, 1)
	c.Branch(classfilebuilder.GOTO, lHead)

	// catch-all handler
	c.Mark(lCatch)
	c.Store(classfilebuilder.RefLocal, 5)
	c.Load(classfilebuilder.RefLocal, 3).Emit(classfilebuilder.MONITOREXIT)
	c.Mark(lCatchEnd)
	c.Load(classfilebuilder.RefLocal, 5).Emit(classfilebuilder.ATHROW)

	c.Mark(lDone)
	c.Emit(classfilebuilder.RETURN)

	c.Catch(lTryStart, lTryEnd, lCatch, "")
	c.Catch(lCatch, lCatchEnd, lCatch, "")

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
	if strings.Contains(src, "monitor_enter") || strings.Contains(src, "monitor_exit") {
		t.Fatalf("leaked monitor sentinel in ForStatement output:\n%s", src)
	}
	if strings.Contains(src, "undecompilable") {
		t.Fatalf("unexpected stub for synchronized-in-for-loop:\n%s", src)
	}
	if !strings.Contains(src, "synchronized(") {
		t.Fatalf("expected recovered synchronized block inside loop:\n%s", src)
	}
}

func TestLongtailNonStaticGuardAndShortCircuitPrimitiveArrayReturn(t *testing.T) {
	// Models a non-static method with an outer `if (a || b)` guard entering a
	// short-circuit boolean return that passes an inline `new char[]{'+', '-'}`
	// varargs array. Exercises Fix #1 (no FunctionType receiver double-prepend)
	// and Fix #2 (primitive branch array inline + no branch-overflow drop of
	// `return false;`).
	b := classfilebuilder.NewClass("example/TokenGuard", "java/lang/Object", 0x0001).SetVersion(61)
	b.AddField(0x0002, "sep", "C")
	b.AddField(0x0002, "altSep", "C")
	sepFld, err := b.Pool().Fieldref("example/TokenGuard", "sep", "C")
	if err != nil {
		t.Fatalf("Fieldref sep: %v", err)
	}
	altFld, err := b.Pool().Fieldref("example/TokenGuard", "altSep", "C")
	if err != nil {
		t.Fatalf("Fieldref altSep: %v", err)
	}
	isCur, err := b.Pool().Methodref("example/TokenGuard", "isCur", "(C)Z")
	if err != nil {
		t.Fatalf("Methodref isCur: %v", err)
	}
	isNext, err := b.Pool().Methodref("example/TokenGuard", "isNext", "([C)Z")
	if err != nil {
		t.Fatalf("Methodref isNext: %v", err)
	}
	isDigit, err := b.Pool().Methodref("example/TokenGuard", "isDigit", "()Z")
	if err != nil {
		t.Fatalf("Methodref isDigit: %v", err)
	}

	m := b.AddMethod(0x0001, "isEligible", "(Z)Z")
	c := m.Code()
	lInner := c.NewLabel()
	lFalse := c.NewLabel()
	lInnerTrue := c.NewLabel()
	lInnerFalse := c.NewLabel()
	lRet := c.NewLabel()

	// if (this.isCur(this.sep) || (flag && this.isCur(this.altSep))) {
	//     return this.isDigit() || this.isNext(new char[]{'+', '-'});
	// }
	// return false;
	c.Load(classfilebuilder.RefLocal, 0).Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.GETFIELD, sepFld)
	c.CP(classfilebuilder.INVOKEVIRTUAL, isCur).Branch(classfilebuilder.IFNE, lInner)
	c.Load(classfilebuilder.IntLocal, 1).Branch(classfilebuilder.IFEQ, lFalse)
	c.Load(classfilebuilder.RefLocal, 0).Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.GETFIELD, altFld)
	c.CP(classfilebuilder.INVOKEVIRTUAL, isCur).Branch(classfilebuilder.IFEQ, lFalse)

	c.Mark(lInner)
	c.Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.INVOKEVIRTUAL, isDigit).Branch(classfilebuilder.IFNE, lInnerTrue)
	c.Load(classfilebuilder.RefLocal, 0)
	c.Emit(classfilebuilder.ICONST_2).Byte(classfilebuilder.NEWARRAY, 5) // T_CHAR = 5
	c.Emit(classfilebuilder.DUP).Emit(classfilebuilder.ICONST_0).Byte(classfilebuilder.BIPUSH, '+').Emit(classfilebuilder.CASTORE)
	c.Emit(classfilebuilder.DUP).Emit(classfilebuilder.ICONST_1).Byte(classfilebuilder.BIPUSH, '-').Emit(classfilebuilder.CASTORE)
	c.CP(classfilebuilder.INVOKEVIRTUAL, isNext).Branch(classfilebuilder.IFEQ, lInnerFalse)

	c.Mark(lInnerTrue)
	c.Emit(classfilebuilder.ICONST_1).Branch(classfilebuilder.GOTO, lRet)
	c.Mark(lInnerFalse)
	c.Emit(classfilebuilder.ICONST_0)
	c.Mark(lRet)
	c.Emit(classfilebuilder.IRETURN)

	c.Mark(lFalse)
	c.Emit(classfilebuilder.ICONST_0).Emit(classfilebuilder.IRETURN)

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
	if strings.Contains(src, "undecompilable") {
		t.Fatalf("unexpected stub in output:\n%s", src)
	}
	if !strings.Contains(src, "altSep") {
		t.Fatalf("outer guard field altSep was silently dropped:\n%s", src)
	}
	if !strings.Contains(src, "return false;") {
		t.Fatalf("outer return false; branch was silently dropped:\n%s", src)
	}
	if !strings.Contains(src, "new char[]") {
		t.Fatalf("expected inline primitive char[] array initializer:\n%s", src)
	}
}

func TestLongtailGuardAndInteriorCheckcastShortCircuitReturn(t *testing.T) {
	// Models an outer `if (flag || alt)` entering a short-circuit boolean return
	// whose interior branch arm performs an OP_CHECKCAST before calling a method
	// on the cast target. Exercises Fix #2's interior unadopted checkcast
	// rejection (routing cleanly to lowerClosedStackPhi) and the collapsed
	// condition branch-overflow guard so `return false;` is never dropped.
	b := classfilebuilder.NewClass("example/CastGuard", "java/lang/Object", 0x0001).SetVersion(61)
	strCls, err := b.Pool().Class("java/lang/String")
	if err != nil {
		t.Fatalf("Class String: %v", err)
	}
	isEmptyM, err := b.Pool().Methodref("java/lang/String", "isEmpty", "()Z")
	if err != nil {
		t.Fatalf("Methodref isEmpty: %v", err)
	}
	startsWithM, err := b.Pool().Methodref("java/lang/String", "startsWith", "(Ljava/lang/String;)Z")
	if err != nil {
		t.Fatalf("Methodref startsWith: %v", err)
	}
	prefixStr, err := b.Pool().String("e")
	if err != nil {
		t.Fatalf("String e: %v", err)
	}

	m := b.AddMethod(0x0009, "matches", "(ZZLjava/lang/Object;Z)Z")
	c := m.Code()
	lInner := c.NewLabel()
	lOuterFalse := c.NewLabel()
	lTrue := c.NewLabel()
	lFalse := c.NewLabel()
	lMerge := c.NewLabel()

	// if (flag || alt) {
	//     return fast || (!((String) obj).isEmpty() && ((String) obj).startsWith("e"));
	// }
	// return false;
	c.Load(classfilebuilder.IntLocal, 0).Branch(classfilebuilder.IFNE, lInner)
	c.Load(classfilebuilder.IntLocal, 1).Branch(classfilebuilder.IFEQ, lOuterFalse)

	c.Mark(lInner)
	c.Load(classfilebuilder.IntLocal, 3).Branch(classfilebuilder.IFNE, lTrue)
	c.Load(classfilebuilder.RefLocal, 2).CP(classfilebuilder.CHECKCAST, strCls)
	c.CP(classfilebuilder.INVOKEVIRTUAL, isEmptyM).Branch(classfilebuilder.IFNE, lFalse)
	c.Load(classfilebuilder.RefLocal, 2).CP(classfilebuilder.CHECKCAST, strCls)
	c.LDC(prefixStr).CP(classfilebuilder.INVOKEVIRTUAL, startsWithM).Branch(classfilebuilder.IFEQ, lFalse)

	c.Mark(lTrue)
	c.Emit(classfilebuilder.ICONST_1).Branch(classfilebuilder.GOTO, lMerge)
	c.Mark(lFalse)
	c.Emit(classfilebuilder.ICONST_0)
	c.Mark(lMerge)
	c.Emit(classfilebuilder.IRETURN)

	c.Mark(lOuterFalse)
	c.Emit(classfilebuilder.ICONST_0).Emit(classfilebuilder.IRETURN)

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
	if strings.Contains(src, "undecompilable") {
		t.Fatalf("unexpected stub in output:\n%s", src)
	}
	if !strings.Contains(src, "return false;") {
		t.Fatalf("outer return false; branch was dropped:\n%s", src)
	}
	if !strings.Contains(src, "startsWith") || !strings.Contains(src, "isEmpty") {
		t.Fatalf("inner short-circuit calls missing:\n%s", src)
	}
}
