package values

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestStringLiteralPreservesQuotesAfterResetTypeToObject(t *testing.T) {
	ctx := &class_context.ClassContext{}
	objType := types.NewJavaClass("java.lang.Object")
	strType := types.NewJavaPrimer(types.JavaString)

	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{name: "non-empty", raw: "Control-?", want: `"Control-?"`},
		{name: "empty", raw: "", want: `""`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lit := NewJavaLiteral(tc.raw, strType)
			lit.Type().ResetType(objType)
			if got := lit.String(ctx); got != tc.want {
				t.Fatalf("String() after ResetType(Object) = %q, want %q", got, tc.want)
			}
			if gotBytes := literalExactOutputBytes(lit, ctx); gotBytes != int64(len(tc.want)) {
				t.Fatalf("literalExactOutputBytes() = %d, want %d", gotBytes, len(tc.want))
			}
		})
	}
}
