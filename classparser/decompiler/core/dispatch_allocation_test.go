package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestDispatchAllocationLocalOperations(t *testing.T) {
	typ := types.NewJavaPrimer(types.JavaInteger)
	local := values.NewJavaRef(utils.NewRootVariableId(), nil, typ)
	one := values.NewJavaLiteral(1, typ)
	allocation := &values.NewExpression{}
	for _, tc := range []struct {
		name      string
		op        int
		input     values.JavaValue
		statement statements.Statement
		want      bool
	}{
		{"store", OP_ISTORE_1, one, &statements.AssignStatement{LeftValue: local, JavaValue: one}, true},
		{"increment", OP_IINC, nil, values.NewBinaryExpression(local, one, values.INC, typ), true},
		{"elided identity store", OP_ASTORE_1, allocation, nil, false},
		{"hidden identity store", OP_ASTORE_1, one, &statements.AssignStatement{LeftValue: local, JavaValue: values.NewSlotValue(allocation, typ)}, false},
		{"nonlocal write", OP_ISTORE_1, one, &statements.AssignStatement{LeftValue: &values.RefMember{}, JavaValue: one}, false},
		{"opaque operation", OP_ISTORE_1, one, &statements.CustomStatement{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := &OpCode{Instr: InstrInfos[tc.op], stackConsumed: []values.JavaValue{tc.input}}
			var ops []statements.Statement
			if tc.statement != nil {
				ops = append(ops, tc.statement)
			}
			if got := allocationLocalOperations(n, ops, allocation); got != tc.want {
				t.Fatalf("accepted = %v", got)
			}
		})
	}
}
