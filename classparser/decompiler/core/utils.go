package core

import (
	"encoding/binary"
	"fmt"

	"reflect"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/log"
)

func GetTypeSize(typ types.JavaType) int {
	funCtx := &class_context.ClassContext{}
	typStr := typ.String(funCtx)
	if typStr == types.NewJavaPrimer(types.JavaLong).String(funCtx) || typStr == types.NewJavaPrimer(types.JavaDouble).String(funCtx) {
		return 2
	} else {
		return 1
	}
}

// LocalAccess describes the JVM local-slot operation independently of its encoding.
// Slot is -1 for an operand-encoded index; Width is the number of JVM slots.
type LocalAccess struct {
	Read, Write bool
	Slot, Width int
	Wide        bool
}

var localAccessTable = func() [256]LocalAccess {
	var table [256]LocalAccess
	for category, base := range []int{OP_ILOAD, OP_LLOAD, OP_FLOAD, OP_DLOAD, OP_ALOAD} {
		width := 1
		if category == 1 || category == 3 {
			width = 2
		}
		table[base] = LocalAccess{Read: true, Slot: -1, Width: width, Wide: true}
		table[OP_ISTORE+category] = LocalAccess{Write: true, Slot: -1, Width: width, Wide: true}
		for slot := 0; slot < 4; slot++ {
			table[OP_ILOAD_0+category*4+slot] = LocalAccess{Read: true, Slot: slot, Width: width}
			table[OP_ISTORE_0+category*4+slot] = LocalAccess{Write: true, Slot: slot, Width: width}
		}
	}
	table[OP_IINC] = LocalAccess{Read: true, Write: true, Slot: -1, Width: 1, Wide: true}
	table[OP_RET] = LocalAccess{Read: true, Slot: -1, Width: 1, Wide: true}
	return table
}()

func LocalAccessOf(opcode int) LocalAccess {
	if opcode < 0 || opcode >= len(localAccessTable) {
		return LocalAccess{}
	}
	return localAccessTable[opcode]
}

func localSlot(code *OpCode, read bool) int {
	if code == nil || code.Instr == nil {
		return -1
	}
	access := LocalAccessOf(code.Instr.OpCode)
	if (read && !access.Read) || (!read && !access.Write) {
		return -1
	}
	if code.IsWide {
		if !access.Wide || len(code.Data) < 2 {
			return -1
		}
		return int(binary.BigEndian.Uint16(code.Data))
	}
	if access.Slot >= 0 {
		return access.Slot
	}
	if len(code.Data) == 0 {
		return -1
	}
	return int(code.Data[0])
}
func GetRetrieveIdx(code *OpCode) int { return localSlot(code, true) }
func GetStoreIdx(code *OpCode) int    { return localSlot(code, false) }

// StoreSlotFromRaw returns the local variable slot written by a raw decoded
// store instruction, matching GetStoreIdx without requiring an *OpCode.
func StoreSlotFromRaw(opcode int, isWide bool, data []byte) int {
	access := LocalAccessOf(opcode)
	if !access.Write {
		return -1
	}
	if isWide {
		if !access.Wide || len(data) < 2 {
			return -1
		}
		return int(binary.BigEndian.Uint16(data))
	}
	if access.Slot >= 0 {
		return access.Slot
	}
	if len(data) == 0 {
		return -1
	}
	return int(data[0])
}
func GetReverseOp(op string) string {
	switch op {
	case values.EQ:
		return NE
	case NE:
		return EQ
	case LT:
		return GTE
	case GTE:
		return LT
	case GT:
		return LTE
	case LTE:
		return GT
	default:
		return EQ
	}
}
func GetNotOp(code *OpCode) string {
	op := GetOp(code)
	switch op {
	case EQ:
		return NE
	case NE:
		return EQ
	case LT:
		return GTE
	case GTE:
		return LT
	case GT:
		return LTE
	case LTE:
		return GT
	default:
		return NE
	}
}
func GetOp(code *OpCode) string {
	switch code.Instr.OpCode {
	case OP_IF_ICMPEQ, OP_IF_ACMPEQ:
		return EQ
	case OP_IF_ICMPLT:
		return LT
	case OP_IF_ICMPGE:
		return GTE
	case OP_IF_ICMPGT:
		return GT
	case OP_IF_ICMPNE, OP_IF_ACMPNE:
		return NE
	case OP_IF_ICMPLE:
		return LTE
	case OP_IFEQ:
		return EQ
	case OP_IFNE:
		return NE
	case OP_IFLE:
		return LTE
	case OP_IFLT:
		return LT
	case OP_IFGE:
		return GTE
	case OP_IFGT:
		return GT
	default:
		return NE
	}
}
func Convert2bytesToInt(data []byte) uint16 {
	b1 := uint16(data[0])
	b2 := uint16(data[1])
	return ((b1 & 0xFF) << 8) | (b2 & 0xFF)
}
func Convert4bytesToInt(data []byte) uint32 {
	return binary.BigEndian.Uint32(data)
}

