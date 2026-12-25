package decompiler

import (
	"errors"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/classparser/decompiler/rewriter"
)

func renderStatements(sts []statements.Statement, d *core.Decompiler) string {
	var params []*values.JavaRef
	for _, p := range d.Params {
		if r, ok := p.(*values.JavaRef); ok && r != nil {
			params = append(params, r)
		}
	}
	rewriter.RewriteVar(&sts, len(params), params, d.FunctionContext)
	var sb strings.Builder
	for _, st := range sts {
		sb.WriteString(st.String(d.FunctionContext))
		sb.WriteByte('\n')
	}
	return sb.String()
}

func TestPerSiteCheckcastInsideTryEmitsCastBeforeUse(t *testing.T) {
	// Irreducible 2-entry loop with a non-inlined OP_CHECKCAST inside a try block:
	//   static String castLoop(Object x, int flag)
	// CP: #1 = class java/lang/String
	//   0: iload_1
	//   1: ifne 12          (enter cycle at PC 12 -> irreducible with PC 18 -> 4)
	//   4: aload_0          (L1)
	//   5: checkcast #1     (try [4, 12) -> handler 22)
	//   8: astore_2
	//   9: aload_2
	//  10: areturn
	//  11: nop
	//  12: aload_0          (L2)
	//  13: ifnull 20
	//  16: iinc 1, -1
	//  19: goto 4           (back-edge to L1: 4 - 19 = -15 = 0xfff1)
	//  20: aconst_null
	//  21: areturn
	//  22: astore_3         (catch Throwable)
	//  23: aconst_null
	//  24: areturn
	code := []byte{
		core.OP_ILOAD_1,     // 0
		core.OP_IFNE, 0, 11, // 1 -> 12
		core.OP_ALOAD_0,         // 4
		core.OP_CHECKCAST, 0, 1, // 5 -> #1 String
		core.OP_ASTORE_2,      // 8
		core.OP_ALOAD_2,       // 9
		core.OP_ARETURN,       // 10
		core.OP_NOP,           // 11
		core.OP_ALOAD_0,       // 12
		core.OP_IFNULL, 0, 10, // 13 -> 23 (13+10=23)
		core.OP_IINC, 1, 0xff, // 16
		core.OP_GOTO, 0xff, 0xf1, // 19 -> 4
		core.OP_NOP,         // 22 (pad to 23)
		core.OP_ACONST_NULL, // 23
		core.OP_ARETURN,     // 24
		core.OP_ASTORE_3,    // 25 (catch handler)
		core.OP_ACONST_NULL, // 26
		core.OP_ARETURN,     // 27
	}
	cp := func(id int) values.JavaValue {
		if id == 1 {
			return values.NewJavaClassValue(types.NewJavaClass("java.lang.String"))
		}
		return nil
	}
	d := core.NewDecompiler(code, cp)
	d.SSATier = core.SSATier4AllMethods
	d.ExceptionTable = []*core.ExceptionTableEntry{
		{StartPc: 4, EndPc: 11, HandlerPc: 25, CatchType: 0},
	}
	ft, err := types.ParseMethodDescriptor("(Ljava/lang/Object;I)Ljava/lang/String;")
	if err != nil {
		t.Fatalf("ParseMethodDescriptor: %v", err)
	}
	d.FunctionType = ft.FunctionType()
	d.FunctionContext.ClassName = "pkg.CheckcastTry"
	d.FunctionContext.FunctionName = "castLoop"
	d.FunctionContext.CurrentMethodDesc = "(Ljava/lang/Object;I)Ljava/lang/String;"
	d.FunctionContext.IsStatic = true
	d.FunctionContext.FunctionType = d.FunctionType

	if err := d.ParseSourceCode(); err != nil {
		t.Fatalf("ParseSourceCode: %v", err)
	}
	retry, err := d.PreparePerSiteStructuringAttempt()
	if err != nil {
		t.Fatalf("PreparePerSiteStructuringAttempt: %v", err)
	}
	sts, err := ParseBytesCode(retry)
	if err != nil {
		t.Fatalf("ParseBytesCode(per-site): %v", err)
	}
	rendered := renderStatements(sts, retry)
	if strings.Contains(rendered, "var-1") {
		t.Fatalf("rendered code contains unnumbered var-1:\n%s", rendered)
	}
	// Verify the cast inside try does not copy an unassigned temporary before the cast.
	tryIdx := strings.Index(rendered, "try{")
	castIdx := strings.Index(rendered, "(String)")
	if tryIdx < 0 || castIdx < 0 || castIdx < tryIdx {
		t.Fatalf("expected cast inside try block, got:\n%s", rendered)
	}
	// Between `try{` and `(String)`, there must be no earlier `= var` reading a null-initialized temp.
	between := rendered[tryIdx:castIdx]
	if strings.Count(between, ";") > 0 {
		t.Fatalf("unexpected statement before checkcast inside try (pre-cast snapshot leak):\n%s", rendered)
	}
}

