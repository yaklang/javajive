package values

import (
	"reflect"
	"slices"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// HasInvariantInvocationReturnConflict proves that target typing cannot
// resolve an invariant return mismatch. Standalone inference can choose a
// narrower type than the target would allow. Only invariant input positions
// fix method variables by equality under JLS 18.2.3 and 18.2.4.
func (f *FunctionCallExpression) HasInvariantInvocationReturnConflict(ctx *class_context.ClassContext, targetType types.JavaType) bool {
	target, ok := types.AsParameterizedType(targetType)
	if !ok || targetType.IsArray() || ctx == nil || ctx.InvocationMetadata == nil {
		return false
	}
	project := func(t types.JavaType) *types.JavaParameterizedType {
		p, known := types.AsParameterizedType(t)
		if !known || t.IsArray() {
			return nil
		}
		if sameErasureClassName(p.RawClassName, target.RawClassName) {
			return p
		}
		parent, proved := types.ProjectInstantiatedSupertype(ctx, t, target.RawClassName, ctx.InvocationMetadata)
		if !proved {
			return nil
		}
		p, _ = types.AsParameterizedType(parent)
		return p
	}
	actual := project(f.SourceInvocationResultType(ctx))
	if actual == nil || len(actual.TypeArgs) != len(target.TypeArgs) {
		return false
	}
	params, declaration, formals := f.genericMethodSignature(ctx)
	var template *types.JavaParameterizedType
	if len(formals) != 0 {
		template = project(declaration)
		if template == nil || len(template.TypeArgs) != len(target.TypeArgs) {
			return false
		}
	}
	for i, required := range target.TypeArgs {
		if required == nil || actual.TypeArgs[i] == nil || types.IsWildcardType(required) || reflect.DeepEqual(required.RawType(), actual.TypeArgs[i].RawType()) {
			continue
		}
		if template == nil || !slices.ContainsFunc(formals, func(name string) bool {
			return javaTypeMentionsNames(template.TypeArgs[i], []string{name}) && !slices.ContainsFunc(params, func(param types.JavaType) bool {
				return hasInvariantFormal(param, name)
			})
		}) {
			return true
		}
	}
	return false
}

// A bare formal or a wildcard bound can constrain a type variable without
// fixing it. A direct invariant type argument fixes it, including inside the
// component type of an array formal such as Input<T>[].
func hasInvariantFormal(param types.JavaType, name string) bool {
	for param != nil && param.IsArray() {
		param = param.ElementType()
	}
	p, ok := types.AsParameterizedType(param)
	return ok && !param.IsArray() && slices.ContainsFunc(p.TypeArgs, func(arg types.JavaType) bool {
		variable, ok := types.TypeVariableName(arg)
		return ok && variable == name || hasInvariantFormal(arg, name)
	})
}
