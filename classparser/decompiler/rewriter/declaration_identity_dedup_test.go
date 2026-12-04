package rewriter

import (
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"testing"
)

func TestDeclarationIdentityKeepsDefinitionsAndLexicalScope(t *testing.T) {
	for _, nested := range []bool{false, true} {
		ref := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaInteger))
		ref.Id.SetName("var7")
		init := values.NewJavaLiteral(3, ref.Type())
		store := statements.NewAssignStatement(ref, init, true)
		foreign := values.NewJavaRef(utils.NewRootVariableId(), nil, ref.Type())
		foreign.Id.SetName("var7")
		other := statements.NewAssignStatement(foreign, init, true)
		bare := statements.NewDeclareStatement(ref)
		root := []statements.Statement{bare, store, other}
		if nested {
			root = []statements.Statement{bare, &statements.IfStatement{Condition: values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)), IfBody: []statements.Statement{store, other}}}
		}
		placeLocalDeclarations(&root, -1, nil, nil)
		var actual *statements.AssignStatement
		if nested {
			actual = root[1].(*statements.IfStatement).IfBody[0].(*statements.AssignStatement)
		} else {
			actual = root[1].(*statements.AssignStatement)
		}
		if actual.IsFirst || actual.IsDeclare || actual.JavaValue != init || !other.IsFirst {
			t.Fatalf("nested=%v duplicate declaration retained or definition/foreign identity changed", nested)
		}
	}
}

func TestSolvedWebSurvivesNamingAcrossSiblingStores(t *testing.T) {
	typ := types.NewJavaPrimer(types.JavaDouble)
	identity := utils.NewRootVariableId()
	a := values.NewJavaRef(identity, nil, typ)
	a.SolvedWebIdentity = identity
	b := *a
	first := statements.NewAssignStatement(a, values.NewJavaLiteral(2.0, typ), true)
	second := statements.NewAssignStatement(&b, values.NewJavaLiteral(3.0, typ), false)
	foreign := values.NewJavaRef(utils.NewRootVariableId(), nil, typ)
	foreign.Id.SetName(identity.String())
	other := statements.NewAssignStatement(foreign, values.NewJavaLiteral(4.0, typ), true)
	root := []statements.Statement{&statements.IfStatement{Condition: values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)), IfBody: []statements.Statement{first}}, second, other}
	RewriteVar(&root, 0, nil)
	if first.LeftValue.(*values.JavaRef).Id != second.LeftValue.(*values.JavaRef).Id {
		t.Fatal("proved web split by lexical naming")
	}
	if other.LeftValue.(*values.JavaRef).Id == second.LeftValue.(*values.JavaRef).Id {
		t.Fatal("same spelling merged an unproved identity")
	}
	if first.JavaValue == nil || second.JavaValue == nil {
		t.Fatal("definition effects dropped")
	}
}

func TestDeclarationFlagsAreLocalToSharedStatementOccurrence(t *testing.T) {
	ref := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaInteger))
	shared := statements.NewAssignStatement(ref, values.NewJavaLiteral(7, ref.Type()), true)
	branch := &statements.IfStatement{Condition: values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)), IfBody: []statements.Statement{statements.NewDeclareStatement(ref), shared}, ElseBody: []statements.Statement{shared}}
	root := []statements.Statement{branch}
	placeLocalDeclarations(&root, -1, nil, nil)
	if len(root) != 2 || !declaresIdentity(root[0], ref.Id) || len(branch.IfBody) != 1 || len(branch.ElseBody) != 1 || branch.IfBody[0] != shared || branch.ElseBody[0] != shared || shared.IsFirst || shared.JavaValue == nil {
		t.Fatal("shared statement must retain both writes under one enclosing declaration")
	}
}

func TestVariableNamingKeepsPureDeclarationSeparateFromDefinitions(t *testing.T) {
	for _, monitor := range []bool{false, true} {
		ref := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaInteger))
		condition := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaBoolean))
		condition.IsParam = true
		declaration := statements.NewDeclareStatement(ref)
		first, second := values.NewJavaLiteral(5, ref.Type()), values.NewJavaLiteral(7, ref.Type())
		branch := statements.NewIfStatement(condition, []statements.Statement{statements.NewAssignStatement(ref, first, false)}, []statements.Statement{statements.NewAssignStatement(ref, second, false)})
		var decision statements.Statement = branch
		if monitor {
			decision = statements.NewSynchronizedStatement(values.JavaNull, []statements.Statement{branch})
		}
		root := []statements.Statement{declaration, decision, statements.NewReturnStatement(ref)}
		RewriteVar(&root, 0, []*values.JavaRef{condition})
		if !declaration.IsDeclare || declaration.IsFirst || declaration.JavaValue != nil || declaration.HasOriginPC {
			t.Fatalf("monitor=%v: naming invented a value definition for a bare declaration", monitor)
		}
		if branch.IfBody[0].(*statements.AssignStatement).JavaValue != first || branch.ElseBody[0].(*statements.AssignStatement).JavaValue != second {
			t.Fatal("naming changed the real branch definitions")
		}
	}
}
