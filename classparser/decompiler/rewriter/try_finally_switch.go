package rewriter

import (
	"slices"

	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// An internal integral switch retains its selector, case order, fall-through
// and every original statement. Only its effect domain is queried. A sealed
// unlabeled break has no operands and exits the closest retained switch.
// Returns, labels, continues, nested loops and handler scopes need their own
// exit/cleanup certificates and remain outside this permission.
func (p *finallyProof) internalSwitchCovered(root *statements.SwitchStatement, covered func(int) bool) bool {
	return p.checkInternalSwitchCovered(root, covered, false)
}

// internalSwitchCoveredWithScopes extends internalSwitchCovered for
// finallyProof.block to also certify labeled switches, internal loops (with
// breaks/continues targeting only those internal loops), and internal
// try-catch blocks whose handler entries and bodies remain strictly inside
// the protected domain.
func (p *finallyProof) internalSwitchCoveredWithScopes(root *statements.SwitchStatement, covered func(int) bool) bool {
	return p.checkInternalSwitchCovered(root, covered, true)
}

func (p *finallyProof) checkInternalSwitchCovered(root *statements.SwitchStatement, covered func(int) bool, allowInternalScopes bool) bool {
	active := map[statements.Statement]bool{}
	var switchLabels []string
	var block func([]statements.Statement, int) bool
	var selection func(*statements.SwitchStatement, int) bool
	selection = func(sw *statements.SwitchStatement, depth int) bool {
		if sw == nil || (!allowInternalScopes && sw.Label != "") || sw.Value == nil || sw.Value.Type() == nil || len(sw.Cases) > 64 || depth > 24 || !finallyCoveredValue(sw.Value, covered) {
			return false
		}
		typ, known := sw.Value.Type().RawType().(*types.JavaPrimer)
		if !known || typ == nil {
			return false
		}
		switch typ.Name {
		case types.JavaByte, types.JavaChar, types.JavaShort, types.JavaInteger:
		default:
			return false
		}
		if sw.Label != "" {
			switchLabels = append(switchLabels, sw.Label)
			defer func() {
				switchLabels = switchLabels[:len(switchLabels)-1]
			}()
		}
		keys, defaults := map[int]bool{}, 0
		for _, arm := range sw.Cases {
			if arm == nil {
				return false
			}
			if arm.IsDefault {
				defaults++
				if defaults > 1 {
					return false
				}
			} else {
				if arm.IntValue < -1<<31 || arm.IntValue > 1<<31-1 || keys[arm.IntValue] {
					return false
				}
				keys[arm.IntValue] = true
			}
			if !block(arm.Body, depth+1) {
				return false
			}
		}
		return true
	}
	block = func(body []statements.Statement, depth int) bool {
		if depth > 24 {
			return false
		}
		for _, st := range finallyWithoutEnd(body) {
			p.remaining--
			if p.remaining < 0 || st == nil || active[st] {
				return false
			}
			active[st] = true
			valid := false
			switch x := st.(type) {
			case *statements.AssignStatement:
				valid = finallyCoveredAssignment(x, covered)
			case *statements.ExpressionStatement:
				valid = x != nil && finallyCoveredValue(x.Expression, covered)
			case *values.JavaExpression:
				valid = x != nil && (x.Op == values.INC || x.Op == values.DEC) && finallyCoveredValue(x, covered)
			case *statements.SourceAssertionStatement:
				condition, call, pc, known := x.SourceAssertionProtocol()
				valid = known && covered(pc) && finallyCoveredValue(condition, covered) && finallyCoveredValue(call, covered)
			case *statements.IfStatement:
				valid = x != nil && finallyCoveredValue(x.Condition, covered) && block(x.IfBody, depth+1) && block(x.ElseBody, depth+1)
			case *statements.SwitchStatement:
				valid = selection(x, depth+1)
			case *statements.DoWhileStatement:
				if allowInternalScopes && x != nil && finallyCoveredValue(x.ConditionValue, covered) {
					p.loopDepth++
					if x.Label != "" {
						p.loopLabels = append(p.loopLabels, x.Label)
					}
					valid = block(x.Body, depth+1)
					p.loopDepth--
					if x.Label != "" {
						p.loopLabels = p.loopLabels[:len(p.loopLabels)-1]
					}
				}
			case *statements.WhileStatement:
				if allowInternalScopes && x != nil && finallyCoveredValue(x.ConditionValue, covered) {
					p.loopDepth++
					valid = block(x.Body, depth+1)
					p.loopDepth--
				}
			case *statements.ForStatement:
				if allowInternalScopes && x != nil && x.Condition != nil && x.Condition.Callback == nil && finallyCoveredValue(x.Condition.Condition, covered) &&
					finallyLoopPartCovered(x.InitVar, covered) && finallyLoopPartCovered(x.EndExp, covered) {
					p.loopDepth++
					valid = block(x.SubStatements, depth+1)
					p.loopDepth--
				}
			case *statements.TryCatchStatement:
				if allowInternalScopes && x != nil && len(x.Exception) > 0 && len(x.Exception) == len(x.CatchBodies) && len(x.Handlers) == len(x.Exception) &&
					block(x.TryBody, depth+1) {
					allCovered := true
					for j, handler := range x.Handlers {
						if !covered(handler.EntryPC) || !block(x.CatchBodies[j], depth+1) {
							allCovered = false
							break
						}
					}
					valid = allCovered
				}
			case *statements.CustomStatement:
				if kind, label, known := x.SourceTransferProtocol(); known {
					if !allowInternalScopes {
						valid = kind == "break" && label == ""
					} else if kind == "break" {
						valid = label == "" || slices.Contains(switchLabels, label) || (p.loopDepth > 0 && slices.Contains(p.loopLabels, label))
					} else if kind == "continue" {
						valid = p.loopDepth > 0 && (label == "" || slices.Contains(p.loopLabels, label))
					}
				} else if allowInternalScopes && x != nil && x.ThrownValue == nil && p.loopDepth > 0 &&
					((x.Name == "break" || x.Name == "continue") || ((x.LoopTransferKind == "break" || x.LoopTransferKind == "continue") && x.LoopTargetLabel != "" && slices.Contains(p.loopLabels, x.LoopTargetLabel))) {
					valid = true
				} else if operand, known := x.SourceThrowOperand(); known {
					valid = x.HasOriginPC && covered(x.OriginPC) && finallyCoveredValue(operand, covered)
				}
			}
			delete(active, st)
			if !valid {
				return false
			}
		}
		return true
	}
	return selection(root, 0)
}
