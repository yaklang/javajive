package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestSyntheticLocalHiddenReadBeforeStore(t *testing.T) {
	for _, kind := range []string{"constructor", "custom value", "custom statement"} {
		t.Run(kind, func(t *testing.T) {
			x := layerTestRef("Object")
			guard := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaBoolean))
			render := func(ctx *class_context.ClassContext) string { return x.String(ctx) }
			var read statements.Statement
			switch kind {
			case "constructor":
				n := values.NewNewExpression(x.Type())
				n.ArgumentsGetter = func() string { return render(nil) }
				read = statements.NewReturnStatement(n)
			case "custom value":
				read = statements.NewReturnStatement(values.NewCustomValue(render, x.Type))
			case "custom statement":
				read = statements.NewCustomStatement(render, nil)
			}
			store := func() statements.Statement { return statements.NewAssignStatement(x, values.JavaNull, false) }
			branch := statements.NewIfStatement(guard, []statements.Statement{store(), store()}, nil)
			body := []statements.Statement{branch, read}
			RewriteVar(&body, 0, []*values.JavaRef{guard})
			if len(body) != 3 {
				t.Fatalf("missing outer declaration for %s", kind)
			}
			decl, ok := body[0].(*statements.AssignStatement)
			if !ok || !decl.IsFirst || decl.LeftValue != x || decl.JavaValue == nil || decl.JavaValue.String(&class_context.ClassContext{}) != "null" {
				t.Fatalf("unassigned synthetic read in %s", kind)
			}
		})
	}
}

func TestShortCircuitAssignmentOnBooleanEdges(t *testing.T) {
	for _, op := range []string{"&&", " && ", "||", " || "} {
		for _, negate := range []bool{false, true} {
			for _, readThen := range []bool{false, true} {
				x := layerTestRef("Object")
				boolean := types.NewJavaPrimer(types.JavaBoolean)
				a := values.NewJavaRef(utils.NewRootVariableId(), nil, boolean)
				rhs := &values.AssignmentExpression{Target: x, Value: values.JavaNull}
				test := values.NewBinaryExpression(rhs, values.JavaNull, "!=", boolean)
				var condition values.JavaValue = values.NewBinaryExpression(a, test, op, boolean)
				if negate {
					condition = &values.JavaExpression{Op: "!", Values: []values.JavaValue{condition}, Typ: boolean}
				}
				branch := statements.NewIfStatement(condition, nil, nil)
				read := []statements.Statement{statements.NewReturnStatement(x)}
				if readThen {
					branch.IfBody = read
				} else {
					branch.ElseBody = read
				}
				body := []statements.Statement{branch}
				RewriteVar(&body, 0, []*values.JavaRef{a})
				wantDefault := readThen != ((op == "&&" || op == " && ") != negate)
				if len(body) != 2 {
					t.Fatalf("missing declaration for %q", op)
				}
				if got := body[0].(*statements.AssignStatement).JavaValue != nil; got != wantDefault {
					t.Fatalf("op=%q negated=%v then=%v default=%v", op, negate, readThen, got)
				}
			}
		}
	}
}

func TestCatchEntryAssignmentStartsBeforeTry(t *testing.T) {
	for _, catchAll := range []bool{false, true} {
		x := layerTestRef("Object")
		body := []statements.Statement{&statements.TryCatchStatement{
			TryBody:     []statements.Statement{&statements.AssignStatement{LeftValue: x, JavaValue: layerTestCall(12)}},
			Exception:   []*values.JavaRef{layerTestRef("Throwable")},
			CatchBodies: [][]statements.Statement{{statements.NewReturnStatement(x)}},
			Handlers:    []statements.CatchHandler{{EntryPC: 30, CatchAll: catchAll}},
		}}
		RewriteVar(&body, 0, nil)
		if len(body) != 2 || body[0].(*statements.AssignStatement).JavaValue == nil {
			t.Fatalf("catchAll=%v lost exceptional unassigned path", catchAll)
		}
	}
}

func TestLoopNormalizationPreservesConditionalAssignment(t *testing.T) {
	for _, normalize := range []bool{false, true} {
		for _, escape := range []bool{false, true} {
			boolean := types.NewJavaPrimer(types.JavaBoolean)
			x := layerTestRef("Object")
			a := values.NewJavaRef(utils.NewRootVariableId(), nil, boolean)
			assignment := &values.AssignmentExpression{Target: x, Value: values.JavaNull}
			condition := values.NewBinaryExpression(a, values.NewBinaryExpression(assignment, values.JavaNull, "!=", boolean), " && ", boolean)
			guard := statements.NewIfStatement(condition, []statements.Statement{statements.NewExpressionStatement(x)}, []statements.Statement{statements.NewSourceTransferStatement("break", "")})
			body := []statements.Statement{statements.NewDoWhileStatement(values.NewJavaLiteral(true, boolean), []statements.Statement{guard})}
			if escape {
				body = append(body, statements.NewReturnStatement(x))
			}
			if normalize {
				body = NormalizeLoopForms(PruneUnreachableStatements(body))
			}
			RewriteVar(&body, 0, []*values.JavaRef{a})
			var first *statements.AssignStatement
			var find func([]statements.Statement)
			find = func(list []statements.Statement) {
				for _, st := range list {
					if as, ok := st.(*statements.AssignStatement); ok && as.LeftValue == x {
						first = as
					}
					for _, child := range childStatementLists(st) {
						find(*child)
					}
				}
			}
			find(body)
			if first == nil || (first.JavaValue != nil) != escape {
				t.Fatalf("normalize=%v escape=%v declaration=%v", normalize, escape, first)
			}
		}
	}
}

func TestBlankFinalRequiresDefiniteUnassignment(t *testing.T) {
	for _, repeats := range []bool{false, true} {
		x := layerTestRef("Object")
		a := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaBoolean))
		decl := statements.NewDeclareStatement(x)
		decl.Final = true
		store := func() statements.Statement {
			return statements.NewExpressionStatement(&values.AssignmentExpression{Target: x, Value: values.JavaNull})
		}
		body := []statements.Statement{decl, statements.NewIfStatement(a, []statements.Statement{store()}, []statements.Statement{store()})}
		if repeats {
			body = append(body, store())
		}
		RewriteVar(&body, 0, []*values.JavaRef{a})
		if decl.Final == repeats {
			t.Fatalf("repeats=%v final=%v", repeats, decl.Final)
		}
	}
}

func TestAssignmentFlowAcrossBitvectorWords(t *testing.T) {
	locals := make([]*localDeclaration, 131)
	var body []statements.Statement
	for i := range locals {
		ref := layerTestRef("Object")
		locals[i] = &localDeclaration{ref: ref}
		store := statements.NewAssignStatement(ref, values.JavaNull, false)
		if i%2 == 0 {
			body = append(body, store)
		}
		body = append(body, statements.NewExpressionStatement(ref), store)
	}
	flow := newAssignmentFlow(locals)
	reads := flow.analyze(body)
	for i := range locals {
		if reads.has(i) != (i%2 != 0) || flow.reassigned.has(i) != (i%2 == 0) {
			t.Fatalf("local %d: unassigned read=%v, repeated store=%v", i, reads.has(i), flow.reassigned.has(i))
		}
	}
}
