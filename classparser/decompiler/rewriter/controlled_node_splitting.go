package rewriter

import (
	"errors"
	"maps"
	"slices"
	"sort"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	coreutils "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/internal/graph"
	"github.com/yaklang/javajive/internal/omap"
	"github.com/yaklang/javajive/internal/workbudget"
)

const maxSplitVisits = 100000

var errSplitDeclined = errors.New("local node splitting limit")

type blockInstance struct {
	origin        *core.Node
	entry         *core.Node // original entry when a private protected region was contracted
	copyStatement statements.Statement
	predicate     *statements.AssignStatement
	next          []int // original successor slots, including distinct branch roles
}
type splitGraph struct {
	blocks          []blockInstance
	original        int
	executable      int
	visits          int
	work            *workbudget.Budget
	dispatch        bool
	catchParameters RewriteManager
	predicates      projectedPredicates
}

func (g *splitGraph) scan(n int) error {
	if err := g.work.Charge(workbudget.CounterGraphScans, int64(n)); err != nil {
		return err
	}
	g.visits += n
	if !g.dispatch && g.visits > maxSplitVisits {
		return errSplitDeclined
	}
	return nil
}

func projectSplitGraph(root *core.Node, work *workbudget.Budget) (*splitGraph, error) {
	return projectInstanceGraph(root, work, false)
}

func projectDispatchGraph(root *core.Node, work *workbudget.Budget) (*splitGraph, error) {
	return projectInstanceGraph(root, work, true)
}

// Contract only a complete private diamond. The exclusive bytecode boundary
// and every handler must lead to the same continuation. A branch into an arm
// or an unabsorbed handler remains the responsibility of per-site lowering.
func (g *splitGraph) closedTryBlock(entry *core.Node) (*core.Node, error) {
	marker, ok := entry.Statement.(*statements.MiddleStatement)
	if !ok || marker.Flag != statements.MiddleTryStart || !entry.HasProtectedRange || entry.SharedProtectedHandler || len(entry.Next) < 2 {
		return nil, errSplitDeclined
	}
	exit := entry.ProtectedEnd
	if exit != nil {
		if _, jump := exit.Statement.(*statements.GOTOStatement); jump && len(exit.Next) == 1 {
			exit = exit.Next[0]
		}
	}
	if exit == nil || exit == entry {
		return nil, errSplitDeclined
	}
	if err := g.work.Charge(workbudget.CounterNodeCopies, int64(len(entry.Next)+1)); err != nil {
		return nil, err
	}
	region := statements.NewTryCatchStatement(nil, nil)
	region.PreserveExactDispatch = true
	seen := map[*core.Node]bool{entry: true}
	bodies := 0
	for _, arm := range entry.Next {
		if arm == nil {
			return nil, errSplitDeclined
		}
		handler := arm.IsCatchStart
		var body []statements.Statement
		prev := entry
		for n := arm; n != exit; n = n.Next[0] {
			if err := g.scan(1); err != nil {
				return nil, err
			}
			if n == nil || seen[n] || len(n.Source) != 1 || n.Source[0] != prev || len(n.Next) != 1 ||
				n.HasPendingTryDispatch() || !n.IsTryCatch && len(n.CatchNodeInfo) != 0 || n.HasProtectedRange || n.HideNext != nil || len(n.EncodedJumps) != 0 ||
				n.IsCatchStart && n != arm || n.CatchHandler != nil && !(n == arm && handler) {
				return nil, errSplitDeclined
			}
			switch n.Statement.(type) {
			case *statements.AssignStatement, *statements.ExpressionStatement, *values.JavaExpression:
			default:
				return nil, errSplitDeclined
			}
			inside := n.HasOriginPC && n.OriginPC >= entry.ProtectedStartPC && n.OriginPC < entry.ProtectedEndPC
			if !n.HasOriginPC || inside == handler {
				return nil, errSplitDeclined
			}
			seen[n], prev = true, n
			body = append(body, n.Statement)
		}
		if !handler {
			bodies++
			region.TryBody = body
			continue
		}
		if arm.CatchHandler == nil || arm.CatchHandler.CatchAll || arm.OriginPC != arm.CatchHandler.EntryPC ||
			!slices.Equal(arm.CatchHandler.ProtectedRanges, [][2]int{{entry.ProtectedStartPC, entry.ProtectedEndPC}}) || len(body) == 0 {
			return nil, errSplitDeclined
		}
		var caught values.JavaValue
		switch first := body[0].(type) {
		case *statements.AssignStatement:
			if _, ok := first.LeftValue.(*values.JavaRef); !ok {
				return nil, errSplitDeclined
			}
			caught = first.JavaValue
		case *statements.ExpressionStatement:
			caught = first.Expression
		}
		placeholder, _ := values.UnpackSoltValue(caught).(*values.CustomValue)
		if pc, ok := placeholder.SourceCaughtExceptionEntry(); !ok || pc != arm.OriginPC {
			return nil, errSplitDeclined
		}
		param := g.catchParameters.newCatchExceptionRef(placeholder.Type())
		rest := body[1:]
		if store, ok := body[0].(*statements.AssignStatement); ok {
			// The slot can also be read after the join. Keep its original
			// definition distinct from the lexically scoped catch parameter.
			copy := *store
			copy.JavaValue = param
			body[0], rest = &copy, body
		}
		region.Exception = append(region.Exception, param)
		region.CatchBodies = append(region.CatchBodies, rest)
		region.Handlers = append(region.Handlers, *arm.CatchHandler)
	}
	if bodies != 1 || len(region.TryBody) == 0 {
		return nil, errSplitDeclined
	}
	block := core.NewNode(region)
	block.Id, block.OriginPC, block.HasOriginPC = entry.Id, entry.ProtectedStartPC, true
	block.Next = []*core.Node{exit}
	return block, nil
}

