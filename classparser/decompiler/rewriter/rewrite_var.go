package rewriter

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func RewriteVar(sts *[]statements.Statement, startVarId int, params []*values.JavaRef, traceCtx ...*class_context.ClassContext) {
	if sts == nil {
		return
	}
	var ctx *class_context.ClassContext
	if len(traceCtx) > 0 {
		ctx = traceCtx[0]
	}
	dropEmptySlotAssignments(sts)
	dropDanglingCaughtExceptionDiscards(sts)
	placeLocalDeclarations(sts, startVarId, params, ctx)
	if ctx != nil && ctx.RetainUnprovedSource {
		foldArrayCompoundAssignments(sts, params)
	}
}

func unwrapAssignStatement(st statements.Statement) (*statements.AssignStatement, bool) {
	switch s := st.(type) {
	case *statements.AssignStatement:
		if s == nil {
			return nil, false
		}
		return s, false
	case *statements.CustomStatement:
		if s != nil {
			if as, ok := s.SourceAssignmentForward(); ok && as != nil {
				return as, true
			}
		}
	}
	return nil, false
}

// maxStructuredContainers bounds how many nested-block container statements a single method's
// structured tree may contain. It backstops AssertStatementsAcyclic's traversal against a degenerate
// (but technically acyclic) explosion of nested blocks.
const maxStructuredContainers = 1_000_000

// AssertStatementsAcyclic verifies that the structured statement tree produced for one method is a
// proper tree of nested-block containers (if/for/while/do-while/switch/try) - i.e. no container is its
// own ancestor or otherwise reachable twice. A structuring defect on certain real-world classes emitted
// a self-referential container (an IfStatement whose own body contained itself), which sent the many
// recursive tree walkers (rewriteVar, Statement.ReplaceVar, Statement.String, ...) into unbounded
// recursion. Because that surfaces as Go's UNRECOVERABLE `fatal error: stack overflow`, the per-method
// recover nets could not contain it and a single class crashed the whole host process. This check runs
// ITERATIVELY (its own explicit stack, so it cannot itself overflow) once before any recursive pass; on
// a cycle or pathological size it raises an ordinary panic, which ParseBytesCode's recover converts into
// a returned error so the method degrades to a clean stub. Container nodes are never legitimately shared
// in a well-formed tree, so a repeat visit is always a defect; leaf statements are not tracked, so
// shared leaf singletons (break/continue/...) never trigger a false positive.
func AssertStatementsAcyclic(roots []statements.Statement) {
	// expanded maps each fully explored container statement to its exact
	// tree-unrolled node count (1 + sum of child container unrolled sizes).
	// Tracking exact expanded counts in O(V+E) rejects exponential shared-DAG
	// bombs (e.g. 30 chained shared IfStatements -> 2^30 tree walks) while
	// still allowing small harmless finite DAGs.
	expanded := make(map[statements.Statement]int)
	count := 0
	totalExpanded := 0
	type stackEntry struct {
		st       statements.Statement
		parent   statements.Statement
		leave    bool
		children [][]statements.Statement
	}
	ancestors := make(map[statements.Statement]struct{})
	stack := make([]stackEntry, 0, len(roots))
	for _, r := range roots {
		stack = append(stack, stackEntry{st: r, leave: false})
	}
	for len(stack) > 0 {
		entry := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if entry.leave {
			delete(ancestors, entry.st)
			size := 1
			for _, body := range entry.children {
				for _, child := range body {
					if childSize, ok := expanded[child]; ok {
						size += childSize
						if size > maxStructuredContainers {
							panic(fmt.Errorf("structured statement DAG expands to more than %d container visits; rejecting as pathological", maxStructuredContainers))
						}
					}
				}
			}
			expanded[entry.st] = size
			if entry.parent == nil {
				totalExpanded += size
				if totalExpanded > maxStructuredContainers {
					panic(fmt.Errorf("structured statement DAG expands to more than %d container visits; rejecting as pathological", maxStructuredContainers))
				}
			}
			continue
		}
		st := entry.st
		if st == nil {
			continue
		}
		var children [][]statements.Statement
		switch s := st.(type) {
		case *statements.IfStatement:
			children = append(children, s.IfBody, s.ElseBody)
		case *statements.ForStatement:
			children = append(children, []statements.Statement{s.InitVar, s.Condition, s.EndExp}, s.SubStatements)
		case *statements.SynchronizedStatement:
			children = append(children, s.Body)
		case *statements.LabeledBlockStatement:
			children = append(children, s.Body)
		case *statements.WhileStatement:
			children = append(children, s.Body)
		case *statements.DoWhileStatement:
			children = append(children, s.Body)
		case *statements.SwitchStatement:
			for _, c := range s.Cases {
				if c != nil {
					children = append(children, c.Body)
				}
			}
		case *statements.TryCatchStatement:
			children = append(children, s.TryBody)
			children = append(children, s.CatchBodies...)
		default:
			// Leaf / non-container statement: nothing to descend into.
			continue
		}
		// ancestors MUST be checked before expanded: a node on the current DFS path is a TRUE cycle
		// (st is its own transitive ancestor) and drives recursive walkers into unbounded recursion,
		// so it must panic.
		if _, ok := ancestors[st]; ok {
			panic(fmt.Errorf("cyclic container statement (%T) in structured tree; rejecting to avoid unbounded recursion", st))
		}
		if size, ok := expanded[st]; ok {
			// Already fully explored DAG node: do not re-expand, but count its unrolled
			// size if reached directly from a root. (Parent containers sum it on leave.)
			if entry.parent == nil {
				totalExpanded += size
				if totalExpanded > maxStructuredContainers {
					panic(fmt.Errorf("structured statement DAG expands to more than %d container visits; rejecting as pathological", maxStructuredContainers))
				}
			}
			continue
		}
		ancestors[st] = struct{}{}
		count++
		if count > maxStructuredContainers {
			panic(fmt.Errorf("structured statement tree has more than %d container nodes; rejecting as pathological", maxStructuredContainers))
		}
		// Push a leave marker so ancestors is cleaned up and expanded[st] is
		// finalized after all children finish.
		stack = append(stack, stackEntry{st: st, parent: entry.parent, leave: true, children: children})
		for _, body := range children {
			for _, child := range body {
				stack = append(stack, stackEntry{st: child, parent: st, leave: false})
			}
		}
	}
}
func dropEmptySlotAssignments(sts *[]statements.Statement) {
	if sts == nil {
		return
	}
	list := *sts
	out := make([]statements.Statement, 0, len(list))
	for _, st := range list {
		if as, _ := unwrapAssignStatement(st); as != nil {
			if !as.IsDeclare && as.ArrayMember == nil && assignmentValueIsEmptySlot(as.JavaValue) {
				continue
			}
		}
		for _, child := range childStatementLists(st) {
			dropEmptySlotAssignments(child)
		}
		out = append(out, st)
	}
	*sts = out
}

