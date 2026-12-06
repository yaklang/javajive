package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestT21SimExprOpDivRemNeg(t *testing.T) {
	d := &Decompiler{}
	for _, tc := range []struct {
		name string
		op   int
		init []string
		want string
	}{
		{name: "idiv", op: OP_IDIV, init: []string{"a", "b"}, want: "(a / b)"},
		{name: "irem", op: OP_IREM, init: []string{"a", "b"}, want: "(a % b)"},
		{name: "ineg", op: OP_INEG, init: []string{"x"}, want: "(-x)"},
		{name: "ldiv", op: OP_LDIV, init: []string{"a", "b"}, want: "(a / b)"},
		{name: "dneg", op: OP_DNEG, init: []string{"x"}, want: "(-x)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stack := append([]string(nil), tc.init...)
			op := &OpCode{Instr: &Instruction{OpCode: tc.op}}
			if !simExprOp(d, op, &stack, nil) {
				t.Fatalf("simExprOp(%s) returned false", tc.name)
			}
			if len(stack) != 1 || stack[0] != tc.want {
				t.Fatalf("simExprOp(%s) stack = %v, want [%s]", tc.name, stack, tc.want)
			}
		})
	}
}

func TestT21RecoverNestedSubtypeRecordPatternWithGuard(t *testing.T) {
	cp := map[int]values.JavaValue{
		1: values.NewJavaClassValue(types.NewJavaClass("demo.Neg")),
		2: &values.JavaClassMember{Name: "demo/Neg", Member: "inner", Description: "()Ldemo/Expr;"},
		3: values.NewJavaClassValue(types.NewJavaClass("demo.Lit")),
		4: &values.JavaClassMember{Name: "demo/Lit", Member: "v", Description: "()I"},
		5: values.NewJavaLiteral(-2147483648, types.NewJavaPrimer(types.JavaInteger)),
		6: values.NewJavaLiteral(2147483647, types.NewJavaPrimer(types.JavaInteger)),
	}
	mkOp := func(off uint16, code int, data ...byte) *OpCode {
		return &OpCode{CurrentOffset: off, Instr: &Instruction{OpCode: code}, Data: data}
	}
	u16 := func(v int) []byte { return []byte{byte(v >> 8), byte(v)} }
	i16 := func(v int) []byte { return []byte{byte(int16(v) >> 8), byte(int16(v))} }

	ops := []*OpCode{
		mkOp(0, OP_ALOAD_1),
		mkOp(1, OP_CHECKCAST, u16(1)...),
		mkOp(4, OP_ASTORE, 5),
		mkOp(6, OP_ALOAD, 5),
		mkOp(8, OP_INVOKEVIRTUAL, u16(2)...),
		mkOp(11, OP_ASTORE, 8),
		mkOp(13, OP_ALOAD, 8),
		mkOp(15, OP_INSTANCEOF, u16(3)...),
		mkOp(18, OP_IFEQ, i16(28)...), // 18 + 28 = 46 (restart fail)
		mkOp(21, OP_ALOAD, 8),
		mkOp(23, OP_CHECKCAST, u16(3)...),
		mkOp(26, OP_ASTORE, 6),
		mkOp(28, OP_ALOAD, 6),
		mkOp(30, OP_INVOKEVIRTUAL, u16(4)...),
		mkOp(33, OP_ISTORE, 8),
		mkOp(35, OP_ILOAD, 8),
		mkOp(37, OP_ISTORE, 7),
		mkOp(39, OP_ILOAD, 7),
		mkOp(41, OP_LDC, 5),
		mkOp(43, OP_IF_ICMPEQ, i16(8)...), // 43 + 8 = 51 (arm body)
		mkOp(46, OP_ICONST_2),
		mkOp(47, OP_ISTORE_2),
		mkOp(48, OP_GOTO, i16(-48)...), // loopPC = 0
		mkOp(51, OP_LDC, 6),
		mkOp(53, OP_GOTO, i16(3)...), // mergePC = 56
		mkOp(56, OP_IRETURN),
	}
	byOff := map[int]*OpCode{}
	for _, op := range ops {
		byOff[int(op.CurrentOffset)] = op
	}
	d := &Decompiler{
		constantPoolGetter: func(idx int) values.JavaValue { return cp[idx] },
		RecordComponents: func(name string) ([]RecordComponent, bool) {
			switch name {
			case "demo.Neg":
				return []RecordComponent{{Name: "inner", Descriptor: "Ldemo/Expr;"}}, true
			case "demo.Lit":
				return []RecordComponent{{Name: "v", Descriptor: "I"}}, true
			default:
				return nil, false
			}
		},
	}

	body, guard, pattern, decon, ok := recoverTypeCase(d, byOff, 0, 56, 0, 2, 1, "demo.Neg", "n", 1, evalExprToGoto)
	if !ok || decon {
		t.Fatalf("recoverTypeCase failed: ok=%v decon=%v", ok, decon)
	}
	if pattern != "demo.Lit(int v)" {
		t.Fatalf("pattern = %q, want %q", pattern, "demo.Lit(int v)")
	}
	if guard != "(v) == (-2147483648)" {
		t.Fatalf("guard = %q, want %q", guard, "(v) == (-2147483648)")
	}
	if body != "2147483647" {
		t.Fatalf("body = %q, want %q", body, "2147483647")
	}
}
