package values

import (
	"fmt"

	"slices"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

type NewExpression struct {
	types.JavaType
	// OriginPC records the bytecode allocation instruction when this value came
	// directly from NEW/NEWARRAY/ANEWARRAY/MULTIANEWARRAY. It lets expression
	// motion preserve the allocation-before-arguments order in constructor calls.
	OriginPC    int
	HasOriginPC bool
	// EvaluationEndPC records the last bytecode instruction required to finish an
	// inline array initializer. It is populated only after the sequential stores
	// have been proven and folded by RewriteNewArrayList.
	EvaluationEndPC    int
	HasEvaluationEndPC bool
	Length             []JavaValue
	ArgumentsGetter    func() string
	Initializer        []JavaValue
	// ConstructorCall keeps a traversable reference to the invokespecial operands used by
	// ArgumentsGetter. Variable replacement can then reach constructor arguments rendered by the
	// closure.
	ConstructorCall *FunctionCallExpression
}

// ReplaceVar implements JavaValue.
func (n *NewExpression) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	visits := 0
	n.replaceVarBudget(oldId, newId, &visits)
}

func (n *NewExpression) replaceVarBudget(oldId *utils.VariableId, newId *utils.VariableId, visits *int) {
	for _, length := range n.Length {
		replaceVarChild(length, oldId, newId, visits)
	}
	for _, initializer := range n.Initializer {
		replaceVarChild(initializer, oldId, newId, visits)
	}
	if n.ConstructorCall != nil {
		for _, arg := range n.ConstructorCall.Arguments {
			replaceVarChild(arg, oldId, newId, visits)
		}
	}
}

func NewNewArrayExpression(typ types.JavaType, length ...JavaValue) *NewExpression {
	return &NewExpression{
		JavaType: typ,
		Length:   length,
	}
}

// The folded initializer replaces a JVM array store. CASTORE, BASTORE and
// SASTORE narrow an int-category operand; Java array initializers require the
// corresponding explicit conversion for non-constant int expressions. Apply
// it at the store position, once, without changing the operand's shared type.
func coerceInitializerLiteral(v JavaValue, elemType types.JavaType, funcCtx *class_context.ClassContext) string {
	if elemType == nil {
		return v.String(funcCtx)
	}
	target, ok := elemType.RawType().(*types.JavaPrimer)
	if !ok {
		return v.String(funcCtx)
	}
	if target.Name == types.JavaBoolean {
		if lit, ok := UnpackSoltValue(v).(*JavaLiteral); ok {
			if n, ok := lit.Data.(int); ok {
				if n&1 == 0 {
					return "false"
				}
				return "true"
			}
		}
	}
	if target.Name == types.JavaByte || target.Name == types.JavaChar || target.Name == types.JavaShort {
		if v.Type() != nil {
			if actual, ok := v.Type().RawType().(*types.JavaPrimer); ok && actual.Name == types.JavaInteger {
				return fmt.Sprintf("((%s)(%s))", elemType.String(funcCtx), v.String(funcCtx))
			}
		}
	}
	return v.String(funcCtx)
}

func NewNewExpression(typ types.JavaType) *NewExpression {
	return &NewExpression{
		JavaType: typ,
	}
}
func (n *NewExpression) Type() types.JavaType {
	// NEW/ANEWARRAY fix the allocated class and array rank in the bytecode.
	// A merge may widen the receiving local to Object, but it cannot change
	// the constructor being called. Keep inference wrappers independent of
	// the allocation's intrinsic type, just as for invocation descriptors.
	if n.JavaType == nil {
		return nil
	}
	return n.JavaType.Copy()
}

func (n *NewExpression) String(funcCtx *class_context.ClassContext) string {
	if n == nil || n.IsArray() || funcCtx == nil || funcCtx.SourceAllocationRender == nil {
		return n.sourceString(funcCtx)
	}
	observe := funcCtx.SourceAllocationRender
	observe(class_context.AllocationRenderView{Value: n})
	source := n.sourceString(funcCtx)
	prefix, suffix := observe(class_context.AllocationRenderView{Value: n, End: true, Source: source})
	return prefix + source + suffix
}

func (n *NewExpression) sourceString(funcCtx *class_context.ClassContext) string {
	if n != nil && !n.IsArray() && n.ConstructorCall != nil && funcCtx != nil && funcCtx.SourceMethodLocalCandidate != nil && funcCtx.SourceMethodLocalAllocation != nil && funcCtx.SourceMethodLocalCandidate(n.ConstructorCall.ClassName) && n.HasOriginPC && n.ConstructorCall.HasOriginPC && n.ConstructorCall.Object == n && n.ConstructorCall.Kind == InvokeSpecial && n.ConstructorCall.IsSpecialInvoke && n.ConstructorCall.FunctionName == "<init>" {
		call := n.ConstructorCall
		if owner, known := types.RawClassFQN(n.Type()); !known || strings.ReplaceAll(owner, ".", "/") != strings.ReplaceAll(call.ClassName, ".", "/") {
			return ""
		}
		args := make([]class_context.SourceCaptureOperand, len(call.Arguments))
		for i, arg := range call.Arguments {
			if arg == nil {
				return ""
			}
			args[i] = class_context.SourceCaptureOperand{Value: arg, Text: arg.String(funcCtx)}
		}
		if source, known := funcCtx.SourceMethodLocalAllocation(call.ClassName, call.Descriptor, n.OriginPC, call.OriginPC, args); known {
			return source
		}
	}

	if n != nil && !n.IsArray() && n.ConstructorCall != nil && funcCtx != nil && funcCtx.SourceAnonymousAllocation != nil && funcCtx.SourceAnonymousCandidate != nil && funcCtx.SourceAnonymousCandidate(n.ConstructorCall.ClassName) && n.HasOriginPC && n.ConstructorCall.HasOriginPC {
		call := n.ConstructorCall
		args := make([]class_context.SourceCaptureOperand, len(call.Arguments))
		for i, arg := range call.Arguments {
			args[i].Value = arg
			args[i].Text = arg.String(funcCtx)
			if ref, ok := UnpackSoltValue(arg).(*JavaRef); ok && ref != nil && ref.Id != nil && ref.CustomValue == nil && ref.StackVar == nil {
				args[i].Receiver = ref.IsThis
				args[i].Local = !ref.IsThis && funcCtx.SourceCaptureStable != nil && funcCtx.SourceCaptureStable(call.OriginPC, ref.Id)
			}
		}
		if source, known := funcCtx.SourceAnonymousAllocation(call.ClassName, call.Descriptor, n.OriginPC, call.OriginPC, args); known {
			return source
		}
	}

	if n != nil && !n.IsArray() && n.ConstructorCall != nil && funcCtx != nil && funcCtx.SourceMemberAllocation != nil && funcCtx.SourceMemberCandidate != nil && funcCtx.SourceMemberCandidate(n.ConstructorCall.ClassName) && (funcCtx.SourceMemberDescriptorCandidate == nil || funcCtx.SourceMemberDescriptorCandidate(n.ConstructorCall.ClassName, n.ConstructorCall.Descriptor)) && n.HasOriginPC && n.ConstructorCall.HasOriginPC {
		call := n.ConstructorCall
		args := make([]class_context.SourceCaptureOperand, len(call.Arguments))
		for i, a := range call.Arguments {
			args[i].Value = a
			if i != 0 || funcCtx.SourceMemberImplicitEnclosing == nil || !funcCtx.SourceMemberImplicitEnclosing(call.ClassName, call.Descriptor, n.OriginPC, call.OriginPC, a) {
				args[i].Text = a.String(funcCtx)
			}
			if ref, ok := UnpackSoltValue(a).(*JavaRef); ok && ref != nil && ref.Id != nil && ref.CustomValue == nil && ref.StackVar == nil {
				args[i].Receiver = ref.IsThis
				args[i].Local = !ref.IsThis
			}
		}
		if source, known := funcCtx.SourceMemberAllocation(call.ClassName, call.Descriptor, n.OriginPC, call.OriginPC, args); known {
			return source
		}
	}

	if n.IsArray() {
		base := n.JavaType
		for base.IsArray() {
			base = base.ElementType()
		}
		s := fmt.Sprintf("new %s", base.String(funcCtx))
		// An explicit initializer (new T[]{...}) is incompatible with a sized dimension
		// (new T[3]{...} is a javac error); the literal supplies the length, so drop the
		// first numeric dimension and emit empty brackets per array dimension instead.
		if len(n.Initializer) != 0 {
			for i := 0; i < n.JavaType.ArrayDim(); i++ {
				s += "[]"
			}
			vsStr := []string{}
			for _, v := range n.Initializer {
				// Restore the immediate element store, not the innermost
				// leaf type of a multidimensional array.
				vsStr = append(vsStr, coerceInitializerLiteral(v, n.JavaType.ElementType(), funcCtx))
			}
			s += fmt.Sprintf("{%s}", strings.Join(vsStr, ","))
			return s
		}
		for _, l := range n.Length {
			s += fmt.Sprintf("[%v]", l.(JavaValue).String(funcCtx))
		}
		for i := len(n.Length); i < n.JavaType.ArrayDim(); i++ {
			s += "[]"
		}
		return s
	}
	var args string
	// A retained invocation is the structural constructor operand list. Render
	// it in this consumer's context: the legacy getter may close over an older
	// source scope, whose ownership callbacks are not valid for this query.
	if n.ConstructorCall != nil {
		args = n.ConstructorCall.ArgumentString(funcCtx)
	} else if n.ArgumentsGetter != nil {
		args = n.ArgumentsGetter()
	}
	name := n.JavaType.String(funcCtx)
	diamond := ""
	if !strings.Contains(name, "<") {
		diamond = n.genericCtorDiamond(funcCtx)
		name += diamond
	}
	source := fmt.Sprintf("new %s(%s)", name, args)
	if n.ConstructorCall != nil && funcCtx != nil && funcCtx.SourceConstructedInvocation != nil {
		_, parameterized := types.AsParameterizedType(n.JavaType)
		funcCtx.SourceConstructedInvocation(class_context.ConstructedInvocationView{Allocation: n, Invocation: n.ConstructorCall, Context: funcCtx, Owner: n.ConstructorCall.ClassName, PhysicalDescriptor: n.ConstructorCall.Descriptor, NewPC: n.OriginPC, InitPC: n.ConstructorCall.OriginPC, Parameterized: parameterized || diamond != ""})
	}
	return source
}

// SourceConstructorDiamond restores a parameterized SAM target for a lambda or
// method-reference argument to a known generic constructor. Ordinary allocations
// retain their bytecode erasure; a class Signature alone does not prove the
// allocation was parameterized. Native lexical projections share this rule.
func (n *NewExpression) SourceConstructorDiamond(ctx *class_context.ClassContext) string {
	return n.genericCtorDiamond(ctx)
}

func (n *NewExpression) genericCtorDiamond(funcCtx *class_context.ClassContext) string {
	if n == nil || n.JavaType == nil || funcCtx == nil || funcCtx.SiblingClassSig == nil || n.ConstructorCall == nil {
		return ""
	}
	jc, ok := n.JavaType.RawType().(*types.JavaClass)
	if !ok || jc == nil {
		return ""
	}
	hasLambdaArg := false
	for _, a := range n.ConstructorCall.Arguments {
		if cv, ok := UnpackSoltValue(a).(*CustomValue); ok && cv.Flag == "lambda" {
			hasLambdaArg = true
			break
		}
	}
	if !hasLambdaArg {
		return ""
	}
	classSig, _, ok := funcCtx.SiblingClassSig(strings.ReplaceAll(jc.Name, ".", "/"))
	if !ok || len(types.ClassFormalTypeParamNames(classSig)) == 0 {
		return ""
	}
	return "<>"
}

type JavaExpression struct {
	originalIntegerTrap *originalIntegerTrap
	Values              []JavaValue
	Op                  string
	Typ                 types.JavaType
}

// ReplaceVar implements JavaValue.
func (j *JavaExpression) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	visits := 0
	j.replaceVarBudget(oldId, newId, &visits)
}

func (j *JavaExpression) replaceVarBudget(oldId *utils.VariableId, newId *utils.VariableId, visits *int) {
	for _, value := range j.Values {
		replaceVarChild(value, oldId, newId, visits)
	}
}

func (j *JavaExpression) Type() types.JavaType {
	// A non-short-circuit boolean connective (& | ^) of two boolean operands is boolean-typed even
	// when its operands reach it as int-shaped `cond ? 1 : 0` ternaries (built by a later CFG pass,
	// after NewBinaryExpression already fixed j.Typ to int). Reporting boolean here lets a boolean
	// context (return/assign/condition) accept it; see String() for the matching rendering.
	if _, _, ok := j.boolConnectiveConds(); ok {
		return types.NewJavaPrimer(types.JavaBoolean)
	}
	if j.Typ != nil {
		switch j.Op {
		case ADD, SUB, MUL, DIV, REM, AND, OR, XOR, SHL, SHR, USHR:
			return j.Typ.Copy()
		}
	}
	return j.Typ
}

// boolConnectiveConds reports whether this expression is `a & b`, `a | b` or `a ^ b` where BOTH
// operands are boolean (either already boolean-typed, or the int `cond ? 1 : 0` shape javac emits
// for a comparison feeding an integer bitwise op). It returns the two underlying boolean conditions.
// This recovers the original `cond1 & cond2` boolean connective instead of the int-typed
// `(c1?1:0) & (c2?1:0)`, which fails to compile where a boolean is required.
func (j *JavaExpression) boolConnectiveConds() (JavaValue, JavaValue, bool) {
	if len(j.Values) != 2 || (j.Op != AND && j.Op != OR && j.Op != XOR) {
		return nil, nil, false
	}
	c1, ok1 := boolOperandCondition(j.Values[0])
	c2, ok2 := boolOperandCondition(j.Values[1])
	// The local web solver can prove an accumulator boolean after this
	// expression was built. View only its opposite 0/1 constant as boolean;
	// keep numeric-only operations and the shared literal unchanged.
	if ok1 && !ok2 {
		c2, ok2 = booleanWordConstant(UnpackSoltValue(j.Values[1]))
	}
	if ok2 && !ok1 {
		c1, ok1 = booleanWordConstant(UnpackSoltValue(j.Values[0]))
	}
	if !ok1 || !ok2 {
		return nil, nil, false
	}
	return c1, c2, true
}

// Construction may see a merge slot seeded with just one predecessor's 0/1
// word. Only a direct literal is final here; capturing a forwarded seed would
// discard the later predicate/word installed by phi reconstruction. Rendering
// can inspect the resolved forwarding cell without replacing the stored operand.
func booleanWordConstant(v JavaValue) (JavaValue, bool) {
	lit, ok := v.(*JavaLiteral)
	if !ok {
		return v, false
	}
	word, ok := lit.Data.(int)
	if !ok || (word != 0 && word != 1) {
		return v, false
	}
	return NewJavaLiteral(word, types.NewJavaPrimer(types.JavaBoolean)), true
}

// boolOperandCondition returns the boolean condition underlying a `cond ? 1 : 0` ternary, or the
// value itself when it is already boolean-typed (a comparison or a nested boolean connective).
func boolOperandCondition(v JavaValue) (JavaValue, bool) {
	u := UnpackSoltValue(v)
	if operand, ok := BooleanStackWordOperand(u); ok {
		return boolOperandCondition(operand)
	}
	if cond, ok := BoolTernaryCondition(u); ok {
		return cond, true
	}
	if isBooleanTyped(u) {
		return u, true
	}
	return nil, false
}

// incrementOperandText drops one redundant outer parenthesis layer from an
// increment/decrement operand. Java permits `++(x)` and `(x)++`, but some
// downstream Java frontends only accept the plain lvalue spelling, and an
// lvalue never needs parentheses. The rewrite is limited to a conservative
// identifier / member / index chain so no expression precedence can change;
// anything else keeps its original text.
func incrementOperandText(text string) string {
	if len(text) < 3 || text[0] != '(' || text[len(text)-1] != ')' {
		return text
	}
	inner := text[1 : len(text)-1]
	if !isIncrementTarget(inner) {
		return text
	}
	return inner
}

func isIncrementTarget(text string) bool {
	i := 0
	if i >= len(text) || !isJavaIdentStart(text[i]) {
		return false
	}
	for i < len(text) && isJavaIdentPart(text[i]) {
		i++
	}
	for i < len(text) {
		switch text[i] {
		case '.':
			i++
			if i >= len(text) || !isJavaIdentStart(text[i]) {
				return false
			}
			for i < len(text) && isJavaIdentPart(text[i]) {
				i++
			}
		case '[':
			depth := 0
			for i < len(text) {
				switch text[i] {
				case '[':
					depth++
				case ']':
					depth--
					if depth == 0 {
						i++
						goto nextSegment
					}
				}
				i++
			}
			return false
		default:
			return false
		}
	nextSegment:
	}
	return true
}

