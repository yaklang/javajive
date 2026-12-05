package rewriter

import (
	"slices"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
)

// Edge states have two bit vectors. The first marks locals unassigned on some
// path and the second marks locals assigned on some path. A zero bit in the
// respective vector proves DA or DU. nil denotes an unreachable edge.
type assignmentBits []uint64

func (s assignmentBits) has(i int) bool {
	return s != nil && s[i/64]&(uint64(1)<<uint(i%64)) != 0
}

func (f *assignmentFlow) store(s assignmentBits, i int) assignmentBits {
	if s == nil {
		return nil
	}
	mask := uint64(1) << uint(i%64)
	assigned := len(s)/2 + i/64
	if s[assigned]&mask != 0 {
		f.reassigned[i/64] |= mask
	}
	if f.writes != nil {
		f.writes[i/64] |= mask
	}
	if !s.has(i) && s[assigned]&mask != 0 {
		return s
	}
	out := slices.Clone(s)
	out[i/64] &^= mask
	out[assigned] |= mask
	return out
}

func joinAssignmentPaths(a, b assignmentBits) assignmentBits {
	if a == nil {
		return b
	}
	if b == nil || len(a) > 0 && &a[0] == &b[0] {
		return a
	}
	for i := range a {
		if b[i]&^a[i] != 0 {
			out := slices.Clone(a)
			for j := i; j < len(out); j++ {
				out[j] |= b[j]
			}
			return out
		}
	}
	return a
}

type assignmentFlow struct {
	index                          map[*utils.VariableId]int
	catchStores                    map[*values.JavaRef]int
	opaque                         map[opaqueLeaf][]int
	shared                         map[values.JavaValue]*valueFlowMemo
	all, reads, reassigned, writes assignmentBits
	dispatchReads                  map[*statements.DoWhileStatement]assignmentBits
	breaks, continues              map[string]assignmentBits
	steps                          int
}

type opaqueLeaf interface {
	String(*class_context.ClassContext) string
}

// Single-identity queries use the same transfer rules as joint declaration
// placement. Resolve an opaque leaf on demand when there was no lexical scan.
func mayReadBeforeStore(body []statements.Statement, id *utils.VariableId, catches map[*values.JavaRef]bool) bool {
	if id == nil {
		return false
	}
	f := &assignmentFlow{index: map[*utils.VariableId]int{id: 0}, all: assignmentBits{1, 0}, catchStores: map[*values.JavaRef]int{}, opaque: map[opaqueLeaf][]int{}}
	for ref, stores := range catches {
		if stores {
			f.catchStores[ref] = 0
		}
	}
	return f.analyze(body).has(0)
}

func (f *assignmentFlow) opaqueIndices(leaf opaqueLeaf) []int {
	indices, known := f.opaque[leaf]
	if !known {
		for id, i := range f.index {
			if opaqueReferencesIdentity(leaf.String, id) {
				indices = append(indices, i)
			}
		}
		f.opaque[leaf] = indices
	}
	return indices
}

// A value DAG can repeat an entire expression on both sides of an operator.
// For the same immutable input, its reads and writes have already been
// reported to these scopes. Cache only nodes actually shared in the tree.
type valueFlowMemo struct {
	input, reads, writes *uint64
	whenTrue, whenFalse  assignmentBits
	active               bool
}

func newAssignmentFlow(locals []*localDeclaration) *assignmentFlow {
	f := &assignmentFlow{index: map[*utils.VariableId]int{}, catchStores: map[*values.JavaRef]int{}, opaque: map[opaqueLeaf][]int{}}
	f.all = make(assignmentBits, 2*((len(locals)+63)/64))
	for i, local := range locals {
		f.index[local.ref.Id] = i
		f.all[i/64] |= uint64(1) << uint(i%64)
	}
	return f
}

func (f *assignmentFlow) analyze(body []statements.Statement) assignmentBits {
	f.reads = make(assignmentBits, len(f.all)/2)
	f.reassigned = make(assignmentBits, len(f.all)/2)
	f.dispatchReads = make(map[*statements.DoWhileStatement]assignmentBits)
	f.breaks, f.continues = map[string]assignmentBits{}, map[string]assignmentBits{}
	f.steps = 0
	f.list(body, f.all)
	return f.reads
}

