package core

import (
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

func (d *Decompiler) chargeSlotWebScan(size int) bool {
	return d.Work == nil || d.Work.Charge(workbudget.CounterGraphScans, int64(size)) == nil
}

// Inspect the raw consumed operand, before call-argument boolean coercion.
// A numeric expression used inside a comparison is not a boolean local. In
// contrast, a direct local operand passed to a Z parameter carries explicit
// descriptor evidence, even if its simulated type is still the JVM's int.
func (d *Decompiler) localHasBooleanDescriptorUse(current *values.JavaRef) bool {
	if !d.chargeSlotWebScan(len(d.Params)) {
		return false
	}
	for _, param := range d.Params {
		if ref, ok := param.(*values.JavaRef); ok && values.SameLocal(ref, current) && isExactPrimer(ref.Type(), types.JavaBoolean) {
			return true
		}
	}
	if !d.chargeSlotWebScan(len(d.invokeFuncCall)) {
		return false
	}
	size := len(d.invokeFuncCall)
	for _, call := range d.invokeFuncCall {
		if call != nil && call.FuncType != nil {
			size += len(call.FuncType.ParamTypes)
		}
	}
	if !d.chargeSlotWebScan(size) {
		return false
	}
	for op, call := range d.invokeFuncCall {
		if call == nil || call.FuncType == nil || op == nil {
			continue
		}
		params := call.FuncType.ParamTypes
		if len(op.stackConsumed) < len(params) {
			continue
		}
		for index, typ := range params {
			if !isExactPrimer(typ, types.JavaBoolean) {
				continue
			}
			ref, ok := values.UnpackSoltValue(op.stackConsumed[len(params)-1-index]).(*values.JavaRef)
			if ok && values.SameLocal(ref, current) {
				return true
			}
		}
	}
	return false
}
