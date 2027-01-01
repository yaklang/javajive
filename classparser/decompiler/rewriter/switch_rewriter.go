package rewriter

import (
	"fmt"

	"slices"
	"sort"
	"strings"

	"github.com/samber/lo"
	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/utils"
	"github.com/yaklang/javajive/internal/omap"
	utils2 "github.com/yaklang/javajive/internal/utils"
)

type switchBreakEdge struct{ owner, source, destination *core.Node }

// renderHead returns the first rendered token of a statement (best effort, no context), used to
// classify control-flow leaves (break/continue/return/throw/goto) emitted as CustomStatements.
func renderHead(st statements.Statement) string {
	if st == nil {
		return ""
	}
	// The builtin throw's sealed renderer always starts with this keyword.
	// Classifying its control flow must not render its operand: that can emit
	// an entire anonymous class and repeat invocation proofs during CFG scans.
	if custom, ok := st.(*statements.CustomStatement); ok {
		if _, known := custom.SourceAssignmentForward(); known {
			return ""
		}
		if kind, _, known := custom.SourceTransferProtocol(); known {
			return kind
		}
		if _, known := custom.SourceThrowOperand(); known {
			return "throw"
		}
	}
	s := strings.TrimSpace(st.String(&class_context.ClassContext{}))
	if idx := strings.IndexAny(s, " \t\n;"); idx >= 0 {
		s = s[:idx]
	}
	return s
}

// isBreakStatement reports whether st is a bare `break` (the leaf used to exit a switch). A break is
// the only abrupt-completion leaf that makes its enclosing switch "complete normally" (control reaches
// the statement after the switch); continue/return/throw transfer control elsewhere.
func isBreakStatement(st statements.Statement) bool {
	if custom, ok := st.(*statements.CustomStatement); ok {
		if _, known := custom.SourceAssignmentForward(); known {
			return false
		}
		if _, known := custom.SourceThrowOperand(); known {
			return false
		}
		if kind, label, known := custom.SourceTransferProtocol(); known {
			return kind == "break" && label == ""
		}
	}
	return st != nil && strings.TrimSpace(st.String(&class_context.ClassContext{})) == "break"
}

// Unlike conservative loop-pruning queries, switch completion needs a break
// owned by this exact lexical switch: an unlabeled break not nested inside an
// inner switch/loop, or a labelled break targeting this switch's own label.
// Conditionals, monitors and catch regions introduce no break owner of their own.
func switchBodyHasOwnedBreak(body []statements.Statement, switchLabel string, directlyInSwitch bool) bool {
	for _, st := range body {
		switch s := st.(type) {
		case *statements.CustomStatement:
			if kind, label, known := s.SourceTransferProtocol(); known {
				if kind == "break" && (label == "" && directlyInSwitch || switchLabel != "" && label == switchLabel) {
					return true
				}
			} else if directlyInSwitch && isBreakStatement(s) {
				return true
			}
		case *statements.IfStatement:
			if switchBodyHasOwnedBreak(s.IfBody, switchLabel, directlyInSwitch) || switchBodyHasOwnedBreak(s.ElseBody, switchLabel, directlyInSwitch) {
				return true
			}
		case *statements.TryCatchStatement:
			if switchBodyHasOwnedBreak(s.TryBody, switchLabel, directlyInSwitch) {
				return true
			}
			for _, branch := range s.CatchBodies {
				if switchBodyHasOwnedBreak(branch, switchLabel, directlyInSwitch) {
					return true
				}
			}
		case *statements.SynchronizedStatement:
			if switchBodyHasOwnedBreak(s.Body, switchLabel, directlyInSwitch) {
				return true
			}
		case *statements.LabeledBlockStatement:
			if switchBodyHasOwnedBreak(s.Body, switchLabel, directlyInSwitch) {
				return true
			}
		case *statements.SwitchStatement:
			if switchLabel != "" {
				for _, arm := range s.Cases {
					if arm != nil && switchBodyHasOwnedBreak(arm.Body, switchLabel, false) {
						return true
					}
				}
			}
		case *statements.DoWhileStatement:
			if switchLabel != "" && switchBodyHasOwnedBreak(s.Body, switchLabel, false) {
				return true
			}
		case *statements.WhileStatement:
			if switchLabel != "" && switchBodyHasOwnedBreak(s.Body, switchLabel, false) {
				return true
			}
		case *statements.ForStatement:
			if switchLabel != "" && switchBodyHasOwnedBreak(s.SubStatements, switchLabel, false) {
				return true
			}
		}
		if !statementCompletesNormally(st) {
			break
		}
	}
	return false
}

// isTerminatorStatement reports whether st abruptly completes (does not fall off its end into the
// following statement): return/throw and the break/continue/goto leaves.
func isTerminatorStatement(st statements.Statement) bool {
	if _, ok := st.(*statements.ReturnStatement); ok {
		return true
	}
	switch renderHead(st) {
	case "break", "continue", "return", "throw", "goto":
		return true
	}
	return false
}

// switchCompletesNormally reports whether control can reach the point immediately after sw (i.e. some
// path leaves the switch by breaking or by falling off the end of a case body). It returns false only
// when sw is exhaustive (has a default) and every arm transfers control away (return/throw/continue)
// so nothing can reach the post-switch point. This gates the nested-switch break repair so we never
// append an unreachable `break` after a switch whose arms all return.
func switchCompletesNormally(sw *statements.SwitchStatement) bool {
	if sw == nil {
		return false
	}
	hasDefault := false
	for _, c := range sw.Cases {
		if c.IsDefault {
			hasDefault = true
			break
		}
	}
	if !hasDefault {
		return true // an unmatched value falls through past the switch.
	}
	for i, c := range sw.Cases {
		if switchBodyHasOwnedBreak(c.Body, sw.Label, true) {
			// A nested conditional or inner switch/loop can break to this switch before the arm's final return.
			return true
		}
		if len(c.Body) == 0 {
			if i == len(sw.Cases)-1 {
				return true
			}
			continue // a grouped label uses the following nonempty body.
		}
		if i == len(sw.Cases)-1 && bodyCompletesNormally(c.Body) {
			return true // Earlier bodies fall through to the next label, not out of the switch.
		}
	}
	return false
}

// Compound statements can terminate every path too. Checking only their first
// rendered token mistakes `if (...) return; else return;` for fall-through.
func statementCompletesNormally(st statements.Statement) bool {
	switch s := st.(type) {
	case *statements.IfStatement:
		return bodyCompletesNormally(s.IfBody) || bodyCompletesNormally(s.ElseBody)
	case *statements.SwitchStatement:
		return switchCompletesNormally(s)
	case *statements.TryCatchStatement:
		if bodyCompletesNormally(s.TryBody) {
			return true
		}
		for _, body := range s.CatchBodies {
			if bodyCompletesNormally(body) {
				return true
			}
		}
		return false
	}
	return !isTerminatorStatement(st)
}

func bodyCompletesNormally(body []statements.Statement) bool {
	for _, st := range body {
		if !statementCompletesNormally(st) {
			return false
		}
	}
	return true
}

// sharedSwitchTailCompletes requires every normally completing tail path to
// leave a nested switch. Conditional wrapping does not change the destination
// of javac's coalesced inner/outer break; unrelated fall-through paths do.
// Abrupt arms need no extra transfer, and empty arms are not exit evidence.
func sharedSwitchTailCompletes(st statements.Statement) bool {
	switch s := st.(type) {
	case *statements.SwitchStatement:
		return switchCompletesNormally(s)
	case *statements.IfStatement:
		normal := false
		for _, body := range [][]statements.Statement{s.IfBody, s.ElseBody} {
			if !bodyCompletesNormally(body) {
				continue
			}
			normal = true
			if len(body) == 0 || !sharedSwitchTailCompletes(body[len(body)-1]) {
				return false
			}
		}
		return normal
	default:
		return false
	}
}

