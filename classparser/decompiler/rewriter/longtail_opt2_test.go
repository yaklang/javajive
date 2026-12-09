package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestLongtailWave2NodeRouteDeepTraversal(t *testing.T) {
	// Build a chain of 24 NodeRoutes exceeding the [16]*NodeRoute stack buffer.
	const depth = 24
	routes := make([]*NodeRoute, depth)
	nodes := make([]*core.Node, depth)
	routes[0] = NewRootNodeRoute()
	nodes[0] = &core.Node{}
	routes[0].Add(nodes[0])
	for i := 1; i < depth; i++ {
		cond := &core.Node{}
		routes[i] = routes[i-1].NewChild(cond)
		nodes[i] = &core.Node{}
		routes[i].Add(nodes[i])
	}

	leaf := routes[depth-1]
	if got := leaf.getMapList(); len(got) != depth {
		t.Fatalf("getMapList length = %d, want %d", len(got), depth)
	}
	if found, ok := leaf.Has(nodes[0]); !ok || found != routes[0] {
		t.Fatalf("Has(rootNode) = (%v, %v), want root route", found, ok)
	}
	if !routes[0].ChildrenHas(nodes[depth-1]) {
		t.Fatal("ChildrenHas(leafNode) = false, want true")
	}
	if routes[0].ChildrenHas(&core.Node{}) {
		t.Fatal("ChildrenHas(unknown) = true, want false")
	}
	pre, ok := leaf.HasPre(nodes[5])
	if ok {
		t.Fatal("HasPre unexpectedly returned true")
	}
	if !pre.Has(nodes[depth-1]) || !pre.Has(nodes[6]) || pre.Has(nodes[5]) || pre.Has(nodes[0]) {
		t.Fatal("HasPre did not stop ancestor walk at matching route")
	}
}
