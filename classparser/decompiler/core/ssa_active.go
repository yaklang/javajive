package core

import (
	"errors"
	"fmt"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/internal/workbudget"
)

type SSATier int

const (
	SSATier1ExceptionFreeReducible SSATier = iota + 1
	SSATier2ReducibleWithExceptions
	SSATier3ConstructorsLambdasAnon
	SSATier4AllMethods
	DefaultSSATier = SSATier3ConstructorsLambdasAnon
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
func (d *Decompiler) eligibleForSSA(tier SSATier) bool {
	ctx := d.FunctionContext
	if ctx == nil || d.semanticCFG == nil || tier < SSATier1ExceptionFreeReducible {
		return false
	}
	if tier < SSATier4AllMethods && d.semanticCFG.IrreducibleError != nil {
		return false
	}
	if tier < SSATier3ConstructorsLambdasAnon && (ctx.FunctionName == "<init>" || strings.HasPrefix(ctx.FunctionName, "lambda$") || len(d.LambdaCaptureOrderSlots) > 0 || d.LambdaReceiverCapture || isAnonymousClassName(ctx.ClassName)) {
		return false
	}
	return tier >= SSATier2ReducibleWithExceptions || len(d.ExceptionTable) == 0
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
	Type                                      string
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
	LoadOriginByPC                                 map[uint16]ActiveSSAOrigin
	LoadWebByPC                                    map[uint16]int
	StoreWebByPC                                   map[uint16]int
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
		if len(w.Members) <= 1 || w.PreferredSlot != slot || w.ParamSlot >= 0 || w.VariableID == nil || typ == "" {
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

func (d *Decompiler) buildActiveSSA() error {
	d.ActiveSSA = nil
	d.mutableReceiver = nil
	tier := d.effectiveSSATier()
	if DefaultActiveSSABuilder == nil || !d.eligibleForSSA(tier) {
		return nil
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
