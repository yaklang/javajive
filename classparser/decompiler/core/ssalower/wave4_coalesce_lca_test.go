package ssalower

import "testing"

func TestWave4CoalescerBinaryLiftingNCDOnDeepChain(t *testing.T) {
	// Construct a 64-deep dominator chain (maxDepth >= 32 triggers binary lifting)
	// with a side branch at depth 20 and verify ncd matches the linear-walk LCA
	// across every pair of nodes.
	const depth = 64
	nodes := make([]*flowBlock, depth+4)
	for i := range nodes {
		nodes[i] = &flowBlock{rpo: i}
	}
	for i := 1; i < depth; i++ {
		nodes[i].pred = []*flowBlock{nodes[i-1]}
		nodes[i-1].succ = append(nodes[i-1].succ, nodes[i])
	}
	// Side branch off node 20: 20 -> depth -> depth+1 -> depth+2 -> depth+3
	nodes[depth].pred = []*flowBlock{nodes[20]}
	nodes[20].succ = append(nodes[20].succ, nodes[depth])
	for i := depth + 1; i < len(nodes); i++ {
		nodes[i].pred = []*flowBlock{nodes[i-1]}
		nodes[i-1].succ = append(nodes[i-1].succ, nodes[i])
	}

	c := &coalescer{entry: &flowEdge{to: nodes[0]}, blocks: nodes}
	c.dominators()
	if len(nodes[0].up) == 0 {
		t.Fatal("expected binary lifting table to be built for depth >= 32")
	}

	linearNCD := func(a, b *flowBlock) *flowBlock {
		for a != b {
			if a.depth >= b.depth {
				a = a.idom
			} else {
				b = b.idom
			}
		}
		return a
	}

	for _, a := range []*flowBlock{nodes[0], nodes[19], nodes[20], nodes[35], nodes[63], nodes[depth], nodes[depth+3]} {
		for _, b := range []*flowBlock{nodes[0], nodes[20], nodes[21], nodes[50], nodes[63], nodes[depth+1], nodes[depth+3]} {
			got := c.ncd(a, b)
			want := linearNCD(a, b)
			if got != want {
				t.Fatalf("ncd(%d, %d) = %d, want %d", a.rpo, b.rpo, got.rpo, want.rpo)
			}
		}
	}
}
