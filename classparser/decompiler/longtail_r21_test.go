package decompiler

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR21EffectfulTernaryBeforeTryCatchAnchor(t *testing.T) {
	// Models:
	//   static String f(boolean flag, String s) {
	//       String preview = flag ? (s.length(), "short") : s; // effectful arm + astore_2 immediately before try!
	//       try {
	//           return preview.trim();
	//       } catch (RuntimeException e) {
	//           return preview;
	//       }
	//   }
	// Bytecode:
	//   0: iload_0
	//   1: ifeq 13        (+12 -> 13)
	//   4: aload_1
	//   5: invokevirtual #1 (String.length:()I)
	//   8: pop
	//   9: ldc #2         ("short")
	//  11: goto 14        (+3 -> 14)
	//  13: aload_1
	//  14: astore_2       <-- merge node AND IsTryCatchParent for try [15, 20)
	//  15: aload_2
	//  16: invokevirtual #3 (String.trim:()Ljava/lang/String;)
	//  19: areturn
	//  20: astore_3       <-- catch RuntimeException
	//  21: aload_2
	//  22: areturn
	code := []byte{
		core.OP_ILOAD_0,     // 0
		core.OP_IFEQ, 0, 13, // 1 -> 14
		core.OP_ALOAD_1,             // 4
		core.OP_INVOKEVIRTUAL, 0, 1, // 5 -> #1
		core.OP_POP,    // 8
		core.OP_LDC, 2, // 9 -> #2
		core.OP_GOTO, 0, 4, // 11 -> 15
		core.OP_ALOAD_1,             // 14
		core.OP_ASTORE_2,            // 15 (merge + try anchor)
		core.OP_ALOAD_2,             // 16 (try start)
		core.OP_INVOKEVIRTUAL, 0, 3, // 17 -> #3
		core.OP_ARETURN,  // 20
		core.OP_ASTORE_3, // 21 (handler)
		core.OP_ALOAD_2,  // 22
		core.OP_ARETURN,  // 23
	}
	lenType, _ := types.ParseMethodDescriptor("()I")
	trimType, _ := types.ParseMethodDescriptor("()Ljava/lang/String;")
	cp := func(id int) values.JavaValue {
		switch id {
		case 1:
			return &values.JavaClassMember{Name: "java.lang.String", Member: "length", Description: "()I", JavaType: lenType}
		case 2:
			return values.NewJavaLiteral("short", types.NewJavaPrimer(types.JavaString))
		case 3:
			return &values.JavaClassMember{Name: "java.lang.String", Member: "trim", Description: "()Ljava/lang/String;", JavaType: trimType}
		case 4:
			return values.NewJavaClassValue(types.NewJavaClass("java.lang.RuntimeException"))
		}
		return nil
	}
	d := core.NewDecompiler(code, cp)
	d.ConstantPoolLiteralGetter = cp
	d.SSATier = core.SSATier4AllMethods
	d.ExceptionTable = []*core.ExceptionTableEntry{
		{StartPc: 16, EndPc: 21, HandlerPc: 21, CatchType: 4},
	}
	ft, err := types.ParseMethodDescriptor("(ZLjava/lang/String;)Ljava/lang/String;")
	if err != nil {
		t.Fatalf("ParseMethodDescriptor: %v", err)
	}
	d.FunctionType = ft.FunctionType()
	d.FunctionContext.ClassName = "demo.TryAnchorPhi"
	d.FunctionContext.FunctionName = "f"
	d.FunctionContext.CurrentMethodDesc = "(ZLjava/lang/String;)Ljava/lang/String;"
	d.FunctionContext.IsStatic = true
	d.FunctionContext.FunctionType = d.FunctionType

	sts, err := ParseBytesCode(d)
	if err != nil {
		t.Fatalf("ParseBytesCode failed on effectful ternary immediately preceding try-catch: %v", err)
	}
	rendered := renderStatements(sts, d)
	if !strings.Contains(rendered, "try{") || !strings.Contains(rendered, "}catch") {
		t.Fatalf("expected structured try-catch after lowered ternary phi, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, ".trim()") || !strings.Contains(rendered, ".length()") {
		t.Fatalf("expected both arm effect and try body preserved, got:\n%s", rendered)
	}
}
