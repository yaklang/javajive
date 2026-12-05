package jarwar

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	javaclassparser "github.com/yaklang/javajive/classparser"
)

// Compile raw SAMs as ordinary Java classes, then set the same JVM flags as
// the lowering compiler. No fixture name or descriptor needs a fake resolver.
func TestDesugaredArchiveRoundTrip(t *testing.T) {
	javac, e := exec.LookPath("javac")
	if e != nil {
		t.Skip("javac unavailable")
	}
	java, e := exec.LookPath("java")
	if e != nil {
		t.Skip("java unavailable")
	}
	run := func(dir, exe string, args ...string) string {
		t.Helper()
		cmd := exec.Command(exe, args...)
		cmd.Dir = dir
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", exe, args, err, output)
		}
		return string(output)
	}
	root := t.TempDir()
	source := `import java.util.function.*;
public class Foo {
	final int base;
	Foo(int base){this.base=base;}
	static int $r8$lambda$abc(Foo self,int offset,int x){int sum=self.base+offset;return sum+x;}
	IntUnaryOperator make(int offset){int localX=offset+1;if(localX<0)throw new IllegalArgumentException();return new Foo$$ExternalSyntheticLambda0(this,localX);}
	static Function<String,Integer> stateless(){return Stateless.INSTANCE;}
	static Supplier<StringBuilder> builder(){return new Maker();}
	static Consumer<String> discard(){return new Discard();}
	IntUnaryOperator bound(){return new Bound(this);}
	int add(int x){return base+x;}
	static Function retained(){return new Keep();}
	static Class<?> token(){return Keep.class;}
	public static void main(String[] args){
		System.out.println(new Foo(2).make(3).applyAsInt(7));
		System.out.println(stateless().apply("four"));
		System.out.println(stateless() instanceof java.io.Serializable);
		System.out.println(builder().get().length());
		discard().accept("abc");
		System.out.println(new Foo(9).bound().applyAsInt(4));
		System.out.println(retained().apply("run"));
		System.out.println(token().getName());
	}
}
final class Foo$$ExternalSyntheticLambda0 implements IntUnaryOperator {
	final int offset; final Foo self;
	Foo$$ExternalSyntheticLambda0(Foo s,int off){self=s;offset=off;}
	public int applyAsInt(int x){return Foo.$r8$lambda$abc(self,offset,x);}
}
final class Stateless implements Function,java.io.Serializable {
	static final Stateless INSTANCE=new Stateless();
	public Object apply(Object s){return Integer.valueOf(((String)s).length());}
}
final class Maker implements Supplier {
	public Object get(){return new StringBuilder();}
}
final class Discard implements Consumer {
	public void accept(Object s){((String)s).length();}
}
final class Bound implements IntUnaryOperator {
	final Foo f; Bound(Foo f){this.f=f;}
	public int applyAsInt(int n){return f.add(n);}
}
final class Keep implements Function {
	public Object apply(Object s){return Integer.valueOf(((String)s).length());}
}`
	if err := os.WriteFile(filepath.Join(root, "Foo.java"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	run(root, javac, "--release", "8", "-g:none", "Foo.java")
	files := map[string][]byte{}
	for _, n := range []string{"Foo", "Foo$$ExternalSyntheticLambda0", "Keep", "Stateless", "Maker", "Discard", "Bound"} {
		path := filepath.Join(root, n+".class")
		raw, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		obj, e := javaclassparser.Parse(raw)
		if e != nil {
			t.Fatal(e)
		}
		if n == "Foo" {
			for _, m := range obj.Methods {
				if obj.ConstantPoolManager.GetUtf8(int(m.NameIndex)).Value == "$r8$lambda$abc" {
					m.AccessFlags |= 0x1000
				}
			}
		} else {
			obj.AccessFlags |= 0x1000
		}
		files[n+".class"] = obj.Bytes()
		if err := os.WriteFile(path, files[n+".class"], 0600); err != nil {
			t.Fatal(err)
		}
	}
	expected := run(root, java, "-Xverify:all", "-cp", root, "Foo")
	jar := filepath.Join(root, "original.jar")
	if e := os.WriteFile(jar, t23Zip(t, files), 0600); e != nil {
		t.Fatal(e)
	}
	war := filepath.Join(root, "original.war")
	webFiles := map[string][]byte{}
	for name, raw := range files {
		webFiles["WEB-INF/classes/"+name] = raw
	}
	if err := os.WriteFile(war, t23Zip(t, webFiles), 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []javaclassparser.DecompileMode{javaclassparser.Precision, javaclassparser.Compatibility} {
		t.Run(string(mode), func(t *testing.T) {
			dest := t.TempDir()
			if mode == javaclassparser.Precision {
				_, err := decompileArchiveStructured(jar, dest, ArchiveOptions{Mode: mode})
				if err != nil {
					t.Fatal(err)
				}
				dest = filepath.Join(dest, structuredSourcesRoot)
			} else {
				if _, err := AutoDecompileWithOptions(war, dest, ArchiveOptions{Mode: mode}); err != nil {
					t.Fatal(err)
				}
				dest = filepath.Join(dest, "WEB-INF", "classes")
			}
			caller, e := os.ReadFile(filepath.Join(dest, "Foo.java"))
			if e != nil {
				t.Fatal(e)
			}
			if strings.Count(string(caller), "->") != 5 || !strings.Contains(string(caller), "& Serializable") || strings.Contains(string(caller), "$r8$lambda$abc") {
				t.Fatalf("caller not folded\n%s", caller)
			}
			for _, n := range []string{"Foo$$ExternalSyntheticLambda0", "Stateless", "Discard", "Maker", "Bound"} {
				if _, e := os.Stat(filepath.Join(dest, n+".java")); !os.IsNotExist(e) {
					t.Fatalf("unexpected %s.java: %v", n, e)
				}
			}
			kept, e := os.ReadFile(filepath.Join(dest, "Keep.java"))
			if e != nil || !strings.Contains(string(kept), "Function<String, Integer>") {
				t.Fatalf("retained class: %v\n%s", e, kept)
			}
			run(dest, javac, "--release", "8", "Foo.java", "Keep.java")
			if got := run(dest, java, "-Xverify:all", "-cp", dest, "Foo"); got != expected {
				t.Fatalf("runtime %q, original %q", got, expected)
			}
		})
	}
}
