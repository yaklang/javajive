package decompiler

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssalower"
	"github.com/yaklang/javajive/classparser/decompiler/core/typesolve"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/internal/workbudget"
)

func init() { core.DefaultActiveSSABuilder = buildActiveSSA }

type activeCounter struct {
	budget      *workbudget.Budget
	used, limit int64
}

func (c *activeCounter) CheckAlloc(bytes int64) error {
	if c == nil || c.budget == nil {
		return nil
	}
	return c.budget.CheckAlloc(bytes)
}

func (c *activeCounter) Charge(n uint64) error {
	if c == nil || n == 0 {
		return nil
	}
	if c.limit > 0 && (c.used > c.limit || n > uint64(c.limit-c.used)) {
		used := int64(math.MaxInt64)
		if n <= uint64(math.MaxInt64-c.used) {
			used = c.used + int64(n)
		}
		return &workbudget.Error{Kind: workbudget.KindBudget, Counter: workbudget.CounterAnalysisUpdates, Used: used, Limit: c.limit}
	}
	if n > uint64(math.MaxInt64-c.used) {
		c.used = math.MaxInt64
	} else {
		c.used += int64(n)
	}
	if c.budget != nil {
		if n > math.MaxInt64 {
			return c.budget.Charge(workbudget.CounterAnalysisUpdates, math.MaxInt64)
		}
		return c.budget.Charge(workbudget.CounterAnalysisUpdates, int64(n))
	}
	return nil
}

func buildActiveSSA(req core.ShadowIRRequest) (*core.ActiveSSAPlan, error) {
	ir, err := methodir.BuildFromCFG(req.CFG, methodir.MethodMeta{Limits: req.Limits, ClassName: req.ClassName, Name: req.MethodName, Descriptor: req.Descriptor, Bytecode: req.Bytecode, IsStatic: req.IsStatic}, req.D)
	if err != nil {
		return nil, err
	}
	explicitLimit := req.D.MaxAnalysisUpdates
	ssaLimit := explicitLimit
	if ssaLimit <= 0 {
		ssaLimit = 10_000_000
	}
	counter := &activeCounter{budget: req.D.Work, limit: int64(explicitLimit)}
	hierarchy := newDecompilerHierarchyOracle(req.D)
	options := ssabuild.Options{MaxUpdates: ssaLimit, Counter: counter}
	if explicitLimit > 1_000_000 {
		options.MaxRetainedBytes = ssabuild.DefaultMaxRetainedBytes * int64(min(explicitLimit, 2_000_000)) / 1_000_000
	}
	if hierarchy != nil {
		options.Superclass = hierarchy.Superclass
	}
	fn, err := ssabuild.Build(ir, options)
	if err != nil {
		return nil, err
	}
	low, err := ssalower.DestroyWithWorkCounter(fn, ssalower.Options{MaxSpills: ssaLimit}, counter)
	if err != nil {
		return nil, err
	}
	ok, err := low.ThrowsUnmovedWithCounter(counter)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, core.ErrSSALoweringCoverage
	}
	var immutable map[int]bool
	if len(req.D.LambdaCaptureOrderSlots) > 0 || (req.D.LambdaReceiverCapture && !ir.IsStatic) {
		immutable = make(map[int]bool, len(req.D.LambdaCaptureOrderSlots)+1)
		for _, slot := range req.D.LambdaCaptureOrderSlots {
			immutable[slot] = true
		}
		if req.D.LambdaReceiverCapture && !ir.IsStatic {
			immutable[0] = true
		}
	}
	co, err := ssalower.CoalesceWithWorkCounter(low, ssalower.CoalesceOptions{PreserveImmutableThis: true, ImmutableParamSlots: immutable}, counter)
	if err != nil {
		return nil, err
	}
	ts, err := typesolve.SolveWithOptions(co, typesolve.Options{
		Counter:   counter,
		Hierarchy: hierarchy,
	})
	if err != nil {
		return nil, err
	}
	plan, err := projectActiveSSA(co, ts, req.D, counter)
	if err != nil {
		return nil, err
	}
	// Release heavy lowering, coalescing, type-solution, and per-instruction frame/origin
	// slices before destinationBindings runs; destinationBindings only inspects IR structure,
	// live EdgeStates keys, and instruction PCs.
	low, co, ts = nil, nil, nil
	fn.Blocks = nil
	for i := range fn.Instructions {
		fn.Instructions[i].Before = frametransfer.Frame{}
		fn.Instructions[i].BeforeOrigins = nil
		fn.Instructions[i].Uses = nil
		fn.Instructions[i].Results = nil
	}
	for id := range fn.EdgeStates {
		fn.EdgeStates[id] = ssabuild.EdgeState{}
	}
	owners, entry, err := destinationBindings(fn, plan, counter)
	if err != nil {
		return nil, err
	}
	plan.InstallLocalBindings(req.CFG, owners, entry)
	return plan, nil
}

