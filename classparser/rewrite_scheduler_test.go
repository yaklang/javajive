package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

func TestRegisteredSourceRewriteOrderIsEmpty(t *testing.T) {
	classOrder, methodOrder := RegisteredSourceRewriteOrder()
	if len(classOrder) != 0 || len(methodOrder) != 0 {
		t.Fatalf("class and method registry must be empty: %v, %v", classOrder, methodOrder)
	}
}

func TestRetiredRewriteSchedulerOptionPreservesStructuredOutput(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/TryBreakReturnSeed.class")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []DecompileMode{Precision, Compatibility} {
		var source string
		for _, disabled := range []bool{false, true} {
			result, err := DecompileWithOptions(raw, DecompileOptions{
				Mode: mode, DisableRewriteScheduler: disabled, EnableRecoveryEvidence: true,
			})
			if err != nil || len(result.RulesApplied) != 0 || !strings.Contains(result.Source, "try") ||
				!strings.Contains(result.Source, "return") {
				t.Fatalf("mode %s, scheduler disabled %t: %v, %+v", mode, disabled, err, result)
			}
			if disabled && result.Source != source {
				t.Fatalf("retired scheduler flag changed %s output", mode)
			}
			source = result.Source
		}
	}
}