func projectInstanceGraph(root *core.Node, work *workbudget.Budget, dispatch bool) (*splitGraph, error) {
	g := &splitGraph{work: work, dispatch: dispatch, predicates: projectedPredicates{}}
	nodes := []*core.Node{root}
	index := map[*core.Node]int{root: 0}
	for i := 0; i < len(nodes); i++ {
		n := nodes[i]
		if n == nil || n.Statement == nil || n.HasPendingTryDispatch() || n.IsCatchStart || n.HideNext != nil || len(n.EncodedJumps) > 0 || n.MergeNode != nil {
			return nil, errSplitDeclined
		}
		if n.CatchHandler != nil || !n.IsTryCatch && len(n.CatchNodeInfo) > 0 || n.SwitchPrepared || n.SwitchMergeNode != nil || n.SwitchEmptyCaseMergeNode != nil || n.BodyNodeStart != nil || n.LoopEndNode != nil || n.GetLoopEndNode != nil || n.SetLoopEndNode != nil || n.CircleNodesSet != nil || len(n.ConditionNode)+len(n.OutNodeMap)+len(n.UncertainBreakNodes) > 0 {
			return nil, errSplitDeclined
		}
		if n.HasProtectedRange || n.ProtectedEnd != nil {
			var err error
			n, err = g.closedTryBlock(n)
			if err != nil {
				return nil, err
			}
		}
		roles := len(n.Next)
		if n.SwitchCases != nil {
			roles = max(roles, n.SwitchCases.Len()+1)
		}
		if err := g.scan(1 + roles); err != nil {
			return nil, err
		}
		if err := work.CheckAlloc(int64(len(nodes))*256 + int64(len(n.Next))*8); err != nil {
			return nil, err
		}
		if err := work.Charge(workbudget.CounterGraphEdges, int64(roles)); err != nil {
			return nil, err
		}
		if mid, ok := n.Statement.(*statements.MiddleStatement); ok && mid.Flag != "start" && mid.Flag != "end" && mid.Flag != "" && mid.Flag != statements.MiddleSwitch {
			return nil, errSplitDeclined
		}
		b := blockInstance{origin: n, entry: nodes[i]}
		switch n.Statement.(type) {
		case *statements.TryCatchStatement, *statements.SynchronizedStatement:
			if len(n.Next) > 1 {
				return nil, errSplitDeclined
			}
		}
		if c, ok := n.Statement.(*statements.ConditionStatement); ok {
			if c.Callback != nil && (!dispatch || c.DeferredTernaryUse() != nil) {
				ref := g.predicates.capture(c)
				if ref == nil {
					return nil, errSplitDeclined
				}
				b.predicate = &statements.AssignStatement{LeftValue: ref, JavaValue: c.Condition, IsFirst: true}
				node := *n
				node.Statement = &statements.ConditionStatement{Condition: ref, Neg: c.Neg}
				if len(n.Next) == 1 || len(n.Next) == 2 && n.Next[0] == n.Next[1] {
					// Both routes already reach the value consumer. Only the
					// evaluation at the original predicate PC remains.
					node.Statement, b.predicate = b.predicate, nil
					node.TrueNode, node.FalseNode, node.JmpNode = nil, nil, nil
					node.Next = n.Next[:1]
				}
				b.origin = &node
			}
			if _, branch := b.origin.Statement.(*statements.ConditionStatement); branch && (c.Condition == nil || n.TrueNode == nil || n.FalseNode == nil || slices.Index(n.Next, n.TrueNode()) < 0 || slices.Index(n.Next, n.FalseNode()) < 0) {
				return nil, errSplitDeclined
			}
		}
		_, anchor := n.Statement.(*statements.SourceAnchorStatement)
		if mid, ok := n.Statement.(*statements.MiddleStatement); !anchor && (!ok || mid.Flag == statements.MiddleSwitch) {
			g.executable++
		}
		for _, next := range b.origin.Next {
			id, ok := index[next]
			if !ok {
				id = len(nodes)
				index[next] = id
				nodes = append(nodes, next)
			}
			b.next = append(b.next, id)
		}
		g.blocks = append(g.blocks, b)
	}
	g.original = len(nodes)
	for _, b := range g.blocks {
		if source := b.entry.SourceConditionNode; source != nil {
			_, reachable := index[source]
			c, ok := source.Statement.(*statements.ConditionStatement)
			if !reachable || !ok || g.predicates[c.DeferredTernaryUse()] == nil {
				return nil, errSplitDeclined
			}
		}
	}
	return g, nil
}

