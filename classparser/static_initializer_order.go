package javaclassparser

import (
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/internal/workbudget"
)

type staticInitializerFieldKey struct{ name, descriptor string }

// A field table is not an execution schedule. Moving an initial PUTSTATIC
// sequence to declarations is order-preserving only while declaration positions
// increase. At the first inversion retain that store and the remaining suffix
// in <clinit>; already lifted prefix stores still execute before that block.
// This is an additional restriction on hoisting, not permission to move a call,
// change constant-variable status, or leave an original exception handler.
func (c *ClassObjectDumper) orderedStaticInitializerPrefix(code *CodeAttribute, body []statements.Statement) (map[*statements.AssignStatement]bool, *statements.AssignStatement) {
	if c == nil || c.obj == nil || code == nil || len(c.obj.Fields) > 4096 || len(code.Code) > 65535 || !nativeProofWork(c.Work, int64(len(code.Code)+len(c.obj.Fields))) || c.Work != nil && c.Work.CheckAlloc(int64(len(code.Code)+len(c.obj.Fields))*64) != nil {
		return nil, nil
	}
	declarations := map[staticInitializerFieldKey]int{}
	for i, f := range c.obj.Fields {
		if f == nil {
			return nil, nil
		}
		if f.AccessFlags&8 == 0 {
			continue
		}
		name, named := sourceBridgeUTF8(c.obj, f.NameIndex)
		desc, typed := sourceBridgeUTF8(c.obj, f.DescriptorIndex)
		key := staticInitializerFieldKey{name, desc}
		if _, duplicate := declarations[key]; duplicate || !named || !typed {
			return nil, nil
		}
		declarations[key] = i
		if c.options.RetainUnprovedSource && name == nativeAssertionField && desc == "Z" && f.AccessFlags&0x1000 != 0 && c.isGenuineEnum() {
			// The synthetic flag has no enum constant declaration position.
			declarations[key] = -1
		}
	}
	writes, err := c.decodeInterfaceWrites(code, false)
	if err != nil {
		return nil, nil
	}
	prefix := orderedStaticStorePrefix(body, c.obj.GetClassName(), declarations, writes, code.ExceptionTable, c.Work)
	if declarations[staticInitializerFieldKey{nativeAssertionField, "Z"}] == -1 {
		enumConst := map[string]bool{}
		for _, f := range c.obj.Fields {
			if f != nil && f.AccessFlags&0x4000 != 0 {
				if name, ok := sourceBridgeUTF8(c.obj, f.NameIndex); ok {
					enumConst[name] = true
				}
			}
		}
		var assertion *statements.AssignStatement
		allRestEnumConstants := true
		for a := range prefix {
			f, ok := a.LeftValue.(*values.JavaClassMember)
			if !ok || f == nil {
				allRestEnumConstants = false
				break
			}
			if f.Member == nativeAssertionField && f.Description == "Z" {
				if isDesiredAssertionStatusExpr(a.JavaValue) {
					assertion = a
				} else {
					allRestEnumConstants = false
				}
				continue
			}
			if !enumConst[f.Member] {
				allRestEnumConstants = false
			}
		}
		if assertion != nil && allRestEnumConstants {
			return prefix, assertion
		}
		delete(declarations, staticInitializerFieldKey{nativeAssertionField, "Z"})
		return orderedStaticStorePrefix(body, c.obj.GetClassName(), declarations, writes, code.ExceptionTable, c.Work), nil
	}
	return prefix, nil
}

func isDesiredAssertionStatusExpr(v values.JavaValue) bool {
	for steps := 0; steps < 8; steps++ {
		v = values.UnpackSoltValue(v)
		switch e := v.(type) {
		case *values.JavaExpression:
			if e != nil && len(e.Values) == 1 && e.Op == values.Not {
				v = e.Values[0]
				continue
			}
			if e != nil && len(e.Values) == 2 && e.Op == values.XOR {
				if lit, ok := values.UnpackSoltValue(e.Values[1]).(*values.JavaLiteral); ok && (lit.Data == 1 || lit.Data == true) {
					v = e.Values[0]
					continue
				}
				if lit, ok := values.UnpackSoltValue(e.Values[0]).(*values.JavaLiteral); ok && (lit.Data == 1 || lit.Data == true) {
					v = e.Values[1]
					continue
				}
			}
		case *values.JavaCompare:
			if e != nil {
				if lit, ok := values.UnpackSoltValue(e.JavaValue2).(*values.JavaLiteral); ok && (lit.Data == 0 || lit.Data == false) {
					v = e.JavaValue1
					continue
				}
			}
		}
		break
	}
	call, ok := v.(*values.FunctionCallExpression)
	if !ok || call == nil || call.FunctionName != "desiredAssertionStatus" || len(call.Arguments) != 0 {
		return false
	}
	_, isClassLit := values.UnpackSoltValue(call.Object).(*values.JavaClassValue)
	return isClassLit
}

func orderedStaticStorePrefix(body []statements.Statement, owner string, declarations map[staticInitializerFieldKey]int, writes []interfaceFieldWrite, handlers []*ExceptionTableEntry, work *workbudget.Budget) map[*statements.AssignStatement]bool {
	if len(body) > 4096 || len(writes) > 4096 || len(handlers) > 4096 || !nativeProofWork(work, int64(len(body)+len(writes)+len(handlers))) || work != nil && work.CheckAlloc(int64(len(body)+len(writes))*128) != nil {
		return nil
	}
	physical := map[int]interfaceFieldWrite{}
	for _, write := range writes {
		if _, duplicate := physical[write.pc]; duplicate || write.pc < 0 {
			return nil
		}
		physical[write.pc] = write
	}
	result := map[*statements.AssignStatement]bool{}
	previousDeclaration, previousPC := -1, -1
	for _, st := range body {
		if middle, ok := st.(*statements.MiddleStatement); ok && middle != nil && middle.Data == nil && (middle.Flag == "start" || middle.Flag == "end") {
			continue
		}
		assign, ok := st.(*statements.AssignStatement)
		if !ok || assign == nil || assign.IsDeclare || assign.ArrayMember != nil || assign.JavaValue == nil || !assign.HasOriginPC || assign.OriginPC <= previousPC {
			break
		}
		field, ok := assign.LeftValue.(*values.JavaClassMember)
		if !ok || field == nil || normalizedInitializerOwner(field.Name) != normalizedInitializerOwner(owner) {
			break
		}
		write, witnessed := physical[assign.OriginPC]
		position, declared := declarations[staticInitializerFieldKey{field.Member, field.Description}]
		leadingFlag := position == -1 && previousPC == -1
		if !witnessed || write.name != field.Member || write.descriptor != field.Description || !declared || !leadingFlag && position <= previousDeclaration {
			break
		}
		for _, handler := range handlers {
			if !nativeProofWork(work, 1) || handler == nil || handler.StartPc >= handler.EndPc || assign.OriginPC >= int(handler.StartPc) && assign.OriginPC < int(handler.EndPc) {
				return result
			}
		}
		result[assign] = true
		previousDeclaration, previousPC = position, assign.OriginPC
	}
	return result
}