// caseBodyExitNodes collects the EXIT targets of the case body rooted at startNode, using the same
// idom-child walk SwitchRewriter itself uses to delimit a case body: a successor that is an immediate
// dominator child of the current node belongs to the body, any other successor is an EXIT (a break /
// goto out of the case). The returned set is the nodes this case "breaks to". startSwitchNode bounds
// the walk exactly as the body collection later does.
func caseBodyExitNodes(manager *RewriteManager, startSwitchNode, startNode *core.Node) map[*core.Node]struct{} {
	return caseBodyExitNodesWithDomSet(manager, startSwitchNode, startNode, nil)
}

func caseBodyExitNodesWithDomSet(
	manager *RewriteManager,
	startSwitchNode, startNode *core.Node,
	switchDomSet map[*core.Node]struct{},
) map[*core.Node]struct{} {
	exits := map[*core.Node]struct{}{}
	if startNode == nil {
		return exits
	}
	_ = core.WalkGraph[*core.Node](startNode, func(n *core.Node) ([]*core.Node, error) {
		if n == startNode {
			if switchDomSet != nil {
				if _, ok := switchDomSet[n]; !ok {
					return nil, nil
				}
			} else if !slices.Contains(manager.DominatorMap[startSwitchNode], n) {
				return nil, nil
			}
		}
		var next []*core.Node
		domChildren := manager.DominatorMap[n]
		for _, nx := range n.Next {
			if slices.Contains(domChildren, nx) {
				next = append(next, nx)
			} else {
				exits[nx] = struct{}{}
			}
		}
		return next, nil
	})
	return exits
}

type switchCaseExitSummary struct {
	exitsByStart map[*core.Node]map[*core.Node]struct{}
	exitCounts   map[*core.Node]int
}

func buildSwitchCaseExitSummary(manager *RewriteManager, switchNode *core.Node, caseStarts []*core.Node) *switchCaseExitSummary {
	summary := &switchCaseExitSummary{
		exitsByStart: make(map[*core.Node]map[*core.Node]struct{}, len(caseStarts)),
		exitCounts:   make(map[*core.Node]int),
	}
	if manager == nil || switchNode == nil {
		return summary
	}
	var switchDomSet map[*core.Node]struct{}
	if domChildren := manager.DominatorMap[switchNode]; len(domChildren) > 8 {
		switchDomSet = make(map[*core.Node]struct{}, len(domChildren))
		for _, c := range domChildren {
			switchDomSet[c] = struct{}{}
		}
	}
	for _, s := range caseStarts {
		if s == nil {
			continue
		}
		if _, seen := summary.exitsByStart[s]; seen {
			continue
		}
		exits := caseBodyExitNodesWithDomSet(manager, switchNode, s, switchDomSet)
		summary.exitsByStart[s] = exits
		for exit := range exits {
			summary.exitCounts[exit]++
		}
	}
	return summary
}

func (s *switchCaseExitSummary) countOtherCasesExitingTo(cand *core.Node) int {
	if s == nil || cand == nil {
		return 0
	}
	cnt := s.exitCounts[cand]
	if exits, ok := s.exitsByStart[cand]; ok {
		if _, selfExits := exits[cand]; selfExits {
			cnt--
		}
	}
	return cnt
}

func (s *switchCaseExitSummary) caseExits(manager *RewriteManager, switchNode, start *core.Node) map[*core.Node]struct{} {
	if s != nil {
		if exits, ok := s.exitsByStart[start]; ok {
			return exits
		}
	}
	return caseBodyExitNodes(manager, switchNode, start)
}

// countOtherCasesExitingTo counts how many case bodies OTHER than the one rooted at cand exit (break /
// goto) to cand. A switch's post-switch merge point that happens to also be the start node of an
// EMPTY case (`case K: break;`, whose only bytecode is `goto merge`, so after goto-folding its start
// IS the merge) is reached by >=2 sibling case bodies that break to it; a genuine case body, by
// contrast, is reached at most by the single physically-preceding case that falls through into it.
// Counting DISTINCT sibling cases (not raw predecessor edges) avoids over-counting a single case that
// jumps to the merge from two spots (an if-branch plus the trailing goto).
func countOtherCasesExitingTo(manager *RewriteManager, switchNode, cand *core.Node, caseStarts []*core.Node) int {
	if cand == nil {
		return 0
	}
	cnt := 0
	seen := map[*core.Node]bool{}
	for _, s := range caseStarts {
		if s == nil || s == cand || seen[s] {
			continue
		}
		// Grouped labels share one body. Counting that body twice would make
		// a genuine fall-through target look like a multi-arm exit.
		seen[s] = true
		if _, ok := caseBodyExitNodes(manager, switchNode, s)[cand]; ok {
			cnt++
		}
	}
	return cnt
}

// nonAdjacentCaseExitsToDefault reports whether a non-default case exits to
// default across at least one physically intervening distinct case body.
// Java source cannot fall through over another case into default, so that
// edge witnesses an explicit `break;` targeting an empty-default post-switch
// continuation.
func nonAdjacentCaseExitsToDefault(
	manager *RewriteManager,
	switchNode, defTarget *core.Node,
	switchData []any,
	caseMap *omap.OrderedMap[switchLabel, *core.Node],
) bool {
	return nonAdjacentCaseExitsToDefaultWithSummary(manager, switchNode, defTarget, switchData, caseMap, nil)
}

func nonAdjacentCaseExitsToDefaultWithSummary(
	manager *RewriteManager,
	switchNode, defTarget *core.Node,
	switchData []any,
	caseMap *omap.OrderedMap[switchLabel, *core.Node],
	summary *switchCaseExitSummary,
) bool {
	if manager == nil || switchNode == nil || defTarget == nil || caseMap == nil || len(switchData) < 4 {
		return false
	}
	offsets, ok := switchData[2].(*omap.OrderedMap[int, int32])
	if !ok || offsets == nil {
		return false
	}
	defInfo, ok := switchData[3].(statements.SwitchDefault)
	if !ok {
		return false
	}
	defOffset := int(defInfo.Offset)
	targetMaxOffset := map[*core.Node]int{}
	caseMap.ForEachReadOnly(func(lbl switchLabel, tgt *core.Node) bool {
		if lbl.Default || tgt == nil || tgt == defTarget {
			return true
		}
		if off, found := offsets.Get(int(lbl.Value)); found {
			o := int(off)
			if cur, exists := targetMaxOffset[tgt]; !exists || o > cur {
				targetMaxOffset[tgt] = o
			}
		}
		return true
	})
	for s, sOff := range targetMaxOffset {
		if sOff >= defOffset {
			continue
		}
		if _, exitsToDef := summary.caseExits(manager, switchNode, s)[defTarget]; !exitsToDef {
			continue
		}
		for other, otherOff := range targetMaxOffset {
			if other != s && sOff < otherOff && otherOff < defOffset {
				return true
			}
		}
	}
	return false
}

// A join also used by an empty case can have just ONE other case body: e.g.
// grouped allowed characters versus a default validation branch. Counting two
// other bodies misses that loop latch. Raw GOTO entries distinguish an empty
// case from a real fall-through label, whose body must remain inside switch.
func switchCaseHasOnlyJumpEntries(node, candidate *core.Node, cases *omap.OrderedMap[switchLabel, *core.Node]) bool {
	found, onlyJumps := false, true
	cases.ForEach(func(label switchLabel, target *core.Node) bool {
		if target == candidate {
			found = true
			onlyJumps = onlyJumps && !label.Default && node.SwitchJumpOnlyCases[int(label.Value)]
		}
		return true
	})
	return found && onlyJumps
}

