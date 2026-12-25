package rewriter

import (
	"errors"
	"fmt"
	"sort"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	coreutils "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	utils2 "github.com/yaklang/javajive/classparser/decompiler/utils"
	"github.com/yaklang/javajive/internal/graph"
	"github.com/yaklang/javajive/internal/workbudget"
)

type irreducibleDispatchRegion struct {
	component graph.SCC[*core.Node]
	exits     []*core.Node
}

func (m *RewriteManager) reserveDispatch(nodes []*core.Node, adapters, exits int) error {
	states := len(nodes) + adapters + exits
	transfers := adapters + exits
	for _, n := range nodes {
		roles := len(n.Next)
		if n.SwitchCases != nil {
			roles = max(roles, n.SwitchCases.Len()+1)
		}
		transfers += roles
	}
	if m.dispatchStates+states > maxDispatchStates || m.dispatchTransfers+transfers > maxDispatchEdges {
		return fmt.Errorf("dispatch bounds at PC %d: %d states, %d transfers", nodes[0].OriginPC, m.dispatchStates+states, m.dispatchTransfers+transfers)
	}
	if err := m.Work.CheckAlloc(int64(states+transfers) * 192); err != nil {
		return err
	}
	if err := m.Work.Charge(workbudget.CounterGraphEdges, int64(transfers)); err != nil {
		return err
	}
	if err := m.Work.CheckDepth(workbudget.CounterASTDepth, 4); err != nil {
		return err
	}
	m.dispatchStates += states
	m.dispatchTransfers += transfers
	return nil
}

// ForwardRegionStructuringError reports that linear forward-region closing
// could not structure a reducible CFG without per-site dispatch.
type ForwardRegionStructuringError struct {
	Reason string
}

func (e *ForwardRegionStructuringError) Error() string { return e.Reason }

// StatementCFGDispatchError reports that the statement CFG became irreducible
// despite lacking a bytecode-level semantic irreducibility witness.
type StatementCFGDispatchError struct {
	Reason string
}

func (e *StatementCFGDispatchError) Error() string { return e.Reason }

// StructureControlFlow publishes a complete private plan. The parser adopts
// the same root before any subsequent expression or callback traversal.
func (m *RewriteManager) StructureControlFlow(input *core.StructuringEvidence, constructor bool) error {
	if err := m.Work.Check(); err != nil {
		return err
	}
	if input == nil {
		if m.LowerIrreducibleDispatch(false, constructor) {
			return nil
		}
		return &StatementCFGDispatchError{Reason: m.IrreducibleDispatchError()}
	}
	plan := *NewRootStatementManager(m.RootNode)
	plan.Work, plan.currentNodeId, plan.LabelId = m.Work, m.currentNodeId, m.LabelId
	plan.originalHandlers, plan.originalHandlersKnown = m.originalHandlers, m.originalHandlersKnown
	plan.Aggressive = m.Aggressive
	var predicates projectedPredicates
	if input.PerSite {
		if err := plan.lowerProjection(input, constructor); err != nil {
			return err
		}
	} else {
		plan.refreshDominatorsShared()
		if isReducibleCFG(plan.RootNode, plan.DominatorMap) {
			return nil
		}
		if constructor {
			region, ok := plan.nextIrreducibleDispatchRegion()
			anchor, valid := plan.postDelegationConstructorAnchor(region)
			if !ok || !valid || !anchor.HasOriginPC || anchor.OriginPC != input.DelegationPC {
				return errors.New("missing post-delegation dominance proof")
			}
		}
		split, err := plan.ControlledNodeSplitting()
		if err != nil {
			return err
		}
		if !split {
			// The executable projection for dispatch has its own state bound.
			g, err := projectDispatchGraph(plan.RootNode, plan.Work)
			if err != nil {
				return err
			}
			for _, b := range g.blocks {
				plan.currentNodeId = max(plan.currentNodeId, b.origin.Id)
			}
			root, id, err := g.realize(plan.currentNodeId)
			if err != nil {
				return err
			}
			plan.RootNode, plan.currentNodeId = root, id
			originalPlan := plan
			if !plan.lowerDispatchRegions(true, constructor) {
				if err := plan.Work.Check(); err != nil {
					return err
				}
				plan = originalPlan
				root, id, err = g.realize(plan.currentNodeId)
				if err != nil {
					return err
				}
				plan.RootNode, plan.currentNodeId = root, id
				plan.dominance = nil
				plan.refreshDominatorsShared()
				if err := plan.lowerDispatchSuffix(constructor); err != nil {
					return err
				}
			}
			predicates = g.predicates
		}
	}
	if err := m.Work.Check(); err != nil {
		return err
	}
	predicates.commit()
	*m = plan
	return nil
}

