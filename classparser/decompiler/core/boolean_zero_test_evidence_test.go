package core_test

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler"
	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func parseSourceLocals(t *testing.T, code []byte, desc string, configure ...func(*core.Decompiler)) *core.ActiveSSAPlan {
	t.Helper()
	d := core.NewDecompiler(code, nil)
	d.FunctionContext.ClassName = "Probe"
	d.FunctionContext.FunctionName = "run"
	d.FunctionContext.CurrentMethodDesc = desc
	d.FunctionContext.IsStatic = true
	ft, err := types.ParseMethodDescriptor(desc)
	if err != nil {
		t.Fatal(err)
	}
	d.FunctionType = ft.FunctionType()
	for _, setup := range configure {
		setup(d)
	}
	if _, err := decompiler.ParseBytesCode(d); err != nil {
		t.Fatal(err)
	}
	if d.ActiveSSA == nil {
		t.Fatal("missing SSA projection")
	}
	return d.ActiveSSA
}

func TestZeroTestAndIncrementKeepNumericDeclaration(t *testing.T) {
	for _, branch := range []byte{core.OP_IFEQ, core.OP_IFNE} {
		for _, inc := range [][]byte{nil, {core.OP_IINC, 0, 1}, {core.OP_WIDE, core.OP_IINC, 0, 0, 0, 1}} {
			code := []byte{core.OP_ICONST_1, core.OP_ISTORE_0, core.OP_ILOAD_0, branch, 0, byte(3 + len(inc))}
			code = append(code, inc...)
			code = append(code, core.OP_ILOAD_0, core.OP_IRETURN)
			p := parseSourceLocals(t, code, "()I")
			r := p.LocalBindingAt(1)
			if r == nil || r != p.LocalBindingAt(2) || r != p.LocalBindingAt(uint16(len(code)-2)) || r.WebDeclType == nil || r.WebDeclType.RawType().(*types.JavaPrimer).Name != types.JavaInteger {
				t.Fatalf("lost integer binding for %x", code)
			}
		}
	}
}
