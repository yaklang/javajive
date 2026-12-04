package rewriter

import (
	"errors"
	"fmt"

	"sort"
	"strings"

	"github.com/samber/lo"
	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	utils2 "github.com/yaklang/javajive/classparser/decompiler/utils"
	"github.com/yaklang/javajive/internal/funk"
	"github.com/yaklang/javajive/internal/utils"
	"golang.org/x/exp/maps"
	"golang.org/x/exp/slices"
)

// sortNodesByID orders nodes by their (unique, deterministic) statement id in place and returns the
// slice. Set.List() and maps.Keys/Values iterate a Go map, so their order varies run to run; feeding
// that order into CFG structuring (loop out-points, merge-node selection, rewrite ordering) makes the
// same class decompile to different output - and occasionally stub with "multiple next" - depending on
// map randomization. Sorting by node id restores determinism without changing which nodes are present.
func sortNodesByID(nodes []*core.Node) []*core.Node {
	sort.SliceStable(nodes, func(i, j int) bool {
		return nodes[i].Id < nodes[j].Id
	})
	return nodes
}

type RewriteManager struct {
	originalHandlers      []core.HandlerRange
	originalHandlersKnown bool
	loopTransfers         map[*core.Node]loopTransfer
	forwardRegions        map[*core.Node][]*forwardRegion
	forwardEntries        map[*core.Node]forwardEntry
	// Method-local allocation keeps synthetic names deterministic across concurrent requests.
	syntheticCatchVarCounter   int
	irreducibleDispatchCounter int
	currentNodeId              int
	startVarId                 int
	RootNode                   *core.Node
	PreNode                    *core.Node
	CircleEntryPoint           []*core.Node
	WhileNode                  []*core.Node
	IfNodes                    []*core.Node
	SwitchNode                 []*core.Node
	TryNodes                   []*core.Node
	DominatorMap               map[*core.Node][]*core.Node
	// dominance memoizes the dominator/post-dominator analyses for the current
	// statement CFG topology. Use refreshDominators/Dominates/PostDominates
	// instead of recomputing or reading the cache directly.
	dominance *statementDominanceState
	// loopCache memoizes loop bodies and loop-exit searches for one rewrite
	// step. Rewrite installs it only around an analysis-only scan and drops it
	// before any graph mutation, so cached answers always describe the live
	// graph. Nil means every query recomputes.
	loopCache   *loopAnalysisCache
	loopBases   map[loopBodyKey]loopBaseEntry
	loopScratch loopElementScratch
	// switchOnly memoizes switchNodeJumpOnlyTargets. Switch tables are built
	// once by the analyzer and never rewritten, so the per-node result stays
	// valid for this manager's lifetime; the exit search consults it for every
	// switch inside a loop body.
	switchOnly switchOnlyCache
	// domIndex caches the child->parent dominance query for the current
	// DominatorMap; topology refreshes invalidate it.
	domIndex        *utils2.DominateIndex
	domIndexVersion uint64
	domMapVersion   uint64
	domMapDirty     bool
	LabelId         int
	// LoopRegionReducible records whether the ORIGINAL method CFG (before any loop wrapping) is a
	// reducible flow graph. It is computed once in Rewrite() because mid-pipeline the graph gains
	// do-while wrapper nodes and rewrite-inserted break/continue edges that corrupt dominance, making a
	// live-graph reducibility test unreliable. Pre-header pruning in the loop-exit search is enabled only
	// for reducible methods; irreducible methods (e.g. ant CBZip2OutputStream.hbMakeCodeLengths) keep the
	// legacy over-approximated body to avoid collapsing the loop.
	LoopRegionReducible bool
	visitedNodeSet      *utils.Set[*core.Node]
	// Aggressive enables higher-risk structuring paths that only run during the
	// gated second pass for methods that already failed conservative decompilation.
	Aggressive               bool
	irreducibleDispatchError string
}

func NewRootStatementManager(node *core.Node) *RewriteManager {
	if node == nil {
		return nil
	}
	manager := &RewriteManager{
		RootNode:       node,
		visitedNodeSet: utils.NewSet[*core.Node](),
	}
	return manager
}

func (s *RewriteManager) CheckVisitedNode(node *core.Node) error {
	if s.visitedNodeSet.Has(node) {
		return fmt.Errorf("current node %d has been visited", node.Id)
	}
	s.visitedNodeSet.Add(node)
	return nil
}
func (s *RewriteManager) NewLoopLabel() string {
	s.LabelId++
	return fmt.Sprintf("LOOP_%d", s.LabelId)
}
func (s *RewriteManager) NewSwitchLabel() string {
	s.LabelId++
	return fmt.Sprintf("SWITCH_%d", s.LabelId)
}

func (s *RewriteManager) IrreducibleDispatchError() string {
	if s == nil {
		return ""
	}
	return s.irreducibleDispatchError
}

func (s *RewriteManager) MergeIf() {
	for {
		if !s.mergeIf() {
			break
		}

	}
}

// RemoveDeadEndAssigns detaches assignment nodes that have no successor. An AssignStatement is never
// a legal terminal: a method body always ends in a return/throw, so a `var = expr` node with an empty
// Next set is unreachable-forward dead code. These appear when a value-ternary stored to a local
// (`local = a||b ? X : Y; use(local)`) has its single-use local inlined into the consumer but leaves
// the now-dead store node dangling on a fork (entry -> {dead store, consumer}); the dead branch then
// makes the entry a non-condition node with two successors and ToStatementsFromNode aborts with
// "multiple next". Removing the dead store collapses the fork into the straight-line consumer path.
// A collapsed expression may still read an arm-local on the surviving path.
func (s *RewriteManager) RemoveDeadEndAssigns() {
	kept := map[*core.Node]bool{}
	for i := 0; i < (1 << 16); i++ {
		var target *core.Node
		core.WalkGraph[*core.Node](s.RootNode, func(n *core.Node) ([]*core.Node, error) {
			if target == nil && n != s.RootNode && !kept[n] && len(n.Next) == 0 && len(n.Source) > 0 {
				if _, ok := n.Statement.(*statements.AssignStatement); ok {
					target = n
				}
			}
			return n.Next, nil
		})
		if target == nil {
			return
		}
		if s.deadEndHasUnboundRead(target) {
			kept[target] = true
			continue
		}
		for _, src := range slices.Clone(target.Source) {
			src.RemoveNext(target)
		}
		target.RemoveAllSource()
	}
}

