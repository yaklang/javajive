package core

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"sync"

	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

// EdgeKind records JVM flow, independently of the mutable structuring graph.
type EdgeKind uint8

const (
	EdgeFallthrough EdgeKind = iota
	EdgeTaken
	EdgeCase
	EdgeDefault
	EdgeException
)

type SemanticEdge struct {
	From, To     *OpCode
	Kind         EdgeKind
	CaseValue    int32
	HandlerOrder int
}

// SemanticCFG is a method-local snapshot taken before expression/region rewrites.
// Exception edges leave the throwing instruction's INPUT local state. They are
// never confused with the synthetic try-entry anchors used by the old structurer.
type SemanticCFG struct {
	Nodes      []*OpCode
	Edges      []SemanticEdge
	incoming   map[*OpCode][]int
	outgoing   map[*OpCode][]int
	slots      map[int]*slotDefinitions
	Updates    int
	order      map[*OpCode]int
	Err        error
	MaxUpdates int
	Work       *workbudget.Budget
	GraphScans int
	SetWork    int
	// IndexPeak/IndexEmitted/IndexWork are T24 stream stats (not a linearity proof).
	IndexPeak    int
	IndexEmitted uint64
	IndexWork    uint64
	FunctionType *types.JavaFuncType
	IsStatic     bool
	entryWidth   map[int]int
	// IrreducibleError records a normal-flow reducibility failure that is safe to
	// defer until the statement CFG can lower the region to source dispatch.
	IrreducibleError error
	structuring      *StructuringEvidence
	// analysis holds the T26 graph-analysis cache. SemanticCFG is immutable after
	// construction; epoch stays 0. Lazy-initialized on first GetOrCompute.
	analysis *graphAnalysisState
	// adjacency caches immutable node indexes and deduplicated successor lists.
	// Results are never exposed directly; analyses and test helpers receive clones.
	adjacencyOnce sync.Once
	nodeIndexes   map[*OpCode]int
	successors    [2][][]int
	// reaching owns the reusable sparse solver and graph-wide reachability for
	// slot queries. Both are request-local and mutated by a single decompiler.
	reaching    *SparseReaching
	reachable   []bool
	reachableOK bool
}

// MayThrowOpcode conservatively includes resolution/linkage, allocation, array,
// monitor and invocation failures, not only explicit athrow instructions.
func MayThrowOpcode(op int) bool {
	switch op {
	case OP_IDIV, OP_LDIV, OP_IREM, OP_LREM, OP_ATHROW,
		OP_IALOAD, OP_LALOAD, OP_FALOAD, OP_DALOAD, OP_AALOAD, OP_BALOAD, OP_CALOAD, OP_SALOAD,
		OP_IASTORE, OP_LASTORE, OP_FASTORE, OP_DASTORE, OP_AASTORE, OP_BASTORE, OP_CASTORE, OP_SASTORE,
		OP_GETFIELD, OP_PUTFIELD, OP_GETSTATIC, OP_PUTSTATIC,
		OP_INVOKEVIRTUAL, OP_INVOKESPECIAL, OP_INVOKESTATIC, OP_INVOKEINTERFACE, OP_INVOKEDYNAMIC,
		OP_NEW, OP_NEWARRAY, OP_ANEWARRAY, OP_MULTIANEWARRAY, OP_ARRAYLENGTH,
		OP_CHECKCAST, OP_INSTANCEOF, OP_MONITORENTER, OP_MONITOREXIT, OP_LDC, OP_LDC_W, OP_LDC2_W:
		return true
	}
	return false
}

func (d *Decompiler) buildSemanticCFG() (*SemanticCFG, error) {
	if err := d.validateControlFlow(); err != nil {
		return nil, err
	}
	return d.buildSemanticCFGUnchecked()
}

