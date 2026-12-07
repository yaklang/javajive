package core

import (
	"fmt"
	"strings"
	"testing"
)

func TestLongtailWave2GraphAndOriginHelpers(t *testing.T) {
	t.Run("origin_key_lex_matches_string", func(t *testing.T) {
		origins := []ActiveSSAOrigin{
			{Kind: SSAOriginTop, PC: 0, Slot: 0, Aux: 0},
			{Kind: SSAOriginParam, PC: 0, Slot: 0, Aux: 0},
			{Kind: SSAOriginParam, PC: 0, Slot: 2, Aux: 0},
			{Kind: SSAOriginParam, PC: 0, Slot: 10, Aux: 0},
			{Kind: SSAOriginInstr, PC: 9, Slot: -1, Aux: 12},
			{Kind: SSAOriginInstr, PC: 10, Slot: 0, Aux: 2},
			{Kind: SSAOriginConst, PC: 9, Slot: 0, Aux: -5},
			{Kind: SSAOriginPhi, PC: 100, Slot: 9, Aux: 10},
			{Kind: SSAOriginPhi, PC: 20, Slot: 10, Aux: 9},
		}
		for _, a := range origins {
			want := fmt.Sprintf("%d:%d:%d:%d", a.Kind, a.PC, a.Slot, a.Aux)
			if got := a.Key(); got != want {
				t.Fatalf("Key() = %q, want %q", got, want)
			}
			for _, b := range origins {
				gotCmp := CompareOriginKeyLex(a, b)
				wantCmp := strings.Compare(a.Key(), b.Key())
				if (gotCmp < 0) != (wantCmp < 0) || (gotCmp > 0) != (wantCmp > 0) {
					t.Fatalf("CompareOriginKeyLex(%+v, %+v) = %d, want sign %d", a, b, gotCmp, wantCmp)
				}
			}
		}
	})

	t.Run("walk_graph_inline_and_map_promoted", func(t *testing.T) {
		type box struct {
			id   int
			next []*box
		}
		// 24-node cyclic graph exceeds both the inline [8] visited array and [16] stack buffer.
		nodes := make([]*box, 24)
		for i := range nodes {
			nodes[i] = &box{id: i}
		}
		for i := 0; i < len(nodes)-1; i++ {
			nodes[i].next = append(nodes[i].next, nodes[i+1])
			if i%4 == 0 {
				nodes[i].next = append(nodes[i].next, nodes[0]) // back-edge cycle
			}
		}
		var order []int
		err := WalkGraph(nodes[0], func(n *box) ([]*box, error) {
			order = append(order, n.id)
			return n.next, nil
		})
		if err != nil {
			t.Fatalf("WalkGraph failed: %v", err)
		}
		if len(order) != len(nodes) {
			t.Fatalf("visited %d nodes, want %d", len(order), len(nodes))
		}
	})

	t.Run("semantic_cfg_lazy_adjacency_and_reducible", func(t *testing.T) {
		ops := make([]*OpCode, 14)
		for i := range ops {
			ops[i] = &OpCode{Instr: &Instruction{OpCode: OP_NOP}, Id: i + 1, CurrentOffset: uint16(i)}
		}
		g := &SemanticCFG{
			Nodes:    ops,
			incoming: make(map[*OpCode][]int, len(ops)),
			outgoing: make(map[*OpCode][]int, len(ops)),
			order:    make(map[*OpCode]int, len(ops)),
		}
		for i, op := range ops {
			g.order[op] = i
		}
		// Add >8 successors (with duplicates) out of node 0 to exercise both linear and map-promoted dedup.
		for i := 1; i < len(ops); i++ {
			for _, cv := range []int32{int32(i), int32(i + 100)} {
				idx := len(g.Edges)
				g.Edges = append(g.Edges, SemanticEdge{From: ops[0], To: ops[i], Kind: EdgeCase, CaseValue: cv})
				g.outgoing[ops[0]] = append(g.outgoing[ops[0]], idx)
				g.incoming[ops[i]] = append(g.incoming[ops[i]], idx)
			}
		}
		g.initAdjacency()
		if got := len(g.successors[0][0]); got != len(ops)-1 {
			t.Fatalf("deduped normal successors = %d, want %d", got, len(ops)-1)
		}
		if err := g.validateNormalRegions(); err != nil {
			t.Fatalf("reducible fanout rejected: %v", err)
		}
	})

	t.Run("decode_opcodes_slab_chunks", func(t *testing.T) {
		// 80 NOPs + RETURN exceeds initial slabHint (81/3+2 = 29) and triggers overflow chunk allocation.
		code := make([]byte, 81)
		code[80] = byte(OP_RETURN)
		ops, offMap, nextID, err := decodeOpcodes(code, true)
		if err != nil {
			t.Fatalf("decodeOpcodes failed: %v", err)
		}
		if len(ops) != 82 || nextID != 82 || len(offMap) != 81 {
			t.Fatalf("unexpected decoded counts: ops=%d nextID=%d offMap=%d", len(ops), nextID, len(offMap))
		}
		if ops[81].Instr.OpCode != OP_RETURN || ops[81].CurrentOffset != 80 || offMap[80] != 81 {
			t.Fatalf("unexpected final opcode: %+v map=%d", ops[81], offMap[80])
		}
	})
}
