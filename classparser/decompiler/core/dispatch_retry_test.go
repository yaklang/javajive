package core_test

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler"
	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

func TestPerSiteRetryWithoutExceptionTable(t *testing.T) {
	d := core.NewDecompiler([]byte{
		core.OP_ILOAD_0, core.OP_IFEQ, 0, 6,
		core.OP_GOTO, 0, 9,
		core.OP_IINC, 0, 255, core.OP_GOTO, 0, 3,
		core.OP_ILOAD_0, core.OP_IFGT, 255, 249,
		core.OP_ILOAD_0, core.OP_IRETURN,
	}, nil)
	d.SSATier = core.SSATier4AllMethods
	d.FunctionContext.ClassName, d.FunctionContext.FunctionName = "Kernel", "run"
	d.FunctionContext.IsStatic, d.FunctionContext.CurrentMethodDesc = true, "(I)I"
	typ, err := types.ParseMethodDescriptor("(I)I")
	if err != nil {
		t.Fatal(err)
	}
	d.FunctionType = typ.FunctionType()
	d.Work = workbudget.New(nil, workbudget.Limits{})
	if err := d.ParseSourceCode(); err != nil {
		t.Fatal(err)
	}
	retry, err := d.PreparePerSiteStructuringAttempt()
	if err != nil {
		t.Fatal(err)
	}
	in := retry.StructuringInput()
	if in == nil || !in.PerSite || in.Normal == nil || in.MissingTryBody != nil || retry.RootNode == d.RootNode || retry.Work != d.Work {
		t.Fatal("expected fresh normal-edge projection under the original budget")
	}
	if _, err := decompiler.ParseBytesCode(retry); err != nil {
		t.Fatal(err)
	}
}
