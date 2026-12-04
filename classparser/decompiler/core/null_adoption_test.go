package core_test

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
)

func TestNullAdoptionUsesOnlyReachingStores(t *testing.T) {
	// The null arm returns. The other arm overwrites an Object with a String.
	code := []byte{core.OP_ILOAD_0, core.OP_IFEQ, 0, 7, core.OP_ACONST_NULL, core.OP_ASTORE_3, core.OP_ALOAD_3, core.OP_ARETURN,
		core.OP_ALOAD_1, core.OP_ASTORE_3, core.OP_ALOAD_2, core.OP_ASTORE_3, core.OP_ALOAD_3, core.OP_ARETURN}
	p := parseSourceLocals(t, code, "(ILjava/lang/Object;Ljava/lang/String;)Ljava/lang/Object;")
	a, b, c := requireLocal(t, p, 5, 6), requireLocal(t, p, 9), requireLocal(t, p, 11, 12)
	if a.Id == b.Id || b.Id == c.Id || a.Id == c.Id || values.ReferenceTypeDescriptor(c.WebDeclType, nil) != "Ljava/lang/String;" {
		t.Fatal("independent null, Object and String definitions need separate declarations")
	}
}
