package javaclassparser

import (
	"bytes"
	"strings"
	"testing"
)

func TestSealedHierarchyRoundTrip(t *testing.T) {
	files := map[string]string{
		"Root.java":      "public sealed interface Root permits Branch, OpenPort {}",
		"Branch.java":    "public sealed class Branch implements Root permits Leaf, Extension {}",
		"Leaf.java":      "public final class Leaf extends Branch {}",
		"Extension.java": "public non-sealed class Extension extends Branch {}",
		"OpenPort.java":  "public non-sealed interface OpenPort extends Root {}",
		"Probe.java":     "class Probe { public static void main(String[] args){System.out.println(Root.class.getPermittedSubclasses().length + Branch.class.getPermittedSubclasses().length);} }",
	}
	want, classes := t21CompileRun(t, "17", "Probe", files)
	for _, name := range []string{"Root", "Branch", "Leaf", "Extension", "OpenPort"} {
		obj, err := Parse(classes[name])
		if err != nil || !bytes.Equal(obj.Bytes(), classes[name]) {
			t.Fatalf("%s attribute round trip: %v", name, err)
		}
		legacy, err := DecompileWithOptions(classes[name], DecompileOptions{Mode: Precision, TargetSourceVersion: 11, Resolve: func(n string) ([]byte, bool) { b, ok := classes[n]; return b, ok }})
		if err != nil || strings.Contains(legacy.Source, "sealed ") || strings.Contains(legacy.Source, " permits ") {
			t.Fatalf("source 11 %s: %v\n%s", name, err, legacy.Source)
		}
		src := compilerFixtureSource(t, classes, name)
		if !strings.Contains(src, strings.TrimSuffix(files[name+".java"], " {}")) {
			t.Fatalf("%s header:\n%s", name, src)
		}
		files[name+".java"] = src
	}
	t21RebuildRun(t, "17", "Probe", files, want)
}

func compilerFixtureSource(t *testing.T, classes map[string][]byte, name string) string {
	t.Helper()
	result, err := DecompileWithOptions(classes[name], DecompileOptions{Mode: Precision, Resolve: func(n string) ([]byte, bool) { b, ok := classes[n]; return b, ok }})
	if err != nil || result.Status != "complete" || len(result.StubMethods) != 0 {
		t.Fatalf("%s: %v, %s, %+v\n%s", name, err, result.Status, result.Diagnostics, result.Source)
	}
	return result.Source
}

func TestT21PatternCompilerRoundTrip(t *testing.T) {
	files := map[string]string{
		"Hue.java": "enum Hue { RED, BLUE, GREEN }",
		"Switches.java": `class Switches {
            static int hue(Hue h){return switch(h){case null -> -1; case RED, BLUE -> 2; case Hue e -> e.ordinal();};}
            static int enumStatement(Hue h){int n; switch(h){case RED: n=1; break; case null: n=-3; break; default: n=8;} return n+4;}
            static int tally(Object x) { int n = 3; switch(x){case String s -> n = s.length(); case null -> n = 7; default -> n = 9;} return n * 2; }
            static String label(Object arg) {
                String value = null; switch (arg) {case String s: value=s.trim(); break; default: value="?";} return value;
            }
            static int twice(Object a, Object b) {
                int n = 0;
                switch(a) { case String s -> n = s.length(); default -> n = 2; }
                switch(b) { case Integer i -> n = n + i; default -> n++; }
                return n;
            }
            static void print(Object x) { switch(x){case Integer i -> System.out.print(i); default -> System.out.print("x");} System.out.print("!"); }
        }`,
		"Probe.java": `class Probe {public static void main(String[] args){
            for(Hue h: Hue.values())System.out.println(Switches.hue(h)); System.out.println(Switches.hue(null)); System.out.println(Switches.enumStatement(null)+Switches.enumStatement(Hue.RED)+Switches.enumStatement(Hue.BLUE));
            System.out.println(Switches.tally("abc")+Switches.tally(null)+Switches.tally(2));
            System.out.println(Switches.label(" ok ")+Switches.label(1));
            System.out.println(Switches.twice("abc",4)+Switches.twice(2,"abc")); Switches.print(2); Switches.print(""); }}`,
	}
	want, classes := t21CompileRun(t, "21", "Probe", files)
	files["Switches.java"] = compilerFixtureSource(t, classes, "Switches")
	if s := files["Switches.java"]; !strings.Contains(s, "case RED") || !strings.Contains(s, "case null") || !strings.Contains(s, "case Hue ") || !strings.Contains(s, "case String ") {
		t.Fatal(s)
	}
	t21RebuildRun(t, "21", "Probe", files, want)
}

