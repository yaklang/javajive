package core

import (
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// A source field read can declare a local at an in-scope type variable while
// the JVM web carries only its first bound. Retain that declaration view only
// for a complete, single-owner web whose every store has the identical erasure.
// This does not change the computational types or follow old local .Val links.
func (d *Decompiler) restoreScopedReferenceWebs() {
	webs := d.slotWebs()
	if webs == nil || d.FunctionContext == nil {
		return
	}
	groups := map[int][]*OpCode{}
	decoded := map[*OpCode]bool{}
	for _, op := range d.opCodes {
		decoded[op] = true
	}
	owners := map[*values.JavaRef]map[int]bool{}
	for op, w := range webs.webOf {
		if op == nil || op.Instr == nil || !isReferenceStoreOpcode(op.Instr.OpCode) {
			continue
		}
		groups[w] = append(groups[w], op)
		for _, info := range d.opcodeIdToRef[op] {
			if ref, ok := info[0].(*values.JavaRef); ok {
				if owners[ref] == nil {
					owners[ref] = map[int]bool{}
				}
				owners[ref][w] = true
			}
		}
	}
	for w, stores := range groups {
		entry := false
		for _, e := range webs.entryWeb {
			entry = entry || e == w
		}
		if entry {
			continue
		}
		var ref *values.JavaRef
		var source types.JavaType
		valid := true
		for _, op := range stores {
			infos := d.opcodeIdToRef[op]
			if !decoded[op] || len(infos) != 1 || len(op.stackConsumed) != 1 {
				valid = false
				break
			}
			r, ok := infos[0][0].(*values.JavaRef)
			if !ok || r == nil || r.IsParam || r.IsThis || len(owners[r]) != 1 || (ref != nil && r != ref) {
				valid = false
				break
			}
			ref = r
			if field := values.SourceFieldType(d.FunctionContext, op.stackConsumed[0]); field != nil && values.ScopedErasureView(d.FunctionContext, field, op.stackConsumed[0]) {
				if source != nil && source.String(d.FunctionContext) != field.String(d.FunctionContext) {
					valid = false
					break
				}
				source = field
			}
		}
		if !valid || ref == nil || source == nil {
			continue
		}
		for _, op := range stores {
			v := op.stackConsumed[0]
			if values.UnpackSoltValue(v) == values.JavaNull || values.IsNullLiteral(values.UnpackSoltValue(v)) {
				continue
			}
			if !values.ScopedErasureView(d.FunctionContext, source, v) && (v.Type() == nil || v.Type().String(d.FunctionContext) != source.String(d.FunctionContext)) {
				valid = false
				break
			}
		}
		if valid {
			ref.WebDeclType = source.Copy()
		}
	}
	if d.FunctionContext.RetainUnprovedSource {
		d.propagateRetainedTypeVarReferenceWebs(webs, groups, decoded, owners)
	}
}

// propagateRetainedTypeVarReferenceWebs runs a bounded fixed-point pass over
// single-owner SSA SlotWebs (in RetainUnprovedSource mode only) to propagate
// bare in-scope type variables (e.g. F-bounded `<T extends Bound<T>>`) from
// generic calls, synthetic bound-erasure CHECKCASTs, and upstream `T`-typed
// locals to downstream local webs whose every non-null store yields the same
// type variable with identical JVM erasure.
func (d *Decompiler) propagateRetainedTypeVarReferenceWebs(
	webs *slotWeb,
	groups map[int][]*OpCode,
	decoded map[*OpCode]bool,
	owners map[*values.JavaRef]map[int]bool,
) {
	ctx := d.FunctionContext
	if ctx == nil || !ctx.RetainUnprovedSource || webs == nil {
		return
	}
	// Index all JavaRefs referenced by loads/stores in each SSA web so a
	// multi-store unified web (whose stores/loads share one VarUid/Id across
	// distinct JavaRef alias objects) updates every alias's WebDeclType together.
	allWebRefs := map[int]map[*values.JavaRef]bool{}
	for op, w := range webs.webOf {
		if op == nil || op.Instr == nil {
			continue
		}
		for _, info := range d.opcodeIdToRef[op] {
			if r, ok := info[0].(*values.JavaRef); ok && r != nil {
				if allWebRefs[w] == nil {
					allWebRefs[w] = map[*values.JavaRef]bool{}
				}
				allWebRefs[w][r] = true
			}
		}
		for _, prod := range op.stackProduced {
			if r, ok := values.UnpackSoltValue(prod).(*values.JavaRef); ok && r != nil {
				if allWebRefs[w] == nil {
					allWebRefs[w] = map[*values.JavaRef]bool{}
				}
				allWebRefs[w][r] = true
			}
		}
	}
	sameUnifiedRef := func(a, b *values.JavaRef) bool {
		if a == b {
			return true
		}
		if a == nil || b == nil {
			return false
		}
		if a.VarUid != "" && a.VarUid == b.VarUid {
			return true
		}
		return a.Id != nil && a.Id == b.Id
	}
	for pass := 0; pass < 8; pass++ {
		changed := false
		for w, stores := range groups {
			entry := false
			for _, e := range webs.entryWeb {
				if e == w {
					entry = true
					break
				}
			}
			if entry {
				continue
			}
			var canon *values.JavaRef
			var targetName string
			valid := true
			for _, op := range stores {
				infos := d.opcodeIdToRef[op]
				if !decoded[op] || len(infos) != 1 || len(op.stackConsumed) != 1 {
					valid = false
					break
				}
				r, ok := infos[0][0].(*values.JavaRef)
				if !ok || r == nil || r.IsParam || r.IsThis || len(owners[r]) != 1 || (canon != nil && !sameUnifiedRef(canon, r)) {
					valid = false
					break
				}
				if r.WebDeclType != nil {
					if _, isParam := types.AsParameterizedType(r.WebDeclType); isParam {
						valid = false
						break
					}
					if _, isTV := types.TypeVariableName(r.WebDeclType); isTV {
						valid = false
						break
					}
					if wjc, isClass := r.WebDeclType.RawType().(*types.JavaClass); !isClass || wjc == nil || ctx.IsTypeParam(wjc.Name) {
						valid = false
						break
					}
				}
				if canon == nil {
					canon = r
				}
				v := op.stackConsumed[0]
				if values.UnpackSoltValue(v) == values.JavaNull || values.IsNullLiteral(values.UnpackSoltValue(v)) {
					continue
				}
				tv := values.RetainedExprTypeVar(ctx, v)
				if tv == nil {
					valid = false
					break
				}
				name, named := types.TypeVariableName(tv)
				if !named || name == "" || !ctx.IsTypeParam(name) || ctx.RawEraseTypeVar(name) {
					valid = false
					break
				}
				if targetName != "" && targetName != name {
					valid = false
					break
				}
				targetName = name
			}
			if !valid || canon == nil || targetName == "" {
				continue
			}
			erasure := values.TypeVarFirstBoundErasure(ctx, targetName)
			if erasure == "" {
				continue
			}
			refRaw, ok := types.RawClassFQN(canon.Type())
			if !ok || refRaw == "" || ctx.IsTypeParam(refRaw) || refRaw != erasure {
				continue
			}
			tvType := types.NewJavaTypeVariable(targetName)
			canon.WebDeclType = tvType.Copy()
			for alias := range allWebRefs[w] {
				if alias == nil || alias.IsParam || alias.IsThis || !sameUnifiedRef(canon, alias) {
					continue
				}
				if aRaw, okA := types.RawClassFQN(alias.Type()); okA && aRaw == erasure {
					alias.WebDeclType = tvType.Copy()
				}
			}
			for _, op := range stores {
				if cast, isCast := values.UnpackSoltValue(op.stackConsumed[0]).(*values.CastExpression); isCast && cast != nil && !cast.Binding && cast.OriginalCheckCast {
					if tv := values.SyntheticBoundErasureTypeVar(ctx, cast.Value, cast.TargetType); tv != nil {
						cast.ViewAsTypeVar(tv)
					}
				}
			}
			changed = true
		}
		if !changed {
			break
		}
	}
}