// buildSemanticCFGUnchecked assumes the opcode stream was already validated and
// has not been rewritten since (JSR inlining invalidates that assumption).
func (d *Decompiler) buildSemanticCFGUnchecked() (*SemanticCFG, error) {
	nHint := len(d.opCodes)
	g := &SemanticCFG{
		Nodes:        make([]*OpCode, 0, nHint),
		Edges:        make([]SemanticEdge, 0, nHint*2),
		order:        make(map[*OpCode]int, nHint),
		MaxUpdates:   1000000,
		incoming:     make(map[*OpCode][]int, nHint),
		outgoing:     make(map[*OpCode][]int, nHint),
		slots:        map[int]*slotDefinitions{},
		Work:         d.Work,
		FunctionType: d.FunctionType,
	}
	if d.originalFunctionType != nil {
		g.FunctionType = d.originalFunctionType
	}
	if d.FunctionContext != nil {
		g.IsStatic = d.FunctionContext.IsStatic
	}
	g.entryWidth = liveInSlotWidths(g.IsStatic, g.FunctionType)
	if d.MaxAnalysisUpdates > 0 {
		g.MaxUpdates = d.MaxAnalysisUpdates
	}
	for _, op := range d.opCodes {
		if op.Instr.OpCode != OP_START && op.Instr.OpCode != OP_END {
			g.order[op] = len(g.Nodes)
			g.Nodes = append(g.Nodes, op)
		}
	}
	target := func(pc int) *OpCode { return d.opCodes[d.offsetToOpcodeIndex[uint16(pc)]] }
	add := func(from, to *OpCode, kind EdgeKind, key int32, order int) error {
		if err := g.Work.Charge(workbudget.CounterGraphEdges, 1); err != nil {
			g.Err = err
			return err
		}
		g.Edges = append(g.Edges, SemanticEdge{from, to, kind, key, order})
		return nil
	}
	populateAdj := func() {
		nEdges := len(g.Edges)
		if nEdges == 0 {
			return
		}
		nNodes := len(g.Nodes)
		inDeg := make([]int, nNodes)
		outDeg := make([]int, nNodes)
		for i := range g.Edges {
			e := &g.Edges[i]
			if idx, ok := g.order[e.To]; ok {
				inDeg[idx]++
			}
			if idx, ok := g.order[e.From]; ok {
				outDeg[idx]++
			}
		}
		inSlab := make([]int, nEdges)
		outSlab := make([]int, nEdges)
		inOff, outOff := 0, 0
		for idx, op := range g.Nodes {
			if d := inDeg[idx]; d > 0 {
				g.incoming[op] = inSlab[inOff : inOff : inOff+d]
				inOff += d
			}
			if d := outDeg[idx]; d > 0 {
				g.outgoing[op] = outSlab[outOff : outOff : outOff+d]
				outOff += d
			}
		}
		for i := range g.Edges {
			e := &g.Edges[i]
			g.incoming[e.To] = append(g.incoming[e.To], i)
			g.outgoing[e.From] = append(g.outgoing[e.From], i)
		}
	}
	for i, op := range g.Nodes {
		if g.Err != nil {
			populateAdj()
			return g, g.Err
		}
		fall := true
		switch op.Instr.OpCode {
		case OP_RETURN, OP_IRETURN, OP_LRETURN, OP_FRETURN, OP_DRETURN, OP_ARETURN, OP_ATHROW:
			fall = false
		case OP_GOTO, OP_GOTO_W:
			if err := add(op, target(op.BranchTarget), EdgeTaken, 0, 0); err != nil {
				populateAdj()
				return g, err
			}
			fall = false
		case OP_JSR, OP_JSR_W, OP_RET:
			return nil, fmt.Errorf("semantic CFG requires inlined jsr/ret at PC %d", op.CurrentOffset)
		case OP_LOOKUPSWITCH, OP_TABLESWITCH:
			fall = false
			var switchErr error
			op.SwitchJmpCase.ForEach(func(v int, pc int32) bool {
				switchErr = add(op, target(int(pc)), EdgeCase, int32(v), 0)
				return switchErr == nil
			})
			if switchErr != nil {
				populateAdj()
				return g, switchErr
			}
			if err := add(op, target(int(op.SwitchDefaultOffset)), EdgeDefault, 0, 0); err != nil {
				populateAdj()
				return g, err
			}
		case OP_IFEQ, OP_IFNE, OP_IFLT, OP_IFGE, OP_IFGT, OP_IFLE, OP_IF_ICMPEQ, OP_IF_ICMPNE, OP_IF_ICMPLT, OP_IF_ICMPGE, OP_IF_ICMPGT, OP_IF_ICMPLE, OP_IF_ACMPEQ, OP_IF_ACMPNE, OP_IFNULL, OP_IFNONNULL:
			if err := add(op, target(op.BranchTarget), EdgeTaken, 0, 0); err != nil {
				populateAdj()
				return g, err
			}
		}
		if fall && i+1 < len(g.Nodes) {
			if err := add(op, g.Nodes[i+1], EdgeFallthrough, 0, 0); err != nil {
				populateAdj()
				return g, err
			}
		}
	}
	if len(d.ExceptionTable) > 0 {
		if err := g.addIndexedExceptionEdges(d, target, add); err != nil {
			populateAdj()
			return g, err
		}
	}
	populateAdj()
	if g.Err != nil {
		return g, g.Err
	}
	normal, layout := g.validateNormalRegions(), g.ValidateExceptionRegions()
	if g.Err != nil {
		return g, g.Err
	}
	if normal != nil || layout != nil {
		if layout != nil && (d.constantPoolGetter == nil || DefaultActiveSSABuilder == nil || d.effectiveSSATier() < SSATier4AllMethods) {
			return nil, layout
		}
		g.structuring = &StructuringEvidence{}
		if normal != nil && !errors.As(normal, &g.structuring.Normal) {
			return g, normal
		}
		if layout != nil && !errors.As(layout, &g.structuring.Layout) {
			return g, layout
		}
		g.IrreducibleError = normal
		if normal == nil {
			g.IrreducibleError = layout
		}
	}
	return g, nil
}

