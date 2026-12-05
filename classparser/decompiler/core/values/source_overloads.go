package values

import (
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func (f *FunctionCallExpression) sourceOverloadWitness() callbinding.Witness {
	kind := callbinding.Virtual
	switch {
	case f.IsStatic || f.Kind == InvokeStatic:
		kind = callbinding.Static
	case f.IsSpecialInvoke || f.Kind == InvokeSpecial:
		kind = callbinding.Special
	case f.Kind == InvokeInterface:
		kind = callbinding.Interface
	}
	return callbinding.Witness{Owner: strings.ReplaceAll(f.ClassName, ".", "/"), Name: f.FunctionName, Desc: f.Descriptor, Kind: kind}
}

func (f *FunctionCallExpression) sourceOverloads(ctx *class_context.ClassContext) (*callbinding.Method, []callbinding.SourceOverload, bool) {
	w := f.sourceOverloadWitness()
	receiver := w.Owner
	if (w.Kind == callbinding.Virtual || w.Kind == callbinding.Interface) && f.Object != nil {
		if desc, known := SourceTypeErasure(f.Object.Type(), ctx); known && strings.HasPrefix(desc, "L") {
			actual := callbinding.Name(desc)
			if callbinding.Assignable(desc, "L"+w.Owner+";", boundedAssignableProvider(ctx)) {
				receiver = actual
			}
		}
	}
	return callbinding.SourceOverloads(w, receiver, strings.ReplaceAll(ctx.ClassName, ".", "/"), len(f.Arguments), ctx.InvocationMetadata, ctx.Work)
}

// argumentOverloadView supplies casts for arguments whose source form can
// change overload selection. A known empty view keeps a literal null bare.
func (f *FunctionCallExpression) argumentOverloadView(i int, ctx *class_context.ClassContext) (cast types.JavaType, known bool) {
	if ctx == nil || ctx.InvocationMetadata == nil || f.bindingPlanned || f.Kind == InvokeDynamic || i < 0 || i >= len(f.Arguments) {
		return nil, false
	}
	arg := f.Arguments[i]
	if isNilJavaValue(arg) {
		return nil, false
	}
	isNull := IsNullLiteral(valueUnwrapSlot(arg))
	poly := isWitnessLambdaArg(arg)
	primitive := bindingType(arg.Type())
	box := boxedInvocationType(primitive)
	if !isNull && !poly && box == "" {
		return nil, false
	}
	params, _, err := callbinding.Descriptor(f.Descriptor)
	if err != nil || len(params) != len(f.Arguments) || !callbinding.Reference(params[i]) {
		return nil, false
	}
	target, rivals, complete := f.sourceOverloads(ctx)
	if target == nil {
		return nil, false
	}
	provider := boundedAssignableProvider(ctx)
	erased := f.witnessDescriptorParamType(i)
	if isNull {
		// Descriptor subtyping is only a specificity proof for concrete
		// formals. Generic formals can be narrower after substitution.
		if target.Generic || target.Signature != "" {
			_, captured := f.captureInputFormals(ctx)
			return nil, complete && len(rivals) == 0 && i < len(captured) && types.IsWildcardType(captured[i])
		}
		for _, rival := range rivals {
			if rival.Expanded || !callbinding.Reference(rival.Parameters[i]) ||
				!f.overloadCompanionsFit(rival.Parameters, i, ctx, provider) {
				continue
			}
			if rival.Method.Generic || rival.Method.Signature != "" || !overloadMoreSpecific(params, rival.Parameters, provider) {
				return erased, true
			}
		}
		return nil, complete
	}
	if poly {
		if !strings.HasPrefix(params[i], "L") || params[i] == "Ljava/lang/Object;" {
			return nil, false
		}
		for _, rival := range rivals {
			formal := rival.Parameters[i]
			if formal == params[i] || formal != "Ljava/lang/Object;" && !functionalOverloadFormal(formal, provider) ||
				!f.overloadCompanionsFit(rival.Parameters, i, ctx, provider) {
				continue
			}
			if parameter := f.FunctionalTargetParamType(i, ctx); parameter != nil {
				return parameter, true
			}
			actual := arg.Type()
			if _, ok := types.AsParameterizedType(actual); ok && bindingType(actual) == params[i] && sourceDenotableJavaType(actual, ctx) {
				return actual, true
			}
			return erased, true
		}
		return nil, false
	}
	// Casting the primitive in a reference context restores boxing before
	// overload resolution can select a primitive formal by strict invocation.
	if !callbinding.Assignable(box, params[i], provider) &&
		!provenOverloadWidening(strings.ReplaceAll(callbinding.Name(box), "/", "."), strings.ReplaceAll(callbinding.Name(params[i]), "/", "."), ctx) {
		return nil, false
	}
	for _, rival := range rivals {
		formal := rival.Parameters[i]
		if !callbinding.Reference(formal) && callbinding.PrimitiveWidening(primitive, formal) &&
			f.overloadCompanionsFit(rival.Parameters, i, ctx, provider) {
			return erased, true
		}
	}
	return nil, false
}

func overloadMoreSpecific(selected, other []string, provider callbinding.Provider) bool {
	for i, formal := range selected {
		if !callbinding.Assignable(formal, other[i], provider) &&
			(callbinding.Reference(formal) || !callbinding.PrimitiveWidening(formal, other[i])) {
			return false
		}
	}
	return true
}

func (f *FunctionCallExpression) overloadCompanionsFit(params []string, skip int, ctx *class_context.ClassContext, provider callbinding.Provider) bool {
	for i, formal := range params {
		if i == skip || isNilJavaValue(f.Arguments[i]) {
			continue
		}
		arg := f.Arguments[i]
		switch {
		case IsNullLiteral(valueUnwrapSlot(arg)):
			if !callbinding.Reference(formal) {
				return false
			}
		case isWitnessLambdaArg(arg):
			if formal != "Ljava/lang/Object;" && !functionalOverloadFormal(formal, provider) {
				return false
			}
		default:
			actual, _ := SourceTypeErasure(sourceArgumentType(ctx, arg, newReceiverTypeQuery()), ctx)
			if actual == "" || callbinding.Assignable(actual, formal, provider) ||
				!callbinding.Reference(actual) && callbinding.PrimitiveWidening(actual, formal) {
				continue
			}
			if callbinding.Reference(actual) && callbinding.Reference(formal) {
				// Missing ancestry cannot disprove applicability. A complete
				// chain, including every interface edge, can do so.
				if !completeOverloadAncestry(actual, provider) {
					continue
				}
			} else if boxed := boxedInvocationType(actual); boxed != "" && callbinding.Assignable(boxed, formal, provider) {
				continue
			} else {
				for _, primitive := range []string{"Z", "B", "S", "C", "I", "J", "F", "D"} {
					if boxedInvocationType(primitive) == actual && callbinding.PrimitiveWidening(primitive, formal) {
						actual = formal
						break
					}
				}
				if actual == formal {
					continue
				}
			}
			return false
		}
	}
	return true
}

func completeOverloadAncestry(descriptor string, provider callbinding.Provider) bool {
	if provider == nil || !strings.HasPrefix(descriptor, "L") {
		return false
	}
	queue := []string{callbinding.Name(descriptor)}
	seen := map[string]bool{}
	for len(queue) != 0 {
		owner := queue[0]
		queue = queue[1:]
		if owner == "java/lang/Object" || seen[owner] {
			continue
		}
		c, known := provider(owner)
		if !known || c.Name != owner || !c.ParentsComplete {
			return false
		}
		seen[owner] = true
		queue = append(queue, c.Parents...)
	}
	return true
}

func functionalOverloadFormal(descriptor string, provider callbinding.Provider) bool {
	if provider == nil || !strings.HasPrefix(descriptor, "L") {
		return false
	}
	queue := []string{callbinding.Name(descriptor)}
	seen := map[string]bool{}
	methods := map[string]bool{}
	for len(queue) != 0 {
		owner := queue[0]
		queue = queue[1:]
		if owner == "java/lang/Object" || seen[owner] {
			continue
		}
		c, known := provider(owner)
		if !known || c.Name != owner || !c.IsInterface || !c.MembersComplete || !c.ParentsComplete || len(c.Methods) > 4096 {
			return false
		}
		seen[owner] = true
		for _, m := range c.Methods {
			if !m.Public || m.Static || m.Bridge || m.SourceInaccessible {
				continue
			}
			end := strings.IndexByte(m.Desc, ')')
			if end < 0 {
				return false
			}
			key := m.Name + m.Desc[:end+1]
			switch key {
			case "equals(Ljava/lang/Object;)", "hashCode()", "toString()":
				continue
			}
			if _, exists := methods[key]; !exists {
				methods[key] = !m.AccessFlagsKnown || m.AccessFlags&0x400 != 0
			}
		}
		queue = append(queue, c.Parents...)
	}
	count := 0
	for _, abstract := range methods {
		if abstract {
			count++
		}
	}
	return count == 1
}

func boxedInvocationType(primitive string) string {
	switch primitive {
	case "Z":
		return "Ljava/lang/Boolean;"
	case "B":
		return "Ljava/lang/Byte;"
	case "S":
		return "Ljava/lang/Short;"
	case "C":
		return "Ljava/lang/Character;"
	case "I":
		return "Ljava/lang/Integer;"
	case "J":
		return "Ljava/lang/Long;"
	case "F":
		return "Ljava/lang/Float;"
	case "D":
		return "Ljava/lang/Double;"
	}
	return ""
}