type reducedGraph struct {
	owner      []int
	groups     [][]int
	pred, succ [][]int
}

// Recompute the quotient after a split. T1 drops internal edges only from R.
// T2 retains the entire executable subgraph in the predecessor's group.
func (g *splitGraph) reduce() (*reducedGraph, error) {
	n := len(g.blocks)
	if err := g.work.CheckAlloc(int64(n) * 160); err != nil {
		return nil, err
	}
	r := &reducedGraph{owner: make([]int, n), groups: make([][]int, n)}
	for i := range g.blocks {
		r.owner[i] = i
		r.groups[i] = []int{i}
	}
	for {
		r.succ = make([][]int, n)
		r.pred = make([][]int, n)
		seen := map[[2]int]bool{}
		for i, b := range g.blocks {
			if err := g.scan(1 + len(b.next)); err != nil {
				return nil, err
			}
			from := r.owner[i]
			for _, target := range b.next {
				to := r.owner[target]
				key := [2]int{from, to}
				if from == to || seen[key] {
					continue
				}
				seen[key] = true
				r.succ[from] = append(r.succ[from], to)
				r.pred[to] = append(r.pred[to], from)
			}
		}
		merge := -1
		for i := 1; i < n; i++ {
			if len(r.pred[i]) == 1 {
				merge = i
				break
			}
		}
		if merge < 0 {
			return r, nil
		}
		if err := g.scan(n + len(r.groups[merge])); err != nil {
			return nil, err
		}
		if err := g.work.Charge(workbudget.CounterSetElementWork, int64(len(r.groups[merge]))); err != nil {
			return nil, err
		}
		parent := r.pred[merge][0]
		for _, i := range r.groups[merge] {
			r.owner[i] = parent
		}
		r.groups[parent] = append(r.groups[parent], r.groups[merge]...)
		r.groups[merge] = nil
	}
}

