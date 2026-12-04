package javaclassparser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnumClinitIllegalNewIsLoadBearing(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/TypeDefinition$Sort.class")
	if err != nil {
		t.Fatal(err)
	}

	on, err := Decompile(raw)
	if err != nil {
		t.Fatalf("ON: %v", err)
	}
	if strings.Contains(on, `new TypeDefinition$Sort("NON_GENERIC"`) {
		t.Fatalf("ON still instantiates enum:\n%s", clipForTest(on, "NON_GENERIC"))
	}

}

func TestEnumClinitIndirectValuesAssignmentRoundTrip(t *testing.T) {
	original, classes := t04CompileRun(t, "17", "IndirectValuesEnum", map[string]string{
		"IndirectValuesEnum.java": `public enum IndirectValuesEnum {
  FIRST, SECOND;
  public static void main(String[] args) { System.out.println(values().length); }
}`,
	})
	if strings.TrimSpace(original) != "2" {
		t.Fatalf("bad fixture oracle: %q", original)
	}
	t04RoundTripModes(t, "17", "IndirectValuesEnum", original, classes, func(t *testing.T, source string) {
		if strings.Contains(source, "$VALUES") {
			t.Fatalf("synthetic enum values assignment remained:\n%s", source)
		}
	})
}

func TestBareNestedImportsJarFSMockito(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/mockito/mockito-core/4.5.1/mockito-core-4.5.1.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/mockito/internal/creation/bytebuddy/MockMethodAdvice$ForEquals.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if strings.Contains(on, "import Advice.") {
		t.Fatalf("ON still has bare Advice import:\n%s", on[:min(len(on), 400)])
	}

}

func TestMockMethodDispatcherRawClassDecompiles(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/MockMethodDispatcher.class")
	if err != nil {
		t.Fatal(err)
	}
	src, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(src, "class MockMethodDispatcher") {
		head := src
		if len(head) > 400 {
			head = head[:400]
		}
		t.Fatalf("expected MockMethodDispatcher class, got:\n%s", head)
	}
}
