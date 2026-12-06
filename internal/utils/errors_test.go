package utils

import (
	"strings"
	"testing"
)

func TestConcisePanicLocation(t *testing.T) {
	loc := ConcisePanicLocation(1, 3)
	if loc == "" || loc == "unknown" {
		t.Fatalf("unexpected ConcisePanicLocation: %q", loc)
	}
	if !strings.Contains(loc, "errors_test.go:") {
		t.Fatalf("expected caller file in ConcisePanicLocation, got %q", loc)
	}
}