func isJavaIdentStart(c byte) bool {
	return c == '_' || c == '$' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

func isJavaIdentPart(c byte) bool {
	return isJavaIdentStart(c) || c >= '0' && c <= '9'
}

func (j *JavaExpression) String(funcCtx *class_context.ClassContext) string {
	guard := renderGuarded(funcCtx)
	type renderTaskKind uint8
	const (
		taskLiteral renderTaskKind = iota
		taskValue
		taskLeave
	)
	type renderTask struct {
		kind renderTaskKind
		text string
		val  JavaValue
	}

	var sb strings.Builder
	stack := make([]renderTask, 0, 16)
	stack = append(stack, renderTask{kind: taskValue, val: j})

	unwindGuards := func() {
		if !guard {
			return
		}
		for i := len(stack) - 1; i >= 0; i-- {
			if stack[i].kind == taskLeave {
				endValueRender(funcCtx)
			}
		}
	}

	for len(stack) > 0 {
		t := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		switch t.kind {
		case taskLiteral:
			sb.WriteString(t.text)
			if guard {
				n := int64(sb.Len())
				if err := funcCtx.CheckAlloc(n); err != nil {
					unwindGuards()
					return ""
				}
				if err := funcCtx.PreflightOutput(n); err != nil {
					unwindGuards()
					return ""
				}
			}
		case taskLeave:
			if guard {
				endValueRender(funcCtx)
				if renderRejected(funcCtx) {
					unwindGuards()
					return ""
				}
			}
		case taskValue:
			expr, isExpr := t.val.(*JavaExpression)
			if !isExpr || expr == nil {
				if t.val != nil {
					piece := t.val.String(funcCtx)
					if guard && renderRejected(funcCtx) {
						unwindGuards()
						return ""
					}
					sb.WriteString(piece)
					if guard {
						n := int64(sb.Len())
						if err := funcCtx.CheckAlloc(n); err != nil {
							unwindGuards()
							return ""
						}
						if err := funcCtx.PreflightOutput(n); err != nil {
							unwindGuards()
							return ""
						}
					}
				}
				continue
			}
			if guard {
				if err := beginValueRender(funcCtx); err != nil {
					unwindGuards()
					return ""
				}
				stack = append(stack, renderTask{kind: taskLeave})
			}
			if c1, c2, ok := expr.boolConnectiveConds(); ok {
				stack = append(stack,
					renderTask{kind: taskLiteral, text: ")"},
					renderTask{kind: taskValue, val: SimplifyConditionValue(c2)},
					renderTask{kind: taskLiteral, text: ") " + expr.Op + " ("},
					renderTask{kind: taskValue, val: SimplifyConditionValue(c1)},
					renderTask{kind: taskLiteral, text: "("},
				)
				continue
			}

			// Prepare operands (wrapping canonical boolean words for numeric ops).
			nVals := len(expr.Values)
			numeric := expr.consumesNumericWords(funcCtx)
			valAt := func(idx int) JavaValue {
				v := expr.Values[idx]
				if numeric {
					if _, ok := boolOperandCondition(v); ok {
						v = booleanStackWord(v)
					} else if funcCtx != nil && funcCtx.RetainUnprovedSource {
						if target := renderedFoldedRefValue(v); target != nil {
							if _, ok := boolOperandCondition(target); ok {
								v = booleanStackWord(target)
							}
						}
					}
				}
				return v
			}

			if nVals == 1 {
				v0 := valAt(0)
				if expr.Op == INC || expr.Op == DEC {
					piece := v0.String(funcCtx)
					if guard && renderRejected(funcCtx) {
						unwindGuards()
						return ""
					}
					if expr.Op == INC {
						sb.WriteString("++")
					} else {
						sb.WriteString("--")
					}
					sb.WriteString(incrementOperandText(piece))
					continue
				}
				stack = append(stack,
					renderTask{kind: taskLiteral, text: ")"},
					renderTask{kind: taskValue, val: v0},
					renderTask{kind: taskLiteral, text: expr.Op + "("},
				)
				continue
			}

			if nVals < 2 {
				continue
			}
			v0, v1 := valAt(0), valAt(1)
			switch expr.Op {
			case INC:
				piece := v0.String(funcCtx)
				if guard && renderRejected(funcCtx) {
					unwindGuards()
					return ""
				}
				sb.WriteString(incrementOperandText(piece))
				sb.WriteString("++")
			case DEC:
				piece := v0.String(funcCtx)
				if guard && renderRejected(funcCtx) {
					unwindGuards()
					return ""
				}
				sb.WriteString(incrementOperandText(piece))
				sb.WriteString("--")
			case ADD:
				stack = append(stack,
					renderTask{kind: taskLiteral, text: ")"},
					renderTask{kind: taskValue, val: v1},
					renderTask{kind: taskLiteral, text: ") + ("},
					renderTask{kind: taskValue, val: v0},
					renderTask{kind: taskLiteral, text: "("},
				)
			case GT, SUB:
				stack = append(stack,
					renderTask{kind: taskLiteral, text: ")"},
					renderTask{kind: taskValue, val: v1},
					renderTask{kind: taskLiteral, text: ") " + expr.Op + " ("},
					renderTask{kind: taskValue, val: v0},
					renderTask{kind: taskLiteral, text: "("},
				)
			default:
				if expr.Op == EQ || expr.Op == NEQ {
					if collapsed, ok := boolVsIntTernaryCollapse(expr.Values[0], expr.Values[1], expr.Op, funcCtx); ok {
						if guard && renderRejected(funcCtx) {
							unwindGuards()
							return ""
						}
						sb.WriteString(collapsed)
						continue
					}
					if collapsed, ok := boolVsIntOperandCollapse(expr.Values[0], expr.Values[1], expr.Op, funcCtx); ok {
						if guard && renderRejected(funcCtx) {
							unwindGuards()
							return ""
						}
						sb.WriteString(collapsed)
						continue
					}
					var leftPrefix, leftSuffix, rightPrefix, rightSuffix string
					if raw, idx := expr.incomparableGenericFieldVsCallCast(funcCtx); raw != "" {
						if idx == 0 {
							leftPrefix = "(" + raw + ")(" + leftPrefix
							leftSuffix += ")"
						} else if idx == 1 {
							rightPrefix = "(" + raw + ")(" + rightPrefix
							rightSuffix += ")"
						}
					}
					if raw, idx := expr.incomparableClassCmpRawCast(funcCtx); raw != "" {
						if idx == 0 {
							leftPrefix = "(" + raw + ")(" + leftPrefix
							leftSuffix += ")"
						} else if idx == 1 {
							rightPrefix = "(" + raw + ")(" + rightPrefix
							rightSuffix += ")"
						}
					}
					if leftPrefix != "" || rightPrefix != "" {
						stack = append(stack,
							renderTask{kind: taskLiteral, text: rightSuffix + ")"},
							renderTask{kind: taskValue, val: v1},
							renderTask{kind: taskLiteral, text: leftSuffix + ") " + expr.Op + " (" + rightPrefix},
							renderTask{kind: taskValue, val: v0},
							renderTask{kind: taskLiteral, text: "(" + leftPrefix},
						)
						continue
					}
				}
				stack = append(stack,
					renderTask{kind: taskLiteral, text: ")"},
					renderTask{kind: taskValue, val: v1},
					renderTask{kind: taskLiteral, text: ") " + expr.Op + " ("},
					renderTask{kind: taskValue, val: v0},
					renderTask{kind: taskLiteral, text: "("},
				)
			}
		}
	}
	return finishExpressionRender(funcCtx, guard, sb.String())
}

// renderedFoldedRefValue follows a JavaRef's active StackVar/CustomValue
// forwarding chain so numeric operators observe the actual expression type that
// JavaRef.String will emit (for example, a boolean field folded into an int-typed
// JVM local slot reused across `getfield Z; iconst_1; ixor; ireturn`).
func renderedFoldedRefValue(v JavaValue) JavaValue {
	cur := UnpackSoltValue(v)
	var target JavaValue
	for depth := 0; depth < 8; depth++ {
		ref, ok := cur.(*JavaRef)
		if !ok || ref == nil || ref.IsThis {
			break
		}
		if ref.CustomValue != nil {
			cur = UnpackSoltValue(ref.CustomValue)
			target = cur
			continue
		}
		if ref.StackVar != nil {
			cur = UnpackSoltValue(ref.StackVar)
			target = cur
			continue
		}
		break
	}
	return target
}

func (j *JavaExpression) consumesNumericWords(ctx *class_context.ClassContext) bool {
	switch j.Op {
	case ADD, SUB, MUL, DIV, REM, AND, OR, XOR, SHL, SHR, USHR, LT, LTE, GT, GTE:
		return true
	case EQ, NEQ:
		if len(j.Values) != 2 {
			return false
		}
		if (isBooleanTyped(j.Values[0]) && isIntTyped(j.Values[1])) || (isIntTyped(j.Values[0]) && isBooleanTyped(j.Values[1])) {
			return true
		}
		if ctx != nil && ctx.RetainUnprovedSource {
			b0 := isBooleanTyped(j.Values[0]) || isBooleanTyped(renderedFoldedRefValue(j.Values[0]))
			b1 := isBooleanTyped(j.Values[1]) || isBooleanTyped(renderedFoldedRefValue(j.Values[1]))
			return (b0 && isIntTyped(j.Values[1])) || (isIntTyped(j.Values[0]) && b1)
		}
	}
	return false
}

// boolVsIntTernaryCollapse handles a `==`/`!=` comparison where one operand is boolean-typed and the
// other is a boolean-materialization ternary `cond ? 1 : 0` (or the inverse `cond ? 0 : 1`). javac
// emits that ternary when a boolean sub-expression is forced into an int comparison, and the resulting
// `(boolVar) != ((cond) ? (1) : (0))` is rejected as "incomparable types: boolean and int". The ternary
// is precisely the int encoding of the boolean `cond` (resp. `!cond`), so the comparison equals
// `boolVar <op> cond` (resp. `boolVar <op> !cond`). On a match it returns the collapsed, compilable
// rendering.=1.
func boolVsIntTernaryCollapse(a, b JavaValue, op string, funcCtx *class_context.ClassContext) (string, bool) {

	tryOrder := func(boolCand, ternCand JavaValue, booleanFirst bool) (string, bool) {
		if !isBooleanTyped(boolCand) {
			return "", false
		}
		cond, ok := boolMaterializationCondition(ternCand, funcCtx)
		if !ok {
			return "", false
		}
		if booleanFirst {
			return fmt.Sprintf("(%s) %s (%s)", boolCand.String(funcCtx), op, cond.String(funcCtx)), true
		}
		return fmt.Sprintf("(%s) %s (%s)", cond.String(funcCtx), op, boolCand.String(funcCtx)), true
	}
	if s, ok := tryOrder(a, b, true); ok {
		return s, true
	}
	if s, ok := tryOrder(b, a, false); ok {
		return s, true
	}
	return "", false
}

// boolVsIntOperandCollapse handles `==`/`!=` between a boolean-typed operand and an int-typed
// operand. An arbitrary int is not a proved 0/1 materialization. Lift the Z
// operand to its computational word, preserving equality with 2/-1 as false.
// .
func boolVsIntOperandCollapse(a, b JavaValue, op string, funcCtx *class_context.ClassContext) (string, bool) {

	try := func(boolCand, intCand JavaValue, booleanFirst bool) (string, bool) {
		if !isBooleanTyped(boolCand) || !isIntTyped(intCand) {
			return "", false
		}
		// A `cond ? 1 : 0` int ternary is boolVsIntTernaryCollapse's domain; wrapping
		// it as `(tern != 0)` would steal that kill-switch's OFF path.
		if _, isTern := UnpackSoltValue(intCand).(*TernaryExpression); isTern {
			return "", false
		}
		if booleanFirst {
			return fmt.Sprintf("(%s) %s (%s)", booleanStackWord(boolCand).String(funcCtx), op, intCand.String(funcCtx)), true
		}
		return fmt.Sprintf("(%s) %s (%s)", intCand.String(funcCtx), op, booleanStackWord(boolCand).String(funcCtx)), true
	}
	if s, ok := try(a, b, true); ok {
		return s, true
	}
	if s, ok := try(b, a, false); ok {
		return s, true
	}
	return "", false
}

func isIntTyped(v JavaValue) bool {
	if v == nil {
		return false
	}
	uv := UnpackSoltValue(v)
	if uv == nil {
		return false
	}
	t := uv.Type()
	if t == nil {
		return false
	}
	prim, ok := t.RawType().(*types.JavaPrimer)
	return ok && prim.Name == types.JavaInteger
}

// boolMaterializationCondition returns the underlying boolean condition of a boolean-materialization
// ternary, else (nil,false). The simple shapes are `cond ? 1 : 0` (=> cond) and `cond ? 0 : 1`
// (=> !cond); the nested short-circuit shapes (`cond1 ? (cond2 ? 1 : 0) : 0` == `cond1 && cond2`, etc.)
// are handled generically by boolReduce, which folds a literal-0/1-leaf ternary tree back into the
// original &&/|| boolean connective. Only ternaries that reduce to a genuinely boolean-typed value
// qualify (a value ternary over non-0/1 arms does not reduce and is rejected).
func boolMaterializationCondition(v JavaValue, funcCtx *class_context.ClassContext) (JavaValue, bool) {
	t, ok := UnpackSoltValue(v).(*TernaryExpression)
	if !ok || t == nil || t.Condition == nil || t.TrueValue == nil || t.FalseValue == nil {
		return nil, false
	}
	// The materialization leaves are int literals 0/1 (the JVM has no boolean stack category), so
	// boolReduce -- which only folds boolean-typed leaves -- leaves them untouched. coerceBooleanArgument
	// retypes each 0/1 literal leaf to boolean (recursing into nested ternary arms) without touching the
	// conditions, after which boolReduce collapses the tree into the original &&/||/! connective. A
	// genuine value ternary (non-0/1 arms) is not coerced and does not reduce, so it is rejected.
	reduced := boolReduce(coerceBooleanArgument(t), funcCtx)
	if isBooleanTyped(reduced) {
		return reduced, true
	}
	return nil, false
}

// incomparableGenericFieldVsCallCast restores comparability when invariant type arguments make
// a same-erasure field and call result incomparable under JLS 15.21.3.
func (j *JavaExpression) incomparableGenericFieldVsCallCast(funcCtx *class_context.ClassContext) (string, int) {

	if funcCtx == nil || len(j.Values) != 2 {
		return "", -1
	}
	a := UnpackSoltValue(j.Values[0])
	b := UnpackSoltValue(j.Values[1])
	if raw := genericFieldVsCallRaw(funcCtx, a, b); raw != "" {
		return raw, 1
	}
	if raw := genericFieldVsCallRaw(funcCtx, b, a); raw != "" {
		return raw, 0
	}
	return "", -1
}

// incomparableClassCmpRawCast restores reference comparability between distinct
// parameterizations of Class.
func (j *JavaExpression) incomparableClassCmpRawCast(funcCtx *class_context.ClassContext) (string, int) {
	if funcCtx == nil || len(j.Values) != 2 {
		return "", -1
	}
	classy := func(v JavaValue) (isClass bool, isLit bool, rendered string) {
		if v == nil {
			return false, false, ""
		}
		if _, ok := UnpackSoltValue(v).(*JavaClassValue); ok {
			return true, true, ""
		}
		if v.Type() == nil {
			return false, false, ""
		}
		s := v.Type().String(funcCtx)
		er := erasureNameOf(s)
		if er == "Class" || strings.HasSuffix(er, ".Class") {
			return true, false, s
		}
		return false, false, s
	}
	aClass, aLit, aStr := classy(j.Values[0])
	bClass, bLit, bStr := classy(j.Values[1])
	if !aClass || !bClass {
		return "", -1
	}
	if aLit && bLit {
		return "", -1
	}
	// Class<?> / Class<? extends X> is a supertype of every Class<Concrete>, so
	// `Class<?> c; c == Foo.class` is comparable. Skip wildcards.
	if strings.Contains(aStr, "?") || strings.Contains(bStr, "?") {
		return "", -1
	}
	// Same parameterization (both Class<T> or both Class<Number>) is comparable.
	if !aLit && !bLit && aStr == bStr {
		return "", -1
	}
	if aLit {
		return "Class", 1
	}
	if bLit {
		return "Class", 0
	}
	if strings.Contains(aStr, "<") && strings.Contains(bStr, "<") && aStr != bStr {
		return "Class", 0
	}
	return "", -1
}

// genericFieldVsCallRaw returns the shared raw erasure name when fieldCand is a same-class field with a
// `X<typevar>` declared generic signature and callCand is a method call of that same raw erasure X, else
// "". See incomparableGenericFieldVsCallCast.
func genericFieldVsCallRaw(funcCtx *class_context.ClassContext, fieldCand, callCand JavaValue) string {
	call, ok := callCand.(*FunctionCallExpression)
	if !ok {
		return ""
	}
	var fieldName string
	switch lv := fieldCand.(type) {
	case *RefMember:
		ref, ok := UnpackSoltValue(lv.Object).(*JavaRef)
		if !ok || !ref.IsThis {
			return ""
		}
		fieldName = class_context.SafeIdentifier(lv.Member)
	case *JavaClassMember:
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
	// Field must be a parameterization carrying an IN-SCOPE type variable (`X<C>` / `Map<K, V>`); a
	// fully-concrete `X<String>` or wildcard `X<?>` is not the free-inference mismatch this repairs.
	if !hasTopLevelTypeParamArg(funcCtx, fieldTypeStr) {
		return ""
	}
	fieldRaw := erasureNameLocal(fieldTypeStr)
	// The call operand's static type must share that raw erasure (same class, comparable at all).
	callRaw := ""
	if ct := call.Type(); ct != nil {
		callRaw = erasureNameLocal(ct.String(funcCtx))
	}
	if callRaw == "" || callRaw != fieldRaw {
		return ""
	}
	return fieldRaw
}

// hasTopLevelTypeParamArg reports whether the outermost type-argument list of a rendered generic type
// string (e.g. "Box<C>", "Map<K, V>", "Entry<List<K>, V>") contains at least one bare argument that is
// an in-scope type variable. Nested arguments are split at depth 0 only.
func hasTopLevelTypeParamArg(funcCtx *class_context.ClassContext, s string) bool {
	open := strings.IndexByte(s, '<')
	if open < 0 || !strings.HasSuffix(s, ">") {
		return false
	}
	inner := s[open+1 : len(s)-1]
	depth := 0
	start := 0
	for i := 0; i < len(inner); i++ {
		switch inner[i] {
		case '<':
			depth++
		case '>':
			depth--
		case ',':
			if depth == 0 {
				if funcCtx.IsTypeParam(strings.TrimSpace(inner[start:i])) {
					return true
				}
				start = i + 1
			}
		}
	}
	return funcCtx.IsTypeParam(strings.TrimSpace(inner[start:]))
}

// erasureNameLocal strips a rendered generic type string to its raw name ("Box<C>" -> "Box"). It is the
// values-package twin of the statements-package erasureName helper.
func erasureNameLocal(s string) string {
	if i := strings.IndexByte(s, '<'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// UnaryMinusOperand renders v as the operand of a leading unary minus, wrapping it in parentheses
// whenever the bare "-"+v form would re-associate or merge tokens. The JVM emits `... ; ineg` for a
// negated sub-expression, so an arithmetic `-(a + b)` arrives as Neg(Add(a,b)); rendering it as
// "-" + "(a) + (b)" silently re-parses as "(-a) + b" (wrong value). It also guards "-" + "-x" /
// "-" + "+x" from fusing into the predecrement/increment tokens "--"/"-+". Simple operands
// (refs, literals, fields, calls, array loads) are left unparenthesised to keep output readable.
func UnaryMinusOperand(v JavaValue, funcCtx *class_context.ClassContext) string {
	s := v.String(funcCtx)
	needParen := false
	switch uv := UnpackSoltValue(v).(type) {
	case *JavaExpression:
		// A binary expression (two operands) binds looser than unary minus and must be wrapped.
		if len(uv.Values) >= 2 {
			needParen = true
		}
	case *TernaryExpression:
		needParen = true
	}
	if !needParen && (strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+")) {
		needParen = true
	}
	if needParen {
		return "(" + s + ")"
	}
	return s
}

// primerRawType returns the *types.JavaPrimer raw type of t, guarding against a nil JavaType
// (which incomplete stack simulation can produce) so callers never nil-dereference RawType().
func primerRawType(t types.JavaType) (*types.JavaPrimer, bool) {
	if t == nil {
		return nil, false
	}
	p, ok := t.RawType().(*types.JavaPrimer)
	return p, ok
}

func isBooleanTyped(v JavaValue) bool {
	if v == nil {
		return false
	}
	uv := UnpackSoltValue(v)
	if uv == nil {
		return false
	}
	t := uv.Type()
	if t == nil {
		return false
	}
	prim, ok := t.RawType().(*types.JavaPrimer)
	return ok && prim.Name == types.JavaBoolean
}

// resetTypeSafe resets v's type to t, but only when v already carries a non-nil JavaType.
// Incomplete stack simulation can leave a value with a nil Type(); skipping the reset there
// avoids a nil-dereference while leaving correctly-typed values unchanged.
func resetTypeSafe(v JavaValue, t types.JavaType) {
	if v == nil {
		return
	}
	if vt := v.Type(); vt != nil {
		vt.ResetType(t)
	}
}

// nonNilType returns the first non-nil candidate, falling back to int. Expression constructors use
// it so a nil result type (which incomplete stack simulation can yield for an operand) degrades to
// a sensible default instead of panicking at typ.Copy().
func nonNilType(candidates ...types.JavaType) types.JavaType {
	for _, c := range candidates {
		if c != nil {
			return c
		}
	}
	return types.NewJavaPrimer(types.JavaInteger)
}

func NewUnaryExpression(value1 JavaValue, op string, typ types.JavaType) *JavaExpression {
	if IsStrictBooleanOperator(op) {
		resetTypeSafe(value1, types.NewJavaPrimer(types.JavaBoolean))
	}
	if op == SUB && isBooleanTyped(value1) {
		typ = types.NewJavaPrimer(types.JavaInteger)
	}
	return &JavaExpression{
		Values: []JavaValue{value1},
		Op:     op,
		Typ:    nonNilType(typ, value1.Type()).Copy(),
	}
}
func NewBinaryExpression(value1, value2 JavaValue, op string, typ types.JavaType) *JavaExpression {
	if IsStrictBooleanOperator(op) {
		resetTypeSafe(value1, types.NewJavaPrimer(types.JavaBoolean))
		resetTypeSafe(value2, types.NewJavaPrimer(types.JavaBoolean))
	} else if op == AND || op == OR || op == XOR {
		_, leftBoolean := boolOperandCondition(value1)
		_, rightBoolean := boolOperandCondition(value2)
		if leftBoolean && !rightBoolean {
			value2, rightBoolean = booleanWordConstant(value2)
		}
		if rightBoolean && !leftBoolean {
			value1, leftBoolean = booleanWordConstant(value1)
		}
		if leftBoolean && rightBoolean {
			typ = types.NewJavaPrimer(types.JavaBoolean)
		} else if leftBoolean || rightBoolean {
			// JVM iand/ior/ixor consumes int words. A Z operand contributes
			// 0/1; an I operand retains all bits and its declared parameter ABI.
			if leftBoolean {
				value1 = booleanStackWord(value1)
			}
			if rightBoolean {
				value2 = booleanStackWord(value2)
			}
			typ = types.NewJavaPrimer(types.JavaInteger)
		}
	}
	resultType := nonNilType(typ, value1.Type(), value2.Type()).Copy()
	resultType = promoteBinaryNumericResult(op, resultType)
	return &JavaExpression{
		Values: []JavaValue{value1, value2},
		Op:     op,
		Typ:    resultType,
	}
}

// promoteBinaryNumericResult implements JLS 5.6 binary numeric promotion. Byte, char and short
// operands produce an int result.
func promoteBinaryNumericResult(op string, resultType types.JavaType) types.JavaType {
	switch op {
	case ADD, SUB, MUL, DIV, REM, AND, OR, XOR, SHL, SHR, USHR:
	default:
		return resultType
	}

	p, ok := resultType.RawType().(*types.JavaPrimer)
	if !ok {
		return resultType
	}
	switch p.Name {
	case types.JavaByte, types.JavaChar, types.JavaShort:
		return types.NewJavaPrimer(types.JavaInteger)
	}
	return resultType
}

// InvokeKind is the bytecode invoke instruction that produced a call. It is part of
// the call's identity: super/ctor (special) must not be rewritten as virtual, and
// static/interface/dynamic dispatch must survive ReplaceVar / inlining.
type InvokeKind uint8

const (
	InvokeVirtual InvokeKind = iota
	InvokeSpecial
	InvokeStatic
	InvokeInterface
	InvokeDynamic
)

// InvokeWitness is the bytecode identity of a call site: owner, name, descriptor,
// invoke-kind, and origin PC. Renderers use it to emit source casts so javac
// overload resolution cannot retarget the call (null vs String.valueOf(Object)
// vs valueOf(char[])).
type InvokeWitness struct {
	Owner      string
	Name       string
	Descriptor string
	Kind       InvokeKind
	OriginPC   int
}

type FunctionCallExpression struct {
	MethodOwnerKind MethodOwnerKind
	bindingPlanned  bool
	IsStatic        bool
	Object          JavaValue
	FunctionName    string
	ClassName       string
	Arguments       []JavaValue
	FuncType        *types.JavaFuncType
	// SourceReturnType records declaration evidence for use-site erasure views.
	// It never changes Type(): the caller may deliberately store the result raw.
	SourceReturnType types.JavaType
	// IsSpecialInvoke marks a call decoded from invokespecial. For a non-constructor invokespecial
	// whose receiver is `this` and whose target class is NOT the current class, this is a `super.m()`
	// call (the only other invokespecial forms are constructors and private same-class calls). It must
	// render as `super.m()`, never `this.m()` -- the latter re-dispatches virtually to the overriding
	// method and recurses infinitely.
	IsSpecialInvoke bool
	// Descriptor is the raw JVM method descriptor of the call target (e.g.
	// `(Ljava/lang/Object;Ljava/lang/Iterable;)Lpkg/Builder;`),
	// copied from the resolved constant-pool member. It DISAMBIGUATES same-arity overloads that the
	// arity-keyed MethodSignatures table drops as ambiguous (`putAll(K, Iterable)` vs the
	// varargs `putAll(K, V...)`; `add(E)` vs `add(E...)`), enabling a precise descriptor-keyed same-class
	// signature lookup (sameClassMethodParamType). Empty for synthesized calls with no pool member.
	Descriptor string
	// Kind is the invoke opcode family (virtual/special/static/interface/dynamic).
	Kind InvokeKind
	// OriginPC is the bytecode offset of the invoke that produced this call.
	OriginPC int
	// Only decoded bytecode calls have an origin witness, including PC zero.
	HasOriginPC bool
	// replacing stops ReplaceVar when a call's arguments point back at the call.
	replacing bool
}

// Witness returns the bytecode invoke identity. Owner is ClassName, name is
// FunctionName; Descriptor/Kind/OriginPC are the raw invoke fields.
func (f *FunctionCallExpression) Witness() InvokeWitness {
	if f == nil {
		return InvokeWitness{}
	}
	return InvokeWitness{
		Owner:      f.ClassName,
		Name:       f.FunctionName,
		Descriptor: f.Descriptor,
		Kind:       f.Kind,
		OriginPC:   f.OriginPC,
	}
}

// Clone copies invoke identity. Argument/object slices are copied; nested
// values are shared. Rewriters must Clone rather than drop Kind/OriginPC.
func (f *FunctionCallExpression) Clone() *FunctionCallExpression {
	if f == nil {
		return nil
	}
	cp := *f
	if f.SourceReturnType != nil {
		cp.SourceReturnType = f.SourceReturnType.Copy()
	}
	if f.Arguments != nil {
		cp.Arguments = append([]JavaValue(nil), f.Arguments...)
	}
	return &cp
}

// ReplaceVar implements JavaValue. Nested variable ids are rewritten; invoke
// identity (Kind, OriginPC, Descriptor, ClassName, FunctionName) is kept.
func (f *FunctionCallExpression) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	visits := 0
	f.replaceVarBudget(oldId, newId, &visits)
}

func (f *FunctionCallExpression) replaceVarBudget(oldId *utils.VariableId, newId *utils.VariableId, visits *int) {
	if f == nil || f.replacing || *visits >= maxReplaceVisits {
		return
	}
	*visits++
	f.replacing = true
	defer func() { f.replacing = false }()
	replaceVarChild(f.Object, oldId, newId, visits)
	for _, arg := range f.Arguments {
		replaceVarChild(arg, oldId, newId, visits)
	}
}

func (f *FunctionCallExpression) Type() types.JavaType {
	// A method descriptor erases generic class arguments. Substitute the receiver's type arguments
	// before using a generic invocation's source result.
	if inst := f.instantiatedReturnType(); inst != nil {
		return inst.Copy()
	}
	if typ := f.FuncType.ReturnType; typ != nil {
		if _, primitive := typ.RawType().(*types.JavaPrimer); !primitive {
			// Local and ternary inference may unify mutable type wrappers.
			// Keep the invocation's descriptor independent of those wrappers.
			return typ.Copy()
		}
	}
	return f.FuncType.ReturnType
}

// instantiatedReturnType applies InstantiateJDKMethodReturn using the receiver's parameterized type,
// or returns nil to keep the erased descriptor return.
func (f *FunctionCallExpression) instantiatedReturnType() types.JavaType {
	if f.IsStatic || f.Object == nil {
		return nil
	}
	recv := f.Object.Type()
	pt, ok := types.AsParameterizedType(recv)
	if !ok {
		return nil
	}
	return types.InstantiateJDKMethodReturn(pt.RawClassName, f.FunctionName, len(f.Arguments), pt.TypeArgs)
}

// ReceiverParamTypeArgs returns the instantiated receiver for source-level member lookup.
func (f *FunctionCallExpression) ReceiverParamTypeArgs(funcCtx *class_context.ClassContext) (string, []types.JavaType) {
	return f.receiverParamTypeArgs(funcCtx)
}

// receiverParamTypeArgs returns the call receiver's raw class name and actual type arguments, taken
// from the receiver value's parameterized static type or from a same-class field's generic
// Signature when the field value carries only its erased descriptor.
// A chained receiver `field.method().next(...)` can also recover method()'s parameterized return by
// first instantiating the field receiver and then resolving the sibling method signature.
// Returns ("", nil) when no parameterized receiver type is available. The field-signature fallback is
// independently gated by legacy option.
func (f *FunctionCallExpression) receiverParamTypeArgs(funcCtx *class_context.ClassContext) (string, []types.JavaType) {
	return f.receiverParamTypeArgsQuery(funcCtx, newReceiverTypeQuery())
}

func (f *FunctionCallExpression) receiverParamTypeArgsQuery(funcCtx *class_context.ClassContext, query *receiverTypeQuery) (raw string, args []types.JavaType) {
	if prior, ok := query.results[f]; ok {
		return prior.raw, prior.args
	}
	if f == nil || query.active[f] || len(query.active) >= 128 || funcCtx != nil && funcCtx.Work != nil && funcCtx.Work.Charge(workbudget.CounterGraphScans, 1) != nil {
		return "", nil
	}
	query.active[f] = true
	defer func() { delete(query.active, f); query.results[f] = receiverTypeQueryResult{raw, args} }()
	if f.Object == nil {
		return "", nil
	}
	if pt, ok := types.AsParameterizedType(f.Object.Type()); ok {
		return pt.RawClassName, pt.TypeArgs
	}
	if funcCtx == nil {
		return "", nil
	}
	switch x := UnpackSoltValue(f.Object).(type) {
	case *JavaRef:
		if raw, args := expandReceiverReturnType(funcCtx, provedSourceValueType(funcCtx, x)); raw != "" {
			return raw, args
		}
	case *CastExpression:
		if raw, args := expandReceiverReturnType(funcCtx, provedSourceValueTypeQuery(funcCtx, x, query)); raw != "" {
			return raw, args
		}
	}
	if raw, args := expandReceiverReturnType(funcCtx, f.Object.Type()); raw != "" {
		return raw, args
	}

	// Recover generic returns from the exact original declaration of an inner
	// call, including static factories, before trying class-scope signatures.
	if inner, ok := UnpackSoltValue(f.Object).(*FunctionCallExpression); ok {
		if ret := inner.inferredGenericMethodReturnQuery(funcCtx, query); ret != nil {
			if raw, args := expandReceiverReturnType(funcCtx, ret); raw != "" {
				return raw, args
			}
		}
	}
	if inner, ok := UnpackSoltValue(f.Object).(*FunctionCallExpression); ok && !inner.IsStatic && inner.Object != nil {
		if iref, ok := UnpackSoltValue(inner.Object).(*JavaRef); ok && iref.IsThis {
			if sig := funcCtx.MethodSignatureByDesc(inner.FunctionName, inner.Descriptor); inner.isCurrentClass(funcCtx) && methodSignatureAgrees(funcCtx, funcCtx.ClassSig, sig, inner.Descriptor) && len(types.MethodFormalTypeParamNames(sig)) == 0 {
				if _, _, ret := types.ParseMethodSignatureFull(sig, funcCtx); ret != nil {
					if raw, args := expandReceiverReturnType(funcCtx, ret); raw != "" {
						return raw, args
					}
				}
			}
			// Walk the full sibling hierarchy for declarations beyond the current
			// class and identity-mapped direct supertypes.
			if funcCtx.SiblingClassSig != nil && funcCtx.ClassName != "" && len(funcCtx.ClassTypeParams) > 0 {
				recvArgs := make([]types.JavaType, len(funcCtx.ClassTypeParams))
				for i, p := range funcCtx.ClassTypeParams {
					recvArgs[i] = types.NewJavaTypeVariable(p)
				}
				_, ret, formals := inner.InstantiatedReceiverSignature(funcCtx, funcCtx.ClassName, recvArgs)
				if raw, args := expandReceiverReturnType(funcCtx, ret); raw != "" && !javaTypeMentionsNames(ret, formals) {
					return raw, args
				}
			}
		}
		// Compose the receiver substitution through the inner call's generic
		// return before inspecting the outer call's target.
		if recvRaw, recvArgs := inner.receiverParamTypeArgsQuery(funcCtx, query); recvRaw != "" && len(recvArgs) > 0 {

			if ret := types.InstantiateJDKMethodReturn(recvRaw, inner.FunctionName, len(inner.Arguments), recvArgs); ret != nil {
				if raw, args := expandReceiverReturnType(funcCtx, ret); raw != "" {
					return raw, args
				}
			}

			if funcCtx.SiblingClassSig != nil {
				_, ret, formals := inner.InstantiatedReceiverSignature(funcCtx, recvRaw, recvArgs)
				if raw, args := expandReceiverReturnType(funcCtx, ret); raw != "" && !javaTypeMentionsNames(ret, formals) {
					return raw, args
				}
			}
		}
	}

	// Same-class static field receiver: GETSTATIC carries only the descriptor's raw type in
	// JavaClassMember, even when the classfile field has a parameterized Signature. Recover the
	// signature only when the constant-pool owner is the class currently being decompiled; a
	// same-named external field must never borrow this class's metadata.
	if member, ok := UnpackSoltValue(f.Object).(*JavaClassMember); ok && funcCtx.ClassName != "" &&
		sameErasureClassName(member.Name, funcCtx.ClassName) {
		if sig := funcCtx.FieldSignature(class_context.SafeIdentifier(member.Member)); sig != "" {
			declared := types.ParseSignature(sig)
			if pt, ok := types.AsParameterizedType(declared); ok && sameSourceErasure(funcCtx, declared, member.Type()) {
				return pt.RawClassName, pt.TypeArgs
			}
		}
	}
	if field, ok := UnpackSoltValue(f.Object).(*RefMember); ok {
		if raw, args := expandReceiverReturnType(funcCtx, provedSourceValueType(funcCtx, field)); raw != "" {
			return raw, args
		}
	}
	if recovered := recoverParameterizedFieldReceiver(funcCtx, f.Object); recovered != nil {
		return expandReceiverReturnType(funcCtx, recovered)
	}
	return "", nil
}

// A method formal shadows the class formal even when its bound is unparameterized.
func expandReceiverReturnType(funcCtx *class_context.ClassContext, typ types.JavaType) (string, []types.JavaType) {
	if typ == nil {
		return "", nil
	}
	if funcCtx != nil && funcCtx.CurrentMethodSig != "" {
		if len(funcCtx.CurrentMethodSig)+len(funcCtx.ClassSig) > 65535 || !erasedResultSignatureWork(funcCtx, funcCtx.CurrentMethodSig, funcCtx.ClassSig) {
			return "", nil
		}
		if !currentMethodScopeAgrees(funcCtx) {
			return "", nil
		}
	}
	if pt, ok := types.AsParameterizedType(typ); ok {
		return pt.RawClassName, pt.TypeArgs
	}
	name, ok := bareInScopeTypeVarName(funcCtx, typ)
	if !ok || len(funcCtx.LexicalTypeParamSignatures) > 128 {
		return "", nil
	}
	if funcCtx.CurrentMethodSig == "" && !methodSignatureAgrees(funcCtx, funcCtx.ClassSig, "()V", "()V") {
		return "", nil
	}
	for _, sig := range append([]string{funcCtx.CurrentMethodSig, funcCtx.ClassSig}, funcCtx.LexicalTypeParamSignatures...) {
		if sig == "" {
			continue
		}
		if !slices.Contains(types.ClassFormalTypeParamNames(sig), name) {
			continue
		}
		if bound := types.FormalTypeParamBounds(sig)[name]; bound != nil {
			if pt, ok := types.AsParameterizedType(bound); ok {
				return pt.RawClassName, pt.TypeArgs
			}
		}
		break
	}
	return "", nil
}

func sourceArgumentType(ctx *class_context.ClassContext, arg JavaValue, query *receiverTypeQuery) types.JavaType {
	if isNilJavaValue(arg) {
		return nil
	}
	src := provedSourceValueTypeQuery(ctx, arg, query)
	if ctx != nil && ctx.Work != nil && ctx.Work.Err() != nil {
		return nil
	}
	if src == nil {
		src = arg.Type()
	}
	remaining := 512
	if !boundedArgumentType(ctx, src, 0, &remaining, false) {
		return nil
	}
	return src
}

func sameSourceDescriptor(ctx *class_context.ClassContext, source types.JavaType, descriptor string) bool {
	got, valid := SourceTypeErasure(source, ctx)
	return valid && got == descriptor
}

func sameSourceErasure(ctx *class_context.ClassContext, source, physical types.JavaType) bool {
	remaining := 512
	if !boundedArgumentType(ctx, source, 0, &remaining, false) || !boundedArgumentType(ctx, physical, 0, &remaining, false) {
		return false
	}
	want, known := SourceTypeErasure(physical, ctx)
	return known && sameSourceDescriptor(ctx, source, want)
}

func provedSourceValueType(funcCtx *class_context.ClassContext, val JavaValue) types.JavaType {
	return provedSourceValueTypeQuery(funcCtx, val, newReceiverTypeQuery())
}

func provedSourceValueTypeQuery(funcCtx *class_context.ClassContext, val JavaValue, query *receiverTypeQuery) types.JavaType {
	if funcCtx == nil || isNilJavaValue(val) || (query != nil && !query.step()) || funcCtx.Work != nil && funcCtx.Work.Charge(workbudget.CounterGraphScans, 1) != nil {
		return nil
	}
	switch x := valueUnwrapSlot(val).(type) {
	case *JavaRef:
		if x == nil || x.IsThis {
			return nil
		}
		if sameSourceErasure(funcCtx, x.WebDeclType, x.Type()) {
			return x.WebDeclType
		}
		if _, original := x.OriginalParameterSlot(); original && funcCtx.CurrentMethodSig != "" && funcCtx.CurrentMethodDesc != "" {
			if !currentMethodScopeAgrees(funcCtx) {
				return nil
			}
			// Only the slot lookup needs the compatibility switch. Its result
			// must also describe this ref's current computational type.
			view := *funcCtx
			view.RetainUnprovedSource = true
			if t := recoverParameterGenericType(&view, x); sameSourceErasure(funcCtx, t, x.Type()) {
				return t
			}
			return nil
		}
	case *RefMember:
		if x == nil || isNilJavaValue(x.Object) {
			return nil
		}
		if t := SourceFieldType(funcCtx, x); t != nil {
			if sameSourceErasure(funcCtx, t, x.Type()) {
				return t
			}
			// Instantiation can narrow a field's declared erasure. Reopen the
			// original field declaration before accepting the narrower view.
			w := x.originalFieldRead
			if w != nil && funcCtx.SiblingFieldSig != nil && x.OriginalInstanceFieldRead(x.OriginPC, w.owner, x.Member, bindingType(x.Type())) {
				owner := strings.ReplaceAll(w.owner, ".", "/")
				classSig, known := invocationClassSignature(funcCtx, owner)
				fieldSig, found := funcCtx.SiblingFieldSig(owner, x.Member)
				if known && found && methodSignatureAgrees(funcCtx, classSig, "()"+fieldSig, "()"+w.descriptor) {
					return t
				}
			}
			return nil
		}
	case *CastExpression:
		if x != nil && x.OriginalCheckCast && !x.Binding {
			if target := x.parameterizedCheckCast(funcCtx, query); target != nil {
				return target
			}
			return provedCastTypeVar(funcCtx, x, query)
		}
	}
	if funcCtx.RetainUnprovedSource {
		source := retainedSourceValueType(funcCtx, val)
		remaining := 512
		if boundedArgumentType(funcCtx, source, 0, &remaining, false) {
			return source
		}
	}
	return nil
}

// ProvedBoundTypeVar recovers the source variable of an original bound-erasure cast.
func (cast *CastExpression) ProvedBoundTypeVar(ctx *class_context.ClassContext) types.JavaType {
	if ctx == nil || ctx.Work != nil && ctx.Work.Charge(workbudget.CounterGraphScans, 1) != nil {
		return nil
	}
	return provedCastTypeVar(ctx, cast, newReceiverTypeQuery())
}

func provedCastTypeVar(ctx *class_context.ClassContext, cast *CastExpression, query *receiverTypeQuery) (result types.JavaType) {
	if ctx == nil || cast == nil || cast.Binding || !cast.OriginalCheckCast {
		return nil
	}
	if prior, ok := query.castResults[cast]; ok {
		return prior
	}
	if query.casts[cast] || len(query.casts) >= 64 {
		return nil
	}
	if query.casts == nil {
		query.casts = make(map[*CastExpression]bool)
		query.castResults = make(map[*CastExpression]types.JavaType)
	}
	query.casts[cast] = true
	defer func() {
		delete(query.casts, cast)
		query.castResults[cast] = result
	}()
	if cast.typeVarView != nil && sameSourceErasure(ctx, cast.typeVarView, cast.TargetType) {
		return cast.typeVarView
	}
	call, ok := valueUnwrapSlot(cast.Value).(*FunctionCallExpression)
	if !ok || call == nil || call.IsSpecialInvoke || call.IsStatic && call.Kind != InvokeStatic || !call.IsStatic && call.Kind != InvokeVirtual && call.Kind != InvokeInterface {
		return nil
	}
	_, ret, formals, _ := call.genericMethodSignatureQuery(ctx, query)
	if len(formals) != 0 {
		ret = call.inferredGenericMethodReturnQuery(ctx, query)
	}
	if _, known := bareInScopeTypeVarName(ctx, ret); known && sameSourceErasure(ctx, ret, cast.TargetType) {
		return ret
	}
	if ctx.RetainUnprovedSource && strings.HasPrefix(strings.ReplaceAll(call.ClassName, "/", "."), "java.") {
		if _, _, declared, _ := invocationDeclarationSignature(ctx, strings.ReplaceAll(call.ClassName, ".", "/"), call.FunctionName, call.Descriptor); declared {
			return nil
		}
		return syntheticBoundErasureTypeVarQuery(ctx, cast.Value, cast.TargetType, query)
	}
	return nil
}

// retainedSourceValueType recovers the declared/inferred source type of an
// argument expression in RetainUnprovedSource mode (without mutating its
// computational JVM type), allowing method-scope type-variable inference and
// witness argument matching to see `T`-typed locals, fields, and bound-erasure
// views.
func retainedSourceValueType(funcCtx *class_context.ClassContext, val JavaValue) types.JavaType {
	if funcCtx == nil || !funcCtx.RetainUnprovedSource || val == nil {
		return nil
	}
	u := UnpackSoltValue(val)
	if u == nil {
		return nil
	}
	switch x := u.(type) {
	case *JavaRef:
		if x == nil || x.IsThis {
			return nil
		}
		if x.WebDeclType != nil {
			return x.WebDeclType
		}
		if declared := recoverParameterGenericType(funcCtx, x); declared != nil {
			return declared
		}
	case *RefMember:
		if sf := SourceFieldType(funcCtx, x); sf != nil {
			return sf
		}
		if rf := recoverParameterizedFieldReceiver(funcCtx, x); rf != nil {
			return rf
		}
	case *CastExpression:
		if x != nil && !x.Binding {
			if x.typeVarView != nil {
				return x.typeVarView
			}
			if x.OriginalCheckCast {
				return SyntheticBoundErasureTypeVar(funcCtx, x.Value, x.TargetType)
			}
		}
	case *FunctionCallExpression:
		if x != nil && !x.IsStatic && len(x.Arguments) == 0 && x.Object != nil {
			if recvRaw, recvArgs := x.receiverParamTypeArgs(funcCtx); recvRaw == "java.util.stream.Collector" && len(recvArgs) == 3 {
				switch x.FunctionName {
				case "supplier":
					if !types.IsWildcardType(recvArgs[1]) {
						return types.NewParameterizedType("java.util.function.Supplier", []types.JavaType{recvArgs[1]})
					}
				case "combiner":
					if !types.IsWildcardType(recvArgs[1]) {
						return types.NewParameterizedType("java.util.function.BinaryOperator", []types.JavaType{recvArgs[1]})
					}
				case "finisher":
					if !types.IsWildcardType(recvArgs[1]) && !types.IsWildcardType(recvArgs[2]) {
						return types.NewParameterizedType("java.util.function.Function", []types.JavaType{recvArgs[1], recvArgs[2]})
					}
				}
			}
		}
	}
	return nil
}

// RecoverThisFieldInstantiatedType resolves a this field through its declaring class's
// Signature and substitutes any inherited formals.
func RecoverThisFieldInstantiatedType(funcCtx *class_context.ClassContext, fieldRead JavaValue) types.JavaType {
	if funcCtx == nil || fieldRead == nil {
		return nil
	}
	rm, ok := UnpackSoltValue(fieldRead).(*RefMember)
	if !ok {
		return nil
	}
	ref, ok := UnpackSoltValue(rm.Object).(*JavaRef)
	if !ok || !ref.IsThis {
		return nil
	}
	fieldName := class_context.SafeIdentifier(rm.Member)
	if sig := funcCtx.FieldSignature(fieldName); sig != "" {
		return types.ParseSignature(sig)
	}
	if funcCtx.SiblingClassSig != nil &&
		funcCtx.SiblingFieldSig != nil && funcCtx.ClassName != "" {
		formals := types.ClassFormalTypeParamNames(funcCtx.ClassSig)

		recvArgs := make([]types.JavaType, len(formals))
		for i, n := range formals {
			recvArgs[i] = types.NewJavaTypeVariable(n)
		}
		return types.ResolveInstantiatedFieldType(funcCtx, funcCtx.SiblingClassSig, funcCtx.SiblingFieldSig, funcCtx.ClassName, recvArgs, fieldName)

	}
	return nil
}

// instantiatedParamType projects the chosen platform formal through the receiver's generic
// type so argument rendering can restore an erased source conversion.
func (f *FunctionCallExpression) instantiatedParamType(i int, funcCtx *class_context.ClassContext) types.JavaType {
	instantiated, _ := f.instantiatedParamTypeInfo(i, funcCtx)
	return instantiated
}

// instantiatedParamTypeInfo preserves whether the selected JDK receiver argument was a lower-bounded
// wildcard. The renderer needs that provenance when the lower bound is parameterized but the argument
// has the same raw erasure: wildcard capture still requires an unchecked cast to the full bound.
func (f *FunctionCallExpression) instantiatedParamTypeInfo(i int, funcCtx *class_context.ClassContext) (types.JavaType, bool) {
	if f.IsStatic || f.Object == nil {
		return nil, false
	}
	raw, typeArgs := f.receiverParamTypeArgs(funcCtx)
	if raw == "" || len(typeArgs) == 0 {
		return nil, false
	}
	inst, lowerBound := types.InstantiateJDKMethodParamInfo(raw, f.FunctionName, len(f.Arguments), i, typeArgs)
	if inst == nil {
		return nil, false
	}
	// A generic helper may return Function<? super T,...> where T belongs to the
	// HELPER method, not the current source scope. Its erased invocation result
	// can carry that foreign bare name into the receiver type, but emitting `(T)`
	// here would produce "cannot find symbol". Only current in-scope type variables
	// or qualified concrete classes are denotable at this call site.
	if jc, ok := inst.RawType().(*types.JavaClass); ok && jc != nil &&
		!strings.Contains(jc.Name, ".") && (funcCtx == nil || !funcCtx.IsTypeParam(jc.Name)) {
		return nil, false
	}
	return inst, lowerBound
}

// sameClassMethodParamType recovers a generic this-invocation formal from the selected
// same-class method Signature.
func (f *FunctionCallExpression) sameClassMethodParamType(i int, funcCtx *class_context.ClassContext) types.JavaType {
	if f.IsStatic || f.Object == nil || funcCtx == nil {
		return nil
	}
	// Private same-class invokespecial calls can use the current class's Signature. A superclass
	// invokespecial uses its own declaration.
	if f.IsSpecialInvoke {
		// funcCtx.ClassName may be empty in some method rendering contexts; fall back to checking
		// whether the call's target class matches the class whose type params are in funcCtx
		// (ClassTypeParams), which is authoritative for the current class's type variables.
		isCurrent := f.isCurrentClass(funcCtx)
		if !isCurrent && funcCtx.ClassName == "" && len(funcCtx.ClassTypeParams) > 0 {
			// Heuristic: if funcCtx has class type params but no ClassName, the call's target class
			// IS the current class (ClassName wasn't set in this rendering context). Trust it.
			isCurrent = true
		}
		if !isCurrent {
			return nil
		}
	}
	ref, ok := UnpackSoltValue(f.Object).(*JavaRef)
	if !ok || !ref.IsThis {
		return nil
	}
	sig := funcCtx.MethodSignature(f.FunctionName, len(f.Arguments))
	if sig == "" {
		sig = funcCtx.MethodSignatureByDesc(f.FunctionName, f.Descriptor)
	}
	if sig == "" {
		// If the method has no Signature, recover the known parameterized Class formal from the
		// declaring class's sole formal when the descriptor permits the source view.
		if f.FuncType != nil && i >= 0 && i < len(f.FuncType.ParamTypes) {
			pt := f.FuncType.ParamTypes[i]
			if pt != nil {
				ptStr := pt.String(funcCtx)
				if strings.HasSuffix(ptStr, "Class") && !strings.Contains(ptStr, "[") && !strings.Contains(ptStr, "<") {
					formals := types.ClassFormalTypeParamNames(funcCtx.ClassSig)
					if len(formals) != 1 && len(funcCtx.ClassTypeParams) == 1 {
						formals = funcCtx.ClassTypeParams
					}
					if len(formals) == 1 {
						return types.NewParameterizedType("java.lang.Class", []types.JavaType{
							types.NewJavaTypeVariable(formals[0]),
						})
					}
				}
			}
		}
		return nil
	}
	_, params, _ := types.ParseMethodSignatureFull(sig, funcCtx)
	if i < 0 || i >= len(params) || params[i] == nil {
		return nil
	}
	// Callee method-level type parameters are bound per call site and must never
	// be emitted as casts in the caller scope (even if the caller happens to
	// declare an unrelated type parameter with the same spelling).
	calleeMethodFormals := types.MethodFormalTypeParamNames(sig)
	// A bare class-scope type variable formal (e.g. `T`) is denotable AND castable.
	raw := params[i].RawType()
	if raw == nil {
		return nil
	}
	if jc, ok := raw.(*types.JavaClass); ok && funcCtx.IsTypeParam(jc.Name) && !slices.Contains(calleeMethodFormals, jc.Name) {
		return params[i]
	}
	// A Class<L> formal with an in-scope L can supply a denotable unchecked argument cast.
	if pt, ok := raw.(*types.JavaParameterizedType); ok && pt.RawClassName == "java.lang.Class" && len(pt.TypeArgs) == 1 {
		if tvJC, isJC := pt.TypeArgs[0].RawType().(*types.JavaClass); isJC && funcCtx.IsTypeParam(tvJC.Name) && !slices.Contains(calleeMethodFormals, tvJC.Name) {
			return params[i]
		}
	}
	// A bare class-scope type-variable array formal (e.g. `T[]`) is denotable and
	// castable when the argument already has the matching erased array descriptor.
	if arr, ok := raw.(*types.JavaArrayType); ok && arr != nil && arr.JavaType != nil && i < len(f.Arguments) && f.Arguments[i] != nil {
		if elem, isJC := arr.JavaType.RawType().(*types.JavaClass); isJC && elem != nil && funcCtx.IsTypeParam(elem.Name) && !slices.Contains(calleeMethodFormals, elem.Name) {
			if at := UnpackSoltValue(f.Arguments[i]).Type(); at != nil && at.IsArray() && at.ArrayDim() == arr.Dimension {
				if f.FuncType == nil || i >= len(f.FuncType.ParamTypes) || rawDescriptorTypeEqual(at, f.FuncType.ParamTypes[i], 0) {
					return params[i]
				}
			}
		}
	}
	return nil
}

// ctorWildcardArgCast adapts a same-erasure argument in a this constructor delegation to the
// declared wildcard formal.
func (f *FunctionCallExpression) ctorWildcardArgCast(i int, funcCtx *class_context.ClassContext) string {
	if funcCtx == nil || f.FunctionName != "<init>" {
		return ""
	}
	// Only a `this(...)` self-call: its constructor is in the CURRENT class (signature recorded). A
	// `super(...)` call binds to the superclass constructor, whose signature is not in this table.
	if f.ClassName != funcCtx.ClassName {
		return ""
	}
	// Require delegation through the original this receiver. A fresh allocation can occur where
	// class formals are out of scope.
	if ref, ok := UnpackSoltValue(f.Object).(*JavaRef); !ok || !ref.IsThis {
		return ""
	}
	if i < 0 || i >= len(f.Arguments) {
		return ""
	}
	sig := funcCtx.ConstructorSignature(len(f.Arguments))
	if sig == "" {
		return ""
	}
	_, params, _ := types.ParseMethodSignatureFull(sig, funcCtx)
	if i >= len(params) || params[i] == nil {
		return ""
	}
	paramTypeStr := params[i].String(funcCtx)
	// Must be a wildcard parameterization mentioning a class-scope type variable (`X<? ... K ...>`).
	if !strings.Contains(paramTypeStr, "<") || !strings.Contains(paramTypeStr, "?") {
		return ""
	}
	if !mentionsAnyTypeParamToken(paramTypeStr, funcCtx.ClassTypeParams) {
		return ""
	}
	arg := f.Arguments[i]
	if IsNullLiteral(UnpackSoltValue(arg)) {
		return "" // null is assignable to any reference type without a cast
	}
	vt := arg.Type()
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
	// The argument must erase to the parameter's own raw type (cast always legal, never inconvertible)
	// AND differ from it in parameterization (an already-exact argument needs no cast).
	if erasureNameOf(vtStr) != erasureNameOf(paramTypeStr) || vtStr == paramTypeStr {
		return ""
	}
	return paramTypeStr
}

// thisCtorTypeVarArgCast recovers the bare class formal that a this constructor delegation
// consumes through its erased argument.
func (f *FunctionCallExpression) thisCtorTypeVarArgCast(i int, funcCtx *class_context.ClassContext) string {
	if funcCtx == nil || f.FunctionName != "<init>" {
		return ""
	}
	// Only a `this(...)` self-call: constructor is in the CURRENT class (signature recorded), receiver is
	// `this` (never a `new CurrentClass(...)` in a static factory where the class type vars are out of scope).
	if f.ClassName != funcCtx.ClassName {
		return ""
	}
	if ref, ok := UnpackSoltValue(f.Object).(*JavaRef); !ok || !ref.IsThis {
		return ""
	}
	if i < 0 || i >= len(f.Arguments) {
		return ""
	}
	pt := ctorFormalAt(funcCtx, f.Descriptor, len(f.Arguments), i)
	if pt == nil {
		return ""
	}
	paramTypeStr := pt.String(funcCtx)
	// The formal must be a BARE class-scope type variable (`T`), not a parameterization (wildcard
	// parameterizations are ctorWildcardArgCast's domain) and not a concrete type.
	if strings.Contains(paramTypeStr, "<") || !funcCtx.IsTypeParam(paramTypeStr) {
		return ""
	}
	arg := f.Arguments[i]
	if IsNullLiteral(UnpackSoltValue(arg)) {
		return "" // null is assignable to any type variable without a cast
	}
	vt := arg.Type()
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
	// Skip when the argument is already the target type variable (no erasure happened, no cast needed).
	if jc, ok := raw.(*types.JavaClass); ok && jc != nil && jc.Name == paramTypeStr {
		return ""
	}
	return paramTypeStr
}

// sameClassStaticMethodTypeVarArgCast recovers an erased operand cast to an in-scope class
// formal for a same-class generic call.
func (f *FunctionCallExpression) sameClassStaticMethodTypeVarArgCast(i int, funcCtx *class_context.ClassContext) string {
	if funcCtx == nil || !f.IsStatic {
		return ""
	}
	if f.ClassName != funcCtx.ClassName {
		return ""
	}
	// A class formal is available to this helper only inside an instance method.
	if funcCtx.IsStatic {
		return ""
	}
	if i < 0 || i >= len(f.Arguments) {
		return ""
	}
	sig := funcCtx.MethodSignature(f.FunctionName, len(f.Arguments))
	if sig == "" {
		sig = funcCtx.MethodSignatureByDesc(f.FunctionName, f.Descriptor)
	}
	if sig == "" {
		return ""
	}
	_, params, _ := types.ParseMethodSignatureFull(sig, funcCtx)
	if i >= len(params) || params[i] == nil {
		return ""
	}
	paramTypeStr := params[i].String(funcCtx)
	if strings.Contains(paramTypeStr, "<") || !funcCtx.IsTypeParam(paramTypeStr) {
		return ""
	}
	arg := f.Arguments[i]
	if IsNullLiteral(UnpackSoltValue(arg)) {
		return ""
	}
	vt := arg.Type()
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
	if jc, ok := raw.(*types.JavaClass); !ok || jc.Name != "java.lang.Object" {
		return ""
	}
	return paramTypeStr
}

// enclosingTypeVarArgCast restores a source cast erased from an invocation
// operand. Bind the formal from the receiver or independent operands before
// comparing the caller variable's erasure with the original descriptor.
func (f *FunctionCallExpression) enclosingTypeVarArgCast(i int, ctx *class_context.ClassContext) string {
	if ctx == nil || len(ctx.TypeParams) == 0 || !f.HasOriginPC || i < 0 || i >= len(f.Arguments) || isNilJavaValue(f.Arguments[i]) {
		return ""
	}
	arg := f.Arguments[i]
	if IsNullLiteral(UnpackSoltValue(arg)) {
		return ""
	}
	query := newReceiverTypeQuery()
	params, _, formals, declaration := f.genericMethodSignatureQuery(ctx, query)
	if declaration.signature == "" || i >= len(params) {
		return ""
	}
	target := params[i]
	if name, methodFormal := bareMethodVariable(target, methodVariableSet(formals)); methodFormal {
		bindings := map[string]types.JavaType{}
		if !f.bindOtherMethodArguments(ctx, params, formals, i, bindings, query, declaration) {
			return ""
		}
		target = bindings[name]
	}
	name, inScope := bareInScopeTypeVarName(ctx, target)
	words, _, err := callbinding.Descriptor(f.Descriptor)
	if !inScope || err != nil || i >= len(words) || !sameSourceDescriptor(ctx, target, words[i]) {
		return ""
	}
	actual := sourceArgumentType(ctx, arg, query)
	if actual == nil || !sameSourceDescriptor(ctx, actual, words[i]) {
		return ""
	}
	if _, variable := types.TypeVariableName(actual); variable || isParameterizedReference(actual) {
		return ""
	}
	return name
}

// comparatorRawArgCast recognizes platform sort and search declarations where a comparator and
// an erased companion operand require an unchecked call.
func (f *FunctionCallExpression) comparatorRawArgCast(i int, funcCtx *class_context.ClassContext) string {
	if !f.IsStatic {
		return ""
	}
	if f.ClassName != "java.util.Arrays" && f.ClassName != "java.util.Collections" {
		return ""
	}
	if f.FunctionName != "sort" && f.FunctionName != "binarySearch" {
		return ""
	}
	if f.FuncType == nil || i < 0 || i >= len(f.FuncType.ParamTypes) {
		return ""
	}
	pt := f.FuncType.ParamTypes[i]
	if pt == nil {
		return ""
	}
	jc, ok := pt.RawType().(*types.JavaClass)
	if !ok || jc.Name != "java.util.Comparator" {
		return ""
	}
	// Keep the functional target of a lambda or a method reference. A raw comparator target erases
	// the SAM argument types.
	if cv, ok := UnpackSoltValue(f.Arguments[i]).(*CustomValue); ok && cv.Flag == "lambda" {
		return ""
	}
	return types.NewJavaClass("java.util.Comparator").String(funcCtx)
}

// comparatorRawReceiverCast recovers an erased view of a wildcard comparator receiver when its
// captured formal cannot accept the bytecode arguments.
func (f *FunctionCallExpression) comparatorRawReceiverCast(funcCtx *class_context.ClassContext) bool {
	if f.IsStatic || f.Object == nil {
		return false
	}
	if f.FunctionName != "compare" || len(f.Arguments) != 2 {
		return false
	}
	// A lambda / method-reference receiver is handled by the dedicated CustomValue branch in renderCall.
	if cv, ok := UnpackSoltValue(f.Object).(*CustomValue); ok && cv.Flag == "lambda" {
		return false
	}
	raw, typeArgs := f.receiverParamTypeArgs(funcCtx)
	if raw != "java.util.Comparator" || len(typeArgs) != 1 {
		return false
	}
	return types.IsWildcardType(typeArgs[0])
}

// collectionAddWildcardReceiverRawCast adapts collection invocations whose erased operand
// cannot convert to the wildcard capture.
func (f *FunctionCallExpression) collectionAddWildcardReceiverRawCast(funcCtx *class_context.ClassContext) string {
	if f.IsStatic || f.Object == nil {
		return ""
	}
	isAddAll := f.FunctionName == "addAll" && funcCtx != nil && funcCtx.RetainUnprovedSource
	if f.FunctionName != "add" && f.FunctionName != "offer" && !isAddAll {
		return ""
	}
	if len(f.Arguments) != 1 || IsNullLiteral(valueUnwrapSlot(f.Arguments[0])) {
		return ""
	}
	if cv, ok := UnpackSoltValue(f.Object).(*CustomValue); ok && cv.Flag == "lambda" {
		return ""
	}
	raw, typeArgs := f.receiverParamTypeArgs(funcCtx)
	if (raw == "" || len(typeArgs) == 0) && funcCtx != nil && funcCtx.RetainUnprovedSource {
		if tvRaw, ok := types.RawClassFQN(f.Object.Type()); ok && funcCtx.IsTypeParam(tvRaw) {
			if boundPT := typeVarParameterizedBound(funcCtx, tvRaw); boundPT != nil {
				raw, typeArgs = boundPT.RawClassName, boundPT.TypeArgs
			}
		}
	}
	if !types.IsJDKIterableFamily(raw) || len(typeArgs) != 1 {
		return ""
	}
	if !types.IsWildcardType(typeArgs[0]) {
		return ""
	}
	if !isAddAll {
		if _, known := lowerCaptureArgument(funcCtx, typeArgs[0], f.Arguments[0]); known {
			return ""
		}
	}
	return raw
}

// wildcardArgInvariantAddCast restores the raw argument view when an invariant element formal
// cannot accept the source wildcard parameterization.
func (f *FunctionCallExpression) wildcardArgInvariantAddCast(i int, funcCtx *class_context.ClassContext) string {
	if f.IsStatic || f.Object == nil {
		return ""
	}
	if i != 0 || (f.FunctionName != "add" && f.FunctionName != "offer") || len(f.Arguments) != 1 {
		return ""
	}
	_, typeArgs := f.receiverParamTypeArgs(funcCtx)
	if len(typeArgs) != 1 || typeArgs[0] == nil {
		return ""
	}
	elemPT, ok := types.AsParameterizedType(typeArgs[0])
	if !ok || elemPT.RawClassName == "" {
		return ""
	}
	for _, ta := range elemPT.TypeArgs {
		if types.IsWildcardType(ta) {
			return "" // receiver element itself is wildcard: the existing raw-receiver helper
		}
	}
	arg := f.Arguments[0]
	if arg == nil || arg.Type() == nil {
		return ""
	}
	argPT, ok := types.AsParameterizedType(arg.Type())
	if !ok || argPT.RawClassName != elemPT.RawClassName {
		return ""
	}
	hasWild := false
	for _, ta := range argPT.TypeArgs {
		if types.IsWildcardType(ta) {
			hasWild = true
			break
		}
	}
	if !hasWild {
		return ""
	}
	if funcCtx != nil {
		return funcCtx.ShortTypeName(elemPT.RawClassName)
	}
	return elemPT.RawClassName
}

// superCtorTypeVarArgCast substitutes the superclass's type arguments into a constructor
// formal and recovers a denotable erased cast.
func (f *FunctionCallExpression) superCtorTypeVarArgCast(i int, funcCtx *class_context.ClassContext) string {

	if funcCtx == nil || funcCtx.SiblingCtorSig == nil || funcCtx.ClassSig == "" {
		return ""
	}
	// Only a super(...) constructor call: invokespecial <init> on the direct superclass.
	if f.FunctionName != "<init>" || !f.IsSpecialInvoke || f.ClassName == "" || f.ClassName != funcCtx.SupperClassName {
		return ""
	}
	if i < 0 || i >= len(f.Arguments) {
		return ""
	}
	superInternal := strings.ReplaceAll(f.ClassName, ".", "/")
	ctorSig, ok := funcCtx.SiblingCtorSig(superInternal, len(f.Arguments))
	if !ok || ctorSig == "" {
		return ""
	}
	_, params, _ := types.ParseMethodSignatureFull(ctorSig, funcCtx)
	if i >= len(params) || params[i] == nil {
		return ""
	}
	pjc, ok := params[i].RawType().(*types.JavaClass)
	if !ok || pjc == nil {
		return ""
	}
	// Map the super ctor param's type-variable name (super's formal name) to the subclass's own type var.
	mapped := f.mapSuperFormalToSubclassTypeVar(pjc.Name, funcCtx)
	if mapped == "" || !funcCtx.IsTypeParam(mapped) {
		return ""
	}
	// Skip when the argument is already the target type variable (no erasure happened).
	if at := UnpackSoltValue(f.Arguments[i]).Type(); at != nil {
		if ajc, ok := at.RawType().(*types.JavaClass); ok && ajc != nil && ajc.Name == mapped {
			return ""
		}
	}
	return mapped
}

// mapSuperFormalToSubclassTypeVar maps a superclass formal type-variable NAME (as it appears in the super
// ctor Signature, e.g. IncidentEdgeSet's `N`) to the subclass's OWN in-scope type variable that the
// subclass binds it to through its `extends Super<...>` clause (e.g. subclass `Sub<N> extends
// IncidentEdgeSet<N>` binds super-N to sub-N). Returns "" when the name is not a super formal, the super
// signature is unavailable, or the bound argument is not a bare subclass type variable.
func (f *FunctionCallExpression) mapSuperFormalToSubclassTypeVar(superFormalName string, funcCtx *class_context.ClassContext) string {
	superInternal := strings.ReplaceAll(f.ClassName, ".", "/")
	if funcCtx.SiblingClassSig == nil {
		return ""
	}
	superSig, _, ok := funcCtx.SiblingClassSig(superInternal)
	if !ok || superSig == "" {
		return ""
	}
	superFormalNames := types.ClassFormalTypeParamNames(superSig)
	idx := -1
	for k, n := range superFormalNames {
		if n == superFormalName {
			idx = k
			break
		}
	}
	if idx < 0 {
		return ""
	}
	sup, ifaces := types.ParseClassSignatureSupers(funcCtx.ClassSig)
	cands := append([]types.JavaType{sup}, ifaces...)
	for _, c := range cands {
		if c == nil {
			continue
		}
		pt, ok := types.AsParameterizedType(c)
		if !ok || pt.RawClassName != f.ClassName {
			continue
		}
		if idx >= len(pt.TypeArgs) || pt.TypeArgs[idx] == nil {
			return ""
		}
		if ajc, ok := pt.TypeArgs[idx].RawType().(*types.JavaClass); ok && ajc != nil {
			return ajc.Name
		}
		return ""
	}
	return ""
}

// erasureNameOf strips a generic type string down to its raw/erased name: "Comparator<? super K>" ->
// "Comparator". Mirrors statements.erasureName (kept local so the values package stays self-contained).
func erasureNameOf(s string) string {
	if i := strings.IndexByte(s, '<'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// isObjectParameterized reports whether a rendered type is a parameterization whose type
// arguments are ALL java.lang.Object. Mirrors statements.isObjectParameterized.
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

// mentionsAnyTypeParamToken reports whether s contains any of typeParams as a whole identifier token
// (so "K" matches in "Comparator<? super K>" but not inside "Komparator"). Empty typeParams -> false.
func mentionsAnyTypeParamToken(s string, typeParams []string) bool {
	if len(typeParams) == 0 {
		return false
	}
	set := make(map[string]bool, len(typeParams))
	for _, tp := range typeParams {
		if tp != "" {
			set[tp] = true
		}
	}
	var tok strings.Builder
	flush := func() bool {
		if tok.Len() == 0 {
			return false
		}
		name := tok.String()
		tok.Reset()
		return set[name]
	}
	for _, r := range s {
		if r == '_' || r == '$' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			tok.WriteRune(r)
			continue
		}
		if flush() {
			return true
		}
	}
	return flush()
}

// resolvedParamType is the unified cross-class generic resolver entry point (the root-cause
// generalization of instantiatedParamType's JDK table and sameClassMethodParamType's same-class /
// identity-one-level paths). It recovers the i-th formal parameter type of a call on a JAR-INTERNAL
// receiver by walking the receiver's generic supertype hierarchy with proper type-argument
// substitution (types.ResolveInstantiatedParamType), so it covers what the special cases miss: a
// non-`this` parameterized receiver (`var0.setCount(objVal)`, var0=`Multiset<E>`), a NON-identity
// supertype mapping (`Sub<X> implements Super<X,String>`), and a DEEP chain (method declared in an
// ancestor class/interface). It runs ADDITIVELY -- only when the JDK-table and same-class paths both
// declined -- so the output is a strict superset of the old behavior. Kill-switch
// legacy optionrestores the special-case-only behavior. Returns nil to keep the erased
// descriptor parameter.
func (f *FunctionCallExpression) resolvedParamType(i int, funcCtx *class_context.ClassContext) types.JavaType {
	if f.IsStatic || f.Object == nil || funcCtx == nil || funcCtx.SiblingClassSig == nil && funcCtx.InvocationMetadata == nil {
		return nil
	}
	provider := func(name string) (string, map[string]string, bool) {
		return invocationSignatureEvidence(funcCtx, name)
	}
	if f.FunctionName == "<init>" {
		// Constructors are declared on the selected owner. Substitute that
		// owner's arguments, but never inherit an ancestor's constructor.
		owner := strings.ReplaceAll(f.ClassName, ".", "/")
		classSig, sig, declared, _ := invocationMethodSignatureEvidence(funcCtx, owner, f.FunctionName, f.Descriptor)
		if !declared && funcCtx.SiblingCtorSig != nil {
			sig, _ = funcCtx.SiblingCtorSig(owner, len(f.Arguments))
		}
		if !methodSignatureAgrees(funcCtx, classSig, sig, f.Descriptor) {
			return nil
		}
		key := class_context.MethodDescKey(f.FunctionName, f.Descriptor)
		provider = func(name string) (string, map[string]string, bool) {
			return classSig, map[string]string{key: sig}, name == owner
		}
		if _, allocation := UnpackSoltValue(f.Object).(*NewExpression); allocation {
			raw, args := f.receiverParamTypeArgs(funcCtx)
			if !sameErasureClassName(raw, f.ClassName) {
				return nil
			}
			return types.ResolveInstantiatedParamType(funcCtx, provider, raw, args, f.FunctionName, f.Descriptor, len(f.Arguments), i)
		}
	}
	// Resolve superclass invokespecial parameters from the parameterized extends clause and the
	// selected superclass declaration.
	if f.IsSpecialInvoke && !f.isCurrentClass(funcCtx) {
		ref, ok := UnpackSoltValue(f.Object).(*JavaRef)
		if !ok || !ref.IsThis {
			return nil
		}
		// The direct superclass fixes the arguments of its own generic
		// ancestors even when it is itself non-generic (`B extends A<String>`
		// makes `class C extends B` resolve A's formals to String), so a class
		// without a generic Signature still enters the hierarchy walk at its
		// erased direct superclass.
		var superRaw string
		var superArgs []types.JavaType
		if funcCtx.ClassSig != "" {
			sup, _ := types.ParseClassSignatureSupers(funcCtx.ClassSig)
			if pt, parameterized := types.AsParameterizedType(sup); parameterized {
				superRaw, superArgs = pt.RawClassName, pt.TypeArgs
			} else if raw, known := types.RawClassFQN(sup); known {
				superRaw = raw
			}
		}
		if superRaw == "" {
			superRaw = strings.ReplaceAll(funcCtx.SupperClassName, "/", ".")
		}
		if superRaw == "" {
			return nil
		}
		return types.ResolveInstantiatedParamType(funcCtx, provider, superRaw, superArgs, f.FunctionName, f.Descriptor, len(f.Arguments), i)
	}
	// Preserve the enclosing arguments of Outer<K>.Member: they are not
	// part of the leaf's TypeArgs. Only original native ownership grants this.
	if receiver := f.lexicalParameterizedReceiver(funcCtx); receiver != nil {
		if param := types.ResolveLexicalReceiverParamType(funcCtx, funcCtx.SiblingClassSig, receiver, f.FunctionName, f.Descriptor, len(f.Arguments), i); param != nil {
			return param
		}
	}
	var recvRaw string
	var recvArgs []types.JavaType
	if ref, ok := UnpackSoltValue(f.Object).(*JavaRef); ok && ref.IsThis {
		// `this` receiver: start at the current class with an IDENTITY type-argument mapping (each class
		// formal mapped to itself), built from the authoritative class Signature so the count always
		// matches the walk's formals. The walk then ascends this class's generic supertypes (covering
		// non-identity edges and deep chains). A non-generic current class still needs to enter the walk:
		// it may extend ArrayList<String> or reach a fixed generic ancestor through raw interfaces.
		if funcCtx.ClassName == "" {
			return nil
		}
		formals := types.ClassFormalTypeParamNames(funcCtx.ClassSig)
		recvRaw = funcCtx.ClassName
		recvArgs = make([]types.JavaType, len(formals))
		for idx, n := range formals {
			recvArgs[idx] = types.NewJavaTypeVariable(n)
		}
	} else {
		// Non-`this` receiver: recover its raw class + actual type args from the receiver value's
		// parameterized static type, or -- when the receiver is a same-class parameterized field whose
		// getfield value carries only the erased descriptor -- from the field's generic Signature. This
		// reuses the exact receiver-type recovery the JDK-table path uses (receiverParamTypeArgs), so a
		// parameterized local (`var0` of `Multiset<E>`) and a same-class field (`this.box` of `Box<E>`)
		// are both handled.
		recvRaw, recvArgs = f.receiverParamTypeArgs(funcCtx)
		// A non-generic receiver can still fix a generic ancestor's arguments,
		// for example LazyStringList -> ProtocolStringList -> List<String>.
		// Keep its raw identity so the hierarchy resolver can cross the plain
		// intermediate interface before it reaches the parameterized edge.
		if recvRaw == "" {
			if raw, ok := types.RawClassFQN(f.Object.Type()); ok {
				recvRaw = raw
			}
		}
	}
	if recvRaw == "" {
		return nil
	}
	return types.ResolveInstantiatedParamType(funcCtx, provider, recvRaw, recvArgs, f.FunctionName, f.Descriptor, len(f.Arguments), i)
}

// genericMethodWitnessArgParamType recovers an in-scope argument type from another operand of
// the same generic invocation.
func (f *FunctionCallExpression) genericMethodWitnessArgParamType(i int, funcCtx *class_context.ClassContext) types.JavaType {
	if funcCtx == nil {
		return nil
	}
	if f.ClassName == "" || i < 0 || i >= len(f.Arguments) {
		return nil
	}
	if f.IsSpecialInvoke && !f.isCurrentClass(funcCtx) {
		return nil // super.m() binds to a supertype declaration -- leave it to other paths.
	}
	// Look up the generic callee signature in the current class or sibling metadata.
	sig := ""
	if f.ClassName == funcCtx.ClassName {
		if sig = funcCtx.MethodSignature(f.FunctionName, len(f.Arguments)); sig == "" {
			sig = funcCtx.MethodSignatureByDesc(f.FunctionName, f.Descriptor)
		}
	} else if funcCtx.SiblingClassSig != nil {
		if _, methodSigs, ok := funcCtx.SiblingClassSig(strings.ReplaceAll(f.ClassName, ".", "/")); ok && methodSigs != nil {
			sig = methodSigs[class_context.MethodDescKey(f.FunctionName, f.Descriptor)]
			if sig == "" {
				sig = methodSigs[class_context.MethodSigKey(f.FunctionName, len(f.Arguments))]
			}
		}
	}
	if sig == "" && funcCtx.RetainUnprovedSource && f.Descriptor != "" && funcCtx.InvocationMetadata != nil {
		_, _, evSig := erasedInvocationDeclaration(funcCtx, strings.ReplaceAll(f.ClassName, ".", "/"), f.FunctionName, f.Descriptor)
		sig = evSig
	}
	if sig == "" {
		return nil
	}
	methodTypeParams := types.ClassFormalTypeParamNames(sig) // reuses the leading `<...>` name parser
	_, params, _ := types.ParseMethodSignatureFull(sig, funcCtx)
	if len(methodTypeParams) == 0 || i >= len(params) || params[i] == nil {
		return nil
	}
	// Formal i must be a bare type variable (or 1-D array of one) declared by the METHOD
	// (not the class -- a class-scope var is already handled by sameClassMethodParamType).
	targetElem := params[i]
	isTargetArray := false
	if targetElem.IsArray() {

		isTargetArray = true
		targetElem = targetElem.ElementType()
		if targetElem == nil || targetElem.IsArray() {
			return nil
		}
	}
	pjc, ok := targetElem.RawType().(*types.JavaClass)
	if !ok || pjc == nil {
		return nil
	}
	tvName := pjc.Name
	isMethodTypeParam := false
	for _, tp := range methodTypeParams {
		if tp == tvName {
			isMethodTypeParam = true
			break
		}
	}
	if !isMethodTypeParam {
		return nil
	}
	// Bind the formal from another operand's matching invariant argument, bare type variable or
	// array element type.
	for j := 0; j < len(params) && j < len(f.Arguments); j++ {
		if j == i || params[j] == nil {
			continue
		}
		var bound types.JavaType
		if params[j].IsArray() && !params[j].ElementType().IsArray() {
			if ejc, okE := params[j].ElementType().RawType().(*types.JavaClass); okE && ejc != nil && ejc.Name == tvName {
				at := UnpackSoltValue(f.Arguments[j]).Type()
				if sf := SourceFieldType(funcCtx, f.Arguments[j]); sf != nil {
					at = sf
				}
				if at != nil && at.IsArray() {
					bound = at.ElementType()
				}
			}
		} else if wjc, ok := params[j].RawType().(*types.JavaClass); ok && wjc != nil && wjc.Name == tvName && !params[j].IsArray() {
			// A bare type-variable witness (`N nodeU`): the argument's whole static type binds tvName.
			bound = UnpackSoltValue(f.Arguments[j]).Type()
			if funcCtx.RetainUnprovedSource {
				if src := retainedSourceValueType(funcCtx, f.Arguments[j]); src != nil {
					bound = src
				}
			}
		} else if wp, ok := types.AsParameterizedType(params[j]); ok {
			pos := -1
			wildVariant := ""
			for k, ta := range wp.TypeArgs {
				if ta == nil {
					continue
				}
				if w, isWild := ta.(*types.JavaWildcardType); isWild {
					if funcCtx.RetainUnprovedSource && w != nil && w.Bound != nil && (w.Variant == "super" || w.Variant == "extends") {
						if bjc, okB := w.Bound.RawType().(*types.JavaClass); okB && bjc != nil && bjc.Name == tvName {
							pos = k
							wildVariant = w.Variant
							break
						}
					}
					continue
				}
				if jc, ok := ta.RawType().(*types.JavaClass); ok && jc != nil && jc.Name == tvName {
					pos = k
					break
				}
			}
			if pos < 0 {
				continue
			}
			at := UnpackSoltValue(f.Arguments[j]).Type()
			if _, isParam := types.AsParameterizedType(at); !isParam {
				if sf := SourceFieldType(funcCtx, f.Arguments[j]); sf != nil {
					at = sf
				} else if funcCtx.RetainUnprovedSource {
					if refArg, isRef := UnpackSoltValue(f.Arguments[j]).(*JavaRef); isRef && refArg != nil && refArg.IsThis && funcCtx.ClassName != "" && len(funcCtx.ClassTypeParams) > 0 {
						cArgs := make([]types.JavaType, len(funcCtx.ClassTypeParams))
						for idx, p := range funcCtx.ClassTypeParams {
							cArgs[idx] = types.NewJavaTypeVariable(p)
						}
						at = types.NewParameterizedType(funcCtx.ClassName, cArgs)
					} else if src := retainedSourceValueType(funcCtx, f.Arguments[j]); src != nil {
						at = src
					}
				}
			}
			if at == nil {
				continue
			}
			ap, ok := types.AsParameterizedType(at)
			if !ok && funcCtx.RetainUnprovedSource {
				if ajc, isJC := at.RawType().(*types.JavaClass); isJC && ajc != nil && funcCtx.IsTypeParam(ajc.Name) {
					if bpt := typeVarParameterizedBound(funcCtx, ajc.Name); bpt != nil {
						at = types.NewParameterizedType(bpt.RawClassName, bpt.TypeArgs)
						ap, ok = bpt, true
					}
				}
			}
			if !ok {
				continue
			}
			if !sameErasureClassName(ap.RawClassName, wp.RawClassName) {
				if funcCtx.InvocationMetadata == nil {
					continue
				}
				wpInternal := strings.ReplaceAll(wp.RawClassName, ".", "/")
				proj, projected := types.ProjectInstantiatedSupertype(funcCtx, at, wpInternal, funcCtx.InvocationMetadata)
				if !projected {
					continue
				}
				ap, ok = types.AsParameterizedType(proj)
				if !ok {
					continue
				}
			}
			if pos >= len(ap.TypeArgs) || ap.TypeArgs[pos] == nil {
				continue
			}
			if wildVariant != "" {
				if aw, isWild := ap.TypeArgs[pos].(*types.JavaWildcardType); isWild && aw != nil && aw.Variant == wildVariant && aw.Bound != nil {
					bound = aw.Bound
				}
			} else {
				bound = ap.TypeArgs[pos]
			}
		} else if funcCtx.RetainUnprovedSource && !params[j].IsArray() {
			// A bare method type-variable formal whose declared bound is a
			// parameterized type mentioning tvName (e.g. `<K, V, M extends Map<K, V>>
			// void put(M map, K key, V value)`) can bind tvName from an argument
			// whose type (or caller type-variable upper bound) satisfies that
			// parameterized bound.
			if mjc, okM := params[j].RawType().(*types.JavaClass); okM && mjc != nil && slices.Contains(methodTypeParams, mjc.Name) {
				for _, mBound := range types.DeclaredFormalTypeParamBounds(sig)[mjc.Name] {
					wp, okWP := types.AsParameterizedType(mBound)
					if !okWP || wp == nil {
						continue
					}
					pos := -1
					for k, ta := range wp.TypeArgs {
						if ta == nil {
							continue
						}
						if jc, okTA := ta.RawType().(*types.JavaClass); okTA && jc != nil && jc.Name == tvName {
							pos = k
							break
						}
					}
					if pos < 0 {
						continue
					}
					at := UnpackSoltValue(f.Arguments[j]).Type()
					if at == nil {
						continue
					}
					ap, okAP := types.AsParameterizedType(at)
					if !okAP {
						if ajc, isJC := at.RawType().(*types.JavaClass); isJC && ajc != nil && funcCtx.IsTypeParam(ajc.Name) {
							if bpt := typeVarParameterizedBound(funcCtx, ajc.Name); bpt != nil {
								at = types.NewParameterizedType(bpt.RawClassName, bpt.TypeArgs)
								ap, okAP = bpt, true
							}
						}
					}
					if !okAP || ap == nil {
						continue
					}
					if !sameErasureClassName(ap.RawClassName, wp.RawClassName) {
						if funcCtx.InvocationMetadata == nil {
							continue
						}
						wpInternal := strings.ReplaceAll(wp.RawClassName, ".", "/")
						proj, projected := types.ProjectInstantiatedSupertype(funcCtx, at, wpInternal, funcCtx.InvocationMetadata)
						if !projected {
							continue
						}
						ap, okAP = types.AsParameterizedType(proj)
						if !okAP || ap == nil {
							continue
						}
					}
					if pos < len(ap.TypeArgs) && ap.TypeArgs[pos] != nil {
						bound = ap.TypeArgs[pos]
						break
					}
				}
			}
		}
		if bound == nil {
			continue
		}
		bjc, ok := bound.RawType().(*types.JavaClass)
		if !ok || bjc == nil || !funcCtx.IsTypeParam(bjc.Name) {
			continue
		}
		if isTargetArray {
			arrBound := types.NewJavaArrayType(bound)
			argI := UnpackSoltValue(f.Arguments[i]).Type()
			if sf := SourceFieldType(funcCtx, f.Arguments[i]); sf != nil {
				argI = sf
			}
			if argI == nil || !argI.IsArray() || argI.String(funcCtx) == arrBound.String(funcCtx) {
				return nil
			}
			return arrBound
		}
		return bound
	}
	return nil
}

// typeArgVar extracts the referenced TYPE VARIABLE from a type argument, unwrapping a `? super X` /
// `? extends X` wildcard down to its bound: it returns the bound's JavaType, the variable name, and ok.
// A bare type variable argument returns itself. Anything else (concrete class, unbounded `?`, nested
// parameterization) returns ok=false. The bare *JavaWildcardType is asserted BEFORE RawType because a
// wildcard embeds a nil JavaType whose RawType panics (see isWildcardType).
func typeArgVar(ta types.JavaType) (types.JavaType, string, bool) {
	if ta == nil {
		return nil, "", false
	}
	if w, ok := ta.(*types.JavaWildcardType); ok {
		if w.Bound == nil {
			return nil, "", false
		}
		if jc, ok := w.Bound.RawType().(*types.JavaClass); ok && jc != nil {
			return w.Bound, jc.Name, true
		}
		return nil, "", false
	}
	raw := ta.RawType()
	if raw == nil {
		return nil, "", false
	}
	if w, ok := raw.(*types.JavaWildcardType); ok {
		if w.Bound == nil {
			return nil, "", false
		}
		if jc, ok := w.Bound.RawType().(*types.JavaClass); ok && jc != nil {
			return w.Bound, jc.Name, true
		}
		return nil, "", false
	}
	if jc, ok := raw.(*types.JavaClass); ok && jc != nil {
		return ta, jc.Name, true
	}
	return nil, "", false
}

// varargsTypeVarArrayArgParamType uses other operands to recover a generic varargs element
// type when the trailing array arrives erased.
func (f *FunctionCallExpression) varargsTypeVarArrayArgParamType(i int, funcCtx *class_context.ClassContext) types.JavaType {
	if funcCtx == nil {
		return nil
	}
	if f.ClassName == "" || i < 0 || i >= len(f.Arguments) || i != len(f.Arguments)-1 {
		return nil // varargs is always the trailing formal.
	}
	if f.IsSpecialInvoke && !f.isCurrentClass(funcCtx) {
		return nil
	}
	// The argument must itself be a reference array (the un-cast Object[] javac rejects).
	at := UnpackSoltValue(f.Arguments[i]).Type()
	if at == nil || !at.IsArray() {
		return nil
	}
	sig := ""
	if f.ClassName == funcCtx.ClassName {
		if sig = funcCtx.MethodSignature(f.FunctionName, len(f.Arguments)); sig == "" {
			sig = funcCtx.MethodSignatureByDesc(f.FunctionName, f.Descriptor)
		}
	} else if funcCtx.SiblingClassSig != nil {
		if _, methodSigs, ok := funcCtx.SiblingClassSig(strings.ReplaceAll(f.ClassName, ".", "/")); ok && methodSigs != nil {
			sig = methodSigs[class_context.MethodSigKey(f.FunctionName, len(f.Arguments))]
		}
	}
	if sig == "" {
		return nil
	}
	methodTypeParams := types.ClassFormalTypeParamNames(sig)
	_, params, _ := types.ParseMethodSignatureFull(sig, funcCtx)
	if len(methodTypeParams) == 0 || i >= len(params) || params[i] == nil || !params[i].IsArray() {
		return nil
	}
	arr, ok := params[i].RawType().(*types.JavaArrayType)
	if !ok || arr == nil || arr.JavaType == nil {
		return nil
	}
	elemJc, ok := arr.JavaType.RawType().(*types.JavaClass)
	if !ok || elemJc == nil {
		return nil
	}
	tvName := elemJc.Name
	isMethodTypeParam := false
	for _, tp := range methodTypeParams {
		if tp == tvName {
			isMethodTypeParam = true
			break
		}
	}
	if !isMethodTypeParam {
		return nil
	}
	// Infer tvName from a witness formal j (parameterized, its type arg is tvName -- bare or wildcard
	// bounded) whose actual argument pins tvName to an in-scope type variable.
	for j := 0; j < len(params) && j < len(f.Arguments); j++ {
		if j == i || params[j] == nil {
			continue
		}
		wp, ok := types.AsParameterizedType(params[j])
		if !ok {
			continue
		}
		pos := -1
		for k, ta := range wp.TypeArgs {
			if _, nm, ok := typeArgVar(ta); ok && nm == tvName {
				pos = k
				break
			}
		}
		if pos < 0 {
			continue
		}
		aj := UnpackSoltValue(f.Arguments[j]).Type()
		if _, okp := types.AsParameterizedType(aj); !okp {
			// Recover the field's Signature before using its type arguments as inference constraints.
			if rec := RecoverThisFieldInstantiatedType(funcCtx, f.Arguments[j]); rec != nil {
				aj = rec
			}
		}
		if aj == nil {
			continue
		}
		ap, ok := types.AsParameterizedType(aj)
		if !ok || ap.RawClassName != wp.RawClassName || pos >= len(ap.TypeArgs) {
			continue
		}
		boundType, boundName, ok := typeArgVar(ap.TypeArgs[pos])
		if !ok || boundType == nil || !funcCtx.IsTypeParam(boundName) {
			continue
		}
		return types.NewJavaArrayType(boundType) // Ecaller[]
	}
	return nil
}

// typeVarElemArrayArgCast reports whether the synthesized `(E[])(arg)` cast should be emitted for an
// argument whose recovered formal type is a reference ARRAY of an IN-SCOPE type variable (`E[]`) while the
// ARGUMENT is itself a reference array of a different element type (e.g. Object[]). The (ok1 && ok2)
// class-vs-class branch never fires here because JavaArrayType.RawType() is not a *JavaClass. Companion to
// varargsTypeVarArrayArgParamType..
// thisCtorTypeVarArrayParamType recovers the i-th formal of a same-class this(...) call when that
// formal is a class type-variable array (`K[]`) so typeVarElemArrayArgCast can re-emit `(K[])`.
// Arity-keyed ConstructorSignature drops MultiKey(K,K) vs MultiKey(K[],boolean); the descriptor
// is unique..
func (f *FunctionCallExpression) thisCtorTypeVarArrayParamType(i int, funcCtx *class_context.ClassContext) types.JavaType {
	if funcCtx == nil {
		return nil
	}
	if f.FunctionName != "<init>" || f.ClassName != funcCtx.ClassName || f.Descriptor == "" {
		return nil
	}
	// Restrict this cast to constructor delegation where the class formal is in scope.
	if ref, ok := UnpackSoltValue(f.Object).(*JavaRef); !ok || !ref.IsThis {
		return nil
	}
	if i < 0 || i >= len(f.Arguments) {
		return nil
	}
	at := UnpackSoltValue(f.Arguments[i]).Type()
	if at == nil || !at.IsArray() {
		return nil
	}
	pt := ctorFormalAt(funcCtx, f.Descriptor, len(f.Arguments), i)
	if pt == nil || !pt.IsArray() {
		return nil
	}
	arr, ok := pt.RawType().(*types.JavaArrayType)
	if !ok || arr == nil || arr.JavaType == nil {
		return nil
	}
	elem, ok := arr.JavaType.RawType().(*types.JavaClass)
	if !ok || elem == nil || !funcCtx.IsTypeParam(elem.Name) {
		return nil
	}
	return pt
}

// ctorFormalAt recovers the i-th formal of a same-class <init> call, aligning a non-static
// inner class's Signature (which omits synthetic this$0) onto the descriptor argument list
// by a leading offset. Argument 0 of an inner ctor is the enclosing instance and is never
// returned. Kill-switch is the caller's (thisCtorTypeVarArgCast / thisCtorTypeVarArrayParamType).
func ctorFormalAt(funcCtx *class_context.ClassContext, descriptor string, argc, i int) types.JavaType {
	if funcCtx == nil || i < 0 || argc <= 0 {
		return nil
	}
	sig := ""
	if descriptor != "" {
		sig = funcCtx.ConstructorSignatureByDesc(descriptor)
	}
	if sig == "" {
		sig = funcCtx.ConstructorSignature(argc)
	}
	if sig == "" {
		return nil
	}
	_, params, _ := types.ParseMethodSignatureFull(sig, funcCtx)
	if len(params) == 0 {
		return nil
	}
	offset := 0
	if argc > len(params) {
		offset = argc - len(params)
	}
	if i < offset {
		return nil
	}
	j := i - offset
	if j >= len(params) || params[j] == nil {
		return nil
	}
	return params[j]
}

func (f *FunctionCallExpression) typeVarElemArrayArgCast(argType types.JavaType, resolvedGeneric bool, arg JavaValue, funcCtx *class_context.ClassContext) bool {

	if !resolvedGeneric || argType == nil || arg == nil || funcCtx == nil || !argType.IsArray() {
		return false
	}
	arr, ok := argType.RawType().(*types.JavaArrayType)
	if !ok || arr == nil || arr.JavaType == nil {
		return false
	}
	elem, ok := arr.JavaType.RawType().(*types.JavaClass)
	if !ok || elem == nil || !funcCtx.IsTypeParam(elem.Name) {
		return false
	}
	at := arg.Type()
	if at == nil || !at.IsArray() {
		return false
	}
	wantStr := argType.String(funcCtx)
	if at.String(funcCtx) == wantStr {
		return false
	}
	if sf := SourceFieldType(funcCtx, arg); sf != nil && sf.String(funcCtx) == wantStr {
		return false
	}
	return true
}

// isCurrentClass reports whether the call's target class is the class currently being rendered.
// Used to tell a private same-class invokespecial (`this.m()`) from a super call (`super.m()`).
func (f *FunctionCallExpression) isCurrentClass(funcCtx *class_context.ClassContext) bool {
	return funcCtx != nil && f.ClassName == funcCtx.ClassName
}

// interfaceDefaultSuperQualifier returns the denotable qualifier `Iface` to render an interface-default
// super call as `Iface.super.m()`, or "" when the call is an ordinary superclass `super.m()`. A
// `super.m()` invokespecial (receiver `this`, target class != current class, not <init>) targets EITHER
// the direct superclass OR a directly-implemented interface's default method; javac spells the latter
// `Iface.super.m()`, and a bare `super.m()` there resolves against the superclass (which does not
// declare the method) -> "cannot find symbol". The target is confirmed to be a DIRECT interface of the
// current class (never the superclass) via SiblingSuperTypes, whose first entry is the super_class and
// the rest are the direct interfaces. Returns "" (ordinary super) when the resolver is unavailable, the
// current class is not found, or the target is the superclass / not among the direct interfaces, so the
// legacy `super.m()` rendering is preserved for every non-interface-default case. Kill-switch:
// legacy option.
func (f *FunctionCallExpression) interfaceDefaultSuperQualifier(funcCtx *class_context.ClassContext) string {
	if funcCtx == nil || funcCtx.SiblingSuperTypes == nil {
		return ""
	}
	// An ordinary superclass super-call: the target class IS the superclass. Leave as bare `super.`.
	if f.ClassName == funcCtx.SupperClassName {
		return ""
	}
	supers, ok := funcCtx.SiblingSuperTypes(strings.ReplaceAll(funcCtx.ClassName, ".", "/"))
	if !ok || len(supers) < 2 {
		return ""
	}
	target := strings.ReplaceAll(f.ClassName, ".", "/")
	// supers[0] is the super_class; supers[1:] are the direct interfaces. Only a direct interface target
	// is an interface-default super call.
	for _, iface := range supers[1:] {
		if iface == target {
			return funcCtx.ShortTypeName(f.ClassName)
		}
	}
	return ""
}

func (f *FunctionCallExpression) IsSupperConstructorInvoke(funcCtx *class_context.ClassContext) bool {
	if f.FunctionName == "<init>" && f.ClassName == funcCtx.SupperClassName {
		return true
	}
	return false
}
func (f *FunctionCallExpression) ArgumentString(funcCtx *class_context.ClassContext) string {
	return strings.Join(f.ArgumentStrings(funcCtx), ",")
}

// suppressTypeVarArgCast reports whether the synthesized argument cast `(expect)(arg)` should be
// dropped because the argument's static type is a bare in-scope type variable (Bug AH arg-side).
// A type-variable-typed value is erased to its bound in bytecode and is therefore pushed onto the
// stack WITHOUT a checkcast, so the descriptor parameter type (the erased bound, e.g. Comparable for
// `<C extends Comparable>`) differs from the argument's source type (the type variable C) purely
// through erasure - never through an explicit source cast (which would have changed the argument's
// static type away from the type variable). Emitting `(Comparable)(cVar)` is then a spurious upcast
// that javac rejects once it binds the call to the more specific generic signature
// ("incompatible types: Comparable cannot be converted to C"; same for Object->K/E/V/N/T). The cast
// is suppressed only when the EXPECTED parameter type is a concrete class (not itself a type
// variable), so a genuine `<X> m(X)`-style mismatch keeps its cast. Kill-switch:
// legacy option.
func suppressTypeVarArgCast(funcCtx *class_context.ClassContext, argRaw, expectRaw *types.JavaClass) bool {

	if funcCtx == nil || argRaw == nil || expectRaw == nil {
		return false
	}
	if !funcCtx.IsTypeParam(argRaw.Name) {
		return false
	}
	if funcCtx.IsTypeParam(expectRaw.Name) {
		return false
	}
	return true
}

// typeVarArrayArgCast reports whether the i-th argument needs a synthesized `(T)` cast because a
// generic resolver recovered the formal as a denotable, in-scope type VARIABLE while the argument is a
// reference ARRAY. The normal class-vs-class arg-cast branch cannot reach this case: an array type's
// RawType() is *JavaArrayType, not *JavaClass, so the (ok1 && ok2) gate is false and the array argument
// renders bare. A reference array is never directly assignable to a bare type variable in source (it is
// a widening to the variable's Object bound, which javac re-checks against the variable), so the source
// carried an unchecked `(T)` cast; re-emitting it is behaviour-preserving (the bytecode already stored
// the array into the erased-to-Object parameter). Tightly gated:
//   - ok1: the formal was recovered as a *JavaClass (a bare type-variable reference like `T`/`E`), not
//     an array/parameterized/concrete type (an array-typed formal would mean T was instantiated to an
//     array and the bare argument is already correct);
//   - resolvedGeneric: only when one of the generic resolvers recovered the instantiated parameter
//     (never on a raw descriptor Object param, which would over-cast plain Object[] args);
//   - the recovered name is a type parameter in the CURRENT scope (so `(T)` is denotable and compiles);
//   - the argument's static type is an array.
//
// =1.
func (f *FunctionCallExpression) typeVarArrayArgCast(ok1, resolvedGeneric bool, expect *types.JavaClass, arg JavaValue, funcCtx *class_context.ClassContext) bool {

	if !ok1 || !resolvedGeneric || expect == nil || funcCtx == nil || arg == nil {
		return false
	}
	if expect.Name == "java.lang.Object" || !funcCtx.IsTypeParam(expect.Name) {
		return false
	}
	at := arg.Type()
	return at != nil && at.IsArray()
}

// arrayParamRefArgCast recognizes a reference argument that needs an explicit array
// conversion.
func arrayParamRefArgCast(argType types.JavaType, arg JavaValue, funcCtx *class_context.ClassContext) bool {

	if argType == nil || arg == nil || !argType.IsArray() {
		return false
	}
	at := arg.Type()
	if at == nil || at.IsArray() {
		return false
	}
	ajc, ok := at.RawType().(*types.JavaClass)
	if !ok || ajc == nil {
		return false // primitive / parameterized / other: not this null-Object shape.
	}
	return ajc.Name == "java.lang.Object"
}

// resolvedParameterizedArgCast uses the resolved generic formal when the operand's erased
// source type cannot supply it implicitly.
func resolvedParameterizedArgCast(funcCtx *class_context.ClassContext, argType types.JavaType, resolvedGeneric, lowerBound bool, arg JavaValue) bool {
	if funcCtx == nil {
		return false
	}
	if !resolvedGeneric || argType == nil || arg == nil {
		return false
	}
	pt, ok := types.AsParameterizedType(argType)
	if !ok || pt.RawClassName == "" || pt.RawClassName == "java.lang.Object" {
		return false
	}
	at := arg.Type()
	if at == nil {
		return false
	}
	ajc, ok := at.RawType().(*types.JavaClass)
	if !ok || ajc == nil {
		return false // array / primitive / parameterized argument: not this case.
	}
	if ajc.Name == pt.RawClassName {
		// A raw X is unchecked-convertible to X<A>, but it cannot be fed directly to the captured
		// parameter of `? super X<A>`. The resolver proved that this formal is that exact lower
		// bound, so restore the erased `(X<A>)` cast. An ordinary concrete X<A> parameter keeps the
		// legacy no-cast path below.
		if lowerBound {
			return true
		}
		// A Class wildcard capture may need an unchecked Class<L> conversion. Preserve the recovered
		// formal when its type variable is in scope.
		if pt.RawClassName == "java.lang.Class" && len(pt.TypeArgs) == 1 {
			if tvJC, isJC := pt.TypeArgs[0].RawType().(*types.JavaClass); isJC && funcCtx.IsTypeParam(tvJC.Name) {
				return true
			}
		}
		return false // The erased types agree.
	}
	if funcCtx.IsTypeParam(ajc.Name) {
		return false // bare in-scope type variable argument: casting to a concrete parameterization is a spurious over-cast.
	}
	return true
}

// retainedErasedParamArgRawBridge detects a same-erasure operand whose static
// source type is an erased or partially-erased parameterization (such as
// `Function<Object, Object>` or `BiFunction<Object, Void, Object>`) or a
// non-generic subtype with fixed all-Object supertype parameters (such as
// `Properties` -> `Map<Object, Object>`) passed to a recovered parameterized
// formal with non-trivial arguments (such as `Function<? super V, ? extends R>`
// or `Map<? extends String, ? extends String>`). Because generic arguments are
// invariant, Java rejects direct assignment; casting through the shared raw
// erasure restores unchecked convertibility at zero runtime checkcast cost.
// Strictly RetainUnprovedSource.
func retainedErasedParamArgRawBridge(funcCtx *class_context.ClassContext, argType types.JavaType, resolvedGeneric bool, arg JavaValue) string {
	if funcCtx == nil || !funcCtx.RetainUnprovedSource || !resolvedGeneric || argType == nil || arg == nil {
		return ""
	}
	pt, ok := types.AsParameterizedType(argType)
	if !ok || pt == nil || pt.RawClassName == "" || pt.RawClassName == "java.lang.Object" || len(pt.TypeArgs) == 0 {
		return ""
	}
	needsBridge := false
	for _, ta := range pt.TypeArgs {
		if ta == nil {
			continue
		}
		if isJavaLangObjectType(ta) {
			continue
		}
		if wc, isWC := ta.(*types.JavaWildcardType); isWC && (wc.Variant == "?" || wc.Variant == "") && wc.Bound == nil {
			continue
		}
		needsBridge = true
		break
	}
	if !needsBridge {
		return ""
	}
	srcType := arg.Type()
	if ref, isRef := UnpackSoltValue(arg).(*JavaRef); isRef && ref != nil && ref.WebDeclType != nil {
		srcType = ref.WebDeclType
	}
	if apt, okA := types.AsParameterizedType(srcType); okA && apt != nil {
		if apt.RawClassName != pt.RawClassName || len(apt.TypeArgs) == 0 || len(apt.TypeArgs) != len(pt.TypeArgs) {
			return ""
		}
		hasErasedMismatch := false
		for idx, ta := range apt.TypeArgs {
			if isJavaLangObjectType(ta) {
				pta := pt.TypeArgs[idx]
				if pta != nil && !isJavaLangObjectType(pta) {
					if wc, isWC := pta.(*types.JavaWildcardType); !isWC || ((wc.Variant != "?" && wc.Variant != "") || wc.Bound != nil) {
						hasErasedMismatch = true
					}
				}
				continue
			}
			// Non-Object concrete type arg in operand must agree on raw class with formal.
			if rA, ok1 := types.RawClassFQN(ta); !ok1 || rA == "" {
				return ""
			} else if rP, ok2 := types.RawClassFQN(pt.TypeArgs[idx]); ok2 && rP != "" && rA != rP {
				return ""
			}
		}
		if !hasErasedMismatch || apt.String(funcCtx) == pt.String(funcCtx) {
			return ""
		}
		return types.NewJavaClass(pt.RawClassName).String(funcCtx)
	}
	if srcType != nil && !srcType.IsArray() {
		if rawSrc, okRaw := types.RawClassFQN(srcType); okRaw && isNonGenericFixedObjectSubtype(funcCtx, rawSrc, pt.RawClassName) {
			return types.NewJavaClass(pt.RawClassName).String(funcCtx)
		}
	}
	return ""
}

// calleeParamIsErasedTypeVar identifies an erased formal whose source
// type remains a variable. Casting an operand to its descriptor bound can
// discard the type information the invocation needs for inference.
func (f *FunctionCallExpression) calleeParamIsErasedTypeVar(i int, funcCtx *class_context.ClassContext) bool {
	if funcCtx == nil || funcCtx.SiblingClassSig == nil {
		return false
	}
	internal := strings.ReplaceAll(f.ClassName, ".", "/")
	classSig, methodSigs, ok := funcCtx.SiblingClassSig(internal)
	// Constructor signatures are indexed separately. Recover the constructor's formals from its
	// own Signature attribute.
	if f.FunctionName == "<init>" && funcCtx.SiblingCtorSig != nil {
		if ctorSig, ctorOk := funcCtx.SiblingCtorSig(internal, len(f.Arguments)); ctorOk && ctorSig != "" {
			return f.methodParamIsTypeVar(ctorSig, classSig, i, funcCtx)
		}
	}
	if !ok && funcCtx.SiblingSuperTypes == nil && funcCtx.InvocationMetadata == nil {
		return false
	}
	// The descriptor distinguishes same-arity overloads.
	sig := ""

	sig = methodSigs[class_context.MethodDescKey(f.FunctionName, f.Descriptor)]

	if sig == "" {
		sig = methodSigs[class_context.MethodSigKey(f.FunctionName, len(f.Arguments))]
	}
	if sig != "" {
		return f.methodParamIsTypeVar(sig, classSig, i, funcCtx)
	}
	if f.FunctionName == "<init>" {
		return false
	}
	// If the class itself declares this exact descriptor without a generic Signature,
	// do not borrow an ancestor's type-variable parameter.
	if _, declared := methodSigs[class_context.MethodDescKey(f.FunctionName, f.Descriptor)]; declared {
		return false
	}
	return f.inheritedCalleeParamIsErasedTypeVar(internal, classSig, i, funcCtx)
}

// inheritedCalleeParamIsErasedTypeVar walks superclasses (and superinterfaces for
// non-static calls) of a jar-internal callee to find the declaring generic ancestor
// of an inherited method whose i-th formal parameter is a type variable.
func (f *FunctionCallExpression) inheritedCalleeParamIsErasedTypeVar(startInternal, startClassSig string, i int, funcCtx *class_context.ClassContext) bool {
	if funcCtx == nil || funcCtx.SiblingClassSig == nil {
		return false
	}
	enqueueParents := func(curInternal, curSig string, visited map[string]bool, queue *[]string) {
		add := func(parent string) {
			parent = strings.ReplaceAll(parent, ".", "/")
			if parent == "" || parent == "java/lang/Object" || visited[parent] {
				return
			}
			// Static methods are inherited along the superclass chain only, never from interfaces.
			if f.IsStatic && funcCtx.InvocationMetadata != nil {
				if meta, known := funcCtx.InvocationMetadata(parent); known && meta.IsInterface {
					return
				}
			}
			visited[parent] = true
			*queue = append(*queue, parent)
		}
		if curSig != "" {
			sup, ifaces := types.ParseClassSignatureSupers(curSig)
			if sup != nil {
				if raw, ok := types.RawClassFQN(sup); ok {
					add(raw)
				}
			}
			if !f.IsStatic {
				for _, iface := range ifaces {
					if raw, ok := types.RawClassFQN(iface); ok {
						add(raw)
					}
				}
			}
		}
		if funcCtx.InvocationMetadata != nil {
			if meta, known := funcCtx.InvocationMetadata(curInternal); known {
				for _, parent := range meta.Parents {
					add(parent)
				}
			}
		}
		if !f.IsStatic && funcCtx.SiblingSuperTypes != nil {
			parents, _ := funcCtx.SiblingSuperTypes(curInternal)
			for _, parent := range parents {
				add(parent)
			}
		}
	}
	visited := map[string]bool{startInternal: true}
	var queue []string
	enqueueParents(startInternal, startClassSig, visited, &queue)
	descKey := class_context.MethodDescKey(f.FunctionName, f.Descriptor)
	arityKey := class_context.MethodSigKey(f.FunctionName, len(f.Arguments))
	for len(queue) > 0 && len(visited) <= 4096 {
		if funcCtx.Work != nil && funcCtx.Work.Charge(workbudget.CounterGraphScans, 1) != nil {
			return false
		}
		cur := queue[0]
		queue = queue[1:]
		ancClassSig, ancMethods, ok := funcCtx.SiblingClassSig(cur)
		if !ok {
			enqueueParents(cur, "", visited, &queue)
			continue
		}
		if ancMethods != nil {
			if ancSig, declared := ancMethods[descKey]; declared {
				if ancSig != "" && f.methodParamIsTypeVar(ancSig, ancClassSig, i, funcCtx) {
					return true
				}
				continue
			}
			if ancSig := ancMethods[arityKey]; ancSig != "" {
				if f.methodParamIsTypeVar(ancSig, ancClassSig, i, funcCtx) {
					return true
				}
				continue
			}
		}
		enqueueParents(cur, ancClassSig, visited, &queue)
	}
	return false
}

// methodParamIsTypeVar identifies a variable owned by the method or declaring class. A
// descriptor-bound cast can otherwise erase an intersection needed by inference.
func (f *FunctionCallExpression) methodParamIsTypeVar(sig, classSig string, i int, funcCtx *class_context.ClassContext) bool {
	_, params, _ := types.ParseMethodSignatureFull(sig, funcCtx)
	if i < 0 || i >= len(params) || params[i] == nil {
		return false
	}
	raw, ok := params[i].RawType().(*types.JavaClass)
	if !ok {
		return false
	}
	name := raw.Name
	for _, n := range types.MethodFormalTypeParamNames(sig) {
		if n == name {
			return true
		}
	}
	for _, n := range types.ClassFormalTypeParamNames(classSig) {
		if n == name {
			return true
		}
	}
	return false
}

// calleeParamReferencesMethodTypeVar reports whether parameter i of the callee's
// declared (or inherited) generic signature is a parameterized type containing a
// method type variable (e.g. `Creator<?, R, ?, S>`) while the actual argument is
// already a proven subtype of the raw formal. Emitting a raw widening cast to the
// erased descriptor class would strip the argument's inherited type arguments and
// break javac's type-variable inference for R and S.
func (f *FunctionCallExpression) calleeParamReferencesMethodTypeVar(i int, actual, expect *types.JavaClass, funcCtx *class_context.ClassContext) bool {
	if funcCtx == nil || !funcCtx.RetainUnprovedSource || funcCtx.SiblingClassSig == nil ||
		actual == nil || expect == nil || f.FunctionName == "<init>" ||
		!provenOverloadWidening(actual.Name, expect.Name, funcCtx) {
		return false
	}
	sig := f.lookupCalleeGenericMethodSig(funcCtx)
	if sig == "" {
		return false
	}
	methodFormals := types.MethodFormalTypeParamNames(sig)
	if len(methodFormals) == 0 {
		return false
	}
	formalSet := make(map[string]bool, len(methodFormals))
	for _, n := range methodFormals {
		formalSet[n] = true
	}
	_, params, _ := types.ParseMethodSignatureFull(sig, funcCtx)
	if i < 0 || i >= len(params) || params[i] == nil {
		return false
	}
	if _, isParam := types.AsParameterizedType(params[i]); !isParam {
		return false
	}
	return typeContainsFormal(params[i], formalSet, 0)
}

func (f *FunctionCallExpression) lookupCalleeGenericMethodSig(funcCtx *class_context.ClassContext) string {
	if funcCtx == nil || funcCtx.SiblingClassSig == nil || f.ClassName == "" {
		return ""
	}
	descKey := class_context.MethodDescKey(f.FunctionName, f.Descriptor)
	arityKey := class_context.MethodSigKey(f.FunctionName, len(f.Arguments))
	start := strings.ReplaceAll(f.ClassName, ".", "/")
	visited := map[string]bool{start: true}
	queue := []string{start}
	for len(queue) > 0 && len(visited) <= 256 {
		if funcCtx.Work != nil && funcCtx.Work.Charge(workbudget.CounterGraphScans, 1) != nil {
			return ""
		}
		cur := queue[0]
		queue = queue[1:]
		cs, methods, ok := funcCtx.SiblingClassSig(cur)
		if ok && methods != nil {
			if s, declared := methods[descKey]; declared {
				return s
			}
			if s := methods[arityKey]; s != "" {
				return s
			}
		}
		add := func(parent string) {
			parent = strings.ReplaceAll(parent, ".", "/")
			if parent == "" || parent == "java/lang/Object" || visited[parent] {
				return
			}
			if f.IsStatic && funcCtx.InvocationMetadata != nil {
				if meta, known := funcCtx.InvocationMetadata(parent); known && meta.IsInterface {
					return
				}
			}
			visited[parent] = true
			queue = append(queue, parent)
		}
		if cs != "" {
			sup, ifaces := types.ParseClassSignatureSupers(cs)
			if sup != nil {
				if raw, rok := types.RawClassFQN(sup); rok {
					add(raw)
				}
			}
			if !f.IsStatic {
				for _, iface := range ifaces {
					if raw, rok := types.RawClassFQN(iface); rok {
						add(raw)
					}
				}
			}
		}
		if funcCtx.InvocationMetadata != nil {
			if meta, known := funcCtx.InvocationMetadata(cur); known {
				for _, parent := range meta.Parents {
					add(parent)
				}
			}
		}
	}
	return ""
}

func typeContainsFormal(t types.JavaType, formals map[string]bool, depth int) bool {
	if t == nil || depth > 16 {
		return false
	}
	if name, ok := types.TypeVariableName(t); ok && formals[name] {
		return true
	}
	if wt, ok := t.(*types.JavaWildcardType); ok && wt != nil {
		return typeContainsFormal(wt.Bound, formals, depth+1)
	}
	if t.IsArray() {
		return typeContainsFormal(t.ElementType(), formals, depth+1)
	}
	if pt, ok := types.AsParameterizedType(t); ok && pt != nil {
		for _, ta := range pt.TypeArgs {
			if typeContainsFormal(ta, formals, depth+1) {
				return true
			}
		}
		return false
	}
	if jc, ok := t.RawType().(*types.JavaClass); ok && jc != nil && formals[jc.Name] {
		return true
	}
	return false
}

// superCtorArgMatchesSuperTypeArg reports whether a direct `super(...)` call
// argument already has the exact concrete class bound to a superclass type
// argument in the subclass's `extends Super<Concrete>` clause (when no competing
// superclass constructor overload exists). Widening such an argument up to the
// erased descriptor bound (e.g. `super((JavaFileManager)(var1))` for
// `ForwardingJavaFileManager<StandardJavaFileManager>`) breaks javac compilation.
func (f *FunctionCallExpression) superCtorArgMatchesSuperTypeArg(actual, expect *types.JavaClass, funcCtx *class_context.ClassContext) bool {
	if funcCtx == nil || !funcCtx.RetainUnprovedSource || funcCtx.ClassSig == "" ||
		actual == nil || expect == nil || actual.Name == "java.lang.Object" || actual.Name == expect.Name ||
		f.FunctionName != "<init>" || !f.IsSpecialInvoke || f.ClassName == "" || f.ClassName != funcCtx.SupperClassName {
		return false
	}
	if f.overloadFamilyProof(funcCtx) == overloadCompete {
		return false
	}
	sup, _ := types.ParseClassSignatureSupers(funcCtx.ClassSig)
	pt, ok := types.AsParameterizedType(sup)
	if !ok || pt == nil || !sameErasureClassName(pt.RawClassName, f.ClassName) || len(pt.TypeArgs) == 0 {
		return false
	}
	for _, ta := range pt.TypeArgs {
		if ta == nil || types.IsWildcardType(ta) {
			continue
		}
		if raw, rok := types.RawClassFQN(ta); rok && sameErasureClassName(raw, actual.Name) {
			return true
		}
	}
	return false
}

// jdkCalleeParamIsErasedTypeVar recognizes platform formals whose non-Object erasure can
// introduce a spurious argument cast.
func jdkCalleeParamIsErasedTypeVar(className, method string, paramIndex, argc int, paramType types.JavaType, funcCtx *class_context.ClassContext) bool {
	if paramType == nil {
		return false
	}
	raw, ok := paramType.RawType().(*types.JavaClass)
	if !ok || raw == nil || raw.Name != "java.lang.Enum" {
		return false
	}
	if method == "compareTo" && argc == 1 && paramIndex == 0 {
		return true
	}
	if method == "of" && (className == "java/util/EnumSet" || className == "java.util.EnumSet") {
		return true
	}
	return false
}

// enumValueOfClassArgCast returns the raw `Class` cast that Enum.valueOf's first argument needs
// when the static type is Class<?> / Class<X> rather than Class<T extends Enum<T>>. A raw Class
// argument makes the invocation unchecked (legal); Class<?> does not satisfy the bound.
// .
func (f *FunctionCallExpression) enumValueOfClassArgCast(funcCtx *class_context.ClassContext) string {
	if f == nil {
		return ""
	}
	if f.FunctionName != "valueOf" || len(f.Arguments) != 2 {
		return ""
	}
	cn := f.ClassName
	if cn != "java.lang.Enum" && cn != "java/lang/Enum" && cn != "Enum" {
		return ""
	}
	return "Class"
}

// enumSetNoneOfClassArgCast restores the unchecked Class view required by the platform's
// recursive enum bound.
func (f *FunctionCallExpression) enumSetNoneOfClassArgCast(funcCtx *class_context.ClassContext) string {
	if f == nil {
		return ""
	}
	if f.FunctionName != "noneOf" || len(f.Arguments) != 1 {
		return ""
	}
	cn := f.ClassName
	if cn != "java.util.EnumSet" && cn != "java/util/EnumSet" && cn != "EnumSet" {
		return ""
	}
	return "Class"
}

// thisCtorOverloadArgCast preserves the bytecode-selected delegating constructor when overload
// resolution would otherwise select a more specific declaration.
func (f *FunctionCallExpression) thisCtorOverloadArgCast(i int, funcCtx *class_context.ClassContext) string {
	if f == nil || funcCtx == nil {
		return ""
	}
	if f.FunctionName != "<init>" || f.ClassName != funcCtx.ClassName || !f.IsSpecialInvoke {
		return ""
	}
	receiver, ok := UnpackSoltValue(f.Object).(*JavaRef)
	isThisDelegation := ok && receiver != nil && (receiver.IsThis || receiver.IsThisAlias) && funcCtx.FunctionName == "<init>"
	// A same-class allocation has its own generic instantiation. Its overload
	// cannot be inferred by comparing against the surrounding factory method's
	// descriptor, and the current class's T is not that allocation's argument.
	// Allocation binding remains the responsibility of descriptor witnesses.
	if !isThisDelegation {
		return ""
	}
	if f.Descriptor == "" || funcCtx.CurrentMethodDesc == "" || f.Descriptor == funcCtx.CurrentMethodDesc {
		return ""
	}
	if i < 0 || i >= len(f.Arguments) || f.Arguments[i] == nil {
		return ""
	}
	tgt, err := types.ParseMethodDescriptor(f.Descriptor)
	if err != nil || tgt == nil || tgt.FunctionType() == nil || i >= len(tgt.FunctionType().ParamTypes) {
		return ""
	}
	cur, err := types.ParseMethodDescriptor(funcCtx.CurrentMethodDesc)
	if err != nil || cur == nil || cur.FunctionType() == nil || i >= len(cur.FunctionType().ParamTypes) {
		return ""
	}
	// A different-arity target cannot bind to the enclosing constructor. In
	// particular, this(true, arrayA, arrayB, fallback) is not competing with
	// the three-argument constructor that contains it.
	if len(tgt.FunctionType().ParamTypes) != len(cur.FunctionType().ParamTypes) {
		return ""
	}
	targetType := tgt.FunctionType().ParamTypes[i]
	cp := cur.FunctionType().ParamTypes[i]
	if targetType == nil || cp == nil {
		return ""
	}
	tStr := targetType.String(funcCtx)
	exactGenericTarget := false
	if sig := funcCtx.ConstructorSignatureByDesc(f.Descriptor); sig != "" {
		_, sigParams, _ := types.ParseMethodSignatureFull(sig, funcCtx)
		if len(sigParams) == len(tgt.FunctionType().ParamTypes) && i < len(sigParams) && sigParams[i] != nil {
			targetType = sigParams[i]
			tStr = targetType.String(funcCtx)
			_, exactGenericTarget = types.AsParameterizedType(targetType)
		}
	}
	cStr := cp.String(funcCtx)
	if tStr == "" || tStr == cStr {
		return ""
	}
	arg := f.Arguments[i]
	if arg.Type() == nil {
		return ""
	}
	aStr := arg.Type().String(funcCtx)
	// Cast when javac would otherwise choose the enclosing constructor's more-specific
	// overload. A second case needs exact Signature evidence: an erased raw argument can
	// be ambiguous between `List<String>` and `ArrayList<Object>`, so only pin it to a
	// parameterized target when the exact invokespecial descriptor supplies that type and
	// the argument itself is raw. Already-parameterized arguments need only the erased
	// cast to select the descriptor; preserving their inferred arguments avoids narrowing
	// valid poly-expression inference (for example Arrays.stream(...)).
	aRaw, cRaw := erasureNameOf(aStr), erasureNameOf(cStr)
	sameAsCurrent := aRaw == cRaw || aStr == cStr
	_, argumentParameterized := types.AsParameterizedType(arg.Type())
	pinsExactGenericTarget := exactGenericTarget && !argumentParameterized && aRaw == erasureNameOf(tStr)
	if !sameAsCurrent && !pinsExactGenericTarget {
		return ""
	}
	raw := erasureNameOf(tStr)
	if raw == "" || raw == "int" || raw == "boolean" || raw == "long" || raw == "double" || raw == "float" || raw == "short" || raw == "byte" || raw == "char" {
		return ""
	}
	if pinsExactGenericTarget {
		return tStr
	}
	return raw
}

// wildcardObjectParamRawCast recovers an unchecked argument conversion when a wildcard capture
// cannot meet an invariant formal.
func (f *FunctionCallExpression) wildcardObjectParamRawCast(i int, ctx *class_context.ClassContext) string {
	if f == nil || ctx == nil || i < 0 || i >= len(f.Arguments) || isNilJavaValue(f.Arguments[i]) {
		return ""
	}
	arg := f.Arguments[i]
	switch value := UnpackSoltValue(arg).(type) {
	case *JavaClassValue:
		return ""
	case *CustomValue:
		if value != nil && (value.IsMethodRef || value.Flag == "lambda") {
			return ""
		}
	}

	var formal types.JavaType
	var methodFormals []string
	var methodSignature string
	constructor := f.FunctionName == "<init>"
	if constructor {
		if f.FuncType != nil && i < len(f.FuncType.ParamTypes) {
			formal = f.FuncType.ParamTypes[i]
		}
		var signature string
		if f.isCurrentClass(ctx) {
			signature = ctx.ConstructorSignature(len(f.Arguments))
		} else if f.ClassName == ctx.SupperClassName && ctx.SiblingCtorSig != nil {
			signature, _ = ctx.SiblingCtorSig(strings.ReplaceAll(f.ClassName, ".", "/"), len(f.Arguments))
		} else if ctx.RetainUnprovedSource && f.ClassName != "" {
			owner := strings.ReplaceAll(f.ClassName, ".", "/")
			if _, sig, declared, known := invocationMethodSignatureEvidence(ctx, owner, f.FunctionName, f.Descriptor); known && declared {
				signature = sig
			}
			if signature == "" && ctx.SiblingCtorSig != nil {
				signature, _ = ctx.SiblingCtorSig(owner, len(f.Arguments))
			}
		}
		if signature != "" {
			_, params, _ := types.ParseMethodSignatureFull(signature, ctx)
			if i < len(params) {
				formal = params[i]
			}
		}
	} else {
		params, _, formals, declaration := f.genericMethodSignatureQuery(ctx, newReceiverTypeQuery())
		if declaration.signature == "" || i >= len(params) {
			return ""
		}
		formal = params[i]
		methodFormals = formals
		methodSignature = declaration.signature
	}
	if formal == nil || formal.IsArray() {
		return ""
	}
	mentionsMethodFormal := !constructor && javaTypeMentionsNames(formal, methodFormals)
	source := sourceArgumentType(ctx, arg, newReceiverTypeQuery())
	if call, ok := UnpackSoltValue(arg).(*FunctionCallExpression); ok {
		// A nested invocation can still receive a target type here.
		if mentionsMethodFormal || !call.HasInvariantInvocationReturnConflict(ctx, formal) {
			return ""
		}
		source = call.SourceInvocationResultType(ctx)
	}
	actual, parameterized := types.AsParameterizedType(source)
	raw, known := types.RawClassFQN(formal)
	if !parameterized || source.IsArray() || !known {
		return ""
	}
	target, parameterized := types.AsParameterizedType(formal)
	if !parameterized {
		if !mentionsMethodFormal && constructor && ctx.RetainUnprovedSource && f.ClassName == ctx.SupperClassName &&
			strings.Contains(source.String(ctx), "?") {
			if sameErasureClassName(raw, actual.RawClassName) {
				return ctx.ShortTypeName(raw)
			}
			if ctx.InvocationMetadata != nil &&
				callbinding.Assignable(bindingType(source), bindingType(formal), ctx.InvocationMetadata) {
				return ctx.ShortTypeName(actual.RawClassName)
			}
		}
		return ""
	}
	if !sameErasureClassName(raw, actual.RawClassName) {
		if mentionsMethodFormal || !constructor || ctx.InvocationMetadata == nil {
			return ""
		}
		projected, proved := types.ProjectInstantiatedSupertype(ctx, source, raw, ctx.InvocationMetadata)
		if !proved {
			return ""
		}
		actual, parameterized = types.AsParameterizedType(projected)
		if !parameterized {
			return ""
		}
	}
	if len(target.TypeArgs) != len(actual.TypeArgs) {
		return ""
	}
	if mentionsMethodFormal {
		return wildcardBoundedMethodFormalRawCast(ctx, methodSignature, methodFormals, raw, target, actual)
	}
	for pos, required := range target.TypeArgs {
		if required == nil || actual.TypeArgs[pos] == nil || types.IsWildcardType(required) {
			continue
		}
		provided := actual.TypeArgs[pos].String(ctx)
		if strings.Contains(provided, "?") && provided != required.String(ctx) {
			return ctx.ShortTypeName(raw)
		}
	}
	return ""
}

// wildcardBoundedMethodFormalRawCast handles an invariant parameterized formal
// `C<T>` where `T` is a method-level type parameter with a non-Object upper
// bound (such as `<T extends Enum<T>> T getEnum(Class<T>, String)`), invoked
// with a wildcard argument `C<?>` (or `C<? super ...>`, or `C<? extends U>`
// whose upper bound `U` does not satisfy `T`'s declared bound). Capture
// conversion of `?` yields `CAP#1 extends Object`, which fails JLS §18.5.2
// bound inference unless the argument is viewed through its raw erasure `(C)`.
func wildcardBoundedMethodFormalRawCast(ctx *class_context.ClassContext, methodSig string, methodFormals []string, raw string, target, actual *types.JavaParameterizedType) string {
	var declaredBounds map[string][]types.JavaType
	for pos, required := range target.TypeArgs {
		if required == nil || actual.TypeArgs[pos] == nil {
			continue
		}
		tvName, isTV := types.TypeVariableName(required)
		if !isTV || !slices.Contains(methodFormals, tvName) {
			continue
		}
		w, isWild := actual.TypeArgs[pos].(*types.JavaWildcardType)
		if !isWild || w == nil {
			continue
		}
		if declaredBounds == nil {
			declaredBounds = types.DeclaredFormalTypeParamBounds(methodSig)
		}
		bounds := declaredBounds[tvName]
		if len(bounds) == 0 {
			continue
		}
		wildUpper := "java.lang.Object"
		if w.Variant == "extends" && w.Bound != nil {
			if uRaw, ok := types.RawClassFQN(w.Bound); ok && uRaw != "" {
				wildUpper = uRaw
			} else {
				// Bound is a type variable or non-class; leave inference alone.
				continue
			}
		}
		for _, b := range bounds {
			bRaw, ok := types.RawClassFQN(b)
			if !ok || bRaw == "" || bRaw == "java.lang.Object" {
				continue
			}
			if wildUpper == "java.lang.Object" {
				return ctx.ShortTypeName(raw)
			}
			if wildUpper != bRaw && !types.IsReferenceSubtypeBridged(wildUpper, bRaw, ctx.SiblingSuperTypes) {
				if types.HasKnownDirectSupertypes(wildUpper, ctx.SiblingSuperTypes) {
					return ctx.ShortTypeName(raw)
				}
			}
		}
	}
	return ""
}

// classLiteralArgToClassParam identifies a Class<T> operand. Casting the
// literal to raw Class discards T as an argument-inference witness.
func classLiteralArgToClassParam(arg JavaValue, expect *types.JavaClass, funcCtx *class_context.ClassContext) bool {

	if expect == nil || expect.Name != "java.lang.Class" {
		return false
	}
	_, ok := UnpackSoltValue(arg).(*JavaClassValue)
	return ok
}

func (f *FunctionCallExpression) ArgumentStrings(funcCtx *class_context.ClassContext) []string {
	// Varargs spread (type-variable component): reconstruct `m(a, b)` from the javac-materialized
	// `m(new Object[]{a, b})` so a generic varargs callee's type variable is inferred from the element
	// types under an exact original runtime-component proof. The leading fixed arguments
	// keep the normal per-argument cast logic; the spread elements render plainly (no synthetic cast --
	// that is the whole point, letting javac infer the callee's type variable).
	if elems, fixed, ok := f.varargsTypeVarSpread(funcCtx); ok {
		paramStrs := make([]string, 0, fixed+len(elems))
		for i := 0; i < fixed; i++ {
			paramStrs = append(paramStrs, f.renderArgAt(i, funcCtx))
		}
		for _, e := range elems {
			paramStrs = append(paramStrs, renderPlainArg(e, funcCtx))
		}
		return paramStrs
	}
	paramStrs := make([]string, 0, len(f.Arguments))
	for i := range f.Arguments {
		paramStrs = append(paramStrs, f.renderArgAt(i, funcCtx))
	}
	return paramStrs
}

// DescriptorArgumentStrings is the source view of a proved erased invocation.
// Its physical descriptor, rather than generic inference or varargs spreading,
// fixes every operand. Casts keep overload selection and array identity; each
// operand is rendered once. This does not establish the invocation proof itself.
func (f *FunctionCallExpression) DescriptorArgumentStrings(ctx *class_context.ClassContext) ([]string, bool) {
	if f == nil || ctx == nil || len(f.Arguments) > 128 {
		return nil, false
	}
	params, _, err := callbinding.Descriptor(f.Descriptor)
	mt, typeErr := types.ParseMethodDescriptor(f.Descriptor)
	if err != nil || typeErr != nil || len(params) != len(f.Arguments) {
		return nil, false
	}
	out := make([]string, len(params))
	for i, arg := range f.Arguments {
		if isNilJavaValue(arg) {
			return nil, false
		}
		if params[i][0] != 'L' && params[i][0] != '[' {
			// Method type variables cannot stand for primitive parameters.
			// Keep the existing computational-word consumer, without adding a
			// new narrowing at the erased-reference binding boundary.
			out[i] = f.renderArgAt(i, ctx)
			continue
		}
		target := mt.FunctionType().ParamTypes[i]
		if cast, known := UnpackSoltValue(arg).(*CastExpression); known && cast != nil && rawDescriptorTypeEqual(cast.TargetType, target, 0) {
			out[i] = arg.String(ctx)
			continue
		}
		out[i] = "(" + target.String(ctx) + ")(" + arg.String(ctx) + ")"
	}
	return out, true
}

func rawDescriptorTypeEqual(a, b types.JavaType, depth int) bool {
	if a == nil || b == nil || depth > 255 {
		return false
	}
	switch left := a.RawType().(type) {
	case *types.JavaClass:
		right, known := b.RawType().(*types.JavaClass)
		return known && left != nil && right != nil && strings.ReplaceAll(left.Name, ".", "/") == strings.ReplaceAll(right.Name, ".", "/")
	case *types.JavaArrayType:
		right, known := b.RawType().(*types.JavaArrayType)
		return known && left != nil && right != nil && left.Dimension == right.Dimension && rawDescriptorTypeEqual(left.JavaType, right.JavaType, depth+1)
	case *types.JavaPrimer:
		right, known := b.RawType().(*types.JavaPrimer)
		return known && left != nil && right != nil && left.Name == right.Name
	}
	return false
}

// lambdaArgFunctionalCast recovers the functional target required by an invocation through a
// raw generic receiver under JLS 4.8.
func (f *FunctionCallExpression) lambdaArgFunctionalCast(i int, funcCtx *class_context.ClassContext) string {
	if f.IsStatic || f.Object == nil ||
		funcCtx == nil || funcCtx.SiblingClassSig == nil {
		return ""
	}
	// Constructor calls (`new Generic<>(lambda)`) are handled by genericCtorDiamond, which restores the
	// diamond so javac infers the class type arguments from the constructor arguments. Casting the
	// lambda argument here would OVER-constrain that inference (e.g. `new FieldReaderListFuncImpl<>(
	// (Supplier<List>) ArrayList::new, ...)` -> "cannot infer type arguments"), so leave `<init>` alone.
	if f.FunctionName == "<init>" {
		return ""
	}
	// (a) argument is a lambda / method reference (both carry Flag "lambda").
	cv, ok := UnpackSoltValue(f.Arguments[i]).(*CustomValue)
	if !ok || cv.Flag != "lambda" {
		return ""
	}
	// A method reference binds NATIVELY to the raw SAM (no explicit parameter types to mismatch), so
	// the parameterized-FI cast is unnecessary for it and, for SAMs with nested wildcards, can defeat
	// javac poly inference at the call site (same reasoning as lambdaArgRawJDKReceiverCast). Only an
	// explicitly-typed lambda body needs the cast. Skip method references.
	if cv.IsMethodRef {
		return ""
	}
	lamType := cv.Type()
	if lamType == nil {
		return ""
	}
	if _, ok := types.AsParameterizedType(lamType); !ok {
		return ""
	}
	// (b) receiver is a jar-internal generic class used RAW. A parameterized receiver keeps the
	// method's functional-interface parameter intact, so no cast is needed there.
	recv := f.Object.Type()
	if recv == nil {
		return ""
	}
	if _, ok := types.AsParameterizedType(recv); ok {
		return ""
	}
	jc, ok := recv.RawType().(*types.JavaClass)
	if !ok || jc == nil {
		return ""
	}
	classSig, _, ok := funcCtx.SiblingClassSig(strings.ReplaceAll(jc.Name, ".", "/"))
	if !ok || len(types.ClassFormalTypeParamNames(classSig)) == 0 {
		return ""
	}
	return lamType.String(funcCtx)
}

// jdkGenericLambdaReceivers is the small set of JDK generic types whose fluent methods take a
// functional-interface parameter, so calling them through a RAW receiver erases that parameter's SAM.
// A raw java.util.stream.Stream (produced by `.stream()` on a raw Collection) or a raw java.util.Optional
// makes map(Function)/filter(Predicate)/forEach(Consumer)/... collapse to raw SAMs (apply(Object) etc.),
// which an explicitly-typed lambda can no longer bind to. Kept intentionally tiny and unambiguous.
var jdkGenericLambdaReceivers = map[string]bool{
	"java.util.stream.Stream": true,
	"java.util.Optional":      true,
}

// objectInheritedMethodNames lists the public no-arg instance methods declared on java.lang.Object.
// When a method reference targets one of these (e.g. `Method::toString`), javac may try to bind it
// to `Object.toString()` (0 args) instead of the unbound instance form (1 arg = receiver), causing
// "invalid method reference" on a raw receiver whose SAM supplies an Object parameter. The cast
// `(Function<Method, String>) Method::toString` re-targets the SAM so javac uses the unbound form.
// For methods NOT on Object (e.g. `MergedAnnotation::withNonMergedAttributes`), javac resolves the
// unbound form correctly (Object has no such method), and a cast would break downstream type
// inference. So the cast is gated to Object-inherited method names only.
var objectInheritedMethodNames = map[string]bool{
	"toString": true,
	"hashCode": true,
	"equals":   true,
	"getClass": true,
	"clone":    true,
	"finalize": true,
}

// jdkGenericCtorDiamondClasses is the small set of JDK generic collection classes whose RAW `new X(...)`
// in call-receiver position gets the diamond restored by newRecvJDKGenericDiamond. Kept tiny and
// unambiguous (concrete, non-anonymous, diamond-inferable under --release 8).
var jdkGenericCtorDiamondClasses = map[string]bool{
	"java.util.HashMap":       true,
	"java.util.LinkedHashMap": true,
	"java.util.TreeMap":       true,
	"java.util.ArrayList":     true,
	"java.util.LinkedList":    true,
	"java.util.HashSet":       true,
	"java.util.LinkedHashSet": true,
	"java.util.TreeSet":       true,
}

// newRecvJDKGenericDiamond restores type arguments on an allocation receiver so the
// invocation's functional parameter can retain its target type.
func (f *FunctionCallExpression) newRecvJDKGenericDiamond(ne *NewExpression, funcCtx *class_context.ClassContext) string {
	if ne == nil || ne.IsArray() {
		return ""
	}
	hasLambdaArg := false
	for _, a := range f.Arguments {
		if cv, ok := UnpackSoltValue(a).(*CustomValue); ok && cv.Flag == "lambda" {
			hasLambdaArg = true
			break
		}
	}
	if !hasLambdaArg {
		return ""
	}
	jc, ok := ne.JavaType.RawType().(*types.JavaClass)
	if !ok || jc == nil || !jdkGenericCtorDiamondClasses[jc.Name] {
		return ""
	}
	s := ne.String(funcCtx)
	// Only a RAW rendering (no explicit type arguments) gets the diamond; find the argument-list
	// paren and inject `<>` before it.
	idx := strings.IndexByte(s, '(')
	if idx <= 0 || strings.Contains(s[:idx], "<") {
		return ""
	}
	return s[:idx] + "<>" + s[idx:]
}

// lambdaArgRawJDKReceiverCast recovers the functional target when a platform receiver's raw
// invocation erases the selected SAM signature.
func (f *FunctionCallExpression) lambdaArgRawJDKReceiverCast(i int, funcCtx *class_context.ClassContext) string {
	if f.IsStatic || f.Object == nil {
		return ""
	}
	// (a) argument is a lambda / method reference (both carry Flag "lambda").
	cv, ok := UnpackSoltValue(f.Arguments[i]).(*CustomValue)
	if !ok || cv.Flag != "lambda" {
		return ""
	}
	// An unbound method reference supplies its receiver through the first SAM parameter. The
	// instantiated target must preserve that receiver type.
	if cv.IsMethodRef {
		// Only fire for unbound instance method references whose instantiated method descriptor
		// has a first parameter that is NOT java.lang.Object (the receiver type is concrete).
		// A static method ref (e.g. `Arrays::stream`, `String::valueOf`) has its first param
		// matching the SAM's erased Object parameter, so the bare ref binds naturally.
		if cv.InstantiatedMtdDesc == "" || !strings.HasPrefix(cv.InstantiatedMtdDesc, "(") {
			return ""
		}
		// Extract the first parameter type from the instantiatedMethodType descriptor.
		desc := cv.InstantiatedMtdDesc[1:] // skip '('
		firstParamEnd := strings.IndexByte(desc, ';')
		if firstParamEnd < 0 {
			return ""
		}
		firstParam := desc[:firstParamEnd+1]
		// An unbound instance ref's first param is the receiver class (e.g. `Ljava/lang/reflect/Method;`).
		// A static ref's first param is the SAM's erased param (e.g. `Ljava/lang/Object;` or a primitive).
		// Only fire when the first param is a non-Object class type.
		if !strings.HasPrefix(firstParam, "L") || strings.HasPrefix(firstParam, "Ljava/lang/Object;") {
			return ""
		}
		// Object methods can overlap the name of an unbound instance reference. Check the SAM receiver
		// shape before restoring the functional cast.
		refStr := cv.String(&class_context.ClassContext{})
		methodName := ""
		if idx := strings.LastIndex(refStr, "::"); idx >= 0 {
			methodName = refStr[idx+2:]
		}
		if !objectInheritedMethodNames[methodName] {
			return ""
		}
		// Fall through to the cast logic below.
	}
	// (b) the lambda value carries a denotable parameterized functional-interface type.
	lamType := cv.Type()
	if lamType == nil {
		return ""
	}
	if _, ok := types.AsParameterizedType(lamType); !ok {
		return ""
	}
	// (c) receiver is a KNOWN JDK generic type used RAW. A parameterized receiver keeps the method's
	// functional-interface parameter intact, so no cast is needed (and must not be added) there.
	recv := f.Object.Type()
	if recv == nil {
		return ""
	}
	if _, ok := types.AsParameterizedType(recv); ok {
		return ""
	}
	jc, ok := recv.RawType().(*types.JavaClass)
	if !ok || jc == nil || !jdkGenericLambdaReceivers[jc.Name] {
		return ""
	}
	return lamType.String(funcCtx)
}

// doPrivilegedFunctionalCast preserves the bytecode-selected functional overload with an
// explicit SAM target.
func (f *FunctionCallExpression) doPrivilegedFunctionalCast(i int, funcCtx *class_context.ClassContext) string {

	if f.FunctionName != "doPrivileged" || f.ClassName != "java.security.AccessController" {
		return ""
	}
	// Argument is a lambda / method reference (both carry Flag "lambda"); a plain value is unambiguous.
	cv, ok := UnpackSoltValue(f.Arguments[i]).(*CustomValue)
	if !ok || cv.Flag != "lambda" {
		return ""
	}
	// Cast to the exact functional interface recovered from the invokedynamic result type.
	lamType := cv.Type()
	if lamType == nil {
		return ""
	}
	if s := lamType.String(funcCtx); s != "" {
		return s
	}
	return ""
}

// LambdaAssignFunctionalCast restores the instantiated target on reassignment to a raw
// functional interface local.
func LambdaAssignFunctionalCast(left, right JavaValue, funcCtx *class_context.ClassContext) string {
	if right == nil {
		return ""
	}
	cv, ok := UnpackSoltValue(right).(*CustomValue)
	if !ok || cv.Flag != "lambda" {
		return ""
	}
	lamType := cv.Type()
	if lamType == nil {
		return ""
	}
	lamParam, ok := types.AsParameterizedType(lamType)
	if !ok {
		return ""
	}
	// Require at least one type argument more specific than java.lang.Object: an all-Object
	// parameterization erases to the raw SAM and needs no cast.
	hasSpecificArg := false
	for _, ta := range lamParam.TypeArgs {
		if ta == nil {
			continue
		}
		if jc, ok := ta.RawType().(*types.JavaClass); ok && jc != nil && jc.Name == "java.lang.Object" {
			continue
		}
		hasSpecificArg = true
		break
	}
	if !hasSpecificArg {
		return ""
	}
	return lamType.String(funcCtx)
}

// ctorRawFISAMMethodRefCast restores the instantiated SAM target for a method reference
// supplied to a raw formal.
func (f *FunctionCallExpression) ctorRawFISAMMethodRefCast(i int, funcCtx *class_context.ClassContext) string {
	if i >= len(f.FuncType.ParamTypes) {
		return ""
	}
	// (a) only a constructor or static call: an instance-method receiver erasure is already covered by
	// the raw-receiver cast helpers, and mixing both would double-cast.
	if !f.IsStatic && f.FunctionName != "<init>" {
		return ""
	}
	// (b) argument is a method reference carrying an instantiatedMethodType descriptor.
	cv, ok := UnpackSoltValue(f.Arguments[i]).(*CustomValue)
	if !ok || !cv.IsMethodRef || cv.InstantiatedMtdDesc == "" {
		return ""
	}
	// (c) the i-th formal is a known raw JDK functional interface whose SAM arity is >= 2 (the case
	// where the raw form breaks an unbound instance-method reference). Single-param SAMs (Supplier /
	// Function / Predicate / Consumer) bind their one parameter from the impl method directly and do
	// not need this cast.
	paramType := f.FuncType.ParamTypes[i]
	if paramType == nil {
		return ""
	}
	pj, ok := paramType.RawType().(*types.JavaClass)
	if !ok || pj == nil {
		return ""
	}
	if !rawFIMethodRefCastFamily[pj.Name] {
		return ""
	}
	// Recover the concrete parameter types from the instantiatedMethodType descriptor and render the
	// cast target `<FIRawClass><<type1, type2, ...>>`. Require at least one param more specific than
	// java.lang.Object (else the bare ref binds and the cast is noise).
	mt, err := types.ParseMethodDescriptor(cv.InstantiatedMtdDesc)
	if err != nil || mt == nil {
		return ""
	}
	ft := mt.FunctionType()
	if ft == nil || len(ft.ParamTypes) < 2 {
		return ""
	}
	hasSpecific := false
	parts := make([]string, 0, len(ft.ParamTypes))
	for _, pt := range ft.ParamTypes {
		if pt == nil {
			return ""
		}
		s := pt.String(funcCtx)
		if s == "" {
			return ""
		}
		parts = append(parts, s)
		if jc, ok := pt.RawType().(*types.JavaClass); !ok || jc == nil || jc.Name != "java.lang.Object" {
			hasSpecific = true
		}
	}
	if !hasSpecific {
		return ""
	}
	return funcCtx.ShortTypeName(pj.Name) + "<" + strings.Join(parts, ", ") + ">"
}

// rawFIMethodRefCastFamily lists the JDK functional interfaces whose raw SAM arity is >= 2, so a raw
// form breaks an unbound instance-method reference (whose impl arity includes the receiver). Single-
// param SAMs bind directly and are excluded. BiConsumer / BiFunction / BiPredicate.
var rawFIMethodRefCastFamily = map[string]bool{
	"java.util.function.BiConsumer":  true,
	"java.util.function.BiFunction":  true,
	"java.util.function.BiPredicate": true,
}

// nestedGenericErasureArgCast restores the erased descriptor type when a
// reconstructed parameterized functional argument has lost generic arguments. A
// lambda's instantiatedMethodType records (for example) Function<String,List>,
// while the receiver's generic signature may require
// Function<? super String,? extends List<Integer>>. Passing that local directly
// is rejected by javac even though the bytecode call site accepts the erased
// Function descriptor. The same issue affects a BiFunction<Object,Object,Object>
// local whose K/V type variables were erased in the instantiated descriptor.
// A raw cast to the exact invocation descriptor is a no-op at runtime and keeps
// Java's inference for other arguments intact. Never apply it to a lambda or
// method reference: a raw SAM target can change parameter inference or invalidate
// the body.=1.
func (f *FunctionCallExpression) nestedGenericErasureArgCast(i int, arg JavaValue, funcCtx *class_context.ClassContext) string {
	if f == nil || arg == nil || f.Descriptor == "" || f.FuncType == nil ||
		i < 0 || i >= len(f.FuncType.ParamTypes) || isWitnessLambdaArg(UnpackSoltValue(arg)) {
		return ""
	}
	actual, ok := types.AsParameterizedType(arg.Type())
	if !ok || actual == nil {
		return ""
	}
	formalType := f.FuncType.ParamTypes[i]
	if inst := f.instantiatedParamType(i, funcCtx); inst != nil {
		formalType = inst
	} else if inst := f.sameClassMethodParamType(i, funcCtx); inst != nil {
		formalType = inst
	} else if inst := f.resolvedParamType(i, funcCtx); inst != nil {
		formalType = inst
	} else if inst := f.genericMethodWitnessArgParamType(i, funcCtx); inst != nil {
		formalType = inst
	} else if inst := f.varargsTypeVarArrayArgParamType(i, funcCtx); inst != nil {
		formalType = inst
	} else if inst := f.thisCtorTypeVarArrayParamType(i, funcCtx); inst != nil {
		formalType = inst
	}
	// Parameterized functional formals require the full generic Signature rather
	// than the scalar cast resolvers above. The same resolver also feeds poly
	// expression declaration targeting, so rendering and data-flow cannot drift.
	var allParams []types.JavaType
	var methodFormals []string
	if inst := f.resolvedFunctionalFormalType(i, funcCtx); inst != nil {
		formalType = inst
	} else if inst, params, formals := f.functionalFormalForErasureWithFormals(i, funcCtx); inst != nil {
		// An unsolved method variable cannot target a source lambda, but its
		// nested Signature shape can prove erasure of an existing function.
		formalType = inst
		allParams = params
		methodFormals = formals
	}
	formal, ok := types.AsParameterizedType(formalType)
	if !ok || formal == nil || !sameErasureClassName(actual.RawClassName, formal.RawClassName) {
		return ""
	}
	// Only erase when the call site's generic signature proves that details
	// were lost. A concrete mismatch such as Function<String,List<String>> vs
	// Function<String,List<Integer>> is not evidence of erased metadata.
	if !nestedGenericTypeArgumentsLost(actual, formal) && !functionalTypeVariablesErased(actual, formal, i, allParams, methodFormals, funcCtx) {
		return ""
	}
	descriptor := f.witnessDescriptorParamType(i)
	if !sameErasureClassName(witnessRawClassName(descriptor), actual.RawClassName) {
		return ""
	}
	typeCtx := funcCtx
	if typeCtx == nil {
		typeCtx = &class_context.ClassContext{}
	}
	return types.NewJavaClass(actual.RawClassName).String(typeCtx)
}

func (f *FunctionCallExpression) sameClassFunctionalFormal(i int, funcCtx *class_context.ClassContext) types.JavaType {
	if funcCtx == nil || f.IsStatic || !f.isCurrentClass(funcCtx) {
		return nil
	}
	ref, ok := UnpackSoltValue(f.Object).(*JavaRef)
	if !ok || !ref.IsThis {
		return nil
	}
	sig := funcCtx.MethodSignatureByDesc(f.FunctionName, f.Descriptor)
	if !methodSignatureAgrees(funcCtx, funcCtx.ClassSig, sig, f.Descriptor) {
		return nil
	}
	// A callee's own <T> is inferred independently from this class's <T>.
	// Decline the raw cast rather than treating same-spelled names as proof of
	// class-variable erasure and changing generic method inference.
	if len(types.MethodFormalTypeParamNames(sig)) != 0 {
		return nil
	}
	_, params, _ := types.ParseMethodSignatureFull(sig, funcCtx)
	if i < 0 || i >= len(params) {
		return nil
	}
	return params[i]
}

// resolvedFunctionalFormalType recovers the complete generic formal at an
// invocation argument. The JVM descriptor keeps only the SAM erasure, but Java
// source target-types lambdas and method references from the selected method's
// Signature. Resolution is exact-descriptor first, then hierarchy substitution,
// then the bounded JDK declaration table. Every path fails closed when the
// selected signature is missing or still contains a callee method type variable.
func (f *FunctionCallExpression) resolvedFunctionalFormalType(i int, funcCtx *class_context.ClassContext) types.JavaType {
	if f == nil || funcCtx == nil || f.FuncType == nil || f.Descriptor == "" || i < 0 || i >= len(f.FuncType.ParamTypes) {
		return nil
	}
	if inst := f.sameClassFunctionalFormal(i, funcCtx); inst != nil {
		return inst
	}
	query := newReceiverTypeQuery()
	params, _, formals, declaration := f.genericMethodSignatureQuery(funcCtx, query)
	if len(formals) == 0 && i < len(params) {
		return params[i]
	}
	if len(formals) > 0 && len(params) == len(f.Arguments) && i < len(params) {
		bindings := map[string]types.JavaType{}
		if !f.bindOtherMethodArguments(funcCtx, params, formals, i, bindings, query, declaration) {
			return nil
		}
		for _, name := range formals {
			if bindings[name] == nil && javaTypeMentionsNames(params[i], []string{name}) {
				return nil
			}
		}
		target := types.SubstituteTypeVars(params[i], bindings)
		if sourceDenotableJavaType(target, funcCtx) {
			return target
		}
		return nil
	}

	var recvRaw string
	var recvArgs []types.JavaType
	if ref, ok := UnpackSoltValue(f.Object).(*JavaRef); ok && ref != nil && ref.IsThis && funcCtx.ClassName != "" {
		recvRaw = funcCtx.ClassName
		formals := types.ClassFormalTypeParamNames(funcCtx.ClassSig)
		recvArgs = make([]types.JavaType, len(formals))
		for i, name := range formals {
			recvArgs[i] = types.NewJavaTypeVariable(name)
		}
	} else {
		recvRaw, recvArgs = f.receiverParamTypeArgs(funcCtx)
	}

	if recvRaw != "" {
		params, _, methodFormals := f.InstantiatedReceiverSignature(funcCtx, recvRaw, recvArgs)
		if i < len(params) && params[i] != nil && !javaTypeMentionsNames(params[i], methodFormals) {
			return params[i]
		}
	}
	if recvRaw != "" {
		if inst := types.InstantiateJDKMethodParamType(recvRaw, f.FunctionName, len(f.Arguments), i, recvArgs); inst != nil {
			return inst
		}
	}
	return nil
}

// FunctionalTargetParamType returns the source-level target type of a
// functional argument when the generic Signature proves it and its erasure is
// exactly the descriptor-selected parameter. It is consumed by reference-web
// solving before rendering so a materialized lambda local receives the same
// type javac used. No type is returned for non-denotable/foreign variables or a
// mismatched erasure.
func (f *FunctionCallExpression) FunctionalTargetParamType(i int, funcCtx *class_context.ClassContext) types.JavaType {
	if f == nil || f.FuncType == nil ||
		i < 0 || i >= len(f.FuncType.ParamTypes) {
		return nil
	}
	descriptorType := f.FuncType.ParamTypes[i]
	descriptorRaw, descriptorOK := types.RawClassFQN(descriptorType)
	if !descriptorOK || isPrimitiveJavaType(descriptorType) || descriptorType.IsArray() ||
		descriptorRaw == "java.lang.Object" || descriptorRaw == "java.lang.String" || descriptorRaw == "java.lang.Class" {
		return nil
	}
	if funcCtx != nil && funcCtx.InvocationMetadata != nil {
		if meta, known := funcCtx.InvocationMetadata(strings.ReplaceAll(descriptorRaw, ".", "/")); known && !meta.IsInterface {
			return nil
		}
	}
	target := f.resolvedFunctionalFormalType(i, funcCtx)
	parameterized, ok := types.AsParameterizedType(target)
	if !ok || parameterized == nil || !sourceDenotableJavaType(target, funcCtx) {
		return nil
	}
	if !sameErasureClassName(descriptorRaw, parameterized.RawClassName) {
		return nil
	}
	return target.Copy()
}

func javaTypeMentionsNames(typ types.JavaType, names []string) bool {
	if typ == nil || len(names) == 0 {
		return false
	}
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[name] = true
	}
	seen := map[types.JavaType]bool{}
	steps := 0
	const maxSteps = 512
	var visit func(types.JavaType) bool
	visit = func(current types.JavaType) bool {
		if current == nil || seen[current] || steps >= maxSteps {
			return false
		}
		seen[current] = true
		steps++
		if wildcard, ok := current.(*types.JavaWildcardType); ok {
			return visit(wildcard.Bound)
		}
		switch raw := current.RawType().(type) {
		case *types.JavaClass:
			return raw != nil && set[raw.Name]
		case *types.JavaParameterizedType:
			for _, arg := range raw.TypeArgs {
				if visit(arg) {
					return true
				}
			}
			for _, owner := range raw.OwnerSegments {
				for _, arg := range owner.TypeArgs {
					if visit(arg) {
						return true
					}
				}
			}
		case *types.JavaArrayType:
			return raw != nil && visit(raw.JavaType)
		case *types.JavaWildcardType:
			return raw != nil && visit(raw.Bound)
		}
		return false
	}
	return visit(typ)
}

func sourceDenotableJavaType(typ types.JavaType, funcCtx *class_context.ClassContext) bool {
	if typ == nil || funcCtx == nil {
		return false
	}
	if wildcard, ok := typ.(*types.JavaWildcardType); ok {
		return sourceDenotableWildcard(wildcard, funcCtx)
	}
	switch raw := typ.RawType().(type) {
	case *types.JavaClass:
		if raw == nil || raw.Name == "" {
			return false
		}
		if strings.Contains(raw.Name, ".") || funcCtx.IsTypeParam(raw.Name) {
			return true
		}
		if _, variable := types.TypeVariableName(typ); variable || funcCtx.PackageName != "" {
			return false
		}
		if raw.Name == funcCtx.ClassName {
			return true
		}
		if funcCtx.InvocationMetadata != nil {
			decl, known := funcCtx.InvocationMetadata(raw.Name)
			return known && decl.Name == raw.Name && decl.Public
		}
		return false
	case *types.JavaParameterizedType:
		// A parameterized Signature node always names a class (L...), including
		// one in the default package. Bare foreign type variables are rejected
		// above; they cannot legally carry their own type arguments.
		if raw == nil || raw.RawClassName == "" {
			return false
		}
		for _, arg := range raw.TypeArgs {
			if !sourceDenotableJavaType(arg, funcCtx) {
				return false
			}
		}
		return true
	case *types.JavaArrayType:
		return raw != nil && sourceDenotableJavaType(raw.JavaType, funcCtx)
	case *types.JavaWildcardType:
		return sourceDenotableWildcard(raw, funcCtx)
	case *types.JavaPrimer:
		return true
	}
	return false
}

// Capture variables are not wildcard syntax. Substituting a receiver's ? for
// T in ? super T does not produce the legal source type "? super ?". Keep the
// original erased functional target when that capture has no denotable proof;
// neither flattening bounds nor inventing a payload cast establishes one.
func sourceDenotableWildcard(wildcard *types.JavaWildcardType, ctx *class_context.ClassContext) bool {
	if wildcard == nil {
		return false
	}
	if wildcard.Bound == nil {
		return wildcard.Variant == ""
	}
	if wildcard.Variant != "extends" && wildcard.Variant != "super" || types.IsWildcardType(wildcard.Bound) {
		return false
	}
	if _, primitive := wildcard.Bound.RawType().(*types.JavaPrimer); primitive {
		return false
	}
	return sourceDenotableJavaType(wildcard.Bound, ctx)
}

func functionalTypeVariablesErased(actual, formal *types.JavaParameterizedType, paramIdx int, allParams []types.JavaType, methodFormals []string, funcCtx *class_context.ClassContext) bool {
	if actual == nil || formal == nil || funcCtx == nil ||
		(actual.RawClassName != "java.util.function.BiFunction" && actual.RawClassName != "java.util.function.Function") ||
		len(actual.TypeArgs) != len(formal.TypeArgs) {
		return false
	}
	for i, sourceArg := range actual.TypeArgs {
		if sourceArg == nil || formal.TypeArgs[i] == nil {
			continue
		}
		if w, ok := formal.TypeArgs[i].(*types.JavaWildcardType); ok && w != nil && w.Bound != nil {
			if bound, ok := w.Bound.RawType().(*types.JavaClass); ok && bound != nil {
				if erased, ok := sourceArg.RawType().(*types.JavaClass); ok && erased != nil && erased.Name == "java.lang.Object" {
					if slices.Contains(funcCtx.ClassTypeParams, bound.Name) {
						return true
					}
					if funcCtx.RetainUnprovedSource && slices.Contains(methodFormals, bound.Name) {
						for j, sibling := range allParams {
							if j != paramIdx && javaTypeMentionsNames(sibling, []string{bound.Name}) {
								return true
							}
						}
					}
				}
			}
		}
	}
	return false
}

func nestedGenericTypeArgumentsLost(actual, formal *types.JavaParameterizedType) bool {
	if actual == nil || formal == nil || !sameErasureClassName(actual.RawClassName, formal.RawClassName) ||
		len(actual.TypeArgs) != len(formal.TypeArgs) {
		return false
	}
	for i := range actual.TypeArgs {
		if nestedGenericTypeArgumentLost(actual.TypeArgs[i], formal.TypeArgs[i]) {
			return true
		}
	}
	return false
}

func nestedGenericTypeArgumentLost(actual, formal types.JavaType) bool {
	if actual == nil || formal == nil {
		return false
	}
	if wildcard, ok := formal.RawType().(*types.JavaWildcardType); ok {
		if wildcard == nil || wildcard.Bound == nil {
			return false
		}
		formal = wildcard.Bound
	}
	formalPT, ok := types.AsParameterizedType(formal)
	if !ok || formalPT == nil || len(formalPT.TypeArgs) == 0 {
		return false
	}
	actualPT, ok := types.AsParameterizedType(actual)
	if !ok || actualPT == nil {
		actualRaw := actual.RawType()
		actualClass, classOK := actualRaw.(*types.JavaClass)
		return classOK && actualClass != nil && sameErasureClassName(actualClass.Name, formalPT.RawClassName)
	}
	return nestedGenericTypeArgumentsLost(actualPT, formalPT)
}

func sameErasureClassName(a, b string) bool {
	return strings.ReplaceAll(a, "/", ".") == strings.ReplaceAll(b, "/", ".")
}

// A captured upper bound cannot consume an arbitrary non-null operand. Let the
// erased-result planner independently prove the invocation on a raw receiver.
func (f *FunctionCallExpression) hasCaptureInputConflict(ctx *class_context.ClassContext) bool {
	_, params := f.captureInputFormals(ctx)
	return f.captureInputConflict(params)
}

func (f *FunctionCallExpression) externalLowerBoundInput(ctx *class_context.ClassContext, params []string, result string, i int) types.JavaType {
	if ctx == nil || !ctx.RetainUnprovedSource {
		return nil
	}
	const object = "Ljava/lang/Object;"
	owner := strings.ReplaceAll(f.ClassName, ".", "/")
	if f.Kind != InvokeInterface || f.IsStatic || f.bindingPlanned || owner == "" || strings.HasPrefix(owner, "java/") ||
		sameErasureClassName(owner, ctx.ClassName) || result != object || len(params) > 255 ||
		ctx.Work != nil && ctx.Work.Charge(workbudget.CounterGraphScans, int64(len(params))+2) != nil {
		return nil
	}
	for _, p := range params {
		if p != object {
			return nil
		}
	}
	if ctx.SiblingClassSig != nil {
		if _, _, known := ctx.SiblingClassSig(owner); known {
			return nil
		}
	}
	if ctx.InvocationMetadata != nil {
		if _, known := ctx.InvocationMetadata(owner); known {
			return nil
		}
	}
	raw, args := f.receiverParamTypeArgs(ctx)
	if !sameErasureClassName(raw, owner) || len(args) != len(params)+1 {
		return nil
	}
	w, ok := args[i].(*types.JavaWildcardType)
	arg := f.Arguments[i]
	if !ok || w == nil || w.Variant != "super" || !sourceDenotableWildcard(w, ctx) ||
		isNilJavaValue(arg) || IsNullLiteral(valueUnwrapSlot(arg)) {
		return nil
	}
	actual := sourceArgumentType(ctx, arg, newReceiverTypeQuery())
	if actual == nil || actual.String(ctx) == w.Bound.String(ctx) {
		return nil
	}
	_, formal := bareInScopeTypeVarName(ctx, w.Bound)
	bound, known := SourceTypeErasure(w.Bound, ctx)
	word, typed := SourceTypeErasure(actual, ctx)
	if !formal || !known || !typed || !callbinding.Assignable(word, bound, boundedAssignableProvider(ctx)) {
		return nil
	}
	return w.Bound
}

// renderArgAt renders the i-th call argument, applying the generic-erasure parameter-type recovery and
// the synthesized argument cast (`(V)`/`(T)`/primitive) that reproduce the original source. Factored
// out of ArgumentStrings so the varargs-spread path can reuse it for the leading fixed arguments.
func (f *FunctionCallExpression) renderArgAt(i int, funcCtx *class_context.ClassContext) string {
	arg := f.Arguments[i]
	if funcCtx != nil && funcCtx.SourceGenericArgument != nil {
		if source, known := funcCtx.SourceGenericArgument(f, i); known {
			return source
		}
	}
	if funcCtx != nil && funcCtx.RetainUnprovedSource {
		// Use the source type of a synthetic bound-erasure cast only in this
		// argument's rendering.
		if ce, ok := UnpackSoltValue(arg).(*CastExpression); ok && ce != nil && ce.typeVarView == nil && !ce.Binding && ce.OriginalCheckCast {
			if tv := SyntheticBoundErasureTypeVar(funcCtx, ce.Value, ce.TargetType); tv != nil {
				view := *ce
				view.typeVarView = tv
				f = f.Clone()
				arg = &view
				f.Arguments[i] = arg
			}
		}
		if !f.IsStatic && f.Object != nil {
			if _, isCall := UnpackSoltValue(arg).(*FunctionCallExpression); isCall {
				if rec := f.recoverableGenericParamType(i, funcCtx); rec != nil {
					if adapted := ErasedFactoryAssignmentView(arg, rec, funcCtx); adapted != arg {
						arg = adapted
					}
				}
			}
		}
	}
	if f.uniqueDelegationNullArgument(i, funcCtx) {
		return arg.String(funcCtx)
	}
	// This view owns the complete original formal constraints. Rendering only
	// its descriptor head would lose the source applicability proof.
	if cast, ok := arg.(*CastExpression); ok && cast.Binding && len(cast.bindingIntersection) > 1 {
		return cast.String(funcCtx)
	}
	if !isWitnessLambdaArg(arg) {
		if cast, known := f.argumentOverloadView(i, funcCtx); known {
			if cast == nil {
				return arg.String(funcCtx)
			}
			return f.renderProvenArgumentCast(i, cast.String(funcCtx), arg, funcCtx)
		}
	}
	if _, params := f.captureInputFormals(funcCtx); i < len(params) {
		if bound, known := lowerCaptureArgument(funcCtx, params[i], arg); known {
			if bound == nil {
				return renderPlainArg(arg, funcCtx)
			}
			return f.renderProvenArgumentCast(i, bound.String(funcCtx), arg, funcCtx)
		}
	}
	// The invocation descriptor fixes the computational category even when
	// its source operand is a proven boolean. Synthetic accessors may have
	// an I parameter and a Z result; changing that ABI breaks original callers.
	if ps, result, err := callbinding.Descriptor(f.Descriptor); err == nil && len(ps) == len(f.Arguments) {
		switch ps[i] {
		case "B", "S", "C":
			if cast := IntegralNarrowingCast(f.witnessDescriptorParamType(i), arg, false); cast != "" {
				return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
			}
		case "I":
			if condition, ok := boolOperandCondition(arg); ok {
				return booleanStackWord(condition).String(funcCtx)
			}
		case "Ljava/lang/Object;":
			if inner, ok := valueUnwrapSlot(arg).(*FunctionCallExpression); ok && inner != nil && !inner.IsStatic && len(inner.Arguments) != 0 {
				if proof, ok := boundedErasedResultContext(funcCtx); ok && inner.hasCaptureInputConflict(proof) {
					if planned, ok := inner.PlanErasedClassResultUse(proof); ok && (proof.Work == nil || proof.Work.Err() == nil) {
						return planned.String(funcCtx)
					}
				}
			}
			if target := f.externalLowerBoundInput(funcCtx, ps, result, i); target != nil {
				return fmt.Sprintf("(%s)(%s)", target.String(funcCtx), arg.String(funcCtx))
			}
		}
	}
	if view := f.erasedClassArgumentResultView(funcCtx); view != nil {
		return view.String(funcCtx)
	}
	if view := f.erasedConcreteArgumentResultView(i, funcCtx); view != nil {
		return view.String(funcCtx)
	}
	if cast := f.parameterizedOverloadArgCast(i, funcCtx); cast != "" {
		// The value model records the JVM erasure. A poly producer such as
		// emptyList() may instead infer List<Object> in a Java cast context,
		// which cannot directly become Collection<? extends Number>. Restore
		// the proven erased widening first; both casts then have that erasure
		// and neither adds a runtime check or evaluates the argument again.
		raw := f.witnessDescriptorParamType(i).String(funcCtx)
		return fmt.Sprintf("(%s)(%s)(%s)", cast, raw, arg.String(funcCtx))
	}
	if target := f.instantiatedFieldOverloadCast(i, funcCtx); target != "" {
		return f.renderProvenArgumentCast(i, target, arg, funcCtx)
	}
	if target := f.instantiatedMethodResultOverloadCast(i, funcCtx); target != "" {
		return f.renderProvenArgumentCast(i, target, arg, funcCtx)
	}
	if target := f.covariantOverloadResultCast(i, funcCtx); target != "" {
		return f.renderProvenArgumentCast(i, target, arg, funcCtx)
	}
	if c, ok := arg.(*CastExpression); ok && c.Binding {
		return f.renderProvenArgumentCast(i, c.TargetType.String(funcCtx), c.Value, funcCtx)
	}
	if bridge := f.streamFunctionInputBridge(i); bridge != nil {
		raw := types.NewJavaClass("java.util.function.Function").String(funcCtx)
		return fmt.Sprintf("(%s)(%s)(%s)", bridge.String(funcCtx), raw, arg.String(funcCtx))
	}
	// Enum.valueOf can require an unchecked Class conversion to satisfy the recursive enum bound.
	if i == 0 {
		if cast := f.enumValueOfClassArgCast(funcCtx); cast != "" {
			return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
		}
		if cast := f.enumSetNoneOfClassArgCast(funcCtx); cast != "" {
			return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
		}
	}
	if cast := f.delegationFactoryResultCast(i, arg, funcCtx); cast != "" {
		return f.renderProvenArgumentCast(i, cast, arg, funcCtx)
	}
	if cast := f.thisCtorOverloadArgCast(i, funcCtx); cast != "" {
		return f.renderProvenArgumentCast(i, cast, arg, funcCtx)
	}
	if cast := f.delegationDescriptorBindingCast(i, arg, funcCtx); cast != "" {
		return f.renderProvenArgumentCast(i, cast, arg, funcCtx)
	}
	if cast := f.allocationDescriptorBindingCast(i, arg, funcCtx); cast != "" {
		return f.renderProvenArgumentCast(i, cast, arg, funcCtx)
	}
	if cast := f.rawConstructorBindingCast(i, arg, funcCtx); cast != "" {
		return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
	}
	if cast := f.wildcardObjectParamRawCast(i, funcCtx); cast != "" {
		return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
	}
	// An erased functional formal can reject a method reference whose instantiated SAM has a typed
	// receiver or argument.
	if cast := f.ctorRawFISAMMethodRefCast(i, funcCtx); cast != "" {
		return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
	}
	// A lambda / method-ref passed to a method on a RAW generic receiver lost the source's
	// `(Consumer<FieldReader>) e -> ...` functional-interface cast (raw receiver erases the SAM). Re-add it.
	if cast := f.lambdaArgFunctionalCast(i, funcCtx); cast != "" {
		return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
	}
	// A lambda / method-ref passed to a fluent method on a RAW JDK generic receiver (Stream/Optional)
	// lost the source's functional-interface cast (the raw receiver erased the SAM). Re-add it.
	if cast := f.lambdaArgRawJDKReceiverCast(i, funcCtx); cast != "" {
		return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
	}
	// A lambda / method-ref passed to the OVERLOADED java.security.AccessController.doPrivileged is
	// ambiguous (PrivilegedAction vs PrivilegedExceptionAction). Re-add the source's FI cast.
	if cast := f.doPrivilegedFunctionalCast(i, funcCtx); cast != "" {
		return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
	}
	if isWitnessLambdaArg(arg) {
		if cast, _ := f.argumentOverloadView(i, funcCtx); cast != nil {
			return f.renderProvenArgumentCast(i, cast.String(funcCtx), arg, funcCtx)
		}
	}
	// Restore the wildcard conversion erased from a same-class constructor delegation argument.
	if cast := f.ctorWildcardArgCast(i, funcCtx); cast != "" {
		return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
	}
	// Restore the bare class formal erased from a same-class constructor delegation argument.
	if cast := f.thisCtorTypeVarArgCast(i, funcCtx); cast != "" {
		return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
	}
	// Recover the raw comparator view when an erased companion operand prevents inference for the
	// selected platform sort or search method.
	if cast := f.comparatorRawArgCast(i, funcCtx); cast != "" {
		return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
	}
	// A `super(...)` argument feeding a bare type-variable parameter of the superclass constructor lost
	// the source's implicit type-variable typing (the value erased to Object/the bound); re-emit the
	// erased `(N)` cast recovered from the super ctor Signature + the subclass's extends clause.
	if cast := f.superCtorTypeVarArgCast(i, funcCtx); cast != "" {
		return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
	}
	// Recover an erased cast when the selected generic declaration and enclosing class constrain
	// the argument to a bare formal.
	if cast := f.sameClassStaticMethodTypeVarArgCast(i, funcCtx); cast != "" {
		return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
	}
	// Bind an erased argument cast from the receiver or independent operands.
	if cast := f.enclosingTypeVarArgCast(i, funcCtx); cast != "" {
		return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
	}
	if cast := f.wildcardArgInvariantAddCast(i, funcCtx); cast != "" {
		return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
	}
	if cast := f.invariantGenericArgumentBridge(i, funcCtx); cast != "" {
		return f.renderProvenArgumentCast(i, cast, arg, funcCtx)
	}
	if cast := f.nestedGenericErasureArgCast(i, arg, funcCtx); cast != "" {
		return fmt.Sprintf("(%s)(%s)", cast, arg.String(funcCtx))
	}
	// Witness-based conversion: pin javac overload resolution to the bytecode
	// descriptor (null vs String.valueOf(Object) vs valueOf(char[]); array vs Object).
	// Specialized helpers above already returned if they fired.
	if IsNullLiteral(UnpackSoltValue(arg)) && f.staticCallHasUniqueErasedBinding(funcCtx) {
		// A complete unique non-generic static target also accepts untyped null.
		// Its formal may be inaccessible to this source unit; naming that type
		// would reject a valid original call. Competing/unknown families retain
		// the descriptor pin below, including String.valueOf(Object).
		return arg.String(funcCtx)
	}
	if cast := f.declaredArrayArgumentCast(i, funcCtx); cast != "" {
		return f.renderProvenArgumentCast(i, cast, arg, funcCtx)
	}
	if cast := f.witnessDescriptorArgCast(i, arg, funcCtx); cast != "" {
		return f.renderProvenArgumentCast(i, cast, arg, funcCtx)
	}
	if view := f.scopedReceiverArgument(i, funcCtx); view != nil {
		return f.renderProvenArgumentCast(i, view.String(funcCtx), arg, funcCtx)
	}
	argType := f.FuncType.ParamTypes[i]
	// Recover the generic parameter type the descriptor erased (e.g. BiConsumer<T,V>.accept's
	// param erases to Object): the source carried a `(V)` cast on the argument, so feed the
	// instantiated type back into the mismatch check below to re-emit it. resolvedGeneric records
	// that one of the resolvers recovered a concrete/denotable type, so the erased-type-var cast
	// SUPPRESSION below (calleeParamIsErasedTypeVar) is skipped -- a recovered cast is wanted.
	resolvedGeneric := false
	lowerBoundedParam := false
	if inst, lowerBound := f.instantiatedParamTypeInfo(i, funcCtx); inst != nil {
		if lowerBound {
			wildcard := &types.JavaWildcardType{Variant: "super", Bound: inst}
			if bound, known := lowerCaptureArgument(funcCtx, wildcard, arg); known {
				if bound == nil {
					return renderPlainArg(arg, funcCtx)
				}
				return f.renderProvenArgumentCast(i, bound.String(funcCtx), arg, funcCtx)
			}
		}
		argType = inst
		resolvedGeneric = true
		lowerBoundedParam = lowerBound
	} else if inst := f.sameClassMethodParamType(i, funcCtx); inst != nil {
		argType = inst
		resolvedGeneric = true
	} else if inst := f.resolvedParamType(i, funcCtx); inst != nil {
		// Additive cross-class generic resolver: fires only when the JDK-table and same-class paths
		// declined, covering non-this / non-identity / deep-chain jar-internal receivers.
		argType = inst
		resolvedGeneric = true
	} else if inst := f.genericMethodWitnessArgParamType(i, funcCtx); inst != nil {
		// Independent operands can recover the caller's type variable for an erased generic argument.
		argType = inst
		resolvedGeneric = true
	} else if inst := f.varargsTypeVarArrayArgParamType(i, funcCtx); inst != nil {
		// Restore the generic element type of a varargs array when the invocation witnesses prove it.
		argType = inst
		resolvedGeneric = true
	} else if inst := f.thisCtorTypeVarArrayParamType(i, funcCtx); inst != nil {
		// A same-class constructor delegation can recover its declared generic array formal from the
		// constructor Signature.
		argType = inst
		resolvedGeneric = true
	}
	// Incomplete stack simulation can leave an argument with a nil Type(); a parameter type
	// can likewise be nil for a malformed descriptor. Guard each RawType() behind a nil check
	// so a missing type degrades the per-argument cast logic to a no-op (rendering the argument
	// as-is) instead of nil-dereferencing and panicking the whole method into a stub.
	var expectClassType *types.JavaClass
	var atcClassType *types.JavaClass
	var ok1, ok2 bool
	if argType != nil {
		expectClassType, ok1 = argType.RawType().(*types.JavaClass)
	}
	if at := arg.Type(); at != nil {
		atcClassType, ok2 = at.RawType().(*types.JavaClass)
	}
	if funcCtx != nil {
		if ref, isRef := UnpackSoltValue(arg).(*JavaRef); isRef && ref != nil && ref.WebDeclType != nil {
			if wjc, isClass := ref.WebDeclType.RawType().(*types.JavaClass); isClass && wjc != nil {
				atcClassType, ok2 = wjc, true
			}
		}
	}
	if ok1 && ok2 && expectClassType.Name != atcClassType.Name {
		if !resolvedGeneric && funcCtx != nil {
			if tvName, innerVal := f.retainedReceiverBoundCastArg(arg, expectClassType, funcCtx); tvName != "" {
				return f.renderProvenArgumentCast(i, tvName, innerVal, funcCtx)
			}
		}
		if expectClassType.Name != "java.lang.Object" && !suppressTypeVarArgCast(funcCtx, atcClassType, expectClassType) &&
			!(!resolvedGeneric && f.unprovenWideningArgCast(arg.Type(), argType, funcCtx)) &&
			!(!resolvedGeneric && f.unprovenInheritedFormalUpcast(arg, atcClassType, expectClassType, funcCtx)) &&
			!(!resolvedGeneric && f.calleeParamIsErasedTypeVar(i, funcCtx)) &&
			!(!resolvedGeneric && f.calleeParamReferencesMethodTypeVar(i, atcClassType, expectClassType, funcCtx)) &&
			!(!resolvedGeneric && f.superCtorArgMatchesSuperTypeArg(atcClassType, expectClassType, funcCtx)) &&
			!(!resolvedGeneric && jdkCalleeParamIsErasedTypeVar(f.ClassName, f.FunctionName, i, len(f.Arguments), argType, funcCtx)) &&
			!classLiteralArgToClassParam(arg, expectClassType, funcCtx) {
			return f.renderProvenArgumentCast(i, argType.String(funcCtx), arg, funcCtx)
		}
		if cast := f.boundedObjectToEnclosingTypeVarArgCast(i, atcClassType, expectClassType, resolvedGeneric, arg, funcCtx); cast != "" {
			return f.renderProvenArgumentCast(i, cast, arg, funcCtx)
		}
		if rawBridge := f.retainedErasedMethodParamRawBridge(i, arg, funcCtx); rawBridge != "" {
			return fmt.Sprintf("(%s)(%s)", rawBridge, arg.String(funcCtx))
		}
	} else if resolvedParameterizedArgCast(funcCtx, argType, resolvedGeneric, lowerBoundedParam, arg) {
		// Compare an instantiated parameterized formal with its erased operand even when it bypasses
		// class-only checks.
		argStr := arg.String(funcCtx)
		argTypeStr := argType.String(funcCtx)
		arg = NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
			return out.WriteString(fmt.Sprintf("(%s)(%s)", argTypeStr, argStr))
		}, func() types.JavaType {
			return argType
		})
	} else if rawBridge := retainedErasedParamArgRawBridge(funcCtx, argType, resolvedGeneric, arg); rawBridge != "" {
		// An operand statically typed as an erased/partially-erased parameterization
		// or fixed-Object subtype (e.g. `Function<Object, Object>` or `Properties`)
		// is invariant and not convertible to a recovered parameterized formal;
		// bridging through the shared raw erasure introduces zero runtime checkcast cost.
		argStr := arg.String(funcCtx)
		if lowerBoundedParam {
			argTypeStr := argType.String(funcCtx)
			arg = NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
				return out.WriteString(fmt.Sprintf("(%s)((%s)(%s))", argTypeStr, rawBridge, argStr))
			}, func() types.JavaType {
				return argType
			})
		} else {
			arg = NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
				return out.WriteString(fmt.Sprintf("(%s)(%s)", rawBridge, argStr))
			}, func() types.JavaType {
				return argType
			})
		}
	} else if rawBridge := f.retainedErasedMethodParamRawBridge(i, arg, funcCtx); rawBridge != "" {
		argStr := arg.String(funcCtx)
		arg = NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
			return out.WriteString(fmt.Sprintf("(%s)(%s)", rawBridge, argStr))
		}, func() types.JavaType {
			return argType
		})
	} else if rawBridge := f.retainedBoundedZeroArgFactoryRawBridge(i, argType, resolvedGeneric, arg, funcCtx); rawBridge != "" {
		argStr := arg.String(funcCtx)
		arg = NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
			return out.WriteString(fmt.Sprintf("(%s)(%s)", rawBridge, argStr))
		}, func() types.JavaType {
			return argType
		})
	} else if targetBridge, rawBridge := f.retainedErasedStaticFactoryArgBridge(i, argType, resolvedGeneric, arg, funcCtx); rawBridge != "" {
		argStr := arg.String(funcCtx)
		if targetBridge != "" {
			arg = NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
				return out.WriteString(fmt.Sprintf("(%s)((%s)(%s))", targetBridge, rawBridge, argStr))
			}, func() types.JavaType {
				return argType
			})
		} else {
			arg = NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
				return out.WriteString(fmt.Sprintf("(%s)(%s)", rawBridge, argStr))
			}, func() types.JavaType {
				return argType
			})
		}
	} else if targetBridge, rawBridge := f.retainedErasedStaticFactoryChainArgBridge(i, argType, resolvedGeneric, arg, funcCtx); rawBridge != "" {
		argStr := arg.String(funcCtx)
		if targetBridge != "" {
			arg = NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
				return out.WriteString(fmt.Sprintf("(%s)((%s)(%s))", targetBridge, rawBridge, argStr))
			}, func() types.JavaType {
				return argType
			})
		} else {
			arg = NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
				return out.WriteString(fmt.Sprintf("(%s)(%s)", rawBridge, argStr))
			}, func() types.JavaType {
				return argType
			})
		}
	} else if boundCast := f.retainedBoundedMethodTypeVarArgCast(i, arg, funcCtx); boundCast != "" {
		return f.renderProvenArgumentCast(i, boundCast, arg, funcCtx)
	} else if arrayParamRefArgCast(argType, arg, funcCtx) {
		// A scalar reference needs an array view when the selected descriptor consumes an array.
		argStr := arg.String(funcCtx)
		argTypeStr := argType.String(funcCtx)
		arg = NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
			return out.WriteString(fmt.Sprintf("(%s)(%s)", argTypeStr, argStr))
		}, func() types.JavaType {
			return argType
		})
	} else if f.typeVarArrayArgCast(ok1, resolvedGeneric, expectClassType, arg, funcCtx) {
		// A reference array argument can require an unchecked conversion to a denotable bare formal.
		argStr := arg.String(funcCtx)
		argTypeStr := argType.String(funcCtx)
		arg = NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
			return out.WriteString(fmt.Sprintf("(%s)(%s)", argTypeStr, argStr))
		}, func() types.JavaType {
			return argType
		})
	} else if f.typeVarElemArrayArgCast(argType, resolvedGeneric, arg, funcCtx) {
		// The resolver recovered the varargs formal as a denotable type-var array `E[]` but the ARGUMENT
		// is a reference array of a different element type (Object[]); JavaArrayType.RawType() is not a
		// *JavaClass so the class-vs-class branch above never fires. Re-emit the erased `(E[])` cast.
		argStr := arg.String(funcCtx)
		argTypeStr := argType.String(funcCtx)
		arg = NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
			return out.WriteString(fmt.Sprintf("(%s)(%s)", argTypeStr, argStr))
		}, func() types.JavaType {
			return argType
		})
	} else if expectPrim, okp := primerRawType(argType); okp {
		if expectPrim.Name == types.JavaBoolean {
			// The JVM has no boolean opcodes: a boolean argument is pushed as an int
			// constant (iconst_0/iconst_1). Java forbids int->boolean conversion, so values
			// flowing into a boolean parameter must render with boolean literals, including
			// ternary trees like `cond ? 1 : 0`.
			arg = coerceBooleanArgument(arg)
		} else if actualPrim, oka := primerRawType(arg.Type()); oka &&
			actualPrim.Name != types.JavaBoolean && actualPrim.Name != expectPrim.Name {
			// The JVM descriptor pins the EXACT primitive parameter type, but byte/short/char/int
			// all share the int stack category and convert between each other without an opcode, so
			// the argument's static type frequently disagrees with the parameter type. Two failure
			// modes follow if the cast is dropped:
			//   - narrowing (int -> byte/short/char): illegal in invocation context (JLS 5.3),
			//     "possible lossy conversion from int to char";
			//   - widening that changes overloading (char/byte/short -> int): source picks a
			//     DIFFERENT overload than the bytecode (e.g. StringBuilder.append(char) instead of
			//     append(int)), silently changing behavior.
			// Emitting an explicit cast to the descriptor's parameter type reproduces the original
			// invocation exactly. (long/float/double mismatches already carry an i2l/i2d/... opcode
			// that makes the argument type match, so this fires only for the int-category gap.)
			argStr := arg.String(funcCtx)
			argTypeStr := expectPrim.Name
			arg = NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
				return out.WriteString(fmt.Sprintf("(%s)(%s)", argTypeStr, argStr))
			}, func() types.JavaType {
				return argType
			})
		}
	}
	// Restore the descriptor-selected null argument when multiple arity-compatible reference
	// overloads would bind.

	if castType := f.nullArgDisambiguationCast(i, argType, arg, funcCtx); castType != "" {
		argStr := arg.String(funcCtx)
		arg = NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
			return out.WriteString(fmt.Sprintf("(%s)(%s)", castType, argStr))
		}, func() types.JavaType {
			return argType
		})
	}

	return renderPlainArg(arg, funcCtx)
}

