package core

import (
	"fmt"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

// t19ForwardingLambda renders an ordinary-implementation partial application
// (`captured` leading arguments bound, the rest supplied by the SAM) as an
// explicit forwarding arrow. A Java method reference can bind only a receiver;
// the bootstrap protocol's original semantics are exactly "call impl with the
// captured values followed by the SAM arguments". Captured operands are
// restricted to side-effect-free stable values (locals, literals, class
// constants): the metafactory evaluates captures eagerly once, while an arrow
// body would re-evaluate an arbitrary expression on every call.
// Retained-source (compatibility) mode only; nil means "not representable".
func t19ForwardingLambda(d *Decompiler, static []values.JavaValue, impl *values.JavaClassMember, captured []values.JavaValue, resultType types.JavaType) values.JavaValue {
	if d == nil || !d.RetainUnprovedSource || impl == nil || len(static) < 3 || class_context.SafeIdentifier(impl.Member) != impl.Member && impl.Member != "<init>" {
		return nil
	}
	for _, c := range captured {
		switch values.UnpackSoltValue(c).(type) {
		case *values.JavaRef, *values.JavaLiteral, *values.JavaClassValue:
		default:
			return nil
		}
	}
	implParams, _, err := callbinding.Descriptor(impl.Description)
	if err != nil {
		return nil
	}
	samN := t19SAMParamCount(static)
	var receiver values.JavaValue
	bound := captured
	switch impl.RefKind {
	case RefInvokeStatic, RefNewInvokeSpecial:
	case RefInvokeVirtual, RefInvokeInterface, RefInvokeSpecial:
		if len(captured) == 0 {
			return nil
		}
		receiver, bound = captured[0], captured[1:]
	default:
		return nil
	}
	if len(bound)+samN != len(implParams) {
		return nil
	}
	return t19BuildForwardingLambda(static, impl, captured, receiver, bound, implParams, samN, "", resultType)
}

// t19PrimitiveUnboxingForwardingLambda renders `recv::m` as an arrow when the
// implementation's erased return is `Object`, the captured receiver is a raw
// local (so `recv::m` has Java return type `Object`), and the bootstrap
// protocol guarantees either:
//   - a primitive SAM result (`int`, etc.) with primitive or boxed instantiated
//     return (JLS 5.1.8 cannot unbox `Object`, so cast to the boxed wrapper), OR
//   - a concrete non-`Object` reference instantiated return (JLS 15.13.2 rejects
//     `Object` where the SAM expects `Target`, so cast to `Target`).
//
// Retained-source (compatibility) mode only; nil means "not representable".
func t19PrimitiveUnboxingForwardingLambda(d *Decompiler, static []values.JavaValue, impl *values.JavaClassMember, captured []values.JavaValue, resultType types.JavaType) values.JavaValue {
	if d == nil || !d.RetainUnprovedSource || impl == nil || len(static) < 3 || len(captured) != 1 ||
		(impl.RefKind != RefInvokeVirtual && impl.RefKind != RefInvokeInterface) ||
		class_context.SafeIdentifier(impl.Member) != impl.Member || impl.Member == "<init>" {
		return nil
	}
	recv, ok := values.UnpackSoltValue(captured[0]).(*values.JavaRef)
	if !ok || recv == nil {
		return nil
	}
	if _, parameterized := types.AsParameterizedType(recv.Type()); parameterized {
		return nil
	}
	if recv.WebDeclType != nil {
		if _, parameterized := types.AsParameterizedType(recv.WebDeclType); parameterized {
			return nil
		}
		if _, isTV := types.TypeVariableName(recv.WebDeclType); isTV {
			return nil
		}
	}
	if recv.IsParam && d.FunctionContext != nil && d.FunctionContext.CurrentMethodSig != "" {
		if slot, known := recv.OriginalParameterSlot(); known {
			if paramType := declaredMethodParamTypeForSlot(d.FunctionContext, slot); paramType != nil {
				if _, parameterized := types.AsParameterizedType(paramType); parameterized {
					return nil
				}
				if _, isTV := types.TypeVariableName(paramType); isTV {
					return nil
				}
			}
		} else if strings.Contains(d.FunctionContext.CurrentMethodSig, "<") {
			return nil
		}
	}
	samParams, samRet, e1 := callbinding.Descriptor(t19MethodTypeDesc(static[0]))
	_, instRet, e2 := callbinding.Descriptor(t19MethodTypeDesc(static[2]))
	implParams, implRet, e3 := callbinding.Descriptor(impl.Description)
	if e1 != nil || e2 != nil || e3 != nil || len(samParams) != len(implParams) || implRet != "Ljava/lang/Object;" {
		return nil
	}
	var wrapper string
	var wrapperDesc string
	switch samRet {
	case "I":
		if instRet == "Ljava/lang/Integer;" || instRet == "I" {
			wrapper = "Integer"
		}
	case "J":
		if instRet == "Ljava/lang/Long;" || instRet == "J" {
			wrapper = "Long"
		}
	case "D":
		if instRet == "Ljava/lang/Double;" || instRet == "D" {
			wrapper = "Double"
		}
	case "Z":
		if instRet == "Ljava/lang/Boolean;" || instRet == "Z" {
			wrapper = "Boolean"
		}
	case "F":
		if instRet == "Ljava/lang/Float;" || instRet == "F" {
			wrapper = "Float"
		}
	case "S":
		if instRet == "Ljava/lang/Short;" || instRet == "S" {
			wrapper = "Short"
		}
	case "B":
		if instRet == "Ljava/lang/Byte;" || instRet == "B" {
			wrapper = "Byte"
		}
	case "C":
		if instRet == "Ljava/lang/Character;" || instRet == "C" {
			wrapper = "Character"
		}
	default:
		if instRet != "Ljava/lang/Object;" && instRet != "V" && callbinding.Reference(instRet) {
			if _, perr := types.ParseDescriptor(instRet); perr == nil {
				wrapperDesc = instRet
			}
		}
	}
	if wrapper == "" && wrapperDesc == "" {
		return nil
	}
	return t19BuildForwardingLambdaWithDesc(static, impl, captured, captured[0], nil, implParams, len(samParams), wrapper, wrapperDesc, resultType)
}

func declaredMethodParamTypeForSlot(ctx *class_context.ClassContext, slot int) types.JavaType {
	if ctx == nil || ctx.CurrentMethodSig == "" || ctx.CurrentMethodDesc == "" {
		return nil
	}
	descParams, _, err := callbinding.Descriptor(ctx.CurrentMethodDesc)
	if err != nil {
		return nil
	}
	_, sigParams, _ := types.ParseMethodSignatureFull(ctx.CurrentMethodSig, ctx)
	if len(sigParams) != len(descParams) {
		return nil
	}
	cur := 0
	if !ctx.IsStatic {
		cur = 1
	}
	for i, d := range descParams {
		if cur == slot {
			return sigParams[i]
		}
		cur++
		if d == "J" || d == "D" {
			cur++
		}
	}
	return nil
}

func t19BuildForwardingLambda(static []values.JavaValue, impl *values.JavaClassMember, captured []values.JavaValue, receiver values.JavaValue, bound []values.JavaValue, implParams []string, samN int, resultWrapper string, resultType types.JavaType) values.JavaValue {
	return t19BuildForwardingLambdaWithDesc(static, impl, captured, receiver, bound, implParams, samN, resultWrapper, "", resultType)
}

func t19BuildForwardingLambdaWithDesc(static []values.JavaValue, impl *values.JavaClassMember, captured []values.JavaValue, receiver values.JavaValue, bound []values.JavaValue, implParams []string, samN int, resultWrapper, resultWrapperDesc string, resultType types.JavaType) values.JavaValue {
	names := make([]string, samN)
	for i := range names {
		names[i] = fmt.Sprintf("fl%d", i)
	}
	replace := func(oldId *utils.VariableId, newId *utils.VariableId) {
		for _, ca := range captured {
			if ca != nil {
				ca.ReplaceVar(oldId, newId)
			}
		}
	}
	var instParams []string
	if len(static) >= 3 {
		if ip, _, err := callbinding.Descriptor(t19MethodTypeDesc(static[2])); err == nil && len(ip) == len(names) {
			instParams = ip
		}
	}
	kind, member, owner := impl.RefKind, impl.Member, impl.Name
	cv := values.NewStreamingCustomValue(func(ctx *class_context.ClassContext, out *workbudget.Writer) error {
		args := make([]string, 0, len(implParams))
		for _, b := range bound {
			args = append(args, b.String(ctx))
		}
		for i, name := range names {
			desc := implParams[len(bound)+i]
			if i < len(instParams) {
				desc = t19ForwardingArgCastDesc(desc, instParams[i])
			}
			if callbinding.Reference(desc) {
				if typ, perr := types.ParseDescriptor(desc); perr == nil && typ != nil {
					name = "(" + typ.String(ctx) + ")(" + name + ")"
				}
			}
			args = append(args, name)
		}
		var call string
		switch kind {
		case RefNewInvokeSpecial:
			call = "new " + t19OwnerSource(owner, ctx) + "(" + strings.Join(args, ",") + ")"
		case RefInvokeStatic:
			call = t19OwnerSource(owner, ctx) + "." + class_context.SafeIdentifier(member) + "(" + strings.Join(args, ",") + ")"
		default:
			call = receiver.String(ctx) + "." + class_context.SafeIdentifier(member) + "(" + strings.Join(args, ",") + ")"
		}
		castTarget := resultWrapper
		if castTarget == "" && resultWrapperDesc != "" {
			if typ, perr := types.ParseDescriptor(resultWrapperDesc); perr == nil && typ != nil {
				castTarget = typ.String(ctx)
			}
		}
		if castTarget != "" {
			call = "(" + castTarget + ")(" + call + ")"
		}
		return out.WriteString("(" + strings.Join(names, ", ") + ") -> " + call)
	}, func() types.JavaType { return resultType }, replace)
	cv.Flag = "lambda"
	cv.CapturesKnown = true
	cv.Captures = captured
	cv.NoOuterCapture = len(captured) == 0
	cv.InstantiatedMtdDesc = t19MethodTypeDesc(static[2])
	return cv
}

// t19ForwardingArgCastDesc narrows an erased `Object` implementation parameter
// cast using the bootstrap protocol's instantiated SAM parameter descriptor.
// When a primitive SAM parameter (e.g. `int`) flows into a generic method
// erased to `Object` (such as a concrete subclass inheriting `R m(Integer)`),
// casting to the boxed wrapper (`Integer`) boxes cleanly and satisfies both
// `m(Integer)` and `m(Object)` without colliding with primitive overloads.
func t19ForwardingArgCastDesc(implDesc, instDesc string) string {
	if implDesc != "Ljava/lang/Object;" {
		return implDesc
	}
	switch instDesc {
	case "I":
		return "Ljava/lang/Integer;"
	case "J":
		return "Ljava/lang/Long;"
	case "D":
		return "Ljava/lang/Double;"
	case "F":
		return "Ljava/lang/Float;"
	case "Z":
		return "Ljava/lang/Boolean;"
	case "B":
		return "Ljava/lang/Byte;"
	case "S":
		return "Ljava/lang/Short;"
	case "C":
		return "Ljava/lang/Character;"
	}
	if instDesc != "" && instDesc != "Ljava/lang/Object;" && callbinding.Reference(instDesc) {
		if _, err := types.ParseDescriptor(instDesc); err == nil {
			return instDesc
		}
	}
	return implDesc
}
