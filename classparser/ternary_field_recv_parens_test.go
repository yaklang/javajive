package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

// TestTernaryFieldRecvParensIsLoadBearing pins RefMember parentheses around a ternary
// receiver.. Real hit: guava Range.gap.
// TestTernaryArrayIndexParensIsLoadBearing pins JavaArrayMember parentheses
// around a ternary indexee..
// Real hit: spring TypeMappedAnnotation.getValue.
func TestTernaryArrayIndexParensIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/TernaryArrayIndexSeed.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, ")[") {
		t.Errorf("fix ON: expected parenthesized ternary array indexee, got:\n%s", on)
	}

	// OFF should not wrap the whole ternary; the index binds to the false arm.

}

func TestTernaryFieldRecvParensIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/TernaryFieldRecvSeed.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, ").lowerBound") {
		t.Errorf("fix ON: expected parenthesized ternary `.lowerBound` receiver, got:\n%s", on)
	}
	if strings.Contains(on, ": (this).lowerBound") || strings.Contains(on, ":(this).lowerBound") {
		t.Errorf("fix ON: field must not bind only to the false arm, got:\n%s", on)
	}

	// OFF should lose the wrapping parens so `.lowerBound` binds to the false arm only.

}

func TestNativeAnnotationFieldBindingUsesOriginalDeclarations(t *testing.T) {
	for _, rename := range []bool{false, true} {
		t.Run(map[bool]string{false: "original-spelling", true: "renamed-field-and-owner"}[rename], func(t *testing.T) {
			fixture := nativeAnnotationFieldBindingFixture
			if rename {
				fixture = strings.ReplaceAll(fixture, "FieldPacket", "IndependentSignal")
				fixture = strings.ReplaceAll(fixture, "withPrefix", "arbitraryLabel")
			}
			owner, driver := "FieldPacket", "FieldBindingDriver"
			if rename {
				owner, driver = "IndependentSignal", "FieldBindingDriver"
			}
			testNativePrivateSetterFixture(t, fixture, owner, driver, "typed-field:identity:null:owner\n")
		})
	}
}

func TestJacksonRemainingDeserializerCacheSyncReturnIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/DeserializerCache.class")
	if err != nil {
		t.Fatalf("read DeserializerCache: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "_createAndCache2") {
		t.Errorf("ON: expected _createAndCache2 in deserializer cache, got:\n%s", on)
	}

}

func TestFixDupThrowableCatchFinallyIsLoadBearing(t *testing.T) {
	in := "" +
		"try{\n\t\t\twork();\n\t\t\tthis.lock.unlock();\n" +
		"\t\t}catch(Throwable var1){\n" +
		"\t\t\tthis.notifyFailed(var1);\n" +
		"\t\t\tthis.lock.unlock();\n" +
		"\t\t}catch(Throwable var1){\n" +
		"\t\t\tthis.lock.unlock();\n" +
		"\t\t\tthrow var1;\n" +
		"\t\t}\n"

	on := fixDupThrowableCatchFinally(in)
	if !strings.Contains(on, "}finally{") {
		t.Errorf("fix ON: expected finally, got:\n%s", on)
	}
	if strings.Count(on, "catch(Throwable") > 1 {
		t.Errorf("fix ON: duplicate catch must be gone, got:\n%s", on)
	}

	// AbstractTransformFuture: return after the copied finally statements.

	// Different local names in the copied finally: drop the illegal second catch.

	// junit TestCase.runBare: finally-rethrow is `throw (Throwable) var2;`.

}

// Retain the regression entry point, but validate original JVM behavior rather
// than requiring the former fabricated throw and swallowing catch. A source
// name never grants permission to replace the original exception handler.
func TestFixMonitorInterruptedTryIsLoadBearing(t *testing.T) {
	testInterruptRetryOwnership(t, "Monitor", "await")
}

func TestSpringClassUtilsEntryPutDecompileIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/SpringClassUtils.class")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "(Class)(var1.getValue())") && !strings.Contains(on, "(Class)(var1.getKey())") {
		t.Errorf("fix ON: expected (Class) casts on entry put, got:\n%s", on)
	}

}

func TestSpringVisitAnnotationConsumerDecompileIsLoadBearing(t *testing.T) {
	raw := reviewedRemainingSAMRaw(t, "SpringMergedAnnotationReadingVisitor")
	assertReviewedRemainingSAMTarget(t, raw, "org/springframework/core/type/classreading/MergedAnnotationReadingVisitor", "lambda$visitAnnotation$1", "(Ljava/lang/String;Lorg/springframework/core/annotation/MergedAnnotation;)V", "(Ljava/lang/Object;)V", "(Lorg/springframework/core/annotation/MergedAnnotation;)V")
	assertReviewedTypeVarInvoke(t, "testdata/regression/SpringMergedAnnotationReadingVisitor.class", "visitAnnotation", "(Ljava/lang/String;Ljava/lang/String;)Lorg/springframework/asm/AnnotationVisitor;", 9, 183, "org/springframework/core/type/classreading/MergedAnnotationReadingVisitor", "visitAnnotation", "(Ljava/lang/String;Ljava/util/function/Consumer;)Lorg/springframework/asm/AnnotationVisitor;")
	reviewedSeedSources(t, "testdata/regression/SpringMergedAnnotationReadingVisitor.class", false, func(source string) {
		body := reviewedSourceMethod(t, source, `public\s+AnnotationVisitor\s+visitAnnotation\(String\s+\w+,\s*String\s+\w+\)`)
		params := requireReviewedPattern(t, body, `visitAnnotation\(String\s+(\w+),\s*String\s+(\w+)\)`)
		carrier := requireReviewedPattern(t, body, `Consumer<MergedAnnotation>\s+(\w+)\s*=\s*\((\w+)\)\s*->`)
		if !strings.Contains(body, "return this.visitAnnotation("+params[2]+",(Consumer)("+carrier[1]+"));") {
			t.Fatal("typed SAM carrier lost precise Consumer overload invocation")
		}
		if !strings.Contains(body, "this.attributes.put(") || !strings.Contains(body, ","+carrier[2]+");") {
			t.Fatal("annotation callback no longer stores its original argument")
		}
	})
}
