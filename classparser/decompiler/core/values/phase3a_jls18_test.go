package values

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

func phase3aRef(name string, typ types.JavaType) *JavaRef {
	id := utils.NewRootVariableId()
	id.SetName(name)
	return NewJavaRef(id, nil, typ)
}

func TestPhase3APolyFunctionalTarget(t *testing.T) {
	const desc = "(ILjava/util/function/Function;Ljava/lang/Object;Ljava/util/function/Function;)Ljava/lang/Object;"
	const sig = "<C:Ljava/lang/Object;T:Ljava/lang/Object;>(ILjava/util/function/Function<-Ljava/lang/Integer;+TT;>;TC;Ljava/util/function/Function<[TT;TC;>;)TC;"
	for _, word := range []string{"I", "[Lp/Interface;", "Ljava/lang/Object;", "Ljava/lang/String;", "Ljava/lang/Class;", "Lp/Concrete;"} {
		t.Run(word, func(t *testing.T) {
			desc := "(" + word + ")V"
			ft, _ := types.ParseMethodDescriptor(desc)
			call := &FunctionCallExpression{IsStatic: true, ClassName: "p.Factory", FunctionName: "make", Descriptor: desc, FuncType: ft.FunctionType()}
			ctx := &class_context.ClassContext{
				SiblingClassSig: func(string) (string, map[string]string, bool) {
					t.Fatal("scanned signatures for a non-interface descriptor")
					return "", nil, false
				},
				InvocationMetadata: func(owner string) (callbinding.Class, bool) {
					return callbinding.Class{Name: owner}, owner == "p/Concrete"
				},
			}
			if got := call.FunctionalTargetParamType(0, ctx); got != nil {
				t.Fatalf("non-interface target = %v", got)
			}
		})
	}
	for _, retained := range []bool{false, true} {
		for _, tc := range []struct {
			name  string
			index int
			want  string
		}{
			{"array witness", 1, "Function<? super Integer, ? extends String>"},
			{"wildcard witness", 3, "Function<String[], R>"},
			{"unbound array", 1, ""},
			{"conflicting bare", 1, ""},
			{"incompatible declared bound", 1, ""},
			{"wrong signature return", 1, ""},
			{"budget", 1, ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := &class_context.ClassContext{ClassName: "p.Factories", ClassSig: "<R:Ljava/lang/Object;>Ljava/lang/Object;", ClassTypeParams: []string{"R"}, TypeParams: []string{"R"}, RetainUnprovedSource: retained}
				original := sig
				if tc.name == "wrong signature return" {
					original = strings.TrimSuffix(sig, "TC;") + "Ljava/lang/String;"
				}
				ctx.MethodSignaturesByDesc = map[string]string{class_context.MethodDescKey("tabulate", desc): original}
				if tc.name == "budget" {
					ctx.Work = workbudget.New(nil, workbudget.Limits{MaxGraphScans: 1})
				}
				ft, _ := types.ParseMethodDescriptor(desc)
				c := &FunctionCallExpression{IsStatic: true, Kind: InvokeStatic, ClassName: ctx.ClassName, FunctionName: "tabulate", Descriptor: desc, FuncType: ft.FunctionType()}
				first := phase3aRef("first", ft.FunctionType().ParamTypes[1])
				first.WebDeclType = types.ParseSignature("Ljava/util/function/Function<-Ljava/lang/Integer;+Ljava/lang/String;>;")
				seed := phase3aRef("seed", ft.FunctionType().ParamTypes[2])
				seed.WebDeclType = types.NewJavaTypeVariable("R")
				last := phase3aRef("last", ft.FunctionType().ParamTypes[3])
				last.WebDeclType = types.ParseSignature("Ljava/util/function/Function<[Ljava/lang/String;TR;>;")
				if tc.name == "unbound array" {
					last.WebDeclType = nil
				}
				if tc.name == "conflicting bare" {
					seed = phase3aRef("other", types.NewJavaClass("java.lang.Integer"))
				}
				c.Arguments = []JavaValue{NewJavaLiteral(3, ft.FunctionType().ParamTypes[0]), first, seed, last}
				if tc.name == "incompatible declared bound" {
					const boundDesc = "(Ljava/util/function/Function;Ljava/util/List;)Ljava/util/List;"
					const boundSig = "<T:Ljava/lang/Number;>(Ljava/util/function/Function<TT;TT;>;Ljava/util/List<TT;>;)Ljava/util/List<TT;>;"
					const returnDesc = "(Ljava/util/function/Function;)Ljava/util/List;"
					const returnSig = "<T:Ljava/lang/Number;>(Ljava/util/function/Function<TT;TT;>;)Ljava/util/List<TT;>;"
					ctx.MethodSignaturesByDesc[class_context.MethodDescKey("tabulate", boundDesc)] = boundSig
					ctx.MethodSignaturesByDesc[class_context.MethodDescKey("tabulate", returnDesc)] = returnSig
					ft, _ := types.ParseMethodDescriptor(boundDesc)
					c.Descriptor, c.FuncType = boundDesc, ft.FunctionType()
					bad := types.ParseSignature("Ljava/util/List<Ljava/lang/String;>;")
					good := types.ParseSignature("Ljava/util/List<Ljava/lang/Number;>;")
					c.Arguments = []JavaValue{phase3aRef("poly", c.FuncType.ParamTypes[0]), phase3aRef("witness", bad)}
					if got := c.FunctionalTargetParamType(0, ctx); got != nil {
						t.Fatalf("retained=%t: List<String> established target %v for T extends Number", retained, got)
					}
					c.Arguments[1] = phase3aRef("witness", good)
					if got := c.FunctionalTargetParamType(0, ctx); got == nil || got.String(ctx) != "Function<Number, Number>" {
						t.Fatalf("retained=%t: List<Number> established target %v", retained, got)
					}
					ft, _ = types.ParseMethodDescriptor(returnDesc)
					c.Descriptor, c.FuncType, c.Arguments = returnDesc, ft.FunctionType(), c.Arguments[:1]
					if got := c.FunctionalReturnArgumentTargets(bad, ctx); got != nil {
						t.Fatalf("retained=%t: List<String> established return argument targets %v for T extends Number", retained, got)
					}
					if got := c.FunctionalReturnArgumentTargets(good, ctx); got[0] == nil || got[0].String(ctx) != "Function<Number, Number>" {
						t.Fatalf("retained=%t: List<Number> established return argument targets %v", retained, got)
					}
					return
				}
				c.Arguments[tc.index] = phase3aRef("poly", ft.FunctionType().ParamTypes[tc.index])
				got := c.FunctionalTargetParamType(tc.index, ctx)
				if got == nil && tc.want != "" || got != nil && got.String(ctx) != tc.want {
					t.Fatalf("retained=%t: target=%v want %q", retained, got, tc.want)
				}
			})
		}
	}
}

