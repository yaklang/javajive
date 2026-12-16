package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// TestTryRewriterFoldedBoundaryStopsAfterBoundaryStatement verifies that when
// expression folding places a protected call onto the single statement at
// ProtectedEnd (stopAt == next[i]), TryRewriter keeps that statement in TryBody
// and stops at its normal successor instead of clearing stopAt to nil and
// absorbing subsequent unprotected statements into catch (Throwable).
func TestTryRewriterFoldedBoundaryStopsAfterBoundaryStatement(t *testing.T) {
	strType := types.NewJavaClass("java.lang.String")
	throwableType := types.NewJavaClass("java.lang.Throwable")
	matchExType := types.NewJavaClass("java.lang.MatchException")

	tryStart := core.NewNode(statements.NewMiddleStatement(statements.MiddleTryStart, nil))
	tryStart.Id = 1
	tryStart.HasProtectedRange = true
	tryStart.ProtectedStartPC = 13
	tryStart.ProtectedEndPC = 16

	v1 := values.NewJavaRef(utils.NewRootVariableId(), nil, strType)
	call := values.NewFunctionCallExpression(
		values.NewJavaLiteral("r", strType),
		&values.JavaClassMember{Name: "pkg/Rec", Member: "part", Description: "()Ljava/lang/String;"},
		types.NewJavaFuncType("part", nil, strType),
	)
	foldedAssign := core.NewNode(statements.NewAssignStatement(v1, call, true))
	foldedAssign.Id = 2
	foldedAssign.HasOriginPC = true
	foldedAssign.OriginPC = 16 // equals ProtectedEndPC because [13, 16) folded into astore at PC 16

	v2 := values.NewJavaRef(utils.NewRootVariableId(), nil, strType)
	afterTry := core.NewNode(statements.NewAssignStatement(v2, v1, true))
	afterTry.Id = 3
	afterTry.HasOriginPC = true
	afterTry.OriginPC = 20

	endNode := core.NewNode(statements.NewMiddleStatement("end", nil))
	endNode.Id = 4
	endNode.OriginPC = 30

	caughtRef := values.NewJavaRef(utils.NewRootVariableId(), nil, throwableType)
	excVal := values.NewCustomValue(func(*class_context.ClassContext) string { return "caught" }, func() types.JavaType { return throwableType })
	excVal.Flag = "exception"
	catchStore := core.NewNode(statements.NewAssignStatement(caughtRef, excVal, true))
	catchStore.Id = 5
	catchStore.IsCatchStart = true
	catchStore.HasOriginPC = true
	catchStore.OriginPC = 40
	catchStore.CatchHandler = &statements.CatchHandler{EntryPC: 40, ProtectedRanges: [][2]int{{13, 16}}}
	catchThrow := core.NewNode(statements.NewThrowStatement(values.NewJavaLiteral("ex", matchExType)))
	catchThrow.Id = 6
	catchThrow.HasOriginPC = true
	catchThrow.OriginPC = 45

	tryStart.ProtectedEnd = foldedAssign
	tryStart.AddNext(foldedAssign)
	tryStart.AddNext(catchStore)
	foldedAssign.AddNext(afterTry)
	afterTry.AddNext(endNode)
	catchStore.AddNext(catchThrow)
	catchThrow.AddNext(endNode)

	root := core.NewNode(statements.NewMiddleStatement("start", nil))
	root.Id = 0
	root.AddNext(tryStart)

	mgr := NewRootStatementManager(root)
	mgr.DominatorMap = GenerateDominatorTree(tryStart)

	if err := TryRewriter(mgr, tryStart); err != nil {
		t.Fatalf("TryRewriter: %v", err)
	}
	if len(root.Next) != 1 {
		t.Fatalf("expected 1 structured successor on root, got %d", len(root.Next))
	}
	trNode := root.Next[0]
	tr, ok := trNode.Statement.(*statements.TryCatchStatement)
	if !ok {
		t.Fatalf("expected TryCatchStatement, got %T", trNode.Statement)
	}
	if len(tr.TryBody) != 1 {
		t.Fatalf("expected TryBody to contain only the folded boundary statement (len=1), got len=%d", len(tr.TryBody))
	}
	if len(trNode.Next) != 1 || trNode.Next[0] != afterTry {
		t.Fatalf("expected post-try statement afterTry to remain outside TryBody, got trNode.Next=%v", trNode.Next)
	}
}

