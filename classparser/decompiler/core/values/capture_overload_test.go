package values

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func overloadTestClass(name, signature string, isInterface bool, methods ...callbinding.Method) callbinding.Class {
	return callbinding.Class{Name: name, Signature: signature, IsInterface: isInterface,
		Public: true, MembersComplete: true, ParentsComplete: true, Methods: methods}
}

func overloadTestContext(classes ...callbinding.Class) *class_context.ClassContext {
	table := make(map[string]callbinding.Class, len(classes))
	for _, class := range classes {
		table[class.Name] = class
	}
	return &class_context.ClassContext{ClassName: "Fixture", InvocationMetadata: func(name string) (callbinding.Class, bool) {
		class, ok := table[name]
		return class, ok
	}}
}

func overloadTestRef(name, signature string) *JavaRef {
	ref := NewJavaRef(utils.NewRootVariableId(), nil, types.ParseSignature(signature))
	ref.Id.SetName(name)
	return ref
}

func overloadTestCall(t *testing.T, owner, name, desc string, kind InvokeKind, recv JavaValue, args ...JavaValue) *FunctionCallExpression {
	t.Helper()
	ft, err := types.ParseMethodDescriptor(desc)
	if err != nil {
		t.Fatal(err)
	}
	return &FunctionCallExpression{ClassName: owner, FunctionName: name, Descriptor: desc,
		Kind: kind, IsStatic: kind == InvokeStatic, IsSpecialInvoke: kind == InvokeSpecial,
		Object: recv, Arguments: args, FuncType: ft.FunctionType(), HasOriginPC: true, OriginPC: 9}
}

func overloadTestCompile(t *testing.T, javac, source string, releases ...string) string {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "Fixture.java")
	if err := os.WriteFile(file, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	version, err := exec.Command(javac, "-version").CombinedOutput()
	if err != nil {
		t.Fatalf("javac -version: %v\n%s", err, version)
	}
	for _, release := range releases {
		options := []string{"--release", release}
		if strings.Contains(string(version), "javac 1.8.") {
			if release != "8" {
				continue
			}
			options = []string{"-source", "8", "-target", "8"}
		}
		cmd := exec.Command(javac, append(options, "-d", dir, file)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("javac %v: %v\n%s\n%s", options, err, out, source)
		}
	}
	return dir
}

func TestLowerCaptureThroughTypeVariableReceiver(t *testing.T) {
	const consumer = "java/util/function/Consumer"
	const desc = "(Ljava/lang/Object;)V"
	ctx := overloadTestContext(overloadTestClass(consumer, "<A:Ljava/lang/Object;>Ljava/lang/Object;", true,
		callbinding.Method{Name: "accept", Desc: desc, Signature: "(TA;)V", Public: true, Generic: true}))
	ctx.TypeParams = []string{"KType", "T"}
	ctx.CurrentMethodSig = "<KType:Ljava/lang/Object;T::Ljava/util/function/Consumer<-TKType;>;>(TT;Ljava/lang/Object;)V"
	ctx.CurrentMethodDesc = "(Ljava/util/function/Consumer;Ljava/lang/Object;)V"
	call := overloadTestCall(t, consumer, "accept", desc, InvokeInterface, overloadTestRef("c", "TT;"),
		overloadTestRef("o", "Ljava/lang/Object;"))
	got := call.String(ctx)
	if got != "c.accept((KType)(o))" {
		t.Fatalf("lower capture: %s", got)
	}
	alreadyTyped := call.Clone()
	alreadyTyped.Arguments[0] = overloadTestRef("key", "TKType;")
	if got := alreadyTyped.String(ctx); got != "c.accept(key)" {
		t.Fatalf("already assignable lower bound: %s", got)
	}

	ctx.InvocationMetadata = nil
	if fallback := call.String(ctx); fallback != got {
		t.Fatalf("platform signature fallback: %s", fallback)
	}
	if javac, err := exec.LookPath("javac"); err == nil {
		source := "public class Fixture { public <KType, T extends java.util.function.Consumer<? super KType>> void run(T c, Object o) { " + got + "; } }"
		version, err := exec.Command(javac, "-version").CombinedOutput()
		if err != nil {
			t.Fatalf("javac -version: %v\n%s", err, version)
		}
		var major int
		if _, err := fmt.Sscanf(string(version), "javac %d", &major); err != nil {
			t.Fatalf("javac version %q: %v", version, err)
		}
		releases := []string{"8"}
		for release := 9; release <= major && release <= 21; release++ {
			releases = append(releases, fmt.Sprint(release))
		}
		overloadTestCompile(t, javac, source, releases...)
	}
}

