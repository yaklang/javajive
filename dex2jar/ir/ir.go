// Package ir decodes and validates the strict DEX 035 subset accepted by the
// native translator. Offsets and branch targets are measured in 16-bit DEX
// code units.
package ir

import (
	"fmt"
	"sync"

	"github.com/yaklang/javajive/dex2jar/model"
	"github.com/yaklang/javajive/dex2jar/report"
)

// Context supplies source identity for diagnostics.
type Context struct {
	Entry  string
	Class  string
	Method string
}

// Input identifies one encoded method and the tables needed to resolve its
// symbolic operands.
type Input struct {
	File   *model.File
	Class  *model.Class
	Method *model.EncodedMethod
	// SkipFileValidation reports that the caller already validated File. Build
	// otherwise validates the whole file per method, which is quadratic on
	// large applications.
	SkipFileValidation bool
}

// CategoryKind is the verifier-relevant category of a DEX register value.
type CategoryKind uint8

const (
	Unknown CategoryKind = iota
	Int
	Reference
	Null
	Uninitialized
	// Long and Double are category-2 values: they occupy the register named by
	// the instruction plus the following register.
	Long
	Double
	Float
	// Bits32 and Bits64 are constant definitions whose width is known but whose
	// interpretation is not: DEX constants are raw bit patterns, so the same
	// const-wide can feed a long or a double operation. The first typed use
	// resolves the kind.
	Bits32
	Bits64
	// WideUpper marks the second register of a category-2 value. Reading that
	// register through a narrow instruction is invalid DEX, and the category
	// join rejects it instead of silently reading the high half.
	WideUpper
	Conflict
)

// PolyZeroAllocation marks a zero constant that is shared across multiple
// 32-bit JVM local categories (e.g. int and reference, or int and float).
const PolyZeroAllocation = ^uint32(0)

const (
	PolyZeroInt uint8 = 1 << iota
	PolyZeroFloat
	PolyZeroRef
)

// IntLike is retained as an internal compatibility alias for Int.
const IntLike = Int

func (k CategoryKind) String() string {
	switch k {
	case Unknown:
		return "unknown"
	case Int:
		return "int"
	case Reference:
		return "reference"
	case Null:
		return "null"
	case Uninitialized:
		return "uninitialized"
	case Long:
		return "long"
	case Double:
		return "double"
	case Float:
		return "float"
	case Bits32:
		return "32-bit constant"
	case Bits64:
		return "64-bit constant"
	case WideUpper:
		return "wide-high"
	case Conflict:
		return "conflict"
	default:
		return fmt.Sprintf("category(%d)", k)
	}
}

// Words reports how many 32-bit registers the category occupies.
func (k CategoryKind) Words() int {
	if k == Long || k == Double || k == Bits64 {
		return 2
	}
	return 1
}

// isUntyped reports whether the category is a constant whose interpretation is
// still open.
func (k CategoryKind) isUntyped() bool {
	return k == Null || k == Bits32 || k == Bits64
}

// Category records a register category at a program point. Allocation is the
// code-unit offset of new-instance plus one; zero means no allocation identity.
type Category struct {
	// Field order is load-bearing: the descriptor (16 B) and allocation (4 B)
	// come first so Kind occupies existing tail padding. The previous layout
	// padded Kind to 8 B and made every dense category cell 32 B instead of 24.
	Descriptor string
	Allocation uint32
	Kind       CategoryKind
}

// Instruction is one decoded DEX instruction.
type Instruction struct {
	// Fields are ordered by descending alignment to eliminate interior padding
	// across dense decoded instruction slices.
	Name    string
	Format  string
	Regs    []uint16
	Targets []int64 // absolute case addresses of a switch; following insn is default
	Keys    []int32 // case keys of a sparse switch, in ascending order
	Data    []byte  // raw element bytes of a fill-array-data payload
	Literal int64
	Target  int64
	// ExtraNullArgs records trailing null arguments added to disambiguate forwarding constructors
	// during JVM lowering.
	ExtraNullArgs int
	Offset        uint32
	Index         uint32
	ProtoIndex    uint32
	FirstKey      int32 // lowest case value of a packed switch
	Width         uint16
	DataWidth     uint16 // element width declared by fill-array-data payload
	Opcode        byte
}

func (i Instruction) End() uint32 { return i.Offset + uint32(i.Width) }