type decompilerHierarchyOracle struct {
	dec *core.Decompiler
}

func newDecompilerHierarchyOracle(dec *core.Decompiler) typesolve.HierarchyOracle {
	if dec == nil {
		return nil
	}
	ctx := dec.FunctionContext
	if (ctx == nil || (ctx.InvocationMetadata == nil && ctx.SiblingSuperTypes == nil && ctx.ClassName == "")) && dec.TypeSupertypes == nil {
		return nil
	}
	return decompilerHierarchyOracle{dec: dec}
}

func (o decompilerHierarchyOracle) lookupParents(internalName string) (parents []string, complete, isIface, kindKnown bool) {
	if o.dec == nil || internalName == "" {
		return nil, false, false, false
	}
	name := strings.ReplaceAll(internalName, ".", "/")
	if name == "java/lang/Object" {
		return nil, true, false, true
	}
	ctx := o.dec.FunctionContext
	if ctx != nil && ctx.InvocationMetadata != nil {
		if cl, ok := ctx.InvocationMetadata(name); ok && strings.ReplaceAll(cl.Name, ".", "/") == name {
			if cl.MembersComplete {
				kindKnown = true
				isIface = cl.IsInterface
			}
			if cl.ParentsComplete {
				out := make([]string, 0, len(cl.Parents))
				for _, p := range cl.Parents {
					if p != "" {
						out = append(out, strings.ReplaceAll(p, ".", "/"))
					}
				}
				return out, true, isIface, kindKnown
			}
		}
	}
	if ctx != nil && ctx.SiblingSuperTypes != nil {
		if supers, ok := ctx.SiblingSuperTypes(name); ok {
			out := make([]string, 0, len(supers))
			for _, s := range supers {
				if s != "" {
					out = append(out, strings.ReplaceAll(s, ".", "/"))
				}
			}
			return out, true, isIface, kindKnown
		}
	}
	if o.dec.TypeSupertypes != nil {
		if supers, ok := o.dec.TypeSupertypes(name); ok {
			out := make([]string, 0, len(supers))
			for _, s := range supers {
				if s != "" {
					out = append(out, strings.ReplaceAll(s, ".", "/"))
				}
			}
			return out, true, isIface, kindKnown
		}
	}
	if ctx != nil && strings.ReplaceAll(ctx.ClassName, ".", "/") == name && ctx.SupperClassName != "" {
		return []string{strings.ReplaceAll(ctx.SupperClassName, ".", "/")}, false, false, false
	}
	return nil, false, isIface, kindKnown
}

func (o decompilerHierarchyOracle) Superclass(internalName string) (string, bool) {
	name := strings.ReplaceAll(internalName, ".", "/")
	if name == "java/lang/Object" {
		return "", true
	}
	parents, complete, isIface, kindKnown := o.lookupParents(name)
	if !complete {
		return "", false
	}
	if kindKnown && isIface {
		return "java/lang/Object", true
	}
	if len(parents) == 0 {
		return "java/lang/Object", true
	}
	return parents[0], true
}

func (o decompilerHierarchyOracle) Interfaces(internalName string) []string {
	name := strings.ReplaceAll(internalName, ".", "/")
	parents, complete, isIface, kindKnown := o.lookupParents(name)
	if !complete || len(parents) == 0 {
		return nil
	}
	if kindKnown && isIface {
		var out []string
		for _, p := range parents {
			if p != "" && p != "java/lang/Object" {
				out = append(out, p)
			}
		}
		return out
	}
	if len(parents) <= 1 {
		return nil
	}
	return slices.Clone(parents[1:])
}

func (o decompilerHierarchyOracle) IsInterface(internalName string) (bool, bool) {
	_, _, isIface, kindKnown := o.lookupParents(internalName)
	return isIface, kindKnown
}

func activeMoves(in []ssalower.Move) []core.ActiveSSAMove {
	if len(in) == 0 {
		return nil
	}
	out := make([]core.ActiveSSAMove, len(in))
	for i, m := range in {
		out[i] = core.ActiveSSAMove{Dst: int(m.Dst), Src: int(m.Src), Tmp: m.Tmp}
	}
	return out
}
func activeEdge(id methodir.EdgeID, split int, pc uint16, coverage []ssalower.Range, moves []ssalower.Move) core.ActiveSSASplit {
	return core.ActiveSSASplit{ID: split, Edge: core.ActiveSSAEdgeKey{From: uint16(id.From), To: uint16(id.To), Kind: id.Kind, CaseValue: id.CaseValue, HandlerOrder: id.HandlerOrder}, OriginPC: pc, Coverage: activeCoverage(coverage), Moves: activeMoves(moves)}
}
func activeCoverage(in []ssalower.Range) []core.ActiveSSARange {
	if len(in) == 0 {
		return nil
	}
	out := make([]core.ActiveSSARange, len(in))
	for i, r := range in {
		out[i] = core.ActiveSSARange(r)
	}
	return out
}

