package frametransfer

import (
	"fmt"
	"math"
	"strings"
)

type Kind uint8

const (
	Top Kind = iota
	Int
	Float
	Long
	Double
	LongTail
	DoubleTail
	Ref
	Null
	UninitThis
	UninitNew
)

func (k Kind) String() string {
	switch k {
	case Top:
		return "top"
	case Int:
		return "int"
	case Float:
		return "float"
	case Long:
		return "long"
	case Double:
		return "double"
	case LongTail:
		return "long_tail"
	case DoubleTail:
		return "double_tail"
	case Ref:
		return "ref"
	case Null:
		return "null"
	case UninitThis:
		return "uninit_this"
	case UninitNew:
		return "uninit_new"
	default:
		return fmt.Sprintf("kind%d", k)
	}
}

func (k Kind) IsTail() bool { return k == LongTail || k == DoubleTail }

func (k Kind) IsCat2Head() bool { return k == Long || k == Double }

func (k Kind) Category() int {
	switch k {
	case Long, Double:
		return 2
	case LongTail, DoubleTail, Top:
		return 0
	default:
		return 1
	}
}

type Type struct {
	Class   string
	Bits    uint64
	Long    int64
	Int     int32
	NewPC   uint16
	Kind    Kind
	HasBits bool
	HasInt  bool
	HasLong bool
}

func T(k Kind) Type { return Type{Kind: k} }

func RefOf(class string) Type { return Type{Kind: Ref, Class: class} }

func UninitAt(pc uint16) Type { return Type{Kind: UninitNew, NewPC: pc} }

func IntConst(v int32) Type { return Type{Kind: Int, HasInt: true, Int: v} }

func LongConst(v int64) Type { return Type{Kind: Long, HasLong: true, Long: v} }

func FloatBits(bits uint32) Type {
	return Type{Kind: Float, HasBits: true, Bits: uint64(bits)}
}

func DoubleBits(bits uint64) Type {
	return Type{Kind: Double, HasBits: true, Bits: bits}
}

func TailOf(h Type) Type {
	switch h.Kind {
	case Long:
		return Type{Kind: LongTail}
	case Double:
		return Type{Kind: DoubleTail}
	default:
		return Type{Kind: Top}
	}
}

func (t Type) Equal(o Type) bool {
	if t.Kind != o.Kind || t.Class != o.Class || t.NewPC != o.NewPC {
		return false
	}
	if t.HasBits != o.HasBits || (t.HasBits && t.Bits != o.Bits) {
		return false
	}
	if t.HasInt != o.HasInt || (t.HasInt && t.Int != o.Int) {
		return false
	}
	if t.HasLong != o.HasLong || (t.HasLong && t.Long != o.Long) {
		return false
	}
	return true
}

func (t Type) SameLattice(o Type) bool {
	if t.Kind != o.Kind {
		return false
	}
	if t.Kind == UninitNew {
		return t.NewPC == o.NewPC
	}
	if t.Kind == Ref {
		return t.Class == o.Class
	}
	return true
}

func (t Type) Width() int {
	if t.Kind.IsCat2Head() {
		return 2
	}
	if t.Kind.IsTail() {
		return 0
	}
	if t.Kind == Top {
		return 1
	}
	return 1
}

func (t Type) Computational() bool {
	return t.Kind >= Int && t.Kind <= UninitNew && !t.Kind.IsTail()
}

func (t Type) String() string {
	switch t.Kind {
	case Ref:
		if t.Class == "" {
			return "ref"
		}
		return "ref:" + t.Class
	case UninitNew:
		return fmt.Sprintf("uninit@%d", t.NewPC)
	case Float:
		if t.HasBits {
			return fmt.Sprintf("float:%#x", uint32(t.Bits))
		}
	case Double:
		if t.HasBits {
			return fmt.Sprintf("double:%#x", t.Bits)
		}
	case Int:
		if t.HasInt {
			return fmt.Sprintf("int:%d", t.Int)
		}
	case Long:
		if t.HasLong {
			return fmt.Sprintf("long:%d", t.Long)
		}
	}
	return t.Kind.String()
}

