package javaclassparser

import (
	"encoding/binary"
	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/internal/workbudget"
)

func nativeLegacyForestCode(obj *ClassObject, code *CodeAttribute, work *workbudget.Budget) bool {
	if obj == nil || code == nil || len(code.Code) > 65535 || !nativeProofWork(work, int64(len(code.Code))) || work != nil && work.CheckAlloc(int64(len(code.Code))*512+256) != nil {
		return false
	}
	if !nativeProofWork(work, 1) {
		return false
	}
	valid := true
	err := core.ScanBytecode(code.Code, func(opcode int, _ uint16, _ bool, data []byte) bool {
		if !nativeProofWork(work, 1) {
			valid = false
			return false
		}
		switch opcode {
		case core.OP_INVOKEDYNAMIC:
			if obj.MajorVersion < 51 {
				valid = false
				return false
			}
		case core.OP_INVOKESTATIC, core.OP_INVOKESPECIAL:
			if len(data) != 2 {
				valid = false
				return false
			}
			index := int(binary.BigEndian.Uint16(data))
			if index < 1 || index > len(obj.ConstantPool) {
				valid = false
				return false
			}
			m, ok := obj.ConstantPool[index-1].(*ConstantMethodrefInfo)
			if !ok || m == nil {
				valid = false
				return false
			}
		}
		return true
	})
	return err == nil && valid
}
