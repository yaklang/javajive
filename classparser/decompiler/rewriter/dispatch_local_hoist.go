package rewriter

import (
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// defaultInitializerForType builds the Java zero value for a local's final
// type. Reference, array, String, generic, and type-variable defaults use an
// Object-typed null literal so JavaLiteral.String renders `null` rather than
// the quoted string "null"; the declaration type still comes from the ref.
func defaultInitializerForType(t types.JavaType) values.JavaValue {
	if t == nil {
		return nil
	}
	if t.IsArray() {
		return values.NewJavaLiteral("null", types.NewJavaClass("java.lang.Object"))
	}
	if primer, ok := t.RawType().(*types.JavaPrimer); ok {
		switch primer.Name {
		case types.JavaBoolean:
			return values.NewJavaLiteral(false, t.Copy())
		case types.JavaByte, types.JavaShort, types.JavaChar, types.JavaInteger:
			return values.NewJavaLiteral(0, t.Copy())
		case types.JavaLong:
			return values.NewJavaLiteral(0, t.Copy())
		case types.JavaFloat:
			return values.NewJavaLiteral(float32(0), t.Copy())
		case types.JavaDouble:
			return values.NewJavaLiteral(float64(0), t.Copy())
		case types.JavaVoid:
			return nil
		}
	}
	return values.NewJavaLiteral("null", types.NewJavaClass("java.lang.Object"))
}
