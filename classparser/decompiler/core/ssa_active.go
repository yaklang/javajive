package core

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

type SSATier int

const (
	SSATier1ExceptionFreeReducible SSATier = iota + 1
	SSATier2ReducibleWithExceptions
	SSATier3ConstructorsLambdasAnon
	SSATier4AllMethods
	DefaultSSATier = SSATier4AllMethods
)

func (d *Decompiler) effectiveSSATier() SSATier {
	if d.SSATier == 0 {
		return DefaultSSATier
	}
	return d.SSATier
}
func isAnonymousClassName(name string) bool {
	i := strings.LastIndexByte(name, '$')
	if i < 0 || i+1 == len(name) {
		return false
	}
	for _, c := range name[i+1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
func hasUninlinedJSR(cfg *SemanticCFG, w *workbudget.Budget) (bool, error) {
	if cfg == nil {
		return false, nil
	}
	if w != nil {
		if err := w.Charge(workbudget.CounterGraphScans, int64(len(cfg.Nodes))); err != nil {
			return false, err
		}
	}
	for _, n := range cfg.Nodes {
		if n != nil && n.Instr != nil {
			switch n.Instr.OpCode {
			case OP_JSR, OP_JSR_W, OP_RET:
				return true, nil
			}
		}
	}
	return false, nil
}
func (d *Decompiler) eligibleForSSA(tier SSATier) (bool, error) {
	ctx := d.FunctionContext
	if ctx == nil || d.semanticCFG == nil || tier < SSATier1ExceptionFreeReducible {
		return false, nil
	}
	jsr, err := hasUninlinedJSR(d.semanticCFG, d.Work)
	if err != nil || jsr {
		return false, err
	}
	if tier < SSATier4AllMethods && d.semanticCFG.IrreducibleError != nil {
		return false, nil
	}
	if tier < SSATier3ConstructorsLambdasAnon && (ctx.FunctionName == "<init>" || strings.HasPrefix(ctx.FunctionName, "lambda$") || len(d.LambdaCaptureOrderSlots) > 0 || d.LambdaReceiverCapture || isAnonymousClassName(ctx.ClassName)) {
		return false, nil
	}
	return tier >= SSATier2ReducibleWithExceptions || len(d.ExceptionTable) == 0, nil
}

type SSAOriginKind uint8

const (
	SSAOriginTop SSAOriginKind = iota
	SSAOriginParam
	SSAOriginInstr
	SSAOriginPhi
	SSAOriginConst
)

type ActiveSSAOrigin struct {
	Kind      SSAOriginKind
	PC        uint16
	Slot, Aux int
}

// AppendKey appends the canonical Key() representation of o into dst.
func (o ActiveSSAOrigin) AppendKey(dst []byte) []byte {
	dst = strconv.AppendUint(dst, uint64(o.Kind), 10)
	dst = append(dst, ':')
	dst = strconv.AppendUint(dst, uint64(o.PC), 10)
	dst = append(dst, ':')
	dst = strconv.AppendInt(dst, int64(o.Slot), 10)
	dst = append(dst, ':')
	dst = strconv.AppendInt(dst, int64(o.Aux), 10)
	return dst
}

func (o ActiveSSAOrigin) Key() string {
	var buf [48]byte
	return string(o.AppendKey(buf[:0]))
}

// CompareOriginKeyLex compares a and b in exact ActiveSSAOrigin.Key()
// lexicographical order without heap allocations.
func CompareOriginKeyLex(a, b ActiveSSAOrigin) int {
	if a == b {
		return 0
	}
	var ba, bb [48]byte
	return bytes.Compare(a.AppendKey(ba[:0]), b.AppendKey(bb[:0]))
}

type ActiveSSAWeb struct {
	ID, CanonicalVar                          int
	Members                                   []int
	Type, RefClass                            string
	IntDescriptor, InferredDescriptor         string
	ResolvedClass                             string
	IntersectionClasses                       []string
	AmbiguousIntersection                     bool
	SatisfiesUpperBounds, RefConflict         bool
	CaptureTokenID                            int
	CaptureUpperDescriptor                    string
	CaptureUpperSignature                     string
	CaptureLowerSignature                     string
	CaptureConflict                           bool
	MustBeNonBoolean, ProvenBoolean           bool
	LowerClasses, UpperClasses                []string
	Width, ParamSlot, PreferredSlot, UseCount int
	IsThis, Temporary, HasDominator           bool
	DominatorBlock                            uint32
	VariableID                                *utils.VariableId
}
type ActiveSSAMove struct {
	Dst, Src int
	Tmp      bool
}
type ActiveSSAEdgeKey struct {
	From, To     uint16
	Kind         EdgeKind
	CaseValue    int32
	HandlerOrder int
}
type ActiveSSARange struct {
	Start, End, Handler, CatchType uint16
	Order                          int
}
type ActiveSSASplit struct {
	ID       int
	Edge     ActiveSSAEdgeKey
	Moves    []ActiveSSAMove
	OriginPC uint16
	Coverage []ActiveSSARange
}
type ActiveSSAAssign struct {
	ActiveSSASplit
	Split bool
}
type ActiveSSASpill struct {
	Handler                        uint32
	Destination, Source, LocalSlot int
	Type                           string
}
type ActiveSSASite struct {
	PC       uint16
	Coverage []ActiveSSARange
	Spills   []ActiveSSASpill
	Moves    []ActiveSSAMove
}
type ActiveSSACatch struct {
	Handler     uint32
	Destination int
	Type        string
}
type ActiveSSAException struct {
	Sites []ActiveSSASite
	Catch []ActiveSSACatch
}

type ActiveSSAPlan struct {
	locals        map[uint16]*sourceLocal
	slotPartition *slotWeb
	boundAt       map[uint16]*values.JavaRef

	StackPhiByPC                                   map[uint16]StackPhiEvidence
	Webs                                           map[int]ActiveSSAWeb
	NonBooleanWebs, BooleanWebs                    map[int]bool
	LoadOriginByPC                                 map[uint16]ActiveSSAOrigin
	LoadWebByPC                                    map[uint16]int
	StoreWebByPC                                   map[uint16]int
	ResultWebByPC                                  map[uint16]int
	DeadLocalStorePCs, StoreFeedsPhi, LoadReadsPhi map[uint16]bool
	IsThisRead, IdentityThisStores                 map[uint16]bool
	MutableThisWeb                                 int
	ReceiverBindings                               map[uint16]bool
	NeedsReceiverLocal                             bool
	EntryMoves                                     []ActiveSSAMove
	Assigns                                        []ActiveSSAAssign
	Splits                                         []ActiveSSASplit
	Exception                                      ActiveSSAException
	SitesByPC                                      map[uint16]ActiveSSASite
	CatchByHandlerPC                               map[uint16]ActiveSSACatch
}

func (p *ActiveSSAPlan) SiteAtPC(pc uint16) (ActiveSSASite, bool) {
	if p == nil {
		return ActiveSSASite{}, false
	}
	s, ok := p.SitesByPC[pc]
	return s, ok
}

func (p *ActiveSSAPlan) CatchAtHandlerPC(pc uint16) (ActiveSSACatch, bool) {
	if p == nil {
		return ActiveSSACatch{}, false
	}
	c, ok := p.CatchByHandlerPC[pc]
	return c, ok
}

func (p *ActiveSSAPlan) IsIdentityThisStore(pc uint16) bool {
	return p != nil && p.IdentityThisStores[pc]
}

// ErrSSALoweringCoverage signals that lowering changed a throwing instruction's handler domain.
var ErrSSALoweringCoverage = errors.New("SSA lowering changed exception coverage")

var DefaultActiveSSABuilder func(ShadowIRRequest) (*ActiveSSAPlan, error)

// ReceiverEntryCopy belongs to the synthetic method entry, outside any
// backedge to the instruction at bytecode offset zero.
func (d *Decompiler) ReceiverEntryCopy() *statements.AssignStatement {
	if d.mutableReceiver == nil {
		return nil
	}
	return statements.NewAssignStatement(d.mutableReceiver, d.Params[0], true)
}

func (d *Decompiler) discardableDeadStore(v values.JavaValue) bool {
	switch r := values.UnpackSoltValue(v).(type) {
	case *values.NewExpression, *values.CustomValue:
		return false
	case *values.JavaRef:
		if _, _, ok := r.OriginalDynamicOperandWitness(r.Val); ok {
			return false
		}
		if _, _, ok := r.OriginalPendingDynamicOperand(r.Val); ok {
			return false
		}
		if _, _, ok := r.OriginalInlinedDynamicOperandWitness(r.Val); ok {
			return false
		}
	}
	access := values.InspectAccess(v)
	return access.Effects == 0 && len(access.Writes) == 0
}

func (d *Decompiler) valueMatchesHandlerCoverage(root values.JavaValue, want []int) bool {
	pending := []values.JavaValue{root}
	seen := map[values.JavaValue]bool{}
	for len(pending) > 0 && len(seen) < 512 {
		n := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		n = values.UnpackSoltValue(n)
		if n == nil || seen[n] {
			continue
		}
		seen[n] = true
		if op := d.stackValueProducers[n]; op != nil && values.InspectAccess(n).Effects != 0 &&
			!sameHandlerCoverage(d.handlersAt(op), want) {
			return false
		}
		children, ok := values.Children(n)
		if !ok {
			return false
		}
		pending = append(pending, children...)
	}
	return len(pending) == 0
}

func (d *Decompiler) dropUnusedLoad(v values.JavaValue) {
	seen := map[values.JavaValue]bool{}
	pending := []values.JavaValue{v}
	for len(pending) > 0 {
		n := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if n == nil || seen[n] {
			continue
		}
		seen[n] = true
		if view, ok := n.(*values.SlotValue); ok {
			if r, ok := view.GetValue().(*values.JavaRef); ok {
				rules := d.varUserMap.GetMust(r)
				kept := rules[:0]
				for _, rule := range rules {
					if rule.loadView != view {
						kept = append(kept, rule)
					}
				}
				d.varUserMap.Set(r, kept)
			}
		}
		children, _ := values.Children(n)
		pending = append(pending, children...)
	}
}

func loadOpcodeFallbackType(op int, p *ActiveSSAPlan, pc uint16) types.JavaType {
	switch op {
	case OP_IINC, OP_ILOAD, OP_ILOAD_0, OP_ILOAD_1, OP_ILOAD_2, OP_ILOAD_3:
		if p != nil {
			switch p.Webs[p.LoadWebByPC[pc]].IntDescriptor {
			case "Z":
				return types.NewJavaPrimer(types.JavaBoolean)
			case "B":
				return types.NewJavaPrimer(types.JavaByte)
			case "C":
				return types.NewJavaPrimer(types.JavaChar)
			case "S":
				return types.NewJavaPrimer(types.JavaShort)
			}
		}
		return types.NewJavaPrimer(types.JavaInteger)
	case OP_LLOAD, OP_LLOAD_0, OP_LLOAD_1, OP_LLOAD_2, OP_LLOAD_3:
		return types.NewJavaPrimer(types.JavaLong)
	case OP_FLOAD, OP_FLOAD_0, OP_FLOAD_1, OP_FLOAD_2, OP_FLOAD_3:
		return types.NewJavaPrimer(types.JavaFloat)
	case OP_DLOAD, OP_DLOAD_0, OP_DLOAD_1, OP_DLOAD_2, OP_DLOAD_3:
		return types.NewJavaPrimer(types.JavaDouble)
	default:
		if p != nil {
			w := p.Webs[p.LoadWebByPC[pc]]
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
		}
		return types.NewJavaClass("java.lang.Object")
	}
}

func (d *Decompiler) buildActiveSSA() error {
	d.ActiveSSA = nil
	d.mutableReceiver = nil
	d.parameterCopies = nil
	d.placeholderWebLoads = nil
	tier := d.effectiveSSATier()
	if DefaultActiveSSABuilder == nil {
		return nil
	}
	eligible, err := d.eligibleForSSA(tier)
	if err != nil || !eligible {
		return err
	}
	ctx := d.FunctionContext
	plan, err := DefaultActiveSSABuilder(ShadowIRRequest{Limits: d.CodeLimits, CFG: d.semanticCFG, ClassName: ctx.InternalClassName(), MethodName: ctx.FunctionName, Descriptor: ctx.CurrentMethodDesc, Bytecode: MethodBytecode(d), IsStatic: ctx.IsStatic, D: d})
	if err != nil {
		if workbudget.Is(err) || errors.Is(err, ErrSSALoweringCoverage) || tier >= SSATier4AllMethods {
			return err
		}
		d.tracef("active-ssa", "method uses fallback after analysis: %v", err)
		return nil
	}
	d.ActiveSSA = plan
	return nil
}

type sourceLocal struct {
	id      *utils.VariableId
	ref     *values.JavaRef
	web     ActiveSSAWeb
	entry   bool
	written bool
	stores  []*OpCode
}

// projectLocalBindings attaches a destination identity to each local access.
// A plain store preserves its operand's value number, including when copied
// to several slots. Definitions meeting at a local read have one destination.
// The immutable CFG query observes the pre-instruction state on handler edges.
func (p *ActiveSSAPlan) projectLocalBindings(g *SemanticCFG, reaching func(*OpCode, int) ([]*OpCode, bool)) error {
	if g == nil {
		return nil
	}
	nodes := g.Nodes
	index := make(map[*OpCode]int, len(nodes))
	entries := map[int]int{}
	for i, op := range nodes {
		if op == nil || op.Instr == nil {
			continue
		}
		index[op] = i
		if _, ok := p.LoadWebByPC[op.CurrentOffset]; ok {
			slot := GetRetrieveIdx(op)
			if _, ok := entries[slot]; !ok {
				entries[slot] = len(nodes) + len(entries)
			}
		}
	}
	sets := newUnionFind(len(nodes) + len(entries))
	for i, op := range nodes {
		if op == nil || op.Instr == nil {
			continue
		}
		slot := GetRetrieveIdx(op)
		if _, ok := p.LoadWebByPC[op.CurrentOffset]; !ok || slot < 0 {
			continue
		}
		defs, entry := reaching(op, slot)
		if g.Err != nil {
			return g.Err
		}
		for _, def := range defs {
			if n, known := index[def]; known && GetStoreIdx(def) == slot {
				sets.union(i, n)
			}
		}
		if entry {
			sets.union(i, entries[slot])
		}
	}
	owners := map[uint16]int{}
	for i, op := range nodes {
		if op == nil || op.Instr == nil {
			continue
		}
		acc := LocalAccessOf(op.Instr.OpCode)
		if acc.Read || acc.Write {
			owners[op.CurrentOffset] = sets.find(i)
		}
	}
	entry := map[int]bool{}
	for _, id := range entries {
		entry[sets.find(id)] = true
	}
	p.InstallLocalBindings(g, owners, entry)
	return nil
}

// InstallLocalBindings associates storage identities with solved value types.
func (p *ActiveSSAPlan) InstallLocalBindings(g *SemanticCFG, owners map[uint16]int, entry map[int]bool) {
	groups := map[int]*sourceLocal{}
	p.locals = map[uint16]*sourceLocal{}
	p.boundAt = map[uint16]*values.JavaRef{}
	p.slotPartition = &slotWeb{webOf: map[*OpCode]int{}, entryWeb: map[int]int{}}
	for _, op := range g.Nodes {
		if op == nil || op.Instr == nil {
			continue
		}
		pc := op.CurrentOffset
		store, write := p.StoreWebByPC[pc]
		load, read := p.LoadWebByPC[pc]
		if (!write || GetStoreIdx(op) < 0) && (!read || GetRetrieveIdx(op) < 0) {
			continue
		}
		group, ok := owners[pc]
		if !ok {
			continue
		}
		local := groups[group]
		if local == nil {
			local = &sourceLocal{id: utils.NewRootVariableId(), web: p.Webs[store], entry: entry[group]}
			groups[group] = local
		}
		if read && (local.web.ID == 0 || p.LoadReadsPhi[pc] || op.Instr.OpCode == OP_IINC) {
			local.web = p.Webs[load]
		}
		if write {
			local.stores = append(local.stores, op)
		}
		p.locals[pc] = local
		p.slotPartition.webOf[op] = group
		if local.entry {
			slot := GetStoreIdx(op)
			if read {
				slot = GetRetrieveIdx(op)
			}
			p.slotPartition.entryWeb[slot] = group
		}
	}
}

func (d *Decompiler) dispatchLocalMove(op *OpCode) bool {
	in := d.StructuringInput()
	return op != nil && d.ActiveSSA != nil && in != nil && in.PerSite && in.MoveWebs[d.ActiveSSA.StoreWebByPC[op.CurrentOffset]]
}

func (d *Decompiler) sourceLocalRef(sim StackSimulation, op *OpCode, slot int, rhs values.JavaValue, write bool) (*values.JavaRef, bool) {
	if d.localBindings == nil {
		return nil, false
	}
	local := d.localBindings.locals[op.CurrentOffset]
	if local == nil {
		return nil, false
	}
	if slot == 0 && d.ActiveSSA != nil && !d.FunctionContext.IsStatic {
		switch {
		case d.ActiveSSA.IsThisRead[op.CurrentOffset] || d.ActiveSSA.IsIdentityThisStore(op.CurrentOffset):
			ref := d.Params[0].(*values.JavaRef)
			d.localBindings.boundAt[op.CurrentOffset] = ref
			return ref, false
		case local.entry && d.mutableReceiver != nil && d.ActiveSSA.ReceiverBindings[op.CurrentOffset]:
			local.ref = d.mutableReceiver
			return local.ref, false
		}
	}
	if local.ref == nil && local.entry {
		for _, v := range d.Params {
			param := v.(*values.JavaRef)
			if n, ok := param.OriginalParameterSlot(); ok && n == slot {
				local.ref = d.sourceParameterBinding(sim, local, param)
				break
			}
		}
	}
	fresh := write && !local.written && (local.ref == nil || !local.ref.IsParam)
	if local.ref == nil {
		fallback := slotDeclType(rhs)
		if fallback == nil {
			fallback = loadOpcodeFallbackType(op.Instr.OpCode, d.ActiveSSA, op.CurrentOffset)
		}
		typ := localDeclarationType(local.web, fallback)
		if write && !local.entry && len(local.stores) == 1 {
			if cv, ok := values.UnpackSoltValue(rhs).(*values.CustomValue); ok && cv != nil && cv.Flag == "exception" && cv.Type() != nil {
				typ = cv.Type()
			}
		}
		if rhs == nil {
			rhs = values.NewJavaLiteral(nil, typ)
		}
		local.ref = local.newRef(sim, rhs, typ)
	}
	if in := d.StructuringInput(); in != nil && in.PerSite && d.ActiveSSA != nil {
		web := d.ActiveSSA.LoadWebByPC[op.CurrentOffset]
		if write {
			web = d.ActiveSSA.StoreWebByPC[op.CurrentOffset]
		}
		if in.MoveWebs[web] {
			d.perSiteWebRef(sim, web, local.ref.Type())
			d.disFoldRef = append(d.disFoldRef, local.ref)
		}
	}
	if write {
		if cv, ok := values.UnpackSoltValue(rhs).(*values.CustomValue); ok && cv != nil && cv.Flag == "exception" && len(local.stores) > 1 {
			fresh = false
		}
		local.written = true
	}
	return local.ref, fresh
}

// ParameterEntryCopies seeds writable webs whose solved declaration is wider
// than the method signature. Copies execute once, outside bytecode backedges.
func (d *Decompiler) ParameterEntryCopies() []statements.Statement {
	return d.parameterCopies
}

func (d *Decompiler) sourceParameterBinding(sim StackSimulation, local *sourceLocal, param *values.JavaRef) *values.JavaRef {
	if len(local.stores) == 0 {
		return param
	}
	typ := localDeclarationType(local.web, param.Type())
	_, parameterized := types.AsParameterizedType(param.Type())
	if !parameterized && !needsParameterCopy(param.Type(), typ, d) {
		return param
	}
	ref := local.newRef(sim, param, typ)
	local.written = true
	var seed values.JavaValue = param
	if isExactPrimer(param.Type(), types.JavaBoolean) && isExactPrimer(typ, types.JavaInteger) {
		seed = values.NewTernaryExpression(param, values.NewJavaLiteral(1, typ), values.NewJavaLiteral(0, typ))
	}
	d.parameterCopies = append(d.parameterCopies, statements.NewAssignStatementPreserveSourceType(ref, seed, true))
	d.disFoldRef = append(d.disFoldRef, ref)
	return ref
}

func (local *sourceLocal) newRef(sim StackSimulation, rhs values.JavaValue, typ types.JavaType) *values.JavaRef {
	ref := sim.NewVar(rhs)
	local.id.SetName(ref.Id.String())
	ref.Id, ref.SolvedWebIdentity = local.id, local.id
	ref.ResetVarType(typ.Copy())
	ref.WebDeclType = typ.Copy()
	return ref
}

func needsParameterCopy(formal, solved types.JavaType, d *Decompiler) bool {
	if formal == nil || solved == nil || reflect.DeepEqual(formal.RawType(), solved.RawType()) {
		return false
	}
	if isLocalPrimitiveType(formal) {
		return isExactPrimer(solved, types.JavaInteger) && !isExactPrimer(formal, types.JavaInteger)
	}
	from := values.ReferenceTypeDescriptor(formal, d.FunctionContext)
	to := values.ReferenceTypeDescriptor(solved, d.FunctionContext)
	if from == "" || to == "" || from == to {
		return false
	}
	return values.ReferenceTypeDescriptor(joinWebTypes(formal, solved, d.FunctionContext.SiblingSuperTypes), d.FunctionContext) == to
}

func localDeclarationType(w ActiveSSAWeb, fallback types.JavaType) types.JavaType {
	if w.Type == "int" {
		if w.MustBeNonBoolean && (w.IntDescriptor == "Z" || w.IntDescriptor == "") {
			w.IntDescriptor = "I"
		} else if w.IntDescriptor == "" && w.ProvenBoolean {
			w.IntDescriptor = "Z"
		}
	}
	if w.RefClass == "" && !w.RefConflict {
		w.RefClass = w.ResolvedClass
	}
	return perSiteWebJavaType(w, fallback)
}

// JVM descriptors erase type arguments. Keep a source signature when all
// concrete definitions admit it; conflicting arguments join at their erasure.
func (d *Decompiler) finishSourceLocalTypes() error {
	uses := d.referenceUseConstraints()
	d.constrainPolyEvaluationSnapshots(uses)
	var locals []*sourceLocal
	seen := map[*sourceLocal]bool{}
	for _, op := range d.opCodes {
		local := d.localBindings.locals[op.CurrentOffset]
		if local == nil || seen[local] || local.ref == nil {
			continue
		}
		seen[local] = true
		if isLocalPrimitiveType(local.ref.Type()) {
			if !local.ref.IsParam && local.web.IntDescriptor != "" {
				t := localDeclarationType(local.web, local.ref.Type())
				local.ref.ResetVarType(t.Copy())
				local.ref.WebDeclType = t.Copy()
			}
			continue
		}
		locals = append(locals, local)
	}
	converged := false
	for round := 0; round <= len(locals)+len(d.evaluationSnapshots); round++ {
		if err := d.Work.Charge(workbudget.CounterAnalysisUpdates, int64(len(locals))); err != nil {
			return err
		}
		changed := false
		for _, local := range locals {
			ref := local.ref
			var joined types.JavaType
			if local.entry && ref.SolvedWebIdentity == local.id && ref.Val != nil {
				joined = ref.Val.Type()
			}
			self := map[*values.JavaRef]bool{ref: true}
			for _, store := range local.stores {
				if len(store.stackConsumed) != 1 {
					continue
				}
				for _, t := range d.webStoreDefinitionTypes(store.stackConsumed[0], self) {
					if t == nil {
						continue
					}
					if joined == nil {
						joined = t
					} else {
						joined = joinWebTypes(joined, t, d.FunctionContext.SiblingSuperTypes)
					}
				}
			}
			target := d.polyFunctionalUseTarget(local.stores, uses)
			if target != nil && webHasOnlyPolyFunctionalDefinitions(local.stores) {
				if ref.IsParam {
					target = ref.Type()
				}
				for _, store := range local.stores {
					if len(store.stackConsumed) == 1 {
						applyPolyFunctionalTargetWithCtx(d.FunctionContext, store.stackConsumed[0], target, map[*values.JavaRef]bool{})
					}
				}
				joined = target
			}
			if joined != nil && !ref.IsParam {
				if !local.entry && len(local.stores) == 1 && len(local.stores[0].stackConsumed) == 1 {
					if cv, ok := values.UnpackSoltValue(local.stores[0].stackConsumed[0]).(*values.CustomValue); ok && cv != nil && cv.Flag == "exception" && cv.Type() != nil {
						if !reflect.DeepEqual(ref.Type(), cv.Type()) {
							changed = true
							ref.ResetVarType(cv.Type().Copy())
							ref.WebDeclType = cv.Type().Copy()
						}
						continue
					}
				}
				joined = d.constrainWebDeclaration(joined, local.stores, uses)
				solved := local.web.InferredDescriptor
				actual := values.ReferenceTypeDescriptor(joined, d.FunctionContext)
				preferJoined := solved == "" || solved == actual || solved == "Ljava/lang/Object;" || solved == "Ljava/lang/Throwable;" || actual == "" || target != nil || local.web.RefConflict || !local.web.SatisfiesUpperBounds && len(local.web.UpperClasses) > 0
				if !preferJoined {
					solvedType, err := types.ParseDescriptor(solved)
					preferJoined = err == nil && values.ReferenceTypeDescriptor(joinWebTypes(solvedType, joined, d.FunctionContext.SiblingSuperTypes), d.FunctionContext) != solved
					if preferJoined && local.web.SatisfiesUpperBounds && len(local.web.UpperClasses) > 0 {
						if actualName, ok := types.RawClassFQN(joined); ok {
							for _, upper := range local.web.UpperClasses {
								upperDot := strings.ReplaceAll(upper, "/", ".")
								if upperDot != "java.lang.Object" && !types.IsReferenceSubtypeBridged(actualName, upperDot, d.FunctionContext.SiblingSuperTypes) {
									preferJoined = false
									break
								}
							}
						}
					}
				}
				if preferJoined && !reflect.DeepEqual(ref.Type().RawType(), joined.RawType()) {
					changed = true
					ref.ResetVarType(joined.Copy())
					ref.WebDeclType = joined.Copy()
				}
			}
		}
		if d.refreshReferenceOperandSnapshotTypes() {
			changed = true
		}
		if !changed {
			converged = true
			break
		}
	}
	if !converged {
		return fmt.Errorf("local generic type fixed point did not converge")
	}
	return nil
}

func isLocalPrimitiveType(t types.JavaType) bool {
	if t == nil {
		return false
	}
	p, ok := t.RawType().(*types.JavaPrimer)
	return ok && p.Name != types.JavaString
}

// LocalBindingAt returns the emitted destination local, including definitions
// subsequently folded into expressions.
func (p *ActiveSSAPlan) LocalBindingAt(pc uint16) *values.JavaRef {
	if p == nil || p.locals[pc] == nil {
		return nil
	}
	if r := p.boundAt[pc]; r != nil {
		return r
	}
	return p.locals[pc].ref
}

func (d *Decompiler) prepareLocalBindings() error {
	d.localBindings = d.ActiveSSA
	if d.semanticCFG == nil || d.localBindings != nil && d.localBindings.locals != nil {
		return nil
	}
	if d.localBindings != nil {
		return d.localBindings.projectLocalBindings(d.semanticCFG, d.reachingStores)
	}
	p, err := d.untypedLocalPlan(d.semanticCFG)
	d.localBindings = p
	return err
}

// Lower tiers can omit the value solution. Their destination identities still
// come from the same original graph before simulation.
func (d *Decompiler) untypedLocalPlan(g *SemanticCFG) (*ActiveSSAPlan, error) {
	p := &ActiveSSAPlan{Webs: map[int]ActiveSSAWeb{}, LoadWebByPC: map[uint16]int{}, StoreWebByPC: map[uint16]int{}}
	for _, op := range g.Nodes {
		if op == nil || op.Instr == nil {
			continue
		}
		acc := LocalAccessOf(op.Instr.OpCode)
		if acc.Read {
			p.LoadWebByPC[op.CurrentOffset] = 0
		}
		if acc.Write {
			p.StoreWebByPC[op.CurrentOffset] = 0
		}
	}
	return p, p.projectLocalBindings(g, d.reachingStores)
}