// HasDeferredIrreducibleControlFlow reports whether SemanticCFG admitted a
// normal-edge irreducible method for later statement-level state dispatch.
func (d *Decompiler) HasDeferredIrreducibleControlFlow() bool {
	return d != nil && d.semanticCFG != nil && d.semanticCFG.IrreducibleError != nil
}

// irreducibleBoundaryStackSupported decides whether live JVM stack words may
// cross a control boundary that the statement-level state dispatcher will
// rewrite. An empty stack is always safe. A non-empty stack is safe when every
// carried word is already a source-level value (constant or local) or when an
// effectful word's producer reaches the boundary through an effect-free carrier
// path. Otherwise the dispatcher would move the word's evaluation past the
// boundary (for example, a field read carried across an invocation) and change
// observable behavior.
//
// The certificate is per word rather than per edge: a conditional can leave an
// older operand below the branch itself, and every remaining word must be
// independently stable.
func (d *Decompiler) irreducibleBoundaryStackSupported() bool {
	if d == nil || d.semanticCFG == nil {
		return false
	}
	normalIncoming := make(map[*OpCode]int)
	for _, edge := range d.semanticCFG.Edges {
		if edge.Kind == EdgeException {
			if d.semanticCFG.structuring == nil || !d.semanticCFG.structuring.certified {
				return false
			}
			continue
		}
		if edge.To != nil {
			normalIncoming[edge.To]++
		}
	}
	for _, edge := range d.semanticCFG.Edges {
		if edge.Kind == EdgeException {
			continue
		}
		if edge.From == nil || edge.From.Instr == nil {
			return false
		}
		op := edge.From.Instr.OpCode
		boundary := edge.Kind != EdgeFallthrough || normalIncoming[edge.To] > 1 ||
			isConditionalBranchOpcode(op) || op == OP_GOTO || op == OP_GOTO_W ||
			op == OP_TABLESWITCH || op == OP_LOOKUPSWITCH
		if !boundary {
			continue
		}
		for item := edge.From.StackEntry; item != nil && item.parent != nil; item = item.parent {
			if !d.boundaryStackWordSupported(item.value, edge.From) {
				return false
			}
		}
	}
	return d.irreducibleBoundaryStackMergesSupported()
}

// irreducibleBoundaryStackMergesSupported proves that a target with several
// incoming edges does not reuse one predecessor's expression for another path.
// Equal values need no phi. Unequal values are safe only when the target stack
// word is a materialized stack-merge phi populated on each edge.
func (d *Decompiler) irreducibleBoundaryStackMergesSupported() bool {
	incoming := map[*OpCode][]*OpCode{}
	for _, edge := range d.semanticCFG.Edges {
		if edge.Kind == EdgeException {
			continue
		}
		if edge.To == nil || edge.From == nil {
			continue
		}
		incoming[edge.To] = append(incoming[edge.To], edge.From)
	}
	for target, sources := range incoming {
		if target == nil || len(sources) < 2 {
			continue
		}
		perSource := make([][]values.JavaValue, 0, len(sources))
		for _, source := range sources {
			perSource = append(perSource, boundaryStackWords(source.StackEntry))
		}
		depth := len(perSource[0])
		for _, words := range perSource[1:] {
			if len(words) != depth {
				return false
			}
		}
		if depth == 0 {
			continue
		}
		for index := 0; index < depth; index++ {
			same := true
			for _, words := range perSource[1:] {
				if !boundaryStackWordsEquivalent(perSource[0][index], words[index]) {
					same = false
					break
				}
			}
			if same {
				continue
			}
			// Unequal per-path values must be materialized before the target runs.
			// stackConsumed[0] is the top word the target actually reads; using the
			// target's post-stack here would inspect a value the instruction just
			// produced (or an empty stack after a store).
			if in := d.StructuringInput(); index == 0 && in != nil && in.PerSite && in.stackInputs[target.CurrentOffset] != nil {
				continue
			}
			if index != 0 || len(target.stackConsumed) == 0 || !boundaryStackWordIsPhi(target.stackConsumed[0]) {
				return false
			}
		}
	}
	return true
}

