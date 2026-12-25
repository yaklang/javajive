package core

import (
	"fmt"
	"slices"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

const MaxDispatchTransfers = 32768

// All keys in this certificate name validated instructions. Rewriters allocate
// their own instance IDs and never write them back into the instruction graph.
type StructuringEvidence struct {
	Normal         *NormalRegionWitness
	Layout         *ExceptionLayoutWitness
	MissingTryBody *uint16
	PerSite        bool
	DelegationPC   int
	Sites          map[uint16]StructuringSite
	Blocks         []StructuringBlock
	EntryMoves     []statements.Statement
	Bindings       map[uint16]*values.JavaRef
	CatchWebRefs   map[uint16]*values.JavaRef
	ArgumentLocals []*values.JavaRef
	WebRefs        map[int]*values.JavaRef
	MoveWebs       map[int]bool
	certified      bool
	reachable      map[*OpCode]bool
	stackInputs    map[uint16]*values.JavaRef
	catchTypes     map[uint16]types.JavaType
	argumentSites  map[uint16]bool
}

type StructuringSite struct {
	Raw, Effective []ActiveSSARange
	Types          []types.JavaType
	Spills         []statements.Statement
	Dynamic        bool
	Shadowed       []bool
}

type StructuringBlock struct {
	PC       uint16
	Ops      []statements.Statement
	Edges    []StructuringEdge
	Negative bool
}

type StructuringEdge struct {
	Key   ActiveSSAEdgeKey
	Moves []statements.Statement
}

type missingTryBody struct{ PC uint16 }

func (e *missingTryBody) Error() string { return fmt.Sprintf("not found try body at PC %d", e.PC) }

func (d *Decompiler) newStructuringAttempt() *Decompiler {
	r := NewDecompiler(d.bytecodes, d.constantPoolGetter)
	origFT := d.FunctionType
	if d.originalFunctionType != nil {
		origFT = d.originalFunctionType
	}
	r.FunctionContext, r.FunctionType, r.BaseVarId = d.FunctionContext, origFT, d.BaseVarId
	r.ConstantPoolLiteralGetter, r.ConstantPoolInvokeDynamicInfo = d.ConstantPoolLiteralGetter, d.ConstantPoolInvokeDynamicInfo
	r.ExceptionTable, r.BootstrapMethods = d.ExceptionTable, d.BootstrapMethods
	r.RecordComponents, r.TypeSupertypes = d.RecordComponents, d.TypeSupertypes
	r.OriginalLambdaDeclaration, r.SerializableLambdaSource = d.OriginalLambdaDeclaration, d.SerializableLambdaSource
	r.OriginalOwnStaticFinalStore = d.OriginalOwnStaticFinalStore
	r.LambdaReceiverCapture, r.LambdaCaptureOrderSlots = d.LambdaReceiverCapture, d.LambdaCaptureOrderSlots
	r.DumpClassLambdaMethod, r.DumpClassLambdaMethodWithAdapter = d.DumpClassLambdaMethod, d.DumpClassLambdaMethodWithAdapter
	r.DumpClassLambdaMethodAtOrigin, r.DumpClassLambdaSourceAtOrigin = d.DumpClassLambdaMethodAtOrigin, d.DumpClassLambdaSourceAtOrigin
	r.RetainUnprovedSource, r.TargetSourceVersion, r.ClassMajor = d.RetainUnprovedSource, d.TargetSourceVersion, d.ClassMajor
	r.Aggressive, r.EnableShadowIR, r.SSATier = d.Aggressive, d.EnableShadowIR, d.SSATier
	r.CodeLimits, r.MaxAnalysisUpdates, r.Trace, r.Work = d.CodeLimits, d.MaxAnalysisUpdates, d.Trace, d.Work
	if len(d.forcedLoweredStackPhis) > 0 {
		r.forcedLoweredStackPhis = make(map[uint16]bool, len(d.forcedLoweredStackPhis))
		for pc, forced := range d.forcedLoweredStackPhis {
			r.forcedLoweredStackPhis[pc] = forced
		}
	}
	return r
}

// TernaryMergePCForCondition returns the bytecode offset of the value-ternary
// stack join that consumed the condition at condPC, if any.
func (d *Decompiler) TernaryMergePCForCondition(condPC int) (uint16, bool) {
	if d == nil || len(d.conditionToMergePC) == 0 {
		return 0, false
	}
	mergePC, ok := d.conditionToMergePC[condPC]
	return mergePC, ok
}

// PrepareForcedStackPhiAttempt returns a fresh decompilation attempt that
// lowers mergePC via lowerClosedStackPhi instead of collapsing its routing
// conditions into a value ternary. Bounded to at most 4 forced merges per method.
func (d *Decompiler) PrepareForcedStackPhiAttempt(mergePC uint16) (*Decompiler, bool) {
	if d == nil || len(d.forcedLoweredStackPhis) >= 4 || d.forcedLoweredStackPhis[mergePC] {
		return nil, false
	}
	retry := d.newStructuringAttempt()
	if retry.forcedLoweredStackPhis == nil {
		retry.forcedLoweredStackPhis = map[uint16]bool{}
	}
	retry.forcedLoweredStackPhis[mergePC] = true
	return retry, true
}

func (d *Decompiler) StructuringInput() *StructuringEvidence {
	if d == nil || d.semanticCFG == nil {
		return nil
	}
	return d.semanticCFG.structuring
}

func (d *Decompiler) certifyStructuring() error {
	g := d.semanticCFG
	input := g.structuring
	if input == nil && d.ActiveSSA != nil && len(d.ActiveSSA.CatchByHandlerPC) != 0 {
		for _, n := range g.Nodes {
			if _, handler := d.ActiveSSA.CatchAtHandlerPC(n.CurrentOffset); !handler {
				continue
			}
			if err := d.Work.Charge(workbudget.CounterGraphScans, int64(len(g.incoming[n])+1)); err != nil {
				return err
			}
			if !d.privateCatchEntry(n) {
				input = &StructuringEvidence{PerSite: true}
				g.structuring = input
				break
			}
		}
	}
	if input == nil {
		return nil
	}
	input.reachable = map[*OpCode]bool{}
	localRegions := !input.PerSite && input.Normal != nil && input.Layout == nil && d.ActiveSSA != nil &&
		d.FunctionContext != nil && d.FunctionContext.FunctionName != "<init>"
	privateHandlers := map[*OpCode]bool{}
	todo := []*OpCode{g.Nodes[0]}
	for len(todo) > 0 {
		op := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if input.reachable[op] {
			continue
		}
		input.reachable[op] = true
		if err := d.Work.Charge(workbudget.CounterGraphScans, int64(len(g.outgoing[op])+1)); err != nil {
			return err
		}
		var switchEntries map[*OpCode]bool
		if localRegions && len(d.ExceptionTable) != 0 && IsSwitchOpcode(op.Instr.OpCode) {
			switchEntries = make(map[*OpCode]bool)
		}
		for _, i := range g.outgoing[op] {
			e := g.Edges[i]
			todo = append(todo, e.To)
			if switchEntries != nil && e.Kind != EdgeException {
				// A shared default/case port has multiple switch roles after
				// splitting. Keep those roles on original instruction edges.
				if switchEntries[e.To] {
					input.PerSite = true
				}
				switchEntries[e.To] = true
			}
			if e.Kind == EdgeException && !input.PerSite {
				if site, ok := d.ActiveSSA.SiteAtPC(op.CurrentOffset); ok && len(site.Moves) != 0 {
					input.PerSite = true
					continue
				}
				private, checked := privateHandlers[e.To]
				if localRegions && !checked {
					if err := d.Work.Charge(workbudget.CounterGraphScans, int64(len(g.incoming[e.To])+1)); err != nil {
						return err
					}
					private = d.privateCatchEntry(e.To)
					privateHandlers[e.To] = private
				}
				input.PerSite = !private
			}
		}
	}
	if localRegions && !input.PerSite && len(d.ExceptionTable) != 0 {
		closed, err := d.closedTryEntries(input)
		if err != nil {
			return err
		}
		input.PerSite = !closed
	}
	if !input.PerSite {
		input.certified = d.ActiveSSA != nil
		if !g.canDeferIrreducible() {
			return g.IrreducibleError
		}
		return nil
	}
	if d.ActiveSSA == nil {
		return fmt.Errorf("%w: per-site projection requires verified frames", ErrSSALoweringCoverage)
	}
	input.stackInputs = map[uint16]*values.JavaRef{}
	input.catchTypes = map[uint16]types.JavaType{}
	input.CatchWebRefs = map[uint16]*values.JavaRef{}
	typedRows := map[int]bool{}
	input.Sites = map[uint16]StructuringSite{}
	input.Bindings = map[uint16]*values.JavaRef{}
	var stats ExceptionIndexStats
	sweep, err := newExceptionSweep(ExceptionTableAsRanges(d.ExceptionTable), d.Work, &stats)
	if err != nil {
		return err
	}
	arms := 0
	for _, op := range g.Nodes {
		if !input.reachable[op] || !MayThrowOpcode(op.Instr.OpCode) {
			continue
		}
		pc := op.CurrentOffset
		if err := sweep.advanceTo(pc, d.Work, &stats); err != nil {
			return err
		}
		if err := d.Work.Charge(workbudget.CounterGraphScans, int64(len(sweep.active)+1)); err != nil {
			return err
		}
		if err := d.Work.CheckAlloc(int64(len(sweep.active)) * 96); err != nil {
			return err
		}
		var site StructuringSite
		var exceptional []int
		for _, i := range g.outgoing[op] {
			e := g.Edges[i]
			if e.Kind == EdgeException {
				exceptional = append(exceptional, i)
			}
		}
		stopped := false
		for _, i := range sweep.active {
			h := sweep.table[i]
			row := ActiveSSARange{Start: h.StartPc, End: h.EndPc, Handler: h.HandlerPc, CatchType: h.CatchType, Order: i}
			site.Raw = append(site.Raw, row)
			if stopped {
				continue
			}
			if _, ok := d.ActiveSSA.CatchAtHandlerPC(h.HandlerPc); !ok {
				return fmt.Errorf("%w: missing catch binding at PC %d", ErrSSALoweringCoverage, h.HandlerPc)
			}
			if len(exceptional) <= len(site.Effective) {
				return fmt.Errorf("%w at PC %d", ErrSSALoweringCoverage, pc)
			}
			edge := g.Edges[exceptional[len(site.Effective)]]
			if edge.HandlerOrder != i || edge.To.CurrentOffset != h.HandlerPc {
				return fmt.Errorf("%w: handler edge at PC %d", ErrSSALoweringCoverage, pc)
			}
			typ := types.NewJavaClass("java.lang.Throwable")
			if h.CatchType != 0 {
				typ = d.GetValueFromPool(int(h.CatchType)).Type()
			}
			if !typedRows[i] {
				typedRows[i] = true
				joined := typ
				if previous := input.catchTypes[h.HandlerPc]; previous != nil {
					joined = types.CommonSuperTypeVia(previous, typ, d.FunctionContext.SiblingSuperTypes)
					if name, known := types.ClassFQNOf(joined); !known || !types.IsReferenceSubtypeBridged(name, "java.lang.Throwable", d.FunctionContext.SiblingSuperTypes) {
						joined = types.NewJavaClass("java.lang.Throwable")
					}
				}
				input.catchTypes[h.HandlerPc] = joined
			}
			site.Types = append(site.Types, typ)
			site.Effective = append(site.Effective, row)
			arms++
			if arms > MaxDispatchTransfers {
				return fmt.Errorf("unsupported_irreducible_control_flow: %d handler arms at PC %d", arms, pc)
			}
			stopped = h.CatchType == 0
		}
		if len(exceptional) != len(site.Effective) {
			return fmt.Errorf("%w at PC %d", ErrSSALoweringCoverage, pc)
		}
		if s, ok := d.ActiveSSA.SiteAtPC(pc); ok && !slices.Equal(s.Coverage, site.Raw) {
			return fmt.Errorf("%w: spill at PC %d", ErrSSALoweringCoverage, pc)
		}
		for j, typ := range site.Types {
			if err := d.Work.Charge(workbudget.CounterGraphScans, int64(j+1)); err != nil {
				return err
			}
			name, ok := types.ClassFQNOf(typ)
			if !ok {
				return fmt.Errorf("unsupported catch type %q at PC %d", name, pc)
			}
			if !types.IsReferenceSubtypeBridged(name, "java.lang.Throwable", d.FunctionContext.SiblingSuperTypes) {
				if !d.RetainUnprovedSource || types.IsKnownNonThrowable(name, d.FunctionContext.SiblingSuperTypes) {
					return fmt.Errorf("unsupported catch type %q at PC %d", name, pc)
				}
			}
			shadow := false
			for _, earlier := range site.Types[:j] {
				parent, _ := types.ClassFQNOf(earlier)
				if types.IsReferenceSubtypeBridged(name, parent, d.FunctionContext.SiblingSuperTypes) || parent == "java.lang.Throwable" {
					shadow = true
					break
				}
			}
			site.Shadowed = append(site.Shadowed, shadow)
			if !shadow && name != "java.lang.Throwable" && name != "java.lang.Exception" && !types.IsReferenceSubtypeBridged(name, "java.lang.RuntimeException", d.FunctionContext.SiblingSuperTypes) && !types.IsReferenceSubtypeBridged(name, "java.lang.Error", d.FunctionContext.SiblingSuperTypes) {
				site.Dynamic = true
			}
		}
		input.Sites[pc] = site
	}
	input.WebRefs = map[int]*values.JavaRef{}
	input.MoveWebs = map[int]bool{}
	noteMoves := func(ms []ActiveSSAMove) {
		for _, mv := range ms {
			if mv.Src > 0 {
				input.MoveWebs[mv.Src] = true
			}
			if mv.Dst > 0 {
				input.MoveWebs[mv.Dst] = true
			}
		}
	}
	noteMoves(d.ActiveSSA.EntryMoves)
	for _, a := range d.ActiveSSA.Assigns {
		noteMoves(a.Moves)
	}
	for _, s := range d.ActiveSSA.Splits {
		noteMoves(s.Moves)
	}
	for _, s := range d.ActiveSSA.SitesByPC {
		noteMoves(s.Moves)
	}
	for _, c := range d.ActiveSSA.CatchByHandlerPC {
		if c.Destination > 0 {
			input.MoveWebs[c.Destination] = true
		}
	}
	input.certified = true
	return nil
}

func perSiteWebJavaType(w ActiveSSAWeb, fallback types.JavaType) types.JavaType {
	switch w.Type {
	case "long":
		return types.NewJavaPrimer(types.JavaLong)
	case "float":
		return types.NewJavaPrimer(types.JavaFloat)
	case "double":
		return types.NewJavaPrimer(types.JavaDouble)
	case "int":
		switch w.IntDescriptor {
		case "Z":
			return types.NewJavaPrimer(types.JavaBoolean)
		case "B":
			return types.NewJavaPrimer(types.JavaByte)
		case "C":
			return types.NewJavaPrimer(types.JavaChar)
		case "S":
			return types.NewJavaPrimer(types.JavaShort)
		case "I":
			return types.NewJavaPrimer(types.JavaInteger)
		}
		if fallback != nil {
			if _, ok := fallback.RawType().(*types.JavaPrimer); ok {
				return fallback
			}
		}
		return types.NewJavaPrimer(types.JavaInteger)
	}
	desc := ""
	if !w.RefConflict && (w.SatisfiesUpperBounds || len(w.UpperClasses) == 0) && w.InferredDescriptor != "" {
		desc = w.InferredDescriptor
	} else if w.RefClass != "" {
		desc = w.RefClass
		if !strings.HasPrefix(desc, "[") {
			desc = "L" + strings.ReplaceAll(desc, ".", "/") + ";"
		}
	}
	if desc != "" {
		if parsed, err := types.ParseDescriptor(desc); err == nil && parsed != nil {
			return parsed
		}
	}
	if fallback != nil {
		return fallback
	}
	return types.NewJavaClass("java.lang.Object")
}

func (d *Decompiler) perSiteWebRef(sim StackSimulation, web int, fallback types.JavaType) (*values.JavaRef, bool) {
	in := d.StructuringInput()
	if in == nil || !in.PerSite || d.ActiveSSA == nil || web <= 0 {
		return nil, false
	}
	if ref, ok := in.WebRefs[web]; ok && ref != nil {
		return ref, false
	}
	w, ok := d.ActiveSSA.Webs[web]
	if !ok {
		return nil, false
	}
	if w.ParamSlot >= 0 {
		for _, v := range d.Params {
			if r, ok := v.(*values.JavaRef); ok && r != nil {
				slot, known := r.OriginalParameterSlot()
				if (known && slot == w.ParamSlot) || (r.IsThis && w.ParamSlot == 0) {
					in.WebRefs[web] = r
					return r, false
				}
			}
		}
	}
	typ := perSiteWebJavaType(w, fallback)
	var ref *values.JavaRef
	if sim != nil {
		ref = sim.NewVar(values.NewJavaLiteral(nil, typ))
	} else {
		id := w.VariableID
		if id == nil {
			id = d.BaseVarId.Next()
		}
		ref = values.NewJavaRef(id, nil, typ)
		ref.VarUid = fmt.Sprintf("ssa_web_%d", web)
	}
	ref.ResetVarType(typ)
	if w.VariableID != nil {
		ref.SolvedWebIdentity = w.VariableID
	}
	in.WebRefs[web] = ref
	if in.MoveWebs[web] {
		d.disFoldRef = append(d.disFoldRef, ref)
	}
	return ref, true
}

// Native checked catches must be reachable under the invoked declaration.
// Precise rethrow from a Throwable adapter must fit the enclosing throws
// clause. Use original descriptors and declaration metadata for both tests.
func (d *Decompiler) checkDispatchRethrow(op *OpCode, site *StructuringSite) error {
	if !site.Dynamic {
		return nil
	}
	ctx := d.FunctionContext
	declaration := func(owner, name, desc string) (callbinding.Method, bool) {
		if ctx.InvocationMetadata != nil {
			if cl, ok := ctx.InvocationMetadata(strings.ReplaceAll(owner, ".", "/")); ok {
				for _, m := range cl.Methods {
					if m.Name == name && m.Desc == desc && m.ExceptionsKnown {
						return m, true
					}
				}
			}
		}
		return callbinding.Method{}, false
	}
	sub := func(child, parent string) bool {
		child = strings.ReplaceAll(child, "/", ".")
		parent = strings.ReplaceAll(parent, "/", ".")
		return child == parent || parent == "java.lang.Throwable" || types.IsReferenceSubtypeBridged(child, parent, ctx.SiblingSuperTypes)
	}
	unchecked := func(name string) bool { return sub(name, "java.lang.RuntimeException") || sub(name, "java.lang.Error") }
	var thrown []string
	known, native := true, true
	switch op.Instr.OpCode {
	case OP_INVOKEINTERFACE, OP_INVOKESPECIAL, OP_INVOKESTATIC, OP_INVOKEVIRTUAL:
		member := d.GetMethodFromPool(int(Convert2bytesToInt(op.Data)))
		m, ok := declaration(member.Name, member.Member, member.Description)
		known, native = ok, ok && !m.Generic
		thrown = m.Exceptions
	case OP_INVOKEDYNAMIC:
		known, native = false, false
	case OP_ATHROW:
		known = false
		if len(op.stackConsumed) == 1 {
			v := values.UnpackSoltValue(op.stackConsumed[0])
			if v == values.JavaNull {
				known = true
			} else if v != nil {
				if n, ok := types.ClassFQNOf(v.Type()); ok {
					thrown = []string{n}
					known = true
				}
			}
		}
	}
	catches := make([]string, 0, len(site.Types))
	exhaustive := false
	for i, t := range site.Types {
		if site.Shadowed[i] {
			continue
		}
		n, _ := types.ClassFQNOf(t)
		catches = append(catches, n)
		exhaustive = exhaustive || n == "java.lang.Throwable"
		if n == "java.lang.Throwable" || n == "java.lang.Exception" || unchecked(n) {
			continue
		}
		reachable := false
		for _, ex := range thrown {
			reachable = reachable || sub(ex, n) || sub(n, ex)
		}
		native = native && reachable
	}
	owner := ctx.ClassName
	if ctx.PackageName != "" && !strings.ContainsAny(owner, "./") {
		owner = ctx.PackageName + "." + owner
	}
	caller, ok := declaration(owner, ctx.FunctionName, ctx.CurrentMethodDesc)
	var allowed []string
	if ok && !strings.Contains(caller.Signature, "^T") {
		allowed = slices.Clone(caller.Exceptions)
	}
	if ctx.CurrentMethodSig != "" {
		_, _, _, declared := types.ParseMethodSignatureFullWithThrows(ctx.CurrentMethodSig, ctx)
		for _, t := range declared {
			if n, ok := types.ClassFQNOf(t); ok {
				allowed = append(allowed, n)
			}
		}
	}
	covers := func(ex string, list []string) bool {
		for _, n := range list {
			if sub(ex, n) {
				return true
			}
		}
		return false
	}
	canRethrow := known
	for _, ex := range thrown {
		if unchecked(ex) || covers(ex, allowed) {
			continue
		}
		canRethrow = false
		if !covers(ex, catches) {
			native = false
		}
	}
	if native && known {
		site.Dynamic = false
		return nil
	}
	if exhaustive || canRethrow || covers("java.lang.Throwable", allowed) {
		return nil
	}
	return fmt.Errorf("unsupported_irreducible_control_flow: unproved checked rethrow at PC %d", op.CurrentOffset)
}

// Capture a throwing stack expression at its producer. Its consumers see only
// the local, even when they execute under a different exception table prefix.
func (d *Decompiler) materializeDispatchResult(op *OpCode, sim *StackSimulationImpl) error {
	if op.Instr.OpCode == OP_IINC {
		return nil
	}
	in := d.StructuringInput()
	resWeb := 0
	if d.ActiveSSA != nil {
		resWeb = d.ActiveSSA.ResultWebByPC[op.CurrentOffset]
	}
	needsMoveBinding := in != nil && resWeb > 0 && in.MoveWebs[resWeb]
	if (!MayThrowOpcode(op.Instr.OpCode) && !needsMoveBinding) || len(op.stackProduced) != 1 {
		return nil
	}
	v := op.stackProduced[0]
	if !needsMoveBinding {
		switch values.UnpackSoltValue(v).(type) {
		case *values.JavaLiteral, *values.JavaRef:
			if len(in.Sites[op.CurrentOffset].Effective) == 0 {
				return nil
			}
		}
	}
	if op.Instr.OpCode == OP_NEW {
		// An allocation and its initializing invocation must be projected as
		// one expression. Verify their corridor once the constructor is bound.
		return nil
	}
	if op.Instr.OpCode == OP_CHECKCAST && !d.inlineCheckcast[op] {
		// A non-inlined checkcast already materializes its own local statement
		// at op.CurrentOffset. Pin that ref against folding so the cast stays
		// inside its exception region, and only emit a follow-up copy when an
		// SSA move web requires a distinct destination ref.
		if castRef, ok := values.UnpackSoltValue(v).(*values.JavaRef); ok && castRef != nil {
			d.disFoldRef = append(d.disFoldRef, castRef)
			if !needsMoveBinding {
				return nil
			}
		}
	}
	if v == nil || (v != values.JavaNull && v.Type() == nil) || sim.Size() == 0 {
		return fmt.Errorf("missing result at PC %d", op.CurrentOffset)
	}
	if err := d.chargeNodeCopies(1); err != nil {
		return err
	}
	var ref *values.JavaRef
	if needsMoveBinding {
		var fb types.JavaType
		if v != values.JavaNull {
			fb = v.Type()
		}
		ref, _ = d.perSiteWebRef(sim, resWeb, fb)
	}
	if ref == nil {
		ref = sim.NewVar(v)
	}
	if d.evaluationSnapshots == nil {
		d.evaluationSnapshots = map[*OpCode][]EvaluationSnapshot{}
	}
	d.evaluationSnapshots[op] = append(d.evaluationSnapshots[op], EvaluationSnapshot{Ref: ref, Value: v, OriginPC: int(op.CurrentOffset), Operand: true})
	d.disFoldRef = append(d.disFoldRef, ref)
	sim.ReplaceTop(ref)
	return nil
}

// Resolve schedules to the actual source locals. Refuse an ambiguous binding
// instead of identifying independent webs by a reused local slot.
func (d *Decompiler) dispatchWebBindings() map[int]*values.JavaRef {
	refs := map[int]*values.JavaRef{}
	p := d.ActiveSSA
	if in := d.StructuringInput(); in != nil && in.PerSite {
		for web, ref := range in.WebRefs {
			if ref != nil {
				refs[web] = ref
			}
		}
		for pc, catchInfo := range p.CatchByHandlerPC {
			if b := in.Bindings[pc]; b != nil && catchInfo.Destination > 0 && refs[catchInfo.Destination] == nil {
				refs[catchInfo.Destination] = b
			}
		}
		for id, w := range p.Webs {
			if w.ParamSlot < 0 || refs[id] != nil {
				continue
			}
			for _, v := range d.Params {
				if r, ok := v.(*values.JavaRef); ok && r != nil {
					slot, known := r.OriginalParameterSlot()
					if (known && slot == w.ParamSlot) || (r.IsThis && w.ParamSlot == 0) {
						refs[id] = r
						break
					}
				}
			}
		}
		return refs
	}
	owners := map[string]int{}
	bind := func(web int, ref *values.JavaRef) {
		if ref == nil {
			return
		}
		if old, seen := refs[web]; seen && (old == nil || old.VarUid != ref.VarUid) {
			refs[web] = nil
			return
		}
		if old, seen := owners[ref.VarUid]; seen && old != web {
			refs[old] = nil
			refs[web] = nil
			return
		}
		owners[ref.VarUid] = web
		refs[web] = ref
	}
	for _, op := range d.semanticCFG.Nodes {
		if web, ok := p.StoreWebByPC[op.CurrentOffset]; ok {
			for _, row := range d.opcodeIdToRef[op] {
				r, _ := row[0].(*values.JavaRef)
				bind(web, r)
			}
		}
		if web, ok := p.LoadWebByPC[op.CurrentOffset]; ok && len(op.stackProduced) == 1 {
			r, _ := values.UnpackSoltValue(op.stackProduced[0]).(*values.JavaRef)
			bind(web, r)
		}
	}
	for id, w := range p.Webs {
		if w.ParamSlot < 0 {
			continue
		}
		for _, v := range d.Params {
			if r, ok := v.(*values.JavaRef); ok {
				slot, known := r.OriginalParameterSlot()
				if (known && slot == w.ParamSlot) || (r.IsThis && w.ParamSlot == 0) {
					bind(id, r)
				}
			}
		}
	}
	return refs
}

func (d *Decompiler) projectDispatchOperations(nodes []*Node) error {
	g, input, p := d.semanticCFG, d.StructuringInput(), d.ActiveSSA
	if err := d.joinDispatchCatchInputs(input); err != nil {
		return err
	}
	input.DelegationPC = d.ConstructorDelegationPC()
	byPC := map[uint16][]statements.Statement{}
	for _, n := range nodes {
		if !n.HasOriginPC || n.IsDel {
			continue
		}
		if n.OriginPC < 0 || n.OriginPC > 65535 || d.opcodeAtOffset(n.OriginPC) == nil {
			return fmt.Errorf("%w: statement origin %d", ErrSSALoweringCoverage, n.OriginPC)
		}
		byPC[uint16(n.OriginPC)] = append(byPC[uint16(n.OriginPC)], n.Statement)
	}
	if err := d.verifyDispatchAllocations(byPC); err != nil {
		return err
	}
	if input.PerSite {
		for _, op := range g.Nodes {
			if !input.reachable[op] || !isLocalStoreOpcode(op.Instr.OpCode) {
				continue
			}
			web := p.StoreWebByPC[op.CurrentOffset]
			if web <= 0 || !input.MoveWebs[web] {
				continue
			}
			dst := input.WebRefs[web]
			if dst == nil {
				continue
			}
			stmts := byPC[op.CurrentOffset]
			if len(stmts) == 0 {
				continue
			}
			var srcRef *values.JavaRef
			alreadyWritten := false
			for _, st := range stmts {
				if a, ok := unwrapDispatchAssign(st); ok && a.ArrayMember == nil {
					if lhs, ok := a.LeftValue.(*values.JavaRef); ok && lhs != nil {
						if lhs == dst || lhs.Id == dst.Id {
							alreadyWritten = true
							break
						}
						srcRef = lhs
					}
				}
			}
			if !alreadyWritten && srcRef != nil {
				byPC[op.CurrentOffset] = append(stmts, statements.NewAssignStatement(dst, srcRef, false))
			}
		}
	}
	refs := d.dispatchWebBindings()
	moves := func(schedule []ActiveSSAMove) ([]statements.Statement, error) {
		if err := d.Work.CheckAlloc(int64(len(schedule)) * 96); err != nil {
			return nil, err
		}
		if err := d.Work.Charge(workbudget.CounterNodeCopies, int64(len(schedule))); err != nil {
			return nil, err
		}
		var out []statements.Statement
		for _, m := range schedule {
			src, dst := refs[m.Src], refs[m.Dst]
			if dst == nil && src != nil {
				w, ok := p.Webs[m.Dst]
				if ok && w.VariableID != nil && (m.Tmp || w.UseCount == 0 || refs[m.Dst] == nil) {
					typ := perSiteWebJavaType(w, src.Type())
					dst = values.NewJavaRef(w.VariableID, nil, typ)
					dst.SolvedWebIdentity = w.VariableID
					refs[m.Dst] = dst
				}
			}
			if src == nil || dst == nil {
				return nil, fmt.Errorf("unsupported_irreducible_control_flow: unresolved copy from web %d to %d", m.Src, m.Dst)
			}
			out = append(out, &statements.AssignStatement{LeftValue: dst, JavaValue: src})
		}
		return out, nil
	}
	var err error
	input.EntryMoves, err = moves(p.EntryMoves)
	if err != nil {
		return err
	}
	actions := map[ActiveSSAEdgeKey][]statements.Statement{}
	for _, a := range p.Assigns {
		schedule := a.Moves
		if a.Split {
			if a.ID < 1 || a.ID > len(p.Splits) || p.Splits[a.ID-1].Edge != a.Edge {
				return fmt.Errorf("%w: invalid split edge", ErrSSALoweringCoverage)
			}
			schedule = p.Splits[a.ID-1].Moves
		}
		if len(schedule) > 0 {
			actions[a.Edge], err = moves(schedule)
			if err != nil {
				return err
			}
		}
	}
	for _, op := range g.Nodes {
		if !input.reachable[op] {
			continue
		}
		pc := op.CurrentOffset
		ops := byPC[pc]
		site := input.Sites[pc]
		if site.Dynamic {
			if err := d.checkDispatchRethrow(op, &site); err != nil {
				return err
			}
			input.Sites[pc] = site
		}
		if len(input.Sites[pc].Effective) > 0 && len(ops) == 0 && op.Instr.OpCode != OP_NEW && !input.argumentSites[pc] {
			return fmt.Errorf("unsupported_irreducible_control_flow: missing protected evaluation at PC %d", pc)
		}
		if input.catchTypes[pc] != nil && input.Bindings[pc] == nil {
			if op.Instr.OpCode != OP_POP || len(op.stackConsumed) != 1 {
				return fmt.Errorf("unsupported_irreducible_control_flow: unresolved handler entry at PC %d", pc)
			}
			v, _ := values.UnpackSoltValue(op.stackConsumed[0]).(*values.CustomValue)
			origin, known := v.SourceCaughtExceptionEntry()
			if !known || origin != int(pc) {
				return fmt.Errorf("unproved discarded catch at PC %d", pc)
			}
			ops = nil
		}
		b := StructuringBlock{PC: pc, Ops: ops, Negative: op.Negative}
		for _, i := range g.outgoing[op] {
			e := g.Edges[i]
			if e.Kind != EdgeException {
				key := ActiveSSAEdgeKey{From: pc, To: e.To.CurrentOffset, Kind: e.Kind, CaseValue: e.CaseValue, HandlerOrder: e.HandlerOrder}
				schedule := actions[key]
				if ref := input.stackInputs[key.To]; ref != nil {
					// Save the normal predecessor's stack word before parallel
					// local moves can clobber its source. Catch adapters write
					// the same binding only on an exceptional transfer.
					top := op.StackEntry
					if top == nil || top.parent == nil || input.Bindings[key.To] != nil && top.parent.parent != nil || !d.boundaryStackWordSupported(top.value, op) {
						return fmt.Errorf("%w: normal stack input at PC %d", ErrSSALoweringCoverage, key.To)
					}
					if input.Bindings[key.To] != nil && !values.IsNullLiteral(values.UnpackSoltValue(top.value)) {
						src, ok := types.ClassFQNOf(slotDeclType(top.value))
						dst, known := types.ClassFQNOf(ref.Type())
						if dst != "java.lang.Object" && (!ok || !known || !types.IsReferenceSubtypeBridged(src, dst, d.FunctionContext.SiblingSuperTypes)) {
							return fmt.Errorf("%w: normal handler operand at PC %d", ErrSSALoweringCoverage, key.To)
						}
					}
					schedule = append([]statements.Statement{&statements.AssignStatement{LeftValue: ref, JavaValue: top.value}}, schedule...)
				}
				b.Edges = append(b.Edges, StructuringEdge{key, schedule})
				delete(actions, key)
			}
		}
		if s, ok := p.SiteAtPC(pc); ok {
			site := input.Sites[pc]
			site.Spills, err = moves(s.Moves)
			if err != nil {
				return err
			}
			input.Sites[pc] = site
		}
		input.Blocks = append(input.Blocks, b)
	}
	if len(actions) != 0 {
		return fmt.Errorf("%w: orphan normal edge schedule", ErrSSALoweringCoverage)
	}
	if err := d.foldDispatchMonitors(); err != nil {
		return err
	}
	// The private projected blocks are the authoritative input to the dispatcher.
	d.RootNode = NewNode(statements.NewSourceAnchorStatement())
	return nil
}

func isReferenceStoreOpcodeForDispatch(op *OpCode) bool {
	c := op.Instr.OpCode
	return c == OP_ASTORE || c >= OP_ASTORE_0 && c <= OP_ASTORE_3
}

// The uninitialized identity may travel through stack permutations, but may
// not be captured by a local or an opaque expression before initialization.
func unwrapDispatchAssign(st statements.Statement) (*statements.AssignStatement, bool) {
	if a, ok := st.(*statements.AssignStatement); ok && a != nil {
		return a, true
	}
	if cs, ok := st.(*statements.CustomStatement); ok && cs != nil {
		if a, fwd := cs.SourceAssignmentForward(); fwd && a != nil {
			return a, true
		}
	}
	return nil, false
}

func allocationEscapesIntoValues(vals []values.JavaValue, allocation *values.NewExpression, holders []*values.JavaRef) bool {
	pending := slices.Clone(vals)
	for visits := 0; len(pending) > 0; visits++ {
		v := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if visits >= 256 || v == nil {
			if visits >= 256 {
				return true
			}
			continue
		}
		u := values.UnpackSoltValue(v)
		if v == allocation || u == allocation {
			return true
		}
		if len(holders) > 0 {
			if r, ok := u.(*values.JavaRef); ok && r != nil {
				for _, holder := range holders {
					if holder != nil && (r == holder || (holder.Id != nil && r.Id == holder.Id) || (holder.VarUid != "" && r.VarUid == holder.VarUid)) {
						return true
					}
				}
			}
		}
		children, known := values.Children(v)
		if !known || len(children)+len(pending) > 256 {
			return true
		}
		pending = append(pending, children...)
	}
	return false
}

func allocationLocalOperations(n *OpCode, ops []statements.Statement, allocation *values.NewExpression) bool {
	var pending []values.JavaValue
	if isLocalStoreOpcode(n.Instr.OpCode) {
		pending = append(pending, n.stackConsumed...)
	}
	for _, st := range ops {
		if s, ok := unwrapDispatchAssign(st); ok {
			ref, ok := s.LeftValue.(*values.JavaRef)
			if !ok || ref == nil || ref.StackVar != nil || ref.CustomValue != nil || s.ArrayMember != nil {
				return false
			}
			pending = append(pending, s.JavaValue)
			continue
		}
		switch s := st.(type) {
		case *values.JavaExpression:
			if n.Instr.OpCode != OP_IINC || (s.Op != values.INC && s.Op != values.DEC) {
				return false
			}
			pending = append(pending, s)
		default:
			return false
		}
	}
	for visits := 0; len(pending) > 0; visits++ {
		v := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if visits >= 256 || v == allocation {
			return false
		}
		children, known := values.Children(v)
		if !known || len(children)+len(pending) > 256 {
			return false
		}
		pending = append(pending, children...)
	}
	return true
}

// Put consecutive, same-typed local copies on the argument that receives
// their value. Keep the destination locals for subsequent arguments and for
// reads after the constructor. Commit only after every operation is placed.
func (d *Decompiler) bindAllocationArguments(call *values.FunctionCallExpression, ops map[uint16][]statements.Statement, pcs []uint16) bool {
	if len(pcs) > 128 || len(call.Arguments) == 0 {
		return false
	}
	if site, ok := d.ActiveSSA.SiteAtPC(uint16(call.OriginPC)); ok && len(site.Moves) != 0 {
		return false
	}
	var writes []*statements.AssignStatement
	for _, pc := range pcs {
		for _, op := range ops[pc] {
			a, ok := unwrapDispatchAssign(op)
			if !ok {
				e, ok := op.(*values.JavaExpression)
				if !ok || len(e.Values) != 2 || e.Op != values.INC && e.Op != values.DEC {
					return false
				}
				operator := values.ADD
				if e.Op == values.DEC {
					operator = values.SUB
				}
				a = &statements.AssignStatement{LeftValue: e.Values[0], JavaValue: values.NewBinaryExpression(e.Values[0], e.Values[1], operator, e.Typ)}
			}
			r, ok := a.LeftValue.(*values.JavaRef)
			if !ok || r == nil || r.Type() == nil || r.CustomValue != nil || r.StackVar != nil || a.ArrayMember != nil || a.JavaValue == nil || a.Final || len(writes) >= 128 {
				return false
			}
			writes = append(writes, a)
		}
	}
	writtenFrom := func(startIdx int, ref *values.JavaRef) bool {
		if ref == nil {
			return false
		}
		for k := startIdx; k < len(writes); k++ {
			target, _ := writes[k].LeftValue.(*values.JavaRef)
			if target != nil && (target == ref || values.SameLocal(target, ref) || (ref.Id != nil && target.Id == ref.Id)) {
				return true
			}
		}
		return false
	}
	args := slices.Clone(call.Arguments)
	var locals []*values.JavaRef
	arg := 0
	for i := 0; i < len(writes); {
		value := writes[i].JavaValue
		aliases := map[values.JavaValue]bool{}
		for {
			a := writes[i]
			ref := a.LeftValue.(*values.JavaRef)
			value = &values.AssignmentExpression{Target: ref, Value: value, OriginPC: a.OriginPC, HasOriginPC: a.HasOriginPC}
			aliases[ref] = true
			if a.IsFirst {
				locals = append(locals, ref)
			}
			i++
			if i == len(writes) || !aliases[values.UnpackSoltValue(writes[i].JavaValue)] || !boundaryStackTypeEquivalent(ref.Type(), writes[i].LeftValue.Type()) {
				break
			}
		}
		for arg < len(args) && !aliases[values.UnpackSoltValue(args[arg])] {
			unpacked := values.UnpackSoltValue(args[arg])
			if unpacked == values.JavaNull {
				arg++
				continue
			}
			if _, literal := unpacked.(*values.JavaLiteral); literal {
				arg++
				continue
			}
			if ref, isRef := unpacked.(*values.JavaRef); isRef && ref != nil && ref.StackVar == nil && ref.CustomValue == nil && !writtenFrom(i, ref) {
				arg++
				continue
			}
			return false
		}
		if arg == len(args) {
			return false
		}
		args[arg] = value
		arg++
	}
	in := d.StructuringInput()
	call.Arguments = args
	in.ArgumentLocals = append(in.ArgumentLocals, locals...)
	if in.argumentSites == nil {
		in.argumentSites = map[uint16]bool{}
	}
	for _, pc := range pcs {
		in.argumentSites[pc] = true
	}
	return true
}

// Pure local arithmetic can precede an allocation if allocation failure
// cannot enter a handler that observes those local writes.
func (d *Decompiler) independentAllocationLocals(ops map[uint16][]statements.Statement, pcs []uint16, site StructuringSite) bool {
	for _, typ := range site.Types {
		name, known := types.ClassFQNOf(typ)
		if !known || !types.IsReferenceSubtypeBridged(name, "java.lang.Exception", d.FunctionContext.SiblingSuperTypes) {
			return false
		}
	}
	for _, pc := range pcs {
		for _, st := range ops[pc] {
			if e, ok := st.(*values.JavaExpression); ok && (e.Op == values.INC || e.Op == values.DEC) {
				continue
			}
			a, ok := unwrapDispatchAssign(st)
			if !ok || a.ArrayMember != nil {
				return false
			}
			if _, ok := a.LeftValue.(*values.JavaRef); !ok {
				return false
			}
			if effects, _ := values.InspectValue(a.JavaValue); effects != 0 {
				return false
			}
		}
	}
	return true
}

// bindPartitionedAllocationArguments keeps pure, non-conflicting local stores
// ahead of the allocation (when permitted by independentAllocationLocals) and
// binds the remaining effectful argument stores (plus any pure post-copies that
// depend on them) inline into the constructor.
func (d *Decompiler) bindPartitionedAllocationArguments(call *values.FunctionCallExpression, ops map[uint16][]statements.Statement, pcs []uint16, site StructuringSite) ([]uint16, bool) {
	if len(pcs) < 2 {
		return nil, false
	}
	collectRW := func(pc uint16) (reads, writes []*values.JavaRef, ok bool) {
		for _, st := range ops[pc] {
			if e, isExpr := st.(*values.JavaExpression); isExpr && (e.Op == values.INC || e.Op == values.DEC) && len(e.Values) >= 1 {
				if r, rok := values.UnpackSoltValue(e.Values[0]).(*values.JavaRef); rok && r != nil {
					reads = append(reads, r)
					writes = append(writes, r)
					continue
				}
				return nil, nil, false
			}
			a, aok := unwrapDispatchAssign(st)
			if !aok || a.ArrayMember != nil {
				return nil, nil, false
			}
			lhs, lok := a.LeftValue.(*values.JavaRef)
			if !lok || lhs == nil {
				return nil, nil, false
			}
			writes = append(writes, lhs)
			_, rset := values.InspectValue(a.JavaValue)
			for r := range rset {
				if r != nil {
					reads = append(reads, r)
				}
			}
		}
		return reads, writes, true
	}
	sameRef := func(a, b *values.JavaRef) bool {
		return a == b || values.SameLocal(a, b) || (a.Id != nil && b.Id != nil && a.Id == b.Id)
	}
	overlaps := func(xs, ys []*values.JavaRef) bool {
		for _, x := range xs {
			for _, y := range ys {
				if sameRef(x, y) {
					return true
				}
			}
		}
		return false
	}
	var purePCs, effPCs []uint16
	var earlierEffReads, earlierEffWrites []*values.JavaRef
	for _, pc := range pcs {
		r, w, ok := collectRW(pc)
		if !ok {
			return nil, false
		}
		canHoistPure := d.independentAllocationLocals(ops, []uint16{pc}, site)
		if canHoistPure && (len(earlierEffReads) > 0 || len(earlierEffWrites) > 0) {
			if overlaps(w, earlierEffReads) || overlaps(w, earlierEffWrites) || overlaps(r, earlierEffWrites) {
				canHoistPure = false
			}
		}
		if canHoistPure {
			purePCs = append(purePCs, pc)
		} else {
			effPCs = append(effPCs, pc)
			earlierEffReads = append(earlierEffReads, r...)
			earlierEffWrites = append(earlierEffWrites, w...)
		}
	}
	if len(purePCs) == 0 || len(effPCs) == 0 {
		return nil, false
	}
	if !d.bindAllocationArguments(call, ops, effPCs) {
		return nil, false
	}
	return effPCs, true
}

type forwardedAllocStore struct {
	op   *OpCode
	ref  *values.JavaRef
	slot int
	web  int
}

func statementMentionsAllocation(st statements.Statement, allocation *values.NewExpression, holders []*values.JavaRef) bool {
	if st == nil {
		return false
	}
	if a, ok := unwrapDispatchAssign(st); ok {
		var vals []values.JavaValue
		if a.LeftValue != nil {
			vals = append(vals, a.LeftValue)
		}
		if a.JavaValue != nil {
			vals = append(vals, a.JavaValue)
		}
		if a.ArrayMember != nil {
			vals = append(vals, a.ArrayMember)
		}
		return allocationEscapesIntoValues(vals, allocation, holders)
	}
	switch s := st.(type) {
	case *statements.ExpressionStatement:
		return allocationEscapesIntoValues([]values.JavaValue{s.Expression}, allocation, holders)
	case *values.JavaExpression:
		return allocationEscapesIntoValues([]values.JavaValue{s}, allocation, holders)
	case *statements.ConditionStatement:
		return allocationEscapesIntoValues([]values.JavaValue{s.Condition}, allocation, holders)
	case *statements.ReturnStatement:
		return allocationEscapesIntoValues([]values.JavaValue{s.JavaValue}, allocation, holders)
	case *statements.GOTOStatement, *statements.SourceAnchorStatement:
		return false
	case *statements.MiddleStatement:
		if s.Flag == statements.MiddleSwitch {
			if data, ok := s.Data.([]any); ok && len(data) >= 2 {
				if sel, ok := data[1].(values.JavaValue); ok {
					return allocationEscapesIntoValues([]values.JavaValue{sel}, allocation, holders)
				}
			}
		}
		return true
	case *statements.CustomStatement:
		if thrown, ok := s.SourceThrowOperand(); ok {
			return allocationEscapesIntoValues([]values.JavaValue{thrown}, allocation, holders)
		}
		if _, _, ok := s.SourceTransferProtocol(); ok {
			return false
		}
		return true
	default:
		return true
	}
}

// retainedDeferredAllocationValid proves that in RetainUnprovedSource PerSite
// mode, an uninitialized allocation stored into a forwarded local holder
// closure (`new T; astore X; [aload X; astore Y; ...] <arg-prep / branches>;
// aload X/Y; invokespecial T.<init>`) — or kept untouched on the stack across
// straight-line argument prep — strictly dominates `init`, never loops back
// through `op`/`firstFwdOp`, and never escapes or gets overwritten before
// `init` initializes it.
func (d *Decompiler) retainedDeferredAllocationValid(
	op, init *OpCode,
	newObject *values.NewExpression,
	fwdStores []forwardedAllocStore,
	fwdRefs []*values.JavaRef,
	fwdOpSet map[*OpCode]bool,
	ops map[uint16][]statements.Statement,
	verifiedForwardedStores map[uint16]bool,
	edgeCopies map[uint16]bool,
) bool {
	g, in := d.semanticCFG, d.StructuringInput()
	if !d.RetainUnprovedSource || in == nil || !in.PerSite || ops == nil || len(ops[op.CurrentOffset]) != 0 {
		return false
	}
	// Case A: stack-held uninitialized allocation across straight-line corridor
	// (no branches, zero escape of newObject in intervening ops/stack).
	if len(fwdStores) == 0 {
		for n := op; n != init; {
			if n != op && !verifiedForwardedStores[n.CurrentOffset] {
				if allocationEscapesIntoValues(n.stackConsumed, newObject, nil) {
					return false
				}
				for _, st := range ops[n.CurrentOffset] {
					if statementMentionsAllocation(st, newObject, nil) {
						return false
					}
				}
			}
			var next *OpCode
			for _, i := range g.outgoing[n] {
				e := g.Edges[i]
				if e.Kind == EdgeException {
					continue
				}
				if e.Kind != EdgeFallthrough || next != nil {
					return false
				}
				next = e.To
			}
			if next == nil || next.CurrentOffset <= n.CurrentOffset || len(g.incoming[next]) != 1 {
				return false
			}
			n = next
		}
		return true
	}
	// Case B: forwarded local holder closure `new T; astore X; ...; invokespecial T.<init>`.
	firstFwdOp := fwdStores[0].op
	fwdSlots := make(map[int]bool, len(fwdStores))
	fwdWebs := make(map[int]bool, len(fwdStores))
	for _, fs := range fwdStores {
		if len(ops[fs.op.CurrentOffset]) != 0 || edgeCopies[fs.op.CurrentOffset] {
			return false
		}
		if s, ok := d.ActiveSSA.SiteAtPC(fs.op.CurrentOffset); ok && len(s.Moves) != 0 {
			return false
		}
		if !slices.Equal(d.handlersAt(fs.op), d.handlersAt(init)) {
			return false
		}
		fwdSlots[fs.slot] = true
		if fs.web > 0 {
			fwdWebs[fs.web] = true
		}
	}
	// Step 1: verify `op -> ... -> firstFwdOp` is straight-line with zero intervening ops.
	for n := op; n != firstFwdOp; {
		if n != op && len(ops[n.CurrentOffset]) != 0 {
			return false
		}
		var next *OpCode
		for _, i := range g.outgoing[n] {
			e := g.Edges[i]
			if e.Kind == EdgeException {
				continue
			}
			if e.Kind != EdgeFallthrough || next != nil {
				return false
			}
			next = e.To
		}
		if next == nil || next.CurrentOffset <= n.CurrentOffset || len(g.incoming[next]) != 1 {
			return false
		}
		n = next
	}
	// Step 2: prove `firstFwdOp` strictly dominates `init` via reverse BFS from `init`
	// stopping at `firstFwdOp`, and record all nodes that can reach `init`.
	const maxRegionNodes = 2048
	canReachInit := map[*OpCode]bool{init: true}
	revQueue := []*OpCode{init}
	for len(revQueue) > 0 {
		cur := revQueue[len(revQueue)-1]
		revQueue = revQueue[:len(revQueue)-1]
		if cur == g.Nodes[0] || len(canReachInit) > maxRegionNodes {
			return false
		}
		for _, i := range g.incoming[cur] {
			pred := g.Edges[i].From
			if pred == firstFwdOp || canReachInit[pred] {
				continue
			}
			if pred == op {
				return false
			}
			canReachInit[pred] = true
			revQueue = append(revQueue, pred)
		}
	}
	// Step 3: forward BFS from `firstFwdOp`'s normal successors stopping at `init`.
	// Verify `init` is reached, every forwarded closure copy store is visited,
	// no cycle returns to `op`/`firstFwdOp`, no holder slot is overwritten on
	// any path to `init`, and neither `newObject` nor any holder ref is
	// consumed or mentioned by any non-closure instruction before `init`.
	visited := map[*OpCode]bool{}
	seenFwd := map[*OpCode]bool{firstFwdOp: true}
	var fwdQueue []*OpCode
	for _, i := range g.outgoing[firstFwdOp] {
		e := g.Edges[i]
		if e.Kind == EdgeException {
			continue
		}
		fwdQueue = append(fwdQueue, e.To)
	}
	reachedInit := false
	for len(fwdQueue) > 0 {
		m := fwdQueue[len(fwdQueue)-1]
		fwdQueue = fwdQueue[:len(fwdQueue)-1]
		if m == init {
			reachedInit = true
			continue
		}
		if m == op || m == firstFwdOp {
			return false
		}
		if visited[m] {
			continue
		}
		visited[m] = true
		if len(visited) > maxRegionNodes {
			return false
		}
		if fwdOpSet[m] {
			seenFwd[m] = true
		} else if !verifiedForwardedStores[m.CurrentOffset] {
			if d.ActiveSSA != nil && fwdWebs[d.ActiveSSA.StoreWebByPC[m.CurrentOffset]] {
				return false
			}
			if canReachInit[m] && LocalAccessOf(m.Instr.OpCode).Write && fwdSlots[GetStoreIdx(m)] {
				return false
			}
			if allocationEscapesIntoValues(m.stackConsumed, newObject, fwdRefs) {
				return false
			}
			for _, st := range ops[m.CurrentOffset] {
				if statementMentionsAllocation(st, newObject, fwdRefs) {
					return false
				}
			}
		}
		for _, i := range g.outgoing[m] {
			e := g.Edges[i]
			if e.Kind == EdgeException {
				continue
			}
			fwdQueue = append(fwdQueue, e.To)
		}
	}
	return reachedInit && len(seenFwd) == len(fwdStores)
}

func (d *Decompiler) verifyDispatchAllocations(ops map[uint16][]statements.Statement) error {
	g, in := d.semanticCFG, d.StructuringInput()
	edgeCopies := map[uint16]bool{}
	if in.PerSite {
		for _, a := range d.ActiveSSA.Assigns {
			if a.Split || len(a.Moves) != 0 {
				edgeCopies[a.Edge.From] = true
			}
		}
	}
	var newOps []*OpCode
	for _, op := range g.Nodes {
		if in.reachable[op] && op.Instr.OpCode == OP_NEW {
			newOps = append(newOps, op)
		}
	}
	verifiedForwardedStores := map[uint16]bool{}
	// Process OP_NEW innermost-first (reverse PC order) so nested allocations
	// like `new Outer(new Inner(...))` have already bound their inner arguments
	// before the outer allocation inspects its corridor.
	for newIdx := len(newOps) - 1; newIdx >= 0; newIdx-- {
		op := newOps[newIdx]
		pc := op.CurrentOffset
		fail := func() error { return fmt.Errorf("unsupported_irreducible_control_flow: open allocation at PC %d", pc) }
		if len(op.stackProduced) != 1 {
			return fail()
		}
		newObject, ok := values.UnpackSoltValue(op.stackProduced[0]).(*values.NewExpression)
		if !ok || newObject.ConstructorCall == nil || !newObject.ConstructorCall.HasOriginPC {
			return fail()
		}
		init := d.opcodeAtOffset(newObject.ConstructorCall.OriginPC)
		if init == nil || init.Instr.OpCode != OP_INVOKESPECIAL || init.CurrentOffset <= pc || !slices.Equal(in.Sites[pc].Effective, in.Sites[init.CurrentOffset].Effective) {
			return fail()
		}
		if site, ok := d.ActiveSSA.SiteAtPC(pc); ok && len(site.Moves) != 0 {
			return fail()
		}
		// Detect a register-VM / local-slot uninitialized allocation holder
		// closure (`new T; astore X; [aload X; astore Y; ...] <args>; aload X/Y;
		// invokespecial T.<init>`) whose premature stores were retired and
		// forwarded to `init` via SourceAssignmentForward. Prove closure
		// ownership with zero escape.
		var fwdStores []forwardedAllocStore
		var fwdRefs []*values.JavaRef
		fwdOpSet := map[*OpCode]bool{}
		isClosureVal := func(v values.JavaValue) bool {
			u := values.UnpackSoltValue(v)
			if v == newObject || u == newObject {
				return true
			}
			if r, ok := u.(*values.JavaRef); ok && r != nil {
				for _, ref := range fwdRefs {
					if r == ref || (ref.Id != nil && r.Id == ref.Id) || (ref.VarUid != "" && r.VarUid == ref.VarUid) {
						return true
					}
				}
			}
			return false
		}
		if in.PerSite && ops != nil {
			for _, st := range ops[init.CurrentOffset] {
				cs, ok := st.(*statements.CustomStatement)
				if !ok || cs == nil {
					continue
				}
				as, fwd := cs.SourceAssignmentForward()
				if !fwd || as == nil || as.ArrayMember != nil {
					continue
				}
				if len(fwdStores) == 0 {
					if values.UnpackSoltValue(as.JavaValue) != newObject {
						continue
					}
				} else if !isClosureVal(as.JavaValue) {
					continue
				}
				ref, ok := as.LeftValue.(*values.JavaRef)
				if !ok || ref == nil || ref.StackVar != nil || ref.CustomValue != nil {
					continue
				}
				storePC, storeSlot, known := as.OriginalLocalStore()
				if !known {
					storePC, storeSlot, known = as.OriginalParameterStore()
				}
				if !known || storePC <= int(pc) || storePC >= int(init.CurrentOffset) {
					continue
				}
				cand := d.opcodeAtOffset(storePC)
				if cand == nil || fwdOpSet[cand] || !isReferenceStoreOpcodeForDispatch(cand) || GetStoreIdx(cand) != storeSlot {
					continue
				}
				if len(ops[cand.CurrentOffset]) != 0 || len(cand.stackConsumed) != 1 {
					continue
				}
				if len(fwdStores) == 0 {
					if values.UnpackSoltValue(cand.stackConsumed[0]) != newObject {
						continue
					}
				} else if !isClosureVal(cand.stackConsumed[0]) {
					continue
				}
				storeWeb := 0
				if d.ActiveSSA != nil {
					storeWeb = d.ActiveSSA.StoreWebByPC[cand.CurrentOffset]
				}
				fwdStores = append(fwdStores, forwardedAllocStore{op: cand, ref: ref, slot: storeSlot, web: storeWeb})
				fwdRefs = append(fwdRefs, ref)
				fwdOpSet[cand] = true
			}
			if len(fwdStores) > 0 && allocationEscapesIntoValues(newObject.ConstructorCall.Arguments, newObject, fwdRefs) {
				fwdStores = nil
				fwdRefs = nil
				fwdOpSet = map[*OpCode]bool{}
			}
		}
		fwdByOp := make(map[*OpCode]forwardedAllocStore, len(fwdStores))
		for _, fs := range fwdStores {
			fwdByOp[fs.op] = fs
		}
		var argumentPCs []uint16
		hasStore, movable := false, !in.Sites[init.CurrentOffset].Dynamic
		seenFwd := map[*OpCode]bool{}
		activeSlots := map[int]bool{}
		activeWebs := map[int]bool{}
		holderLoads := 0
		corridorOK := true
		for n := op; n != init; {
			if err := d.Work.Charge(workbudget.CounterGraphScans, int64(1+len(g.outgoing[n]))); err != nil {
				return err
			}
			if in.PerSite && n != op {
				sameSite := slices.Equal(in.Sites[n.CurrentOffset].Effective, in.Sites[init.CurrentOffset].Effective)
				siteSpills := false
				if s, ok := d.ActiveSSA.SiteAtPC(n.CurrentOffset); ok && len(s.Moves) != 0 {
					siteSpills = true
				}
				if fwdOpSet[n] || verifiedForwardedStores[n.CurrentOffset] {
					if err := d.Work.Charge(workbudget.CounterGraphScans, int64(2*len(d.ExceptionTable))); err != nil {
						return err
					}
					if !slices.Equal(d.handlersAt(n), d.handlersAt(init)) || siteSpills || edgeCopies[n.CurrentOffset] {
						corridorOK = false
						break
					}
					if fs, ok := fwdByOp[n]; ok {
						seenFwd[n] = true
						activeSlots[fs.slot] = true
						if fs.web > 0 {
							activeWebs[fs.web] = true
						}
					}
				} else {
					if len(fwdStores) > 0 {
						if LocalAccessOf(n.Instr.OpCode).Write && activeSlots[GetStoreIdx(n)] {
							corridorOK = false
							break
						}
						if d.ActiveSSA != nil && activeWebs[d.ActiveSSA.StoreWebByPC[n.CurrentOffset]] {
							corridorOK = false
							break
						}
						if allocationEscapesIntoValues(n.stackConsumed, newObject, fwdRefs) {
							corridorOK = false
							break
						}
						if isReferenceLoadOpcode(n.Instr.OpCode) && activeSlots[GetRetrieveIdx(n)] {
							if len(fwdStores) == 1 && holderLoads > 0 {
								corridorOK = false
								break
							}
							if d.ActiveSSA != nil && len(activeWebs) > 0 {
								if lw := d.ActiveSSA.LoadWebByPC[n.CurrentOffset]; lw > 0 && !activeWebs[lw] {
									corridorOK = false
									break
								}
							}
							holderLoads++
						}
					}
					if len(ops[n.CurrentOffset]) > 0 {
						argumentPCs = append(argumentPCs, n.CurrentOffset)
					}
					isSnapshotOnly := len(ops[n.CurrentOffset]) > 0 && len(d.evaluationSnapshots[n]) == len(ops[n.CurrentOffset])
					localOps := isLocalStoreOpcode(n.Instr.OpCode) || n.Instr.OpCode == OP_IINC || len(ops[n.CurrentOffset]) != 0 && !isSnapshotOnly
					if localOps {
						hasStore = true
						// Sites contains throwing PCs only. A nonthrowing store
						// still belongs to the original protected interval.
						if !MayThrowOpcode(n.Instr.OpCode) {
							if err := d.Work.Charge(workbudget.CounterGraphScans, int64(2*len(d.ExceptionTable))); err != nil {
								return err
							}
							sameSite = slices.Equal(d.handlersAt(n), d.handlersAt(init))
						}
						if !sameSite || siteSpills || !allocationLocalOperations(n, ops[n.CurrentOffset], newObject) {
							corridorOK = false
							break
						}
						if len(fwdRefs) > 0 {
							for _, st := range ops[n.CurrentOffset] {
								if a, aok := unwrapDispatchAssign(st); aok && allocationEscapesIntoValues([]values.JavaValue{a.JavaValue}, newObject, fwdRefs) {
									corridorOK = false
									break
								}
							}
							if !corridorOK {
								break
							}
						}
					}
					if MayThrowOpcode(n.Instr.OpCode) && (!sameSite || siteSpills) || edgeCopies[n.CurrentOffset] {
						movable = false
					}
					if !isSnapshotOnly && MayThrowOpcode(n.Instr.OpCode) && (!sameSite || siteSpills) {
						corridorOK = false
						break
					}
				}
			} else if len(ops[n.CurrentOffset]) != 0 {
				corridorOK = false
				break
			}
			var next *OpCode
			for _, i := range g.outgoing[n] {
				e := g.Edges[i]
				if e.Kind == EdgeException {
					continue
				}
				if e.Kind != EdgeFallthrough || next != nil {
					corridorOK = false
					break
				}
				next = e.To
			}
			if !corridorOK || next == nil || next.CurrentOffset <= n.CurrentOffset || len(g.incoming[next]) != 1 {
				corridorOK = false
				break
			}
			n = next
		}
		if corridorOK && len(seenFwd) != len(fwdStores) {
			corridorOK = false
		}
		markForwarded := func() {
			for _, fs := range fwdStores {
				verifiedForwardedStores[fs.op.CurrentOffset] = true
			}
		}
		if !corridorOK {
			if d.retainedDeferredAllocationValid(op, init, newObject, fwdStores, fwdRefs, fwdOpSet, ops, verifiedForwardedStores, edgeCopies) {
				markForwarded()
			} else {
				return fail()
			}
		} else {
			markForwarded()
			if !in.PerSite {
				// No control edge can enter, leave or split the initialization
				// corridor. Ordinary expression construction owns its realization.
				continue
			}
			if hasStore && len(argumentPCs) > 0 {
				// Java allocates and initializes the class before evaluating the
				// first argument. Preserve that ordering even when argument calls
				// throw or the allocated class has an observable initializer.
				if movable && !edgeCopies[pc] && d.bindAllocationArguments(newObject.ConstructorCall, ops, argumentPCs) {
					for _, argPC := range argumentPCs {
						delete(ops, argPC)
					}
				} else if d.independentAllocationLocals(ops, argumentPCs, in.Sites[pc]) {
					// Pure local computations with no Error-catching handler stay before allocation.
				} else if boundPCs, ok := func() ([]uint16, bool) {
					if !movable || edgeCopies[pc] {
						return nil, false
					}
					return d.bindPartitionedAllocationArguments(newObject.ConstructorCall, ops, argumentPCs, in.Sites[pc])
				}(); ok {
					for _, argPC := range boundPCs {
						delete(ops, argPC)
					}
				} else if d.retainedDeferredAllocationValid(op, init, newObject, fwdStores, fwdRefs, fwdOpSet, ops, verifiedForwardedStores, edgeCopies) {
					// In RetainUnprovedSource mode, keep zero-escape argument prep before init.
				} else {
					return fail()
				}
			}
		}
		// The stack simulator can retain the initialized expression until its
		// immediately following consumer (astore, areturn, or athrow).
		if len(ops[init.CurrentOffset]) == 0 {
			for _, i := range g.outgoing[init] {
				e := g.Edges[i]
				if e.Kind != EdgeFallthrough || len(g.incoming[e.To]) != 1 {
					continue
				}
				nextPC := e.To.CurrentOffset
				if isReferenceStoreOpcodeForDispatch(e.To) {
					store := ops[nextPC]
					if len(store) == 1 {
						if a, ok := store[0].(*statements.AssignStatement); ok && values.UnpackSoltValue(a.JavaValue) == newObject {
							ops[init.CurrentOffset] = store
							delete(ops, nextPC)
						}
					}
					continue
				}
				if slices.Equal(in.Sites[init.CurrentOffset].Effective, in.Sites[nextPC].Effective) {
					if s, ok := d.ActiveSSA.SiteAtPC(nextPC); !ok || len(s.Moves) == 0 {
						nextOps := ops[nextPC]
						if len(nextOps) == 1 {
							switch st := nextOps[0].(type) {
							case *statements.ReturnStatement:
								if values.UnpackSoltValue(st.JavaValue) == newObject {
									ops[init.CurrentOffset] = nextOps
									delete(ops, nextPC)
								}
							case *statements.CustomStatement:
								if thrown, ok := st.SourceThrowOperand(); ok && values.UnpackSoltValue(thrown) == newObject {
									ops[init.CurrentOffset] = nextOps
									delete(ops, nextPC)
								}
							}
						}
					}
				} else if e.To.Instr.OpCode == OP_ARETURN && len(ops[nextPC]) == 1 {
					if retSt, ok := ops[nextPC][0].(*statements.ReturnStatement); ok && values.UnpackSoltValue(retSt.JavaValue) == newObject && newObject.Type() != nil {
						if err := d.chargeNodeCopies(1); err != nil {
							return err
						}
						tmpID := d.BaseVarId.Next()
						tmpRef := values.NewJavaRef(tmpID, nil, newObject.Type())
						d.disFoldRef = append(d.disFoldRef, tmpRef)
						ops[init.CurrentOffset] = []statements.Statement{statements.NewAssignStatement(tmpRef, newObject, true)}
						retCopy := *retSt
						retCopy.JavaValue = tmpRef
						ops[nextPC] = []statements.Statement{&retCopy}
					}
				}
			}
		}
		bound := false
		var extraWebSync []statements.Statement
		syncedWebs := map[int]bool{}
		syncAllocWeb := func(web int, src *values.JavaRef) {
			if web <= 0 || !in.MoveWebs[web] || syncedWebs[web] || src == nil || newObject.Type() == nil {
				return
			}
			syncedWebs[web] = true
			if dst, _ := d.perSiteWebRef(nil, web, newObject.Type()); dst != nil && dst != src && dst.Id != src.Id {
				extraWebSync = append(extraWebSync, statements.NewAssignStatement(dst, src, false))
			}
		}
		for idx, st := range ops[init.CurrentOffset] {
			a, _ := st.(*statements.AssignStatement)
			if f, ok := st.(*statements.CustomStatement); ok {
				a, _ = f.SourceAssignmentForward()
				if thrown, ok := f.SourceThrowOperand(); ok && values.UnpackSoltValue(thrown) == newObject {
					bound = true
				}
			}
			if a != nil && values.UnpackSoltValue(a.JavaValue) == newObject {
				bound = true
				if in.PerSite {
					if lhsRef, ok := a.LeftValue.(*values.JavaRef); ok && lhsRef != nil {
						syncAllocWeb(d.ActiveSSA.ResultWebByPC[pc], lhsRef)
						if storePC, _, ok := a.OriginalLocalStore(); ok {
							syncAllocWeb(d.ActiveSSA.StoreWebByPC[uint16(storePC)], lhsRef)
						} else if storePC, _, ok := a.OriginalParameterStore(); ok {
							syncAllocWeb(d.ActiveSSA.StoreWebByPC[uint16(storePC)], lhsRef)
						}
						for _, fs := range fwdStores {
							syncAllocWeb(fs.web, lhsRef)
						}
					}
				}
			}
			if e, ok := st.(*statements.ExpressionStatement); ok && values.UnpackSoltValue(e.Expression) == newObject {
				if resWeb := d.ActiveSSA.ResultWebByPC[pc]; resWeb > 0 && in.MoveWebs[resWeb] && newObject.Type() != nil {
					if ref, _ := d.perSiteWebRef(nil, resWeb, newObject.Type()); ref != nil {
						ops[init.CurrentOffset][idx] = statements.NewAssignStatement(ref, newObject, true)
					}
				}
				bound = true
			}
			if r, ok := st.(*statements.ReturnStatement); ok && values.UnpackSoltValue(r.JavaValue) == newObject {
				bound = true
			}
		}
		if len(extraWebSync) > 0 {
			ops[init.CurrentOffset] = append(ops[init.CurrentOffset], extraWebSync...)
		}
		if !bound {
			return fail()
		}
	}
	return nil
}

// Contract a complete straight-line monitor owner and its private exceptional
// release. A crossing entry, different lock identity, or observable cleanup
// leaves no Java synchronized expression for this projection.
func (d *Decompiler) foldDispatchMonitors() error {
	g, in := d.semanticCFG, d.StructuringInput()
	index := map[uint16]int{}
	for i, b := range in.Blocks {
		index[b.PC] = i
	}
	removed := map[uint16]bool{}
	for i, entry := range in.Blocks {
		if removed[entry.PC] {
			continue
		}
		op := d.opcodeAtOffset(int(entry.PC))
		if op == nil || op.Instr.OpCode != OP_MONITORENTER {
			continue
		}
		fail := func(reason string) error {
			return fmt.Errorf("unsupported_irreducible_control_flow: crossing monitor at PC %d: %s", entry.PC, reason)
		}
		if len(entry.Ops) != 1 || len(in.Sites[entry.PC].Effective) != 0 {
			return fail("entry payload")
		}
		enter, ok := entry.Ops[0].(*statements.MiddleStatement)
		if !ok {
			return fail("entry kind")
		}
		_, owner, known := enter.OriginalMonitor()
		if !known || owner != int(entry.PC) {
			return fail("entry owner")
		}
		held := map[uint16]bool{}
		var body []statements.Statement
		handler := -1
		prev := entry
		for {
			if len(prev.Edges) != 1 || prev.Edges[0].Key.Kind != EdgeFallthrough || len(prev.Edges[0].Moves) != 0 {
				return fail("held branch")
			}
			pc := prev.Edges[0].Key.To
			j, ok := index[pc]
			if !ok || j <= i || held[pc] {
				return fail("held ordering")
			}
			b := in.Blocks[j]
			n := d.opcodeAtOffset(int(pc))
			if n == nil || len(g.incoming[n]) != 1 {
				return fail("held incoming boundary")
			}
			if err := d.Work.Charge(workbudget.CounterGraphScans, int64(1+len(g.incoming[n]))); err != nil {
				return err
			}
			held[pc] = true
			if MayThrowOpcode(n.Instr.OpCode) {
				site := in.Sites[pc]
				if n.Instr.OpCode == OP_MONITOREXIT && d.RetainUnprovedSource && len(site.Effective) == 0 && len(site.Spills) == 0 {
					// Register-VM paired monitor-exit can sit immediately after the try range.
				} else {
					if len(site.Effective) != 1 || site.Effective[0].CatchType != 0 || len(site.Spills) != 0 {
						return fail("release coverage")
					}
					h := int(site.Effective[0].Handler)
					if handler >= 0 && handler != h {
						return fail("distinct release handlers")
					}
					handler = h
				}
			}
			if n.Instr.OpCode == OP_MONITOREXIT {
				if len(b.Ops) == 0 {
					return fail("empty release")
				}
				exit, ok := b.Ops[len(b.Ops)-1].(*statements.MiddleStatement)
				if !ok {
					return fail("release kind")
				}
				_, who, ok := exit.OriginalMonitor()
				if !ok || who != owner {
					return fail("release owner")
				}
				body = append(body, b.Ops[:len(b.Ops)-1]...)
				in.Blocks[i].Edges = b.Edges
				break
			}
			if n.Instr.OpCode == OP_MONITORENTER {
				return fail("nested acquisition")
			}
			body = append(body, b.Ops...)
			prev = b
		}
		if handler < 0 {
			return fail("unknown cleanup")
		}
		h := d.opcodeAtOffset(handler)
		if h == nil {
			return fail("cleanup binding")
		}
		stackCarried := isReferenceLoadOpcode(h.Instr.OpCode)
		if !stackCarried && !isReferenceStoreOpcodeForDispatch(h) {
			return fail("cleanup binding")
		}
		slot := -1
		steps := 5
		if stackCarried {
			steps = 3
		} else {
			slot = GetStoreIdx(h)
		}
		// Either `astore caught; aload lock; monitorexit; aload caught; athrow`
		// or stack-carried `aload lock; monitorexit; athrow`.
		cleanup := map[uint16]bool{}
		n := h
		for step := 0; step < steps; step++ {
			pc := n.CurrentOffset
			b := in.Blocks[index[pc]]
			cleanup[pc] = true
			if stackCarried {
				switch step {
				case 0:
					if !isReferenceLoadOpcode(n.Instr.OpCode) {
						return fail("cleanup lock load")
					}
				case 1:
					if n.Instr.OpCode != OP_MONITOREXIT || len(b.Ops) != 1 {
						return fail("cleanup release")
					}
					exit, ok := b.Ops[0].(*statements.MiddleStatement)
					if !ok {
						return fail("cleanup release kind")
					}
					_, who, ok := exit.OriginalMonitor()
					if !ok || who != owner {
						return fail("cleanup owner")
					}
				case 2:
					if n.Instr.OpCode != OP_ATHROW || len(in.Sites[pc].Effective) != 0 {
						return fail("cleanup terminal")
					}
				}
			} else {
				switch step {
				case 1:
					if !isReferenceLoadOpcode(n.Instr.OpCode) {
						return fail("cleanup lock load")
					}
				case 2:
					if n.Instr.OpCode != OP_MONITOREXIT || len(b.Ops) != 1 {
						return fail("cleanup release")
					}
					exit, ok := b.Ops[0].(*statements.MiddleStatement)
					if !ok {
						return fail("cleanup release kind")
					}
					_, who, ok := exit.OriginalMonitor()
					if !ok || who != owner {
						return fail("cleanup owner")
					}
				case 3:
					if !isReferenceLoadOpcode(n.Instr.OpCode) || GetRetrieveIdx(n) != slot {
						return fail("cleanup caught load")
					}
				case 4:
					if n.Instr.OpCode != OP_ATHROW || len(in.Sites[pc].Effective) != 0 {
						return fail("cleanup terminal")
					}
				}
			}
			for _, row := range in.Sites[pc].Effective {
				if row.CatchType != 0 || int(row.Handler) != handler {
					return fail("cleanup handler coverage")
				}
			}
			if step < steps-1 {
				if len(b.Edges) != 1 || b.Edges[0].Key.Kind != EdgeFallthrough || len(b.Edges[0].Moves) != 0 {
					return fail("cleanup edge")
				}
				n = d.opcodeAtOffset(int(b.Edges[0].Key.To))
				if n == nil || len(g.incoming[n]) != 1 {
					return fail("cleanup entry")
				}
			}
		}
		for _, idx := range g.incoming[h] {
			e := g.Edges[idx]
			if e.Kind != EdgeException || (!held[e.From.CurrentOffset] && !cleanup[e.From.CurrentOffset]) {
				return fail("external cleanup edge")
			}
		}
		for pc := range held {
			removed[pc] = true
		}
		for pc := range cleanup {
			removed[pc] = true
		}
		in.Blocks[i].Ops = []statements.Statement{statements.NewSynchronizedStatementFromMonitor(enter, body)}
	}
	if len(removed) > 0 {
		in.Blocks = slices.DeleteFunc(in.Blocks, func(b StructuringBlock) bool { return removed[b.PC] })
	}
	return nil
}
