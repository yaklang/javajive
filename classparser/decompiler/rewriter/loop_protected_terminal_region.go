package rewriter

import (
	"slices"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	utils2 "github.com/yaklang/javajive/internal/utils"
)

// Exceptional edges are represented at a try entry, so reverse reachability
// from a retry latch omits successful terminal arms. A split exception table
// (for example, a continue gap) does not make those arms normal continuations.
// Keep a closed normal subgraph in the loop when every path either retries
// this header, returns a protected expression, or reaches one fully unprotected
// terminal continuation. RETURN itself may be the exclusive boundary; NEW, constructor calls
// and nested arguments must still carry their own covered producer PCs.
//
// This changes region membership only. It neither widens an exception range
// nor changes the CFG, expression, handler order or transfer target. Unknown
// sinks, mixed domains, shared entrances and nested regions remain unproved.
type protectedRetryRegion struct {
	path         []*core.Node
	continuation *core.Node
}

func protectedRetryClosedRegion(region, header *core.Node, cyclic *utils2.Set[*core.Node]) *protectedRetryRegion {
	if region == nil || header == nil || cyclic == nil || !cyclic.Has(region) ||
		!region.HasProtectedRange || region.ProtectedStartPC < 0 || region.ProtectedStartPC >= region.ProtectedEndPC {
		return nil
	}
	middle, ok := region.Statement.(*statements.MiddleStatement)
	if !ok || middle == nil || middle.Flag != statements.MiddleTryStart || len(region.Next) != 2 {
		return nil
	}
	var start, handler *core.Node
	for _, next := range region.Next {
		if next == nil {
			return nil
		}
		if next.IsCatchStart {
			handler = next
		} else {
			start = next
		}
	}
	if start == nil || handler == nil || !cyclic.Has(handler) || len(handler.Source) != 1 || handler.Source[0] != region ||
		handler.CatchHandler == nil || handler.CatchHandler.CatchAll || !handler.HasOriginPC || handler.OriginPC != handler.CatchHandler.EntryPC {
		return nil
	}
	rows := [][2]int{{region.ProtectedStartPC, region.ProtectedEndPC}}
	if region.SharedProtectedHandler {
		if len(region.SharedProtectedRanges) < 2 || len(region.SharedProtectedRanges) > 32 {
			return nil
		}
		rows = nil
		catchType := region.SharedProtectedRanges[0].CatchType
		if catchType == 0 {
			return nil
		}
		for _, row := range region.SharedProtectedRanges {
			if int(row.HandlerPc) != handler.CatchHandler.EntryPC || row.CatchType != catchType {
				return nil
			}
			rows = append(rows, [2]int{int(row.StartPc), int(row.EndPc)})
		}
		if !slices.Contains(rows, [2]int{region.ProtectedStartPC, region.ProtectedEndPC}) {
			return nil
		}
	}
	ranges, known := canonicalHandlerRanges(rows)
	original, originalKnown := canonicalHandlerRanges(handler.CatchHandler.ProtectedRanges)
	if !known || !originalKnown || !slices.Equal(ranges, original) {
		return nil
	}
	covered := func(pc int) bool { return finallyContains(ranges, pc) }
	state := map[*core.Node]uint8{}
	var path []*core.Node
	var continuation *core.Node
	returns := 0
	var visit func(*core.Node) bool
	visit = func(node *core.Node) bool {
		if node == header {
			return true
		}
		if node == nil || node == region || node.IsCatchStart || node.IsJmp || node.HasProtectedRange ||
			!node.HasOriginPC || len(node.EncodedJumps) != 0 || len(state) >= 512 {
			return false
		}
		if state[node] != 0 {
			return state[node] == 2
		}
		// A downstream return is a real continuation only if its complete
		// operand is outside EVERY row. A NEW outside one row with a protected
		// constructor (or vice versa) is mixed, and cannot prove either role.
		if ret, ok := node.Statement.(*statements.ReturnStatement); ok && ret != nil &&
			ret.HasOriginPC && ret.OriginPC == node.OriginPC && !covered(node.OriginPC) {
			terminal := true
			for _, next := range node.Next {
				terminal = terminal && IsEndNode(next)
			}
			proof := outsideHandlerDomainProof(ranges)
			if terminal && proof.block([]statements.Statement{ret}, func(pc int) bool { return pc >= 0 && !covered(pc) }, 0) {
				if continuation != nil && continuation != node {
					return false
				}
				continuation = node
				return true
			}
		}
		state[node] = 1
		path = append(path, node)
		switch statement := node.Statement.(type) {
		case *statements.ReturnStatement:
			if statement == nil || statement.JavaValue == nil || !statement.HasOriginPC || statement.OriginPC != node.OriginPC ||
				!finallyCoveredValue(statement.JavaValue, covered) {
				return false
			}
			if !covered(node.OriginPC) && !slices.ContainsFunc(ranges, func(row [2]int) bool { return row[1] == node.OriginPC }) {
				return false
			}
			effects, _ := values.InspectValue(statement.JavaValue)
			if effects&values.EffectThrow == 0 {
				return false // Pure returns do not require this ownership repair.
			}
			for _, next := range node.Next {
				if !IsEndNode(next) {
					return false
				}
			}
			returns++
			state[node] = 2
			return true
		case *statements.ConditionStatement:
			if statement == nil || len(node.Next) != 2 || !covered(node.OriginPC) || !finallyCoveredValue(statement.Condition, covered) {
				return false
			}
		case *statements.AssignStatement, *statements.ExpressionStatement:
			proof := handlerLayerProof{remaining: 512, active: map[statements.Statement]bool{}}
			if len(node.Next) != 1 || !covered(node.OriginPC) || !proof.block([]statements.Statement{statement}, covered, 0) {
				return false
			}
		default:
			return false
		}
		for _, next := range node.Next {
			if !visit(next) {
				return false
			}
		}
		state[node] = 2
		return true
	}
	// The private handler already belongs to the reverse-reachable cyclic
	// body. It proves a retry path even when every NORMAL path returns; an
	// additional explicit continue in the try is not required.
	if !visit(start) || returns == 0 && continuation == nil {
		return nil
	}
	for _, node := range path {
		if len(node.Source) == 0 {
			return nil
		}
		for _, source := range node.Source {
			if source != region && state[source] != 2 {
				return nil
			}
		}
	}
	return &protectedRetryRegion{path: path, continuation: continuation}
}

