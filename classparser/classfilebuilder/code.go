package classfilebuilder

import (
	"bytes"
	"fmt"
	"math"
	"sort"
	"sync"
)

// Label is an opaque symbolic bytecode position. Labels belong to one Code.
type Label struct {
	owner *Code
	id    int
	bound bool
}

// ID returns this label's dense non-negative identifier within its owning Code,
// or -1 for a nil label.
func (l *Label) ID() int {
	if l == nil {
		return -1
	}
	return l.id
}

const (
	inlineLabelCount = 16
	labelChunkSize   = 32
)

type labelChunk struct {
	items [labelChunkSize]Label
}

type instructionKind byte

const (
	kindSimple instructionKind = iota
	kindByte
	kindShort
	kindCP
	kindLocal
	kindIInc
	kindLDC
	kindBranch
	kindInvokeInterface
	kindInvokeDynamic
	kindTableSwitch
	kindLookupSwitch
)

type switchPayload struct {
	targets []*Label
	keys    []int32
}

type instruction struct {
	target     *Label
	sw         *switchPayload
	arg        int32
	arg2       int32
	kind       instructionKind
	op         Opcode
	wideBranch bool
	expanded   bool
}

type codeNode struct {
	label *Label
	insn  instruction
}

type exceptionHandler struct {
	start, end, handler *Label
	catchType           uint16
}

type lineNumber struct {
	at   *Label
	line uint16
}

type localVariable struct {
	start, end       *Label
	name, descriptor uint16
	index            uint16
}

// VerifyTag identifies a StackMapTable verification_type_info item (JVMS §4.7.4).
type VerifyTag uint8

const (
	VerifyTop               VerifyTag = 0
	VerifyInt               VerifyTag = 1
	VerifyFloat             VerifyTag = 2
	VerifyDouble            VerifyTag = 3
	VerifyLong              VerifyTag = 4
	VerifyNull              VerifyTag = 5
	VerifyUninitializedThis VerifyTag = 6
	VerifyObject            VerifyTag = 7
	VerifyUninitialized     VerifyTag = 8
)

// VerificationType describes one local-variable or operand-stack slot in a
// StackMapTable frame. Class is used with VerifyObject (JVM internal name or
// array descriptor) and NewAt with VerifyUninitialized (label before NEW).
type VerificationType struct {
	Tag   VerifyTag
	Class string
	NewAt *Label
}

type encodedVerifyItem struct {
	tag     VerifyTag
	cpIndex uint16
	newAt   *Label
}

type stackFrameEntry struct {
	at     *Label
	locals []encodedVerifyItem
	stack  []encodedVerifyItem
}

// Code is a symbolic Code attribute assembler. It is not safe for concurrent
// mutation. Errors are sticky and returned by Class.Bytes.
type Code struct {
	pool         *ConstantPool
	nodes        []codeNode
	insnCount    int
	nextLabel    int
	inlineLabels [inlineLabelCount]Label
	labelChunks  []*labelChunk
	handlers     []exceptionHandler
	lines        []lineNumber
	locals       []localVariable
	frames       []stackFrameEntry
	lineName     uint16
	localName    uint16
	stackMapName uint16
	err          error
	maxStack     *uint16
	maxLocals    *uint16
}

const (
	maxPooledCodeNodes    = 2048
	maxPooledCodeAuxSlice = 1024
)

var codePool = sync.Pool{
	New: func() any {
		return &Code{
			nodes: make([]codeNode, 0, 32),
		}
	},
}

func newCode(pool *ConstantPool) *Code {
	c := codePool.Get().(*Code)
	c.pool = pool
	return c
}

func (c *Code) release() {
	if c == nil {
		return
	}
	c.pool = nil
	if cap(c.nodes) > maxPooledCodeNodes {
		c.nodes = make([]codeNode, 0, 32)
	} else {
		clear(c.nodes)
		c.nodes = c.nodes[:0]
	}
	c.insnCount = 0
	usedChunks := 0
	if c.nextLabel > inlineLabelCount {
		usedChunks = (c.nextLabel - inlineLabelCount + labelChunkSize - 1) / labelChunkSize
		if usedChunks > len(c.labelChunks) {
			usedChunks = len(c.labelChunks)
		}
	}
	c.nextLabel = 0
	clear(c.inlineLabels[:])
	const maxPooledLabelChunks = 8
	for i := 0; i < usedChunks && i < maxPooledLabelChunks; i++ {
		clear(c.labelChunks[i].items[:])
	}
	if len(c.labelChunks) > maxPooledLabelChunks {
		clear(c.labelChunks[maxPooledLabelChunks:])
		c.labelChunks = c.labelChunks[:maxPooledLabelChunks]
	}
	if cap(c.handlers) > maxPooledCodeAuxSlice {
		c.handlers = nil
	} else {
		clear(c.handlers)
		c.handlers = c.handlers[:0]
	}
	if cap(c.lines) > maxPooledCodeAuxSlice {
		c.lines = nil
	} else {
		clear(c.lines)
		c.lines = c.lines[:0]
	}
	if cap(c.locals) > maxPooledCodeAuxSlice {
		c.locals = nil
	} else {
		clear(c.locals)
		c.locals = c.locals[:0]
	}
	if cap(c.frames) > maxPooledCodeAuxSlice {
		c.frames = nil
	} else {
		clear(c.frames)
		c.frames = c.frames[:0]
	}
	c.lineName = 0
	c.localName = 0
	c.stackMapName = 0
	c.err = nil
	c.maxStack = nil
	c.maxLocals = nil
	codePool.Put(c)
}