// Iterate in reverse postorder. Account for predecessor scans and every
// parent-chain intersection so even slow-converging limit graphs can decline.
func (g *splitGraph) dominators(r *reducedGraph) ([]int, error) {
	n := len(r.groups)
	rank := make([]int, n)
	dom := make([]int, n)
	for i := range dom {
		dom[i] = -1
	}
	type frame struct{ node, next int }
	seen := make([]bool, n)
	seen[0] = true
	stack := []frame{{node: 0}}
	var post []int
	for len(stack) > 0 {
		if err := g.scan(1); err != nil {
			return nil, err
		}
		f := &stack[len(stack)-1]
		if f.next == len(r.succ[f.node]) {
			rank[f.node] = len(post)
			post = append(post, f.node)
			stack = stack[:len(stack)-1]
			continue
		}
		v := r.succ[f.node][f.next]
		f.next++
		if !seen[v] {
			seen[v] = true
			stack = append(stack, frame{node: v})
		}
	}
	dom[0] = 0
	for changed := true; changed; {
		changed = false
		for j := len(post) - 2; j >= 0; j-- {
			v := post[j]
			if err := g.scan(1 + len(r.pred[v])); err != nil {
				return nil, err
			}
			parent := -1
			for _, p := range r.pred[v] {
				if dom[p] < 0 {
					continue
				}
				if parent < 0 {
					parent = p
					continue
				}
				for p != parent {
					if err := g.scan(1); err != nil {
						return nil, err
					}
					if rank[p] < rank[parent] {
						p = dom[p]
					} else {
						parent = dom[parent]
					}
				}
			}
			if dom[v] != parent {
				dom[v] = parent
				changed = true
			}
		}
	}
	return dom, nil
}

func (g *splitGraph) candidate(r *reducedGraph) (int, error) {
	dom, err := g.dominators(r)
	if err != nil {
		return -1, err
	}
	// Analyze visits adjacency during indexing, reachability, Tarjan, and
	// extraction of the component boundaries.
	incidences := len(r.succ)
	for _, edges := range r.succ {
		incidences += len(edges)
	}
	if err := g.scan(4 * incidences); err != nil {
		return -1, err
	}
	full := graph.AnalyzeAdjacency(r.succ, []int{0})
	component := make([]int, len(dom))
	for i, c := range full.SCCs {
		for _, v := range c.Nodes {
			component[v] = i
		}
	}
	children := make([]int, len(dom))
	for i, p := range dom {
		if i != p && p >= 0 {
			children[p]++
		}
	}
	var sets [][]int
	for d, count := range children {
		if count < 2 {
			continue
		}
		ids := make([]int, 0, len(dom))
		for i, members := range r.groups {
			if i != d && len(members) > 0 {
				ids = append(ids, i)
			}
		}
		if err := g.scan(len(g.blocks) + 4*incidences); err != nil {
			return -1, err
		}
		analysis := graph.Analyze(ids, ids, func(i int) []int { return r.succ[i] })
		for _, c := range analysis.CyclicSCCs {
			var set []int
			for _, v := range c.Nodes {
				if dom[v] == d {
					set = append(set, v)
				}
			}
			if len(set) >= 2 {
				sets = append(sets, set)
			}
		}
	}
	best, cost, bestPC := -1, 0, 0
	for _, set := range sets {
		for _, n := range set {
			exclude := false
			for _, other := range sets {
				if err := g.scan(1); err != nil {
					return -1, err
				}
				if component[n] != component[other[0]] {
					continue
				}
				for d := dom[other[0]]; d >= 0 && d != dom[d]; d = dom[d] {
					if err := g.scan(1); err != nil {
						return -1, err
					}
					if n == d {
						exclude = true
						break
					}
				}
				if exclude {
					break
				}
			}
			if exclude {
				continue
			}
			pc := g.blocks[n].origin.OriginPC
			for _, i := range r.groups[n] {
				pc = min(pc, g.blocks[i].origin.OriginPC)
			}
			q := len(r.groups[n]) * (len(r.pred[n]) - 1)
			if best < 0 || q < cost || q == cost && (pc < bestPC || pc == bestPC && n < best) {
				best, cost, bestPC = n, q, pc
			}
		}
	}
	return best, nil
}