// LowerIrreducibleDispatch converts supported normal-flow irreducible kernels
// before ordinary if/loop/switch structuring consumes their edge identity.
func (m *RewriteManager) LowerIrreducibleDispatch(admitted, constructor bool) bool {
	if m == nil || m.RootNode == nil {
		return true
	}
	m.refreshDominatorsShared()
	if isReducibleCFG(m.RootNode, m.DominatorMap) {
		return true
	}
	if !admitted {
		m.irreducibleDispatchError = "statement CFG lacks semantic irreducibility witness"
		return false
	}
	g, err := projectDispatchGraph(m.RootNode, m.Work)
	if err != nil {
		m.irreducibleDispatchError = err.Error()
		return false
	}
	id := m.currentNodeId
	for _, b := range g.blocks {
		id = max(id, b.origin.Id)
	}
	root, id, err := g.realize(id)
	if err != nil {
		m.irreducibleDispatchError = err.Error()
		return false
	}
	plan := *m
	plan.RootNode, plan.currentNodeId = root, id
	plan.dominance = nil
	if !plan.lowerDispatchRegions(admitted, constructor) {
		m.irreducibleDispatchError = plan.irreducibleDispatchError
		return false
	}
	if err := m.Work.Check(); err != nil {
		m.irreducibleDispatchError = err.Error()
		return false
	}
	g.predicates.commit()
	*m = plan
	return true
}

func (m *RewriteManager) lowerDispatchRegions(admitted, constructor bool) bool {
	if m == nil || m.RootNode == nil {
		return true
	}
	m.refreshDominatorsShared()
	if isReducibleCFG(m.RootNode, m.DominatorMap) {
		return true
	}
	if !admitted {
		m.irreducibleDispatchError = "statement CFG lacks semantic irreducibility witness"
		return false
	}

	maxRewrites := len(reachableGraphNodes(m.RootNode))
	for rewrites := 0; rewrites < maxRewrites; rewrites++ {
		region, found := m.nextIrreducibleDispatchRegion()
		if !found {
			m.refreshDominatorsShared()
			if isReducibleCFG(m.RootNode, m.DominatorMap) {
				return true
			}
			if m.irreducibleDispatchError == "" {
				m.irreducibleDispatchError = "no residual multi-entry SCC"
			}
			return false
		}
		var anchorAfter *core.Node
		if constructor {
			anchor, ok := m.postDelegationConstructorAnchor(region)
			if !ok {
				m.irreducibleDispatchError = "constructor state dispatch is unsupported"
				return false
			}
			anchorAfter = anchor
		}
		if !m.lowerIrreducibleRegionWithAnchor(region, anchorAfter) {
			if m.irreducibleDispatchError == "" {
				m.irreducibleDispatchError = "residual region rejected by dispatcher"
			}
			return false
		}
	}
	m.irreducibleDispatchError = "dispatcher rewrite limit exceeded"
	return false
}

// postDelegationConstructorAnchor returns the constructor's unique `this(...)` / `super(...)`
// delegation statement node if and only if it is acyclic and strictly dominates the entire
// irreducible region (all members and entry edges). Returns (nil, false) otherwise so
// constructors with irreducibility before/around delegation remain cleanly rejected.
func (m *RewriteManager) postDelegationConstructorAnchor(region irreducibleDispatchRegion) (*core.Node, bool) {
	if m == nil || m.RootNode == nil {
		return nil, false
	}
	members := make(map[*core.Node]bool, len(region.component.Nodes))
	for _, n := range region.component.Nodes {
		members[n] = true
	}
	var delegation *core.Node
	count := 0
	for _, node := range reachableGraphNodes(m.RootNode) {
		if isConstructorDelegationNode(node) {
			count++
			delegation = node
		}
	}
	if count != 1 || delegation == nil || members[delegation] || len(delegation.Next) != 1 {
		return nil, false
	}
	m.refreshDominatorsShared()
	for _, n := range region.component.Nodes {
		if n == delegation || !m.Dominates(delegation, n) {
			return nil, false
		}
	}
	for _, edge := range region.component.EntryEdges {
		if members[edge.From] || !members[edge.To] {
			continue
		}
		if !m.Dominates(delegation, edge.From) || edge.To == delegation || !m.Dominates(delegation, edge.To) {
			return nil, false
		}
	}
	return delegation, true
}

