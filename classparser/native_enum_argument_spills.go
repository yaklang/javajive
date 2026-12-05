package javaclassparser

import (
	"slices"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

// Array folding can materialize constructor operands as adjacent declarations.
// Inline the complete argument prefix only when the original stack values put
// each computation in the same order and the source locals have no other use.
func (c *ClassObjectDumper) projectNativeEnumArgumentSpills(ctx *class_context.ClassContext, method *MemberInfo, code *CodeAttribute, body []statements.Statement, constants map[string]nativeEnumConstantAllocation) []statements.Statement {
	if !nativeProofWork(c.Work, int64(len(body))+1) {
		return body
	}
	var ir *methodir.MethodIR
	var records map[uint16]ssabuild.InstructionValues
	for i := 1; i < len(body); i++ {
		store, ok := body[i].(*statements.AssignStatement)
		if !ok || store == nil || !store.HasOriginPC {
			continue
		}
		field, _ := values.UnpackSoltValue(store.LeftValue).(*values.JavaClassMember)
		if field == nil || strings.ReplaceAll(field.Name, ".", "/") != c.obj.GetClassName() {
			continue
		}
		plan, known := constants[field.Member]
		allocation, _ := values.UnpackSoltValue(store.JavaValue).(*values.NewExpression)
		if !known || store.OriginPC != plan.storePC || allocation == nil || !allocation.HasOriginPC || allocation.OriginPC != plan.newPC {
			continue
		}
		call := allocation.ConstructorCall
		if call == nil || !call.HasOriginPC || call.OriginPC != plan.invokePC || call.Descriptor != plan.descriptor || len(call.Arguments) < 3 {
			continue
		}
		args := slices.Clone(call.Arguments)
		var locals []*values.JavaRef
		first := i
		for first > 0 {
			def, _ := body[first-1].(*statements.AssignStatement)
			if def == nil || def.ArrayMember != nil || (!def.IsDeclare && !def.IsFirst) ||
				!def.HasOriginPC || def.OriginPC <= plan.newPC || def.OriginPC >= plan.invokePC || def.JavaValue == nil {
				break
			}
			local, _ := values.UnpackSoltValue(def.LeftValue).(*values.JavaRef)
			if local == nil || local.Id == nil || local.IsParam || local.IsThis || local.StackVar != nil || local.CustomValue != nil {
				break
			}
			declared, dk := values.SourceTypeErasure(local.Type(), ctx)
			actual, ak := values.SourceTypeErasure(def.JavaValue.Type(), ctx)
			if !dk || !ak || declared != actual {
				break
			}
			updated, ok := enumInlineSpill(args, local, def.JavaValue)
			if !ok {
				break
			}
			args = updated
			locals = append(locals, local)
			first--
		}
		if first == i {
			continue
		}
		if ir == nil {
			original, fn, ok := c.nativeOriginalMethodSnapshot(method, code)
			if !ok || !nativeProofWork(c.Work, int64(len(fn.Instructions))+1) ||
				c.Work != nil && c.Work.CheckAlloc(int64(len(fn.Instructions))*128) != nil {
				return body
			}
			ir = original
			records = make(map[uint16]ssabuild.InstructionValues, len(fn.Instructions))
			for _, record := range fn.Instructions {
				records[record.PC] = record
			}
		}
		if !enumArgumentSpillOrder(ir, records, plan, args, c.Work) ||
			!enumSpillLocalsArePrivate(body[:first], locals, 0, c.Work) ||
			!enumSpillLocalsArePrivate(body[i+1:], locals, 0, c.Work) {
			continue
		}
		call.Arguments = args
		body = slices.Delete(body, first, i)
		i = first
	}
	return body
}

func enumArgumentSpillOrder(ir *methodir.MethodIR, records map[uint16]ssabuild.InstructionValues, plan nativeEnumConstantAllocation, args []values.JavaValue, work *workbudget.Budget) bool {
	if !nativeProofWork(work, int64(len(ir.Edges)+len(ir.Handlers)+1)) {
		return false
	}
	for _, h := range ir.Handlers {
		if int(h.StartPC) <= plan.storePC && int(h.EndPC) > plan.newPC {
			return false
		}
	}
	for _, edge := range ir.Edges {
		from, to := int(edge.From), int(edge.To)
		inside := from >= plan.newPC && from < plan.storePC || to > plan.newPC && to <= plan.storePC
		if inside && (edge.Kind != core.EdgeFallthrough || from < plan.newPC || to > plan.storePC || from >= to) {
			return false
		}
	}
	invoke := records[uint16(plan.invokePC)]
	if len(invoke.Uses) != len(args)+1 {
		return false
	}
	starts := map[ssabuild.Origin]int{}
	previous := plan.newPC
	for j, arg := range args[2:] {
		effect, refs := values.InspectValue(arg)
		if effect&values.EffectOpaque != 0 || len(refs) != 0 {
			return false
		}
		origin := invoke.Uses[j+3]
		first, ok := enumArgumentSpillStart(origin, plan.newPC, records, starts, 0, work)
		if !ok || first <= previous {
			return false
		}
		end := int(origin.PC)
		switch expr := values.UnpackSoltValue(arg).(type) {
		case *values.JavaLiteral:
			if effect != 0 {
				return false
			}
		case *values.JavaClassValue:
			name, known := types.ClassFQNOf(expr.JavaType)
			decoded, ok := ir.InstrByID(methodir.InstrID(origin.PC))
			if !known || !ok || decoded.Const.Kind != methodir.ConstClass || decoded.Const.Class != strings.ReplaceAll(name, ".", "/") || !expr.HasOriginPC || expr.OriginPC != end {
				return false
			}
		case *values.JavaClassMember:
			if !expr.OriginalStaticFieldRead(end, expr.Name, expr.Member, expr.Description) {
				return false
			}
		case *values.FunctionCallExpression:
			if !enumCallSpillOperands(expr, records, plan.newPC, starts, work) {
				return false
			}
			decoded, ok := ir.InstrByID(methodir.InstrID(origin.PC))
			if !ok || !expr.HasOriginPC || expr.OriginPC != end || decoded.Member != expr.FunctionName ||
				decoded.Class != strings.ReplaceAll(expr.ClassName, ".", "/") || decoded.Desc != expr.Descriptor {
				return false
			}
		case *values.NewExpression:
			if !expr.IsArray() || !expr.HasOriginPC || expr.OriginPC != end {
				return false
			}
			if len(expr.Initializer) != 0 {
				if !expr.HasEvaluationEndPC || expr.EvaluationEndPC <= end {
					return false
				}
				end = expr.EvaluationEndPC
			}
		default:
			return false
		}
		if end >= plan.invokePC {
			return false
		}
		previous = end
	}
	return true
}

func enumArgumentSpillStart(origin ssabuild.Origin, allocationPC int, records map[uint16]ssabuild.InstructionValues, starts map[ssabuild.Origin]int, depth int, work *workbudget.Budget) (int, bool) {
	if start, known := starts[origin]; known {
		return start, true
	}
	pc := int(origin.PC)
	record, ok := records[origin.PC]
	if !ok || origin.Kind != ssabuild.OriginInstr || pc <= allocationPC || depth >= 32 || !nativeProofWork(work, 1) {
		return 0, false
	}
	first := pc
	for _, input := range record.Uses {
		if int(input.PC) >= pc {
			return 0, false
		}
		start, ok := enumArgumentSpillStart(input, allocationPC, records, starts, depth+1, work)
		if !ok {
			return 0, false
		}
		first = min(first, start)
	}
	starts[origin] = first
	return first, true
}

func enumSpillLocalsArePrivate(body []statements.Statement, locals []*values.JavaRef, depth int, work *workbudget.Budget) bool {
	if depth >= 32 || !nativeProofWork(work, int64(len(body))+1) {
		return false
	}
	for _, st := range body {
		operands, children, known := nativeSourceNameChildren(st)
		if !known {
			return false
		}
		for _, operand := range operands {
			effects, refs := values.InspectValue(operand)
			if effects&values.EffectOpaque != 0 {
				return false
			}
			for ref := range refs {
				for _, local := range locals {
					if values.SameLocal(ref, local) || ref.Id == local.Id {
						return false
					}
				}
			}
		}
		for _, child := range children {
			if !enumSpillLocalsArePrivate(child, locals, depth+1, work) {
				return false
			}
		}
	}
	return true
}

// Clone each affected invocation before publishing the replacement. The final
// origin check rejects unconsumed local reads anywhere in the constructor.
func enumInlineSpill(args []values.JavaValue, local *values.JavaRef, initializer values.JavaValue) ([]values.JavaValue, bool) {
	out := slices.Clone(args)
	uses := 0
	for i, arg := range args[2:] {
		if ref, _ := values.UnpackSoltValue(arg).(*values.JavaRef); values.SameLocal(ref, local) {
			uses++
			out[i+2] = initializer
			continue
		}
		call, ok := values.UnpackSoltValue(arg).(*values.FunctionCallExpression)
		array, allocated := values.UnpackSoltValue(initializer).(*values.NewExpression)
		if !ok || !allocated || !array.IsArray() || !call.IsStatic {
			continue
		}
		var copy *values.FunctionCallExpression
		for j, operand := range call.Arguments {
			ref, _ := values.UnpackSoltValue(operand).(*values.JavaRef)
			if !values.SameLocal(ref, local) {
				continue
			}
			if copy == nil {
				copy = call.Clone()
			}
			copy.Arguments[j] = initializer
			uses++
		}
		if copy != nil {
			out[i+2] = copy
		}
	}
	return out, uses == 1
}

// Match each folded array to its actual invoke operand. Its evaluation ends
// at the last array store, before the next argument can start evaluating.
func enumCallSpillOperands(call *values.FunctionCallExpression, records map[uint16]ssabuild.InstructionValues, newPC int, starts map[ssabuild.Origin]int, work *workbudget.Budget) bool {
	invoke := records[uint16(call.OriginPC)]
	offset := 0
	if !call.IsStatic {
		offset = 1
	}
	if len(invoke.Uses) != len(call.Arguments)+offset {
		return false
	}
	prev := newPC
	for i, arg := range call.Arguments {
		origin := invoke.Uses[i+offset]
		first, ok := enumArgumentSpillStart(origin, newPC, records, starts, 0, work)
		if !ok || first <= prev {
			return false
		}
		prev = int(origin.PC)
		if array, ok := values.UnpackSoltValue(arg).(*values.NewExpression); ok && array.IsArray() {
			if !array.HasOriginPC || array.OriginPC != prev {
				return false
			}
			if len(array.Initializer) > 0 {
				if !array.HasEvaluationEndPC || array.EvaluationEndPC <= prev {
					return false
				}
				prev = array.EvaluationEndPC
			}
		}
	}
	return prev < call.OriginPC
}
