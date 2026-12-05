package rewriter

import "github.com/yaklang/javajive/classparser/decompiler/core"

// Keep the child lists in the same DFS discovery order as the statement walk.
func GenerateDominatorTree(root *core.Node) map[*core.Node][]*core.Node {
	var graph statementGraphSnapshot
	graph.build(root)
	parents := immediateDominators(graph.succs, reverseEdges(graph.succs), 0)
	counts := make([]int, len(parents))
	parentCount := 0
	for node, parent := range parents {
		if node != parent && parent >= 0 {
			if counts[parent] == 0 {
				parentCount++
			}
			counts[parent]++
		}
	}
	tree := make(map[*core.Node][]*core.Node, parentCount)
	children := make([]*core.Node, len(parents))
	for i, count := range counts {
		if count != 0 {
			tree[graph.nodes[i]] = children[:count:count]
			children = children[count:]
			counts[i] = 0
		}
	}
	for node, parent := range parents {
		if node != parent && parent >= 0 {
			tree[graph.nodes[parent]][counts[parent]] = graph.nodes[node]
			counts[parent]++
		}
	}
	return tree
}

func reverseEdges(edges [][]int) [][]int {
	count := make([]int, len(edges))
	total := 0
	for _, row := range edges {
		total += len(row)
		for _, to := range row {
			count[to]++
		}
	}
	data := make([]int, total)
	reverse := make([][]int, len(edges))
	for i, size := range count {
		reverse[i], data = data[:0:size], data[size:]
	}
	for from, row := range edges {
		for _, to := range row {
			reverse[to] = append(reverse[to], from)
		}
	}
	return reverse
}

func graphPostorder(edges [][]int, root int) []int {
	if root < 0 || root >= len(edges) {
		return nil
	}
	type frame struct{ node, next int }
	stack := []frame{{node: root}}
	seen := make([]bool, len(edges))
	seen[root] = true
	order := make([]int, 0, len(edges))
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.next == len(edges[top.node]) {
			order = append(order, top.node)
			stack = stack[:len(stack)-1]
			continue
		}
		child := edges[top.node][top.next]
		top.next++
		if !seen[child] {
			seen[child] = true
			stack = append(stack, frame{node: child})
		}
	}
	return order
}

// Cooper-Harvey-Kennedy intersection climbs the two parent chains in postorder.
// Unreachable predecessors have no parent and contribute nothing to the meet.
func immediateDominators(edges, predecessors [][]int, root int) []int {
	order := graphPostorder(edges, root)
	parent := make([]int, len(edges))
	rank := make([]int, len(edges))
	for i := range parent {
		parent[i] = -1
	}
	if len(order) == 0 {
		return parent
	}
	for i, node := range order {
		rank[node] = i
	}
	parent[root] = root
	for changed := true; changed; {
		changed = false
		for i := len(order) - 2; i >= 0; i-- {
			node := order[i]
			common := -1
			for _, pred := range predecessors[node] {
				if parent[pred] < 0 {
					continue
				}
				if common < 0 {
					common = pred
					continue
				}
				for pred != common {
					if rank[pred] < rank[common] {
						pred = parent[pred]
					} else {
						common = parent[common]
					}
				}
			}
			if parent[node] != common {
				parent[node] = common
				changed = true
			}
		}
	}
	return parent
}