// InstructionCount returns the number of bytecode instructions appended so far.
func (c *Code) InstructionCount() int {
	return c.insnCount
}

func (c *Code) appendInsn(insn instruction) *Code {
	c.nodes = append(c.nodes, codeNode{insn: insn})
	c.insnCount++
	return c
}

func (c *Code) fail(format string, args ...any) {
	if c.err == nil {
		c.err = fmt.Errorf(format, args...)
	}
}

// NewLabel creates an unbound label.
func (c *Code) NewLabel() *Label {
	id := c.nextLabel
	c.nextLabel++
	var label *Label
	if id < inlineLabelCount {
		label = &c.inlineLabels[id]
	} else {
		extra := id - inlineLabelCount
		chunkIdx := extra / labelChunkSize
		slotIdx := extra % labelChunkSize
		if chunkIdx >= len(c.labelChunks) {
			c.labelChunks = append(c.labelChunks, &labelChunk{})
		}
		label = &c.labelChunks[chunkIdx].items[slotIdx]
	}
	*label = Label{owner: c, id: id}
	return label
}

// Mark binds label at the current bytecode position. A label may be bound once.
func (c *Code) Mark(label *Label) *Code {
	if !c.validLabel(label) {
		return c
	}
	if label.bound {
		c.fail("label %d is already bound", label.id)
		return c
	}
	label.bound = true
	c.nodes = append(c.nodes, codeNode{label: label})
	return c
}

func (c *Code) validLabel(label *Label) bool {
	if label == nil {
		c.fail("nil label")
		return false
	}
	if label.owner != c {
		c.fail("label %d belongs to another Code", label.id)
		return false
	}
	return true
}

// Emit appends an operandless JVM instruction.
func (c *Code) Emit(op Opcode) *Code {
	if _, ok := simpleEffect(op); !ok {
		c.fail("opcode 0x%02x is not an operandless supported instruction", byte(op))
		return c
	}
	return c.appendInsn(instruction{kind: kindSimple, op: op})
}

// Byte appends a supported instruction with one signed or unsigned byte
// operand: BIPUSH or NEWARRAY.
func (c *Code) Byte(op Opcode, operand int) *Code {
	switch op {
	case BIPUSH:
		if operand < math.MinInt8 || operand > math.MaxInt8 {
			c.fail("BIPUSH operand %d is outside signed byte range", operand)
			return c
		}
	case NEWARRAY:
		if operand < 4 || operand > 11 {
			c.fail("NEWARRAY atype %d is invalid", operand)
			return c
		}
	default:
		c.fail("opcode 0x%02x does not take a one-byte operand", byte(op))
		return c
	}
	return c.appendInsn(instruction{kind: kindByte, op: op, arg: int32(operand)})
}

// Short appends SIPUSH with a signed 16-bit operand.
func (c *Code) Short(op Opcode, operand int) *Code {
	if op != SIPUSH {
		c.fail("opcode 0x%02x does not take a signed short operand", byte(op))
		return c
	}
	if operand < math.MinInt16 || operand > math.MaxInt16 {
		c.fail("SIPUSH operand %d is outside signed short range", operand)
		return c
	}
	return c.appendInsn(instruction{kind: kindShort, op: op, arg: int32(operand)})
}

// CP appends a supported instruction with a u2 constant-pool operand.
func (c *Code) CP(op Opcode, index uint16) *Code {
	entry, err := c.pool.entry(index)
	if err != nil {
		c.fail("opcode 0x%02x: %v", byte(op), err)
		return c
	}
	valid := false
	switch op {
	case GETSTATIC, PUTSTATIC, GETFIELD, PUTFIELD:
		valid = entry.tag == cpFieldref
	case INVOKESPECIAL, INVOKESTATIC:
		valid = entry.tag == cpMethodref || entry.tag == cpInterfaceMethodref
	case INVOKEVIRTUAL:
		valid = entry.tag == cpMethodref
	case NEW, ANEWARRAY, CHECKCAST, INSTANCEOF:
		valid = entry.tag == cpClass
	}
	if !valid {
		c.fail("opcode 0x%02x cannot use constant pool index %d (tag %d)", byte(op), index, entry.tag)
		return c
	}
	return c.appendInsn(instruction{kind: kindCP, op: op, arg: int32(index)})
}

// InvokeInterface appends invokeinterface. The count byte is derived from the
// descriptor and includes the receiver.
func (c *Code) InvokeInterface(index uint16) *Code {
	entry, err := c.pool.entry(index)
	if err != nil {
		c.fail("invokeinterface: %v", err)
		return c
	}
	if entry.tag != cpInterfaceMethodref {
		c.fail("invokeinterface requires InterfaceMethodref, got tag %d at index %d", entry.tag, index)
		return c
	}
	args, _, err := methodDescriptorWords(entry.text)
	if err != nil {
		c.fail("invokeinterface descriptor %q: %v", entry.text, err)
		return c
	}
	if args+1 > math.MaxUint8 {
		c.fail("invokeinterface argument word count %d exceeds 255", args+1)
		return c
	}
	return c.appendInsn(instruction{kind: kindInvokeInterface, op: INVOKEINTERFACE, arg: int32(index), arg2: int32(args + 1)})
}

