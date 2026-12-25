package rewriter

import (
	"errors"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/omap"
)

func exprNode(m *RewriteManager, name string, pc int) *core.Node {
	n := m.NewNode(statements.NewExpressionStatement(voidCallExpr(name)))
	n.HasOriginPC, n.OriginPC = true, pc
	return n
}

func retIntNode(m *RewriteManager, val, pc int) *core.Node {
	n := m.NewNode(&statements.ReturnStatement{
		JavaValue:   values.NewJavaLiteral(val, types.NewJavaPrimer(types.JavaInteger)),
		HasOriginPC: true,
		OriginPC:    pc,
	})
	n.HasOriginPC, n.OriginPC = true, pc
	return n
}

func intVal(name string) values.JavaValue {
	return values.NewCustomValue(
		func(*class_context.ClassContext) string { return name },
		func() types.JavaType { return types.NewJavaPrimer(types.JavaInteger) },
	)
}

func TestLoopRewriterRejectsMultipleNormalExits(t *testing.T) {
	start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
	m := NewRootStatementManager(start)
	m.SetOriginalExceptionTable(nil)

	truth := values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))
	loop := m.NewNode(statements.NewDoWhileStatement(truth, nil))
	body := m.NewNode(boolCond("exitSecond"))
	body.HasOriginPC, body.OriginPC = true, 10
	exitA := exprNode(m, "exitA", 20)
	exitB := exprNode(m, "exitB", 30)
	end := m.NewNode(statements.NewMiddleStatement("end", nil))

	start.AddNext(loop)
	loop.AddNext(body)
	loop.AddNext(exitA) // normal break target already attached to header
	// Body loops back on false and has an unlowered second normal exit to exitB.
	wireIf(body, exitB, loop)
	exitA.AddNext(end)
	exitB.AddNext(end)

	m.WhileNode = []*core.Node{loop}
	m.refreshDominatorsShared()

	err := LoopRewriter(m, loop)
	var multiErr *MultipleNormalSuccessorsError
	if !errors.As(err, &multiErr) {
		t.Fatalf("expected MultipleNormalSuccessorsError from LoopRewriter, got %v", err)
	}
}

func TestSwitchRewriterRejectsMultipleNormalSuccessorsInCaseBody(t *testing.T) {
	start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
	m := NewRootStatementManager(start)
	m.SetOriginalExceptionTable(nil)

	caseToIdx := omap.NewEmptyOrderedMap[int, int]()
	caseToIdx.Set(1, 0)
	offsets := omap.NewEmptyOrderedMap[int, int32]()
	offsets.Set(1, 10)
	swData := []any{caseToIdx, intVal("x"), offsets, statements.SwitchDefault{Offset: 40}}
	sw := m.NewNode(statements.NewMiddleStatement(statements.MiddleSwitch, swData))
	sw.HasOriginPC, sw.OriginPC = true, 4

	// A structured statement inside case 1 retaining two distinct unencoded normal exits.
	badIf := m.NewNode(statements.NewIfStatement(boolCond("c").Condition, []statements.Statement{statements.NewExpressionStatement(voidCallExpr("a"))}, nil))
	afterA := exprNode(m, "afterA", 20)
	afterB := exprNode(m, "afterB", 30)
	def := exprNode(m, "def", 40)
	end := m.NewNode(statements.NewMiddleStatement("end", nil))

	start.AddNext(sw)
	sw.AddNext(badIf)
	sw.AddNext(def)
	badIf.AddNext(afterA)
	badIf.AddNext(afterB)
	afterA.AddNext(end)
	afterB.AddNext(end)
	def.AddNext(end)

	sw.SwitchPrepared = true
	sw.SwitchDefault = def
	sw.SwitchCases = omap.NewEmptyOrderedMap[int, *core.Node]()
	sw.SwitchCases.Set(1, badIf)
	m.SwitchNode = []*core.Node{sw}
	m.refreshDominatorsShared()

	err := SwitchRewriter(m, sw)
	var multiErr *MultipleNormalSuccessorsError
	if !errors.As(err, &multiErr) {
		t.Fatalf("expected MultipleNormalSuccessorsError from SwitchRewriter, got %v", err)
	}
}