func (t Type) DropValue() Type {
	t.HasBits, t.Bits, t.HasInt, t.Int, t.HasLong, t.Long = false, 0, false, 0, false, 0
	return t
}

type Frame struct {
	Locals []Type
	Stack  []Type
	// Both locals and stack use expanded category-2 head/tail slots.
	// Locals never grow during transfer. A zero-value frame has the legacy
	// stack bound; NewFrameWithLimits also represents max_stack == 0.
	maxStack          int
	hasLimits         bool
	localsShared      bool
	stackShared       bool
	sealed            bool
	ThisUninitialized bool
	ThisClass         string
	DirectSuperClass  string
}

func NewFrame(nLocals int) Frame {
	if nLocals <= 0 {
		return Frame{Locals: []Type{}}
	}
	locals := make([]Type, nLocals)
	return Frame{Locals: locals, Stack: nil}
}

// NewFrameWithLimits retains the declared Code attribute limits.
func NewFrameWithLimits(maxLocals, maxStack int) (Frame, error) {
	if maxLocals < 0 || maxLocals > maxSlots || maxStack < 0 || maxStack > maxSlots {
		return Frame{}, invalidf("invalid frame limits %d/%d", maxLocals, maxStack)
	}
	f := NewFrame(maxLocals)
	f.maxStack, f.hasLimits = maxStack, true
	return f, nil
}

func (f Frame) stackLimit() int {
	if f.hasLimits {
		return f.maxStack
	}
	return maxSlots
}

func (f Frame) Clone() Frame {
	if f.sealed && len(f.Locals) > 0 {
		// Keep snapshot metadata structurally equal. A spare slot identifies
		// this eager copy as writable even when it came from a sealed frame.
		owned := make([]Type, len(f.Locals), len(f.Locals)+1)
		copy(owned, f.Locals)
		f.Locals = owned
	} else {
		f.Locals = append([]Type(nil), f.Locals...)
	}
	f.localsShared = false
	if f.sealed && len(f.Stack) > 0 {
		owned := make([]Type, len(f.Stack), len(f.Stack)+1)
		copy(owned, f.Stack)
		f.Stack = owned
	} else {
		f.Stack = append([]Type(nil), f.Stack...)
	}
	f.stackShared = false
	return f
}

// ShareClone snapshots a frame, sharing Locals via CoW and cloning Stack.
// Both frames may use StoreLocal or transfer operations. Use Clone before
// editing shared Locals directly by index.
func (f *Frame) ShareClone() Frame {
	f.localsShared = true
	out := *f
	out.Stack = append([]Type(nil), f.Stack...)
	out.stackShared = false
	return out
}

// ShareCloneAll snapshots a frame, sharing both Locals and Stack via CoW.
// Callers must not write into Locals or Stack by index directly; use
// StoreLocal, SetStackSlot, transfer operations, or Clone.
func (f *Frame) ShareCloneAll() Frame {
	f.localsShared = true
	f.stackShared = true
	return *f
}

// shareLocalsOnly snapshots metadata and shares Locals via CoW without
// cloning Stack (used when the caller immediately replaces Stack).
func (f *Frame) shareLocalsOnly() Frame {
	f.localsShared = true
	out := *f
	out.Stack = nil
	out.stackShared = false
	return out
}

// Seal publishes a solver-owned frame as an immutable snapshot. The capped
// slice views carry write protection without exposing transient solver state
// in the value. A snapshot and its eager Clone compare structurally equal.
func (f *Frame) Seal() {
	if len(f.Locals) == 0 {
		f.Locals = nil
	} else {
		f.Locals = f.Locals[:len(f.Locals):len(f.Locals)]
	}
	if len(f.Stack) == 0 {
		f.Stack = nil
	} else {
		f.Stack = f.Stack[:len(f.Stack):len(f.Stack)]
	}
	f.localsShared = false
	f.stackShared = false
	f.sealed = true
}

func (f *Frame) unshareLocals() {
	if f.localsShared || f.sealed && cap(f.Locals) == len(f.Locals) {
		f.Locals = append([]Type(nil), f.Locals...)
		f.localsShared = false
	}
	f.sealed = false
}