func isConstructorDelegationNode(node *core.Node) bool {
	if node == nil {
		return false
	}
	expr, ok := node.Statement.(*statements.ExpressionStatement)
	if !ok || expr == nil {
		return false
	}
	call, ok := core.UnpackSoltValue(expr.Expression).(*values.FunctionCallExpression)
	if !ok || call == nil || !call.IsSpecialInvoke || call.FunctionName != "<init>" {
		return false
	}
	ref, ok := core.UnpackSoltValue(call.Object).(*values.JavaRef)
	return ok && ref != nil && (ref.IsThis || ref.IsThisAlias)
}

func reachableGraphNodes(root *core.Node) []*core.Node {
	nodes := []*core.Node{}
	_ = core.WalkGraph(root, func(node *core.Node) ([]*core.Node, error) {
		nodes = append(nodes, node)
		return node.Next, nil
	})
	return nodes
}

func (m *RewriteManager) nextIrreducibleDispatchRegion() (irreducibleDispatchRegion, bool) {
	nodes := reachableGraphNodes(m.RootNode)
	if m.Work != nil {
		if m.Work.Charge(workbudget.CounterGraphScans, int64(len(nodes)+1)) != nil {
			return irreducibleDispatchRegion{}, false
		}
	}
	m.refreshDominatorsShared()
	domIndex := utils2.NewDominateIndex(m.DominatorMap)
	forward := func(node *core.Node) []*core.Node {
		out := make([]*core.Node, 0, len(node.Next))
		for _, next := range node.Next {
			if m.Work != nil && m.Work.Charge(workbudget.CounterGraphScans, 1) != nil {
				return nil
			}
			if !domIndex.IsDominate(next, node) {
				out = append(out, next)
			}
		}
		return out
	}
	fullAnalysis := graph.Analyze(nodes, []*core.Node{m.RootNode}, func(node *core.Node) []*core.Node { return node.Next })
	analysis := graph.Analyze(nodes, []*core.Node{m.RootNode}, forward)
	if m.Work != nil && m.Work.Err() != nil {
		return irreducibleDispatchRegion{}, false
	}
	regions := make([]irreducibleDispatchRegion, 0, len(analysis.CyclicSCCs))
	selected := map[*core.Node]bool{}
	for _, component := range analysis.CyclicSCCs {
		if len(component.EntryTargets) < 2 {
			continue
		}
		for _, full := range fullAnalysis.CyclicSCCs {
			fullSet := make(map[*core.Node]bool, len(full.Nodes))
			for _, node := range full.Nodes {
				fullSet[node] = true
			}
			contains := true
			for _, node := range component.Nodes {
				contains = contains && fullSet[node]
			}
			if contains {
				component = full
				break
			}
		}
		if len(component.Nodes) == 0 || selected[component.Nodes[0]] {
			continue
		}
		selected[component.Nodes[0]] = true
		componentSet := make(map[*core.Node]bool, len(component.Nodes))
		for _, node := range component.Nodes {
			componentSet[node] = true
		}
		exitSeen := map[*core.Node]bool{}
		exits := []*core.Node{}
		for _, node := range component.Nodes {
			for _, next := range node.Next {
				if !componentSet[next] && !exitSeen[next] {
					exitSeen[next] = true
					exits = append(exits, next)
				}
			}
		}
		sort.SliceStable(exits, func(i, j int) bool { return exits[i].Id < exits[j].Id })
		regions = append(regions, irreducibleDispatchRegion{component: component, exits: exits})
	}
	if len(regions) == 0 {
		return irreducibleDispatchRegion{}, false
	}
	sort.SliceStable(regions, func(i, j int) bool {
		return regions[i].component.Nodes[0].Id > regions[j].component.Nodes[0].Id
	})
	return regions[0], true
}

// skipGuardTarget keeps the entry switch's own paths on the gate so the gate
// remains an immediate dominator child of the switch. Other pre-loop exit
// predecessors enter the loop directly; the in-loop guard skips it.
func skipGuardTarget(source, gate, loop *core.Node) *core.Node {
	if gate != nil && source != nil && (source.SwitchCases != nil || source.SwitchDefault != nil) {
		return gate
	}
	return loop
}

// dominatesAllEntryTargets reports whether source lies on every path to every
// region entry. Such a node can serve as the loop's ordinary guard; any other
// pre-loop exit predecessor needs the explicit skip flag.
func dominatesAllEntryTargets(source *core.Node, entries []*core.Node, root *core.Node) bool {
	if source == nil || root == nil || len(entries) == 0 {
		return false
	}
	index := utils2.NewDominateIndex(GenerateDominatorTree(root))
	for _, entry := range entries {
		if !index.IsDominate(source, entry) {
			return false
		}
	}
	return true
}

