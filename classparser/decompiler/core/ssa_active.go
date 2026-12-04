package core

import (
	"errors"
	"fmt"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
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

func (o ActiveSSAOrigin) Key() string { return fmt.Sprintf("%d:%d:%d:%d", o.Kind, o.PC, o.Slot, o.Aux) }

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

// Bind SolvedWebIdentity only for genuine coalesced SSA phi webs (len(Members) > 1)
// whose local stores and loads agree on a single JVM local slot and single VarUid.
func (d *Decompiler) bindActiveLocalWebs() {
	p := d.ActiveSSA
	if p == nil {
		return
	}
	owners := map[string]int{}
	webTypes := map[int]string{}
	candidates := map[*values.JavaRef]int{}
	record := func(ref *values.JavaRef, web, slot int) {
		if ref == nil || ref == d.mutableReceiver || ref.IsThis || ref.IsParam {
			return
		}
		w := p.Webs[web]
		typ := ""
		if ref.Type() != nil {
			if s := ref.Type().String(&class_context.ClassContext{}); s != "" && s != "Any" {
				typ = s
			}
		}
		if (len(w.Members) <= 1 && !d.placeholderWebLoads[web]) || w.PreferredSlot != slot || w.ParamSlot >= 0 || w.VariableID == nil || typ == "" {
			web = 0
		}
		if web != 0 {
			if prev, ok := webTypes[web]; ok && prev != typ {
				webTypes[web] = ""
				web = 0
			} else if !ok {
				webTypes[web] = typ
			}
		}
		if old, ok := owners[ref.VarUid]; ok && old != web {
			web = 0
		}
		owners[ref.VarUid] = web
		candidates[ref] = web
	}
	for _, op := range d.opCodes {
		if op.Instr == nil || op.IsCustom {
			continue
		}
		if web, ok := p.StoreWebByPC[op.CurrentOffset]; ok && isLocalStoreOpcode(op.Instr.OpCode) {
			for _, row := range d.opcodeIdToRef[op] {
				ref, _ := row[0].(*values.JavaRef)
				record(ref, web, GetStoreIdx(op))
			}
		}
		if web, ok := p.LoadWebByPC[op.CurrentOffset]; ok && isLocalLoadOpcode(op.Instr.OpCode) && len(op.stackProduced) == 1 {
			ref, _ := values.UnpackSoltValue(op.stackProduced[0]).(*values.JavaRef)
			record(ref, web, GetRetrieveIdx(op))
		}
	}
	for ref, web := range candidates {
		if web != 0 && owners[ref.VarUid] == web && webTypes[web] != "" && ref.SolvedWebIdentity == nil {
			ref.SolvedWebIdentity = p.Webs[web].VariableID
		}
	}
}

func loadOpcodeFallbackType(op int, p *ActiveSSAPlan, pc uint16) types.JavaType {
	switch op {
	case OP_ILOAD, OP_ILOAD_0, OP_ILOAD_1, OP_ILOAD_2, OP_ILOAD_3:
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
	plan, err := DefaultActiveSSABuilder(ShadowIRRequest{Limits: d.CodeLimits, CFG: d.semanticCFG, ClassName: ctx.ClassName, MethodName: ctx.FunctionName, Descriptor: ctx.CurrentMethodDesc, Bytecode: MethodBytecode(d), IsStatic: ctx.IsStatic, D: d})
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