func boundaryStackWords(entry *StackItem) []values.JavaValue {
	words := []values.JavaValue{}
	for item := entry; item != nil && item.parent != nil; item = item.parent {
		words = append(words, item.value)
	}
	return words
}

func boundaryStackWordIsPhi(value values.JavaValue) bool {
	value = values.UnpackSoltValue(value)
	ref, ok := value.(*values.JavaRef)
	return ok && ref != nil && ref.IsStackMergePhi()
}

// boundaryStackWordsEquivalent compares the values on two incoming paths. It
// is intentionally conservative: unknown value kinds compare by identity only,
// while literals, locals, field reads and calls compare structurally so the
// dispatcher may reuse an equal expression on every path.
func boundaryStackWordsEquivalent(first, second values.JavaValue) bool {
	return boundaryStackWordsEquivalentDepth(first, second, 0)
}

func boundaryStackWordsEquivalentDepth(first, second values.JavaValue, depth int) bool {
	if depth > 32 {
		return false
	}
	first = values.UnpackSoltValue(first)
	second = values.UnpackSoltValue(second)
	if first == nil || second == nil {
		return first == nil && second == nil
	}
	if first == second {
		return true
	}
	if values.IsNullLiteral(first) || values.IsNullLiteral(second) {
		return values.IsNullLiteral(first) && values.IsNullLiteral(second)
	}
	next := depth + 1
	switch left := first.(type) {
	case *values.JavaLiteral:
		right, ok := second.(*values.JavaLiteral)
		return ok && right != nil &&
			boundaryStackTypeEquivalent(left.Type(), right.Type()) &&
			reflect.DeepEqual(left.Data, right.Data) &&
			reflect.DeepEqual(left.Units, right.Units)
	case *values.JavaRef:
		right, ok := second.(*values.JavaRef)
		if !ok || right == nil {
			return false
		}
		if left.IsThis || right.IsThis {
			return left.IsThis && right.IsThis
		}
		return left.VarUid != "" && left.VarUid == right.VarUid
	case *values.JavaClassMember:
		right, ok := second.(*values.JavaClassMember)
		return ok && right != nil && left.Name == right.Name &&
			left.Member == right.Member && left.Description == right.Description &&
			boundaryStackTypeEquivalent(left.JavaType, right.JavaType)
	case *values.RefMember:
		right, ok := second.(*values.RefMember)
		return ok && right != nil && left.Member == right.Member &&
			boundaryStackTypeEquivalent(left.JavaType, right.JavaType) &&
			boundaryStackWordsEquivalentDepth(left.Object, right.Object, next)
	case *values.FunctionCallExpression:
		right, ok := second.(*values.FunctionCallExpression)
		if !ok || right == nil || left.ClassName != right.ClassName ||
			left.FunctionName != right.FunctionName || left.Descriptor != right.Descriptor ||
			left.IsStatic != right.IsStatic || len(left.Arguments) != len(right.Arguments) ||
			!boundaryStackTypeEquivalent(left.Type(), right.Type()) ||
			!boundaryStackTypeEquivalent(left.SourceReturnType, right.SourceReturnType) {
			return false
		}
		if !left.IsStatic && !boundaryStackWordsEquivalentDepth(left.Object, right.Object, next) {
			return false
		}
		for i := range left.Arguments {
			if !boundaryStackWordsEquivalentDepth(left.Arguments[i], right.Arguments[i], next) {
				return false
			}
		}
		return true
	case *values.JavaExpression:
		right, ok := second.(*values.JavaExpression)
		if !ok || right == nil || left.Op != right.Op || len(left.Values) != len(right.Values) ||
			!boundaryStackTypeEquivalent(left.Typ, right.Typ) {
			return false
		}
		for i := range left.Values {
			if !boundaryStackWordsEquivalentDepth(left.Values[i], right.Values[i], next) {
				return false
			}
		}
		return true
	case *values.CastExpression:
		right, ok := second.(*values.CastExpression)
		return ok && right != nil && boundaryStackTypeEquivalent(left.TargetType, right.TargetType) &&
			boundaryStackWordsEquivalentDepth(left.Value, right.Value, next)
	case *values.TernaryExpression:
		right, ok := second.(*values.TernaryExpression)
		return ok && right != nil &&
			boundaryStackWordsEquivalentDepth(left.Condition, right.Condition, next) &&
			boundaryStackWordsEquivalentDepth(left.TrueValue, right.TrueValue, next) &&
			boundaryStackWordsEquivalentDepth(left.FalseValue, right.FalseValue, next)
	case *values.JavaArrayMember:
		right, ok := second.(*values.JavaArrayMember)
		return ok && right != nil &&
			boundaryStackWordsEquivalentDepth(left.Object, right.Object, next) &&
			boundaryStackWordsEquivalentDepth(left.Index, right.Index, next)
	case *values.ArrayLengthExpression:
		right, ok := second.(*values.ArrayLengthExpression)
		return ok && right != nil && boundaryStackWordsEquivalentDepth(left.Array, right.Array, next)
	case *values.JavaCompare:
		right, ok := second.(*values.JavaCompare)
		return ok && right != nil &&
			boundaryStackWordsEquivalentDepth(left.JavaValue1, right.JavaValue1, next) &&
			boundaryStackWordsEquivalentDepth(left.JavaValue2, right.JavaValue2, next)
	default:
		return false
	}
}