// InvokeDynamic appends invokedynamic referencing a CONSTANT_InvokeDynamic CP entry.
func (c *Code) InvokeDynamic(index uint16) *Code {
	entry, err := c.pool.entry(index)
	if err != nil {
		c.fail("invokedynamic: %v", err)
		return c
	}
	if entry.tag != cpInvokeDynamic {
		c.fail("invokedynamic requires InvokeDynamic, got tag %d at index %d", entry.tag, index)
		return c
	}
	if _, _, err := methodDescriptorWords(entry.text); err != nil {
		c.fail("invokedynamic descriptor %q: %v", entry.text, err)
		return c
	}
	return c.appendInsn(instruction{kind: kindInvokeDynamic, op: INVOKEDYNAMIC, arg: int32(index)})
}

// Load appends a typed local load, selecting compact or WIDE encoding.
func (c *Code) Load(kind LocalKind, index uint16) *Code {
	op, ok := localOpcode(kind, true)
	if !ok {
		c.fail("invalid local kind %d", kind)
		return c
	}
	return c.appendInsn(instruction{kind: kindLocal, op: op, arg: int32(index), arg2: int32(localWidth(kind))})
}

// Store appends a typed local store, selecting compact or WIDE encoding.
func (c *Code) Store(kind LocalKind, index uint16) *Code {
	op, ok := localOpcode(kind, false)
	if !ok {
		c.fail("invalid local kind %d", kind)
		return c
	}
	return c.appendInsn(instruction{kind: kindLocal, op: op, arg: int32(index), arg2: int32(localWidth(kind))})
}

// IInc appends iinc, selecting WIDE when either operand requires it.
func (c *Code) IInc(index uint16, delta int16) *Code {
	return c.appendInsn(instruction{kind: kindIInc, op: IINC, arg: int32(index), arg2: int32(delta)})
}

// LDC appends ldc or ldc_w according to the final constant-pool index.
func (c *Code) LDC(index uint16) *Code {
	entry, err := c.pool.entry(index)
	if err != nil {
		c.fail("ldc: %v", err)
		return c
	}
	if entry.tag != cpInteger && entry.tag != cpFloat && entry.tag != cpString && entry.tag != cpClass && entry.tag != cpMethodHandle && entry.tag != cpMethodType {
		c.fail("ldc does not support constant pool tag %d at index %d", entry.tag, index)
		return c
	}
	return c.appendInsn(instruction{kind: kindLDC, op: LDC, arg: int32(index)})
}

// LDC2 appends ldc2_w, which pushes a long or double constant.
func (c *Code) LDC2(index uint16) *Code {
	entry, err := c.pool.entry(index)
	if err != nil {
		c.fail("ldc2_w: %v", err)
		return c
	}
	if entry.tag != cpLong && entry.tag != cpDouble {
		c.fail("ldc2_w does not support constant pool tag %d at index %d", entry.tag, index)
		return c
	}
	return c.appendInsn(instruction{kind: kindCP, op: LDC2_W, arg: int32(index)})
}

// Branch appends goto or a supported conditional branch. Goto is widened to
// goto_w as needed; long conditionals are expanded to inverse-if + goto_w.
func (c *Code) Branch(op Opcode, target *Label) *Code {
	if !c.validLabel(target) {
		return c
	}
	if op != GOTO && !isConditional(op) {
		c.fail("opcode 0x%02x is not a supported branch", byte(op))
		return c
	}
	return c.appendInsn(instruction{kind: kindBranch, op: op, target: target})
}

// TableSwitch appends a tableswitch whose consecutive case values start at
// low. targets must contain at least one case target. Offsets and alignment
// padding are resolved during assembly.
func (c *Code) TableSwitch(low int32, defaultTarget *Label, targets ...*Label) *Code {
	if !c.validLabel(defaultTarget) {
		return c
	}
	if len(targets) == 0 {
		c.fail("tableswitch requires at least one case target")
		return c
	}
	if int64(low)+int64(len(targets))-1 > math.MaxInt32 {
		c.fail("tableswitch high value exceeds signed 32-bit range")
		return c
	}
	for _, target := range targets {
		if !c.validLabel(target) {
			return c
		}
	}
	return c.appendInsn(instruction{
		kind: kindTableSwitch, op: TABLESWITCH, arg: low, target: defaultTarget,
		sw: &switchPayload{targets: append([]*Label(nil), targets...)},
	})
}