func projectActiveSSA(co *ssalower.CoalescedPlan, ts *typesolve.Solution, dec *core.Decompiler, counter ssabuild.WorkCounter) (*core.ActiveSSAPlan, error) {
	low := co.Lowered
	if err := counter.Charge(uint64(len(co.Webs) + len(low.SSA.Instructions) + len(low.SSA.Phis) + len(co.Assigns) + len(co.Splits) + len(co.EntryMoves) + len(co.Exception.Sites) + len(co.Exception.Catch))); err != nil {
		return nil, err
	}
	p := &core.ActiveSSAPlan{
		StackPhiByPC:       map[uint16]core.StackPhiEvidence{},
		Webs:               make(map[int]core.ActiveSSAWeb, len(co.Webs)),
		LoadOriginByPC:     map[uint16]core.ActiveSSAOrigin{},
		NonBooleanWebs:     map[int]bool{},
		BooleanWebs:        map[int]bool{},
		LoadWebByPC:        map[uint16]int{},
		StoreWebByPC:       map[uint16]int{},
		ResultWebByPC:      make(map[uint16]int, len(low.SSA.Instructions)),
		DeadLocalStorePCs:  map[uint16]bool{},
		StoreFeedsPhi:      map[uint16]bool{},
		LoadReadsPhi:       map[uint16]bool{},
		IsThisRead:         map[uint16]bool{},
		IdentityThisStores: map[uint16]bool{},
		ReceiverBindings:   map[uint16]bool{},
		EntryMoves:         activeMoves(co.EntryMoves),
		Assigns:            make([]core.ActiveSSAAssign, 0, len(co.Assigns)),
		Splits:             make([]core.ActiveSSASplit, 0, len(co.Splits)),
		SitesByPC:          make(map[uint16]core.ActiveSSASite, len(co.Exception.Sites)),
		CatchByHandlerPC:   make(map[uint16]core.ActiveSSACatch, len(co.Exception.Catch)),
	}
	for _, w := range co.Webs {
		inferred := ts.Webs[w.ID]
		if err := counter.Charge(uint64(len(w.Members) + len(inferred.LowerClasses) + len(inferred.UpperClasses))); err != nil {
			return nil, err
		}
		var members []int
		if len(w.Members) > 0 {
			members = make([]int, len(w.Members))
			for i, id := range w.Members {
				members[i] = int(id)
			}
		}
		web := core.ActiveSSAWeb{
			ID:                     int(w.ID),
			CanonicalVar:           int(w.CanonicalVar),
			Members:                members,
			Type:                   w.Type.String(),
			RefClass:               w.Type.Class,
			InferredDescriptor:     inferred.Descriptor,
			ResolvedClass:          inferred.ResolvedClass,
			IntersectionClasses:    slices.Clone(inferred.IntersectionClasses),
			AmbiguousIntersection:  inferred.AmbiguousIntersection,
			SatisfiesUpperBounds:   inferred.SatisfiesUpperBounds,
			RefConflict:            inferred.RefConflict,
			CaptureTokenID:         inferred.CaptureTokenID,
			CaptureUpperDescriptor: inferred.CaptureUpperDescriptor,
			CaptureUpperSignature:  inferred.CaptureUpperSignature,
			CaptureLowerSignature:  inferred.CaptureLowerSignature,
			CaptureConflict:        inferred.CaptureConflict,
			Width:                  w.Width,
			IsThis:                 w.IsThis,
			ParamSlot:              w.ParamSlot,
			PreferredSlot:          w.PreferredSlot,
			Temporary:              w.Temporary,
			UseCount:               w.UseCount,
			DominatorBlock:         uint32(w.DominatorBlock),
			HasDominator:           w.HasDominator,
			VariableID:             utils.NewRootVariableId(),
		}
		if !inferred.RefConflict && (inferred.SatisfiesUpperBounds || len(inferred.UpperClasses) == 0) && inferred.ResolvedClass != "" && (web.RefClass == "" || web.RefClass == "java/lang/Object") {
			web.RefClass = inferred.ResolvedClass
		}
		if inferred.Int != typesolve.IntUnknown {
			web.IntDescriptor = inferred.Descriptor
		}
		web.MustBeNonBoolean = ts.IsNonBooleanInt(w.ID)
		web.ProvenBoolean = ts.IsProvenBoolean(w.ID)
		web.LowerClasses = slices.Clone(inferred.LowerClasses)
		web.UpperClasses = slices.Clone(inferred.UpperClasses)
		if web.MustBeNonBoolean {
			p.NonBooleanWebs[web.ID] = true
		}
		if web.ProvenBoolean {
			p.BooleanWebs[web.ID] = true
		}
		p.Webs[web.ID] = web
	}
	// The entry edge can initialize other slots with receiver aliases. Only a
	// local phi for slot zero denotes a writable receiver binding.
	firstPC := make(map[methodir.BlockID]uint16, len(low.SSA.Blocks))
	for _, b := range low.SSA.Blocks {
		firstPC[b.ID] = b.First
	}
	isReceiverType := func(t frametransfer.Type) bool {
		return t.Kind == frametransfer.Null || t.Kind == frametransfer.Ref && strings.ReplaceAll(t.Class, ".", "/") == strings.ReplaceAll(low.IR.ClassName, ".", "/")
	}
	thisOrigins := map[ssabuild.Origin]bool{}
	if !low.IR.IsStatic {
		thisOrigins[ssabuild.Origin{Kind: ssabuild.OriginParam, Slot: 0}] = true
		for changed := true; changed; {
			changed = false
			for _, phi := range low.SSA.Phis {
				if !phi.Slot.Local || phi.Slot.Index != 0 || !co.IsLivePhi(phi.ID) || !isReceiverType(phi.Type) {
					continue
				}
				phiOrig := ssabuild.Origin{Kind: ssabuild.OriginPhi, PC: firstPC[phi.Block], Slot: 0, Aux: int(phi.Block)}
				if thisOrigins[phiOrig] {
					continue
				}
				for _, op := range phi.Operands {
					if thisOrigins[op.Origin] {
						thisOrigins[phiOrig] = true
						changed = true
						break
					}
				}
			}
		}
	}
	topSlot := map[uint16]int{}
	for _, phi := range low.SSA.Phis {
		if !phi.Slot.Local {
			pc := firstPC[phi.Block]
			if slot, ok := topSlot[pc]; ok && slot > phi.Slot.Index {
				continue
			}
			topSlot[pc] = phi.Slot.Index
			var evidence core.StackPhiEvidence
			switch phi.Type.Kind {
			case frametransfer.Int, frametransfer.Long, frametransfer.Float, frametransfer.Double:
				evidence.Kind = core.StackPhiPrimitive
			case frametransfer.Ref, frametransfer.UninitNew, frametransfer.UninitThis:
				evidence.Kind = core.StackPhiReference
				evidence.Class = strings.ReplaceAll(phi.Type.Class, "/", ".")
			case frametransfer.Null:
				evidence.Kind = core.StackPhiNull
			}
			p.StackPhiByPC[pc] = evidence
			continue
		}
		if !co.IsLivePhi(phi.ID) || phi.Slot.Index != 0 || low.IR.IsStatic || !isReceiverType(phi.Type) {
			continue
		}
		for _, op := range phi.Operands {
			if thisOrigins[op.Origin] && (p.MutableThisWeb == 0 || op.Edge.Kind == ssabuild.EntryEdgeKind) {
				id, err := low.Values.Phi(phi)
				if err != nil {
					return nil, err
				}
				p.MutableThisWeb = int(co.WebOf[id])
			}
		}
	}
	for _, rec := range low.SSA.Instructions {
		ins, _ := low.IR.InstrByID(methodir.InstrID(rec.PC))
		// OP_IINC's sole SSA result is the updated local slot (recorded in
		// StoreWebByPC below), not an operand-stack push. Recording it in
		// ResultWebByPC causes per-site dispatch result materialization to alias
		// a pre-increment stack snapshot with the post-increment local web.
		if len(rec.Results) == 1 && ins.Opcode != core.OP_IINC {
			resID, err := low.Values.Origin(rec.Results[0])
			if err != nil {
				return nil, err
			}
			p.ResultWebByPC[rec.PC] = int(co.WebOf[resID])
		}
		acc := core.LocalAccessOf(ins.Opcode)
		if (!acc.Read && !acc.Write) || len(rec.Uses) == 0 {
			continue
		}
		o := rec.Uses[0]
		id, err := low.Values.Origin(o)
		if err != nil {
			return nil, err
		}
		web := int(co.WebOf[id])
		pc := rec.PC
		receiver := !low.IR.IsStatic && ins.Local == 0
		isThis := receiver && o.Kind == ssabuild.OriginParam && o.Slot == 0
		if acc.Read {
			p.LoadOriginByPC[pc] = o
			p.LoadWebByPC[pc] = web
			if o.Kind == ssabuild.OriginPhi {
				p.LoadReadsPhi[pc] = true
			}
			if isThis {
				p.IsThisRead[pc] = true
			}
		}
		if acc.Write && !acc.Read {
			p.StoreWebByPC[pc] = web
			if co.IsDeadLocalStore(pc) {
				p.DeadLocalStorePCs[pc] = true
			}
			if isThis && p.MutableThisWeb == 0 {
				p.IdentityThisStores[pc] = true
			}
		} else if acc.Read && acc.Write && len(rec.Results) == 1 {
			resID, err := low.Values.Origin(rec.Results[0])
			if err != nil {
				return nil, err
			}
			p.StoreWebByPC[pc] = int(co.WebOf[resID])
		}
		if receiver && (ins.Opcode == core.OP_ASTORE || ins.Opcode == core.OP_ASTORE_0 || ins.Opcode == core.OP_ALOAD || ins.Opcode == core.OP_ALOAD_0) {
			if isReceiverType(low.Values.Info[id].Type) {
				p.ReceiverBindings[pc] = true
				if acc.Write && !isThis && !co.IsDeadLocalStore(pc) {
					p.NeedsReceiverLocal = true
				}
			}
		}
	}
	p.NeedsReceiverLocal = p.NeedsReceiverLocal || p.MutableThisWeb != 0
	if low.IR.Name == "<init>" && p.NeedsReceiverLocal {
		delegation := -1
		if dec != nil {
			delegation = dec.ConstructorDelegationPC()
		}
		if delegation < 0 {
			return nil, fmt.Errorf("constructor receiver alias requires proved delegation")
		}
		for _, phi := range low.SSA.Phis {
			if phi.Slot.Local && phi.Slot.Index == 0 && co.IsLivePhi(phi.ID) && int(firstPC[phi.Block]) <= delegation {
				return nil, fmt.Errorf("constructor receiver phi at pc %d precedes delegation %d", firstPC[phi.Block], delegation)
			}
		}
		for _, ins := range low.IR.Instrs {
			if ins.Local == 0 && core.LocalAccessOf(ins.Opcode).Write && int(ins.PC) <= delegation {
				return nil, fmt.Errorf("constructor slot-zero write at pc %d precedes delegation %d", ins.PC, delegation)
			}
		}
	}
	for _, a := range co.Assigns {
		if err := counter.Charge(uint64(len(a.Coverage) + len(a.Moves))); err != nil {
			return nil, err
		}
		p.Assigns = append(p.Assigns, core.ActiveSSAAssign{ActiveSSASplit: activeEdge(a.Edge, a.SplitID, a.OriginPC, a.Coverage, a.Moves), Split: a.Split})
	}
	for _, s := range co.Splits {
		if err := counter.Charge(uint64(len(s.Coverage) + len(s.Moves))); err != nil {
			return nil, err
		}
		p.Splits = append(p.Splits, activeEdge(s.Edge, s.ID, s.OriginPC, s.Coverage, s.Moves))
	}
	if len(co.Exception.Sites) > 0 {
		p.Exception.Sites = make([]core.ActiveSSASite, 0, len(co.Exception.Sites))
	}
	for _, s := range co.Exception.Sites {
		if err := counter.Charge(uint64(len(s.Coverage) + len(s.Moves) + len(s.Spills))); err != nil {
			return nil, err
		}
		site := core.ActiveSSASite{PC: s.PC, Coverage: activeCoverage(s.Coverage), Moves: activeMoves(s.Moves)}
		if len(s.Spills) > 0 {
			site.Spills = make([]core.ActiveSSASpill, len(s.Spills))
			for i, sp := range s.Spills {
				site.Spills[i] = core.ActiveSSASpill{Handler: uint32(sp.Handler), Destination: int(sp.Destination), Source: int(sp.Source), LocalSlot: sp.LocalSlot, Type: sp.Type.String()}
			}
		}
		p.Exception.Sites = append(p.Exception.Sites, site)
		p.SitesByPC[s.PC] = site
	}
	if len(co.Exception.Catch) > 0 {
		p.Exception.Catch = make([]core.ActiveSSACatch, 0, len(co.Exception.Catch))
	}
	for _, b := range co.Exception.Catch {
		cb := core.ActiveSSACatch{Handler: uint32(b.Handler), Destination: int(b.Destination), Type: b.Type.String()}
		p.Exception.Catch = append(p.Exception.Catch, cb)
		if hpc, ok := firstPC[b.Handler]; ok {
			p.CatchByHandlerPC[hpc] = cb
		}
	}
	if err := indexPhiStores(low.SSA, co, p.StoreFeedsPhi, counter); err != nil {
		return nil, err
	}
	return p, nil
}

