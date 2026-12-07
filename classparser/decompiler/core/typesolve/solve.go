// Package typesolve infers source types for coalesced SSA variables.
package typesolve

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"slices"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssalower"
)

// IntKind refines the verifier's single integer category.
type IntKind uint8

const (
	IntUnknown IntKind = iota
	IntBoolean
	IntByte
	IntChar
	IntShort
	IntInt
	IntConflictNumeric // numeric bounds have no common source type
)

// WebType records a web's inferred descriptor and its reference constraints.
// Class bounds use internal names for objects and descriptors for arrays.
type WebType struct {
	Web                   ssalower.WebID
	Int                   IntKind
	MustBeNonBoolean      bool
	Descriptor            string
	LowerClasses          []string
	UpperClasses          []string
	ResolvedClass         string
	IntersectionClasses   []string
	AmbiguousIntersection bool
	// SatisfiesUpperBounds reports proof for the emitted declaration.
	// RefConflict reports a proved violation. Missing hierarchy evidence can
	// leave both flags false.
	SatisfiesUpperBounds bool
	RefConflict          bool
	// CaptureTokenID is nonzero when all non-null producers share one token.
	CaptureTokenID int
	// When supplied, the signature describes the capture's declaration
	// bound. Descriptor can select another conjunct required at this use.
	CaptureUpperDescriptor string
	CaptureUpperSignature  string
	CaptureLowerSignature  string
	CaptureConflict        bool
}

type Solution struct {
	Webs map[ssalower.WebID]WebType
}

func (s *Solution) IsNonBooleanInt(web ssalower.WebID) bool {
	return s != nil && s.Webs[web].MustBeNonBoolean
}

func (s *Solution) IsProvenBoolean(web ssalower.WebID) bool {
	return s != nil && s.Webs[web].Int == IntBoolean && !s.Webs[web].MustBeNonBoolean
}

type direction uint8

const (
	lower  direction = iota // definition flows to copy destinations
	upper                   // use flows to copy sources
	family                  // boolean or numeric, shared by copies and bitwise operands
)

type bound struct {
	direction direction
	integer   IntKind
	class     string
	token     int  // lower producer identity or upper sink requirement
	ordinary  bool // a non-captured, non-null reference producer
	null      bool
	excluded  numericSet // narrow types unable to represent a constant definition
}

type variable struct {
	typ           frametransfer.Type
	result        WebType
	smallSeen     [2]bound
	smallSeenN    uint8
	seen          map[bound]struct{}
	neighbors     [3][]*variable
	bitwiseResult bool
	excluded      numericSet
	tokens, sinks []int
}

func (v *variable) hasSeen(b bound) bool {
	if v.seen != nil {
		_, ok := v.seen[b]
		return ok
	}
	for i := uint8(0); i < v.smallSeenN; i++ {
		if v.smallSeen[i] == b {
			return true
		}
	}
	return false
}

func (v *variable) markSeen(b bound) bool {
	if v.seen != nil {
		if _, ok := v.seen[b]; ok {
			return false
		}
		v.seen[b] = struct{}{}
		return true
	}
	for i := uint8(0); i < v.smallSeenN; i++ {
		if v.smallSeen[i] == b {
			return false
		}
	}
	if int(v.smallSeenN) < len(v.smallSeen) {
		v.smallSeen[v.smallSeenN] = b
		v.smallSeenN++
		return true
	}
	v.seen = make(map[bound]struct{}, len(v.smallSeen)*2)
	for i := uint8(0); i < v.smallSeenN; i++ {
		v.seen[v.smallSeen[i]] = struct{}{}
	}
	v.seen[b] = struct{}{}
	return true
}

type pending struct {
	v *variable
	b bound
}

type solver struct {
	co            *ssalower.CoalescedPlan
	counter       ssabuild.WorkCounter
	vars          map[ssalower.WebID]*variable
	queue         []pending
	opts          Options
	hierarchy     map[string]hierarchyNode
	closures      map[string]closure
	captures      map[int]*captureBounds
	caughtClasses map[string]bool
}