func TestPhase3AFBoundedReceiver(t *testing.T) {
	const classSig = "<T:Lp/Bound<TT;>;>Ljava/lang/Object;"
	t.Run("method signature without descriptor", func(t *testing.T) {
		ctx := &class_context.ClassContext{ClassSig: classSig, TypeParams: []string{"T"}}
		tv := types.NewJavaTypeVariable("T")
		ctx.CurrentMethodSig = "<T:Lp/Other<TT;>;>()V"
		if raw, _ := expandReceiverReturnType(ctx, tv); raw != "p.Other" {
			t.Fatalf("valid method signature yields receiver %q", raw)
		}
		ctx.CurrentMethodSig = "<T:Lp/Other<TT;>;>INVALID"
		if raw, _ := expandReceiverReturnType(ctx, tv); raw != "" {
			t.Fatalf("malformed method signature yields receiver %q", raw)
		}
	})
	for _, retained := range []bool{false, true} {
		for _, tc := range []struct{ name, method, desc, want string }{
			{"class", "(TT;)V", "(Lp/Bound;)V", "p.Bound"},
			{"method shadows class", "<T:Lp/Other<TT;>;>(TT;)V", "(Lp/Other;)V", "p.Other"},
			{"nonrecursive shadow", "<T:Ljava/lang/Object;>(TT;)V", "(Ljava/lang/Object;)V", ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := &class_context.ClassContext{ClassSig: classSig, CurrentMethodSig: tc.method, CurrentMethodDesc: tc.desc, TypeParams: []string{"T"}, ClassTypeParams: []string{"T"}, RetainUnprovedSource: retained}
				ft, _ := types.ParseMethodDescriptor(tc.desc)
				ref := phase3aRef("parameter", ft.FunctionType().ParamTypes[0])
				ref.IsParam = true
				ref.MarkOriginalParameter(1)
				call := &FunctionCallExpression{Object: ref}
				raw, args := call.ReceiverParamTypeArgs(ctx)
				if raw != tc.want || raw != "" && (len(args) != 1 || args[0].String(ctx) != "T") {
					t.Fatalf("retained=%t: receiver=(%q, %v)", retained, raw, args)
				}
			})
		}
	}
	t.Run("field array element", func(t *testing.T) {
		ctx := &class_context.ClassContext{
			ClassName: "p.Owner", ClassSig: classSig, TypeParams: []string{"T"},
			ClassTypeParams: []string{"T"}, FieldTypeVars: map[string]string{"elements": "T[]"},
		}
		self := phase3aRef("this", types.NewJavaClass(ctx.ClassName))
		self.IsThis = true
		field := &RefMember{Object: self, Member: "elements", JavaType: types.ParseSignature("[Lp/Bound;")}
		call := &FunctionCallExpression{Object: &JavaArrayMember{Object: field}}
		if raw, args := call.ReceiverParamTypeArgs(ctx); raw != "p.Bound" || len(args) != 1 || args[0].String(ctx) != "T" {
			t.Fatalf("field array element receiver = (%q, %v)", raw, args)
		}
	})
}

