package statements

import (
	"fmt"

	"github.com/yaklang/javajive/internal/workbudget"
	"reflect"
	"slices"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/utils"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

type ConditionStatement struct {
	ternaryUse *values.TernaryExpression
	Condition  values.JavaValue
	Neg        bool
	Callback   func(values.JavaValue)
	// TernaryChainArm mirrors OpCode.TernaryChainArm: this condition supplies a DISTINCT nested
	// ternary arm and therefore must not be folded into a short-circuit &&/|| by MergeIf.
	TernaryChainArm bool
}

// BindTernaryCondition retains the consumer identity across short-circuit
// folding. Detached projections can assign its predicate without running an
// opaque callback on a speculative graph.
func (c *ConditionStatement) BindTernaryCondition(use *values.TernaryExpression) {
	c.ternaryUse = use
	c.Callback = func(v values.JavaValue) { use.Condition = v }
}

func (c *ConditionStatement) DeferredTernaryUse() *values.TernaryExpression {
	if c.Callback == nil {
		return nil
	}
	return c.ternaryUse
}

// ReplaceVar implements Statement.
func (r *ConditionStatement) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	r.Condition.ReplaceVar(oldId, newId)
}

func (r *ConditionStatement) String(funcCtx *class_context.ClassContext) string {
	// A ConditionStatement is an intermediate structuring placeholder that should be consumed by
	// IfRewriter before reaching output. If one leaks (a structuring gap at a complex merge point),
	// rendering it as bare `if cond` (no brackets, no body) produces INVALID Java that fails syntax
	// validation and stubs the ENTIRE method. As a last-resort safety net, render it as a valid
	// `if (cond){}` — syntactically parseable Java with an empty body — so the method degrades
	// gracefully (one branch is empty) instead of being fully stubbed.
	return fmt.Sprintf("if (%s){}", r.Condition.String(funcCtx))
}

// isBoolPrimer reports whether v carries a non-nil boolean primitive type. It guards against the
// nil Type() that incomplete stack simulation can produce, so the boolean-comparison folding below
// never nil-dereferences (which would panic the whole method into a stub).
func isBoolPrimer(v values.JavaValue) bool {
	if v == nil {
		return false
	}
	t := v.Type()
	if t == nil {
		return false
	}
	p, ok := t.RawType().(*types.JavaPrimer)
	return ok && p.Name == types.JavaBoolean
}

func NewConditionStatement(cmp values.JavaValue, op string) *ConditionStatement {
	if t := cmp.Type(); t != nil {
		t.ResetType(types.NewJavaPrimer(types.JavaBoolean))
	}
	if v, ok := cmp.(*values.JavaCompare); ok {
		if op == values.NEQ {
			if literal, ok := v.JavaValue2.(*values.JavaLiteral); ok {
				if isBoolPrimer(v.JavaValue1) {
					if literal.Data == 0 {
						return &ConditionStatement{
							Condition: v.JavaValue1,
						}
					}
					if literal.Data == 1 {
						return &ConditionStatement{
							Condition: values.NewUnaryExpression(v.JavaValue1, values.Not, types.NewJavaPrimer(types.JavaBoolean)),
						}
					}
				}
			}
		}
		if op == values.EQ {
			if literal, ok := v.JavaValue2.(*values.JavaLiteral); ok {
				if isBoolPrimer(v.JavaValue1) {
					if literal.Data == 0 {
						return &ConditionStatement{
							Condition: values.NewUnaryExpression(v.JavaValue1, values.Not, types.NewJavaPrimer(types.JavaBoolean)),
						}
					}
					if literal.Data == 1 {
						return &ConditionStatement{
							Condition: v.JavaValue1,
						}
					}
				}
			}
		}
		return &ConditionStatement{
			Condition: v.Predicate(op),
		}
	} else {
		return &ConditionStatement{
			Condition: cmp,
		}
	}
}

type ReturnStatement struct {
	KeepEmptyBody bool
	JavaValue     values.JavaValue
	OriginPC      int
	HasOriginPC   bool
}

// ReplaceVar implements Statement.
func (r *ReturnStatement) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	if r.JavaValue != nil {
		r.JavaValue.ReplaceVar(oldId, newId)
	}
}

func (r *ReturnStatement) String(funcCtx *class_context.ClassContext) string {
	if r.JavaValue == nil {
		return "return"
	}
	if funcCtx != nil {
		if ft, ok := funcCtx.FunctionType.(*types.JavaFuncType); ok && ft != nil && ft.ReturnType != nil {
			if cast, bridge := genericTargetCast(funcCtx, ft.ReturnType, r.JavaValue); cast != "" {
				return "return " + renderGenericTarget(cast, bridge, r.JavaValue.String(funcCtx))
			}
			if target, ok := ft.ReturnType.RawType().(*types.JavaPrimer); ok && target.Name == types.JavaBoolean {
				if view, ok := values.BooleanStackConsumerView(r.JavaValue); ok {
					return "return " + view.String(funcCtx)
				}
				return "return " + values.IncompleteSourceValue(funcCtx)
			}
		}
	}
	if funcCtx != nil {
		if ft, ok := funcCtx.FunctionType.(*types.JavaFuncType); ok && ft != nil && ft.ReturnType != nil {
			if call, ok := values.UnpackSoltValue(r.JavaValue).(*values.FunctionCallExpression); ok {
				if fixedParameterizedFactoryReturn(funcCtx, call) || retainedErasedStaticFactoryReturn(funcCtx, call) {
					return renderExistingReturnCast(funcCtx, ft.ReturnType.String(funcCtx), call.String(funcCtx))
				}
				if planned, ok := call.PlanErasedMethodReturn(funcCtx); ok {
					if ft.ReturnType.String(funcCtx) == "Object" || ft.ReturnType.String(funcCtx) == "java.lang.Object" {
						return "return " + planned.String(funcCtx)
					}
					return renderExistingReturnCast(funcCtx, ft.ReturnType.String(funcCtx), planned.String(funcCtx))
				}
				if _, ret, e := callbinding.Descriptor(funcCtx.CurrentMethodDesc); e == nil {
					if _, result, e := callbinding.Descriptor(call.Descriptor); e == nil && ret == result {
						if planned, ok := call.PlanErasedClassResultUse(funcCtx); ok {
							return renderExistingReturnCast(funcCtx, ft.ReturnType.String(funcCtx), planned.String(funcCtx))
						}
					}
				}
				if planned, target, ok := call.PlanErasedDeclaredReturnChain(funcCtx); ok {
					return renderExistingReturnCast(funcCtx, target.String(funcCtx), planned.String(funcCtx))
				}
				if planned, ok := erasedWidenedReturnChain(funcCtx, call); ok {
					return renderExistingReturnCast(funcCtx, ft.ReturnType.String(funcCtx), planned.String(funcCtx))
				}
				if _, parameterized := types.AsParameterizedType(ft.ReturnType); parameterized {
					if _, ret, err := callbinding.Descriptor(funcCtx.CurrentMethodDesc); err == nil {
						if planned, ok := call.PlanErasedResultChain(funcCtx, ret); ok {
							return renderExistingReturnCast(funcCtx, ft.ReturnType.String(funcCtx), planned.String(funcCtx))
						}
					}
				}
			}
		}
	}
	if funcCtx != nil {
		if ft, ok := funcCtx.FunctionType.(*types.JavaFuncType); ok && ft != nil && values.IsBooleanStackNarrowing(ft.ReturnType, r.JavaValue) {
			return "return " + values.NarrowBooleanStackWord(r.JavaValue).String(funcCtx)
		}
	}
	value := r.JavaValue
	if funcCtx != nil {
		if ft, ok := funcCtx.FunctionType.(*types.JavaFuncType); ok && ft != nil {
			if values.OriginalBooleanStackWord(value) || funcCtx.RetainUnprovedSource {
				value = values.CoerceIntAssignRHS(ft.ReturnType, value, funcCtx)
			}
		}
	}
	expr := value.String(funcCtx)
	if funcCtx != nil {
		if ft, ok := funcCtx.FunctionType.(*types.JavaFuncType); ok && ft != nil {
			if call, ok := values.UnpackSoltValue(r.JavaValue).(*values.FunctionCallExpression); ok {
				if planned, ok := call.PlanErasedFormalResult(funcCtx, ft.ReturnType); ok {
					// Planning changes the source receiver to its erased view. The
					// original call's generic return can no longer justify omitting
					// the result view below. The planner proves that this formal's
					// first bound only widens the physical result, so this unchecked
					// cast introduces no runtime check inside the current handler.
					return renderExistingReturnCast(funcCtx, ft.ReturnType.String(funcCtx), planned.String(funcCtx))
				}
			}
		}
	}
	if target, raw := erasedFactoryReturnCast(funcCtx, r.JavaValue); target != "" {
		return fmt.Sprintf("return (%s) (%s) (%s)", target, raw, expr)
	}
	if target, raw := conditionalGenericReturnBridge(funcCtx, r.JavaValue); target != "" {
		return fmt.Sprintf("return (%s) (%s) (%s)", target, raw, expr)
	}
	// Convert boolean-typed values returned from integral methods (int/byte/short/char).
	// JVM/DEX bytecode represents boolean and int identically on the operand stack, so
	// optimizers frequently emit `invokevirtual ()Z; ireturn` without a branch.
	if converted := booleanToIntegralReturn(funcCtx, value, expr); converted != "" {
		return "return " + converted
	}
	// Narrowing cast for char/byte/short return types: bytecode stores char/byte/short
	// literals as ints (bipush/sipush/iconst), so a method returning char whose body
	// returns `cond ? 102 : 101` renders int literals that javac rejects ("possible
	// lossy conversion from int to char"). When the declared return type is narrower than
	// int and the returned value is int-typed, wrap it in an explicit cast. This is a
	// pure rendering fix — the recompiled bytecode is behaviorally identical.
	if cast := narrowingReturnCast(funcCtx, r.JavaValue); cast != "" {
		return renderExistingReturnCast(funcCtx, cast, expr)
	}
	// Type-variable return: when the method's recovered return type is a class-scope type
	// variable (e.g. T/K/V) but the returned value's static type is the erased bound/Object,
	// emit an explicit unchecked cast so the source recompiles. `return null` needs no cast
	// (null is assignable to any type variable).
	if expr != "null" {
		if cast := typeVarReturnCast(funcCtx, r.JavaValue); cast != "" {
			// A nested generic argument can make a direct cast inconvertible. Preserve an existing cast
			// through the target's raw erasure.
			if bridge := nestedGenericRawBridge(funcCtx, r.JavaValue, cast); bridge != "" {
				return fmt.Sprintf("return (%s) (%s) (%s)", cast, bridge, expr)
			}
			return renderExistingReturnCast(funcCtx, cast, expr)
		}
		// An instance call on a NON-`this` receiver (a field/local of a jar-internal class) whose recovered
		// generic return is a WILDCARD parameterization of the SAME erasure as a type-variable-mentioning
		// declared return (`Class<A> getType() { return this.mapping.getAnnotationType(); }`, where
		// getAnnotationType() returns `Class<? extends Annotation>`): javac captures the wildcard to CAP#1
		// and rejects `Class<CAP#1>` -> `Class<A>`, so the source carried an unchecked `(Class<A>)` cast.
		// typeVarReturnCast's own wildcard branch only covers this-receiver same-class calls; this handles
		// the cross-receiver case via the sibling resolver. See crossRecvWildcardReturnCast.
		if cast := crossRecvWildcardReturnCast(funcCtx, r.JavaValue); cast != "" {
			return renderExistingReturnCast(funcCtx, cast, expr)
		}
		// Class.forName has source result Class<?>. An existing unchecked return cast can adapt its
		// capture to the method's declared parameterization.
		if cast := classForNameReturnCast(funcCtx, r.JavaValue); cast != "" {
			return renderExistingReturnCast(funcCtx, cast, expr)
		}
		// Concrete reference return type with an Object-typed value (erased generic / null-only slot):
		// emit an explicit downcast so the source recompiles. See objectReturnDowncast.
		if cast := objectReturnDowncast(funcCtx, r.JavaValue); cast != "" {
			return renderExistingReturnCast(funcCtx, cast, expr)
		}
		// Parameterized return type (`Entry<E>`) whose value erases to the same raw class with an
		// erased/Object type argument: wrap in an unchecked parameterization cast. See parameterizedReturnCast.
		if cast := parameterizedReturnCast(funcCtx, r.JavaValue); cast != "" {
			return renderExistingReturnCast(funcCtx, cast, expr)
		}
		if bridge, target := genericInvocationReturnBridge(funcCtx, r.JavaValue); target != "" {
			return fmt.Sprintf("return (%s) (%s) (%s)", target, bridge, expr)
		}
		// Convert a proved wildcard result through its raw erasure when the return requires a fixed
		// invariant argument.
		if bridge, target := wildcardObjectReturnRawBridge(funcCtx, r.JavaValue); target != "" {
			return fmt.Sprintf("return (%s) (%s) (%s)", target, bridge, expr)
		}
		// A returned `this.field` read whose RECOVERED real generic type is a same-erasure but
		// WILDCARD-parameterized type (`Comparator<? super E>`), pinned by the declared return type to a
		// concrete parameterization (`Comparator<Object>`): the field read renders raw so no cast is
		// emitted, but javac types it from the field's true declaration and rejects
		// "Comparator<CAP#1> cannot be converted to Comparator<Object>". A wildcard-source same-erasure
		// cast is an unchecked conversion (legal). See inheritedFieldReturnCast.
		if cast := inheritedFieldReturnCast(funcCtx, r.JavaValue); cast != "" {
			return renderExistingReturnCast(funcCtx, cast, expr)
		}
		// A non-generic subtype can fix incompatible arguments on the declared return type.
		if bridge, target := genericSubtypeReturnRawBridge(funcCtx, r.JavaValue); target != "" {
			return fmt.Sprintf("return (%s) (%s) (%s)", target, bridge, expr)
		}
		// An inherited field Signature can expose a wildcard conflict hidden by the field descriptor.
		if bridge, target := parameterizedFieldReturnRawBridge(funcCtx, r.JavaValue); target != "" {
			return fmt.Sprintf("return (%s) (%s) (%s)", target, bridge, expr)
		}
		// A call's instantiated return can expose a same-erasure invariant conflict. Restore the
		// unchecked conversion through the raw type.
		if bridge, target := parameterizedReturnRawBridge(funcCtx, r.JavaValue); target != "" {
			return fmt.Sprintf("return (%s) (%s) (%s)", target, bridge, expr)
		}
		// Target typing does not reach a generic invocation used as a receiver. Its default
		// instantiation may conflict with the enclosing return type.
		if bridge, target := erasedGenericChainReturnRawBridge(funcCtx, r.JavaValue); target != "" {
			return fmt.Sprintf("return (%s) (%s) (%s)", target, bridge, expr)
		}
		// A fluent builder chain rooted at a 0-arg static generic method defaults to
		// `<Object>` under JLS 18.5.2 even when the chain produces a provable subtype
		// of the declared parameterized return type; bridge through raw erasure.
		if bridge, target := zeroArgStaticGenericBuilderChainReturnRawBridge(funcCtx, r.JavaValue); target != "" {
			return fmt.Sprintf("return (%s) (%s) (%s)", target, bridge, expr)
		}
		// A non-generic subclass can fix the type arguments of its generic superclass, requiring an
		// unchecked conversion at the return.
		if raw := concreteParamReturnSubtypeRawCast(funcCtx, r.JavaValue); raw != "" {
			return fmt.Sprintf("return (%s) (%s)", raw, expr)
		}
	}
	return fmt.Sprintf("return %s", expr)
}

// erasedGenericChainReturnRawBridge handles a chained invocation whose receiver defaults a
// generic result to Object before the enclosing return target can constrain it.
func erasedGenericChainReturnRawBridge(funcCtx *class_context.ClassContext, v values.JavaValue) (string, string) {
	if funcCtx == nil || v == nil {
		return "", ""
	}
	ft, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil {
		return "", ""
	}
	retStr := ft.ReturnType.String(funcCtx)
	retArgs, ok := topLevelTypeArgs(retStr)
	if !ok || len(retArgs) == 0 {
		return "", ""
	}
	// The return target must carry at least one CONCRETE (non-Object, non-type-variable, non-wildcard)
	// argument — the only shape the other return-cast helpers deliberately skip. A pure `X<E>` / `X<?>` /
	// `X<Object>` target is handled by parameterizedReturnCast or needs no cast.
	hasConcrete := false
	for _, ta := range retArgs {
		if ta == "Object" || ta == "java.lang.Object" || strings.HasPrefix(ta, "?") || funcCtx.IsTypeParam(ta) {
			continue
		}
		hasConcrete = true
		break
	}
	if !hasConcrete {
		return "", ""
	}
	// Value must be a CHAINED instance call: a FunctionCallExpression whose receiver is itself a value
	// expression (not a static/class-qualified factory that would infer from the return target).
	call, ok := values.UnpackSoltValue(v).(*values.FunctionCallExpression)
	if !ok || call == nil || call.IsStatic || call.Object == nil {
		return "", ""
	}
	if _, recvIsClass := values.UnpackSoltValue(call.Object).(*values.JavaClassValue); recvIsClass {
		return "", ""
	}
	vt := v.Type()
	if vt == nil {
		return "", ""
	}
	if _, isPrim := vt.RawType().(*types.JavaPrimer); isPrim {
		return "", ""
	}
	vStr := vt.String(funcCtx)
	if vStr == retStr || erasureName(vStr) != erasureName(retStr) {
		return "", ""
	}
	// The value must be RAW (no type args) or fully erased to `X<Object>` — i.e. it carries no concrete
	// parameterization of its own. A partially-concrete value (`X<String>`) is a different (real) mismatch
	// that must not be blanket-bridged here.
	if valArgs, okv := topLevelTypeArgs(vStr); okv {
		for _, va := range valArgs {
			if va != "Object" && va != "java.lang.Object" {
				return "", ""
			}
		}
	}
	return erasureName(retStr), retStr
}

// parameterizedReturnRawBridge handles same-erasure invariant conflicts proved from an
// instance method's instantiated return Signature.
func parameterizedReturnRawBridge(funcCtx *class_context.ClassContext, v values.JavaValue) (string, string) {
	if funcCtx == nil || v == nil {
		return "", ""
	}

	if funcCtx.SiblingClassSig == nil {
		return "", ""
	}
	ft, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil {
		return "", ""
	}
	retStr := ft.ReturnType.String(funcCtx)
	// Declared return must be a parameterization mentioning a type variable (`Map<K, List<V>>`) but not
	// itself a bare type variable (that path is typeVarReturnCast).
	if !strings.Contains(retStr, "<") || funcCtx.IsTypeParam(retStr) {
		return "", ""
	}
	if !mentionsTypeParam(retStr, funcCtx.TypeParams) {
		return "", ""
	}
	// Only an instance-method call on a parameterized receiver can carry a hidden covariant/erased return.
	call, ok := values.UnpackSoltValue(v).(*values.FunctionCallExpression)
	if !ok || call.IsStatic || call.Object == nil {
		return "", ""
	}
	pt, ok := types.AsParameterizedType(call.Object.Type())
	if !ok || pt.RawClassName == "" {
		return "", ""
	}
	ret := types.ResolveInstantiatedReturnType(funcCtx, funcCtx.SiblingClassSig, pt.RawClassName, pt.TypeArgs, call.FunctionName, len(call.Arguments))
	if ret == nil {
		return "", ""
	}
	valRetStr := ret.String(funcCtx)
	// Same raw erasure but DIFFERENT type args -> a direct cast is inconvertible; bridge is required.
	// Identical strings (no mismatch) or different erasure (handled by other helpers) do not qualify.
	if valRetStr == retStr || erasureName(valRetStr) != erasureName(retStr) {
		return "", ""
	}
	return erasureName(retStr), retStr
}

