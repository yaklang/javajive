package rewriter

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/utils"
)

func reachableWithout(from, to, barrier *core.Node) bool {
	seen := map[*core.Node]bool{}
	stack := []*core.Node{from}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == barrier || seen[n] {
			continue
		}
		if n == to {
			return true
		}
		seen[n] = true
		stack = append(stack, n.Next...)
	}
	return false
}

func TestGraphBoundaryQueriesMatchPathRemoval(t *testing.T) {
	random := rand.New(rand.NewSource(853))
	for trial := 0; trial < 80; trial++ {
		root, nodes := cacheDifferentialGraph(random, 5+random.Intn(20))
		index := utils.NewDominateIndex(GenerateDominatorTree(root))
		var graph statementGraphSnapshot
		graph.build(root)
		for _, a := range nodes {
			for _, b := range nodes {
				if index.IsDominate(a, b) == reachableWithout(root, b, a) || graph.CanReach(a, b) != reachableWithout(a, b, nil) {
					t.Fatalf("trial %d: dominance or reachability mismatch (%d,%d)", trial, a.Id, b.Id)
				}
			}
			if len(a.Next) < 2 {
				continue
			}
			// CalcEnd uses the first matching immediate child in local DFS order.
			children := GenerateDominatorTree(a)[a]
			var want *core.Node
			for _, child := range children {
				if (len(children) <= 2 && reachableWithout(a.Next[0], child, a) && reachableWithout(a.Next[1], child, a)) ||
					len(children) == 3 && child != a.Next[0] && child != a.Next[1] {
					want = child
					break
				}
			}
			if err := CalcEnd(nil, a); err != nil || a.MergeNode != want {
				t.Fatalf("trial %d head %d: merge %p, want %p", trial, a.Id, a.MergeNode, want)
			}
		}
	}
	var chain statementGraphSnapshot
	nodes := make([]*core.Node, 160)
	for i := range nodes {
		nodes[i] = &core.Node{Id: i}
		if i > 0 {
			nodes[i-1].AddNext(nodes[i])
		}
	}
	chain.build(nodes[0])
	for _, a := range chain.nodes {
		for _, b := range chain.nodes {
			if chain.CanReach(a, b) != reachableWithout(a, b, nil) {
				t.Fatalf("multiword reachability mismatch %d,%d", a.Id, b.Id)
			}
		}
	}
	manager := NewRootStatementManager(nodes[0])
	if manager.CanReach(nodes[159], nodes[0]) {
		t.Fatal("acyclic chain reaches its head")
	}
	nodes[159].AddNext(nodes[0])
	if !manager.CanReach(nodes[159], nodes[0]) {
		t.Fatal("stale condensation after adding back edge")
	}
	nodes[159].RemoveNext(nodes[0])
	if manager.CanReach(nodes[159], nodes[0]) {
		t.Fatal("stale condensation after removing back edge")
	}
}

func BenchmarkGraphBoundaries(b *testing.B) {
	for _, n := range []int{1024, 4096, 8192} {
		root := cacheBenchGraph(n)[0]
		b.Run(fmt.Sprintf("dom/%d", n), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				benchmarkDominatorSink = GenerateDominatorTree(root)
			}
		})
		b.Run(fmt.Sprintf("postdom/%d", n), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				benchmarkPostDomSink = GeneratePostDominatorMap(root)
			}
		})
	}
}