// Search every path on which no other definition has executed. A definition
// kills the path only after its own RHS has been evaluated.
func (s *RewriteManager) deadEndHasUnboundRead(target *core.Node) bool {
	a := target.Statement.(*statements.AssignStatement)
	local, ok := values.UnpackSoltValue(a.LeftValue).(*values.JavaRef)
	if !ok || local == nil || a.ArrayMember != nil || local.IsParam {
		return false
	}
	same := func(r *values.JavaRef) bool {
		return r != nil && (values.SameLocal(r, local) || local.Id != nil && r.Id == local.Id)
	}
	reads := func(v values.JavaValue) bool {
		_, refs := values.InspectValue(v)
		for r := range refs {
			if same(r) {
				return true
			}
		}
		return false
	}
	found := false
	core.WalkGraph(s.RootNode, func(n *core.Node) ([]*core.Node, error) {
		if found || n == target {
			return nil, nil
		}
		if other, ok := n.Statement.(*statements.AssignStatement); ok && other.ArrayMember == nil {
			if r, _ := values.UnpackSoltValue(other.LeftValue).(*values.JavaRef); same(r) {
				found = reads(other.JavaValue)
				if other.JavaValue != nil || found {
					return nil, nil
				}
				return n.Next, nil
			}
		}
		walkStatementValues(n.Statement, func(v values.JavaValue) { found = found || reads(v) })
		if !found && local.Id != nil {
			found = blockHasUncoveredRef([]statements.Statement{n.Statement}, local.Id, false)
		}
		return n.Next, nil
	})
	return found
}

// renderValue renders a JavaValue to source text, swallowing any panic from a value type that needs ctx
// fields unavailable at this stage (returns "" so the caller treats it as "no reference" and declines).
func renderValue(ctx *class_context.ClassContext, value values.JavaValue) (s string) {
	if value == nil {
		return ""
	}
	defer func() { _ = recover() }()
	s = value.String(ctx)
	return s
}

// followArm walks a single-successor, single-predecessor chain from an if-arm entry to the node where
// the two arms reconverge (the merge). It returns the arm's interior nodes and that merge, or (nil,nil)
// if the arm forks, dead-ends, or is joined by an unexpected predecessor before reconverging. If start
// is itself the merge (an arm that flows directly into it) it returns (nil, start).
func followArm(start *core.Node) ([]*core.Node, *core.Node) {
	if len(start.Source) >= 2 {
		return nil, start
	}
	if len(start.Source) != 1 {
		return nil, nil
	}
	path := []*core.Node{}
	cur := start
	for i := 0; i < (1 << 16); i++ {
		path = append(path, cur)
		if len(cur.Next) != 1 {
			return nil, nil
		}
		nxt := cur.Next[0]
		if len(nxt.Source) >= 2 {
			return path, nxt
		}
		if len(nxt.Source) != 1 {
			return nil, nil
		}
		cur = nxt
	}
	return nil, nil
}

// definedLocals retains SSA/local identity. Temporary names are not unique
// until RewriteVar; unrelated Date and Collection casts may both render var2.
func definedLocals(path []*core.Node) []*values.JavaRef {
	var out []*values.JavaRef
	for _, n := range path {
		if as, ok := n.Statement.(*statements.AssignStatement); ok {
			if ref, ok := as.LeftValue.(*values.JavaRef); ok && ref != nil {
				out = append(out, ref)
			}
		}
	}
	return out
}

func usesLocal(refs map[*values.JavaRef]bool, defined *values.JavaRef) bool {
	for ref := range refs {
		if ref == defined || (defined.VarUid != "" && defined.VarUid == ref.VarUid) {
			return true
		}
	}
	return false
}

// SplitTernaryReturnArms undoes a value-ternary reconstruction that cannot be linearized: a
// `return cond ? A : B` whose arm computes its value through intermediate local stores (e.g. ECJ's
// pre-sized `new StringBuilder(len)` idiom, or a lazy `field = compute()`). Those stores remain as
// statement nodes on the arm; once the condition node is spliced out (its callback folds the boolean
// into the ternary) the arm statements dangle on a fork that ToStatements rejects with "multiple next".
//
// This pass instead keeps the condition as a real if and tail-duplicates the shared terminal return
// into each arm, so each arm runs only its own stores and returns its own value:
// `if (cond) return A; <B-stores>; return B;`. It fires only when the arm-to-value mapping is provably
// correct - verified by which arm's locals each value references, with cross-checks that catch an
// inverted (negated) condition - and declines otherwise, so an ambiguous shape degrades to the prior
// stub rather than risking a silently branch-swapped result. Dependencies are compared by
// local identity, without rendering expressions or following references into their definitions.
func (s *RewriteManager) SplitTernaryReturnArms(ctx *class_context.ClassContext) {
	handled := map[*core.Node]bool{}
	for i := 0; i < (1 << 16); i++ {
		var cond *core.Node
		core.WalkGraph[*core.Node](s.RootNode, func(n *core.Node) ([]*core.Node, error) {
			if cond == nil && !handled[n] {
				if st, ok := n.Statement.(*statements.ConditionStatement); ok && st.Callback != nil && st.Condition != nil && len(n.Next) == 2 && n.TrueNode != nil && n.FalseNode != nil {
					cond = n
				}
			}
			return n.Next, nil
		})
		if cond == nil {
			return
		}
		handled[cond] = true
		s.trySplitTernaryReturn(ctx, cond)
	}
}

func (s *RewriteManager) trySplitTernaryReturn(ctx *class_context.ClassContext, cond *core.Node) bool {
	trueB := cond.TrueNode()
	falseB := cond.FalseNode()
	if trueB == nil || falseB == nil || trueB == falseB {
		return false
	}
	truePath, tMerge := followArm(trueB)
	falsePath, fMerge := followArm(falseB)
	if tMerge == nil || tMerge != fMerge || tMerge == cond {
		return false
	}
	merge := tMerge
	// Duplicating the merge is only safe when the two arms are its only predecessors; a third source
	// would lose its edge to the removed merge.
	if len(merge.Source) != 2 {
		return false
	}
	ret, ok := merge.Statement.(*statements.ReturnStatement)
	if !ok {
		return false
	}
	// The merge's return value is the reconstructed ternary, usually wrapped in one or more SlotValue
	// indirections (the stack slot the merge consumed). Unwrap to the underlying ternary.
	rv := ret.JavaValue
	for {
		sv, ok := rv.(*values.SlotValue)
		if !ok || sv.GetValue() == nil {
			break
		}
		rv = sv.GetValue()
	}
	tern, ok := rv.(*values.TernaryExpression)
	if !ok || tern.TrueValue == nil || tern.FalseValue == nil {
		return false
	}
	trueVars := definedLocals(truePath)
	falseVars := definedLocals(falsePath)
	trueEffects, trueUses := values.InspectValue(tern.TrueValue)
	falseEffects, falseUses := values.InspectValue(tern.FalseValue)
	if (trueEffects|falseEffects)&values.EffectOpaque != 0 {
		return false
	}
	// Need at least one arm-local to anchor the mapping; a pure value ternary (no arm stores) is left to
	// the normal callback collapse.
	if len(trueVars) == 0 && len(falseVars) == 0 {
		return false
	}
	// Cross-contamination check (catches an inverted/negated condition): the value paired with one arm by
	// the if's true/false convention must NOT reference the OTHER arm's locals.
	for _, d := range trueVars {
		if usesLocal(falseUses, d) {
			return false
		}
	}
	for _, d := range falseVars {
		if usesLocal(trueUses, d) {
			return false
		}
	}
	// Own-reference check: a non-empty arm's value must actually use that arm's locals (otherwise the
	// stores would be orphaned by the split).
	if len(trueVars) > 0 {
		used := false
		for _, d := range trueVars {
			if usesLocal(trueUses, d) {
				used = true
				break
			}
		}
		if !used {
			return false
		}
	}
	if len(falseVars) > 0 {
		used := false
		for _, d := range falseVars {
			if usesLocal(falseUses, d) {
				used = true
				break
			}
		}
		if !used {
			return false
		}
	}
	var end *core.Node
	if len(merge.Next) == 1 {
		end = merge.Next[0]
	}
	rt := s.NewNode(&statements.ReturnStatement{JavaValue: tern.TrueValue})
	rf := s.NewNode(&statements.ReturnStatement{JavaValue: tern.FalseValue})
	trueLast := cond
	if len(truePath) > 0 {
		trueLast = truePath[len(truePath)-1]
	}
	falseLast := cond
	if len(falsePath) > 0 {
		falseLast = falsePath[len(falsePath)-1]
	}
	trueLast.ReplaceNext(merge, rt)
	rt.AddSource(trueLast)
	falseLast.ReplaceNext(merge, rf)
	rf.AddSource(falseLast)
	if end != nil {
		rt.AddNext(end)
		rf.AddNext(end)
	}
	merge.RemoveAllSource()
	merge.RemoveAllNext()
	// Keep the condition as a real if so the if-rewriter structures it; clearing the callback prevents
	// the downstream collapse from splicing it out into the (now discarded) ternary.
	if st, ok := cond.Statement.(*statements.ConditionStatement); ok {
		st.Callback = nil
	}
	return true
}

