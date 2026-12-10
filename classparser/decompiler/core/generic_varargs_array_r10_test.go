package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestGenericStaticVarargsArrayInline(t *testing.T) {
	for _, scenario := range []string{"unique generic varargs", "non-varargs generic", "competing overload", "bridge method", "instance method"} {
		t.Run(scenario, func(t *testing.T) {
			d, call, ref, array, all, _, metadata := ordinaryArrayPacketFixture()
			metadata.Methods[0].Generic = true
			metadata.Methods[0].Signature = "<T:Ljava/lang/Object;>([TT;)Ljava/util/List<TT;>;"
			metadata.Methods[0].Varargs = true
			switch scenario {
			case "non-varargs generic":
				metadata.Methods[0].Varargs = false
			case "competing overload":
				metadata.Methods = append(metadata.Methods, callbinding.Method{
					Name: "consume", Desc: "(Ljava/lang/Object;)Ljava/lang/Object;", Static: true,
				})
			case "bridge method":
				metadata.Methods[0].Bridge = true
			case "instance method":
				metadata.Methods[0].Static = false
				call.IsStatic = false
				call.Kind = values.InvokeVirtual
				all[9].Instr.OpCode = OP_INVOKEVIRTUAL
			}

			// ordinaryInvocationArraySourceView must remain false for generic declarations.
			if d.ordinaryInvocationArraySourceView(call, all[9]) {
				t.Fatal("ordinaryInvocationArraySourceView must stay false for generic declarations")
			}

			want := scenario == "unique generic varargs"
			if got := d.genericStaticVarargsArraySourceView(call, all[9]); got != want {
				t.Fatalf("genericStaticVarargsArraySourceView=%v want=%v", got, want)
			}

			d.RegisterNestedBranchArrayCalls()
			inlined := d.InlinePrivateBranchArrayDefinitions()
			if want {
				if inlined != 1 || call.Arguments[0] != array {
					t.Fatalf("expected array to be inlined into unique generic varargs call (inlined=%d)", inlined)
				}
			} else if inlined != 0 || call.Arguments[0] != ref {
				t.Fatalf("expected non-eligible scenario %q not to inline (inlined=%d)", scenario, inlined)
			}
		})
	}
}

func TestGenericStaticVarargsRejectsPrimitiveArray(t *testing.T) {
	d, call, _, _, all, _, metadata := ordinaryArrayPacketFixture()
	intArr := types.NewJavaArrayType(types.NewJavaPrimer(types.JavaInteger))
	call.Descriptor = "([I)Ljava/lang/Object;"
	call.FuncType.ParamTypes = []types.JavaType{intArr}
	metadata.Methods[0].Desc = call.Descriptor
	metadata.Methods[0].Varargs = true
	if d.genericStaticVarargsArraySourceView(call, all[9]) {
		t.Fatal("genericStaticVarargsArraySourceView must reject primitive array descriptor")
	}
}