// switchJumpOnlyTargets computes switchCaseHasOnlyJumpEntries for every case
// target in one pass. Callers that test more than one candidate previously
// rescanned the whole case map per target, which is O(cases²) and rebuilds the
// ordered-map key/value snapshot on every test.
func switchJumpOnlyTargets(node *core.Node, cases *omap.OrderedMap[switchLabel, *core.Node]) map[*core.Node]bool {
	if node == nil || cases == nil {
		return nil
	}
	only := make(map[*core.Node]bool, cases.Len())
	cases.ForEachReadOnly(func(label switchLabel, target *core.Node) bool {
		if target == nil {
			return true
		}
		jumpOnly := !label.Default && node.SwitchJumpOnlyCases[int(label.Value)]
		if previous, exists := only[target]; exists {
			only[target] = previous && jumpOnly
		} else {
			only[target] = jumpOnly
		}
		return true
	})
	return only
}

// switchOnlyEntry is the memoized result of switchNodeJumpOnlyTargets. The ok
// flag distinguishes "not derivable" from "empty target set".
type switchOnlyEntry struct {
	targets map[*core.Node]bool
	ok      bool
}

// switchOnlyCache memoizes switchNodeJumpOnlyTargets for one RewriteManager.
// The analyzer builds SwitchCases/SwitchJumpOnlyCases once and no rewrite pass
// mutates them, so the derived map is valid for the manager's lifetime. The
// loop-exit search consults it for every switch in a body on every query.
type switchOnlyCache struct {
	entries map[*core.Node]switchOnlyEntry
}

func (c *switchOnlyCache) targets(node *core.Node, middle *statements.MiddleStatement) (map[*core.Node]bool, bool) {
	if c == nil {
		return switchNodeJumpOnlyTargets(node, middle)
	}
	if entry, found := c.entries[node]; found {
		return entry.targets, entry.ok
	}
	targets, ok := switchNodeJumpOnlyTargets(node, middle)
	if c.entries == nil {
		c.entries = make(map[*core.Node]switchOnlyEntry)
	}
	c.entries[node] = switchOnlyEntry{targets: targets, ok: ok}
	return targets, ok
}

// switchNodeJumpOnlyTargets derives the same per-target property straight from
// the prepared switch tables, avoiding a throwaway label-keyed OrderedMap for
// every loop-exit query.
func switchNodeJumpOnlyTargets(node *core.Node, middle *statements.MiddleStatement) (map[*core.Node]bool, bool) {
	if node == nil {
		return nil, false
	}
	only := map[*core.Node]bool{}
	add := func(label switchLabel, target *core.Node) {
		if target == nil {
			return
		}
		jumpOnly := !label.Default && node.SwitchJumpOnlyCases[int(label.Value)]
		if previous, exists := only[target]; exists {
			only[target] = previous && jumpOnly
		} else {
			only[target] = jumpOnly
		}
	}
	if node.SwitchCases != nil {
		node.SwitchCases.ForEachReadOnly(func(value int, target *core.Node) bool {
			add(switchLabel{Value: int32(value)}, target)
			return true
		})
		if node.SwitchDefault != nil {
			add(switchLabel{Default: true}, node.SwitchDefault)
		}
		return only, true
	}
	if middle == nil {
		return nil, false
	}
	data, ok := middle.Data.([]any)
	if !ok {
		return nil, false
	}
	cases, err := switchCaseNodes(data, node)
	if err != nil {
		return nil, false
	}
	cases.ForEachReadOnly(func(label switchLabel, target *core.Node) bool {
		add(label, target)
		return true
	})
	return only, true
}

// Dominance alone cannot identify a switch continuation also reached by an
// enclosing if arm. Prove a unique forward boundary shared by distinct case
// bodies. A label remains a label (real fall-through); terminal returns were
// already isolated above. Only switch-owned predecessors become break leaves.
func externalSharedSwitchContinuation(manager *RewriteManager, owner *core.Node, starts []*core.Node) *core.Node {
	return externalSharedSwitchContinuationWithSummary(manager, owner, starts, nil)
}

func externalSharedSwitchContinuationWithSummary(
	manager *RewriteManager,
	owner *core.Node,
	starts []*core.Node,
	summary *switchCaseExitSummary,
) *core.Node {
	if manager == nil || owner == nil || !owner.HasOriginPC || len(starts) > 256 {
		return nil
	}
	labels := map[*core.Node]bool{}
	for _, start := range starts {
		labels[start] = true
	}
	counts := map[*core.Node]int{}
	seen := map[*core.Node]bool{}
	for _, start := range starts {
		if start == nil || seen[start] {
			continue
		}
		seen[start] = true
		for exit := range summary.caseExits(manager, owner, start) {
			if exit == nil || labels[exit] || IsEndNode(exit) || exit.IsCatchStart || !exit.HasOriginPC || exit.OriginPC <= owner.OriginPC || manager.ownsNode(owner, exit) {
				continue
			}
			counts[exit]++
		}
	}
	// Require a UNIQUE non-dominated forward exit target across all case bodies.
	// When another distinct forward exit exists (even with count == 1, such as a
	// default arm continuing to an enclosing if's post-if join while other arms
	// jump directly to an enclosing switch's merge), the higher-count target is
	// not a proved continuation of this inner switch.
	if len(counts) != 1 {
		return nil
	}
	var candidate *core.Node
	for target, count := range counts {
		if count >= 2 {
			candidate = target
		}
	}
	// Two escaping cases do not make an enclosing loop's update the join of
	// this switch. Compare nearest natural-loop owners independently: an
	// inner switch must keep its value join before the outer continuation.
	if candidate != nil && (len(manager.WhileNode) != 0 || owner.IsInCircle || candidate.IsInCircle) {
		loop, known := nearestSwitchContinuationLoop(manager, owner)
		other, otherKnown := nearestSwitchContinuationLoop(manager, candidate)
		if !known || !otherKnown || loop != other || loop == nil && (owner.IsInCircle || candidate.IsInCircle) {
			return nil
		}
	}
	return candidate
}

