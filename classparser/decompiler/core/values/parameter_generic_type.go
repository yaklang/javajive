package values

import (
	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// recoverParameterGenericType returns the generic Signature type of an
// original method parameter. The simulated parameter keeps only its erased
// descriptor type; its source type (`Foo<T> p`, `T p`) lives in the method
// Signature. The mapping is by descriptor slot, so reassigned or renamed
// locals never borrow it, and any arity mismatch (synthetic outer/enum
// constructor parameters) refuses the proof. Retained-source mode only.
func recoverParameterGenericType(ctx *class_context.ClassContext, ref *JavaRef) types.JavaType {
	if ctx == nil || ref == nil || !ctx.RetainUnprovedSource || ctx.CurrentMethodSig == "" || ctx.CurrentMethodDesc == "" {
		return nil
	}
	slot, ok := ref.OriginalParameterSlot()
	if !ok {
		return nil
	}
	descParams, _, err := callbinding.Descriptor(ctx.CurrentMethodDesc)
	if err != nil {
		return nil
	}
	cur := 1
	if ctx.IsStatic {
		cur = 0
	}
	index := -1
	for i, p := range descParams {
		if cur == slot {
			index = i
			break
		}
		if p == "J" || p == "D" {
			cur += 2
		} else {
			cur++
		}
	}
	if index < 0 {
		return nil
	}
	_, params, _ := types.ParseMethodSignatureFull(ctx.CurrentMethodSig, ctx)
	if len(params) != len(descParams) || params[index] == nil {
		return nil
	}
	if erased, known := SourceTypeErasure(params[index], ctx); !known || erased != descParams[index] {
		return nil
	}
	return params[index]
}