func TestTryRewriterRejectsMultipleNormalSuccessors(t *testing.T) {
	start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
	m := NewRootStatementManager(start)
	m.SetOriginalExceptionTable([]*core.ExceptionTableEntry{
		{StartPc: 10, EndPc: 20, HandlerPc: 25, CatchType: 1},
	})

	tryStart := m.NewNode(statements.NewMiddleStatement(statements.MiddleTryStart, nil))
	tryStart.HasProtectedRange = true
	tryStart.ProtectedStartPC, tryStart.ProtectedEndPC = 10, 20

	tryBody := exprNode(m, "risky", 12)
	catchVar := values.NewJavaRef(nil, nil, types.NewJavaClass("java.lang.RuntimeException"))
	catchVar.VarUid = "ex1"
	excPlaceholder := values.NewCustomValue(func(*class_context.ClassContext) string { return "ex1" }, func() types.JavaType { return types.NewJavaClass("java.lang.RuntimeException") })
	excPlaceholder.Flag = "exception"
	catchStart := m.NewNode(&statements.AssignStatement{LeftValue: catchVar, JavaValue: excPlaceholder, IsFirst: true})
	catchStart.IsCatchStart = true
	catchStart.HasOriginPC, catchStart.OriginPC = true, 25
	catchStart.CatchHandler = &statements.CatchHandler{EntryPC: 25, ProtectedRanges: [][2]int{{10, 20}}}

	exitTry := exprNode(m, "afterTry", 30)
	exitCatch := exprNode(m, "afterCatch", 40)
	end := m.NewNode(statements.NewMiddleStatement("end", nil))

	gate := m.NewNode(boolCond("gate"))
	gate.HasOriginPC, gate.OriginPC = true, 2
	gate2 := m.NewNode(boolCond("gate2"))
	gate2.HasOriginPC, gate2.OriginPC = true, 4

	start.AddNext(gate)
	wireIf(gate, tryStart, gate2)
	wireIf(gate2, exitTry, exitCatch)
	tryStart.AddNext(tryBody)
	tryStart.AddNext(catchStart)
	tryBody.AddNext(exitTry)
	catchStart.AddNext(exitCatch)
	exitTry.AddNext(end)
	exitCatch.AddNext(end)

	m.TryNodes = []*core.Node{tryStart}
	m.refreshDominatorsShared()

	err := TryRewriter(m, tryStart)
	var multiErr *MultipleNormalSuccessorsError
	if !errors.As(err, &multiErr) {
		t.Fatalf("expected MultipleNormalSuccessorsError from TryRewriter, got %v", err)
	}
}

func TestIfRewriterRejectsWalkingPastMultipleNormalSuccessors(t *testing.T) {
	start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
	m := NewRootStatementManager(start)
	m.SetOriginalExceptionTable(nil)

	outerIf := m.NewNode(boolCond("outer"))
	outerIf.HasOriginPC, outerIf.OriginPC = true, 4

	innerStructured := m.NewNode(statements.NewIfStatement(boolCond("inner").Condition, []statements.Statement{statements.NewExpressionStatement(voidCallExpr("work"))}, nil))
	fallback := exprNode(m, "fallback", 20)
	post := exprNode(m, "post", 30)
	end := m.NewNode(statements.NewMiddleStatement("end", nil))

	start.AddNext(outerIf)
	wireIf(outerIf, innerStructured, post)
	// innerStructured has two normal exits: fallback (dominated by innerStructured)
	// and post (outside innerStructured). Walking into fallback would silently drop
	// the innerStructured -> post bypass.
	innerStructured.AddNext(fallback)
	innerStructured.AddNext(post)
	fallback.AddNext(post)
	post.AddNext(end)

	m.IfNodes = []*core.Node{outerIf}
	m.refreshDominatorsShared()

	err := IfRewriter(m, outerIf)
	var multiErr *MultipleNormalSuccessorsError
	if !errors.As(err, &multiErr) {
		t.Fatalf("expected MultipleNormalSuccessorsError from IfRewriter, got %v", err)
	}
}