func (s *RewriteManager) mergeIf() bool {
	ifNodes := utils2.NodeFilter(WalkNodeToList(s.RootNode), func(node *core.Node) bool {
		_, ok := node.Statement.(*statements.ConditionStatement)
		return ok
	})
	ifNodes = NodeDeduplication(ifNodes)
	sort.Slice(ifNodes, func(i, j int) bool {
		return ifNodes[i].Id > ifNodes[j].Id
	})
	result := false
	delNodesSet := utils.NewSet[*core.Node]()
	// isTernaryChainArm reports whether a condition node supplies a DISTINCT nested ternary arm
	// (a right-leaning chain a?:b?:c?: or a structurally-rebuilt tree). Such a node must NOT be
	// folded into a short-circuit &&/|| here: its value flows individually into its own ternary
	// arm, so merging it (the arms converge on the same merge node once their leaf values are
	// extracted, making them look like a short-circuit) collapses several distinct conditions
	// into one and leaves the others' callbacks unfired, leaking an empty stack slot. Genuine
	// short-circuit &&/|| conditions all feed the SAME ternary condition and are NOT marked, so
	// they continue to merge normally.
	isTernaryChainArm := func(n *core.Node) bool {
		cond, ok := n.Statement.(*statements.ConditionStatement)
		return ok && cond.TernaryChainArm
	}
	for _, node := range ifNodes {
		if delNodesSet.Has(node) {
			continue
		}
		if isTernaryChainArm(node) {
			continue
		}
		var nextStNode *core.Node
		if len(utils.NewSet(node.Next).List()) == 1 {
			if node.Next[0].SourceConditionNode != node {
				continue
			}
			nextStNode = node.Next[0]
		}

		for _, n := range node.Source {
			mergeCondition := func(parentNode, childNode *core.Node) {
				// Guard against nil TrueNode/FalseNode: when the variable-fold nil-key error is
				// suppressed (parser.go) or empty if-merge sources are tolerated (code_analyser.go),
				// a ConditionStatement whose node has fewer than 2 Next edges can reach here with nil
				// branch functions. Skip the merge instead of panicking. The guard must run BEFORE
				// result is set: setting result=true and then returning without mutating the graph
				// makes MergeIf()'s fixpoint loop re-discover the same unmergeable pair forever (the
				// graph never changes yet mergeIf keeps reporting progress), so it never converges.
				if parentNode == nil || childNode == nil ||
					parentNode.TrueNode == nil || childNode.TrueNode == nil ||
					parentNode.TrueNode() == nil || childNode.TrueNode() == nil {
					return
				}
				result = true
				// Guard against nil TrueNode/FalseNode: when the variable-fold nil-key error is
				// suppressed (parser.go), a ConditionStatement whose node has fewer than 2 Next edges
				// can reach here with nil branch functions. Skip the merge instead of panicking.
				if parentNode == nil || childNode == nil ||
					parentNode.TrueNode == nil || childNode.TrueNode == nil ||
					parentNode.TrueNode() == nil || childNode.TrueNode() == nil {
					return
				}
				if parentNode.TrueNode() != childNode { // or logic
					if parentNode.TrueNode() == childNode.TrueNode() { // same direction
						ifStat1 := parentNode.Statement.(*statements.ConditionStatement)
						ifStat2 := childNode.Statement.(*statements.ConditionStatement)
						ifStat1.Condition = values.NewBinaryExpression(ifStat1.Condition, ifStat2.Condition, "||", types.NewJavaPrimer(types.JavaBoolean))
						trueNode := parentNode.TrueNode()
						parentNode.RemoveAllNext()
						childFalseNode := childNode.FalseNode()
						childNode.RemoveAllNext()
						parentNode.AddNext(childFalseNode)
						parentNode.AddNext(trueNode)
						delNodesSet.Add(childNode)
					} else {
						ifStat1 := parentNode.Statement.(*statements.ConditionStatement)
						ifStat2 := childNode.Statement.(*statements.ConditionStatement)
						ifStat1.Condition = values.NewBinaryExpression(ifStat1.Condition, values.NewUnaryExpression(ifStat2.Condition, "!", types.NewJavaPrimer(types.JavaBoolean)), "||", types.NewJavaPrimer(types.JavaBoolean))
						trueNode := parentNode.TrueNode()
						parentNode.RemoveAllNext()
						childTrueNode := childNode.TrueNode()
						childNode.RemoveAllNext()
						parentNode.AddNext(childTrueNode)
						parentNode.AddNext(trueNode)
						delNodesSet.Add(childNode)
					}
				} else { // and logic: if true node is next if node
					if parentNode.FalseNode() == childNode.FalseNode() { // same direction
						ifStat1 := parentNode.Statement.(*statements.ConditionStatement)
						ifStat2 := childNode.Statement.(*statements.ConditionStatement)
						ifStat1.Condition = values.NewBinaryExpression(ifStat1.Condition, ifStat2.Condition, "&&", types.NewJavaPrimer(types.JavaBoolean))
						falseNode := parentNode.FalseNode()
						parentNode.RemoveAllNext()
						childTrueNode := childNode.TrueNode()
						childNode.RemoveAllNext()
						parentNode.AddNext(falseNode)
						parentNode.AddNext(childTrueNode)
						delNodesSet.Add(childNode)
					} else {
						ifStat1 := parentNode.Statement.(*statements.ConditionStatement)
						ifStat2 := childNode.Statement.(*statements.ConditionStatement)
						ifStat1.Condition = values.NewBinaryExpression(ifStat1.Condition, values.NewUnaryExpression(ifStat2.Condition, "!", types.NewJavaPrimer(types.JavaBoolean)), "&&", types.NewJavaPrimer(types.JavaBoolean))
						falseNode := parentNode.FalseNode()
						parentNode.RemoveAllNext()
						childFalseNode := childNode.FalseNode()
						childNode.RemoveAllNext()
						parentNode.AddNext(falseNode)
						parentNode.AddNext(childFalseNode)
						delNodesSet.Add(childNode)
					}
				}
				// Re-pin parentNode's true/false branches to the order the merge just built. Every
				// branch above rebuilds parentNode.Next as [falseBranch, trueBranch] (the 2nd AddNext
				// is always the true branch), i.e. the trueIndex=1 convention. But TrueNode/FalseNode
				// were captured once in RemoveGotoStatement against a possibly-DIFFERENT order: when an
				// upstream fold (e.g. inline `new T[]{...}` array-arg construction on a short-circuit
				// arm) had reordered Next to [true,false], JmpNode pinning captured trueIndex=0. The
				// stale closure then reads node.Next[0] as "true" after this rebuild flips it to
				// [false,true], silently inverting the merged condition's polarity and swapping the
				// then/else arms (commons-codec DoubleMetaphone/Nysiis transcodeRemaining: `A && (B||C)`
				// guarding `return new char[]{prev}/{curr}` materialized with the `!` dropped and the
				// leaves swapped, truncating every encode). Reset JmpNode + the closures to the freshly
				// built order so downstream readers see the correct branches. No-op for the common
				// trueIndex=1 node (the closures already pointed there).=1.
				if len(parentNode.Next) >= 2 {
					pn := parentNode
					pn.JmpNode = pn.Next[1]
					pn.TrueNode = func() *core.Node {
						if len(pn.Next) < 2 {
							return nil
						}
						return pn.Next[1]
					}
					pn.FalseNode = func() *core.Node {
						if len(pn.Next) < 1 {
							return nil
						}
						return pn.Next[0]
					}
				}
			}
			if slices.Contains(ifNodes, n) && !delNodesSet.Has(n) && !isTernaryChainArm(n) {
				parentNode := n
				childNode := node
				if parentNode.Id >= childNode.Id {
					continue
				}
				var ok bool
				for _, n2 := range parentNode.Next {
					ok = ok || slices.Contains(childNode.Next, n2)
				}
				if !ok {
					continue
				}
				// A whole-function dominator tree used to be rebuilt here, inside this
				// doubly-nested loop run to a fixpoint, to feed the CalcEnd calls below.
				// Those calls are disabled, and s.DominatorMap is unconditionally
				// recomputed in Rewrite()/ScanCoreInfo() before any reader, so this was
				// dead computation -- yet it dominated decompile CPU for if-heavy classes
				// (~28% of total on a worst case, e.g. AggregateOperations). The merge
				// decision below depends only on the local graph shape (CheckCanBeMerge),
				// not on dominance, so it is correct to drop it entirely.
				sourceSet := utils.NewSet[*core.Node]()
				sourceSet.AddList(childNode.Source)
				if sourceSet.Len() == 1 && CheckCanBeMerge(parentNode, childNode) {
					if len(childNode.Next) == 1 {
						childNode.DuplicateNext(0)
					}
					mergeCondition(parentNode, childNode)
					if nextStNode != nil {
						nextStNode.SourceConditionNode = parentNode
					}
				}
			}
		}
	}
	return result
}
func CheckCanBeMerge(ifNode1, ifNode2 *core.Node) bool {
	// 检查是否一方是另一方的子节点
	var node1, node2 *core.Node
	if slices.Contains(ifNode1.Next, ifNode2) {
		node1 = ifNode1
		node2 = ifNode2
	} else if slices.Contains(ifNode2.Next, ifNode1) {
		node1 = ifNode2
		node2 = ifNode1
	} else {
		return false
	}

	// 获取父节点的另一个子节点
	var otherChild *core.Node
	for _, next := range node1.Next {
		if next != node2 {
			otherChild = next
			break
		}
	}
	if otherChild == nil {
		return false
	}

	// 检查另一个子节点的父节点是否为node2
	return slices.Contains(node2.Next, otherChild)
}
func (s *RewriteManager) SetStartVarId(id int) {
	s.startVarId = id
}
func (s *RewriteManager) SetId(id int) {
	s.currentNodeId = id
}
func (s *RewriteManager) NewNode(st statements.Statement) *core.Node {
	node := core.NewNode(st)
	node.Id = s.GetNewNodeId()
	return node
}
func (s *RewriteManager) GetNewNodeId() int {
	s.currentNodeId++
	return s.currentNodeId
}
func (s *RewriteManager) ScanStatementSimple(handle func(node *core.Node) error) error {
	return s.ScanStatement(func(node *core.Node) (error, bool) {
		err := handle(node)
		if err != nil {
			return err, false
		}
		return nil, true
	})
}
func (s *RewriteManager) ScanStatement(handle func(node *core.Node) (error, bool)) error {
	err := core.WalkGraph[*core.Node](s.RootNode, func(node *core.Node) ([]*core.Node, error) {
		err, ok := handle(node)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, nil
		}
		return node.Next, nil
	})
	return err
}