// genericInvocationReturnBridge restores an unchecked return conversion when
// the selected declaration yields an invariant generic conflict. First prove
// that the return erasure is a widening conversion and project any superclass
// type arguments before comparing them.
func genericInvocationReturnBridge(ctx *class_context.ClassContext, value values.JavaValue) (string, string) {
	if ctx == nil {
		return "", ""
	}
	ft, ok := ctx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil {
		return "", ""
	}
	call, ok := values.UnpackSoltValue(value).(*values.FunctionCallExpression)
	if !ok || !call.HasInvariantInvocationReturnConflict(ctx, ft.ReturnType) {
		return "", ""
	}
	target, _ := types.AsParameterizedType(ft.ReturnType)
	return ctx.ShortTypeName(target.RawClassName), ft.ReturnType.String(ctx)
}

// wildcardObjectReturnRawBridge adapts a proved wildcard source to a concrete return of the
// same erasure.
func wildcardObjectReturnRawBridge(funcCtx *class_context.ClassContext, v values.JavaValue) (string, string) {
	if funcCtx == nil || v == nil {
		return "", ""
	}
	ft, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil {
		return "", ""
	}
	retStr := ft.ReturnType.String(funcCtx)
	if !strings.Contains(retStr, "<") || funcCtx.IsTypeParam(retStr) {
		return "", ""
	}
	// Foo<Object> or Foo<Enum<?>> (no in-scope type var). Class<T> stays with
	// typeVar / field-store reconstructs. Under RetainUnprovedSource, also allow
	// a wildcard-parameterized local/parameter JavaRef returned as an invariant
	// same-erasure type mentioning an in-scope type param (e.g. `Fn1<? super S, ? extends Object>`
	// -> `Fn1<S, Object>`), which javac rejects after wildcard capture.
	if !isObjectParameterized(retStr) &&
		(mentionsTypeParam(retStr, funcCtx.ClassTypeParams) || mentionsTypeParam(retStr, funcCtx.TypeParams)) {
		if !funcCtx.RetainUnprovedSource {
			return "", ""
		}
		if ref, isRef := values.UnpackSoltValue(v).(*values.JavaRef); !isRef || ref == nil || ref.IsThis {
			return "", ""
		}
	}
	raw := erasureName(retStr)
	if raw == "" {
		return "", ""
	}
	vt := genericBoundarySourceType(funcCtx, v)
	if vt == nil {
		return "", ""
	}
	vStr := vt.String(funcCtx)
	vRaw := erasureName(vStr)
	if vRaw != raw || vStr == retStr {
		return "", ""
	}
	if strings.Contains(vStr, "?") && !strings.Contains(retStr, "?") {
		return raw, retStr
	}
	return "", ""
}

// parameterizedFieldReturnRawBridge uses the recovered field Signature to bridge same-erasure
// invariant return conflicts.
func parameterizedFieldReturnRawBridge(funcCtx *class_context.ClassContext, v values.JavaValue) (string, string) {
	if funcCtx == nil || v == nil {
		return "", ""
	}

	ft, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil {
		return "", ""
	}
	retStr := ft.ReturnType.String(funcCtx)
	if !strings.Contains(retStr, "<") || funcCtx.IsTypeParam(retStr) {
		return "", ""
	}
	fieldType := values.RecoverThisFieldInstantiatedType(funcCtx, v)
	if fieldType == nil {
		return "", ""
	}
	realStr := fieldType.String(funcCtx)
	if realStr == retStr || erasureName(realStr) != erasureName(retStr) {
		return "", ""
	}
	return erasureName(retStr), retStr
}

// classForNameReturnCast recovers the unchecked return view for the platform Class.forName
// declaration whose result is Class<?>.
func classForNameReturnCast(funcCtx *class_context.ClassContext, v values.JavaValue) string {
	if funcCtx == nil || v == nil {
		return ""
	}
	ft, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil {
		return ""
	}
	retStr := ft.ReturnType.String(funcCtx)
	// The declared return must parameterize Class with an in-scope formal.
	if !strings.Contains(retStr, "<") || funcCtx.IsTypeParam(retStr) {
		return ""
	}
	if erasureName(retStr) != "Class" && erasureName(retStr) != "java.lang.Class" {
		return ""
	}
	if !mentionsTypeParam(retStr, funcCtx.TypeParams) {
		return ""
	}
	call, ok := values.UnpackSoltValue(v).(*values.FunctionCallExpression)
	if !ok || call == nil || !call.IsStatic || call.FunctionName != "forName" {
		return ""
	}
	// The receiver must be java.lang.Class (the static `Class.forName`), not some other `forName`.
	recvIsClass := false
	if call.ClassName == "java/lang/Class" || call.ClassName == "java.lang.Class" {
		recvIsClass = true
	} else if call.Object != nil {
		if ot := call.Object.Type(); ot != nil {
			if jc, okc := ot.RawType().(*types.JavaClass); okc && jc != nil && jc.Name == "java.lang.Class" {
				recvIsClass = true
			}
		}
	}
	if !recvIsClass {
		return ""
	}
	return retStr
}

// crossRecvWildcardReturnCast recovers an unchecked return cast from an instance invocation's
// wildcard result on another class.
func crossRecvWildcardReturnCast(funcCtx *class_context.ClassContext, v values.JavaValue) string {
	if funcCtx == nil || v == nil {
		return ""
	}
	if funcCtx.SiblingClassSig == nil {
		return ""
	}
	ft, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil {
		return ""
	}
	retStr := ft.ReturnType.String(funcCtx)
	// Return must be a parameterization that MENTIONS an in-scope type variable (`Class<A>`) but is not
	// itself a bare type variable (that is typeVarReturnCast's own bare path).
	if !strings.Contains(retStr, "<") || funcCtx.IsTypeParam(retStr) {
		return ""
	}
	if !mentionsTypeParam(retStr, funcCtx.TypeParams) {
		return ""
	}
	call, ok := values.UnpackSoltValue(v).(*values.FunctionCallExpression)
	if !ok || call == nil || call.IsStatic || call.Object == nil {
		return ""
	}
	// The this-receiver same-class case is handled by typeVarReturnCast; skip a bare `this` receiver to
	// avoid a double cast. A `this.field` receiver (RefMember) or a local/param receiver is handled here.
	if rcv, okr := values.UnpackSoltValue(call.Object).(*values.JavaRef); okr && rcv.IsThis {
		return ""
	}
	// Recover the receiver's raw class and (possibly empty) type arguments.
	var recvRaw string
	var recvArgs []types.JavaType
	recvType := call.Object.Type()
	if recvType == nil {
		return ""
	}
	if pt, okp := types.AsParameterizedType(recvType); okp && pt.RawClassName != "" {
		recvRaw = pt.RawClassName
		recvArgs = pt.TypeArgs
	} else if jc, okc := recvType.RawType().(*types.JavaClass); okc && jc != nil {
		recvRaw = jc.Name
	} else {
		return ""
	}
	ret := types.ResolveInstantiatedReturnType(funcCtx, funcCtx.SiblingClassSig, recvRaw, recvArgs, call.FunctionName, len(call.Arguments))
	if ret == nil {
		return ""
	}
	retSig := ret.String(funcCtx)
	// The recovered return must be a WILDCARD parameterization of the SAME erasure as the declared return
	// (`Class<? extends Annotation>` vs `Class<A>`): only then is the bare return uncompilable and the
	// unchecked same-erasure cast both needed and legal.
	if !strings.Contains(retSig, "?") || erasureName(retSig) != erasureName(retStr) {
		return ""
	}
	return retStr
}

// typeVarLocalDeclName recovers a bare in-scope formal when the initializer invocation's
// source result and descriptor prove that local declaration.
func isTypeVarArrayDecl(funcCtx *class_context.ClassContext, declType types.JavaType) bool {
	if funcCtx == nil || declType == nil || !declType.IsArray() {
		return false
	}
	elem := declType
	for elem != nil && elem.IsArray() {
		elem = elem.ElementType()
	}
	if elem == nil {
		return false
	}
	if _, isParam := types.AsParameterizedType(elem); isParam {
		return false
	}
	name := elem.String(funcCtx)
	return name != "" && funcCtx.IsTypeParam(name) && !funcCtx.RawEraseTypeVar(name)
}

func typeVarLocalDeclName(funcCtx *class_context.ClassContext, left values.JavaValue, value values.JavaValue, declType types.JavaType) string {
	if funcCtx == nil || value == nil || declType == nil {
		return ""
	}

	if funcCtx.SiblingClassSig == nil {
		return ""
	}
	// Only a genuine local (JavaRef, non-`this`) declaration -- never a field or synthetic slot.
	ref, ok := values.UnpackSoltValue(left).(*values.JavaRef)
	if !ok || ref.IsThis {
		return ""
	}
	// The current declared type must be a reference type that is NOT already a type variable.
	declStr := declType.String(funcCtx)
	if funcCtx.IsTypeParam(declStr) {
		return ""
	}
	if raw := declType.RawType(); raw != nil {
		if _, isPrim := raw.(*types.JavaPrimer); isPrim {
			return ""
		}
	}
	// The initializer must be an instance call on a jar-internal receiver; a wrapping cast (which would
	// change the static type) unpacks to a non-call and bails.
	call, ok := values.UnpackSoltValue(value).(*values.FunctionCallExpression)
	if !ok {
		// javac's synthetic erasure-bridge CHECKCAST of a type-variable-typed call is not a
		// source cast: the local keeps the variable type (see SyntheticBoundErasureTypeVar).
		if cast, isCast := values.UnpackSoltValue(value).(*values.CastExpression); isCast && cast != nil && !cast.Binding && cast.OriginalCheckCast {
			if tv := cast.ProvedBoundTypeVar(funcCtx); tv != nil {
				if name, named := types.TypeVariableName(tv); named && name != declStr {
					return name
				}
				return ""
			}
		}
	}
	if !ok || call.IsStatic || call.Object == nil {
		return ""
	}
	var recvRaw string
	var recvArgs []types.JavaType
	if pt, ok := types.AsParameterizedType(call.Object.Type()); ok && pt.RawClassName != "" {
		recvRaw = pt.RawClassName
		recvArgs = pt.TypeArgs
	} else if r, ok := values.UnpackSoltValue(call.Object).(*values.JavaRef); ok && r.IsThis && len(funcCtx.ClassTypeParams) > 0 {
		// For a this invocation, substitute the current class's own formals into the selected method
		// Signature.
		recvRaw = funcCtx.ClassName
		recvArgs = make([]types.JavaType, len(funcCtx.ClassTypeParams))
		for i, p := range funcCtx.ClassTypeParams {
			recvArgs[i] = types.NewJavaTypeVariable(p)
		}
	} else {
		recvRaw, recvArgs = call.ReceiverParamTypeArgs(funcCtx)
		if recvRaw == "" {
			return ""
		}
	}
	// If any recovered receiver type argument is a type variable this class RAW-ERASES at render
	// (a flattened inner class whose enclosing K/V are stripped from its override-method parameters,
	// so the receiver `Entry<K,V> var2` prints as raw `Entry var2`), then the call is an UNCHECKED
	// invocation on a raw receiver: javac erases its return type to the bound (Object), so a bare
	// `V var4 = var2.getValue()` is uncompilable ("Object cannot be converted to V"). Bail here so the
	// erased `Object` declaration is kept; the downstream `return (V)(var4)` supplies the unchecked cast.
	for _, a := range recvArgs {
		if a == nil {
			continue
		}
		if jc, ok := a.RawType().(*types.JavaClass); ok && funcCtx.RawEraseTypeVar(jc.Name) {
			return ""
		}
	}
	params, ret, formals := call.InstantiatedReceiverSignature(funcCtx, recvRaw, recvArgs)
	if ret == nil || slices.Contains(formals, ret.String(funcCtx)) {
		return ""
	}
	// An unchecked invocation can erase its return under JLS 15.12.2.6. A raw operand to a
	// parameterized formal prevents using the narrower local declaration.
	if uncheckedInvocation(funcCtx, params, call) {
		return ""
	}
	retStr := ret.String(funcCtx)
	// The recovered return must be a bare in-scope type variable, and it must differ from the current
	// (erased) declaration type. Its erasure being that bound is guaranteed by the descriptor store.
	if !funcCtx.IsTypeParam(retStr) || retStr == declStr {
		return ""
	}
	return retStr
}

// uncheckedInvocation reports whether any argument fed to a PARAMETERIZED formal parameter is a RAW
// (bare, non-parameterized) reference type -- the exact condition under which javac applies unchecked
// conversion and erases the invocation's return type to its erasure (JLS 15.12.2.6). params are the
// callee's instantiated formal parameter types (from ResolveInstantiatedSignature); a formal that is
// not itself parameterized never triggers this, and a parameterized / type-variable / primitive / null
// argument is a checked conversion. Handles both jar-internal and JDK raw generics uniformly because the
// signal is the formal being parameterized, not the argument class being known-generic.
func uncheckedInvocation(funcCtx *class_context.ClassContext, params []types.JavaType, call *values.FunctionCallExpression) bool {
	for i, p := range params {
		if p == nil || i >= len(call.Arguments) {
			continue
		}
		pt, ok := types.AsParameterizedType(p)
		if !ok || len(pt.TypeArgs) == 0 {
			continue // formal not parameterized -> this argument cannot force unchecked
		}
		arg := call.Arguments[i]
		if arg == nil {
			continue
		}
		if values.IsNullLiteral(values.UnpackSoltValue(arg)) {
			continue // null is assignable to any parameterized type -> checked
		}
		at := arg.Type()
		if at == nil {
			continue
		}
		if _, isParam := types.AsParameterizedType(at); isParam {
			continue // parameterized argument -> checked conversion
		}
		jc, ok := at.RawType().(*types.JavaClass)
		if !ok {
			continue // primitive / array -> not a raw generic
		}
		if funcCtx.IsTypeParam(jc.Name) {
			continue // a bare type variable argument (e.g. `(C) x`) -> checked
		}
		return true // raw reference argument into a parameterized formal -> unchecked invocation
	}
	return false
}

// genericSubtypeReturnRawBridge adapts a call result whose non-generic subtype
// fixes incompatible type arguments on the declared return type.
func genericSubtypeReturnRawBridge(funcCtx *class_context.ClassContext, v values.JavaValue) (string, string) {
	if funcCtx == nil || v == nil {
		return "", ""
	}

	// Only method-call values reach this helper unhandled (New/ternary go through typeVarReturnCast's
	// genericReturnSubtypeCastNeeded wiring; field singletons go through its JavaClassMember/RefMember
	// case). Restricting to calls prevents any double-cast with the earlier chain.
	if _, ok := values.UnpackSoltValue(v).(*values.FunctionCallExpression); !ok {
		return "", ""
	}
	ft, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil {
		return "", ""
	}
	retStr := ft.ReturnType.String(funcCtx)
	// Return type must be a parameterization that MENTIONS a type variable (`Box<C>` / `Map<K, V>`) but
	// is not itself a bare type variable (that path is typeVarReturnCast).
	if !strings.Contains(retStr, "<") || funcCtx.IsTypeParam(retStr) {
		return "", ""
	}
	if !mentionsTypeParam(retStr, funcCtx.TypeParams) {
		return "", ""
	}
	vt := v.Type()
	if vt == nil {
		return "", ""
	}
	jc, ok := vt.RawType().(*types.JavaClass)
	if !ok || jc == nil {
		return "", ""
	}
	// Reuse the non-generic-subtype-of-parameterized-return check (jc non-generic, different erasure,
	// resolver-confirmed jar-internal, areturn-legal).
	if !genericReturnSubtypeCastNeeded(funcCtx, jc, retStr) {
		return "", ""
	}
	// Returns (bridge=raw erasure, target=parameterized return type) to match the call-site's
	// `(target) (bridge) (expr)` rendering.
	return erasureName(retStr), retStr
}

// nestedGenericRawBridge returns the raw-erasure type name to interpose as an intermediate cast
// (`(retStr) (bridge) (value)`) when a type-variable return cast to a target with NESTED generic
// arguments would otherwise be rejected as inconvertible. It triggers only when (1) retStr has a
// nested parameterization (more than one `<`, e.g. `Function<Supplier<T>, T>`) AND (2) the returned
// value's erased type differs from retStr's erasure (the value is a different class being cast to a
// parameterized supertype). Otherwise it returns "" and the single direct cast is used.
func nestedGenericRawBridge(funcCtx *class_context.ClassContext, v values.JavaValue, retStr string) string {
	if v == nil {
		return ""
	}
	vt := v.Type()
	if vt == nil {
		return ""
	}
	raw := vt.RawType()
	if raw == nil {
		return ""
	}
	if _, isPrim := raw.(*types.JavaPrimer); isPrim {
		return ""
	}
	targetErasure := erasureName(retStr)
	if targetErasure == "" {
		return ""
	}
	valErasure := erasureName(raw.String(funcCtx))
	// Case A (original): the value is a DIFFERENT class being cast to a NESTED parameterized supertype
	// (`Function<Supplier<T>, T>`). A direct cast is inconvertible; bridge via the target's raw erasure.
	if valErasure != targetErasure {
		if strings.Count(retStr, "<") <= 1 {
			return ""
		}
		return targetErasure
	}
	// A static field Signature can expose incompatible invariant arguments. Bridge an existing
	// same-erasure return cast through the raw class.

	var sig string
	if fieldName := sameClassFieldName(funcCtx, v); fieldName != "" {
		sig = funcCtx.FieldSignature(fieldName)
	} else if true {
		// Resolve a static field's Signature in its declaring class through SiblingFieldSig.
		sig = crossClassStaticFieldSig(funcCtx, v)
	}
	if sig == "" {
		return ""
	}
	parsed := types.ParseSignature(sig)
	if parsed == nil {
		return ""
	}
	declStr := parsed.String(funcCtx)
	if erasureName(declStr) != targetErasure || declStr == retStr {
		return ""
	}
	// The declared field type must carry CONCRETE top-level type arguments (a top-level bare wildcard
	// `X<?>` converts to `X<C>` by an unchecked conversion the DIRECT cast already allows -- no bridge).
	args, ok := topLevelTypeArgs(declStr)
	if !ok || len(args) == 0 {
		return ""
	}
	for _, a := range args {
		if a == "?" || strings.HasPrefix(a, "? ") {
			return ""
		}
	}
	return targetErasure
}

// sameClassFieldName returns the field name when v is a read of a field DECLARED in the current class
// (a static `ThisClass.FIELD` access or an instance `this.field` access), or "" otherwise. Used to
// recover the field's declared generic Signature for cast decisions the erased value type hides.
func sameClassFieldName(funcCtx *class_context.ClassContext, v values.JavaValue) string {
	switch lv := values.UnpackSoltValue(v).(type) {
	case *values.JavaClassMember:
		if lv.Name != funcCtx.ClassName {
			return ""
		}
		return class_context.SafeIdentifier(lv.Member)
	case *values.RefMember:
		ref, ok := values.UnpackSoltValue(lv.Object).(*values.JavaRef)
		if !ok || !ref.IsThis {
			return ""
		}
		return class_context.SafeIdentifier(lv.Member)
	}
	return ""
}

// crossClassStaticFieldSig looks up a field Signature from its external declaring class. An
// unavailable Signature yields the empty string.
func crossClassStaticFieldSig(funcCtx *class_context.ClassContext, v values.JavaValue) string {
	if funcCtx == nil || funcCtx.SiblingFieldSig == nil {
		return ""
	}
	jcm, ok := values.UnpackSoltValue(v).(*values.JavaClassMember)
	if !ok || jcm.Name == "" || jcm.Name == funcCtx.ClassName {
		return "" // same-class field is handled by sameClassFieldName; only cross-class here
	}
	sig, ok := funcCtx.SiblingFieldSig(strings.ReplaceAll(jcm.Name, ".", "/"), jcm.Member)
	if !ok {
		return ""
	}
	return sig
}