func (m *RewriteManager) lowerIrreducibleRegion(region irreducibleDispatchRegion) bool {
	return m.lowerIrreducibleRegionWithAnchor(region, nil)
}

// Absorb branching or shared continuations once when no single lexical
// continuation owns all exit ports. A constructor keeps its dominating prefix.
func (m *RewriteManager) lowerDispatchSuffix(constructor bool) error {
	start := m.RootNode
	var anchor *core.Node
	if constructor {
		region, ok := m.nextIrreducibleDispatchRegion()
		if !ok {
			return errors.New("missing constructor region")
		}
		anchor, ok = m.postDelegationConstructorAnchor(region)
		if !ok {
			return errors.New("missing post-delegation suffix")
		}
		start = anchor.Next[0]
	}
	nodes := reachableGraphNodes(start)
	if err := m.reserveDispatch(nodes, 1, 0); err != nil {
		return err
	}
	members := map[*core.Node]bool{}
	ids := map[*core.Node]int{}
	for _, n := range nodes {
		if IsEndNode(n) {
			continue
		}
		if n == anchor {
			return errors.New("dispatch crosses constructor delegation")
		}
		members[n] = true
		ids[n] = len(ids)
	}
	state := dispatchRef(m.irreducibleDispatchCounter)
	label := m.NewLoopLabel()
	var cases []*statements.CaseItem
	for _, n := range nodes {
		if !members[n] {
			continue
		}
		body, ok := dispatchCaseBody(n, members, ids, state, nil, nil, label, nil)
		if !ok {
			return fmt.Errorf("unsupported suffix state at node %d", n.Id)
		}
		cases = append(cases, statements.NewCaseItem(ids[n], body))
	}
	sw := statements.NewSwitchStatement(state, cases)
	loop := statements.NewDoWhileStatement(values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)), []statements.Statement{sw})
	loop.IrreducibleDispatch = true
	loop.Label = label
	decl := m.NewNode(statements.NewAssignStatement(state, values.NewJavaLiteral(ids[start], state.Type()), true))
	decl.AddNext(m.NewNode(loop))
	if anchor != nil {
		replaceNextInPlace(anchor, start, decl)
	} else {
		m.RootNode = decl
	}
	m.irreducibleDispatchCounter++
	return nil
}

