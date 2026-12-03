package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

func TestCatchRethrowUnreachableReturnRewrites(t *testing.T) {
	in := "" +
		"\t\ttry{\n" +
		"\t\t\treturn var0.getClass().getMethod(var0.getName(),new Class[0]).getDeclaredAnnotations();\n" +
		"\t\t}catch(SecurityException | NoSuchMethodException var1){\n" +
		"\t\tthrow new RuntimeException(var1);\n\n" +
		"\t\t}\n" +
		"\t\treturn new Annotation[0];\n"

	on := fixCatchRethrowUnreachableReturn(in)
	if strings.Contains(on, "throw new RuntimeException") {
		t.Errorf("ON expected empty catch, got:\n%s", on)
	}
	if !strings.Contains(on, "return new Annotation[0]") {
		t.Errorf("ON must keep fallback return, got:\n%s", on)
	}

}

func TestAdversarialJUnit38CatchFallbackNeedsNoSourceRepair(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/JUnit38ClassRunner.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("ON: %v", err)
	}
	if strings.Contains(on, "throw new RuntimeException") && strings.Contains(on, "return new Annotation[0]") {
		t.Errorf("ON still has throw+unreachable return:\n%s", on)
	}
	if !strings.Contains(on, "return new Annotation[0]") {
		t.Errorf("ON expected fallback return, got:\n%s", on)
	}

	// The AST now proves the enclosing continuation. Disabling the legacy
	// text repair must not reintroduce an invented throw into an empty catch.

}