func cloneSplitStatement(st statements.Statement, work *workbudget.Budget) (statements.Statement, bool) {
	// Keep lexical bindings shared while giving each copied evaluation its
	// own mutable expression nodes. Opaque renderers and callback captures do
	// not establish a second executable realization.
	remaining := 128
	catchRefs := map[*values.JavaRef]*values.JavaRef{}
	take := func() bool {
		remaining--
		return remaining >= 0 && work.Charge(workbudget.CounterNodeCopies, 1) == nil
	}
	var cloneOperand func(values.JavaValue, int) (values.JavaValue, bool)
	cloneOperand = func(v values.JavaValue, depth int) (values.JavaValue, bool) {
		if !take() || work.CheckDepth(workbudget.CounterASTDepth, int64(depth)) != nil {
			return nil, false
		}
		if v == nil || v == values.JavaNull {
			return v, true
		}
		switch x := v.(type) {
		case *values.JavaLiteral, *values.JavaClassMember, *values.JavaClassValue:
			return v, true
		case *values.JavaRef:
			if r := catchRefs[x]; r != nil {
				return r, true
			}
			return x, x != nil && x.CustomValue == nil && x.StackVar == nil
		case *values.SlotValue:
			return cloneOperand(x.GetValue(), depth+1)
		case *values.RefMember:
			c := *x
			var ok bool
			c.Object, ok = cloneOperand(x.Object, depth+1)
			return &c, ok
		case *values.CastExpression:
			c := *x
			var ok bool
			c.Value, ok = cloneOperand(x.Value, depth+1)
			return &c, ok
		case *values.JavaExpression:
			if len(x.Values) > remaining {
				return nil, false
			}
			c := *x
			c.Values = slices.Clone(x.Values)
			for i, child := range x.Values {
				item, ok := cloneOperand(child, depth+1)
				if !ok {
					return nil, false
				}
				c.Values[i] = item
			}
			return &c, true
		case *values.FunctionCallExpression:
			if len(x.Arguments) > remaining {
				return nil, false
			}
			c := x.Clone()
			var ok bool
			if c.Object, ok = cloneOperand(x.Object, depth+1); !ok {
				return nil, false
			}
			for i, child := range x.Arguments {
				if c.Arguments[i], ok = cloneOperand(child, depth+1); !ok {
					return nil, false
				}
			}
			return c, true
		default:
			return nil, false
		}
	}
	var statement func(statements.Statement, int) (statements.Statement, bool)
	body := func(src []statements.Statement, depth int) ([]statements.Statement, bool) {
		if len(src) > remaining {
			return nil, false
		}
		dst := slices.Clone(src)
		for i, child := range src {
			var ok bool
			if dst[i], ok = statement(child, depth); !ok {
				return nil, false
			}
		}
		return dst, true
	}
	statement = func(st statements.Statement, depth int) (statements.Statement, bool) {
		if !take() || work.CheckDepth(workbudget.CounterASTDepth, int64(depth)) != nil {
			return nil, false
		}
		operand := func(v values.JavaValue) (values.JavaValue, bool) { return cloneOperand(v, depth+1) }
		switch s := st.(type) {
		case *statements.TryCatchStatement:
			if len(s.Exception) == 0 || len(s.CatchBodies) != len(s.Exception) || len(s.Exception)+len(s.EntryInitializers) > remaining || len(s.Handlers) > len(s.Exception) {
				return nil, false
			}
			c := *s
			c.EntryInitializers = slices.Clone(s.EntryInitializers)
			for i, init := range s.EntryInitializers {
				if init == nil {
					return nil, false
				}
				copy, ok := statement(init, depth+1)
				if !ok {
					return nil, false
				}
				c.EntryInitializers[i] = copy.(*statements.AssignStatement)
			}
			var ok bool
			if c.TryBody, ok = body(s.TryBody, depth+1); !ok {
				return nil, false
			}
			c.Exception = slices.Clone(s.Exception)
			c.Handlers = slices.Clone(s.Handlers)
			c.CatchBodies = slices.Clone(s.CatchBodies)
			for i, r := range s.Exception {
				if r == nil || r.Type() == nil || !take() || catchRefs[r] != nil {
					return nil, false
				}
				c.Exception[i] = values.NewJavaRef(coreutils.NewRootVariableId(), nil, r.Type())
				catchRefs[r] = c.Exception[i]
				c.CatchBodies[i], ok = body(s.CatchBodies[i], depth+1)
				delete(catchRefs, r)
				if !ok {
					return nil, false
				}
				if i < len(c.Handlers) {
					count := len(c.Handlers[i].ProtectedRanges)
					if count > remaining || work.Charge(workbudget.CounterNodeCopies, int64(count)) != nil {
						return nil, false
					}
					remaining -= count
					c.Handlers[i].ProtectedRanges = slices.Clone(c.Handlers[i].ProtectedRanges)
				}
			}
			return &c, true
		case *statements.SynchronizedStatement:
			c := *s
			var ok bool
			if c.Argument, ok = operand(s.Argument); !ok {
				return nil, false
			}
			c.Body, ok = body(s.Body, depth+1)
			return &c, ok
		case *statements.IfStatement:
			c := *s
			var ok bool
			if c.Condition, ok = operand(s.Condition); !ok {
				return nil, false
			}
			if c.IfBody, ok = body(s.IfBody, depth+1); !ok {
				return nil, false
			}
			c.ElseBody, ok = body(s.ElseBody, depth+1)
			return &c, ok
		case *statements.ReturnStatement:
			c := *s
			var ok bool
			c.JavaValue, ok = operand(s.JavaValue)
			return &c, ok
		case *statements.CustomStatement:
			if value, known := s.SourceThrowOperand(); known {
				c := *s
				var ok bool
				c.ThrownValue, ok = operand(value)
				return &c, ok
			}
			return nil, false
		case *statements.ConditionStatement:
			if s.Callback != nil {
				return nil, false
			}
			c := *s
			var ok bool
			c.Condition, ok = operand(s.Condition)
			return &c, ok
		case *statements.AssignStatement:
			c := *s
			if c.ArrayMember != nil {
				return nil, false
			}
			var ok bool
			if c.LeftValue, ok = operand(s.LeftValue); !ok {
				return nil, false
			}
			c.JavaValue, ok = operand(s.JavaValue)
			return &c, ok
		case *statements.ExpressionStatement:
			c := *s
			var ok bool
			c.Expression, ok = operand(s.Expression)
			return &c, ok
		case *values.JavaExpression:
			v, ok := operand(s)
			if !ok {
				return nil, false
			}
			return v.(*values.JavaExpression), true
		case *statements.MiddleStatement:
			if s.Flag != statements.MiddleSwitch {
				return nil, false
			}
			c := *s
			data, ok := s.Data.([]any)
			if !ok || len(data) < 2 {
				return nil, false
			}
			v, ok := data[1].(values.JavaValue)
			if !ok {
				return nil, false
			}
			sel, ok := operand(v)
			if !ok {
				return nil, false
			}
			data = slices.Clone(data)
			data[1] = sel
			c.Data = data
			return &c, true
		default:
			return nil, false
		}
	}
	return statement(st, 1)
}

