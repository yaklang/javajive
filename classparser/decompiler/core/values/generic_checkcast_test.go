package values

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestParameterizedCheckCastRequiresMatchingDenotableType(t *testing.T) {
	const descriptor = "()Ljava/lang/Object;"
	fn, err := types.ParseMethodDescriptor(descriptor)
	if err != nil {
		t.Fatal(err)
	}
	ctx := &class_context.ClassContext{TypeParams: []string{"V"}}
	ctx.InvocationMetadata = func(owner string) (callbinding.Class, bool) {
		return callbinding.Class{
			Name: owner, IsInterface: true, MembersComplete: true, ParentsComplete: true,
			Signature: "<E:Ljava/lang/Object;>Ljava/lang/Object;",
			Methods:   []callbinding.Method{{Name: "read", Desc: descriptor, Signature: "()TE;", Public: true}},
		}, owner == "p/Sequence"
	}
	for _, test := range []struct {
		name, receiver, check string
		want                  string
	}{
		{"matching", "Lp/Sequence<Lp/Cell<TV;>;>;", "p.Cell", "Cell<V>"},
		{"raw", "Lp/Sequence;", "p.Cell", ""},
		{"foreign formal", "Lp/Sequence<Lp/Cell<TW;>;>;", "p.Cell", ""},
		{"different erasure", "Lp/Sequence<Lp/Cell<TV;>;>;", "p.Other", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			call := &FunctionCallExpression{
				ClassName: "p.Sequence", FunctionName: "read", Kind: InvokeInterface,
				Descriptor: descriptor, FuncType: fn.FunctionType(), HasOriginPC: true,
				Object: phase3aRef("input", types.ParseSignature(test.receiver)),
			}
			target := types.NewJavaClass(test.check)
			cast := &CastExpression{
				OriginalCheckCast: true, originalCheckCastDescriptor: bindingType(target),
				TargetType: target, Value: call,
			}
			result := cast.parameterizedCheckCast(ctx, newReceiverTypeQuery())
			var got string
			if result != nil {
				got = result.String(ctx)
			}
			if got != test.want {
				t.Fatalf("cast view = %q, want %q", got, test.want)
			}
		})
	}
}