func (f *assignmentFlow) list(body []statements.Statement, in assignmentBits) assignmentBits {
	for _, st := range body {
		if in == nil {
			break
		}
		in = f.statement(st, in)
	}
	return in
}

func (f *assignmentFlow) read(i int, in assignmentBits) {
	if in.has(i) {
		f.reads[i/64] |= uint64(1) << uint(i%64)
	}
}

func (f *assignmentFlow) step() bool {
	const limit = 65_536
	f.steps++
	if f.steps == limit+1 {
		copy(f.reads, f.all)
		copy(f.reassigned, f.all)
	}
	return f.steps <= limit
}

func (f *assignmentFlow) value(v values.JavaValue, in assignmentBits) assignmentBits {
	t, e := f.condition(v, in)
	return joinAssignmentPaths(t, e)
}

// The simple assignment target is only written. Updates and compound
// assignments also read that target before evaluating the remaining operands.
func localWriteOperands(v values.JavaValue) (*values.JavaRef, []values.JavaValue) {
	var target values.JavaValue
	var operands []values.JavaValue
	switch x := v.(type) {
	case *values.AssignmentExpression:
		if x == nil {
			return nil, nil
		}
		target, operands = x.Target, []values.JavaValue{x.Value}
	case *values.JavaExpression:
		if x == nil || len(x.Values) == 0 || !isLocalWriteOperator(x.Op) {
			return nil, nil
		}
		target, operands = x.Values[0], x.Values
		if x.Op == "=" {
			operands = operands[1:]
		}
	default:
		return nil, nil
	}
	ref, _ := values.UnpackSoltValue(target).(*values.JavaRef)
	return ref, operands
}

// Preserve the separate true and false edges through slots, negation,
// short-circuit operators and conditional expressions.
func (f *assignmentFlow) condition(v values.JavaValue, in assignmentBits) (assignmentBits, assignmentBits) {
	if v == nil || in == nil || !f.step() {
		return in, in
	}
	memo, shared := f.shared[v]
	if !shared {
		return f.evaluate(v, in)
	}
	if memo == nil {
		memo = &valueFlowMemo{}
		f.shared[v] = memo
	}
	if memo.active {
		copy(f.reads, f.all)
		copy(f.reassigned, f.all)
		return in, in
	}
	var writes *uint64
	if len(f.writes) != 0 {
		writes = &f.writes[0]
	}
	if memo.input == &in[0] && memo.reads == &f.reads[0] && memo.writes == writes {
		return memo.whenTrue, memo.whenFalse
	}
	memo.input, memo.reads, memo.writes, memo.active = &in[0], &f.reads[0], writes, true
	memo.whenTrue, memo.whenFalse = f.evaluate(v, in)
	memo.active = false
	return memo.whenTrue, memo.whenFalse
}

func (f *assignmentFlow) evaluate(v values.JavaValue, in assignmentBits) (assignmentBits, assignmentBits) {
	if ref, operands := localWriteOperands(v); ref != nil {
		for _, operand := range operands {
			in = f.value(operand, in)
		}
		if i, ok := f.index[ref.Id]; ok {
			in = f.store(in, i)
		}
		return in, in
	}
	switch x := v.(type) {
	case *values.SlotValue:
		if x != nil {
			return f.condition(x.GetValue(), in)
		}
	case *values.JavaRef:
		if x != nil {
			if i, ok := f.index[x.Id]; ok {
				f.read(i, in)
			}
		}
	case *values.JavaLiteral:
		if x != nil {
			if b, ok := x.Data.(bool); ok {
				if b {
					return in, nil
				}
				return nil, in
			}
		}
	case *values.JavaExpression:
		if x != nil {
			op := strings.TrimSpace(x.Op)
			if op == "!" && len(x.Values) == 1 {
				t, e := f.condition(x.Values[0], in)
				return e, t
			}
			if len(x.Values) == 2 && (op == "&&" || op == "||") {
				t, e := f.condition(x.Values[0], in)
				if op == "&&" {
					rt, re := f.condition(x.Values[1], t)
					return rt, joinAssignmentPaths(e, re)
				}
				rt, re := f.condition(x.Values[1], e)
				return joinAssignmentPaths(t, rt), re
			}
		}
	case *values.TernaryExpression:
		if x != nil {
			t, e := f.condition(x.Condition, in)
			tt, te := f.condition(x.TrueValue, t)
			et, ee := f.condition(x.FalseValue, e)
			return joinAssignmentPaths(tt, et), joinAssignmentPaths(te, ee)
		}
	}
	children, known := values.Children(v)
	if cv, ok := v.(*values.CustomValue); ok && cv != nil && cv.CapturesKnown {
		children, known = cv.Captures, true
	}
	if !known {
		for _, i := range f.opaqueIndices(v) {
			f.read(i, in)
		}
	}
	for _, child := range children {
		in = f.value(child, in)
	}
	return in, in
}

