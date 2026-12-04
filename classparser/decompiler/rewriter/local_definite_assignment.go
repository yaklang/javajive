package rewriter

import (
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
)

// Follow only paths on which the local still lacks a value. A store ends
// that path. A break or continue resumes it at the corresponding target.
type unassignedPaths struct {
	id                *utils.VariableId
	read              bool
	steps             int
	breaks, continues map[string]bool
	visiting, memo    map[values.JavaValue]bool
	catchStores       map[*values.JavaRef]bool
}

const maxUnassignedPathSteps = 65_536

func mayReadBeforeStore(list []statements.Statement, id *utils.VariableId, catchStores map[*values.JavaRef]bool) bool {
	f := unassignedPaths{id: id, catchStores: catchStores, memo: map[values.JavaValue]bool{}, breaks: map[string]bool{}, continues: map[string]bool{}, visiting: map[values.JavaValue]bool{}}
	f.list(list)
	return f.read
}

func (f *unassignedPaths) list(list []statements.Statement) bool {
	for _, st := range list {
		if f.read || !f.statement(st) {
			return false
		}
	}
	return true
}

func (f *unassignedPaths) value(v values.JavaValue) (unassigned bool) {
	if v == nil || f.visiting[v] {
		return true
	}
	if result, ok := f.memo[v]; ok {
		return result
	}
	f.visiting[v] = true
	defer func() {
		delete(f.visiting, v)
		f.memo[v] = unassigned
	}()
	switch x := v.(type) {
	case *values.JavaRef:
		if x != nil && x.Id == f.id {
			f.read = true
		}
	case *values.AssignmentExpression:
		if ref, ok := values.UnpackSoltValue(x.Target).(*values.JavaRef); ok && ref.Id == f.id {
			f.value(x.Value)
			return false
		}
	case *values.TernaryExpression:
		if !f.value(x.Condition) {
			return false
		}
		a, b := f.value(x.TrueValue), f.value(x.FalseValue)
		return a || b
	case *values.JavaExpression:
		if len(x.Values) == 2 && (x.Op == "&&" || x.Op == "||") {
			if !f.value(x.Values[0]) {
				return false
			}
			f.value(x.Values[1])
			return true
		}
	}
	children, _ := values.Children(v)
	if cv, ok := v.(*values.CustomValue); ok && cv != nil && cv.CapturesKnown {
		children = cv.Captures
	}
	for _, child := range children {
		if !f.value(child) {
			return false
		}
	}
	return true
}

// Hide an enclosing unlabelled target while a nested loop or switch runs.
func takeTransfer(targets map[string]bool, label string) bool {
	live := targets[label]
	delete(targets, label)
	return live
}

func (f *unassignedPaths) loop(label string, body []statements.Statement, cond values.JavaValue, update statements.Statement, post bool) bool {
	outerBreak, outerContinue := takeTransfer(f.breaks, ""), takeTransfer(f.continues, "")
	guard := true
	if !post {
		guard = f.value(cond)
	}
	reachesTest := false
	if guard {
		falls := f.list(body)
		cont := takeTransfer(f.continues, "")
		if label != "" && takeTransfer(f.continues, label) {
			cont = true
		}
		if (falls || cont) && f.statement(update) {
			reachesTest = f.value(cond)
		}
	}
	exit := takeTransfer(f.breaks, "")
	if label != "" && takeTransfer(f.breaks, label) {
		exit = true
	}
	f.breaks[""], f.continues[""] = outerBreak, outerContinue
	return exit || (!isLiteralTrue(cond) && ((!post && guard) || reachesTest))
}

func (f *unassignedPaths) statement(st statements.Statement) bool {
	f.steps++
	if f.steps > maxUnassignedPathSteps {
		f.read = true
		return false
	}
	if as, _ := unwrapAssignStatement(st); as != nil {
		if ref, ok := values.UnpackSoltValue(as.LeftValue).(*values.JavaRef); ok && ref.Id == f.id && as.ArrayMember == nil {
			if as.JavaValue == nil {
				return true
			}
			f.value(as.JavaValue)
			return false
		}
		return f.value(as.LeftValue) && f.value(as.ArrayMember) && f.value(as.JavaValue)
	}
	switch s := st.(type) {
	case *statements.IfStatement:
		if !f.value(s.Condition) {
			return false
		}
		a, b := f.list(s.IfBody), f.list(s.ElseBody)
		return a || b
	case *statements.SwitchStatement:
		if !f.value(s.Value) {
			return false
		}
		outer := takeTransfer(f.breaks, "")
		hasDefault, fall := false, false
		for _, c := range s.Cases {
			if c != nil {
				hasDefault = hasDefault || c.IsDefault
				fall = f.list(c.Body)
			}
		}
		exit := takeTransfer(f.breaks, "")
		if s.Label != "" && takeTransfer(f.breaks, s.Label) {
			exit = true
		}
		f.breaks[""] = outer
		return !hasDefault || fall || exit
	case *statements.TryCatchStatement:
		normal := f.list(s.TryBody)
		for i, body := range s.CatchBodies {
			if i < len(s.Exception) && f.catchStores[s.Exception[i]] {
				continue
			}
			if f.list(body) {
				normal = true
			}
		}
		return normal
	case *statements.LabeledBlockStatement:
		normal := f.list(s.Body)
		if s.Label != "" && takeTransfer(f.breaks, s.Label) {
			return true
		}
		return normal
	case *statements.SynchronizedStatement:
		return f.value(s.Argument) && f.list(s.Body)
	case *statements.WhileStatement:
		return f.loop("", s.Body, s.ConditionValue, nil, false)
	case *statements.DoWhileStatement:
		return f.loop(s.Label, s.Body, s.ConditionValue, nil, true)
	case *statements.ForStatement:
		var cond values.JavaValue
		if s.Condition != nil {
			cond = s.Condition.Condition
		}
		return f.statement(s.InitVar) && f.loop("", s.SubStatements, cond, s.EndExp, false)
	case *statements.ReturnStatement:
		f.value(s.JavaValue)
		return false
	case *statements.CustomStatement:
		if kind, label, ok := s.SourceTransferProtocol(); ok {
			if kind == "break" {
				f.breaks[label] = true
			} else {
				f.continues[label] = true
			}
			return false
		}
		if s.ThrownValue != nil {
			f.value(s.ThrownValue)
			return false
		}
	}
	for _, v := range statementHeadValues(st) {
		if !f.value(v) {
			return false
		}
	}
	return true
}