// As in coalescing, only checked analysis errors unwind the transaction.
type failure struct{ err error }

func check(err error) {
	if err != nil {
		panic(failure{err})
	}
}

func invalid(message string) {
	check(fmt.Errorf("invalid_input: typesolve: %s", message))
}

func (s *solver) work(n int) {
	if s.counter != nil && n > 0 {
		check(s.counter.Charge(uint64(n)))
	}
}

func Solve(co *ssalower.CoalescedPlan) (*Solution, error) {
	return SolveWithWorkCounter(co, nil)
}

func SolveWithWorkCounter(co *ssalower.CoalescedPlan, counter ssabuild.WorkCounter) (*Solution, error) {
	return SolveWithOptions(co, Options{Counter: counter})
}

// SolveWithOptions solves a coalesced method. A work-limit or input error
// returns no partial solution.
func SolveWithOptions(co *ssalower.CoalescedPlan, opts Options) (solution *Solution, err error) {
	defer func() {
		if r := recover(); r != nil {
			if f, ok := r.(failure); ok {
				solution, err = nil, f.err
				return
			}
			panic(r)
		}
	}()
	if co == nil || co.Lowered == nil || co.Lowered.IR == nil || co.Lowered.SSA == nil ||
		co.Lowered.Values == nil || co.Lowered.SSA.IR != co.Lowered.IR {
		invalid("missing or mismatched lowering input")
	}
	s := solver{
		co:      co,
		counter: opts.Counter,
		opts:    opts,
		queue:   make([]pending, 0, len(co.Webs)*2+8),
	}
	s.work(len(co.Webs))
	s.vars = make(map[ssalower.WebID]*variable, len(co.Webs))
	varSlab := make([]variable, len(co.Webs))
	for i := range co.Webs {
		web := &co.Webs[i]
		if web.ID == 0 || s.vars[web.ID] != nil {
			invalid("invalid web identity")
		}
		v := &varSlab[i]
		v.typ = web.Type
		v.result = WebType{Web: web.ID}
		s.vars[web.ID] = v
		s.work(len(web.Members))
		for _, id := range web.Members {
			info, ok := co.Lowered.Values.Info[id]
			if !ok || co.WebOf[id] != web.ID {
				invalid("missing web member")
			}
			// A verifier join at a phi is an approximation of its inputs.
			// Seed actual definitions so that the join cannot hide their classes.
			if info.Origin.Kind == ssabuild.OriginTop || info.Origin.Kind == ssabuild.OriginPhi ||
				info.Origin.Kind == ssabuild.OriginInstr && info.Origin.Slot == -1 {
				continue
			}
			if info.Origin.Kind == ssabuild.OriginInstr && info.Origin.Slot >= 0 && s.producer(info.Origin.PC) != 0 {
				continue // the source capture refines this definition's verifier erasure
			}
			if s.trackCapture() {
				switch info.Type.Kind {
				case frametransfer.Ref, frametransfer.UninitNew, frametransfer.UninitThis:
					s.add(v, bound{ordinary: true})
				case frametransfer.Null:
					s.add(v, bound{null: true})
				}
			}
			if info.Type.Kind == frametransfer.Ref && info.Type.Class != "" {
				s.add(v, bound{direction: lower, class: info.Type.Class})
			}
		}
	}
	if len(co.Exception.Catch) > 0 {
		caught := co.Lowered.IR.CaughtClasses()
		s.caughtClasses = make(map[string]bool, len(caught))
		entries := make(map[methodir.BlockID]uint16, len(co.Exception.Catch))
		for _, b := range co.Lowered.SSA.Blocks {
			if _, handler := caught[b.First]; handler {
				entries[b.ID] = b.First
			}
		}
		for _, binding := range co.Exception.Catch {
			v := s.vars[ssalower.WebID(binding.Destination)]
			names := caught[entries[binding.Handler]]
			if len(names) == 0 {
				names = []string{binding.Type.Class}
			}
			s.work(len(names))
			for _, class := range names {
				s.add(v, bound{direction: lower, class: class})
				s.caughtClasses[class] = true
			}
			if s.trackCapture() {
				s.add(v, bound{ordinary: true})
			}
		}
	}
	ret := s.parameters()
	s.work(len(co.Lowered.SSA.Instructions))
	for _, rec := range co.Lowered.SSA.Instructions {
		ins, ok := co.Lowered.IR.InstrByID(methodir.InstrID(rec.PC))
		if !ok {
			invalid("missing instruction")
		}
		s.instruction(ins, rec, ret)
	}
	s.moves(co.EntryMoves)
	s.work(len(co.Assigns))
	for _, edge := range co.Assigns {
		s.moves(edge.Moves)
	}
	s.work(len(co.Splits))
	for _, split := range co.Splits {
		s.moves(split.Moves)
	}
	s.work(len(co.Exception.Sites))
	for _, site := range co.Exception.Sites {
		s.moves(site.Moves)
	}
	s.propagate()
	s.work(len(co.Webs))
	out := &Solution{Webs: make(map[ssalower.WebID]WebType, len(co.Webs))}
	for _, w := range co.Webs {
		out.Webs[w.ID] = s.finish(s.vars[w.ID])
	}
	return out, nil
}