// ternaryArmNeedsTypeVarCast reports whether a conditional expression returned into a bare type-variable
// target needs a wrapping `(T)` cast: true when at least one non-null arm's static type is NOT the type
// variable T (so javac's poly-typing of that arm against T fails), and every arm type is known. A null
// literal arm is skipped (null is assignable to any type variable). When BOTH arms are already T (or
// null) the conditional types cleanly at T and needs no cast, so this returns false. Any arm with an
// unknown (nil) type returns false, so an ambiguous shape never gets a speculative cast. See the
// ternary branch in typeVarReturnCast.
func ternaryArmNeedsTypeVarCast(t *values.TernaryExpression, typeVar string, funcCtx *class_context.ClassContext) bool {
	if t == nil {
		return false
	}
	needCast := false
	for _, arm := range []values.JavaValue{t.TrueValue, t.FalseValue} {
		a := values.UnpackSoltValue(arm)
		if a == nil {
			return false
		}
		if values.IsNullLiteral(a) {
			continue // null is assignable to any type variable -> no constraint
		}
		at := a.Type()
		if at == nil {
			return false // unknown arm type -> do not risk an added cast
		}
		if at.String(funcCtx) != typeVar {
			needCast = true
		}
	}
	return needCast
}

// typeVarReturnCast recovers the unchecked cast from the erased return operand to the method's
// declared type variable.
func typeVarReturnCast(funcCtx *class_context.ClassContext, v values.JavaValue) string {
	if funcCtx == nil || v == nil {
		return ""
	}

	ft, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil {
		return ""
	}
	retStr := ft.ReturnType.String(funcCtx)
	// Two distinct triggers:
	//   - bareTypeVar: the return type IS a type variable (T). Bytecode erases a type-variable return
	//     to its bound (Object/Comparable), so a value typed as that bound fails "Comparable cannot be
	//     converted to T"; an unchecked (T) cast fixes it. This is the original behavior.
	//   - a generic return type that MENTIONS a type variable (Converter<T, T>, Map<K, V>). Here a cast
	//     is needed ONLY when the returned value is itself PARAMETERIZED with arguments that differ
	//     from the recovered return type (e.g. `Converter.identity()` returns `IdentityConverter<?>` -
	//     captured to IdentityConverter<CAP> - into `Converter<T, T>`, a hard "cannot convert" error).
	//     A RAW or bare value (`new InnerNode()`, `this.putExisting(...)` whose call type is erased to
	//     the raw class) converts to the parameterized return type by UNCHECKED conversion and needs no
	//     cast; adding one there is gratuitous and was over-casting plain raw-subtype returns.
	bareTypeVar := funcCtx.IsTypeParam(retStr)
	// Each arm of a poly conditional must convert to the return target under JLS 15.25. The merged
	// computational type does not certify either arm.
	arrayTypeVar := !bareTypeVar && isArrayOfTypeParam(retStr, funcCtx.TypeParams)
	if bareTypeVar || (funcCtx.RetainUnprovedSource && arrayTypeVar) {
		if tern, ok := values.UnpackSoltValue(v).(*values.TernaryExpression); ok &&
			ternaryArmNeedsTypeVarCast(tern, retStr, funcCtx) {
			return retStr
		}
	}
	if !bareTypeVar && !arrayTypeVar && !mentionsTypeParam(retStr, funcCtx.TypeParams) {
		return ""
	}
	vt := v.Type()
	if vt == nil {
		return ""
	}
	raw := vt.RawType()
	if raw == nil {
		return ""
	}
	// A type variable is always a reference type; a primitive value never needs (and cannot take)
	// this cast.
	if _, isPrim := raw.(*types.JavaPrimer); isPrim {
		return ""
	}
	rawStr := raw.String(funcCtx)
	if rawStr == retStr {
		return ""
	}
	if arrayTypeVar {
		// `(E[]) value` is legal only from an array or Object value; guard against unrelated scalars.
		if !strings.HasSuffix(rawStr, "[]") && rawStr != "Object" && rawStr != "java.lang.Object" {
			return ""
		}
		return retStr
	}
	if !bareTypeVar {
		// Consider only returned values whose source types can expose incompatible parameterizations,
		// including field reads and this.
		switch uv := values.UnpackSoltValue(v).(type) {
		case *values.JavaClassMember, *values.RefMember:
			// Compare the recovered field type before casting. Provably distinct capture bounds can make a
			// direct parameterized cast inconvertible.

			if fieldType := values.RecoverThisFieldInstantiatedType(funcCtx, v); fieldType != nil {
				realStr := fieldType.String(funcCtx)
				if realArgs, okRA := topLevelTypeArgs(realStr); okRA {
					hasWild := false
					for _, a := range realArgs {
						if strings.HasPrefix(a, "?") {
							hasWild = true
							break
						}
					}
					if hasWild && erasureName(realStr) == erasureName(retStr) {
						if retArgs, okRT := topLevelTypeArgs(retStr); okRT && len(retArgs) == len(realArgs) {
							blockCast := false
							for i, ra := range realArgs {
								if !strings.HasPrefix(ra, "?") {
									continue
								}
								boundErasure := wildcardExtendsBoundErasure(ra)
								targetErasure := erasureName(retArgs[i])
								if boundErasure != "" && targetErasure != "" && boundErasure != targetErasure {
									blockCast = true
									break
								}
							}
							if blockCast {
								return ""
							}
						}
					}
				}
			}

		case *values.JavaRef:
			if !uv.IsThis {
				return ""
			}
			// The source type of this includes its class formals. A same-erasure return with matching
			// arguments permits identity conversion.
			if erasureName(retStr) == erasureName(raw.String(funcCtx)) {

				if returnArgsAreClassParams(retStr, funcCtx.ClassTypeParams) {
					return ""
				}
			}
		case *values.JavaClassValue:
			// The source type of a class literal includes its concrete represented type. Returning it
			// where Class<T> is required can need an unchecked assembly of the return conversion.

		case *values.NewExpression, *values.TernaryExpression:
			// A non-generic subtype may fix a generic supertype's arguments. Check the inherited
			// instantiation before adapting a constructor or conditional result.
			jc, okjc := raw.(*types.JavaClass)
			if !okjc || !genericReturnSubtypeCastNeeded(funcCtx, jc, retStr) {
				return ""
			}
		case *values.FunctionCallExpression:
			// Recover the exact source Signature for a same-class this invocation. A same-erasure wildcard
			// return may require an unchecked conversion after capture.

			if uv.IsStatic {
				return ""
			}
			rcv, okr := values.UnpackSoltValue(uv.Object).(*values.JavaRef)
			if !okr || !rcv.IsThis {
				return ""
			}
			sig := funcCtx.MethodSignature(uv.FunctionName, len(uv.Arguments))
			if sig == "" {
				return ""
			}
			_, _, ret := types.ParseMethodSignatureFull(sig, funcCtx)
			if ret == nil {
				return ""
			}
			retSig := ret.String(funcCtx)
			if !strings.Contains(retSig, "?") || erasureName(retSig) != erasureName(retStr) {
				return ""
			}
			// wildcard same-erasure return -> fall through to the `(R<T>)` cast below.
		default:
			return ""
		}
	}
	return retStr
}

// genericReturnSubtypeCastNeeded checks whether a non-generic subtype fixes a parameterized
// return's inherited type arguments.
func genericReturnSubtypeCastNeeded(funcCtx *class_context.ClassContext, jc *types.JavaClass, retStr string) bool {

	if funcCtx == nil || funcCtx.SiblingClassSig == nil || jc == nil {
		return false
	}
	// (a) jc's erasure must differ from R's erasure: jc is a proper subtype, not the same raw type.
	if erasureName(retStr) == erasureName(jc.String(funcCtx)) {
		return false
	}
	// (b) jc must be NON-GENERIC (declares no formal type parameters): only then does returning it as
	// R<T> bypass unchecked conversion and require the cast. A jar-internal generic class used raw is
	// left to unchecked conversion (no over-cast); a JDK / unknown class (resolver miss) is skipped.
	classSig, _, ok := funcCtx.SiblingClassSig(strings.ReplaceAll(jc.Name, ".", "/"))
	if !ok {
		return false
	}
	return len(types.ClassFormalTypeParamNames(classSig)) == 0
}

// jdkNonGenericParamSubtypes are JDK reference types that are NON-generic yet a proper subtype of a
// generic collection interface, so returning one where the declared return type is a CONCRETE
// parameterization of that interface (`Map<String,Object>`) never converts implicitly: their supertype
// instantiation is fixed and differs (`Properties` is `Map<Object,Object>`). Such a return needs the raw
// `(Map)` cast the source carried. Kept to the tiny provably-correct set; a generic JDK subtype
// (`ArrayList` -> `List<E>`) converts by unchecked conversion and MUST NOT appear here.
var jdkNonGenericParamSubtypes = map[string]bool{
	"java.util.Properties": true,
}

// concreteParamReturnSubtypeRawCast returns the RAW erasure name (`Map`) to interpose as
// `return (Map) (value)` when the enclosing method's declared return type is a CONCRETE parameterized
// type (`Map<String,Object>`, mentions no in-scope type variable) and the returned value's static type
// is a NON-GENERIC subtype of that return's erasure whose supertype instantiation is therefore fixed and
// distinct. Two provably-safe value shapes qualify:
//   - a jar-internal non-generic subtype, confirmed by the
//     cross-class resolver via genericReturnSubtypeCastNeeded (0 formal params, different erasure); or
//   - a whitelisted non-generic JDK subtype (`System.getProperties()` -> `Properties`); or
//   - the exact 0-arg JDK static `System.getenv()`, whose JDK return is the FIXED `Map<String,String>`
//     (same erasure as the declared return, different args -- inconvertible without the raw cast).
//
// The bytecode areturn guarantees the value is assignable to the return's erasure, so the raw `(Map)`
// cast is always legal (never inconvertible), and raw `Map` -> `Map<String,Object>` is an unchecked
// conversion javac accepts. A generic subtype (`ArrayList` -> `List<E>`, or a jar-internal generic
// class) converts implicitly and is deliberately excluded so no covariant return is over-cast.
// .
func concreteParamReturnSubtypeRawCast(funcCtx *class_context.ClassContext, v values.JavaValue) string {
	if funcCtx == nil || v == nil {
		return ""
	}
	ft, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil {
		return ""
	}
	retStr := ft.ReturnType.String(funcCtx)
	// Declared return must be a CONCRETE parameterization: contains `<`, is not itself a type variable,
	// and mentions NO in-scope type variable (a type-variable-parameterized return is typeVarReturnCast's
	// domain and its cast form differs). It must carry at least one concrete top-level arg.
	if !strings.Contains(retStr, "<") || funcCtx.IsTypeParam(retStr) {
		return ""
	}
	if mentionsTypeParam(retStr, funcCtx.TypeParams) {
		return ""
	}
	retArgs, ok := topLevelTypeArgs(retStr)
	if !ok || len(retArgs) == 0 {
		return ""
	}
	hasConcrete := false
	for _, ta := range retArgs {
		if ta == "Object" || ta == "java.lang.Object" || strings.HasPrefix(ta, "?") {
			continue
		}
		hasConcrete = true
		break
	}
	if !hasConcrete {
		return ""
	}
	erasureR := erasureName(retStr)
	if erasureR == "" || erasureR == "Object" || erasureR == "java.lang.Object" {
		return ""
	}
	vt := v.Type()
	if vt == nil {
		return ""
	}
	raw := vt.RawType()
	if raw == nil {
		return ""
	}
	if _, isPrim := raw.(*types.JavaPrimer); isPrim {
		return ""
	}
	jc, ok := raw.(*types.JavaClass)
	if !ok || jc == nil {
		return ""
	}
	// Shape 3: a whitelisted 0-arg JDK STATIC call whose declared return is a FIXED concrete
	// parameterization of the SAME erasure as the declared return but with DIFFERENT type args
	// (`System.getenv()` is `Map<String,String>`, returned into `Map<String,Object>`). The decompiler
	// renders the value raw (descriptor), but javac re-derives the call's type from the JDK signature and
	// rejects the bare return; the direct parameterized cast is inconvertible (invariant, distinct args),
	// so the source carried the raw `(Map)` cast. Identified by the exact callee, never by the value type,
	// so no poly / inferred factory can match.
	if call, okc := values.UnpackSoltValue(v).(*values.FunctionCallExpression); okc && call != nil &&
		call.IsStatic && len(call.Arguments) == 0 && call.FunctionName == "getenv" &&
		(call.ClassName == "java/lang/System" || call.ClassName == "java.lang.System") {
		simple := func(s string) string {
			if i := strings.LastIndexByte(s, '.'); i >= 0 {
				return s[i+1:]
			}
			return s
		}
		if simple(erasureR) == "Map" {
			fixed := []string{"String", "String"}
			same := len(retArgs) == len(fixed)
			if same {
				for k := range fixed {
					if simple(strings.TrimSpace(retArgs[k])) != fixed[k] {
						same = false
						break
					}
				}
			}
			if !same {
				return erasureR
			}
		}
		return ""
	}
	// The value's erasure must be a PROPER subtype (different raw class) of the return's erasure: a
	// same-erasure value is a different (arg-mismatch) root cause handled elsewhere.
	if erasureName(jc.String(funcCtx)) == erasureR {
		return ""
	}
	// Shape 1: jar-internal non-generic subtype (fixed supertype args). genericReturnSubtypeCastNeeded
	// confirms erasure differs, the resolver sees the class, and it declares no formal type params.
	if genericReturnSubtypeCastNeeded(funcCtx, jc, retStr) {
		return erasureR
	}
	// Shape 2: a whitelisted non-generic JDK subtype. Must be a proven (bridged) subtype of the return's
	// erasure so the raw cast is a legal downcast/identity.
	vFQN := jc.Name
	if jdkNonGenericParamSubtypes[vFQN] {
		if pt, okp := types.AsParameterizedType(ft.ReturnType); okp && pt != nil {
			if types.IsReferenceSubtypeBridged(vFQN, pt.RawClassName, funcCtx.SiblingSuperTypes) {
				return erasureR
			}
		}
	}
	return ""
}

// objectReturnDowncast recovers a concrete reference return cast from an Object-typed operand
// when the source target requires it.
func objectReturnDowncast(funcCtx *class_context.ClassContext, v values.JavaValue) string {
	if funcCtx == nil || v == nil {
		return ""
	}

	ft, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil {
		return ""
	}
	retStr := ft.ReturnType.String(funcCtx)
	if retStr == "" || retStr == "Object" || retStr == "java.lang.Object" {
		return ""
	}
	// Bare type-variable returns (T) are handled by typeVarReturnCast; skip to avoid double-casting.
	if funcCtx.IsTypeParam(retStr) {
		return ""
	}
	// A primitive return type cannot take a reference value (and is handled by narrowingReturnCast).
	if rt := ft.ReturnType.RawType(); rt != nil {
		if _, isPrim := rt.(*types.JavaPrimer); isPrim {
			return ""
		}
	}
	vt := v.Type()
	if vt == nil {
		return ""
	}
	raw := vt.RawType()
	if raw == nil {
		return ""
	}
	if _, isPrim := raw.(*types.JavaPrimer); isPrim {
		return ""
	}
	// Only the erased top type Object qualifies. Any other concrete source type that fails to convert
	// is a different root cause (a genuine mis-typing such as `String cannot be converted to X`) and
	// must NOT be blanket-cast here.
	rawStr := raw.String(funcCtx)
	if rawStr != "Object" && rawStr != "java.lang.Object" {
		return ""
	}
	return retStr
}

// topLevelTypeArgs splits a rendered generic type string's OUTERMOST `<...>` into its top-level type
// arguments (nesting-aware, so `Map<K, List<V>>` yields ["K", "List<V>"]). ok=false when s is not a
// parameterized type (no balanced trailing `<...>`).
func topLevelTypeArgs(s string) ([]string, bool) {
	lt := strings.IndexByte(s, '<')
	if lt < 0 || !strings.HasSuffix(s, ">") {
		return nil, false
	}
	inner := s[lt+1 : len(s)-1]
	var args []string
	depth, start := 0, 0
	for i := 0; i < len(inner); i++ {
		switch inner[i] {
		case '<':
			depth++
		case '>':
			depth--
		case ',':
			if depth == 0 {
				args = append(args, strings.TrimSpace(inner[start:i]))
				start = i + 1
			}
		}
	}
	args = append(args, strings.TrimSpace(inner[start:]))
	return args, true
}

// typeVarIsUnbounded checks the nearest original method, class or enclosing
// declaration before consulting a legacy flattened header. Only a sole Object
// bound permits this unchecked invariant cast. A first Object bound followed
// by interfaces is still constrained. Query bounds in a detached formatting
// context so type recovery cannot import or commit source declaration names.
func typeVarIsUnbounded(name string, ctx *class_context.ClassContext) bool {
	if ctx == nil || name == "" || len(ctx.LexicalTypeParamSignatures) > 128 {
		return false
	}
	if ctx.Work != nil && ctx.Work.Charge(workbudget.CounterGraphScans, 1) != nil {
		return false
	}
	// Preserve declaration identity, including own method/class shadowing.
	// Empty enclosing method signatures contribute no binders. An unresolved
	// declaration must not be treated as the legacy bare injected header.
	for i := 0; i < 2+len(ctx.LexicalTypeParamSignatures); i++ {
		sig := ctx.CurrentMethodSig
		if i == 1 {
			sig = ctx.ClassSig
		} else if i >= 2 {
			sig = ctx.LexicalTypeParamSignatures[i-2]
		}
		if sig == "" {
			continue
		}
		if len(sig) > 65535 || ctx.Work != nil && (ctx.Work.Charge(workbudget.CounterGraphScans, int64(len(sig))+1) != nil || ctx.Work.CheckAlloc(int64(len(sig))*64) != nil) {
			return false
		}
		formals, _, valid := types.SignatureTypeVariableReferences(sig)
		if !valid {
			return false
		}
		for _, formal := range formals {
			if formal == name {
				_, bounded := types.ClassFormalTypeParamBounds(sig, nil)[name]
				return !bounded
			}
		}
	}
	// A flattened class may genuinely declare an injected bare formal. Original
	// lexical declarations above take precedence over this rendered-header view.
	if ctx.IsTypeParam(name) {
		_, bounded := ctx.InjectedTypeParamBounds[name]
		return !bounded
	}
	return false
}

// parameterizedReturnCastValueEligible admits only shapes whose generic mismatch survives
// return-target inference.
func parameterizedReturnCastValueEligible(v values.JavaValue) bool {
	v = values.UnpackSoltValue(v)
	if ref, ok := v.(*values.JavaRef); ok && ref != nil && ref.IsThis {
		return false
	}
	if cv, ok := v.(*values.CustomValue); ok && cv.Flag == "lambda" {
		return false
	}
	if call, ok := v.(*values.FunctionCallExpression); ok {
		if len(call.Arguments) == 0 {
			return false
		}
		for _, a := range call.Arguments {
			if cv, ok := values.UnpackSoltValue(a).(*values.CustomValue); ok && cv.Flag == "lambda" {
				return false
			}
		}
	}
	return true
}