func boundaryStackTypeEquivalent(first, second types.JavaType) bool {
	if first == nil || second == nil {
		return first == nil && second == nil
	}
	return reflect.DeepEqual(first.RawType(), second.RawType()) && first.IsArray() == second.IsArray() &&
		first.ArrayDim() == second.ArrayDim()
}

// boundaryStackWordSupported proves one live boundary word. A reference or
// constant is already a source value. A composite value is safe only when it
// has no unmodelled effects and its producer reaches the boundary directly
// through instructions which cannot observe or change its evaluation.
func (d *Decompiler) boundaryStackWordSupported(value values.JavaValue, source *OpCode) bool {
	if value == nil || values.IsNullLiteral(value) {
		return true
	}
	plain := values.UnpackSoltValue(value)
	if plain == nil {
		return true
	}
	switch plain := plain.(type) {
	case *values.JavaLiteral:
		return true
	case *values.JavaRef:
		// A JavaRef is an already materialized local read. It remains valid
		// unless the same JVM slot is overwritten before the boundary, which
		// would make a source-level name read observe the new value.
		return d.boundaryLocalRefSupported(plain, source)
	}
	effect, _ := values.InspectValue(plain)
	if effect&values.EffectOpaque != 0 {
		return false
	}
	if effect == 0 {
		return true
	}
	if _, allocation := plain.(*values.NewExpression); allocation {
		// An uninitialized allocation identity cannot be represented by a
		// source-level state variable; keep it on its original straight-line
		// constructor path instead of moving it into a dispatcher case.
		return false
	}
	producer := d.stackValueProducers[plain]
	if producer == nil {
		return false
	}
	return d.effectFreeCarrierPath(producer, source, boundaryStackValueIsReference(plain))
}

// boundaryLocalRefSupported keeps a loaded local value stable across the
// boundary. The producer load and the boundary source are the only permitted
// uses of that JVM slot on the carrier path; a store to the same slot would
// make later source text read a different value than the word already on the
// JVM stack.
func (d *Decompiler) boundaryLocalRefSupported(ref *values.JavaRef, source *OpCode) bool {
	if ref == nil {
		return true
	}
	producer := d.stackValueProducers[ref]
	slot := -1
	if producer != nil && producer.Instr != nil {
		slot = GetRetrieveIdx(producer)
	}
	if slot < 0 && ref.IsParam {
		if parameterSlot, ok := ref.OriginalParameterSlot(); ok {
			slot = parameterSlot
		}
	}
	if slot < 0 || producer == nil {
		// No load/store evidence: parameter, receiver, synthetic stack-merge
		// local, or a value already materialized by another proof.
		return true
	}
	return d.sameSlotStoreOnCarrierPath(producer, source, slot) == carrierStable
}

type carrierStability uint8

const (
	carrierUnknown carrierStability = iota
	carrierStable
	carrierOverwritten
)

func (d *Decompiler) sameSlotStoreOnCarrierPath(producer, source *OpCode, slot int) carrierStability {
	if producer == nil || source == nil || slot < 0 {
		return carrierUnknown
	}
	found := false
	complete := d.walkBoundaryCarrierPath(producer, source, func(node *OpCode) bool {
		if node == nil || node.Instr == nil {
			return false
		}
		if node != producer && GetStoreIdx(node) == slot {
			found = true
			return false
		}
		return true
	})
	if found {
		return carrierOverwritten
	}
	if complete {
		return carrierStable
	}
	return carrierUnknown
}