// LookupSwitch appends a lookupswitch. keys and targets are corresponding
// pairs, and keys must be strictly increasing as required by the class format.
func (c *Code) LookupSwitch(defaultTarget *Label, keys []int32, targets ...*Label) *Code {
	if !c.validLabel(defaultTarget) {
		return c
	}
	if len(keys) != len(targets) {
		c.fail("lookupswitch has %d keys and %d targets", len(keys), len(targets))
		return c
	}
	for index, target := range targets {
		if index > 0 && keys[index] <= keys[index-1] {
			c.fail("lookupswitch keys must be strictly increasing: key %d at index %d follows %d", keys[index], index, keys[index-1])
			return c
		}
		if !c.validLabel(target) {
			return c
		}
	}
	return c.appendInsn(instruction{
		kind: kindLookupSwitch, op: LOOKUPSWITCH, target: defaultTarget,
		sw: &switchPayload{keys: append([]int32(nil), keys...), targets: append([]*Label(nil), targets...)},
	})
}

// Catch adds an exception-table entry. catchClass is an internal class name;
// use an empty string for a finally/all-exceptions handler. The protected range
// is [start,end), and all labels must be bound before assembly.
func (c *Code) Catch(start, end, handler *Label, catchClass string) *Code {
	if len(c.handlers) >= math.MaxUint16 {
		c.fail("exception_table_length exceeds 65535")
		return c
	}
	if !c.validLabel(start) || !c.validLabel(end) || !c.validLabel(handler) {
		return c
	}
	var catchType uint16
	if catchClass != "" {
		if err := validateInternalName(catchClass); err != nil {
			c.fail("catch type %q: %v", catchClass, err)
			return c
		}
		var err error
		catchType, err = c.pool.Class(catchClass)
		if err != nil {
			c.fail("catch type %q: %v", catchClass, err)
			return c
		}
	}
	c.handlers = append(c.handlers, exceptionHandler{start: start, end: end, handler: handler, catchType: catchType})
	return c
}

// Line records a source line at a symbolic bytecode position.
func (c *Code) Line(at *Label, line uint16) *Code {
	if !c.validLabel(at) {
		return c
	}
	if line == 0 {
		c.fail("line number must be positive")
		return c
	}
	if len(c.lines) >= math.MaxUint16 {
		c.fail("line_number_table_length exceeds 65535")
		return c
	}
	if c.lineName == 0 {
		var err error
		c.lineName, err = c.pool.UTF8("LineNumberTable")
		if err != nil {
			c.fail("LineNumberTable attribute name: %v", err)
			return c
		}
	}
	c.lines = append(c.lines, lineNumber{at: at, line: line})
	return c
}

// Local records one LocalVariableTable range. The range is [start,end).
func (c *Code) Local(start, end *Label, name, descriptor string, index uint16) *Code {
	if !c.validLabel(start) || !c.validLabel(end) {
		return c
	}
	if name == "" {
		c.fail("local variable name is empty")
		return c
	}
	width, err := fieldDescriptorWords(descriptor)
	if err != nil {
		c.fail("local variable %q: %v", name, err)
		return c
	}
	if int(index)+width > math.MaxUint16 {
		c.fail("local variable %q index %d with width %d exceeds 65535", name, index, width)
		return c
	}
	if len(c.locals) >= math.MaxUint16 {
		c.fail("local_variable_table_length exceeds 65535")
		return c
	}
	nameIndex, err := c.pool.UTF8(name)
	if err != nil {
		c.fail("local variable name %q: %v", name, err)
		return c
	}
	descriptorIndex, err := c.pool.UTF8(descriptor)
	if err != nil {
		c.fail("local variable descriptor %q: %v", descriptor, err)
		return c
	}
	if c.localName == 0 {
		c.localName, err = c.pool.UTF8("LocalVariableTable")
		if err != nil {
			c.fail("LocalVariableTable attribute name: %v", err)
			return c
		}
	}
	c.locals = append(c.locals, localVariable{start: start, end: end, name: nameIndex, descriptor: descriptorIndex, index: index})
	return c
}

// AddFrame records a full StackMapTable verification frame at label at (required
// for bytecode version >= 50 with branches or exception handlers). Callers omit
// the implicit frame at offset 0 unless a branch/handler explicitly targets it.
func (c *Code) AddFrame(at *Label, locals, stack []VerificationType) *Code {
	if !c.validLabel(at) {
		return c
	}
	encodeItems := func(items []VerificationType, role string) ([]encodedVerifyItem, bool) {
		if len(items) > math.MaxUint16 {
			c.fail("stack map %s count %d exceeds 65535", role, len(items))
			return nil, false
		}
		out := make([]encodedVerifyItem, len(items))
		for i, item := range items {
			switch item.Tag {
			case VerifyTop, VerifyInt, VerifyFloat, VerifyDouble, VerifyLong, VerifyNull, VerifyUninitializedThis:
				out[i] = encodedVerifyItem{tag: item.Tag}
			case VerifyObject:
				cpIdx, err := c.pool.Class(item.Class)
				if err != nil {
					c.fail("stack map %s[%d] class %q: %v", role, i, item.Class, err)
					return nil, false
				}
				out[i] = encodedVerifyItem{tag: item.Tag, cpIndex: cpIdx}
			case VerifyUninitialized:
				if !c.validLabel(item.NewAt) {
					return nil, false
				}
				out[i] = encodedVerifyItem{tag: item.Tag, newAt: item.NewAt}
			default:
				c.fail("stack map %s[%d] has invalid verification tag %d", role, i, item.Tag)
				return nil, false
			}
		}
		return out, true
	}
	encLocals, ok := encodeItems(locals, "locals")
	if !ok {
		return c
	}
	encStack, ok := encodeItems(stack, "stack")
	if !ok {
		return c
	}
	if c.stackMapName == 0 {
		var err error
		c.stackMapName, err = c.pool.UTF8("StackMapTable")
		if err != nil {
			c.fail("StackMapTable attribute name: %v", err)
			return c
		}
	}
	c.frames = append(c.frames, stackFrameEntry{at: at, locals: encLocals, stack: encStack})
	return c
}

