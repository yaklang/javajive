package core

import (
	"slices"

	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

// Both a boolean and an int use istore. A boolean local and a disjoint
// primitive web can require separate Java variables.
func (d *Decompiler) primitiveStoreStartsDisjointWeb(store *OpCode, current *values.JavaRef, value values.JavaValue) bool {
	if store == nil || current == nil || current.VarUid == "" || value == nil || value.Type() == nil {
		return false
	}
	p, ok := value.Type().RawType().(*types.JavaPrimer)
	if !ok {
		return false
	}
	switch p.Name {
	case types.JavaBoolean, types.JavaByte, types.JavaChar, types.JavaShort, types.JavaInteger, types.JavaLong, types.JavaFloat, types.JavaDouble:
	default:
		return false
	}
	nonBoolean := d.storeIsProvenNonBoolean(store)
	if !(nonBoolean && current.Type() != nil && isExactPrimer(current.Type(), types.JavaBoolean)) && !d.localHasBooleanDescriptorUse(current) {
		return false
	}
	// The constants 0 and 1 require additional evidence of a numeric use.
	if _, ambiguous := intLiteral01(value); ambiguous && !nonBoolean {
		return false
	}
	webs := d.slotWebs()
	if webs == nil {
		return false
	}
	target, ok := webs.webOf[store]
	if !ok {
		return false
	}
	separateSSA := func(op *OpCode) bool {
		if d.ActiveSSA == nil {
			return !nonBoolean
		}
		oldWeb := d.ActiveSSA.StoreWebByPC[op.CurrentOffset]
		newWeb := d.ActiveSSA.StoreWebByPC[store.CurrentOffset]
		return oldWeb > 0 && newWeb > 0 && oldWeb != newWeb
	}
	if creator := d.refToCreatingStore[current]; creator != nil {
		if owner, ok := webs.webOf[creator]; !ok || owner == target || !separateSSA(creator) {
			return false
		}
	}
	known, disjoint := d.disjointLocalStores(current.VarUid, webs, target, separateSSA)
	if !disjoint {
		return false
	}
	isParameter := current.IsParam || current.IsThis
	if isParameter || (nonBoolean && len(d.Params) > 0) {
		if d.ActiveSSA != nil {
			storeWeb := d.ActiveSSA.StoreWebByPC[store.CurrentOffset]
			if storeWeb <= 0 || d.ActiveSSA.Webs[storeWeb].ParamSlot != -1 {
				return false
			}
		}
		if !d.chargeSlotWebScan(len(d.Params) + len(webs.entryWeb)) {
			return false
		}
		found := false
		for owner, ref := range d.parameterWebRefs(webs) {
			if ref != nil && ref.VarUid == current.VarUid {
				if owner == target {
					return false
				}
				found, known = true, true
			}
		}
		if isParameter && !found {
			return false
		}
	}
	return known
}

// A polymorphic web can start with the same concrete type as the previous
// local. Give it a separate identity before later definitions widen its type.
func (d *Decompiler) referenceStoreStartsDisjointSSAWeb(store *OpCode, current *values.JavaRef, value values.JavaValue) bool {
	if d.ActiveSSA == nil || store == nil || current == nil || current.VarUid == "" || current.IsParam || current.IsThis ||
		value == nil || value.Type() == nil {
		return false
	}
	if _, primitive := value.Type().RawType().(*types.JavaPrimer); primitive {
		return false
	}
	storeWeb := d.ActiveSSA.StoreWebByPC[store.CurrentOffset]
	lower := d.ActiveSSA.Webs[storeWeb].LowerClasses
	if storeWeb <= 0 || len(lower) == 0 {
		return false
	}
	webs := d.slotWebs()
	if webs == nil {
		return false
	}
	target, ok := webs.webOf[store]
	if !ok {
		return false
	}
	known, disjoint := d.disjointLocalStores(current.VarUid, webs, target, func(op *OpCode) bool {
		oldWeb := d.ActiveSSA.StoreWebByPC[op.CurrentOffset]
		if oldWeb <= 0 || oldWeb == storeWeb {
			return false
		}
		oldLower := d.ActiveSSA.Webs[oldWeb].LowerClasses
		return len(oldLower) != len(lower) || (d.chargeSlotWebScan(len(lower)) && !slices.Equal(oldLower, lower))
	})
	return known && disjoint
}

func (d *Decompiler) chargeSlotWebScan(size int) bool {
	return d.Work == nil || d.Work.Charge(workbudget.CounterGraphScans, int64(size)) == nil
}

func (d *Decompiler) disjointLocalStores(uid string, webs *slotWeb, target int, separateSSA func(*OpCode) bool) (known, disjoint bool) {
	if !d.chargeSlotWebScan(len(d.opcodeIdToRef)) {
		return false, false
	}
	size := len(d.opcodeIdToRef)
	for _, refs := range d.opcodeIdToRef {
		size += len(refs)
	}
	if !d.chargeSlotWebScan(size) {
		return false, false
	}
	// Check every owner so map order does not affect the proof or its charges.
	disjoint = true
	for op, refs := range d.opcodeIdToRef {
		if op == nil || op.Instr == nil || !isLocalStoreOpcode(op.Instr.OpCode) {
			continue
		}
		for _, pair := range refs {
			ref, ok := pair[0].(*values.JavaRef)
			if !ok || ref == nil || ref.VarUid != uid {
				continue
			}
			owner, ok := webs.webOf[op]
			if !ok || owner == target || !separateSSA(op) {
				disjoint = false
			}
			known = true
			break
		}
	}
	return known, disjoint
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
