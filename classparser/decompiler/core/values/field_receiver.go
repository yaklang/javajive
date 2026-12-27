package values

import (
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// recoverParameterizedFieldReceiver composes field Signatures through an
// explicitly parameterized receiver: holder<T>.nested<U>.callback. GETFIELD
// records only erasures, so the ordinary Type() of either field cannot carry
// this evidence. Resolve each edge independently and require the recovered
// field's erasure to agree with the bytecode. Raw receivers never borrow the
// declaring class's unbound type-variable names, even if a caller has an
// unrelated type variable with the same spelling.
func recoverParameterizedFieldReceiver(ctx *class_context.ClassContext, value JavaValue) types.JavaType {
	if ctx == nil {
		return nil
	}
	seen := map[*RefMember]bool{}
	var recover func(JavaValue, int) types.JavaType
	recover = func(value JavaValue, depth int) types.JavaType {
		if value == nil || depth > 64 {
			return nil
		}
		if _, ok := types.AsParameterizedType(value.Type()); ok {
			return value.Type()
		}
		if cast, ok := UnpackSoltValue(value).(*CastExpression); ok {
			return cast.parameterizedCheckCast(ctx, newReceiverTypeQuery())
		}
		if ref, isRef := UnpackSoltValue(value).(*JavaRef); isRef {
			if declared := recoverParameterGenericType(ctx, ref); declared != nil {
				return declared
			}
			if ctx.RetainUnprovedSource && ctx.FunctionName == "<init>" && ctx.SourceLexicalParent != nil && len(ctx.SourceLexicalParent.ClassTypeParams) > 0 {
				if slot, isOrig := ref.OriginalParameterSlot(); isOrig && slot == 1 {
					if raw, known := types.RawClassFQN(ref.Type()); known && sameErasureClassName(raw, ctx.SourceLexicalParent.ClassName) {
						args := make([]types.JavaType, len(ctx.SourceLexicalParent.ClassTypeParams))
						for i, p := range ctx.SourceLexicalParent.ClassTypeParams {
							args[i] = types.NewJavaTypeVariable(p)
						}
						return types.NewParameterizedType(raw, args)
					}
				}
			}
		}
		if array, ok := UnpackSoltValue(value).(*JavaArrayMember); ok && array != nil {
			if source := recover(array.Object, depth+1); source != nil && source.IsArray() {
				return source.ElementType()
			}
			return nil
		}
		if staticField, ok := UnpackSoltValue(value).(*JavaClassMember); ok && staticField != nil && ctx.RetainUnprovedSource {
			return recoverStaticFieldParameterizedType(ctx, staticField)
		}
		field, ok := UnpackSoltValue(value).(*RefMember)
		if !ok || field == nil || seen[field] {
			return nil
		}
		seen[field] = true
		defer delete(seen, field)
		if ctx.RetainUnprovedSource && strings.HasPrefix(field.Member, "this$") && ctx.SourceLexicalParent != nil {
			if ref, isThis := UnpackSoltValue(field.Object).(*JavaRef); isThis && ref != nil && ref.IsThis {
				if raw, known := types.RawClassFQN(field.Type()); known {
					for scope := ctx.SourceLexicalParent; scope != nil; scope = scope.SourceLexicalParent {
						if sameErasureClassName(raw, scope.ClassName) && len(scope.ClassTypeParams) > 0 {
							args := make([]types.JavaType, len(scope.ClassTypeParams))
							for i, p := range scope.ClassTypeParams {
								args[i] = types.NewJavaTypeVariable(p)
							}
							return types.NewParameterizedType(raw, args)
						}
					}
				}
			}
		}
		if own := RecoverThisFieldInstantiatedType(ctx, field); own != nil {
			return own
		}
		if own := recoverThisTypeVariableField(ctx, field); own != nil {
			return own
		}
		if lexical := recoverLexicalEnclosingFieldReceiver(ctx, field); lexical != nil {
			return lexical
		}
		if ctx.SiblingClassSig == nil || ctx.SiblingFieldSig == nil {
			return nil
		}
		receiver, ok := types.AsParameterizedType(recover(field.Object, depth+1))
		if !ok || receiver == nil {
			raw, known := types.RawClassFQN(field.Object.Type())
			if known && ctx.RetainUnprovedSource && ctx.IsTypeParam(raw) {
				if boundPT := typeVarParameterizedBound(ctx, raw); boundPT != nil {
					receiver = boundPT
					ok = true
				}
			}
		}
		if !ok || receiver == nil {
			raw, known := types.RawClassFQN(field.Object.Type())
			sig, _, available := ctx.SiblingClassSig(strings.ReplaceAll(raw, ".", "/"))
			if !known || !available || len(types.ClassFormalTypeParamNames(sig)) != 0 {
				return nil
			}
			receiver, _ = types.AsParameterizedType(types.NewParameterizedType(raw, nil))
		}
		if ctx.RetainUnprovedSource && len(receiver.OwnerSegments) > 1 {
			if recovered := recoverOwnerSegmentsFieldType(ctx, receiver, field); recovered != nil {
				return recovered
			}
		}
		classSig, _, known := ctx.SiblingClassSig(strings.ReplaceAll(receiver.RawClassName, ".", "/"))
		if !known || len(types.SourceClassFormalNames(ctx, receiver.RawClassName, classSig)) != len(receiver.TypeArgs) {
			return nil
		}
		recovered := types.ResolveInstantiatedFieldType(ctx, ctx.SiblingClassSig, ctx.SiblingFieldSig,
			receiver.RawClassName, receiver.TypeArgs, field.Member)
		declaredRaw, declaredOK := types.RawClassFQN(field.Type())
		recoveredRaw, recoveredOK := types.RawClassFQN(recovered)
		matches := declaredOK && recoveredOK && sameErasureClassName(declaredRaw, recoveredRaw)
		if !matches && recovered != nil {
			matches = ScopedErasureView(ctx, recovered, field)
		}
		if !matches || !sourceDenotableJavaType(recovered, ctx) {
			return nil
		}
		return recovered
	}
	return recover(value, 0)
}

// recoverOwnerSegmentsFieldType resolves an instance field on a nested inner
// class parameterized through its enclosing owner segments (e.g.
// `Outer<V, E>.Inner var2; var2.map`), composing formal type-parameter bindings
// across every enclosing segment. Strictly RetainUnprovedSource.
func recoverOwnerSegmentsFieldType(ctx *class_context.ClassContext, receiver *types.JavaParameterizedType, field *RefMember) types.JavaType {
	if ctx == nil || !ctx.RetainUnprovedSource || receiver == nil || field == nil || ctx.SiblingClassSig == nil || ctx.SiblingFieldSig == nil {
		return nil
	}
	fieldSig, found := ctx.SiblingFieldSig(strings.ReplaceAll(receiver.RawClassName, ".", "/"), field.Member)
	if !found || fieldSig == "" {
		return nil
	}
	parsed := types.ParseSignature(fieldSig)
	if parsed == nil {
		return nil
	}
	sigma := map[string]types.JavaType{}
	for _, seg := range receiver.OwnerSegments {
		if seg.BinaryName == "" || len(seg.TypeArgs) == 0 {
			continue
		}
		segSig, _, ok := ctx.SiblingClassSig(strings.ReplaceAll(seg.BinaryName, ".", "/"))
		if !ok || segSig == "" {
			continue
		}
		formals := types.ClassFormalTypeParamNames(segSig)
		if len(formals) != len(seg.TypeArgs) {
			continue
		}
		for i, name := range formals {
			if seg.TypeArgs[i] != nil {
				sigma[name] = seg.TypeArgs[i]
			}
		}
	}
	if len(sigma) == 0 {
		return nil
	}
	recovered := types.SubstituteTypeVars(parsed, sigma)
	declaredRaw, declaredOK := types.RawClassFQN(field.Type())
	recoveredRaw, recoveredOK := types.RawClassFQN(recovered)
	matches := declaredOK && recoveredOK && sameErasureClassName(declaredRaw, recoveredRaw)
	if !matches && recovered != nil {
		matches = ScopedErasureView(ctx, recovered, field)
	}
	if !matches || !sourceDenotableJavaType(recovered, ctx) {
		return nil
	}
	return recovered
}

// Bare/array field formals are recorded separately from parameterized object
// Signatures. In a member their declaration may belong to an enclosing class;
// an empty member ClassSig cannot supply or erase that binder by itself.
func recoverThisTypeVariableField(ctx *class_context.ClassContext, field *RefMember) types.JavaType {
	ref, known := UnpackSoltValue(field.Object).(*JavaRef)
	if !known || ref == nil || !ref.IsThis || ref.CustomValue != nil || ref.StackVar != nil {
		return nil
	}
	decl := ctx.FieldTypeVar(class_context.SafeIdentifier(field.Member))
	name := strings.TrimSuffix(decl, strings.Repeat("[]", strings.Count(decl, "[]")))
	if name == "" || !ctx.IsTypeParam(name) {
		return nil
	}
	for _, shadow := range types.MethodFormalTypeParamNames(ctx.CurrentMethodSig) {
		if name == shadow {
			return nil
		}
	}
	target := types.ParseSignature(strings.Repeat("[", strings.Count(decl, "[]")) + "T" + name + ";")
	erased, valid := SourceTypeErasure(target, ctx)
	if !valid || erased != bindingType(field.Type()) {
		return nil
	}
	return target
}

// typeVarParameterizedBound returns the first declared parameterized upper bound
// of an in-scope type variable (method scope, then class scope, then lexical
// enclosing scopes).
func typeVarParameterizedBound(ctx *class_context.ClassContext, tvName string) *types.JavaParameterizedType {
	if ctx == nil || tvName == "" {
		return nil
	}
	scopes := make([]string, 0, 2+len(ctx.LexicalTypeParamSignatures))
	scopes = append(scopes, ctx.CurrentMethodSig, ctx.ClassSig)
	scopes = append(scopes, ctx.LexicalTypeParamSignatures...)
	for _, sig := range scopes {
		if sig == "" {
			continue
		}
		found := false
		for _, formal := range types.ClassFormalTypeParamNames(sig) {
			if formal == tvName {
				found = true
				break
			}
		}
		if !found {
			continue
		}
		for _, bound := range types.DeclaredFormalTypeParamBounds(sig)[tvName] {
			if pt, ok := types.AsParameterizedType(bound); ok && pt != nil {
				return pt
			}
		}
		return nil
	}
	return nil
}

func recoverStaticFieldParameterizedType(ctx *class_context.ClassContext, staticField *JavaClassMember) types.JavaType {
	if ctx == nil || !ctx.RetainUnprovedSource || staticField == nil || staticField.Member == "" {
		return nil
	}
	fieldSig := ""
	if sameErasureClassName(staticField.Name, ctx.ClassName) {
		fieldSig = ctx.FieldSignature(class_context.SafeIdentifier(staticField.Member))
		if fieldSig == "" {
			fieldSig = ctx.FieldSignature(staticField.Member)
		}
	}
	if fieldSig == "" && ctx.SiblingFieldSig != nil && staticField.Name != "" {
		fieldSig, _ = ctx.SiblingFieldSig(strings.ReplaceAll(staticField.Name, ".", "/"), staticField.Member)
	}
	if fieldSig == "" {
		return nil
	}
	recovered := types.ParseSignature(fieldSig)
	if recovered == nil || staticFieldTypeHasTypeVar(recovered, 0) {
		return nil
	}
	declaredRaw, declaredOK := types.RawClassFQN(staticField.Type())
	recoveredRaw, recoveredOK := types.RawClassFQN(recovered)
	if !declaredOK || !recoveredOK || !sameErasureClassName(declaredRaw, recoveredRaw) || !sourceDenotableJavaType(recovered, ctx) {
		return nil
	}
	return recovered
}

func staticFieldTypeHasTypeVar(t types.JavaType, depth int) bool {
	if t == nil || depth > 32 {
		return depth > 32
	}
	if _, isTV := types.TypeVariableName(t); isTV {
		return true
	}
	if t.IsArray() {
		return staticFieldTypeHasTypeVar(t.ElementType(), depth+1)
	}
	if w, ok := t.(*types.JavaWildcardType); ok {
		return w.Bound != nil && staticFieldTypeHasTypeVar(w.Bound, depth+1)
	}
	if pt, ok := types.AsParameterizedType(t); ok && pt != nil {
		for _, arg := range pt.TypeArgs {
			if staticFieldTypeHasTypeVar(arg, depth+1) {
				return true
			}
		}
		for _, seg := range pt.OwnerSegments {
			for _, arg := range seg.TypeArgs {
				if staticFieldTypeHasTypeVar(arg, depth+1) {
					return true
				}
			}
		}
	}
	return false
}
