package values

import "github.com/yaklang/javajive/classparser/decompiler/core/values/types"

// Effects describes observable operations, not a claim that an expression can
// be moved. Unknown expressions are opaque and conservatively non-movable.
// New bits are appended so existing iota values stay stable.
type Effects uint16

const (
	EffectReadMemory Effects = 1 << iota
	EffectWriteMemory
	EffectCall
	EffectAllocate
	EffectThrow
	EffectSynchronize
	EffectOpaque
	EffectClassInit
	EffectVolatile
)

// EffectMonitor is the monitor acquire/release bit. EffectSynchronize is the
// historical name; both refer to the same bit.
const EffectMonitor = EffectSynchronize

// BarrierEffects cannot be judged pure, copied, or deleted.
const BarrierEffects = EffectOpaque | EffectClassInit | EffectVolatile | EffectMonitor | EffectThrow | EffectCall | EffectWriteMemory | EffectAllocate

// Children exposes value dependencies without following a JavaRef back into its
// defining value (which would confuse a use with a definition or create cycles).
func Children(value JavaValue) ([]JavaValue, bool) {
	if isNilJavaValue(value) {
		return nil, true
	}
	switch v := value.(type) {
	case *SlotValue:
		if v == nil {
			return nil, true
		}
		return []JavaValue{v.GetValue()}, true
	case *JavaRef:
		if v == nil {
			return nil, true
		}
		if v.CustomValue != nil {
			return []JavaValue{v.CustomValue}, true
		}
		if v.StackVar != nil {
			return []JavaValue{v.StackVar}, true
		}
		return nil, true
	case *JavaLiteral, *JavaClassValue, *JavaClassMember, *types.JavaClass, javaNull:
		return nil, true
	case *booleanStackView:
		if v == nil || isNilJavaValue(v.operand) {
			return nil, false
		}
		return []JavaValue{v.operand}, true
	case *JavaExpression:
		return v.Values, true
	case *JavaArrayMember:
		return []JavaValue{v.Object, v.Index}, true
	case *ArrayLengthExpression:
		return []JavaValue{v.Array}, true
	case *RefMember:
		return []JavaValue{v.Object}, true
	case *TernaryExpression:
		return []JavaValue{v.Condition, v.TrueValue, v.FalseValue}, true
	case *FunctionCallExpression:
		return append([]JavaValue{v.Object}, v.Arguments...), true
	case *NewExpression:
		out := append([]JavaValue{}, v.Length...)
		out = append(out, v.Initializer...)
		if v.ConstructorCall != nil {
			out = append(out, v.ConstructorCall.Arguments...)
		}
		return out, v.ArgumentsGetter == nil || v.ConstructorCall != nil
	case *LambdaIntersection:
		return []JavaValue{v.Value}, true
	case *CastExpression:
		return []JavaValue{v.Value}, true
	case *AssignmentExpression:
		return []JavaValue{v.Target, v.Value}, true
	case *JavaCompare:
		return []JavaValue{v.JavaValue1, v.JavaValue2}, true
	case *JavaArray:
		return []JavaValue{v.Length}, true
	case *EffectTag:
		if v == nil || v.Inner == nil {
			return nil, true
		}
		return []JavaValue{v.Inner}, true
	case *CustomValue:
		if operand, _, _, known := v.OriginalInstanceOfSource(); known {
			return []JavaValue{operand}, true
		}
		if operand, _, _, known := v.SourcePrimitiveConversion(); known {
			return []JavaValue{operand}, true
		}
		if _, known := v.SourceCaughtExceptionEntry(); known {
			return nil, true
		}
		if v.CapturesKnown && (v.Flag == "lambda" || v.Flag == "primitive_cast" || v.Flag == "concat" || v.Flag == "instanceof") {
			return v.Captures, true
		}
		return nil, false
	default:
		return nil, false
	}
}