func (m *RewriteManager) lowerIrreducibleRegionWithAnchor(region irreducibleDispatchRegion, anchorAfter *core.Node) bool {
	members := map[*core.Node]bool{}
	for _, node := range region.component.Nodes {
		if node == nil {
			m.irreducibleDispatchError = "residual region contains nil node"
			return false
		}
		if node.IsTryCatch || node.IsCatchStart || node.HasProtectedRange || node.HideNext != nil || len(node.EncodedJumps) != 0 {
			m.irreducibleDispatchError = "residual region has unsupported node metadata"
			return false
		}
		members[node] = true
	}
	for _, edge := range region.component.EntryEdges {
		if members[edge.From] || !members[edge.To] {
			continue
		}
		if condition, ok := edge.From.Statement.(*statements.ConditionStatement); ok && condition.Callback != nil {
			m.irreducibleDispatchError = fmt.Sprintf("residual entry source id=%d has deferred condition callback", edge.From.Id)
			return false
		}
	}

	exits := region.exits
	var exitPrefixes map[*core.Node][]statements.Statement
	plan := planSharedExit(region.exits)
	if plan != nil {
		for _, exit := range region.exits {
			for _, src := range exit.Source {
				if !members[src] {
					plan = nil
					break
				}
			}
			if plan == nil {
				break
			}
		}
	}
	if plan != nil {
		exitPrefixes = plan.prefixes
		exitPrefixes[plan.exit] = nil
		exits = []*core.Node{plan.exit}
	}
	for _, exit := range exits {
		for _, source := range exit.Source {
			if plan != nil && plan.ownsPrefixPredecessor(source) {
				continue
			}
			if members[source] {
				continue
			}
			if condition, ok := source.Statement.(*statements.ConditionStatement); ok && condition.Callback != nil {
				m.irreducibleDispatchError = fmt.Sprintf("outside exit source id=%d has deferred condition callback", source.Id)
				return false
			}
		}
	}
	entries := append([]*core.Node(nil), region.component.EntryTargets...)
	adapters := len(region.component.EntryEdges)
	for _, ex := range exits {
		for _, p := range ex.Source {
			if !members[p] {
				adapters++
			}
		}
	}
	if err := m.reserveDispatch(region.component.Nodes, adapters, len(exits)); err != nil {
		m.irreducibleDispatchError = err.Error()
		return false
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Id < entries[j].Id })
	stateOf := map[*core.Node]int{}
	for index, entry := range entries {
		stateOf[entry] = index
	}
	remaining := append([]*core.Node(nil), region.component.Nodes...)
	sort.SliceStable(remaining, func(i, j int) bool { return remaining[i].Id < remaining[j].Id })
	for _, node := range remaining {
		if _, exists := stateOf[node]; !exists {
			stateOf[node] = len(stateOf)
		}
	}

	integer := types.NewJavaPrimer(types.JavaInteger)
	boolean := types.NewJavaPrimer(types.JavaBoolean)
	dispatchID := m.irreducibleDispatchCounter
	m.irreducibleDispatchCounter++
	stateID := coreutils.NewRootVariableId()
	stateID.SetName(fmt.Sprintf("jdecState%d", dispatchID))
	state := values.NewJavaRef(stateID, nil, integer)
	exitID := coreutils.NewRootVariableId()
	exitID.SetName(fmt.Sprintf("jdecExit%d", dispatchID))
	exitState := values.NewJavaRef(exitID, nil, integer)
	exitOf := make(map[*core.Node]int, len(exits))
	for index, exit := range exits {
		exitOf[exit] = index
	}
	label := m.NewLoopLabel()
	cases := make([]*statements.CaseItem, 0, len(remaining))
	for _, node := range remaining {
		body, ok := dispatchCaseBody(node, members, stateOf, state, exitOf, exitState, label, exitPrefixes)
		if !ok {
			m.irreducibleDispatchError = fmt.Sprintf("cannot lower residual state node id=%d statement=%T next=%d", node.Id, node.Statement, len(node.Next))
			return false
		}
		cases = append(cases, statements.NewCaseItem(stateOf[node], body))
	}
	switchStatement := statements.NewSwitchStatement(state, cases)
	loop := statements.NewDoWhileStatement(values.NewJavaLiteral(true, boolean), []statements.Statement{switchStatement})
	loop.Label = label
	loop.IrreducibleDispatch = true
	// Snapshot non-member exit predecessors before wiring the loop. Once
	// loopNode.AddNext(dispatchRoot) runs, the loop itself is a predecessor and
	// must never be rewritten as an external handoff.
	externalExitSources := make(map[*core.Node][]*core.Node, len(exits))
	for _, exit := range exits {
		for _, source := range append([]*core.Node(nil), exit.Source...) {
			if plan != nil && plan.ownsPrefixPredecessor(source) {
				continue
			}
			if members[source] {
				continue
			}
			externalExitSources[exit] = append(externalExitSources[exit], source)
		}
	}

	// A single ConditionStatement that dominates every region entry can be
	// consumed by ordinary loop structuring as the loop guard. Any other
	// pre-loop exit predecessor (a switch default, the last condition of an
	// entry chain, or a second predecessor) cannot skip the dispatcher loop in
	// structured Java; without an explicit flag its arm would fall through into
	// the loop and execute the wrong state.
	needsSkipGuard := false
	hasSwitchExitSource := false
	for _, exit := range exits {
		sources := externalExitSources[exit]
		if len(sources) == 0 {
			continue
		}
		for _, source := range sources {
			if source.SwitchCases != nil || source.SwitchDefault != nil {
				hasSwitchExitSource = true
			}
		}
		if len(sources) > 1 {
			needsSkipGuard = true
			continue
		}
		source := sources[0]
		if _, simple := source.Statement.(*statements.ConditionStatement); !simple {
			needsSkipGuard = true
			continue
		}
		if !dominatesAllEntryTargets(source, region.component.EntryTargets, m.RootNode) {
			needsSkipGuard = true
		}
	}
	var skip *values.JavaRef
	var gateNode *core.Node
	if needsSkipGuard {
		skipID := coreutils.NewRootVariableId()
		skipID.SetName(fmt.Sprintf("jdecSkip%d", dispatchID))
		skip = values.NewJavaRef(skipID, nil, boolean)
		// The guard lives at the top of the loop body and breaks out before the
		// state switch. Keep an acyclic gate between the entry dispatch and the
		// loop: making the cyclic loop the switch merge suppresses per-case
		// break emission, and the entry cases would fall through into each
		// other (including the default arm).
		guardBody := []statements.Statement{
			statements.NewSourceTransferStatement("break", label),
		}
		loop.Body = append([]statements.Statement{
			statements.NewIfStatement(skip, guardBody, nil),
		}, loop.Body...)
		// A gate is only needed for a raw entry switch: it restores an acyclic
		// switch merge so per-case breaks are emitted. Routing other pre-loop
		// predecessors through the gate would make the gate the switch's common
		// dominator instead of an immediate child, and merge detection would
		// fail again.
		if hasSwitchExitSource {
			gateNode = m.NewNode(statements.NewMiddleStatement("", nil))
		}
	}
	loopNode := m.NewNode(loop)
	if gateNode != nil {
		gateNode.AddNext(loopNode)
	}

	var dispatchRoot *core.Node
	if len(exits) > 0 {
		dispatchRoot = buildExitDispatch(m, exitState, exits, exitOf)
	}
	if len(exits) > 0 && dispatchRoot == nil {
		if m.irreducibleDispatchError == "" {
			m.irreducibleDispatchError = "cannot build exit dispatch"
		}
		return false
	}

	if plan != nil {
		for _, exit := range region.exits {
			detachExitChainTo(exit, plan.exit)
		}
	}
	if dispatchRoot != nil {
		loopNode.AddNext(dispatchRoot)
	}
	if !needsSkipGuard && len(exits) == 1 {
		// Preserve the legacy wiring for single-exit regions: the newly created
		// loop is itself a predecessor of that exit and receives the exit-state
		// handoff. Multi-exit loops point at the synthetic exit dispatch switch,
		// not at individual exits, so they must not be appended here.
		for _, exit := range exits {
			externalExitSources[exit] = append(externalExitSources[exit], loopNode)
		}
	}
	for _, exit := range exits {
		for _, source := range externalExitSources[exit] {
			var head *core.Node
			switch {
			case skip != nil && len(exits) > 1:
				exitAssign := m.NewNode(statements.NewAssignStatement(exitState, values.NewJavaLiteral(exitOf[exit], integer), false))
				skipAssign := m.NewNode(statements.NewAssignStatement(skip, values.NewJavaLiteral(true, boolean), false))
				exitAssign.AddNext(skipAssign)
				skipAssign.AddNext(skipGuardTarget(source, gateNode, loopNode))
				head = exitAssign
			case skip != nil:
				skipAssign := m.NewNode(statements.NewAssignStatement(skip, values.NewJavaLiteral(true, boolean), false))
				skipAssign.AddNext(skipGuardTarget(source, gateNode, loopNode))
				head = skipAssign
			default:
				assign := m.NewNode(statements.NewAssignStatement(exitState, values.NewJavaLiteral(exitOf[exit], integer), false))
				assign.AddNext(dispatchRoot)
				head = assign
			}
			replaceNextInPlace(source, exit, head)
		}
	}

	entryTarget := loopNode
	if gateNode != nil {
		entryTarget = gateNode
	}
	for _, edge := range region.component.EntryEdges {
		if members[edge.From] || !members[edge.To] {
			continue
		}
		assign := m.NewNode(statements.NewAssignStatement(state, values.NewJavaLiteral(stateOf[edge.To], integer), false))
		if skip != nil {
			reset := m.NewNode(statements.NewAssignStatement(skip, values.NewJavaLiteral(false, boolean), false))
			assign.AddNext(reset)
			reset.AddNext(entryTarget)
		} else {
			assign.AddNext(entryTarget)
		}
		replaceNextInPlace(edge.From, edge.To, assign)
	}
	originalRoot := m.RootNode
	initial := 0
	rootNext := m.RootNode
	if members[originalRoot] {
		initial = stateOf[originalRoot]
		rootNext = loopNode
	}
	oldRoot := rootNext
	declareState := m.NewNode(statements.NewAssignStatement(state, values.NewJavaLiteral(initial, integer), true))
	declareExit := m.NewNode(statements.NewAssignStatement(exitState, values.NewJavaLiteral(0, integer), true))
	declareState.AddNext(declareExit)
	declareHead := declareState
	if skip != nil {
		declareSkip := m.NewNode(statements.NewAssignStatement(skip, values.NewJavaLiteral(false, boolean), true))
		declareSkip.AddNext(declareState)
		declareHead = declareSkip
	}
	if anchorAfter != nil && len(anchorAfter.Next) == 1 {
		afterDelegation := anchorAfter.Next[0]
		replaceNextInPlace(anchorAfter, afterDelegation, declareHead)
		declareExit.AddNext(afterDelegation)
	} else {
		declareExit.AddNext(oldRoot)
		m.RootNode = declareHead
	}
	for _, node := range remaining {
		node.RemoveAllSource()
		node.RemoveAllNext()
	}
	return true
}

