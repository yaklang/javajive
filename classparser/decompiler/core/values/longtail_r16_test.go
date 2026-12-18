package values

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestBooleanStackViewOperandAccessor(t *testing.T) {
	flag := NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))
	word := booleanStackWord(flag)
	if got, ok := BooleanStackViewOperand(word); !ok || got != flag {
		t.Fatalf("BooleanStackViewOperand(word) = (%v, %v), want (%v, true)", got, ok, flag)
	}
	slot := NewSlotValue(flag, types.NewJavaPrimer(types.JavaBoolean))
	narrow := NarrowBooleanStackWord(slot)
	if got, ok := BooleanStackViewOperand(narrow); !ok || got != slot {
		t.Fatalf("BooleanStackViewOperand(narrow) = (%v, %v), want (%v, true)", got, ok, slot)
	}
	if _, ok := BooleanStackViewOperand(nil); ok {
		t.Fatal("BooleanStackViewOperand(nil) must return false")
	}
	if _, ok := BooleanStackViewOperand(flag); ok {
		t.Fatal("BooleanStackViewOperand(literal) must return false")
	}
	if _, ok := BooleanStackViewOperand(&booleanStackView{}); ok {
		t.Fatal("BooleanStackViewOperand(nil operand) must return false")
	}
}