func TestPerSiteForwardedAllocationClosureAndMoveWebSync(t *testing.T) {
	// Register-VM multi-copy forwarded uninitialized allocation inside an irreducible
	// loop whose initialized object feeds a MoveWeb across the merge edge:
	//   static IllegalStateException make(int flag)
	// CP: #1 = class java/lang/IllegalStateException
	//     #2 = method java/lang/IllegalStateException.<init>:(Ljava/lang/String;)V
	//     #3 = string "bad"
	//   0: aconst_null      (PC 0)
	//   1: astore_1         (PC 1 - seed local 1 so both paths define it)
	//   2: iload_0          (PC 2)
	//   3: ifne 20          (PC 3 -> 20, delta +17)
	//   6: new #1           (PC 6)
	//   9: astore_1         (PC 9)
	//  10: aload_1          (PC 10)
	//  11: astore_2         (PC 11 - second copy in closure)
	//  12: ldc #3           (PC 12)
	//  14: astore_3         (PC 14 - pure local arg)
	//  15: aload_2          (PC 15)
	//  16: aload_3          (PC 16)
	//  17: invokespecial #2 (PC 17)
	//  20: iload_0          (PC 20)
	//  21: ifeq 30          (PC 21 -> 30, delta +9)
	//  24: iconst_0         (PC 24)
	//  25: istore_0         (PC 25)
	//  26: goto 6           (PC 26 -> 6: 6-26 = -20 = 0xffec)
	//  29: nop              (PC 29)
	//  30: aload_1          (PC 30)
	//  31: areturn          (PC 31)
	code := []byte{
		core.OP_ACONST_NULL, // 0
		core.OP_ASTORE_1,    // 1
		core.OP_ILOAD_0,     // 2
		core.OP_IFNE, 0, 17, // 3 -> 20
		core.OP_NEW, 0, 1, // 6
		core.OP_ASTORE_1, // 9
		core.OP_ALOAD_1,  // 10
		core.OP_ASTORE_2, // 11
		core.OP_LDC, 3,   // 12
		core.OP_ASTORE_3,            // 14
		core.OP_ALOAD_2,             // 15
		core.OP_ALOAD_3,             // 16
		core.OP_INVOKESPECIAL, 0, 2, // 17
		core.OP_ILOAD_0,    // 20
		core.OP_IFEQ, 0, 9, // 21 -> 30
		core.OP_ICONST_0,         // 24
		core.OP_ISTORE_0,         // 25
		core.OP_GOTO, 0xff, 0xec, // 26 -> 6
		core.OP_NOP,     // 29
		core.OP_ALOAD_1, // 30
		core.OP_ARETURN, // 31
	}
	iseType := types.NewJavaClass("java.lang.IllegalStateException")
	ctorFT, _ := types.ParseMethodDescriptor("(Ljava/lang/String;)V")
	cp := func(id int) values.JavaValue {
		switch id {
		case 1:
			return values.NewJavaClassValue(iseType)
		case 2:
			return &values.JavaClassMember{
				Name:        "java/lang/IllegalStateException",
				Member:      "<init>",
				Description: "(Ljava/lang/String;)V",
				JavaType:    ctorFT,
			}
		case 3:
			return values.NewJavaLiteral("bad", types.NewJavaPrimer(types.JavaString))
		default:
			return nil
		}
	}
	// Must succeed in BOTH strict Precision (retain=false) and RetainUnprovedSource (retain=true)!
	for _, retain := range []bool{false, true} {
		d := core.NewDecompiler(code, cp)
		d.ConstantPoolLiteralGetter = cp
		d.RetainUnprovedSource = retain
		d.SSATier = core.SSATier4AllMethods
		ft, err := types.ParseMethodDescriptor("(I)Ljava/lang/IllegalStateException;")
		if err != nil {
			t.Fatalf("ParseMethodDescriptor: %v", err)
		}
		d.FunctionType = ft.FunctionType()
		d.FunctionContext.ClassName = "pkg.MultiCopyAlloc"
		d.FunctionContext.FunctionName = "make"
		d.FunctionContext.CurrentMethodDesc = "(I)Ljava/lang/IllegalStateException;"
		d.FunctionContext.IsStatic = true
		d.FunctionContext.FunctionType = d.FunctionType
		d.FunctionContext.RetainUnprovedSource = retain

		if err := d.ParseSourceCode(); err != nil {
			t.Fatalf("retain=%v ParseSourceCode: %v", retain, err)
		}
		retry, err := d.PreparePerSiteStructuringAttempt()
		if err != nil {
			t.Fatalf("retain=%v PreparePerSiteStructuringAttempt: %v", retain, err)
		}
		sts, err := ParseBytesCode(retry)
		if err != nil {
			t.Fatalf("retain=%v ParseBytesCode: %v", retain, err)
		}
		rendered := renderStatements(sts, retry)
		if !strings.Contains(rendered, "new IllegalStateException") {
			t.Fatalf("retain=%v expected new IllegalStateException, got:\n%s", retain, rendered)
		}
		if strings.Contains(rendered, "var-1") {
			t.Fatalf("retain=%v rendered unnumbered var-1:\n%s", retain, rendered)
		}
	}
}