// Block is a basic block. Instruction indices refer to Method.Instructions.
type Block struct {
	ID           int
	Start        uint32
	End          uint32
	Instructions []int
	Successors   []int
	Predecessors []int
	Entry        []Category
	// Handler marks a block entered by the JVM exception dispatcher. Its first
	// instruction must be move-exception and the exception is on the stack.
	Handler bool
	// Reachable reports whether control can reach the block from the method
	// entry. Unreachable blocks are dead code: DEX emitted them, but neither
	// translation nor the JVM verifier ever executes them.
	Reachable bool
	// Protected lists, for a handler block, the instructions whose exceptions
	// dispatch to it. The handler entry observes each instruction's pre-state,
	// not the state at the end of the protected block.
	Protected []int
}

// Allocation describes a verifier-safe new-instance/constructor pair.
type Allocation struct {
	ID             uint32
	Descriptor     string
	NewInstruction int
	Constructor    int
	// Constructors lists every constructor call site. Different branches may
	// initialize the same allocation with different arguments.
	Constructors   []int
	AliasRegisters []uint16
	// Fused reports that only alias moves separate allocation from
	// initialization, so the translator may emit one fused new/dup/invokespecial
	// sequence instead of keeping the uninitialized value in a local.
	Fused bool
}

// Method is the validated intermediate representation of one DEX method.
type Method struct {
	Code         *model.Code
	Instructions []Instruction
	Blocks       []Block
	// RegisterTypes holds the method-entry category of each register (parameters
	// and the receiver). Per-instruction categories live in Categories.
	RegisterTypes []Category
	// Categories is a flat table of value categories, indexed by
	// instruction*CategoryStride + register. When compact interned tables
	// (categoryPool + categoryIDs16/categoryIDs32) are populated, CategoryAt
	// reads from those pointer-free tables instead of retaining a dense
	// []Category slice.
	Categories     []Category
	CategoryStride int
	categoryPool   []Category
	categoryIDs16  []uint16
	categoryIDs32  []uint32
	// WideRegisters reports whether register r ever held a 2-word category at
	// any instruction in the method.
	WideRegisters []bool
	// Definitions records the category each instruction writes, if any.
	Definitions []Definition
	Allocations []Allocation
	Context     Context
	Proto       model.Proto
	AccessFlags uint32
	// constantKinds records the interpretation the backward refinement derived
	// for constant definitions whose literal is a raw bit pattern.
	constantKinds map[int]Category
	// exceptionTypes maps a handler address to the catch type DEX dispatches to
	// it. move-exception binds the caught value with that type.
	exceptionTypes map[uint32]string
	// demands records the categories each instruction requires of its operands,
	// backed by demandSlab to avoid per-instruction slice allocations.
	demands    [][]demand
	demandSlab []demand
	// blockByInstruction provides constant-time instruction-to-block lookup for
	// allocation shape checks.
	blockByInstruction []int
	allocationNew      map[int]bool
	allocationCtor     map[int]bool
	// PolyZeroRegisters records which 32-bit JVM local categories each
	// polymorphic-zero register requires in lowering.
	PolyZeroRegisters []uint8
	// PolyZeroDefinitions identifies the demanded local kinds for each zero
	// definition or copying move, independently of other register lifetimes.
	PolyZeroDefinitions map[int]uint8

	// Reusable backing slabs owned by Method until Release is called.
	regSlab        []uint16
	insnIndexSlab  []int
	blockEntrySlab []Category
}

const (
	maxPooledIRInsns     = 4096
	maxPooledIRRegs      = 8192
	maxPooledIRBlocks    = 1024
	maxPooledIRCatCells  = 65536
	maxPooledIRDemands   = 8192
	maxPooledIREntrySlab = 16384
)

var irMethodPool = sync.Pool{
	New: func() any { return &Method{} },
}

func acquireMethod() *Method {
	return irMethodPool.Get().(*Method)
}

