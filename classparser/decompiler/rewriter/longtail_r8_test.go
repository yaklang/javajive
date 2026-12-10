package rewriter

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func boolCond(name string) *statements.ConditionStatement {
	cv := values.NewCustomValue(
		func(*class_context.ClassContext) string { return name },
		func() types.JavaType { return types.NewJavaPrimer(types.JavaBoolean) },
	)
	return &statements.ConditionStatement{Condition: cv}
}

func voidCallExpr(name string) values.JavaValue {
	return values.NewCustomValue(
		func(*class_context.ClassContext) string { return name + "()" },
		func() types.JavaType { return types.NewJavaPrimer(types.JavaVoid) },
	)
}

func wireIf(n, trueTarget, falseTarget *core.Node) {
	n.AddNext(falseTarget)
	n.AddNext(trueTarget)
	n.JmpNode = trueTarget
	n.TrueNode = func() *core.Node {
		if len(n.Next) < 2 {
			return nil
		}
		return n.Next[1]
	}
	n.FalseNode = func() *core.Node {
		if len(n.Next) < 1 {
			return nil
		}
		return n.Next[0]
	}
}

func renderRewritten(t *testing.T, m *RewriteManager, className string, normalize bool) string {
	t.Helper()
	if err := m.Rewrite(); err != nil {
		t.Fatalf("Rewrite failed: %v", err)
	}
	nodes, err := m.ToStatements(func(*core.Node) bool { return true })
	if err != nil {
		t.Fatalf("ToStatements failed: %v", err)
	}
	sts := core.NodesToStatements(nodes)
	if normalize {
		sts = NormalizeLoopForms(sts)
	}
	ctx := &class_context.ClassContext{ClassName: className}
	var sb strings.Builder
	for _, st := range sts {
		sb.WriteString(st.String(ctx))
		sb.WriteByte('\n')
	}
	return sb.String()
}

func TestLoopJmpRewriterDoesNotCollapseSecondExitIntoSameBreak(t *testing.T) {
	// Reducible loop with TWO distinct conditional exit blocks:
	//   header: if (matched) goto hitCond; else step();
	//   step:   if (more) goto header; else goto afterCond;
	//   hitCond:   if (exact) return 101; else return 102;
	//   afterCond: if (atEnd) return 202; else return -1;
	// Running LoopJmpRewriter a second time on the same loop would rewrite the
	// second exit into an unlabeled `break` colliding with the first exit and
	// silently dropping one of the two exit blocks.
	start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
	m := NewRootStatementManager(start)
	m.SetOriginalExceptionTable(nil)

	newRet := func(val, pc int) *core.Node {
		n := m.NewNode(&statements.ReturnStatement{
			JavaValue:   values.NewJavaLiteral(val, types.NewJavaPrimer(types.JavaInteger)),
			HasOriginPC: true, OriginPC: pc,
		})
		n.HasOriginPC, n.OriginPC = true, pc
		return n
	}

	header := m.NewNode(boolCond("matched"))
	header.HasOriginPC, header.OriginPC = true, 10
	step := m.NewNode(statements.NewExpressionStatement(voidCallExpr("step")))
	step.HasOriginPC, step.OriginPC = true, 20
	latch := m.NewNode(boolCond("more"))
	latch.HasOriginPC, latch.OriginPC = true, 26

	hitCond := m.NewNode(boolCond("exact"))
	hitCond.HasOriginPC, hitCond.OriginPC = true, 30
	ret101 := newRet(101, 34)
	ret102 := newRet(102, 38)

	afterCond := m.NewNode(boolCond("atEnd"))
	afterCond.HasOriginPC, afterCond.OriginPC = true, 42
	ret202 := newRet(202, 46)
	retNeg1 := newRet(-1, 50)

	end := m.NewNode(statements.NewMiddleStatement("end", nil))

	start.AddNext(header)
	wireIf(header, hitCond, step)
	step.AddNext(latch)
	wireIf(latch, header, afterCond)
	wireIf(hitCond, ret101, ret102)
	wireIf(afterCond, ret202, retNeg1)
	ret101.AddNext(end)
	ret102.AddNext(end)
	ret202.AddNext(end)
	retNeg1.AddNext(end)

	out := renderRewritten(t, m, "example.Scan", true)
	for _, want := range []string{"return 101", "return 102", "return 202", "return -1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("lost exit %q in structured output:\n%s", want, out)
		}
	}
}

