package rewriter

import (
	"reflect"

	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// Reaching-definition webs need not overlap when a nonthrowing flag STORE is
// the last protected instruction. Its normal guard reads the new definition;
// the handler guard reads the earlier definition. For a source finally these
// two definitions must name the same original physical boolean location.
// Rebind only a private source view, after reopening both STORE witnesses and
// excluding other uses. No initializer, effect, handler, or canonical AST moves.
func finallyFlagSourceView(tr *statements.TryCatchStatement) (*statements.TryCatchStatement, bool) {
	if tr == nil || len(tr.Exception) == 0 || len(tr.Handlers) != len(tr.Exception) || len(tr.CatchBodies) != len(tr.Exception) || len(tr.TryBody) > 128 {
		return nil, false
	}
	last := len(tr.Handlers) - 1
	h := tr.Handlers[last]
	if !h.CatchAll || len(h.ProtectedRanges) == 0 || len(h.ProtectedRanges) > 32 {
		return nil, false
	}
	handler := finallyWithoutEnd(tr.CatchBodies[last])
	if len(handler) != 2 {
		return nil, false
	}
	exceptional, guarded := handler[0].(*statements.IfStatement)
	if !guarded || exceptional == nil || len(exceptional.ElseBody) != 0 {
		return nil, false
	}
	outer, exceptionalNot, local := finallyFlagCondition(exceptional.Condition, 0)
	boolean := func(ref *values.JavaRef) bool {
		if ref == nil || ref.Id == nil || ref.VarUid == "" || ref.IsThis || ref.IsParam || !finallyPureLocal(ref) || ref.Type() == nil {
			return false
		}
		kind, known := ref.Type().RawType().(*types.JavaPrimer)
		return known && kind != nil && kind.Name == types.JavaBoolean
	}
	if !local || !boolean(outer) || !outer.SameOriginalLocalDeclaration(outer) {
		return nil, false
	}
	initialPC, slot, original := outer.OriginalLocalDeclaration(outer.Val)
	if !original {
		return nil, false
	}
	for _, row := range h.ProtectedRanges {
		if row[0] < 0 || row[0] >= row[1] || row[1] > 65535 || initialPC >= row[0] {
			return nil, false
		}
	}
	body := finallyWithoutEnd(tr.TryBody)
	end := len(body)
	if end > 0 {
		if _, returning := body[end-1].(*statements.ReturnStatement); returning {
			end--
		}
	}
	if end < 2 {
		return nil, false
	}
	store, assigned := body[end-2].(*statements.AssignStatement)
	normal, guarded := body[end-1].(*statements.IfStatement)
	if !assigned || !guarded || store == nil || normal == nil || !store.IsFirst || store.IsDeclare || store.ArrayMember != nil || len(normal.ElseBody) != 0 {
		return nil, false
	}
	inner, local := plainTryValue(store.LeftValue).(*values.JavaRef)
	normalRef, normalNot, normalKnown := finallyFlagCondition(normal.Condition, 0)
	pc, storedSlot, witnessed := store.OriginalLocalStore()
	if !local || !boolean(inner) || sameTryLocal(inner, outer) || !normalKnown || normalNot != exceptionalNot || !sameTryLocal(normalRef, inner) || !witnessed || storedSlot != slot || pc <= initialPC || !finallyContains(h.ProtectedRanges, pc) {
		return nil, false
	}
	definitionPC, definitionSlot, known := inner.OriginalLocalDeclaration(store.JavaValue)
	if !known || definitionPC != pc || definitionSlot != slot || !sameFinallyStableValue(store.JavaValue, store.JavaValue, nil, 0) {
		return nil, false
	}
	// The new source binder is mutable, but no prior lambda/callback or sibling
	// source expression may have captured either split declaration.
	bindings := map[*utils.VariableId]int{outer.Id: 1, inner.Id: 2}
	if !finallyCleanupBindingsScoped(body[:end-2], nil, bindings) || !finallyCleanupBindingsScoped(normal.IfBody, nil, bindings) || !finallyCleanupBindingsScoped(exceptional.IfBody, nil, bindings) || !finallyCleanupBindingsScoped(body[end:], nil, bindings) {
		return nil, false
	}
	clone, assignment, guard := *tr, *store, *normal
	assignment.LeftValue, assignment.IsFirst, assignment.Final = outer, false, false
	condition := values.JavaValue(outer)
	if normalNot {
		condition = &values.JavaExpression{Op: values.Not, Values: []values.JavaValue{outer}, Typ: types.NewJavaPrimer(types.JavaBoolean)}
	}
	guard.Condition = condition
	clone.TryBody = append([]statements.Statement(nil), tr.TryBody...)
	clone.TryBody[end-2], clone.TryBody[end-1] = &assignment, &guard
	// IFEQ/IFNE can retain a typed ==0/!=0 expression on just one path.
	// Normalize both pure reads in this view; no rendered text is compared.
	handlerGuard := *exceptional
	handlerGuard.Condition = condition
	clone.CatchBodies = append([][]statements.Statement(nil), tr.CatchBodies...)
	clone.CatchBodies[last] = append([]statements.Statement(nil), tr.CatchBodies[last]...)
	clone.CatchBodies[last][0] = &handlerGuard
	return &clone, true
}

func finallyFlagCondition(condition values.JavaValue, depth int) (*values.JavaRef, bool, bool) {
	if depth > 8 {
		return nil, false, false
	}
	condition = plainTryValue(condition)
	if ref, local := condition.(*values.JavaRef); local && ref != nil && ref.Type() != nil {
		kind, known := ref.Type().RawType().(*types.JavaPrimer)
		return ref, false, known && kind != nil && kind.Name == types.JavaBoolean && finallyPureLocal(ref)
	}
	expr, expression := condition.(*values.JavaExpression)
	if !expression || expr == nil || expr.Typ == nil {
		return nil, false, false
	}
	kind, known := expr.Typ.RawType().(*types.JavaPrimer)
	if !known || kind == nil || kind.Name != types.JavaBoolean {
		return nil, false, false
	}
	if expr.Op == values.Not && len(expr.Values) == 1 {
		ref, negative, known := finallyFlagCondition(expr.Values[0], depth+1)
		return ref, !negative, known
	}
	if (expr.Op != values.EQ && expr.Op != values.NEQ) || len(expr.Values) != 2 {
		return nil, false, false
	}
	for i, value := range expr.Values {
		literal, constant := plainTryValue(value).(*values.JavaLiteral)
		if !constant || literal == nil || literal.Type() == nil {
			continue
		}
		wordType, known := literal.Type().RawType().(*types.JavaPrimer)
		if !known || wordType == nil || wordType.Name != types.JavaBoolean && wordType.Name != types.JavaInteger {
			continue
		}
		one, zero := false, false
		switch word := literal.Data.(type) {
		case bool:
			one, zero = word, !word
		case int:
			one, zero = word == 1, word == 0
		case int32:
			one, zero = word == 1, word == 0
		}
		if !one && !zero {
			continue
		}
		ref, negative, known := finallyFlagCondition(expr.Values[1-i], depth+1)
		if expr.Op == values.EQ && zero || expr.Op == values.NEQ && one {
			negative = !negative
		}
		return ref, negative, known
	}
	return nil, false, false
}

func finallyRangeCovered(rows [][2]int, target [2]int) bool {
	if target[0] < 0 || target[0] >= target[1] || target[1] > 65535 {
		return false
	}
	for _, row := range rows {
		if target[0] >= row[0] && target[1] <= row[1] {
			return true
		}
	}
	return false
}

// finallySplitSlotSourceView generalizes finallyFlagSourceView to any pure
// JVM local initialized before a try block and written only in non-throwing
// tail positions of the protected try body before the duplicated normal
// finally cleanup. When SSA splits that single JVM slot into a pre-try web
// (live into catch/finally) and a try-body web (live into the normal finally
// copy), this rebinds the private source view back to the outer local after
// verifying exact physical slot witnesses, identical raw types, tail-only
// stores inside the protected range, and disjoint lexical uses.
func finallySplitSlotSourceView(tr *statements.TryCatchStatement) (*statements.TryCatchStatement, bool) {
	if tr == nil || len(tr.Exception) == 0 || len(tr.Exception) > 32 || len(tr.Handlers) != len(tr.Exception) || len(tr.CatchBodies) != len(tr.Exception) || len(tr.TryBody) == 0 || len(tr.TryBody) > 128 {
		return nil, false
	}
	last := len(tr.Handlers) - 1
	h := tr.Handlers[last]
	if !h.CatchAll || len(h.ProtectedRanges) == 0 || len(h.ProtectedRanges) > 32 || tr.Exception[last] == nil {
		return nil, false
	}
	for _, row := range h.ProtectedRanges {
		if row[0] < 0 || row[0] >= row[1] || row[1] > 65535 {
			return nil, false
		}
	}
	handlerBody := finallyWithoutEnd(tr.CatchBodies[last])
	cleanup, ok := finallyHandlerCleanup(handlerBody, tr.Exception[last], h.ProtectedRanges)
	if !ok || len(cleanup) == 0 || len(cleanup) > maxCleanupStatements {
		return nil, false
	}
	body := finallyWithoutEnd(tr.TryBody)
	end := len(body)
	if end > 0 {
		if _, returning := body[end-1].(*statements.ReturnStatement); returning {
			end--
		}
	}
	if end <= len(cleanup) {
		return nil, false
	}
	prefix := body[:end-len(cleanup)]
	normalCleanup := body[end-len(cleanup) : end]

	var inner, outer *values.JavaRef
	remaining := 1024
	if !collectSingleSplitSlotPair(normalCleanup, cleanup, &inner, &outer, &remaining) || inner == nil || outer == nil {
		return nil, false
	}
	if inner.Id == nil || outer.Id == nil || inner.VarUid == "" || outer.VarUid == "" ||
		inner.IsThis || outer.IsThis || inner.IsParam || outer.IsParam ||
		!finallyPureLocal(inner) || !finallyPureLocal(outer) ||
		inner.Type() == nil || outer.Type() == nil ||
		!finallySameRawType(inner.Type(), outer.Type()) {
		return nil, false
	}
	if inner.WebDeclType != nil && !finallySameRawType(inner.WebDeclType, outer.Type()) {
		return nil, false
	}
	if outer.WebDeclType != nil && !finallySameRawType(outer.WebDeclType, outer.Type()) {
		return nil, false
	}
	for _, ex := range tr.Exception {
		if sameTryLocal(inner, ex) || sameTryLocal(outer, ex) {
			return nil, false
		}
	}
	if !outer.SameOriginalLocalDeclaration(outer) {
		return nil, false
	}
	initialPC, slot, original := outer.OriginalLocalDeclaration(outer.Val)
	if !original {
		return nil, false
	}
	for _, row := range h.ProtectedRanges {
		if initialPC >= row[0] {
			return nil, false
		}
	}
	outerSet := map[*utils.VariableId]int{outer.Id: 1}
	innerSet := map[*utils.VariableId]int{inner.Id: 1}
	if !finallyCleanupBindingsScoped(tr.TryBody, nil, outerSet) {
		return nil, false
	}
	for _, cb := range tr.CatchBodies {
		if !finallyCleanupBindingsScoped(cb, nil, innerSet) {
			return nil, false
		}
	}
	if len(body) > end && !finallyCleanupBindingsScoped(body[end:], nil, innerSet) {
		return nil, false
	}

	stores := 0
	seenDecl := false
	rewrittenPrefix, valid := rewriteSplitSlotTailBlock(prefix, inner, outer, slot, initialPC, h.ProtectedRanges, innerSet, true, true, &seenDecl, &stores, 0)
	if !valid || stores == 0 {
		return nil, false
	}
	rewrittenCleanup, ok := cloneFinallyStatementsReplaceRef(normalCleanup, inner, outer, 0)
	if !ok {
		return nil, false
	}
	clone := *tr
	newTry := make([]statements.Statement, 0, len(rewrittenPrefix)+len(rewrittenCleanup)+len(tr.TryBody)-end)
	newTry = append(newTry, rewrittenPrefix...)
	newTry = append(newTry, rewrittenCleanup...)
	newTry = append(newTry, tr.TryBody[end:]...)
	clone.TryBody = newTry
	return &clone, true
}

func finallySameRawType(a, b types.JavaType) bool {
	if a == nil || b == nil {
		return false
	}
	ra, rb := a.RawType(), b.RawType()
	return ra != nil && rb != nil && reflect.DeepEqual(ra, rb)
}

func collectSingleSplitSlotPair(a, b []statements.Statement, inner, outer **values.JavaRef, remaining *int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !collectSingleSplitSlotStmt(a[i], b[i], inner, outer, remaining, 0) {
			return false
		}
	}
	return true
}

