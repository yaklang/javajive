package types

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
)

func TestInstantiateJDKMethodReturnStreamAndSpliterator(t *testing.T) {
	ctx := &class_context.ClassContext{}
	tvT := NewJavaTypeVariable("T")
	tvS := NewJavaTypeVariable("S")

	if got := InstantiateJDKMethodReturn("java.util.stream.Stream", "iterator", 0, []JavaType{tvT}); got == nil || got.String(ctx) != "Iterator<T>" {
		t.Fatalf("Stream<T>.iterator() = %v, want Iterator<T>", got)
	}
	if got := InstantiateJDKMethodReturn("java.util.stream.BaseStream", "iterator", 0, []JavaType{tvT, tvS}); got == nil || got.String(ctx) != "Iterator<T>" {
		t.Fatalf("BaseStream<T,S>.iterator() = %v, want Iterator<T>", got)
	}
	// Stream<T>.spliterator() stays erased so wildcard captures inside anonymous
	// Spliterator<U> implementations do not pick up incompatible capture comparators.
	if got := InstantiateJDKMethodReturn("java.util.stream.Stream", "spliterator", 0, []JavaType{tvT}); got != nil {
		t.Fatalf("Stream<T>.spliterator() = %v, want nil", got)
	}
	if got := InstantiateJDKMethodReturn("java.util.Spliterator", "getComparator", 0, []JavaType{tvT}); got == nil || got.String(ctx) != "Comparator<? super T>" {
		t.Fatalf("Spliterator<T>.getComparator() = %v, want Comparator<? super T>", got)
	}
	wc := &JavaWildcardType{Variant: "extends", Bound: tvT}
	if got := InstantiateJDKMethodReturn("java.util.Spliterator", "getComparator", 0, []JavaType{wc}); got == nil || got.String(ctx) != "Comparator<?>" {
		t.Fatalf("Spliterator<? extends T>.getComparator() = %v, want Comparator<?>", got)
	}
}