// SetMaxStack requires the calculated maximum stack to equal value.
func (c *Code) SetMaxStack(value uint16) *Code { c.maxStack = &value; return c }

// SetMaxLocals requires value to be at least the descriptor/local-instruction
// requirement. This permits reserving otherwise unused locals explicitly.
func (c *Code) SetMaxLocals(value uint16) *Code { c.maxLocals = &value; return c }

func localOpcode(kind LocalKind, load bool) (Opcode, bool) {
	loads := [...]Opcode{ILOAD, LLOAD, FLOAD, DLOAD, ALOAD}
	stores := [...]Opcode{ISTORE, LSTORE, FSTORE, DSTORE, ASTORE}
	if int(kind) >= len(loads) {
		return 0, false
	}
	if load {
		return loads[kind], true
	}
	return stores[kind], true
}

func localWidth(kind LocalKind) int {
	if kind == LongLocal || kind == DoubleLocal {
		return 2
	}
	return 1
}

func isConditional(op Opcode) bool {
	return op >= IFEQ && op <= IF_ACMPNE || op == IFNULL || op == IFNONNULL
}

func inverseConditional(op Opcode) Opcode {
	if op >= IFEQ && op <= IFLE {
		return IFEQ + ((op - IFEQ) ^ 1)
	}
	if op >= IF_ICMPEQ && op <= IF_ACMPNE {
		return IF_ICMPEQ + ((op - IF_ICMPEQ) ^ 1)
	}
	if op == IFNULL {
		return IFNONNULL
	}
	return IFNULL
}

func (i *instruction) size(pc int) int {
	switch i.kind {
	case kindSimple:
		return 1
	case kindByte:
		return 2
	case kindShort, kindCP:
		return 3
	case kindLocal:
		if i.arg <= 3 {
			return 1
		}
		if i.arg <= math.MaxUint8 {
			return 2
		}
		return 4
	case kindIInc:
		if i.arg <= math.MaxUint8 && i.arg2 >= math.MinInt8 && i.arg2 <= math.MaxInt8 {
			return 3
		}
		return 6
	case kindLDC:
		if i.arg <= math.MaxUint8 {
			return 2
		}
		return 3
	case kindBranch:
		if i.expanded {
			return 8
		}
		if i.wideBranch {
			return 5
		}
		return 3
	case kindInvokeInterface, kindInvokeDynamic:
		return 5
	case kindTableSwitch:
		padding := (4 - (pc+1)%4) % 4
		return 1 + padding + 12 + 4*len(i.sw.targets)
	case kindLookupSwitch:
		padding := (4 - (pc+1)%4) % 4
		return 1 + padding + 8 + 8*len(i.sw.targets)
	default:
		return 0
	}
}

type assembledCode struct {
	bytes               []byte
	maxStack, maxLocals uint16
	handlers            []assembledHandler
	lines               []assembledLine
	locals              []assembledLocal
	stackMapPayload     []byte
	lineName            uint16
	localName           uint16
	stackMapName        uint16
}

type assembledHandler struct {
	start, end, handler uint16
	catchType           uint16
}

type assembledLine struct {
	start uint16
	line  uint16
}

type assembledLocal struct {
	start, length    uint16
	name, descriptor uint16
	index            uint16
}

type codeAssembleScratch struct {
	labelPC     []int
	insnPC      []int
	insnNodeIdx []int
	depths      []int
	queue       []int
}

const maxPooledCodeScratchCap = 16384

var codeAssembleScratchPool = sync.Pool{
	New: func() any { return &codeAssembleScratch{} },
}

func getCodeAssembleScratch() *codeAssembleScratch {
	return codeAssembleScratchPool.Get().(*codeAssembleScratch)
}

func putCodeAssembleScratch(s *codeAssembleScratch) {
	if cap(s.labelPC) > maxPooledCodeScratchCap {
		s.labelPC = nil
	}
	if cap(s.insnPC) > maxPooledCodeScratchCap {
		s.insnPC = nil
	}
	if cap(s.insnNodeIdx) > maxPooledCodeScratchCap {
		s.insnNodeIdx = nil
	}
	if cap(s.depths) > maxPooledCodeScratchCap {
		s.depths = nil
	}
	if cap(s.queue) > maxPooledCodeScratchCap {
		s.queue = nil
	}
	codeAssembleScratchPool.Put(s)
}

func labelPCAt(labelPC []int, label *Label) (int, bool) {
	if label == nil || label.id < 0 || label.id >= len(labelPC) {
		return 0, false
	}
	pc := labelPC[label.id]
	return pc, pc >= 0
}