func SwitchRewriter1(manager *RewriteManager, node *core.Node) error {
	if node.SwitchPrepared {
		return nil
	}
	splitExternalSharedSwitchReturns(manager, node)
	// manager.DominatorMap = GenerateDominatorTree(manager.RootNode)
	// manager.DumpDominatorTree()
	middleStatement := node.Statement.(*statements.MiddleStatement)
	switchData := middleStatement.Data.([]any)
	caseMap, err := switchCaseNodes(switchData, node)
	if err != nil {
		return err
	}
	startNodes := caseMap.Values()
	endNodes := utils.NodeFilter(manager.DominatorMap[node], func(node *core.Node) bool {
		if v, ok := node.Statement.(*statements.MiddleStatement); ok && (v.Flag == "end" || v.Flag == "start") {
			return false
		}
		return !slices.Contains(startNodes, node)
	})
	//node.RemoveAllNext()
	// Set.List() iterates a Go map; the next block picks endNodes[:1] as the switch merge point, so an
	// unsorted order makes merge-node selection (and the whole post-switch structuring) non-deterministic.
	endNodes = sortNodesByID(utils2.NewSet[*core.Node](endNodes).List())
	domJoins := endNodes
	if len(endNodes) > 1 {
		// Multiple joins can be a normal case continuation followed by the
		// enclosing loop step. Allocation IDs are unrelated to that order.
		if first := firstSwitchJoin(manager, node, endNodes); first != nil {
			endNodes = []*core.Node{first}
		} else {
			endNodes = endNodes[:1]
		}
	}
	var mergeNode *core.Node
	if len(endNodes) == 1 {
		mergeNode = endNodes[0]
	}
	exitSummary := buildSwitchCaseExitSummary(manager, node, startNodes)
	// An enclosing condition can bypass this switch to its unmatched-value
	// continuation. That exact shared CFG edge is still a normal switch exit,
	// even when all explicit cases return and none contributes a break edge.
	// Keep the common expression after the condition; do not copy its effects
	// into a default arm or let dominance-based collection discard it.
	def := caseMap.GetMust(switchLabel{Default: true})
	promoteDefault := externalSharedSwitchDefaultContinuation(manager, node, def) ||
		def != nil && (exitSummary.countOtherCasesExitingTo(def) >= 2 ||
			(!def.IsCatchStart && !def.IsCircle && manager.ownsNode(node, def) && nonAdjacentCaseExitsToDefaultWithSummary(manager, node, def, switchData, caseMap, exitSummary)))
	// A switch can have a common tail reached by >=2 cases (mergeNode) that
	// then flows into the default target (def), while default (and/or other
	// cases) skips mergeNode to jump directly to def. Even when the switch
	// dominates def, def is a post-tail continuation rather than an ordinary
	// case body: wrap switch + mergeNode in a labeled forwardRegion exiting to
	// def so bypassing labels emit labeled breaks instead of duplicating def or
	// falling into mergeNode.
	sharedTail := mergeNode != nil && def != nil && def != mergeNode && !def.IsCatchStart && !def.IsCircle &&
		exitSummary.countOtherCasesExitingTo(mergeNode) >= 2 && switchTailReaches(manager, node, mergeNode, def)
	if !sharedTail && encodeSwitchSharedInternalRegionsWithSummary(manager, node, startNodes, def, promoteDefault, domJoins, exitSummary) {
		node.SwitchHasProvedMerge = true
		node.MergeNode = nil
		node.SwitchPrepared = true
		return nil
	}
	if sharedTail {
		// The default skips the shared tail. Give this bypass its own lexical
		// destination before detaching the ordinary case-to-tail edges.
		region := manager.primaryForwardRegion(node)
		if region == nil || region.exit != def {
			region = manager.insertForwardRegion(node, &forwardRegion{exit: def, label: manager.NewLoopLabel()})
		}
		for _, src := range slices.Clone(def.Source) {
			if !manager.ownsNode(node, src) || src == mergeNode || manager.ownsNode(mergeNode, src) || encodedJumpTo(src, def) {
				continue
			}
			jump := manager.NewNode(statements.NewSourceTransferStatement("break", region.label))
			jump.AddNext(def)
			jump.EncodedJumps = map[*core.Node]bool{def: true}
			replaceNextInPlace(src, def, jump)
		}
	} else if promoteDefault {
		mergeNode = def
		node.SwitchEmptyDefaultMerge = true
	}
	if mergeNode == nil {
		// Bug K (default form): an EMPTY `default` whose target is the switch's natural exit/merge.
		if defNode := caseMap.GetMust(switchLabel{Default: true}); defNode != nil {
			breakingPreds := 0
			for _, src := range defNode.Source {
				if src == node || !slices.Contains(manager.DominatorMap[node], src) {
					continue
				}
				if len(src.Next) == 1 && src.Next[0] == defNode {
					breakingPreds++
				}
			}
			if breakingPreds >= 2 {
				mergeNode = defNode
				node.SwitchEmptyDefaultMerge = true
			}
		}
	}
	if mergeNode == nil && node.SwitchEmptyCaseMerge && node.SwitchEmptyCaseMergeNode != nil {
		// Re-entrant call: the empty-case merge was resolved on a prior pass and the case `break`s were
		// already inserted, so the structure no longer re-derives it (unlike an empty default, whose
		// merge equals the explicit default target and is restored by the generic fallback below). Reuse the saved node
		// before that fallback wrongly promotes the default/throw node to the merge.
		mergeNode = node.SwitchEmptyCaseMergeNode
	}
	if mergeNode == nil {
		// An empty case can jump directly to the switch continuation.
		jumpOnly := switchJumpOnlyTargets(node, caseMap)
		var best *core.Node
		bestCnt := 0
		defTarget := caseMap.GetMust(switchLabel{Default: true})
		caseMap.ForEach(func(k switchLabel, cand *core.Node) bool {
			if cand == nil {
				return true
			}
			c := exitSummary.countOtherCasesExitingTo(cand)
			isJumpOnly := jumpOnly[cand]
			if !isJumpOnly && k.Default && cand == defTarget &&
				!cand.IsCatchStart && !cand.IsCircle && manager.ownsNode(node, cand) {
				if node.SwitchJumpOnlyDefault {
					allJump := true
					caseMap.ForEachReadOnly(func(lbl switchLabel, tgt *core.Node) bool {
						if tgt == cand && !lbl.Default && !node.SwitchJumpOnlyCases[int(lbl.Value)] {
							allJump = false
							return false
						}
						return true
					})
					isJumpOnly = allJump
				}
				if !isJumpOnly && c == 1 && nonAdjacentCaseExitsToDefaultWithSummary(manager, node, cand, switchData, caseMap, exitSummary) {
					isJumpOnly = true
				}
			}
			if (c >= 2 || (c == 1 && isJumpOnly)) && c > bestCnt {
				best = cand
				bestCnt = c
			}
			return true
		})
		if best != nil {
			mergeNode = best
			if best == caseMap.GetMust(switchLabel{Default: true}) {
				node.SwitchEmptyDefaultMerge = true
			} else {
				node.SwitchEmptyCaseMerge = true
				node.SwitchEmptyCaseMergeNode = best
			}
		}
	}
	if !sharedTail {
		if shared := externalSharedSwitchContinuationWithSummary(manager, node, startNodes, exitSummary); shared != nil {
			mergeNode = shared
		}
	}
	if mergeNode != nil {
		node.SwitchHasProvedMerge = true
		allSources := slices.Clone(mergeNode.Source)
		owned := map[*core.Node]bool{}
		pending := slices.Clone(startNodes)
		for len(pending) > 0 {
			n := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if n == nil || n == node || n == mergeNode || sharedTail && n == def || owned[n] || !manager.ownsNode(node, n) {
				continue
			}
			owned[n] = true
			for _, next := range n.Next {
				if !encodedJumpTo(n, next) {
					pending = append(pending, next)
				}
			}
		}
		for _, source := range allSources {
			// The switch's own edge into the merge needs no `break` leaf and, crucially, must be left in
			// place: when the merge IS an empty non-default case target (Base64 EOF `case 0: goto merge`)
			// it sits at a fixed index in node.Next, and caseToIndexMap (captured at parse time) maps
			// every case value to that index. The previous mergeNode.RemoveAllSource() + node.AddNext()
			// removed the switch->merge edge and re-appended it at the END, shifting node.Next and making
			// every case render the NEXT case's body (case 0 got case 1's body, default got the tail) -
			// the off-by-one that put the `throw` on a real case and the post-switch tail in `default`.
			// Only detach the real case bodies that fall/jump out of the switch and give them a break.
			if source == node {
				continue
			}
			// Preserve forward jumps from outside the switch that share its continuation.
			if !owned[source] || !manager.ownsNode(node, source) {
				continue
			}
			// Any predecessor equal to or dominated by mergeNode is a back-edge
			// of a loop headed at mergeNode (control has already left this
			// switch), never a case body exiting the switch. Rewriting it into
			// a break leaf would sever that post-switch loop's back-edge.
			if source == mergeNode || manager.ownsNode(mergeNode, source) {
				continue
			}
			breakLabel := ""
			if switchBreakNeedsLabel(manager, node, source, mergeNode) {
				if node.SwitchLabel == "" {
					node.SwitchLabel = manager.NewSwitchLabel()
				}
				breakLabel = node.SwitchLabel
			}
			transfer := statements.NewSourceTransferStatement("break", breakLabel)
			breakNode := manager.NewNode(transfer)
			if manager.switchBreaks == nil {
				manager.switchBreaks = map[*statements.CustomStatement]switchBreakEdge{}
			}
			manager.switchBreaks[transfer] = switchBreakEdge{owner: node, source: source, destination: mergeNode}
			if breakLabel != "" {
				breakNode.IsJmp = true
			}
			// Keep the semantic destination after replacing the edge with a
			// printable break leaf. Enclosing-loop analysis still needs it.
			manager.setHideNext(breakNode, mergeNode)
			// Splice the break leaf in at the merge edge's ORIGINAL position instead of remove+append.
			// A case body that breaks to the merge via a ConditionStatement (the String-switch
			// `if (s.equals(k)) var=i;` guard reaches the dispatch switch on its FALSE edge) keeps its
			// two successors as [falseBranch, trueBranch]; remove+AddNext pushed the break to the end and
			// silently swapped the guard's then/else (Bug M), making the equals test set the wrong index.
			source.ReplaceNextSliceKeepOrder(mergeNode, []*core.Node{breakNode})
		}
		// Ensure the switch reaches the merge (normal switches: merge is the post-switch target, not yet
		// a successor; empty-case/default: it already is, so preserve its position rather than re-adding).
		if !slices.Contains(node.Next, mergeNode) {
			node.AddNext(mergeNode)
		}
	}
	if mergeNode == nil {
		mergeNode = caseMap.GetMust(switchLabel{Default: true})
	}
	node.MergeNode = mergeNode
	node.SwitchPrepared = true
	return nil
}

