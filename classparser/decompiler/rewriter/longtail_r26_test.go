package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR26ForwardMethodExitInDomainUnprotectedReturnHole(t *testing.T) {
	end := core.NewNode(statements.NewMiddleStatement("end", nil))
	end.Id = 99

	// Protected interval [10, 50) U [51, 80), leaving PC 50 (void return) in an ExceptionTable hole.
	covered := func(pc int) bool {
		return (pc >= 10 && pc < 50) || (pc >= 51 && pc < 80)
	}

	voidRet := statements.NewReturnStatement(nil)
	voidRet.OriginPC, voidRet.HasOriginPC = 50, true
	voidNode := core.NewNode(voidRet)
	voidNode.OriginPC, voidNode.HasOriginPC = 50, true
	voidNode.AddNext(end)

	if !forwardMethodExitInDomain(voidNode, covered) {
		t.Fatal("void ReturnStatement in ExceptionTable hole must be accepted by forwardMethodExitInDomain")
	}

	// ReturnStatement with pure literal/covered value at unprotected return PC 50 -> accepted.
	litRet := statements.NewReturnStatement(values.NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger)))
	litRet.OriginPC, litRet.HasOriginPC = 50, true
	litNode := core.NewNode(litRet)
	litNode.OriginPC, litNode.HasOriginPC = 50, true
	litNode.AddNext(end)
	if !forwardMethodExitInDomain(litNode, covered) {
		t.Fatal("literal ReturnStatement in ExceptionTable hole must be accepted by forwardMethodExitInDomain")
	}

	// ReturnStatement whose folded invocation call originates outside coveredPC (PC 50) -> MUST be rejected.
	retType := types.NewJavaPrimer(types.JavaInteger)
	fnType := types.NewJavaFuncType("()I", nil, retType)
	uncoveredCall := values.NewFunctionCallExpression(
		values.NewJavaLiteral("Helper", types.NewJavaClass("Helper")),
		values.NewJavaClassMember("Helper", "compute", "()I", retType),
		fnType,
	)
	uncoveredCall.OriginPC, uncoveredCall.HasOriginPC = 50, true
	callRet := statements.NewReturnStatement(uncoveredCall)
	callRet.OriginPC, callRet.HasOriginPC = 50, true
	callNode := core.NewNode(callRet)
	callNode.OriginPC, callNode.HasOriginPC = 50, true
	callNode.AddNext(end)
	if forwardMethodExitInDomain(callNode, covered) {
		t.Fatal("ReturnStatement with uncovered throwing invocation must be rejected by forwardMethodExitInDomain")
	}

	// Unprotected athrow at PC 50 throws at its own PC and MUST be rejected when PC 50 is uncovered.
	throwSt := statements.NewThrowStatement(values.NewJavaLiteral(nil, types.NewJavaClass("java.lang.RuntimeException")))
	throwSt.OriginPC, throwSt.HasOriginPC = 50, true
	throwNode := core.NewNode(throwSt)
	throwNode.OriginPC, throwNode.HasOriginPC = 50, true
	throwNode.AddNext(end)
	if forwardMethodExitInDomain(throwNode, covered) {
		t.Fatal("unprotected athrow outside handler domain must be rejected by forwardMethodExitInDomain")
	}
	throwSt.OriginPC = 40
	throwNode.OriginPC = 40
	if !forwardMethodExitInDomain(throwNode, covered) {
		t.Fatal("protected athrow inside handler domain must be accepted by forwardMethodExitInDomain")
	}
}