func takeAssignmentPaths(targets map[string]assignmentBits, label string) assignmentBits {
	state := targets[label]
	delete(targets, label)
	return state
}

// Catch entry may observe a prefix of the try. A later loop exit may observe
// an earlier iteration. Both add possible writes without proving assignment.
func addPossibleWrites(in, writes assignmentBits) assignmentBits {
	if in == nil || len(writes) == 0 {
		return in
	}
	out := slices.Clone(in)
	for i, word := range writes {
		out[len(out)/2+i] |= word
	}
	return out
}

func (f *assignmentFlow) finishWrites(outer assignmentBits) {
	for i := range outer {
		outer[i] |= f.writes[i]
	}
	f.writes = outer
}

func (f *assignmentFlow) loop(label string, body []statements.Statement, cond values.JavaValue, update statements.Statement, post bool, in assignmentBits) assignmentBits {
	outerBreaks, outerContinues := f.breaks, f.continues
	f.breaks, f.continues = map[string]assignmentBits{}, map[string]assignmentBits{}
	outerWrites := f.writes
	f.writes = make(assignmentBits, len(f.all)/2)
	var exit assignmentBits
	if !post && cond != nil {
		in, exit = f.condition(cond, in)
	}
	end := f.list(body, in)
	end = joinAssignmentPaths(end, takeAssignmentPaths(f.continues, ""))
	if label != "" {
		end = joinAssignmentPaths(end, takeAssignmentPaths(f.continues, label))
	}
	end = f.statement(update, end)
	// A store can only shrink the possibly-unassigned set. The first visit
	// to a pre-test covers later reads. A post-test sees its body first.
	if post {
		var afterFalse assignmentBits
		end, afterFalse = f.condition(cond, end)
		exit = joinAssignmentPaths(exit, afterFalse)
	}
	exit = joinAssignmentPaths(exit, takeAssignmentPaths(f.breaks, ""))
	if label != "" {
		exit = joinAssignmentPaths(exit, takeAssignmentPaths(f.breaks, label))
	}
	var back assignmentBits
	if end != nil {
		back = end[len(end)/2:]
		for i, w := range f.writes {
			f.reassigned[i] |= w & back[i]
		}
		exit = addPossibleWrites(exit, back)
	}
	// Transfers to an enclosing label can also leave on a later iteration.
	for label, state := range f.breaks {
		outerBreaks[label] = joinAssignmentPaths(outerBreaks[label], addPossibleWrites(state, back))
	}
	for label, state := range f.continues {
		outerContinues[label] = joinAssignmentPaths(outerContinues[label], addPossibleWrites(state, back))
	}
	f.breaks, f.continues = outerBreaks, outerContinues
	f.finishWrites(outerWrites)
	return exit
}

