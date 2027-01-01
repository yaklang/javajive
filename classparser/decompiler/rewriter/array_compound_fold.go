package rewriter

import (
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	coreutils "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// foldArrayCompoundAssignments folds bytecode-expanded primitive numeric array
// compound assignments (`arr[idx] = (T)(arr[idx] op rhs)` -> `arr[idx] op= rhs`,
// JLS 15.26.2) and eliminates an immediately preceding single-use pure
// non-throwing integer index temporary (`int tmp = pureIdx; arr[tmp] op= rhs;`
// -> `arr[pureIdx] op= rhs;`) produced when javac's `dup2` sequence is spilled.
//
// In addition to yielding idiomatic source, this keeps unrolled cryptographic /
// sorting kernels with thousands of narrow array updates (e.g. `char[]` XOR
// networks) within JVMS's 65,535-byte method Code limit upon javac recompilation.
func foldArrayCompoundAssignments(sts *[]statements.Statement, params []*values.JavaRef) {
	if sts == nil || len(*sts) == 0 {
		return
	}
	foldedAny := foldArrayCompoundInList(*sts)
	if !foldedAny {
		return
	}
	// Pass 2: count all VariableId references across the entire method body.
	// Any unrecognized/opaque statement or value marks opaque=true and skips
	// temporary-index inlining fail-closed while preserving Pass 1 folds.
	refCounts := make(map[*coreutils.VariableId]int, 32)
	defCounts := make(map[*coreutils.VariableId]int, 32)
	paramIDs := make(map[*coreutils.VariableId]bool, len(params))
	for _, p := range params {
		if p != nil && p.Id != nil {
			paramIDs[p.Id] = true
		}
	}
	if !countVarRefsInList(*sts, refCounts, defCounts) {
		return
	}
	*sts = inlineCompoundIndexTempsInList(*sts, refCounts, defCounts, paramIDs)
}

func foldArrayCompoundInList(list []statements.Statement) bool {
	folded := false
	for _, st := range list {
		if st == nil {
			continue
		}
		if as, ok := st.(*statements.AssignStatement); ok && as != nil {
			if tryFoldArrayCompoundAssign(as) {
				folded = true
			}
			continue
		}
		switch s := st.(type) {
		case *statements.IfStatement:
			if foldArrayCompoundInList(s.IfBody) {
				folded = true
			}
			if foldArrayCompoundInList(s.ElseBody) {
				folded = true
			}
		case *statements.ForStatement:
			if foldArrayCompoundInList(s.SubStatements) {
				folded = true
			}
		case *statements.WhileStatement:
			if foldArrayCompoundInList(s.Body) {
				folded = true
			}
		case *statements.DoWhileStatement:
			if foldArrayCompoundInList(s.Body) {
				folded = true
			}
		case *statements.SwitchStatement:
			for _, c := range s.Cases {
				if c != nil && foldArrayCompoundInList(c.Body) {
					folded = true
				}
			}
		case *statements.TryCatchStatement:
			if foldArrayCompoundInList(s.TryBody) {
				folded = true
			}
			for _, cb := range s.CatchBodies {
				if foldArrayCompoundInList(cb) {
					folded = true
				}
			}
		case *statements.SynchronizedStatement:
			if foldArrayCompoundInList(s.Body) {
				folded = true
			}
		case *statements.LabeledBlockStatement:
			if foldArrayCompoundInList(s.Body) {
				folded = true
			}
		}
	}
	return folded
}

func tryFoldArrayCompoundAssign(as *statements.AssignStatement) bool {
	if as == nil || as.ArrayMember == nil || as.CompoundOp != "" || as.ReferenceArrayStore || as.JavaValue == nil {
		return false
	}
	lhs := as.ArrayMember
	if lhs.Object == nil || lhs.Index == nil {
		return false
	}
	// Require pure repeatable array base (local/param ref) and pure repeatable
	// index (local/param ref or int literal) so the single-evaluation semantics
	// of JLS 15.26.2 match the expanded load/store identically.
	if !isSimpleLocalRef(lhs.Object) || !isSimpleArrayIndex(lhs.Index) {
		return false
	}
	elemKind := numericArrayElemKind(lhs)
	if elemKind == "" {
		return false
	}
	inner, castTarget, hasCast := unwrapNumericConversion(as.JavaValue)
	isNarrow := elemKind == types.JavaByte || elemKind == types.JavaShort || elemKind == types.JavaChar
	if isNarrow {
		if !hasCast || castTarget != elemKind {
			return false
		}
	} else if hasCast && castTarget != elemKind {
		return false
	}
	bin, ok := values.UnpackSoltValue(inner).(*values.JavaExpression)
	if !ok || bin == nil || len(bin.Values) != 2 {
		return false
	}
	op, validOp := compoundAssignOperator(bin.Op, elemKind)
	if !validOp {
		return false
	}
	rhsLoad, ok := values.UnpackSoltValue(bin.Values[0]).(*values.JavaArrayMember)
	if !ok || rhsLoad == nil {
		return false
	}
	if !sameSimpleLocalRef(lhs.Object, rhsLoad.Object) || !sameSimpleArrayIndex(lhs.Index, rhsLoad.Index) {
		return false
	}
	rhs := bin.Values[1]
	if rhs == nil || !compoundRHSCompatible(bin.Op, elemKind, rhs) {
		return false
	}
	if !isNarrow {
		binKind := primitiveKind(bin.Type())
		if binKind != elemKind {
			return false
		}
	}
	as.CompoundOp = op
	as.JavaValue = rhs
	return true
}

func numericArrayElemKind(am *values.JavaArrayMember) string {
	if am == nil {
		return ""
	}
	var arrType types.JavaType
	if ref, ok := values.UnpackSoltValue(am.Object).(*values.JavaRef); ok && ref != nil && ref.WebDeclType != nil && ref.WebDeclType.IsArray() {
		arrType = ref.WebDeclType
	} else if am.Object != nil {
		arrType = am.Object.Type()
	}
	if (arrType == nil || !arrType.IsArray()) && am.ExpectedArrayType != nil && am.ExpectedArrayType.IsArray() {
		arrType = am.ExpectedArrayType
	}
	if arrType == nil || !arrType.IsArray() {
		return ""
	}
	elem := arrType.ElementType()
	if elem == nil || elem.IsArray() {
		return ""
	}
	return numericPrimitiveKind(elem)
}

func primitiveKind(t types.JavaType) string {
	if t == nil || t.IsArray() {
		return ""
	}
	p, ok := t.RawType().(*types.JavaPrimer)
	if !ok || p == nil {
		return ""
	}
	return p.Name
}

func numericPrimitiveKind(t types.JavaType) string {
	switch k := primitiveKind(t); k {
	case types.JavaByte, types.JavaShort, types.JavaChar, types.JavaInteger, types.JavaLong, types.JavaFloat, types.JavaDouble:
		return k
	default:
		return ""
	}
}

func isIntegralKind(k string) bool {
	switch k {
	case types.JavaByte, types.JavaShort, types.JavaChar, types.JavaInteger, types.JavaLong:
		return true
	default:
		return false
	}
}

func isIntCategoryKind(k string) bool {
	switch k {
	case types.JavaByte, types.JavaShort, types.JavaChar, types.JavaInteger:
		return true
	default:
		return false
	}
}

func effectiveValueType(v values.JavaValue) types.JavaType {
	if v == nil {
		return nil
	}
	u := values.UnpackSoltValue(v)
	if ref, ok := u.(*values.JavaRef); ok && ref != nil && ref.WebDeclType != nil {
		return ref.WebDeclType
	}
	return u.Type()
}

func unwrapNumericConversion(v values.JavaValue) (inner values.JavaValue, target string, hasCast bool) {
	u := values.UnpackSoltValue(v)
	switch c := u.(type) {
	case *values.CustomValue:
		if op, kind, _, known := c.SourcePrimitiveConversion(); known && op != nil {
			return op, kind, true
		}
	case *values.CastExpression:
		if c != nil && c.Value != nil {
			if k := numericPrimitiveKind(c.TargetType); k != "" {
				return c.Value, k, true
			}
		}
	}
	return u, "", false
}

func compoundAssignOperator(op, elemKind string) (string, bool) {
	switch op {
	case values.ADD:
		return "+", true
	case values.SUB:
		return "-", true
	case values.MUL:
		return "*", true
	case values.DIV:
		return "/", true
	case values.REM:
		return "%", true
	case values.AND:
		return "&", isIntegralKind(elemKind)
	case values.OR:
		return "|", isIntegralKind(elemKind)
	case values.XOR:
		return "^", isIntegralKind(elemKind)
	case values.SHL:
		return "<<", isIntegralKind(elemKind)
	case values.SHR:
		return ">>", isIntegralKind(elemKind)
	case values.USHR:
		return ">>>", isIntegralKind(elemKind)
	default:
		return "", false
	}
}

func compoundRHSCompatible(op, elemKind string, rhs values.JavaValue) bool {
	rk := numericPrimitiveKind(effectiveValueType(rhs))
	if rk == "" {
		return false
	}
	switch op {
	case values.AND, values.OR, values.XOR, values.SHL, values.SHR, values.USHR:
		return isIntegralKind(rk)
	default:
		if isIntCategoryKind(elemKind) {
			return isIntCategoryKind(rk)
		}
		return rk == elemKind || isIntCategoryKind(rk)
	}
}

func isSimpleLocalRef(v values.JavaValue) bool {
	ref, ok := values.UnpackSoltValue(v).(*values.JavaRef)
	return ok && ref != nil && ref.Id != nil && ref.StackVar == nil && ref.CustomValue == nil
}

func sameSimpleLocalRef(a, b values.JavaValue) bool {
	ra, oka := values.UnpackSoltValue(a).(*values.JavaRef)
	rb, okb := values.UnpackSoltValue(b).(*values.JavaRef)
	if !oka || !okb || ra == nil || rb == nil {
		return false
	}
	if ra.StackVar != nil || ra.CustomValue != nil || rb.StackVar != nil || rb.CustomValue != nil {
		return false
	}
	return ra.Id != nil && ra.Id == rb.Id
}

func isSimpleArrayIndex(v values.JavaValue) bool {
	if isSimpleLocalRef(v) {
		return true
	}
	lit, ok := values.UnpackSoltValue(v).(*values.JavaLiteral)
	if !ok || lit == nil {
		return false
	}
	_, isInt := lit.Data.(int)
	return isInt
}

func sameSimpleArrayIndex(a, b values.JavaValue) bool {
	if sameSimpleLocalRef(a, b) {
		return true
	}
	la, oka := values.UnpackSoltValue(a).(*values.JavaLiteral)
	lb, okb := values.UnpackSoltValue(b).(*values.JavaLiteral)
	if !oka || !okb || la == nil || lb == nil {
		return false
	}
	ia, ok1 := la.Data.(int)
	ib, ok2 := lb.Data.(int)
	return ok1 && ok2 && ia == ib
}

// isPureNonThrowingIntExpr returns true only for side-effect-free, non-throwing
// integer expressions (local refs, int literals, and non-dividing arithmetic /
// bitwise / shift ops over them) within a bounded AST depth.
func isPureNonThrowingIntExpr(v values.JavaValue, depth int) bool {
	if v == nil || depth > 8 {
		return false
	}
	u := values.UnpackSoltValue(v)
	switch e := u.(type) {
	case *values.JavaRef:
		if e == nil || e.Id == nil || e.StackVar != nil || e.CustomValue != nil {
			return false
		}
		return isIntCategoryKind(primitiveKind(effectiveValueType(e)))
	case *values.JavaLiteral:
		if e == nil {
			return false
		}
		switch e.Data.(type) {
		case int, int32, int16, int8, uint16:
			return isIntCategoryKind(primitiveKind(e.Type()))
		default:
			return false
		}
	case *values.JavaExpression:
		if e == nil || !isIntCategoryKind(primitiveKind(e.Type())) {
			return false
		}
		if len(e.Values) == 1 {
			if e.Op != values.SUB && e.Op != "~" {
				return false
			}
			return isPureNonThrowingIntExpr(e.Values[0], depth+1)
		}
		if len(e.Values) == 2 {
			switch e.Op {
			case values.ADD, values.SUB, values.MUL, values.AND, values.OR, values.XOR, values.SHL, values.SHR, values.USHR:
				return isPureNonThrowingIntExpr(e.Values[0], depth+1) && isPureNonThrowingIntExpr(e.Values[1], depth+1)
			default:
				return false
			}
		}
		return false
	default:
		return false
	}
}

func countVarRefsInList(list []statements.Statement, refCounts, defCounts map[*coreutils.VariableId]int) bool {
	for _, st := range list {
		if !countVarRefsInStmt(st, refCounts, defCounts) {
			return false
		}
	}
	return true
}

func countVarRefsInStmt(st statements.Statement, refCounts, defCounts map[*coreutils.VariableId]int) bool {
	if st == nil {
		return true
	}
	switch s := st.(type) {
	case *statements.AssignStatement:
		if s.LeftValue != nil {
			if ref, ok := values.UnpackSoltValue(s.LeftValue).(*values.JavaRef); ok && ref != nil && ref.Id != nil && ref.StackVar == nil && ref.CustomValue == nil {
				defCounts[ref.Id]++
			}
			if !countVarRefsInValue(s.LeftValue, refCounts) {
				return false
			}
		}
		if s.ArrayMember != nil {
			if !countVarRefsInValue(s.ArrayMember, refCounts) {
				return false
			}
		}
		if s.JavaValue != nil {
			if !countVarRefsInValue(s.JavaValue, refCounts) {
				return false
			}
		}
		return true
	case *statements.StackAssignStatement:
		return countVarRefsInValue(s.JavaValue, refCounts)
	case *statements.ExpressionStatement:
		return countVarRefsInValue(s.Expression, refCounts)
	case *statements.ReturnStatement:
		return countVarRefsInValue(s.JavaValue, refCounts)
	case *statements.ConditionStatement:
		return countVarRefsInValue(s.Condition, refCounts)
	case *statements.IfStatement:
		return countVarRefsInValue(s.Condition, refCounts) &&
			countVarRefsInList(s.IfBody, refCounts, defCounts) &&
			countVarRefsInList(s.ElseBody, refCounts, defCounts)
	case *statements.ForStatement:
		if !countVarRefsInStmt(s.InitVar, refCounts, defCounts) {
			return false
		}
		if s.Condition != nil && !countVarRefsInStmt(s.Condition, refCounts, defCounts) {
			return false
		}
		if !countVarRefsInStmt(s.EndExp, refCounts, defCounts) {
			return false
		}
		return countVarRefsInList(s.SubStatements, refCounts, defCounts)
	case *statements.WhileStatement:
		return countVarRefsInValue(s.ConditionValue, refCounts) &&
			countVarRefsInList(s.Body, refCounts, defCounts)
	case *statements.DoWhileStatement:
		return countVarRefsInValue(s.ConditionValue, refCounts) &&
			countVarRefsInList(s.Body, refCounts, defCounts)
	case *statements.SwitchStatement:
		if !countVarRefsInValue(s.Value, refCounts) {
			return false
		}
		for _, c := range s.Cases {
			if c != nil && !countVarRefsInList(c.Body, refCounts, defCounts) {
				return false
			}
		}
		return true
	case *statements.TryCatchStatement:
		for _, ex := range s.Exception {
			if ex != nil && ex.Id != nil {
				defCounts[ex.Id]++
				refCounts[ex.Id]++
			}
		}
		if !countVarRefsInList(s.TryBody, refCounts, defCounts) {
			return false
		}
		for _, cb := range s.CatchBodies {
			if !countVarRefsInList(cb, refCounts, defCounts) {
				return false
			}
		}
		return true
	case *statements.SynchronizedStatement:
		return countVarRefsInValue(s.Argument, refCounts) &&
			countVarRefsInList(s.Body, refCounts, defCounts)
	case *statements.LabeledBlockStatement:
		return countVarRefsInList(s.Body, refCounts, defCounts)
	case *statements.GOTOStatement, *statements.SourceAnchorStatement:
		return true
	case *statements.CustomStatement:
		if as, ok := s.SourceAssignmentForward(); ok && as != nil {
			return countVarRefsInStmt(as, refCounts, defCounts)
		}
		return false
	default:
		return false
	}
}

func countVarRefsInValue(root values.JavaValue, refCounts map[*coreutils.VariableId]int) bool {
	if root == nil {
		return true
	}
	ok := true
	var stackBuf [16]values.JavaValue
	work := append(stackBuf[:0], root)
	for len(work) > 0 {
		cur := work[len(work)-1]
		work = work[:len(work)-1]
		if cur == nil {
			continue
		}
		if ref, isRef := cur.(*values.JavaRef); isRef && ref != nil && ref.Id != nil && ref.StackVar == nil && ref.CustomValue == nil {
			refCounts[ref.Id]++
		}
		if !values.VisitChildren(cur, func(ch values.JavaValue) {
			if ch != nil {
				work = append(work, ch)
			}
		}) {
			ok = false
			break
		}
	}
	return ok
}

func inlineCompoundIndexTempsInList(
	list []statements.Statement,
	refCounts, defCounts map[*coreutils.VariableId]int,
	paramIDs map[*coreutils.VariableId]bool,
) []statements.Statement {
	if len(list) == 0 {
		return list
	}
	out := make([]statements.Statement, 0, len(list))
	for i := 0; i < len(list); i++ {
		st := list[i]
		if i+1 < len(list) && tryInlineCompoundIndexTemp(st, list[i+1], refCounts, defCounts, paramIDs) {
			continue
		}
		switch s := st.(type) {
		case *statements.IfStatement:
			s.IfBody = inlineCompoundIndexTempsInList(s.IfBody, refCounts, defCounts, paramIDs)
			s.ElseBody = inlineCompoundIndexTempsInList(s.ElseBody, refCounts, defCounts, paramIDs)
		case *statements.ForStatement:
			s.SubStatements = inlineCompoundIndexTempsInList(s.SubStatements, refCounts, defCounts, paramIDs)
		case *statements.WhileStatement:
			s.Body = inlineCompoundIndexTempsInList(s.Body, refCounts, defCounts, paramIDs)
		case *statements.DoWhileStatement:
			s.Body = inlineCompoundIndexTempsInList(s.Body, refCounts, defCounts, paramIDs)
		case *statements.SwitchStatement:
			for _, c := range s.Cases {
				if c != nil {
					c.Body = inlineCompoundIndexTempsInList(c.Body, refCounts, defCounts, paramIDs)
				}
			}
		case *statements.TryCatchStatement:
			s.TryBody = inlineCompoundIndexTempsInList(s.TryBody, refCounts, defCounts, paramIDs)
			for j := range s.CatchBodies {
				s.CatchBodies[j] = inlineCompoundIndexTempsInList(s.CatchBodies[j], refCounts, defCounts, paramIDs)
			}
		case *statements.SynchronizedStatement:
			s.Body = inlineCompoundIndexTempsInList(s.Body, refCounts, defCounts, paramIDs)
		case *statements.LabeledBlockStatement:
			s.Body = inlineCompoundIndexTempsInList(s.Body, refCounts, defCounts, paramIDs)
		}
		out = append(out, st)
	}
	return out
}

func tryInlineCompoundIndexTemp(
	prevStmt, nextStmt statements.Statement,
	refCounts, defCounts map[*coreutils.VariableId]int,
	paramIDs map[*coreutils.VariableId]bool,
) bool {
	prev, ok1 := prevStmt.(*statements.AssignStatement)
	next, ok2 := nextStmt.(*statements.AssignStatement)
	if !ok1 || !ok2 || prev == nil || next == nil {
		return false
	}
	if prev.ArrayMember != nil || prev.IsDeclare || !prev.IsFirst || prev.Final || prev.JavaValue == nil {
		return false
	}
	tmpRef, ok := prev.LeftValue.(*values.JavaRef)
	if !ok || tmpRef == nil || tmpRef.Id == nil || tmpRef.IsParam || tmpRef.IsThis || tmpRef.StackVar != nil || tmpRef.CustomValue != nil {
		return false
	}
	if paramIDs[tmpRef.Id] {
		return false
	}
	if !isIntCategoryKind(primitiveKind(effectiveValueType(tmpRef))) {
		return false
	}
	if next.ArrayMember == nil || next.CompoundOp == "" || next.JavaValue == nil {
		return false
	}
	idxRef, ok := values.UnpackSoltValue(next.ArrayMember.Index).(*values.JavaRef)
	if !ok || idxRef == nil || idxRef.Id != tmpRef.Id || idxRef.StackVar != nil || idxRef.CustomValue != nil {
		return false
	}
	// Exactly 2 occurrences method-wide (1 def at prev.LeftValue + 1 read at
	// next.ArrayMember.Index) guarantees tmpRef is unused anywhere else,
	// including prev.JavaValue, next.ArrayMember.Object, and next.JavaValue.
	if refCounts[tmpRef.Id] != 2 || defCounts[tmpRef.Id] != 1 {
		return false
	}
	if !isPureNonThrowingIntExpr(prev.JavaValue, 0) {
		return false
	}
	next.ArrayMember.Index = prev.JavaValue
	return true
}
