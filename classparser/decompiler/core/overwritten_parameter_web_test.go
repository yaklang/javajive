package core_test

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestOverwrittenParameterKeepsEntryBinding(t *testing.T) {
	p := parseSourceLocals(t, []byte{core.OP_ALOAD_0, core.OP_POP, core.OP_ALOAD_1, core.OP_ASTORE_0, core.OP_ALOAD_0, core.OP_ARETURN}, "(Ljava/lang/Object;Ljava/lang/String;)Ljava/lang/Object;")
	entry := requireLocal(t, p, 0)
	local := requireLocal(t, p, 3, 4)
	if !entry.IsParam || local.IsParam || local.Id == entry.Id || local.Id == requireLocal(t, p, 2).Id {
		t.Fatal("overwrite changed the parameter or aliased its source")
	}
}
