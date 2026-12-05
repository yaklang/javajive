package values

import "github.com/yaklang/javajive/classparser/decompiler/core/values/types"

// IntegralNarrowingCast returns the source conversion required by a narrow
// primitive target. Only assignment contexts admit representable constants.
func IntegralNarrowingCast(target types.JavaType, rhs JavaValue, assignment bool) string {
	to, ok := primerRawType(target)
	if !ok || (to.Name != types.JavaByte && to.Name != types.JavaShort && to.Name != types.JavaChar) {
		return ""
	}
	rhs = valueUnwrapSlot(rhs)
	if rhs == nil {
		return ""
	}
	source := rhs.Type()
	if ref, ok := rhs.(*JavaRef); ok && ref.WebDeclType != nil {
		source = ref.WebDeclType
	}
	from, ok := primerRawType(source)
	if !ok {
		return ""
	}
	name := from.Name
	if _, literal := rhs.(*JavaLiteral); literal && (name == types.JavaByte || name == types.JavaShort) {
		// Java has no byte or short literal syntax.
		name = types.JavaInteger
	}
	switch name {
	case types.JavaLong, types.JavaFloat, types.JavaDouble:
		return to.Name
	case types.JavaByte, types.JavaShort, types.JavaChar, types.JavaInteger:
		if name == to.Name || name == types.JavaByte && to.Name == types.JavaShort {
			return ""
		}
	default:
		return ""
	}
	if assignment {
		remaining := 512
		if n, ok := integralConstant(rhs, &remaining); ok {
			switch to.Name {
			case types.JavaByte:
				if n == int32(int8(n)) {
					return ""
				}
			case types.JavaShort:
				if n == int32(int16(n)) {
					return ""
				}
			case types.JavaChar:
				if n == int32(uint16(n)) {
					return ""
				}
			}
		}
	}
	return to.Name
}

func integralConstant(value JavaValue, remaining *int) (int32, bool) {
	*remaining--
	if *remaining < 0 {
		return 0, false
	}
	switch v := valueUnwrapSlot(value).(type) {
	case *JavaLiteral:
		p, ok := primerRawType(v.Type())
		if !ok {
			return 0, false
		}
		switch p.Name {
		case types.JavaChar:
			unit, known := javaLiteralCharUnit(v)
			return int32(unit), known
		case types.JavaByte, types.JavaShort, types.JavaInteger:
			switch n := v.Data.(type) {
			case int:
				return int32(n), int(int32(n)) == n
			case int8:
				return int32(n), true
			case int16:
				return int32(n), true
			case int32:
				return n, true
			case int64:
				return int32(n), int64(int32(n)) == n
			}
		}
	case *CustomValue:
		operand, target, _, ok := v.SourcePrimitiveConversion()
		if ok {
			return convertedIntegralConstant(operand, target, remaining)
		}
	case *CastExpression:
		if p, ok := primerRawType(v.TargetType); ok {
			return convertedIntegralConstant(v.Value, p.Name, remaining)
		}
	case *TernaryExpression:
		condition, ok := constantCondition(v.Condition, remaining)
		if !ok {
			break
		}
		left, leftOK := integralConstant(v.TrueValue, remaining)
		right, rightOK := integralConstant(v.FalseValue, remaining)
		if condition {
			return left, leftOK && rightOK
		}
		return right, leftOK && rightOK
	case *JavaExpression:
		if len(v.Values) == 0 || len(v.Values) > 2 {
			break
		}
		x, ok := integralConstant(v.Values[0], remaining)
		if !ok {
			break
		}
		if len(v.Values) == 1 {
			switch v.Op {
			case SUB:
				return -x, true
			case "~":
				return ^x, true
			}
			break
		}
		y, ok := integralConstant(v.Values[1], remaining)
		if !ok {
			break
		}
		switch v.Op {
		case ADD:
			return x + y, true
		case SUB:
			return x - y, true
		case MUL:
			return x * y, true
		case DIV:
			if y != 0 {
				return x / y, true
			}
		case REM:
			if y != 0 {
				return x % y, true
			}
		case SHL:
			return x << (uint32(y) & 31), true
		case SHR:
			return x >> (uint32(y) & 31), true
		case USHR:
			return int32(uint32(x) >> (uint32(y) & 31)), true
		case AND:
			return x & y, true
		case OR:
			return x | y, true
		case XOR:
			return x ^ y, true
		}
	}
	return 0, false
}

func convertedIntegralConstant(operand JavaValue, target string, remaining *int) (int32, bool) {
	n, known := integralConstant(operand, remaining)
	switch target {
	case types.JavaByte:
		return int32(int8(n)), known
	case types.JavaChar:
		return int32(uint16(n)), known
	case types.JavaShort:
		return int32(int16(n)), known
	case types.JavaInteger:
		return n, known
	}
	return 0, false
}

func constantCondition(value JavaValue, remaining *int) (bool, bool) {
	*remaining--
	if *remaining < 0 {
		return false, false
	}
	switch v := valueUnwrapSlot(value).(type) {
	case *JavaLiteral:
		if p, ok := primerRawType(v.Type()); ok && p.Name == types.JavaBoolean {
			switch b := v.Data.(type) {
			case bool:
				return b, true
			case int:
				return b == 1, b == 0 || b == 1
			}
		}
	case *JavaExpression:
		if v.Op == Not && len(v.Values) == 1 {
			b, ok := constantCondition(v.Values[0], remaining)
			return !b, ok
		}
		if len(v.Values) != 2 {
			break
		}
		x, xOK := integralConstant(v.Values[0], remaining)
		y, yOK := integralConstant(v.Values[1], remaining)
		if xOK && yOK {
			switch v.Op {
			case EQ:
				return x == y, true
			case NE:
				return x != y, true
			case LT:
				return x < y, true
			case LTE:
				return x <= y, true
			case GT:
				return x > y, true
			case GTE:
				return x >= y, true
			}
			break
		}
		a, aOK := constantCondition(v.Values[0], remaining)
		b, bOK := constantCondition(v.Values[1], remaining)
		if aOK && bOK {
			switch v.Op {
			case EQ:
				return a == b, true
			case XOR, NE:
				return a != b, true
			case LOGICAL_AND, AND:
				return a && b, true
			case LOGICAL_OR, OR:
				return a || b, true
			}
		}
	}
	return false, false
}
