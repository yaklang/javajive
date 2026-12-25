package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestFunctionalReturnArgumentTargetsSkippedWhenNonPolyArgPresent(t *testing.T) {
	collapseDesc := "(Ljava/util/function/Function;Ljava/util/function/BinaryOperator;)Lexample/Pipeline;"
	collapseSig := "<R:Ljava/lang/Object;>(Ljava/util/function/Function<TT;TR;>;Ljava/util/function/BinaryOperator<TR;>;)Lexample/Pipeline<TR;>;"
	ctx := &class_context.ClassContext{
		ClassName:       "example.Pipeline",
		ClassSig:        "<T:Ljava/lang/Object;>Ljava/lang/Object;",
		ClassTypeParams: []string{"T"},
		TypeParams:      []string{"T", "R", "A"},
		MethodSignatures: map[string]string{
			class_context.MethodSigKey("collapseInternal", 2): collapseSig,
		},
		MethodSignaturesByDesc: map[string]string{
			class_context.MethodDescKey("collapseInternal", collapseDesc): collapseSig,
		},
	}

	mt, err := types.ParseMethodDescriptor(collapseDesc)
	if err != nil {
		t.Fatal(err)
	}
	thisRef := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("example.Pipeline"))
	thisRef.IsThis = true
	fnRef := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.util.function.Function"))
	combDesc := "()Ljava/util/function/BinaryOperator;"
	combMT, _ := types.ParseMethodDescriptor(combDesc)
	nonPolyCall := values.NewFunctionCallExpression(
		values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.util.stream.Collector")),
		values.NewJavaClassMember("java.util.stream.Collector", "combiner", combDesc, combMT),
		combMT.FunctionType(),
	)
	nonPolyCall.Descriptor = combDesc

	call := values.NewFunctionCallExpression(thisRef, values.NewJavaClassMember("example.Pipeline", "collapseInternal", collapseDesc, mt), mt.FunctionType())
	call.Descriptor = collapseDesc
	call.Arguments = []values.JavaValue{fnRef, nonPolyCall}

	retOp := &OpCode{
		Instr:         InstrInfos[OP_ARETURN],
		CurrentOffset: 40,
		stackConsumed: []values.JavaValue{call},
	}
	d := &Decompiler{
		FunctionContext: ctx,
		FunctionType: &types.JavaFuncType{
			ReturnType: types.NewParameterizedType("example.Pipeline", []types.JavaType{types.NewJavaTypeVariable("R")}),
		},
		opCodes: []*OpCode{retOp},
	}

	uses := d.referenceUseConstraints()
	if got := uses[fnRef]; len(got) != 0 {
		t.Fatalf("non-poly sibling call should block return-derived target propagation onto fnRef, got %v", got)
	}
}