// parameterizedReturnCast adapts a same-erasure value to a return parameterized by in-scope
// variables or wildcards.
func parameterizedReturnCast(funcCtx *class_context.ClassContext, v values.JavaValue) string {
	if funcCtx == nil || v == nil {
		return ""
	}

	// Require an operand whose source type is fixed independently of the return. A cast on a poly
	// invocation would remove its target.
	if !parameterizedReturnCastValueEligible(v) {
		return ""
	}
	ft, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil {
		return ""
	}
	retStr := ft.ReturnType.String(funcCtx)
	args, ok := topLevelTypeArgs(retStr)
	if !ok || len(args) == 0 {
		return ""
	}
	vt := v.Type()
	if vt == nil {
		return ""
	}
	raw := vt.RawType()
	if raw == nil {
		return ""
	}
	if _, isPrim := raw.(*types.JavaPrimer); isPrim {
		return ""
	}
	vStr := vt.String(funcCtx)
	if vStr == retStr {
		return "" // value already renders exactly as the return type; no cast needed.
	}
	// Same raw erasure guarantees the parameterization cast targets the value's own raw class (a prereq
	// for it not being an unrelated-class inconvertible cast).
	if erasureName(vStr) != erasureName(retStr) {
		return ""
	}
	// Check each pair of type arguments for a legal same-erasure cast. Different wildcard bounds
	// or provably distinct invariant arguments can make the cast inconvertible.
	valArgs, valParam := topLevelTypeArgs(vStr)
	for i, ta := range args {
		if typeVarIsUnbounded(ta, funcCtx) {
			continue
		}
		if strings.HasPrefix(ta, "?") {
			if !valParam { // value is raw -> cast to any wildcard parameterization is unchecked-legal.
				continue
			}
			if i < len(valArgs) && valArgs[i] == "?" {
				continue
			}
		}
		return ""
	}
	return retStr
}

// inheritedFieldReturnCast recovers a same-erasure unchecked return view when the field
// Signature exposes a wildcard capture.
func inheritedFieldReturnCast(funcCtx *class_context.ClassContext, v values.JavaValue) string {
	if funcCtx == nil || v == nil {
		return ""
	}

	ft, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil {
		return ""
	}
	retStr := ft.ReturnType.String(funcCtx)
	if retArgs, ok := topLevelTypeArgs(retStr); !ok || len(retArgs) == 0 {
		return ""
	}
	fieldType := values.RecoverThisFieldInstantiatedType(funcCtx, v)
	if fieldType == nil {
		return ""
	}
	realStr := fieldType.String(funcCtx)
	if realStr == retStr {
		return "" // field already renders exactly as the return type; no cast needed.
	}
	// Same raw erasure is required, else the cast would target an unrelated class (inconvertible).
	if erasureName(realStr) != erasureName(retStr) {
		return ""
	}
	// The field's real type must carry a top-level WILDCARD argument (`?` / `? super X` / `? extends X`).
	// A wildcard-parameterized source casts to any same-erasure parameterization by an unchecked
	// conversion; a fully concrete source would be provably distinct = inconvertible.
	realArgs, ok := topLevelTypeArgs(realStr)
	if !ok {
		return ""
	}
	hasWildcard := false
	for _, a := range realArgs {
		if strings.HasPrefix(a, "?") {
			hasWildcard = true
			break
		}
	}
	if !hasWildcard {
		return ""
	}
	// A different upper-bound erasure can make the direct cast inconvertible
	// after wildcard capture. Leave those cases to the raw-erasure return path.
	retArgs, _ := topLevelTypeArgs(retStr)
	if len(retArgs) == len(realArgs) {
		for i, ra := range realArgs {
			if !strings.HasPrefix(ra, "?") {
				continue // non-wildcard arg: unchecked-cast legality covered by the same-erasure gate
			}
			boundErasure := wildcardExtendsBoundErasure(ra)
			targetErasure := erasureName(retArgs[i])
			if boundErasure != "" && targetErasure != "" && boundErasure != targetErasure {
				return "" // wildcard bound class differs from target arg class -> cast inconvertible
			}
		}
	}
	return retStr
}

// wildcardExtendsBoundErasure returns the erased upper bound of an extends wildcard.
func wildcardExtendsBoundErasure(wildcardArg string) string {
	s := strings.TrimSpace(wildcardArg)
	if !strings.HasPrefix(s, "?") {
		return ""
	}
	rest := strings.TrimSpace(s[1:])
	if rest == "" {
		return "" // unbounded `?`
	}
	if strings.HasPrefix(rest, "extends ") {
		rest = strings.TrimSpace(rest[len("extends "):])
	} else {
		return "" // `? super X` or malformed: not an extends bound
	}
	return erasureName(rest)
}

// typeVarFieldStoreCast recovers an erased cast from the stored value to a same-class field's
// declared type variable.
func typeVarFieldStoreCast(funcCtx *class_context.ClassContext, left values.JavaValue, value values.JavaValue) string {
	if funcCtx == nil || left == nil || value == nil {
		return ""
	}

	var fieldName string
	switch lv := left.(type) {
	case *values.RefMember:
		// instance field store `this.field` - the receiver must be `this`.
		ref, ok := values.UnpackSoltValue(lv.Object).(*values.JavaRef)
		if !ok || !ref.IsThis {
			if view := values.ScopedFieldStoreView(funcCtx, left, value); view != nil {
				return view.String(funcCtx)
			}
			return ""
		}
		fieldName = class_context.SafeIdentifier(lv.Member)
	case *values.JavaClassMember:
		// static field store `ClassName.field` into the class being rendered.
		if lv.Name != funcCtx.ClassName {
			return ""
		}
		fieldName = class_context.SafeIdentifier(lv.Member)
	default:
		return ""
	}
	tv := funcCtx.FieldTypeVar(fieldName)
	if tv == "" {
		return ""
	}
	if values.IsNullLiteral(values.UnpackSoltValue(value)) {
		// null is assignable to any type variable without a cast.
		return ""
	}
	vt := value.Type()
	if vt == nil {
		return ""
	}
	raw := vt.RawType()
	if raw == nil {
		return ""
	}
	// A type variable is a reference type; a primitive value never needs (and cannot take) the cast.
	if _, isPrim := raw.(*types.JavaPrimer); isPrim {
		return ""
	}
	rawStr := raw.String(funcCtx)
	// Already rendered as the type variable: no cast needed.
	if rawStr == tv {
		return ""
	}
	// Array-of-type-variable field (`E[] rest`): the cast `(E[])` is legal only from an array or
	// Object value (e.g. `(Object[]) checkNotNull(var2)`); never from an unrelated scalar reference.
	if strings.HasSuffix(tv, "[]") && !strings.HasSuffix(rawStr, "[]") && rawStr != "Object" && rawStr != "java.lang.Object" {
		return ""
	}
	return tv
}

// wildcardFieldStoreCast recovers the unchecked cast required for a same-erasure field
// assignment to a parameterization with wildcards and class formals.
func wildcardFieldStoreCast(funcCtx *class_context.ClassContext, left, value values.JavaValue) string {
	if funcCtx == nil || left == nil || value == nil {
		return ""
	}

	var fieldName string
	switch lv := left.(type) {
	case *values.RefMember:
		ref, ok := values.UnpackSoltValue(lv.Object).(*values.JavaRef)
		if !ok || !ref.IsThis {
			return ""
		}
		fieldName = class_context.SafeIdentifier(lv.Member)
	case *values.JavaClassMember:
		if lv.Name != funcCtx.ClassName {
			return ""
		}
		fieldName = class_context.SafeIdentifier(lv.Member)
	default:
		return ""
	}
	sig := funcCtx.FieldSignature(fieldName)
	if sig == "" {
		return ""
	}
	ft := types.ParseSignature(sig)
	if ft == nil {
		return ""
	}
	fieldTypeStr := ft.String(funcCtx)
	// Must be a parameterized type that mentions a class-scope type variable AND carries a wildcard
	// (the assignment-incompatible `X<?>` -> `X<? super T>` shape). A bare type-var field is handled by
	// typeVarFieldStoreCast; a fully-concrete generic field needs no unchecked cast.
	if !strings.Contains(fieldTypeStr, "<") || !strings.Contains(fieldTypeStr, "?") {
		return ""
	}
	if !mentionsTypeParam(fieldTypeStr, funcCtx.ClassTypeParams) {
		return ""
	}
	if values.IsNullLiteral(values.UnpackSoltValue(value)) {
		return ""
	}
	vt := value.Type()
	if vt == nil {
		return ""
	}
	raw := vt.RawType()
	if raw == nil {
		return ""
	}
	if _, isPrim := raw.(*types.JavaPrimer); isPrim {
		return ""
	}
	// The value must erase to the field's own raw type so the cast is legal (never inconvertible).
	vtStr := vt.String(funcCtx)
	if erasureName(vtStr) != erasureName(fieldTypeStr) {
		return ""
	}
	// Check conditional arms separately because the merged type can hide an incompatible branch.
	if vtStr == fieldTypeStr {
		if _, isTernary := values.UnpackSoltValue(value).(*values.TernaryExpression); !isTernary {
			return ""
		}
	}
	return fieldTypeStr
}

// parameterizedFieldStoreRawCast bridges an invariant mismatch between same-erasure concrete
// field and operand types.
func parameterizedFieldStoreRawCast(funcCtx *class_context.ClassContext, left, value values.JavaValue) string {
	if funcCtx == nil || left == nil || value == nil {
		return ""
	}

	var fieldName string
	switch lv := left.(type) {
	case *values.RefMember:
		ref, ok := values.UnpackSoltValue(lv.Object).(*values.JavaRef)
		if !ok || !ref.IsThis {
			return ""
		}
		fieldName = class_context.SafeIdentifier(lv.Member)
	case *values.JavaClassMember:
		if lv.Name != funcCtx.ClassName {
			return ""
		}
		fieldName = class_context.SafeIdentifier(lv.Member)
	default:
		return ""
	}
	sig := funcCtx.FieldSignature(fieldName)
	if sig == "" {
		return ""
	}
	ft := types.ParseSignature(sig)
	if ft == nil {
		return ""
	}
	fieldTypeStr := ft.String(funcCtx)
	// Field must be a FULLY-CONCRETE parameterization: has `<...>` but NO wildcard (wildcard fields are
	// wildcardFieldStoreCast's job; a bare type-var field is typeVarFieldStoreCast's).
	if !strings.Contains(fieldTypeStr, "<") || strings.Contains(fieldTypeStr, "?") {
		return ""
	}
	if p, ok := types.AsParameterizedType(ft); ok && !ft.IsArray() {
		descriptor := "L" + strings.ReplaceAll(p.RawClassName, ".", "/") + ";"
		// The exact field erasure and factory result coincide. A raw view
		// suppresses source-only invariant inference without introducing a
		// narrower JVM check; deferred/poly factory inputs remain excluded.
		if values.ErasedFactoryReturn(funcCtx, value, descriptor) {
			return types.NewJavaClass(p.RawClassName).String(funcCtx)
		}
		// In RetainUnprovedSource mode, a fluent builder chain rooted at a 0-arg
		// static generic method (e.g. `Builder.directed().weighted(true).build()`)
		// infers `<Object, ...>` under JLS 18.5.2 because target typing does not
		// propagate across chained calls; bridging through raw erasure `(Raw)` is
		// unchecked and introduces zero runtime checkcast cost.
		if funcCtx.RetainUnprovedSource && isZeroArgStaticGenericBuilderChain(funcCtx, value, p.RawClassName) {
			return types.NewJavaClass(p.RawClassName).String(funcCtx)
		}
		if funcCtx.RetainUnprovedSource && isErasedArrayFactoryFieldStoreChain(funcCtx, value, p) {
			return types.NewJavaClass(p.RawClassName).String(funcCtx)
		}
	}
	if values.IsNullLiteral(values.UnpackSoltValue(value)) {
		return ""
	}
	vt := value.Type()
	if vt == nil {
		return ""
	}
	raw := vt.RawType()
	if raw == nil {
		return ""
	}
	if _, isPrim := raw.(*types.JavaPrimer); isPrim {
		return ""
	}
	vtStr := vt.String(funcCtx)
	// The source type of this includes the current class's formals. A field with reordered
	// invariant arguments needs an unchecked conversion.
	if ref, ok := values.UnpackSoltValue(value).(*values.JavaRef); ok && ref.IsThis {
		if !strings.Contains(vtStr, "<") && len(funcCtx.ClassTypeParams) > 0 {
			vtStr = vtStr + "<" + strings.Join(funcCtx.ClassTypeParams, ", ") + ">"
		}
	}
	// Value must be a PARAMETERIZED type of the SAME raw erasure (a raw value assigns fine unchecked; a
	// different erasure is an unrelated type handled elsewhere) but with a DIFFERENT parameterization
	// (identical needs no cast) -- exactly the invariant `X<B>` -> `X<A>` mismatch.
	if !strings.Contains(vtStr, "<") {
		return ""
	}
	if erasureName(vtStr) != erasureName(fieldTypeStr) {
		return ""
	}
	if vtStr == fieldTypeStr {
		return ""
	}
	return erasureName(fieldTypeStr)
}

func zeroArgStaticGenericBuilderChainReturnRawBridge(funcCtx *class_context.ClassContext, v values.JavaValue) (string, string) {
	if funcCtx == nil || !funcCtx.RetainUnprovedSource || v == nil {
		return "", ""
	}
	ft, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil || ft.ReturnType.IsArray() {
		return "", ""
	}
	p, ok := types.AsParameterizedType(ft.ReturnType)
	if !ok || p == nil || p.RawClassName == "" || p.RawClassName == "java.lang.Object" || len(p.TypeArgs) == 0 {
		return "", ""
	}
	retStr := ft.ReturnType.String(funcCtx)
	if !strings.Contains(retStr, "<") {
		return "", ""
	}
	needsBridge := false
	for _, ta := range p.TypeArgs {
		if ta == nil {
			continue
		}
		s := ta.String(funcCtx)
		if s != "Object" && s != "java.lang.Object" && s != "?" {
			needsBridge = true
			break
		}
	}
	if !needsBridge {
		return "", ""
	}
	if !isZeroArgStaticGenericBuilderChain(funcCtx, v, p.RawClassName) {
		return "", ""
	}
	return types.NewJavaClass(p.RawClassName).String(funcCtx), retStr
}

func isZeroArgStaticGenericBuilderChain(funcCtx *class_context.ClassContext, value values.JavaValue, expectedRaw string) bool {
	if funcCtx == nil || !funcCtx.RetainUnprovedSource || value == nil || expectedRaw == "" {
		return false
	}
	call, ok := values.UnpackSoltValue(value).(*values.FunctionCallExpression)
	if !ok || call == nil || call.IsStatic {
		return false
	}
	vt := call.Type()
	if vt == nil {
		return false
	}
	vRaw, okR := types.RawClassFQN(vt)
	if !okR {
		return false
	}
	if !sameDottedClass(vRaw, expectedRaw) {
		vDesc := "L" + strings.ReplaceAll(vRaw, ".", "/") + ";"
		expDesc := "L" + strings.ReplaceAll(expectedRaw, ".", "/") + ";"
		if funcCtx.InvocationMetadata == nil || !callbinding.Assignable(vDesc, expDesc, funcCtx.InvocationMetadata) {
			return false
		}
	}
	cur := call
	for depth := 0; cur != nil && !cur.IsStatic && depth < 16; depth++ {
		if cur.Object == nil {
			return false
		}
		cur, _ = values.UnpackSoltValue(cur.Object).(*values.FunctionCallExpression)
	}
	if cur == nil || !cur.IsStatic || len(cur.Arguments) != 0 || cur.ClassName == "" {
		return false
	}
	calleeSig := ""
	if sameDottedClass(cur.ClassName, funcCtx.ClassName) {
		calleeSig = funcCtx.MethodSignatureByDesc(cur.FunctionName, cur.Descriptor)
		if calleeSig == "" {
			calleeSig = funcCtx.MethodSignature(cur.FunctionName, 0)
		}
	}
	if calleeSig == "" && funcCtx.SiblingClassSig != nil {
		if _, methods, found := funcCtx.SiblingClassSig(strings.ReplaceAll(cur.ClassName, ".", "/")); found && methods != nil {
			calleeSig = methods[class_context.MethodDescKey(cur.FunctionName, cur.Descriptor)]
			if calleeSig == "" {
				calleeSig = methods[class_context.MethodSigKey(cur.FunctionName, 0)]
			}
		}
	}
	return calleeSig != "" && len(types.MethodFormalTypeParamNames(calleeSig)) > 0
}

// isErasedArrayFactoryFieldStoreChain detects a field assignment of a concrete/type-var
// parameterized field from a call (or receiver chain) rooted at a static generic
// array factory such as `Arrays.asList(new Object[n])` or `Arrays.asList((Map.Entry[])...).iterator()`.
// Because the array element type is erased or raw, javac infers an incompatible
// invariant parameterization (e.g. List<Object> or Iterator<Map.Entry>); bridging
// through the field's raw erasure introduces zero runtime checkcast cost.
// Strictly RetainUnprovedSource.
func isErasedArrayFactoryFieldStoreChain(funcCtx *class_context.ClassContext, value values.JavaValue, fieldPT *types.JavaParameterizedType) bool {
	if funcCtx == nil || !funcCtx.RetainUnprovedSource || value == nil || fieldPT == nil || fieldPT.RawClassName == "" {
		return false
	}
	call, ok := values.UnpackSoltValue(value).(*values.FunctionCallExpression)
	if !ok || call == nil {
		return false
	}
	vt := call.Type()
	if vt == nil {
		return false
	}
	vRaw, okR := types.RawClassFQN(vt)
	if !okR || !sameDottedClass(vRaw, fieldPT.RawClassName) {
		return false
	}
	cur := call
	depth := 0
	for cur != nil && !cur.IsStatic && depth < 16 {
		if cur.Object == nil {
			return false
		}
		cur, _ = values.UnpackSoltValue(cur.Object).(*values.FunctionCallExpression)
		depth++
	}
	if cur == nil || !cur.IsStatic || len(cur.Arguments) != 1 || cur.Arguments[0] == nil {
		return false
	}
	if !sameDottedClass(cur.ClassName, "java.util.Arrays") || cur.FunctionName != "asList" || cur.Descriptor != "([Ljava/lang/Object;)Ljava/util/List;" {
		return false
	}
	argType := cur.Arguments[0].Type()
	if argType == nil || !argType.IsArray() {
		return false
	}
	elem := argType.ElementType()
	if elem == nil {
		return false
	}
	if depth == 0 && len(fieldPT.TypeArgs) == 1 && fieldPT.TypeArgs[0] != nil {
		if elem.String(funcCtx) == fieldPT.TypeArgs[0].String(funcCtx) {
			return false
		}
	}
	return true
}

// wildcardReturnFieldStoreCast compares a call's instantiated wildcard return with the
// same-erasure field Signature.
func wildcardReturnFieldStoreCast(funcCtx *class_context.ClassContext, left, value values.JavaValue) string {
	if funcCtx == nil || left == nil || value == nil {
		return ""
	}

	if funcCtx.SiblingClassSig == nil {
		return ""
	}
	var fieldName string
	switch lv := left.(type) {
	case *values.RefMember:
		ref, ok := values.UnpackSoltValue(lv.Object).(*values.JavaRef)
		if !ok || !ref.IsThis {
			return ""
		}
		fieldName = class_context.SafeIdentifier(lv.Member)
	case *values.JavaClassMember:
		if lv.Name != funcCtx.ClassName {
			return ""
		}
		fieldName = class_context.SafeIdentifier(lv.Member)
	default:
		return ""
	}
	sig := funcCtx.FieldSignature(fieldName)
	if sig == "" {
		return ""
	}
	ft := types.ParseSignature(sig)
	if ft == nil {
		return ""
	}
	fieldTypeStr := ft.String(funcCtx)
	// Field must be a FULLY-CONCRETE parameterization: has `<...>` but NO wildcard (a wildcard field is
	// wildcardFieldStoreCast's job, which already handles a raw-rendered value into a wildcard field).
	if !strings.Contains(fieldTypeStr, "<") || strings.Contains(fieldTypeStr, "?") {
		return ""
	}
	// Value must be an instance call on a jar-internal parameterized receiver, whose true instantiated
	// return the sibling hierarchy walk can recover.
	call, ok := values.UnpackSoltValue(value).(*values.FunctionCallExpression)
	if !ok || call.IsStatic || call.Object == nil {
		return ""
	}
	pt, ok := types.AsParameterizedType(call.Object.Type())
	if !ok || pt.RawClassName == "" {
		return ""
	}
	ret := types.ResolveInstantiatedReturnType(funcCtx, funcCtx.SiblingClassSig, pt.RawClassName, pt.TypeArgs, call.FunctionName, len(call.Arguments))
	if ret == nil {
		return ""
	}
	valRetStr := ret.String(funcCtx)
	if valRetStr == fieldTypeStr || erasureName(valRetStr) != erasureName(fieldTypeStr) {
		return ""
	}
	// The recovered return must carry a top-level WILDCARD (unchecked-castable to any same-erasure
	// concrete parameterization); a fully-concrete source would be provably distinct = inconvertible.
	retArgs, ok := topLevelTypeArgs(valRetStr)
	if !ok {
		return ""
	}
	for _, a := range retArgs {
		if strings.HasPrefix(a, "?") {
			return fieldTypeStr
		}
	}
	return ""
}