func (s *solver) origin(o ssabuild.Origin) *variable {
	id, err := s.co.Lowered.Values.Origin(o)
	check(err)
	v := s.vars[s.co.WebOf[id]]
	if v == nil {
		invalid("origin without web")
	}
	return v
}

func (s *solver) method(desc string) ([]string, string) {
	s.work(len(desc))
	args, ret, err := callbinding.Descriptor(desc)
	check(err)
	return args, ret
}

func (s *solver) parameters() string {
	ir := s.co.Lowered.IR
	args, ret := s.method(ir.Descriptor)
	if len(s.co.Lowered.SSA.Blocks) == 0 {
		return ret
	}
	slot := 0
	if !ir.IsStatic {
		slot++
	}
	s.work(len(args))
	for _, desc := range args {
		v := s.origin(ssabuild.Origin{Kind: ssabuild.OriginParam, Slot: slot})
		s.descriptor(v, lower, desc)
		slot++
		if desc == "J" || desc == "D" {
			slot++
		}
	}
	return ret
}

func (s *solver) add(v *variable, b bound) {
	if !v.markSeen(b) {
		return
	}
	v.excluded |= b.excluded
	if b.token != 0 {
		if b.direction == lower {
			v.tokens = append(v.tokens, b.token)
		} else {
			v.sinks = append(v.sinks, b.token)
		}
	}
	if b.class != "" {
		if b.class[0] == '[' {
			s.work(len(b.class))
			if arrayRank(b.class) > 255 {
				invalid("array dimension limit")
			}
		}
		if b.direction == lower {
			v.result.LowerClasses = append(v.result.LowerClasses, b.class)
		} else {
			v.result.UpperClasses = append(v.result.UpperClasses, b.class)
		}
	}
	s.queue = append(s.queue, pending{v, b})
}

func (s *solver) integer(v *variable, dir direction, k IntKind) {
	if v.typ.Kind != frametransfer.Int {
		return
	}
	s.add(v, bound{direction: dir, integer: k})
}

// An int constant can narrow in an assignment context when its value fits.
// Only the excluded types travel through copies, so the number of distinct
// bounds stays finite independently of the number of literal values.
func (s *solver) constant(v *variable, n int32) {
	if n == 0 || n == 1 {
		return
	}
	s.integer(v, family, IntConflictNumeric)
	var excluded numericSet
	if n < -128 || n > 127 {
		excluded |= byteType
	}
	if n < 0 || n > 65535 {
		excluded |= charType
	}
	if n < -32768 || n > 32767 {
		excluded |= shortType
	}
	if excluded != 0 {
		s.add(v, bound{direction: lower, excluded: excluded})
	}
}

