package values

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestInvariantInvocationReturnConflictUsesEqualityConstraints(t *testing.T) {
	for _, test := range []struct {
		name, descriptor, signature, operand string
		conflict                             bool
	}{
		{"bare lower bound", "(Ljava/lang/Object;)Lp/Cell;", "<T:Ljava/lang/Object;>(TT;)Lp/Cell<TT;>;", "Ljava/lang/String;", false},
		{"covariant array formal", "([Ljava/lang/Object;)Lp/Cell;", "<T:Ljava/lang/Object;>([TT;)Lp/Cell<TT;>;", "[Ljava/lang/String;", false},
		{"invariant equality", "(Lp/Input;)Lp/Cell;", "<T:Ljava/lang/Object;>(Lp/Input<TT;>;)Lp/Cell<TT;>;", "Lp/Input<Ljava/lang/String;>;", true},
		{"array of invariant generic", "([Lp/Input;)Lp/Cell;", "<T:Ljava/lang/Object;>([Lp/Input<TT;>;)Lp/Cell<TT;>;", "[Lp/Input<Ljava/lang/String;>;", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := &class_context.ClassContext{}
			ctx.InvocationMetadata = func(owner string) (callbinding.Class, bool) {
				return callbinding.Class{
					Name: owner, MembersComplete: true, ParentsComplete: true,
					Methods: []callbinding.Method{{Name: "produce", Desc: test.descriptor, Signature: test.signature, Public: true, Static: true, Generic: true}},
				}, owner == "p/Producer"
			}
			descriptor, err := types.ParseMethodDescriptor(test.descriptor)
			if err != nil {
				t.Fatal(err)
			}
			call := &FunctionCallExpression{
				ClassName: "p.Producer", FunctionName: "produce", Kind: InvokeStatic, IsStatic: true,
				Descriptor: test.descriptor, FuncType: descriptor.FunctionType(), HasOriginPC: true,
				Arguments: []JavaValue{phase3aRef("input", types.ParseSignature(test.operand))},
			}
			if got := call.SourceInvocationResultType(ctx); got == nil {
				t.Fatal("missing standalone invocation result")
			}
			target := types.ParseSignature("Lp/Cell<Ljava/lang/Object;>;")
			if got := call.HasInvariantInvocationReturnConflict(ctx, target); got != test.conflict {
				t.Fatalf("return conflict = %t, want %t", got, test.conflict)
			}
		})
	}
}
