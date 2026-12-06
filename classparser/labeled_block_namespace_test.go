package javaclassparser

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	coreutils "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLabeledBlockStatementSupportedInNamespaceAndScopeVisitors(t *testing.T) {
	intT := types.NewJavaPrimer(types.JavaInteger)
	local := values.NewJavaRef(coreutils.NewRootVariableId(), nil, intT)
	local.Id.SetName("shadowed")
	assign := statements.NewAssignStatement(local, values.NewJavaLiteral(42, intT), true)
	block := statements.NewLabeledBlockStatement("BLOCK_1", []statements.Statement{assign})

	if _, children, ok := nativeSourceNameChildren(block); !ok || len(children) != 1 || len(children[0]) != 1 {
		t.Fatalf("nativeSourceNameChildren(LabeledBlockStatement) = (%v, %v)", children, ok)
	}
	if _, children, ok := catchSourceChildren(block); !ok || len(children) != 1 || len(children[0]) != 1 {
		t.Fatalf("catchSourceChildren(LabeledBlockStatement) = (%v, %v)", children, ok)
	}

	outer := coreutils.NewRootVariableId()
	outer.SetName("shadowed")
	live := map[string]*coreutils.VariableId{"shadowed": outer}
	renameStatementsInScope([]statements.Statement{block}, live)
	if local.String(&class_context.ClassContext{}) == "shadowed" {
		t.Fatal("renameStatementsInScope did not rename shadowed declaration inside LabeledBlockStatement")
	}
}
