package javaclassparser

import (
	"encoding/binary"

	"github.com/yaklang/javajive/classparser/decompiler/core"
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
	assertionKey := staticInitializerFieldKey{nativeAssertionField, "Z"}
	assertionField := false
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
		if key == assertionKey && f.AccessFlags&0x1018 == 0x1018 {
			assertionField = true
		}
	}
	writes, err := c.decodeInterfaceWrites(code, false)
	if err != nil {
		return nil, nil
	}
	assertionPC := -1
	if assertionField && len(body) > 0 {
		store, count := -1, 0
		for _, write := range writes {
			if write.name == assertionKey.name && write.descriptor == assertionKey.descriptor {
				store = write.pc
				count++
			}
		}
		if count == 1 && c.leadingAssertionStore(code, store) {
			declarations[assertionKey] = -1
			assertionPC = store
		}
	}
	prefix := orderedStaticStorePrefix(body, c.obj.GetClassName(), declarations, writes, code.ExceptionTable, c.Work)
	for assignment := range prefix {
		if assignment.OriginPC == assertionPC {
			return prefix, assignment
		}
	}
	return prefix, nil
}

func (c *ClassObjectDumper) leadingAssertionStore(code *CodeAttribute, store int) bool {
	raw := code.Code
	if store < 0 || store+3 > len(raw) || len(raw) < 8 {
		return false
	}
	loadSize, classIndex := 2, uint16(raw[1])
	switch raw[0] {
	case core.OP_LDC:
	case core.OP_LDC_W:
		loadSize, classIndex = 3, binary.BigEndian.Uint16(raw[1:3])
	default:
		return false
	}
	if _, known := sourceBridgeClassName(c.obj, classIndex); !known || raw[loadSize] != core.OP_INVOKEVIRTUAL {
		return false
	}
	invoke := &core.OpCode{Instr: &core.Instruction{OpCode: core.OP_INVOKEVIRTUAL}, Data: raw[loadSize+1 : loadSize+3]}
	callee := constructorMotionMember(c.obj, invoke, core.OP_INVOKEVIRTUAL)
	if callee == nil || callee.Name != "java/lang/Class" || callee.Member != "desiredAssertionStatus" || callee.Description != "()Z" {
		return false
	}
	for _, handler := range code.ExceptionTable {
		if handler == nil || int(handler.StartPc) <= store || int(handler.HandlerPc) <= store {
			return false
		}
	}
	start := loadSize + 3
	switch store - start {
	case 2:
		return raw[start] == core.OP_ICONST_1 && raw[start+1] == core.OP_IXOR
	case 8:
		return raw[start] == core.OP_IFNE && binary.BigEndian.Uint16(raw[start+1:]) == 7 && raw[start+3] == core.OP_ICONST_1 &&
			raw[start+4] == core.OP_GOTO && binary.BigEndian.Uint16(raw[start+5:]) == 4 && raw[start+7] == core.OP_ICONST_0
	}
	return false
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
