package types

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
)

func TestJDKConcurrentIterableFamilyParamTypes(t *testing.T) {
	ctx := &class_context.ClassContext{}
	elemA := NewJavaTypeVariable("A")
	cases := []struct {
		rawClass string
		method   string
	}{
		{"java.util.concurrent.ConcurrentLinkedQueue", "offer"},
		{"java.util.concurrent.ConcurrentLinkedQueue", "add"},
		{"java.util.concurrent.ConcurrentLinkedDeque", "offer"},
		{"java.util.concurrent.LinkedBlockingQueue", "offer"},
		{"java.util.concurrent.ArrayBlockingQueue", "offer"},
		{"java.util.concurrent.PriorityBlockingQueue", "offer"},
		{"java.util.concurrent.ConcurrentSkipListSet", "add"},
		{"java.util.concurrent.CopyOnWriteArrayList", "add"},
		{"java.util.concurrent.CopyOnWriteArraySet", "add"},
		{"java.util.AbstractQueue", "offer"},
		{"java.util.EnumSet", "add"},
	}
	for _, tc := range cases {
		t.Run(tc.rawClass+"."+tc.method, func(t *testing.T) {
			if !IsJDKIterableFamily(tc.rawClass) {
				t.Fatalf("IsJDKIterableFamily(%q) = false, want true", tc.rawClass)
			}
			got := InstantiateJDKMethodParam(tc.rawClass, tc.method, 1, 0, []JavaType{elemA})
			if got == nil || got.String(ctx) != "A" {
				t.Fatalf("InstantiateJDKMethodParam(%q, %q) = %v, want A", tc.rawClass, tc.method, got)
			}
			gotForEach := InstantiateJDKMethodParamType(tc.rawClass, "forEach", 1, 0, []JavaType{elemA})
			if gotForEach == nil || gotForEach.String(ctx) != "Consumer<? super A>" {
				t.Fatalf("InstantiateJDKMethodParamType(%q, forEach) = %v, want Consumer<? super A>", tc.rawClass, gotForEach)
			}
		})
	}
}
