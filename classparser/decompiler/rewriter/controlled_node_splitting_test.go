package rewriter

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

func splitFixture() *RewriteManager {
	boolean := types.NewJavaPrimer(types.JavaBoolean)
	cond := func() *core.Node {
		return core.NewNode(statements.NewConditionStatement(values.NewJavaLiteral(true, boolean), values.NEQ))
	}
	entry, a, b := cond(), cond(), cond()
	exit := core.NewNode(statements.NewReturnStatement(nil))
	branch := func(n, x, y *core.Node) {
		n.AddNext(x)
		n.AddNext(y)
		n.TrueNode = func() *core.Node { return n.Next[0] }
		n.FalseNode = func() *core.Node { return n.Next[1] }
	}
	branch(entry, a, b)
	branch(a, b, exit)
	branch(b, a, exit)
	for i, n := range []*core.Node{entry, a, b, exit} {
		n.Id = i
		n.HasOriginPC = true
		n.OriginPC = 4 * i
	}
	return NewRootStatementManager(entry)
}

func TestControlledNodeSplittingPreservesProjection(t *testing.T) {
	m := splitFixture()
	original := reachableGraphNodes(m.RootNode)
	byPC := map[int]*core.Node{}
	for _, n := range original {
		byPC[n.OriginPC] = n
	}
	ok, err := m.ControlledNodeSplitting()
	if err != nil || !ok {
		t.Fatalf("split: %t %v", ok, err)
	}
	result := reachableGraphNodes(m.RootNode)
	if len(result) != len(original)+1 || !isReducibleCFG(m.RootNode, GenerateDominatorTree(m.RootNode)) {
		t.Fatal("expected one realization and a reducible graph")
	}
	ids := map[int]bool{}
	for _, n := range result {
		old := byPC[n.OriginPC]
		if old == nil || ids[n.Id] || len(old.Next) != len(n.Next) {
			t.Fatalf("invalid instance %d", n.Id)
		}
		ids[n.Id] = true
		for i, next := range n.Next {
			if next.OriginPC != old.Next[i].OriginPC || !slices.Contains(next.Source, n) {
				t.Fatalf("lost edge %d[%d]", n.Id, i)
			}
		}
		if old.TrueNode != nil && (old.TrueNode().OriginPC != n.TrueNode().OriginPC || old.FalseNode().OriginPC != n.FalseNode().OriginPC) {
			t.Fatalf("lost branch role at %d", n.Id)
		}
	}
}