func (g *splitGraph) split(r *reducedGraph, n int) error {
	group := r.groups[n]
	pred := slices.Clone(r.pred[n])
	sort.Ints(pred)
	extra := len(group) * (len(pred) - 1)
	if len(g.blocks)-g.original+extra > min(256, g.executable/2) {
		return errSplitDeclined
	}
	counts := map[*core.Node]int{}
	for _, b := range g.blocks {
		counts[b.origin]++
	}
	for _, i := range group {
		o := g.blocks[i].origin
		counts[o] += len(pred) - 1
		if counts[o] > 4 {
			return errSplitDeclined
		}
	}
	if err := g.work.CheckAlloc(int64(len(g.blocks)+extra) * 256); err != nil {
		return err
	}
	if err := g.work.Charge(workbudget.CounterNodeCopies, int64(extra)); err != nil {
		return err
	}
	for _, p := range pred[1:] {
		offset := map[int]int{}
		for j, i := range group {
			offset[i] = len(g.blocks) + j
		}
		for _, i := range group {
			b := g.blocks[i]
			var ok bool
			b.copyStatement, ok = cloneSplitStatement(b.origin.Statement, g.work)
			if ok && b.predicate != nil {
				var capture statements.Statement
				capture, ok = cloneSplitStatement(b.predicate, g.work)
				if ok {
					b.predicate = capture.(*statements.AssignStatement)
				}
			}
			if !ok {
				if err := g.work.Check(); err != nil {
					return err
				}
				return errSplitDeclined
			}
			if err := g.scan(len(b.next) + 1); err != nil {
				return err
			}
			if err := g.work.Charge(workbudget.CounterGraphEdges, int64(len(b.next))); err != nil {
				return err
			}
			b.next = slices.Clone(b.next)
			for k, t := range b.next {
				if other, ok := offset[t]; ok {
					b.next[k] = other
				}
			}
			g.blocks = append(g.blocks, b)
		}
		for _, i := range r.groups[p] {
			if err := g.scan(1 + len(g.blocks[i].next)); err != nil {
				return err
			}
			for j, t := range g.blocks[i].next {
				if copy, ok := offset[t]; ok {
					g.blocks[i].next[j] = copy
				}
			}
		}
	}
	return nil
}