type sharedExitPlan struct {
	exit      *core.Node
	prefixes  map[*core.Node][]statements.Statement
	interiors map[*core.Node]bool
}

func (p *sharedExitPlan) ownsPrefixPredecessor(n *core.Node) bool { return p.interiors[n] }

// planSharedExit recognizes exit targets that all converge on one shared
// continuation. Such exits are not independent terminal handlers: the
// continuation (a dispatch on the original exit-state local) must execute once
// after the loop, while each exit contributes only its state assignment.
func planSharedExit(exits []*core.Node) *sharedExitPlan {
	if len(exits) < 2 {
		return nil
	}
	var shared *core.Node
	for _, exit := range exits {
		if exit == nil {
			return nil
		}
		node := exit
		found := (*core.Node)(nil)
		for steps := 0; node != nil && steps < 64; steps++ {
			if node != exit && len(node.Source) > 1 {
				found = node
				break
			}
			if isTerminalExitStatement(node.Statement) || len(node.Next) != 1 {
				return nil
			}
			node = node.Next[0]
		}
		if found == nil {
			return nil
		}
		if shared == nil {
			shared = found
		} else if shared != found {
			return nil
		}
	}
	if shared == nil {
		return nil
	}
	prefixes := make(map[*core.Node][]statements.Statement, len(exits))
	for _, exit := range exits {
		body, ok := linearPrefixTo(exit, shared)
		if !ok {
			return nil
		}
		prefixes[exit] = body
	}
	interiors := map[*core.Node]bool{}
	for _, start := range exits {
		for n := start; n != shared; n = n.Next[0] {
			interiors[n] = true
		}
	}
	return &sharedExitPlan{exit: shared, prefixes: prefixes, interiors: interiors}
}

