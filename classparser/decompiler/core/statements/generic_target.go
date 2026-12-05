package statements

import (
	"fmt"
	"slices"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// A generic array cast preserves its component erasure. A widening from a
// captured subtype can also forget the capture through an unbounded wildcard
// before applying the destination's bounded wildcard.
func genericTargetCast(ctx *class_context.ClassContext, target types.JavaType, value values.JavaValue) (string, string) {
	if ctx == nil || target == nil || value == nil || values.IsNullLiteral(values.UnpackSoltValue(value)) {
		return "", ""
	}
	if bound := values.LowerBoundedTargetCast(ctx, target, value); bound != nil {
		return bound.String(ctx), ""
	}
	base := target
	for base.IsArray() {
		base = base.ElementType()
	}
	to, ok := types.AsParameterizedType(base)
	if !ok || len(to.TypeArgs) == 0 {
		return "", ""
	}
	bounded := slices.ContainsFunc(to.TypeArgs, func(arg types.JavaType) bool {
		w, ok := arg.RawType().(*types.JavaWildcardType)
		return ok && w.Variant == "extends" && w.Bound != nil
	})
	lowerBounded := slices.ContainsFunc(to.TypeArgs, func(arg types.JavaType) bool {
		w, ok := arg.RawType().(*types.JavaWildcardType)
		return ok && w.Variant == "super" && w.Bound != nil
	})
	if !bounded && !lowerBounded && !target.IsArray() {
		return "", ""
	}
	source := value.Type()
	switch v := values.UnpackSoltValue(value).(type) {
	case *values.JavaRef:
		if v.WebDeclType != nil {
			source = v.WebDeclType
		}
	case *values.FunctionCallExpression:
		if recovered := v.SourceInvocationResultTypeForTarget(ctx, target); recovered != nil {
			source = recovered
		}
	case *values.RefMember:
		if recovered := values.SourceFieldType(ctx, v); recovered != nil {
			source = recovered
		}
	}
	if lowerBounded && source != nil {
		from, fromKnown := values.SourceTypeErasure(source, ctx)
		to, toKnown := values.SourceTypeErasure(target, ctx)
		if fromKnown && toKnown && from != to && callbinding.Assignable(to, from, ctx.InvocationMetadata) {
			// Assignment to the parameterized container uses its full source
			// type as the target. Only a bare capture uses the lower bound.
			return target.String(ctx), ""
		}
	}
	if source == nil || source.ArrayDim() != target.ArrayDim() {
		return "", ""
	}
	for source.IsArray() {
		source = source.ElementType()
	}
	raw, ok := types.RawClassFQN(source)
	if !ok || source.String(ctx) == base.String(ctx) {
		return "", ""
	}
	from, parameterized := types.AsParameterizedType(source)
	if target.IsArray() {
		if raw != to.RawClassName {
			return "", ""
		}
		if parameterized {
			if len(from.TypeArgs) != len(to.TypeArgs) {
				return "", ""
			}
			for i, arg := range from.TypeArgs {
				if arg.String(ctx) == to.TypeArgs[i].String(ctx) {
					continue
				}
				w, wildcard := arg.RawType().(*types.JavaWildcardType)
				if !wildcard || w.Bound != nil {
					return "", ""
				}
			}
		}
		return target.String(ctx), ""
	}
	if !bounded || !parameterized || !slices.ContainsFunc(from.TypeArgs, types.IsWildcardType) ||
		!types.IsReferenceSubtypeBridged(raw, to.RawClassName, ctx.SiblingSuperTypes) {
		return "", ""
	}
	args := make([]types.JavaType, len(to.TypeArgs))
	for i := range args {
		args[i] = &types.JavaWildcardType{}
	}
	return target.String(ctx), types.NewParameterizedType(to.RawClassName, args).String(ctx)
}

func renderGenericTarget(cast, bridge, expression string) string {
	if bridge != "" {
		return fmt.Sprintf("((%s) (%s) (%s))", cast, bridge, expression)
	}
	return fmt.Sprintf("(%s) (%s)", cast, expression)
}
