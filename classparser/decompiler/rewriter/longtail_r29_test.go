package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR29ClosedForwardRegionWithSiblingNaturalLoopAndRawTypedTry(t *testing.T) {
	boolType := types.NewJavaPrimer(types.JavaBoolean)
	condVal := values.NewJavaLiteral(true, boolType)

	newCondNode := func(m *RewriteManager, name string, pc int) *core.Node {
		n := m.NewNode(boolCond(name))
		n.OriginPC = pc
		n.HasOriginPC = true
		return n
	}

	t.Run("sibling_unstructured_reducible_natural_loop", func(t *testing.T) {
		start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
		m := NewRootStatementManager(start)
		m.SetOriginalExceptionTable(nil)
		m.LoopRegionReducible = true

		end := m.NewNode(statements.NewMiddleStatement("end", nil))
		owner := newCondNode(m, "cOwner", 10)
		branchA := newCondNode(m, "cBranchA", 14)
		fillStep := exprNode(m, "fillStep", 18)
		loopHdr := m.NewNode(statements.NewDoWhileStatement(condVal, nil))
		loopHdr.OriginPC = 22
		loopHdr.HasOriginPC = true
		loopBody := newCondNode(m, "cLoopBody", 26)
		loopCont := m.NewNode(statements.NewSourceTransferStatement("continue", ""))
		loopCont.AddNext(loopHdr)
		loopCont.EncodedJumps = map[*core.Node]bool{loopHdr: true}
		join := retIntNode(m, 0, 40)
		join.AddNext(end)

		start.AddNext(owner)
		m.WhileNode = []*core.Node{loopHdr}
		wireIf(owner, branchA, loopHdr)
		wireIf(branchA, fillStep, join)
		fillStep.AddNext(loopHdr)
		loopHdr.AddNext(loopBody)
		wireIf(loopBody, join, loopCont)
		m.refreshDominatorsShared()

		if ok, _, _ := closedForwardRegionWithSiblingExits(m, owner, join); !ok {
			t.Fatalf("expected closedForwardRegionWithSiblingExits to accept sibling reducible natural loop dominated by owner")
		}
		m.LoopRegionReducible = false
		if ok, _, _ := closedForwardRegionWithSiblingExits(m, owner, join); ok {
			t.Fatalf("expected closedForwardRegionWithSiblingExits to reject raw inner loop when LoopRegionReducible=false")
		}
	})

	t.Run("raw_typed_middle_try_start_as_exit_and_interior", func(t *testing.T) {
		buildGraph := func(catchAll bool) (*RewriteManager, *core.Node, *core.Node, *core.Node) {
			start := &core.Node{Statement: statements.NewMiddleStatement("start", nil)}
			m := NewRootStatementManager(start)
			m.LoopRegionReducible = true
			catchType := uint16(7)
			if catchAll {
				catchType = 0
			}
			m.SetOriginalExceptionTable([]*core.ExceptionTableEntry{
				{StartPc: 30, EndPc: 50, HandlerPc: 52, CatchType: catchType},
			})
			end := m.NewNode(statements.NewMiddleStatement("end", nil))
			owner := newCondNode(m, "cOwner", 10)
			armA := exprNode(m, "armA", 16)
			armB := exprNode(m, "armB", 20)
			tryStart := m.NewNode(statements.NewMiddleStatement(statements.MiddleTryStart, nil))
			tryStart.HasProtectedRange = true
			tryStart.ProtectedStartPC = 30
			tryStart.ProtectedEndPC = 50
			tryBody := exprNode(m, "tryBody", 34)
			catchVar := values.NewJavaRef(nil, nil, types.NewJavaClass("java.lang.Exception"))
			catchVar.VarUid = "ex1"
			excPlaceholder := values.NewCustomValue(
				func(*class_context.ClassContext) string { return "ex1" },
				func() types.JavaType { return types.NewJavaClass("java.lang.Exception") },
			)
			excPlaceholder.Flag = "exception"
			catchStart := m.NewNode(&statements.AssignStatement{LeftValue: catchVar, JavaValue: excPlaceholder, IsFirst: true})
			catchStart.IsCatchStart = true
			catchStart.OriginPC = 52
			catchStart.HasOriginPC = true
			catchStart.CatchHandler = &statements.CatchHandler{
				EntryPC:         52,
				CatchAll:        catchAll,
				ProtectedRanges: [][2]int{{30, 50}},
			}
			postTry := retIntNode(m, 0, 60)
			postTry.AddNext(end)

			start.AddNext(owner)
			m.TryNodes = []*core.Node{tryStart}
			wireIf(owner, armA, armB)
			armA.AddNext(tryStart)
			armB.AddNext(tryStart)
			tryStart.AddNext(tryBody)
			tryStart.AddNext(catchStart)
			tryBody.AddNext(postTry)
			catchStart.AddNext(postTry)
			m.refreshDominatorsShared()
			return m, owner, tryStart, postTry
		}

		mTyped, ownerTyped, tryTyped, postTyped := buildGraph(false)
		if pc, ok := forwardEntryPC(mTyped, tryTyped); !ok || pc != 30 {
			t.Fatalf("forwardEntryPC(raw typed MiddleTryStart) = (%d, %v), want (30, true)", pc, ok)
		}
		if ok, _, _ := closedForwardRegionWithSiblingExits(mTyped, ownerTyped, tryTyped); !ok {
			t.Fatalf("expected raw typed MiddleTryStart exit to pass closedForwardRegionWithSiblingExits")
		}
		if ok, _, _ := closedForwardRegionWithSiblingExits(mTyped, ownerTyped, postTyped); !ok {
			t.Fatalf("expected enclosed raw typed MiddleTryStart to pass closedForwardRegionWithSiblingExits")
		}

		mCatchAll, ownerAll, tryAll, postAll := buildGraph(true)
		if _, ok := forwardEntryPC(mCatchAll, tryAll); ok {
			t.Fatalf("expected CatchAll MiddleTryStart to be rejected by forwardEntryPC")
		}
		if ok, _, _ := closedForwardRegionWithSiblingExits(mCatchAll, ownerAll, tryAll); ok {
			t.Fatalf("expected CatchAll MiddleTryStart exit to fail closed")
		}
		if ok, _, _ := closedForwardRegionWithSiblingExits(mCatchAll, ownerAll, postAll); ok {
			t.Fatalf("expected enclosed CatchAll MiddleTryStart to fail closed")
		}
	})
}
