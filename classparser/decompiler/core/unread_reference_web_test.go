package core_test

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestUnreadDefinitionOwnsIndependentIdentity(t *testing.T) {
	p := parseSourceLocals(t, []byte{core.OP_ALOAD_0, core.OP_ASTORE_1, core.OP_ALOAD_0, core.OP_ASTORE_1, core.OP_ALOAD_1, core.OP_ARETURN}, "(Ljava/lang/String;)Ljava/lang/String;")
	first := requireLocal(t, p, 1)
	second := requireLocal(t, p, 3, 4)
	if first.Id == second.Id || first.Id == requireLocal(t, p, 0, 2).Id {
		t.Fatal("an unread store borrowed another local's identity")
	}
}