func collectSingleSplitSlotStmt(a, b statements.Statement, inner, outer **values.JavaRef, remaining *int, depth int) bool {
	*remaining--
	if *remaining < 0 || depth > 16 || a == nil || b == nil {
		return false
	}
	switch x := a.(type) {
	case *statements.IfStatement:
		y, ok := b.(*statements.IfStatement)
		if !ok || y == nil {
			return false
		}
		if !collectSingleSplitSlotVal(x.Condition, y.Condition, inner, outer, remaining, depth+1) {
			return false
		}
		return collectSingleSplitSlotPair(finallyWithoutEnd(x.IfBody), finallyWithoutEnd(y.IfBody), inner, outer, remaining) &&
			collectSingleSplitSlotPair(finallyWithoutEnd(x.ElseBody), finallyWithoutEnd(y.ElseBody), inner, outer, remaining)
	case *statements.AssignStatement:
		y, ok := b.(*statements.AssignStatement)
		if !ok || y == nil || x.IsDeclare || y.IsDeclare || x.ArrayMember != nil || y.ArrayMember != nil {
			return false
		}
		return collectSingleSplitSlotVal(x.LeftValue, y.LeftValue, inner, outer, remaining, depth+1) &&
			collectSingleSplitSlotVal(x.JavaValue, y.JavaValue, inner, outer, remaining, depth+1)
	case *statements.ExpressionStatement:
		y, ok := b.(*statements.ExpressionStatement)
		if !ok || y == nil {
			return false
		}
		return collectSingleSplitSlotVal(x.Expression, y.Expression, inner, outer, remaining, depth+1)
	case *statements.SynchronizedStatement:
		y, ok := b.(*statements.SynchronizedStatement)
		if !ok || y == nil {
			return false
		}
		return collectSingleSplitSlotVal(x.Argument, y.Argument, inner, outer, remaining, depth+1) &&
			collectSingleSplitSlotPair(finallyWithoutEnd(x.Body), finallyWithoutEnd(y.Body), inner, outer, remaining)
	case *statements.CustomStatement:
		y, ok := b.(*statements.CustomStatement)
		if !ok || y == nil || x.ThrownValue == nil || y.ThrownValue == nil {
			return false
		}
		return collectSingleSplitSlotVal(x.ThrownValue, y.ThrownValue, inner, outer, remaining, depth+1)
	default:
		return false
	}
}