func TestControlledNodeSplittingRollback(t *testing.T) {
	for _, reason := range []string{"callback", "edges", "visits", "cancel", "allocation"} {
		t.Run(reason, func(t *testing.T) {
			m := splitFixture()
			root := m.RootNode
			nodes := reachableGraphNodes(root)
			original := make(map[*core.Node][]*core.Node)
			for _, n := range nodes {
				original[n] = slices.Clone(n.Next)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			limits := workbudget.Limits{}
			switch reason {
			case "callback":
				root.Next[1].Statement.(*statements.ConditionStatement).Callback = func(values.JavaValue) { t.Fatal("callback executed") }
			case "edges":
				limits.MaxGraphEdges = 1
			case "visits":
				limits.MaxGraphScans = 8
			case "cancel":
				cancel()
			case "allocation":
				limits.MaxOutputBytes = 1
			}
			m.Work = workbudget.New(ctx, limits)
			ok, err := m.ControlledNodeSplitting()
			if ok || (reason == "callback" && err != nil) || (reason != "callback" && !workbudget.Is(err)) {
				t.Fatalf("unexpected result %t %v", ok, err)
			}
			if reason == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if m.RootNode != root || m.LabelId != 0 {
				t.Fatal("changed manager")
			}
			for n, next := range original {
				if !slices.Equal(next, n.Next) {
					t.Fatalf("changed node %d", n.Id)
				}
			}
		})
	}
}

func TestControlledNodeSplittingCopiesReducedConstituents(t *testing.T) {
	m := splitFixture()
	a, b := m.RootNode.Next[0], m.RootNode.Next[1]
	for _, n := range []*core.Node{a, b} {
		decision := core.NewNode(n.Statement)
		decision.Id, decision.OriginPC, decision.HasOriginPC = n.Id+10, n.OriginPC+1, true
		for _, to := range slices.Clone(n.Next) {
			n.RemoveNext(to)
			decision.AddNext(to)
		}
		decision.TrueNode = func() *core.Node { return decision.Next[0] }
		decision.FalseNode = func() *core.Node { return decision.Next[1] }
		n.Statement = statements.NewAssignStatement(values.NewJavaRef(newTestVariable(), nil, types.NewJavaPrimer(types.JavaInteger)), values.NewJavaLiteral(3, types.NewJavaPrimer(types.JavaInteger)), false)
		n.TrueNode, n.FalseNode = nil, nil
		n.AddNext(decision)
	}
	split, err := m.ControlledNodeSplitting()
	if !split || err != nil {
		t.Fatalf("reduced pair: %v %v", split, err)
	}
	counts := map[int]int{}
	for _, n := range reachableGraphNodes(m.RootNode) {
		counts[n.OriginPC]++
		if n.OriginPC == a.OriginPC && (len(n.Next) != 1 || n.Next[0].OriginPC != a.OriginPC+1) {
			t.Fatal("missing internal edge")
		}
	}
	if counts[a.OriginPC] != 2 || counts[a.OriginPC+1] != 2 || counts[b.OriginPC] != 1 {
		t.Fatalf("unexpected realizations %v", counts)
	}
}

func TestCycleGuardStructuralSlots(t *testing.T) {
	var deep statements.Statement = statements.NewReturnStatement(nil)
	for i := 0; i < 8192; i++ {
		deep = statements.NewLabeledBlockStatement("nested", []statements.Statement{deep})
	}
	AssertStatementsAcyclic([]statements.Statement{deep})
	for _, slot := range []string{"synchronized", "label", "init", "update"} {
		t.Run(slot, func(t *testing.T) {
			owner := statements.NewIfStatement(nil, nil, nil)
			var child statements.Statement
			switch slot {
			case "synchronized":
				child = &statements.SynchronizedStatement{Body: []statements.Statement{owner}}
			case "label":
				child = statements.NewLabeledBlockStatement("exit", []statements.Statement{owner})
			case "init":
				child = &statements.ForStatement{InitVar: owner}
			case "update":
				child = &statements.ForStatement{EndExp: owner}
			}
			owner.IfBody = []statements.Statement{child}
			defer func() {
				if recover() == nil {
					t.Fatal("cycle accepted")
				}
			}()
			AssertStatementsAcyclic([]statements.Statement{owner})
		})
	}
	leaf := statements.NewLabeledBlockStatement("inner", nil)
	root := statements.NewIfStatement(nil, []statements.Statement{leaf}, []statements.Statement{leaf})
	AssertStatementsAcyclic([]statements.Statement{root})
}

func TestControlledNodeSplittingLocalLimitFallsBack(t *testing.T) {
	m := splitFixture()
	root := m.RootNode
	for i := 0; i < 300; i++ {
		n := core.NewNode(statements.NewSourceAnchorStatement())
		n.Id = i + 10
		n.AddNext(root)
		root = n
	}
	m.RootNode = root
	if split, err := m.ControlledNodeSplitting(); split || err != nil || m.RootNode != root {
		t.Fatalf("abandon bounded private model: split=%t error=%v", split, err)
	}
	input := &core.StructuringEvidence{Normal: &core.NormalRegionWitness{}}
	if err := m.StructureControlFlow(input, false); err != nil {
		t.Fatal(err)
	}
	if m.RootNode == root || !strings.Contains(renderDispatchTestGraph(m.RootNode), "jdecState") {
		t.Fatal("missing dispatcher after local cap")
	}
}