func TestPrecisionInterfaceArrowRoundTrip(t *testing.T) {
	files := map[string]string{
		"Factory.java": `import java.util.function.IntSupplier; interface Factory {
            IntSupplier BASE = () -> 4; int seed(); default IntSupplier bound() {return () -> seed()+BASE.getAsInt();}
            static IntSupplier cap(int value) {return () -> value*2;}
        }`,
		"Probe.java": `class Probe {public static void main(String[] args){ Factory f=()->9;System.out.println(f.bound().getAsInt()+Factory.cap(5).getAsInt());}}`,
	}
	want, classes := t21CompileRun(t, "8", "Probe", files, "-parameters")
	files["Factory.java"] = compilerFixtureSource(t, classes, "Factory")
	if strings.Count(files["Factory.java"], "->") != 3 {
		t.Fatal(files["Factory.java"])
	}
	t21RebuildRun(t, "8", "Probe", files, want)
}

func TestPrecisionSerializableInterfaceRoundTrip(t *testing.T) {
	files := map[string]string{
		"Getter.java": "interface Getter<R> extends java.io.Serializable { R get(); }",
		"Factory.java": `interface Factory {
            static <R> Getter<R> constant(R value) { return (Getter<R> & java.io.Serializable) () -> value; }
            static int consume(Getter<Integer> g) {return g.get();}
            java.util.function.IntSupplier BASE = () -> 3;
            default java.util.function.IntSupplier bound() {return () -> seed() + BASE.getAsInt();}
            int seed();
            static java.util.function.IntSupplier regular(int n) {return () -> n;}
            static int combined() {return consume(()->5) + consume(()->8);}
        }`,
		"Probe.java": `import java.io.*; class Probe {public static void main(String[] args) throws Exception {
            ByteArrayOutputStream b=new ByteArrayOutputStream(); new ObjectOutputStream(b).writeObject(Factory.constant("ok"));
            Getter<?> g=(Getter<?>)new ObjectInputStream(new ByteArrayInputStream(b.toByteArray())).readObject();
            Factory f=()->2; System.out.println(g.get()+":"+Factory.combined()+":"+f.bound().getAsInt()+":"+Factory.regular(7).getAsInt());}}`,
	}
	want, classes := t21CompileRun(t, "8", "Probe", files, "-parameters")
	files["Factory.java"] = compilerFixtureSource(t, classes, "Factory")
	if s := files["Factory.java"]; strings.Contains(s, "$deserializeLambda$") || strings.Count(s, "->") != 6 {
		t.Fatal(s)
	}
	got, fresh := t21CompileRun(t, "8", "Probe", files, "-parameters")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	names := func(raw []byte) string {
		obj, err := Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		p := buildSerializableLambdaProtocol(obj, nil, true)
		if p == nil {
			t.Fatal("missing protocol")
		}
		var ids []string
		for _, site := range p.sites {
			ids = append(ids, site.tuple.implementation.name)
		}
		return strings.Join(ids, ",")
	}
	if a, b := names(classes["Factory"]), names(fresh["Factory"]); a != b {
		t.Fatalf("serialized identities changed: %s => %s", a, b)
	}
}