func WalkGraph[T comparable](node T, next func(T) ([]T, error)) error {
	if reflect.ValueOf(node).IsNil() {
		return nil
	}
	// Stack-backed LIFO DFS stack and inline small visited array avoid heap
	// allocations on the common small graphs while preserving exact LIFO
	// traversal order and promoting seamlessly to a map above 8 distinct nodes.
	var stackBuf [16]T
	stack := append(stackBuf[:0], node)
	var smallVisited [8]T
	smallN := 0
	var visited map[T]struct{}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if visited != nil {
			if _, ok := visited[current]; ok {
				continue
			}
			visited[current] = struct{}{}
		} else {
			seen := false
			for i := 0; i < smallN; i++ {
				if smallVisited[i] == current {
					seen = true
					break
				}
			}
			if seen {
				continue
			}
			if smallN < len(smallVisited) {
				smallVisited[smallN] = current
				smallN++
			} else {
				visited = make(map[T]struct{}, 16)
				for i := 0; i < smallN; i++ {
					visited[smallVisited[i]] = struct{}{}
				}
				visited[current] = struct{}{}
			}
		}
		n, err := next(current)
		if err != nil {
			return err
		}
		stack = append(stack, n...)
	}
	return nil
}

// walkOpCodes traverses an *OpCode graph in the exact LIFO DFS order of
// WalkGraph[*OpCode]. When limit > 0, nodes with Id in [0, limit) are tracked
// in a dense bitset (stack-backed up to 256 IDs) instead of a pointer hash map,
// falling back seamlessly to an overflow map for any out-of-range ID.
func walkOpCodes(root *OpCode, limit int, next func(*OpCode) ([]*OpCode, error)) error {
	if root == nil {
		return nil
	}
	if limit <= 0 {
		return WalkGraph[*OpCode](root, next)
	}
	var stackBuf [16]*OpCode
	stack := append(stackBuf[:0], root)
	var inlineBits [4]uint64
	var bits []uint64
	words := (limit + 63) / 64
	if words <= len(inlineBits) {
		bits = inlineBits[:words]
	} else {
		bits = make([]uint64, words)
	}
	var overflow map[*OpCode]struct{}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if current != nil && uint(current.Id) < uint(limit) {
			word := uint(current.Id) >> 6
			mask := uint64(1) << (uint(current.Id) & 63)
			if bits[word]&mask != 0 {
				continue
			}
			bits[word] |= mask
		} else {
			if overflow != nil {
				if _, ok := overflow[current]; ok {
					continue
				}
			} else {
				overflow = make(map[*OpCode]struct{}, 4)
			}
			overflow[current] = struct{}{}
		}
		n, err := next(current)
		if err != nil {
			return err
		}
		stack = append(stack, n...)
	}
	return nil
}

func StatementsString(statements []statements.Statement, funcCtx *class_context.ClassContext) string {
	var res strings.Builder
	for _, statement := range statements {
		res.WriteString(statement.String(funcCtx))
	}
	return res.String()
}