// renderPlainArg renders a value as a call argument with no synthesized cast, falling back to the raw
// variable id when String() yields empty (an incompletely simulated ref).
func renderPlainArg(arg JavaValue, funcCtx *class_context.ClassContext) string {
	argStr := arg.String(funcCtx)
	if argStr == "" {
		if ref, ok := arg.(*JavaRef); ok && ref != nil && ref.Id != nil {
			argStr = ref.Id.String()
		}
	}
	return argStr
}

// nullArgDisambiguationCast recovers the reference target that selects the original descriptor
// for a null operand.
func (f *FunctionCallExpression) nullArgDisambiguationCast(i int, argType types.JavaType, arg JavaValue, funcCtx *class_context.ClassContext) string {
	if argType == nil {
		return ""
	}
	if !IsNullLiteral(UnpackSoltValue(arg)) {
		return ""
	}
	// Only reference formals (class/array) — primitives never receive null in valid bytecode.
	if _, isPrim := argType.RawType().(*types.JavaPrimer); isPrim {
		return ""
	}
	// Gate on genuine overload ambiguity: only cast when the callee has another same-arity overload with a
	// different descriptor. This keeps non-overloaded (and generic-inference-sensitive) calls' null args
	// bare, so javac's type-variable inference is never smashed.
	// HasOverloadedSameArity inspects the ENCLOSING class's method table; for a foreign
	// receiver it says nothing about the callee's overload family.
	if funcCtx != nil && funcCtx.RetainUnprovedSource && f.ClassName != "" && !sameClassInvokeCallee(f, funcCtx) {
		return ""
	}
	if funcCtx == nil || !funcCtx.HasOverloadedSameArity(f.FunctionName, f.Descriptor) {
		return ""
	}
	return argType.String(&class_context.ClassContext{})
}