// VisitChildren invokes fn on every direct dependency of value without
// allocating a slice. It reports whether the value node's dependencies are
// completely known (matching Children).
func VisitChildren(value JavaValue, fn func(JavaValue)) bool {
	if isNilJavaValue(value) {
		return true
	}
	switch v := value.(type) {
	case *SlotValue:
		if v != nil {
			fn(v.GetValue())
		}
		return true
	case *JavaRef:
		if v == nil {
			return true
		}
		if v.CustomValue != nil {
			fn(v.CustomValue)
		} else if v.StackVar != nil {
			fn(v.StackVar)
		}
		return true
	case *JavaLiteral, *JavaClassValue, *JavaClassMember, *types.JavaClass, javaNull:
		return true
	case *booleanStackView:
		if v == nil || isNilJavaValue(v.operand) {
			return false
		}
		fn(v.operand)
		return true
	case *JavaExpression:
		for _, ch := range v.Values {
			fn(ch)
		}
		return true
	case *JavaArrayMember:
		fn(v.Object)
		fn(v.Index)
		return true
	case *ArrayLengthExpression:
		fn(v.Array)
		return true
	case *RefMember:
		fn(v.Object)
		return true
	case *TernaryExpression:
		fn(v.Condition)
		fn(v.TrueValue)
		fn(v.FalseValue)
		return true
	case *FunctionCallExpression:
		fn(v.Object)
		for _, arg := range v.Arguments {
			fn(arg)
		}
		return true
	case *NewExpression:
		for _, ch := range v.Length {
			fn(ch)
		}
		for _, ch := range v.Initializer {
			fn(ch)
		}
		if v.ConstructorCall != nil {
			for _, ch := range v.ConstructorCall.Arguments {
				fn(ch)
			}
		}
		return v.ArgumentsGetter == nil || v.ConstructorCall != nil
	case *LambdaIntersection:
		fn(v.Value)
		return true
	case *CastExpression:
		fn(v.Value)
		return true
	case *AssignmentExpression:
		fn(v.Target)
		fn(v.Value)
		return true
	case *JavaCompare:
		fn(v.JavaValue1)
		fn(v.JavaValue2)
		return true
	case *JavaArray:
		fn(v.Length)
		return true
	case *EffectTag:
		if v != nil && v.Inner != nil {
			fn(v.Inner)
		}
		return true
	case *CustomValue:
		if operand, _, _, known := v.OriginalInstanceOfSource(); known {
			fn(operand)
			return true
		}
		if operand, _, _, known := v.SourcePrimitiveConversion(); known {
			fn(operand)
			return true
		}
		if _, known := v.SourceCaughtExceptionEntry(); known {
			return true
		}
		if v.CapturesKnown && (v.Flag == "lambda" || v.Flag == "primitive_cast" || v.Flag == "concat" || v.Flag == "instanceof") {
			for _, ch := range v.Captures {
				fn(ch)
			}
			return true
		}
		return false
	default:
		return false
	}
}

// isNilJavaValue handles typed nil pointers before a visitor dereferences them.
// JavaValue is an interface, so a nil *JavaArrayMember (for example) is not equal
// to a nil interface even though it represents no expression node.
func isNilJavaValue(value JavaValue) bool {
	if value == nil {
		return true
	}
	switch v := value.(type) {
	case *booleanStackView:
		return v == nil
	case *JavaRef:
		return v == nil
	case *JavaArray:
		return v == nil
	case *JavaLiteral:
		return v == nil
	case *JavaClassValue:
		return v == nil
	case *JavaClassMember:
		return v == nil
	case *JavaExpression:
		return v == nil
	case *NewExpression:
		return v == nil
	case *FunctionCallExpression:
		return v == nil
	case *RefMember:
		return v == nil
	case *JavaCompare:
		return v == nil
	case *types.JavaClass:
		return v == nil
	case *TernaryExpression:
		return v == nil
	case *JavaArrayMember:
		return v == nil
	case *ArrayLengthExpression:
		return v == nil
	case *SlotValue:
		return v == nil
	case *CustomValue:
		return v == nil
	case *CastExpression:
		return v == nil
	case *AssignmentExpression:
		return v == nil
	case *EffectTag:
		return v == nil
	case *LambdaIntersection:
		return v == nil
	default:
		return false
	}
}

func nodeEffects(value JavaValue) Effects {
	switch v := value.(type) {
	case *JavaExpression:
		switch v.Op {
		case INC, DEC, "++", "--", "=", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>=", ">>>=":
			return EffectWriteMemory
		case "/", "%":
			return EffectThrow
		}
	case *JavaArrayMember, *ArrayLengthExpression:
		return EffectReadMemory | EffectThrow
	case *RefMember:
		return EffectReadMemory | EffectThrow
	case *JavaClassMember:
		// Static field access is getstatic/putstatic: it may run <clinit>
		// and cannot be moved across class-init boundaries.
		return EffectReadMemory | EffectThrow | EffectClassInit
	case *JavaClassValue:
		// A decoded ldc Class resolves at its original PC and may throw a
		// linkage error. It does not initialize the referenced class.
		// Symbolic invocation owners carry no evaluation PC.
		if v != nil && v.HasOriginPC {
			return EffectThrow
		}
	case *FunctionCallExpression:
		eff := EffectCall | EffectReadMemory | EffectWriteMemory | EffectThrow
		if v != nil && (v.FunctionName == "<clinit>" || v.FunctionName == "<init>") {
			eff |= EffectClassInit
		}
		return eff
	case *NewExpression:
		return EffectAllocate | EffectThrow | EffectClassInit
	case *CastExpression:
		return EffectThrow
	case *AssignmentExpression:
		return EffectWriteMemory
	case *EffectTag:
		if v != nil {
			return v.Extra
		}
	case *CustomValue:
		var eff Effects
		if _, _, _, known := v.OriginalInstanceOfSource(); known {
			// Resolution may fail; a type test never licenses moving its
			// original evaluation across handlers or other effects.
			eff |= EffectThrow
		}
		if _, known := v.SourceCaughtExceptionEntry(); known {
			// Dependency completeness does not license moving an implicit
			// handler-entry word outside its original catch binding.
			eff |= EffectOpaque
		}
		if v.CapturesKnown && v.Flag == "concat" {
			eff |= EffectCall | EffectThrow
		}
		if v.CapturesKnown && v.Flag == "lambda" {
			eff |= EffectAllocate | EffectThrow
		}
		return eff
	}
	return 0
}