func VisitBody(raw statements.Statement, f func(statement statements.Statement) statements.Statement) statements.Statement {
	switch ret := raw.(type) {
	case *statements.SwitchStatement:
		for _, item := range ret.Cases {
			for i, bodyItem := range item.Body {
				item.Body[i] = VisitBody(bodyItem, f)
			}
		}
		return ret
	case *statements.IfStatement:
		for i, bodyItem := range ret.IfBody {
			ret.IfBody[i] = VisitBody(bodyItem, f)
		}
		for i, bodyItem := range ret.ElseBody {
			ret.ElseBody[i] = VisitBody(bodyItem, f)
		}
		return ret
	case *statements.ForStatement:
		for i, bodyItem := range ret.SubStatements {
			ret.SubStatements[i] = VisitBody(bodyItem, f)
		}
		return ret
	default:
		return f(ret)
	}
}

func LinkOpcode(src, target *OpCode) {
	target.Source = append(target.Source, src)
	src.Target = append(src.Target, target)
}

func SplitPackageClassName(s string) (string, string) {
	splits := strings.Split(s, ".")
	if len(splits) > 0 {
		return strings.Join(splits[:len(splits)-1], "."), splits[len(splits)-1]
	}
	log.Errorf("split package name and class name failed: %v", s)
	return "", ""
}

//
//func GetShortName(ctx *class_context.ClassContext, name string) string {
//	libs := append(ctx.BuildInLibs, ctx.ClassName)
//	for _, lib := range libs {
//		pkg, className := SplitPackageClassName(lib)
//		fpkg, fclassName := SplitPackageClassName(name)
//		if fpkg == pkg && (className == "*" || fclassName == className) {
//			return fclassName
//		}
//	}
//	return name
//}

func NodesToStatements(nodes []*Node) []statements.Statement {
	var result []statements.Statement
	for _, item := range nodes {
		result = append(result, item.Statement)
	}
	return result
}

func CutNode(src, target *Node) func() {
	for i, item := range src.Next {
		if item == target {
			src.Next = append(src.Next[:i], src.Next[i+1:]...)
			break
		}
	}
	for i, item := range target.Source {
		if item == src {
			target.Source = append(target.Source[:i], target.Source[i+1:]...)
			break
		}
	}
	return func() {
		src.Next = append(src.Next, target)
		target.Source = append(target.Source, src)
	}
}

func GraphToList(code *OpCode) []*OpCode {
	res := []*OpCode{}
	WalkGraph[*OpCode](code, func(code *OpCode) ([]*OpCode, error) {
		res = append(res, code)
		return code.Target, nil
	})
	return res
}

func NodeFilter(nodes []*Node, f func(*Node) bool) []*Node {
	var res []*Node
	for _, node := range nodes {
		if f(node) {
			res = append(res, node)
		}
	}
	return res
}