func (f *Frame) unshareStack() {
	if f.stackShared || f.sealed && cap(f.Stack) == len(f.Stack) {
		f.Stack = append([]Type(nil), f.Stack...)
		f.stackShared = false
	}
	f.sealed = false
}

// SetStackSlot writes slot idx on the stack, copying shared backing storage on demand.
func (f *Frame) SetStackSlot(idx int, t Type) {
	if idx < 0 || idx >= len(f.Stack) || f.Stack[idx].Equal(t) {
		return
	}
	f.unshareStack()
	f.Stack[idx] = t
}

func (f Frame) Equal(o Frame) bool {
	if len(f.Locals) != len(o.Locals) || len(f.Stack) != len(o.Stack) || f.stackLimit() != o.stackLimit() || f.ThisUninitialized != o.ThisUninitialized || f.ThisClass != o.ThisClass || f.DirectSuperClass != o.DirectSuperClass {
		return false
	}
	if len(f.Locals) > 0 && &f.Locals[0] != &o.Locals[0] {
		for i := range f.Locals {
			if !f.Locals[i].Equal(o.Locals[i]) {
				return false
			}
		}
	}
	if len(f.Stack) > 0 && &f.Stack[0] != &o.Stack[0] {
		for i := range f.Stack {
			if !f.Stack[i].Equal(o.Stack[i]) {
				return false
			}
		}
	}
	return true
}

func (f Frame) Canonical() string {
	s := "locals["
	for i, t := range f.Locals {
		if i > 0 {
			s += ","
		}
		s += t.String()
	}
	s += "] stack["
	for i, t := range f.Stack {
		if i > 0 {
			s += ","
		}
		s += t.String()
	}
	return s + "]"
}

const maxSlots = 65535

func (f *Frame) ensureLocal(idx int) error {
	if idx < 0 || idx >= len(f.Locals) || idx >= maxSlots {
		return invalidf("local index %d exceeds max_locals %d", idx, len(f.Locals))
	}
	return nil
}

func (f *Frame) invalidatePairAt(idx int) {
	if idx < 0 {
		return
	}
	if idx < len(f.Locals) {
		if f.Locals[idx].Kind.IsCat2Head() && idx+1 < len(f.Locals) {
			f.unshareLocals()
			f.Locals[idx] = T(Top)
			f.Locals[idx+1] = T(Top)
		}
		if f.Locals[idx].Kind.IsTail() && idx-1 >= 0 {
			f.unshareLocals()
			f.Locals[idx-1] = T(Top)
			f.Locals[idx] = T(Top)
		}
	}
	if idx-1 >= 0 && idx-1 < len(f.Locals) && f.Locals[idx-1].Kind.IsCat2Head() {
		f.unshareLocals()
		f.Locals[idx-1] = T(Top)
		if idx < len(f.Locals) {
			f.Locals[idx] = T(Top)
		}
	}
}

func (f *Frame) StoreLocal(idx int, t Type) error { return f.storeLocal(idx, t) }

func (f *Frame) storeLocal(idx int, t Type) error {
	if !t.Computational() {
		return invalidf("invalid local value %s", t)
	}
	if idx < 0 || idx >= len(f.Locals) {
		return invalidf("local index %d", idx)
	}
	width := 1
	if t.Kind.IsCat2Head() {
		width = 2
	}
	if err := f.ensureLocal(idx + width - 1); err != nil {
		return err
	}
	if (idx == 0 || !f.Locals[idx-1].Kind.IsCat2Head()) && f.Locals[idx].Equal(t) {
		if width == 1 && (idx+1 >= len(f.Locals) || !f.Locals[idx+1].Kind.IsTail()) {
			if t.Kind == UninitThis {
				f.ThisUninitialized = true
			}
			return nil
		}
		if width == 2 && f.Locals[idx+1].Equal(TailOf(t)) {
			return nil
		}
	}
	f.unshareLocals()
	f.invalidatePairAt(idx)
	if width == 2 {
		f.invalidatePairAt(idx + 1)
	} else {
		if idx+1 < len(f.Locals) && f.Locals[idx+1].Kind.IsTail() {
			f.Locals[idx+1] = T(Top)
		}
	}
	f.Locals[idx] = t
	if t.Kind == UninitThis {
		f.ThisUninitialized = true
	}
	if width == 2 {
		f.Locals[idx+1] = TailOf(t)
	}
	return nil
}