// subtypeValueFieldStoreCast checks a proper subtype against a field parameterized by type
// variables or wildcards.
func subtypeValueFieldStoreCast(funcCtx *class_context.ClassContext, left, value values.JavaValue) string {
	if funcCtx == nil || left == nil || value == nil {
		return ""
	}
	if funcCtx.SiblingSuperTypes == nil {
		return ""
	}
	var fieldName string
	switch lv := left.(type) {
	case *values.RefMember:
		ref, ok := values.UnpackSoltValue(lv.Object).(*values.JavaRef)
		if !ok || !ref.IsThis {
			return ""
		}
		fieldName = class_context.SafeIdentifier(lv.Member)
	case *values.JavaClassMember:
		if lv.Name != funcCtx.ClassName {
			return ""
		}
		fieldName = class_context.SafeIdentifier(lv.Member)
	default:
		return ""
	}
	sig := funcCtx.FieldSignature(fieldName)
	if sig == "" {
		return ""
	}
	ft := types.ParseSignature(sig)
	if ft == nil {
		return ""
	}
	fieldTypeStr := ft.String(funcCtx)
	if !strings.Contains(fieldTypeStr, "<") {
		return ""
	}
	// Admit only unbounded variables and wildcards before adding an unchecked subtype cast. A
	// stricter bound can make the parameterizations provably distinct.
	fargs, ok := topLevelTypeArgs(fieldTypeStr)
	if !ok || len(fargs) == 0 {
		return ""
	}
	for _, fa := range fargs {
		if strings.HasPrefix(fa, "?") || typeVarIsUnbounded(fa, funcCtx) {
			continue
		}
		return ""
	}
	if values.IsNullLiteral(values.UnpackSoltValue(value)) {
		return ""
	}
	vt := value.Type()
	if vt == nil {
		return ""
	}
	if _, isPrim := vt.RawType().(*types.JavaPrimer); isPrim {
		return ""
	}
	// Field raw FQN: the field is parameterized, so take the parameterized type's raw class name.
	fpt, ok := types.AsParameterizedType(ft)
	if !ok || fpt.RawClassName == "" {
		return ""
	}
	fieldFQN := fpt.RawClassName
	// Value raw FQN: a raw class value yields it directly; a parameterized value via its raw class name.
	valFQN, ok := types.ClassFQNOf(vt)
	if !ok {
		if vpt, okp := types.AsParameterizedType(vt); okp {
			valFQN = vpt.RawClassName
		}
	}
	if valFQN == "" {
		return ""
	}
	if valFQN == fieldFQN { // same erasure -> parameterizedFieldStoreRawCast / wildcardReturnFieldStoreCast
		return ""
	}
	if !types.IsSubtypeVia(valFQN, fieldFQN, funcCtx.SiblingSuperTypes) {
		return ""
	}
	return fieldTypeStr
}

// erasureName removes generic argument lists from every source-type segment.
// A member's erasure remains the member: Outer<T>.Entry<U> -> Outer.Entry.
// Truncating at the first '<' instead casts a method result to its unrelated
// enclosing class. Malformed nesting has no usable raw view.
func erasureName(s string) string {
	if len(s) > 65535 {
		return ""
	}
	var raw strings.Builder
	depth := 0
	for _, ch := range s {
		switch ch {
		case '<':
			depth++
		case '>':
			if depth == 0 {
				return ""
			}
			depth--
		default:
			if depth == 0 {
				raw.WriteRune(ch)
			}
		}
	}
	if depth != 0 {
		return ""
	}
	return strings.TrimSpace(raw.String())
}

// isObjectParameterized recognizes parameterizations whose arguments are all Object.
func isObjectParameterized(s string) bool {
	i := strings.IndexByte(s, '<')
	if i < 0 {
		return false
	}
	j := strings.LastIndexByte(s, '>')
	if j <= i {
		return false
	}
	inner := s[i+1 : j]
	if inner == "" || strings.Contains(inner, "<") || strings.Contains(inner, "?") {
		return false
	}
	for _, part := range strings.Split(inner, ",") {
		a := strings.TrimSpace(part)
		if a != "Object" && a != "java.lang.Object" {
			return false
		}
	}
	return true
}

// isArrayOfTypeParam reports whether s is an array (one or more `[]`) whose element type is a bare
// in-scope type variable (e.g. "E[]", "T[][]"). Used to extend the type-variable cast to array-typed
// returns and field stores, where bytecode erases the element to its bound (`E[]` -> `Object[]`).
func isArrayOfTypeParam(s string, typeParams []string) bool {
	if !strings.HasSuffix(s, "[]") {
		return false
	}
	base := s
	for strings.HasSuffix(base, "[]") {
		base = strings.TrimSuffix(base, "[]")
	}
	base = strings.TrimSpace(base)
	for _, tp := range typeParams {
		if tp != "" && tp == base {
			return true
		}
	}
	return false
}

// returnArgsAreClassParams reports whether retStr is the class's OWN parameterization, i.e. its
// top-level type-argument list equals classParams EXACTLY and in order. It is the guard that tells an
// identity `return this` (`InnerNode<K, V>` in class `InnerNode<K, V>`, args==[K,V]==classParams ->
// true, no cast) apart from the `cast()` reparameterization idiom (`C<N1>` in class `C<N>`,
// args==[N1]!=[N] -> false, needs the unchecked `(C<N1>) this` cast). retStr must already share its
// erasure with `this`'s class (checked by the caller). A raw retStr (no `<...>`) has no args and
// returns false (but the caller never reaches here for a raw return type, which can't reparameterize).
func returnArgsAreClassParams(retStr string, classParams []string) bool {
	open := strings.IndexByte(retStr, '<')
	if open < 0 || !strings.HasSuffix(retStr, ">") {
		return false
	}
	inner := retStr[open+1 : len(retStr)-1]
	args := splitTopLevelTypeArgs(inner)
	if len(args) != len(classParams) {
		return false
	}
	for i := range args {
		if strings.TrimSpace(args[i]) != classParams[i] {
			return false
		}
	}
	return true
}

// splitTopLevelTypeArgs splits a type-argument list on commas that are NOT nested inside angle
// brackets, so "N1" -> ["N1"], "N, E" -> ["N", "E"], "Map<K, V>, T" -> ["Map<K, V>", "T"].
func splitTopLevelTypeArgs(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<':
			depth++
		case '>':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

// mentionsTypeParam reports whether retStr contains any of the in-scope type-variable names as a
// whole identifier token (so type param "T" matches "Converter<T, T>" and bare "T" but never the "T"
// inside "String" or a class named "Tree"). Used to extend the type-variable return cast to generic
// return types whose type ARGUMENTS are type variables, not just bare-type-variable returns.
func mentionsTypeParam(retStr string, typeParams []string) bool {
	if len(typeParams) == 0 || retStr == "" {
		return false
	}
	isIdent := func(b byte) bool {
		return b == '_' || b == '$' ||
			(b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
	}
	for _, tp := range typeParams {
		if tp == "" {
			continue
		}
		from := 0
		for {
			idx := strings.Index(retStr[from:], tp)
			if idx < 0 {
				break
			}
			start := from + idx
			end := start + len(tp)
			beforeOK := start == 0 || !isIdent(retStr[start-1])
			afterOK := end == len(retStr) || !isIdent(retStr[end])
			if beforeOK && afterOK {
				return true
			}
			from = start + 1
		}
	}
	return false
}

// narrowingReturnCast returns the cast type name ("char"/"byte"/"short") when the enclosing
// method's declared return type is a narrowing-of-int and the returned value is int-typed,
// otherwise "". The cast lets the emitted source recompile without "possible lossy
// conversion from int to char/byte/short" errors.
func narrowingReturnCast(funcCtx *class_context.ClassContext, v values.JavaValue) string {
	ft, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil {
		return ""
	}
	retStr := ft.ReturnType.String(&class_context.ClassContext{})
	valStr := v.Type().RawType().String(&class_context.ClassContext{})
	if valStr != "int" {
		return ""
	}
	switch retStr {
	case "char", "byte", "short":
		return retStr
	}
	return ""
}

// booleanToIntegralReturn converts a boolean-typed expression returned from an
// integral method (int/byte/short/char) into a conditional 1/0 expression.
func booleanToIntegralReturn(funcCtx *class_context.ClassContext, v values.JavaValue, expr string) string {
	if funcCtx == nil || v == nil || v.Type() == nil {
		return ""
	}
	ft, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil {
		return ""
	}
	vp, ok := v.Type().RawType().(*types.JavaPrimer)
	if !ok || vp == nil || vp.Name != types.JavaBoolean {
		return ""
	}
	rp, ok := ft.ReturnType.RawType().(*types.JavaPrimer)
	if !ok || rp == nil {
		return ""
	}
	var conv string
	if _, isLit := values.UnpackSoltValue(v).(*values.JavaLiteral); isLit {
		switch expr {
		case "true":
			conv = "1"
		case "false":
			conv = "0"
		default:
			return ""
		}
	} else {
		conv = fmt.Sprintf("((%s) ? 1 : 0)", expr)
	}
	switch rp.Name {
	case types.JavaInteger:
		return conv
	case types.JavaByte, types.JavaShort, types.JavaChar:
		return fmt.Sprintf("(%s) %s", rp.Name, conv)
	}
	return ""
}

// narrowingInitCast restores a narrowing conversion when an int-valued expression initializes
// a byte, short or char local.
func intCategoryWiderThan(a types.JavaType, b types.JavaType) bool {
	if a == nil || b == nil {
		return false
	}
	pa, oka := a.RawType().(*types.JavaPrimer)
	pb, okb := b.RawType().(*types.JavaPrimer)
	if !oka || !okb {
		return false
	}
	if pa.Name != types.JavaInteger {
		return false
	}
	switch pb.Name {
	case types.JavaByte, types.JavaChar, types.JavaShort:
		return true
	}
	return false
}

func narrowingInitCast(slotType types.JavaType, valueType types.JavaType) string {
	if slotType == nil || valueType == nil {
		return ""
	}
	vp, ok := valueType.RawType().(*types.JavaPrimer)
	if !ok || vp.Name != types.JavaInteger {
		return ""
	}
	sp, ok := slotType.RawType().(*types.JavaPrimer)
	if !ok {
		return ""
	}
	switch sp.Name {
	case types.JavaChar, types.JavaByte, types.JavaShort:
		return sp.Name
	}
	return ""
}

// concreteNumericDeclFQNs lists boxed primitive subclasses of Number.
var concreteNumericDeclFQNs = map[string]bool{
	"java.lang.Integer": true, "java.lang.Long": true, "java.lang.Double": true,
	"java.lang.Float": true, "java.lang.Short": true, "java.lang.Byte": true,
}

// numericSlotWiderThan reports whether the slot type (`a`) is a wider boxed-numeric type than the
// initializer type (`b`): specifically a == java.lang.Number AND b is a concrete numeric sub-type.
// This drives `Number varN = Integer.valueOf(...)` declaration rendering when the slot resolved to
// Number (because it is reused for multiple incompatible numeric stores) but the initializer is
// concrete. Mirrors intCategoryWiderThan for the int-category primitive hierarchy.
func numericSlotWiderThan(a types.JavaType, b types.JavaType) bool {
	if a == nil || b == nil {
		return false
	}
	af, aok := types.ClassFQNOf(a)
	bf, bok := types.ClassFQNOf(b)
	if !aok || !bok {
		return false
	}
	if af != "java.lang.Number" {
		return false
	}
	return concreteNumericDeclFQNs[bf]
}

// refSlotWiderThanLUB reports when a sibling-arm merge widened a local to a known supertype
// above its initializer. Object is excluded to preserve downstream member access.
func refSlotWiderThanLUB(funcCtx *class_context.ClassContext, rhs values.JavaValue, a types.JavaType, b types.JavaType) bool {
	if a == nil || b == nil {
		return false
	}
	if a.IsArray() != b.IsArray() || a.ArrayDim() != b.ArrayDim() {
		return false
	}
	baseA, baseB := a, b
	if a.IsArray() {
		for d := a.ArrayDim(); d > 0 && baseA != nil && baseB != nil; d-- {
			baseA = baseA.ElementType()
			baseB = baseB.ElementType()
		}
		if baseA == nil || baseB == nil || baseA.IsArray() || baseB.IsArray() {
			return false
		}
	}
	if _, isPrim := baseA.RawType().(*types.JavaPrimer); isPrim {
		return false
	}
	if _, isPrim := baseB.RawType().(*types.JavaPrimer); isPrim {
		return false
	}
	af, aok := types.ClassFQNOf(baseA)
	bf, bok := types.ClassFQNOf(baseB)
	if !aok || !bok {
		return false
	}
	if af == bf {
		return false // not strictly wider
	}
	// Object widening smashes member-access receivers (§8a widen-to-Object regressions); exclude.
	if af == "java.lang.Object" || bf == "java.lang.Object" {
		return false
	}
	// Only widen when the initializer is a variable read (a cross-arm copy), never a method call /
	// new expression, whose declared return type downstream member access depends on.
	if _, isRef := values.UnpackSoltValue(rhs).(*values.JavaRef); !isRef {
		return false
	}
	// baseB must be a strict reference subtype of baseA (the initializer is the narrow arm, baseA is the LUB).
	return isReferenceAssignable(funcCtx, baseB, baseA)
}

func NewReturnStatement(value values.JavaValue) *ReturnStatement {
	return &ReturnStatement{
		JavaValue: value,
	}
}

type StackAssignStatement struct {
	Id        int
	JavaValue *values.JavaRef
}

// ReplaceVar implements Statement.
func (a *StackAssignStatement) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	a.JavaValue.ReplaceVar(oldId, newId)
}

func (a *StackAssignStatement) String(funcCtx *class_context.ClassContext) string {
	return a.JavaValue.String(funcCtx)
}
func NewStackAssignStatement(id int, value *values.JavaRef) *StackAssignStatement {
	return &StackAssignStatement{
		Id:        id,
		JavaValue: value,
	}
}

type AssignStatement struct {
	LeftValue   values.JavaValue
	ArrayMember *values.JavaArrayMember
	JavaValue   values.JavaValue
	IsDeclare   bool
	IsFirst     bool
	// Final describes an already proved immutable source declaration; it
	// grants no store, capture, or source-identity permission.
	Final       bool
	OriginPC    int
	HasOriginPC bool
	// ReferenceArrayStore is a decoded AASTORE witness, never an inferred cast.
	ReferenceArrayStore bool
	// CompoundOp, when non-empty on a primitive array store (e.g. "+", "^"),
	// renders as `arr[idx] op= rhs` (JLS 15.26.2).
	CompoundOp             string
	originalLocalStore     *originalLocalStore
	originalParameterStore *originalParameterStore
	originalInstanceStore  *originalInstanceStore
}

// ReplaceVar implements Statement.
func (a *AssignStatement) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	if a.LeftValue != nil {
		a.LeftValue.ReplaceVar(oldId, newId)
	}
	if a.ArrayMember != nil {
		a.ArrayMember.ReplaceVar(oldId, newId)
	}
	if a.JavaValue != nil {
		a.JavaValue.ReplaceVar(oldId, newId)
	}
}

// arrayStoreRHS restores source boolean and narrow primitive array element conversions that
// the JVM store represents implicitly.
func typeVarArrayElementStoreCast(funcCtx *class_context.ClassContext, member *values.JavaArrayMember, value values.JavaValue) string {

	if funcCtx == nil || member == nil || value == nil {
		return ""
	}
	// Unwrap nested array-element accesses, counting index depth, to reach the array base.
	depth := 0
	var base values.JavaValue = member
	for {
		am, ok := values.UnpackSoltValue(base).(*values.JavaArrayMember)
		if !ok {
			break
		}
		depth++
		base = am.Object
	}
	if depth == 0 {
		return ""
	}
	elem := typeVarArrayBaseElem(funcCtx, base, depth)
	if elem == "" || !valueNeedsTypeVarCast(funcCtx, value, elem) {
		return ""
	}
	return elem
}

// typeVarArrayBaseElem recovers the bare type-variable element name of an array store whose base
// is either a same-class T[]/V[][] field (FieldTypeVar) or a local/parameter declared as T[].
func typeVarArrayBaseElem(funcCtx *class_context.ClassContext, base values.JavaValue, depth int) string {
	switch lv := values.UnpackSoltValue(base).(type) {
	case *values.RefMember:
		ref, ok := values.UnpackSoltValue(lv.Object).(*values.JavaRef)
		if !ok || !ref.IsThis {
			return ""
		}
		return typeVarArrayFieldElem(funcCtx, class_context.SafeIdentifier(lv.Member), depth)
	case *values.JavaClassMember:
		if lv.Name != funcCtx.ClassName {
			return ""
		}
		return typeVarArrayFieldElem(funcCtx, class_context.SafeIdentifier(lv.Member), depth)
	default:
		// Local / parameter whose declared type is a type-var array (`T[] var1` in
		// `<T> T[] toArray(T[])`). FieldTypeVar does not see this slot.
		ref, ok := values.UnpackSoltValue(base).(*values.JavaRef)
		if !ok || ref.IsThis {
			return ""
		}
		bt := base.Type()
		tv := ""
		if bt != nil {
			tv = bt.String(funcCtx)
		}
		if !isArrayOfTypeParam(tv, funcCtx.TypeParams) {
			if ft, ok := funcCtx.FunctionType.(*types.JavaFuncType); ok && ft != nil && ft.ReturnType != nil {
				tv = ft.ReturnType.String(funcCtx)
			}
		}
		tvDepth := strings.Count(tv, "[]")
		if tvDepth == 0 || depth != tvDepth {
			return ""
		}
		elem := strings.TrimSuffix(tv, strings.Repeat("[]", tvDepth))
		if elem == "" || !funcCtx.IsTypeParam(elem) {
			return ""
		}
		return elem
	}
}

func typeVarArrayFieldElem(funcCtx *class_context.ClassContext, fieldName string, depth int) string {
	if len(funcCtx.FieldTypeVars) == 0 || fieldName == "" {
		return ""
	}
	tv := funcCtx.FieldTypeVar(fieldName) // e.g. "K[]", "V[][]"
	if tv == "" {
		return ""
	}
	tvDepth := strings.Count(tv, "[]")
	if tvDepth == 0 || depth != tvDepth {
		return ""
	}
	elem := strings.TrimSuffix(tv, strings.Repeat("[]", tvDepth))
	if elem == "" || !funcCtx.IsTypeParam(elem) {
		return ""
	}
	return elem
}

func arrayStoreRHS(member *values.JavaArrayMember, value values.JavaValue, funcCtx *class_context.ClassContext) string {
	if member != nil && value != nil {
		if elem := member.Type(); elem != nil && elem.String(funcCtx) == "boolean" {
			if lit, ok := value.(*values.JavaLiteral); ok {
				if iv, ok := lit.Data.(int); ok {
					if iv == 0 {
						return "false"
					}
					return "true"
				}
			}
			// A conditional that materializes a boolean as 0 or 1 can supply a boolean array store
			// directly.
			if coerced := values.CoerceBooleanAssignRHS(elem, value, funcCtx); coerced != value {
				return coerced.String(funcCtx)
			}
		}
		// JVM array stores truncate to byte, char or short width. An int-valued source assignment
		// needs the corresponding narrowing cast under JLS 5.2.
		if member.Type() != nil {
			if cast := narrowingInitCast(member.Type(), value.Type()); cast != "" {
				return fmt.Sprintf("(%s) (%s)", cast, value.String(funcCtx))
			}
		}
		// Type-variable-array element store (`this.keys[i] = objExpr` where keys is `K[]`) needs an
		// unchecked `(K)` cast: the aastore erased the source cast to a no-op. See
		// typeVarArrayElementStoreCast.
		if cast := typeVarArrayElementStoreCast(funcCtx, member, value); cast != "" {
			return fmt.Sprintf("(%s) (%s)", cast, value.String(funcCtx))
		}
	}
	return value.String(funcCtx)
}

