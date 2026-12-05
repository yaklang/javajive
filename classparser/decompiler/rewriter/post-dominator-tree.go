package rewriter

import "github.com/yaklang/javajive/classparser/decompiler/core"

func GeneratePostDominatorMap(root *core.Node) map[*core.Node]*core.Node {
	var snapshot statementGraphSnapshot
	snapshot.build(root)
	tree, _, _ := snapshot.postDominators()
	return tree
}

// Reverse the graph at a virtual sink. Nodes in exitless components remain
// unreachable in this direction, including when a branch can enter such a loop.
func (s *statementGraphSnapshot) postDominators() (map[*core.Node]*core.Node, []int, []bool) {
	sink := len(s.nodes)
	edges := make([][]int, sink+1)
	copy(edges, s.succs)
	exit := []int{sink}
	for i := range s.nodes {
		if len(edges[i]) == 0 {
			edges[i] = exit
		}
	}
	parent := immediateDominators(reverseEdges(edges), edges, sink)[:sink]
	tree := make(map[*core.Node]*core.Node, sink)
	canExit := make([]bool, sink)
	for i, p := range parent {
		canExit[i] = p >= 0
		if p >= 0 && p != sink {
			tree[s.nodes[i]] = s.nodes[p]
		} else {
			parent[i] = -1
		}
	}
	return tree, parent, canExit
}

func RegionExit(rootNode, head *core.Node) *core.Node {
	if rootNode == nil || head == nil {
		return nil
	}
	return GeneratePostDominatorMap(rootNode)[head]
}