func (s *RewriteManager) ToStatementsFromNode(node *core.Node, stopCheck func(node *core.Node) bool) ([]*core.Node, error) {
	var ErrHasCircle = errors.New("has circle")
	result := []*core.Node{}
	current := node
	visited := utils.NewSet[*core.Node]()
	for {
		if current == nil {
			break
		}
		if visited.Has(current) {
			return nil, ErrHasCircle
		}
		err := s.CheckVisitedNode(current)
		if err != nil {
			// Node was already visited (shared merge point in a DAG). Instead of
			// failing the entire method, just stop collecting statements here.
			// The visited node will appear once (from whichever path reached it first).
			break
		}
		if stopCheck != nil && !stopCheck(current) {
			break
		}
		visited.Add(current)
		if _, ok := current.Statement.(*statements.MiddleStatement); !ok {
			result = append(result, current)
		}
		if len(current.Next) == 0 {
			break
		}
		if len(current.Next) > 1 {
			// A non-condition node with multiple Next edges after structuring means some control
			// transfer (break/continue exit, or a fork the if/loop rewriter didn't fully consolidate)
			// is still wired as an edge. Instead of failing the ENTIRE method, follow the first
			// (fall-through) edge. The other edges are typically jump targets whose bodies were
			// already structured (break/continue nodes) or stale exits. The syntax-validation safety
			// net catches any corruption. This clears the "multiple next" family (fastjson2 skipString's
			// do-while with multiple exits, readBoolValue's if with unconsolidated exits).
			current = current.Next[0]
			continue
		}
		current = current.Next[0]
	}
	return result, nil
}
func (s *RewriteManager) ToStatements(stopCheck func(node *core.Node) bool) ([]*core.Node, error) {
	s.visitedNodeSet = utils.NewSet[*core.Node]()
	return s.ToStatementsFromNode(s.RootNode, stopCheck)
}