func TestPerSiteRetainUnprovedSourceDeferredBranchAllocationAndExternalCatch(t *testing.T) {
	// Branching argument prep (Elvis-style `a != null ? a : "fallback"`) between
	// `new IllegalStateException; astore_2` and `aload_2; invokespecial <init>`,
	// plus an unresolved external exception type paired with catch-all.
	// Strict Precision must reject; RetainUnprovedSource must accept cleanly.
	//   static IllegalStateException build(String a, int flag)
	// CP: #1 = class java/lang/IllegalStateException
	//     #2 = method java/lang/IllegalStateException.<init>:(Ljava/lang/String;)V
	//     #3 = string "fallback"
	//     #4 = class ext/pkg/UnknownExternalException
	code := []byte{
		core.OP_ILOAD_1,     // 0
		core.OP_IFNE, 0, 22, // 1 -> 23
		core.OP_NEW, 0, 1, // 4
		core.OP_ASTORE_2,        // 7
		core.OP_ALOAD_0,         // 8
		core.OP_IFNONNULL, 0, 6, // 9 -> 15
		core.OP_LDC, 3, // 12
		core.OP_ASTORE_0,            // 14
		core.OP_ALOAD_2,             // 15
		core.OP_ALOAD_0,             // 16
		core.OP_INVOKESPECIAL, 0, 2, // 17
		core.OP_ALOAD_2,          // 20
		core.OP_ARETURN,          // 21
		core.OP_NOP,              // 22
		core.OP_ICONST_0,         // 23
		core.OP_ISTORE_1,         // 24
		core.OP_GOTO, 0xff, 0xeb, // 25 -> 4 (4-25=-21=0xffeb)
		core.OP_ASTORE_3,    // 28 (catch ext/pkg/UnknownExternalException)
		core.OP_ACONST_NULL, // 29
		core.OP_ARETURN,     // 30
		core.OP_ASTORE_3,    // 31 (catch-all)
		core.OP_ACONST_NULL, // 32
		core.OP_ARETURN,     // 33
	}
	iseType := types.NewJavaClass("java.lang.IllegalStateException")
	extExType := types.NewJavaClass("ext.pkg.UnknownExternalException")
	ctorFT, _ := types.ParseMethodDescriptor("(Ljava/lang/String;)V")
	cp := func(id int) values.JavaValue {
		switch id {
		case 1:
			return values.NewJavaClassValue(iseType)
		case 2:
			return &values.JavaClassMember{
				Name:        "java/lang/IllegalStateException",
				Member:      "<init>",
				Description: "(Ljava/lang/String;)V",
				JavaType:    ctorFT,
			}
		case 3:
			return values.NewJavaLiteral("fallback", types.NewJavaPrimer(types.JavaString))
		case 4:
			return values.NewJavaClassValue(extExType)
		default:
			return nil
		}
	}
	run := func(retain bool) (string, error) {
		d := core.NewDecompiler(code, cp)
		d.ConstantPoolLiteralGetter = cp
		d.RetainUnprovedSource = retain
		d.SSATier = core.SSATier4AllMethods
		d.ExceptionTable = []*core.ExceptionTableEntry{
			{StartPc: 4, EndPc: 20, HandlerPc: 28, CatchType: 4},
			{StartPc: 4, EndPc: 20, HandlerPc: 31, CatchType: 0},
		}
		ft, err := types.ParseMethodDescriptor("(Ljava/lang/String;I)Ljava/lang/IllegalStateException;")
		if err != nil {
			t.Fatalf("ParseMethodDescriptor: %v", err)
		}
		d.FunctionType = ft.FunctionType()
		d.FunctionContext.ClassName = "pkg.DeferredElvis"
		d.FunctionContext.FunctionName = "build"
		d.FunctionContext.CurrentMethodDesc = "(Ljava/lang/String;I)Ljava/lang/IllegalStateException;"
		d.FunctionContext.IsStatic = true
		d.FunctionContext.FunctionType = d.FunctionType
		d.FunctionContext.RetainUnprovedSource = retain
		if err := d.ParseSourceCode(); err != nil {
			return "", err
		}
		retry, err := d.PreparePerSiteStructuringAttempt()
		if err != nil {
			return "", err
		}
		sts, err := ParseBytesCode(retry)
		if err != nil {
			return "", err
		}
		return renderStatements(sts, retry), nil
	}

	if _, err := run(false); err == nil {
		t.Fatal("strict Precision mode unexpectedly admitted unproved external catch / branching deferred allocation")
	}
	rendered, err := run(true)
	if err != nil {
		t.Fatalf("RetainUnprovedSource mode failed: %v", err)
	}
	if !strings.Contains(rendered, "new IllegalStateException") || !strings.Contains(rendered, "UnknownExternalException") {
		t.Fatalf("unexpected rendered output:\n%s", rendered)
	}
	if strings.Contains(rendered, "var-1") {
		t.Fatalf("rendered unnumbered var-1:\n%s", rendered)
	}
}

func TestForwardRegionAndStatementCFGDispatchErrorTypes(t *testing.T) {
	fwd := &rewriter.ForwardRegionStructuringError{Reason: "forward region has 3 normal continuations"}
	if fwd.Error() != "forward region has 3 normal continuations" {
		t.Fatalf("ForwardRegionStructuringError.Error() = %q", fwd.Error())
	}
	var asFwd *rewriter.ForwardRegionStructuringError
	if !errors.As(fwd, &asFwd) {
		t.Fatal("errors.As failed for ForwardRegionStructuringError")
	}
	cfgErr := &rewriter.StatementCFGDispatchError{Reason: "statement CFG lacks semantic irreducibility witness"}
	if cfgErr.Error() != "statement CFG lacks semantic irreducibility witness" {
		t.Fatalf("StatementCFGDispatchError.Error() = %q", cfgErr.Error())
	}
	var asCFG *rewriter.StatementCFGDispatchError
	if !errors.As(cfgErr, &asCFG) {
		t.Fatal("errors.As failed for StatementCFGDispatchError")
	}
}