func (f *assignmentFlow) statement(st statements.Statement, in assignmentBits) assignmentBits {
	if st == nil || in == nil || !f.step() {
		return in
	}
	if as, _ := unwrapAssignStatement(st); as != nil {
		if ref, ok := values.UnpackSoltValue(as.LeftValue).(*values.JavaRef); ok && ref != nil && as.ArrayMember == nil {
			in = f.value(as.JavaValue, in)
			if i, ok := f.index[ref.Id]; ok && as.JavaValue != nil {
				in = f.store(in, i)
			}
			return in
		}
		return f.value(as.JavaValue, f.value(as.ArrayMember, f.value(as.LeftValue, in)))
	}
	switch s := st.(type) {
	case *statements.IfStatement:
		t, e := f.condition(s.Condition, in)
		return joinAssignmentPaths(f.list(s.IfBody, t), f.list(s.ElseBody, e))
	case *statements.SourceAssertionStatement:
		if cond, call, _, known := s.SourceAssertionProtocol(); known {
			pass, fail := f.condition(cond, in)
			for _, arg := range call.Arguments {
				fail = f.value(arg, fail)
			}
			// With assertions disabled neither condition nor message runs.
			return joinAssignmentPaths(in, pass)
		}
	case *statements.SwitchStatement:
		in = f.value(s.Value, in)
		outer := takeAssignmentPaths(f.breaks, "")
		var fall assignmentBits
		hasDefault := false
		for _, arm := range s.Cases {
			if arm != nil {
				hasDefault = hasDefault || arm.IsDefault
				fall = f.list(arm.Body, joinAssignmentPaths(in, fall))
			}
		}
		if !hasDefault {
			fall = joinAssignmentPaths(fall, in)
		}
		fall = joinAssignmentPaths(fall, takeAssignmentPaths(f.breaks, ""))
		if s.Label != "" {
			fall = joinAssignmentPaths(fall, takeAssignmentPaths(f.breaks, s.Label))
		}
		f.breaks[""] = outer
		return fall
	case *statements.TryCatchStatement:
		outerWrites := f.writes
		f.writes = make(assignmentBits, len(f.all)/2)
		out := f.list(s.TryBody, in)
		handlerEntry := addPossibleWrites(in, f.writes)
		f.finishWrites(outerWrites)
		// An exception can precede any store in the try. Catch-all cleanup
		// is represented by a catch body at this stage of structuring.
		for i, body := range s.CatchBodies {
			entry := handlerEntry
			if i < len(s.Exception) && s.Exception[i] != nil {
				if n, ok := f.catchStores[s.Exception[i]]; ok {
					entry = f.store(entry, n)
				}
				if n, ok := f.index[s.Exception[i].Id]; ok {
					entry = f.store(entry, n)
				}
			}
			out = joinAssignmentPaths(out, f.list(body, entry))
		}
		return out
	case *statements.LabeledBlockStatement:
		out := f.list(s.Body, in)
		if s.Label != "" {
			out = joinAssignmentPaths(out, takeAssignmentPaths(f.breaks, s.Label))
		}
		return out
	case *statements.SynchronizedStatement:
		return f.list(s.Body, f.value(s.Argument, in))
	case *statements.WhileStatement:
		return f.loop("", s.Body, s.ConditionValue, nil, false, in)
	case *statements.DoWhileStatement:
		if s.IrreducibleDispatch {
			// Locals whose first lexical occurrence is inside this dispatcher
			// enter it unassigned. Record their reads during the ordinary walk.
			outer := f.reads
			f.reads = make(assignmentBits, len(outer))
			out := f.loop(s.Label, s.Body, s.ConditionValue, nil, true, in)
			f.dispatchReads[s] = joinAssignmentPaths(f.dispatchReads[s], f.reads)
			f.reads = joinAssignmentPaths(outer, f.reads)
			return out
		}
		return f.loop(s.Label, s.Body, s.ConditionValue, nil, true, in)
	case *statements.ForStatement:
		var cond values.JavaValue
		if s.Condition != nil {
			cond = s.Condition.Condition
		}
		return f.loop("", s.SubStatements, cond, s.EndExp, false, f.statement(s.InitVar, in))
	case *statements.ReturnStatement:
		f.value(s.JavaValue, in)
		return nil
	case *statements.CustomStatement:
		if kind, label, ok := s.SourceTransferProtocol(); ok {
			targets := f.breaks
			if kind == "continue" {
				targets = f.continues
			}
			targets[label] = joinAssignmentPaths(targets[label], in)
			return nil
		}
		if _, sealed := s.SourceThrowOperand(); !sealed && s.StringFunc != nil {
			for _, i := range f.opaqueIndices(s) {
				f.read(i, in)
			}
		}
		if s.ThrownValue != nil {
			f.value(s.ThrownValue, in)
			return nil
		}
	}
	for _, v := range statementHeadValues(st) {
		in = f.value(v, in)
	}
	return in
}