// isMethodExitTerminator reports whether node is an unconditional method exit (return / throw)
// that has no fall-through successor. It is deliberately narrower than statementIsTerminal:
// break/continue are loop-control jumps that DO have a successor (their loop target), so they
// are not treated as exits here. Used by IfRewriter to drop early-return/throw exits from a
// structured if's linear Next edges (keeping only the genuine fall-through continuation).
func isMethodExitTerminator(node *core.Node) bool {
	if node == nil || node.Statement == nil {
		return false
	}
	switch s := node.Statement.(type) {
	case *statements.ReturnStatement:
		return true
	case *statements.CustomStatement:
		txt := strings.TrimSpace(s.String(&class_context.ClassContext{}))
		return strings.HasPrefix(txt, "throw ")
	}
	return false
}

type NodeExtInfo struct {
	PreNodeRoute    *NodeRoute
	AllPreNodeRoute []*NodeRoute
	AllCircleRoute  []*NodeRoute
	CircleRoute     *utils.Set[*core.Node]
}

func (s *RewriteManager) ScanCoreInfo() error {
	s.refreshDominatorsShared()
	nodeExtInfo := map[*core.Node]*NodeExtInfo{}
	getNodeInfo := func(node *core.Node) *NodeExtInfo {
		if info, ok := nodeExtInfo[node]; ok {
			return info
		}
		info := &NodeExtInfo{}
		nodeExtInfo[node] = info
		return info
	}
	stack := utils.NewStack[*core.Node]()
	//visited := NewRootNodeRoute()
	circleNodes := []*core.Node{}
	ifNodes := []*core.Node{}
	mergeNodesSet := utils.NewSet[*core.Node]()
	tryNodesSet := utils.NewSet[*core.Node]()

	var walkIfStatement func(node *core.Node, subNodeRoute *NodeRoute)
	walkIfStatement = func(node *core.Node, subNodeRoute *NodeRoute) {
		getNodeInfo(node).PreNodeRoute = subNodeRoute
		stack.Push(node)
		for stack.Len() > 0 {
			current := stack.Pop()
			getNodeInfo(current).AllPreNodeRoute = append(getNodeInfo(current).AllPreNodeRoute, subNodeRoute)
			if m, ok := getNodeInfo(node).PreNodeRoute.Has(current); ok {
				getNodeInfo(node).AllCircleRoute = append(getNodeInfo(node).AllCircleRoute, subNodeRoute)
				route, _ := getNodeInfo(node).PreNodeRoute.HasPre(current)
				if v := getNodeInfo(current).CircleRoute; v != nil {
					getNodeInfo(current).CircleRoute = v.Or(route)
				} else {
					getNodeInfo(current).CircleRoute = route
					core.WalkGraph[*core.Node](current, func(node *core.Node) ([]*core.Node, error) {
						route.Add(node)
						if len(node.Next) > 1 {
							return nil, nil
						}
						return node.Next, nil
					})
				}
				circleNodes = append(circleNodes, current)
				_ = m
				continue
			}
			skip := len(getNodeInfo(current).AllPreNodeRoute) > 1
			getNodeInfo(node).PreNodeRoute.Add(current)
			if skip {
				mergeNodesSet.Add(current)
				current.IsMerge = true
				continue
			}

			if _, ok := current.Statement.(*statements.ConditionStatement); ok {
				current.IsIf = true
				ifNodes = append(ifNodes, current)
				for _, n := range current.Next {
					walkIfStatement(n, subNodeRoute.NewChild(current))
				}
				continue
			} else if v, ok := current.Statement.(*statements.MiddleStatement); ok && v.Flag == statements.MiddleSwitch {
				s.SwitchNode = append(s.SwitchNode, current)
				for _, n := range current.Next {
					newRoute := subNodeRoute.NewChild(current)
					newRoute.ConditionNode = nil
					newRoute.SwitchNode = current
					walkIfStatement(n, newRoute)
				}
				continue
			} else if v, ok := current.Statement.(*statements.MiddleStatement); ok && v.Flag == statements.MiddleTryStart {
				tryNodesSet.Add(current)
				for _, n := range current.Next {
					newRoute := subNodeRoute.NewChild(current)
					newRoute.ConditionNode = nil
					newRoute.TryNode = current
					walkIfStatement(n, newRoute)
				}
			} else {
				for _, n := range current.Next {
					stack.Push(n)
				}
			}
		}
	}
	subNodeRoute := NewRootNodeRoute()
	walkIfStatement(s.RootNode, subNodeRoute)
	circleNodes = sortNodesByID(utils.NewSet[*core.Node](circleNodes).List())
	// The route walk above is useful for finding candidate loop heads, but a node can be
	// revisited by multiple paths through a forward-only diamond.  Only retain candidates
	// that are members of an actual CFG cycle; otherwise RebuildLoopNode wraps an acyclic
	// join in `do { ... } while (true)` and drops its forward branch edges.
	cyclicNodes := cyclicCFGNodes(s.RootNode)
	actualCircleNodes := circleNodes[:0]
	for _, node := range circleNodes {
		if cyclicNodes[node] {
			actualCircleNodes = append(actualCircleNodes, node)
		}
	}
	circleNodes = actualCircleNodes
	//for _, node := range circleNodes {
	//	//mergeNode := funk.Filter(node.Next, func(item *core.Node) bool {
	//	//	return !node.CircleNodesSet.Has(item)
	//	//}).([]*core.Node)
	//	node.MergeNode = node.FalseNode()
	//}
	switchSet := utils.NewSet[*core.Node]()
	switchSet.AddList(s.SwitchNode)
	s.SwitchNode = sortNodesByID(switchSet.List())
	//for _, node := range s.SwitchNode {
	//	caseItemMap := node.Statement.(*statements.MiddleStatement).Data.([]any)[0].(map[int]*core.Node)
	//	itemMap := map[*core.Node]struct{}{}
	//	for _, item := range caseItemMap {
	//		itemMap[item] = struct{}{}
	//	}
	//	for _, n := range s.DominatorMap[node] {
	//		if _, ok := itemMap[n]; !ok {
	//			node.SwitchMergeNode = n
	//			break
	//		}
	//	}
	//}
	//for switchNode, nodes := range switchMergeNodeCandidates {
	//	caseMap := switchNode.Statement.(*statements.MiddleStatement).Data.([]any)[0].(map[int]*core.Node)
	//	allOk := false
	//	for _, node := range nodes {
	//		for _, route := range getNodeInfo(node).AllPreNodeRoute {
	//
	//		}
	//	}
	//}
	s.TryNodes = sortNodesByID(tryNodesSet.List())
	for _, current := range sortNodesByID(mergeNodesSet.List()) {
		for _, nodeMap := range getNodeInfo(current).AllPreNodeRoute {
			if nodeMap.ConditionNode == nil {
				continue
			}
			if nodeMap.ConditionNode.MergeNode != nil {
				continue
			}
			trueNode, falseNode := ifBranchNodes(nodeMap.ConditionNode)
			checkNode := []*core.Node{trueNode, falseNode}
			isPreNode := true
			for _, node := range checkNode {
				if node == nil {
					isPreNode = false
					break
				}
				isPreNode = CheckIsPreNode(getNodeInfo, current, node) && isPreNode
			}
			if isPreNode {
				nodeMap.ConditionNode.MergeNode = current
			}
		}
	}
	//for _, node := range circleNodes {
	//	node := node
	//	node.InCircle = func(n *core.Node) bool {
	//		return CheckIsPreNode(getNodeInfo, node.LoopEndNode, n) && !CheckIsPreNode(getNodeInfo, node, n)
	//	}
	//}
	circleNodeEntryToOutPoint := map[*core.Node]map[*core.Node]*core.Node{}
	for _, circleNodeEntry := range circleNodes {
		outPointMap := map[*core.Node]*core.Node{}
		circleNodeEntry.CircleNodesSet = getNodeInfo(circleNodeEntry).CircleRoute
		core.WalkGraph(circleNodeEntry, func(node *core.Node) ([]*core.Node, error) {
			next := funk.Filter(node.Next, func(n *core.Node) bool {
				isInCircle := circleNodeEntry.CircleNodesSet.Has(n)
				if n == circleNodeEntry {
					isInCircle = true
				}
				if !isInCircle {
					outPointMap[node] = n
					//outPoint = append(outPoint, n)
				}
				return isInCircle
			}).([]*core.Node)
			circleNodeEntry.CircleNodesSet.Add(node)
			return next, nil
		})
		//if len(outPointMap) == 0 {
		//	return errors.New("invalid circle")
		//}
		tryNodes := funk.Filter(maps.Keys(outPointMap), func(node *core.Node) bool {
			if v, ok := node.Statement.(*statements.MiddleStatement); ok && v.Flag == statements.MiddleTryStart {
				return true
			}
			return false
		}).([]*core.Node)
		for _, node := range tryNodes {
			delete(outPointMap, node)
		}
		circleNodeEntry.OutNodeMap = outPointMap
		circleNodeEntryToOutPoint[circleNodeEntry] = outPointMap
	}
	// Iterate the loop entries (and their out-points / out-edge keys) in a stable id order: both the
	// entry map and outPointMap are Go maps, so their natural range order varies per run and would make
	// merge-node selection and ConditionNode ordering non-deterministic.
	for _, circleNodeEntry := range circleNodes {
		outPointMap := circleNodeEntryToOutPoint[circleNodeEntry]
		if outPointMap == nil {
			continue
		}
		var mergeNode *core.Node
		edgeSet := utils.NewSet[*core.Node]()
		values := sortNodesByID(utils.NewSet[*core.Node](maps.Values(outPointMap)).List())
		if len(values) == 0 {
		} else if len(values) == 1 {
			mergeNode = values[0]
		} else {
			core.WalkGraph[*core.Node](values[0], func(node *core.Node) ([]*core.Node, error) {
				edgeSet.Add(node)
				return node.Next, nil
			})
			core.WalkGraph[*core.Node](values[1], func(node *core.Node) ([]*core.Node, error) {
				if edgeSet.Has(node) {
					mergeNode = node
					return nil, nil
				}
				return node.Next, nil
			})
		}
		for _, c := range sortNodesByID(maps.Keys(outPointMap)) {
			check := func(node *core.Node) bool {
				if _, ok := c.Statement.(*statements.ConditionStatement); ok {
					return true
				}
				return false
			}
			if check(c) {
				circleNodeEntry.ConditionNode = append(circleNodeEntry.ConditionNode, c)
			}
		}
		circleNodeEntry.GetLoopEndNode = func() *core.Node {
			return nil
		}
		circleNodeEntry.SetLoopEndNode = func(node *core.Node, node2 *core.Node) {

		}
		loopEndNodeMap := map[*core.Node]*core.Node{}
		if mergeNode != nil {
			loopEndNodeMap[mergeNode] = mergeNode
			circleNodeEntry.GetLoopEndNode = func() *core.Node {
				return loopEndNodeMap[mergeNode]
			}
			circleNodeEntry.SetLoopEndNode = func(node1, node2 *core.Node) {
				loopEndNodeMap[node1] = node2
			}
		}
	}

	// Family B (merge-condition leak): the route-based DFS above marks any node reached by more than
	// one route as a merge and excludes it from ifNodes. A ConditionStatement that is also such a
	// control-flow join therefore never becomes an IfStatement and leaks into the output as a bare
	// `if (cond);`. When such a condition heads a clean single-entry-single-exit region -- both arms
	// reconverge at its immediate post-dominator -- and it is not a loop head or switch/try head, it
	// is a perfectly ordinary if and must be structured. The post-dominator gives a sound region exit
	// even though the head is itself a join (the forward dominator tree alone could not bound it).
	collectSESEMergeConditions(s, &ifNodes, mergeNodesSet, circleNodes)

	s.CircleEntryPoint = circleNodes
	s.IfNodes = ifNodes
	//for _, node := range circleNodes {
	//	for _, c := range s.DominatorMap[node] {
	//		if !node.CircleNodesSet.Has(c) {
	//			node.LoopEndNode = c
	//		}
	//	}
	//}
	return nil
}