// Realize onto detached nodes. Index-based branch accessors follow subsequent
// edge replacements, and each case label retains its original successor slot.
func (g *splitGraph) realize(firstID int) (*core.Node, int, error) {
	if err := g.work.CheckAlloc(int64(len(g.blocks)) * 512); err != nil {
		return nil, firstID, err
	}
	if err := g.work.Charge(workbudget.CounterNodeCopies, int64(g.original)); err != nil {
		return nil, firstID, err
	}
	all := make([]*core.Node, len(g.blocks))
	entries := make([]*core.Node, len(g.blocks))
	for i, b := range g.blocks {
		n := *b.origin
		// Only certified historical anchors reach this point. Their detached
		// instances have normal edges and carry no live exception dispatch.
		n.IsTryCatch, n.CatchNodeInfo = false, nil
		n.SourceConditionNode = nil
		n.SwitchJumpOnlyCases = maps.Clone(n.SwitchJumpOnlyCases)
		n.Next = nil
		n.Source = nil
		n.TrueNode = nil
		n.FalseNode = nil
		if i >= g.original {
			firstID++
			n.Id = firstID
			n.Statement = b.copyStatement
		}
		all[i] = &n
		entries[i] = &n
		if b.predicate != nil {
			if err := g.work.Charge(workbudget.CounterNodeCopies, 1); err != nil {
				return nil, firstID, err
			}
			firstID++
			head := core.NewNode(b.predicate)
			head.Id, head.OriginPC, head.HasOriginPC = firstID, n.OriginPC, n.HasOriginPC
			head.AddNext(&n)
			entries[i] = head
		}
	}
	for i, b := range g.blocks {
		n, o := all[i], b.origin
		if err := g.scan(1 + len(b.next)); err != nil {
			return nil, firstID, err
		}
		if err := g.work.Charge(workbudget.CounterGraphEdges, int64(len(b.next))); err != nil {
			return nil, firstID, err
		}
		for k, to := range b.next {
			if g.blocks[to].entry != o.Next[k] {
				return nil, firstID, errSplitDeclined
			}
			n.Next = append(n.Next, entries[to])
			entries[to].AddSource(n)
		}
		target := func(old *core.Node) *core.Node {
			j := slices.Index(o.Next, old)
			if j < 0 {
				return nil
			}
			return n.Next[j]
		}
		n.JmpNode = target(o.JmpNode)
		if o.TrueNode != nil && o.FalseNode != nil {
			ti, fi := slices.Index(o.Next, o.TrueNode()), slices.Index(o.Next, o.FalseNode())
			if ti < 0 || fi < 0 {
				return nil, firstID, errSplitDeclined
			}
			n.TrueNode = func() *core.Node {
				if ti >= len(n.Next) {
					return nil
				}
				return n.Next[ti]
			}
			n.FalseNode = func() *core.Node {
				if fi >= len(n.Next) {
					return nil
				}
				return n.Next[fi]
			}
		}
		if o.SwitchCases != nil {
			n.SwitchCases = omap.NewEmptyOrderedMap[int, *core.Node]()
			valid := true
			o.SwitchCases.ForEach(func(k int, to *core.Node) bool {
				v := target(to)
				if v == nil {
					valid = false
					return false
				}
				n.SwitchCases.Set(k, v)
				return true
			})
			n.SwitchDefault = target(o.SwitchDefault)
			if !valid || n.SwitchDefault == nil {
				return nil, firstID, errSplitDeclined
			}
		}
	}
	return entries[0], firstID, nil
}