func TestCaptureReceiverWriteUsesOriginalInterface(t *testing.T) {
	const consumer = "java/util/function/Consumer"
	const supplier = "java/util/function/Supplier"
	const desc = "(Ljava/lang/Object;)V"
	ctx := overloadTestContext(
		overloadTestClass(consumer, "<A:Ljava/lang/Object;>Ljava/lang/Object;", true,
			callbinding.Method{Name: "accept", Desc: desc, Signature: "(TA;)V", Public: true, Generic: true}),
		overloadTestClass(supplier, "<A:Ljava/lang/Object;>Ljava/lang/Object;", true,
			callbinding.Method{Name: "get", Desc: "()Ljava/lang/Object;", Signature: "()TA;", Public: true, Generic: true}),
	)
	arg := overloadTestRef("val", "Ljava/lang/Object;")
	var writes []string
	for _, signature := range []string{"Ljava/util/function/Consumer<*>;", "Ljava/util/function/Consumer<+Ljava/lang/Number;>;"} {
		call := overloadTestCall(t, consumer, "accept", desc, InvokeInterface, overloadTestRef("c", signature), arg)
		planned, proved := call.planWildcardReceiverWrite(ctx)
		if !proved || planned.Witness() != call.Witness() || planned.Arguments[0] != arg ||
			planned.Object.(*CastExpression).Value != call.Object {
			t.Fatalf("raw receiver view changed the witness or operands: %s", signature)
		}
		got := call.String(ctx)
		if got != "((java.util.function.Consumer)(c)).accept(val)" {
			t.Fatalf("capture write: %s", got)
		}
		writes = append(writes, got)
		call.Arguments[0] = NewOriginalNullLiteral(4)
		if got := call.String(ctx); got != "c.accept(null)" {
			t.Fatalf("capture accepts null: %s", got)
		}
	}
	read := overloadTestCall(t, supplier, "get", "()Ljava/lang/Object;", InvokeInterface,
		overloadTestRef("s", "Ljava/util/function/Supplier<*>;")).String(ctx)
	if read != "s.get()" {
		t.Fatalf("covariant read: %s", read)
	}
	if javac, err := exec.LookPath("javac"); err == nil {
		source := fmt.Sprintf(`public class Fixture {
  static void write(java.util.function.Consumer<?> c, Object val) { %s; }
  static void writeUpper(java.util.function.Consumer<? extends Number> c, Object val) { %s; }
  static Object read(java.util.function.Supplier<?> s) { return %s; }
}`, writes[0], writes[1], read)
		dir := overloadTestCompile(t, javac, source, "8")
		if javap, err := exec.LookPath("javap"); err == nil {
			out, err := exec.Command(javap, "-p", "-c", "-classpath", dir, "Fixture").CombinedOutput()
			if err != nil || strings.Count(string(out), "java/util/function/Consumer.accept:(Ljava/lang/Object;)V") != 2 ||
				!strings.Contains(string(out), "java/util/function/Supplier.get:()Ljava/lang/Object;") ||
				strings.Contains(string(out), "checkcast") {
				t.Fatalf("capture invoke bytecode: %v\n%s", err, out)
			}
		}
	}
}

