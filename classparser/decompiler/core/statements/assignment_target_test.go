package statements

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestGenericArrayFactoryAssignmentTarget(t *testing.T) {
	const formals = "<K:Ljava/lang/Object;V:Ljava/lang/Object;>"
	const result = "[Ljava/util/List<Ljava/util/Map$Entry<TK;TV;>;>;"
	const descriptor = "(I)[Ljava/util/List;"
	const owner = "Buckets"
	signature := formals + "(I)" + result
	ctx := &class_context.ClassContext{ClassName: owner, ClassSig: formals + "Ljava/lang/Object;", TypeParams: []string{"K", "V"}}
	ctx.InvocationMetadata = func(n string) (callbinding.Class, bool) {
		if n != owner {
			return callbinding.Class{}, false
		}
		return callbinding.Class{Name: owner, Signature: ctx.ClassSig, MembersComplete: true, ParentsComplete: true,
			Methods: []callbinding.Method{{Name: "makeBuckets", Desc: descriptor, Signature: signature, Static: true, Generic: true, AccessFlagsKnown: true, AccessFlags: 0x000a}}}, true
	}
	target := types.ParseSignature(result)
	fn, err := types.ParseMethodDescriptor(descriptor)
	if err != nil {
		t.Fatal(err)
	}
	arg := values.NewJavaRef(utils.NewRootVariableId(), nil, fn.FunctionType().ParamTypes[0])
	arg.Id.SetName("cap")
	call := &values.FunctionCallExpression{ClassName: owner, FunctionName: "makeBuckets", Descriptor: descriptor,
		Object: values.NewJavaClassValue(types.NewJavaClass(owner)), FuncType: fn.FunctionType(),
		IsStatic: true, Kind: values.InvokeStatic, HasOriginPC: true, Arguments: []values.JavaValue{arg}}
	if got := call.SourceInvocationResultType(ctx); got != nil {
		t.Fatalf("standalone invocation unexpectedly inferred %v", got)
	}
	receiver := values.NewJavaRef(arg.Id.Next(), nil, types.NewJavaClass(owner))
	receiver.Id.SetName("this")
	receiver.IsThis = true
	assignment := NewAssignStatement(values.NewRefMember(receiver, "buckets", target), call, false).String(ctx)
	if assignment != "this.buckets = makeBuckets(cap)" && assignment != "this.buckets = Buckets.makeBuckets(cap)" {
		t.Fatalf("target-typed assignment = %q", assignment)
	}
	if javac, err := exec.LookPath("javac"); err == nil {
		path := filepath.Join(t.TempDir(), owner+".java")
		source := `import java.util.List;
import java.util.Map.Entry;
class Buckets<K,V> {
    List<Entry<K,V>>[] buckets;
    private static native <K,V> List<Entry<K,V>>[] makeBuckets(int cap);
    void resize(int cap) { ` + assignment + `; }
}`
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(javac, "--release", "8", path).CombinedOutput(); err != nil {
			t.Fatalf("javac: %v\n%s\n%s", err, out, source)
		}
	}
	for _, bad := range []string{
		"(I)[Ljava/util/List;",
		formals + "(I)[Ljava/util/List<Ljava/util/Map$Entry<TK;TK;>;>;",
		formals + "(I)[Ljava/util/List<Ljava/util/Map$Entry<+TK;TV;>;>;",
		"<K:Ljava/lang/Number;V:Ljava/lang/Object;>(I)" + result,
	} {
		signature = bad
		if cast, _ := genericTargetCast(ctx, target, call); cast == "" {
			t.Errorf("lost array cast for %s", signature)
		}
	}
}

func TestSubIntAssignmentContexts(t *testing.T) {
	i := types.NewJavaPrimer(types.JavaInteger)
	lit := func(n int) values.JavaValue { return values.NewJavaLiteral(n, i) }
	ctx := &class_context.ClassContext{}
	n := values.NewJavaRef(utils.NewRootVariableId(), nil, i)
	for _, row := range []struct {
		target string
		lo, hi int
	}{{types.JavaByte, -128, 127}, {types.JavaShort, -32768, 32767}, {types.JavaChar, 0, 65535}} {
		target := types.NewJavaPrimer(row.target)
		ref := values.NewJavaRef(n.Id.Next(), nil, target)
		ref.WebDeclType = target
		for _, rhs := range []struct {
			value values.JavaValue
			cast  bool
		}{
			{lit(row.lo), false}, {lit(row.hi), false}, {lit(row.lo - 1), true}, {lit(row.hi + 1), true},
			{values.NewBinaryExpression(lit(row.hi+1), lit(1), values.SUB, i), false},
			{values.NewTernaryExpression(values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean)), lit(row.lo), lit(row.hi+1)), false},
			{values.NewBinaryExpression(n, lit(1), values.SHL, i), true},
			{values.NewBinaryExpression(lit(1), lit(0), values.DIV, i), true},
		} {
			decl := NewAssignStatement(ref, rhs.value, true).String(ctx)
			expr := values.NewAssignmentExpression(ref, rhs.value, -1, nil)
			if !strings.HasPrefix(decl, row.target+" ") || expr.Type().String(ctx) != row.target {
				t.Fatalf("declaration %q, assignment type %v", decl, expr.Type())
			}
			for _, source := range []string{decl, expr.String(ctx), NewAssignStatement(ref, rhs.value, false).String(ctx)} {
				if strings.Contains(source, "("+row.target+")") != rhs.cast {
					t.Errorf("%s: want cast=%v", source, rhs.cast)
				}
			}
		}
	}
}

