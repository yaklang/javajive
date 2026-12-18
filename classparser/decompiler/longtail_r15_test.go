package decompiler

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestPostOrderNodesPlacesReconvergingDAGChildrenBeforeParents(t *testing.T) {
	// Diamond DAG matching `(a ? b : c) && (d ? e : f)`:
	//   c0 -> [c1, c2]
	//   c1 -> [c3, merge]
	//   c2 -> [c3, merge]
	//   c3 -> [c4, c5]
	//   c4 -> [merge]
	//   c5 -> [merge]
	mk := func(id int) *core.Node {
		n := core.NewNode(statements.NewSourceAnchorStatement())
		n.Id = id
		return n
	}
	c0, c1, c2, c3, c4, c5, merge := mk(0), mk(1), mk(2), mk(3), mk(4), mk(5), mk(6)
	c0.AddNext(c1)
	c0.AddNext(c2)
	c1.AddNext(c3)
	c1.AddNext(merge)
	c2.AddNext(c3)
	c2.AddNext(merge)
	c3.AddNext(c4)
	c3.AddNext(c5)
	c4.AddNext(merge)
	c5.AddNext(merge)

	order := postOrderNodes(c0)
	if len(order) != 7 {
		t.Fatalf("expected 7 nodes in post-order, got %d", len(order))
	}
	pos := map[*core.Node]int{}
	for i, n := range order {
		pos[n] = i
	}
	// Every DAG child must strictly precede every DAG parent.
	edges := [][2]*core.Node{
		{c0, c1}, {c0, c2},
		{c1, c3}, {c1, merge},
		{c2, c3}, {c2, merge},
		{c3, c4}, {c3, c5},
		{c4, merge}, {c5, merge},
	}
	for _, e := range edges {
		parent, child := e[0], e[1]
		if pos[child] >= pos[parent] {
			t.Fatalf("expected child %d before parent %d in postOrderNodes, got pos[%d]=%d pos[%d]=%d",
				child.Id, parent.Id, child.Id, pos[child], parent.Id, pos[parent])
		}
	}

	// Cyclic graph must terminate cleanly and visit each node exactly once.
	h, b := mk(10), mk(11)
	h.AddNext(b)
	b.AddNext(h)
	cyc := postOrderNodes(h)
	if len(cyc) != 2 || cyc[0] != b || cyc[1] != h {
		t.Fatalf("unexpected cyclic postOrderNodes: %v", cyc)
	}
	if postOrderNodes(nil) != nil {
		t.Fatal("expected nil for nil root")
	}
}