// boundaryStackValueIsReference treats unknown types as references so that
// writes on the carrier path are not assumed to be harmless.
func boundaryStackValueIsReference(value values.JavaValue) bool {
	if value == nil || value.Type() == nil {
		return true
	}
	typ := value.Type()
	if typ.IsArray() {
		return true
	}
	primer, ok := typ.RawType().(*types.JavaPrimer)
	if !ok || primer == nil {
		return true
	}
	return primer.Name == types.JavaString
}

// effectFreeCarrierPath checks every instruction on a producer-to-boundary path
// except the producer and the boundary source itself. The boundary source may
// be a conditional or goto: it has no operand evaluation left, and the target
// starts immediately after the synthetic state assignment. Local stores are
// harmless for primitive words because preserveStackAcrossWrite snapshots the
// word before such a store; references are not snapshotted, so any write is
// treated as a barrier for them.
func (d *Decompiler) effectFreeCarrierPath(producer, source *OpCode, reference bool) bool {
	return d.walkBoundaryCarrierPath(producer, source, func(node *OpCode) bool {
		return !boundaryCarrierBarrier(node.Instr, reference)
	})
}

// walkBoundaryCarrierPath visits every node on a producer-to-boundary path
// except the producer itself. It includes the boundary source: a fallthrough
// source can be an effectful instruction even though a branch or goto source
// is only control flow. Producer == source is accepted because the target case
// consumes the value the source already produced.
func (d *Decompiler) walkBoundaryCarrierPath(producer, source *OpCode, visit func(*OpCode) bool) bool {
	if producer == nil || producer.Instr == nil || source == nil || source.Instr == nil {
		return false
	}
	if producer == source {
		return true
	}
	canReach := map[*OpCode]bool{}
	pending := []*OpCode{source}
	for len(pending) > 0 {
		n := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if n == nil || canReach[n] {
			continue
		}
		if len(canReach) >= 512 {
			return false
		}
		canReach[n] = true
		if n == producer {
			continue
		}
		for _, pred := range n.Source {
			if pred != nil {
				pending = append(pending, pred)
			}
		}
	}
	if !canReach[producer] {
		return false
	}
	seen := map[*OpCode]bool{}
	pending = []*OpCode{producer}
	edges := 0
	for len(pending) > 0 {
		n := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if n == nil || seen[n] {
			continue
		}
		if len(seen) >= 512 {
			return false
		}
		seen[n] = true
		if n != producer && !visit(n) {
			return false
		}
		if n == source {
			continue
		}
		for _, next := range n.Target {
			if next == nil || !canReach[next] {
				continue
			}
			edges++
			if edges > 8192 {
				return false
			}
			pending = append(pending, next)
		}
	}
	return seen[source]
}

func boundaryCarrierBarrier(instr *Instruction, reference bool) bool {
	if instr == nil {
		return true
	}
	if reference && stackLifetimeWrite(instr.OpCode) {
		return true
	}
	switch instr.OpCode {
	case OP_INVOKEVIRTUAL, OP_INVOKESPECIAL, OP_INVOKESTATIC, OP_INVOKEINTERFACE, OP_INVOKEDYNAMIC,
		OP_GETFIELD, OP_PUTFIELD, OP_GETSTATIC, OP_PUTSTATIC,
		OP_IALOAD, OP_LALOAD, OP_FALOAD, OP_DALOAD, OP_AALOAD, OP_BALOAD, OP_CALOAD, OP_SALOAD,
		OP_IASTORE, OP_LASTORE, OP_FASTORE, OP_DASTORE, OP_AASTORE, OP_BASTORE, OP_CASTORE, OP_SASTORE,
		OP_ARRAYLENGTH, OP_NEW, OP_NEWARRAY, OP_ANEWARRAY, OP_MULTIANEWARRAY,
		OP_MONITORENTER, OP_MONITOREXIT, OP_ATHROW,
		OP_CHECKCAST, OP_INSTANCEOF,
		OP_IDIV, OP_LDIV, OP_FDIV, OP_DDIV, OP_IREM, OP_LREM, OP_FREM, OP_DREM,
		OP_LDC, OP_LDC_W, OP_LDC2_W:
		return true
	}
	return false
}

func (g *SemanticCFG) canDeferIrreducible() bool {
	// A production witness is finalized after frame analysis. Raw graphs
	// without the certificate can establish only simple normal flow.
	if g.structuring != nil && g.structuring.certified {
		return true
	}
	for _, edge := range g.Edges {
		if edge.Kind == EdgeException {
			return false
		}
	}
	for _, node := range g.Nodes {
		if node == nil || node.Instr == nil {
			return false
		}
		switch node.Instr.OpCode {
		case OP_NEW, OP_MONITORENTER, OP_MONITOREXIT:
			return false
		}
	}
	return true
}