func TestPhase3AFieldReceiverChain(t *testing.T) {
	const desc = "()Ljava/lang/Object;"
	for _, retained := range []bool{false, true} {
		for _, tc := range []struct{ name, sig, want string }{
			{"self type", "()TE;", "p.Bound"},
			{"method shadows receiver", "<E:Ljava/lang/Object;>()TE;", ""},
			{"wrong return erasure", "()Ljava/lang/String;", ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := &class_context.ClassContext{ClassName: "p.Owner", ClassSig: "<T:Lp/Bound<TT;>;>Ljava/lang/Object;", TypeParams: []string{"T"}, ClassTypeParams: []string{"T"}, RetainUnprovedSource: retained, FieldSignatures: map[string]string{"box": "Lp/Box<TT;>;"}}
				ctx.SiblingClassSig = func(name string) (string, map[string]string, bool) {
					return "<E:Ljava/lang/Object;>Ljava/lang/Object;", map[string]string{class_context.MethodDescKey("get", desc): tc.sig}, name == "p/Box"
				}
				this := phase3aRef("this", types.NewJavaClass(ctx.ClassName))
				this.IsThis = true
				field := &RefMember{Object: this, Member: "box", JavaType: types.NewJavaClass("p.Box")}
				ft, _ := types.ParseMethodDescriptor(desc)
				get := &FunctionCallExpression{ClassName: "p.Box", Object: field, FunctionName: "get", Descriptor: desc, FuncType: ft.FunctionType(), Kind: InvokeVirtual}
				call := &FunctionCallExpression{Object: get}
				raw, args := call.ReceiverParamTypeArgs(ctx)
				if raw != tc.want || raw != "" && (len(args) != 1 || args[0].String(ctx) != "T") {
					t.Fatalf("retained=%t: receiver=(%q, %v)", retained, raw, args)
				}
			})
		}
	}
}

