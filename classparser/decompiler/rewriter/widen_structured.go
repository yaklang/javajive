package rewriter

import (
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
)

func walkAssignments(sts []statements.Statement, fn func(*statements.AssignStatement)) {
	var walkList func([]statements.Statement)
	var walkStatement func(statements.Statement)
	walkStatement = func(st statements.Statement) {
		if st == nil {
			return
		}
		if as, _ := unwrapAssignStatement(st); as != nil {
			fn(as)
		}
		if loop, ok := st.(*statements.ForStatement); ok {
			if loop.InitVar != nil {
				walkStatement(loop.InitVar)
			}
			if loop.EndExp != nil {
				walkStatement(loop.EndExp)
			}
		}
		for _, child := range childStatementLists(st) {
			walkList(*child)
		}
	}
	walkList = func(list []statements.Statement) {
		for _, st := range list {
			walkStatement(st)
		}
	}
	walkList(sts)
}

func unwrapJavaRef(v values.JavaValue) *values.JavaRef {
	for {
		switch t := v.(type) {
		case *values.SlotValue:
			if t == nil {
				return nil
			}
			v = t.GetValue()
		case *values.JavaRef:
			return t
		default:
			return nil
		}
	}
}

func walkStatementValues(st statements.Statement, fn func(values.JavaValue)) {
	switch s := st.(type) {
	case *statements.AssignStatement:
		if s.ArrayMember != nil {
			fn(s.ArrayMember.Object)
			fn(s.ArrayMember.Index)
		}
		fn(s.LeftValue)
		fn(s.JavaValue)
	case *statements.ConditionStatement:
		fn(s.Condition)
	case *statements.IfStatement:
		fn(s.Condition)
		walkStatementListValues(s.IfBody, fn)
		walkStatementListValues(s.ElseBody, fn)
	case *statements.ForStatement:
		walkStatementValues(s.InitVar, fn)
		if s.Condition != nil {
			fn(s.Condition.Condition)
		}
		walkStatementValues(s.EndExp, fn)
		walkStatementListValues(s.SubStatements, fn)
	case *statements.WhileStatement:
		fn(s.ConditionValue)
		walkStatementListValues(s.Body, fn)
	case *statements.DoWhileStatement:
		fn(s.ConditionValue)
		walkStatementListValues(s.Body, fn)
	case *statements.SwitchStatement:
		fn(s.Value)
		for _, item := range s.Cases {
			if item != nil {
				walkStatementListValues(item.Body, fn)
			}
		}
	case *statements.TryCatchStatement:
		walkStatementListValues(s.TryBody, fn)
		for _, body := range s.CatchBodies {
			walkStatementListValues(body, fn)
		}
	case *statements.SynchronizedStatement:
		fn(s.Argument)
		walkStatementListValues(s.Body, fn)
	case *statements.ReturnStatement:
		fn(s.JavaValue)
	case *statements.ExpressionStatement:
		fn(s.Expression)
	case *statements.StackAssignStatement:
		fn(s.JavaValue)
	case *statements.CustomStatement:
		if as, ok := s.SourceAssignmentForward(); ok && as != nil {
			walkStatementValues(as, fn)
			return
		}
		fn(s.ThrownValue)
	}
}

func walkStatementListValues(sts []statements.Statement, fn func(values.JavaValue)) {
	for _, st := range sts {
		walkStatementValues(st, fn)
	}
}