func (f *Frame) loadLocal(idx int, want Kind) (Type, error) {
	if err := f.ensureLocal(idx); err != nil {
		return Type{}, err
	}
	t := f.Locals[idx]
	if !t.Computational() {
		return Type{}, invalidf("local %d is %s", idx, t)
	}
	if want == Ref {
		if !referenceLike(t, true) {
			return Type{}, invalidf("local %d is %s, want ref", idx, t)
		}
	} else if t.Kind != want {
		return Type{}, invalidf("local %d is %s, want %s", idx, t, want)
	}
	if t.Kind.IsCat2Head() && (idx+1 >= len(f.Locals) || !f.Locals[idx+1].Equal(TailOf(t))) {
		return Type{}, invalidf("local %d has mismatched category-2 tail", idx)
	}
	return t, nil
}

func referenceLike(t Type, allowUninit bool) bool {
	return t.Kind == Ref || t.Kind == Null || allowUninit && (t.Kind == UninitThis || t.Kind == UninitNew)
}

func (f *Frame) push(t Type) error {
	if !t.Computational() {
		return invalidf("push of non-computational value %s", t)
	}
	w := t.Width()
	if len(f.Stack)+w > f.stackLimit() {
		return invalidf("max_stack exceeded")
	}
	if f.stackShared || f.sealed && cap(f.Stack) == len(f.Stack) {
		next := make([]Type, len(f.Stack), len(f.Stack)+w)
		copy(next, f.Stack)
		f.Stack = next
		f.stackShared = false
		f.sealed = false
	}
	f.Stack = append(f.Stack, t)
	if t.Kind.IsCat2Head() {
		f.Stack = append(f.Stack, TailOf(t))
	}
	return nil
}

// Validate checks the representation and available bounds, not JVM class
// hierarchy, member accessibility, or return-descriptor assignability.
func (f Frame) Validate() error {
	if len(f.Locals) > maxSlots || len(f.Stack) > f.stackLimit() {
		return invalidf("frame bounds exceeded")
	}
	if err := validateSlots(f.Locals, true); err != nil {
		return err
	}
	return validateSlots(f.Stack, false)
}

// ValidateStack checks the stack after replacing it on a verified frame.
func (f Frame) ValidateStack() error {
	if len(f.Stack) > f.stackLimit() {
		return invalidf("frame bounds exceeded")
	}
	return validateSlots(f.Stack, false)
}

func validateSlots(slots []Type, locals bool) error {
	for i := 0; i < len(slots); i++ {
		t := slots[i]
		if locals && t.Kind == Top {
			continue
		}
		if !t.Computational() {
			return invalidf("non-computational slot %d: %s", i, t)
		}
		if t.Kind.IsCat2Head() {
			if i+1 >= len(slots) || !slots[i+1].Equal(TailOf(t)) {
				return invalidf("mismatched category-2 slot %d", i)
			}
			i++
		}
	}
	return nil
}

func (f *Frame) popValue() (Type, error) {
	if len(f.Stack) == 0 {
		return Type{}, invalidf("stack underflow")
	}
	top := f.Stack[len(f.Stack)-1]
	if top.Kind.IsTail() {
		if len(f.Stack) < 2 {
			return Type{}, invalidf("truncated category-2")
		}
		head := f.Stack[len(f.Stack)-2]
		if (top.Kind == LongTail && head.Kind != Long) || (top.Kind == DoubleTail && head.Kind != Double) {
			return Type{}, invalidf("mismatched category-2 tail")
		}
		f.Stack = f.Stack[:len(f.Stack)-2]
		return head, nil
	}
	if !top.Computational() || top.Kind.IsCat2Head() {
		return Type{}, invalidf("invalid computational stack top")
	}
	f.Stack = f.Stack[:len(f.Stack)-1]
	return top, nil
}