func TestSealLoopForwardRegionExitNestedLoopInConditional(t *testing.T) {
	t.Run("recovers_labeled_block_break", func(t *testing.T) {
		// Pattern:
		//   if (klen > 0) {
		//       while (true) {
		//           if (done) break;      // -> postLoop -> rlenGuard -> afterMatch
		//           if (hit) { hitOp(); break _match; } // -> afterMatch
		//           step();               // -> loop header
		//       }
		//       postLoop();
		//   }
		//   rlenGuard();
		//   afterMatch();
		start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
		m := NewRootStatementManager(start)
		m.SetOriginalExceptionTable(nil)

		outerIf := m.NewNode(boolCond("klenPos"))
		outerIf.HasOriginPC, outerIf.OriginPC = true, 10
		init := exprNode(m, "initSearch", 14)
		doneCond := m.NewNode(boolCond("done"))
		doneCond.HasOriginPC, doneCond.OriginPC = true, 20
		hitCond := m.NewNode(boolCond("hit"))
		hitCond.HasOriginPC, hitCond.OriginPC = true, 26
		hitOp := exprNode(m, "hitOp", 32)
		step := exprNode(m, "step", 38)
		postLoop := exprNode(m, "postLoop", 44)
		rlenGuard := exprNode(m, "rlenGuard", 50)
		afterMatch := retIntNode(m, 99, 60)
		end := m.NewNode(statements.NewMiddleStatement("end", nil))

		start.AddNext(outerIf)
		wireIf(outerIf, init, rlenGuard)
		init.AddNext(doneCond)
		wireIf(doneCond, postLoop, hitCond)
		wireIf(hitCond, hitOp, step)
		hitOp.AddNext(afterMatch)
		step.AddNext(doneCond)
		postLoop.AddNext(rlenGuard)
		rlenGuard.AddNext(afterMatch)
		afterMatch.AddNext(end)

		out := renderRewritten(t, m, "example.Search", true)
		if !strings.Contains(out, "break LOOP_") {
			t.Fatalf("expected labeled forward-region break in output:\n%s", out)
		}
		for _, want := range []string{"initSearch()", "hitOp()", "step()", "postLoop()", "rlenGuard()", "return 99"} {
			if !strings.Contains(out, want) {
				t.Fatalf("missing %q in structured output:\n%s", want, out)
			}
		}
		if strings.Index(out, "postLoop()") > strings.Index(out, "rlenGuard()") ||
			strings.Index(out, "rlenGuard()") > strings.Index(out, "return 99") {
			t.Fatalf("unexpected statement order in structured output:\n%s", out)
		}
	})

	t.Run("rejects_non_single_entry_region", func(t *testing.T) {
		// An edge from afterMatch back into postLoop (an interior node of the
		// region) violates single-entry for every enclosing conditional owner;
		// sealLoopForwardRegionExit must refuse cleanly.
		start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
		m := NewRootStatementManager(start)
		m.SetOriginalExceptionTable(nil)
		m.LoopRegionReducible = true

		outerIf := m.NewNode(boolCond("klenPos"))
		outerIf.HasOriginPC, outerIf.OriginPC = true, 10
		truth := values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))
		loop := m.NewNode(statements.NewDoWhileStatement(truth, nil))
		hitCond := m.NewNode(boolCond("hit"))
		hitCond.HasOriginPC, hitCond.OriginPC = true, 20
		hitOp := exprNode(m, "hitOp", 24)
		postLoop := exprNode(m, "postLoop", 30)
		afterMatch := m.NewNode(boolCond("retryPost"))
		afterMatch.HasOriginPC, afterMatch.OriginPC = true, 40
		retNode := retIntNode(m, 7, 50)
		end := m.NewNode(statements.NewMiddleStatement("end", nil))

		start.AddNext(outerIf)
		wireIf(outerIf, loop, afterMatch)
		loop.AddNext(hitCond)
		wireIf(hitCond, hitOp, loop)
		hitOp.AddNext(afterMatch)
		loop.AddNext(postLoop)
		postLoop.AddNext(afterMatch)
		// Edge from afterMatch back into interior node postLoop violates single-entry!
		wireIf(afterMatch, postLoop, retNode)
		retNode.AddNext(end)

		m.WhileNode = []*core.Node{loop}
		m.refreshDominatorsShared()

		if sealLoopForwardRegionExit(m, loop, postLoop, hitOp, afterMatch) {
			t.Fatalf("expected sealLoopForwardRegionExit to reject non-single-entry region")
		}
	})
}