// JLS §14.15: an unlabeled break transfers control out of the innermost
// enclosing switch or loop. When an edge targeting owner's merge originates
// inside a nested switch (or inside a nested loop whose own normal exit differs
// from mergeNode), the break must carry owner's label so inner constructs do
// not capture it.
func switchBreakNeedsLabel(manager *RewriteManager, owner, source, mergeNode *core.Node) bool {
	if manager == nil || owner == nil || source == nil {
		return false
	}
	for _, sw := range manager.SwitchNode {
		if sw == nil || sw == owner {
			continue
		}
		if manager.ownsNode(owner, sw) &&
			(sw == source || manager.ownsNode(sw, source)) {
			if sw.SwitchHasProvedMerge && sw.MergeNode != nil &&
				(source == sw.MergeNode || manager.ownsNode(sw.MergeNode, source)) {
				continue
			}
			return true
		}
	}
	for _, loop := range manager.WhileNode {
		if loop == nil || len(loop.Next) == 0 {
			continue
		}
		if manager.ownsNode(owner, loop) &&
			(loop == source || manager.ownsNode(loop, source)) {
			if !manager.loopBody(loop, loop.Next[0], manager.LoopRegionReducible).Has(source) {
				continue
			}
			loopEnd := manager.searchLoopEnd(loop, loop.Next[0], manager.LoopRegionReducible)
			if loopEnd != nil && loopEnd != mergeNode {
				return true
			}
		}
	}
	return false
}

func externalSharedSwitchDefaultContinuation(manager *RewriteManager, owner, target *core.Node) bool {
	loop := sharedSwitchContinuationLoop(manager, owner, target)
	if manager == nil || owner == nil || target == nil || !owner.HasOriginPC || !target.HasOriginPC || target.OriginPC <= owner.OriginPC ||
		target.HideNext != nil || target.IsCatchStart || target.IsTryCatch || target.IsCircle || target.IsInCircle && loop == nil ||
		len(target.EncodedJumps) != 0 || manager.ownsNode(owner, target) ||
		!(sameProtectedMembership(manager.RootNode, owner, target) || sharedReturnOperandProtection(manager, owner, target)) {
		return false
	}
	external := false
	for _, predecessor := range target.Source {
		if predecessor == owner || manager.ownsNode(owner, predecessor) {
			continue
		}
		if encodedJumpTo(predecessor, target) {
			return false
		}
		// Both paths still belong to a common enclosing condition. Walk
		// original predecessors without moving the alternate arm's effects.
		ancestors := []*core.Node{predecessor}
		seen := map[*core.Node]bool{}
		owned := false
		for len(ancestors) != 0 && len(seen) < 256 {
			if len(ancestors) > 1024 {
				return false
			}
			n := ancestors[len(ancestors)-1]
			ancestors = ancestors[:len(ancestors)-1]
			if n == nil || n == loop || seen[n] {
				continue
			}
			seen[n] = true
			if _, conditional := n.Statement.(*statements.ConditionStatement); conditional &&
				manager.ownsNode(n, owner) && manager.ownsNode(n, predecessor) && manager.ownsNode(n, target) {
				owned = true
				break
			}
			if len(n.Source) > 1024 {
				return false
			}
			ancestors = append(ancestors, n.Source...)
		}
		if !owned {
			return false
		}
		external = true
	}
	if !external {
		return false
	}
	// Certify the whole normal-exit boundary rather than requiring the outer
	// conditional to jump here directly. Its other arm may perform effects
	// before reaching this same original expression. Every switch-owned path
	// must reach this boundary, terminate the method, or continue the exact
	// enclosing loop. A gray revisit is an unproved cycle, not a closed exit;
	// a completed revisit is a shared arm and needs no duplicate traversal.
	states := map[*core.Node]uint8{}
	var visit func(*core.Node) bool
	visit = func(source *core.Node) bool {
		if states[source] != 0 {
			return states[source] == 2
		}
		if source == nil || len(states) >= 256 || len(source.Next) > 1024 || source.HideNext != nil || len(source.EncodedJumps) != 0 || source.IsCatchStart || source.IsTryCatch || source.IsCircle || source.IsInCircle && loop == nil {
			return false
		}
		states[source] = 1
		terminal := false
		switch st := source.Statement.(type) {
		case *statements.ReturnStatement:
			terminal = st.HasOriginPC && source.HasOriginPC && st.OriginPC == source.OriginPC
			if !terminal {
				return false
			}
		case *statements.CustomStatement:
			terminal = st.ThrownValue != nil && st.HasOriginPC && source.HasOriginPC && st.OriginPC == source.OriginPC
			if st.ThrownValue != nil && !terminal {
				return false
			}
		}
		if !terminal && len(source.Next) == 0 {
			return false
		}
		for _, next := range source.Next {
			// A continue of this exact enclosing loop is an abrupt switch
			// exit. Preserve the edge for loop lowering; it does not enter
			// the switch's shared normal continuation.
			if loop != nil && next == loop && !terminal && manager.ownsNode(loop, source) {
				continue
			}
			if next == target {
				if terminal {
					return false
				}
				continue
			}
			if terminal && IsEndNode(next) {
				continue
			}
			if next == nil || terminal || !manager.ownsNode(owner, next) || IsEndNode(next) || !visit(next) {
				return false
			}
		}
		states[source] = 2
		return true
	}
	return visit(owner)
}

// A terminal RETURN shared with a path before the switch is not dominated by
// the switch, so it cannot serve as that switch's ordinary break destination.
// If its edge is merely discarded, every non-last case falls into the next
// case. Give each in-region edge a private terminal before collecting case
// bodies. A pure literal (or null) can also be copied when its exact bytecode
// return PC and protected-range membership agree. References, invocations and
// cleanup stay on their original paths. Real case-to-case edges stay intact.
func splitExternalSharedSwitchReturns(manager *RewriteManager, owner *core.Node) {
	if manager == nil || owner == nil {
		return
	}
	type edge struct{ source, target *core.Node }
	var edges []edge
	core.WalkGraph(owner, func(source *core.Node) ([]*core.Node, error) {
		if source != owner && !manager.ownsNode(owner, source) {
			return nil, nil
		}
		for _, target := range source.Next {
			ret, ok := target.Statement.(*statements.ReturnStatement)
			if !ok || len(target.Source) < 2 || target.HideNext != nil ||
				target.IsTryCatch || target.IsCatchStart || target.IsCircle || target.IsInCircle ||
				len(target.EncodedJumps) != 0 || encodedJumpTo(source, target) ||
				manager.ownsNode(owner, target) {
				continue
			}
			if ret.JavaValue != nil {
				value := values.UnpackSoltValue(ret.JavaValue)
				_, literal := value.(*values.JavaLiteral)
				if (!literal && value != values.JavaNull) || !ret.HasOriginPC ||
					!target.HasOriginPC || ret.OriginPC != target.OriginPC ||
					!sameProtectedMembership(manager.RootNode, source, target) {
					continue
				}
			}
			terminal := true
			for _, next := range target.Next {
				terminal = terminal && IsEndNode(next)
			}
			if terminal {
				edges = append(edges, edge{source, target})
			}
		}
		return source.Next, nil
	})
	for _, e := range edges {
		// Tail duplication retains the original return's PC witness.
		copy := *e.target.Statement.(*statements.ReturnStatement)
		leaf := manager.NewNode(&copy)
		leaf.OriginPC, leaf.HasOriginPC = e.target.OriginPC, e.target.HasOriginPC
		for _, next := range e.target.Next {
			leaf.AddNext(next)
		}
		replaceNextInPlace(e.source, e.target, leaf)
	}
	if len(edges) > 0 {
		manager.refreshDominatorsShared()
	}
}

