package decompiler

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR26ForcedStackPhiLoopAndInnerTryRecovery(t *testing.T) {
	// Bytecode modelling `boolean checkAll(int n)`:
	//   0: iload_0
	//   1: ifgt 8
	//   4: iconst_1
	//   5: goto 25
	//   8: iconst_0
	//   9: istore_1
	//  10: iload_1
	//  11: iload_0
	//  12: if_icmpge 24
	//  15: iload_1
	//  16: iconst_3
	//  17: if_icmpne 22
	//  20: iconst_0
	//  21: goto 25
	//  22: iinc 1, 1  (22..24 -> adjust offsets below)
	code := []byte{
		core.OP_ILOAD_0,    // 0
		core.OP_IFGT, 0, 7, // 1..3 -> 8
		core.OP_ICONST_1,    // 4
		core.OP_GOTO, 0, 23, // 5..7 -> 28
		core.OP_ICONST_0,         // 8
		core.OP_ISTORE_1,         // 9
		core.OP_ILOAD_1,          // 10 (loop header)
		core.OP_ILOAD_0,          // 11
		core.OP_IF_ICMPGE, 0, 16, // 12..14 -> 28? No, 12+15 = 27!
		core.OP_ILOAD_1,         // 15
		core.OP_ICONST_3,        // 16
		core.OP_IF_ICMPNE, 0, 7, // 17..19 -> 24
		core.OP_ICONST_0,   // 20
		core.OP_GOTO, 0, 7, // 21..23 -> 28
		core.OP_IINC, 1, 1, // 24..26
		core.OP_ICONST_1, // 27
		core.OP_IRETURN,  // 28
	}
	// Replace PC 24..26 backedge: let's add goto 10 at 27..29, iconst_1 at 30, ireturn at 31.
	loopJoinCode := []byte{
		core.OP_ILOAD_0,    // 0
		core.OP_IFGT, 0, 7, // 1..3 -> 8
		core.OP_ICONST_1,    // 4
		core.OP_GOTO, 0, 26, // 5..7 -> 31
		core.OP_ICONST_0,         // 8
		core.OP_ISTORE_1,         // 9
		core.OP_ILOAD_1,          // 10 (loop header)
		core.OP_ILOAD_0,          // 11
		core.OP_IF_ICMPGE, 0, 18, // 12..14 -> 30
		core.OP_ILOAD_1,         // 15
		core.OP_ICONST_3,        // 16
		core.OP_IF_ICMPNE, 0, 7, // 17..19 -> 24
		core.OP_ICONST_0,    // 20
		core.OP_GOTO, 0, 10, // 21..23 -> 31
		core.OP_IINC, 1, 1, // 24..26
		core.OP_GOTO, 0xff, 0xef, // 27..29 -> 10 (-17)
		core.OP_ICONST_1, // 30
		core.OP_IRETURN,  // 31
	}
	_ = code

	d := core.NewDecompiler(loopJoinCode, nil)
	d.FunctionContext.IsStatic = true
	d.FunctionContext.FunctionName = "checkAll"
	d.FunctionContext.CurrentMethodDesc = "(I)Z"
	d.FunctionType = types.NewJavaFuncType("checkAll", []types.JavaType{types.NewJavaPrimer(types.JavaInteger)}, types.NewJavaPrimer(types.JavaBoolean))

	sts, err := ParseBytesCode(d)
	if err != nil {
		t.Fatalf("ParseBytesCode failed on loop-backed boolean stack join: %v", err)
	}
	if len(sts) == 0 {
		t.Fatal("expected non-empty decompiled statements")
	}
	var sb strings.Builder
	ctx := &class_context.ClassContext{}
	for _, st := range sts {
		sb.WriteString(st.String(ctx))
		sb.WriteByte('\n')
	}
	rendered := sb.String()
	if strings.Contains(rendered, "undecompilable") || !strings.Contains(rendered, "return") {
		t.Fatalf("unexpected rendered loop-backed boolean join:\n%s", rendered)
	}
}
