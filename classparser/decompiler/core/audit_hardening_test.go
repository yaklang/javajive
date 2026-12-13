package core

import (
	"testing"
)

func TestCrossingSingleSpanCoverageNestedOuter(t *testing.T) {
	// Outer handler covers [0, 10]; inner handlers cover [1, 3] and [2, 5].
	// Previously maxEndHeap kept top=10 >= 5 and missed the crossing inner pair.
	opOuter := &OpCode{CurrentOffset: 100}
	opInnerA := &OpCode{CurrentOffset: 200}
	opInnerB := &OpCode{CurrentOffset: 300}
	kOuter := handlerCoverageKey{order: 0, to: opOuter}
	kInnerA := handlerCoverageKey{order: 1, to: opInnerA}
	kInnerB := handlerCoverageKey{order: 2, to: opInnerB}
	byKey := map[handlerCoverageKey]*handlerCoverage{
		kOuter:  {order: 0, to: opOuter, spans: []exceptionRankSpan{{start: 0, end: 10}}},
		kInnerA: {order: 1, to: opInnerA, spans: []exceptionRankSpan{{start: 1, end: 3}}},
		kInnerB: {order: 2, to: opInnerB, spans: []exceptionRankSpan{{start: 2, end: 5}}},
	}
	a, b, ok := crossingSingleSpanCoverage([]handlerCoverageKey{kOuter, kInnerA, kInnerB}, byKey)
	if !ok {
		t.Fatalf("expected crossing pair between [1,3] and [2,5] inside [0,10], got none")
	}
	if !((a == kInnerA && b == kInnerB) || (a == kInnerB && b == kInnerA)) {
		t.Fatalf("unexpected crossing pair: %+v vs %+v", a, b)
	}

	// Properly nested intervals {[0,10], [1,5], [2,3]} must NOT report a crossing.
	byKeyNested := map[handlerCoverageKey]*handlerCoverage{
		kOuter:  {order: 0, to: opOuter, spans: []exceptionRankSpan{{start: 0, end: 10}}},
		kInnerA: {order: 1, to: opInnerA, spans: []exceptionRankSpan{{start: 1, end: 5}}},
		kInnerB: {order: 2, to: opInnerB, spans: []exceptionRankSpan{{start: 2, end: 3}}},
	}
	if a, b, ok := crossingSingleSpanCoverage([]handlerCoverageKey{kOuter, kInnerA, kInnerB}, byKeyNested); ok {
		t.Fatalf("unexpected crossing on properly nested intervals: %+v vs %+v", a, b)
	}
}
