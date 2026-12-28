package core

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"

	"github.com/yaklang/javajive/internal/workbudget"
)

func init() {
	SetFamilyAdapter(FamilyLambda, t19LambdaAdapter)
}

func t19LambdaAdapter(req CallSiteRequest, d *Decompiler, sim StackSimulation, resultType types.JavaType) DispatchResult {
	if err := validateLambdaRequest(req); err != nil {
		return invalidDispatch(req, FamilyLambda, DiagBootstrapArgMismatch, err.Error(), resultType)
	}
	static := req.StaticArgs
	var serializedSource SerializableReferenceSource
	serializable := false
	if req.Identity.Name == "altMetafactory" {
		flags, typed := intFromLiteral(static[3])
		serializable = typed && flags&lambdaFlagSerializable != 0
		qualified := false
		if serializable && d != nil && d.SerializableLambdaSource != nil {
			serializedSource, qualified = d.SerializableLambdaSource(req)
		}
		retainedSerializable := serializable && !qualified && d != nil && d.RetainUnprovedSource && d.FunctionContext != nil
		res, handled := inspectAltMetafactoryFlagsWithSerializableSource(req, resultType, qualified || retainedSerializable)
		if handled {
			return res
		}
		flags, _ = intFromLiteral(static[3])
		next := 4
		if flags&lambdaFlagMarkers != 0 {
			n, _ := intFromLiteral(static[next])
			next++
			for _, marker := range static[next : next+n] {
				cv, ok := marker.(*values.JavaClassValue)
				if !ok || cv == nil || cv.Type() == nil {
					return invalidDispatch(req, FamilyLambda, DiagBootstrapArgMismatch, "altMetafactory marker is not a class constant", resultType)
				}
			}
			next += n
		}
		if flags&lambdaFlagBridges != 0 {
			n, _ := intFromLiteral(static[next])
			if n != 0 && (d == nil || !d.RetainUnprovedSource) {
				return unsupportedDispatch(req, FamilyLambda, DiagBootstrapUnknown, "altMetafactory explicit bridge methods require a proven source representation", resultType)
			}
		}
		if len(static) < 3 {
			return invalidDispatch(req, FamilyLambda, DiagBootstrapArgMismatch, "altMetafactory missing sam/impl/instantiated", resultType)
		}
		static = static[:3]

		// Keep qualified serializable lambda check after static/impl unpacking below.
		if serializable && qualified {
			if len(static) < 2 {
				return invalidDispatch(req, FamilyLambda, DiagBootstrapArgMismatch, "lambda metafactory requires impl method handle", resultType)
			}
		}
	}
	if len(static) < 2 {
		return invalidDispatch(req, FamilyLambda, DiagBootstrapArgMismatch, "lambda metafactory requires impl method handle", resultType)
	}
	impl, ok := static[1].(*values.JavaClassMember)
	if !ok || impl == nil {
		return invalidDispatch(req, FamilyLambda, DiagBootstrapArgMismatch,
			fmt.Sprintf("lambda metafactory: unexpected impl method handle type %T", static[1]), resultType)
	}

	// Keep the original DynamicArgs (including SlotValues). The builtin metafactory
	// restores capture order itself; unpacking here would freeze pre-rebind identities
	// and swap captures (T19-C01 / T17-C06).
	capturedEval := t19EvalOrder(req.DynamicArgs)

	if d == nil || d.FunctionContext == nil {
		return unsupportedDispatch(req, FamilyLambda, DiagBootstrapUnknown, "lambda reconstruction requires decompiler context", resultType)
	}
	qualifiedSerializable := false
	if serializable && d.SerializableLambdaSource != nil {
		_, qualifiedSerializable = d.SerializableLambdaSource(req)
	}
	if serializable && qualifiedSerializable {
		return t19SerializableReference(req, d, static, impl, resultType, serializedSource)
	}
	// A typed Serializable ancestor does not set the original bootstrap's
	// serialization flag. Source lambda syntax cannot preserve that distinction.
	if !serializable {
		if name, known := types.RawClassFQN(resultType); known {
			if inherited, _ := LambdaInterfaceSerializable(d.FunctionContext.InvocationMetadata, name, d.Work); inherited {
				return unsupportedLambdaSource(req, "original factory disables serialization on a Serializable target")
			}
		}
		if req.Identity.Name == "altMetafactory" {
			flags, _ := intFromLiteral(req.StaticArgs[3])
			if flags&lambdaFlagMarkers != 0 {
				count, _ := intFromLiteral(req.StaticArgs[4])
				for _, marker := range req.StaticArgs[5 : 5+count] {
					if name, known := types.RawClassFQN(marker.Type()); known {
						if inherited, _ := LambdaInterfaceSerializable(d.FunctionContext.InvocationMetadata, name, d.Work); inherited {
							return unsupportedLambdaSource(req, "original factory disables serialization on a Serializable marker")
						}
					}
				}
			}
		}
	}
	previousOrigin := d.lambdaFactoryOrigin
	d.lambdaFactoryOrigin = &req.OriginPC
	defer func() { d.lambdaFactoryOrigin = previousOrigin }()
	// The existing complete declaration proof can target marker lambdas. A
	// descriptor-only partial target would cast a separately-created lambda,
	// losing the marker at its creation site. Preserve the existing poly form.
	priorPartialBlock := d.blockPartialFunctionalTarget
	d.blockPartialFunctionalTarget = false
	if req.Identity.Name == "altMetafactory" && len(req.StaticArgs) >= 4 {
		flags, _ := intFromLiteral(req.StaticArgs[3])
		hasMarkers := false
		if flags&lambdaFlagMarkers != 0 && len(req.StaticArgs) >= 5 {
			count, _ := intFromLiteral(req.StaticArgs[4])
			hasMarkers = count > 0
		}
		d.blockPartialFunctionalTarget = hasMarkers || flags&lambdaFlagSerializable != 0
	}
	defer func() { d.blockPartialFunctionalTarget = priorPartialBlock }()
	if len(static) >= 3 {
		if inferred := inferDeclaredFunctionalType(d.FunctionContext, resultType, req.CallSiteName, t19MethodTypeDesc(static[0]), t19MethodTypeDesc(static[2])); inferred != nil {
			resultType = inferred
		}
	}

	samN := t19SAMParamCount(static)
	declaration := d.originalLambdaDeclaration(impl)
	if declaration == LambdaDeclarationOrdinary && !t19OrdinaryMethodReferenceShape(impl, len(capturedEval), samN) {
		if forwarded := t19ForwardingLambda(d, static, impl, capturedEval, resultType); forwarded != nil {
			return okDispatch(req, FamilyLambda, t19PreserveMarkersWithDecompiler(d, req, forwarded, resultType), values.EffectCall|values.EffectAllocate)
		}
		return unsupportedDispatch(req, FamilyLambda, DiagBootstrapUnknown, "ordinary implementation partial application has no proven source representation", resultType)
	}
	if declaration != LambdaDeclarationSyntheticBody {
		if forwarded := t19PrimitiveUnboxingForwardingLambda(d, static, impl, capturedEval, resultType); forwarded != nil {
			return okDispatch(req, FamilyLambda, t19PreserveMarkersWithDecompiler(d, req, forwarded, resultType), values.EffectCall|values.EffectAllocate)
		}
	}
	inline := t19ShouldInline(d, impl, len(capturedEval), samN)
	if inline && declaration != LambdaDeclarationSyntheticBody {
		if declaration != LambdaDeclarationOrdinary {
			return unsupportedDispatch(req, FamilyLambda, DiagBootstrapUnknown, "lambda source body requires original synthetic declaration metadata", resultType)
		}
		inline = false
	}
	if inline {
		f := buildinBootstrapMethods["java.lang.invoke.LambdaMetafactory.metafactory"]
		if strings.HasPrefix(impl.Member, "lambda$") {
			if f == nil {
				return unsupportedDispatch(req, FamilyLambda, DiagBootstrapUnknown, "lambda adapter missing", resultType)
			}
			val, err := f(static...)(d, sim, resultType, req.DynamicArgs...)
			if err != nil {
				if errors.Is(err, ErrLambdaSourceUnsupported) {
					return unsupportedLambdaSource(req, err.Error())
				}
				if errors.Is(err, errFixedLambdaParameterTarget) {
					return unsupportedDispatch(req, FamilyLambda, DiagBootstrapUnknown, err.Error(), resultType)
				}
				return invalidDispatch(req, FamilyLambda, DiagBootstrapArgMismatch, err.Error(), resultType)
			}
			return okDispatch(req, FamilyLambda, t19PreserveMarkersWithDecompiler(d, req, val, resultType), values.EffectCall|values.EffectAllocate)
		}
		val, err := t19InlineLambda(req, d, static, impl, capturedEval, resultType)
		if err != nil {
			if errors.Is(err, ErrLambdaSourceUnsupported) {
				return unsupportedLambdaSource(req, err.Error())
			}
			if errors.Is(err, errFixedLambdaParameterTarget) {
				return unsupportedDispatch(req, FamilyLambda, DiagBootstrapUnknown, err.Error(), resultType)
			}
			return invalidDispatch(req, FamilyLambda, DiagBootstrapArgMismatch, err.Error(), resultType)
		}
		return okDispatch(req, FamilyLambda, t19PreserveMarkersWithDecompiler(d, req, val, resultType), values.EffectCall|values.EffectAllocate)
	}

	if val := methodRefCheckedInput(d, req, static, impl, resultType); val != nil {
		return okDispatch(req, FamilyLambda, t19PreserveMarkersWithDecompiler(d, req, val, resultType), values.EffectCall|values.EffectAllocate)
	}
	val := t19MethodRef(req, d, static, impl, req.DynamicArgs, resultType)
	return okDispatch(req, FamilyLambda, t19PreserveMarkersWithDecompiler(d, req, val, resultType), values.EffectCall|values.EffectAllocate)
}

