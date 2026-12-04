package core

import (
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// resolveLambdaReturnTypevarRetained generalizes the JDK-only return-position
// type-variable recovery to any functional interface whose generic SAM result
// is a class variable of the interface. When the enclosing method returns that
// interface instantiated with an in-scope type variable (`Function2<T1,T2,V>`)
// while the bootstrap's instantiated SAM result is the erased Object, the
// lambda body's `Object` result needs the source's unchecked `(V)` view. The
// instantiated result is solved from the interface's own declared Signature
// (never a name), so the cast target is the variable the SAM result denotes.
// Retained-source (compatibility) mode only.
func resolveLambdaReturnTypevarRetained(d *Decompiler, resultType types.JavaType, samName string, static []values.JavaValue) string {
	if d == nil || !d.RetainUnprovedSource || d.FunctionContext == nil || resultType == nil || len(static) < 3 || samName == "" {
		return ""
	}
	ctx := d.FunctionContext
	if ctx.SiblingClassSig == nil || ctx.CurrentMethodSig == "" {
		return ""
	}
	// Only an erased Object instantiated result lost a variable cast.
	_, instantiatedReturn, err := callbinding.Descriptor(t19MethodTypeDesc(static[2]))
	if err != nil || instantiatedReturn != "Ljava/lang/Object;" {
		return ""
	}
	fiRaw, ok := types.RawClassFQN(resultType)
	if !ok || fiRaw == "" {
		return ""
	}
	sig := ctx.CurrentMethodSig
	if strings.HasPrefix(sig, "<") {
		depth := 0
		for i, c := range sig {
			if c == '<' {
				depth++
			} else if c == '>' {
				depth--
				if depth == 0 {
					sig = sig[i+1:]
					break
				}
			}
		}
	}
	_, enclosingReturn := types.ParseMethodSignature(sig)
	pt, ok := types.AsParameterizedType(enclosingReturn)
	if !ok || pt == nil || len(pt.TypeArgs) == 0 || !sameRawTypeName(pt.RawClassName, fiRaw) {
		return ""
	}
	erasedDesc := t19MethodTypeDesc(static[0])
	n, err := ParamCountOfDescriptor(erasedDesc)
	if err != nil {
		return ""
	}
	_, ret, methodFormals := types.ResolveInstantiatedSignatureExact(ctx, ctx.SiblingClassSig, fiRaw, pt.TypeArgs, samName, erasedDesc, n)
	if ret == nil || len(methodFormals) != 0 {
		return ""
	}
	if wildcard, isWildcard := ret.(*types.JavaWildcardType); isWildcard {
		if wildcard == nil || wildcard.Variant != "extends" || wildcard.Bound == nil {
			return ""
		}
		ret = wildcard.Bound
	}
	name, isVariable := types.TypeVariableName(ret)
	if !isVariable {
		if jc, isClass := ret.RawType().(*types.JavaClass); isClass && jc != nil {
			name = jc.Name
		}
	}
	if name == "" || !ctx.IsTypeParam(name) {
		return ""
	}
	return name
}