func (m *RewriteManager) ControlledNodeSplitting() (bool, error) {
	g, err := projectSplitGraph(m.RootNode, m.Work)
	if err != nil {
		if errors.Is(err, errSplitDeclined) {
			return false, nil
		}
		return false, err
	}
	for step := 0; ; step++ {
		var r *reducedGraph
		r, err = g.reduce()
		if err != nil {
			break
		}
		if len(r.groups[0]) == len(g.blocks) {
			if step == 0 {
				return false, nil
			}
			maxID := m.currentNodeId
			for _, b := range g.blocks {
				maxID = max(maxID, b.origin.Id)
			}
			var root *core.Node
			root, maxID, err = g.realize(maxID)
			if err != nil {
				break
			}
			if err = g.scan(len(g.blocks)*4 + 1); err != nil {
				break
			}
			if err = m.Work.CheckAlloc(int64(len(g.blocks)) * 128); err != nil {
				return false, err
			}
			if !isReducibleCFG(root, GenerateDominatorTree(root)) {
				return false, nil
			}
			if err := m.Work.Check(); err != nil {
				return false, err
			}
			m.RootNode, m.currentNodeId = root, maxID
			g.predicates.commit()
			m.splitNormalGraph = true
			m.refreshDominatorsShared()
			return true, nil
		}
		if step == 32 {
			return false, nil
		}
		var n int
		n, err = g.candidate(r)
		if err != nil {
			break
		}
		if n < 0 {
			return false, nil
		}
		if err = g.split(r, n); err != nil {
			break
		}
	}
	if errors.Is(err, errSplitDeclined) {
		return false, nil
	}
	return false, err
}
