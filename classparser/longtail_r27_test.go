package javaclassparser

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

func TestLongtailR27NestedEnumWithBridgeTypeVarSignatureNotGeneric(t *testing.T) {
	// Outer generic class: public class demo.Holder<T>
	outer := classfilebuilder.NewClass("demo/Holder", "java/lang/Object", 0x0021)
	outer.SetVersion(52)
	outer.SetClassSignature("<T:Ljava/lang/Object;>Ljava/lang/Object;")
	outer.SetInnerClasses([]classfilebuilder.InnerClassSpec{
		{Inner: "Ldemo/Holder$EntryFilter;", Outer: "Ldemo/Holder;", Name: "EntryFilter", Flags: 0x4408},
		{Inner: "Ldemo/Holder$BoundRule;", Outer: "Ldemo/Holder;", Name: "BoundRule", Flags: 0x0009},
	})
	outerRaw, err := outer.Bytes()
	if err != nil {
		t.Fatalf("outer Bytes: %v", err)
	}

	// Generic 2-parameter interface: public interface demo.PairRule<A, B>
	iface := classfilebuilder.NewClass("demo/PairRule", "java/lang/Object", 0x0601)
	iface.SetVersion(52)
	iface.SetClassSignature("<A:Ljava/lang/Object;B:Ljava/lang/Object;>Ljava/lang/Object;")
	ifaceRaw, err := iface.Bytes()
	if err != nil {
		t.Fatalf("iface Bytes: %v", err)
	}

	// Static nested abstract enum with an optimizer-copied synthetic abstract method
	// carrying Signature "(TT;)Z". JLS §8.9 forbids generic enum headers (`enum Foo<T>`)
	// and requires undeclared signature type variables on the enum method to erase to Object.
	mustIdx := func(idx uint16, err error) uint16 {
		t.Helper()
		if err != nil {
			t.Fatalf("pool entry: %v", err)
		}
		return idx
	}
	enumCB := classfilebuilder.NewClass("demo/Holder$EntryFilter", "java/lang/Enum", 0x4421)
	enumCB.SetVersion(52)
	enumCB.SetClassSignature("Ljava/lang/Enum<Ldemo/Holder$EntryFilter;>;")
	enumCB.SetInnerClasses([]classfilebuilder.InnerClassSpec{
		{Inner: "Ldemo/Holder$EntryFilter;", Outer: "Ldemo/Holder;", Name: "EntryFilter", Flags: 0x4409},
	})
	ep := enumCB.Pool()
	enumClsIdx := mustIdx(ep.Class("demo/Holder$EntryFilter"))
	enumArrIdx := mustIdx(ep.Class("[Ldemo/Holder$EntryFilter;"))
	valuesField := mustIdx(ep.Fieldref("demo/Holder$EntryFilter", "$VALUES", "[Ldemo/Holder$EntryFilter;"))
	cloneRef := mustIdx(ep.Methodref("[Ldemo/Holder$EntryFilter;", "clone", "()Ljava/lang/Object;"))
	enumCB.AddField(0x101a, "$VALUES", "[Ldemo/Holder$EntryFilter;")
	enumCB.AddMethod(0x0009, "values", "()[Ldemo/Holder$EntryFilter;").Code().
		CP(classfilebuilder.GETSTATIC, valuesField).
		CP(classfilebuilder.INVOKEVIRTUAL, cloneRef).
		CP(classfilebuilder.CHECKCAST, enumArrIdx).
		Emit(classfilebuilder.ARETURN)
	enumCB.AddMethod(0x0008, "<clinit>", "()V").Code().
		Emit(classfilebuilder.ICONST_0).
		CP(classfilebuilder.ANEWARRAY, enumClsIdx).
		CP(classfilebuilder.PUTSTATIC, valuesField).
		Emit(classfilebuilder.RETURN)
	synthApply := enumCB.AddMethod(0x1401, "accepts", "(Ljava/lang/Object;)Z")
	enumCB.SetMethodSignature(synthApply, "(TT;)Z")
	enumRaw, err := enumCB.Bytes()
	if err != nil {
		t.Fatalf("enum Bytes: %v", err)
	}

	// Flattened inner class declaring its own <N extends Number> while referencing
	// outer unproved <T> in superinterface PairRule<N, T>.
	ruleCB := classfilebuilder.NewClass("demo/Holder$BoundRule", "java/lang/Object", 0x0021)
	ruleCB.SetVersion(52)
	ruleCB.AddInterface("demo/PairRule")
	ruleCB.SetClassSignature("<N:Ljava/lang/Number;>Ljava/lang/Object;Ldemo/PairRule<TN;TT;>;")
	ruleCB.SetInnerClasses([]classfilebuilder.InnerClassSpec{
		{Inner: "Ldemo/Holder$BoundRule;", Outer: "Ldemo/Holder;", Name: "BoundRule", Flags: 0x0009},
	})
	ruleRaw, err := ruleCB.Bytes()
	if err != nil {
		t.Fatalf("rule Bytes: %v", err)
	}

	resolver := func(name string) ([]byte, bool) {
		switch name {
		case "demo/Holder":
			return outerRaw, true
		case "demo/PairRule":
			return ifaceRaw, true
		case "demo/Holder$EntryFilter":
			return enumRaw, true
		case "demo/Holder$BoundRule":
			return ruleRaw, true
		default:
			return nil, false
		}
	}

	if _, strictErr := DecompileWithOptions(enumRaw, DecompileOptions{
		Mode:    Precision,
		Resolve: resolver,
	}); strictErr == nil || !strings.Contains(strictErr.Error(), "unbound original enclosing erasure") {
		t.Fatalf("expected strict Precision mode to fail closed on out-of-scope static enum type variable, got err=%v", strictErr)
	}

	res, err := DecompileWithOptions(enumRaw, DecompileOptions{
		Mode:                 Precision,
		RetainUnprovedSource: true,
		Resolve:              resolver,
	})
	if err != nil {
		t.Fatalf("enum DecompileWithOptions(retained): %v", err)
	}
	if strings.Contains(res.Source, "enum EntryFilter<") || strings.Contains(res.Source, "enum Holder$EntryFilter<") {
		t.Fatalf("illegal generic enum header emitted:\n%s", res.Source)
	}
	if strings.Contains(res.Source, "accepts(T ") {
		t.Fatalf("undeclared type variable T leaked into enum method parameter:\n%s", res.Source)
	}
	if !strings.Contains(res.Source, "boolean accepts(Object ") {
		t.Fatalf("expected erased Object parameter on synthetic abstract enum method:\n%s", res.Source)
	}

	retainedRule, err := DecompileWithOptions(ruleRaw, DecompileOptions{
		Mode:                 Precision,
		RetainUnprovedSource: true,
		Resolve:              resolver,
	})
	if err != nil {
		t.Fatalf("rule DecompileWithOptions(retained): %v", err)
	}
	if !strings.Contains(retainedRule.Source, "implements PairRule<N, Object>") {
		t.Fatalf("expected own formal N preserved while outer T erases to Object:\n%s", retainedRule.Source)
	}
}