func TestPhase3AFormalLocalNestedCall(t *testing.T) {
	for _, retained := range []bool{false, true} {
		for _, tc := range []struct {
			name, descriptor string
			want             bool
		}{
			{"assignable", "()Ljava/lang/Integer;", true},
			{"result mismatch", "()Ljava/lang/Object;", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				call, ctx, _, _ := widenedLocalResultFixture()
				ctx.RetainUnprovedSource = retained
				ctx.CurrentMethodSig = "<T:Ljava/lang/Number;>()Ljava/lang/Number;"
				ft, _ := types.ParseMethodDescriptor("()Ljava/lang/Integer;")
				call.Arguments[0] = &FunctionCallExpression{IsStatic: true, Kind: InvokeStatic, ClassName: "p.Values", FunctionName: "get", Descriptor: tc.descriptor, FuncType: ft.FunctionType()}
				witness := phase3aRef("witness", types.NewJavaClass("java.lang.Class"))
				witness.WebDeclType = call.Arguments[1].Type()
				call.Arguments[1] = witness
				result := call.SourceFormalLocalResult(ctx, types.NewJavaClass("java.lang.Number"))
				if (result != nil) != tc.want || result != nil && result.String(ctx) != "T" {
					t.Fatalf("retained=%t: result=%v", retained, result)
				}
			})
		}
	}
}

func TestPhase3ACheckcastWitness(t *testing.T) {
	const desc = "()Ljava/lang/Object;"
	for _, retained := range []bool{false, true} {
		for _, tc := range []struct {
			name                    string
			original, binding, want bool
		}{
			{"original", true, false, true}, {"binding", true, true, false}, {"synthetic", false, false, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := &class_context.ClassContext{RetainUnprovedSource: retained, TypeParams: []string{"T"}, CurrentMethodSig: "<T:Ljava/lang/Number;>()V", CurrentMethodDesc: "()V"}
				ctx.SiblingClassSig = func(name string) (string, map[string]string, bool) {
					return "<E:Ljava/lang/Object;>Ljava/lang/Object;", map[string]string{class_context.MethodDescKey("get", desc): "()TE;"}, name == "p/Box"
				}
				ft, _ := types.ParseMethodDescriptor(desc)
				call := &FunctionCallExpression{Object: phase3aRef("box", types.ParseSignature("Lp/Box<TT;>;")), ClassName: "p.Box", Kind: InvokeVirtual, FunctionName: "get", Descriptor: desc, FuncType: ft.FunctionType()}
				cast := &CastExpression{Value: call, TargetType: types.NewJavaClass("java.lang.Number"), OriginalCheckCast: tc.original, Binding: tc.binding}
				query := newReceiverTypeQuery()
				got := provedSourceValueTypeQuery(ctx, cast, query)
				if (got != nil) != tc.want || got != nil && got.String(ctx) != "T" {
					t.Fatalf("retained=%t: cast witness=%v", retained, got)
				}
				if again := provedCastTypeVar(ctx, cast, query); again != got || cast.typeVarView != nil {
					t.Fatalf("retained=%t: repeated cast witness=%v, AST view=%v", retained, again, cast.typeVarView)
				}
				if tc.want {
					if got := cast.String(ctx); got != "(box.get())" || cast.typeVarView != nil {
						t.Fatalf("retained=%t: rendered cast=%q, AST view=%v", retained, got, cast.typeVarView)
					}
				}
			})
		}
	}
}