func TestEnclosingForwardRegionExitSealedWhenDominatedByInnerCondition(t *testing.T) {
	// Outer guard c0 -> shared side-effecting tail onTrue vs inner chain c1 -> c2 -> c3.
	// Inner conditions c1, c2, c3 all jump to shared side-effecting tail onFalse (dominated by c1),
	// while c3's other edge joins c0's onTrue tail.
	// When c3 registers forwardRegion(exit=onFalse) on owner c0, c1 dominates onFalse yet must
	// still seal c1->onFalse as a labeled break instead of leaving an empty `if (isNull) {}` arm.
	start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
	m := NewRootStatementManager(start)
	m.SetOriginalExceptionTable(nil)

	callNode := func(name string, pc int) *core.Node {
		n := m.NewNode(statements.NewExpressionStatement(voidCallExpr(name)))
		n.HasOriginPC, n.OriginPC = true, pc
		return n
	}
	retNode := func(val, pc int) *core.Node {
		n := m.NewNode(&statements.ReturnStatement{
			JavaValue:   values.NewJavaLiteral(val, types.NewJavaPrimer(types.JavaInteger)),
			HasOriginPC: true, OriginPC: pc,
		})
		n.HasOriginPC, n.OriginPC = true, pc
		return n
	}

	c0 := m.NewNode(boolCond("same"))
	c0.HasOriginPC, c0.OriginPC = true, 2
	c1 := m.NewNode(boolCond("isNull"))
	c1.HasOriginPC, c1.OriginPC = true, 9
	c2 := m.NewNode(boolCond("wrongType"))
	c2.HasOriginPC, c2.OriginPC = true, 16
	c3 := m.NewNode(boolCond("badField"))
	c3.HasOriginPC, c3.OriginPC = true, 24

	onFalse := callNode("onFalse", 40)
	retFalse := retNode(0, 44)
	onTrue := callNode("onTrue", 50)
	retTrue := retNode(1, 54)
	end := m.NewNode(statements.NewMiddleStatement("end", nil))

	start.AddNext(c0)
	wireIf(c0, onTrue, c1)
	wireIf(c1, onFalse, c2)
	wireIf(c2, onFalse, c3)
	wireIf(c3, onTrue, onFalse)
	onTrue.AddNext(retTrue)
	retTrue.AddNext(end)
	onFalse.AddNext(retFalse)
	retFalse.AddNext(end)

	out := renderRewritten(t, m, "example.Eq", false)
	// c0 owns forwardRegion(exit=onFalse) while c1 dominates onFalse.
	// Without stopping materializeForwardRegionExits at enclosingExits[onFalse],
	// c1 drops its branch into an empty `if (isNull) {}` and falls through to onTrue().
	if strings.Contains(out, "if (isNull){\n}") || strings.Contains(out, "if (isNull){\n\n}") || strings.Contains(out, "if (isNull){}") {
		t.Fatalf("inner condition c1 dropped its edge to enclosing forward-region exit:\n%s", out)
	}
	if strings.Count(out, "break LOOP_") < 3 {
		t.Fatalf("expected c1, c2, and c3 to all seal break LOOP_ into outer onFalse exit (got <3):\n%s", out)
	}
	for _, want := range []string{"onTrue()", "onFalse()", "return 1", "return 0"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in structured output:\n%s", want, out)
		}
	}
	if strings.Index(out, "onTrue()") > strings.Index(out, "onFalse()") {
		t.Fatalf("expected onFalse() as outer forward-region exit after onTrue():\n%s", out)
	}
}