func collectSingleSplitSlotVal(a, b values.JavaValue, inner, outer **values.JavaRef, remaining *int, depth int) bool {
	*remaining--
	if *remaining < 0 || depth > 16 {
		return false
	}
	a, b = plainTryValue(a), plainTryValue(b)
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if a == values.JavaNull || b == values.JavaNull {
		return a == values.JavaNull && b == values.JavaNull
	}
	if xr, xok := a.(*values.JavaRef); xok {
		yr, yok := b.(*values.JavaRef)
		if !yok || xr == nil || yr == nil {
			return false
		}
		if sameTryLocal(xr, yr) {
			return true
		}
		if *inner == nil {
			*inner, *outer = xr, yr
			return true
		}
		return sameTryLocal(xr, *inner) && sameTryLocal(yr, *outer)
	}
	switch x := a.(type) {
	case *values.JavaLiteral:
		y, ok := b.(*values.JavaLiteral)
		return ok && y != nil
	case *values.JavaClassMember:
		y, ok := b.(*values.JavaClassMember)
		return ok && y != nil && x.Name == y.Name && x.Member == y.Member && x.Description == y.Description
	case *values.JavaClassValue:
		y, ok := b.(*values.JavaClassValue)
		return ok && y != nil
	case *values.JavaExpression:
		y, ok := b.(*values.JavaExpression)
		if !ok || y == nil || x.Op != y.Op || len(x.Values) != len(y.Values) {
			return false
		}
		for i := range x.Values {
			if !collectSingleSplitSlotVal(x.Values[i], y.Values[i], inner, outer, remaining, depth+1) {
				return false
			}
		}
		return true
	case *values.RefMember:
		y, ok := b.(*values.RefMember)
		if !ok || y == nil || x.Member != y.Member {
			return false
		}
		return collectSingleSplitSlotVal(x.Object, y.Object, inner, outer, remaining, depth+1)
	case *values.FunctionCallExpression:
		y, ok := b.(*values.FunctionCallExpression)
		if !ok || y == nil || x.FunctionName != y.FunctionName || x.ClassName != y.ClassName || x.Descriptor != y.Descriptor || len(x.Arguments) != len(y.Arguments) {
			return false
		}
		if !x.IsStatic && !collectSingleSplitSlotVal(x.Object, y.Object, inner, outer, remaining, depth+1) {
			return false
		}
		for i := range x.Arguments {
			if !collectSingleSplitSlotVal(x.Arguments[i], y.Arguments[i], inner, outer, remaining, depth+1) {
				return false
			}
		}
		return true
	case *values.CastExpression:
		y, ok := b.(*values.CastExpression)
		if !ok || y == nil {
			return false
		}
		return collectSingleSplitSlotVal(x.Value, y.Value, inner, outer, remaining, depth+1)
	default:
		return false
	}
}

