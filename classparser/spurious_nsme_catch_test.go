package javaclassparser

// RequestWrapper: try{ new URI } catch(URISyntaxException | NoSuchMethodException)
// — NSME is never thrown. General reconstruct drops it when the try has no
// getConstructor/getMethod..

import (
	"os"
	"strings"
	"testing"
)

func TestRequestWrapperKeepsExceptionTableCatchType(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/RequestWrapper.class")
	if err != nil {
		t.Fatal(err)
	}

	on, err := Decompile(raw)
	if err != nil {
		t.Fatalf("ON: %v", err)
	}
	if strings.Contains(on, "URISyntaxException | NoSuchMethodException") {
		t.Errorf("ON still unions NSME onto URI catch:\n%s", on)
	}
	if !strings.Contains(on, "catch(URISyntaxException") {
		t.Errorf("ON missing URISyntaxException catch")
	}

	// The bytecode protects the URI constructor with URISyntaxException only.
	// getMethod() on RequestLine has a different descriptor from Class.getMethod;
	// it must not change this catch even when the old pruning workaround is off.

}
