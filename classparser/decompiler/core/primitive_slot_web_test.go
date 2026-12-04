package core_test

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestPrimitiveSlotPartitionUsesOriginalReachingDefinitions(t *testing.T) {
	for _, value := range []byte{core.OP_ICONST_0, core.OP_ICONST_1, core.OP_ICONST_5} {
		for _, joined := range []bool{true, false} {
			// Both stores receive the same literal. Only the bypass edge
			// makes the first store reach the last load.
			code := []byte{value, core.OP_ISTORE_1, core.OP_ILOAD_1, core.OP_POP, core.OP_ILOAD_0}
			offset := byte(3)
			if joined {
				offset = 5
			}
			code = append(code, core.OP_IFEQ, 0, offset, value, core.OP_ISTORE_1, core.OP_ILOAD_1, core.OP_IRETURN)
			p := parseSourceLocals(t, code, "(I)I")
			first, last := requireLocal(t, p, 1, 2), requireLocal(t, p, 9, 10)
			if (first.Id == last.Id) != joined || last.WebDeclType.String(nil) != types.JavaInteger {
				t.Fatalf("joined=%v value=%d last=%v", joined, value, last.WebDeclType)
			}
		}
	}
}