func rewriteSplitSlotTailBlock(block []statements.Statement, inner, outer *values.JavaRef, slot, initialPC int, protectedRanges [][2]int, innerSet map[*utils.VariableId]int, inTail, topLevel bool, seenDecl *bool, stores *int, depth int) ([]statements.Statement, bool) {
	if depth > 16 {
		return nil, false
	}
	trimmed := finallyWithoutEnd(block)
	out := make([]statements.Statement, 0, len(block))
	for i, st := range trimmed {
		isLast := i == len(trimmed)-1
		if topLevel {
			if decl, ok := st.(*statements.AssignStatement); ok && decl != nil && decl.IsDeclare && decl.ArrayMember == nil && decl.JavaValue == nil && sameTryLocal(decl.LeftValue, inner) {
				if *seenDecl {
					return nil, false
				}
				*seenDecl = true
				continue
			}
		}
		if !inTail || !isLast {
			if !finallyCleanupBindingsScoped([]statements.Statement{st}, nil, innerSet) {
				return nil, false
			}
			out = append(out, st)
			continue
		}
		switch x := st.(type) {
		case *statements.AssignStatement:
			if x != nil && x.ArrayMember == nil && !x.IsDeclare && sameTryLocal(x.LeftValue, inner) {
				if x.JavaValue != nil && !finallyCleanupBindingsScoped([]statements.Statement{&statements.ExpressionStatement{Expression: x.JavaValue}}, nil, innerSet) {
					return nil, false
				}
				pc, storedSlot, witnessed := x.OriginalLocalStore()
				if !witnessed || storedSlot != slot || pc <= initialPC || !finallyContains(protectedRanges, pc) {
					return nil, false
				}
				clone := *x
				clone.LeftValue = outer
				clone.IsFirst = false
				clone.Final = false
				*stores++
				out = append(out, &clone)
				continue
			}
			if !finallyCleanupBindingsScoped([]statements.Statement{st}, nil, innerSet) {
				return nil, false
			}
			out = append(out, st)
		case *statements.IfStatement:
			if x == nil {
				return nil, false
			}
			if x.Condition != nil && !finallyCleanupBindingsScoped([]statements.Statement{&statements.ExpressionStatement{Expression: x.Condition}}, nil, innerSet) {
				return nil, false
			}
			ifBody, okIf := rewriteSplitSlotTailBlock(x.IfBody, inner, outer, slot, initialPC, protectedRanges, innerSet, true, false, seenDecl, stores, depth+1)
			if !okIf {
				return nil, false
			}
			elseBody, okElse := rewriteSplitSlotTailBlock(x.ElseBody, inner, outer, slot, initialPC, protectedRanges, innerSet, true, false, seenDecl, stores, depth+1)
			if !okElse {
				return nil, false
			}
			clone := *x
			clone.IfBody = ifBody
			clone.ElseBody = elseBody
			out = append(out, &clone)
		default:
			if !finallyCleanupBindingsScoped([]statements.Statement{st}, nil, innerSet) {
				return nil, false
			}
			out = append(out, st)
		}
	}
	if len(block) > len(trimmed) {
		out = append(out, block[len(trimmed):]...)
	}
	return out, true
}