func t19EvalOrder(pop []values.JavaValue) []values.JavaValue {
	out := make([]values.JavaValue, len(pop))
	for i := range pop {
		out[i] = pop[len(pop)-1-i]
	}
	return out
}

func t19SAMParamCount(static []values.JavaValue) int {
	if len(static) >= 3 {
		if n, ok := t19MethodTypeParamCount(static[2]); ok {
			return n
		}
	}
	if len(static) >= 1 {
		if n, ok := t19MethodTypeParamCount(static[0]); ok {
			return n
		}
	}
	return 0
}

func t19MethodTypeParamCount(v values.JavaValue) (int, bool) {
	desc := t19MethodTypeDesc(v)
	if desc == "" {
		return 0, false
	}
	n, err := ParamCountOfDescriptor(desc)
	if err != nil {
		return 0, false
	}
	return n, true
}

func t19MethodTypeDesc(v values.JavaValue) string {
	if v == nil {
		return ""
	}
	if cv, ok := v.(*values.CustomValue); ok {
		s := cv.String(&class_context.ClassContext{})
		if strings.HasPrefix(s, "(") {
			return s
		}
	}
	if s, ok := LiteralStringData(v); ok && strings.HasPrefix(s, "(") {
		return s
	}
	s := v.String(&class_context.ClassContext{})
	if strings.HasPrefix(s, "(") {
		return s
	}
	return ""
}