func TestPrecisionEnumArrayArgumentRoundTrip(t *testing.T) {
	files := map[string]string{
		"Rank.java": `import java.util.*; enum Rank {
            A, B, C, D("d", Integer.class, Arrays.asList(A,B,C)),
            E(Arrays.asList(mark(A),mark(B)), Arrays.asList(mark(C),mark(A)));
            static Rank mark(Rank r) {System.out.print(r.name()); return r;}
            final int count;
            Rank() { count=0; }
            Rank(List<Rank> first, List<Rank> second){count=first.size()+second.size();}
            Rank(String s, Class<?> c, List<Rank> ranks){count=ranks.size();}
        }`,
		"Probe.java": `class Probe {public static void main(String[] args){System.out.println(Rank.D.count+":"+Rank.E.count+":"+Rank.values().length);}}`,
	}
	want, classes := t21CompileRun(t, "8", "Probe", files)
	files["Rank.java"] = compilerFixtureSource(t, classes, "Rank")
	if !strings.Contains(files["Rank.java"], "Arrays.asList(") {
		t.Fatal(files["Rank.java"])
	}
	t21RebuildRun(t, "8", "Probe", files, want)
}

func TestPrecisionInterfaceLambdaExclusiveUses(t *testing.T) {
	files := map[string]string{
		"Owner.java":     `interface Owner { static Runnable make(){return () -> {}; } static void direct(){} }`,
		"Reflector.java": `interface Reflector { static Runnable make(){return () -> {}; } static Object inspect(){return Reflector.class.getDeclaredMethods();} }`,
		"Probe.java":     `class Probe {public static void main(String[] args){Owner.make().run();}}`,
	}
	_, classes := t21CompileRun(t, "8", "Probe", files)
	for _, name := range []string{"Owner", "Reflector"} {
		obj, err := Parse(classes[name])
		if err != nil {
			t.Fatal(err)
		}
		var impl, direct *MemberInfo
		for _, method := range obj.Methods {
			n, _ := sourceBridgeUTF8(obj, method.NameIndex)
			if strings.HasPrefix(n, "lambda$") {
				impl = method
			}
			if n == "direct" {
				direct = method
			}
		}
		d := NewClassObjectDumper(obj)
		d.options = DecompileOptions{Mode: Precision}
		if impl == nil || d.lambdaBodyOriginalUseClosed(impl, nil) != (name == "Owner") {
			t.Fatalf("%s original uses", name)
		}
		if direct != nil {
			pool := NewConstantPoolWithConstant(&obj.ConstantPool)
			n, _ := sourceBridgeUTF8(obj, impl.NameIndex)
			ref := pool.AppendConstantInfo(&ConstantInterfaceMethodrefInfo{ConstantMemberrefInfo: *pool.newMemberrefInfo(name, n, "()V")})
			methodCodeAttribute(direct).Code = []byte{0xb8, byte(ref >> 8), byte(ref), 0xb1}
			if d.lambdaBodyOriginalUseClosed(impl, nil) {
				t.Fatal("accepted explicit call to synthetic interface method")
			}
		}
	}
}

func TestPrecisionJava8InterfaceStubOmitsDeserializer(t *testing.T) {
	files := map[string]string{
		"Owner.java": `interface Owner { java.util.function.IntSupplier BASE = () -> 3; static java.util.function.IntSupplier make(int n){return (java.util.function.IntSupplier & java.io.Serializable) ()->n;} static Object call(java.lang.invoke.SerializedLambda x){return null;} }`,
		"Probe.java": `class Probe {public static void main(String[] args){System.out.println(Owner.class.isInterface());}}`,
	}
	// Without entry parameter names, the captured factory cannot certify its serialized name.
	want, classes := t21CompileRun(t, "8", "Probe", files)
	raw := classes["Owner"]
	res, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision})
	if err != nil || len(res.StubMethods) == 0 || strings.Contains(res.Source, "$deserializeLambda$") {
		t.Fatalf("%v %+v\n%s", err, res.StubMethods, res.Source)
	}
	files["Owner.java"] = res.Source
	t21RebuildRun(t, "8", "Probe", files, want)
	obj, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	var hook, caller *MemberInfo
	for _, m := range obj.Methods {
		if isSyntheticDeserializeLambdaMethod(obj, m) {
			hook = m
		}
		name, _ := sourceBridgeUTF8(obj, m.NameIndex)
		if name == "call" {
			caller = m
		}
	}
	if hook == nil || caller == nil {
		t.Fatal("missing serialization fixture members")
	}
	pool := NewConstantPoolWithConstant(&obj.ConstantPool)
	ref := pool.AppendConstantInfo(&ConstantInterfaceMethodrefInfo{ConstantMemberrefInfo: *pool.newMemberrefInfo("Owner", "$deserializeLambda$", serializedLambdaDescriptor)})
	methodCodeAttribute(caller).Code = []byte{0x2a, 0xb8, byte(ref >> 8), byte(ref), 0xb0}
	if NewClassObjectDumper(obj).omitLegacyInterfaceDeserializer(hook) {
		t.Fatal("erased directly called hook")
	}
}

