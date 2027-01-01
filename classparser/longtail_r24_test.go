package javaclassparser

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestLongtailR24MangledBinaryClassNamePreInitPutfield(t *testing.T) {
	mustIdx := func(idx uint16, err error) uint16 {
		t.Helper()
		if err != nil {
			t.Fatalf("pool entry: %v", err)
		}
		return idx
	}

	// Value-class mangled binary class names contain hyphens (`-`).
	// SafeIdentifier sanitizes `-` to `_` for Java source output, while
	// bytecode/SSA frame transfer must retain the raw constant-pool binary
	// owner so pre-super `putfield` on `this` validates as own-class.
	const internalName = "demo/WidgetKt$render-abc123$$inlined$1"
	cb := classfilebuilder.NewClass(internalName, "java/lang/Object", 0x0031)
	cb.AddField(0x0010, "$enabled", "Z")
	fieldRef := mustIdx(cb.Pool().Fieldref(internalName, "$enabled", "Z"))
	superInit := mustIdx(cb.Pool().Methodref("java/lang/Object", "<init>", "()V"))

	ctor := cb.AddMethod(0x0001, "<init>", "(Z)V")
	code := ctor.Code()
	code.Load(classfilebuilder.RefLocal, 0)
	code.Load(classfilebuilder.IntLocal, 1)
	code.CP(classfilebuilder.PUTFIELD, fieldRef)
	code.Load(classfilebuilder.RefLocal, 0)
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
			t.Fatalf("DecompileWithOptions(retain=%v) error: %v", retain, err)
		}
		if len(res.StubMethods) != 0 || strings.Contains(res.Source, "putfield before init outside current class") || strings.Contains(res.Source, "yak-decompiler: undecompilable") {
			t.Fatalf("retain=%v: unexpected stub on hyphenated class pre-init putfield (stubs=%v):\n%s", retain, res.StubMethods, res.Source)
		}
		if !strings.Contains(res.Source, "this.$enabled = ") {
			t.Fatalf("retain=%v: missing expected field assignment in constructor:\n%s", retain, res.Source)
		}
	}
}

func TestLongtailR24RetainedLambdaDeserBSMBridgesAndFinalFlag(t *testing.T) {
	mustIdx := func(idx uint16, err error) uint16 {
		t.Helper()
		if err != nil {
			t.Fatalf("pool entry: %v", err)
		}
		return idx
	}

	// Build a class whose serializable lambda matches modern non-javac JVM
	// compiler output:
	//  - private static final synthetic implementation (0x101a)
	//  - MethodParameters attribute with ACC_FINAL (0x0010, without ACC_SYNTHETIC)
	//  - altMetafactory flags=5 (FLAG_SERIALIZABLE|FLAG_BRIDGES) + 1 MethodType bridge
	//  - $deserializeLambda$ lowering via a dedicated invokedynamic BSM that
	//    lists the lambda MethodHandle as a static bootstrap argument.
	const owner = "demo/BridgeLambdaHost"
	cb := classfilebuilder.NewClass(owner, "java/lang/Object", 0x0031)
	cb.SetVersion(61) // Java 17
	pool := cb.Pool()

	altRef := mustIdx(pool.Methodref(
		"java/lang/invoke/LambdaMetafactory",
		"altMetafactory",
		"(Ljava/lang/invoke/MethodHandles$Lookup;Ljava/lang/String;Ljava/lang/invoke/MethodType;[Ljava/lang/Object;)Ljava/lang/invoke/CallSite;",
	))
	altMH := mustIdx(pool.MethodHandle(classfilebuilder.RefInvokeStatic, altRef))

	implRef := mustIdx(pool.Methodref(owner, "make$$anonfun$1", "(Ljava/lang/String;Ljava/lang/String;)Ljava/lang/String;"))
	implMH := mustIdx(pool.MethodHandle(classfilebuilder.RefInvokeStatic, implRef))

	samMT := mustIdx(pool.MethodType("(Ljava/lang/Object;)Ljava/lang/Object;"))
	instMT := mustIdx(pool.MethodType("(Ljava/lang/String;)Ljava/lang/String;"))
	flagsArg := mustIdx(pool.Integer(5)) // FLAG_SERIALIZABLE | FLAG_BRIDGES
	bridgeCountArg := mustIdx(pool.Integer(1))

	bsmLambda, err := cb.AddBootstrapMethod(altMH, samMT, implMH, instMT, flagsArg, bridgeCountArg, instMT)
	if err != nil {
		t.Fatalf("AddBootstrapMethod lambda: %v", err)
	}

	deserBsmRef := mustIdx(pool.Methodref(
		"demo/CustomDeserBootstrap",
		"bootstrap",
		"(Ljava/lang/invoke/MethodHandles$Lookup;Ljava/lang/String;Ljava/lang/invoke/MethodType;[Ljava/lang/invoke/MethodHandle;)Ljava/lang/invoke/CallSite;",
	))
	deserBsmMH := mustIdx(pool.MethodHandle(classfilebuilder.RefInvokeStatic, deserBsmRef))
	bsmDeser, err := cb.AddBootstrapMethod(deserBsmMH, implMH)
	if err != nil {
		t.Fatalf("AddBootstrapMethod deser: %v", err)
	}

	indyLambda := mustIdx(pool.InvokeDynamic(bsmLambda, "apply", "(Ljava/lang/String;)Ljava/util/function/Function;"))
	indyDeser := mustIdx(pool.InvokeDynamic(bsmDeser, "lambdaDeserialize", "(Ljava/lang/invoke/SerializedLambda;)Ljava/lang/Object;"))

	makeMethod := cb.AddMethod(0x0009, "make", "(Ljava/lang/String;)Ljava/util/function/Function;")
	mc := makeMethod.Code()
	mc.Load(classfilebuilder.RefLocal, 0)
	mc.InvokeDynamic(indyLambda)
	mc.Emit(classfilebuilder.ARETURN)

	implMethod := cb.AddMethod(0x101a, "make$$anonfun$1", "(Ljava/lang/String;Ljava/lang/String;)Ljava/lang/String;")
	ic := implMethod.Code()
	ic.Load(classfilebuilder.RefLocal, 0)
	ic.Emit(classfilebuilder.ARETURN)
	capNameIdx := mustIdx(pool.UTF8("prefix$1"))
	paramNameIdx := mustIdx(pool.UTF8("x$1"))
	mpBuf := make([]byte, 9)
	mpBuf[0] = 2
	binary.BigEndian.PutUint16(mpBuf[1:3], capNameIdx)
	binary.BigEndian.PutUint16(mpBuf[3:5], 0x0010) // ACC_FINAL without ACC_SYNTHETIC
	binary.BigEndian.PutUint16(mpBuf[5:7], paramNameIdx)
	binary.BigEndian.PutUint16(mpBuf[7:9], 0x0010) // ACC_FINAL without ACC_SYNTHETIC
	implMethod.AddAttribute("MethodParameters", mpBuf)

	deserMethod := cb.AddMethod(0x100a, "$deserializeLambda$", "(Ljava/lang/invoke/SerializedLambda;)Ljava/lang/Object;")
	dc := deserMethod.Code()
	dc.Load(classfilebuilder.RefLocal, 0)
	dc.InvokeDynamic(indyDeser)
	dc.Emit(classfilebuilder.ARETURN)

	raw, err := cb.Bytes()
	if err != nil {
		t.Fatalf("Bytes: %v", err)
	}

	// Strict Precision (RetainUnprovedSource: false) MUST remain fail-closed.
	strictRes, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision, RetainUnprovedSource: false})
	if err != nil {
		t.Fatalf("strict DecompileWithOptions: %v", err)
	}
	if len(strictRes.StubMethods) == 0 {
		t.Fatalf("expected strict Precision mode to remain fail-closed on unproved bridged/deser lambda:\n%s", strictRes.Source)
	}

	// Retained archive mode (RetainUnprovedSource: true) must recover the arrow cleanly
	// and suppress both the synthetic lambda implementation and $deserializeLambda$.
	retainedRes, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision, RetainUnprovedSource: true})
	if err != nil {
		t.Fatalf("retained DecompileWithOptions: %v", err)
	}
	if len(retainedRes.StubMethods) != 0 || strings.Contains(retainedRes.Source, "yak-decompiler: undecompilable") {
		t.Fatalf("expected retained mode to recover lambda cleanly (stubs=%v):\n%s", retainedRes.StubMethods, retainedRes.Source)
	}
	if !strings.Contains(retainedRes.Source, "->") || !strings.Contains(retainedRes.Source, "Serializable") {
		t.Fatalf("expected serializable arrow expression in retained output:\n%s", retainedRes.Source)
	}
	if strings.Contains(retainedRes.Source, "make$$anonfun$1") || strings.Contains(retainedRes.Source, "$deserializeLambda$") {
		t.Fatalf("expected synthetic lambda impl and deserializer to be omitted from retained output:\n%s", retainedRes.Source)
	}
}

