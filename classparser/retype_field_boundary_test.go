package javaclassparser

import "testing"

// A rewrite of a simple type name must respect Java identifier boundaries:
// CalculusFieldElement is a distinct type from FieldElement.
func TestRetypeFieldElementRespectsIdentifierBoundaries(t *testing.T) {
	src := "FieldElement var1 = a;\n" +
		"CalculusFieldElement var7 = b;\n" +
		"RealFieldElement var2 = c;\n" +
		"x.FieldElement var3 = d;\n" +
		"FieldElement[] var4 = e;\n" +
		"MyRealFieldElement[] var5 = f;\n" +
		"Object o = (FieldElement) x;\n" +
		"Object p = (CalculusFieldElement) x;\n"
	got := retypeMath3FieldT(src)
	want := "T var1 = a;\n" +
		"CalculusFieldElement var7 = b;\n" +
		"T var2 = c;\n" +
		"x.FieldElement var3 = d;\n" +
		"T[] var4 = e;\n" +
		"MyRealFieldElement[] var5 = f;\n" +
		"Object o = (T) x;\n" +
		"Object p = (CalculusFieldElement) x;\n"
	if got != want {
		t.Fatalf("identifier boundary violated\n got: %q\nwant: %q", got, want)
	}
}
