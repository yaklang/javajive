package decompiler

import (
	"errors"
	"fmt"
	"slices"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/rewriter"
	"github.com/yaklang/javajive/internal/funk"
	"github.com/yaklang/javajive/internal/utils"
)

type collapsedConditionBranchOverflowError struct {
	condPC      int
	hasOriginPC bool
	nodeID      int
	srcID       int
}

func (e *collapsedConditionBranchOverflowError) Error() string {
	return fmt.Sprintf("collapsed ternary condition %d (pc %d) retains multiple distinct successors into conditional predecessor %d", e.nodeID, e.condPC, e.srcID)
}

func ParseBytesCode(decompiler *core.Decompiler) (res []statements.Statement, err error) {
	for {
		res, err = parseBytesCodeAttempt(decompiler)
		var overflow *collapsedConditionBranchOverflowError
		if err != nil && decompiler != nil && decompiler.Work.Err() == nil && errors.As(err, &overflow) && overflow.hasOriginPC {
			if mergePC, ok := decompiler.TernaryMergePCForCondition(overflow.condPC); ok {
				if retry, ok := decompiler.PrepareForcedStackPhiAttempt(mergePC); ok {
					*decompiler = *retry
					continue
				}
			}
		}
		break
	}
	var multiSucc *rewriter.MultipleNormalSuccessorsError
	var fwdErr *rewriter.ForwardRegionStructuringError
	var stmtCFGErr *rewriter.StatementCFGDispatchError
	input := decompiler.StructuringInput()
	if err != nil && decompiler != nil && decompiler.ActiveSSA != nil && decompiler.Work.Err() == nil &&
		(input != nil && !input.PerSite && input.Normal != nil || input == nil && (errors.As(err, &multiSucc) || errors.As(err, &fwdErr) || errors.As(err, &stmtCFGErr))) {
		cur := decompiler
		for {
			retry, prepErr := cur.PreparePerSiteStructuringAttempt()
			if prepErr != nil {
				if decompiler.Work.Err() != nil {
					return nil, decompiler.Work.Err()
				}
				break
			}
			retrySts, retryErr := parseBytesCodeAttempt(retry)
			if retryErr == nil {
				*decompiler = *retry
				return retrySts, nil
			}
			if decompiler.Work.Err() != nil {
				return nil, decompiler.Work.Err()
			}
			var overflow *collapsedConditionBranchOverflowError
			if errors.As(retryErr, &overflow) && overflow.hasOriginPC {
				if mergePC, ok := retry.TernaryMergePCForCondition(overflow.condPC); ok {
					if next, ok := retry.PrepareForcedStackPhiAttempt(mergePC); ok {
						next.ActiveSSA = retry.ActiveSSA
						cur = next
						continue
					}
				}
			}
			break
		}
	}
	return res, err
}

