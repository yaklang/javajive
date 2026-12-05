package javaclassparser

import (
	"slices"
	"strings"
	"sync"
	"testing"
)

func desugaredTestClasses(t *testing.T) map[string][]byte {
	t.Helper()
	files := nativeCompileClasses(t, `import java.util.*;
import java.util.function.*;
interface Mapper<K,V> { V map(K k); }
interface Mixin<T> { <M> M first(T value,M other); <T extends Number> T identity(T other); }
final class Mixin$$CC {
	public static Object $default$first(Mixin self,Object value,Object other){return other;}
	public static Number $default$identity(Mixin self,Number value){return value;}
}
class Targets {
	static Integer size(String s){return s.length();}
	static boolean test(List<String> list){return list.size()==2;}
	static long consume(String s,long x){return x;}
}
final class Foo$$ExternalSyntheticLambda0 implements Function {
	public Object apply(Object o){return Targets.size((String)o);}
}
final class Check implements Predicate {
	public boolean test(Object o){return Targets.test((List)o);}
}
final class Sink implements BiConsumer {
	public void accept(Object a,Object b){Targets.consume((String)a,((Integer)b).intValue());}
}
final class Convert implements Mapper {
	public Object map(Object o){return Integer.valueOf(((String)o).length());}
}
final class Unary implements UnaryOperator {
	public Object apply(Object value){return ((String)value).trim();}
}
final class Specialized implements Function<String,Integer> {
	public Integer apply(String s){return Targets.size(s);}
}`)
	for name, raw := range files {
		if name == "Targets.class" || name == "Mapper.class" || name == "Mixin.class" {
			continue
		}
		obj, err := Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		obj.AccessFlags |= 0x1000
		if name == "Specialized.class" {
			obj.Attributes = slices.DeleteFunc(obj.Attributes, func(a AttributeInfo) bool { _, ok := a.(*SignatureAttribute); return ok })
		}
		if name == "Mixin$$CC.class" {
			if e := obj.SetClassName("Mixin$-CC"); e != nil {
				t.Fatal(e)
			}
			delete(files, name)
			name = "Mixin$-CC.class"
		}
		files[name] = obj.Bytes()
	}
	return files
}

func TestDesugaredStandaloneSignatures(t *testing.T) {
	files := desugaredTestClasses(t)
	sources := map[string]string{}
	for name, data := range files {
		d, err := DecompileWithOptions(data, DecompileOptions{Mode: Precision, Resolve: func(n string) ([]byte, bool) { b, ok := files[n+".class"]; return b, ok }})
		if err != nil || len(d.StubMethods) != 0 {
			t.Fatalf("%s: %v %+v\n%s", name, err, d.Diagnostics, d.Source)
		}
		want := map[string]string{"Foo$$ExternalSyntheticLambda0.class": "Function<String, Integer>", "Check.class": "Predicate<List<String>>", "Sink.class": "BiConsumer<String, Integer>", "Convert.class": "Mapper<String, Integer>", "Mixin$-CC.class": "<T, M>"}[name]
		if want != "" && !strings.Contains(d.Source, want) {
			t.Errorf("%s missing %q\n%s", name, want, d.Source)
		}
		for n, want := range map[string]string{"Unary.class": "UnaryOperator<String>", "Specialized.class": "Function<String, Integer>", "Mixin$-CC.class": "T$receiver"} {
			if n == name && !strings.Contains(d.Source, want) {
				t.Errorf("%s missing %s\n%s", name, want, d.Source)
			}
		}
		sources[strings.TrimSuffix(name, ".class")+".java"] = d.Source
	}
	nativeCompileSourceReleaseClasses(t, sources, "none", "8")
}

func TestDesugaredStandaloneConcurrentView(t *testing.T) {
	files := desugaredTestClasses(t)
	obj, e := Parse(files["Foo$$ExternalSyntheticLambda0.class"])
	if e != nil {
		t.Fatal(e)
	}
	original := obj.Bytes()
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, e := obj.Dump()
			if e != nil || !strings.Contains(s, "Function<String, Integer>") {
				t.Errorf("resolver-free dump: %v\n%s", e, s)
			}
		}()
	}
	wg.Wait()
	if !slices.Equal(obj.Bytes(), original) {
		t.Fatal("source projection changed original class bytes")
	}
}