// collectSESEMergeConditions augments ifNodes with merge-conditions (ConditionStatement nodes that
// the route-based scan flagged as control-flow joins) that head a clean single-entry-single-exit
// region. See the call site in ScanCoreInfo for the rationale. The trigger is deliberately
// conservative -- a clear post-dominator reconvergence and no loop/switch involvement -- so already
// well-structured methods are untouched and only the previously-leaking bare conditions are promoted.
func collectSESEMergeConditions(s *RewriteManager, ifNodes *[]*core.Node, mergeNodesSet *utils.Set[*core.Node], circleNodes []*core.Node) {
	merges := mergeNodesSet.List()
	if len(merges) == 0 {
		return
	}
	ifNodeSet := utils.NewSet[*core.Node]()
	ifNodeSet.AddList(*ifNodes)
	circleSet := utils.NewSet[*core.Node]()
	circleSet.AddList(circleNodes)

	postDom := s.postDominatorMap()

	for _, current := range sortNodesByID(merges) {
		if ifNodeSet.Has(current) {
			continue
		}
		if _, ok := current.Statement.(*statements.ConditionStatement); !ok {
			continue
		}
		// Skip anything tangled with a loop: loop heads and any node inside a detected circle are
		// handled by the loop rewriter, and treating a back-edge join as a plain if would be wrong.
		if circleSet.Has(current) {
			continue
		}
		inCircle := false
		for _, c := range circleNodes {
			if c.CircleNodesSet != nil && c.CircleNodesSet.Has(current) {
				inCircle = true
				break
			}
		}
		if inCircle {
			continue
		}
		if current.TrueNode == nil || current.FalseNode == nil {
			continue
		}
		tn := current.TrueNode()
		fn := current.FalseNode()
		if tn == nil || fn == nil {
			continue
		}
		// A self-referential post-dominator means a loop-like shape we must not treat as a plain if.
		exit := postDom[current]
		if exit == current {
			continue
		}
		// A nil post-dominator means one arm exits the method (return/throw) without reconverging.
		// That is still an ordinary if (the `if (!$assertionsDisabled && cond) throw ...` assert idiom
		// is the canonical case), handled fine by IfRewriter's end-node logic. But promoting it
		// unconditionally exposes order-sensitive structuring that regresses passing methods, so it is
		// gated behind aggressive mode: only a method that already failed conservatively takes this path.
		if exit == nil && !s.Aggressive {
			continue
		}
		// Degenerate condition whose both arms jump to the same node is not a real two-armed if.
		if tn == fn {
			continue
		}
		current.IsIf = true
		*ifNodes = append(*ifNodes, current)
		ifNodeSet.Add(current)
	}
}