// TestStackMergePhiUseConstrainedLUBAndSourceTransferUseAnalysis verifies that
// (1) sealed SourceTransferOnly breaks inside a switch do not inject
// refUseOpaque into collectRefUses, and (2) an ambiguous class-first stack-merge
// phi LUB (e.g., java.lang.Record vs shared interface pkg.Shape) is refined to
// the use-expected superinterface when every non-null store and every use
// accepts it, while rejecting refinement when any store is incompatible.
func TestStackMergePhiUseConstrainedLUBAndSourceTransferUseAnalysis(t *testing.T) {
	recordType := types.NewJavaClass("java.lang.Record")
	shapeType := types.NewJavaClass("pkg.Shape")
	circleType := types.NewJavaClass("pkg.Circle")
	squareType := types.NewJavaClass("pkg.Square")
	unrelatedType := types.NewJavaClass("pkg.Unrelated")

	supers := map[string][]string{
		"pkg/Circle":    {"java/lang/Record", "pkg/Shape"},
		"pkg/Square":    {"java/lang/Record", "pkg/Shape"},
		"pkg/Shape":     {"java/lang/Object"},
		"pkg/Unrelated": {"java/lang/Object"},
	}
	provider := func(name string) ([]string, bool) {
		s, ok := supers[name]
		return s, ok
	}

	makeCtx := func() *class_context.ClassContext {
		return &class_context.ClassContext{
			FunctionType:      types.NewJavaFuncType("make", nil, shapeType),
			SiblingSuperTypes: provider,
		}
	}

	// Positive case: stack-merge phi initially typed java.lang.Record, assigned
	// pkg.Circle and pkg.Square across switch arms with sealed SourceTransferOnly
	// breaks, then returned as pkg.Shape.
	phi := values.NewJavaRef(utils.NewRootVariableId(), nil, recordType.Copy())
	phi.WebDeclType = recordType.Copy()
	phi.MarkStackMergePhi()

	sw := statements.NewSwitchStatement(values.NewJavaLiteral(0, types.NewJavaPrimer(types.JavaInteger)), []*statements.CaseItem{
		statements.NewCaseItem(0, []statements.Statement{
			statements.NewAssignStatement(phi, values.NewJavaLiteral("c", circleType), false),
			statements.NewSourceTransferStatement("break", ""),
		}),
		statements.NewCaseItem(1, []statements.Statement{
			statements.NewAssignStatement(phi, values.NewJavaLiteral("s", squareType), false),
			statements.NewSourceTransferStatement("break", ""),
		}),
	})
	body := []statements.Statement{sw, statements.NewReturnStatement(phi)}

	// Verify SourceTransferOnly break does not emit refUseOpaque.
	uses := collectRefUses(body, phi, makeCtx())
	for _, u := range uses {
		if u.kind == refUseOpaque {
			t.Fatalf("sealed SourceTransferOnly break must not produce refUseOpaque: %+v", uses)
		}
	}

	placeLocalDeclarations(&body, 0, nil, makeCtx())
	if got, _ := types.ClassFQNOf(phi.Type()); got != "pkg.Shape" {
		t.Fatalf("expected stack-merge phi refined to pkg.Shape, got %q", got)
	}
	if got, _ := types.ClassFQNOf(phi.WebDeclType); got != "pkg.Shape" {
		t.Fatalf("expected phi.WebDeclType updated to pkg.Shape, got %q", got)
	}

	// Negative case: if one store is pkg.Unrelated (not a subtype of pkg.Shape),
	// refinement must not claim pkg.Shape.
	badPhi := values.NewJavaRef(utils.NewRootVariableId(), nil, recordType.Copy())
	badPhi.WebDeclType = recordType.Copy()
	badPhi.MarkStackMergePhi()
	badBody := []statements.Statement{
		statements.NewAssignStatement(badPhi, values.NewJavaLiteral("c", circleType), false),
		statements.NewAssignStatement(badPhi, values.NewJavaLiteral("u", unrelatedType), false),
		statements.NewReturnStatement(badPhi),
	}
	placeLocalDeclarations(&badBody, 0, nil, makeCtx())
	if got, _ := types.ClassFQNOf(badPhi.Type()); got != "java.lang.Record" {
		t.Fatalf("incompatible store must prevent refinement to pkg.Shape, got %q", got)
	}
}
