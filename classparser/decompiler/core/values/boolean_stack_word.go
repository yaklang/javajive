package values

import (
	"fmt"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// booleanStackWord keeps JVM computational int words separate from Java Z
// operands. Enumerated captures retain effects and variable dependencies.
func booleanStackWord(value JavaValue) JavaValue {
	// Keep an original load's forwarding cell. Capturing its current ref
	// here would lose a later proved web rebinding and retain the old type.
	if slot, ok := value.(*SlotValue); ok && slot != nil {
		return &booleanStackView{operand: value, word: true}
	}
	if condition, ok := boolOperandCondition(value); ok {
		value = condition
	}
	return &booleanStackView{operand: value, word: true}
}

// IsBooleanStackNarrowing recognizes the int computational category at a Z
// consumer. The producer's type and the method's parameter ABI remain intact.
func IsBooleanStackNarrowing(target types.JavaType, value JavaValue) bool {
	if target == nil || value == nil || value.Type() == nil {
		return false
	}
	to, ok := target.RawType().(*types.JavaPrimer)
	if !ok || to.Name != types.JavaBoolean {
		return false
	}
	from, ok := value.Type().RawType().(*types.JavaPrimer)
	if !ok {
		return false
	}
	switch from.Name {
	case types.JavaInteger, types.JavaByte, types.JavaShort, types.JavaChar:
		return true
	}
	return false
}

// NarrowBooleanStackWord implements JVMS putfield/putstatic/ireturn Z
// narrowing: retain bit zero. Nonzero is incorrect for words such as 2 or -2.
// The operand is evaluated once, including any checks or side effects.
// Preserve a mutable SlotValue forwarding cell lazily so later stack-merge /
// ternary reconstruction or web rebinding still reaches this consumer.
func NarrowBooleanStackWord(value JavaValue) JavaValue {
	if slot, ok := value.(*SlotValue); ok && slot != nil {
		return &booleanStackView{operand: value, deferred: true}
	}
	if view, ok := BooleanStackConsumerView(value); ok {
		return view
	}
	// A rejected graph/category proof must not fall through to a raw Boolean
	// reduction. The renderer records failure separately from its debug text.
	return NewCustomValue(func(ctx *class_context.ClassContext) string { return IncompleteSourceValue(ctx) }, func() types.JavaType { return types.NewJavaPrimer(types.JavaBoolean) })
}

// BooleanStackConsumerView narrows the selected ternary arm at a Z consumer,
// rather than retyping shared literals or changing the condition's nonzero
// semantics. Each selected arm is evaluated exactly once. Canonical Boolean
// operands already represent the correct low bit and need no conversion.
func BooleanStackConsumerView(value JavaValue) (JavaValue, bool) {
	if compact, ok := canonicalIntegerDecisionCondition(value); ok {
		return compact, true
	}
	memo := map[JavaValue]JavaValue{}
	expansion := map[JavaValue]int{}
	active := map[JavaValue]bool{}
	work := 0
	var visit func(JavaValue, int) (JavaValue, bool)
	visit = func(v JavaValue, depth int) (JavaValue, bool) {
		if v == nil || depth > 32 || active[v] {
			return nil, false
		}
		if result, ok := memo[v]; ok {
			return result, true
		}
		work++
		if work > 512 {
			return nil, false
		}
		active[v] = true
		defer delete(active, v)
		if slot, ok := v.(*SlotValue); ok {
			result, ok := visit(slot.val, depth+1)
			if ok {
				memo[v] = result
				expansion[v] = expansion[slot.val]
			}
			return result, ok
		}
		if ternary, ok := v.(*TernaryExpression); ok {
			if ternary.Condition == nil {
				return nil, false
			}
			first, ok := visit(ternary.TrueValue, depth+1)
			if !ok {
				return nil, false
			}
			second, ok := visit(ternary.FalseValue, depth+1)
			if !ok {
				return nil, false
			}
			// Memoization bounds analysis work, but a shared ternary DAG can
			// still expand exponentially when rendered. Bound both dimensions.
			size := 1 + expansion[ternary.TrueValue] + expansion[ternary.FalseValue]
			if size > 512 {
				return nil, false
			}
			result := NewTernaryExpression(ternary.Condition, first, second)
			memo[v] = result
			expansion[v] = size
			return result, true
		}
		if IsBooleanStackNarrowing(types.NewJavaPrimer(types.JavaBoolean), v) {
			result := narrowBooleanLeaf(v)
			memo[v] = result
			expansion[v] = 1
			return result, true
		}
		if isBooleanTyped(v) {
			if literal, ok := v.(*JavaLiteral); ok {
				switch literal.Data.(type) {
				case int, bool:
				default:
					return nil, false
				}
			}
			memo[v] = v
			expansion[v] = 1
			return v, true
		}
		return nil, false
	}
	return visit(value, 0)
}

func narrowBooleanLeaf(value JavaValue) JavaValue {
	if literal, ok := UnpackSoltValue(value).(*JavaLiteral); ok {
		if word, ok := literal.Data.(int); ok {
			return NewJavaLiteral(word&1, types.NewJavaPrimer(types.JavaBoolean))
		}
	}
	if condition, ok := BoolTernaryCondition(UnpackSoltValue(value)); ok {
		return condition
	}
	return &booleanStackView{operand: value}
}

// BooleanLocalDefinitionView preserves the source Boolean store conversion
// when its definition is folded into a use. Keep the original forwarding cell:
// later producer rebinding must still reach this consumer without retyping the
// shared computational word or losing the local's declared Boolean domain.
func BooleanLocalDefinitionView(value JavaValue) (JavaValue, bool) {
	if _, valid := BooleanStackConsumerView(value); !valid {
		return nil, false
	}
	return &booleanStackView{operand: value}, true
}

// A closed operand view gives source-binding visitors the real dependency.
// Neither a flag nor a closure's alleged capture list establishes this fact.
// word converts Z to its computational int; the other view narrows I to Z.
type booleanStackView struct {
	operand  JavaValue
	word     bool
	deferred bool
}

func (v *booleanStackView) Type() types.JavaType {
	if v.word {
		return types.NewJavaPrimer(types.JavaInteger)
	}
	return types.NewJavaPrimer(types.JavaBoolean)
}
func (v *booleanStackView) ReplaceVar(oldID, newID *utils.VariableId) {
	v.operand.ReplaceVar(oldID, newID)
}

func (v *booleanStackView) replaceVarBudget(oldID, newID *utils.VariableId, visits *int) {
	replaceVarChild(v.operand, oldID, newID, visits)
}
func (v *booleanStackView) String(ctx *class_context.ClassContext) string {
	guard := renderGuarded(ctx)
	if guard {
		if beginValueRender(ctx) != nil {
			return ""
		}
		defer endValueRender(ctx)
	}
	if !v.word && v.deferred {
		view, ok := BooleanStackConsumerView(v.operand)
		if !ok {
			return IncompleteSourceValue(ctx)
		}
		text := view.String(ctx)
		if guard && renderRejected(ctx) {
			return ""
		}
		return finishExpressionRender(ctx, guard, text)
	}
	text := v.operand.String(ctx)
	if guard && renderRejected(ctx) {
		return ""
	}
	// A solved reaching web can replace an initially Boolean local with its
	// numeric source declaration. This view still denotes its JVM int word:
	// preserve all bits instead of retaining a stale Boolean-to-int coercion.
	if v.word && !isBooleanTyped(v.operand) && !IsBooleanStackNarrowing(types.NewJavaPrimer(types.JavaBoolean), v.operand) {
		return IncompleteSourceValue(ctx)
	}
	if v.word && isBooleanTyped(v.operand) {
		text = fmt.Sprintf("((%s) ? 1 : 0)", text)
	} else if !v.word && !isBooleanTyped(v.operand) {
		text = fmt.Sprintf("(((%s) & 1) != 0)", text)
	}
	return finishExpressionRender(ctx, guard, text)
}

// BooleanStackWordOperand exposes only the sealed, original numeric view.
// An arbitrary CustomValue cannot acquire this proof by changing its Flag.
func BooleanStackWordOperand(value JavaValue) (JavaValue, bool) {
	v, ok := value.(*booleanStackView)
	if !ok || v == nil || !v.word || isNilJavaValue(v.operand) {
		return nil, false
	}
	return v.operand, true
}

// BooleanStackViewOperand exposes the sealed operand of any booleanStackView
// (int-word or boolean-narrowing). The view performs only total primitive
// int/boolean coercion and never throws independently of its operand.
func BooleanStackViewOperand(value JavaValue) (JavaValue, bool) {
	v, ok := value.(*booleanStackView)
	if !ok || v == nil || isNilJavaValue(v.operand) {
		return nil, false
	}
	return v.operand, true
}
