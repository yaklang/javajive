package javaclassparser

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

func inheritedMemberFixture(t *testing.T, flags uint16, samePackage bool) (child []byte, resolve func(string) ([]byte, bool)) {
	t.Helper()
	basePkg := "other/"
	if samePackage {
		basePkg = "ih/"
	}
	base := classfilebuilder.NewClass(basePkg+"Base", "java/lang/Object", classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_SUPER)
	baseInit, err := base.Pool().Methodref("java/lang/Object", "<init>", "()V")
	if err != nil {
		t.Fatal(err)
	}
	base.AddMethod(classfilebuilder.ACC_PUBLIC, "<init>", "()V").Code().
		Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.INVOKESPECIAL, baseInit).Emit(classfilebuilder.RETURN)
	base.SetInnerClasses([]classfilebuilder.InnerClassSpec{{Inner: "L" + basePkg + "Base$Iterator;", Outer: "L" + basePkg + "Base;", Name: "Iterator", Flags: flags}})
	baseRaw, err := base.Bytes()
	if err != nil {
		t.Fatal(err)
	}

	sub := classfilebuilder.NewClass("ih/Child", basePkg+"Base", classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_SUPER)
	subInit, err := sub.Pool().Methodref(basePkg+"Base", "<init>", "()V")
	if err != nil {
		t.Fatal(err)
	}
	sub.AddMethod(classfilebuilder.ACC_PUBLIC, "<init>", "()V").Code().
		Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.INVOKESPECIAL, subInit).Emit(classfilebuilder.RETURN)
	sub.AddMethod(classfilebuilder.ACC_PUBLIC, "walk", "()Ljava/util/Iterator;").Code().
		Emit(classfilebuilder.ACONST_NULL).Emit(classfilebuilder.ARETURN)
	subRaw, err := sub.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return subRaw, func(name string) ([]byte, bool) {
		if name == basePkg+"Base" {
			return baseRaw, true
		}
		return nil, false
	}
}

// JLS 8.5 and 6.4.1: a member type inherited from a superclass is in scope in the
// whole class body and shadows an import of the same simple name, so a reference
// to java.util.Iterator inside such a class must stay qualified. A private member
// type, or a package-private one of a superclass in another package, is not
// inherited and must not change the spelling.
func TestInheritedMemberTypeShadowsImportedType(t *testing.T) {
	cases := []struct {
		name        string
		flags       uint16
		samePackage bool
		qualified   bool
	}{
		{"public member type is inherited", 0x0001 | 0x0008, false, true},
		{"protected member type is inherited", 0x0004 | 0x0008, false, true},
		{"private member type is not inherited", 0x0002 | 0x0008, false, false},
		{"package-private member type, other package", 0x0008, false, false},
		{"package-private member type, same package", 0x0008, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			child, resolve := inheritedMemberFixture(t, c.flags, c.samePackage)
			src, err := DecompileWithResolver(child, resolve)
			if err != nil {
				t.Fatalf("decompile: %v", err)
			}
			qualified := strings.Contains(src, "java.util.Iterator walk(")
			simple := strings.Contains(src, " Iterator walk(") && !qualified
			if c.qualified && !qualified {
				t.Fatalf("shadowed type must stay qualified:\n%s", src)
			}
			if !c.qualified && !simple {
				t.Fatalf("type that is not shadowed must use its simple name:\n%s", src)
			}
		})
	}
}