func TestPerSiteIincDoesNotClobberPreIncrementArrayIndex(t *testing.T) {
	// Minimal irreducible loop with `iload_1; iinc 1, 1; baload` where `iinc`
	// feeds a phi move web across the loop back-edge:
	//   static int step(byte[] a, int p, int flag) {
	//     // Irreducible 2-entry loop on flag != 0 jumping into middle of loop
	//     // PC 0:  iload_2
	//     // PC 1:  ifne 11          (enter loop at second entry L2)
	//     // L1 (PC 4):
	//     // PC 4:  iload_1
	//     // PC 5:  iconst_4
	//     // PC 6:  if_icmpge 22     (exit -> return p)
	//     // L2 (PC 9):
	//     // PC 9:  aload_0
	//     // PC 10: iload_1          (push pre-increment p)
	//     // PC 11: iinc 1, 1        (increment p -> feeds L1 phi)
	//     // PC 14: baload           (must read a[pre-increment p]!)
	//     // PC 15: istore_2
	//     // PC 16: iload_2
	//     // PC 17: ifne 4           (back-edge to L1)
	//     // PC 20: iload_2
	//     // PC 21: ireturn
	//     // PC 22: iload_1
	//     // PC 23: ireturn
	//   }
	// Note: PC 1 jumps to PC 9 (L2), while PC 17 jumps to PC 4 (L1), forming a
	// genuine irreducible two-entry cycle {L1, L2} that triggers per-site
	// projection and edge-copy moves on local 1's iinc web.
	code := []byte{
		core.OP_ILOAD_2,    // 0
		core.OP_IFNE, 0, 8, // 1 -> 9
		core.OP_ILOAD_1,          // 4
		core.OP_ICONST_4,         // 5
		core.OP_IF_ICMPGE, 0, 16, // 6 -> 22
		core.OP_ALOAD_0,    // 9
		core.OP_ILOAD_1,    // 10
		core.OP_IINC, 1, 1, // 11 (len=3)
		core.OP_BALOAD,           // 14
		core.OP_ISTORE_2,         // 15
		core.OP_ILOAD_2,          // 16
		core.OP_IFNE, 0xff, 0xf3, // 17 -> 4 (4 - 17 = -13 = 0xfff3)
		core.OP_ILOAD_2, // 20
		core.OP_IRETURN, // 21
		core.OP_ILOAD_1, // 22
		core.OP_IRETURN, // 23
	}
	d := core.NewDecompiler(code, nil)
	d.SSATier = core.SSATier4AllMethods
	ft, err := types.ParseMethodDescriptor("([BII)I")
	if err != nil {
		t.Fatalf("ParseMethodDescriptor: %v", err)
	}
	d.FunctionType = ft.FunctionType()
	d.FunctionContext.ClassName = "pkg.IrreduciblePostInc"
	d.FunctionContext.FunctionName = "step"
	d.FunctionContext.CurrentMethodDesc = "([BII)I"
	d.FunctionContext.IsStatic = true
	d.FunctionContext.FunctionType = d.FunctionType

	if err := d.ParseSourceCode(); err != nil {
		t.Fatalf("ParseSourceCode failed: %v", err)
	}
	retry, err := d.PreparePerSiteStructuringAttempt()
	if err != nil {
		t.Fatalf("PreparePerSiteStructuringAttempt failed: %v", err)
	}
	sts, err := ParseBytesCode(retry)
	if err != nil {
		t.Fatalf("ParseBytesCode(per-site) failed: %v", err)
	}
	if retry.ActiveSSA == nil {
		t.Fatal("expected ActiveSSA to be populated")
	}
	if web := retry.ActiveSSA.ResultWebByPC[11]; web != 0 {
		t.Fatalf("OP_IINC at pc 11 must not populate ResultWebByPC, got web %d", web)
	}
	if web := retry.ActiveSSA.StoreWebByPC[11]; web == 0 {
		t.Fatal("expected OP_IINC at pc 11 to populate StoreWebByPC")
	}

	var sb strings.Builder
	for _, st := range sts {
		sb.WriteString(st.String(retry.FunctionContext))
		sb.WriteByte('\n')
	}
	rendered := sb.String()
	if !strings.Contains(rendered, "jdecState0") {
		t.Fatalf("expected PerSite dispatcher output, got:\n%s", rendered)
	}
	// Locate the baload index variable and verify it is NOT overwritten after `++`
	// before the array load.
	lines := strings.Split(rendered, "\n")
	var baloadIdx string
	var incLine, baloadLine int = -1, -1
	for i, ln := range lines {
		trim := strings.TrimSpace(ln)
		if strings.Contains(trim, "++") && incLine < 0 {
			incLine = i
		}
		if strings.Contains(trim, "[") && strings.Contains(trim, "]") && !strings.Contains(trim, "byte[]") {
			baloadLine = i
			l := strings.Index(trim, "[")
			r := strings.Index(trim, "]")
			if l >= 0 && r > l {
				baloadIdx = trim[l+1 : r]
			}
		}
	}
	if baloadIdx == "" {
		t.Fatalf("did not find byte array load in rendered output:\n%s", rendered)
	}
	if incLine >= 0 && baloadLine > incLine {
		for i := incLine + 1; i < baloadLine; i++ {
			trim := strings.TrimSpace(lines[i])
			if strings.HasPrefix(trim, baloadIdx+" =") || strings.Contains(trim, " "+baloadIdx+" =") {
				t.Fatalf("pre-increment array index %q was overwritten after increment before baload:\n%s", baloadIdx, rendered)
			}
		}
	}
}