// protectedMonitorLoopExitNodes keeps a synchronized break-exit arm inside its
// enclosing loop body up through the matching monitor_exit. Without this,
// natural-loop reverse reachability treats the break arm as post-loop code,
// splits the synchronized block across the loop boundary, and strands a raw
// monitor_exit statement outside the loop.
func protectedMonitorLoopExitNodes(region, header *core.Node, cyclic *utils2.Set[*core.Node]) []*core.Node {
	if region == nil || header == nil || cyclic == nil || !cyclic.Has(region) {
		return nil
	}
	middle, ok := region.Statement.(*statements.MiddleStatement)
	if !ok || middle == nil || middle.Flag != statements.MiddleTryStart || len(region.Next) != 2 {
		return nil
	}
	var start, handler *core.Node
	for _, next := range region.Next {
		if next == nil {
			return nil
		}
		if next.IsCatchStart {
			handler = next
		} else {
			start = next
		}
	}
	if start == nil || handler == nil || handler.CatchHandler == nil || !handler.CatchHandler.CatchAll {
		return nil
	}
	owner := -1
	for _, src := range region.Source {
		if src == nil || !cyclic.Has(src) {
			continue
		}
		if ms, ok := src.Statement.(*statements.MiddleStatement); ok && ms != nil && ms.Flag == "monitor_enter" {
			if _, o, known := ms.OriginalMonitor(); known {
				owner = o
				break
			}
		}
	}
	if owner < 0 {
		return nil
	}
	ranges, ok := canonicalHandlerRanges(handler.CatchHandler.ProtectedRanges)
	if !ok || len(ranges) == 0 {
		return nil
	}
	covered := func(pc int) bool { return finallyContains(ranges, pc) }
	isMatchingExit := func(n *core.Node) bool {
		if n == nil {
			return false
		}
		ms, ok := n.Statement.(*statements.MiddleStatement)
		if !ok || ms == nil || ms.Flag != "monitor_exit" {
			return false
		}
		_, paired, known := ms.OriginalMonitor()
		return known && paired == owner
	}

	// Collect non-cyclic exit arms reachable from monitor-held cyclic nodes.
	visitedCyclic := map[*core.Node]bool{}
	queue := []*core.Node{start}
	var extra []*core.Node
	added := map[*core.Node]bool{}

	collectArm := func(seed *core.Node) ([]*core.Node, bool) {
		armState := map[*core.Node]uint8{}
		var armNodes []*core.Node
		exits := 0
		var walk func(*core.Node) bool
		walk = func(n *core.Node) bool {
			if n == nil || n == header || n == region || n.IsCatchStart {
				return false
			}
			if cyclic.Has(n) {
				return true
			}
			switch armState[n] {
			case 1:
				return false // cycle outside cyclic body
			case 2:
				return true
			}
			if len(armState) >= 64 {
				return false
			}
			armState[n] = 1
			if isMatchingExit(n) {
				exits++
				armNodes = append(armNodes, n)
				armState[n] = 2
				return true
			}
			if ms, ok := n.Statement.(*statements.MiddleStatement); ok && ms != nil && ms.Flag == "monitor_enter" {
				return false
			}
			if _, isGoto := n.Statement.(*statements.GOTOStatement); isGoto && len(n.Next) == 1 {
				if !walk(n.Next[0]) {
					return false
				}
				armNodes = append(armNodes, n)
				armState[n] = 2
				return true
			}
			if !n.HasOriginPC || !covered(n.OriginPC) || len(n.Next) == 0 {
				return false
			}
			for _, nxt := range loopAnalysisSuccessors(n) {
				if !walk(nxt) {
					return false
				}
			}
			armNodes = append(armNodes, n)
			armState[n] = 2
			return true
		}
		if !walk(seed) || exits == 0 {
			return nil, false
		}
		return armNodes, true
	}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == nil || cur == header || cur.IsCatchStart || visitedCyclic[cur] {
			continue
		}
		if len(visitedCyclic) >= 256 {
			break
		}
		visitedCyclic[cur] = true
		if isMatchingExit(cur) {
			continue
		}
		if !cyclic.Has(cur) {
			continue
		}
		for _, nxt := range loopAnalysisSuccessors(cur) {
			if nxt == nil || nxt == header || nxt.IsCatchStart {
				continue
			}
			if cyclic.Has(nxt) {
				if !visitedCyclic[nxt] {
					queue = append(queue, nxt)
				}
				continue
			}
			if added[nxt] {
				continue
			}
			if armNodes, valid := collectArm(nxt); valid {
				for _, an := range armNodes {
					if !added[an] {
						added[an] = true
						extra = append(extra, an)
					}
				}
			}
		}
	}
	return extra
}