// AASTORE checks the actual array component after evaluating array, index and
// value. Narrowing the RHS would add a CHECKCAST, change the exception class,
// and run that check before the null/bounds checks. A widening Object[] view of
// a proven reference array keeps the original AASTORE and evaluation order.
func (a *AssignStatement) referenceArrayStoreNeedsObjectView(ctx *class_context.ClassContext) bool {
	if !a.ReferenceArrayStore || a.ArrayMember == nil || a.ArrayMember.Object == nil || a.JavaValue == nil || values.IsNullLiteral(a.JavaValue) {
		return false
	}
	array := a.ArrayMember.Object.Type()
	// A solved web may render as T[] while its computational type remains the
	// first-bound array. Judge source assignability against that declaration;
	// the Object[] view still performs the original AASTORE at runtime.
	if ref, ok := values.UnpackSoltValue(a.ArrayMember.Object).(*values.JavaRef); ok && ref.WebDeclType != nil {
		array = ref.WebDeclType
	} else if source := values.SourceFieldType(ctx, a.ArrayMember.Object); source != nil {
		array = source
	}
	if array == nil || !array.IsArray() || array.ElementType() == nil {
		return false
	}
	element := array.ElementType()
	if _, primitive := element.RawType().(*types.JavaPrimer); primitive {
		return false
	}
	valueType := a.JavaValue.Type()
	if valueType != nil {
		if _, primitive := valueType.RawType().(*types.JavaPrimer); primitive {
			return false
		}
	}
	if ctx != nil && typeVarArrayElementStoreCast(ctx, a.ArrayMember, a.JavaValue) != "" {
		return true
	}
	if valueType != nil && reflect.DeepEqual(element.RawType(), valueType.RawType()) {
		return false
	}
	// Erasure equality does not prove invariant type-argument compatibility.
	if _, generic := types.AsParameterizedType(element); generic {
		return true
	}
	return !isReferenceAssignable(ctx, valueType, element)
}

// ternaryHasClassLiteralArm reports whether either arm of the ternary is a class literal (`Foo.class`,
// a JavaClassValue). Such an arm's Type() reports the referenced class rather than java.lang.Class, so
// the ternary's arm-merge can under-type to the arms' LUB; the declaration path uses this to prefer the
// slot ref's (correct) resolved type. See AssignStatement.String.
func ternaryHasClassLiteralArm(tern *values.TernaryExpression) bool {
	if tern == nil {
		return false
	}
	if _, ok := values.UnpackSoltValue(tern.TrueValue).(*values.JavaClassValue); ok {
		return true
	}
	if _, ok := values.UnpackSoltValue(tern.FalseValue).(*values.JavaClassValue); ok {
		return true
	}
	return false
}

// localDeclType reduces a multi-catch union to Exception in an ordinary local declaration.
// Union syntax is available only in a catch parameter.
func isMultiCatchType(t types.JavaType) bool {
	if t == nil {
		return false
	}
	if _, ok := t.(*types.JavaMultiCatchType); ok {
		return true
	}
	raw := t.RawType()
	if raw == nil {
		return false
	}
	_, ok := raw.(*types.JavaMultiCatchType)
	return ok
}

func localDeclType(t types.JavaType, funcCtx *class_context.ClassContext) types.JavaType {
	if t == nil {
		return t
	}
	var union *types.JavaMultiCatchType
	if u, ok := t.(*types.JavaMultiCatchType); ok {
		union = u
	} else if raw := t.RawType(); raw != nil {
		if u, ok := raw.(*types.JavaMultiCatchType); ok {
			union = u
		}
	}
	if union == nil {
		return t
	}
	var provider types.SuperTypeProvider
	if funcCtx != nil {
		provider = funcCtx.SiblingSuperTypes
	}
	return multiCatchLocalType(union.Types, provider)
}

func multiCatchLocalType(alts []types.JavaType, provider types.SuperTypeProvider) types.JavaType {
	if len(alts) == 0 {
		return types.NewJavaClass("java.lang.Throwable")
	}
	// Compute the bridged LUB across all alternatives when every arm is known in the
	// hierarchy. Otherwise fall back to Throwable whenever any alternative is Throwable
	// or Error-rooted (never narrowing an Error into Exception), and Exception only when
	// no alternative is Error/Throwable-rooted.
	lub := alts[0]
	for _, alt := range alts[1:] {
		if lub == nil || alt == nil {
			lub = nil
			break
		}
		next := types.BridgedCommonSuperType(lub, alt, provider)
		if next == nil {
			next = types.CommonSuperType(lub, alt)
		}
		if next == nil {
			lub = nil
			break
		}
		lub = next
	}
	if lub != nil {
		if name, ok := types.RawClassFQN(lub); ok && name != "java.lang.Object" {
			return lub
		}
	}
	allError := true
	anyNonException := false
	for _, alt := range alts {
		name, ok := types.RawClassFQN(alt)
		if !ok || name == "" {
			allError = false
			continue
		}
		isErr := name == "java.lang.Error" || types.IsReferenceSubtypeBridged(name, "java.lang.Error", provider)
		if !isErr {
			allError = false
		}
		if name == "java.lang.Throwable" || isErr {
			anyNonException = true
		}
	}
	if allError {
		return types.NewJavaClass("java.lang.Error")
	}
	if anyNonException {
		return types.NewJavaClass("java.lang.Throwable")
	}
	return types.NewJavaClass("java.lang.Exception")
}

func (a *AssignStatement) String(funcCtx *class_context.ClassContext) (source string) {
	defer func() {
		if ref, local := a.LeftValue.(*values.JavaRef); a.Final && (a.IsDeclare || a.IsFirst) && a.ArrayMember == nil && local && ref != nil && !ref.IsParam && !ref.IsThis && source != "" {
			source = "final " + source
		}
		if source != "" && funcCtx != nil && funcCtx.SourceParameterStore != nil {
			if marker, known := funcCtx.SourceParameterStore(a); known {
				source += marker
			}
		}
	}()
	if a.IsDeclare {
		if a.LeftValue == nil {
			return values.IncompleteSourceValue(funcCtx)
		}
		decl := a.LeftValue.Type()
		if ref, ok := a.LeftValue.(*values.JavaRef); ok && ref != nil && ref.WebDeclType != nil {
			decl = ref.WebDeclType
		}
		return fmt.Sprintf("%s %s", localDeclType(decl, funcCtx).String(funcCtx), a.LeftValue.String(funcCtx))
	}
	if a.ArrayMember != nil {
		if a.JavaValue == nil {
			return fmt.Sprintf("%s = %s", a.ArrayMember.String(funcCtx), values.IncompleteSourceValue(funcCtx))
		}
		if a.CompoundOp != "" {
			return fmt.Sprintf("%s %s= %s", a.ArrayMember.String(funcCtx), a.CompoundOp, a.JavaValue.String(funcCtx))
		}
		if a.referenceArrayStoreNeedsObjectView(funcCtx) {
			return fmt.Sprintf("((java.lang.Object[]) (%s))[%s] = %s", values.AssignmentOperand(a.ArrayMember.Object, funcCtx), a.ArrayMember.Index.String(funcCtx), a.JavaValue.String(funcCtx))
		}
		return fmt.Sprintf("%s = %s", a.ArrayMember.String(funcCtx), arrayStoreRHS(a.ArrayMember, a.JavaValue, funcCtx))
	}
	if a.LeftValue == nil || a.JavaValue == nil {
		left := values.IncompleteSourceValue(funcCtx)
		right := values.IncompleteSourceValue(funcCtx)
		if a.LeftValue != nil {
			left = a.LeftValue.String(funcCtx)
		}
		if a.JavaValue != nil {
			right = a.JavaValue.String(funcCtx)
		}
		return fmt.Sprintf("%s = %s", left, right)
	}
	// Recover the integer view of an intrinsically boolean expression stored in an int slot.
	targetView := a.LeftValue.Type()
	if ref, ok := a.LeftValue.(*values.JavaRef); ok && ref.WebDeclType != nil {
		targetView = ref.WebDeclType
	}
	if _, field := a.LeftValue.(*values.RefMember); field {
		if source := values.SourceFieldType(funcCtx, a.LeftValue); source != nil {
			targetView = source
		}
	} else if _, staticField := a.LeftValue.(*values.JavaClassMember); staticField && funcCtx != nil && funcCtx.RetainUnprovedSource {
		if source := values.SourceFieldType(funcCtx, a.LeftValue); source != nil {
			targetView = source
		}
	}
	coerceTarget := targetView

	rhsVal := values.CoerceIntAssignRHS(coerceTarget, a.JavaValue, funcCtx)
	if values.IsBooleanStackNarrowing(coerceTarget, rhsVal) {
		rhsVal = values.NarrowBooleanStackWord(rhsVal)
	}
	rhsStr := ""
	if !a.IsFirst {
		rhsVal = values.ErasedFactoryAssignmentView(rhsVal, targetView, funcCtx)
	}
	if ref, local := a.LeftValue.(*values.JavaRef); !a.IsFirst && local && !ref.IsThis && ref.StackVar == nil && ref.CustomValue == nil {
		if call, direct := values.UnpackSoltValue(rhsVal).(*values.FunctionCallExpression); direct {
			if planned, known := call.PlanErasedWidenedLocalResult(funcCtx, targetView); known {
				rhsVal = planned
			}
		}
	}
	if !a.IsFirst {
		rhsStr = rhsVal.String(funcCtx)
	}
	if !a.IsFirst && values.ScopedErasureView(funcCtx, targetView, rhsVal) {
		rhsStr = fmt.Sprintf("(%s) (%s)", targetView.String(funcCtx), rhsStr)
	}
	// A lambda / method-reference REASSIGNED into a slot whose declared type is the RAW form of the
	// target functional interface (the slot was first declared from a raw getfield, so it never adopted
	// the lambda's parameterized type) needs an explicit cast to its own instantiated type, else the
	// explicitly-typed lambda parameters / method reference cannot bind to the raw SAM. Applied only on
	// reassignment: on a first declaration the slot adopts the lambda's parameterized type directly. No-op
	// for the common (correctly parameterized) target. See values.LambdaAssignFunctionalCast.
	if !a.IsFirst {
		if cast := values.LambdaAssignFunctionalCast(a.LeftValue, a.JavaValue, funcCtx); cast != "" {
			rhsStr = fmt.Sprintf("(%s)(%s)", cast, rhsStr)
		}
	}
	assign := fmt.Sprintf("%s = %s", a.LeftValue.String(funcCtx), rhsStr)
	if a.IsFirst {
		// For `T x = null`, the initializer's static type is java.lang.Object, but the
		// variable's declared type is its (possibly refined) ref type — using the initializer
		// type would emit `Object x = null` even after the slot adopted a concrete type, and
		// `return x` would then mismatch the method's return type. Prefer the variable type
		// for a null initializer; for every other case this is identical to the value type.
		declType := a.JavaValue.Type()
		if ref, ok := a.LeftValue.(*values.JavaRef); ok && ref.Type() != nil {
			slot := ref.Type()
			name, _ := types.RawClassFQN(slot)
			if values.IntegralNarrowingCast(slot, rhsVal, false) != "" || funcCtx.IsTypeParam(name) {
				declType = slot
			} else if cast, _ := genericTargetCast(funcCtx, slot, rhsVal); cast != "" {
				declType = slot
			}
		}
		if rhsVal != a.JavaValue && a.LeftValue != nil && a.LeftValue.Type() != nil {
			declType = a.LeftValue.Type()
		}
		if values.IsNullLiteral(a.JavaValue) {
			declType = a.LeftValue.Type()
		}
		// Method|Constructor slot later widened to Executable: IsFirst dump otherwise keeps the
		// RHS type (Method), so `var2 = determineFactoryConstructor()` assigns Constructor to a
		// Method local. Prefer the widened ref type. Kill-switch:
		// legacy option.
		if a.LeftValue != nil {
			if lt := a.LeftValue.Type(); lt != nil {
				if rf, ok := types.RawClassFQN(lt); ok && rf == "java.lang.reflect.Executable" {
					declType = lt
				}
			}
		}
		// A class literal arm contributes a Class value to a conditional. Prefer the narrower
		// assignable Class type proved for the merged local.

		if tern, ok := values.UnpackSoltValue(a.JavaValue).(*values.TernaryExpression); ok && ternaryHasClassLiteralArm(tern) {
			// The slot ref (LeftValue) is minted from the FRESH arm-merge (class-literal arm counted
			// as java.lang.Class) and is the authoritative resolved slot type, whereas the ternary's
			// cached Type() can be the stale over-wide arms-LUB (Object). Prefer the ref type; it is
			// always assignment-compatible with the RHS java.lang.Class value.
			if lt := a.LeftValue.Type(); lt != nil {
				declType = lt
			}
		}

		// A class literal initializer (`Foo.class`) is a java.lang.Class object, but its
		// JavaValue.Type() reports the *referenced* class (Foo) to drive bare-name rendering and
		// static-call receivers (`Foo.class`, `Foo.parseInt(...)`). When captured into a local the
		// declared type must be java.lang.Class, not Foo, or later member reads (`c.getName()`,
		// `c.isPrimitive()`) fail to recompile ("cannot find symbol"). Declare it `Class`; raw Class
		// is assignment-compatible with `Foo.class` and always recompiles. Kill-switch:
		// legacy option (shared with the slot-typing guard in stack_simulation.go).
		if _, ok := values.UnpackSoltValue(a.JavaValue).(*values.JavaClassValue); ok {
			declType = types.NewJavaClass("java.lang.Class")
		}
		// Either side's type can be nil under incomplete simulation; fall back to the other
		// side rather than dereferencing nil (which panicked the whole method into a stub).
		if declType == nil {
			declType = a.LeftValue.Type()
		}
		if declType == nil {
			declType = a.JavaValue.Type()
		}
		if declType == nil {
			// No recoverable declared type. Emit the placeholder so the dumper's safety net
			// degrades this method cleanly instead of crashing.
			return values.IncompleteSourceValue(funcCtx) + " " + assign
		}
		if isMultiCatchType(declType) {
			// A multi-catch union type is legal only inside `catch (A | B e)`. If the exception
			// value is hoisted into an ordinary local (`cause = e` after the catch), render it as
			// a common Throwable subtype so the declaration remains valid Java.
			// The slot sometimes stores the raw *JavaMultiCatchType, whose RawType() is the
			// embedded type and not the union itself.
			declType = localDeclType(declType, funcCtx)
		}
		// Prefer the wider int-category local type when later stores need the full range. The
		// initializer widens implicitly.
		if lt := a.LeftValue.Type(); intCategoryWiderThan(lt, declType) {
			declType = lt
		}
		// Use the resolved numeric supertype when the local can later receive another boxed subtype.

		if lt := a.LeftValue.Type(); numericSlotWiderThan(lt, declType) {
			declType = lt
		}

		// When the slot's resolved type is a cross-class LUB widened by a sibling-arm merge (Comment +
		// XmlDeclaration → Node) but the initializer is the narrow arm type (Comment), declare at the
		// slot type so the later sibling-typed reassign (var3 = new XmlDeclaration()) compiles: declaring
		// `Comment var3 = var2` would make the XmlDeclaration reassign fail. Object is excluded (member-
		// access receivers); the widening is gated to a variable-copy RHS so a method-call initializer's
		// declared return type (which downstream member access depends on) is never widened away. Kill-
		// switch: legacy option.

		if lt := a.LeftValue.Type(); refSlotWiderThanLUB(funcCtx, a.JavaValue, lt, declType) {
			declType = lt
		}

		// The whole-web solution includes every reaching assignment. A non-null
		// initializer can be narrower; using its type would reject later stores.
		if ref, ok := a.LeftValue.(*values.JavaRef); ok && ref.WebDeclType != nil {
			declType = ref.WebDeclType
		}
		// A resolved Boolean local consumes the computational int through the
		// same Z view already selected above. Its declaration must describe
		// that consumer, rather than the unconverted producer's int type.
		// A whole-web declaration remains authoritative.
		if ref, local := a.LeftValue.(*values.JavaRef); local && ref.WebDeclType == nil && values.IsBooleanStackNarrowing(ref.Type(), a.JavaValue) {
			declType = ref.Type()
		}
		inferredFormalResult := false
		if ref, local := a.LeftValue.(*values.JavaRef); local && !ref.IsThis && ref.WebDeclType == nil && ref.StackVar == nil && ref.CustomValue == nil {
			if call, direct := values.UnpackSoltValue(rhsVal).(*values.FunctionCallExpression); direct {
				if source := call.SourceFormalLocalResult(funcCtx, declType); source != nil {
					declType = source
					inferredFormalResult = true
				}
			}
		}
		// Instantiated generic returns are also source consumers. Recover this
		// declaration before permitting an erased invocation view; doing so only
		// after rendering would turn Object x = rawCall() into T x = rawCall().
		if ref, local := a.LeftValue.(*values.JavaRef); local && (ref.WebDeclType == nil || a.Final) {
			initializerType := declType
			if ref.WebDeclType != nil {
				initializerType = a.JavaValue.Type()
			}
			if tv := typeVarLocalDeclName(funcCtx, a.LeftValue, a.JavaValue, initializerType); tv != "" && (ref.WebDeclType == nil || ref.WebDeclType.String(funcCtx) == tv) {
				declType = types.NewJavaTypeVariable(tv)
				inferredFormalResult = true
			}
		}
		// A first store's emitted declaration can be more precise than its
		// computational slot or an early generic inference view. Seal any raw
		// invocation adaptation against this final source consumer, after the
		// whole-web declaration has been selected. A temporary Object slot must
		// not grant result-erasure permission to a declaration that becomes T.
		rhsVal = values.ErasedFactoryAssignmentView(rhsVal, declType, funcCtx)
		if ref, local := a.LeftValue.(*values.JavaRef); local && !ref.IsThis && ref.StackVar == nil && ref.CustomValue == nil {
			if call, direct := values.UnpackSoltValue(rhsVal).(*values.FunctionCallExpression); direct {
				if planned, known := call.PlanErasedWidenedLocalResult(funcCtx, declType); known {
					rhsVal = planned
				}
			}
		}
		rhsVal = rawTargetFunctionalTernary(funcCtx, declType, rhsVal)
		rhsStr = rhsVal.String(funcCtx)
		if cast, bridge := genericTargetCast(funcCtx, declType, rhsVal); cast != "" {
			return fmt.Sprintf("%s %s = %s", declType.String(funcCtx), a.LeftValue.String(funcCtx), renderGenericTarget(cast, bridge, rhsStr))
		}
		scopedResult := !inferredFormalResult && values.ScopedErasureView(funcCtx, declType, rhsVal)
		if scopedResult {
			rhsStr = fmt.Sprintf("(%s) (%s)", declType.String(funcCtx), rhsStr)
		}
		assign = fmt.Sprintf("%s = %s", a.LeftValue.String(funcCtx), rhsStr)
		if target := declType.String(funcCtx); !scopedResult && !values.IsNullLiteral(values.UnpackSoltValue(a.JavaValue)) {
			isBareTV := !inferredFormalResult && funcCtx.IsTypeParam(target)
			isArrayTV := !isBareTV && funcCtx.RetainUnprovedSource && isTypeVarArrayDecl(funcCtx, declType)
			if isBareTV || isArrayTV {
				alreadyTV := false
				if isBareTV && funcCtx.RetainUnprovedSource {
					if tv := values.RetainedExprTypeVar(funcCtx, a.JavaValue); tv != nil && tv.String(funcCtx) == target {
						alreadyTV = true
					}
				}
				needsCast := !alreadyTV && a.JavaValue.Type().String(funcCtx) != target
				if isBareTV {
					if ternary, ok := values.UnpackSoltValue(a.JavaValue).(*values.TernaryExpression); ok {
						needsCast = needsCast || ternaryArmNeedsTypeVarCast(ternary, target, funcCtx)
					}
				}
				if needsCast {
					assign = fmt.Sprintf("%s = (%s) (%s)", a.LeftValue.String(funcCtx), target, rhsStr)
				}
			}
		}
		// Arithmetic, bitwise and shift operators promote narrow integer operands to int under JLS
		// 5.6. Restore the cast before a narrow local initializer.
		if cast := values.IntegralNarrowingCast(declType, rhsVal, true); cast != "" {
			assign = fmt.Sprintf("%s = (%s) (%s)", a.LeftValue.String(funcCtx), cast, rhsStr)
		}
		// WebDeclType and later wideners can put the union back after the earlier collapse.
		declType = localDeclType(declType, funcCtx)
		return declType.String(funcCtx) + " " + assign
	} else {
		if bridged := rawTargetFunctionalTernary(funcCtx, targetView, rhsVal); bridged != rhsVal {
			rhsVal = bridged
			rhsStr = rhsVal.String(funcCtx)
			assign = fmt.Sprintf("%s = %s", a.LeftValue.String(funcCtx), rhsStr)
		}
		if cast, bridge := genericTargetCast(funcCtx, targetView, rhsVal); cast != "" {
			return fmt.Sprintf("%s = %s", a.LeftValue.String(funcCtx), renderGenericTarget(cast, bridge, rhsStr))
		}
		// Restore narrowing on reassignment to a byte, char or short target when the JVM store
		// truncates an int value implicitly.
		if a.LeftValue != nil && a.JavaValue != nil {
			if cast := values.IntegralNarrowingCast(targetView, rhsVal, true); cast != "" {
				return fmt.Sprintf("%s = (%s) (%s)", a.LeftValue.String(funcCtx), cast, rhsVal.String(funcCtx))
			}
		}
		// Type-variable field store: `this.key = objExpr` where `key` is declared `K` needs an
		// explicit unchecked `(K)` cast (the field erases to its bound in bytecode). See
		// typeVarFieldStoreCast.
		if cast := typeVarFieldStoreCast(funcCtx, a.LeftValue, a.JavaValue); cast != "" {
			return fmt.Sprintf("%s = (%s) (%s)", a.LeftValue.String(funcCtx), cast, rhsVal.String(funcCtx))
		}
		// Restore the unchecked field store conversion when capture prevents assignment to the
		// declared wildcard parameterization.
		if cast := wildcardFieldStoreCast(funcCtx, a.LeftValue, a.JavaValue); cast != "" {
			raw := a.wildcardFieldStoreErasure(funcCtx, rhsVal)
			expression := rhsVal.String(funcCtx)
			if raw != "" {
				expression = fmt.Sprintf("(%s) (%s)", raw, expression)
			}
			return fmt.Sprintf("%s = (%s) (%s)", a.LeftValue.String(funcCtx), cast, expression)
		}
		if cast := classTypeVarFieldStoreCast(funcCtx, a.LeftValue, a.JavaValue); cast != "" {
			return fmt.Sprintf("%s = (%s) (%s)", a.LeftValue.String(funcCtx), cast, rhsVal.String(funcCtx))
		}
		// Same-erasure invariant field-store mismatch (`X<B>` value into concrete `X<A>` field): the
		// source carried a raw `(X)` cast that bytecode erased. See parameterizedFieldStoreRawCast.
		if cast := parameterizedFieldStoreRawCast(funcCtx, a.LeftValue, a.JavaValue); cast != "" {
			return fmt.Sprintf("%s = (%s) (%s)", a.LeftValue.String(funcCtx), cast, values.StandaloneFunctionalArms(rhsVal).String(funcCtx))
		}
		// Concrete `X<A>` field assigned a raw-rendered call whose RECOVERED instantiated return is a
		// same-erasure WILDCARD parameterization (`this.comparator = var1.comparator()` -> the callee
		// truly returns `Comparator<? super K>`): wrap in `(X<A>)`. See wildcardReturnFieldStoreCast.
		if cast := wildcardReturnFieldStoreCast(funcCtx, a.LeftValue, a.JavaValue); cast != "" {
			return fmt.Sprintf("%s = (%s) (%s)", a.LeftValue.String(funcCtx), cast, rhsVal.String(funcCtx))
		}
		// Check whether a subtype store needs the field's parameterized source view.
		if cast := subtypeValueFieldStoreCast(funcCtx, a.LeftValue, a.JavaValue); cast != "" {
			return fmt.Sprintf("%s = (%s) (%s)", a.LeftValue.String(funcCtx), cast, rhsVal.String(funcCtx))
		}
		// A same-erasure invocation result may need a raw cast when its wildcard type conflicts with
		// the local's invariant declaration.
		if cast := parameterizedLocalReassignRawCast(funcCtx, a.LeftValue, a.JavaValue); cast != "" {
			return fmt.Sprintf("%s = (%s) (%s)", a.LeftValue.String(funcCtx), cast, rhsVal.String(funcCtx))
		}
		// Recover an erased type-variable cast before reassigning a value to a local or parameter
		// declared with that formal.
		if cast := typeVarLocalReassignCast(funcCtx, a.LeftValue, a.JavaValue); cast != "" {
			expr := rhsVal.String(funcCtx)
			if call, ok := values.UnpackSoltValue(a.JavaValue).(*values.FunctionCallExpression); ok {
				if planned, ok := call.PlanErasedFormalResult(funcCtx, a.LeftValue.Type()); ok {
					expr = planned.String(funcCtx)
				}
			}
			return fmt.Sprintf("%s = (%s) (%s)", a.LeftValue.String(funcCtx), cast, expr)
		}
		// Restore the erased array cast when a reflective result is assigned to a local of type T[].
		if cast := typeVarArrayReassignCast(funcCtx, a.LeftValue, a.JavaValue); cast != "" {
			return fmt.Sprintf("%s = (%s) (%s)", a.LeftValue.String(funcCtx), cast, rhsVal.String(funcCtx))
		}
		if raw := conditionalGenericAssignmentBridge(funcCtx, a.LeftValue, a.JavaValue); raw != "" {
			return fmt.Sprintf("%s = (%s) (%s)", a.LeftValue.String(funcCtx), raw, rhsVal.String(funcCtx))
		}
		// Check each conditional arm against the source local's declared type. The shared JVM store
		// does not supply this per-arm conversion.

		if rendered := ternaryArmIncompatibleCast(funcCtx, a.LeftValue, a.JavaValue); rendered != "" {
			return fmt.Sprintf("%s = %s", a.LeftValue.String(funcCtx), rendered)
		}

		if raw := wildcardObjectAssignRawBridge(funcCtx, a.LeftValue, a.JavaValue); raw != "" {
			return fmt.Sprintf("%s = (%s) (%s)", a.LeftValue.String(funcCtx), raw, rhsVal.String(funcCtx))
		}
		if cast := objectToConcreteFieldStoreCast(funcCtx, a.LeftValue, rhsVal); cast != "" {
			return fmt.Sprintf("%s = (%s) (%s)", a.LeftValue.String(funcCtx), cast, rhsVal.String(funcCtx))
		}
		return assign
	}
}