func (f *Frame) popKind(want Kind) (Type, error) {
	t, err := f.popValue()
	if err != nil {
		return Type{}, err
	}
	if want == Ref {
		switch t.Kind {
		case Ref, Null:
			return t, nil
		}
		return Type{}, invalidf("pop %s, want ref", t.Kind)
	}
	if t.Kind != want {
		return Type{}, invalidf("pop %s, want %s", t.Kind, want)
	}
	return t, nil
}

func (f *Frame) peek(n int) (Type, error) {
	if n < 0 || n >= len(f.Stack) {
		return Type{}, invalidf("stack underflow")
	}
	return f.Stack[len(f.Stack)-1-n], nil
}

func sameUninitialized(t, site Type) bool {
	return site.Kind == UninitThis && t.Kind == UninitThis || site.Kind == UninitNew && t.Kind == UninitNew && t.NewPC == site.NewPC
}

func (f *Frame) initialize(site Type, to Type) {
	for i, t := range f.Locals {
		if sameUninitialized(t, site) {
			f.unshareLocals()
			f.Locals[i] = to
		}
	}
	for i, t := range f.Stack {
		if sameUninitialized(t, site) {
			f.unshareStack()
			f.Stack[i] = to
		}
	}
}

func JoinTypes(a, b Type) (Type, bool) {
	if a.Kind == Top {
		return T(Top), true
	}
	if b.Kind == Top {
		return T(Top), true
	}
	if a.Kind.IsTail() || b.Kind.IsTail() {
		if a.Kind == b.Kind {
			return a.DropValue(), true
		}
		return Type{}, false
	}
	if a.Width() != b.Width() {
		return Type{}, false
	}
	if a.Kind == Null && (b.Kind == Ref || b.Kind == Null) {
		return b.DropValue(), true
	}
	if b.Kind == Null && a.Kind == Ref {
		return a.DropValue(), true
	}
	if a.Kind == UninitNew && b.Kind == UninitNew && a.NewPC == b.NewPC {
		if a.Class != b.Class {
			return Type{}, false
		}
		return a.DropValue(), true
	}
	if a.Kind == UninitThis && b.Kind == UninitThis {
		return T(UninitThis), true
	}
	if a.Kind == Ref && b.Kind == Ref {
		return RefOf(joinRefClass(a.Class, b.Class)), true
	}
	if a.Kind == b.Kind && a.Kind != UninitNew && a.Kind != UninitThis {
		out := a.DropValue()
		if a.HasBits && b.HasBits && a.Bits == b.Bits {
			out.HasBits, out.Bits = true, a.Bits
		}
		if a.HasInt && b.HasInt && a.Int == b.Int {
			out.HasInt, out.Int = true, a.Int
		}
		if a.HasLong && b.HasLong && a.Long == b.Long {
			out.HasLong, out.Long = true, a.Long
		}
		return out, true
	}
	if a.Width() == b.Width() {
		return T(Top), true
	}
	return Type{}, false
}

// JoinFrames forgets incompatible locals but never turns a computational
// stack value into TOP. Unknown predecessors must be omitted by the solver.
func JoinFrames(a, b Frame) (Frame, error) {
	out, err := joinFrames(&a, &b, false, false)
	// The caller passed a by value and may still edit its slices directly.
	out.unshareLocals()
	out.unshareStack()
	return out, err
}

// JoinFramesTrusted joins verified inputs and shares unchanged locals with a.
func JoinFramesTrusted(a, b *Frame) (Frame, error) {
	return joinFrames(a, b, true, false)
}

// JoinFramesShared joins verified inputs and shares both unchanged locals and
// unchanged stack backing with a via CoW.
func JoinFramesShared(a, b *Frame) (Frame, error) {
	return joinFrames(a, b, true, true)
}