// witnessDescriptorParamType is the i-th formal from the bytecode descriptor
// (f.Descriptor), falling back to FuncType.ParamTypes. This is the erased JVM
// type, not a recovered generic instantiation.
func (f *FunctionCallExpression) witnessDescriptorParamType(i int) types.JavaType {
	if f == nil || i < 0 {
		return nil
	}
	if f.Descriptor != "" {
		if mt, err := types.ParseMethodDescriptor(f.Descriptor); err == nil && mt != nil {
			if ft := mt.FunctionType(); ft != nil && i < len(ft.ParamTypes) {
				return ft.ParamTypes[i]
			}
		}
	}
	if f.FuncType != nil && i < len(f.FuncType.ParamTypes) {
		return f.FuncType.ParamTypes[i]
	}
	return nil
}

func isWitnessReferenceType(t types.JavaType) bool {
	if t == nil {
		return false
	}
	if p, isPrim := t.RawType().(*types.JavaPrimer); isPrim {
		return p != nil && p.Name == types.JavaString
	}
	return true
}

func isJavaLangObjectType(t types.JavaType) bool {
	if t == nil {
		return false
	}
	jc, ok := t.RawType().(*types.JavaClass)
	return ok && jc != nil && jc.Name == "java.lang.Object"
}

func sameClassInvokeCallee(f *FunctionCallExpression, funcCtx *class_context.ClassContext) bool {
	if f == nil || funcCtx == nil || f.ClassName == "" || funcCtx.ClassName == "" {
		return false
	}
	a := strings.ReplaceAll(f.ClassName, "/", ".")
	b := strings.ReplaceAll(funcCtx.ClassName, "/", ".")
	return a == b
}