// t19ShouldInline selects a candidate from handle identity and arity. The
// adapter separately requires original synthetic-declaration evidence before
// invoking a source-body renderer; this heuristic grants no such permission.
func t19ShouldInline(d *Decompiler, impl *values.JavaClassMember, captured, samN int) bool {
	if d == nil || d.FunctionContext == nil || impl == nil {
		return false
	}
	if impl.Member == "<init>" || impl.RefKind == RefNewInvokeSpecial {
		return false
	}
	owner := NormalizeBootstrapOwner(impl.Name)
	current := NormalizeBootstrapOwner(d.FunctionContext.ClassName)
	if owner != current {
		return false
	}
	// Same-class synthetic bodies (javac `lambda$...`) must inline even when the
	// impl handle is invokevirtual/interface. Skipping those kinds first turned
	// `y -> y + field + x` into `var1::lambda$instanceCapture$5` (int receiver).
	if strings.HasPrefix(impl.Member, "lambda$") {
		return true
	}
	// A synthetic method with a distinct bytecode identity can remain a named lambda
	// implementation.
	if strings.Contains(impl.Member, "$lambda-") {
		return false
	}
	switch impl.RefKind {
	case RefInvokeVirtual, RefInvokeInterface:
		return false
	}
	implN, err := ParamCountOfDescriptor(impl.Description)
	if err != nil {
		return false
	}
	switch impl.RefKind {
	case RefInvokeStatic, 0:
		if captured == 0 {
			return false
		}
		return implN == captured+samN
	case RefInvokeSpecial:
		if captured == 0 {
			return false
		}
		if captured == 1 && implN == samN {
			return false
		}
		return implN == captured+samN || implN == captured-1+samN
	default:
		return false
	}
}

