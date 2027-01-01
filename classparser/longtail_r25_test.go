package javaclassparser

import (
	"bytes"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

func TestLongtailR25VarargsEnumConstantBodyConstructor(t *testing.T) {
	compiler, _ := t04Tools(t)
	const source = `
public class VarargsEnumOwner {
	public enum ValueKind {
		DATE("date", Integer.class, Long.class) {
			@Override
			public int arity() { return 2; }
		},
		TEXT("text") {
			@Override
			public int arity() { return 0; }
		};
		final String id;
		final Class<?>[] types;
		ValueKind(String id, Class<?>... types) {
			this.id = id;
			this.types = types;
		}
		public abstract int arity();
	}
}`
	files := compileLambdaParameterMetadataFixture(t, compiler, ModernJavac, source, "VarargsEnumOwner", "none", false)
	const enumInternal = "VarargsEnumOwner$ValueKind"
	enumRaw := files[enumInternal+".class"]
	if len(enumRaw) == 0 {
		t.Fatalf("missing compiled %s.class", enumInternal)
	}
	resolve := func(internalName string) ([]byte, bool) {
		b, ok := files[internalName+".class"]
		return b, ok
	}

	src, err := DecompileWithResolver(enumRaw, resolve)
	if err != nil {
		t.Fatalf("DecompileWithResolver: %v", err)
	}
	if strings.Contains(src, "yak-decompiler: undecompilable") {
		t.Fatalf("unexpected stub on varargs enum constant body:\n%s", src)
	}
	if !strings.Contains(src, `DATE("date"`) || !strings.Contains(src, "arity()") {
		t.Fatalf("expected constant-specific varargs enum body to fold cleanly:\n%s", src)
	}

	// Negative check: stripping ACC_VARARGS (0x0080) from the constant-body subclass
	// constructor while parent enum constructor retains ACC_VARARGS must fail closed.
	bodyObj := mustParseLowering(t, bytes.Clone(files[enumInternal+"$1.class"]))
	parentObj := mustParseLowering(t, bytes.Clone(enumRaw))
	for _, m := range bodyObj.Methods {
		if n, _ := sourceBridgeUTF8(bodyObj, m.NameIndex); n == "<init>" {
			m.AccessFlags &^= 0x0080
		}
	}
	plan := nativeEnumConstantAllocation{
		allocatedClass: enumInternal + "$1",
		descriptor:     "(Ljava/lang/String;ILjava/lang/String;[Ljava/lang/Class;)V",
	}
	if got := nativeEnumConstantBodyProof(parentObj, plan, 1, nil, func(name string) (*ClassObject, bool) {
		if name == enumInternal+"$1" {
			return bodyObj, true
		}
		if name == enumInternal {
			return parentObj, true
		}
		return nil, false
	}, nil); got != nil {
		t.Fatalf("expected mismatched ACC_VARARGS between enum and constant-body subclass to fail closed")
	}
}

func TestLongtailR25PreSuperT18ConcatPreservesCheckcastSlotValue(t *testing.T) {
	mustIdx := func(idx uint16, err error) uint16 {
		t.Helper()
		if err != nil {
			t.Fatalf("pool entry: %v", err)
		}
		return idx
	}

	const owner = "sample/PathCycleError"
	cb := classfilebuilder.NewClass(owner, "java/lang/RuntimeException", 0x0021)
	cb.SetVersion(61)
	pool := cb.Pool()

	concatRef := mustIdx(pool.Methodref(
		"java/lang/invoke/StringConcatFactory",
		"makeConcatWithConstants",
		"(Ljava/lang/invoke/MethodHandles$Lookup;Ljava/lang/String;Ljava/lang/invoke/MethodType;Ljava/lang/String;[Ljava/lang/Object;)Ljava/lang/invoke/CallSite;",
	))
	concatMH := mustIdx(pool.MethodHandle(classfilebuilder.RefInvokeStatic, concatRef))
	recipeArg := mustIdx(pool.String("Cyclic path: \x01"))
	bsm, err := cb.AddBootstrapMethod(concatMH, recipeArg)
	if err != nil {
		t.Fatalf("AddBootstrapMethod: %v", err)
	}
	indy := mustIdx(pool.InvokeDynamic(bsm, "makeConcatWithConstants", "(Ljava/util/List;)Ljava/lang/String;"))
	listClass := mustIdx(pool.Class("java/util/List"))
	superInit := mustIdx(pool.Methodref("java/lang/RuntimeException", "<init>", "(Ljava/lang/String;)V"))

	ctor := cb.AddMethod(0x0001, "<init>", "(Ljava/lang/Object;)V")
	code := ctor.Code()
	code.Load(classfilebuilder.RefLocal, 0)
	code.Load(classfilebuilder.RefLocal, 1)
	code.CP(classfilebuilder.CHECKCAST, listClass)
	code.InvokeDynamic(indy)
	code.CP(classfilebuilder.INVOKESPECIAL, superInit)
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
		if strings.Contains(res.Source, "var2") {
			t.Fatalf("retain=%v: orphaned checkcast temporary var2 leaked into super concat:\n%s", retain, res.Source)
		}
		if !strings.Contains(res.Source, "super(") || !strings.Contains(res.Source, `"Cyclic path: " + ((List)(var1))`) {
			t.Fatalf("retain=%v: expected super(...\"Cyclic path: \" + ((List)(var1))...), got:\n%s", retain, res.Source)
		}
	}
}

