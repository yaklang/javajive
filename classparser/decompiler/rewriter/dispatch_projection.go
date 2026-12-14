package rewriter

import (
	"fmt"
	"slices"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	coreutils "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

const maxDispatchStates = 4096
const maxDispatchEdges = core.MaxDispatchTransfers

// Evaluate a deferred predicate once at the branch. Both that branch and its
// later value consumer read the captured boolean. A shared destination needs
// short-circuit folding or normal-edge stack moves first.
type projectedPredicates map[*values.TernaryExpression]*values.JavaRef

func (p projectedPredicates) capture(c *statements.ConditionStatement) *values.JavaRef {
	use := c.DeferredTernaryUse()
	if use == nil || c.Condition == nil || p[use] != nil {
		return nil
	}
	ref := values.NewJavaRef(coreutils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaBoolean))
	ref.MarkStackMergePhi()
	p[use] = ref
	return ref
}

func (p projectedPredicates) commit() {
	for use, ref := range p {
		use.Condition = ref
	}
}

func dispatchRef(index int) *values.JavaRef {
	id := coreutils.NewRootVariableId()
	id.SetName(fmt.Sprintf("jdecState%d", index))
	return values.NewJavaRef(id, nil, types.NewJavaPrimer(types.JavaInteger))
}

func dispatchRoute(state *values.JavaRef, label string, target int, moves []statements.Statement) []statements.Statement {
	body := slices.Clone(moves)
	return append(body, statements.NewAssignStatement(state, values.NewJavaLiteral(target, state.Type()), false), statements.NewSourceTransferStatement("continue", label))
}

