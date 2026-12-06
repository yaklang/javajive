package javaclassparser

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/internal/workbudget"
)

func TestWave4EmptyAndMalformedExceptionsAttribute(t *testing.T) {
	// Build a minimal valid class file and attach an empty ExceptionsAttribute
	// plus a second method whose ExceptionsAttribute references a non-ClassInfo
	// CP entry (Utf8). Neither may emit a dangling "throws  {" clause or panic.
	cb := classfilebuilder.NewClass("test/EmptyThrows", "java/lang/Object", 0x0001)
	m1 := cb.AddMethod(0x0009, "emptyThrows", "()V")
	m1.Code().Emit(classfilebuilder.RETURN)
	m2 := cb.AddMethod(0x0009, "badThrows", "()V")
	m2.Code().Emit(classfilebuilder.RETURN)
	raw, err := cb.Bytes()
	if err != nil {
		t.Fatalf("classfilebuilder.Bytes: %v", err)
	}
	obj, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	var utf8Idx uint16
	for i, c := range obj.ConstantPool {
		if _, ok := c.(*ConstantUtf8Info); ok {
			utf8Idx = uint16(i + 1)
			break
		}
	}
	if utf8Idx == 0 {
		t.Fatal("expected at least one Utf8 CP entry")
	}
	for _, m := range obj.Methods {
		name, _ := obj.getUtf8(m.NameIndex)
		switch name {
		case "emptyThrows":
			m.Attributes = append(m.Attributes, &ExceptionsAttribute{})
		case "badThrows":
			m.Attributes = append(m.Attributes, &ExceptionsAttribute{
				ExceptionIndexTable: []uint16{utf8Idx},
			})
		}
	}
	src, err := obj.Dump()
	if err != nil {
		t.Fatalf("Dump failed: %v", err)
	}
	if strings.Contains(src, "throws") {
		t.Fatalf("unexpected dangling throws clause in output:\n%s", src)
	}
}

func TestWave4OpcodeCachesRejectInPlaceMutation(t *testing.T) {
	// Test both small (<=2048B) and large (>2048B) tiers of both caches.
	small := []byte{byte(core.OP_ICONST_1), byte(core.OP_ISTORE_1), byte(core.OP_RETURN)}
	ops1, mot1, ok1 := decodeReadOnlyOpcodesCached(small)
	sum1 := summarizeLambdaMethodOpcodesCached(small)
	if !ok1 || len(ops1) == 0 || len(mot1) != 3 || !sum1.valid || sum1.motionCount != 3 || len(sum1.events) != 1 {
		t.Fatalf("unexpected initial small cache result: ok=%v mot=%d sum=%+v", ok1, len(mot1), sum1)
	}
	// Mutate small in place: caches must NOT return stale decoded opcodes/summary.
	small[1] = byte(core.OP_NOP)
	_, mot2, ok2 := decodeReadOnlyOpcodesCached(small)
	sum2 := summarizeLambdaMethodOpcodesCached(small)
	if !ok2 || len(mot2) != 2 || !sum2.valid || sum2.motionCount != 2 || len(sum2.events) != 0 {
		t.Fatalf("cache returned stale data after in-place mutation: mot=%d sum=%+v", len(mot2), sum2)
	}

	large := bytes.Repeat([]byte{byte(core.OP_NOP)}, 2100)
	large = append(large, byte(core.OP_ISTORE_2), byte(core.OP_RETURN))
	_, motL1, okL1 := decodeReadOnlyOpcodesCached(large)
	sumL1 := summarizeLambdaMethodOpcodesCached(large)
	if !okL1 || len(motL1) != 2 || !sumL1.valid || sumL1.motionCount != 2 || len(sumL1.events) != 1 {
		t.Fatalf("unexpected initial large cache result: ok=%v mot=%d sum=%+v", okL1, len(motL1), sumL1)
	}
	large[len(large)-2] = byte(core.OP_NOP)
	_, motL2, okL2 := decodeReadOnlyOpcodesCached(large)
	sumL2 := summarizeLambdaMethodOpcodesCached(large)
	if !okL2 || len(motL2) != 1 || !sumL2.valid || sumL2.motionCount != 1 || len(sumL2.events) != 0 {
		t.Fatalf("large cache returned stale data after mutation: mot=%d sum=%+v", len(motL2), sumL2)
	}
}

