package core

import (
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
)

// InlineEnumLambdaArgumentTemps restores a compiler-spilled enum argument in
// the value tree before constants are lifted out of <clinit>. Printed local
// names and lambda bodies are not dependency evidence. Require one direct use,
// adjacent statements, no captures, and the original allocation/lambda/invoke
// order in one handler domain. Moving across an effectful earlier argument or
// an opaque use is unsupported, so the original statements remain visible.
func isNumericInnerSubclassOf(className, owner string) bool {
	if !strings.HasPrefix(className, owner+"$") {
		return false
	}
	suffix := className[len(owner)+1:]
	if suffix == "" {
		return false
	}
	for i := 0; i < len(suffix); i++ {
		if suffix[i] < '0' || suffix[i] > '9' {
			return false
		}
	}
	return true
}

func (d *Decompiler) InlineEnumLambdaArgumentTemps(root *[]statements.Statement, constants map[string]int) int {
	if d == nil || root == nil || d.FunctionContext == nil || d.FunctionContext.FunctionName != "<clinit>" ||
		len(constants) == 0 || len(*root) > 512 {
		return 0
	}
	owner := strings.ReplaceAll(d.FunctionContext.ClassName, "/", ".")
	changed := 0
	for i := len(*root) - 2; i >= 0; i-- {
		producer, ok := (*root)[i].(*statements.AssignStatement)
		if !ok || producer.ArrayMember != nil || !producer.HasOriginPC {
			continue
		}
		temp, ok := values.UnpackSoltValue(producer.LeftValue).(*values.JavaRef)
		if !ok || temp == nil || temp.IsThis {
			continue
		}
		rhs := values.UnpackSoltValue(producer.JavaValue)
		array, _ := rhs.(*values.NewExpression)
		first := i
		if alias, copied := rhs.(*values.JavaRef); copied && d.RetainUnprovedSource && i > 0 {
			def, ok := (*root)[i-1].(*statements.AssignStatement)
			if ok && def.ArrayMember == nil && def.HasOriginPC && def.OriginPC <= producer.OriginPC {
				lhs, _ := values.UnpackSoltValue(def.LeftValue).(*values.JavaRef)
				if values.SameLocal(alias, lhs) && !values.SameLocal(alias, temp) &&
					slices.Equal(d.handlersAtPC(def.OriginPC), d.handlersAtPC(producer.OriginPC)) &&
					!statementTreeReferencesLocal(*root, alias, def, producer) {
					if n, known := countLocalUses(def.JavaValue, alias, map[values.JavaValue]bool{}); known && n == 0 {
						array, _ = values.UnpackSoltValue(def.JavaValue).(*values.NewExpression)
						first = i - 1
					}
				}
			}
		}
		lambda, _ := rhs.(*values.CustomValue)
		var origin int
		switch {
		case d.RetainUnprovedSource && array != nil && array.IsArray() && array.HasOriginPC && len(array.Initializer) > 0:
			origin = array.OriginPC
		case lambda != nil && lambda.Flag == "lambda" && lambda.CapturesKnown && lambda.NoOuterCapture && len(lambda.Captures) == 0 && lambda.HasOriginPC:
			origin = lambda.OriginPC
		default:
			continue
		}
		consumer, ok := (*root)[i+1].(*statements.AssignStatement)
		if !ok || consumer.ArrayMember != nil || !consumer.HasOriginPC {
			continue
		}
		field, ok := values.UnpackSoltValue(consumer.LeftValue).(*values.JavaClassMember)
		if !ok || field == nil || strings.ReplaceAll(field.Name, "/", ".") != owner {
			continue
		}
		ordinal, constant := constants[field.Member]
		allocation, ok := values.UnpackSoltValue(consumer.JavaValue).(*values.NewExpression)
		if !constant || !ok || allocation == nil || allocation.IsArray() || !allocation.HasOriginPC ||
			allocation.ConstructorCall == nil || allocation.Type() == nil {
			continue
		}
		call := allocation.ConstructorCall
		callClass := strings.ReplaceAll(call.ClassName, "/", ".")
		sameOrAnonEnumSub := callClass == owner || (d.RetainUnprovedSource && isNumericInnerSubclassOf(callClass, owner))
		if values.UnpackSoltValue(call.Object) != allocation || !sameOrAnonEnumSub || call.FunctionName != "<init>" ||
			len(call.Arguments) < 3 || !enumSyntheticName(call.Arguments[0], field.Member) {
			continue
		}
		index, ok := values.UnpackSoltValue(call.Arguments[1]).(*values.JavaLiteral)
		if !ok || index.Data != ordinal || !(allocation.OriginPC < call.OriginPC && (array != nil || allocation.OriginPC < origin) &&
			origin <= producer.OriginPC && producer.OriginPC < call.OriginPC && call.OriginPC <= consumer.OriginPC) {
			continue
		}
		handlers := d.handlersAtPC(origin)
		if !slices.Equal(handlers, d.handlersAtPC(allocation.OriginPC)) ||
			!slices.Equal(handlers, d.handlersAtPC(call.OriginPC)) ||
			!slices.Equal(handlers, d.handlersAtPC(consumer.OriginPC)) ||
			statementTreeReferencesLocal(*root, temp, producer, consumer) {
			continue
		}
		if array != nil {
			if array.HasEvaluationEndPC && !slices.Equal(handlers, d.handlersAtPC(array.EvaluationEndPC)) ||
				!slices.Equal(handlers, d.handlersAtPC(producer.OriginPC)) || !inlineEnumArrayArgument(call, array, temp, owner, constants, ordinal, (*root)[:first]) {
				continue
			}
			*root = slices.Delete(*root, first, i+1)
			i = first
			changed++
			continue
		}
		position, valid := -1, true
		for j, arg := range call.Arguments {
			if ref, ok := values.UnpackSoltValue(arg).(*values.JavaRef); ok && values.SameLocal(ref, temp) {
				if position != -1 || j < 2 {
					valid = false
				}
				position = j
				continue
			}
			effects, refs := values.InspectValue(arg)
			if effects&values.EffectOpaque != 0 {
				valid = false
			}
			for ref := range refs {
				if values.SameLocal(ref, temp) {
					valid = false
				}
			}
		}
		if !valid || position < 2 {
			continue
		}
		for _, prefix := range call.Arguments[:position] {
			if d.RetainUnprovedSource {
				if _, isStaticField := values.UnpackSoltValue(prefix).(*values.JavaClassMember); isStaticField {
					continue
				}
			}
			if effects, _ := values.InspectValue(prefix); effects != 0 {
				valid = false
			}
		}
		if !valid {
			continue
		}
		call.Arguments[position] = producer.JavaValue
		copy((*root)[i:], (*root)[i+1:])
		(*root)[len(*root)-1] = nil
		*root = (*root)[:len(*root)-1]
		changed++
	}
	return changed
}