func witnessObjectNullNeedsCast(f *FunctionCallExpression) bool {
	if f == nil {
		return false
	}
	if f.IsSpecialInvoke || f.Kind == InvokeSpecial || f.Kind == InvokeInterface || f.Kind == InvokeStatic {
		return true
	}
	switch f.Kind {
	case InvokeStatic, InvokeSpecial:
		return true
	}
	owner := strings.ReplaceAll(f.ClassName, "/", ".")
	if strings.HasPrefix(owner, "java.") || strings.HasPrefix(owner, "javax.") {
		return true
	}
	// Invokevirtual/interface onto a more-specific reconstructed receiver
	// (inlined `new C().m` whose bytecode owner is generic P.m(T)) must not
	// pin the argument as Object.
	if f.Object != nil {
		if rt := f.Object.Type(); rt != nil {
			if jc, ok := rt.RawType().(*types.JavaClass); ok && jc != nil {
				recv := strings.ReplaceAll(jc.Name, "/", ".")
				if recv != "" && recv != "java.lang.Object" && recv != owner {
					return false
				}
			}
		}
	}
	return true
}

func renderWitnessParamType(param types.JavaType, funcCtx *class_context.ClassContext) string {
	if param == nil {
		return ""
	}
	ctx := funcCtx
	if ctx == nil {
		ctx = &class_context.ClassContext{}
	}
	return param.String(ctx)
}