func TestT20RecordComponentBounds(t *testing.T) {
	obj := NewClassObject()
	for _, data := range [][]byte{{}, {0}, {0xff, 0xff}, {0, 1, 0, 1, 0, 2}, {0, 0, 42}} {
		obj.Attributes = []AttributeInfo{&UnparsedAttribute{Name: "Record", Info: data}}
		if _, ok := parseRecordComponents(obj); ok {
			t.Fatalf("accepted malformed record %x", data)
		}
	}
}

func TestT06PermittedSubclassIndices(t *testing.T) {
	obj := NewClassObject()
	obj.ConstantPool = []ConstantInfo{NewUtf8FromString("Child"), &ConstantClassInfo{NameIndex: 1}}
	for _, test := range []struct {
		data  []byte
		valid bool
	}{
		{[]byte{0, 1, 0, 2}, true}, {[]byte{0, 0}, true}, {[]byte{0, 1, 0, 1}, false}, {[]byte{0, 1, 0, 0}, false}, {[]byte{0, 2, 0, 2}, false}, {[]byte{0, 1, 0, 2, 0}, false},
	} {
		r := NewClassReader(test.data)
		p := &ClassParser{classObj: obj, reader: r}
		attr := newAttributeInfo("PermittedSubclasses", uint32(len(test.data)))
		attr.readInfo(p)
		requireKnownAttrExactEnd(r, attr, "PermittedSubclasses")
		if (r.Err() == nil) != test.valid {
			t.Fatalf("%x: %v", test.data, r.Err())
		}
	}
}

func TestT20RecordAccessorAndDumperIsolation(t *testing.T) {
	files := map[string]string{
		"Reading.java": "record Reading(int left, int right) { public int left(){return right;} }",
		"Probe.java":   "class Probe {public static void main(String[] args){System.out.println(new Reading(1, 7).left());}}",
	}
	want, classes := t21CompileRun(t, "17", "Probe", files)
	obj, err := Parse(classes["Reading"])
	if err != nil {
		t.Fatal(err)
	}
	first, second := NewClassObjectDumper(obj), NewClassObjectDumper(obj)
	if tryRecordLayout(first) == nil || tryRecordLayout(second) == nil {
		t.Fatal("missing record layout")
	}
	afterRecordMembersDumped(first)
	if first.recordWork != nil || second.recordWork == nil {
		t.Fatal("record layout state was shared between dumpers")
	}
	afterRecordMembersDumped(second)
	files["Reading.java"] = compilerFixtureSource(t, classes, "Reading")
	t21RebuildRun(t, "17", "Probe", files, want)
}

func TestT21RecordPatternWithResolvedComponents(t *testing.T) {
	files := map[string]string{"RecDecon.java": t21Read(t, "RecDecon.java")}
	want, classes := t21CompileRun(t, "21", "RecDecon", files)
	files["RecDecon.java"] = compilerFixtureSource(t, classes, "RecDecon")
	files["Pair.java"] = compilerFixtureSource(t, classes, "Pair")
	if !strings.Contains(files["RecDecon.java"], "case Pair(") {
		t.Fatal(files["RecDecon.java"])
	}
	t21RebuildRun(t, "21", "RecDecon", files, want)
}
