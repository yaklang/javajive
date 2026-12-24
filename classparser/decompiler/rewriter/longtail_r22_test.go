package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	valueutils "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR22TypedTryNormalBoundaryMultiTerminalCatchAndConcat(t *testing.T) {
	mkThrow := func(pc int, typ string) *statements.CustomStatement {
		st := statements.NewCustomStatement(func(*class_context.ClassContext) string { return "throw ex" }, func(*valueutils.VariableId, *valueutils.VariableId) {})
		st.ThrownValue = layerTestRef(typ)
		st.HasOriginPC, st.OriginPC = true, pc
		return st
	}

	buildGraph := func(secondTerminates, duplicateEntry, concatCovered bool) (*core.Node, *core.Node, *core.Node, []*core.Node) {
		root := core.NewNode(&statements.MiddleStatement{})
		region := core.NewNode(&statements.MiddleStatement{Flag: "try"})
		region.HasProtectedRange = true
		region.ProtectedStartPC, region.ProtectedEndPC = 30, 43

		body := core.NewNode(&statements.ExpressionStatement{Expression: layerTestCall(39)})
		jump := core.NewNode(&statements.GOTOStatement{})

		// Post-try continuation containing a Java 9+ StringConcatFactory CustomValue.
		arg := layerTestRef("java.lang.String")
		concatVal := values.NewCustomValue(func(*class_context.ClassContext) string { return `"err: " + arg` }, func() types.JavaType {
			return types.NewJavaClass("java.lang.String")
		})
		concatVal.Flag = "concat"
		concatVal.CapturesKnown = true
		concatVal.Captures = []values.JavaValue{arg}
		concatVal.HasOriginPC = true
		if concatCovered {
			concatVal.OriginPC = 95
		} else {
			concatVal.OriginPC = 35 // inside protected range [30, 43) -> must fail closed!
		}
		tail := core.NewNode(&statements.AssignStatement{
			LeftValue: layerTestRef("java.lang.String"),
			JavaValue: concatVal,
			IsFirst:   true,
		})
		endNode := core.NewNode(&statements.MiddleStatement{Flag: "end"})

		h1 := core.NewNode(mkThrow(48, "javax.net.ssl.SSLException"))
		h1.IsCatchStart = true
		h1.CatchHandler = &statements.CatchHandler{EntryPC: 46, ProtectedRanges: [][2]int{{30, 43}}}

		h2Entry := 51
		if duplicateEntry {
			h2Entry = 46
		}
		var h2 *core.Node
		if secondTerminates {
			h2 = core.NewNode(mkThrow(77, "java.net.SocketException"))
		} else {
			h2 = core.NewNode(&statements.ExpressionStatement{Expression: layerTestCall(60)})
			h2.AddNext(tail)
		}
		h2.IsCatchStart = true
		h2.CatchHandler = &statements.CatchHandler{EntryPC: h2Entry, ProtectedRanges: [][2]int{{30, 43}}}

		root.AddNext(region)
		region.AddNext(body)
		region.AddNext(h1)
		region.AddNext(h2)
		body.AddNext(jump)
		jump.AddNext(tail)
		tail.AddNext(endNode)
		region.ProtectedEnd = jump
		return root, region, tail, []*core.Node{body, h1, h2}
	}

	// Multiple distinct terminal typed catch handlers + post-try T18 concat continuation -> accepted.
	root, region, tail, succ := buildGraph(true, false, true)
	if got := typedTryNormalBoundary(region, succ[0], succ, GenerateDominatorTree(root)); got != tail {
		t.Fatalf("expected multi-catch terminal try boundary to stop at tail, got %p (want %p)", got, tail)
	}

	// Non-terminal second handler -> must fail closed (nil).
	root2, region2, _, succ2 := buildGraph(false, false, true)
	if got := typedTryNormalBoundary(region2, succ2[0], succ2, GenerateDominatorTree(root2)); got != nil {
		t.Fatalf("non-terminal second catch handler must not establish normal boundary, got %p", got)
	}

	// Duplicate EntryPC -> must fail closed (nil).
	root3, region3, _, succ3 := buildGraph(true, true, true)
	if got := typedTryNormalBoundary(region3, succ3[0], succ3, GenerateDominatorTree(root3)); got != nil {
		t.Fatalf("duplicate handler EntryPC must fail closed, got %p", got)
	}

	// Concat value whose OriginPC lies inside [30, 43) -> must fail closed (nil).
	root4, region4, _, succ4 := buildGraph(true, false, false)
	if got := typedTryNormalBoundary(region4, succ4[0], succ4, GenerateDominatorTree(root4)); got != nil {
		t.Fatalf("protected concat OriginPC inside try range must fail closed, got %p", got)
	}
}