// rawTargetFunctionalTernary gives poly lambda/method-reference arms inside a
// conditional expression their own instantiated functional-interface cast when
// the assignment target is a raw functional type (JLS 15.25.3). Without per-arm
// target casts, javac target-types the conditional to the raw erased SAM
// (Object parameters) and rejects unbound method references such as Type::m.
func rawTargetFunctionalTernary(funcCtx *class_context.ClassContext, target types.JavaType, rhs values.JavaValue) values.JavaValue {
	if funcCtx == nil || !funcCtx.RetainUnprovedSource || target == nil || rhs == nil {
		return rhs
	}
	if _, isParam := types.AsParameterizedType(target); isParam {
		return rhs
	}
	targetRaw, ok := types.RawClassFQN(target)
	if !ok || targetRaw == "" || targetRaw == "java.lang.Object" || funcCtx.IsTypeParam(targetRaw) {
		return rhs
	}
	if _, isTernary := values.UnpackSoltValue(rhs).(*values.TernaryExpression); !isTernary {
		return rhs
	}
	found := false
	var scan func(v values.JavaValue, depth int)
	scan = func(v values.JavaValue, depth int) {
		if found || v == nil || depth > 32 {
			return
		}
		switch x := values.UnpackSoltValue(v).(type) {
		case *values.TernaryExpression:
			scan(x.TrueValue, depth+1)
			scan(x.FalseValue, depth+1)
		case *values.CustomValue:
			if x != nil && x.Flag == "lambda" && x.Type() != nil {
				if pt, isPT := types.AsParameterizedType(x.Type()); isPT && pt != nil && pt.RawClassName == targetRaw {
					found = true
				}
			}
		}
	}
	scan(rhs, 0)
	if !found {
		return rhs
	}
	return values.StandaloneFunctionalArms(rhs)
}

// objectToConcreteFieldStoreCast emits an unchecked cast to the field's concrete
// type when the RHS local was widened to java.lang.Object across slot/web merges
// (e.g. `((Node)(var2)).next = var2;` in SimpleFibonacciHeap).
// =1.
func objectToConcreteFieldStoreCast(funcCtx *class_context.ClassContext, left, rhs values.JavaValue) string {
	if funcCtx == nil || left == nil || rhs == nil {
		return ""
	}
	unpackedLeft := values.UnpackSoltValue(left)
	_, isInst := unpackedLeft.(*values.RefMember)
	_, isStat := unpackedLeft.(*values.JavaClassMember)
	if !isInst && !isStat {
		return ""
	}
	if values.IsNullLiteral(values.UnpackSoltValue(rhs)) {
		return ""
	}
	rhsType := rhs.Type()
	if rhsType == nil || rhsType.IsArray() {
		return ""
	}
	rhsRaw, okR := types.RawClassFQN(rhsType)
	if !okR || rhsRaw != "java.lang.Object" {
		return ""
	}
	target := left.Type()
	if target == nil {
		return ""
	}
	if _, isPrim := target.RawType().(*types.JavaPrimer); isPrim {
		return ""
	}
	base := target
	for base.IsArray() {
		base = base.ElementType()
		if base == nil {
			return ""
		}
		if _, isPrim := base.RawType().(*types.JavaPrimer); isPrim {
			return ""
		}
	}
	tgtRaw, okT := types.RawClassFQN(base)
	if okT && tgtRaw == "java.lang.Object" {
		return ""
	}
	castStr := target.String(funcCtx)
	if castStr == "" || castStr == "Object" || castStr == "java.lang.Object" || strings.Contains(castStr, "?") {
		return ""
	}
	return castStr
}

// wildcardObjectAssignRawBridge restores unchecked conversion for an invariant assignment
// blocked by wildcard capture.
func wildcardObjectAssignRawBridge(ctx *class_context.ClassContext, left, value values.JavaValue) string {
	if ctx == nil || left == nil || value == nil {
		return ""
	}
	target := sameClassFieldGenericType(ctx, left)
	if target == nil {
		target = left.Type()
	}
	t, ok := types.AsParameterizedType(target)
	if !ok || target.IsArray() {
		return ""
	}
	source := genericBoundarySourceType(ctx, value)
	s, ok := types.AsParameterizedType(source)
	if !ok || source.IsArray() || !sameDottedClass(t.RawClassName, s.RawClassName) || len(t.TypeArgs) != len(s.TypeArgs) {
		return ""
	}
	for i, arg := range t.TypeArgs {
		if !types.IsWildcardType(arg) && types.IsWildcardType(s.TypeArgs[i]) {
			return ctx.ShortTypeName(t.RawClassName)
		}
	}
	return ""
}

func genericBoundarySourceType(ctx *class_context.ClassContext, value values.JavaValue) types.JavaType {
	u := values.UnpackSoltValue(value)
	if call, ok := u.(*values.FunctionCallExpression); ok {
		return call.SourceInvocationResultType(ctx)
	}
	if ctx != nil && ctx.RetainUnprovedSource {
		switch u.(type) {
		case *values.JavaClassMember, *values.RefMember:
			if ft := sameClassFieldGenericType(ctx, u); ft != nil {
				return ft
			}
			if sf := values.SourceFieldType(ctx, u); sf != nil {
				return sf
			}
		}
	}
	return value.Type()
}

// sameClassFieldGeneric returns the rendered generic type of a same-class field store
// (`this._mapDeserializer` / `var7._fields`) from FieldSignatures, or "".
func sameClassFieldGeneric(funcCtx *class_context.ClassContext, left values.JavaValue) string {
	if ft := sameClassFieldGenericType(funcCtx, left); ft != nil {
		return ft.String(funcCtx)
	}
	return ""
}

func sameClassFieldGenericType(funcCtx *class_context.ClassContext, left values.JavaValue) types.JavaType {
	if funcCtx == nil || left == nil {
		return nil
	}
	fieldName := ""
	switch lv := left.(type) {
	case *values.RefMember:
		if lv == nil || lv.Object == nil {
			return nil
		}
		fieldName = class_context.SafeIdentifier(lv.Member)
		if ref, ok := values.UnpackSoltValue(lv.Object).(*values.JavaRef); ok && ref.IsThis {
			break
		}
		ot := lv.Object.Type()
		if ot == nil {
			return nil
		}
		fqn, ok := types.ClassFQNOf(ot)
		if !ok || !sameDottedClass(fqn, funcCtx.ClassName) {
			return nil
		}
	case *values.JavaClassMember:
		if lv.Name != funcCtx.ClassName {
			return nil
		}
		fieldName = class_context.SafeIdentifier(lv.Member)
	default:
		return nil
	}
	if fieldName == "" {
		return nil
	}
	sig := funcCtx.FieldSignature(fieldName)
	if sig == "" {
		return nil
	}
	ft := types.ParseSignature(sig)
	if ft == nil {
		return nil
	}
	return ft
}

// classTypeVarFieldStoreCast adapts a raw or captured Class value to a same-class field
// declared as Class<T>.
func classTypeVarFieldStoreCast(funcCtx *class_context.ClassContext, left, value values.JavaValue) string {
	if funcCtx == nil || left == nil || value == nil {
		return ""
	}
	fs := sameClassFieldGeneric(funcCtx, left)
	if fs == "" {
		return ""
	}
	er := erasureName(fs)
	if er != "Class" && !strings.HasSuffix(er, ".Class") {
		return ""
	}
	if !mentionsTypeParam(fs, funcCtx.ClassTypeParams) {
		return ""
	}
	// Wildcard fields (`Class<? super T>`) belong to wildcardFieldStoreCast.
	if strings.Contains(fs, "?") {
		return ""
	}
	vStr := callGenericReturnStr(funcCtx, value)
	if vStr == "" && value.Type() != nil {
		vStr = value.Type().String(funcCtx)
	}
	if vStr == "" || vStr == fs {
		return ""
	}
	return "Class"
}

func sameDottedClass(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return strings.ReplaceAll(a, "/", ".") == strings.ReplaceAll(b, "/", ".")
}

// callGenericReturnStr recovers a method-call value's TRUE generic return type: same-class
// MethodSignature first, then the cross-class sibling walk. Empty when the value is not a
// call or no generic Signature is available.
func callGenericReturnStr(funcCtx *class_context.ClassContext, value values.JavaValue) string {
	if funcCtx == nil || value == nil {
		return ""
	}
	call, ok := values.UnpackSoltValue(value).(*values.FunctionCallExpression)
	if !ok || call == nil || call.FunctionName == "" {
		return ""
	}
	sameClass := false
	if call.IsStatic {
		sameClass = call.ClassName == funcCtx.ClassName || call.ClassName == ""
	} else if call.Object != nil {
		if r, okr := values.UnpackSoltValue(call.Object).(*values.JavaRef); okr && r.IsThis {
			sameClass = true
		}
	}
	if sameClass {
		if sig := funcCtx.MethodSignature(call.FunctionName, len(call.Arguments)); sig != "" {
			_, _, ret := types.ParseMethodSignatureFull(sig, funcCtx)
			if ret != nil {
				return ret.String(funcCtx)
			}
		}
	}
	if funcCtx.SiblingClassSig == nil || call.IsStatic || call.Object == nil {
		return ""
	}
	recvType := call.Object.Type()
	if recvType == nil {
		return ""
	}
	var recvRaw string
	var recvArgs []types.JavaType
	if pt, okp := types.AsParameterizedType(recvType); okp && pt.RawClassName != "" {
		recvRaw = pt.RawClassName
		recvArgs = pt.TypeArgs
	} else if jc, okc := recvType.RawType().(*types.JavaClass); okc && jc != nil {
		recvRaw = jc.Name
	} else {
		return ""
	}
	ret := types.ResolveInstantiatedReturnType(funcCtx, funcCtx.SiblingClassSig, recvRaw, recvArgs, call.FunctionName, len(call.Arguments))
	if ret == nil {
		return ""
	}
	return ret.String(funcCtx)
}

// parameterizedLocalReassignRawCast checks a same-erasure call's generic return against a
// local's invariant declaration.
func parameterizedLocalReassignRawCast(funcCtx *class_context.ClassContext, left, value values.JavaValue) string {
	if funcCtx == nil || left == nil || value == nil {
		return ""
	}

	// LHS must be a genuine local (JavaRef, non-`this`), not a field or synthetic slot.
	ref, ok := values.UnpackSoltValue(left).(*values.JavaRef)
	if !ok || ref.IsThis {
		return ""
	}
	lt := left.Type()
	if lt == nil {
		return ""
	}
	ltStr := lt.String(funcCtx)
	// Declared type must be an INVARIANT parameterization (`<...>` without a wildcard) that mentions an
	// in-scope type variable -- the `Class<T>` shape whose invariance rejects a `Class<? super T>` value.
	if !strings.Contains(ltStr, "<") || strings.Contains(ltStr, "?") {
		return ""
	}
	if !mentionsTypeParam(ltStr, funcCtx.TypeParams) {
		return ""
	}
	// The reassigned value must be a method CALL (a plain copy `var1 = var2` shares the declared type and
	// needs no cast; a call is where a hidden covariant/wildcard return hides).
	call, ok := values.UnpackSoltValue(value).(*values.FunctionCallExpression)
	if !ok || call == nil || call.Object == nil {
		// Retained source: a conditional / class literal of the same erasure is a poly or
		// standalone expression whose element types (`Class<Boolean>`, `Class<Byte>`) never
		// satisfy the invariant `Class<T>`; the source carried an unchecked raw cast.
		retained := false
		if funcCtx.RetainUnprovedSource {
			switch values.UnpackSoltValue(value).(type) {
			case *values.TernaryExpression, *values.JavaClassValue:
				retained = true
			}
		}
		if !retained {
			return ""
		}
		if erasureName(ltStr) != "Class" && erasureName(ltStr) != "java.lang.Class" {
			return ""
		}
		return erasureName(ltStr)
	}
	vt := value.Type()
	if vt == nil {
		return ""
	}
	raw := vt.RawType()
	if raw == nil {
		return ""
	}
	if _, isPrim := raw.(*types.JavaPrimer); isPrim {
		return ""
	}
	vtStr := vt.String(funcCtx)
	// Same erasure (a genuine same-raw-type reassignment, not an unrelated type) but a different
	// rendering (an already-matching value needs no cast).
	if erasureName(vtStr) != erasureName(ltStr) || vtStr == ltStr {
		return ""
	}
	return erasureName(ltStr)
}