func (s *RewriteManager) Rewrite() error {

	err := s.ScanCoreInfo()
	if err != nil {
		return err
	}
	// Reducibility must be measured on the pristine CFG, before RebuildLoopNode introduces do-while
	// wrapper nodes (Id 0) and later passes splice in break/continue edges — both distort dominance.
	s.refreshDominatorsShared()
	s.LoopRegionReducible = isReducibleCFG(s.RootNode, s.DominatorMap)
	err = RebuildLoopNode(s)
	if err != nil {
		return err
	}
	s.refreshDominatorsShared()
	partitionSharedLoopLatches(s)
	partitionSharedLoopSteps(s)
	nodeToRewriter := map[*core.Node]rewriterFunc{}
	keyNodes := []*core.Node{}
	for _, node := range s.WhileNode {
		nodeToRewriter[node] = LoopRewriter
		keyNodes = append(keyNodes, node)
	}
	for _, node := range s.SwitchNode {
		nodeToRewriter[node] = SwitchRewriter
		keyNodes = append(keyNodes, node)
	}
	for _, node := range s.IfNodes {
		nodeToRewriter[node] = IfRewriter
		keyNodes = append(keyNodes, node)
	}
	for _, node := range s.TryNodes {
		nodeToRewriter[node] = TryRewriter
		keyNodes = append(keyNodes, node)
	}

	lo.ForEach(WalkNodeToList(s.RootNode), func(item *core.Node, index int) {
		if v, ok := item.Statement.(*statements.MiddleStatement); ok {
			if v.Flag == "monitor_enter" {
				nodeToRewriter[item] = SynchronizeRewriter
				keyNodes = append(keyNodes, item)
			}
		}
	})
	switchOrder := s.TopologicalSortReverse(s.SwitchNode)
	for _, node := range switchOrder {
		err := SwitchRewriter1(s, node)
		if err != nil {
			return err
		}
		s.refreshDominatorsShared()
	}
	// When an enclosing switch seals escaping edges from a nested switch into
	// labelled breaks, an inner switch that previously observed competing
	// forward boundaries may now have a unique continuation. Re-check only
	// switches that did not yet prove a merge boundary.
	for _, node := range switchOrder {
		if node.SwitchHasProvedMerge {
			continue
		}
		node.SwitchPrepared = false
		err := SwitchRewriter1(s, node)
		if err != nil {
			return err
		}
		s.refreshDominatorsShared()
	}
	order := protectedSiblingRewriteOrder(s, s.TopologicalSortReverse(keyNodes))
	// Membership tests below run inside the per-node rewrite loop. The old linear
	// slices.Contains calls made a large method O(nodes²) before any rewriting
	// work; index the four manager node classes once instead.
	trySet := make(map[*core.Node]struct{}, len(s.TryNodes))
	for _, node := range s.TryNodes {
		trySet[node] = struct{}{}
	}
	ifSet := make(map[*core.Node]struct{}, len(s.IfNodes))
	for _, node := range s.IfNodes {
		ifSet[node] = struct{}{}
	}
	switchSet := make(map[*core.Node]struct{}, len(s.SwitchNode))
	for _, node := range s.SwitchNode {
		switchSet[node] = struct{}{}
	}
	whileSet := make(map[*core.Node]struct{}, len(s.WhileNode))
	for _, node := range s.WhileNode {
		whileSet[node] = struct{}{}
	}
	inSet := func(set map[*core.Node]struct{}, node *core.Node) bool {
		_, ok := set[node]
		return ok
	}
	loopJmpRewriterRecoed := map[*core.Node]struct{}{}
	processed := map[*core.Node]struct{}{}
	// Protected ranges are established by the parser and pre-rewrite
	// normalization; this loop cannot introduce one into a method that had
	// none. Check once instead of scanning the graph at every container.
	loopCacheAllowed := s.loopCacheSafe()

	// Topology-only loop bodies survive across rewrite steps; the snapshot
	// diff keeps entries whose loop region was untouched.
	s.loopBases = map[loopBodyKey]loopBaseEntry{}
	defer func() { s.loopBases = nil }()

	for i := 0; i < len(order); i++ {
		s.refreshDominatorsShared()
		node := order[i]
		if _, done := processed[node]; done {
			continue
		}

		// Loop bodies and exits are pure functions of the live graph while the
		// method has no protected ranges. The two scans below otherwise rebuild
		// every loop body for every container node; reuse the answers within
		// this rewrite step and drop them at the first mutation.
		var loopCache *loopAnalysisCache
		useLoopCache := func() {
			if loopCache == nil && loopCacheAllowed {
				loopCache = newLoopAnalysisCache()
			}
			s.loopCache = loopCache
		}
		dropLoopCache := func() {
			s.loopCache = nil
			loopCache = nil
		}
		isTry := inSet(trySet, node)
		// Protected retry branches need their loop exits before nested ifs
		// consume the graph. Other loops retain the existing inner-if order.
		materializeLoopExits := func(protectedRetryOnly bool) error {
			if isTry || inSet(ifSet, node) || inSet(switchSet, node) || inSet(whileSet, node) {
				useLoopCache()
				defer func() { s.loopCache = nil }()
				// An installed cache proves the method has no protected range,
				// so retry-continuation queries cannot match and would only
				// rescan every loop body.
				noProtected := s.loopCache != nil
				for j := i; j < len(order); j++ {
					n := order[j]
					if inSet(whileSet, n) && (loopOwnsRewriteNodeWith(s, n, node, s.ownsNode) || (protectedRetryOnly && !noProtected && protectedRetryContinuationOwnsRewriteNode(s, n, node)) || (!protectedRetryOnly && s.LoopRegionReducible && len(n.Next) > 0 && s.searchLoopEnd(n, n.Next[0], true) == node)) {
						if protectedRetryOnly && !noProtected && !loopHasProvedProtectedRetry(s, n) {
							continue
						}
						if isTry && (len(n.Next) == 0 || (n.Next[0] != node && !loopHeaderGuardsTry(s, n, node)) || (hasSharedCatchEntry(node) && !loopHasProvedProtectedRetry(s, n))) {
							continue
						}
						if _, ok := loopJmpRewriterRecoed[n]; ok {
							// An earlier pass can see no normal boundary
							// until a nested terminal loop has been wrapped.
							// Materialize newly exposed exits before this
							// continuation becomes an opaque IfStatement.
							if protectedRetryOnly || len(n.Next) == 0 || slices.Contains(n.Next, node) {
								continue
							}
							end := s.searchLoopEnd(n, n.Next[0], s.LoopRegionReducible)
							// A loop that already owns this continuation needs no
							// second pass. A loop whose earlier pass saw no exit at
							// all (a sibling nested loop was still cyclic, so no
							// normal boundary was provable) and which now has one
							// must materialize it exactly once, whether or not that
							// boundary is itself a container awaiting rewrite.
							newlyExposed := len(n.Next) == 1 && end != nil && !slices.Contains(n.Next, end)
							if end != node && !newlyExposed {
								continue
							}
						}
						err := LoopJmpRewriter(s, n)
						if err != nil {
							return err
						}
						loopJmpRewriterRecoed[n] = struct{}{}
						dropLoopCache()
						s.refreshDominatorsShared()
						break
					}
				}
			}
			return nil
		}
		if err := materializeLoopExits(true); err != nil {
			return err
		}
		// Family B (merge-condition inside a container body): TryRewriter (and, in aggressive mode,
		// IfRewriter) collects its body's statements via a dominator walk WITHOUT recursively
		// structuring them, so any if-node that lives in the body must be turned into an IfStatement
		// BEFORE the container runs. The reverse-topo order normally guarantees inner-first, but a
		// body entry that is also a control-flow join (a merge-condition) is dominated by a node
		// OUTSIDE the container, so it sorts AFTER the container and would be grabbed raw -> leaked as
		// a bare `if(cond);`. Pre-structure those pending inner if-nodes here.
		//
		// For try containers this runs unconditionally (the try body's linear collection genuinely
		// needs it and it is zero-regression). Extending it to if containers regressed passing
		// methods catastrophically when applied globally (5->318), so it is gated behind aggressive
		// mode: only a method that already failed conservatively takes the if-container path.
		isAggrIf := s.Aggressive && inSet(ifSet, node)
		preStructureTries := isTry
		if isTry || isAggrIf {
			var preStructureInner func(owner *core.Node, ownerIsTry bool, depth int) error
			preStructureInner = func(owner *core.Node, ownerIsTry bool, depth int) error {
				if depth > 32 {
					return nil
				}
				allowTry := ownerIsTry && preStructureTries
				body := s.containerBodyNodeSet(owner)
				for k := i + 1; k < len(order); k++ {
					cand := order[k]
					if _, done := processed[cand]; done || cand == owner || !body[cand] {
						continue
					}
					candIsIf := inSet(ifSet, cand)
					candIsTry := allowTry && inSet(trySet, cand)
					if !candIsIf && !candIsTry {
						continue
					}
					if candIsTry {
						if err := preStructureInner(cand, true, depth+1); err != nil {
							return err
						}
					} else if s.Aggressive {
						if err := preStructureInner(cand, false, depth+1); err != nil {
							return err
						}
					}
					s.refreshDominatorsShared()
					if err := nodeToRewriter[cand](s, cand); err != nil {
						return err
					}
					processed[cand] = struct{}{}
					s.refreshDominatorsShared()
					body = s.containerBodyNodeSet(owner)
				}
				return nil
			}
			if err := preStructureInner(node, isTry, 0); err != nil {
				return err
			}
			// Rewriter calls above may have changed statements or edges inside this
			// container; loop answers collected before them are stale.
			dropLoopCache()
		}

		if err := materializeLoopExits(false); err != nil {
			return err
		}
		err := nodeToRewriter[node](s, node)
		if err != nil {
			return err
		}
		processed[node] = struct{}{}
	}
	return nil
}

