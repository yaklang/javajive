package javaclassparser

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR29NativeProjectStructuredBlocksCopiesLabeledBlockStatement(t *testing.T) {
	intType := types.NewJavaPrimer(types.JavaInteger)
	ref := values.NewJavaRef(utils.NewRootVariableId(), nil, intType)
	origAssign := statements.NewAssignStatement(ref, values.NewJavaLiteral(1, intType), false)
	replAssign := statements.NewAssignStatement(ref, values.NewJavaLiteral(2, intType), false)
	origBlock := statements.NewLabeledBlockStatement("BLOCK_1", []statements.Statement{origAssign})

	mapped, ok := nativeProjectStructuredBlocks(origBlock, func(children []statements.Statement) ([]statements.Statement, bool) {
		if len(children) != 1 || children[0] != origAssign {
			t.Fatalf("unexpected child slice: %+v", children)
		}
		return []statements.Statement{replAssign}, true
	})
	if !ok {
		t.Fatalf("expected nativeProjectStructuredBlocks to support LabeledBlockStatement")
	}
	copied, isLabeled := mapped.(*statements.LabeledBlockStatement)
	if !isLabeled || copied == nil || copied == origBlock {
		t.Fatalf("expected distinct LabeledBlockStatement copy, got %#v", mapped)
	}
	if copied.Label != "BLOCK_1" || len(copied.Body) != 1 || copied.Body[0] != replAssign {
		t.Fatalf("unexpected projected LabeledBlockStatement: label=%q body=%+v", copied.Label, copied.Body)
	}
	if len(origBlock.Body) != 1 || origBlock.Body[0] != origAssign {
		t.Fatalf("original LabeledBlockStatement mutated in place: %+v", origBlock.Body)
	}

	// Child projection failure must propagate ok=false.
	if _, ok := nativeProjectStructuredBlocks(origBlock, func([]statements.Statement) ([]statements.Statement, bool) {
		return nil, false
	}); ok {
		t.Fatalf("expected child failure to propagate ok=false")
	}
}