// typeVarLocalReassignCast returns the bare in-scope type variable (e.g. "T") to wrap the RHS of a
// LOCAL / parameter REASSIGNMENT when the slot is declared as that type variable and the stored
// value's static type is a different reference (typically Object from a raw call). Bytecode erases
// T to its bound, so `var1 = rawArr[i].transform(var1)` (ChainedTransformer.transform) and
// `var1 = TransformedList.access$000(this.this$0, var1)` (TransformedListIterator.add/set) fail
// "Object cannot be converted to T/E". The source carried an unchecked `(T)` that aastore/astore
// dropped. Restricted to a JavaRef local (never `this`, never a field -- those have
// typeVarFieldStoreCast), a BARE type variable (not T[], not a parameterization), and a non-null
// non-primitive value that is not already that type variable. Kill-switch
// legacy option.
func typeVarLocalReassignCast(funcCtx *class_context.ClassContext, left, value values.JavaValue) string {
	if funcCtx == nil || left == nil || value == nil {
		return ""
	}

	ref, ok := values.UnpackSoltValue(left).(*values.JavaRef)
	if !ok || ref.IsThis {
		return ""
	}
	lt := left.Type()
	if lt == nil {
		return ""
	}
	ltStr := lt.String(funcCtx)
	if strings.Contains(ltStr, "<") || strings.Contains(ltStr, "[") || !funcCtx.IsTypeParam(ltStr) {
		return ""
	}
	if !valueNeedsTypeVarCast(funcCtx, value, ltStr) {
		return ""
	}
	return ltStr
}

// typeVarArrayReassignCast restores the declared generic array view for an erased
// reassignment.
func typeVarArrayReassignCast(funcCtx *class_context.ClassContext, left, value values.JavaValue) string {
	if funcCtx == nil || left == nil || value == nil {
		return ""
	}

	ref, ok := values.UnpackSoltValue(left).(*values.JavaRef)
	if !ok || ref.IsThis {
		return ""
	}
	lt := left.Type()
	if lt == nil {
		return ""
	}
	ltStr := lt.String(funcCtx)
	if !isArrayOfTypeParam(ltStr, funcCtx.TypeParams) {
		// Recover the generic array declaration from the method Signature when the merged JVM slot
		// only supplies the array erasure.
		if ft, ok := funcCtx.FunctionType.(*types.JavaFuncType); ok && ft != nil && ft.ReturnType != nil {
			retStr := ft.ReturnType.String(funcCtx)
			// The enclosing `T[]` return is a legal target only for a slot that the
			// merge widened to Object / Object[]...: a slot already typed as a
			// primitive array or a concrete reference array is not an erasure of T[]
			// (JLS 4.6) and an unchecked T[] cast of it is not convertible.
			if isArrayOfTypeParam(retStr, funcCtx.TypeParams) && isObjectArrayOfRankAtMost(ltStr, strings.Count(retStr, "[]")) {
				ltStr = retStr
			} else {
				return ""
			}
		} else {
			return ""
		}
	}
	if values.IsNullLiteral(values.UnpackSoltValue(value)) {
		return ""
	}
	vt := value.Type()
	if vt == nil {
		return ""
	}
	raw := vt.RawType()
	if raw == nil {
		return ""
	}
	if _, isPrim := raw.(*types.JavaPrimer); isPrim {
		return ""
	}
	// A primitive-element array (double[][] ...) can never be an array of a type
	// variable, however many dimensions it has.
	elemType := vt
	for depth := 0; elemType != nil && elemType.IsArray() && depth < 32; depth++ {
		elemType = elemType.ElementType()
	}
	if elemType != nil {
		if _, isPrim := elemType.RawType().(*types.JavaPrimer); isPrim {
			return ""
		}
	}
	rawStr := raw.String(funcCtx)
	if rawStr == ltStr {
		return ""
	}
	if !strings.HasSuffix(rawStr, "[]") && rawStr != "Object" && rawStr != "java.lang.Object" {
		return ""
	}
	return ltStr
}

// isObjectArrayOfRankAtMost reports whether typeStr is java.lang.Object (rank 0) or
// an array of Object with at most maxRank dimensions.
func isObjectArrayOfRankAtMost(typeStr string, maxRank int) bool {
	rank := 0
	for strings.HasSuffix(typeStr, "[]") {
		typeStr = strings.TrimSuffix(typeStr, "[]")
		rank++
	}
	return (typeStr == "Object" || typeStr == "java.lang.Object") && rank <= maxRank
}

// valueNeedsTypeVarCast reports whether value should be wrapped in an unchecked `(elem)` cast
// (elem is a bare type-variable name). Shared by typeVarLocalReassignCast and the local-array
// path of typeVarArrayElementStoreCast.
func valueNeedsTypeVarCast(funcCtx *class_context.ClassContext, value values.JavaValue, elem string) bool {
	if value == nil || elem == "" {
		return false
	}
	if values.IsNullLiteral(values.UnpackSoltValue(value)) {
		return false
	}
	vt := value.Type()
	if vt == nil {
		return false
	}
	raw := vt.RawType()
	if raw == nil {
		return false
	}
	if _, isPrim := raw.(*types.JavaPrimer); isPrim {
		return false
	}
	return raw.String(funcCtx) != elem
}

// ternaryArmIncompatibleCast restores a reference cast on a conditional arm when the declared
// assignment target requires it.
func ternaryArmIncompatibleCast(funcCtx *class_context.ClassContext, left, value values.JavaValue) string {
	if funcCtx == nil || left == nil || value == nil {
		return ""
	}
	tern, ok := values.UnpackSoltValue(value).(*values.TernaryExpression)
	if !ok || tern == nil || tern.Condition == nil || tern.TrueValue == nil || tern.FalseValue == nil {
		return ""
	}
	lt := left.Type()
	if lt == nil {
		return ""
	}
	if _, isPrim := lt.RawType().(*types.JavaPrimer); isPrim {
		return ""
	}
	ltFQN, ltOK := types.ClassFQNOf(lt)
	if !ltOK || ltFQN == "java.lang.Object" {
		return ""
	}
	trueT := values.TernaryArmRValueType(tern.TrueValue)
	falseT := values.TernaryArmRValueType(tern.FalseValue)
	trueCompat := isReferenceAssignable(funcCtx, trueT, lt)
	falseCompat := isReferenceAssignable(funcCtx, falseT, lt)
	// Both compatible → no cast needed. Both incompatible → genuine clash, leave alone.
	if trueCompat && falseCompat {
		return ""
	}
	if !trueCompat && !falseCompat {
		return ""
	}
	condStr := values.SimplifyConditionValue(tern.Condition).String(funcCtx)
	trueStr := tern.TrueValue.String(funcCtx)
	falseStr := tern.FalseValue.String(funcCtx)
	ltStr := lt.String(funcCtx)
	if !trueCompat {
		trueStr = fmt.Sprintf("(%s)(%s)", ltStr, trueStr)
	} else {
		falseStr = fmt.Sprintf("(%s)(%s)", ltStr, falseStr)
	}
	return fmt.Sprintf("(%s) ? (%s) : (%s)", condStr, trueStr, falseStr)
}

// isReferenceAssignable reports whether `from` is assignable to `to` in the reference-type hierarchy
// (same type or subtype). Used by ternaryArmIncompatibleCast to decide whether a ternary arm needs a
// cast to the declared target type. Falls back to false on nil/unknown types so unknown arms are left
// untouched (conservative).
func isReferenceAssignable(funcCtx *class_context.ClassContext, from, to types.JavaType) bool {
	if from == nil || to == nil {
		return false
	}
	if _, isPrim := from.RawType().(*types.JavaPrimer); isPrim {
		return false
	}
	if _, isPrim := to.RawType().(*types.JavaPrimer); isPrim {
		return false
	}
	// This question is reference erasure assignability. A parameterized arm
	// still has its original class identity; lack of a scalar JavaClass node
	// cannot prove it incompatible and move an erased cast to the other arm.
	fromF, fok := types.RawClassFQN(from)
	toF, tok := types.RawClassFQN(to)
	if !fok || !tok {
		return false
	}
	if fromF == toF {
		return true
	}
	if fromF == "java.lang.Object" {
		// Object is assignable to any reference type only via unchecked cast; treat as NOT assignable.
		return false
	}
	var provider types.SuperTypeProvider
	if funcCtx != nil {
		provider = funcCtx.SiblingSuperTypes
	}
	return types.IsReferenceSubtypeBridged(fromF, toF, provider)
}

type ForStatement struct {
	InitVar       Statement
	Condition     *ConditionStatement
	EndExp        Statement
	SubStatements []Statement
}

// ReplaceVar implements Statement.
func (f *ForStatement) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	f.InitVar.ReplaceVar(oldId, newId)
	f.Condition.ReplaceVar(oldId, newId)
	f.EndExp.ReplaceVar(oldId, newId)
	for _, st := range f.SubStatements {
		st.ReplaceVar(oldId, newId)
	}
}

func NewForStatement(subStatements []Statement) *ForStatement {
	return &ForStatement{
		InitVar:       subStatements[0],
		Condition:     subStatements[1].(*ConditionStatement),
		EndExp:        subStatements[len(subStatements)-2],
		SubStatements: subStatements[2 : len(subStatements)-2],
	}
}
func (f *ForStatement) String(funcCtx *class_context.ClassContext) string {
	init, condition, update := "", "", ""
	if f.InitVar != nil {
		init = f.InitVar.String(funcCtx)
	}
	if f.Condition != nil && f.Condition.Condition != nil {
		condition = f.Condition.Condition.String(funcCtx)
	}
	if f.EndExp != nil {
		update = f.EndExp.String(funcCtx)
	}
	datas := []string{init, condition, update}
	return fmt.Sprintf("for(%s; %s; %s) {\n%s\n}", datas[0], datas[1], datas[2], StatementsString(f.SubStatements, funcCtx))
}

func NewArrayMemberAssignStatement(m *values.JavaArrayMember, value values.JavaValue) *AssignStatement {
	return &AssignStatement{
		ArrayMember: m,
		JavaValue:   value,
	}
}

func NewDeclareStatement(leftVal values.JavaValue) *AssignStatement {
	return &AssignStatement{
		LeftValue: leftVal,
		IsDeclare: true,
	}
}
func NewAssignStatement(leftVal, value values.JavaValue, isFirst bool) *AssignStatement {
	if value == nil || leftVal == nil {
		// Guard against nil values/types in malformed bytecode: rather than panicking
		// (which forces the whole method into a stub), create the assignment as-is.
		// The type merge is skipped when either side has no type.
		return &AssignStatement{
			LeftValue: leftVal,
			JavaValue: value,
			IsFirst:   isFirst,
		}
	}

	shared := false
	if ref, ok := values.UnpackSoltValue(value).(*values.JavaRef); ok && ref != nil {
		_, _, shared = ref.OriginalStackMaterializationWitness(ref.Val)
	}
	// DUP shares the producer's computational value across consumers. A Z
	// store is a consumer-local narrowing view, never a producer type update.
	if !shared && value.Type() != nil && leftVal.Type() != nil {
		value.Type().ResetType(leftVal.Type())
	}
	return &AssignStatement{
		LeftValue: leftVal,
		JavaValue: value,
		IsFirst:   isFirst,
	}
}

// NewAssignStatementPreserveSourceType constructs a field/static assignment
// without mutating value's source type to leftVal's type. Used when a shared
// int-category local is narrowed into a boolean field without poisoning its
// remaining integer consumers.
func NewAssignStatementPreserveSourceType(leftVal, value values.JavaValue, isFirst bool) *AssignStatement {
	return &AssignStatement{
		LeftValue: leftVal,
		JavaValue: value,
		IsFirst:   isFirst,
	}
}

type IfStatement struct {
	Condition values.JavaValue
	IfBody    []Statement
	ElseBody  []Statement
}

func (g *IfStatement) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	g.Condition.ReplaceVar(oldId, newId)
	for _, st := range g.IfBody {
		st.ReplaceVar(oldId, newId)
	}
	for _, st := range g.ElseBody {
		st.ReplaceVar(oldId, newId)
	}
}

func (g *IfStatement) String(funcCtx *class_context.ClassContext) string {
	getBody := func(sts []Statement) string {
		var res []string
		for _, st := range sts {
			res = append(res, st.String(funcCtx))
		}
		return strings.Join(res, "\n")
	}
	condition := g.Condition.String(funcCtx)
	left, right := getBody(g.IfBody), getBody(g.ElseBody)
	condition, left, right = funcCtx.OrderSourceConditionalArms(condition, left, right)
	return fmt.Sprintf("if (%s){\n%s\n}else{\n%s\n}", condition, left, right)
}
func NewIfStatement(condition values.JavaValue, ifBody, elseBody []Statement) *IfStatement {
	return &IfStatement{
		Condition: condition,
		IfBody:    ifBody,
		ElseBody:  elseBody,
	}
}

type GOTOStatement struct {
	ToStatement int
}

// ReplaceVar implements Statement.
func (g *GOTOStatement) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
}

func (g *GOTOStatement) String(funcCtx *class_context.ClassContext) string {
	return fmt.Sprintf("goto: %d", g.ToStatement)
}
func NewGOTOStatement() *GOTOStatement {
	return &GOTOStatement{}
}

type NewStatement struct {
	Class *types.JavaClass
}

// ReplaceVar implements Statement.
func (a *NewStatement) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	a.Class.ReplaceVar(oldId, newId)
}

func (a *NewStatement) String(funcCtx *class_context.ClassContext) string {
	return fmt.Sprintf("new %s()", a.Class.Name)
}

func NewNewStatement(class *types.JavaClass) *NewStatement {
	return &NewStatement{
		Class: class,
	}
}

type ExpressionStatement struct {
	Expression values.JavaValue
}

// ReplaceVar implements Statement.
func (a *ExpressionStatement) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	a.Expression.ReplaceVar(oldId, newId)
}

func (a *ExpressionStatement) String(funcCtx *class_context.ClassContext) string {
	if call, ok := values.UnpackSoltValue(a.Expression).(*values.FunctionCallExpression); ok {
		if source, known := call.ProvedPrivateFieldAccess(funcCtx, true); known {
			return source
		}
		if planned, ok := call.PlanErasedClassResultUse(funcCtx); ok {
			return planned.StatementString(funcCtx)
		}
		if planned, ok := call.PlanErasedDiscardedMethodInput(funcCtx); ok {
			return planned.StatementString(funcCtx)
		}
		return call.StatementString(funcCtx)
	}
	return a.Expression.String(funcCtx)
}

func NewExpressionStatement(v values.JavaValue) *ExpressionStatement {
	return &ExpressionStatement{
		Expression: v,
	}
}

type CaseItem struct {
	IsDefault bool
	IntValue  int
	Body      []Statement
}

func NewCaseItem(v int, body []Statement) *CaseItem {
	return &CaseItem{
		Body:     body,
		IntValue: v,
	}
}

type SwitchStatement struct {
	Label string
	Value values.JavaValue
	Cases []*CaseItem
}

// ReplaceVar implements Statement.
func (a *SwitchStatement) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	a.Value.ReplaceVar(oldId, newId)
	for _, c := range a.Cases {
		for _, st := range c.Body {
			st.ReplaceVar(oldId, newId)
		}
	}
}

// SourceSelection projects selector and all labels atomically. Without a
// complete binding certificate the renderer retains the original integer form.
func (a *SwitchStatement) SourceSelection(ctx *class_context.ClassContext) (string, map[int]string, bool) {
	if ctx == nil || ctx.SourceEnumSwitch == nil {
		return "", nil, false
	}
	keys := []int{}
	for _, c := range a.Cases {
		if !c.IsDefault {
			keys = append(keys, c.IntValue)
		}
	}
	text, mapping, ok := ctx.SourceEnumSwitch(a.Value, keys)
	if !ok || text == "" || len(mapping) != len(keys) {
		return "", nil, false
	}
	seen := map[int]bool{}
	for _, k := range keys {
		if mapping[k] == "" || seen[k] {
			return "", nil, false
		}
		seen[k] = true
	}
	return text, mapping, true
}

func (a *SwitchStatement) String(funcCtx *class_context.ClassContext) string {
	selector, names, projected := a.SourceSelection(funcCtx)
	casesStrs := []string{}
	for _, c := range a.Cases {
		body := SwitchCaseSource(c.Body, StatementsString(c.Body, funcCtx))
		if c.IsDefault {
			casesStrs = append(casesStrs, fmt.Sprintf("default:\n%s", body))
			continue
		}
		label := fmt.Sprintf("%d", c.IntValue)
		if projected {
			label = names[c.IntValue]
		}
		casesStrs = append(casesStrs, fmt.Sprintf("case %s:\n%s", label, body))
	}
	if !projected {
		selector = a.Value.String(funcCtx)
	}
	rendered := fmt.Sprintf("switch(%s) {\n%s\n}", selector, strings.Join(casesStrs, "\n"))
	if a.Label != "" {
		return fmt.Sprintf("%s:\n%s", a.Label, rendered)
	}
	return rendered
}

// SwitchCaseSource braces a case only when Java requires a block: the label is
// empty, or a direct body statement is a local declaration. A declaration is
// not a Statement, so "case 1: boolean flag;" does not parse. Other bodies stay
// unbraced; a block would not change fall-through, but load-bearing repairs
// match the original label text.
func SwitchCaseSource(body []Statement, rendered string) string {
	if strings.TrimSpace(rendered) == "" || caseBodyDeclaresLocal(body) {
		return BraceSwitchCaseBody(rendered)
	}
	return rendered
}

func caseBodyDeclaresLocal(body []Statement) bool {
	for _, st := range body {
		switch s := st.(type) {
		case *AssignStatement:
			if s != nil && (s.IsDeclare || s.IsFirst) {
				return true
			}
		case *CustomStatement:
			if a, ok := s.SourceAssignmentForward(); ok && (a.IsDeclare || a.IsFirst) {
				return true
			}
		}
	}
	return false
}

// BraceSwitchCaseBody wraps a case body in a block. A local declaration is not
// a statement in the Java grammar, so "case 1: boolean flag;" does not parse.
// The braces do not stop fall-through. The class dumper calls this directly.
func BraceSwitchCaseBody(body string) string {
	if strings.TrimSpace(body) == "" {
		return "{}"
	}
	return "{\n" + body + "\n}"
}

func NewSwitchStatement(value values.JavaValue, cases []*CaseItem) *SwitchStatement {
	return &SwitchStatement{
		Value: value,
		Cases: cases,
	}
}

const (
	MiddleSwitch   = "switch"
	MiddleTryStart = "tryStart"
)

type MiddleStatement struct {
	monitorKind             string
	monitorPC, monitorOwner int
	monitorValue            values.JavaValue
	monitorKnown            bool
	Data                    any
	Flag                    string
}

// ReplaceVar implements Statement.
func (a *MiddleStatement) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
}

func (a *MiddleStatement) String(funcCtx *class_context.ClassContext) string {
	return a.Flag
}

func NewMiddleStatement(flag string, d any) *MiddleStatement {
	return &MiddleStatement{
		Flag: flag,
		Data: d,
	}
}

type SynchronizedStatement struct {
	monitorPC    int
	monitorValue values.JavaValue
	monitorKnown bool
	Argument     values.JavaValue
	Body         []Statement
}

// ReplaceVar implements Statement.
func (s *SynchronizedStatement) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	s.Argument.ReplaceVar(oldId, newId)
	for _, st := range s.Body {
		st.ReplaceVar(oldId, newId)
	}
}

func NewSynchronizedStatement(val values.JavaValue, body []Statement) *SynchronizedStatement {
	return &SynchronizedStatement{Argument: val, Body: body}
}

func (s *SynchronizedStatement) String(funcCtx *class_context.ClassContext) string {
	return fmt.Sprintf("synchronized(%s) {\n%s\n}", s.Argument.String(funcCtx), StatementsString(s.Body, funcCtx))
}