func IsPopInstr(opcode int) bool {
	switch opcode {
	case OP_ISTORE, OP_ASTORE, OP_LSTORE, OP_DSTORE, OP_FSTORE, OP_ISTORE_0, OP_ASTORE_0, OP_LSTORE_0, OP_DSTORE_0, OP_FSTORE_0, OP_ISTORE_1, OP_ASTORE_1, OP_LSTORE_1, OP_DSTORE_1, OP_FSTORE_1, OP_ISTORE_2, OP_ASTORE_2, OP_LSTORE_2, OP_DSTORE_2, OP_FSTORE_2, OP_ISTORE_3, OP_ASTORE_3, OP_LSTORE_3, OP_DSTORE_3, OP_FSTORE_3, OP_NEWARRAY, OP_ANEWARRAY, OP_MULTIANEWARRAY, OP_ARRAYLENGTH, OP_AALOAD, OP_IALOAD, OP_BALOAD, OP_CALOAD, OP_FALOAD, OP_LALOAD, OP_DALOAD, OP_SALOAD, OP_AASTORE, OP_IASTORE, OP_BASTORE, OP_CASTORE, OP_FASTORE, OP_LASTORE, OP_DASTORE, OP_SASTORE, OP_LCMP, OP_DCMPG, OP_DCMPL, OP_FCMPG, OP_FCMPL, OP_LSUB, OP_ISUB, OP_DSUB, OP_FSUB, OP_LADD, OP_IADD, OP_FADD, OP_DADD, OP_IREM, OP_FREM, OP_LREM, OP_DREM, OP_IDIV, OP_FDIV, OP_DDIV, OP_LDIV, OP_IMUL, OP_DMUL, OP_FMUL, OP_LMUL, OP_LAND, OP_LOR, OP_LXOR, OP_ISHR, OP_ISHL, OP_LSHL, OP_LSHR, OP_IUSHR, OP_LUSHR, OP_IOR, OP_IAND, OP_IXOR, OP_I2B, OP_I2C, OP_I2D, OP_I2F, OP_I2L, OP_I2S, OP_L2D, OP_L2F, OP_L2I, OP_F2D, OP_F2I, OP_F2L, OP_D2F, OP_D2I, OP_D2L, OP_INSTANCEOF, OP_CHECKCAST, OP_INVOKESTATIC, OP_INVOKESPECIAL, OP_INVOKEINTERFACE, OP_INVOKEVIRTUAL, OP_IF_ACMPEQ, OP_IF_ACMPNE, OP_IF_ICMPLT, OP_IF_ICMPGE, OP_IF_ICMPGT, OP_IF_ICMPNE, OP_IF_ICMPEQ, OP_IF_ICMPLE, OP_IFNONNULL, OP_IFNULL, OP_IFEQ, OP_IFNE, OP_IFLE, OP_IFLT, OP_IFGT, OP_IFGE, OP_ATHROW, OP_IRETURN, OP_ARETURN, OP_LRETURN, OP_DRETURN, OP_FRETURN, OP_GETFIELD, OP_PUTFIELD, OP_SWAP, OP_POP, OP_POP2, OP_TABLESWITCH, OP_LOOKUPSWITCH, OP_DNEG, OP_FNEG, OP_LNEG, OP_INEG, OP_MONITORENTER:
		return true
	default:
		return false
	}
}

// OpcodeMergePoints uses immediate postdominance, not intersection of forward
// reachability. In a loop, both arms can reach an earlier loop header after
// visiting their real join; choosing that header loses the merged stack value.
// Analyze all conditions in one graph snapshot rather than walking the method
// again for every condition. Analysis-only exits never become value joins.
func OpcodeMergePoints(opcodes []*OpCode, root *OpCode) map[*OpCode]*OpCode {
	index := make(map[*OpCode]int, len(opcodes))
	totalEdges := 0
	for i, n := range opcodes {
		index[n] = i
		totalEdges += len(n.Target)
	}
	succs := make([][]int, len(opcodes))
	flat := make([]int, 0, totalEdges)
	for i, n := range opcodes {
		if len(n.Target) == 0 {
			continue
		}
		startOff := len(flat)
		for _, next := range n.Target {
			if j, ok := index[next]; ok {
				flat = append(flat, j)
			}
		}
		if len(flat) > startOff {
			succs[i] = flat[startOff:len(flat):len(flat)]
		}
	}
	start, ok := index[root]
	if !ok {
		return nil
	}
	ipdom, _ := computeImmediatePostDominators(len(opcodes), succs, []int{start})
	result := make(map[*OpCode]*OpCode)
	for i, n := range opcodes {
		if len(n.Target) == 2 && ipdom[i] >= 0 && ipdom[i] < len(opcodes) && ipdom[i] != i {
			result[n] = opcodes[ipdom[i]]
		}
	}
	return result
}

func CalcMergeOpcode(ifOpcode *OpCode) *OpCode {
	if ifOpcode == nil || len(ifOpcode.Target) != 2 {
		return nil
	}
	return OpcodeMergePoints(GraphToList(ifOpcode), ifOpcode)[ifOpcode]
}

