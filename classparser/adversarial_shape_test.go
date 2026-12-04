package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

func TestAdversarialBareIfMissesOldUnique(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/BareIfAdv.class")
	if err != nil {
		t.Fatal(err)
	}
	// The bytecode iinc proves this counter is numeric.
	source, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(source, "boolean var3") || !strings.Contains(source, "if ((var3) != (0)){") || !strings.Contains(source, "var3++") {
		t.Fatalf("counter must stay int with explicit numeric zero test:\n%s", source)
	}
}

func TestAdversarialEmptySyncTrailingElse(t *testing.T) {
	// javap EmptySyncAdv.closeInternal: monitorenter at 24, then iload_1/if/ireturn
	// with monitorexit on each path. Production must keep those returns INSIDE
	// the synchronized statement, not after an emptied monitor.
	raw, err := os.ReadFile("testdata/regression/EmptySyncAdv.class")
	if err != nil {
		t.Fatal(err)
	}
	src, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !javaSynchronizedContains(src, "synchronized(this)", "return false;") {
		t.Fatalf("return false must be inside synchronized(this), not after it:\n%s", src)
	}
	if !javaSynchronizedContains(src, "synchronized(this)", "if (var1){") {
		t.Fatalf("if (var1) must be inside synchronized(this):\n%s", src)
	}
}

func javaSynchronizedContains(src, header, inner string) bool {
	from := 0
	for from < len(src) {
		rel := strings.Index(src[from:], header)
		if rel < 0 {
			return false
		}
		i := from + rel
		brace := strings.Index(src[i:], "{")
		if brace < 0 {
			return false
		}
		start := i + brace
		depth := 0
		end := -1
		for j := start; j < len(src); j++ {
			switch src[j] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					end = j
				}
			}
			if end >= 0 {
				break
			}
		}
		if end > start && strings.Contains(src[start:end+1], inner) {
			return true
		}
		from = start + 1
	}
	return false
}

func TestAdversarialNsmeCatchThisBuild(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/NsmeCatchAdv.class")
	if err != nil {
		t.Fatal(err)
	}
	// The original table catches only CNFE. NSME is declared by make() and
	// propagates; adding it to this catch changes the exception contract.
	source, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(source, "catch(ClassNotFoundException") || strings.Contains(source, "ClassNotFoundException | NoSuchMethodException") {
		t.Fatalf("original catch alternatives changed:\n%s", source)
	}
}

// Standalone javac of `boolean acc |= bits.set()` already dumps as boolean; the
// unfixed `int varN = 0` OR-accumulator only appears when an enum constant body
// is folded (BloomFilterStrategies$1). Pin that real Decompile path here.
func TestAdversarialBoolOrFoldedEnum(t *testing.T) {
	outer, err := os.ReadFile("testdata/regression/BloomFilterStrategies.class")
	if err != nil {
		t.Fatal(err)
	}
	inner1, err := os.ReadFile("testdata/regression/BloomFilterStrategies$1.class")
	if err != nil {
		t.Fatal(err)
	}
	inner2, err := os.ReadFile("testdata/regression/BloomFilterStrategies$2.class")
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(name string) ([]byte, bool) {
		switch {
		case strings.Contains(name, "BloomFilterStrategies$1"):
			return inner1, true
		case strings.Contains(name, "BloomFilterStrategies$2"):
			return inner2, true
		default:
			return nil, false
		}
	}
	on, err := DecompileWithResolver(outer, resolve)
	if err != nil {
		t.Fatalf("decompile: %v", err)
	}
	if !strings.Contains(on, "boolean var9 = false;") {
		t.Fatalf("missing boolean OR-accumulator:\n%s", clipForTest(on, "var9"))
	}
}

func TestFieldWriterListFuncBareIfIsLoadBearing(t *testing.T) {
	path := "testdata/regression/FieldWriterListFunc.class"
	raw, code, _ := reviewedFixtureMethod(t, path, "writeValue", "(Lcom/alibaba/fastjson2/JSONWriter;Ljava/lang/Object;)V")
	assertReviewedTypeVarMethod(t, raw, "writeValue", "(Lcom/alibaba/fastjson2/JSONWriter;Ljava/lang/Object;)V", "(Lcom/alibaba/fastjson2/JSONWriter;TT;)V")
	assertReviewedOpcode(t, code, 141, 3)
	assertReviewedOpcode(t, code, 142, 54, 6)
	assertReviewedOpcode(t, code, 155, 21, 6)
	assertReviewedOpcode(t, code, 157, 153)
	assertReviewedTypeVarInvoke(t, path, "writeValue", "(Lcom/alibaba/fastjson2/JSONWriter;Ljava/lang/Object;)V", 161, 182, "com/alibaba/fastjson2/JSONWriter", "writeComma", "()V")
	reviewedSeedSources(t, path, false, func(source string) {
		body := reviewedSourceMethod(t, source, `void\s+writeValue\(`)
		counter := requireReviewedPattern(t, body, `if\s*\(\((\w+)\)\s*!=\s*\(0\)\)\{\s*\w+\.writeComma\(\);`)[1]
		requireReviewedPattern(t, body, `int\s+`+counter+`\s*=\s*0;`)
		if !strings.Contains(body, ".get("+counter+")") || !strings.Contains(body, counter+"++;") {
			t.Fatal("numeric induction variable lost list indexing or increment")
		}
	})
}

func TestHttp2StreamTrailingElseEmptySyncIsLoadBearing(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/Http2Stream.class")
	if err != nil {
		t.Fatal(err)
	}
	src, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	closeIdx := strings.Index(src, "closeInternal")
	if closeIdx < 0 {
		t.Fatalf("missing closeInternal:\n%s", src)
	}
	chunk := src[closeIdx:]
	if !javaSynchronizedContains(chunk, "synchronized(this)", "return false;") &&
		!javaSynchronizedContains(chunk, "synchronized(this)", "return true;") {
		t.Fatalf("closeInternal monitor must contain a return (bytecode monitorexit on return paths):\n%s", clipForTest(src, "closeInternal"))
	}
}