func TestSealTryForwardRegionExitTypedTryAndLatchPreservation(t *testing.T) {
	t.Run("typed_try_bypass_in_conditional", func(t *testing.T) {
		// Pattern:
		//   LOOP_1: {
		//       if (unquoted) {
		//           try { parseNum(); break LOOP_1; }
		//           catch (NumberFormatException ex) {}
		//       }
		//       asString();
		//   }
		//   return 1;
		start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
		m := NewRootStatementManager(start)
		m.SetOriginalExceptionTable([]*core.ExceptionTableEntry{
			{StartPc: 12, EndPc: 18, HandlerPc: 20, CatchType: 1},
		})

		unquoted := m.NewNode(boolCond("unquoted"))
		unquoted.HasOriginPC, unquoted.OriginPC = true, 4
		tryStart := m.NewNode(statements.NewMiddleStatement(statements.MiddleTryStart, nil))
		tryStart.HasProtectedRange = true
		tryStart.ProtectedStartPC, tryStart.ProtectedEndPC = 12, 18

		parseNum := exprNode(m, "parseNum", 14)
		catchVar := values.NewJavaRef(nil, nil, types.NewJavaClass("java.lang.NumberFormatException"))
		catchVar.VarUid = "nfe"
		excPlaceholder := values.NewCustomValue(func(*class_context.ClassContext) string { return "nfe" }, func() types.JavaType { return types.NewJavaClass("java.lang.NumberFormatException") })
		excPlaceholder.Flag = "exception"
		catchStart := m.NewNode(&statements.AssignStatement{LeftValue: catchVar, JavaValue: excPlaceholder, IsFirst: true})
		catchStart.IsCatchStart = true
		catchStart.HasOriginPC, catchStart.OriginPC = true, 20
		catchStart.CatchHandler = &statements.CatchHandler{EntryPC: 20, ProtectedRanges: [][2]int{{12, 18}}}

		asString := exprNode(m, "asString", 30)
		done := retIntNode(m, 1, 40)
		end := m.NewNode(statements.NewMiddleStatement("end", nil))

		start.AddNext(unquoted)
		wireIf(unquoted, tryStart, asString)
		tryStart.AddNext(parseNum)
		tryStart.AddNext(catchStart)
		parseNum.AddNext(done)
		catchStart.AddNext(asString)
		asString.AddNext(done)
		done.AddNext(end)

		m.IfNodes = []*core.Node{unquoted}
		m.TryNodes = []*core.Node{tryStart}
		m.refreshDominatorsShared()

		if err := TryRewriter(m, tryStart); err != nil {
			t.Fatalf("TryRewriter failed: %v", err)
		}
		m.refreshDominatorsShared()
		if err := IfRewriter(m, unquoted); err != nil {
			t.Fatalf("IfRewriter failed: %v", err)
		}
		nodes, err := m.ToStatements(func(*core.Node) bool { return true })
		if err != nil {
			t.Fatalf("ToStatements failed: %v", err)
		}
		ctx := &class_context.ClassContext{ClassName: "example.Parse"}
		var sb strings.Builder
		for _, st := range core.NodesToStatements(nodes) {
			sb.WriteString(st.String(ctx))
			sb.WriteByte('\n')
		}
		out := sb.String()
		if !strings.Contains(out, "break LOOP_") || !strings.Contains(out, "parseNum()") || !strings.Contains(out, "asString()") {
			t.Fatalf("unexpected structured output:\n%s", out)
		}
	})

	t.Run("refuses_catch_all_handler", func(t *testing.T) {
		start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
		m := NewRootStatementManager(start)
		m.SetOriginalExceptionTable([]*core.ExceptionTableEntry{
			{StartPc: 12, EndPc: 18, HandlerPc: 20, CatchType: 0},
		})

		unquoted := m.NewNode(boolCond("unquoted"))
		unquoted.HasOriginPC, unquoted.OriginPC = true, 4
		tryStart := m.NewNode(statements.NewMiddleStatement(statements.MiddleTryStart, nil))
		tryStart.HasProtectedRange = true
		tryStart.ProtectedStartPC, tryStart.ProtectedEndPC = 12, 18

		parseNum := exprNode(m, "parseNum", 14)
		catchStart := exprNode(m, "cleanup", 20)
		catchStart.IsCatchStart = true
		catchStart.CatchHandler = &statements.CatchHandler{EntryPC: 20, CatchAll: true, ProtectedRanges: [][2]int{{12, 18}}}

		asString := exprNode(m, "asString", 30)
		done := retIntNode(m, 1, 40)
		end := m.NewNode(statements.NewMiddleStatement("end", nil))

		start.AddNext(unquoted)
		wireIf(unquoted, tryStart, asString)
		tryStart.AddNext(parseNum)
		tryStart.AddNext(catchStart)
		parseNum.AddNext(done)
		catchStart.AddNext(asString)
		asString.AddNext(done)
		done.AddNext(end)

		m.IfNodes = []*core.Node{unquoted}
		m.TryNodes = []*core.Node{tryStart}
		m.refreshDominatorsShared()

		sealTryForwardRegionExit(m, tryStart)
		if len(m.forwardRegions[unquoted]) != 0 {
			t.Fatalf("expected CatchAll try block to be refused by sealTryForwardRegionExit")
		}
	})
}

