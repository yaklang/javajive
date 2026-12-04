package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

func TestLeakedExceptionSentinelIgnoresSourceData(t *testing.T) {
	for _, source := range []string{
		`System.out.println("= Exception;");`,
		`String s = "return Exception;";`,
		"String s = \"\"\"\nthrow Exception;\n\"\"\";",
		`/* return Exception; */ int x = 1;`,
		"// throw Exception;\nreturn value;",
		`return owner.Exception;`,
		`returnException;`,
		`throw ExceptionFactory.create();`,
		`if (value == Exception) return true;`,
		`int Exception = 1; return Exception;`,
		`void f(Throwable Exception) { throw Exception; }`,
	} {
		if hasLeakedExceptionSentinel(source) {
			t.Errorf("data or a different operand treated as sentinel: %q", source)
		}
	}
}

func TestLeakedExceptionSentinelRecognizesBareOperands(t *testing.T) {
	for _, source := range []string{
		`Object x = Exception;`,
		"x = Exception\n",
		`return Exception;`,
		`throw Exception;`,
		"throw \n\tException  ;",
		`return/* operand */Exception;`,
		"throw // operand\nException;",
	} {
		if !hasLeakedExceptionSentinel(source) {
			t.Errorf("missed leaked operand: %q", source)
		}
		if !(&dumpedMethods{code: source}).sourceReconstructionFailed() {
			t.Errorf("publication accepted leaked operand: %q", source)
		}
	}
}

func TestPrecisionDoesNotPublishLeakedHandlerOperands(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/ExceptionSentinelSeed.class")
	if err != nil {
		t.Fatal(err)
	}
	report, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision})
	if err != nil || !strings.Contains(report.Source, "enterWhen(") ||
		len(report.RulesApplied) != 0 || hasLeakedExceptionSentinel(report.Source) {
		t.Fatalf("invalid exception operand publication: %v\n%s", err, report.Source)
	}
}
