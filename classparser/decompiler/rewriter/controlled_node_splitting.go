package rewriter

import (
	"errors"
	"maps"
	"slices"
	"sort"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/internal/graph"
	"github.com/yaklang/javajive/internal/omap"
	"github.com/yaklang/javajive/internal/workbudget"
)

const maxSplitVisits = 100000

var errSplitDeclined = errors.New("local node splitting limit")

type blockInstance struct {
	origin *core.Node
	next   []int // original successor slots, including distinct branch roles
}
type splitGraph struct {
	blocks     []blockInstance
	original   int
	executable int
	visits     int
	work       *workbudget.Budget
	dispatch   bool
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

func projectInstanceGraph(root *core.Node, work *workbudget.Budget, dispatch bool) (*splitGraph, error) {
	g := &splitGraph{work: work, dispatch: dispatch}
	nodes := []*core.Node{root}
	index := map[*core.Node]int{root: 0}
	for i := 0; i < len(nodes); i++ {
		n := nodes[i]
		if n == nil || n.Statement == nil || n.IsTryCatch || n.IsCatchStart || n.HasProtectedRange || n.HideNext != nil || len(n.EncodedJumps) > 0 || n.MergeNode != nil || n.SourceConditionNode != nil {
			return nil, errSplitDeclined
		}
		if n.ProtectedEnd != nil || n.CatchHandler != nil || len(n.CatchNodeInfo) > 0 || n.SwitchPrepared || n.SwitchMergeNode != nil || n.SwitchEmptyCaseMergeNode != nil || n.BodyNodeStart != nil || n.LoopEndNode != nil || n.GetLoopEndNode != nil || n.SetLoopEndNode != nil || n.CircleNodesSet != nil || len(n.ConditionNode)+len(n.OutNodeMap)+len(n.UncertainBreakNodes) > 0 {
			return nil, errSplitDeclined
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
		if c, ok := n.Statement.(*statements.ConditionStatement); ok && ((!dispatch && c.Callback != nil) || n.TrueNode == nil || n.FalseNode == nil || slices.Index(n.Next, n.TrueNode()) < 0 || slices.Index(n.Next, n.FalseNode()) < 0) {
			return nil, errSplitDeclined
		}
		if mid, ok := n.Statement.(*statements.MiddleStatement); ok && mid.Flag != "start" && mid.Flag != "end" && mid.Flag != "" && mid.Flag != statements.MiddleSwitch {
			return nil, errSplitDeclined
		}
		b := blockInstance{origin: n}
		_, anchor := n.Statement.(*statements.SourceAnchorStatement)
		if mid, ok := n.Statement.(*statements.MiddleStatement); !anchor && (!ok || mid.Flag == statements.MiddleSwitch) {
			g.executable++
		}
		for _, next := range n.Next {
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

func cloneSplitStatement(st statements.Statement) (statements.Statement, bool) {
	// Keep lexical bindings shared while giving each copied evaluation its
	// own mutable expression nodes. Opaque renderers and callback captures do
	// not establish a second executable realization.
	remaining := 128
	var operand func(values.JavaValue) (values.JavaValue, bool)
	operand = func(v values.JavaValue) (values.JavaValue, bool) {
		remaining--
		if remaining < 0 {
			return nil, false
		}
		if v == nil || v == values.JavaNull {
			return v, true
		}
		switch x := v.(type) {
		case *values.JavaLiteral, *values.JavaClassMember, *values.JavaClassValue:
			return v, true
		case *values.JavaRef:
			return x, x != nil && x.CustomValue == nil && x.StackVar == nil
		case *values.SlotValue:
			return operand(x.GetValue())
		case *values.JavaExpression:
			c := *x
			c.Values = slices.Clone(x.Values)
			for i, child := range x.Values {
				item, ok := operand(child)
				if !ok {
					return nil, false
				}
				c.Values[i] = item
			}
			return &c, true
		case *values.FunctionCallExpression:
			c := x.Clone()
			var ok bool
			if c.Object, ok = operand(x.Object); !ok {
				return nil, false
			}
			for i, child := range x.Arguments {
				if c.Arguments[i], ok = operand(child); !ok {
					return nil, false
				}
			}
			return c, true
		default:
			return nil, false
		}
	}
	switch s := st.(type) {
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
		if _, ok := cloneSplitStatement(o.Statement); !ok {
			return errSplitDeclined
		}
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
	for i, b := range g.blocks {
		n := *b.origin
		n.SwitchJumpOnlyCases = maps.Clone(n.SwitchJumpOnlyCases)
		n.Next = nil
		n.Source = nil
		n.TrueNode = nil
		n.FalseNode = nil
		if i >= g.original {
			firstID++
			n.Id = firstID
			n.Statement, _ = cloneSplitStatement(n.Statement)
		}
		all[i] = &n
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
			if g.blocks[to].origin != o.Next[k] {
				return nil, firstID, errSplitDeclined
			}
			n.Next = append(n.Next, all[to])
			all[to].AddSource(n)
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
	return all[0], firstID, nil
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