func SwitchRewriter(manager *RewriteManager, node *core.Node) error {
	startSwitchNode := node
	if !node.SwitchPrepared {
		if err := SwitchRewriter1(manager, node); err != nil {
			return err
		}
		manager.refreshDominatorsShared()
	}
	//switchNode := node
	middleStatement := node.Statement.(*statements.MiddleStatement)
	switchData := middleStatement.Data.([]any)
	caseMap, err := switchCaseNodes(switchData, node)
	if err != nil {
		return err
	}
	data := switchData[1].(values.JavaValue)
	// Offsets belong to labels, not integer sentinels. Preserve physical order including default.
	valueToBodyOffset := map[switchLabel]int{}
	if len(switchData) >= 3 {
		if offsets, ok := switchData[2].(*omap.OrderedMap[int, int32]); ok && offsets != nil {
			offsets.ForEach(func(v int, off int32) bool { valueToBodyOffset[switchLabel{Value: int32(v)}] = int(off); return true })
		}
	}
	if len(switchData) >= 4 {
		def := switchData[3].(statements.SwitchDefault)
		valueToBodyOffset[switchLabel{Default: true}] = int(def.Offset)
	}
	// Remove a proved empty default BEFORE grouping labels by target. Otherwise
	// default becomes the sole owner of the shared body, the explicit labels
	// become nil aliases, and dropping default later also drops their break.
	if node.SwitchEmptyDefaultMerge && caseMap.GetMust(switchLabel{Default: true}) == node.MergeNode {
		caseMap.Delete(switchLabel{Default: true})
	}
	caseItems := []*statements.CaseItem{}
	switchStatement := statements.NewSwitchStatement(data, caseItems)
	switchStatement.Label = node.SwitchLabel
	caseStartNodesMap := map[*core.Node]struct{}{}
	caseMap.ForEach(func(i switchLabel, v *core.Node) bool {
		caseStartNodesMap[v] = struct{}{}
		return true
	})
	keyMap := caseMap.Keys()
	node.RemoveAllNext()
	switchNode := manager.NewNode(switchStatement)
	manager.replaceStructuredNode(node, switchNode)
	if node.MergeNode != nil {
		node.RemoveNext(node.MergeNode)
		switchNode.AddNext(node.MergeNode)
	}
	nodeToVals := omap.NewEmptyOrderedMap[*core.Node, []switchLabel]()
	caseMap.ForEach(func(i switchLabel, v *core.Node) bool {
		idList := nodeToVals.GetMust(v)
		nodeToVals.Set(v, append(idList, i))
		return true
	})
	newNodeToVals := omap.NewEmptyOrderedMap[*core.Node, []switchLabel]()
	nodeToVals.ForEach(func(k *core.Node, v []switchLabel) bool {
		sortSwitchLabels(v)
		newNodeToVals.Set(k, v)
		// GOTO removal can coalesce empty cases at different bytecode offsets
		// into one exit. They are not necessarily adjacent physical labels:
		// moving their single body to the last label would make earlier ones
		// fall through into intervening cases. Each keeps its own break.
		if k == node.MergeNode && (node.SwitchEmptyCaseMerge || node.SwitchEmptyDefaultMerge || (node.SwitchHasProvedMerge && !switchLabelsShareKnownOffset(v, valueToBodyOffset))) {
			return true
		}
		if switchForwardRegionForExit(manager, node, k) != nil && !switchLabelsShareKnownOffset(v, valueToBodyOffset) {
			return true
		}
		if !node.SwitchHasProvedMerge && k != nil && !slices.Contains(manager.DominatorMap[startSwitchNode], k) && !switchLabelsShareKnownOffset(v, valueToBodyOffset) {
			return true
		}
		if switchTransferEntriesNeedOwnBody(k, v, valueToBodyOffset) {
			return true
		}
		for i, val := range v {
			if i == len(v)-1 {
				break
			}
			caseMap.Set(val, nil)
		}
		return true
	})
	nodeToVals = newNodeToVals
	sortSwitchLabels(keyMap)
	var endNodes []*core.Node
	var bodyNodes []*core.Node
	// caseExitsMap records, per case, the CFG nodes its body exits to (the non-dominated successors).
	// It is used after physical-order sorting to decide whether a non-last case actually FALLS THROUGH
	// to the next case or EXITS the switch (and therefore needs an explicit `break`).
	caseExitsMap := map[*statements.CaseItem][]*core.Node{}
	// externalEmptyCase distinguishes an empty case whose direct CFG target lies
	// outside the switch's dominated region (e.g. `case K: break;` jumping to an
	// enclosing conditional's continuation) from a grouped-label alias (`startNode == nil`).
	externalEmptyCase := map[*statements.CaseItem]bool{}
	for _, v := range keyMap {
		startNode := caseMap.GetMust(v)
		caseItem := statements.NewCaseItem(int(v.Value), nil)
		caseItem.IsDefault = v.Default
		if startNode == nil {
			caseItems = append(caseItems, caseItem)
			continue
		}
		// Bug K: an empty default promoted to the switch merge (SwitchRewriter1). Its start node IS
		// the post-switch merge, already wired as the switch's successor above. Drop the default case
		// entirely (`default: break;` is equivalent to no default) so the merge code is emitted AFTER
		// the switch instead of being walked into the default body.
		if caseItem.IsDefault && node.SwitchEmptyDefaultMerge && startNode == node.MergeNode {
			continue
		}
		// Empty NON-default case whose target is the switch merge (SwitchRewriter1 detected it). Its
		// start node IS the post-switch merge, already wired as the switch's successor; walking it would
		// absorb the merge/tail code into this case and (because no break is emitted) make every case
		// fall through into `default: throw`. Emit `case K: break;` (empty body + explicit break) so the
		// matched value is a no-op and control leaves the switch; the merge code is emitted after it.
		// An empty default and explicit empty cases can share this same exit.
		// Dropping default is safe, but the explicit labels still need a break
		// or they would fall through to the next physical case body.
		if !caseItem.IsDefault && (node.SwitchEmptyCaseMerge || node.SwitchEmptyDefaultMerge || node.SwitchHasProvedMerge) && startNode == node.MergeNode {
			caseItem.Body = []statements.Statement{statements.NewSourceTransferStatement("break", "")}
			caseItems = append(caseItems, caseItem)
			continue
		}
		if region := switchForwardRegionForExit(manager, node, startNode); region != nil {
			transfer := statements.NewSourceTransferStatement("break", region.label)
			caseItem.Body = []statements.Statement{transfer}
			caseExits := []*core.Node{startNode}
			endNodes = append(endNodes, startNode)
			bodyNodes = append(bodyNodes, &core.Node{
				Statement:    transfer,
				Next:         []*core.Node{startNode},
				EncodedJumps: map[*core.Node]bool{startNode: true},
			})
			caseExitsMap[caseItem] = caseExits
			caseItems = append(caseItems, caseItem)
			continue
		}
		if caseItem.IsDefault {
			switchNode.RemoveNext(startNode)
		}
		//var terminalIsEndNode bool
		var sts []*core.Node
		var caseExits []*core.Node
		if !slices.Contains(manager.DominatorMap[startSwitchNode], startNode) {
			if !node.SwitchHasProvedMerge &&
				!IsEndNode(startNode) &&
				!startNode.IsCatchStart &&
				startNode != startSwitchNode &&
				!manager.ownsNode(startNode, startSwitchNode) &&
				(manager.LoopRegionReducible || (!startNode.IsCircle && !startNode.IsInCircle)) {
				endNodes = append(endNodes, startNode)
				caseExits = append(caseExits, startNode)
				externalEmptyCase[caseItem] = true
			}
			caseExitsMap[caseItem] = caseExits
			caseItems = append(caseItems, caseItem)
			continue
		}
		err := core.WalkGraph(startNode, func(node *core.Node) ([]*core.Node, error) {
			sts = append(sts, node)
			var next []*core.Node
			_, isCond := node.Statement.(*statements.ConditionStatement)
			_, isMiddle := node.Statement.(*statements.MiddleStatement)
			var normalSucc *core.Node
			for _, n := range node.Next {
				if !isCond && !isMiddle && !encodedJumpTo(node, n) && !n.IsCatchStart && !IsEndNode(n) {
					if normalSucc != nil && normalSucc != n {
						return nil, &MultipleNormalSuccessorsError{NodeID: node.Id, FirstID: normalSucc.Id, SecondID: n.Id}
					}
					normalSucc = n
				}
				if slices.Contains(manager.DominatorMap[node], n) {
					next = append(next, n)
				} else {
					endNodes = append(endNodes, n)
					caseExits = append(caseExits, n)
				}
			}
			return next, nil
		})
		if err != nil {
			return err
		}
		caseItem.Body = lo.Map[*core.Node](sts, func(item *core.Node, index int) statements.Statement {
			return item.Statement
		})
		caseExitsMap[caseItem] = caseExits
		bodyNodes = append(bodyNodes, sts...)
		caseItems = append(caseItems, caseItem)
	}
	switchStatement.Cases = caseItems
	// Grouped labels share an offset; put default last within its group so the single
	// body is emitted once. Across groups physical order is essential for fall-through.
	sort.SliceStable(caseItems, func(i, j int) bool {
		a, b := caseItems[i], caseItems[j]
		la, lb := switchLabel{Value: int32(a.IntValue), Default: a.IsDefault}, switchLabel{Value: int32(b.IntValue), Default: b.IsDefault}
		pi, oki := valueToBodyOffset[la]
		pj, okj := valueToBodyOffset[lb]
		if oki && okj && pi != pj {
			return pi < pj
		}
		if oki != okj {
			return oki
		}
		return lessSwitchLabel(la, lb)
	})
	// Insert an explicit `break` for any non-last case that ends in a NESTED switch yet EXITS the
	// outer switch instead of falling through to the next case. javac collapses the inner switch's
	// break and the immediately-following outer break into one set of edges to the SHARED exit (there
	// is no instruction between the inner switch and the outer break), so the inner switch's exit
	// reconverges with the outer switch's exit; the dominator-based merge detection cannot attribute
	// that shared point to the inner switch, so the structured inner switch is left without an exit
	// edge and the outer case has neither a break leaf nor a fall-through edge - it silently falls
	// through to the next case label. Detect it structurally and repair it: a non-last case whose body
	// ends through a nested switch that COMPLETES NORMALLY (some arm breaks / falls off, i.e. control can
	// reach the point after the inner switch) and that does NOT fall through to a sibling case must end
	// with a `break`. The nested-switch + completes-normally guards keep this from emitting unreachable
	// code after a loop, a return/throw, or a switch all of whose arms return.

	for idx, ci := range caseItems {
		if idx == len(caseItems)-1 {
			continue // the last case exits to the merge naturally; no break needed.
		}
		if len(ci.Body) == 0 {
			continue // empty grouped label (case A: case B:) carries no body to break out of.
		}
		if !sharedSwitchTailCompletes(ci.Body[len(ci.Body)-1]) {
			continue
		}
		fallsThrough := false
		for _, ex := range caseExitsMap[ci] {
			if _, isCaseStart := caseStartNodesMap[ex]; isCaseStart {
				fallsThrough = true
				break
			}
		}
		if fallsThrough {
			continue
		}
		ci.Body = append(ci.Body, statements.NewSourceTransferStatement("break", ""))
	}

	endNodes = utils.NodeFilter(endNodes, func(node *core.Node) bool {
		if slices.Contains(bodyNodes, node) {
			return false
		}
		return !IsEndNode(node)
	})
	postTargets := NodeDeduplication(endNodes)
	// When SwitchRewriter1 left this switch without a proved merge (e.g. only
	// one arm exited normally after outer-switch labelled breaks were sealed, or
	// an empty case jumped directly to an enclosing conditional's continuation
	// while all other arms terminated), any non-last arm whose sole non-terminal
	// CFG exit is the unique post-switch target must end with `break` rather than
	// falling into the next physical case.
	if !node.SwitchHasProvedMerge && len(postTargets) == 1 {
		postTarget := postTargets[0]
		_, isCaseStart := caseStartNodesMap[postTarget]
		isDominatedCaseStart := isCaseStart && slices.Contains(manager.DominatorMap[startSwitchNode], postTarget)
		if !isDominatedCaseStart && postTarget != startSwitchNode && !manager.ownsNode(postTarget, startSwitchNode) {
			for idx, ci := range caseItems {
				if idx == len(caseItems)-1 {
					continue
				}
				if len(ci.Body) == 0 {
					if !externalEmptyCase[ci] {
						continue
					}
				} else if !bodyCompletesNormally(ci.Body) {
					continue
				}
				exits := caseExitsMap[ci]
				hasPost := false
				allPost := true
				for _, ex := range exits {
					if IsEndNode(ex) {
						continue
					}
					if ex == postTarget {
						hasPost = true
					} else {
						allPost = false
						break
					}
				}
				if hasPost && allPost {
					ci.Body = append(ci.Body, statements.NewSourceTransferStatement("break", ""))
				}
			}
		}
	}
	for _, node := range postTargets {
		switchNode.AddNext(node)
	}
	// Case-local transfers remain abrupt edges of the structured switch.
	// Retain them for enclosing-loop analysis without turning them into a
	// second, unconditional transfer after normally completing cases.
	markEncodedJumps(switchNode, bodyNodes)
	propagateHiddenNext(manager, switchNode, bodyNodes)

	return finishForwardRegion(manager, node, switchNode)
}