func cloneFinallyStatementsReplaceRef(stmts []statements.Statement, inner, outer *values.JavaRef, depth int) ([]statements.Statement, bool) {
	if depth > 16 {
		return nil, false
	}
	out := make([]statements.Statement, len(stmts))
	for i, st := range stmts {
		c, ok := cloneFinallyStatementReplaceRef(st, inner, outer, depth+1)
		if !ok {
			return nil, false
		}
		out[i] = c
	}
	return out, true
}

func cloneFinallyStatementReplaceRef(st statements.Statement, inner, outer *values.JavaRef, depth int) (statements.Statement, bool) {
	if depth > 16 || st == nil {
		return nil, false
	}
	switch x := st.(type) {
	case *statements.MiddleStatement:
		return x, true
	case *statements.IfStatement:
		cond, ok := cloneFinallyValueReplaceRef(x.Condition, inner, outer, depth+1)
		if !ok {
			return nil, false
		}
		ifB, ok := cloneFinallyStatementsReplaceRef(x.IfBody, inner, outer, depth+1)
		if !ok {
			return nil, false
		}
		elseB, ok := cloneFinallyStatementsReplaceRef(x.ElseBody, inner, outer, depth+1)
		if !ok {
			return nil, false
		}
		c := *x
		c.Condition = cond
		c.IfBody = ifB
		c.ElseBody = elseB
		return &c, true
	case *statements.AssignStatement:
		lv, ok := cloneFinallyValueReplaceRef(x.LeftValue, inner, outer, depth+1)
		if !ok {
			return nil, false
		}
		rv, ok := cloneFinallyValueReplaceRef(x.JavaValue, inner, outer, depth+1)
		if !ok {
			return nil, false
		}
		c := *x
		c.LeftValue = lv
		c.JavaValue = rv
		return &c, true
	case *statements.ExpressionStatement:
		ev, ok := cloneFinallyValueReplaceRef(x.Expression, inner, outer, depth+1)
		if !ok {
			return nil, false
		}
		c := *x
		c.Expression = ev
		return &c, true
	case *statements.SynchronizedStatement:
		arg, ok := cloneFinallyValueReplaceRef(x.Argument, inner, outer, depth+1)
		if !ok {
			return nil, false
		}
		body, ok := cloneFinallyStatementsReplaceRef(x.Body, inner, outer, depth+1)
		if !ok {
			return nil, false
		}
		c := *x
		c.Argument = arg
		c.Body = body
		return &c, true
	case *statements.CustomStatement:
		if x.ThrownValue == nil {
			return x, true
		}
		tv, ok := cloneFinallyValueReplaceRef(x.ThrownValue, inner, outer, depth+1)
		if !ok {
			return nil, false
		}
		c := *x
		c.ThrownValue = tv
		return &c, true
	default:
		return nil, false
	}
}