func TestPhase3ACaptureIsolation(t *testing.T) {
	for _, retained := range []bool{false, true} {
		for _, tc := range []struct {
			name, variance string
			project        bool
		}{
			{"upper", "extends", true}, {"unbounded", "", true}, {"lower", "super", false},
			{"null", "extends", false}, {"descriptor mismatch", "extends", false},
			{"incomplete family", "extends", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				inner, ctx, classes, _, methods := erasedInvocationFixture()
				ctx.RetainUnprovedSource = retained
				const desc = "(Lexample/Item;Z)Lexample/Item;"
				const sig = "(TE;Z)TE;"
				ft, _ := types.ParseMethodDescriptor(desc)
				inner.Descriptor, inner.FuncType, inner.ClassName = desc, ft.FunctionType(), "example.Owner"
				w := &types.JavaWildcardType{Variant: tc.variance}
				if tc.variance != "" {
					w.Bound = types.NewJavaClass("example.Specific")
				}
				inner.Object = phase3aRef("owner", types.NewParameterizedType(inner.ClassName, []types.JavaType{w}))
				owner := classes["example/Owner"]
				owner.MembersComplete = tc.name != "incomplete family"
				owner.Methods = []callbinding.Method{{Name: inner.FunctionName, Desc: desc, Public: true, Generic: true, Signature: sig}}
				classes[owner.Name] = owner
				methods[owner.Name] = map[string]string{class_context.MethodDescKey(inner.FunctionName, desc): sig}
				if tc.name == "descriptor mismatch" {
					methods[owner.Name][class_context.MethodDescKey(inner.FunctionName, desc)] = "(TE;Z)Ljava/lang/String;"
				}
				if tc.name == "null" {
					inner.Arguments[0] = NewOriginalNullLiteral(3)
				}
				const sink = "(Ljava/lang/Object;)V"
				st, _ := types.ParseMethodDescriptor(sink)
				outer := &FunctionCallExpression{IsStatic: true, Kind: InvokeStatic, ClassName: "example.Sink", FunctionName: "accept", Descriptor: sink, FuncType: st.FunctionType(), Arguments: []JavaValue{inner}}
				got := outer.renderArgAt(0, ctx)
				if projected := strings.Contains(got, "((example.Owner)(owner))"); projected != tc.project {
					t.Fatalf("retained=%t: projected=%t, argument=%s", retained, projected, got)
				}
				if tc.project {
					planned, ok := inner.PlanErasedClassResultUse(ctx)
					if !ok || got != planned.String(ctx) {
						t.Fatal("argument differs from proved erased view")
					}
				}
			})
		}
	}
}

func TestPhase3AExternalLowerBound(t *testing.T) {
	const descriptor = "(Ljava/lang/Object;Ljava/lang/Object;)Ljava/lang/Object;"
	for _, retained := range []bool{false, true} {
		for _, tc := range []struct {
			name string
			cast bool
		}{
			{"second input", true}, {"assignable bound", true}, {"unproved narrowing", false},
			{"already typed", false}, {"known owner", false}, {"null", false}, {"wrong arity", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := &class_context.ClassContext{TypeParams: []string{"T"}, ClassSig: "<T:Ljava/lang/Object;>Ljava/lang/Object;", RetainUnprovedSource: retained}
				if tc.name == "assignable bound" {
					ctx.ClassSig = "<T:Ljava/lang/Number;>Ljava/lang/Object;"
					ctx.InvocationMetadata = func(name string) (callbinding.Class, bool) {
						return callbinding.Class{Name: name, Parents: []string{"java/lang/Number"}}, name == "java/lang/Integer"
					}
				}
				if tc.name == "unproved narrowing" {
					ctx.ClassSig = "<T:Ljava/lang/String;>Ljava/lang/Object;"
				}
				if tc.name == "known owner" {
					ctx.InvocationMetadata = func(name string) (callbinding.Class, bool) { return callbinding.Class{Name: name}, true }
				}
				ft, _ := types.ParseMethodDescriptor(descriptor)
				object := ft.FunctionType().ReturnType
				args := []types.JavaType{object, &types.JavaWildcardType{Variant: "super", Bound: types.NewJavaTypeVariable("T")}, object}
				if tc.name == "wrong arity" {
					args = args[:2]
				}
				value := phase3aRef("value", object)
				first := phase3aRef("first", object)
				if tc.name == "assignable bound" {
					value = phase3aRef("value", types.NewJavaClass("java.lang.Integer"))
				}
				if tc.name == "already typed" {
					value.WebDeclType = types.NewJavaTypeVariable("T")
				}
				call := &FunctionCallExpression{Object: phase3aRef("sink", types.NewParameterizedType("p.External", args)), Kind: InvokeInterface, ClassName: "p.External", FunctionName: "apply", Descriptor: descriptor, FuncType: ft.FunctionType(), Arguments: []JavaValue{first, value}}
				if tc.name == "null" {
					call.Arguments[1] = NewOriginalNullLiteral(3)
				}
				got := call.renderArgAt(1, ctx)
				wantCast := retained && tc.cast
				if (got == "(T)(value)") != wantCast {
					t.Fatalf("retained=%t: argument=%q want cast=%t", retained, got, wantCast)
				}
				if got := call.renderArgAt(0, ctx); got != "first" {
					t.Fatalf("first argument=%q", got)
				}
			})
		}
	}
}