func TestLongtailR24ReadOnlyOpcodeCacheMultiWayAndLargeTier(t *testing.T) {
	// Exercise both the 4-way set-associative small tier (<=4096B) and the
	// large tier (>4096B, >8192B up to 65535B) and confirm exact-bytes safety.
	med := bytes.Repeat([]byte{byte(core.OP_NOP)}, 3000)
	med = append(med, byte(core.OP_ICONST_1), byte(core.OP_ISTORE_1), byte(core.OP_RETURN))
	_, mot1, ok1 := decodeReadOnlyOpcodesCached(med)
	if !ok1 || len(mot1) != 3 {
		t.Fatalf("medium tier first decode: ok=%v len=%d", ok1, len(mot1))
	}
	_, mot2, ok2 := decodeReadOnlyOpcodesCached(med)
	if !ok2 || len(mot2) != 3 {
		t.Fatalf("medium tier cached hit: ok=%v len=%d", ok2, len(mot2))
	}
	med[len(med)-2] = byte(core.OP_NOP)
	_, mot3, ok3 := decodeReadOnlyOpcodesCached(med)
	if !ok3 || len(mot3) != 2 {
		t.Fatalf("medium tier stale after mutation: ok=%v len=%d", ok3, len(mot3))
	}

	// Large method (>8192B) now cached in large tier.
	huge := bytes.Repeat([]byte{byte(core.OP_NOP)}, 9500)
	huge = append(huge, byte(core.OP_ICONST_2), byte(core.OP_ISTORE_2), byte(core.OP_RETURN))
	_, hMot1, hOK1 := decodeReadOnlyOpcodesCached(huge)
	if !hOK1 || len(hMot1) != 3 {
		t.Fatalf("large tier first decode: ok=%v len=%d", hOK1, len(hMot1))
	}
	_, hMot2, hOK2 := decodeReadOnlyOpcodesCached(huge)
	if !hOK2 || len(hMot2) != 3 {
		t.Fatalf("large tier cached hit: ok=%v len=%d", hOK2, len(hMot2))
	}
	huge[len(huge)-2] = byte(core.OP_NOP)
	_, hMot3, hOK3 := decodeReadOnlyOpcodesCached(huge)
	if !hOK3 || len(hMot3) != 2 {
		t.Fatalf("large tier stale after mutation: ok=%v len=%d", hOK3, len(hMot3))
	}
}