// detachExitChainTo removes the forward links of an exit prefix while keeping
// its Source edges. Member exits still target the prefix node so
// dispatchCaseBody can copy its statements; external predecessors are rewired
// later against the collapsed exit.
func detachExitChainTo(start, shared *core.Node) {
	for node := start; node != nil && node != shared; {
		var next *core.Node
		if len(node.Next) == 1 {
			next = node.Next[0]
		}
		node.RemoveAllNext()
		node = next
	}
}

func linearPrefixTo(start, shared *core.Node) ([]statements.Statement, bool) {
	body := []statements.Statement{}
	seen := map[*core.Node]bool{}
	node := start
	for node != nil && node != shared {
		if seen[node] || node.Statement == nil || len(body) >= 64 || node.IsTryCatch || node.IsCatchStart || node.HasProtectedRange {
			return nil, false
		}
		if node != start && len(node.Source) != 1 {
			return nil, false
		}
		seen[node] = true
		if _, middle := node.Statement.(*statements.MiddleStatement); !middle {
			body = append(body, node.Statement)
		}
		if len(node.Next) != 1 {
			return nil, false
		}
		node = node.Next[0]
	}
	return body, node == shared
}

func isTerminalExitStatement(statement statements.Statement) bool {
	if statement == nil {
		return false
	}
	if _, ok := statement.(*statements.ReturnStatement); ok {
		return true
	}
	if custom, ok := statement.(*statements.CustomStatement); ok {
		_, thrown := custom.SourceThrowOperand()
		return thrown
	}
	return false
}

func buildExitDispatch(m *RewriteManager, exitState *values.JavaRef, exits []*core.Node, exitOf map[*core.Node]int) *core.Node {
	if len(exits) == 1 {
		return exits[0]
	}
	items := make([]*statements.CaseItem, 0, len(exits)+1)
	owned := map[*core.Node]bool{}
	for _, exit := range exits {
		body, ok := linearTerminalExit(exit, owned)
		if !ok {
			if exit == nil {
				m.irreducibleDispatchError = "nil terminal exit"
			} else {
				m.irreducibleDispatchError = fmt.Sprintf("nonlinear terminal exit id=%d statement=%T next=%d", exit.Id, exit.Statement, len(exit.Next))
			}
			return nil
		}
		items = append(items, statements.NewCaseItem(exitOf[exit], body))
	}
	def := statements.NewCaseItem(0, []statements.Statement{statements.NewThrowStatement(values.JavaNull)})
	def.IsDefault = true
	items = append(items, def)
	return m.NewNode(statements.NewSwitchStatement(exitState, items))
}