func t19InlineLambda(req CallSiteRequest, d *Decompiler, static []values.JavaValue, impl *values.JavaClassMember, captured []values.JavaValue, resultType types.JavaType) (values.JavaValue, error) {
	if d.DumpClassLambdaMethod == nil {
		return nil, fmt.Errorf("DumpClassLambdaMethod is nil")
	}
	ctx := d.FunctionContext
	savedName := ctx.FunctionName
	savedType := ctx.FunctionType
	savedStatic := ctx.IsStatic
	savedSig := ctx.CurrentMethodSig
	savedDesc := ctx.CurrentMethodDesc
	defer func() {
		ctx.FunctionName = savedName
		ctx.FunctionType = savedType
		ctx.IsStatic = savedStatic
		ctx.CurrentMethodSig = savedSig
		ctx.CurrentMethodDesc = savedDesc
	}()

	var lambdaReplace func(oldId *utils.VariableId, newId *utils.VariableId)

	lambdaReplace = func(oldId *utils.VariableId, newId *utils.VariableId) {
		for _, ca := range captured {
			if ca != nil {
				ca.ReplaceVar(oldId, newId)
			}
		}
	}

	source, err := dumpLambdaSourceWithReferenceAdapter(d, impl, captured, resultType, static, req.OriginPC)
	if err != nil {
		return nil, fmt.Errorf("dump lambda method `%s.%s` error: %w", impl.Name, impl.Member, err)
	}
	methodStr := source.Code
	var retTypevarCast string

	var instantiatedMT values.JavaValue
	if len(static) >= 3 {
		instantiatedMT = static[2]
	}
	fiRawName := lambdaReturnPositionTypevar(resultType, instantiatedMT)
	retTypevarCast = resolveLambdaReturnTypevar(d.FunctionContext, fiRawName)
	if retTypevarCast == "" {
		retTypevarCast = resolveLambdaReturnTypevarRetained(d, resultType, req.CallSiteName, static)
	}

	typ := resultType
	var cv *values.CustomValue
	writeFn := func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
		target, rawBridge := t19LambdaReturnCastStrings(funcCtx, cv, retTypevarCast)
		return t19WriteLambdaBodyWithBridge(funcCtx, out, methodStr, captured, target, rawBridge)
	}
	cv = values.NewStreamingCustomValue(writeFn, func() types.JavaType { return typ }, lambdaReplace)
	cv.Flag = "lambda"
	cv.NoOuterCapture = len(captured) == 0
	if len(static) >= 3 {
		cv.InstantiatedMtdDesc = t19MethodTypeDesc(static[2])
		if upgradedType := inferDeclaredLambdaTarget(d, typ, static[0], static[2]); upgradedType != nil {
			lambdaType := upgradedType
			if inferLambdaTypeFromInstantiated(typ, static[2]) == nil || (!d.blockPartialFunctionalTarget && instantiatedSAMErasesGenericArguments(static[2], d.FunctionContext)) {
				cv = retainErasedFunctionalValue(cv, typ, lambdaType)
			} else {
				cv = cv.WithType(func() types.JavaType { return lambdaType })
			}
			cv.Flag = "lambda"
			cv.NoOuterCapture = len(captured) == 0
		}
	}
	cv.CapturesKnown = true
	cv.Captures = captured
	cv.BindLambdaSourceIdentity(source.Identity)
	return retainOriginalLambdaParameterTarget(d, cv, source, resultType, impl, static, len(captured))
}