func findInstructionIndex(pcs []int, pc int) (int, bool) {
	idx := sort.SearchInts(pcs, pc)
	if idx < len(pcs) && pcs[idx] == pc {
		return idx, true
	}
	return -1, false
}

func (c *Code) assemble(descriptor string, access uint16) (*assembledCode, error) {
	if c == nil {
		return nil, fmt.Errorf("nil Code")
	}
	if c.err != nil {
		return nil, c.err
	}
	scratch := getCodeAssembleScratch()
	defer putCodeAssembleScratch(scratch)

	labelPC, insnPC, codeLength, err := c.layout(scratch)
	if err != nil {
		return nil, err
	}
	if codeLength == 0 {
		return nil, fmt.Errorf("Code attribute has empty code")
	}
	if codeLength > 65535 {
		return nil, fmt.Errorf("code_length %d exceeds 65535", codeLength)
	}
	maxStack, maxLocals, err := c.calculateFrames(descriptor, access, labelPC, insnPC, scratch)
	if err != nil {
		return nil, err
	}
	if c.maxStack != nil && *c.maxStack != maxStack {
		return nil, fmt.Errorf("explicit max_stack %d does not equal calculated %d", *c.maxStack, maxStack)
	}
	if c.maxLocals != nil {
		if *c.maxLocals < maxLocals {
			return nil, fmt.Errorf("explicit max_locals %d is less than required %d", *c.maxLocals, maxLocals)
		}
		maxLocals = *c.maxLocals
	}
	out := &byteWriter{data: make([]byte, 0, codeLength)}
	insnIndex := 0
	for ni := range c.nodes {
		if c.nodes[ni].label != nil {
			continue
		}
		pc := insnPC[insnIndex]
		if err := c.writeInstruction(out, &c.nodes[ni].insn, pc, labelPC); err != nil {
			return nil, err
		}
		insnIndex++
	}
	if len(out.data) != codeLength {
		return nil, fmt.Errorf("internal assembler length mismatch: wrote %d, laid out %d", len(out.data), codeLength)
	}
	var handlers []assembledHandler
	if len(c.handlers) > 0 {
		handlers = make([]assembledHandler, len(c.handlers))
		for i, handler := range c.handlers {
			start, ok1 := labelPCAt(labelPC, handler.start)
			end, ok2 := labelPCAt(labelPC, handler.end)
			entry, ok3 := labelPCAt(labelPC, handler.handler)
			if !ok1 || !ok2 || !ok3 {
				return nil, fmt.Errorf("exception table entry %d contains an unbound label", i)
			}
			if start >= end {
				return nil, fmt.Errorf("exception table entry %d has empty or reversed range [%d,%d)", i, start, end)
			}
			if end > codeLength || entry >= codeLength {
				return nil, fmt.Errorf("exception table entry %d is outside code_length %d", i, codeLength)
			}
			handlers[i] = assembledHandler{uint16(start), uint16(end), uint16(entry), handler.catchType}
		}
	}
	var lines []assembledLine
	if len(c.lines) > 0 {
		lines = make([]assembledLine, len(c.lines))
		for i, line := range c.lines {
			pc, ok := labelPCAt(labelPC, line.at)
			if !ok {
				return nil, fmt.Errorf("line number entry %d contains an unbound label", i)
			}
			if pc >= codeLength {
				return nil, fmt.Errorf("line number entry %d is outside code_length %d", i, codeLength)
			}
			lines[i] = assembledLine{start: uint16(pc), line: line.line}
		}
	}
	var locals []assembledLocal
	if len(c.locals) > 0 {
		locals = make([]assembledLocal, len(c.locals))
		for i, local := range c.locals {
			start, ok1 := labelPCAt(labelPC, local.start)
			end, ok2 := labelPCAt(labelPC, local.end)
			if !ok1 || !ok2 {
				return nil, fmt.Errorf("local variable entry %d contains an unbound label", i)
			}
			if start >= end || end > codeLength {
				return nil, fmt.Errorf("local variable entry %d has invalid range [%d,%d) for code_length %d", i, start, end, codeLength)
			}
			locals[i] = assembledLocal{start: uint16(start), length: uint16(end - start), name: local.name, descriptor: local.descriptor, index: local.index}
		}
	}
	var stackMapPayload []byte
	if len(c.frames) > 0 {
		type resolvedStackFrame struct {
			pc   int
			body []byte
		}
		writeVerifyItems := func(dst *byteWriter, items []encodedVerifyItem, frameIndex int) error {
			dst.u2(uint16(len(items)))
			for _, item := range items {
				dst.u1(byte(item.tag))
				switch item.tag {
				case VerifyObject:
					dst.u2(item.cpIndex)
				case VerifyUninitialized:
					newPC, ok := labelPCAt(labelPC, item.newAt)
					if !ok {
						return fmt.Errorf("stack map frame %d has unbound uninitialized label", frameIndex)
					}
					if newPC < 0 || newPC >= codeLength {
						return fmt.Errorf("stack map frame %d uninitialized offset %d outside code_length %d", frameIndex, newPC, codeLength)
					}
					dst.u2(uint16(newPC))
				}
			}
			return nil
		}
		resolvedFrames := make([]resolvedStackFrame, 0, len(c.frames))
		for i, frame := range c.frames {
			pc, ok := labelPCAt(labelPC, frame.at)
			if !ok {
				return nil, fmt.Errorf("stack map frame %d contains an unbound target label", i)
			}
			if pc < 0 || pc >= codeLength {
				return nil, fmt.Errorf("stack map frame %d offset %d outside code_length %d", i, pc, codeLength)
			}
			var bw byteWriter
			if err := writeVerifyItems(&bw, frame.locals, i); err != nil {
				return nil, err
			}
			if err := writeVerifyItems(&bw, frame.stack, i); err != nil {
				return nil, err
			}
			resolvedFrames = append(resolvedFrames, resolvedStackFrame{pc: pc, body: bw.data})
		}
		sort.SliceStable(resolvedFrames, func(i, j int) bool {
			return resolvedFrames[i].pc < resolvedFrames[j].pc
		})
		dedup := make([]resolvedStackFrame, 0, len(resolvedFrames))
		for _, rf := range resolvedFrames {
			if len(dedup) > 0 && dedup[len(dedup)-1].pc == rf.pc {
				if !bytes.Equal(dedup[len(dedup)-1].body, rf.body) {
					return nil, fmt.Errorf("conflicting stack map frames at bytecode offset %d", rf.pc)
				}
				continue
			}
			dedup = append(dedup, rf)
		}
		if len(dedup) > math.MaxUint16 {
			return nil, fmt.Errorf("stack_map_table_length %d exceeds 65535", len(dedup))
		}
		var sm byteWriter
		sm.u2(uint16(len(dedup)))
		prevPC := -1
		for _, rf := range dedup {
			offsetDelta := rf.pc - prevPC - 1
			sm.u1(255)
			sm.u2(uint16(offsetDelta))
			sm.bytes(rf.body)
			prevPC = rf.pc
		}
		stackMapPayload = sm.data
	}
	return &assembledCode{
		bytes: out.data, maxStack: maxStack, maxLocals: maxLocals,
		handlers: handlers, lines: lines, locals: locals, stackMapPayload: stackMapPayload,
		lineName: c.lineName, localName: c.localName, stackMapName: c.stackMapName,
	}, nil
}

