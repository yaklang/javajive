package core_test

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestHandlerReadsPreThrowLocal(t *testing.T) {
	code := []byte{core.OP_ALOAD_0, core.OP_ASTORE_2, core.OP_ICONST_1, core.OP_ILOAD_1, core.OP_IDIV, core.OP_POP, core.OP_ACONST_NULL, core.OP_ASTORE_2, core.OP_ICONST_1, core.OP_ILOAD_1, core.OP_IDIV, core.OP_POP, core.OP_ALOAD_2, core.OP_ARETURN, core.OP_ASTORE_3, core.OP_ALOAD_2, core.OP_ARETURN}
	p := parseSourceLocals(t, code, "(Ljava/lang/String;I)Ljava/lang/String;", func(d *core.Decompiler) {
		d.ExceptionTable = []*core.ExceptionTableEntry{{StartPc: 2, EndPc: 12, HandlerPc: 14}}
	})
	joined := requireLocal(t, p, 1, 7, 12, 15)
	caught := requireLocal(t, p, 14)
	if caught.Id == joined.Id || !p.LoadReadsPhi[15] {
		t.Fatal("handler entry or protected join lost its binding")
	}
}
