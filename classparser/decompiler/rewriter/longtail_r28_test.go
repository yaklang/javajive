package rewriter

import (
	"math/rand"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR28SwitchCaseExitSummaryMatchesReferenceQuery(t *testing.T) {
	rng := rand.New(rand.NewSource(0x2828))
	for trial := 0; trial < 200; trial++ {
		nCases := 1 + rng.Intn(18) // covers both <= 8 and > 8 dominator-set fast path
		sw := &core.Node{Id: 1}
		nodes := make([]*core.Node, nCases+3)
		for i := range nodes {
			nodes[i] = &core.Node{Id: i + 2}
		}
		domMap := map[*core.Node][]*core.Node{sw: {}}
		for i := 0; i < nCases+1; i++ {
			if rng.Intn(5) != 0 {
				domMap[sw] = append(domMap[sw], nodes[i])
			}
		}
		// Attach optional dominated internal children and exit edges.
		for i := 0; i < nCases; i++ {
			cur := nodes[i]
			if rng.Intn(2) == 0 {
				child := &core.Node{Id: 100 + i}
				domMap[cur] = append(domMap[cur], child)
				cur.AddNext(child)
				cur = child
			}
			edges := 1 + rng.Intn(3)
			for e := 0; e < edges; e++ {
				cur.AddNext(nodes[rng.Intn(len(nodes))])
			}
		}
		var starts []*core.Node
		for i := 0; i < nCases; i++ {
			s := nodes[rng.Intn(nCases)]
			starts = append(starts, s)
			if rng.Intn(3) == 0 {
				starts = append(starts, s) // grouped labels
			}
		}
		manager := &RewriteManager{DominatorMap: domMap}
		summary := buildSwitchCaseExitSummary(manager, sw, starts)
		for _, cand := range nodes {
			want := countOtherCasesExitingTo(manager, sw, cand, starts)
			got := summary.countOtherCasesExitingTo(cand)
			if got != want {
				t.Fatalf("trial %d cand=%d: summary=%d want=%d", trial, cand.Id, got, want)
			}
		}
	}
}

func TestLongtailR28FinallyNestedTypedCatchCleanupRecovery(t *testing.T) {
	voidFn := types.NewJavaFuncType("()V", nil, types.NewJavaPrimer(types.JavaVoid))
	resType := types.NewJavaClass("java.io.Closeable")
	resRef := values.NewJavaRef(utils.NewRootVariableId(), nil, resType)

	makeCall := func(pc int, name string, recv values.JavaValue) statements.Statement {
		call := &values.FunctionCallExpression{
			ClassName:    "java/io/Closeable",
			FunctionName: name,
			Descriptor:   "()V",
			Kind:         values.InvokeInterface,
			IsStatic:     false,
			Object:       recv,
			OriginPC:     pc,
			HasOriginPC:  true,
			FuncType:     voidFn,
		}
		if recv == nil {
			call.ClassName = "demo/Work"
			call.Kind = values.InvokeStatic
			call.IsStatic = true
		}
		return statements.NewExpressionStatement(call)
	}
	makeThrow := func(pc int, ref *values.JavaRef) *statements.CustomStatement {
		return &statements.CustomStatement{ThrownValue: ref, OriginPC: pc, HasOriginPC: true}
	}
	makeCloseCleanup := func(basePC int, excClass string, catchAll bool) statements.Statement {
		ioExc := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass(excClass))
		innerTry := &statements.TryCatchStatement{
			TryBody:     []statements.Statement{makeCall(basePC+1, "close", resRef)},
			Exception:   []*values.JavaRef{ioExc},
			Handlers:    []statements.CatchHandler{{EntryPC: basePC + 5, CatchAll: catchAll, ProtectedRanges: [][2]int{{basePC, basePC + 4}}}},
			CatchBodies: [][]statements.Statement{{}},
		}
		cond := &values.JavaExpression{
			Op:     values.NEQ,
			Typ:    types.NewJavaPrimer(types.JavaBoolean),
			Values: []values.JavaValue{resRef, values.JavaNull},
		}
		return statements.NewIfStatement(cond, []statements.Statement{innerTry}, nil)
	}

	buildOuterTry := func(normalExc string, normalCatchAll bool, handlerEntryPC int) *statements.TryCatchStatement {
		emptyCaught := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Throwable"))
		finallyCaught := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Throwable"))
		normalCleanup := makeCloseCleanup(40, normalExc, normalCatchAll)
		catchCleanup := makeCloseCleanup(56, "java.io.IOException", false)
		finallyCleanup := makeCloseCleanup(72, "java.io.IOException", false)
		if handlerEntryPC != 0 {
			normalCleanup.(*statements.IfStatement).IfBody[0].(*statements.TryCatchStatement).Handlers[0].EntryPC = handlerEntryPC
		}
		return &statements.TryCatchStatement{
			TryBody: []statements.Statement{
				makeCall(10, "step", nil),
				normalCleanup,
			},
			Exception: []*values.JavaRef{emptyCaught, finallyCaught},
			Handlers: []statements.CatchHandler{
				{EntryPC: 52, CatchAll: false, ProtectedRanges: [][2]int{{5, 37}}},
				{EntryPC: 68, CatchAll: true, ProtectedRanges: [][2]int{{5, 37}}},
			},
			CatchBodies: [][]statements.Statement{
				{catchCleanup},
				{finallyCleanup, makeThrow(83, finallyCaught)},
			},
		}
	}

	t.Run("recovers empty catch Throwable plus nested IOException cleanup finally", func(t *testing.T) {
		tr := buildOuterTry("java.io.IOException", false, 0)
		region, ok := RecoverCatchAllFinally(tr)
		if !ok || region == nil {
			t.Fatal("expected RecoverCatchAllFinally to recover finally region with nested typed try-catch cleanup")
		}
		if len(region.TryBody) != 1 || len(region.Exceptions) != 1 || len(region.CatchBodies) != 1 || len(region.CatchBodies[0]) != 0 || len(region.Cleanup) != 1 {
			t.Fatalf("unexpected recovered FinallyRegion shape: try=%d catches=%d cleanup=%d",
				len(region.TryBody), len(region.CatchBodies), len(region.Cleanup))
		}
	})

	t.Run("rejects mismatched nested catch exception type", func(t *testing.T) {
		tr := buildOuterTry("java.lang.Exception", false, 0)
		if _, ok := RecoverCatchAllFinally(tr); ok {
			t.Fatal("mismatched nested catch exception types must fail closed")
		}
	})

	t.Run("rejects mixed CatchAll vs typed nested handler", func(t *testing.T) {
		tr := buildOuterTry("java.io.IOException", true, 0)
		if _, ok := RecoverCatchAllFinally(tr); ok {
			t.Fatal("mixed CatchAll vs typed nested handler must fail closed")
		}
	})

	t.Run("rejects nested handler entry inside outer protected range", func(t *testing.T) {
		tr := buildOuterTry("java.io.IOException", false, 20)
		if _, ok := RecoverCatchAllFinally(tr); ok {
			t.Fatal("nested handler entry inside outer protected range must fail closed")
		}
	})
}