func TestDesugaredExclusiveUseAndConcurrentReads(t *testing.T) {
	files := nativeCompileClasses(t, `import java.util.function.*;
class Host {
	static int lambda$length(String s){int n=s.length();return n+1;}
	static Function<String,Integer> make(){return new F();}
}
final class F implements Function {
	public Object apply(Object s){return Integer.valueOf(Host.lambda$length((String)s));}
}
class Observer {
	static Function get(){return new F();}
	static Class<?> token(){return F.class;}
	static boolean check(Object o){return o instanceof F;}
	static Object narrow(Object o){return (F)o;}
	static String symbol(){return "F";}
}`)
	load := func(raw []byte) *ClassObject {
		o, e := Parse(raw)
		if e != nil {
			t.Fatal(e)
		}
		return o
	}
	f := load(files["F.class"])
	f.AccessFlags |= 0x1000
	files["F.class"] = f.Bytes()
	h := load(files["Host.class"])
	methodByName(h, "lambda$length").AccessFlags |= 0x1000
	files["Host.class"] = h.Bytes()
	for _, kind := range []string{"fold", "token", "check", "narrow", "symbol", "stub"} {
		t.Run(kind, func(t *testing.T) {
			o := load(files["Observer.class"])
			var methods []*MemberInfo
			for _, m := range o.Methods {
				n, _ := sourceBridgeUTF8(o, m.NameIndex)
				if n == kind || n == "get" || n == "<init>" {
					methods = append(methods, m)
				}
			}
			o.Methods = methods
			if kind != "symbol" {
				for _, cp := range o.ConstantPool {
					if str, ok := cp.(*ConstantStringInfo); ok {
						str.StringIndex = uint16(o.ConstantPoolManager.AddUtf8Info("unused"))
					}
				}
			}
			if kind == "stub" {
				// Preserve the valid allocation in get(). A separate caller
				// method cannot be dumped, so the whole component must revert.
				bad := *methodByName(h, "lambda$length")
				bad.NameIndex = uint16(o.ConstantPoolManager.AddUtf8Info("bad"))
				bad.DescriptorIndex = uint16(o.ConstantPoolManager.AddUtf8Info("()I"))
				bad.AccessFlags = 8
				bad.Attributes = []AttributeInfo{&CodeAttribute{AttrLen: 13, MaxStack: 1, Code: []byte{0xac}}}
				o.Methods = append(o.Methods, &bad)
			}
			pool := map[string][]byte{"Observer.class": o.Bytes(), "Host.class": files["Host.class"], "F.class": files["F.class"]}
			jar := nativeArchive(t, pool)
			defer jar.Close()
			var wg sync.WaitGroup
			for _, entry := range []string{"F.class", "Host.class", "Observer.class", "F.class", "Host.class"} {
				wg.Add(1)
				go func(name string) {
					defer wg.Done()
					res, e := jar.ReadClassOutcome(name)
					if e != nil {
						t.Error(e)
						return
					}
					if name == "F.class" && res.Folded != (kind == "fold") {
						t.Errorf("%s folded=%v", kind, res.Folded)
					}
					if name == "Observer.class" && kind == "stub" && (res.Status != ClassDecompilePartial || len(res.StubMethods) == 0) {
						t.Errorf("expected caller stub, got %+v", res)
					}
					if name == "Host.class" && kind != "fold" && (!strings.Contains(string(res.Source), "lambda$length") || !strings.Contains(string(res.Source), "new F(")) {
						t.Errorf("retained helper/caller\n%s", res.Source)
					}
				}(entry)
			}
			wg.Wait()
			if kind != "stub" {
				var sources = map[string]string{}
				for name := range pool {
					r, e := jar.ReadClassOutcome(name)
					if e != nil {
						t.Fatal(e)
					}
					if !r.Folded {
						sources[strings.TrimSuffix(name, "class")+"java"] = string(r.Source)
					}
				}
				nativeCompileSourceReleaseClasses(t, sources, "none", "8")
			}
		})
	}
}

func TestDesugaredRecognizerRejectsImpurePrograms(t *testing.T) {
	files := nativeCompileClasses(t, `import java.util.function.*;
class Target { static long sum(long n,int k){return n+k;} }
final class Forward implements IntToLongFunction {
	final long n; Forward(long n){this.n=n;} public long applyAsLong(int k){return Target.sum(n,k);}
}`)
	for _, variant := range []string{"clean", "flags", "capture", "slot", "store", "return", "handler"} {
		o, e := Parse(files["Forward.class"])
		if e != nil {
			t.Fatal(e)
		}
		o.AccessFlags |= 0x1000
		ctor := methodCodeAttribute(methodByName(o, "<init>"))
		sam := methodCodeAttribute(methodByName(o, "applyAsLong"))
		switch variant {
		case "flags":
			o.AccessFlags &^= 0x10
		case "capture":
			o.Fields[0].AccessFlags &^= 0x10
		case "slot":
			sam.Code[slices.Index(sam.Code, byte(0x1b))] = 0x1c
		case "store":
			ctor.Code[slices.Index(ctor.Code, byte(0xb5))] = 0xb3
		case "return":
			sam.Code[len(sam.Code)-1] = 0xac
		case "handler":
			sam.ExceptionTable = append(sam.ExceptionTable, nil)
		}
		if got := NewClassObjectDumper(o).desugaredForwarder() != nil; got != (variant == "clean") {
			t.Errorf("%s accepted=%v", variant, got)
		}
	}
}