// valueSeenSet deduplicates visited JavaValue nodes with a small stack buffer
// before spilling to a heap map on larger expression graphs.
type valueSeenSet struct {
	small [8]JavaValue
	n     int
	large map[JavaValue]struct{}
}

func (s *valueSeenSet) add(v JavaValue) bool {
	if s.large != nil {
		if _, ok := s.large[v]; ok {
			return false
		}
		s.large[v] = struct{}{}
		return true
	}
	for i := 0; i < s.n; i++ {
		if s.small[i] == v {
			return false
		}
	}
	if s.n < len(s.small) {
		s.small[s.n] = v
		s.n++
		return true
	}
	s.large = make(map[JavaValue]struct{}, len(s.small)*2)
	for i := 0; i < s.n; i++ {
		s.large[s.small[i]] = struct{}{}
	}
	s.large[v] = struct{}{}
	return true
}

func inspectEffectsOnly(value JavaValue) Effects {
	var effect Effects
	var seen valueSeenSet
	var visit func(JavaValue)
	visit = func(v JavaValue) {
		if isNilJavaValue(v) || !seen.add(v) {
			return
		}
		effect |= nodeEffects(v)
		if !VisitChildren(v, visit) {
			effect |= EffectOpaque
		}
	}
	visit(value)
	return effect
}

// InspectValue walks all explicit dependencies once. RefUses are keyed by stable
// JavaRef identity, not local names or printed types.
func InspectValue(value JavaValue) (effect Effects, refs map[*JavaRef]bool) {
	refs = map[*JavaRef]bool{}
	var seen valueSeenSet
	var visit func(JavaValue)
	visit = func(v JavaValue) {
		if isNilJavaValue(v) || !seen.add(v) {
			return
		}
		if ref, ok := v.(*JavaRef); ok {
			if ref != nil {
				refs[ref] = true
			}
		} else {
			effect |= nodeEffects(v)
		}
		if !VisitChildren(v, visit) {
			effect |= EffectOpaque
		}
	}
	visit(value)
	return
}

// MayFold reports whether value may participate in an enabled fold. Opaque
// CustomValue, class-init, volatile, monitor, and unproven throws are barriers.
// Text similarity is never treated as purity.
func MayFold(value JavaValue) bool {
	if value == nil {
		return true
	}
	return mayFoldEffects(inspectEffectsOnly(value))
}

func mayFoldEffects(effect Effects) bool {
	if effect&EffectOpaque != 0 {
		return false
	}
	if effect&(EffectThrow|EffectMonitor|EffectVolatile|EffectClassInit) != 0 {
		return false
	}
	if effect&(EffectCall|EffectWriteMemory|EffectAllocate) != 0 {
		return false
	}
	return true
}

// IsPure reports whether InspectValue found no observable effects. Unknown and
// opaque values are never pure.
func IsPure(value JavaValue) bool {
	if value == nil {
		return true
	}
	return inspectEffectsOnly(value) == 0
}

// EffectSummary names the conservative effect classes of value.
func EffectSummary(value JavaValue) string {
	return summarizeEffects(inspectEffectsOnly(value))
}

func summarizeEffects(effect Effects) string {
	if effect&EffectOpaque != 0 {
		return "unknown"
	}
	if effect == 0 {
		return "pure"
	}
	var parts []string
	if effect&EffectReadMemory != 0 {
		parts = append(parts, "read")
	}
	if effect&EffectWriteMemory != 0 {
		parts = append(parts, "write")
	}
	if effect&EffectCall != 0 {
		parts = append(parts, "call")
	}
	if effect&EffectAllocate != 0 {
		parts = append(parts, "allocate")
	}
	if effect&EffectThrow != 0 {
		parts = append(parts, "throw")
	}
	if effect&EffectClassInit != 0 {
		parts = append(parts, "init")
	}
	if effect&EffectMonitor != 0 {
		parts = append(parts, "monitor")
	}
	if effect&EffectVolatile != 0 {
		parts = append(parts, "volatile")
	}
	if len(parts) == 0 {
		return "unknown"
	}
	out := parts[0]
	for i := 1; i < len(parts); i++ {
		out += "+" + parts[i]
	}
	return out
}