// JoinInPlaceShared merges verified frame b into caller-owned frame f in place,
// unsharing f.Locals / f.Stack at most once across repeated predecessor joins.
func (f *Frame) JoinInPlaceShared(b *Frame) error {
	if len(f.Stack) != len(b.Stack) {
		return invalidf("stack height mismatch %d vs %d", len(f.Stack), len(b.Stack))
	}
	if len(f.Locals) != len(b.Locals) || f.stackLimit() != b.stackLimit() || f.ThisClass != b.ThisClass || f.DirectSuperClass != b.DirectSuperClass {
		return invalidf("frame shape/context mismatch")
	}
	f.ThisUninitialized = f.ThisUninitialized || b.ThisUninitialized
	modifiedLocals := false
	if len(f.Locals) > 0 && &f.Locals[0] != &b.Locals[0] {
		for i, t := range f.Locals {
			bt := b.Locals[i]
			if t == bt || t.Kind == Top {
				continue
			}
			j, ok := JoinTypes(t, bt)
			if !ok {
				j = T(Top)
			}
			if j != t {
				f.unshareLocals()
				f.Locals[i] = j
				modifiedLocals = true
			}
		}
	}
	// A merge may kill one half of a pair; its other half is also unusable.
	if modifiedLocals {
		for i, t := range f.Locals {
			if t.Kind.IsCat2Head() && (i+1 >= len(f.Locals) || !f.Locals[i+1].Equal(TailOf(t))) {
				f.Locals[i] = T(Top)
			}
			if t.Kind.IsTail() && (i == 0 || !t.Equal(TailOf(f.Locals[i-1]))) {
				f.Locals[i] = T(Top)
			}
		}
	}
	if len(f.Stack) > 0 && &f.Stack[0] != &b.Stack[0] {
		for i := 0; i < len(f.Stack); i++ {
			st := f.Stack[i]
			bt := b.Stack[i]
			if st == bt {
				if st.Kind.IsCat2Head() {
					i++
				}
				continue
			}
			j, ok := JoinTypes(st, bt)
			if !ok || !j.Computational() {
				return invalidf("incompatible computational stack at %d: %s vs %s", i, st, bt)
			}
			if j != st {
				f.unshareStack()
				f.Stack[i] = j
			}
			if j.Kind.IsCat2Head() {
				i++
				tail := TailOf(j)
				if tail != f.Stack[i] {
					f.unshareStack()
					f.Stack[i] = tail
				}
			}
		}
	}
	return nil
}

func joinFrames(a, b *Frame, trusted, shareStack bool) (Frame, error) {
	if len(a.Stack) != len(b.Stack) {
		return Frame{}, invalidf("stack height mismatch %d vs %d", len(a.Stack), len(b.Stack))
	}
	if len(a.Locals) != len(b.Locals) || a.stackLimit() != b.stackLimit() || a.ThisClass != b.ThisClass || a.DirectSuperClass != b.DirectSuperClass {
		return Frame{}, invalidf("frame shape/context mismatch")
	}
	if !trusted {
		if err := a.Validate(); err != nil {
			return Frame{}, err
		}
		if err := b.Validate(); err != nil {
			return Frame{}, err
		}
	}
	var out Frame
	if shareStack {
		out = a.ShareCloneAll()
	} else {
		out = a.ShareClone()
	}
	if err := out.JoinInPlaceShared(b); err != nil {
		return Frame{}, err
	}
	return out, nil
}

func joinRefClass(a, b string) string {
	if a == b {
		return a
	}
	sharedRank := 0
	for len(a) > 1 && len(b) > 1 && a[0] == '[' && b[0] == '[' {
		ca, cb := a[1:], b[1:]
		if (ca[0] != '[' && ca[0] != 'L') || (cb[0] != '[' && cb[0] != 'L') {
			break
		}
		sharedRank++
		a, b = ca, cb
	}
	if sharedRank > 0 {
		return strings.Repeat("[", sharedRank) + "Ljava/lang/Object;"
	}
	return "java/lang/Object"
}

func Float64FromType(t Type) (float64, bool) {
	if t.Kind != Double || !t.HasBits {
		return 0, false
	}
	return math.Float64frombits(t.Bits), true
}
