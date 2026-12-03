package values

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// JLS 8.4.8 / 4.5.2: `class C extends B` with `class B extends A<String>` makes
// A's formal T denote String inside C, even though neither C nor B declares a
// type parameter. A `super.m(x)` therefore binds m's erased parameter to String.
// The binding must come from the generic ancestry, not from C's own Signature,
// which is absent for a non-generic class.
func TestSuperCallResolvesParamThroughNonGenericSubclass(t *testing.T) {
	const desc = "(Ljava/lang/Object;)V"
	sigs := map[string]struct {
		classSig string
		methods  map[string]string
	}{
		"proof/Mid":  {classSig: "Lproof/Base<Ljava/lang/String;>;", methods: map[string]string{}},
		"proof/Base": {classSig: "<T:Ljava/lang/Object;>Ljava/lang/Object;", methods: map[string]string{class_context.MethodDescKey("m", desc): "(TT;)V"}},
	}
	ctx := &class_context.ClassContext{ClassName: "proof.Sub", SupperClassName: "proof/Mid"}
	ctx.SiblingClassSig = func(n string) (string, map[string]string, bool) {
		s, ok := sigs[n]
		return s.classSig, s.methods, ok
	}
	this := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("proof.Sub"))
	this.IsThis = true
	arg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))
	arg.Id.SetName("x")
	mt, _ := types.ParseMethodDescriptor(desc)
	call := &FunctionCallExpression{
		Object: this, ClassName: "proof.Mid", FunctionName: "m", Descriptor: desc, FuncType: mt.FunctionType(),
		Kind: InvokeSpecial, IsSpecialInvoke: true, Arguments: []JavaValue{arg},
	}
	got := call.resolvedParamType(0, ctx)
	if got == nil || got.String(&class_context.ClassContext{}) != "String" && got.String(&class_context.ClassContext{}) != "java.lang.String" {
		t.Fatalf("super.m(Object) param resolved to %v, want String", got)
	}
}
