package values

import (
	"slices"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLexicalMethodTargetAndLambdaHeader(t *testing.T) {
	const outer = "<V:Ljava/lang/Object;>Ljava/lang/Object;"
	const enclosing = "<M:TV;>(TM;)V"
	const header = "<T:Lp/Proc<-TM;>;>"
	ctx := &class_context.ClassContext{ClassSig: "Ljava/lang/Object;", CurrentMethodDesc: "(Lp/Proc;)Lp/Proc;",
		CurrentMethodSig: header + "(TT;)TT;", LexicalTypeParamSignatures: []string{"", enclosing, outer, outer}, TypeParams: []string{"T", "M", "V"}}
	before := slices.Clone(ctx.LexicalTypeParamSignatures)
	for _, suffix := range []string{"(TT;)TT;", "()", "()V"} {
		ctx.CurrentMethodSig = header + suffix
		if suffix != "(TT;)TT;" {
			ctx.FunctionName = "lambda$visit$0"
			ctx.CurrentMethodDesc = "(Ljava/lang/Object;I)V"
		}
		raw, args := expandReceiverReturnType(ctx, types.NewJavaTypeVariable("T"))
		if raw != "p.Proc" || len(args) != 1 || args[0].String(ctx) != "? super M" {
			t.Fatalf("%s yielded %q %v", suffix, raw, args)
		}
	}
	ctx.FunctionName = "ordinary"
	if currentMethodScopeAgrees(ctx) {
		t.Fatal("ordinary method accepted a different descriptor")
	}
	ctx.FunctionName = "lambda$visit$0"
	ctx.CurrentMethodSig = "<T:Lp/Proc<-TMissing;>;>()V"
	if currentMethodScopeAgrees(ctx) || !slices.Equal(before, ctx.LexicalTypeParamSignatures) {
		t.Fatal("invalid free variable or modified lexical environment")
	}
}

func TestNarrowInvocationArgumentsIncludingConstructorLiterals(t *testing.T) {
	ctx := &class_context.ClassContext{}
	for _, name := range []string{"accept", "<init>"} {
		mt, _ := types.ParseMethodDescriptor("(BSC)V")
		call := NewFunctionCallExpression(nil, &JavaClassMember{Name: "p.Test", Member: name, Description: "(BSC)V"}, mt.FunctionType())
		call.Arguments = []JavaValue{
			NewJavaLiteral(-1, types.NewJavaPrimer(types.JavaInteger)),
			NewJavaLiteral(0, types.NewJavaPrimer(types.JavaShort)),
			NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger)),
		}
		if got := call.ArgumentString(ctx); got != "(byte)(-1),(short)(0),(char)(1)" {
			t.Fatalf("%s(%s)", name, got)
		}
	}
}

func TestGenericFormalAcrossHierarchyAndAllocation(t *testing.T) {
	const desc = "(Ljava/lang/Object;)V"
	ctx := &class_context.ClassContext{ClassName: "p.Owner", TypeParams: []string{"V"},
		SiblingSuperTypes: func(n string) ([]string, bool) {
			if n == "p/Leaf" {
				return []string{"p/Middle"}, true
			}
			return nil, false
		},
		SiblingClassSig: func(n string) (string, map[string]string, bool) {
			switch n {
			case "p/Leaf":
				return "", nil, true
			case "p/Middle":
				return "Lp/Base<Ljava/lang/String;>;", nil, true
			case "p/TypedLeaf":
				return "<A:Ljava/lang/Object;>Lp/Intermediate<TA;>;", nil, true
			case "p/Intermediate":
				return "<B:Ljava/lang/Object;>Lp/Base<TB;>;", nil, true
			case "p/Base":
				return "<X:Ljava/lang/Object;>Ljava/lang/Object;", map[string]string{
					class_context.MethodDescKey("accept", desc): "(TX;)V",
					class_context.MethodDescKey("<init>", desc): "(TX;)V",
				}, true
			}
			return "", nil, false
		}}
	arg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("java.lang.Object"))
	ft, _ := types.ParseMethodDescriptor(desc)
	for _, row := range []struct {
		name, owner, want string
		receiver          JavaValue
	}{
		{"accept", "p.Leaf", "String", NewJavaRef(nil, nil, types.NewJavaClass("p.Leaf"))},
		{"accept", "p.TypedLeaf", "V", NewJavaRef(nil, nil, types.NewParameterizedType("p.TypedLeaf", []types.JavaType{types.NewJavaTypeVariable("V")}))},
		{"<init>", "p.Base", "V", &NewExpression{JavaType: types.NewParameterizedType("p.Base", []types.JavaType{types.NewJavaTypeVariable("V")})}},
	} {
		call := NewFunctionCallExpression(row.receiver, &JavaClassMember{Name: row.owner, Member: row.name, Description: desc}, ft.FunctionType())
		call.Arguments = []JavaValue{arg}
		call.IsSpecialInvoke = row.name == "<init>"
		if got := call.ArgumentString(ctx); !strings.Contains(got, "("+row.want+")") && !strings.Contains(got, "(java.lang."+row.want+")") {
			t.Fatalf("%s argument %q, want cast to %s", row.name, got, row.want)
		}
	}
}

func TestUnresolvedInheritedFormalPreservesConcreteArgument(t *testing.T) {
	ctx := &class_context.ClassContext{}
	ft, _ := types.ParseMethodDescriptor("(Lp/Base;)V")
	arg := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass("p.Child"))
	arg.IsParam = true
	call := NewFunctionCallExpression(NewJavaRef(nil, nil, types.NewJavaClass("p.Receiver")),
		&JavaClassMember{Name: "p.Receiver", Member: "accept", Description: "(Lp/Base;)V"}, ft.FunctionType())
	call.Kind, call.Arguments = InvokeVirtual, []JavaValue{arg}
	if got := call.ArgumentString(ctx); got != arg.String(ctx) {
		t.Fatalf("widened argument %q", got)
	}
	rival := "(Lp/Other;)V"
	ctx.InvocationMetadata = func(n string) (callbinding.Class, bool) {
		c := callbinding.Class{Name: n, Public: true, MembersComplete: true, ParentsComplete: true}
		switch n {
		case "p/Receiver":
			c.Methods = []callbinding.Method{{Name: "accept", Desc: call.Descriptor, Public: true}, {Name: "accept", Desc: rival, Public: true}}
		case "p/Child":
			c.Parents = []string{"p/Base"}
		case "p/Base", "p/Other", "java/lang/Object":
		default:
			return callbinding.Class{}, false
		}
		return c, true
	}
	if got := call.ArgumentString(ctx); got != arg.String(ctx) {
		t.Fatalf("inapplicable overload added an upcast: %s", got)
	}
	rival = "(Lp/Child;)V"
	if got := call.ArgumentString(ctx); !strings.Contains(got, "Base)") {
		t.Fatalf("lost descriptor pin for applicable overload: %s", got)
	}
}