func TestGenericLocalReturnAndReassignmentTargets(t *testing.T) {
	ctx := &class_context.ClassContext{ClassSig: "<V:Ljava/lang/Object;>Ljava/lang/Object;", TypeParams: []string{"V"},
		SiblingSuperTypes: func(n string) ([]string, bool) {
			if n == "p/Child" {
				return []string{"p/Parent"}, true
			}
			return nil, false
		}}
	id := utils.NewRootVariableId()
	for _, row := range []struct {
		name, target, source string
		bridge               bool
	}{
		{"variable", "TV;", "Ljava/lang/Object;", false},
		{"array", "[Lp/Item<TV;>;", "[Lp/Item<*>;", false},
		{"capture", "Lp/Parent<+Ljava/lang/Number;>;", "Lp/Child<*>;", true},
	} {
		t.Run(row.name, func(t *testing.T) {
			target, actual := types.ParseSignature(row.target), types.ParseSignature(row.source)
			ctx.FunctionType = types.NewJavaFuncType("", nil, target)
			left, right := values.NewJavaRef(id, nil, target), values.NewJavaRef(id.Next(), nil, actual)
			decl := NewAssignStatement(left, right, true).String(ctx)
			if !strings.HasPrefix(decl, target.String(ctx)+" ") {
				t.Fatalf("lost source declaration: %s", decl)
			}
			for _, source := range []string{decl, NewAssignStatement(left, right, false).String(ctx), NewReturnStatement(right).String(ctx)} {
				if !strings.Contains(source, "("+target.String(ctx)+")") || strings.Contains(source, "Parent<?>)") != row.bridge {
					t.Errorf("target %s, got %s", row.target, source)
				}
			}
		})
	}
	t.Run("varhandle_polymorphic_signature_jls_15_12_3", func(t *testing.T) {
		vhCtx := &class_context.ClassContext{}
		vhRef := values.NewJavaRef(id.Next(), nil, types.NewJavaClass("java.lang.invoke.VarHandle"))
		vhRef.Id.SetName("vh")
		arrRef := values.NewJavaRef(id.Next(), nil, types.ParseSignature("[B"))
		arrRef.Id.SetName("buf")
		idxVal := values.NewJavaLiteral(0, types.NewJavaPrimer(types.JavaInteger))

		getInt := &values.FunctionCallExpression{
			Object:       vhRef,
			ClassName:    "java.lang.invoke.VarHandle",
			FunctionName: "get",
			Descriptor:   "([BI)I",
			FuncType:     types.NewJavaFuncType("([BI)I", []types.JavaType{types.ParseSignature("[B"), types.NewJavaPrimer(types.JavaInteger)}, types.NewJavaPrimer(types.JavaInteger)),
			Arguments:    []values.JavaValue{arrRef, idxVal},
		}
		vhCtx.FunctionType = types.NewJavaFuncType("()I", nil, types.NewJavaPrimer(types.JavaInteger))
		if got := NewReturnStatement(getInt).String(vhCtx); !strings.Contains(got, "((int)(") || !strings.Contains(got, ".get(buf,0)))") {
			t.Fatalf("VarHandle.get return expression = %q, want self-parenthesized (int) cast", got)
		}
		if stmt := NewExpressionStatement(getInt).String(vhCtx); strings.HasPrefix(stmt, "((") {
			t.Fatalf("ExpressionStatement kept non-statement cast: %q", stmt)
		}
		casBool := &values.FunctionCallExpression{
			Object:       vhRef,
			ClassName:    "java.lang.invoke.VarHandle",
			FunctionName: "compareAndSet",
			Descriptor:   "([BII)Z",
			FuncType:     types.NewJavaFuncType("([BII)Z", []types.JavaType{types.ParseSignature("[B"), types.NewJavaPrimer(types.JavaInteger), types.NewJavaPrimer(types.JavaInteger)}, types.NewJavaPrimer(types.JavaBoolean)),
			Arguments:    []values.JavaValue{arrRef, idxVal, idxVal},
		}
		if got := casBool.String(vhCtx); strings.Contains(got, "((boolean)(") {
			t.Fatalf("VarHandle.compareAndSet unexpectedly wrapped in boolean cast: %q", got)
		}
	})
}