func cloneFinallyValueReplaceRef(v values.JavaValue, inner, outer *values.JavaRef, depth int) (values.JavaValue, bool) {
	if depth > 16 {
		return nil, false
	}
	if v == nil || v == values.JavaNull {
		return v, true
	}
	switch x := v.(type) {
	case *values.JavaRef:
		if sameTryLocal(x, inner) {
			return outer, true
		}
		return x, true
	case *values.SlotValue:
		unwrapped := plainTryValue(x)
		nv, ok := cloneFinallyValueReplaceRef(unwrapped, inner, outer, depth+1)
		if !ok {
			return nil, false
		}
		if nv == unwrapped {
			return x, true
		}
		return nv, true
	case *values.JavaLiteral, *values.JavaClassMember, *values.JavaClassValue:
		return x, true
	case *values.JavaExpression:
		vals := make([]values.JavaValue, len(x.Values))
		changed := false
		for i, ch := range x.Values {
			nv, ok := cloneFinallyValueReplaceRef(ch, inner, outer, depth+1)
			if !ok {
				return nil, false
			}
			vals[i] = nv
			if nv != ch {
				changed = true
			}
		}
		if !changed {
			return x, true
		}
		c := *x
		c.Values = vals
		return &c, true
	case *values.RefMember:
		obj, ok := cloneFinallyValueReplaceRef(x.Object, inner, outer, depth+1)
		if !ok {
			return nil, false
		}
		if obj == x.Object {
			return x, true
		}
		c := *x
		c.Object = obj
		return &c, true
	case *values.FunctionCallExpression:
		obj := x.Object
		changed := false
		if !x.IsStatic && x.Object != nil {
			nobj, ok := cloneFinallyValueReplaceRef(x.Object, inner, outer, depth+1)
			if !ok {
				return nil, false
			}
			obj = nobj
			changed = nobj != x.Object
		}
		args := make([]values.JavaValue, len(x.Arguments))
		for i, a := range x.Arguments {
			na, ok := cloneFinallyValueReplaceRef(a, inner, outer, depth+1)
			if !ok {
				return nil, false
			}
			args[i] = na
			if na != a {
				changed = true
			}
		}
		if !changed {
			return x, true
		}
		c := *x
		c.Object = obj
		c.Arguments = args
		return &c, true
	case *values.CastExpression:
		nv, ok := cloneFinallyValueReplaceRef(x.Value, inner, outer, depth+1)
		if !ok {
			return nil, false
		}
		if nv == x.Value {
			return x, true
		}
		c := *x
		c.Value = nv
		return &c, true
	default:
		return nil, false
	}
}