func TestSwitchRewriter1PromotesNonAdjacentBreakToEmptyDefault(t *testing.T) {
	t.Run("non_adjacent_break_over_intervening_case_promotes_default", func(t *testing.T) {
		// switch (ch) {
		// case 92: escape(); break;       // offset 10 -> goto 30 (default)
		// case 34: return 1;              // offset 20 -> intervening case!
		// }
		// afterSwitch();                  // offset 30 (default target)
		start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
		m := NewRootStatementManager(start)
		m.SetOriginalExceptionTable(nil)

		caseToIdx := omap.NewEmptyOrderedMap[int, int]()
		caseToIdx.Set(92, 0)
		caseToIdx.Set(34, 1)
		offsets := omap.NewEmptyOrderedMap[int, int32]()
		offsets.Set(92, 10)
		offsets.Set(34, 20)
		swData := []any{caseToIdx, intVal("ch"), offsets, statements.SwitchDefault{Index: 2, Offset: 30}}
		sw := m.NewNode(statements.NewMiddleStatement(statements.MiddleSwitch, swData))
		sw.HasOriginPC, sw.OriginPC = true, 4

		caseEscape := exprNode(m, "escape", 14)
		caseQuote := retIntNode(m, 1, 24)
		afterSwitch := retIntNode(m, 2, 34)
		end := m.NewNode(statements.NewMiddleStatement("end", nil))

		start.AddNext(sw)
		sw.AddNext(caseEscape)
		sw.AddNext(caseQuote)
		sw.AddNext(afterSwitch)
		caseEscape.AddNext(afterSwitch)
		caseQuote.AddNext(end)
		afterSwitch.AddNext(end)

		m.SwitchNode = []*core.Node{sw}
		m.refreshDominatorsShared()

		if err := SwitchRewriter1(m, sw); err != nil {
			t.Fatalf("SwitchRewriter1 failed: %v", err)
		}
		if !sw.SwitchEmptyDefaultMerge || sw.MergeNode != afterSwitch {
			t.Fatalf("expected SwitchEmptyDefaultMerge=true with MergeNode=afterSwitch, got emptyDefault=%v merge=%v", sw.SwitchEmptyDefaultMerge, sw.MergeNode)
		}
		m.refreshDominatorsShared()
		if err := SwitchRewriter(m, sw); err != nil {
			t.Fatalf("SwitchRewriter failed: %v", err)
		}
		nodes, err := m.ToStatements(func(*core.Node) bool { return true })
		if err != nil {
			t.Fatalf("ToStatements failed: %v", err)
		}
		ctx := &class_context.ClassContext{ClassName: "example.Scan"}
		var sb strings.Builder
		for _, st := range core.NodesToStatements(nodes) {
			sb.WriteString(st.String(ctx))
			sb.WriteByte('\n')
		}
		out := sb.String()
		if !strings.Contains(out, "escape()") || !strings.Contains(out, "break") || strings.Contains(out, "default:") {
			t.Fatalf("expected case 92 to break out to post-switch return 2 without default arm:\n%s", out)
		}
	})

	t.Run("adjacent_fallthrough_into_default_not_promoted", func(t *testing.T) {
		// switch (ch) {
		// case 34: return 1;              // offset 10
		// case 92: escape();              // offset 20 -> falls through to default (offset 30)!
		// default: return 2;              // offset 30
		// }
		start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
		m := NewRootStatementManager(start)
		m.SetOriginalExceptionTable(nil)

		caseToIdx := omap.NewEmptyOrderedMap[int, int]()
		caseToIdx.Set(34, 0)
		caseToIdx.Set(92, 1)
		offsets := omap.NewEmptyOrderedMap[int, int32]()
		offsets.Set(34, 10)
		offsets.Set(92, 20)
		swData := []any{caseToIdx, intVal("ch"), offsets, statements.SwitchDefault{Index: 2, Offset: 30}}
		sw := m.NewNode(statements.NewMiddleStatement(statements.MiddleSwitch, swData))
		sw.HasOriginPC, sw.OriginPC = true, 4

		caseQuote := retIntNode(m, 1, 14)
		caseEscape := exprNode(m, "escape", 24)
		defRet := retIntNode(m, 2, 34)
		end := m.NewNode(statements.NewMiddleStatement("end", nil))

		start.AddNext(sw)
		sw.AddNext(caseQuote)
		sw.AddNext(caseEscape)
		sw.AddNext(defRet)
		caseQuote.AddNext(end)
		caseEscape.AddNext(defRet)
		defRet.AddNext(end)

		m.SwitchNode = []*core.Node{sw}
		m.refreshDominatorsShared()

		if err := SwitchRewriter1(m, sw); err != nil {
			t.Fatalf("SwitchRewriter1 failed: %v", err)
		}
		if sw.SwitchEmptyDefaultMerge {
			t.Fatalf("did not expect adjacent fall-through into default to be promoted as SwitchEmptyDefaultMerge")
		}
	})
}