// Loads and stores preserve operand origins. Two stores of the same origin
// can still be different local definitions. Trace original predecessors from
// each phi input and stop at the first overlapping local write on each path.
func indexPhiStores(fn *ssabuild.Function, co *ssalower.CoalescedPlan, out map[uint16]bool, counter ssabuild.WorkCounter) error {
	type point struct {
		pc     methodir.InstrID
		before bool
	}
	type demand struct {
		point
		slot int
	}
	var pending []demand
	for _, phi := range fn.Phis {
		if !phi.Slot.Local || !co.IsLivePhi(phi.ID) {
			continue
		}
		if err := counter.Charge(uint64(len(phi.Operands))); err != nil {
			return err
		}
		if !co.IsLivePhi(phi.ID) {
			continue
		}
		for _, op := range phi.Operands {
			if op.Edge.Kind != ssabuild.EntryEdgeKind {
				pending = append(pending, demand{point{op.Edge.From, op.Edge.Kind == core.EdgeException}, phi.Slot.Index})
			}
		}
	}
	if len(pending) == 0 {
		return nil
	}
	preds := make(map[methodir.InstrID][]point, len(fn.IR.Instrs))
	for _, b := range fn.IR.Blocks {
		if err := counter.Charge(uint64(len(b.InstrIDs))); err != nil {
			return err
		}
		for i := 1; i < len(b.InstrIDs); i++ {
			preds[b.InstrIDs[i]] = []point{{pc: b.InstrIDs[i-1]}}
		}
	}
	for _, e := range fn.IR.Edges {
		if _, ok := fn.EdgeStates[e.ID]; ok && e.Kind != ssabuild.EntryEdgeKind {
			preds[e.To] = append(preds[e.To], point{e.From, e.Kind == core.EdgeException})
		}
	}
	seen := make(map[demand]bool, len(pending)*2)
	for len(pending) > 0 {
		d := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[d] {
			continue
		}
		seen[d] = true
		ins, _ := fn.IR.InstrByID(d.pc)
		acc := core.LocalAccessOf(ins.Opcode)
		if !d.before && acc.Write && ins.Local <= d.slot && d.slot < ins.Local+acc.Width {
			if ins.Local == d.slot {
				out[ins.PC] = true
			}
			continue
		}
		if err := counter.Charge(uint64(1 + len(preds[d.pc]))); err != nil {
			return err
		}
		for _, prev := range preds[d.pc] {
			pending = append(pending, demand{prev, d.slot})
		}
	}
	return nil
}

