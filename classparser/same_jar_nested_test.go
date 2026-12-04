package javaclassparser

import (
	"regexp"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

func TestSameJarNestedNamesPreserved(t *testing.T) {
	const flags = classfilebuilder.ACC_PUBLIC | classfilebuilder.ACC_SUPER
	const shapeName = "pkg/Other$Shape"
	const shapeMethod = "(Lpkg/Other$Shape;)Lpkg/Other$Shape;"
	shape := classfilebuilder.NewClass(shapeName, "java/lang/Object", flags)
	shape.AddMethod(classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_STATIC, "identity", shapeMethod).Code().
		Load(classfilebuilder.RefLocal, 0).Emit(classfilebuilder.ARETURN)
	shapeRaw := mustBuildClass(t, shape)

	value := classfilebuilder.NewClass("pkg/Outer$Value", "java/lang/Object", flags)
	identity, err := value.Pool().Methodref(shapeName, "identity", shapeMethod)
	if err != nil {
		t.Fatal(err)
	}
	value.AddMethod(classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_STATIC, "bridge", shapeMethod).Code().
		Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.INVOKESTATIC, identity).Emit(classfilebuilder.ARETURN)
	valueRaw := mustBuildClass(t, value)

	resolve := func(name string) ([]byte, bool) {
		if name == shapeName {
			return shapeRaw, true
		}
		return nil, false
	}
	signature := regexp.MustCompile(`public static Other\$Shape bridge\(Other\$Shape (\w+)\)`)
	for _, mode := range []DecompileMode{Precision, Compatibility} {
		t.Run(string(mode), func(t *testing.T) {
			result, err := DecompileWithOptions(valueRaw, DecompileOptions{Mode: mode, Resolve: resolve})
			if err != nil {
				t.Fatal(err)
			}
			source := result.Source
			if !strings.Contains(source, "public class Outer$Value") || strings.Contains(source, "Outer.Value") || strings.Contains(source, "Other.Shape") {
				t.Fatalf("same-jar binary names changed:\n%s", source)
			}
			match := signature.FindStringSubmatch(source)
			if match == nil || !strings.Contains(source, "return Other$Shape.identity("+match[1]+")") {
				t.Fatalf("sibling parameter or call changed:\n%s", source)
			}
		})
	}
}