func parseBytesCodeAttempt(decompiler *core.Decompiler) (res []statements.Statement, err error) {
	defer func() {
		if e := recover(); e != nil {
			loc := utils.ConcisePanicLocation(3, 4)
			if loc != "" {
				err = fmt.Errorf("panic: %v at %s", e, loc)
			} else {
				err = utils.ErrorStack(e)
			}
		}
	}()
	if in := decompiler.StructuringInput(); in == nil || !in.PerSite {
		err = decompiler.ParseSourceCode()
		if err != nil {
			return nil, err
		}
	}
	err = rewriter.CheckNodesIsValid(decompiler.RootNode)
	if err != nil {
		return nil, err
	}

	statementManager := rewriter.NewRootStatementManager(decompiler.RootNode)
	statementManager.SetOriginalExceptionTable(decompiler.ExceptionTable)
	statementManager.SetHandlerEntryInstructions(decompiler.SemanticCFGForEvidence())
	statementManager.SetId(decompiler.CurrentId)
	statementManager.Aggressive = decompiler.Aggressive
	statementManager.Work = decompiler.Work
	if in := decompiler.StructuringInput(); in != nil && !in.PerSite && in.Normal != nil && decompiler.HasDeferredConditions() {
		// Combine short-circuit arms that feed the same ternary before
		// projection captures the predicate at its evaluation site.
		statementManager.MergeIf()
		statementManager.SplitTernaryReturnArms(decompiler.FunctionContext)
	}
	if err := statementManager.StructureControlFlow(
		decompiler.StructuringInput(),
		decompiler.FunctionContext != nil && decompiler.FunctionContext.FunctionName == "<init>",
	); err != nil {
		if decompiler.Work.Err() != nil {
			return nil, decompiler.Work.Err()
		}
		return nil, fmt.Errorf("unsupported_irreducible_control_flow: %w", err)
	}
	decompiler.RootNode = statementManager.RootNode
	decompiler.InlineAdjacentLiteralGuardArrays()
	decompiler.InlineLiteralArrayGuardChains()
	decompiler.RegisterNestedBranchArrayCalls()
	decompiler.InlinePrivateBranchArrayDefinitions()
	statementManager.MergeIf()
	decompiler.InlineTernaryArmTemps()
	// Tail-duplicate `return cond ? A : B` whose arm computes its value through intermediate local
	// stores (pre-sized string builder, lazy field init, ...). Those stores cannot be inlined into a
	// ternary arm and would dangle on a fork after the condition collapses ("multiple next"); splitting
	// the shared return into per-arm returns keeps the condition as a real if. Runs before the callback
	// collapse so split conditions keep their structure instead of being spliced into the ternary.
	statementManager.SplitTernaryReturnArms(decompiler.FunctionContext)
	// Collapse deferred ternary conditions in true post-order (children before
	// parents). Reversing a pre-order DFS does not guarantee child-before-parent
	// order on reconverging DAGs (e.g., `(a ? b : c) && (d ? e : f)`), causing a
	// parent condition to observe 2 distinct successors before the shared child
	// condition has collapsed to the common merge node.
	allNodes := postOrderNodes(decompiler.RootNode)
	protectedRegions := []*core.Node{}
	for _, node := range allNodes {
		if node.HasProtectedRange {
			protectedRegions = append(protectedRegions, node)
		}
	}
	var collapsedMultiSuccBySource map[int]collapsedConditionBranchOverflowError
	for _, node := range allNodes {
		if v, ok := node.Statement.(*statements.ConditionStatement); ok {
			if v.Callback != nil {
				v.Callback(v.Condition)
				allNext := slices.Clone(node.Next)
				uniqueNext := make([]*core.Node, 0, len(allNext))
				for _, nxt := range allNext {
					if !slices.Contains(uniqueNext, nxt) {
						uniqueNext = append(uniqueNext, nxt)
					}
				}
				if len(uniqueNext) == 1 {
					rewriter.RetargetCollapsedConditionBoundary(protectedRegions, node, uniqueNext[0])
				}
				for _, nextNode := range allNext {
					node.RemoveNext(nextNode)
				}
				for _, sourceNode := range slices.Clone(node.Source) {
					// A collapsed condition that still owns >1 distinct successor
					// (due to surviving statements on an arm) cannot be spliced into
					// a binary ConditionStatement predecessor without shifting
					// TrueNode/FalseNode or silently dropping the third branch.
					if len(uniqueNext) > 1 {
						if _, srcIsCond := sourceNode.Statement.(*statements.ConditionStatement); srcIsCond {
							return nil, &collapsedConditionBranchOverflowError{
								condPC:      node.OriginPC,
								hasOriginPC: node.HasOriginPC,
								nodeID:      node.Id,
								srcID:       sourceNode.Id,
							}
						}
						if node.HasOriginPC {
							if collapsedMultiSuccBySource == nil {
								collapsedMultiSuccBySource = map[int]collapsedConditionBranchOverflowError{}
							}
							if _, exists := collapsedMultiSuccBySource[sourceNode.Id]; !exists {
								collapsedMultiSuccBySource[sourceNode.Id] = collapsedConditionBranchOverflowError{
									condPC:      node.OriginPC,
									hasOriginPC: true,
									nodeID:      node.Id,
									srcID:       sourceNode.Id,
								}
							}
						}
					}
					// Splice the collapsed condition's successors into the predecessor at the
					// collapsed node's ORIGINAL position, preserving Next order. A plain
					// remove-then-append rewiring silently swaps an if-node's two branches
					// whenever the predecessor is itself a ConditionStatement: a loop header
					// whose exit edge flows directly into a consumed ternary condition
					// (`while(...){...} return cond ? A : B`) would have its [exit, body] Next
					// reordered to [body, exit], inverting the loop polarity (Bug N). Keep-order
					// is identical to append for the common single-successor predecessor.
					sourceNode.ReplaceNextSliceKeepOrder(node, allNext)
				}
			}
		}
	}

	err = statementManager.Rewrite()
	if err != nil {
		var multiSucc *rewriter.MultipleNormalSuccessorsError
		if len(collapsedMultiSuccBySource) > 0 && errors.As(err, &multiSucc) {
			if overflow, ok := collapsedMultiSuccBySource[multiSucc.NodeID]; ok {
				return nil, &overflow
			}
		}
		return nil, err
	}
	// Collapse dead-end store nodes left by a value-ternary stored to a single-use local that was
	// then inlined into its consumer (`local = a||b ? X : Y; use(local)`): the dangling store forks
	// the entry into {dead store, consumer} and would otherwise abort ToStatements with "multiple next".
	statementManager.RemoveDeadEndAssigns()
	decompiler.RootNode = statementManager.RootNode
	nodes, err := statementManager.ToStatements(func(node *core.Node) bool {
		return true
	})
	nodes = funk.Filter(nodes, func(item *core.Node) bool {
		_, ok := item.Statement.(*statements.StackAssignStatement)
		return !ok
	}).([]*core.Node)
	if err != nil {
		var multiSucc *rewriter.MultipleNormalSuccessorsError
		if len(collapsedMultiSuccBySource) > 0 && errors.As(err, &multiSucc) {
			if overflow, ok := collapsedMultiSuccBySource[multiSucc.NodeID]; ok {
				return nil, &overflow
			}
		}
		return nil, err
	}
	sts := core.NodesToStatements(nodes)
	// Reject a structurally-broken (cyclic / pathologically huge) statement tree here, before any of the
	// recursive tree walkers (RewriteVar, Statement.ReplaceVar/String, ...) descend it. A cyclic tree
	// would otherwise drive them into Go's unrecoverable `fatal error: stack overflow`, crashing the
	// whole process; raising an ordinary panic instead lets the recover above degrade the method to a stub.
	rewriter.AssertStatementsAcyclic(sts)
	// Fold the javac `assert` guard corruption: when several asserts share/overlap throw targets,
	// the value-merge structuring can leave an orphaned `ConditionStatement(mentions
	// $assertionsDisabled)` immediately followed by its `throw new AssertionError()`, which renders
	// as the fatal `if (cond);` and stubs the whole method. Fold that pair into a real if-body so the
	// method survives post-decompile syntax validation. Runs AFTER the acyclic check so its recursive
	// walk cannot blow the stack on a pathologically deep/cyclic tree. Kill-switch: ASSERT_FOLD_OFF=1.
	sts = rewriter.FoldAssertionGuards(sts)
	params := []*values.JavaRef{}
	for _, v := range decompiler.Params {
		if ref, ok := v.(*values.JavaRef); ok {
			params = append(params, ref)
		}
	}
	decompiler.InlineDroppedBranchArrayCalls(&sts)
	decompiler.InlineTerminalArrayPhi(&sts)
	decompiler.JoinInitializerFinalStores(&sts)
	entry := decompiler.ReceiverEntryCopy()
	copies := decompiler.ParameterEntryCopies()
	if entry != nil {
		copies = append([]statements.Statement{entry}, copies...)
	}
	if len(copies) > 0 {
		insert := 0
		if decompiler.FunctionContext != nil && decompiler.FunctionContext.FunctionName == "<init>" {
			delegation := decompiler.ConstructorDelegationPC()
			if delegation < 0 {
				return nil, fmt.Errorf("constructor local entry copy requires proved delegation")
			}
			foundDelegation := false
			for i, st := range sts {
				if expr, ok := st.(*statements.ExpressionStatement); ok {
					if call, ok := core.UnpackSoltValue(expr.Expression).(*values.FunctionCallExpression); ok &&
						call.IsSpecialInvoke && call.FunctionName == "<init>" && call.HasOriginPC && call.OriginPC == delegation {
						if receiver, ok := core.UnpackSoltValue(call.Object).(*values.JavaRef); ok && receiver.IsThis {
							insert = i + 1
							foundDelegation = true
							break
						}
					}
				}
			}
			if !foundDelegation && !decompiler.HasElidedImplicitSuperAt(delegation) {
				return nil, fmt.Errorf("constructor local entry copy missing top-level delegation at pc %d", delegation)
			}
		}
		sts = slices.Insert(sts, insert, copies...)
	}
	rewriter.RewriteVar(&sts, decompiler.BodyStartId, params, decompiler.FunctionContext)
	if entry != nil {
		entry.LeftValue.(*values.JavaRef).Id.SetName("var0")
	}
	// Restore lazy evaluation when CFG value merging left a single-use instance call
	// in a local immediately before its null-guarded ternary. Run after RewriteVar so
	// uses of the same JVM local have their final identities. The pass requires exact
	// local-use, bytecode-origin, side-effect, and exception-handler proofs.
	decompiler.InlineGuardedCallTemps(&sts)
	rewriter.RewriteThisAliasFieldStores(&sts, decompiler.FunctionContext)
	rewriter.PlaceConstructorCallFirst(&sts)
	// Drop statements javac would reject as unreachable (e.g. a back-edge `continue`
	// emitted after an inner infinite loop that only exits via return / labelled
	// continue). The pass is a strict subset of the JLS reachability rules, so it
	// leaves already-correct methods untouched.
	sts = rewriter.PruneUnreachableStatements(sts)
	sts = rewriter.NormalizeLoopForms(sts)
	rewriter.AssertStatementsAcyclic(sts)
	return sts, nil
}

func postOrderNodes(root *core.Node) []*core.Node {
	if root == nil {
		return nil
	}
	type frame struct {
		node  *core.Node
		leave bool
	}
	seen := map[*core.Node]bool{}
	stack := []frame{{node: root}}
	out := make([]*core.Node, 0, 16)
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if top.leave {
			out = append(out, top.node)
			continue
		}
		if top.node == nil || seen[top.node] {
			continue
		}
		seen[top.node] = true
		stack = append(stack, frame{node: top.node, leave: true})
		// Push successors in forward order so higher-index branches finish
		// first, matching reverse pre-order on trees while strictly placing
		// every DAG child before every DAG parent.
		for _, next := range top.node.Next {
			if next != nil && !seen[next] {
				stack = append(stack, frame{node: next})
			}
		}
	}
	return out
}