// A projected method is partitioned at real normal entries and handler ports.
// Straight-line instructions share a case. Each protected evaluation still
// owns an independent try and each copy schedule executes on its selected edge.
func (m *RewriteManager) lowerProjection(in *core.StructuringEvidence, constructor bool) error {
	blocks := in.Blocks
	if len(blocks) == 0 {
		return fmt.Errorf("empty dispatch projection")
	}
	if err := m.Work.CheckAlloc(int64(len(blocks)) * 96); err != nil {
		return err
	}
	var prefix []statements.Statement
	if constructor {
		found := false
		for i, b := range blocks {
			if i+1 >= len(blocks) || len(b.Edges) != 1 || b.Edges[0].Key.Kind != core.EdgeFallthrough || b.Edges[0].Key.To != blocks[i+1].PC || len(b.Edges[0].Moves) != 0 || len(in.Sites[b.PC].Effective) != 0 {
				return fmt.Errorf("unsupported constructor prefix at PC %d", b.PC)
			}
			prefix = append(prefix, b.Ops...)
			if int(b.PC) == in.DelegationPC {
				if len(b.Ops) != 1 || !isConstructorDelegationNode(core.NewNode(b.Ops[0])) {
					return fmt.Errorf("missing constructor delegation at PC %d", b.PC)
				}
				blocks = blocks[i+1:]
				found = true
				break
			}
		}
		if !found || len(blocks) == 0 {
			return fmt.Errorf("missing post-delegation suffix")
		}
	}
	declared := map[*values.JavaRef]bool{}
	for _, local := range in.ArgumentLocals {
		if !local.IsParam && !declared[local] {
			declared[local] = true
			prefix = append(prefix, &statements.AssignStatement{LeftValue: local, IsDeclare: true})
		}
	}
	prefix = append(prefix, in.EntryMoves...)
	// Leave a single-entry preamble outside the dispatcher. A backwards
	// normal transfer or an exception-table ingress prevents peeling that PC.
	incoming := map[uint16]int{}
	for _, b := range blocks {
		for _, e := range b.Edges {
			incoming[e.Key.To]++
		}
		for _, row := range in.Sites[b.PC].Effective {
			incoming[row.Handler]++
		}
	}
	for len(blocks) > 1 {
		b := blocks[0]
		if incoming[b.PC] != 0 || len(b.Edges) != 1 || b.Edges[0].Key.Kind != core.EdgeFallthrough || b.Edges[0].Key.To != blocks[1].PC || len(b.Edges[0].Moves) > 0 || len(in.Sites[b.PC].Effective) > 0 {
			break
		}
		ordinary := true
		for _, st := range b.Ops {
			switch st.(type) {
			case *statements.AssignStatement, *statements.ExpressionStatement, *statements.SynchronizedStatement, *values.JavaExpression:
			default:
				ordinary = false
			}
		}
		if !ordinary {
			break
		}
		prefix = append(prefix, b.Ops...)
		blocks = blocks[1:]
		incoming[blocks[0].PC]--
	}
	entries := map[uint16]bool{blocks[0].PC: true}
	for i, b := range blocks {
		if err := m.Work.Charge(workbudget.CounterGraphScans, int64(1+len(b.Edges)+len(in.Sites[b.PC].Effective))); err != nil {
			return err
		}
		for _, e := range b.Edges {
			if len(b.Edges) != 1 || e.Key.Kind != core.EdgeFallthrough || i+1 == len(blocks) || blocks[i+1].PC != e.Key.To || len(e.Moves) > 0 {
				entries[e.Key.To] = true
				if i+1 < len(blocks) {
					entries[blocks[i+1].PC] = true
				}
			}
		}
		if len(b.Edges) == 0 && i+1 < len(blocks) {
			entries[blocks[i+1].PC] = true
		}
		for _, r := range in.Sites[b.PC].Effective {
			entries[r.Handler] = true
		}
	}
	if len(entries) > maxDispatchStates {
		return fmt.Errorf("dispatch has %d states", len(entries))
	}
	transfers := 1
	for i, b := range blocks {
		transfers += len(in.Sites[b.PC].Effective)
		for _, edge := range b.Edges {
			if len(b.Edges) != 1 || i+1 >= len(blocks) || blocks[i+1].PC != edge.Key.To || entries[edge.Key.To] {
				transfers++
			}
		}
		if transfers > maxDispatchEdges {
			return fmt.Errorf("dispatch has %d transfers at PC %d", transfers, b.PC)
		}
	}
	if err := m.Work.CheckAlloc(int64(transfers+len(blocks)) * 256); err != nil {
		return err
	}
	if err := m.Work.Charge(workbudget.CounterGraphEdges, int64(transfers)); err != nil {
		return err
	}
	ids := map[uint16]int{}
	for _, b := range blocks {
		if entries[b.PC] {
			ids[b.PC] = len(ids)
		}
	}
	if len(ids) != len(entries) {
		return fmt.Errorf("transfer leaves dispatch suffix")
	}
	label := fmt.Sprintf("LOOP_%d", m.LabelId+1)
	state := dispatchRef(m.irreducibleDispatchCounter)
	// A handler binding is written by adapters in possibly several catches and
	// read in another state. Establish its single lexical declaration first.
	for _, b := range blocks {
		for _, local := range []*values.JavaRef{in.Bindings[b.PC], in.CatchWebRefs[b.PC]} {
			if local == nil || declared[local] || local.IsParam {
				continue
			}
			declared[local] = true
			init := defaultInitializerForType(local.Type())
			if init == nil {
				return fmt.Errorf("unrepresentable catch binding at PC %d", b.PC)
			}
			prefix = append(prefix, &statements.AssignStatement{LeftValue: local, JavaValue: init, IsFirst: true})
		}
	}
	var cases []*statements.CaseItem
	predicates := projectedPredicates{}
	for i, b := range blocks {
		if err := m.Work.Charge(workbudget.CounterGraphScans, int64(1+len(b.Edges))); err != nil {
			return err
		}
		if id, ok := ids[b.PC]; ok {
			cases = append(cases, statements.NewCaseItem(id, nil))
		}
		arm := cases[len(cases)-1]
		var body []statements.Statement
		branch := false
		for _, st := range b.Ops {
			switch s := st.(type) {
			case *statements.SourceAnchorStatement, *statements.GOTOStatement:
				continue
			case *statements.ConditionStatement:
				if s.Condition == nil || len(b.Edges) != 2 {
					return fmt.Errorf("unproved conditional at PC %d", b.PC)
				}
				paths := map[core.EdgeKind][]statements.Statement{}
				for _, e := range b.Edges {
					paths[e.Key.Kind] = dispatchRoute(state, label, ids[e.Key.To], e.Moves)
				}
				yes, no := paths[core.EdgeFallthrough], paths[core.EdgeTaken]
				if b.Negative {
					yes, no = no, yes
				}
				if yes == nil || no == nil {
					return fmt.Errorf("missing branch at PC %d", b.PC)
				}
				condition := s.Condition
				if s.Callback != nil {
					ref := predicates.capture(s)
					if ref == nil {
						return fmt.Errorf("unresolved ternary predicate at PC %d", b.PC)
					}
					body = append(body, &statements.AssignStatement{LeftValue: ref, JavaValue: condition, IsFirst: true})
					condition = ref
				}
				st = statements.NewIfStatement(condition, yes, no)
				branch = true
			case *statements.MiddleStatement:
				data, ok := s.Data.([]any)
				if s.Flag != statements.MiddleSwitch || !ok || len(data) < 2 {
					return fmt.Errorf("unsupported operation at PC %d", b.PC)
				}
				sel, ok := data[1].(values.JavaValue)
				if !ok {
					return fmt.Errorf("missing selector at PC %d", b.PC)
				}
				var items []*statements.CaseItem
				for _, e := range b.Edges {
					c := statements.NewCaseItem(int(e.Key.CaseValue), dispatchRoute(state, label, ids[e.Key.To], e.Moves))
					c.IsDefault = e.Key.Kind == core.EdgeDefault
					items = append(items, c)
				}
				st = statements.NewSwitchStatement(sel, items)
				branch = true
			}
			body = append(body, st)
		}
		site := in.Sites[b.PC]
		depth := int64(3) // loop, switch and executable statement
		if branch {
			depth++
		}
		if len(site.Effective) > 0 {
			depth++
		}
		if site.Dynamic {
			depth++
		}
		if err := m.Work.CheckDepth(workbudget.CounterASTDepth, depth); err != nil {
			return err
		}
		terminal := len(body) > 0 && isTerminalExitStatement(body[len(body)-1])
		if len(site.Effective) > 0 && len(body) > 0 {
			guarded := statements.NewTryCatchStatement(body, nil)
			guarded.PreserveExactDispatch = true
			var caught *values.JavaRef
			var tests []statements.Statement
			catchAll := false
			if site.Dynamic {
				caught = m.newCatchExceptionRef(types.NewJavaClass("java.lang.Throwable"))
			}
			for j, row := range site.Effective {
				if j < len(site.Shadowed) && site.Shadowed[j] {
					continue
				}
				typ := site.Types[j]
				ref := caught
				if ref == nil {
					ref = m.newCatchExceptionRef(typ)
				}
				var value values.JavaValue = ref
				if site.Dynamic {
					value = &values.CastExpression{Value: ref, TargetType: typ}
				}
				var binding []statements.Statement
				for _, local := range []*values.JavaRef{in.Bindings[row.Handler], in.CatchWebRefs[row.Handler]} {
					if local != nil {
						binding = append(binding, &statements.AssignStatement{LeftValue: local, JavaValue: value})
					}
				}
				route := dispatchRoute(state, label, ids[row.Handler], binding)
				if site.Dynamic {
					name, _ := types.ClassFQNOf(typ)
					if row.CatchType == 0 || name == "java.lang.Throwable" {
						tests = append(tests, route...)
						catchAll = true
						break
					}
					cond := values.NewStreamingCustomValue(func(ctx *class_context.ClassContext, out *workbudget.Writer) error {
						return out.WriteString(ref.String(ctx) + " instanceof " + typ.String(ctx))
					}, func() types.JavaType { return types.NewJavaPrimer(types.JavaBoolean) })
					cond.CapturesKnown = true
					cond.Captures = []values.JavaValue{ref}
					tests = append(tests, statements.NewIfStatement(cond, route, nil))
					continue
				}
				guarded.Exception = append(guarded.Exception, ref)
				guarded.Handlers = append(guarded.Handlers, statements.CatchHandler{EntryPC: int(row.Handler), CatchAll: row.CatchType == 0, ProtectedRanges: [][2]int{{int(row.Start), int(row.End)}}})
				guarded.CatchBodies = append(guarded.CatchBodies, route)
			}
			if site.Dynamic {
				if !catchAll {
					tests = append(tests, statements.NewThrowStatement(caught))
				}
				guarded.Exception = []*values.JavaRef{caught}
				guarded.CatchBodies = [][]statements.Statement{tests}
			}
			body = append(slices.Clone(site.Spills), guarded)
		}
		arm.Body = append(arm.Body, body...)
		if branch || terminal {
			continue
		}
		if len(b.Edges) != 1 {
			return fmt.Errorf("incomplete terminator at PC %d", b.PC)
		}
		e := b.Edges[0]
		if i+1 < len(blocks) && blocks[i+1].PC == e.Key.To && !entries[e.Key.To] {
			continue
		}
		arm.Body = append(arm.Body, dispatchRoute(state, label, ids[e.Key.To], e.Moves)...)
	}
	loop := statements.NewDoWhileStatement(values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)), []statements.Statement{statements.NewSwitchStatement(state, cases)})
	loop.Label = label
	loop.IrreducibleDispatch = true
	prefix = append(prefix, statements.NewAssignStatement(state, values.NewJavaLiteral(0, state.Type()), true), loop)
	AssertStatementsAcyclic(prefix)
	if err := m.Work.Check(); err != nil {
		return err
	}
	var tail *core.Node
	for _, st := range prefix {
		n := m.NewNode(st)
		if tail == nil {
			m.RootNode = n
		} else {
			tail.AddNext(n)
		}
		tail = n
	}
	m.LabelId++
	m.irreducibleDispatchCounter++
	predicates.commit()
	return nil
}