func TestLongtailR25RetainedConstructorThisAliasCanonicalization(t *testing.T) {
	mustIdx := func(idx uint16, err error) uint16 {
		t.Helper()
		if err != nil {
			t.Fatalf("pool entry: %v", err)
		}
		return idx
	}

	// Build Base(int) and Child(int, int) where Child lowers `move-object/from16 v3, p0`
	// before a branching pre-super computation and post-super `aload 3; putfield` stores.
	baseCB := classfilebuilder.NewClass("sample/AliasBase", "java/lang/Object", 0x0021)
	objInit := mustIdx(baseCB.Pool().Methodref("java/lang/Object", "<init>", "()V"))
	baseCtor := baseCB.AddMethod(0x0001, "<init>", "(I)V")
	bc := baseCtor.Code()
	bc.Load(classfilebuilder.RefLocal, 0)
	bc.CP(classfilebuilder.INVOKESPECIAL, objInit)
	bc.Emit(classfilebuilder.RETURN)
	baseRaw, err := baseCB.Bytes()
	if err != nil {
		t.Fatalf("base Bytes: %v", err)
	}

	const childName = "sample/AliasChild"
	cb := classfilebuilder.NewClass(childName, "sample/AliasBase", 0x0021)
	cb.AddField(0x0002, "tag", "I")
	cb.AddField(0x0002, "extra", "I")
	pool := cb.Pool()
	superInit := mustIdx(pool.Methodref("sample/AliasBase", "<init>", "(I)V"))
	tagRef := mustIdx(pool.Fieldref(childName, "tag", "I"))
	extraRef := mustIdx(pool.Fieldref(childName, "extra", "I"))

	ctor := cb.AddMethod(0x0001, "<init>", "(II)V")
	code := ctor.Code()
	afterBranch := code.NewLabel()
	// Pre-super `var3 = this;` + conditional mutation of `var1` before `super(var1)`
	code.Load(classfilebuilder.RefLocal, 0)
	code.Store(classfilebuilder.RefLocal, 3)
	code.Load(classfilebuilder.IntLocal, 1)
	code.Branch(classfilebuilder.IFLE, afterBranch)
	code.IInc(1, 1)
	code.Mark(afterBranch)
	code.Load(classfilebuilder.RefLocal, 0)
	code.Load(classfilebuilder.IntLocal, 1)
	code.CP(classfilebuilder.INVOKESPECIAL, superInit)
	// Post-super multi-use reads of `var3` (`aload 3; ... putfield`)
	code.Load(classfilebuilder.RefLocal, 3)
	code.Load(classfilebuilder.IntLocal, 1)
	code.CP(classfilebuilder.PUTFIELD, tagRef)
	code.Load(classfilebuilder.RefLocal, 3)
	code.Load(classfilebuilder.IntLocal, 2)
	code.CP(classfilebuilder.PUTFIELD, extraRef)
	code.Emit(classfilebuilder.RETURN)

	childRaw, err := cb.Bytes()
	if err != nil {
		t.Fatalf("child Bytes: %v", err)
	}

	resolve := func(name string) ([]byte, bool) {
		switch name {
		case "sample/AliasBase":
			return baseRaw, true
		case childName:
			return childRaw, true
		default:
			return nil, false
		}
	}
	_ = resolve

	// Strict Precision mode (RetainUnprovedSource: false) remains strictly fail-closed.
	strictRes, err := DecompileWithOptions(childRaw, DecompileOptions{
		Mode:                 Precision,
		RetainUnprovedSource: false,
	})
	if err != nil {
		t.Fatalf("strict DecompileWithOptions: %v", err)
	}
	if len(strictRes.StubMethods) == 0 {
		t.Fatalf("expected strict Precision mode to remain fail-closed on pre-super branching + this alias:\n%s", strictRes.Source)
	}

	// Retained mode (RetainUnprovedSource: true) canonicalizes `var3 = this;` and recovers the constructor with 0 stubs.
	retainedRes, err := DecompileWithOptions(childRaw, DecompileOptions{
		Mode:                 Precision,
		RetainUnprovedSource: true,
	})
	if err != nil {
		t.Fatalf("retained DecompileWithOptions: %v", err)
	}
	if len(retainedRes.StubMethods) != 0 || strings.Contains(retainedRes.Source, "yak-decompiler: undecompilable") {
		t.Fatalf("expected retained mode to recover this-alias constructor without stub (stubs=%v):\n%s", retainedRes.StubMethods, retainedRes.Source)
	}
	if !strings.Contains(retainedRes.Source, "this.tag = ") || !strings.Contains(retainedRes.Source, "this.extra = ") {
		t.Fatalf("expected post-super putfields to rewrite var3 -> this:\n%s", retainedRes.Source)
	}
}

