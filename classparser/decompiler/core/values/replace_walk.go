package values

import "github.com/yaklang/javajive/classparser/decompiler/core/utils"

// maxReplaceVisits is the number of nodes one top-level ReplaceVar may touch.
// A binary tree of distinct ternaries is exponential in depth; a depth cap
// still visits 2^depth nodes. Threading a per-walk counter avoids both
// exponential traversals and runtime goroutine lookups.
const maxReplaceVisits = 10000

type budgetedReplaceVar interface {
	replaceVarBudget(oldId, newId *utils.VariableId, visits *int)
}

func replaceVarChild(v JavaValue, oldId, newId *utils.VariableId, visits *int) {
	if isNilJavaValue(v) {
		return
	}
	if visits != nil {
		if *visits >= maxReplaceVisits {
			return
		}
		*visits++
	}
	if br, ok := v.(budgetedReplaceVar); ok {
		br.replaceVarBudget(oldId, newId, visits)
		return
	}
	v.ReplaceVar(oldId, newId)
}