func TestInheritedCaptureWritePinsOverloadedOperand(t *testing.T) {
	const text = "Ljava/lang/String;"
	const object = "Ljava/lang/Object;"
	const desc = "(" + object + ")V"
	sink := overloadTestClass("Fixture$Sink", "<T:Ljava/lang/Object;>Ljava/lang/Object;", true,
		callbinding.Method{Name: "put", Desc: desc, Signature: "(TT;)V", Public: true, Generic: true},
		callbinding.Method{Name: "put", Desc: "(" + text + ")V", Public: true})
	child := overloadTestClass("Fixture$Child", "<E:Ljava/lang/Object;>Ljava/lang/Object;LFixture$Sink<TE;>;", true)
	child.Parents = []string{sink.Name}
	ctx := overloadTestContext(sink, child)
	ctx.DeclarationSourceName = func(name string) (string, bool) {
		return "Fixture.Sink", name == sink.Name
	}
	call := overloadTestCall(t, sink.Name, "put", desc, InvokeInterface,
		overloadTestRef("c", "LFixture$Child<*>;"), overloadTestRef("value", text))
	got := call.String(ctx)
	if got != "((Fixture.Sink)(c)).put((Object)(value))" {
		t.Fatalf("raw inherited selection: %s", got)
	}
	if javac, err := exec.LookPath("javac"); err == nil {
		source := fmt.Sprintf(`public class Fixture {
  interface Sink<T> { void put(T input); void put(String input); }
  interface Child<T> extends Sink<T> {}
  static void write(Child<?> c, String value) { %s; }
}`, got)
		dir := overloadTestCompile(t, javac, source, "8")
		if javap, err := exec.LookPath("javap"); err == nil {
			out, err := exec.Command(javap, "-p", "-c", "-classpath", dir, "Fixture").CombinedOutput()
			if err != nil || !strings.Contains(string(out), "Fixture$Sink.put:(Ljava/lang/Object;)V") ||
				strings.Contains(string(out), "checkcast") {
				t.Fatalf("inherited capture invoke bytecode: %v\n%s", err, out)
			}
		}
	}
}

func TestConcreteLowerCaptureCoercesOnlyWiderInput(t *testing.T) {
	const sink = "Fixture$Sink"
	const desc = "(Ljava/lang/Object;)V"
	stringClass := overloadTestClass("java/lang/String", "", false)
	stringClass.Parents = []string{"java/lang/CharSequence"}
	ctx := overloadTestContext(
		overloadTestClass(sink, "<E:Ljava/lang/Object;>Ljava/lang/Object;", true,
			callbinding.Method{Name: "put", Desc: desc, Signature: "(TE;)V", Public: true, Generic: true}),
		overloadTestClass("java/lang/CharSequence", "", true), stringClass,
	)
	receiver := overloadTestRef("c", "LFixture$Sink<-Ljava/lang/String;>;")
	call := overloadTestCall(t, sink, "put", desc, InvokeInterface, receiver, overloadTestRef("value", "Ljava/lang/CharSequence;"))
	if got := call.String(ctx); got != "c.put((String)(value))" {
		t.Fatalf("concrete lower bound: %s", got)
	}
	call.Object = overloadTestRef("c", "LFixture$Sink<-Ljava/lang/CharSequence;>;")
	call.Arguments[0] = overloadTestRef("value", "Ljava/lang/String;")
	if got := call.String(ctx); got != "c.put(value)" {
		t.Fatalf("subtype already fits the lower bound: %s", got)
	}
}