func TestLongtailR25RetainedConstructorThisAliasDelegateReceiverSharedRef(t *testing.T) {
	mustIdx := func(idx uint16, err error) uint16 {
		t.Helper()
		if err != nil {
			t.Fatalf("pool entry: %v", err)
		}
		return idx
	}

	const clsName = "sample/SharedDelegateAlias"
	cb := classfilebuilder.NewClass(clsName, "java/lang/Object", 0x0021)
	cb.AddField(0x0010, "val", "Ljava/lang/String;")
	cb.AddField(0x0010, "flag", "Z")
	pool := cb.Pool()
	objInit := mustIdx(pool.Methodref("java/lang/Object", "<init>", "()V"))
	fullInit := mustIdx(pool.Methodref(clsName, "<init>", "(Ljava/lang/String;Z)V"))
	valRef := mustIdx(pool.Fieldref(clsName, "val", "Ljava/lang/String;"))
	flagRef := mustIdx(pool.Fieldref(clsName, "flag", "Z"))

	// Delegating constructor:
	//   if ((mask & 1) != 0) str = null;
	//   var4 = this;
	//   var4.<init>(str, false);
	// Ensures `p.delegate.Object` sharing the *JavaRef with `var4 = this` strips `var4 = this`
	// cleanly instead of leaving `SharedDelegateAlias this = this;` after `this(...)`.
	delegating := cb.AddMethod(0x0001, "<init>", "(Ljava/lang/String;I)V")
	dc := delegating.Code()
	skip := dc.NewLabel()
	dc.Load(classfilebuilder.IntLocal, 2)
	dc.Emit(classfilebuilder.ICONST_1)
	dc.Emit(classfilebuilder.IAND)
	dc.Branch(classfilebuilder.IFEQ, skip)
	dc.Emit(classfilebuilder.ACONST_NULL)
	dc.Store(classfilebuilder.RefLocal, 1)
	dc.Mark(skip)
	dc.Load(classfilebuilder.RefLocal, 1)
	dc.Store(classfilebuilder.RefLocal, 3)
	dc.Load(classfilebuilder.RefLocal, 0)
	dc.Store(classfilebuilder.RefLocal, 4)
	dc.Emit(classfilebuilder.ICONST_0)
	dc.Store(classfilebuilder.IntLocal, 5)
	dc.Load(classfilebuilder.RefLocal, 4)
	dc.Load(classfilebuilder.RefLocal, 3)
	dc.Load(classfilebuilder.IntLocal, 5)
	dc.CP(classfilebuilder.INVOKESPECIAL, fullInit)
	dc.Emit(classfilebuilder.RETURN)

	target := cb.AddMethod(0x0001, "<init>", "(Ljava/lang/String;Z)V")
	tc := target.Code()
	tc.Load(classfilebuilder.RefLocal, 0)
	tc.CP(classfilebuilder.INVOKESPECIAL, objInit)
	tc.Load(classfilebuilder.RefLocal, 0)
	tc.Load(classfilebuilder.RefLocal, 1)
	tc.CP(classfilebuilder.PUTFIELD, valRef)
	tc.Load(classfilebuilder.RefLocal, 0)
	tc.Load(classfilebuilder.IntLocal, 2)
	tc.CP(classfilebuilder.PUTFIELD, flagRef)
	tc.Emit(classfilebuilder.RETURN)

	raw, err := cb.Bytes()
	if err != nil {
		t.Fatalf("Bytes: %v", err)
	}

	res, err := DecompileWithOptions(raw, DecompileOptions{
		Mode:                 Precision,
		RetainUnprovedSource: true,
	})
	if err != nil {
		t.Fatalf("DecompileWithOptions: %v", err)
	}
	if len(res.StubMethods) != 0 || strings.Contains(res.Source, "yak-decompiler: undecompilable") {
		t.Fatalf("unexpected stub on shared delegate-receiver this alias (stubs=%v):\n%s", res.StubMethods, res.Source)
	}
	if strings.Contains(res.Source, "this = this") {
		t.Fatalf("leaked `this = this` statement after this(...) delegation:\n%s", res.Source)
	}
	if !strings.Contains(res.Source, "this(") {
		t.Fatalf("expected clean this(...) delegation:\n%s", res.Source)
	}
}
