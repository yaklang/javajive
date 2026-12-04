package core_test

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestWideCopyRetainsDestinationAcrossOverlap(t *testing.T) {
	code := []byte{core.OP_LLOAD_0, core.OP_LSTORE_2, core.OP_LLOAD_2, core.OP_POP2, core.OP_ICONST_1, core.OP_ISTORE_3, core.OP_ILOAD_3, core.OP_IRETURN}
	p := parseSourceLocals(t, code, "(J)I")
	wide := requireLocal(t, p, 1, 2)
	narrow := requireLocal(t, p, 5, 6)
	if wide.Id == narrow.Id || wide.Id == requireLocal(t, p, 0).Id {
		t.Fatal("overlap or copy collapsed wide destination")
	}
}
