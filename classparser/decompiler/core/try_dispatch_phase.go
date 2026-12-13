package core

import (
	"slices"

	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

// A normal jump may resume at the first protected instruction. A jump into
// the interior needs instruction-level dispatch because wrapping its target
// in a try node would run the preceding protected statements as well.
func (d *Decompiler) closedTryEntries(in *StructuringEvidence) (bool, error) {
	var stats ExceptionIndexStats
	sweep, err := newExceptionSweep(ExceptionTableAsRanges(d.ExceptionTable), d.Work, &stats)
	if err != nil {
		return false, err
	}
	g := d.semanticCFG
	for _, op := range g.Nodes {
		if !in.reachable[op] {
			continue
		}
		pc := op.CurrentOffset
		if err := sweep.advanceTo(pc, d.Work, &stats); err != nil {
			return false, err
		}
		for _, i := range g.incoming[op] {
			edge := g.Edges[i]
			if edge.Kind == EdgeException || edge.Kind == EdgeFallthrough || !in.reachable[edge.From] {
				continue
			}
			if err := d.Work.Charge(workbudget.CounterGraphScans, int64(len(sweep.active)+1)); err != nil {
				return false, err
			}
			for _, j := range sweep.active {
				row := sweep.table[j]
				from := edge.From.CurrentOffset
				if pc != row.StartPc && (from < row.StartPc || from >= row.EndPc) {
					return false, nil
				}
			}
		}
	}
	return true, nil
}

func (d *Decompiler) privateCatchEntry(op *OpCode) bool {
	if !isReferenceStoreOpcodeForDispatch(op) && op.Instr.OpCode != OP_POP && !d.isStackMonitorCleanupCatch(op) {
		return false
	}
	for _, i := range d.semanticCFG.incoming[op] {
		if d.semanticCFG.Edges[i].Kind != EdgeException {
			return false
		}
	}
	return true
}

// isStackMonitorCleanupCatch recognizes the catch-all monitor cleanup idiom
// `aload lock; monitorexit; athrow` where the caught Throwable stays on the
// operand stack across the lock release and is immediately rethrown.
func (d *Decompiler) isStackMonitorCleanupCatch(op *OpCode) bool {
	if op == nil || op.Instr == nil || !isReferenceLoadOpcode(op.Instr.OpCode) {
		return false
	}
	g := d.semanticCFG
	if g == nil {
		return false
	}
	// Require every exception-table row targeting this handler to be catch-all.
	sawRow := false
	for _, row := range d.ExceptionTable {
		if row != nil && row.HandlerPc == op.CurrentOffset {
			if row.CatchType != 0 {
				return false
			}
			sawRow = true
		}
	}
	if !sawRow {
		return false
	}
	singleFallthrough := func(from *OpCode) *OpCode {
		var next *OpCode
		for _, idx := range g.outgoing[from] {
			e := g.Edges[idx]
			if e.Kind == EdgeException {
				continue
			}
			if e.Kind != EdgeFallthrough || next != nil {
				return nil
			}
			next = e.To
		}
		return next
	}
	exitOp := singleFallthrough(op)
	if exitOp == nil || exitOp.Instr == nil || exitOp.Instr.OpCode != OP_MONITOREXIT || len(g.incoming[exitOp]) != 1 {
		return false
	}
	throwOp := singleFallthrough(exitOp)
	if throwOp == nil || throwOp.Instr == nil || throwOp.Instr.OpCode != OP_ATHROW || len(g.incoming[throwOp]) != 1 {
		return false
	}
	return true
}

// Seed the stack before building any handler operand, including operands
// captured by render closures. Normal predecessors assign their own stack
// word on their selected edge. Each catch adapter owns its exceptional word.
func (d *Decompiler) pushDispatchCatch(in *StructuringEvidence, op *OpCode, sim *StackSimulationImpl) {
	pc := op.CurrentOffset
	typ := in.catchTypes[pc]
	shared := false
	for _, i := range d.semanticCFG.incoming[op] {
		e := d.semanticCFG.Edges[i]
		if e.Kind != EdgeException && in.reachable[e.From] {
			shared = true
			break
		}
	}
	sim.stackEntry = NewEmptyStackEntry()
	value := values.NewCaughtExceptionValue(int(pc), typ)
	if op.Instr.OpCode == OP_POP && !shared {
		sim.Push(value)
		return
	}
	local := sim.NewVar(value)
	local.Val = nil // Each selected ingress supplies its runtime value.
	in.Bindings[pc], in.stackInputs[pc] = local, local
	web := d.ActiveSSA.CatchByHandlerPC[pc].Destination
	if web > 0 {
		if !shared && in.WebRefs[web] == nil && d.ActiveSSA.Webs[web].ParamSlot < 0 {
			in.WebRefs[web] = local
		} else if r, _ := d.perSiteWebRef(sim, web, typ); r != nil && r != local {
			in.CatchWebRefs[pc] = r
		}
	}
	d.disFoldRef = append(d.disFoldRef, local)
	sim.Push(local)
}

// A normal predecessor can bring a different reference to a handler PC.
// Determine the carrier's declaration from all reachable ingresses before
// checking the operands of any handler (including a backward transfer).
func (d *Decompiler) joinDispatchCatchInputs(in *StructuringEvidence) error {
	g := d.semanticCFG
	for _, op := range g.Nodes {
		ref := in.Bindings[op.CurrentOffset]
		if ref == nil {
			continue
		}
		if err := d.Work.Charge(workbudget.CounterGraphScans, int64(1+len(g.incoming[op]))); err != nil {
			return err
		}
		for _, i := range g.incoming[op] {
			e := g.Edges[i]
			if e.Kind == EdgeException || !in.reachable[e.From] {
				continue
			}
			top := e.From.StackEntry
			if top == nil || top.parent == nil || top.parent.parent != nil || top.value == nil {
				return ErrSSALoweringCoverage
			}
			if values.IsNullLiteral(values.UnpackSoltValue(top.value)) {
				continue
			}
			src := slotDeclType(top.value)
			if src == nil || !boundaryStackValueIsReference(top.value) {
				return ErrSSALoweringCoverage
			}
			name, _ := types.ClassFQNOf(src)
			prev, _ := types.ClassFQNOf(ref.Type())
			supers := d.FunctionContext.SiblingSuperTypes
			if !src.IsArray() && types.IsReferenceSubtypeBridged(name, prev, supers) {
				continue
			}
			lub := types.CommonSuperTypeVia(ref.Type(), src, supers)
			if lub == nil {
				lub = types.NewJavaClass("java.lang.Object")
				if !src.IsArray() && types.IsReferenceSubtypeBridged(name, "java.lang.Throwable", supers) && types.IsReferenceSubtypeBridged(prev, "java.lang.Throwable", supers) {
					lub = types.NewJavaClass("java.lang.Throwable")
				}
			}
			ref.ResetVarType(lub)
		}
	}
	return nil
}

type loweredTryDispatch struct {
	anchor *Node
	pc     int
	rows   []HandlerRange
}

func catchDispatchRow(info *CatchNode) (HandlerRange, bool) {
	if info == nil || info.OpCode == nil || info.StartIndex >= info.EndIndex {
		return HandlerRange{}, false
	}
	return HandlerRange{info.StartIndex, info.EndIndex, info.OpCode.CurrentOffset, info.ExceptionTypeIndex}, true
}

// HasPendingTryDispatch distinguishes an original exception-dispatch anchor
// from a live dispatch. Lowering moves exception edges onto explicit try nodes;
// the predecessor can still be an ordinary condition with two normal outcomes.
// Keep IsTryCatch for earlier passes that depend on the historical anchor.
func (n *Node) HasPendingTryDispatch() bool {
	if n == nil || !n.IsTryCatch {
		return false
	}
	w := n.tryDispatchLowered
	if w == nil || w.anchor != n || !n.HasOriginPC || n.OriginPC != w.pc || len(n.CatchNodeInfo) != len(w.rows) {
		return true
	}
	for i, info := range n.CatchNodeInfo {
		if row, ok := catchDispatchRow(info); !ok || row != w.rows[i] {
			return true
		}
	}
	return false
}

// Record completion only after every attached original row is represented by
// a range-matched explicit try and handler, and no handler edge remains on the
// anchor. This certifies a lowering phase, not permission to move protected
// effects: consumers must still check live regions and exception domains.
func (n *Node) recordLoweredTryDispatch(regions []*Node, table []*ExceptionTableEntry, ordered bool) {
	if n == nil {
		return
	}
	n.tryDispatchLowered = nil
	if !ordered || !n.IsTryCatch || !n.HasOriginPC || n.OriginPC < 0 || n.OriginPC > 65535 || len(n.CatchNodeInfo) == 0 || len(n.CatchNodeInfo) > 1024 || len(regions) == 0 || len(regions) > 1024 || len(table) > 65536 {
		return
	}
	w := &loweredTryDispatch{anchor: n, pc: n.OriginPC}
	original := map[HandlerRange]bool{}
	for _, row := range table {
		if row == nil {
			return
		}
		original[HandlerRange{row.StartPc, row.EndPc, row.HandlerPc, row.CatchType}] = true
	}
	work := 65536
	expected, starts := map[HandlerRange]bool{}, map[uint16]bool{}
	for _, info := range n.CatchNodeInfo {
		row, ok := catchDispatchRow(info)
		if !ok || !original[row] {
			return
		}
		w.rows = append(w.rows, row)
		expected[row], starts[row.StartPc] = true, true
		covered := false
		for _, region := range regions {
			work--
			if work < 0 || region == nil {
				return
			}
			middle, ok := region.Statement.(*statements.MiddleStatement)
			if !ok || middle.Flag != statements.MiddleTryStart || !region.HasProtectedRange || region.ProtectedStartPC >= region.ProtectedEndPC {
				return
			}
			if region.ProtectedStartPC != int(row.StartPc) || region.ProtectedEndPC != int(row.EndPc) {
				continue
			}
			body, handler := false, false
			for _, next := range region.Next {
				work--
				if work < 0 || next == nil {
					return
				}
				if !next.IsCatchStart {
					body = true
					continue
				}
				witness := next.CatchHandler
				if witness != nil && witness.EntryPC == int(row.HandlerPc) && slices.Contains(witness.ProtectedRanges, [2]int{int(row.StartPc), int(row.EndPc)}) {
					if slices.Contains(n.Next, next) {
						return
					}
					handler = true
				}
			}
			covered = covered || body && handler
		}
		if !covered {
			return
		}
	}
	for row := range original {
		if starts[row.StartPc] && !expected[row] {
			return
		}
	}
	n.tryDispatchLowered = w
}