func TestWave4LambdaSummaryMatchesOpcodeExclusiveUseAndWorkBudget(t *testing.T) {
	cb := classfilebuilder.NewClass("test/LambdaParity", "java/lang/Object", 0x0001)
	pool := cb.Pool()
	strIdx, err := pool.String("hello")
	if err != nil {
		t.Fatal(err)
	}
	gcIdx, err := pool.Methodref("java/lang/System", "gc", "()V")
	if err != nil {
		t.Fatal(err)
	}
	reflIdx, err := pool.Methodref("java/lang/Class", "getDeclaredMethods", "()[Ljava/lang/reflect/Method;")
	if err != nil {
		t.Fatal(err)
	}
	m := cb.AddMethod(0x0009, "work", "()V")
	code := m.Code()
	code.LDC(strIdx)
	code.Emit(classfilebuilder.POP)
	code.CP(classfilebuilder.INVOKESTATIC, gcIdx)
	code.Emit(classfilebuilder.ACONST_NULL)
	code.CP(classfilebuilder.INVOKEVIRTUAL, reflIdx)
	code.Emit(classfilebuilder.POP)
	code.Emit(classfilebuilder.RETURN)
	raw, err := cb.Bytes()
	if err != nil {
		t.Fatalf("classfilebuilder.Bytes: %v", err)
	}
	obj, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	var codeBytes []byte
	for _, attr := range obj.Methods[0].Attributes {
		if ca, ok := attr.(*CodeAttribute); ok {
			codeBytes = ca.Code
		}
	}
	_, motionOps, ok := decodeReadOnlyOpcodesCached(codeBytes)
	if !ok {
		t.Fatal("decodeReadOnlyOpcodesCached failed")
	}
	summary := summarizeLambdaMethodOpcodesCached(codeBytes)
	if !summary.valid || summary.motionCount != len(motionOps) {
		t.Fatalf("summary motionCount=%d valid=%v, want %d", summary.motionCount, summary.valid, len(motionOps))
	}

	for _, allowReflective := range []bool{false, true} {
		// Reference scan using full OpCodes.
		refBudget := workbudget.New(nil, workbudget.Limits{MaxGraphScans: 1000})
		refOK := true
		for _, op := range motionOps {
			if !nativeProofWork(refBudget, 1) || !nativeLambdaExclusiveOpcodeUseWithOptions(obj, "test/LambdaParity", "target", "()V", nil, op, allowReflective) {
				refOK = false
				break
			}
		}

		// Summary scan using lambdaSummaryEvent.
		sumBudget := workbudget.New(nil, workbudget.Limits{MaxGraphScans: 1000})
		sumOK := true
		charged := 0
		for _, ev := range summary.events {
			if ev.kind == lambdaSummaryEventWrite {
				continue
			}
			if delta := int(ev.opIndex) + 1 - charged; delta > 0 {
				if !nativeProofWork(sumBudget, int64(delta)) {
					sumOK = false
					break
				}
				charged += delta
			}
			if ev.kind == lambdaSummaryEventLDC || ev.kind == lambdaSummaryEventInvoke {
				if !nativeLambdaExclusiveSummaryEvent(obj, "test/LambdaParity", "target", "()V", nil, ev, allowReflective) {
					sumOK = false
					break
				}
			}
		}
		if sumOK {
			if rem := summary.motionCount - charged; rem > 0 && !nativeProofWork(sumBudget, int64(rem)) {
				sumOK = false
			}
		}

		if sumOK != refOK {
			t.Fatalf("allowReflective=%v: summary=%v ref=%v", allowReflective, sumOK, refOK)
		}
		if got, want := sumBudget.Used(workbudget.CounterGraphScans), refBudget.Used(workbudget.CounterGraphScans); got != want {
			t.Fatalf("allowReflective=%v: work charged=%d, want %d", allowReflective, got, want)
		}
	}
}

func TestWave4JarParsedCacheConcurrentSafety(t *testing.T) {
	cb := classfilebuilder.NewClass("test/ConcurrentMeta", "java/lang/Object", 0x0001)
	cb.AddMethod(0x0001, "ping", "()V").Code().Emit(classfilebuilder.RETURN)
	raw, err := cb.Bytes()
	if err != nil {
		t.Fatalf("Bytes: %v", err)
	}
	obj, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	z := &JarFS{
		parsedClasses: map[string]*jarParsedClassEntry{
			"test/ConcurrentMeta": {raw: raw, rawLen: len(raw), present: true},
		},
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 64; i++ {
				if id%2 == 0 {
					z.attachParsedByNameRaw("test/ConcurrentMeta", raw, obj)
				}
				_ = z.lookupParsedByNameRaw("test/ConcurrentMeta", raw)
				_, _ = z.cachedInvocationMetadata("test/ConcurrentMeta", obj, i%2 == 0, nil, func() (callbinding.Class, bool) {
					return callbinding.Class{Name: "test/ConcurrentMeta", Public: true}, true
				})
				_, _, _ = z.cachedGenericDeclarationSignatures("test/ConcurrentMeta", obj, nil, func() (string, map[string]string, bool) {
					return "", map[string]string{}, true
				})
			}
		}(g)
	}
	wg.Wait()
	if got := z.lookupParsedByNameRaw("test/ConcurrentMeta", raw); got != obj {
		t.Fatalf("lookupParsedByNameRaw = %v, want %v", got, obj)
	}
	// Different backing slice with identical content must not hit pointer fast path.
	dup := bytes.Clone(raw)
	if got := z.lookupParsedByNameRaw("test/ConcurrentMeta", dup); got != nil {
		t.Fatalf("lookupParsedByNameRaw(cloned slice) = %v, want nil", got)
	}
}
