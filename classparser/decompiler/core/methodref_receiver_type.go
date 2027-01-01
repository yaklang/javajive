package core

import (
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// The instantiated SAM descriptor erases receiver arguments: Optional<String>
// becomes Optional even when its result is String. A materialized method ref
// then needs Function<Optional<String>,String>, not Function<Optional,String>.
// Recover only a declaration-proved receiver type variable returned by a
// zero-argument method. Keep the method reference itself: inserting a result
// CHECKCAST into a replacement lambda changes erased calls that discard it.
func methodRefReceiverType(ctx *class_context.ClassContext, fi types.JavaType, impl *values.JavaClassMember, instantiated values.JavaValue, captures int) types.JavaType {
	if impl == nil || captures != 0 || (impl.RefKind != RefInvokeVirtual && impl.RefKind != RefInvokeInterface) ||
		!strings.HasPrefix(impl.Description, "()L") || !strings.HasSuffix(impl.Description, ";") {
		return fi
	}
	pt, ok := types.AsParameterizedType(fi)
	if !ok || len(pt.TypeArgs) == 0 || pt.TypeArgs[0] == nil {
		return fi
	}
	// These SAMs have exactly one receiver input, represented by type arg 0.
	switch pt.RawClassName {
	case "java.util.function.Function", "java.util.function.ToIntFunction", "java.util.function.ToLongFunction", "java.util.function.ToDoubleFunction":
	default:
		if ctx == nil || !ctx.RetainUnprovedSource || !customFirstArgReceiverSAM(ctx, pt) {
			return fi
		}
	}
	mt, err := types.ParseMethodDescriptor(t19MethodTypeDesc(instantiated))
	if err != nil || mt.FunctionType() == nil || len(mt.FunctionType().ParamTypes) != 1 {
		return fi
	}
	owner := strings.ReplaceAll(impl.Name, "/", ".")
	samOwner, ok := types.ClassFQNOf(mt.FunctionType().ParamTypes[0])
	if !ok {
		return fi
	}
	receiver, ok := pt.TypeArgs[0].RawType().(*types.JavaClass)
	if !ok || receiver.Name != samOwner {
		return fi // keep an already parameterized target or a different receiver
	}
	if samOwner != owner {
		if ctx == nil || !ctx.RetainUnprovedSource {
			return fi
		}
		return methodRefSubtypeWildcardReceiverType(ctx, fi, pt, impl, owner, samOwner)
	}
	classSig, methodSig := methodRefReceiverSignature(ctx, impl)
	formals := types.ClassFormalTypeParamNames(classSig)
	if len(formals) == 0 || len(types.MethodFormalTypeParamNames(methodSig)) != 0 {
		return fi
	}
	params, ret := types.ParseMethodSignature(methodSig)
	if ret == nil || len(params) != 0 {
		return fi
	}
	formal, ok := ret.RawType().(*types.JavaClass)
	if !ok {
		return fi
	}
	result := mt.FunctionType().ReturnType
	if primitive, ok := result.RawType().(*types.JavaPrimer); ok {
		wrapper := map[string]string{types.JavaInteger: "java.lang.Integer", types.JavaLong: "java.lang.Long", types.JavaDouble: "java.lang.Double"}[primitive.Name]
		if wrapper == "" {
			return fi
		}
		result = types.NewJavaClass(wrapper)
	}
	args := make([]types.JavaType, len(formals))
	found := false
	for i, name := range formals {
		args[i] = &types.JavaWildcardType{}
		if name == formal.Name {
			args[i] = result
			found = true
		}
	}
	if !found {
		return fi
	}
	updated := append([]types.JavaType(nil), pt.TypeArgs...)
	updated[0] = types.NewParameterizedType(owner, args)
	return types.NewParameterizedType(pt.RawClassName, updated)
}

// When an unbound method reference `Base::self` (where `Base<..., C>` returns
// a class formal `C`, such as an F-bounded fluent constraint method) is adapted
// to a SAM whose instantiated input is a generic subtype `Sub` (`Function<Sub, Sub>`),
// leaving `Sub` raw erases all of `Sub`'s supertypes under JLS §4.8 so `Base::self`
// returns raw `Base` instead of `Sub`. Parameterizing `Sub<?, ...>` preserves
// `Sub`'s parameterized supertype binding without inventing concrete type args.
func methodRefSubtypeWildcardReceiverType(ctx *class_context.ClassContext, fi types.JavaType, pt *types.JavaParameterizedType, impl *values.JavaClassMember, owner, samOwner string) types.JavaType {
	if ctx == nil || ctx.InvocationMetadata == nil {
		return fi
	}
	samBinary := strings.ReplaceAll(samOwner, ".", "/")
	ownerBinary := strings.ReplaceAll(owner, ".", "/")
	if !callbinding.Assignable("L"+samBinary+";", "L"+ownerBinary+";", ctx.InvocationMetadata) {
		return fi
	}
	classSig, methodSig := methodRefReceiverSignature(ctx, impl)
	ownerFormals := types.ClassFormalTypeParamNames(classSig)
	if len(ownerFormals) == 0 || len(types.MethodFormalTypeParamNames(methodSig)) != 0 {
		return fi
	}
	params, ret := types.ParseMethodSignature(methodSig)
	if ret == nil || len(params) != 0 {
		return fi
	}
	formal, ok := ret.RawType().(*types.JavaClass)
	if !ok {
		return fi
	}
	returnsOwnerFormal := false
	for _, n := range ownerFormals {
		if n == formal.Name {
			returnsOwnerFormal = true
			break
		}
	}
	if !returnsOwnerFormal {
		return fi
	}
	samSig := ""
	if ctx.SiblingClassSig != nil {
		if sig, _, known := ctx.SiblingClassSig(samBinary); known {
			samSig = sig
		}
	}
	if samSig == "" {
		if meta, known := ctx.InvocationMetadata(samBinary); known {
			samSig = meta.Signature
		}
	}
	samFormals := types.ClassFormalTypeParamNames(samSig)
	if len(samFormals) == 0 {
		return fi
	}
	wildcards := make([]types.JavaType, len(samFormals))
	for i := range wildcards {
		wildcards[i] = &types.JavaWildcardType{}
	}
	updated := append([]types.JavaType(nil), pt.TypeArgs...)
	updated[0] = types.NewParameterizedType(samOwner, wildcards)
	return types.NewParameterizedType(pt.RawClassName, updated)
}

func methodRefReceiverSignature(ctx *class_context.ClassContext, impl *values.JavaClassMember) (string, string) {
	owner := strings.ReplaceAll(impl.Name, ".", "/")
	if ctx != nil && ctx.SiblingClassSig != nil {
		if classSig, methods, ok := ctx.SiblingClassSig(owner); ok {
			return classSig, methods[class_context.MethodDescKey(impl.Member, impl.Description)]
		}
	}
	// JDK declarations are outside the sibling classpath. This bounded metadata
	// table supplies the same Signature evidence, without guessing from a name
	// such as "get" on an arbitrary application class.
	switch owner {
	case "java/util/Optional", "java/util/function/Supplier", "java/util/ServiceLoader$Provider":
		if impl.Member == "get" {
			return "<T:Ljava/lang/Object;>Ljava/lang/Object;", "()TT;"
		}
	case "java/util/concurrent/Callable":
		if impl.Member == "call" {
			return "<V:Ljava/lang/Object;>Ljava/lang/Object;", "()TV;"
		}
	case "java/util/Iterator":
		if impl.Member == "next" {
			return "<E:Ljava/lang/Object;>Ljava/lang/Object;", "()TE;"
		}
	case "java/util/Map$Entry":
		sig := "<K:Ljava/lang/Object;V:Ljava/lang/Object;>Ljava/lang/Object;"
		if impl.Member == "getKey" {
			return sig, "()TK;"
		}
		if impl.Member == "getValue" {
			return sig, "()TV;"
		}
	}
	return "", ""
}

func customFirstArgReceiverSAM(ctx *class_context.ClassContext, pt *types.JavaParameterizedType) bool {
	if ctx == nil || pt == nil || pt.RawClassName == "" || len(pt.TypeArgs) == 0 {
		return false
	}
	binary := strings.ReplaceAll(pt.RawClassName, ".", "/")
	var classSig string
	var methods map[string]string
	if ctx.SiblingClassSig != nil {
		if sig, m, ok := ctx.SiblingClassSig(binary); ok {
			classSig, methods = sig, m
		}
	}
	if classSig == "" && ctx.InvocationMetadata != nil {
		if meta, ok := ctx.InvocationMetadata(binary); ok && meta.Name == binary {
			classSig = meta.Signature
			methods = map[string]string{}
			for _, method := range meta.Methods {
				methods[class_context.MethodDescKey(method.Name, method.Desc)] = method.Signature
			}
		}
	}
	formals := types.ClassFormalTypeParamNames(classSig)
	if len(formals) == 0 || len(formals) != len(pt.TypeArgs) {
		return false
	}
	firstFormal := formals[0]
	for _, ms := range methods {
		if strings.HasPrefix(ms, "(T"+firstFormal+";)") {
			return true
		}
	}
	_, ifaces := types.ParseClassSignatureSupers(classSig)
	for _, iface := range ifaces {
		ipt, ok := types.AsParameterizedType(iface)
		if !ok || ipt == nil || len(ipt.TypeArgs) == 0 || ipt.TypeArgs[0] == nil {
			continue
		}
		switch ipt.RawClassName {
		case "java.util.function.Function", "java.util.function.ToIntFunction", "java.util.function.ToLongFunction", "java.util.function.ToDoubleFunction":
			if tv, ok := types.TypeVariableName(ipt.TypeArgs[0]); ok && tv == firstFormal {
				return true
			}
			if jc, ok := ipt.TypeArgs[0].RawType().(*types.JavaClass); ok && jc != nil && jc.Name == firstFormal {
				return true
			}
		}
	}
	return false
}