// witnessDescriptorArgCast returns the cast type that forces javac to bind the
// i-th argument to the bytecode descriptor's formal. Witnesses are evidence of
// the chosen (owner, name, descriptor); they do not mandate a cast on every
// type-string mismatch (that smashed generic inference and lambda SAMs).
//
// Overload family proof is tri-state: Compete pins and Unique omits. Unknown is
// never treated as Unique, but it does not justify guessing an instance
// method's source signature; only the legacy static String-to-Object fallback
// remains. Missing tables are Unknown, never Unique.
func (f *FunctionCallExpression) witnessDescriptorArgCast(i int, arg JavaValue, funcCtx *class_context.ClassContext) string {
	if f == nil || arg == nil {
		return ""
	}
	param := f.witnessDescriptorParamType(i)
	if param == nil || !isWitnessReferenceType(param) {
		return ""
	}
	if f.jdkStaticInferenceFormal(i) {
		return ""
	}
	inner := UnpackSoltValue(arg)
	if IsNullLiteral(inner) {

		if f.calleeParamIsErasedTypeVar(i, funcCtx) {
			return ""
		}
		if jdkCalleeParamIsErasedTypeVar(f.ClassName, f.FunctionName, i, len(f.Arguments), param, funcCtx) {
			return ""
		}
		if isJavaLangObjectType(param) {
			if sameClassInvokeCallee(f, funcCtx) {
				return ""
			}
			proof := f.overloadFamilyProof(funcCtx)
			if proof == overloadUnknown && f.recoverableGenericParamType(i, funcCtx) == nil {
				// A missing family must not make an untyped null look uniquely bound.
				// Preserve the bytecode descriptor with an Object upcast and force
				// the public result to unsupported until the hierarchy is verified.
				f.noteUnknownOverloadFamily(funcCtx)
			}
			if !witnessObjectNullNeedsCast(f) {
				return ""
			}
			isNonCtorInstance := f.Kind != InvokeStatic && f.Kind != InvokeInterface && f.FunctionName != "<init>"
			if isNonCtorInstance {
				switch proof {
				case overloadCompete:
					// pin Object-null when a competing same-arity overload exists
				default:
					// Unknown or unique instance methods (including non-constructor
					// super.m calls) keep source-level inference.
					return ""
				}
			}
		}
		// A null literal is assignable to a recovered instance-generic formal.
		// Casting it to the erased descriptor type (normally Object) makes calls
		// such as List<E>.add(null) ill-typed at source level. Static overloads
		// such as String.valueOf(Object) still require their descriptor pin.
		if !f.IsStatic && f.Kind != InvokeStatic && f.Object != nil {
			if rec := f.recoverableGenericParamType(i, funcCtx); rec != nil && !isJavaLangObjectType(rec) {
				return ""
			}
		}
		// An instance method whose family does not compete cannot be re-bound by an
		// untyped null, while the erased descriptor formal can be a strict
		// supertype of the generic source formal (`Parent<M extends Bound>.m(M)`
		// erases to `m(Bound)`). Casting null to that erasure would narrow the
		// call and javac rejects it. Mirror the Object-formal policy above.
		if funcCtx != nil && !isJavaLangObjectType(param) && !f.IsStatic && !f.IsSpecialInvoke && f.Object != nil &&
			(f.Kind == InvokeVirtual || f.Kind == InvokeInterface) {
			switch f.overloadFamilyProof(funcCtx) {
			case overloadUnique:
				return ""
			case overloadUnknown:
				f.noteUnknownOverloadFamily(funcCtx)
				return ""
			}
		}
		return renderWitnessParamType(param, funcCtx)
	}
	if isWitnessLambdaArg(inner) {
		return ""
	}
	if _, isClassLit := inner.(*JavaClassValue); isClassLit {
		return ""
	}
	at := arg.Type()
	if at != nil && at.IsArray() && !param.IsArray() {
		return f.witnessOverloadPinCast(i, at, param, funcCtx)
	}
	if at != nil && isWitnessReferenceType(at) {
		if at.IsArray() || param.IsArray() {
			return ""
		}
		if witnessSameRawClass(at, param) {
			return ""
		}
		return f.witnessOverloadPinCast(i, at, param, funcCtx)
	}
	return ""
}