func TestLongtailR27UnduplicatedNewSpecialInitEmitsAllocationStatement(t *testing.T) {
	mustIdx := func(idx uint16, err error) uint16 {
		t.Helper()
		if err != nil {
			t.Fatalf("pool entry: %v", err)
		}
		return idx
	}

	// Non-javac compilers emit `NEW Target; <args>; INVOKESPECIAL Target.<init>;`
	// without DUP/POP when `new Target(arg);` is executed solely for side effects.
	cb := classfilebuilder.NewClass("demo/SideEffectLauncher", "java/lang/Object", 0x0021)
	cb.SetVersion(52)
	pool := cb.Pool()
	workerCls := mustIdx(pool.Class("demo/TaskWorker"))
	msgIdx := mustIdx(pool.String("fire-and-forget"))
	workerInit := mustIdx(pool.Methodref("demo/TaskWorker", "<init>", "(Ljava/lang/String;)V"))

	runMethod := cb.AddMethod(0x0001, "launch", "()V")
	code := runMethod.Code()
	code.CP(classfilebuilder.NEW, workerCls)
	code.LDC(msgIdx)
	code.CP(classfilebuilder.INVOKESPECIAL, workerInit)
	code.Emit(classfilebuilder.RETURN)

	raw, err := cb.Bytes()
	if err != nil {
		t.Fatalf("Bytes: %v", err)
	}

	for _, retain := range []bool{false, true} {
		res, err := DecompileWithOptions(raw, DecompileOptions{
			Mode:                 Precision,
			RetainUnprovedSource: retain,
		})
		if err != nil {
			t.Fatalf("DecompileWithOptions(retain=%v): %v", retain, err)
		}
		if len(res.StubMethods) != 0 || strings.Contains(res.Source, "yak-decompiler: undecompilable") {
			t.Fatalf("retain=%v: unexpected stub:\n%s", retain, res.Source)
		}
		if !strings.Contains(res.Source, `new TaskWorker("fire-and-forget");`) {
			t.Fatalf("retain=%v: un-duplicated NEW+INVOKESPECIAL side-effect statement was dropped:\n%s", retain, res.Source)
		}
	}
}