func (c *Code) layout(scratch *codeAssembleScratch) ([]int, []int, int, error) {
	if cap(scratch.labelPC) < c.nextLabel {
		scratch.labelPC = make([]int, c.nextLabel)
	}
	labelPC := scratch.labelPC[:c.nextLabel]
	if cap(scratch.insnPC) < c.insnCount {
		scratch.insnPC = make([]int, c.insnCount)
	}
	insnPC := scratch.insnPC[:c.insnCount]

	for pass := 0; pass <= len(c.nodes)+1; pass++ {
		for i := range labelPC {
			labelPC[i] = -1
		}
		insnIndex := 0
		pc := 0
		hasControl := false
		for ni := range c.nodes {
			if lbl := c.nodes[ni].label; lbl != nil {
				labelPC[lbl.id] = pc
			} else {
				insn := &c.nodes[ni].insn
				insnPC[insnIndex] = pc
				insnIndex++
				pc += insn.size(pc)
				if insn.kind == kindBranch || insn.kind == kindTableSwitch || insn.kind == kindLookupSwitch {
					hasControl = true
				}
			}
		}
		if !hasControl {
			return labelPC, insnPC, pc, nil
		}
		changed := false
		insnIndex = 0
		for ni := range c.nodes {
			if c.nodes[ni].label != nil {
				continue
			}
			insn := &c.nodes[ni].insn
			if insn.kind == kindBranch {
				target, ok := labelPCAt(labelPC, insn.target)
				if !ok {
					return nil, nil, 0, fmt.Errorf("branch at instruction %d targets unbound label %d", insnIndex, insn.target.id)
				}
				offset := target - insnPC[insnIndex]
				if offset < math.MinInt16 || offset > math.MaxInt16 {
					if insn.op == GOTO && !insn.wideBranch {
						insn.wideBranch, changed = true, true
					} else if isConditional(insn.op) && !insn.expanded {
						insn.expanded, changed = true, true
					}
				}
			} else if insn.kind == kindTableSwitch || insn.kind == kindLookupSwitch {
				if _, ok := labelPCAt(labelPC, insn.target); !ok {
					return nil, nil, 0, fmt.Errorf("switch at instruction %d targets unbound label %d", insnIndex, insn.target.id)
				}
				for _, target := range insn.sw.targets {
					if _, ok := labelPCAt(labelPC, target); !ok {
						return nil, nil, 0, fmt.Errorf("switch at instruction %d targets unbound label %d", insnIndex, target.id)
					}
				}
			}
			insnIndex++
		}
		if !changed {
			if err := c.validateControlTargets(labelPC, insnPC); err != nil {
				return nil, nil, 0, err
			}
			return labelPC, insnPC, pc, nil
		}
	}
	return nil, nil, 0, fmt.Errorf("branch layout did not converge")
}