func (s *solver) descriptor(v *variable, dir direction, desc string) {
	switch desc {
	case "Z":
		s.integer(v, dir, IntBoolean)
	case "B":
		s.integer(v, dir, IntByte)
	case "C":
		s.integer(v, dir, IntChar)
	case "S":
		s.integer(v, dir, IntShort)
	case "I":
		s.integer(v, dir, IntInt)
	default:
		if callbinding.Reference(desc) {
			s.add(v, bound{direction: dir, class: callbinding.Name(desc)})
		}
	}
}

func linkFamily(a, b *variable) {
	if a != b && a.typ.Kind == frametransfer.Int && b.typ.Kind == frametransfer.Int {
		a.neighbors[family] = append(a.neighbors[family], b)
		b.neighbors[family] = append(b.neighbors[family], a)
	}
}

func (s *solver) moves(moves []ssalower.Move) {
	s.work(len(moves))
	for _, mv := range moves {
		src, dst := s.vars[ssalower.WebID(mv.Src)], s.vars[ssalower.WebID(mv.Dst)]
		if src == nil || dst == nil {
			invalid("move without web")
		}
		if src != dst {
			src.neighbors[lower] = append(src.neighbors[lower], dst)
			dst.neighbors[upper] = append(dst.neighbors[upper], src)
			linkFamily(src, dst)
		}
	}
}

func (s *solver) propagate() {
	// Each distinct fact traverses its outgoing edges once, including cycles.
	for len(s.queue) > 0 {
		s.work(1)
		p := s.queue[0]
		s.queue = s.queue[1:]
		b := p.b
		if b.integer != IntUnknown && b.direction != family {
			k := IntConflictNumeric
			if b.integer == IntBoolean {
				k = IntBoolean
			}
			s.integer(p.v, family, k)
		}
		if b.direction == family && b.integer == IntConflictNumeric && p.v.bitwiseResult {
			s.integer(p.v, lower, IntInt)
		}
		neighbors := p.v.neighbors[b.direction]
		s.work(len(neighbors))
		for _, v := range neighbors {
			s.add(v, b)
		}
	}
}

