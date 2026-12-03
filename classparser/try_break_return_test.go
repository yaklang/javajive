package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

// A nonthrowing return may move past a loop without changing the protected
// region. Callable.call and its checkcast must remain inside the try; forcing
// the return itself into that region incorrectly constrains valid lowering.
func TestTryBreakReturnIsLoadBearing(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/TryBreakReturnSeed.class")
	if err != nil {
		t.Fatal(err)
	}
	assertReviewedHandlerMultiplicity(t, raw)
	source, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	begin := strings.Index(source, "try{")
	end := strings.Index(source, "}catch(CancellationException")
	if begin < 0 || end <= begin || !strings.Contains(source[begin:end], ".call()") {
		t.Fatalf("throwing call moved outside its original handler scope:\n%s", source)
	}
	if !strings.Contains(source, "continue;") || !strings.Contains(source, ".getCause()") || !strings.Contains(source, "return ") {
		t.Fatalf("retry, wrapped failure or successful return lost:\n%s", source)
	}
}