func liveInSlotWidths(isStatic bool, ft *types.JavaFuncType) map[int]int {
	out := map[int]int{}
	slot := 0
	if !isStatic {
		out[0] = 1
		slot = 1
	}
	if ft == nil {
		return out
	}
	for _, p := range ft.ParamTypes {
		w := 1
		if p != nil {
			w = GetTypeSize(p)
		}
		if w < 1 {
			w = 1
		}
		out[slot] = w
		slot += w
	}
	return out
}

func (g *SemanticCFG) liveInWidth(slot int) int {
	if g == nil || g.entryWidth == nil {
		return 0
	}
	return g.entryWidth[slot]
}

func (g *SemanticCFG) liveInIsCat2Tail(slot int) bool {
	if g == nil || slot <= 0 {
		return false
	}
	return g.liveInWidth(slot-1) == 2
}

func (g *SemanticCFG) addIndexedExceptionEdges(d *Decompiler, target func(int) *OpCode, add func(*OpCode, *OpCode, EdgeKind, int32, int) error) error {
	ranges := ExceptionTableAsRanges(d.ExceptionTable)
	throwOps := make([]*OpCode, 0, 8)
	for _, op := range g.Nodes {
		if op == nil || op.Instr == nil {
			continue
		}
		if MayThrowOpcode(op.Instr.OpCode) {
			throwOps = append(throwOps, op)
		}
	}
	var stats ExceptionIndexStats
	sweep, err := newExceptionSweep(ranges, g.Work, &stats)
	if err != nil {
		g.Err = err
		g.GraphScans += int(stats.IndexWork)
		g.IndexWork = stats.IndexWork
		return err
	}
	g.GraphScans += int(stats.IndexWork)
	var lastPC uint16
	have := false
	for _, op := range throwOps {
		if err := g.Work.Check(); err != nil {
			g.Err = err
			g.recordIndexStats(stats)
			return err
		}
		pc := op.CurrentOffset
		if !have || pc != lastPC {
			before := stats.IndexWork
			if err := sweep.advanceTo(pc, g.Work, &stats); err != nil {
				g.Err = err
				g.GraphScans += int(stats.IndexWork - before)
				g.recordIndexStats(stats)
				return err
			}
			g.GraphScans += int(stats.IndexWork - before)
			lastPC, have = pc, true
		}
		if len(sweep.active) == 0 {
			continue
		}
		buffered := 0
		for _, order := range sweep.active {
			if err := g.Work.Charge(workbudget.CounterGraphScans, 1); err != nil {
				g.Err = err
				g.recordIndexStats(stats)
				return err
			}
			g.GraphScans++
			stats.CandidateScans++
			h := sweep.table[order]
			buffered++
			if buffered > stats.PeakBuffered {
				stats.PeakBuffered = buffered
			}
			// add() charges CounterGraphEdges before appending the retained edge.
			if err := add(op, target(int(h.HandlerPc)), EdgeException, 0, order); err != nil {
				g.recordIndexStats(stats)
				return err
			}
			stats.EmittedEdges++
			if h.CatchType == 0 {
				break
			}
		}
	}
	g.recordIndexStats(stats)
	return nil
}

func (g *SemanticCFG) recordIndexStats(stats ExceptionIndexStats) {
	g.IndexPeak = stats.PeakBuffered
	g.IndexEmitted = stats.EmittedEdges
	g.IndexWork = stats.IndexWork
}

type definitionSet map[*OpCode]struct{} // nil is the stable method-entry definition
// slotDefinitions holds one slot's facts. Production populates indexed from the
// sparse solver; legacy unit fixtures may populate in/reachable instead.
type slotDefinitions struct {
	in               map[*OpCode]definitionSet // legacy fixture representation
	reachable        map[*OpCode]bool          // legacy fixture representation
	indexed          []defSet                  // production node-indexed immutable facts
	reachableIndexed []bool
}

func (g *SemanticCFG) solveSlot(slot int) *slotDefinitions {
	if cached := g.slots[slot]; cached != nil {
		return cached
	}
	facts := g.sparseSolveToSlotDefs(slot)
	g.slots[slot] = facts
	return facts
}