// Value SSA preserves operand origins through copies. Number the writes to JVM
// local storage independently. Only live incoming SSA edges can supply a read;
// exceptional edges carry the storage state before the throwing instruction.
func destinationBindings(fn *ssabuild.Function, p *core.ActiveSSAPlan, counter ssabuild.WorkCounter) (map[uint16]int, map[int]bool, error) {
	numBlocks := len(fn.IR.Blocks)
	maxPC := int(fn.IR.EntryPC)
	for _, b := range fn.IR.Blocks {
		for _, pc := range b.InstrIDs {
			if int(pc) > maxPC {
				maxPC = int(pc)
			}
		}
	}
	for _, edge := range fn.IR.Edges {
		if _, live := fn.EdgeStates[edge.ID]; live {
			if int(edge.From) > maxPC {
				maxPC = int(edge.From)
			}
			if int(edge.To) > maxPC {
				maxPC = int(edge.To)
			}
		}
	}
	for _, rec := range fn.Instructions {
		if int(rec.PC) > maxPC {
			maxPC = int(rec.PC)
		}
	}

	// Permanent DSU IDs occupy [0, baseLen); temporary per-slot block-entry IDs
	// occupy [baseLen, len(sets)). Attaching larger roots to smaller roots keeps
	// root(i) <= i < baseLen for all permanent IDs, allowing temporary block
	// entries to be reclaimed after each slot without losing cross-slot unions.
	initSetsCap := len(p.StoreWebByPC) + len(p.LoadWebByPC) + 64
	sets := make([]int, 0, initSetsCap)
	newID := func() int {
		id := len(sets)
		sets = append(sets, id)
		return id
	}
	root := func(i int) int {
		for sets[i] != i {
			sets[i] = sets[sets[i]]
			i = sets[i]
		}
		return i
	}
	union := func(a, b int) {
		ra, rb := root(a), root(b)
		if ra == rb {
			return
		}
		if ra < rb {
			sets[rb] = ra
		} else {
			sets[ra] = rb
		}
	}

	// ownerOfPC stores permanent DSU ID + 1 (0 means unassigned).
	ownerOfPC := make([]int32, maxPC+1)
	ownerPCs := make([]uint16, 0, len(p.StoreWebByPC)+len(p.LoadWebByPC))
	for _, rec := range fn.Instructions {
		if _, ok := p.StoreWebByPC[rec.PC]; ok {
			if ownerOfPC[rec.PC] == 0 {
				ownerPCs = append(ownerPCs, rec.PC)
			}
			ownerOfPC[rec.PC] = int32(newID() + 1)
		}
	}

	// blockIdxOfPC maps PC -> dense block index + 1 (0 means absent).
	blockIdxOfPC := make([]int32, maxPC+1)
	maxSlot := -1
	type writeEntry struct {
		block int32
		slot  int32
		pc    uint16
	}
	writeEntries := make([]writeEntry, 0, len(p.StoreWebByPC))
	for bi, b := range fn.IR.Blocks {
		bIdx := int32(bi)
		for _, pc := range b.InstrIDs {
			blockIdxOfPC[pc] = bIdx + 1
			if _, ok := p.StoreWebByPC[uint16(pc)]; ok {
				if ownerOfPC[pc] == 0 {
					ownerPCs = append(ownerPCs, uint16(pc))
					ownerOfPC[pc] = int32(newID() + 1)
				}
				ins, _ := fn.IR.InstrByID(pc)
				w := core.LocalAccessOf(ins.Opcode).Width
				for i := 0; i < w; i++ {
					s := ins.Local + i
					if s > maxSlot {
						maxSlot = s
					}
					if s >= 0 {
						writeEntries = append(writeEntries, writeEntry{block: bIdx, slot: int32(s), pc: uint16(pc)})
					}
				}
			}
		}
	}

	// Collect demanded loads and update maxSlot bound.
	type loadEntry struct {
		slot int32
		pc   uint16
	}
	loadEntries := make([]loadEntry, 0, len(p.LoadWebByPC))
	for _, rec := range fn.Instructions {
		if _, ok := p.LoadWebByPC[rec.PC]; ok {
			ins, _ := fn.IR.InstrByID(methodir.InstrID(rec.PC))
			if ins.Local > maxSlot {
				maxSlot = ins.Local
			}
			if ins.Local >= 0 {
				loadEntries = append(loadEntries, loadEntry{slot: int32(ins.Local), pc: rec.PC})
			}
		}
	}

	// Build dense CSR incoming edges indexed by dense block index.
	inDeg := make([]int32, numBlocks)
	liveEdges := 0
	for _, edge := range fn.IR.Edges {
		if _, live := fn.EdgeStates[edge.ID]; live {
			if b1 := blockIdxOfPC[edge.To]; b1 > 0 {
				inDeg[b1-1]++
				liveEdges++
			}
		}
	}
	incomingSlab := make([]methodir.EdgeID, liveEdges)
	incoming := make([][]methodir.EdgeID, numBlocks)
	off := 0
	for bi, deg := range inDeg {
		d := int(deg)
		if d > 0 {
			incoming[bi] = incomingSlab[off : off : off+d]
			off += d
		}
	}
	for _, edge := range fn.IR.Edges {
		if _, live := fn.EdgeStates[edge.ID]; live {
			if b1 := blockIdxOfPC[edge.To]; b1 > 0 {
				bi := b1 - 1
				incoming[bi] = append(incoming[bi], edge.ID)
			}
		}
	}

	slotStride := maxSlot + 1
	if slotStride < 0 {
		slotStride = 0
	}
	// Build flat slot-indexed CSRs for writes (preserving ascending block order)
	// and demanded loads.
	writeOff := make([]int32, slotStride+1)
	for _, we := range writeEntries {
		writeOff[we.slot+1]++
	}
	for s := 1; s <= slotStride; s++ {
		writeOff[s] += writeOff[s-1]
	}
	writeBlocks := make([]int32, len(writeEntries))
	writePCs := make([]uint16, len(writeEntries))
	writeCur := make([]int32, slotStride)
	copy(writeCur, writeOff[:slotStride])
	for _, we := range writeEntries {
		pos := writeCur[we.slot]
		writeCur[we.slot] = pos + 1
		writeBlocks[pos] = we.block
		writePCs[pos] = we.pc
	}

	loadOff := make([]int32, slotStride+1)
	for _, le := range loadEntries {
		loadOff[le.slot+1]++
	}
	for s := 1; s <= slotStride; s++ {
		loadOff[s] += loadOff[s-1]
	}
	loadPCs := make([]uint16, len(loadEntries))
	loadCur := make([]int32, slotStride)
	copy(loadCur, loadOff[:slotStride])
	for _, le := range loadEntries {
		pos := loadCur[le.slot]
		loadCur[le.slot] = pos + 1
		loadPCs[pos] = le.pc
	}

	// Reusable per-slot scratch sized strictly to numBlocks (not numBlocks*slotStride),
	// stamped by slot epoch so each slot runs with zero per-slot allocations and
	// zero hash-map lookups in the hot incoming-edge walk.
	blockInput := make([]int32, numBlocks)
	blockInputEpoch := make([]int32, numBlocks)
	blockWriteStart := make([]int32, numBlocks)
	blockWriteEnd := make([]int32, numBlocks)
	blockWriteEpoch := make([]int32, numBlocks)
	var pending []int32
	if numBlocks > 0 {
		capP := numBlocks
		if capP > 256 {
			capP = 256
		}
		pending = make([]int32, 0, capP)
	}
	entryBlock := blockIdxOfPC[fn.IR.EntryPC] - 1
	var permParams []int
	var slotParams []int
	var epoch int32

	for slot := 0; slot < slotStride; slot++ {
		lStart, lEnd := loadOff[slot], loadOff[slot+1]
		if lStart == lEnd {
			continue
		}
		epoch++
		wStart, wEnd := writeOff[slot], writeOff[slot+1]
		for wi := wStart; wi < wEnd; {
			bIdx := writeBlocks[wi]
			runStart := wi
			for wi < wEnd && writeBlocks[wi] == bIdx {
				wi++
			}
			if wi-runStart > 1 && !slices.IsSorted(writePCs[runStart:wi]) {
				slices.Sort(writePCs[runStart:wi])
			}
			blockWriteStart[bIdx] = runStart
			blockWriteEnd[bIdx] = wi
			blockWriteEpoch[bIdx] = epoch
		}

		baseLen := len(sets)
		pending = pending[:0]
		slotParams = slotParams[:0]
		negBlockInput := -1

		at := func(pc methodir.InstrID, before bool) int {
			bIdx := blockIdxOfPC[pc] - 1
			if bIdx >= 0 && blockWriteEpoch[bIdx] == epoch {
				s0, s1 := blockWriteStart[bIdx], blockWriteEnd[bIdx]
				if s1-s0 == 1 {
					st := writePCs[s0]
					if st < uint16(pc) || (st == uint16(pc) && !before) {
						return int(ownerOfPC[st] - 1)
					}
				} else {
					stores := writePCs[s0:s1]
					i, equal := slices.BinarySearch(stores, uint16(pc))
					if equal && !before {
						i++
					}
					if i > 0 {
						return int(ownerOfPC[stores[i-1]] - 1)
					}
				}
			}
			if bIdx >= 0 {
				if blockInputEpoch[bIdx] == epoch {
					return int(blockInput[bIdx])
				}
				id := newID()
				blockInputEpoch[bIdx] = epoch
				blockInput[bIdx] = int32(id)
				pending = append(pending, bIdx)
				return id
			}
			if negBlockInput < 0 {
				negBlockInput = newID()
				pending = append(pending, -1)
			}
			return negBlockInput
		}

		for li := lStart; li < lEnd; li++ {
			pc := loadPCs[li]
			id := at(methodir.InstrID(pc), true)
			if existing := ownerOfPC[pc]; existing != 0 {
				union(int(existing-1), id)
			} else {
				ownerPCs = append(ownerPCs, pc)
				ownerOfPC[pc] = int32(id + 1)
			}
		}

		for len(pending) > 0 {
			bIdx := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			var edges []methodir.EdgeID
			var id int
			if bIdx >= 0 {
				edges = incoming[bIdx]
				id = int(blockInput[bIdx])
			} else {
				id = negBlockInput
			}
			if err := counter.Charge(uint64(1 + len(edges))); err != nil {
				return nil, nil, err
			}
			if bIdx == entryBlock {
				slotParams = append(slotParams, id)
			}
			for _, edge := range edges {
				from := at(edge.From, edge.Kind == core.EdgeException)
				union(from, id)
			}
		}

		// Promote any referenced temporary root (>= baseLen) to a compact
		// permanent ID, then reclaim temporary block-entry DSU nodes.
		newBase := baseLen
		var promoted map[int]int
		promote := func(id int) int {
			r := root(id)
			if r < baseLen {
				return r
			}
			if promoted == nil {
				promoted = make(map[int]int, 4)
			}
			if pID, ok := promoted[r]; ok {
				return pID
			}
			pID := newBase
			newBase++
			promoted[r] = pID
			return pID
		}
		for li := lStart; li < lEnd; li++ {
			pc := loadPCs[li]
			ownerOfPC[pc] = int32(promote(int(ownerOfPC[pc]-1)) + 1)
		}
		for _, id := range slotParams {
			permParams = append(permParams, promote(id))
		}
		sets = sets[:newBase]
		for pID := baseLen; pID < newBase; pID++ {
			sets[pID] = pID
		}
	}

	entry := make(map[int]bool, len(permParams))
	for _, id := range permParams {
		entry[root(id)] = true
	}
	owners := make(map[uint16]int, len(ownerPCs))
	for _, pc := range ownerPCs {
		owners[pc] = root(int(ownerOfPC[pc] - 1))
	}
	return owners, entry, nil
}