// containerBodyNodeSet returns the set of nodes a container node (try / if) collects as its body via
// the dominator walk used by TryRewriter.getBody and IfRewriter.getBody: each successor plus the
// nodes reachable from it through dominator edges. It is used to find inner if-nodes that must be
// structured before the container is rewritten.
func (s *RewriteManager) containerBodyNodeSet(containerNode *core.Node) map[*core.Node]bool {
	set := map[*core.Node]bool{}
	for _, start := range containerNode.Next {
		core.WalkGraph[*core.Node](start, func(n *core.Node) ([]*core.Node, error) {
			set[n] = true
			var next []*core.Node
			for _, c := range n.Next {
				if slices.Contains(s.DominatorMap[n], c) {
					next = append(next, c)
				}
			}
			return next, nil
		})
	}
	return set
}

func (s *RewriteManager) TopologicalSortReverse(nodes []*core.Node) []*core.Node {
	order := []*core.Node{}
	nodesMap := map[*core.Node]struct{}{}
	for _, node := range nodes {
		nodesMap[node] = struct{}{}
	}
	core.WalkGraph[*core.Node](s.RootNode, func(node *core.Node) ([]*core.Node, error) {
		if _, ok := nodesMap[node]; ok {
			order = append(order, node)
		}
		return s.DominatorMap[node], nil
	})
	slices.Reverse(order)
	return order
}
func (s *RewriteManager) DumpDominatorTree() {
	var sb strings.Builder
	sb.WriteString("digraph G {\n")
	toString := func(node *core.Node) string {
		s := strings.Replace(node.Statement.String(&class_context.ClassContext{}), "\"", "", -1)
		s = strings.Replace(s, "\n", " ", -1)
		return s
	}
	for node, dom := range s.DominatorMap {
		for _, n := range dom {
			sb.WriteString(fmt.Sprintf("\"%d%s\" -> \"%d%s\"\n", node.Id, toString(node), n.Id, toString(n)))
		}
	}
	sb.WriteString("}\n")
	println(sb.String())
}
