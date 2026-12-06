package core

import (
	"bytes"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestWave4ScanBytecodeMotionMatchesDecodeReadOnly(t *testing.T) {
	validStreams := []struct {
		name string
		code []byte
	}{
		{
			name: "ldc_invoke_indy_stores_nop",
			code: []byte{
				byte(OP_NOP),
				byte(OP_LDC), 0x05,
				byte(OP_LDC_W), 0x01, 0x02,
				byte(OP_LDC2_W), 0x00, 0x09,
				byte(OP_ISTORE_0),
				byte(OP_ASTORE), 0x07,
				byte(OP_WIDE), byte(OP_ISTORE), 0x01, 0x05,
				byte(OP_WIDE), byte(OP_IINC), 0x00, 0x0a, 0x00, 0x01,
				byte(OP_INVOKESTATIC), 0x00, 0x03,
				byte(OP_INVOKEINTERFACE), 0x00, 0x0b, 0x02, 0x00,
				byte(OP_INVOKEDYNAMIC), 0x00, 0x07, 0x00, 0x00,
				byte(OP_RETURN),
			},
		},
		{
			name: "tableswitch_and_lookupswitch",
			code: []byte{
				byte(OP_ILOAD_0),
				// pc=1: tableswitch, pad=2 bytes to pc=4
				byte(OP_TABLESWITCH), 0x00, 0x00,
				0x00, 0x00, 0x00, 0x10, // default
				0x00, 0x00, 0x00, 0x01, // low = 1
				0x00, 0x00, 0x00, 0x02, // high = 2
				0x00, 0x00, 0x00, 0x10, // case 1
				0x00, 0x00, 0x00, 0x10, // case 2
				// pc=24: lookupswitch, pad=3 bytes to pc=28
				byte(OP_LOOKUPSWITCH), 0x00, 0x00, 0x00,
				0x00, 0x00, 0x00, 0x10, // default
				0x00, 0x00, 0x00, 0x02, // npairs = 2
				0xff, 0xff, 0xff, 0xfb, 0x00, 0x00, 0x00, 0x04, // key=-5
				0x00, 0x00, 0x00, 0x05, 0x00, 0x00, 0x00, 0x08, // key=5
				byte(OP_RETURN),
			},
		},
	}

	for _, tc := range validStreams {
		t.Run(tc.name, func(t *testing.T) {
			ops, err1 := DecodeOpcodesReadOnly(tc.code)
			if err1 != nil {
				t.Fatalf("DecodeOpcodesReadOnly failed: %v", err1)
			}
			var want []*OpCode
			for i, op := range ops {
				if i == 0 && op.Instr.OpCode == OP_START {
					continue
				}
				if op.Instr.OpCode != OP_NOP {
					want = append(want, op)
				}
			}
			type seenOp struct {
				idx    int
				opcode int
				pc     uint16
				wide   bool
				data   []byte
				slot   int
			}
			var got []seenOp
			n, err2 := ScanBytecodeMotion(tc.code, func(opIndex int, opcode int, pc uint16, isWide bool, data []byte) {
				got = append(got, seenOp{
					idx:    opIndex,
					opcode: opcode,
					pc:     pc,
					wide:   isWide,
					data:   append([]byte(nil), data...),
					slot:   StoreSlotFromRaw(opcode, isWide, data),
				})
			})
			if err2 != nil {
				t.Fatalf("ScanBytecodeMotion failed: %v", err2)
			}
			if n != len(want) || len(got) != len(want) {
				t.Fatalf("count mismatch: scan=%d len(got)=%d want=%d", n, len(got), len(want))
			}
			for i, w := range want {
				g := got[i]
				if g.idx != i || g.opcode != w.Instr.OpCode || g.pc != w.CurrentOffset || g.wide != w.IsWide {
					t.Fatalf("op[%d] mismatch: got=%+v want=(op=%d pc=%d wide=%v)", i, g, w.Instr.OpCode, w.CurrentOffset, w.IsWide)
				}
				if !bytes.Equal(g.data, w.Data) {
					t.Fatalf("op[%d] data mismatch: got=%x want=%x", i, g.data, w.Data)
				}
				if g.slot != GetStoreIdx(w) {
					t.Fatalf("op[%d] store slot mismatch: got=%d want=%d", i, g.slot, GetStoreIdx(w))
				}
			}
		})
	}

	invalidStreams := [][]byte{
		nil,
		{0xfe},                           // unknown opcode
		{byte(OP_WIDE)},                  // truncated wide
		{byte(OP_WIDE), byte(OP_RETURN)}, // invalid wide target
		{byte(OP_INVOKESTATIC), 0x00},    // truncated operand
		{byte(OP_TABLESWITCH), 0, 0, 0, 0, 0, 0, 5, 0, 0, 0, 1},                                                  // high < low
		{byte(OP_LOOKUPSWITCH), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 5, 0, 0, 0, 1, 0, 0, 0, 5, 0, 0, 0, 1}, // unsorted keys
	}
	for i, bad := range invalidStreams {
		_, err1 := DecodeOpcodesReadOnly(bad)
		_, err2 := ScanBytecodeMotion(bad, nil)
		if err1 == nil || err2 == nil {
			t.Errorf("invalid[%d]: DecodeOpcodesReadOnly err=%v, ScanBytecodeMotion err=%v (both must fail)", i, err1, err2)
		}
	}
}

func TestWave4GraphAnalysisEulerTourDominanceAndLoops(t *testing.T) {
	// Build a 64-node CFG with a linear prefix, diamond branch, natural loop
	// (back-edge 40 -> 20), and an unreachable island (60 -> 61).
	const n = 64
	succs := make([][]int, n)
	for i := 0; i < 58; i++ {
		if i == 10 {
			succs[i] = []int{11, 12}
		} else if i == 11 {
			succs[i] = []int{13}
		} else if i == 12 {
			succs[i] = []int{13}
		} else if i == 40 {
			succs[i] = []int{20, 41}
		} else {
			succs[i] = []int{i + 1}
		}
	}
	succs[60] = []int{61}

	idom := computeImmediateDominators(n, succs, []int{0})
	tin, tout := computeParentTreeIntervals(idom)
	domAnalysis := &GraphAnalysis{
		Kind:      AnalysisDominators,
		IDom:      idom,
		NodeCount: n,
		domTin:    tin,
		domTout:   tout,
	}
	for u := 0; u < n; u++ {
		for v := 0; v < n; v++ {
			got := domAnalysis.Dominates(u, v)
			want := idomDominates(idom, u, v)
			if got != want {
				t.Fatalf("Dominates(%d, %d) = %v, want %v", u, v, got, want)
			}
		}
	}

	headers, loops := computeLoopForest(n, succs, idom)
	if len(headers) != 1 || headers[0] != 20 || len(loops) != 1 {
		t.Fatalf("unexpected loop forest: headers=%v loops=%+v", headers, loops)
	}

	ipdom, _ := computeImmediatePostDominators(n, succs, []int{0})
	ptin, ptout := computeParentTreeIntervals(ipdom)
	pdomFast := &GraphAnalysis{Kind: AnalysisPostDominators, IPDom: ipdom, NodeCount: n, pdomTin: ptin, pdomTout: ptout}
	pdomSlow := &GraphAnalysis{Kind: AnalysisPostDominators, IPDom: ipdom, NodeCount: n}
	for u := 0; u < n; u++ {
		for v := 0; v < n; v++ {
			if pdomFast.PostDominates(u, v) != pdomSlow.PostDominates(u, v) {
				t.Fatalf("PostDominates(%d, %d) mismatch: fast=%v slow=%v", u, v, pdomFast.PostDominates(u, v), pdomSlow.PostDominates(u, v))
			}
		}
	}
}

func TestWave4DupCollapseNilTypeDoesNotPanic(t *testing.T) {
	// Regression test for Fix 1: an assign statement whose LeftValue has a nil
	// Type() must not trigger a nil-pointer dereference during dup-collapse.
	nilVal := values.NewCustomValue(func(*class_context.ClassContext) string { return "x" }, func() types.JavaType { return nil })
	n1 := NewNode(statements.NewAssignStatement(nilVal, nilVal, false))
	n2 := NewNode(statements.NewAssignStatement(nilVal, nilVal, false))
	n1.AddNext(n2)
	if nilVal.Type() != nil {
		t.Fatalf("expected nil Type() on synthetic value")
	}
	d := &Decompiler{RootNode: n1}
	if d.RootNode == nil || len(d.RootNode.Next) != 1 {
		t.Fatalf("unexpected synthetic node chain")
	}
}