func (f *FunctionCallExpression) noteUnknownOverloadFamily(funcCtx *class_context.ClassContext) {
	if f == nil || funcCtx == nil {
		return
	}
	funcCtx.OverloadFamilyUnproven = true
	if funcCtx.OnOverloadUnknown != nil {
		funcCtx.OnOverloadUnknown(f.ClassName, f.FunctionName, f.Descriptor)
	}
}

func isWitnessLambdaArg(v JavaValue) bool {
	cv, ok := UnpackSoltValue(v).(*CustomValue)
	return ok && cv != nil && (cv.Flag == "lambda" || cv.IsMethodRef)
}

func witnessRawClassName(t types.JavaType) string {
	if t == nil {
		return ""
	}
	if n, ok := types.RawClassFQN(t); ok && n != "" {
		return strings.ReplaceAll(n, "/", ".")
	}
	if p, ok := t.RawType().(*types.JavaPrimer); ok && p != nil && p.Name == types.JavaString {
		return "java.lang.String"
	}
	return ""
}

func witnessSameRawClass(argType, param types.JavaType) bool {
	a := witnessRawClassName(argType)
	p := witnessRawClassName(param)
	return a != "" && p != "" && a == p
}

func (f *FunctionCallExpression) witnessOverloadPinCast(i int, argType, param types.JavaType, funcCtx *class_context.ClassContext) string {
	if i == 0 && f.objectFormalWinsBeforeUnboxing(funcCtx) {
		return ""
	}
	if f.calleeParamIsErasedTypeVar(i, funcCtx) {
		return ""
	}
	if atcJC, okA := argType.RawType().(*types.JavaClass); okA && atcJC != nil {
		if paramJC, okP := param.RawType().(*types.JavaClass); okP && paramJC != nil {
			if f.calleeParamReferencesMethodTypeVar(i, atcJC, paramJC, funcCtx) || f.superCtorArgMatchesSuperTypeArg(atcJC, paramJC, funcCtx) {
				return ""
			}
		}
	}
	if jdkCalleeParamIsErasedTypeVar(f.ClassName, f.FunctionName, i, len(f.Arguments), param, funcCtx) {
		return ""
	}
	if funcCtx != nil && argType != nil {
		if jc, ok := argType.RawType().(*types.JavaClass); ok && jc != nil && funcCtx.IsTypeParam(jc.Name) {
			return ""
		}
		// In RetainUnprovedSource mode, a type-variable array `T[]` (such as a
		// `@SafeVarargs` parameter `T...`) passed to an erased `Object[]` formal
		// already selects the array/varargs overload; casting to `(Object[])`
		// erases `T` and creates ambiguity with a scalar `T` overload.
		if funcCtx.RetainUnprovedSource && argType.IsArray() && param != nil && param.IsArray() &&
			argType.ArrayDim() == param.ArrayDim() {
			elem := argType.ElementType()
			pElem := param.ElementType()
			if elem != nil && pElem != nil {
				if ejc, okE := elem.RawType().(*types.JavaClass); okE && ejc != nil && funcCtx.IsTypeParam(ejc.Name) {
					if pjc, okP := pElem.RawType().(*types.JavaClass); okP && pjc != nil && pjc.Name == "java.lang.Object" {
						return ""
					}
				}
			}
		}
	}
	if recovered := f.recoverableGenericParamType(i, funcCtx); recovered != nil && !sameConcreteDescriptorFormal(recovered, param) {
		return ""
	}
	proof := f.overloadFamilyProof(funcCtx)
	switch proof {
	case overloadUnique:
		return ""
	case overloadCompete:
		// Only pin parameter slots whose erased
		// descriptor actually differentiates competing same-arity overloads.
		// Pinning a shared slot (e.g. `removeAll(C, Iterable)` vs `removeAll(C, T)`
		// where slot 0 is `Traversable` in every overload) erases the receiver's
		// type arguments and induces overload ambiguity on the differing slot.
		if !f.overloadSlotDiffersForArg(i, argType, funcCtx) || f.inapplicableOverloads(funcCtx) {
			return ""
		}
	case overloadUnknown:
		// The exact descriptor permits a safe String-to-Object upcast. Record
		// the unresolved family because that cast does not prove metadata
		// completeness or the external method's generic source signature.
		if funcCtx != nil && (isJavaLangObjectType(param) || witnessStealShaped(f, argType, param)) {
			f.noteUnknownOverloadFamily(funcCtx)
		}
		if f.Kind != InvokeStatic || f.FunctionName == "<init>" || f.IsSpecialInvoke ||
			!isJavaLangObjectType(param) || !witnessStringyArg(argType) {
			return ""
		}
		// An unknown static Object overload retains the legacy conservative pin.
		// Unknown instance families may be generic (e.g. Box<T>.set(T)); without
		// their Signature, an Object cast can make the reconstructed call
		// ill-typed. Keep that call unsupported and preserve source inference.
	}
	if argType == nil || param == nil {
		return ""
	}
	aName := argType.String(funcCtx)
	pName := param.String(funcCtx)
	if aName == "" || pName == "" || aName == pName {
		return ""
	}
	if proof == overloadCompete {
		if paramCast := f.retainedParameterizedOverloadPinCast(i, param, funcCtx); paramCast != "" {
			return paramCast
		}
	}
	return renderWitnessParamType(param, funcCtx)
}

// overloadSlotDiffers reports whether parameter slot `i` actually differs across
// the complete set of same-arity overloads of `(f.ClassName, f.FunctionName)`.
// Fails closed (returns true) whenever metadata is incomplete so no necessary
// overload pin is ever omitted.
func (f *FunctionCallExpression) overloadSlotDiffers(i int, funcCtx *class_context.ClassContext) bool {
	return f.overloadSlotDiffersForArg(i, nil, funcCtx)
}

// overloadSlotDiffersForArg reports whether parameter slot `i` differs across
// same-arity overloads of `(f.ClassName, f.FunctionName)` that can compete for
// argType (skipping inapplicable varargs array overloads for non-array args).
func (f *FunctionCallExpression) overloadSlotDiffersForArg(i int, argType types.JavaType, funcCtx *class_context.ClassContext) bool {
	if f == nil || funcCtx == nil || funcCtx.InvocationMetadata == nil || f.Descriptor == "" || f.ClassName == "" {
		return true
	}
	myParams, _, err := callbinding.Descriptor(f.Descriptor)
	if err != nil || i < 0 || i >= len(myParams) {
		return true
	}
	nonArrayArg := argType != nil && !argType.IsArray() && !strings.HasPrefix(myParams[i], "[")
	targetFound, myVarargs, sawArrayOnlyDiff := false, false, false
	start := strings.ReplaceAll(f.ClassName, ".", "/")
	visited := map[string]bool{start: true}
	queue := []string{start}
	for steps := 0; len(queue) > 0 && steps < 32; steps++ {
		cur := queue[0]
		queue = queue[1:]
		meta, known := funcCtx.InvocationMetadata(cur)
		if !known || !meta.MembersComplete {
			return true
		}
		for _, m := range meta.Methods {
			if m.Name != f.FunctionName || m.Static != f.IsStatic {
				continue
			}
			if m.Desc == f.Descriptor {
				targetFound = true
				if m.Varargs {
					myVarargs = true
				}
				continue
			}
			candParams, _, cerr := callbinding.Descriptor(m.Desc)
			if cerr != nil || len(candParams) != len(myParams) || candParams[i] == myParams[i] {
				continue
			}
			// Under JLS §15.12.2, a non-null, non-array reference argument cannot
			// match an array parameter in fixed-arity Phases 1-2, and a fixed-arity
			// target always precedes a Phase 3 varargs overload (such as
			// Set.of(E) vs Set.of(E...) or List.of(E) vs List.of(E...)).
			if nonArrayArg && strings.HasPrefix(candParams[i], "[") {
				sawArrayOnlyDiff = true
				continue
			}
			return true
		}
		if !meta.ParentsComplete {
			return true
		}
		for _, parent := range meta.Parents {
			if parent == "" || parent == "java/lang/Object" || visited[parent] {
				continue
			}
			visited[parent] = true
			queue = append(queue, parent)
		}
	}
	if sawArrayOnlyDiff && (!targetFound || myVarargs) {
		return true
	}
	return false
}

func witnessStealShaped(f *FunctionCallExpression, argType, param types.JavaType) bool {
	if param == nil {
		return false
	}
	if argType != nil && argType.IsArray() && !param.IsArray() {
		return true
	}
	p := witnessRawClassName(param)
	switch p {
	case "java.lang.CharSequence", "java.lang.Appendable":
		return true
	case "java.lang.Object":
		// Unknown must not invent Object pins on String/StringBuffer arguments.
		// String.valueOf / append / println are overloadCompete via the JDK
		// family table. requireNonNull(Object) and generic V formals have no
		// competing String overload; a steal pin becomes (Object)(var1).
		return false
	}
	return false
}

// A generic Signature may describe an ordinary concrete input (for example
// <T> T select(View input)). Recovering that same descriptor formal does not
// create an inference constraint and must not suppress an overload pin. This
// matters when another use has refined the actual local to a parameterized
// subtype: assignment compatibility alone would silently select that subtype's
// overload. Type variables, parameterizations and substituted narrower formals
// still defer to the source-generic conversion paths.
func sameConcreteDescriptorFormal(recovered, physical types.JavaType) bool {
	if recovered == nil || physical == nil {
		return false
	}
	r, rok := recovered.RawType().(*types.JavaClass)
	p, pok := physical.RawType().(*types.JavaClass)
	_, rv := types.TypeVariableName(recovered)
	_, pv := types.TypeVariableName(physical)
	return rok && pok && r != nil && p != nil && !rv && !pv && r.Name != "" && r.Name == p.Name
}

func (f *FunctionCallExpression) recoverableGenericParamType(i int, funcCtx *class_context.ClassContext) types.JavaType {
	if inst := f.instantiatedParamType(i, funcCtx); inst != nil {
		return inst
	}
	if inst := f.sameClassMethodParamType(i, funcCtx); inst != nil {
		return inst
	}
	if inst := f.resolvedParamType(i, funcCtx); inst != nil {
		return inst
	}
	if inst := f.genericMethodWitnessArgParamType(i, funcCtx); inst != nil {
		return inst
	}
	if inst := f.varargsTypeVarArrayArgParamType(i, funcCtx); inst != nil {
		return inst
	}
	if inst := f.thisCtorTypeVarArrayParamType(i, funcCtx); inst != nil {
		return inst
	}
	return nil
}

type overloadProof uint8

const (
	overloadUnknown overloadProof = iota
	overloadUnique
	overloadCompete
)

var jdkSameArityReferenceOverloadFamily = map[string]bool{
	"java.lang.String.valueOf":       true,
	"java.io.PrintStream.print":      true,
	"java.io.PrintStream.println":    true,
	"java.io.PrintWriter.print":      true,
	"java.io.PrintWriter.println":    true,
	"java.lang.StringBuilder.append": true,
	"java.lang.StringBuffer.append":  true,
	"java.lang.StringBuilder.insert": true,
	"java.lang.StringBuffer.insert":  true,
}

func witnessStringyArg(argType types.JavaType) bool {
	switch witnessRawClassName(argType) {
	case "java.lang.String", "java.lang.StringBuffer":
		return true
	}
	return false
}

func jdkKnownSameArityOverload(className, method string) bool {
	if className == "" || method == "" {
		return false
	}
	cn := strings.ReplaceAll(className, "/", ".")
	return jdkSameArityReferenceOverloadFamily[cn+"."+method]
}

func siblingKeysHaveSameArityOverload(name, descriptor string, methodSigs map[string]string) bool {
	return class_context.NameHasSameArityOverloadMap(name, descriptor, methodSigs)
}

// siblingHierarchyProof requires every ancestor table. Seeing one class is not
// evidence that an unresolved parent has no competing method.
func siblingHierarchyProof(ctx *class_context.ClassContext, className, method, descriptor string) (found, compete bool) {
	if ctx == nil || ctx.SiblingClassSig == nil || className == "" {
		return false, false
	}
	active, done := map[string]bool{}, map[string]bool{}
	complete, target, conflict := true, false, false
	var walk func(string)
	walk = func(n string) {
		n = strings.ReplaceAll(n, ".", "/")
		if active[n] {
			complete = false
			return
		}
		if done[n] {
			return
		}
		active[n] = true
		defer func() { active[n] = false; done[n] = true }()
		_, ms, ok := ctx.SiblingClassSig(n)
		if !ok {
			complete = false
			return
		}
		if _, ok := ms[class_context.MethodDescKey(method, descriptor)]; ok {
			target = true
		}
		conflict = conflict || siblingKeysHaveSameArityOverload(method, descriptor, ms)
		if ctx.SiblingSuperTypes == nil {
			complete = false
			return
		}
		parents, ok := ctx.SiblingSuperTypes(n)
		if !ok {
			complete = false
			return
		}
		for _, parent := range parents {
			walk(parent)
		}
	}
	walk(className)
	return (complete && target) || conflict, conflict
}

func (f *FunctionCallExpression) overloadFamilyProof(funcCtx *class_context.ClassContext) overloadProof {
	if f == nil || f.FunctionName == "" || f.Descriptor == "" {
		return overloadUnknown
	}
	if funcCtx != nil && funcCtx.InvocationMetadata != nil {
		family, err := callbinding.FamilyOf(callbinding.Witness{Owner: strings.ReplaceAll(f.ClassName, ".", "/"), Name: f.FunctionName, Desc: f.Descriptor}, funcCtx.InvocationMetadata)
		if err == nil {
			switch family.Proof {
			case callbinding.Unique:
				return overloadUnique
			case callbinding.Compete:
				return overloadCompete
			}
		}
	}
	if sameClassInvokeCallee(f, funcCtx) && funcCtx != nil && funcCtx.MethodDescriptors != nil {
		if funcCtx.HasOverloadedSameArity(f.FunctionName, f.Descriptor) {
			return overloadCompete
		}
	}
	if found, compete := siblingHierarchyProof(funcCtx, f.ClassName, f.FunctionName, f.Descriptor); found {
		if compete {
			return overloadCompete
		}
		return overloadUnique
	}
	if jdkKnownSameArityOverload(f.ClassName, f.FunctionName) {
		return overloadCompete
	}
	if funcCtx != nil && f.ClassName != "" {
		owner := strings.ReplaceAll(f.ClassName, "/", ".")
		qualified := owner + "." + f.FunctionName
		if funcCtx.PoolHasSameArityOverload(qualified, f.Descriptor) {
			return overloadCompete
		}
	}
	return overloadUnknown
}

func (f *FunctionCallExpression) calleeHasCompetingOverload(funcCtx *class_context.ClassContext) bool {
	return f.overloadFamilyProof(funcCtx) == overloadCompete
}

// HasDescriptorOverloadConflict reports Compete only. Unknown is not Unique.
func (f *FunctionCallExpression) HasDescriptorOverloadConflict(funcCtx *class_context.ClassContext) bool {
	return f.calleeHasCompetingOverload(funcCtx)
}