func t19LambdaReturnCastStrings(funcCtx *class_context.ClassContext, lambda *values.CustomValue, fallback string) (target, rawBridge string) {
	target = fallback
	if lambda == nil || lambda.LambdaReturnTarget == nil {
		return target, ""
	}
	target = lambda.LambdaReturnTarget.String(funcCtx)
	if !lambda.LambdaReturnRawBridge {
		return target, ""
	}
	raw, ok := types.RawClassFQN(lambda.LambdaReturnTarget)
	if !ok {
		return target, ""
	}
	return target, types.NewJavaClass(raw).String(funcCtx)
}

func t19MethodRef(req CallSiteRequest, d *Decompiler, static []values.JavaValue, impl *values.JavaClassMember, capturedPop []values.JavaValue, resultType types.JavaType) values.JavaValue {
	// Bound receivers are the callsite's first (and usually only) captured argument.
	// DynamicArgs arrive in stack-pop order, matching the historical method-ref renderer.
	capturedArgs := append([]values.JavaValue{}, capturedPop...)
	refType := resultType
	var declaredTarget types.JavaType
	if len(static) >= 3 {
		if up := inferDeclaredLambdaTarget(d, resultType, static[0], static[2]); up != nil {
			if inferLambdaTypeFromInstantiated(resultType, static[2]) == nil ||
				(!d.blockPartialFunctionalTarget && instantiatedSAMErasesGenericArguments(static[2], d.FunctionContext)) {
				declaredTarget = methodRefReceiverType(d.FunctionContext, up, impl, static[2], len(capturedArgs))
			} else {
				refType = up
			}
		}
		refType = methodRefReceiverType(d.FunctionContext, refType, impl, static[2], len(capturedArgs))
		capturedArgs = methodRefErasedReceiver(d.FunctionContext, impl, static[2], capturedArgs, req.CallSiteDescriptor)
	}
	var refReplace func(oldId *utils.VariableId, newId *utils.VariableId)

	refReplace = func(oldId *utils.VariableId, newId *utils.VariableId) {
		for _, ca := range capturedArgs {
			if ca != nil {
				ca.ReplaceVar(oldId, newId)
			}
		}
	}

	kind := impl.RefKind
	member := impl.Member
	owner := impl.Name
	implDesc := impl.Description
	var refVal *values.CustomValue
	refVal = values.NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
		if refVal != nil && refVal.LambdaReturnTarget != nil && funcCtx != nil && funcCtx.RetainUnprovedSource &&
			(kind == RefInvokeVirtual || kind == RefInvokeInterface) && len(capturedArgs) == 1 && capturedArgs[0] != nil {
			if implParams, _, err := callbinding.Descriptor(implDesc); err == nil {
				var instParams []string
				if refVal.InstantiatedMtdDesc != "" {
					if ip, _, ierr := callbinding.Descriptor(refVal.InstantiatedMtdDesc); ierr == nil && len(ip) == len(implParams) {
						instParams = ip
					}
				}
				names := make([]string, len(implParams))
				args := make([]string, len(implParams))
				for i, desc := range implParams {
					names[i] = fmt.Sprintf("fl%d", i)
					arg := names[i]
					if i < len(instParams) {
						desc = t19ForwardingArgCastDesc(desc, instParams[i])
					}
					if callbinding.Reference(desc) {
						if typ, perr := types.ParseDescriptor(desc); perr == nil && typ != nil {
							arg = "(" + typ.String(funcCtx) + ")(" + arg + ")"
						}
					}
					args[i] = arg
				}
				call := "(" + refVal.LambdaReturnTarget.String(funcCtx) + ")(" + capturedArgs[0].String(funcCtx) + "." + class_context.SafeIdentifier(member) + "(" + strings.Join(args, ",") + "))"
				return out.WriteString("(" + strings.Join(names, ", ") + ") -> " + call)
			}
		}
		renderCaptured := capturedArgs
		if funcCtx != nil && funcCtx.RetainUnprovedSource && len(static) >= 3 && len(capturedArgs) == 1 && capturedArgs[0] != nil {
			if _, alreadyCast := values.UnpackSoltValue(capturedArgs[0]).(*values.CastExpression); !alreadyCast {
				renderCaptured = methodRefErasedReceiver(funcCtx, impl, static[2], capturedArgs, req.CallSiteDescriptor)
			}
		}
		return t19WriteMethodRef(funcCtx, out, kind, owner, member, renderCaptured)
	}, func() types.JavaType {
		return refType
	}, refReplace)
	refVal.Flag = "lambda"
	refVal.CapturesKnown = true
	refVal.Captures = capturedArgs
	refVal.NoOuterCapture = len(capturedArgs) == 0
	refVal.IsMethodRef = true
	if len(static) >= 3 {
		if desc := t19MethodTypeDesc(static[2]); desc != "" {
			refVal.InstantiatedMtdDesc = desc
		}
	}
	if len(capturedArgs) == 0 && len(static) == 3 {
		if source := values.NewUncapturedMethodReferenceSource(values.MethodReferenceSource{Kind: kind, Owner: owner, Member: member, Descriptor: impl.Description, CallName: req.CallSiteName, CallDescriptor: req.CallSiteDescriptor, ErasedSAM: t19MethodTypeDesc(static[0]), Instantiated: t19MethodTypeDesc(static[2])}, refType); source != nil {
			refVal = source
		}
	}
	return retainErasedFunctionalValue(refVal, resultType, declaredTarget)
}

