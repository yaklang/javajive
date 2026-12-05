package typesolve

import (
	"slices"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssalower"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestCatchEntryLowerBoundsSurviveStackPhi(t *testing.T) {
	const io = "java/io/IOException"
	const sub = "java/io/FileNotFoundException"
	code := []byte{
		core.OP_INVOKESTATIC, 0, 1, core.OP_INVOKESTATIC, 0, 1, core.OP_ACONST_NULL, core.OP_ARETURN,
		core.OP_ASTORE_0, core.OP_ICONST_0, core.OP_IFEQ, 0, 7,
		core.OP_INVOKESTATIC, 0, 2, core.OP_ASTORE_0, core.OP_ALOAD_0, core.OP_ARETURN,
	}
	for _, row := range []struct {
		name    string
		catches []uint16
		head    string
		lower   []string
	}{
		{"single", []uint16{3}, io, []string{io}},
		{"union", []uint16{3, 4}, "java/lang/Exception", []string{io, "java/lang/RuntimeException"}},
		{"catch all", []uint16{3, 0}, "java/lang/Throwable", []string{"java/lang/Throwable"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			var handlers []*core.ExceptionTableEntry
			for _, cp := range row.catches {
				handlers = append(handlers, &core.ExceptionTableEntry{StartPc: 0, EndPc: 6, HandlerPc: 8, CatchType: cp})
			}
			d := core.NewDecompiler(code, func(cp int) values.JavaValue {
				switch cp {
				case 1:
					return &values.JavaClassMember{Name: "p/Action", Member: "run", Description: "()V"}
				case 2:
					return &values.JavaClassMember{Name: "p/Action", Member: "other", Description: "()L" + sub + ";"}
				case 3:
					return values.NewJavaClassValue(types.NewJavaClass("java.io.IOException"))
				case 4:
					return values.NewJavaClassValue(types.NewJavaClass("java.lang.RuntimeException"))
				}
				return nil
			})
			ir, err := methodir.BuildFromBytes(code, handlers, methodir.MethodMeta{ClassName: "p/Test", Name: "run", Descriptor: "()Ljava/lang/Throwable;", IsStatic: true}, d)
			if err != nil {
				t.Fatal(err)
			}
			fn, err := ssabuild.Build(ir, ssabuild.Options{})
			if err != nil {
				t.Fatal(err)
			}
			p, err := ssalower.DestroyCoalesced(fn)
			if err != nil {
				t.Fatal(err)
			}
			param := record(t, p, 8)
			if param.Uses[0].Kind != ssabuild.OriginPhi || param.Before.Stack[0].Class != row.head {
				t.Fatalf("handler origin %v, stack %v", param.Uses, param.Before.Stack)
			}
			s, err := SolveWithOptions(p, Options{Hierarchy: testHierarchy{sub: class(io)}})
			if err != nil {
				t.Fatal(err)
			}
			catch := s.Webs[web(t, p, param.Uses[0])]
			result := s.Webs[web(t, p, record(t, p, 18).Uses[0])]
			for _, name := range row.lower {
				if !slices.Contains(catch.LowerClasses, name) || !slices.Contains(result.LowerClasses, name) {
					t.Fatalf("missing %s: handler %v, result %v", name, catch, result)
				}
			}
			if !slices.Contains(result.LowerClasses, sub) || result.ResolvedClass != row.head {
				t.Fatalf("result %+v", result)
			}
		})
	}
}

func TestArithmeticStoreNarrowingKeepsComputationalInt(t *testing.T) {
	for _, op := range []byte{core.OP_IADD, core.OP_ISUB, core.OP_IMUL, core.OP_IDIV, core.OP_IREM,
		core.OP_ISHL, core.OP_ISHR, core.OP_IUSHR, core.OP_IAND, core.OP_IOR, core.OP_IXOR} {
		p := build(t, []byte{core.OP_ALOAD_0, core.OP_ICONST_0, core.OP_ILOAD_1, core.OP_ICONST_1, op, core.OP_BASTORE, core.OP_RETURN}, "([BI)V")
		expectInt(t, solve(t, p), web(t, p, record(t, p, 4).Results[0]), IntInt)
	}
	p := build(t, []byte{core.OP_ALOAD_0, core.OP_ICONST_0, core.OP_ILOAD_1, core.OP_ICONST_1, core.OP_ISHL, core.OP_I2B, core.OP_BASTORE, core.OP_RETURN}, "([BI)V")
	s := solve(t, p)
	expectInt(t, s, web(t, p, record(t, p, 4).Results[0]), IntInt)
	expectInt(t, s, web(t, p, record(t, p, 5).Results[0]), IntByte)
}
