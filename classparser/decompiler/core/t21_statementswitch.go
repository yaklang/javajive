package core

import (
	"fmt"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// javac ends each non-fallthrough arm with a jump to the shared continuation.
// Guard retries target the dispatch loop, before all of the case bodies.
func patternMerge(ops []*OpCode, sw *OpCode) int {
	last := int(sw.SwitchDefaultOffset)
	if sw.SwitchJmpCase == nil {
		return -1
	}
	sw.SwitchJmpCase.ForEach(func(_ int, target int32) bool { last = max(last, int(target)); return true })
	merge := -1
	for _, op := range ops {
		if op.CurrentOffset <= sw.CurrentOffset || op.Instr.OpCode != OP_GOTO && op.Instr.OpCode != OP_GOTO_W {
			continue
		}
		target := ifBranchPC(op)
		if target >= last && target > int(op.CurrentOffset) && (merge < 0 || target < merge) {
			merge = target
		}
	}
	return merge
}

type patternStatements struct {
	prefix                   []string
	declared, referenceTypes map[int]string
	selector, restart        int
}

func patternPrefix(d *Decompiler, ops []*OpCode, selector, restart int, declared, referenceTypes map[int]string) (*patternStatements, string, bool) {
	n := len(ops)
	if n < 3 || GetStoreIdx(ops[n-3]) != selector || ops[n-2].Instr.OpCode != OP_ICONST_0 || GetStoreIdx(ops[n-1]) != restart {
		return nil, "", false
	}
	ops = ops[:n-3]
	n = len(ops)
	if n >= 3 && ops[n-3].Instr.OpCode == OP_DUP && isRequireNonNull(d, ops[n-2]) && ops[n-1].Instr.OpCode == OP_POP {
		ops = ops[:n-3]
	}
	st := &patternStatements{declared: declared, referenceTypes: referenceTypes, selector: selector, restart: restart}
	var stack []string
	for _, op := range ops {
		if !st.step(d, op, &stack, nil, &st.prefix, true) {
			return nil, "", false
		}
	}
	if len(stack) != 1 {
		return nil, "", false
	}
	return st, stack[0], true
}

// block accepts a straight-line arm ending at its break target, or the
// straight-line continuation ending in a return. Every operand is consumed.
func (st *patternStatements) block(d *Decompiler, byOff map[int]*OpCode, start, end int, env map[int]string, tail bool) (string, bool) {
	var stack, lines []string
	for pc := start; pc != end; {
		op := byOff[pc]
		if op == nil {
			return "", false
		}
		code := op.Instr.OpCode
		if code == OP_GOTO || code == OP_GOTO_W {
			if tail || ifBranchPC(op) != end {
				return "", false
			}
			break
		}
		if isReturnOp(code) {
			if !tail || nextOp(op, byOff) != nil {
				return "", false
			}
			if code != OP_RETURN {
				if len(stack) != 1 {
					return "", false
				}
				lines = append(lines, "return "+stack[0]+";")
				stack = nil
			}
			break
		}
		if !st.step(d, op, &stack, env, &lines, false) {
			return "", false
		}
		next := nextOp(op, byOff)
		if next != nil && (next.Instr.OpCode == OP_POP || next.Instr.OpCode == OP_POP2) && len(stack) == 1 &&
			(code == OP_INVOKEVIRTUAL || code == OP_INVOKESTATIC || code == OP_INVOKEINTERFACE || code == OP_INVOKESPECIAL) {
			lines = append(lines, stack[0]+";")
			stack = nil
			next = nextOp(next, byOff)
		}
		if next == nil {
			return "", false
		}
		pc = int(next.CurrentOffset)
	}
	return strings.Join(lines, " "), len(stack) == 0
}

func (st *patternStatements) step(d *Decompiler, op *OpCode, stack *[]string, env map[int]string, lines *[]string, prefix bool) bool {
	code := op.Instr.OpCode
	if code == OP_IINC {
		if len(op.Data) != 2 || len(*stack) != 0 {
			return false
		}
		slot := int(op.Data[0])
		if _, param := patternParameter(d, slot); !param && st.declared[slot] != "int" {
			return false
		}
		*lines = append(*lines, fmt.Sprintf("%s += %d;", localName(d, slot), int8(op.Data[1])))
		return true
	}
	if slot := GetStoreIdx(op); slot >= 0 {
		if len(*stack) != 1 || slot == st.selector || slot == st.restart || env[slot] != "" {
			return false
		}
		name := localName(d, slot)
		kind := ""
		switch {
		case code == OP_ISTORE || code >= OP_ISTORE_0 && code <= OP_ISTORE_3:
			kind = "int"
		case code == OP_LSTORE || code >= OP_LSTORE_0 && code <= OP_LSTORE_3:
			kind = "long"
		case code == OP_FSTORE || code >= OP_FSTORE_0 && code <= OP_FSTORE_3:
			kind = "float"
		case code == OP_DSTORE || code >= OP_DSTORE_0 && code <= OP_DSTORE_3:
			kind = "double"
		case code == OP_ASTORE || code >= OP_ASTORE_0 && code <= OP_ASTORE_3:
			kind = st.referenceTypes[slot]
			if kind == "" {
				kind = "var"
			}
		default:
			return false
		}
		if old := st.declared[slot]; old != "" && old != kind {
			return false
		}
		if _, param := patternParameter(d, slot); !param && st.declared[slot] == "" {
			st.declared[slot] = kind
			if prefix {
				if kind == "var" && (*stack)[0] == "null" {
					return false
				}
				name = kind + " " + name
			} else {
				if kind == "var" {
					return false
				}
				st.prefix = append(st.prefix, kind+" "+name+";")
			}
		}
		*lines = append(*lines, name+" = "+(*stack)[0]+";")
		*stack = nil
		return true
	}
	if code == OP_PUTSTATIC || code == OP_PUTFIELD {
		lhs := memberOwner(d, op)
		if code == OP_PUTFIELD {
			if len(*stack) != 2 {
				return false
			}
			lhs = (*stack)[0]
		} else if len(*stack) != 1 {
			return false
		}
		*lines = append(*lines, lhs+"."+memberName(d, op)+" = "+(*stack)[len(*stack)-1]+";")
		*stack = nil
		return true
	}
	if code == OP_DUP || code == OP_POP || code == OP_CHECKCAST {
		return false
	}
	if !simExprOp(d, op, stack, env) {
		return false
	}
	if code == OP_INVOKESTATIC || code == OP_INVOKEVIRTUAL || code == OP_INVOKEINTERFACE || code == OP_INVOKESPECIAL {
		m, ok := d.constantPoolGetter(int(Convert2bytesToInt(op.Data))).(*values.JavaClassMember)
		if !ok || m.Member == "<init>" {
			return false
		}
		if strings.HasSuffix(m.Description, ")V") {
			if len(*stack) != 1 {
				return false
			}
			*lines = append(*lines, (*stack)[0]+";")
			*stack = nil
		}
	}
	return true
}

func patternParameter(d *Decompiler, slot int) (int, bool) {
	if d.FunctionType == nil {
		return 0, false
	}
	current := 0
	if d.FunctionContext != nil && !d.FunctionContext.IsStatic {
		current++
	}
	for i, t := range d.FunctionType.ParamTypes {
		if current == slot {
			return i, true
		}
		current++
		if p, ok := t.RawType().(*types.JavaPrimer); ok && (p.Name == types.JavaLong || p.Name == types.JavaDouble) {
			current++
		}
	}
	return 0, false
}

// LocalVariableTable is optional. For a reference assigned in separate arms,
// use the common type of its producers when the bytecode establishes one.
func patternReferenceLocals(d *Decompiler, ops []*OpCode) map[int]string {
	locals := map[int]string{}
	for i, op := range ops {
		if i == 0 || op.Instr.OpCode != OP_ASTORE && (op.Instr.OpCode < OP_ASTORE_0 || op.Instr.OpCode > OP_ASTORE_3) {
			continue
		}
		slot := GetStoreIdx(op)
		prev := ops[i-1]
		if prev.Instr.OpCode == OP_ACONST_NULL {
			continue
		}
		typ := ""
		needsShorten := false
		switch prev.Instr.OpCode {
		case OP_LDC, OP_LDC_W:
			index := int(prev.Data[0])
			if prev.Instr.OpCode == OP_LDC_W {
				index = int(Convert2bytesToInt(prev.Data))
			}
			if d.ConstantPoolLiteralGetter != nil {
				if _, ok := LiteralStringData(d.ConstantPoolLiteralGetter(index)); ok {
					typ = "java.lang.String"
					needsShorten = true
				}
			}
		case OP_GETFIELD, OP_GETSTATIC, OP_INVOKESTATIC, OP_INVOKEVIRTUAL, OP_INVOKEINTERFACE:
			if d.constantPoolGetter != nil && len(prev.Data) >= 2 {
				if member, ok := d.constantPoolGetter(int(Convert2bytesToInt(prev.Data))).(*values.JavaClassMember); ok && member != nil {
					descriptor := member.Description
					if _, result, method := strings.Cut(descriptor, ")"); method {
						descriptor = result
					}
					typ, _ = recordComponentSourceType(d, descriptor)
				}
			}
		case OP_CHECKCAST:
			if d.constantPoolGetter != nil && len(prev.Data) >= 2 {
				typ = classNameFromValue(d.constantPoolGetter(int(Convert2bytesToInt(prev.Data))))
				needsShorten = true
			}
		default:
			source := GetRetrieveIdx(prev)
			if parameter, ok := patternParameter(d, source); ok {
				typ, _ = recordComponentSourceTypeOf(d, d.FunctionType.ParamTypes[parameter])
			} else {
				typ = locals[source]
			}
		}
		if needsShorten && strings.Contains(typ, ".") && !strings.Contains(typ, "[") {
			typ = shortType(d, typ)
		}
		if old, seen := locals[slot]; seen && old != typ {
			typ = ""
		}
		locals[slot] = typ
	}
	return locals
}