func (s *solver) instruction(ins methodir.Instr, rec ssabuild.InstructionValues, ret string) {
	use := func(i int) *variable {
		if i < 0 || i >= len(rec.Uses) {
			invalid("missing instruction operand")
		}
		return s.origin(rec.Uses[i])
	}
	result := func() *variable {
		if len(rec.Results) != 1 {
			invalid("missing instruction result")
		}
		return s.origin(rec.Results[0])
	}
	numeric := func(origins []ssabuild.Origin, dir direction, k IntKind) {
		s.work(len(origins))
		for _, o := range origins {
			s.integer(s.origin(o), dir, k)
		}
	}
	op := ins.Opcode
	captured := s.genericSite(rec)
	if ins.Class != "" {
		switch {
		case op == core.OP_GETFIELD, op == core.OP_PUTFIELD, op == core.OP_INVOKEVIRTUAL,
			op == core.OP_INVOKEINTERFACE, op == core.OP_INVOKESPECIAL && ins.Member != "<init>":
			s.add(use(0), bound{direction: upper, class: ins.Class})
		case op == core.OP_CHECKCAST:
			if !captured {
				s.add(result(), bound{direction: lower, class: ins.Class})
			}
		case op == core.OP_NEW && !captured:
			s.add(result(), bound{direction: lower, class: ins.Class})
		}
	}
	switch {
	case op >= core.OP_IALOAD && op <= core.OP_SALOAD, op >= core.OP_IASTORE && op <= core.OP_SASTORE:
		s.integer(use(1), lower, IntInt)
		switch op {
		case core.OP_IALOAD:
			s.integer(result(), lower, IntInt)
		case core.OP_CALOAD:
			s.integer(result(), lower, IntChar)
		case core.OP_SALOAD:
			s.integer(result(), lower, IntShort)
		case core.OP_IASTORE:
			s.integer(use(2), upper, IntInt)
		case core.OP_CASTORE:
			s.integer(use(2), upper, IntChar)
		case core.OP_SASTORE:
			s.integer(use(2), upper, IntShort)
		case core.OP_BALOAD, core.OP_BASTORE:
			// All operands of these two instructions occupy one stack slot.
			class := use(0).typ.Class
			if i := len(rec.Before.Stack) - len(rec.Uses); i >= 0 {
				class = rec.Before.Stack[i].Class
			}
			if op == core.OP_BASTORE {
				switch class {
				case "[B":
					s.integer(use(2), upper, IntByte)
				case "[Z":
					s.integer(use(2), upper, IntBoolean)
				}
			} else if class == "[B" || class == "[Z" {
				s.descriptor(result(), lower, class[1:])
			}
		}
	case op >= core.OP_INVOKEVIRTUAL && op <= core.OP_INVOKEDYNAMIC:
		args, returned := s.method(ins.Desc)
		offset := 1
		if op == core.OP_INVOKESTATIC || op == core.OP_INVOKEDYNAMIC {
			offset = 0
		}
		if len(rec.Uses) != offset+len(args) {
			invalid("invocation argument count")
		}
		s.work(len(args))
		for i, desc := range args {
			s.descriptor(use(i+offset), upper, desc)
		}
		if returned != "V" && !captured {
			s.descriptor(result(), lower, returned)
		}
	case op == core.OP_I2B:
		s.integer(use(0), lower, IntInt)
		s.integer(result(), lower, IntByte)
	case op == core.OP_I2C:
		s.integer(use(0), lower, IntInt)
		s.integer(result(), lower, IntChar)
	case op == core.OP_I2S:
		s.integer(use(0), lower, IntInt)
		s.integer(result(), lower, IntShort)
	case op == core.OP_IINC, op >= core.OP_IADD && op <= core.OP_DREM, op == core.OP_INEG,
		op >= core.OP_ISHL && op <= core.OP_LUSHR, op >= core.OP_I2L && op <= core.OP_I2D,
		op == core.OP_TABLESWITCH, op == core.OP_LOOKUPSWITCH,
		op >= core.OP_IFLT && op <= core.OP_IFLE, op >= core.OP_IF_ICMPLT && op <= core.OP_IF_ICMPLE,
		op == core.OP_NEWARRAY, op == core.OP_ANEWARRAY, op == core.OP_MULTIANEWARRAY:
		// Promotion constrains the operation, not the declaration of an
		// operand that already has a narrower numeric type.
		numeric(rec.Uses, family, IntConflictNumeric)
		numeric(rec.Results, lower, IntInt)
	case op == core.OP_IAND, op == core.OP_IOR, op == core.OP_IXOR:
		v := result()
		v.bitwiseResult = true
		linkFamily(v, use(0))
		linkFamily(v, use(1))
	case op == core.OP_IF_ICMPEQ, op == core.OP_IF_ICMPNE:
		linkFamily(use(0), use(1))
	case op == core.OP_IRETURN, op == core.OP_ARETURN:
		s.descriptor(use(0), upper, ret)
	case op == core.OP_GETFIELD, op == core.OP_GETSTATIC:
		if !captured {
			s.descriptor(result(), lower, ins.Desc)
		}
	case op == core.OP_PUTFIELD, op == core.OP_PUTSTATIC:
		s.descriptor(use(len(rec.Uses)-1), upper, ins.Desc)
	case op == core.OP_ATHROW:
		s.add(use(0), bound{direction: upper, class: "java/lang/Throwable"})
	case op == core.OP_ARRAYLENGTH, op >= core.OP_LCMP && op <= core.OP_DCMPG:
		s.integer(result(), lower, IntInt)
	case op == core.OP_INSTANCEOF:
		s.integer(result(), lower, IntBoolean)
	case op == core.OP_ICONST_M1, op >= core.OP_ICONST_2 && op <= core.OP_ICONST_5:
		s.constant(result(), int32(op-core.OP_ICONST_0))
	case op == core.OP_BIPUSH, op == core.OP_SIPUSH:
		var n int32
		switch {
		case op == core.OP_BIPUSH && len(ins.Data) == 1:
			n = int32(int8(ins.Data[0]))
		case op == core.OP_SIPUSH && len(ins.Data) == 2:
			n = int32(int16(binary.BigEndian.Uint16(ins.Data)))
		default:
			invalid("missing immediate")
		}
		s.constant(result(), n)
	case op == core.OP_LDC, op == core.OP_LDC_W:
		if ins.Const.Kind == methodir.ConstInt {
			s.constant(result(), ins.Const.Int)
		}
	}
}