func t19RenderMethodRef(funcCtx *class_context.ClassContext, kind uint8, owner, member string, captured []values.JavaValue) string {
	typeName := t19OwnerSource(owner, funcCtx)
	if member == "<init>" || kind == RefNewInvokeSpecial {
		return typeName + "::new"
	}
	if strings.HasPrefix(owner, "[") && (member == "<init>" || member == "new") {
		return typeName + "::new"
	}
	switch kind {
	case RefInvokeVirtual, RefInvokeSpecial, RefInvokeInterface:
		if len(captured) > 0 && captured[0] != nil {
			return captured[0].String(funcCtx) + "::" + class_context.SafeIdentifier(member)
		}
		return typeName + "::" + class_context.SafeIdentifier(member)
	default:
		if len(captured) > 0 && kind != RefInvokeStatic && captured[0] != nil {
			return captured[0].String(funcCtx) + "::" + class_context.SafeIdentifier(member)
		}
		return typeName + "::" + class_context.SafeIdentifier(member)
	}
}

func t19WriteMethodRef(funcCtx *class_context.ClassContext, out *workbudget.Writer, kind uint8, owner, member string, captured []values.JavaValue) error {
	typeName := t19OwnerSource(owner, funcCtx)
	if member == "<init>" || kind == RefNewInvokeSpecial {
		name := "new"

		return writeMethodReference(out, typeName, name)
	}
	if strings.HasPrefix(owner, "[") && member == "new" {
		return writeMethodReference(out, typeName, "new")
	}
	name := class_context.SafeIdentifier(member)
	switch kind {
	case RefInvokeVirtual, RefInvokeSpecial, RefInvokeInterface:
		if len(captured) > 0 && captured[0] != nil {
			if err := out.WriteString(captured[0].String(funcCtx)); err != nil {
				return err
			}
			if funcCtx != nil && funcCtx.Work != nil && funcCtx.Work.Err() != nil {
				return funcCtx.Work.Err()
			}
			if err := out.WriteString("::"); err != nil {
				return err
			}
			return out.WriteString(name)
		}
	case RefInvokeStatic:
	default:
		if len(captured) > 0 && captured[0] != nil {
			if err := out.WriteString(captured[0].String(funcCtx)); err != nil {
				return err
			}
			if funcCtx != nil && funcCtx.Work != nil && funcCtx.Work.Err() != nil {
				return funcCtx.Work.Err()
			}
			if err := out.WriteString("::"); err != nil {
				return err
			}
			return out.WriteString(name)
		}
	}
	return writeMethodReference(out, typeName, name)
}

func writeMethodReference(out *workbudget.Writer, owner, member string) error {
	if err := out.WriteString(owner); err != nil {
		return err
	}
	if err := out.WriteString("::"); err != nil {
		return err
	}
	return out.WriteString(member)
}