func inlineEnumArrayArgument(call *values.FunctionCallExpression, array *values.NewExpression, temp *values.JavaRef, owner string, constants map[string]int, ordinal int, preceding []statements.Statement) bool {
	initialized := make(map[string]bool)
	for _, st := range preceding {
		a, ok := st.(*statements.AssignStatement)
		if !ok || a.ArrayMember != nil || !a.HasOriginPC || a.OriginPC >= array.OriginPC {
			continue
		}
		field, ok := values.UnpackSoltValue(a.LeftValue).(*values.JavaClassMember)
		if ok && strings.ReplaceAll(field.Name, "/", ".") == owner {
			initialized[field.Member] = true
		}
	}
	pure := func(v values.JavaValue) bool {
		a := values.InspectAccess(v)
		return a.Effects == 0 && len(a.Writes) == 0
	}
	safePrefix := func(v values.JavaValue) bool {
		if field, ok := values.UnpackSoltValue(v).(*values.JavaClassMember); ok {
			return strings.ReplaceAll(field.Name, "/", ".") == owner && initialized[field.Member]
		}
		return pure(v)
	}
	if n, known := countLocalUses(array, temp, map[values.JavaValue]bool{}); !known || n != 0 {
		return false
	}
	for _, length := range array.Length {
		if !pure(length) {
			return false
		}
	}
	for _, v := range array.Initializer {
		if field, ok := values.UnpackSoltValue(v).(*values.JavaClassMember); ok {
			i, exists := constants[field.Member]
			if !exists || i >= ordinal || !initialized[field.Member] || strings.ReplaceAll(field.Name, "/", ".") != owner {
				return false
			}
		} else if !pure(v) {
			return false
		}
	}
	var target *values.JavaValue
	for i := 2; i < len(call.Arguments); i++ {
		arg := &call.Arguments[i]
		n, known := countLocalUses(*arg, temp, map[values.JavaValue]bool{})
		if !known || n > 1 {
			return false
		}
		if n == 0 {
			if target == nil && !safePrefix(*arg) {
				return false
			}
			continue
		}
		if target != nil {
			return false
		}
		if r, _ := values.UnpackSoltValue(*arg).(*values.JavaRef); values.SameLocal(r, temp) {
			target = arg
			continue
		}
		helper, ok := values.UnpackSoltValue(*arg).(*values.FunctionCallExpression)
		if !ok || !helper.IsStatic || helper.Kind != values.InvokeStatic {
			return false
		}
		if _, qualifier := values.UnpackSoltValue(helper.Object).(*values.JavaClassValue); !qualifier {
			return false
		}
		for j, v := range helper.Arguments {
			if r, _ := values.UnpackSoltValue(v).(*values.JavaRef); values.SameLocal(r, temp) {
				target = &helper.Arguments[j]
				break
			}
			if !safePrefix(v) {
				return false
			}
		}
		if target == nil {
			return false
		}
	}
	if target == nil {
		return false
	}
	*target = array
	return true
}

func enumSyntheticName(value values.JavaValue, name string) bool {
	literal, ok := values.UnpackSoltValue(value).(*values.JavaLiteral)
	if !ok {
		return false
	}
	if literal.Units != nil {
		return string(utf16.Decode(literal.Units)) == name
	}
	switch data := literal.Data.(type) {
	case string:
		return data == name
	case []uint16:
		return string(utf16.Decode(data)) == name
	}
	return false
}