func UnpackSoltValue(value values.JavaValue) values.JavaValue {
	if ref, ok := value.(*values.SlotValue); ok {
		return UnpackSoltValue(ref.GetValue())
	}
	return value
}
func GetRealValue(value values.JavaValue) values.JavaValue {
	if ref, ok := value.(*values.JavaRef); ok {
		// A ref with no backing value (e.g. a method parameter, which has no assigned source
		// value) IS its own real value. Recursing into a nil Val returned nil, so folding a
		// single-use temp that copies a parameter (`var2 = param; this.f = var2;`, the
		// `aload; astore; aload; putfield` idiom) replaced the use with nil and rendered an
		// empty right-hand side: `this.f = ;` (invalid Java -> whole method degraded to a stub).
		if ref.Val == nil {
			return ref
		}
		// Parameters are seeded with an empty-string placeholder value. Unwrapping a parameter
		// ref into that placeholder loses the variable name and renders empty, so stop at the ref.
		if cv, ok := ref.Val.(*values.CustomValue); ok && cv.Flag == "param_placeholder" {
			return ref
		}
		return GetRealValue(ref.Val)
	}
	if ref, ok := value.(*values.SlotValue); ok {
		if ref.GetValue() == nil {
			return ref
		}
		return GetRealValue(ref.GetValue())
	}
	return value
}

// keepDiscardedStackValue retains operations whose result is discarded by pop or pop2 when the
// operation has observable effects. JLS 14.8 limits which operations can render as expression
// statements.
func keepDiscardedStackValue(v values.JavaValue) bool {

	return !isSideEffectFreeDiscard(v)
}

// isSideEffectFreeDiscard reports whether evaluating v purely for its value has no observable side
// effect, so discarding it (a pop artifact) can be elided without changing program behavior. Covers
// bare local refs, constants, class/type refs, null, and field reads whose receiver chain is itself
// side-effect-free (`this.f`, `a.b.c`). Conservative: unknown shapes return false (kept).
func isSideEffectFreeDiscard(v values.JavaValue) bool {
	u := UnpackSoltValue(v)
	if u == values.JavaNull {
		return true
	}
	switch t := u.(type) {
	case *values.JavaRef, *values.JavaLiteral, *values.JavaClassValue:
		return true
	case *values.RefMember:
		// An ordinary field read on a proven nonnull receiver can be dropped when its value is
		// discarded. A volatile read or a possibly null receiver needs further proof.
		ref, ok := UnpackSoltValue(t.Object).(*values.JavaRef)
		return ok && ref.IsThis
	}
	return false
}

func IsSwitchOpcode(opcode int) bool {
	return opcode == OP_TABLESWITCH || opcode == OP_LOOKUPSWITCH
}
func DumpNodesToDotExp(code *Node) string {
	var visitor func(node *Node, visited map[*Node]bool, sb *strings.Builder)
	visitor = func(node *Node, visited map[*Node]bool, sb *strings.Builder) {
		if node == nil {
			return
		}
		if visited[node] {
			return
		}
		visited[node] = true
		toString := func(node *Node) string {
			//return strconv.Quote(node.Statement.String(&ClassContext{}))
			s := strings.Replace(node.Statement.String(&class_context.ClassContext{}), "\"", "", -1)
			s = strings.Replace(s, "\n", " ", -1)
			return s
		}
		for _, nextNode := range node.Next {
			sb.WriteString(fmt.Sprintf("  \"%d%s\" -> \"%d%s\";\n", node.Id, toString(node), nextNode.Id, toString(nextNode)))
			visitor(nextNode, visited, sb)
		}
	}
	var sb strings.Builder
	sb.WriteString("digraph G {\n")
	visited := make(map[*Node]bool)
	visitor(code, visited, &sb)
	sb.WriteString("}\n")
	println(sb.String())
	return sb.String()
}