func linearTerminalExit(start *core.Node, owned map[*core.Node]bool) ([]statements.Statement, bool) {
	body := []statements.Statement{}
	seen := map[*core.Node]bool{}
	for node := start; node != nil; {
		if seen[node] || owned[node] || node.Statement == nil || len(body) >= 64 || node.IsTryCatch || node.IsCatchStart || node.HasProtectedRange {
			return nil, false
		}
		if node == start {
			if len(node.Source) == 0 {
				return nil, false
			}
		} else if len(node.Source) != 1 {
			return nil, false
		}
		seen[node] = true
		owned[node] = true
		if _, middle := node.Statement.(*statements.MiddleStatement); !middle {
			body = append(body, node.Statement)
		}
		if _, ok := node.Statement.(*statements.ReturnStatement); ok {
			return body, true
		}
		if custom, ok := node.Statement.(*statements.CustomStatement); ok {
			if _, thrown := custom.SourceThrowOperand(); thrown {
				return body, true
			}
		}
		if len(node.Next) == 0 {
			return nil, false
		}
		if len(node.Next) != 1 {
			return nil, false
		}
		node = node.Next[0]
	}
	return nil, false
}

func dispatchCaseBody(node *core.Node, members map[*core.Node]bool, stateOf map[*core.Node]int, state *values.JavaRef, exitOf map[*core.Node]int, exitState *values.JavaRef, label string, exitPrefixes map[*core.Node][]statements.Statement) ([]statements.Statement, bool) {
	if isTerminalExitStatement(node.Statement) {
		return []statements.Statement{node.Statement}, true
	}
	if middle, ok := node.Statement.(*statements.MiddleStatement); ok && middle.Flag != statements.MiddleSwitch && middle.Flag != "" && middle.Flag != "start" {
		return nil, false
	}
	prefix := []statements.Statement{}
	if _, middle := node.Statement.(*statements.MiddleStatement); !middle {
		prefix = append(prefix, node.Statement)
	}
	transfer := func(target *core.Node) ([]statements.Statement, bool) {
		if prefix, ok := exitPrefixes[target]; ok {
			body := append([]statements.Statement{}, prefix...)
			body = append(body, statements.NewSourceTransferStatement("break", label))
			return body, true
		}
		if members[target] {
			return []statements.Statement{
				statements.NewAssignStatement(state, values.NewJavaLiteral(stateOf[target], state.Type()), false),
				statements.NewSourceTransferStatement("continue", label),
			}, true
		}
		if index, ok := exitOf[target]; ok {
			return []statements.Statement{
				statements.NewAssignStatement(exitState, values.NewJavaLiteral(index, exitState.Type()), false),
				statements.NewSourceTransferStatement("break", label),
			}, true
		}
		return nil, false
	}
	if condition, ok := node.Statement.(*statements.ConditionStatement); ok {
		if condition.Callback != nil || node.TrueNode == nil || node.FalseNode == nil {
			return nil, false
		}
		trueBody, trueOK := transfer(node.TrueNode())
		falseBody, falseOK := transfer(node.FalseNode())
		if !trueOK || !falseOK {
			return nil, false
		}
		return []statements.Statement{statements.NewIfStatement(condition.Condition, trueBody, falseBody)}, true
	}
	if middle, ok := node.Statement.(*statements.MiddleStatement); ok && middle.Flag == statements.MiddleSwitch {
		data, ok := middle.Data.([]any)
		if !ok || len(data) < 2 || node.SwitchCases == nil || node.SwitchDefault == nil {
			return nil, false
		}
		selector, ok := data[1].(values.JavaValue)
		if !ok {
			return nil, false
		}
		items := []*statements.CaseItem{}
		node.SwitchCases.ForEach(func(key int, target *core.Node) bool {
			body, valid := transfer(target)
			if !valid {
				items = nil
				return false
			}
			items = append(items, statements.NewCaseItem(key, body))
			return true
		})
		if items == nil {
			return nil, false
		}
		body, valid := transfer(node.SwitchDefault)
		if !valid {
			return nil, false
		}
		def := statements.NewCaseItem(0, body)
		def.IsDefault = true
		items = append(items, def)
		return []statements.Statement{statements.NewSwitchStatement(selector, items)}, true
	}
	if len(node.Next) != 1 {
		return nil, false
	}
	tail, ok := transfer(node.Next[0])
	if !ok {
		return nil, false
	}
	return append(prefix, tail...), true
}
