package core

import (
	"reflect"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// A bound method reference can capture a parameterized receiver while its SAM
// accepts the selected method's erased parameters. Targeting that same reference
// through a wildcard capture instead imposes a source constraint absent from the
// bootstrap. Restore an erased receiver view only when owner, declaration and
// all instantiated input/result descriptors agree exactly. The reference stays
// intact: eager receiver checks, dispatch, unboxing and discarded results retain
// their original adaptation. The local's type and identity are never changed.
func methodRefErasedReceiver(ctx *class_context.ClassContext, impl *values.JavaClassMember, actual values.JavaValue, captured []values.JavaValue, captureDescriptor ...string) []values.JavaValue {
	if ctx == nil || ctx.SiblingClassSig == nil || impl == nil || len(captured) != 1 || captured[0] == nil {
		return captured
	}
	allowKind := impl.RefKind == RefInvokeVirtual || impl.RefKind == RefInvokeInterface ||
		(ctx.RetainUnprovedSource && impl.RefKind == RefInvokeSpecial && impl.Member != "<init>")
	if !allowKind {
		return captured
	}
	receiver, ok := types.AsParameterizedType(captured[0].Type())
	owner := strings.ReplaceAll(impl.Name, "/", ".")
	if !ok && ctx.RetainUnprovedSource {
		receiver, ok = retainedMethodRefParameterizedReceiver(ctx, captured[0], owner)
	}
	classSig, methods, known := ctx.SiblingClassSig(strings.ReplaceAll(owner, ".", "/"))
	if !known && ctx.InvocationMetadata != nil {
		meta, ok := ctx.InvocationMetadata(strings.ReplaceAll(owner, ".", "/"))
		if ok && meta.Name == strings.ReplaceAll(owner, ".", "/") && meta.MembersComplete && meta.ParentsComplete {
			classSig, known = meta.Signature, true
			methods = map[string]string{}
			for _, method := range meta.Methods {
				methods[class_context.MethodDescKey(method.Name, method.Desc)] = method.Signature
			}
		}
	}
	formals := types.ClassFormalTypeParamNames(classSig)
	liftedEnclosingFormals := false
	if len(formals) == 0 && ctx.RetainUnprovedSource && strings.ReplaceAll(ctx.ClassName, "/", ".") == owner && len(ctx.ClassTypeParams) > 0 {
		formals = append([]string(nil), ctx.ClassTypeParams...)
		liftedEnclosingFormals = true
	}
	// A raw descriptor for `this` still denotes the class's in-scope type
	// variables. Reconstruct those bindings only for the exact current owner.
	if !ok && strings.ReplaceAll(ctx.ClassName, "/", ".") == owner && len(formals) > 0 {
		if ref, yes := values.UnpackSoltValue(captured[0]).(*values.JavaRef); yes && methodRefCopiesThis(ref) {
			args := make([]types.JavaType, len(formals))
			for i, name := range formals {
				args[i] = types.NewJavaTypeVariable(name)
			}
			receiver, _ = types.AsParameterizedType(types.NewParameterizedType(owner, args))
			ok = true
		}
	}
	// In RetainUnprovedSource mode, `this` of a generic subclass targeting a
	// supertype/superinterface method still carries its class type parameters
	// in Java source; reconstruct the parameterized self type so the inherited
	// owner raw-erasure path below can widen `this` to the declaring owner.
	if !ok && ctx.RetainUnprovedSource && ctx.ClassName != "" {
		selfClass := strings.ReplaceAll(ctx.ClassName, "/", ".")
		if selfClass != owner {
			if ref, yes := values.UnpackSoltValue(captured[0]).(*values.JavaRef); yes && methodRefCopiesThis(ref) {
				selfFormals := types.ClassFormalTypeParamNames(ctx.ClassSig)
				if len(selfFormals) == 0 && len(ctx.ClassTypeParams) > 0 {
					selfFormals = append([]string(nil), ctx.ClassTypeParams...)
				}
				if len(selfFormals) > 0 {
					args := make([]types.JavaType, len(selfFormals))
					for i, name := range selfFormals {
						args[i] = types.NewJavaTypeVariable(name)
					}
					receiver, _ = types.AsParameterizedType(types.NewParameterizedType(selfClass, args))
					ok = true
				}
			}
		}
	}
	if result := methodRefResultBinding(ctx, impl, actual, captured, classSig, methods, known, captureDescriptor...); result != nil {
		return result
	}
	implTokens, implOK := directSamTokens(impl.Description, false)
	actualTokens, actualOK := directSamTokens(t19MethodTypeDesc(actual), false)
	if !ok || !implOK || !actualOK || len(implTokens) != len(actualTokens) {
		return captured
	}
	if receiver.RawClassName != owner {
		if ctx.RetainUnprovedSource && ctx.InvocationMetadata != nil &&
			callbinding.Assignable("L"+strings.ReplaceAll(receiver.RawClassName, ".", "/")+";", "L"+strings.ReplaceAll(owner, ".", "/")+";", ctx.InvocationMetadata) &&
			retainedTypeVarMethodRefNeedsOwnerErase(ctx, receiver, implTokens, actualTokens) {
			result := append([]values.JavaValue(nil), captured...)
			result[0] = &values.CastExpression{Binding: true, Value: captured[0], TargetType: types.NewJavaClass(owner)}
			return result
		}
		return captured
	}
	for i, token := range implTokens {
		if token == actualTokens[i] {
			continue
		}
		// LambdaMetafactory autoboxes primitive SAM parameters (e.g. int/long
		// on a primitive-specialized FI) when adapting a generic impl whose
		// erased parameter is Object or the corresponding boxed wrapper.
		if i < len(implTokens)-1 && isPrimitiveDescriptor(actualTokens[i]) &&
			(token == "Ljava/lang/Object;" || primitiveBoxesTo(actualTokens[i], token)) {
			continue
		}
		// In RetainUnprovedSource mode, a bound receiver parameterized by an
		// in-scope type variable (e.g. Box<T> where <T extends Sub>) whose
		// instantiated SAM narrows the impl formal from Base to Sub rejects
		// (Predicate<Sub>)(recv::m) in javac because Sub is not assignable to T.
		// Viewing the receiver raw restores the impl's Base formal while the
		// outer functional cast retains LambdaMetafactory's Sub entry check.
		if i < len(implTokens)-1 && ctx.RetainUnprovedSource && ctx.InvocationMetadata != nil &&
			callbinding.Assignable(actualTokens[i], token, ctx.InvocationMetadata) &&
			retainedTypeVarMethodRefNeedsOwnerErase(ctx, receiver, implTokens, actualTokens) {
			continue
		}
		// A void SAM intentionally discards the implementation's result.
		// Keep the method reference intact: no result CHECKCAST is introduced.
		// In RetainUnprovedSource mode, an erased Object return or covariant
		// subtype return from the impl (e.g. Set <: Iterable) is adapted by
		// LambdaMetafactory regardless of whether the receiver is viewed raw.
		if i == len(implTokens)-1 && (actualTokens[i] == "V" ||
			(ctx.RetainUnprovedSource && (primitiveBoxesTo(token, actualTokens[i]) ||
				(token == "Ljava/lang/Object;" && strings.HasPrefix(actualTokens[i], "L")) ||
				(ctx.InvocationMetadata != nil && callbinding.Assignable(token, actualTokens[i], ctx.InvocationMetadata))))) {
			continue
		}
		return captured
	}
	if !known || len(formals) == 0 || len(formals) != len(receiver.TypeArgs) {
		if ctx.RetainUnprovedSource && methodRefRetainedWildcardOrBoundedReceiverNeedsErase(receiver, implTokens) {
			result := append([]values.JavaValue(nil), captured...)
			result[0] = &values.CastExpression{Binding: true, Value: captured[0], TargetType: types.NewJavaClass(owner)}
			return result
		}
		return captured
	}
	signature := methods[class_context.MethodDescKey(impl.Member, impl.Description)]
	body, _, valid := directSamThrows(signature)
	declared, dok := methodRefDeclarationTokens(body, ctx)
	erased, eok := directSamTokens(impl.Description, false)
	if !valid || !dok || !eok || len(declared) != len(erased) {
		return captured
	}
	bindings := map[string]types.JavaType{}
	for i, name := range formals {
		bindings[name] = receiver.TypeArgs[i]
	}
	bounds := types.ClassFormalTypeParamErasures(classSig)
	if liftedEnclosingFormals {
		if bounds == nil {
			bounds = map[string]string{}
		}
		for _, f := range formals {
			if bounds[f] == "" {
				if erasedDesc, okE := values.SourceTypeErasure(types.NewJavaTypeVariable(f), ctx); okE && strings.HasPrefix(erasedDesc, "L") && strings.HasSuffix(erasedDesc, ";") {
					bounds[f] = strings.ReplaceAll(erasedDesc[1:len(erasedDesc)-1], "/", ".")
				} else {
					bounds[f] = "java.lang.Object"
				}
			}
		}
	}
	conflict := false
	for i, token := range declared {
		if !strings.HasPrefix(token, "T") {
			if token != erased[i] {
				return captured
			}
			continue
		}
		name := token[1 : len(token)-1]
		arg, known := bindings[name]
		if !known || arg == nil {
			return captured
		}
		bound := bounds[name]
		if bound == "" {
			return captured
		}
		if erased[i] != "L"+strings.ReplaceAll(bound, ".", "/")+";" {
			return captured
		}
		// Only an input mismatch needs this view; erasing an unconstrained return
		// alone is unnecessary. Wildcards are checked before RawType (nil embed).
		if i < len(declared)-1 {
			if isPrimitiveDescriptor(actualTokens[i]) {
				if !boxedPrimitiveFitsTypeArg(actualTokens[i], arg) {
					conflict = true
				}
				continue
			}
			typ, err := types.ParseDescriptor(erased[i])
			if err != nil {
				return captured
			}
			if types.IsWildcardType(arg) || !reflect.DeepEqual(arg.RawType(), typ.RawType()) {
				conflict = true
			}
		}
	}
	if !conflict {
		return captured
	}
	result := append([]values.JavaValue(nil), captured...)
	result[0] = &values.CastExpression{Binding: true, Value: captured[0], TargetType: types.NewJavaClass(owner)}
	return result
}

func retainedMethodRefParameterizedReceiver(ctx *class_context.ClassContext, capVal values.JavaValue, owner string) (*types.JavaParameterizedType, bool) {
	if ctx == nil || !ctx.RetainUnprovedSource || capVal == nil || owner == "" {
		return nil, false
	}
	var candidate types.JavaType
	if ref, ok := values.UnpackSoltValue(capVal).(*values.JavaRef); ok && ref != nil {
		if ref.WebDeclType != nil {
			candidate = ref.WebDeclType
		} else if slot, isParam := ref.OriginalParameterSlot(); isParam {
			candidate = declaredMethodParamTypeForSlot(ctx, slot)
		}
	}
	if candidate == nil {
		candidate = capVal.Type()
	}
	if candidate == nil {
		return nil, false
	}
	if pt, ok := types.AsParameterizedType(candidate); ok && pt != nil {
		if pt.RawClassName == owner {
			return pt, true
		}
		if ctx.InvocationMetadata != nil &&
			callbinding.Assignable("L"+strings.ReplaceAll(pt.RawClassName, ".", "/")+";", "L"+strings.ReplaceAll(owner, ".", "/")+";", ctx.InvocationMetadata) {
			return pt, true
		}
	}
	// Bare type variable whose upper bound is a parameterized owner
	// (e.g. `<T, R extends Collection<T>>`, `R var4`, `var4::add` bound to `Consumer<Object>`).
	isInScopeTypeVar := func(name string) bool {
		if name == "" {
			return false
		}
		if ctx.IsTypeParam(name) {
			return true
		}
		for _, m := range types.MethodFormalTypeParamNames(ctx.CurrentMethodSig) {
			if m == name {
				return true
			}
		}
		return false
	}
	tvName := ""
	if n, ok := types.TypeVariableName(candidate); ok && isInScopeTypeVar(n) {
		tvName = n
	} else if jc, ok := candidate.RawType().(*types.JavaClass); ok && jc != nil && isInScopeTypeVar(jc.Name) {
		tvName = jc.Name
	}
	if tvName == "" {
		return nil, false
	}
	for _, sig := range []string{ctx.CurrentMethodSig, ctx.ClassSig} {
		if sig == "" {
			continue
		}
		if b := types.FormalTypeParamBounds(sig)[tvName]; b != nil {
			if pt, ok := types.AsParameterizedType(b); ok && pt != nil {
				if pt.RawClassName == owner {
					return pt, true
				}
				if ctx.InvocationMetadata != nil &&
					callbinding.Assignable("L"+strings.ReplaceAll(pt.RawClassName, ".", "/")+";", "L"+strings.ReplaceAll(owner, ".", "/")+";", ctx.InvocationMetadata) {
					return pt, true
				}
			}
		}
	}
	return nil, false
}

func retainedTypeVarMethodRefNeedsOwnerErase(ctx *class_context.ClassContext, receiver *types.JavaParameterizedType, implTokens, actualTokens []string) bool {
	if ctx == nil || !ctx.RetainUnprovedSource || ctx.InvocationMetadata == nil || receiver == nil || len(receiver.TypeArgs) == 0 || len(implTokens) < 2 || len(implTokens) != len(actualTokens) {
		return false
	}
	last := len(implTokens) - 1
	if implTokens[last] != actualTokens[last] && actualTokens[last] != "V" &&
		!callbinding.Assignable(implTokens[last], actualTokens[last], ctx.InvocationMetadata) {
		return false
	}
	methodFormals := types.MethodFormalTypeParamNames(ctx.CurrentMethodSig)
	isInScope := func(name string) bool {
		if ctx.IsTypeParam(name) {
			return true
		}
		for _, m := range methodFormals {
			if m == name {
				return true
			}
		}
		return false
	}
	tvBounds := map[string]bool{}
	for _, ta := range receiver.TypeArgs {
		if ta == nil {
			continue
		}
		tvName := ""
		if n, ok := types.TypeVariableName(ta); ok && isInScope(n) {
			tvName = n
		} else if !types.IsWildcardType(ta) {
			if jc, ok := ta.RawType().(*types.JavaClass); ok && jc != nil && isInScope(jc.Name) {
				tvName = jc.Name
			}
		}
		if tvName == "" {
			continue
		}
		bound := "java.lang.Object"
		for _, sig := range []string{ctx.CurrentMethodSig, ctx.ClassSig} {
			if sig == "" {
				continue
			}
			if b := types.ClassFormalTypeParamErasures(sig)[tvName]; b != "" {
				bound = b
				break
			}
		}
		tvBounds["L"+strings.ReplaceAll(bound, ".", "/")+";"] = true
	}
	if len(tvBounds) == 0 {
		return false
	}
	matched := false
	for i := 0; i < last; i++ {
		if actualTokens[i] != implTokens[i] && !callbinding.Assignable(actualTokens[i], implTokens[i], ctx.InvocationMetadata) {
			return false
		}
		if tvBounds[actualTokens[i]] {
			matched = true
		}
	}
	return matched
}

func methodRefRetainedWildcardOrBoundedReceiverNeedsErase(receiver *types.JavaParameterizedType, implTokens []string) bool {
	if receiver == nil || len(receiver.TypeArgs) == 0 || len(implTokens) < 2 {
		return false
	}
	hasErasedInput := false
	for _, tok := range implTokens[:len(implTokens)-1] {
		if tok == "Ljava/lang/Object;" {
			hasErasedInput = true
			break
		}
	}
	if !hasErasedInput {
		return false
	}
	for _, ta := range receiver.TypeArgs {
		if ta == nil {
			continue
		}
		if types.IsWildcardType(ta) {
			return true
		}
		if raw, ok := types.RawClassFQN(ta); !ok || raw != "java.lang.Object" {
			return true
		}
	}
	return false
}

func primitiveBoxesTo(prim, boxed string) bool {
	switch prim {
	case "I":
		return boxed == "Ljava/lang/Integer;"
	case "J":
		return boxed == "Ljava/lang/Long;"
	case "D":
		return boxed == "Ljava/lang/Double;"
	case "F":
		return boxed == "Ljava/lang/Float;"
	case "Z":
		return boxed == "Ljava/lang/Boolean;"
	case "B":
		return boxed == "Ljava/lang/Byte;"
	case "S":
		return boxed == "Ljava/lang/Short;"
	case "C":
		return boxed == "Ljava/lang/Character;"
	}
	return false
}

func isPrimitiveDescriptor(desc string) bool {
	switch desc {
	case "I", "J", "D", "F", "Z", "B", "S", "C":
		return true
	}
	return false
}

func boxedPrimitiveFitsTypeArg(prim string, arg types.JavaType) bool {
	if arg == nil {
		return false
	}
	target := arg
	if wc, ok := arg.(*types.JavaWildcardType); ok {
		if wc.Variant != "super" || wc.Bound == nil {
			return false
		}
		target = wc.Bound
	}
	raw, ok := types.RawClassFQN(target)
	if !ok || raw == "" {
		return false
	}
	if raw == "java.lang.Object" {
		return true
	}
	if raw == "java.lang.Number" {
		switch prim {
		case "I", "J", "D", "F", "B", "S":
			return true
		}
		return false
	}
	return primitiveBoxesTo(prim, "L"+strings.ReplaceAll(raw, ".", "/")+";")
}

// Nested parameterizations erase to their class head. They constrain Java
// source binding but do not change a descriptor-exact method reference's
// argument checks. Keep variable tags for bare class formals; method formals
// and arrays of variables remain outside this receiver-only proof.
func methodRefDeclarationTokens(body string, ctx *class_context.ClassContext) ([]string, bool) {
	if tokens, ok := directSamTokens(body, true); ok {
		return tokens, true
	}
	if !strings.HasPrefix(body, "(") {
		return nil, false
	}
	_, params, result := types.ParseMethodSignatureFull(body, ctx)
	if result == nil {
		return nil, false
	}
	all := append(append([]types.JavaType(nil), params...), result)
	tokens := make([]string, len(all))
	for i, typ := range all {
		if p, ok := types.AsParameterizedType(typ); ok && !typ.IsArray() {
			tokens[i] = "L" + strings.ReplaceAll(p.RawClassName, ".", "/") + ";"
			continue
		}
		// A non-parameterized token may be primitive, concrete or a variable;
		// reconstruct only identities recoverable without a scope guess.
		if typ == nil || typ.IsArray() {
			return nil, false
		}
		if raw, ok := types.RawClassFQN(typ); ok {
			if strings.Contains(raw, ".") || strings.Contains(raw, "/") {
				tokens[i] = "L" + strings.ReplaceAll(raw, ".", "/") + ";"
			} else {
				tokens[i] = "T" + raw + ";"
			}
		} else {
			primitive := map[string]string{"void": "V", "boolean": "Z", "byte": "B", "char": "C", "short": "S", "int": "I", "long": "J", "float": "F", "double": "D"}
			tokens[i] = primitive[typ.String(ctx)]
			if tokens[i] == "" {
				return nil, false
			}
		}
	}
	return tokens, true
}

func methodRefCopiesThis(ref *values.JavaRef) bool {
	if ref == nil {
		return false
	}
	if ref.IsThis {
		return true
	}
	// Invokedynamic operands are immutable snapshots. Only `this` has an
	// immutable language identity that can be recovered from a direct copy.
	source, ok := values.UnpackSoltValue(ref.Val).(*values.JavaRef)
	return ok && source != nil && source.IsThis
}

// A bare class-formal result can recover its source view from the bootstrap's
// instantiated result. This is an unchecked SAME-owner view: the method
// reference itself retains its eager receiver check and original result cast.
// Inputs must remain descriptor-exact and must not depend on that formal.
func methodRefResultBinding(ctx *class_context.ClassContext, impl *values.JavaClassMember, actual values.JavaValue, captured []values.JavaValue, cs string, methods map[string]string, known bool, captureDescriptor ...string) []values.JavaValue {
	if !known || ctx.InvocationMetadata == nil {
		return nil
	}
	owner := strings.ReplaceAll(impl.Name, "/", ".")
	raw, ok := types.RawClassFQN(captured[0].Type())
	if !ok || strings.ReplaceAll(raw, "/", ".") != owner {
		// The invokedynamic descriptor is the typed capture ABI. Stack-local
		// widening can lose that receiver type; it cannot change this ABI.
		if len(captureDescriptor) != 1 {
			return nil
		}
		inputs, _, err := callbinding.Descriptor(captureDescriptor[0])
		if err != nil || len(inputs) != 1 || inputs[0] != "L"+strings.ReplaceAll(owner, ".", "/")+";" {
			return nil
		}
	}
	formals := types.ClassFormalTypeParamNames(cs)
	if len(formals) != 1 {
		return nil
	}
	body, _, valid := directSamThrows(methods[class_context.MethodDescKey(impl.Member, impl.Description)])
	declared, dok := methodRefDeclarationTokens(body, ctx)
	erased, eok := directSamTokens(impl.Description, false)
	target, tok := directSamTokens(t19MethodTypeDesc(actual), false)
	if !valid || !dok || !eok || !tok || len(declared) != len(erased) || len(target) != len(erased) {
		return nil
	}
	last := len(erased) - 1
	if last < 0 || declared[last] != "T"+formals[0]+";" || !callbinding.Reference(target[last]) || target[last] == erased[last] {
		return nil
	}
	bound := types.ClassFormalTypeParamErasures(cs)[formals[0]]
	if bound == "" || erased[last] != "L"+strings.ReplaceAll(bound, ".", "/")+";" || !callbinding.Assignable(target[last], erased[last], ctx.InvocationMetadata) {
		return nil
	}
	for i := 0; i < last; i++ {
		if declared[i] != erased[i] || target[i] != erased[i] {
			return nil
		}
	}
	family, err := callbinding.FamilyOf(callbinding.Witness{Owner: strings.ReplaceAll(owner, ".", "/"), Name: impl.Member, Desc: impl.Description}, ctx.InvocationMetadata)
	if err != nil || !family.Complete || family.Target == nil || family.Target.Bridge || family.Target.Static || family.Target.Varargs {
		return nil
	}
	inferred, err := types.ParseDescriptor(target[last])
	if err != nil {
		return nil
	}
	result := append([]values.JavaValue(nil), captured...)
	result[0] = &values.CastExpression{Value: captured[0], TargetType: types.NewParameterizedType(owner, []types.JavaType{inferred}), Binding: true}
	return result
}
