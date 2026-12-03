package javaclassparser

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

func TestDropSourceModifierRemovesOnlyWholeWords(t *testing.T) {
	cases := []struct{ in, drop, want string }{
		{"public strictfp", "strictfp", "public"},
		{"strictfp", "strictfp", ""},
		{"public static strictfp final", "strictfp", "public static final"},
		{"public notstrictfp", "strictfp", "public notstrictfp"},
		{"", "strictfp", ""},
	}
	for _, c := range cases {
		if got := dropSourceModifier(c.in, c.drop); got != c.want {
			t.Errorf("dropSourceModifier(%q, %q) = %q, want %q", c.in, c.drop, got, c.want)
		}
	}
}

// ACC_STRICT is legal on <init> in a classfile but `strictfp` is not a constructor
// modifier in source (JLS 8.4.1, 8.8.3). The declared constructor must not carry
// it, while an ordinary method keeps it.
func TestConstructorStrictfpIsNotRendered(t *testing.T) {
	const accStrict = 0x0800
	c := classfilebuilder.NewClass("strict/Holder", "java/lang/Object", classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_SUPER)
	objectInit, err := c.Pool().Methodref("java/lang/Object", "<init>", "()V")
	if err != nil {
		t.Fatal(err)
	}
	c.AddMethod(classfilebuilder.ACC_PUBLIC|accStrict, "<init>", "()V").Code().
		Load(classfilebuilder.RefLocal, 0).
		CP(classfilebuilder.INVOKESPECIAL, objectInit).
		Emit(classfilebuilder.RETURN)
	c.AddMethod(classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_STATIC|accStrict, "half", "(D)D").Code().
		Load(classfilebuilder.DoubleLocal, 0).
		Emit(classfilebuilder.DCONST_1).
		Emit(classfilebuilder.DDIV).
		Emit(classfilebuilder.DRETURN)
	raw, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	src, err := Decompile(raw)
	if err != nil {
		t.Fatalf("decompile: %v", err)
	}
	if strings.Contains(src, "strictfp Holder(") || strings.Contains(src, "strictfp strict") {
		t.Fatalf("constructor rendered with strictfp:\n%s", src)
	}
	if !strings.Contains(src, "strictfp double half(") {
		t.Fatalf("ordinary strict method lost strictfp:\n%s", src)
	}
}