// t19WriteLambdaBody substitutes capture placeholders directly into the
// budget-aware writer. The erased method body stays as the existing input
// string; we avoid building a second full-size string for each capture.
func t19WriteLambdaBody(funcCtx *class_context.ClassContext, out *workbudget.Writer, methodBody string, captured []values.JavaValue, returnTypevar string) error {
	return t19WriteLambdaBodyWithBridge(funcCtx, out, methodBody, captured, returnTypevar, "")
}

// t19WriteLambdaBodyWithBridge is the late target-typing form of
// t19WriteLambdaBody. rawBridge is empty for a scalar/array type-variable cast;
// for an invariant parameterized result it is the raw erasure inserted between
// the expression and the full target (`(Future<V>) (Future) expr`).
func t19WriteLambdaBodyWithBridge(funcCtx *class_context.ClassContext, out *workbudget.Writer, methodBody string, captured []values.JavaValue, returnTarget, rawBridge string) error {
	return t19WriteLambdaBodyWithCaptureObserver(funcCtx, out, methodBody, captured, returnTarget, rawBridge, nil)
}

func t19WriteLambdaBodyWithCaptureObserver(funcCtx *class_context.ClassContext, out *workbudget.Writer, methodBody string, captured []values.JavaValue, returnTarget, rawBridge string, observed func(int, string)) error {
	body := methodBody
	if returnTarget != "" {
		if projected, ok := lambdaReturnCastOutputLenWithBridge(body, returnTarget, rawBridge); ok {
			if funcCtx != nil && funcCtx.Work != nil {
				if err := funcCtx.CheckAlloc(projected); err != nil {
					return err
				}
			}
			body = injectLambdaReturnCastWithBridge(body, returnTarget, rawBridge)
		}
	}
	for cursor := 0; cursor < len(body); {
		nul := strings.IndexByte(body[cursor:], 0)
		if nul < 0 {
			return out.WriteString(body[cursor:])
		}
		nul += cursor
		if err := out.WriteString(body[cursor:nul]); err != nil {
			return err
		}
		endRel := strings.IndexByte(body[nul+1:], 0)
		if endRel < 0 {
			return out.WriteString(body[nul:])
		}
		end := nul + 1 + endRel
		marker := body[nul+1 : end]
		if !strings.HasPrefix(marker, "LCAP") {
			if err := out.WriteString(body[nul : nul+1]); err != nil {
				return err
			}
			cursor = nul + 1
			continue
		}
		captureIndex, err := strconv.Atoi(marker[len("LCAP"):])
		if err != nil || captureIndex < 0 || captureIndex >= len(captured) {
			if writeErr := out.WriteString(body[nul : end+1]); writeErr != nil {
				return writeErr
			}
			cursor = end + 1
			continue
		}
		if captured[captureIndex] != nil {
			text := captured[captureIndex].String(funcCtx)
			if err := out.WriteString(text); err != nil {
				return err
			}
			if observed != nil {
				observed(captureIndex, text)
			}
			if funcCtx != nil && funcCtx.Work != nil && funcCtx.Work.Err() != nil {
				return funcCtx.Work.Err()
			}
		}
		cursor = end + 1
	}
	return nil
}

func lambdaReturnCastOutputLen(body, typevar string) (int64, bool) {
	return lambdaReturnCastOutputLenWithBridge(body, typevar, "")
}

func lambdaReturnCastOutputLenWithBridge(body, target, rawBridge string) (int64, bool) {
	spans := lambdaReturnCastSpans(body, target)
	if len(spans) == 0 {
		return int64(len(body)), false
	}
	projected := int64(len(body))
	for _, span := range spans {
		exprLen := len(strings.TrimSpace(body[span.start:span.end]))
		replacement := int64(len(target) + exprLen + 5) // `(T) (expr)`; semicolon remains in body.
		if rawBridge != "" {
			replacement += int64(len(rawBridge) + 3) // `(Raw) `.
		}
		removed := int64(span.end - span.start)
		delta := replacement - removed
		if delta > 0 && projected > math.MaxInt64-delta {
			return math.MaxInt64, true
		}
		projected += delta
	}
	return projected, true
}