func TestClosedForwardRegionAllowsPendingDescendantInnerRegions(t *testing.T) {
	// Outer conditional `outer` dominates descendant conditional `desc` (which
	// already registered a pending inner forward region exiting to `innerJoin`)
	// and a later sibling branch `late` bypassing `postElse` directly to `outerExit`.
	// closedForwardRegionWithSiblingExits(outer, outerExit) must accept `desc`'s
	// already-sealed inner break and still validate everything from `innerJoin`
	// onward to `outerExit`.
	start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
	m := NewRootStatementManager(start)
	m.SetOriginalExceptionTable(nil)

	outer := m.NewNode(boolCond("sdkOld"))
	outer.HasOriginPC, outer.OriginPC = true, 4
	desc := m.NewNode(boolCond("leftMissing"))
	desc.HasOriginPC, desc.OriginPC = true, 10
	descBranch := m.NewNode(boolCond("hasStart"))
	descBranch.HasOriginPC, descBranch.OriginPC = true, 14
	descBreak := m.NewNode(statements.NewSourceTransferStatement("break", "LOOP_1"))
	descBreak.IsJmp = true
	descFall := exprNode(m, "defaultLeft", 20)
	innerJoin := exprNode(m, "afterLeft", 24)
	late := m.NewNode(boolCond("rightOverride"))
	late.HasOriginPC, late.OriginPC = true, 30
	lateWork := exprNode(m, "overrideRight", 34)
	lateFall := exprNode(m, "defaultRight", 38)
	elseArm := exprNode(m, "sdkNewBranch", 42)
	postElse := exprNode(m, "postElseAssign", 46)
	outerExit := retIntNode(m, 42, 50)
	end := m.NewNode(statements.NewMiddleStatement("end", nil))

	start.AddNext(outer)
	wireIf(outer, desc, elseArm)
	wireIf(desc, descBranch, descFall)
	wireIf(descBranch, descBreak, descFall)
	descBreak.AddNext(innerJoin)
	descBreak.EncodedJumps = map[*core.Node]bool{innerJoin: true}
	descFall.AddNext(innerJoin)
	innerJoin.AddNext(late)
	wireIf(late, lateWork, lateFall)
	lateWork.AddNext(outerExit)
	lateFall.AddNext(postElse)
	elseArm.AddNext(postElse)
	postElse.AddNext(outerExit)
	outerExit.AddNext(end)

	m.insertForwardRegion(desc, &forwardRegion{exit: innerJoin, label: "LOOP_1"})
	m.refreshDominatorsShared()

	ok, _, _ := closedForwardRegionWithSiblingExits(m, outer, outerExit)
	if !ok {
		t.Fatalf("expected closedForwardRegionWithSiblingExits to accept pending descendant inner forward region")
	}
}