func (g *SemanticCFG) sparseSolveToSlotDefs(slot int) *slotDefinitions {
	facts := &slotDefinitions{}
	if g == nil || len(g.Nodes) == 0 {
		return facts
	}
	if g.reaching == nil {
		g.reaching = NewSparseReaching(g)
	}
	beforeMerges := g.reaching.merges
	arr, seen, err := g.reaching.solveFacts(slot)
	g.SetWork += int(g.reaching.merges - beforeMerges)
	if err != nil {
		if g.Err == nil {
			g.Err = err
		}
		// Preserve the legacy failure view: the entry node still reports its
		// live-in identity while g.Err fails the analysis closed.
		if len(g.Nodes) > 0 {
			facts.in = map[*OpCode]definitionSet{g.Nodes[0]: {nil: {}}}
			facts.reachable = map[*OpCode]bool{g.Nodes[0]: true}
		}
		return facts
	}
	if !g.reachableOK {
		g.reachable = make([]bool, len(g.Nodes))
		for _, node := range seen {
			g.reachable[node] = true
		}
		g.reachableOK = true
	}
	if g.Work != nil {
		for i, set := range arr {
			if err := g.Work.Check(); err != nil {
				g.Err = err
				return facts
			}
			if i >= len(g.reachable) || !g.reachable[i] {
				arr[i] = defSet{}
				continue
			}
			// Preserve the old pointer-map conversion's logical billing even though
			// no pointer maps are allocated.
			if err := g.Work.Charge(workbudget.CounterSetElementWork, int64(len(set.ids))); err != nil {
				g.Err = err
				return facts
			}
		}
	}
	facts.indexed = arr
	facts.reachableIndexed = g.reachable
	return facts
}

// indexOfNodeCached resolves a node without allocating a per-query map and
// without forcing the T26 adjacency cache: reaching queries only need the
// construction-order index.
func (g *SemanticCFG) indexOfNodeCached(at *OpCode) (int, bool) {
	if g == nil || at == nil {
		return 0, false
	}
	if g.order != nil {
		if index, ok := g.order[at]; ok {
			return index, true
		}
		return 0, false
	}
	for index, node := range g.Nodes {
		if node == at {
			return index, true
		}
	}
	return 0, false
}

// ReachingDefinitions returns definition identities in bytecode order, including
// iinc's read/write identity. The separate entry flag is not a fabricated store.
func (g *SemanticCFG) ReachingDefinitions(at *OpCode, slot int) ([]*OpCode, bool) {
	facts := g.solveSlot(slot)
	if facts.indexed != nil {
		index, ok := g.indexOfNodeCached(at)
		if !ok || index < 0 || index >= len(facts.indexed) ||
			index >= len(facts.reachableIndexed) || !facts.reachableIndexed[index] {
			return nil, false
		}
		set := facts.indexed[index]
		out := make([]*OpCode, 0, len(set.ids))
		entry := false
		for _, id := range set.ids {
			if id == entryDefID {
				entry = true
				continue
			}
			if int(id) >= 0 && int(id) < len(g.Nodes) {
				out = append(out, g.Nodes[id])
			}
		}
		return out, entry
	}
	set := facts.in[at]
	out := make([]*OpCode, 0, len(set))
	_, entry := set[nil]
	for op := range set {
		if op != nil {
			out = append(out, op)
		}
	}
	sort.Slice(out, func(i, j int) bool { return g.order[out[i]] < g.order[out[j]] })
	return out, entry
}

// reachingStores is the adapter used by existing JavaRef/web consumers. iinc
// updates the same source variable; follow its input definitions rather than
// requiring the old simulator to invent a second JavaRef for the increment.
func (d *Decompiler) reachingStores(at *OpCode, slot int) ([]*OpCode, bool) {
	if d.semanticCFG == nil {
		return reachingStoresOf(at, slot)
	}
	g := d.semanticCFG
	// The indexed query already returns a fresh slice in bytecode order. Only
	// the iinc chain needs the transitive map/sort fallback.
	direct, directEntry := g.ReachingDefinitions(at, slot)
	hasIncrement := false
	for _, store := range direct {
		if store.Instr != nil && store.Instr.OpCode == OP_IINC {
			hasIncrement = true
			break
		}
	}
	if !hasIncrement {
		return direct, directEntry
	}
	pending := []*OpCode{at}
	seen := map[*OpCode]bool{}
	defs := map[*OpCode]bool{}
	entry := false
	for len(pending) > 0 {
		cur := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[cur] {
			continue
		}
		seen[cur] = true
		stores, e := g.ReachingDefinitions(cur, slot)
		entry = entry || e
		for _, store := range stores {
			if store.Instr.OpCode == OP_IINC {
				pending = append(pending, store)
			} else {
				defs[store] = true
			}
		}
	}
	out := make([]*OpCode, 0, len(defs))
	for op := range defs {
		out = append(out, op)
	}
	sort.Slice(out, func(i, j int) bool { return g.order[out[i]] < g.order[out[j]] })
	return out, entry
}