func TestInnerLoopMultiExitExcludesPrivateEnclosingContinueArm(t *testing.T) {
	// Nested loop with TWO inner-loop branches exiting to shared `postInner`, plus a
	// private single-entry arm `miss -> stepMiss -> outerCond` resuming the enclosing loop:
	//   outerCond: if (outerCond) {
	//     inner:
	//       prefix();
	//       if (hasDot) {
	//         if (found) {
	//           if (valid) { work(); continue inner; }
	//           else { break inner -> postInner; }
	//         } else {
	//           miss(); stepMiss(); continue outer;   // private enclosing-continue arm
	//         }
	//       } else {
	//         break inner -> postInner;
	//       }
	//     postInner:
	//       finish();
	//       if (done) return 1;
	//       stepNormal();
	//       continue outer;
	//   }
	//   return 0;
	// commonLoopExit([miss, postInner]) collapses onto dominating outerCond; filtering out the
	// private enclosing-continue arm `miss` recovers `postInner` as the real break target.
	start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
	m := NewRootStatementManager(start)
	m.SetOriginalExceptionTable(nil)

	callStmt := func(name string, pc int) *core.Node {
		n := m.NewNode(statements.NewExpressionStatement(voidCallExpr(name)))
		n.HasOriginPC, n.OriginPC = true, pc
		return n
	}
	retNode := func(val, pc int) *core.Node {
		n := m.NewNode(&statements.ReturnStatement{
			JavaValue:   values.NewJavaLiteral(val, types.NewJavaPrimer(types.JavaInteger)),
			HasOriginPC: true, OriginPC: pc,
		})
		n.HasOriginPC, n.OriginPC = true, pc
		return n
	}

	outerCond := m.NewNode(boolCond("outerCond"))
	outerCond.HasOriginPC, outerCond.OriginPC = true, 10
	prefix := callStmt("prefix", 20)
	hasDot := m.NewNode(boolCond("hasDot"))
	hasDot.HasOriginPC, hasDot.OriginPC = true, 25
	found := m.NewNode(boolCond("found"))
	found.HasOriginPC, found.OriginPC = true, 30
	valid := m.NewNode(boolCond("valid"))
	valid.HasOriginPC, valid.OriginPC = true, 33
	work := callStmt("work", 35)
	miss := callStmt("miss", 40)
	stepMiss := callStmt("stepMiss", 44)
	postInner := callStmt("finish", 50)
	doneCond := m.NewNode(boolCond("done"))
	doneCond.HasOriginPC, doneCond.OriginPC = true, 54
	ret1 := retNode(1, 58)
	stepNormal := callStmt("stepNormal", 62)
	ret0 := retNode(0, 70)
	end := m.NewNode(statements.NewMiddleStatement("end", nil))

	start.AddNext(outerCond)
	wireIf(outerCond, prefix, ret0)
	prefix.AddNext(hasDot)
	wireIf(hasDot, found, postInner)
	wireIf(found, valid, miss)
	wireIf(valid, work, postInner)
	work.AddNext(prefix)
	miss.AddNext(stepMiss)
	stepMiss.AddNext(outerCond)
	postInner.AddNext(doneCond)
	wireIf(doneCond, ret1, stepNormal)
	stepNormal.AddNext(outerCond)
	ret1.AddNext(end)
	ret0.AddNext(end)

	out := renderRewritten(t, m, "example.Nested", false)
	for _, want := range []string{"finish()", "stepMiss()", "stepNormal()", "return 1", "return 0", "continue LOOP_", "break"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in nested loop output:\n%s", want, out)
		}
	}
	// Verify postInner (`finish()`) was extracted AFTER the inner loop rather than dropped or trapped inside.
	innerWhileIdx := strings.Index(out, "}while(")
	finishIdx := strings.Index(out, "finish()")
	if innerWhileIdx < 0 || finishIdx < innerWhileIdx {
		t.Fatalf("expected finish() after inner loop exit, got:\n%s", out)
	}
}