type numericSet uint8

const (
	byteType numericSet = 1 << iota
	charType
	shortType
	intType
	allNumeric = byteType | charType | shortType | intType
)

// Widening admits byte -> short -> int and char -> int. Choose the least
// common supertype of definitions, or the tightest available use bound when
// there is no numeric definition. Boolean evidence yields to numeric evidence.
func (s *solver) intKind(v *variable) IntKind {
	// An int definition keeps its full range. A narrower consumer must
	// perform the conversion at the store or invocation.
	if v.hasSeen(bound{direction: lower, integer: IntInt}) {
		return IntInt
	}
	if !v.hasSeen(bound{direction: family, integer: IntConflictNumeric}) {
		if v.hasSeen(bound{direction: family, integer: IntBoolean}) {
			return IntBoolean
		}
		return IntUnknown
	}
	possible := allNumeric &^ v.excluded
	hasLower := false
	lattice := [...]struct {
		kind               IntKind
		self, supers, subs numericSet
	}{
		{IntByte, byteType, byteType | shortType | intType, byteType},
		{IntChar, charType, charType | intType, charType},
		{IntShort, shortType, shortType | intType, byteType | shortType},
		{IntInt, intType, intType, allNumeric},
	}
	s.work(len(lattice))
	for _, t := range lattice {
		if v.hasSeen(bound{direction: lower, integer: t.kind}) {
			possible &= t.supers
			hasLower = true
		}
		if v.hasSeen(bound{direction: upper, integer: t.kind}) {
			possible &= t.subs
		}
	}
	s.work(len(lattice))
	best := IntConflictNumeric
	for _, t := range lattice {
		if possible&t.self != 0 {
			best = t.kind
			if hasLower {
				break
			}
		}
	}
	return best
}

func (s *solver) sortClasses(names []string) {
	s.sortWork(len(names))
	slices.Sort(names)
}

func (s *solver) sortWork(n int) {
	// Precharge a size-based estimate independent of the incoming order.
	s.work(n)
	if s.counter != nil && n > 1 {
		check(s.counter.Charge(uint64(n) * uint64(bits.Len(uint(n-1)))))
	}
}

func (s *solver) finish(v *variable) WebType {
	t := v.result
	s.sortClasses(t.LowerClasses)
	s.sortClasses(t.UpperClasses)
	switch v.typ.Kind {
	case frametransfer.Int:
		t.Int = s.intKind(v)
		t.MustBeNonBoolean = t.Int >= IntByte
		t.Descriptor = [...]string{"", "Z", "B", "C", "S", "I", "I"}[t.Int]
	case frametransfer.Long:
		t.Descriptor = "J"
	case frametransfer.Float:
		t.Descriptor = "F"
	case frametransfer.Double:
		t.Descriptor = "D"
	case frametransfer.Ref, frametransfer.Null:
		s.finishReference(v, &t)
	}
	return t
}