func t19UpgradeFI(rawType types.JavaType, instantiatedMethodType values.JavaValue) types.JavaType {
	// Method references and lambda bodies obey the same instantiated SAM
	// contract. Separate tables previously upgraded only method references.
	return inferLambdaTypeFromInstantiated(rawType, instantiatedMethodType)
}

func t19OwnerSource(owner string, funcCtx *class_context.ClassContext) string {
	owner = strings.ReplaceAll(owner, "/", ".")
	if strings.HasPrefix(owner, "[") {
		t, err := types.ParseDescriptor(owner)
		if err == nil && t != nil {
			if funcCtx == nil {
				funcCtx = &class_context.ClassContext{}
			}
			return t.String(funcCtx)
		}
	}
	if funcCtx == nil {
		funcCtx = &class_context.ClassContext{}
	}
	return funcCtx.ShortTypeName(owner)
}

// Marker interfaces are part of lambda identity, not a later runtime cast.
func t19PreserveMarkers(req CallSiteRequest, value values.JavaValue, resultType types.JavaType) values.JavaValue {
	return t19PreserveMarkersWithDecompiler(nil, req, value, resultType)
}

func t19PreserveMarkersWithDecompiler(d *Decompiler, req CallSiteRequest, value values.JavaValue, resultType types.JavaType) values.JavaValue {
	if cv, ok := values.UnpackSoltValue(value).(*values.CustomValue); ok && cv.Flag == "lambda" {
		cv.OriginPC, cv.HasOriginPC = req.OriginPC, true
		cv.MarkOriginalLambdaFactory(req.OriginPC)
		if req.Identity.Name == "metafactory" && len(req.StaticArgs) == 3 {
			cv.BindOriginalLambdaFactorySignature(req.CallSiteName, req.CallSiteDescriptor, t19MethodTypeDesc(req.StaticArgs[0]))
		}
	}
	if req.Identity.Name != "altMetafactory" || len(req.StaticArgs) < 4 {
		return value
	}
	flags, _ := intFromLiteral(req.StaticArgs[3])
	var markers []types.JavaType
	if flags&lambdaFlagMarkers != 0 && len(req.StaticArgs) >= 5 {
		n, _ := intFromLiteral(req.StaticArgs[4])
		if n > 0 && 5+n <= len(req.StaticArgs) {
			markers = make([]types.JavaType, 0, n+1)
			for _, m := range req.StaticArgs[5 : 5+n] {
				markers = append(markers, m.Type().Copy())
			}
		}
	}
	if flags&lambdaFlagSerializable != 0 {
		isSer := func(t types.JavaType) bool {
			raw, known := types.RawClassFQN(t)
			if !known {
				return false
			}
			if raw == "java.io.Serializable" {
				return true
			}
			if d != nil && d.FunctionContext != nil && d.FunctionContext.InvocationMetadata != nil {
				inherited, _ := LambdaInterfaceSerializable(d.FunctionContext.InvocationMetadata, raw, d.Work)
				return inherited
			}
			return false
		}
		alreadySerializable := isSer(resultType)
		if !alreadySerializable {
			for _, m := range markers {
				if isSer(m) {
					alreadySerializable = true
					break
				}
			}
		}
		if !alreadySerializable {
			markers = append(markers, types.NewJavaClass("java.io.Serializable"))
		}
	}
	if len(markers) == 0 {
		return value
	}
	primary := resultType.Copy()
	// The bootstrap return descriptor gives only the interface erasure. Its
	// reconstructed poly value may already have a proven instantiated target
	// (Function<List,Stream>, for example). Keep that target at the intersection
	// creation site: a raw primary would retarget List::stream to apply(Object).
	// This changes neither the interface erasure nor the marker set.
	if target, ok := types.AsParameterizedType(value.Type()); ok {
		if raw, known := types.RawClassFQN(resultType); known && normalizeJavaClassName(raw) == normalizeJavaClassName(target.RawClassName) {
			primary = value.Type().Copy()
		}
	}
	return &values.LambdaIntersection{Value: value, Primary: primary, Markers: markers, OriginPC: req.OriginPC}
}