// Only normal forward paths within this switch witness a skipped tail.
// In particular a path back through the switch or through an enclosing loop
// must not turn a case-to-case fall-through into a forward block exit.
func switchTailReaches(m *RewriteManager, owner, tail, def *core.Node) bool {
	if m.ownsNode(def, owner) || m.ownsNode(def, tail) {
		return false
	}
	seen := map[*core.Node]bool{}
	stack := []*core.Node{tail}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[n] || n == owner || !m.ownsNode(owner, n) {
			continue
		}
		seen[n] = true
		for _, next := range n.Next {
			if encodedJumpTo(n, next) {
				continue
			}
			if next == def {
				return true
			}
			stack = append(stack, next)
		}
	}
	return false
}

// Removing GOTOs and lowering loop edges can map distinct physical switch
// entries to the same sealed break/continue leaf. They are not grouped labels:
// physical sorting can put another case between them. Dropping the earlier
// transfer would then introduce a new fall-through edge. Keep that operand-free
// transfer at each distinct (or unknown) entry; only a proved common bytecode
// offset licenses ordinary label grouping. Do not duplicate arbitrary bodies,
// rendered text, operand evaluations or source-emission receipts.
func switchLabelsShareKnownOffset(labels []switchLabel, offsets map[switchLabel]int) bool {
	if len(labels) < 2 {
		return true
	}
	first, known := offsets[labels[0]]
	if !known {
		return false
	}
	for _, label := range labels[1:] {
		if offset, ok := offsets[label]; !ok || offset != first {
			return false
		}
	}
	return true
}