// Release returns reusable slices owned by Method to internal pools.
// Callers must not read from m or any slices derived from m after Release.
func (m *Method) Release() {
	if m == nil {
		return
	}
	insns := m.Instructions
	if cap(insns) > maxPooledIRInsns {
		insns = nil
	} else {
		clear(insns)
		insns = insns[:0]
	}
	regSlab := m.regSlab
	if cap(regSlab) > maxPooledIRRegs {
		regSlab = nil
	} else {
		regSlab = regSlab[:0]
	}
	blocks := m.Blocks
	if cap(blocks) > maxPooledIRBlocks {
		blocks = nil
	} else {
		clear(blocks)
		blocks = blocks[:0]
	}
	insnIndexSlab := m.insnIndexSlab
	if cap(insnIndexSlab) > maxPooledIRInsns {
		insnIndexSlab = nil
	} else {
		insnIndexSlab = insnIndexSlab[:0]
	}
	blockByInsn := m.blockByInstruction
	if cap(blockByInsn) > maxPooledIRInsns {
		blockByInsn = nil
	} else {
		blockByInsn = blockByInsn[:0]
	}
	blockEntrySlab := m.blockEntrySlab
	if cap(blockEntrySlab) > maxPooledIREntrySlab {
		blockEntrySlab = nil
	} else {
		clear(blockEntrySlab)
		blockEntrySlab = blockEntrySlab[:0]
	}
	defs := m.Definitions
	if cap(defs) > maxPooledIRInsns {
		defs = nil
	} else {
		clear(defs)
		defs = defs[:0]
	}
	demands := m.demands
	if cap(demands) > maxPooledIRInsns {
		demands = nil
	} else {
		clear(demands)
		demands = demands[:0]
	}
	demandSlab := m.demandSlab
	if cap(demandSlab) > maxPooledIRDemands {
		demandSlab = nil
	} else {
		clear(demandSlab)
		demandSlab = demandSlab[:0]
	}
	catPool := m.categoryPool
	if cap(catPool) > maxPooledIRBlocks {
		catPool = nil
	} else {
		clear(catPool)
		catPool = catPool[:0]
	}
	catIDs16 := m.categoryIDs16
	if cap(catIDs16) > maxPooledIRCatCells {
		catIDs16 = nil
	} else {
		catIDs16 = catIDs16[:0]
	}
	wideRegs := m.WideRegisters
	if cap(wideRegs) > maxPooledIRBlocks {
		wideRegs = nil
	} else {
		wideRegs = wideRegs[:0]
	}

	*m = Method{
		Instructions:       insns,
		regSlab:            regSlab,
		Blocks:             blocks,
		insnIndexSlab:      insnIndexSlab,
		blockByInstruction: blockByInsn,
		blockEntrySlab:     blockEntrySlab,
		Definitions:        defs,
		demands:            demands,
		demandSlab:         demandSlab,
		categoryPool:       catPool,
		categoryIDs16:      catIDs16,
		WideRegisters:      wideRegs,
	}
	irMethodPool.Put(m)
}

func contextFor(in Input) Context {
	ctx := Context{}
	if in.File != nil {
		ctx.Entry = in.File.Entry
	}
	if in.Class != nil {
		ctx.Class = in.Class.Descriptor
	}
	if in.Method != nil {
		ctx.Method = in.Method.Method.Name
	}
	return ctx
}

func diagnostic(ctx Context, ins *Instruction, op string, err error) error {
	offset := int64(-1)
	if ins != nil {
		offset = int64(ins.Offset)
		if op == "" {
			op = fmt.Sprintf("%s(0x%02x)", ins.Name, ins.Opcode)
		}
	}
	return report.New(ctx.Entry, ctx.Class, ctx.Method, offset, op, err)
}

// DescriptorCategory returns the register category for a field or method
// descriptor. Category-2 descriptors (long and double) report their own kind so
// callers can reserve the second register slot.
func DescriptorCategory(descriptor string) (CategoryKind, error) {
	if _, err := parseDescriptor(descriptor, true); err != nil {
		return Unknown, err
	}
	switch descriptor[0] {
	case 'V':
		return Unknown, nil
	case 'Z', 'B', 'C', 'S', 'I':
		return IntLike, nil
	case 'J':
		return Long, nil
	case 'D':
		return Double, nil
	case 'F':
		return Float, nil
	case 'L', '[':
		return Reference, nil
	default:
		return Unknown, fmt.Errorf("invalid descriptor %q", descriptor)
	}
}

// InternalName converts an object descriptor to a JVM internal name. Array
// descriptors are already valid CONSTANT_Class names and are returned intact.
func InternalName(descriptor string) (string, error) {
	kind, err := parseDescriptor(descriptor, false)
	if err != nil {
		return "", err
	}
	if kind != descriptorReference {
		return "", fmt.Errorf("descriptor %q is not a reference type", descriptor)
	}
	if descriptor[0] == '[' {
		return descriptor, nil
	}
	return descriptor[1 : len(descriptor)-1], nil
}