func TestInvocationOverloadsPreservePolyNullAndBoxedArguments(t *testing.T) {
	const callable = "Ljava/util/concurrent/Callable;"
	const supplier = "Ljava/util/function/Supplier;"
	const callSig = "Ljava/util/concurrent/Callable<Ljava/lang/String;>;"
	const supplierSig = "Ljava/util/function/Supplier<Ljava/lang/String;>;"
	const text = "Ljava/lang/String;"
	const integer = "Ljava/lang/Integer;"
	const object = "Ljava/lang/Object;"
	static := func(name, desc, sig string) callbinding.Method {
		return callbinding.Method{Name: name, Desc: desc, Signature: sig, Public: true, Static: true, Generic: sig != ""}
	}
	sam := func(owner, name string) callbinding.Class {
		return overloadTestClass(owner, "<V:Ljava/lang/Object;>Ljava/lang/Object;", true,
			callbinding.Method{Name: name, Desc: "()" + object, Signature: "()TV;", Public: true, Generic: true,
				AccessFlags: 0x401, AccessFlagsKnown: true})
	}
	selected, rival := "("+callable+")V", "("+supplier+")V"
	classes := []callbinding.Class{
		sam("java/util/concurrent/Callable", "call"),
		sam("java/util/function/Supplier", "get"),
		overloadTestClass("java/lang/String", "", false),
		overloadTestClass("java/lang/Integer", "", false, static("valueOf", "(I)"+integer, "")),
		overloadTestClass("java/util/List", "<E:Ljava/lang/Object;>Ljava/lang/Object;", true,
			callbinding.Method{Name: "remove", Desc: "(" + object + ")Z", Public: true},
			callbinding.Method{Name: "remove", Desc: "(I)" + object, Public: true}),
		overloadTestClass("Fixture", "", false,
			static("run", selected, "("+callSig+")V"),
			static("run", rival, "("+supplierSig+")V"),
			static("take", "("+text+")V", ""),
			static("take", "("+integer+")V", ""),
			static("specific", "("+text+")V", ""),
			static("specific", "("+object+")V", ""),
			static("multiple", "("+text+object+")V", ""),
			static("multiple", "("+object+text+")V", ""),
			static("companion", "("+text+text+")V", ""),
			static("companion", "("+integer+integer+")V", ""),
			static("vargs", selected, "("+callSig+")V"),
			callbinding.Method{Name: "vargs", Desc: "([" + supplier + ")V", Public: true, Static: true, Varargs: true},
			static("hidden", selected, "("+callSig+")V"),
			callbinding.Method{Name: "hidden", Desc: rival, Static: true, SourceInaccessible: true}),
		overloadTestClass("Fixture$Build", "", false,
			callbinding.Method{Name: "<init>", Desc: selected, Signature: "(" + callSig + ")V", Generic: true, Public: true},
			callbinding.Method{Name: "<init>", Desc: rival, Signature: "(" + supplierSig + ")V", Generic: true, Public: true}),
	}
	ctx := overloadTestContext(classes...)
	owner := NewJavaClassValue(types.NewJavaClass("Fixture"))
	lambda := NewCustomValue(func(*class_context.ClassContext) string { return `() -> "value"` },
		func() types.JavaType { return types.ParseSignature(callSig) })
	lambda.Flag = "lambda"
	ref := NewCustomValue(func(*class_context.ClassContext) string { return "Fixture::supply" },
		func() types.JavaType { return types.ParseSignature(callable) })
	ref.IsMethodRef = true
	run := overloadTestCall(t, "Fixture", "run", selected, InvokeStatic, owner, lambda).String(ctx)
	runRef := overloadTestCall(t, "Fixture", "run", selected, InvokeStatic, owner, ref).String(ctx)
	vargs := overloadTestCall(t, "Fixture", "vargs", selected, InvokeStatic, owner, lambda).String(ctx)
	hidden := overloadTestCall(t, "Fixture", "hidden", selected, InvokeStatic, owner, lambda).String(ctx)
	if !strings.Contains(run, `(Callable<String>)(() -> "value")`) ||
		!strings.Contains(runRef, "(Callable<String>)(Fixture::supply)") ||
		!strings.Contains(vargs, "Callable<String>") || strings.Contains(hidden, "Callable") {
		t.Fatalf("poly arguments: lambda=%s reference=%s varargs=%s hidden=%s", run, runRef, vargs, hidden)
	}
	allocation := NewNewExpression(types.NewJavaClass("Fixture$Build"))
	allocation.ConstructorCall = overloadTestCall(t, "Fixture$Build", "<init>", selected, InvokeSpecial, allocation, lambda)
	ctx.DeclarationSourceName = func(name string) (string, bool) {
		return "Fixture.Build", name == "Fixture$Build"
	}
	ctor := allocation.String(ctx)
	if !strings.HasPrefix(ctor, "new Fixture.Build((Callable<String>)") {
		t.Fatalf("constructor poly argument: %s", ctor)
	}

	null := NewOriginalNullLiteral(3)
	take := overloadTestCall(t, "Fixture", "take", "("+text+")V", InvokeStatic, owner, null).String(ctx)
	specific := overloadTestCall(t, "Fixture", "specific", "("+text+")V", InvokeStatic, owner, null).String(ctx)
	str := overloadTestRef("str", text)
	multiple := overloadTestCall(t, "Fixture", "multiple", "("+text+object+")V", InvokeStatic, owner, null, str).String(ctx)
	companion := overloadTestCall(t, "Fixture", "companion", "("+text+text+")V", InvokeStatic, owner, null, str).String(ctx)
	if take != "take((String)(null))" || specific != "specific(null)" ||
		!strings.HasPrefix(multiple, "multiple((String)(null),") || companion != "companion(null,str)" {
		t.Fatalf("null overloads: ambiguous=%s specific=%s multiple=%s companion=%s", take, specific, multiple, companion)
	}

	list := overloadTestRef("list", "Ljava/util/List<Ljava/lang/Integer;>;")
	idx := overloadTestRef("idx", "I")
	boxing := overloadTestCall(t, "java/lang/Integer", "valueOf", "(I)"+integer, InvokeStatic, NewJavaClassValue(types.NewJavaClass("java.lang.Integer")), idx)
	remove := overloadTestCall(t, "java/util/List", "remove", "("+object+")Z", InvokeInterface, list, boxing).String(ctx)
	removePrimitive := overloadTestCall(t, "java/util/List", "remove", "(I)"+object, InvokeInterface, list, idx).String(ctx)
	restoreBox := overloadTestCall(t, "java/util/List", "remove", "("+object+")Z", InvokeInterface, list, idx).String(ctx)
	if !strings.Contains(remove, "Integer.valueOf(idx)") || removePrimitive != "list.remove(idx)" || restoreBox != "list.remove((Object)(idx))" {
		t.Fatalf("boxing overloads: boxed=%s primitive=%s restored=%s", remove, removePrimitive, restoreBox)
	}

	if javac, err := exec.LookPath("javac"); err == nil {
		source := fmt.Sprintf(`import java.util.*;
import java.util.concurrent.Callable;
import java.util.function.Supplier;
public class Fixture {
  static void run(Callable<String> c) {}
  static void run(Supplier<String> c) {}
  static void vargs(Callable<String> c) {}
  static void vargs(Supplier<String>... c) {}
  static void take(String s) {}
  static void take(Integer i) {}
  static void specific(String s) {}
  static void specific(Object o) {}
  static void multiple(String s, Object o) {}
  static void multiple(Object o, String s) {}
  static void companion(String a, String b) {}
  static void companion(Integer a, Integer b) {}
  static String supply() { return "value"; }
  static class Build {
    Build(Callable<String> c) {}
    Build(Supplier<String> c) {}
  }
  static void test(List<Integer> list, int idx, String str) {
    %s; %s; %s; %s; %s; %s; %s; %s; %s; %s; %s;
  }
}`, run, runRef, vargs, take, specific, multiple, companion, ctor, remove, removePrimitive, restoreBox)
		dir := overloadTestCompile(t, javac, source, "8")
		if javap, err := exec.LookPath("javap"); err == nil {
			out, err := exec.Command(javap, "-p", "-c", "-classpath", dir, "Fixture").CombinedOutput()
			bytecode := string(out)
			if err != nil || strings.Count(bytecode, "run:(Ljava/util/concurrent/Callable;)V") != 2 ||
				strings.Count(bytecode, "List.remove:(Ljava/lang/Object;)Z") != 2 ||
				strings.Count(bytecode, "List.remove:(I)Ljava/lang/Object;") != 1 ||
				!strings.Contains(bytecode, "take:(Ljava/lang/String;)V") ||
				!strings.Contains(bytecode, "multiple:(Ljava/lang/String;Ljava/lang/Object;)V") ||
				!strings.Contains(bytecode, "Fixture$Build.\"<init>\":(Ljava/util/concurrent/Callable;)V") {
				t.Fatalf("overload invoke bytecode: %v\n%s", err, out)
			}
		}
	}
}