func switchTransferEntriesNeedOwnBody(target *core.Node, labels []switchLabel, offsets map[switchLabel]int) bool {
	if target == nil || len(labels) < 2 {
		return false
	}
	leaf, ok := target.Statement.(*statements.CustomStatement)
	if !ok || leaf == nil {
		return false
	}
	kind, _, sealed := leaf.SourceTransferProtocol()
	if !sealed || kind != "continue" && kind != "break" {
		return false
	}
	return !switchLabelsShareKnownOffset(labels, offsets)
}

// switchLabel's discriminator is outside the int32 value domain. No legal case
// value can collide with default, on either 32-bit or 64-bit hosts.
type switchLabel struct {
	Value   int32
	Default bool
}

func lessSwitchLabel(a, b switchLabel) bool {
	if a.Default != b.Default {
		return !a.Default
	}
	return a.Value < b.Value
}
func sortSwitchLabels(labels []switchLabel) {
	sort.Slice(labels, func(i, j int) bool { return lessSwitchLabel(labels[i], labels[j]) })
}
func switchCaseNodes(data []any, node *core.Node) (*omap.OrderedMap[switchLabel, *core.Node], error) {
	cases := omap.NewEmptyOrderedMap[switchLabel, *core.Node]()
	if node.SwitchCases != nil {
		node.SwitchCases.ForEachReadOnly(func(v int, target *core.Node) bool { cases.Set(switchLabel{Value: int32(v)}, target); return true })
		if node.SwitchDefault != nil {
			cases.Set(switchLabel{Default: true}, node.SwitchDefault)
		}
		return cases, nil
	}
	next := node.Next
	indices := data[0].(*omap.OrderedMap[int, int])
	var invalid error
	add := func(label switchLabel, index int) bool {
		if index < 0 || index >= len(next) {
			invalid = fmt.Errorf("switch label %+v has stale successor index %d", label, index)
			return false
		}
		cases.Set(label, next[index])
		return true
	}
	indices.ForEachReadOnly(func(v, index int) bool { return add(switchLabel{Value: int32(v)}, index) })
	if invalid != nil {
		return nil, invalid
	}
	if len(data) >= 4 {
		def := data[3].(statements.SwitchDefault)
		add(switchLabel{Default: true}, def.Index)
	}
	return cases, invalid
}

func switchForwardRegionForExit(manager *RewriteManager, owner, exit *core.Node) *forwardRegion {
	if manager == nil || owner == nil || exit == nil {
		return nil
	}
	for _, r := range manager.forwardRegions[owner] {
		if r != nil && r.exit == exit {
			return r
		}
	}
	return nil
}

// encodeSwitchSharedInternalRegions handles switches where two or more case
// bodies branch into a shared switch-dominated internal tail (not itself a
// case entry, e.g. a single-lookupswitch string switch when two labels share a
// body) while other cases exit directly to an outer continuation or a shared
// default body. Leaving such an internal join unencoded lets SwitchRewriter1
// rewrite its exit into a bare `break`, while SwitchRewriter leaves the
// unowned join outside the switch (emitting `break` outside switch and
// silently corrupting fall-through). Encoding the internal shared tail(s),
// shared default (when promoted), and outer continuation as nested
// forwardRegions preserves exact semantics through finishForwardRegion.
func encodeSwitchSharedInternalRegions(
	manager *RewriteManager,
	owner *core.Node,
	startNodes []*core.Node,
	def *core.Node,
	promoteDefault bool,
	domJoins []*core.Node,
) bool {
	return encodeSwitchSharedInternalRegionsWithSummary(manager, owner, startNodes, def, promoteDefault, domJoins, nil)
}

func encodeSwitchSharedInternalRegionsWithSummary(
	manager *RewriteManager,
	owner *core.Node,
	startNodes []*core.Node,
	def *core.Node,
	promoteDefault bool,
	domJoins []*core.Node,
	summary *switchCaseExitSummary,
) bool {
	if manager == nil || owner == nil || len(domJoins) == 0 || len(domJoins) > 8 {
		return false
	}
	var outerExit *core.Node
	if ext := externalSharedSwitchContinuationWithSummary(manager, owner, startNodes, summary); ext != nil {
		outerExit = ext
	} else if len(domJoins) >= 2 {
		// Find a unique dominated join reachable from all other dominated joins
		// that does not reach any of them.
		for _, cand := range domJoins {
			if cand == nil || cand.IsCircle || cand.IsInCircle || cand.IsCatchStart {
				continue
			}
			ok := true
			for _, other := range domJoins {
				if other == cand {
					continue
				}
				if !switchTailReaches(manager, owner, other, cand) || switchTailReaches(manager, owner, cand, other) {
					ok = false
					break
				}
			}
			if ok {
				if outerExit != nil {
					return false
				}
				outerExit = cand
			}
		}
	}
	if outerExit == nil {
		return false
	}
	var innerTails []*core.Node
	for _, t := range domJoins {
		if t == nil || t == outerExit {
			continue
		}
		if t == def || t.IsCircle || t.IsInCircle || t.IsCatchStart {
			return false
		}
		var otherExitCnt int
		if summary != nil {
			otherExitCnt = summary.countOtherCasesExitingTo(t)
		} else {
			otherExitCnt = countOtherCasesExitingTo(manager, owner, t, startNodes)
		}
		if otherExitCnt < 2 {
			return false
		}
		if !switchTailReaches(manager, owner, t, outerExit) {
			return false
		}
		innerTails = append(innerTails, t)
	}
	if len(innerTails) == 0 {
		return false
	}
	if promoteDefault && def != nil && def != outerExit && manager.ownsNode(owner, def) {
		if def.IsCircle || def.IsInCircle || def.IsCatchStart {
			return false
		}
		innerTails = append(innerTails, def)
	}
	// Reject cycles between competing inner tails.
	for i := 0; i < len(innerTails); i++ {
		for j := i + 1; j < len(innerTails); j++ {
			if switchTailReaches(manager, owner, innerTails[i], innerTails[j]) &&
				switchTailReaches(manager, owner, innerTails[j], innerTails[i]) {
				return false
			}
		}
	}
	regions := make([]*forwardRegion, 0, len(innerTails)+1)
	for _, t := range innerTails {
		reg := switchForwardRegionForExit(manager, owner, t)
		if reg == nil {
			reg = manager.insertForwardRegion(owner, &forwardRegion{exit: t, label: manager.NewLoopLabel()})
		}
		regions = append(regions, reg)
	}
	outerReg := switchForwardRegionForExit(manager, owner, outerExit)
	if outerReg == nil {
		outerReg = manager.insertForwardRegion(owner, &forwardRegion{exit: outerExit, label: manager.NewLoopLabel()})
	}
	regions = append(regions, outerReg)

	for _, reg := range regions {
		target := reg.exit
		for _, src := range slices.Clone(target.Source) {
			if src == owner || !manager.ownsNode(owner, src) || encodedJumpTo(src, target) {
				continue
			}
			if src == target || manager.ownsNode(target, src) {
				continue
			}
			jump := manager.NewNode(statements.NewSourceTransferStatement("break", reg.label))
			jump.AddNext(target)
			jump.EncodedJumps = map[*core.Node]bool{target: true}
			replaceNextInPlace(src, target, jump)
		}
	}
	return true
}
