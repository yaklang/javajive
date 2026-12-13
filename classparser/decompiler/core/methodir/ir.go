package methodir

import (
	"bytes"
	"fmt"
	"strconv"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

// SnapshotVersion is the MethodIR schema version. It is constant for a built snapshot
// and does not change when the old printer mutates AST or opcode Target lists.
const SnapshotVersion uint64 = 3

type MethodID string
type BlockID uint32
type InstrID uint16
type ValueID uint32

type EdgeID struct {
	From         InstrID
	To           InstrID
	Kind         core.EdgeKind
	CaseValue    int32
	HandlerOrder int
}

// AppendString appends the canonical String() representation of e into dst.
func (e EdgeID) AppendString(dst []byte) []byte {
	dst = strconv.AppendUint(dst, uint64(e.From), 10)
	dst = append(dst, '>')
	dst = strconv.AppendUint(dst, uint64(e.To), 10)
	dst = append(dst, ':', 'k')
	dst = strconv.AppendUint(dst, uint64(e.Kind), 10)
	dst = append(dst, ':', 'c')
	dst = strconv.AppendInt(dst, int64(e.CaseValue), 10)
	dst = append(dst, ':', 'h')
	dst = strconv.AppendInt(dst, int64(e.HandlerOrder), 10)
	return dst
}

func (e EdgeID) String() string {
	var buf [64]byte
	return string(e.AppendString(buf[:0]))
}

func decimalWidth(v uint64) int {
	switch {
	case v < 10:
		return 1
	case v < 100:
		return 2
	case v < 1000:
		return 3
	case v < 10000:
		return 4
	case v < 100000:
		return 5
	default:
		n := 5
		for v >= 100000 {
			v /= 10
			n++
		}
		return n
	}
}

func compareUintLexTerm(a, b uint64, term byte) int {
	if a == b {
		return 0
	}
	if decimalWidth(a) == decimalWidth(b) {
		if a < b {
			return -1
		}
		return 1
	}
	var ba, bb [24]byte
	sa := strconv.AppendUint(ba[:0], a, 10)
	sb := strconv.AppendUint(bb[:0], b, 10)
	if term != 0 {
		sa = append(sa, term)
		sb = append(sb, term)
	}
	return bytes.Compare(sa, sb)
}

func compareIntLexTerm(a, b int64, term byte) int {
	if a == b {
		return 0
	}
	if a >= 0 && b >= 0 {
		return compareUintLexTerm(uint64(a), uint64(b), term)
	}
	if a < 0 && b >= 0 {
		return -1
	}
	if a >= 0 && b < 0 {
		return 1
	}
	var ba, bb [24]byte
	sa := strconv.AppendInt(ba[:0], a, 10)
	sb := strconv.AppendInt(bb[:0], b, 10)
	if term != 0 {
		sa = append(sa, term)
		sb = append(sb, term)
	}
	return bytes.Compare(sa, sb)
}

// CompareEdgeIDLex compares a and b in exact EdgeID.String() lexicographical
// order without heap allocations. Because every field terminator ('>' and ':')
// sorts strictly after '-' and '0'..'9', comparing only the first differing
// field with its terminator reproduces EdgeID.String() order identically.
func CompareEdgeIDLex(a, b EdgeID) int {
	if a.From != b.From {
		return compareUintLexTerm(uint64(a.From), uint64(b.From), '>')
	}
	if a.To != b.To {
		return compareUintLexTerm(uint64(a.To), uint64(b.To), ':')
	}
	if a.Kind != b.Kind {
		return compareUintLexTerm(uint64(a.Kind), uint64(b.Kind), ':')
	}
	if a.CaseValue != b.CaseValue {
		return compareIntLexTerm(int64(a.CaseValue), int64(b.CaseValue), ':')
	}
	return compareIntLexTerm(int64(a.HandlerOrder), int64(b.HandlerOrder), 0)
}

type MethodMeta struct {
	Limits     core.CodeLimits
	ClassName  string
	Name       string
	Descriptor string
	Bytecode   []byte
	IsStatic   bool
}

type ConstKind uint8

const (
	ConstNone ConstKind = iota
	ConstInt
	ConstLong
	ConstFloat
	ConstDouble
	ConstString
	ConstClass
)

type Const struct {
	Kind       ConstKind
	Int        int32
	Long       int64
	FloatBits  uint32
	DoubleBits uint64
	String     string
	Class      string
}

type SwitchCase struct {
	Key      int32
	TargetPC uint16
}

type Instr struct {
	ID        InstrID
	PC        uint16
	Opcode    int
	Name      string
	Wide      bool
	Data      []byte
	Local     int
	IincConst int32
	CPIndex   uint16
	Class     string
	Member    string
	Desc      string
	Const     Const
	Cases     []SwitchCase
	DefaultPC int32
	MayThrow  bool
	Result    ValueID
}

type Edge struct {
	ID           EdgeID
	From         InstrID
	To           InstrID
	Kind         core.EdgeKind
	CaseValue    int32
	HandlerOrder int
	CatchType    uint16
}

type Handler struct {
	Order      int
	StartPC    uint16
	EndPC      uint16
	HandlerPC  uint16
	CatchType  uint16
	CatchClass string
}

// CaughtClasses groups the source alternatives of each exception entry point.
func (m *MethodIR) CaughtClasses() map[uint16][]string {
	classes := make(map[uint16][]string)
	for _, h := range m.Handlers {
		names := classes[h.HandlerPC]
		if h.CatchType == 0 || h.CatchClass == "" || h.CatchClass == "java/lang/Throwable" {
			classes[h.HandlerPC] = []string{"java/lang/Throwable"}
		} else if len(names) == 0 || names[0] != "java/lang/Throwable" {
			classes[h.HandlerPC] = append(names, h.CatchClass)
		}
	}
	return classes
}

type Value struct {
	ID    ValueID
	Kind  string
	PC    uint16
	Slot  int
	Param int
}

type Block struct {
	ID       BlockID
	FirstPC  uint16
	InstrIDs []InstrID
}

// MethodIR is an immutable semantic snapshot copied from SemanticCFG.
type MethodIR struct {
	Limits     core.CodeLimits
	ID         MethodID
	Version    uint64
	ClassName  string
	Name       string
	Descriptor string
	IsStatic   bool
	Bytecode   []byte
	Blocks     []Block
	Instrs     []Instr
	Edges      []Edge
	Handlers   []Handler
	Values     []Value
	EntryPC    uint16
	instrIndex map[InstrID]int
	instrBlock []int
}

func (m *MethodIR) InstrByID(id InstrID) (Instr, bool) {
	p, ok := m.InstrPtrByID(id)
	if !ok {
		return Instr{}, false
	}
	return *p, true
}

func (m *MethodIR) InstrPtrByID(id InstrID) (*Instr, bool) {
	if m == nil || m.instrIndex == nil {
		return nil, false
	}
	i, ok := m.instrIndex[id]
	if !ok || i < 0 || i >= len(m.Instrs) {
		return nil, false
	}
	return &m.Instrs[i], true
}

func (m *MethodIR) BlockOf(pc InstrID) (Block, bool) {
	if m == nil {
		return Block{}, false
	}
	if len(m.instrBlock) == len(m.Instrs) && m.instrIndex != nil {
		if idx, ok := m.instrIndex[pc]; ok && idx >= 0 && idx < len(m.instrBlock) {
			bi := m.instrBlock[idx]
			if bi >= 0 && bi < len(m.Blocks) {
				return m.Blocks[bi], true
			}
		}
		return Block{}, false
	}
	for _, b := range m.Blocks {
		for _, id := range b.InstrIDs {
			if id == pc {
				return b, true
			}
		}
	}
	return Block{}, false
}

func KindName(k core.EdgeKind) string {
	switch k {
	case core.EdgeFallthrough:
		return "fallthrough"
	case core.EdgeTaken:
		return "taken"
	case core.EdgeCase:
		return "case"
	case core.EdgeDefault:
		return "default"
	case core.EdgeException:
		return "exception"
	default:
		return fmt.Sprintf("kind%d", k)
	}
}
