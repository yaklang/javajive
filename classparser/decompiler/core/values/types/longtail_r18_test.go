package types

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
)

func TestLongtailR18CalleeMethodFormalArrayAndNestedRejected(t *testing.T) {
	// Caller happens to have its own in-scope `T`, while callee declares an
	// unrelated method-scope `<T>` (such as Collection.toArray(T[])).
	ctx := &class_context.ClassContext{
		ClassName:       "example.Caller",
		TypeParams:      []string{"T"},
		ClassTypeParams: []string{"T"},
	}

	arrOfT, _, ok := parseSigType("[TT;")
	if !ok {
		t.Fatal("parseSigType([TT;) failed")
	}
	if got := substituteAndGateParam(ctx, arrOfT, nil, []string{"T"}); got != nil {
		t.Fatalf("expected nil for callee method-formal array T[], got %v", got)
	}

	listOfT, _, ok := parseSigType("Ljava/util/List<TT;>;")
	if !ok {
		t.Fatal("parseSigType(List<T>) failed")
	}
	if got := substituteAndGateParam(ctx, listOfT, nil, []string{"T"}); got != nil {
		t.Fatalf("expected nil for callee method-formal List<T>, got %v", got)
	}

	wildOfT, _, ok := parseSigType("Ljava/util/List<+TT;>;")
	if !ok {
		t.Fatal("parseSigType(List<? extends T>) failed")
	}
	if got := substituteAndGateParam(ctx, wildOfT, nil, []string{"T"}); got != nil {
		t.Fatalf("expected nil for callee method-formal List<? extends T>, got %v", got)
	}

	// Positive control: class-scope formal E bound to caller's in-scope type
	// variable T inside E[] must still instantiate cleanly to T[], whereas
	// callee's own method-scope formal T[] above is rejected.
	arrOfE, _, ok := parseSigType("[TE;")
	if !ok {
		t.Fatal("parseSigType([TE;) failed")
	}
	sigma := map[string]JavaType{"E": NewJavaClass("T")}
	got := substituteAndGateParam(ctx, arrOfE, sigma, []string{"T"})
	if got == nil || got.String(ctx) != "T[]" {
		t.Fatalf("expected T[] for class-scope E[] bound to caller T, got %v", got)
	}
}