func (c *Code) validateControlTargets(labelPC []int, instructionPCs []int) error {
	validate := func(kind, role string, label *Label) error {
		pc, _ := labelPCAt(labelPC, label)
		if _, ok := findInstructionIndex(instructionPCs, pc); !ok {
			return fmt.Errorf("%s %s label %d at offset %d is not an instruction", kind, role, label.id, pc)
		}
		return nil
	}
	for ni := range c.nodes {
		if c.nodes[ni].label != nil {
			continue
		}
		insn := &c.nodes[ni].insn
		switch insn.kind {
		case kindBranch:
			if err := validate("branch", "target", insn.target); err != nil {
				return err
			}
		case kindTableSwitch:
			if err := validate("tableswitch", "default target", insn.target); err != nil {
				return err
			}
			for index, target := range insn.sw.targets {
				if err := validate("tableswitch", fmt.Sprintf("case target %d", index), target); err != nil {
					return err
				}
			}
		case kindLookupSwitch:
			if err := validate("lookupswitch", "default target", insn.target); err != nil {
				return err
			}
			for index, target := range insn.sw.targets {
				if err := validate("lookupswitch", fmt.Sprintf("key %d target", insn.sw.keys[index]), target); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func compactLocalOpcodeBase(op Opcode) byte {
	switch op {
	case ILOAD:
		return 0x1a
	case LLOAD:
		return 0x1e
	case FLOAD:
		return 0x22
	case DLOAD:
		return 0x26
	case ALOAD:
		return 0x2a
	case ISTORE:
		return 0x3b
	case LSTORE:
		return 0x3f
	case FSTORE:
		return 0x43
	case DSTORE:
		return 0x47
	case ASTORE:
		return 0x4b
	default:
		return 0
	}
}

func (c *Code) writeInstruction(out *byteWriter, i *instruction, pc int, labelPC []int) error {
	switch i.kind {
	case kindSimple:
		out.u1(byte(i.op))
	case kindByte:
		out.u1(byte(i.op))
		out.u1(byte(i.arg))
	case kindShort:
		out.u1(byte(i.op))
		out.i2(int16(i.arg))
	case kindCP:
		out.u1(byte(i.op))
		out.u2(uint16(i.arg))
	case kindLocal:
		if i.arg <= 3 {
			out.u1(compactLocalOpcodeBase(i.op) + byte(i.arg))
		} else if i.arg <= math.MaxUint8 {
			out.u1(byte(i.op))
			out.u1(byte(i.arg))
		} else {
			out.u1(byte(WIDE))
			out.u1(byte(i.op))
			out.u2(uint16(i.arg))
		}
	case kindIInc:
		if i.arg <= math.MaxUint8 && i.arg2 >= math.MinInt8 && i.arg2 <= math.MaxInt8 {
			out.u1(byte(IINC))
			out.u1(byte(i.arg))
			out.u1(byte(int8(i.arg2)))
		} else {
			out.u1(byte(WIDE))
			out.u1(byte(IINC))
			out.u2(uint16(i.arg))
			out.i2(int16(i.arg2))
		}
	case kindLDC:
		if i.arg <= math.MaxUint8 {
			out.u1(byte(LDC))
			out.u1(byte(i.arg))
		} else {
			out.u1(byte(LDC_W))
			out.u2(uint16(i.arg))
		}
	case kindBranch:
		target := labelPC[i.target.id]
		if i.expanded {
			out.u1(byte(inverseConditional(i.op)))
			out.i2(8)
			out.u1(byte(GOTO_W))
			out.i4(int32(target - (pc + 3)))
		} else if i.wideBranch {
			out.u1(byte(GOTO_W))
			out.i4(int32(target - pc))
		} else {
			offset := target - pc
			if offset < math.MinInt16 || offset > math.MaxInt16 {
				return fmt.Errorf("internal short branch overflow: %d", offset)
			}
			out.u1(byte(i.op))
			out.i2(int16(offset))
		}
	case kindInvokeInterface:
		out.u1(byte(INVOKEINTERFACE))
		out.u2(uint16(i.arg))
		out.u1(byte(i.arg2))
		out.u1(0)
	case kindInvokeDynamic:
		out.u1(byte(INVOKEDYNAMIC))
		out.u2(uint16(i.arg))
		out.u1(0)
		out.u1(0)
	case kindTableSwitch:
		out.u1(byte(TABLESWITCH))
		for padding := (4 - (pc+1)%4) % 4; padding > 0; padding-- {
			out.u1(0)
		}
		out.i4(int32(labelPC[i.target.id] - pc))
		out.i4(i.arg)
		out.i4(int32(int64(i.arg) + int64(len(i.sw.targets)) - 1))
		for _, target := range i.sw.targets {
			out.i4(int32(labelPC[target.id] - pc))
		}
	case kindLookupSwitch:
		out.u1(byte(LOOKUPSWITCH))
		for padding := (4 - (pc+1)%4) % 4; padding > 0; padding-- {
			out.u1(0)
		}
		out.i4(int32(labelPC[i.target.id] - pc))
		out.i4(int32(len(i.sw.keys)))
		for index, key := range i.sw.keys {
			out.i4(key)
			out.i4(int32(labelPC[i.sw.targets[index].id] - pc))
		}
	default:
		return fmt.Errorf("unknown internal instruction kind %d", i.kind)
	}
	return nil
}