// Only a forwarding chain with no underlying value is an empty stack slot.
// Rendering is neither a structural predicate nor read-only: constructor
// argument callbacks can query source ownership in their captured context.
// A compound expression, unknown value or cycle must remain for the normal
// completeness check; removing it could discard runtime effects.
func assignmentValueIsEmptySlot(value values.JavaValue) bool {
	seen := map[*values.SlotValue]bool{}
	for depth := 0; depth < 64; depth++ {
		if value == nil {
			return true
		}
		slot, ok := value.(*values.SlotValue)
		if !ok || slot == nil || seen[slot] {
			return false
		}
		seen[slot] = true
		value = slot.GetValue()
	}
	return false
}

// Synthetic local spellings are eligible for deterministic renumbering.
var generatedLocalNameRe = regexp.MustCompile(`^var\d+(?:_\d+)?$`)

// childStatementLists returns pointers to every nested statement list of a container statement, so a
// single traversal/mutation routine can recurse into all block kinds. The pointers allow in-place
// rewriting of the child lists (e.g. stripping a relocated bare declaration).
func childStatementLists(st statements.Statement) []*[]statements.Statement {
	switch s := st.(type) {
	case *statements.IfStatement:
		return []*[]statements.Statement{&s.IfBody, &s.ElseBody}
	case *statements.ForStatement:
		return []*[]statements.Statement{&s.SubStatements}
	case *statements.WhileStatement:
		return []*[]statements.Statement{&s.Body}
	case *statements.DoWhileStatement:
		return []*[]statements.Statement{&s.Body}
	case *statements.LabeledBlockStatement:
		return []*[]statements.Statement{&s.Body}
	case *statements.SynchronizedStatement:
		return []*[]statements.Statement{&s.Body}
	case *statements.SwitchStatement:
		var out []*[]statements.Statement
		for i := range s.Cases {
			if s.Cases[i] != nil {
				out = append(out, &s.Cases[i].Body)
			}
		}
		return out
	case *statements.TryCatchStatement:
		out := []*[]statements.Statement{&s.TryBody}
		for i := range s.CatchBodies {
			out = append(out, &s.CatchBodies[i])
		}
		return out
	}
	return nil
}
func isWordByteASCII(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// containsWholeWord reports whether name occurs as a whole ASCII token in s (regexp `\bname\b`
// MatchString equivalent) with an early return on the first hit.
func containsWholeWord(s, name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i+len(name) <= len(s); {
		j := strings.Index(s[i:], name)
		if j < 0 {
			return false
		}
		pos := i + j
		beforeOK := pos == 0 || !isWordByteASCII(s[pos-1])
		after := pos + len(name)
		afterOK := after >= len(s) || !isWordByteASCII(s[after])
		if beforeOK && afterOK {
			return true
		}
		i = pos + 1
	}
	return false
}
func isJavaLangObject(t types.JavaType) bool {
	if t == nil {
		return false
	}
	if jc, ok := t.RawType().(*types.JavaClass); ok {
		return jc.Name == "java.lang.Object" || jc.Name == "Object"
	}
	return false
}

// PlaceConstructorCallFirst moves only inert, uninitialized declarations past an
// explicit this/super invocation. Initializers and effects retain their order.
func PlaceConstructorCallFirst(sts *[]statements.Statement) {
	if sts == nil {
		return
	}
	for i, st := range *sts {
		if as, ok := st.(*statements.AssignStatement); ok && as.IsDeclare && as.JavaValue == nil && as.ArrayMember == nil {
			continue
		}
		if expr, ok := st.(*statements.ExpressionStatement); ok {
			if call, ok := core.UnpackSoltValue(expr.Expression).(*values.FunctionCallExpression); ok && call.IsSpecialInvoke && call.FunctionName == "<init>" {
				if receiver, ok := core.UnpackSoltValue(call.Object).(*values.JavaRef); ok && receiver.IsThis && i > 0 {
					copy((*sts)[1:i+1], (*sts)[:i])
					(*sts)[0] = st
				}
			}
		}
		return
	}
}