// varargsTypeVarSpread recognizes only a positively identified generic varargs
// declaration. A T[] Signature says nothing about ACC_VARARGS: an ordinary
// fixed-arity method can legally receive an explicitly allocated reference array.
// Read the exact descriptor's original flags and Signature together; arity-only
// maps and missing metadata never grant permission to change call syntax.
func (f *FunctionCallExpression) varargsTypeVarSpread(funcCtx *class_context.ClassContext) ([]JavaValue, int, bool) {
	if f == nil || f.Kind == InvokeDynamic || funcCtx == nil || funcCtx.InvocationMetadata == nil || funcCtx.SiblingClassSig == nil {
		return nil, 0, false
	}
	n := len(f.Arguments)
	if n == 0 {
		return nil, 0, false
	}
	// Last actual argument must be a FRESH 1-D array literal (new X[]{...}); a sized/empty `new X[len]`
	// (no initializer) carries no spreadable elements and is left as-is.
	ne, ok := UnpackSoltValue(f.Arguments[n-1]).(*NewExpression)
	if !ok || !ne.IsArray() || ne.Initializer == nil || ne.JavaType.ArrayDim() != 1 {
		return nil, 0, false
	}
	// Callee's last formal parameter (from its generic Signature) must be a 1-D array whose element is a
	// type variable declared by the callee method or its declaring class.
	internal := strings.ReplaceAll(f.ClassName, ".", "/")
	family, err := callbinding.FamilyOf(callbinding.Witness{Owner: internal, Name: f.FunctionName, Desc: f.Descriptor}, funcCtx.InvocationMetadata)
	if err != nil || !family.Complete || family.Proof != callbinding.Unique || family.Target == nil || !family.Target.Varargs || family.Target.Bridge || family.Target.Static != f.IsStatic || !f.varargsSpreadHasOneSourceDeclaration(funcCtx, internal) {
		return nil, 0, false
	}
	declaring, classSig, sig := erasedInvocationDeclaration(funcCtx, internal, f.FunctionName, f.Descriptor)
	if declaring == "" || sig == "" {
		return nil, 0, false
	}
	physical, result, err := callbinding.Descriptor(f.Descriptor)
	_, signatureParams, signatureResult := types.ParseMethodSignatureFull(sig, funcCtx)
	bounds := erasedInvocationBounds(classSig)
	if bounds == nil {
		bounds = map[string]string{}
	}
	for name, bound := range erasedInvocationBounds(sig) {
		bounds[name] = bound // Method variables shadow class variables.
	}
	if err != nil || len(physical) != n || len(signatureParams) != n || erasedMethodType(signatureResult, bounds) != result {
		return nil, 0, false
	}
	for i := range physical {
		if erasedMethodType(signatureParams[i], bounds) != physical[i] {
			return nil, 0, false
		}
	}
	_, params, _ := types.ParseMethodSignatureFull(sig, funcCtx)
	if len(params) != n || params[n-1] == nil || !params[n-1].IsArray() || params[n-1].ArrayDim() != 1 {
		return nil, 0, false
	}
	elem := params[n-1].ElementType()
	if elem == nil {
		return nil, 0, false
	}
	raw, ok := elem.RawType().(*types.JavaClass)
	if !ok {
		return nil, 0, false
	}
	name := raw.Name
	isFormal := false
	for _, tn := range types.MethodFormalTypeParamNames(sig) {
		if tn == name {
			isFormal = true
			break
		}
	}
	if !isFormal {
		// A class variable is fixed by a receiver view, not invocation inference.
		return nil, 0, false
	}
	component := bindingType(ne.ElementType())
	if len(ne.Initializer) == 0 || erasedMethodType(elem, bounds) != component {
		return nil, 0, false
	}
	// javac allocates a new pack using its inferred type's erasure. Preserve
	// the original JVM component, not just assignability to the array parameter.
	// With the declared first bound and every element's source erasure exactly
	// equal to that component, inference cannot introduce a narrower/different
	// runtime array. Null, primitive boxing, nested arrays and missing lexical
	// bounds supply no such proof. Keep the explicit array in those cases.
	for _, item := range ne.Initializer {
		if item == nil {
			return nil, 0, false
		}
		view := item.Type()
		switch value := UnpackSoltValue(item).(type) {
		case *JavaRef:
			if value == nil || value.typ == nil || value.CustomValue != nil || value.StackVar != nil {
				return nil, 0, false
			}
			if value.WebDeclType != nil {
				view = value.WebDeclType
			}
		case *JavaLiteral:
			if value == nil {
				return nil, 0, false
			}
			if _, stringLiteral := value.Data.(string); !stringLiteral || component != "Ljava/lang/String;" {
				return nil, 0, false
			}
		default:
			// Generic/poly calls and fields can have a source type distinct from
			// their physical descriptor. Retain their explicit array context.
			return nil, 0, false
		}
		actual, known := SourceTypeErasure(view, funcCtx)
		if !known || actual != component {
			return nil, 0, false
		}
	}
	return ne.Initializer, n - 1, true
}

// Spreading changes source arity. The ordinary same-arity family proof does
// not exclude a fixed-arity overload with the expanded argument count. Until
// expanded generic overload resolution is proved, require a complete hierarchy
// with a single non-bridge descriptor for this source member name.
func (f *FunctionCallExpression) varargsSpreadHasOneSourceDeclaration(ctx *class_context.ClassContext, owner string) bool {
	seen := map[string]bool{}
	pending := []string{owner}
	scanned := 0
	for len(pending) > 0 {
		if len(seen) >= 64 {
			return false
		}
		n := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[n] {
			continue
		}
		seen[n] = true
		c, known := ctx.InvocationMetadata(n)
		if !known || c.Name != n || !c.MembersComplete || !c.ParentsComplete {
			return false
		}
		scanned += len(c.Methods) + len(c.Parents)
		if scanned > 4096 {
			return false
		}
		for _, m := range c.Methods {
			if m.Name == f.FunctionName && !m.Bridge && m.Desc != f.Descriptor {
				return false
			}
		}
		pending = append(pending, c.Parents...)
	}
	return true
}

func isObjectReturningPolymorphicSignatureMethod(className, methodName string) bool {
	switch className {
	case "java.lang.invoke.MethodHandle":
		switch methodName {
		case "invoke", "invokeExact", "invokeBasic",
			"linkToVirtual", "linkToStatic", "linkToSpecial", "linkToInterface", "linkToNative":
			return true
		}
	case "java.lang.invoke.VarHandle":
		switch methodName {
		case "get", "getVolatile", "getOpaque", "getAcquire",
			"compareAndExchange", "compareAndExchangeAcquire", "compareAndExchangeRelease",
			"getAndSet", "getAndSetAcquire", "getAndSetRelease",
			"getAndAdd", "getAndAddAcquire", "getAndAddRelease",
			"getAndBitwiseOr", "getAndBitwiseOrAcquire", "getAndBitwiseOrRelease",
			"getAndBitwiseAnd", "getAndBitwiseAndAcquire", "getAndBitwiseAndRelease",
			"getAndBitwiseXor", "getAndBitwiseXorAcquire", "getAndBitwiseXorRelease":
			return true
		}
	}
	return false
}

// polymorphicSignatureCastType recovers the return cast needed to reproduce a
// signature-polymorphic call's original descriptor under JVMS 2.9.3 / JLS 15.12.3.
func (f *FunctionCallExpression) polymorphicSignatureCastType(funcCtx *class_context.ClassContext) (string, bool) {
	if !isObjectReturningPolymorphicSignatureMethod(f.ClassName, f.FunctionName) {
		return "", false
	}
	if f.FuncType == nil || f.FuncType.ReturnType == nil {
		return "", false
	}
	rt := f.FuncType.ReturnType.String(funcCtx)
	switch rt {
	case "", "void", "Object", "java.lang.Object":
		return "", false
	}
	return rt, true
}

// StatementString renders the invocation as a JLS 14.8 StatementExpression,
// omitting any outer JLS 15.12.3 return-type cast that would make the
// expression an invalid standalone statement.
func (f *FunctionCallExpression) StatementString(funcCtx *class_context.ClassContext) (source string) {
	if funcCtx != nil && funcCtx.SourceGenericInvocation != nil {
		observe := funcCtx.SourceGenericInvocation
		observe(f, "", false)
		defer func() { source = observe(f, source, true) }()
	}
	if source, known := f.ProvedPrivateFieldAccess(funcCtx, true); known {
		return source
	}
	if f != nil && funcCtx != nil && funcCtx.SourceMemberDelegation != nil && f.HasOriginPC && f.FunctionName == "<init>" {
		if ref, ok := UnpackSoltValue(f.Object).(*JavaRef); ok && ref != nil && ref.IsThis {
			args := make([]any, len(f.Arguments))
			for i, v := range f.Arguments {
				args[i] = v
			}
			if src, known := funcCtx.SourceMemberDelegation(f.ClassName, f.Descriptor, f.OriginPC, args); known {
				return src
			}
		}
	}
	return f.renderCall(funcCtx)
}

// ProvedPrivateFieldAccess applies only the original invocation/ownership proof.
// Statement context permits a plain assignment, while a value occurrence needs
// parentheses to preserve its original precedence in a surrounding expression.
func (f *FunctionCallExpression) ProvedPrivateFieldAccess(funcCtx *class_context.ClassContext, statement bool) (string, bool) {
	if f != nil && funcCtx != nil && funcCtx.SourcePrivateGetter != nil && f.Kind == InvokeStatic {
		args := make([]any, len(f.Arguments))
		for i, a := range f.Arguments {
			args[i] = a
		}
		if source, known := funcCtx.SourcePrivateGetter(f.ClassName, f.FunctionName, f.Descriptor, func() int {
			if f.HasOriginPC {
				return f.OriginPC
			}
			return -1
		}(), args, statement); known {
			return source, true
		}
	}
	return "", false
}

func (f *FunctionCallExpression) String(funcCtx *class_context.ClassContext) (source string) {
	if funcCtx != nil && funcCtx.SourceGenericInvocation != nil {
		observe := funcCtx.SourceGenericInvocation
		observe(f, "", false)
		defer func() { source = observe(f, source, true) }()
	}
	if source, known := f.ProvedPrivateFieldAccess(funcCtx, false); known {
		return source
	}

	if f != nil && funcCtx != nil && funcCtx.SourceMemberDelegation != nil && f.HasOriginPC && f.FunctionName == "<init>" {
		if ref, ok := UnpackSoltValue(f.Object).(*JavaRef); ok && ref != nil && ref.IsThis {
			args := make([]any, len(f.Arguments))
			for i, v := range f.Arguments {
				args[i] = v
			}
			if src, known := funcCtx.SourceMemberDelegation(f.ClassName, f.Descriptor, f.OriginPC, args); known {
				return src
			}
		}
	}

	if castType, ok := f.polymorphicSignatureCastType(funcCtx); ok {
		// Parenthesize the signature-polymorphic cast before member selection to preserve precedence.

		return fmt.Sprintf("((%s)(%s))", castType, f.renderCall(funcCtx))
	}
	return f.renderCall(funcCtx)
}

func (f *FunctionCallExpression) renderCall(funcCtx *class_context.ClassContext) (source string) {
	if funcCtx.SourceLexicalInvocationReceiver != nil {
		if receiver, known := funcCtx.SourceLexicalInvocationReceiver(f); known {
			if receiver != "" || class_context.SafeIdentifier(f.FunctionName) != "yield" {
				if args, valid := f.DescriptorArgumentStrings(funcCtx); valid {
					receiver, events := funcCtx.InvocationReceiverSource(receiver)
					// A certified empty receiver denotes an unqualified lexical call.
					if receiver != "" {
						receiver += "."
					}
					return receiver + class_context.SafeIdentifier(f.FunctionName) + "(" + strings.Join(args, ",") + ")" + events
				}
			}
		}
	}
	if bridge, ok := f.constructorCheckedInvokeView(funcCtx); ok {
		return bridge
	}
	if bridge, ok := f.privateNestBridgeCall(funcCtx); ok {
		return bridge
	}
	genericReceiver := ""
	if funcCtx != nil && funcCtx.SourceGenericReceiver != nil {
		genericReceiver, _ = funcCtx.SourceGenericReceiver(f)
	}
	genericBound := funcCtx != nil && funcCtx.SourceGenericInvocationBound != nil && funcCtx.SourceGenericInvocationBound(f)
	if !f.bindingPlanned && genericReceiver == "" && !genericBound {
		if planned, ok := f.planWildcardReceiverWrite(funcCtx); ok {
			return planned.renderCall(funcCtx)
		}
		if planned, ok := f.planErasedMethodInput(funcCtx); ok {
			return planned.renderCall(funcCtx)
		}
		if planned, ok := f.planErasedInvocation(funcCtx); ok {
			return planned.renderCall(funcCtx)
		}
		if planned, ok := f.planIncompleteErasedOwner(funcCtx); ok {
			return planned.renderCall(funcCtx)
		}
		if planned, ok := f.planErasedNullBinding(funcCtx); ok {
			return planned.renderCall(funcCtx)
		}
		if planned, ok := f.planCallBinding(funcCtx); ok {
			return planned.renderCall(funcCtx)
		}
		if disambiguated := f.retainedDisambiguateGenericStaticOverload(funcCtx); disambiguated != "" {
			return disambiguated
		}
	}
	paramStrs := f.ArgumentStrings(funcCtx)
	if f.FunctionName == "<init>" {
		if f.ClassName == funcCtx.ClassName {
			if ref, ok := UnpackSoltValue(f.Object).(*JavaRef); ok && ref != nil &&
				(ref.IsThis || ref.IsThisAlias) {
				return fmt.Sprintf("this(%s)", strings.Join(paramStrs, ","))
			}
			return fmt.Sprintf("%s(%s)", f.Object.String(funcCtx), strings.Join(paramStrs, ","))
		} else if f.ClassName == funcCtx.SupperClassName {
			return fmt.Sprintf("super(%s)", strings.Join(paramStrs, ","))
		}
	}
	// Record javac lowering order independently from runtime evaluation. Only
	// family-certified comments move; receiver tokens still precede arguments.
	var registration string
	receiverSource := func(text string) string {
		receiver, events := funcCtx.InvocationReceiverSource(text)
		registration += events
		return receiver
	}
	defer func() { source += registration }()
	functionName := class_context.SafeIdentifier(f.FunctionName)
	if genericReceiver != "" {
		return fmt.Sprintf("((%s)(%s)).%s(%s)", genericReceiver, receiverSource(f.Object.String(funcCtx)), functionName, strings.Join(paramStrs, ","))
	}
	if view := f.optionalGenericThrowsReceiver(funcCtx); view != nil {
		return fmt.Sprintf("((%s)(%s)).%s(%s)", view.String(funcCtx), receiverSource(f.Object.String(funcCtx)), functionName, strings.Join(paramStrs, ","))
	}

	// Select super for a non-constructor invokespecial on this whose target is a superclass
	// declaration. Virtual dispatch could call the overriding method.
	if f.IsSpecialInvoke && f.FunctionName != "<init>" && f.ClassName != "" && !f.isCurrentClass(funcCtx) {
		if ref, ok := UnpackSoltValue(f.Object).(*JavaRef); ok && ref != nil && (ref.IsThis || ref.IsThisAlias) {
			// A default-method invokespecial on a direct superinterface uses the qualified interface super
			// form.
			if q := f.interfaceDefaultSuperQualifier(funcCtx); q != "" {
				return fmt.Sprintf("%s.super.%s(%s)", q, functionName, strings.Join(paramStrs, ","))
			}
			return fmt.Sprintf("super.%s(%s)", functionName, strings.Join(paramStrs, ","))
		}
	}

	// A `recv.compare(a, b)` call whose receiver is a wildcard `Comparator<?>`/`Comparator<? super X>`
	// binds to `compare(CAP, CAP)` and rejects the Object arguments; render a raw `((Comparator)(recv))`
	// receiver cast so it becomes an unchecked, behaviour-preserving `compare(Object, Object)`.
	if f.comparatorRawReceiverCast(funcCtx) {
		return fmt.Sprintf("((%s)(%s)).%s(%s)", types.NewJavaClass("java.util.Comparator").String(funcCtx), receiverSource(f.Object.String(funcCtx)), functionName, strings.Join(paramStrs, ","))
	}
	// A `recv.add(x)`/`recv.offer(x)` on a wildcard `Collection<? super E>` receiver rejects the Object
	// argument; render a raw `((Collection)(recv))` receiver cast so it becomes an unchecked add(Object).
	if rawCls := f.collectionAddWildcardReceiverRawCast(funcCtx); rawCls != "" {
		return fmt.Sprintf("((%s)(%s)).%s(%s)", types.NewJavaClass(rawCls).String(funcCtx), receiverSource(f.Object.String(funcCtx)), functionName, strings.Join(paramStrs, ","))
	}
	// A call on a parameterized receiver returning Object whose Object-typed sentinel argument
	// flows into a parameterized formal (e.g. `Map<K, Map<K, V>>.get(k, DEFAULT)`) cannot cast
	// the sentinel without throwing ClassCastException; erase the receiver instead.
	if rawCls := f.retainedErasedObjectArgReceiverRawCast(funcCtx); rawCls != "" {
		return fmt.Sprintf("((%s)(%s)).%s(%s)", types.NewJavaClass(rawCls).String(funcCtx), receiverSource(f.Object.String(funcCtx)), functionName, strings.Join(paramStrs, ","))
	}

	if v, ok := f.Object.(*JavaClassValue); ok {
		if classType, ok2 := v.Type().RawType().(*types.JavaClass); ok2 && classType.Name == funcCtx.ClassName && f.IsStatic && functionName != "yield" {
			// Unqualified static call to a method of the current class (foo() instead of Foo.foo()).
			// Only valid for static dispatch; an instance call on the current class's own class
			// literal (Foo.class.getName()) must keep the `Foo.class` receiver, so it falls through.
			// Never omit the qualifier for 'yield', which is a Java 14+ restricted identifier
			// (JLS §15.12 forbids unqualified `yield(...)` method invocations).
			return fmt.Sprintf("%s(%s)", functionName, strings.Join(paramStrs, ","))
		}
		if f.IsStatic {
			// Static method invocation: the receiver is a type reference, so render the bare type
			// name (Integer.parseInt(...)). JavaClassValue.String() now yields the Class-object
			// literal form `Integer.class`, which is correct for value/instance-receiver positions
			// but wrong here, so bypass it via Type().
			owner := v.Type().String(funcCtx)
			if classType, ok := v.Type().RawType().(*types.JavaClass); ok {
				kind := f.MethodOwnerKind
				if kind == MethodOwnerUnknown && funcCtx.InvocationMetadata != nil {
					if declaration, known := funcCtx.InvocationMetadata(strings.ReplaceAll(classType.Name, ".", "/")); known {
						kind = MethodOwnerClass
						if declaration.IsInterface {
							kind = MethodOwnerInterface
						}
					}
				}
				switch kind {
				case MethodOwnerClass:
					return fmt.Sprintf("%s%s(%s)", funcCtx.StaticClassCallPrefix(classType.Name, f.FunctionName, f.Descriptor), functionName, strings.Join(paramStrs, ","))
				case MethodOwnerInterface:
					return fmt.Sprintf("%s%s(%s)", funcCtx.StaticInterfaceCallPrefix(classType.Name, f.FunctionName, f.Descriptor), functionName, strings.Join(paramStrs, ","))
				}
			}
			return fmt.Sprintf("%s.%s(%s)", owner, functionName, strings.Join(paramStrs, ","))
		}
	}
	obj := UnpackSoltValue(f.Object)
	if !f.IsStatic && IsNullLiteral(obj) && funcCtx != nil && funcCtx.RetainUnprovedSource && f.ClassName != "" {
		// A literal null cannot be a receiver; javac needs the declared owner.
		return fmt.Sprintf("((%s)(null)).%s(%s)", funcCtx.ShortTypeName(f.ClassName), functionName, strings.Join(paramStrs, ","))
	}
	if cv, ok := obj.(*CustomValue); ok && cv.Flag == "lambda" {
		// A lambda / method reference inlined directly as a call receiver has no target type of
		// its own - `(() -> x).get()` does not compile. Supply one by casting to the functional
		// interface the value carries: `((Supplier)(() -> x)).get()`.
		return fmt.Sprintf("((%s)(%s)).%s(%s)", cv.Type().String(funcCtx), receiverSource(cv.String(funcCtx)), functionName, strings.Join(paramStrs, ","))
	}
	// A raw allocation receiver erases functional parameters under JLS 4.8. Recover the
	// allocation's type arguments when the constructor operands and selected invocation prove
	// them.
	if ne, ok := obj.(*NewExpression); ok {
		if s := f.newRecvJDKGenericDiamond(ne, funcCtx); s != "" {
			return fmt.Sprintf("%s.%s(%s)", receiverSource(s), functionName, strings.Join(paramStrs, ","))
		}
	}
	switch obj.(type) {
	case *JavaExpression, *TernaryExpression, *SlotValue, *AssignmentExpression, *CustomValue:
		// CustomValue includes T18 concat recipes (`a + b`). Member access binds
		// tighter than +, so `a + b.getBytes()` is wrong; parenthesize the receiver.
		return fmt.Sprintf("(%s).%s(%s)", receiverSource(f.Object.String(funcCtx)), functionName, strings.Join(paramStrs, ","))
	default:
		// Recover the verified receiver class for a concrete invocation whose local source view is
		// Object.

		if castCls := f.objectReceiverInvokeCast(funcCtx); castCls != "" {
			return fmt.Sprintf("((%s)(%s)).%s(%s)", castCls, receiverSource(f.Object.String(funcCtx)), functionName, strings.Join(paramStrs, ","))
		}
		if castCls := f.crossPackageNonPublicOwnerCast(funcCtx); castCls != "" {
			return fmt.Sprintf("((%s)(%s)).%s(%s)", castCls, receiverSource(f.Object.String(funcCtx)), functionName, strings.Join(paramStrs, ","))
		}

		return fmt.Sprintf("%s.%s(%s)", receiverSource(f.Object.String(funcCtx)), functionName, strings.Join(paramStrs, ","))
	}
}

// crossPackageNonPublicOwnerCast recovers a proven widening receiver cast to
// the bytecode Methodref owner when the caller is in the Methodref owner's own
// package (making a protected or package-private declaration accessible under
// JLS 6.6.1/6.6.2) while the receiver's static type is a subclass in a
// different package (where a protected override or specialized bridge would
// otherwise make the call inaccessible or inapplicable at source level).
func (f *FunctionCallExpression) crossPackageNonPublicOwnerCast(funcCtx *class_context.ClassContext) string {
	if f == nil || funcCtx == nil || !funcCtx.RetainUnprovedSource || funcCtx.InvocationMetadata == nil ||
		f.IsStatic || f.IsSpecialInvoke || f.Kind != InvokeVirtual ||
		f.FunctionName == "<init>" || f.ClassName == "" || f.Object == nil {
		return ""
	}
	recvRaw, ok := types.RawClassFQN(f.Object.Type())
	if !ok || recvRaw == "" || recvRaw == "java.lang.Object" || strings.HasPrefix(recvRaw, "[") {
		return ""
	}
	owner := strings.ReplaceAll(f.ClassName, ".", "/")
	caller := strings.ReplaceAll(funcCtx.ClassName, ".", "/")
	receiver := strings.ReplaceAll(recvRaw, ".", "/")
	if receiver == owner || owner == "java/lang/Object" || strings.HasPrefix(owner, "[") {
		return ""
	}
	ownerPkg := internalPackage(owner)
	if ownerPkg != internalPackage(caller) || internalPackage(receiver) == ownerPkg {
		return ""
	}
	if !callbinding.Assignable("L"+receiver+";", "L"+owner+";", funcCtx.InvocationMetadata) {
		return ""
	}
	// Walk owner and its same-package superclasses to verify the bytecode-selected
	// method is non-public and non-private (protected or package-private).
	visited := map[string]bool{owner: true}
	queue := []string{owner}
	nonPublic := false
	for steps := 0; len(queue) > 0 && steps < 32 && !nonPublic; steps++ {
		cur := queue[0]
		queue = queue[1:]
		meta, known := funcCtx.InvocationMetadata(cur)
		if !known {
			continue
		}
		for _, m := range meta.Methods {
			if m.Name == f.FunctionName && m.Desc == f.Descriptor && !m.Static {
				if m.AccessFlagsKnown && m.AccessFlags&1 == 0 && m.AccessFlags&2 == 0 {
					nonPublic = true
				}
				break
			}
		}
		if nonPublic {
			break
		}
		for _, p := range meta.Parents {
			if p == "" || p == "java/lang/Object" || visited[p] || internalPackage(p) != ownerPkg {
				continue
			}
			visited[p] = true
			queue = append(queue, p)
		}
	}
	if !nonPublic {
		return ""
	}
	return funcCtx.ShortTypeName(f.ClassName)
}

// CanCastObjectReceiver reports whether widening this call's receiver to java.lang.Object
// will still emit a concrete owner cast via objectReceiverInvokeCast.
func (f *FunctionCallExpression) CanCastObjectReceiver(funcCtx *class_context.ClassContext) bool {
	if f == nil || f.IsStatic || f.FunctionName == "<init>" || f.ClassName == "" {
		return false
	}

	ref, ok := UnpackSoltValue(f.Object).(*JavaRef)
	if !ok || ref == nil || ref.IsThis || ref.IsParam {
		return false
	}
	return f.ClassName != "java.lang.Object" && !strings.HasPrefix(f.ClassName, "[")
}

// objectReceiverInvokeCast reports the cast class to wrap an Object-typed invoke receiver in, when the
// bytecode invoke target (f.ClassName) is a concrete reference type distinct from java.lang.Object. This
// repairs member-access sites where the receiver local was null-initialized as Object (and never adopted
// a concrete type due to slot reuse), but the bytecode invoke proves the real value is the target class.
// Returns "" when no cast is wanted. See renderCall.
func (f *FunctionCallExpression) objectReceiverInvokeCast(funcCtx *class_context.ClassContext) string {
	if f.FunctionName == "<init>" || f.ClassName == "" {
		return ""
	}
	// The receiver must be a plain local variable read (a JavaRef), not an expression/ternary/call.
	ref, ok := UnpackSoltValue(f.Object).(*JavaRef)
	if !ok || ref == nil || ref.IsThis || ref.IsParam {
		return ""
	}
	// Only when the receiver's STATIC type is exactly java.lang.Object.
	rt := ref.Type()
	if rt == nil {
		return ""
	}
	if jc, ok := rt.RawType().(*types.JavaClass); !ok || jc == nil || jc.Name != "java.lang.Object" {
		return ""
	}
	// The invoke target class must be a concrete reference type distinct from Object (and not an array,
	// whose member is .length which is field-access not invoke).
	if f.ClassName == "java.lang.Object" {
		return ""
	}
	if strings.HasPrefix(f.ClassName, "[") {
		return ""
	}
	return funcCtx.ShortTypeName(f.ClassName)
}

func coerceBooleanArgument(arg JavaValue) JavaValue {
	switch v := UnpackSoltValue(arg).(type) {
	case *JavaLiteral:
		if prim, ok := primerRawType(v.Type()); ok && prim.Name == types.JavaInteger {
			if iv, ok := v.Data.(int); ok && (iv == 0 || iv == 1) {
				return NewJavaLiteral(iv, types.NewJavaPrimer(types.JavaBoolean))
			}
		}
		return arg
	case *TernaryExpression:
		if v == nil {
			return arg
		}
		coerced := NewTernaryExpression(v.Condition, coerceBooleanArgument(v.TrueValue), coerceBooleanArgument(v.FalseValue))
		coerced.ConditionFromOp = v.ConditionFromOp
		return coerced
	}
	// Any OTHER int-typed value reaching a boolean parameter is a boolean held as an int (the JVM has
	// no boolean storage: a boolean local is stored/reloaded with istore/iload, and javac materializes
	// a boolean value via iconst_0/iconst_1). Java forbids the implicit int->boolean conversion, so a
	// plain `int` local/expression flowing into a boolean parameter fails to recompile ("incompatible
	// types: int cannot be converted to boolean"). Render an explicit `(v) != (0)`, which is the exact
	// boolean meaning of the 0/1 int. Values already typed boolean (comparisons, predicate calls,
	// boolean refs) keep their boolean type, so they are left untouched and we never emit an illegal
	// `(a > b) != (0)`.
	if at := arg.Type(); at != nil {
		if prim, ok := primerRawType(at); ok && prim.Name == types.JavaInteger {
			inner := arg
			return NewStreamingCustomValue(func(funcCtx *class_context.ClassContext, out *workbudget.Writer) error {
				return out.WriteString(fmt.Sprintf("(%s) != (0)", inner.String(funcCtx)))
			}, func() types.JavaType {
				return types.NewJavaPrimer(types.JavaBoolean)
			})
		}
	}
	return arg
}

// IntrinsicBooleanValue reports whether v is boolean BY CONSTRUCTION -- a non-short-circuit boolean
// connective `a & b` / `a | b` / `a ^ b` (boolConnectiveConds), or a ternary whose BOTH arms are
// boolean -- as opposed to a bare variable/slot that merely carries a boolean static type (which may be
// a slot mistyped boolean while actually holding an int). Used to decide when an `int x = <boolean>`
// assignment must re-insert the `? 1 : 0` coercion javac elided.
func IntrinsicBooleanValue(v JavaValue) bool {
	switch u := UnpackSoltValue(v).(type) {
	case *JavaExpression:
		_, _, ok := u.boolConnectiveConds()
		return ok
	case *TernaryExpression:
		return u != nil && isBooleanTyped(u.TrueValue) && isBooleanTyped(u.FalseValue)
	}
	return false
}

// structurallyBooleanForIntCoerce recognizes operations whose result is intrinsically
// restricted to boolean values.
func structurallyBooleanForIntCoerce(v JavaValue, funcCtx *class_context.ClassContext) bool {
	u := UnpackSoltValue(v)
	if u == nil {
		return false
	}
	switch t := u.(type) {
	case *JavaCompare:
		return isBooleanTyped(t)
	case *JavaExpression, *FunctionCallExpression:
		return isBooleanTyped(u)
	case *TernaryExpression:
		// A short-circuit `||`/`&&` materialization is carried as a `(cond) ? 1 : 0` ternary tree whose
		// int-0/1 leaves are recursively foldable to a boolean connective (boolReduce). When it folds to
		// a boolean value it is boolean by construction (not a bare ref), so `? 1 : 0` is safe. A genuine
		// value ternary (`cond ? a : b` over non-bool values) does NOT fold and is left alone.
		return isBooleanTyped(boolReduce(t, funcCtx))
	}
	return false
}

// CoerceIntAssignRHS renders the integer 0 or 1 used by the JVM when a boolean expression
// feeds an int assignment.
func CoerceIntAssignRHS(leftType types.JavaType, rhs JavaValue, funcCtx *class_context.ClassContext) JavaValue {
	if rhs == nil || leftType == nil {
		return rhs
	}

	prim, ok := leftType.RawType().(*types.JavaPrimer)
	if !ok || prim.Name != types.JavaInteger {
		return rhs
	}
	// A decision may reduce to Boolean logic while retaining an int producer
	// view. Its renderer already reconstructs the exact computational word.
	// Wrapping that word again as a conditional makes int the Java condition.
	if isIntTyped(rhs) {
		return rhs
	}
	eligible := OriginalBooleanStackWord(rhs) || IntrinsicBooleanValue(rhs)
	if !eligible {
		eligible = structurallyBooleanForIntCoerce(rhs, funcCtx)
	}
	if !eligible && funcCtx != nil && funcCtx.RetainUnprovedSource && rhs.Type() != nil {
		if rp, isPrim := rhs.Type().RawType().(*types.JavaPrimer); isPrim && rp != nil && rp.Name == types.JavaBoolean {
			eligible = true
		}
	}
	if !eligible {
		return rhs
	}
	inner := rhs
	return NewCustomValue(func(funcCtx *class_context.ClassContext) string {
		return fmt.Sprintf("(%s) ? (1) : (0)", inner.String(funcCtx))
	}, func() types.JavaType {
		return types.NewJavaPrimer(types.JavaInteger)
	})
}

// CoerceBooleanAssignRHS is the INVERSE of CoerceIntAssignRHS: when a boolean-typed target receives an
// int-materialized RHS (the JVM has no boolean storage, so javac emits a boolean value as iconst_0/1 or
// a `cond ? 1 : 0` diamond), Java forbids the implicit int->boolean conversion, so `boolArr[i] = <int>`
// / `boolField = cond ? 1 : 0` fail to recompile ("int cannot be converted to boolean"). This retypes
// the 0/1 leaves to boolean (coerceBooleanArgument: literal 0/1 -> false/true, ternary arms recursively,
// any other int expr -> `(expr) != (0)`) and then folds the resulting boolean diamond into an idiomatic
// connective (boolReduce: `cond ? true : false` -> `cond`). Values already typed boolean (comparisons,
// predicate calls, boolean refs) are returned untouched. Only fires for a boolean leftType and an
// int-typed rhs. Kill-switch shared with the other bool<->int coercion: legacy option.
func CoerceBooleanAssignRHS(leftType types.JavaType, rhs JavaValue, funcCtx *class_context.ClassContext) JavaValue {
	if rhs == nil || leftType == nil {
		return rhs
	}

	prim, ok := leftType.RawType().(*types.JavaPrimer)
	if !ok || prim.Name != types.JavaBoolean {
		return rhs
	}
	// Only an int-typed rhs is a mistyped boolean; a value already boolean needs nothing.
	rt := rhs.Type()
	if rt == nil {
		return rhs
	}
	rprim, ok := rt.RawType().(*types.JavaPrimer)
	if !ok || rprim.Name != types.JavaInteger {
		return rhs
	}
	return boolReduce(coerceBooleanArgument(rhs), funcCtx)
}

func NewFunctionCallExpression(object JavaValue, methodMember *JavaClassMember, funcType *types.JavaFuncType) *FunctionCallExpression {
	return &FunctionCallExpression{
		FuncType:        funcType,
		MethodOwnerKind: methodMember.MethodOwnerKind,
		Object:          object,
		FunctionName:    methodMember.Member,
		ClassName:       methodMember.Name,
		Descriptor:      methodMember.Description,
	}
}

// boundedObjectToEnclosingTypeVarArgCast recovers a cast to a unique in-scope
// bounded type parameter (such as `<T extends Derivative<T>>`) when an argument
// was widened to java.lang.Object and passed to a method formal whose own type
// parameter erased to that same bound.
// =1.
func (f *FunctionCallExpression) boundedObjectToEnclosingTypeVarArgCast(i int, atc, expect *types.JavaClass, resolvedGeneric bool, arg JavaValue, funcCtx *class_context.ClassContext) string {
	if resolvedGeneric || funcCtx == nil || atc == nil || expect == nil ||
		atc.Name != "java.lang.Object" || expect.Name == "java.lang.Object" ||
		IsNullLiteral(UnpackSoltValue(arg)) ||
		!f.calleeParamIsErasedTypeVar(i, funcCtx) {
		return ""
	}
	expectDesc := "L" + strings.ReplaceAll(expect.Name, ".", "/") + ";"
	seen := map[string]bool{}
	var match string
	for _, list := range [][]string{funcCtx.TypeParams, funcCtx.ClassTypeParams} {
		for _, tv := range list {
			if tv == "" || seen[tv] {
				continue
			}
			seen[tv] = true
			erased, known := SourceTypeErasure(types.NewJavaTypeVariable(tv), funcCtx)
			if known && erased == expectDesc {
				if match != "" {
					return ""
				}
				match = tv
			}
		}
	}
	return match
}
