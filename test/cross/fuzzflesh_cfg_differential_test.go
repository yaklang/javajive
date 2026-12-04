package cross

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yaklang/javajive"
	classparser "github.com/yaklang/javajive/classparser"
	cf "github.com/yaklang/javajive/classparser/classfilebuilder"
)

// The batch launcher invokes each standalone main in seed order. Each main
// owns its state and writes one signed decimal hash for its full input vector.
type differentialCorpus struct {
	mains   []string
	sources map[string]string
	raw     map[string][]byte
}

func (c *differentialCorpus) add(name, source string) {
	c.mains = append(c.mains, name)
	c.sources[name+".java"] = source
}

const differentialMain = `
    public static void main(String[] args) {
        long hash = 17;
        for (int x = -6; x <= 11; x++) {
            hash = hash * 1000003L + run(x);
        }
        System.out.println(hash);
    }
`

func verifyDifferentialCorpus(t *testing.T, c differentialCorpus) {
	t.Helper()
	javac, java := lookJavac(t), lookJava(t)
	var launcher strings.Builder
	launcher.WriteString("public class Main { public static void main(String[] args) {\n")
	for _, name := range c.mains {
		fmt.Fprintf(&launcher, "%s.main(args);\n", name)
	}
	launcher.WriteString("} }\n")
	c.sources["Main.java"] = launcher.String()

	sourceDir, origDir, rebuiltDir := t.TempDir(), t.TempDir(), t.TempDir()
	writeSources(t, sourceDir, c.sources)
	for name, data := range c.raw {
		if err := os.WriteFile(filepath.Join(origDir, name+".class"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	compile := func(src, dst string, files []string) {
		// Use relative input names to stay below the Windows command line limit.
		args := []string{"-g", "-proc:none", "-encoding", "UTF-8", "-classpath", dst, "-sourcepath", src, "-d", dst}
		auditCommand(t, src, javac, append(args, files...)...)
	}
	compile(sourceDir, origDir, sortedIrreducibleMapKeys(c.sources))
	run := func(dir string) []byte {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, java, "-Xverify:all", "-cp", dir, "Main")
		cmd.Dir = dir
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		stdout, err := cmd.Output()
		if err != nil {
			t.Fatalf("running %s: %v (%v)\n%s\n%s", dir, err, ctx.Err(), stdout, stderr.Bytes())
		}
		return stdout
	}
	want := run(origDir)
	if n := bytes.Count(want, []byte{'\n'}); n != len(c.mains) {
		t.Fatalf("original emitted %d trace lines for %d programs", n, len(c.mains))
	}

	jar := filepath.Join(t.TempDir(), "original.jar")
	zipClassesToJar(t, origDir, jar)
	export := t.TempDir()
	report, err := javajive.DecompileArchiveWithOptions(jar, export, javajive.ArchiveOptions{
		Mode: classparser.Precision, RetainUnprovedSource: false, Structured: true,
	})
	if err != nil {
		t.Fatalf("decompile archive: %v", err)
	}
	originalClasses := readIrreducibleClassTree(t, origDir)
	var files []string
	for _, entry := range report.Entries {
		class := strings.TrimSuffix(entry.SourcePath, ".class")
		if _, ok := originalClasses[class]; !ok || entry.Kind != "source" {
			t.Fatalf("unexpected archive entry %+v", entry)
		}
		delete(originalClasses, class)
		src, err := os.ReadFile(filepath.Join(export, entry.OutputPath))
		if err != nil {
			t.Fatal(err)
		}
		if entry.Status != "complete" || len(entry.StubMethods) != 0 || len(bytes.TrimSpace(src)) == 0 ||
			bytes.Contains(src, []byte("UnsupportedOperationException")) || bytes.Contains(src, []byte("yak-decompiler")) {
			t.Errorf("%s: %s stubs=%v diagnostics=%+v\n%s", class, entry.Status, entry.StubMethods, entry.Diagnostics, src)
		}
		files = append(files, strings.TrimPrefix(entry.OutputPath, "sources/"))
	}
	if len(originalClasses) != 0 {
		t.Fatalf("classes missing from archive export: %v", sortedIrreducibleMapKeys(originalClasses))
	}
	compile(filepath.Join(export, "sources"), rebuiltDir, files)
	got := run(rebuiltDir)
	if !bytes.Equal(got, want) {
		gotLines, wantLines := bytes.SplitAfter(got, []byte{'\n'}), bytes.SplitAfter(want, []byte{'\n'})
		for i, name := range c.mains {
			if i >= len(gotLines) {
				t.Fatalf("rebuilt stdout ended before %s", name)
			}
			if !bytes.Equal(gotLines[i], wantLines[i]) {
				t.Fatalf("%s (seed index %d): original stdout %q, rebuilt stdout %q\n%s", name, i, wantLines[i], gotLines[i], c.sources[name+".java"])
			}
		}
		t.Fatalf("trace lengths in bytes: original=%d rebuilt=%d", len(want), len(got))
	}
	t.Logf("verified %d programs, %d class files, %d inputs per program", len(c.mains), len(files), 18)
}

func TestFuzzFleshCFGDifferentialOracle(t *testing.T) {
	c := differentialCorpus{sources: map[string]string{}, raw: map[string][]byte{}}
	for seed := 0; seed < 100; seed++ {
		r := rand.New(rand.NewSource(0xF1E500 + int64(seed)))
		name := fmt.Sprintf("Flow%03d", seed)
		var body, members string
		if seed%10 == 3 {
			// Exercise both single-type inner catches (whose unused handler parameter
			// must NOT widen from ArithmeticException to Throwable and swallow the
			// outer IllegalArgumentException) and multi-catch + finally rethrows.
			body = fmt.Sprintf(`effects = %d+x;
        int outerPick = 0;
        try {
            try {
                if ((x & 1) == 0) throw new IllegalArgumentException();
                outerPick = 7;
            } catch (ArithmeticException e) {
                return -999;
            }
        } catch (IllegalArgumentException e) {
            outerPick = 23;
        }
        try {
            for (int i=0; i<4; i++) {
                try { step(x-i); }
                catch (ArithmeticException | NumberFormatException e) { effects += e.getClass().getName().length(); }
            }
        } catch (IllegalArgumentException e) { effects ^= e.getClass().getName().length(); }
        return effects * 31 + outerPick;`, r.Intn(997))
			members = fmt.Sprintf(`static int effects;
    static int divide(int v) {
        if (v==2) throw new IllegalArgumentException();
        if (v==-3) throw new NumberFormatException();
        return %d/v;
    }
    static void step(int v) {
        try {
            try { effects += divide(v); }
            catch (ArithmeticException | IllegalArgumentException e) {
                effects *= %d;
                throw e;
            }
        } finally { effects += %d; }
    }`, 1+r.Intn(99), 2+r.Intn(13), 1+r.Intn(79))
		} else if seed%5 == 4 {
			kernel := name + "Kernel"
			c.raw[kernel] = differentialSCC(t, kernel, 2+(seed/5)%2, r)
			body = fmt.Sprintf("return %s.walk(x & 3, (x & 7) + 3);", kernel)
		} else if seed%5 == 3 {
			kernel := name + "Kernel"
			c.raw[kernel] = differentialProtectedLoop(t, kernel, name, r)
			body = "return " + kernel + ".walk(x, 4);"
			members = fmt.Sprintf(`static int step(int v) {
        if (v==2) throw new IllegalArgumentException();
        return %d/v;
    }`, 3+r.Intn(97))
		} else {
			body = differentialFlowBody(seed%5, r)
		}
		c.add(name, "public class "+name+" {\n"+members+"\nstatic int run(int x) {\n"+body+"\n}\n"+differentialMain+"}")
	}
	verifyDifferentialCorpus(t, c)
}

func differentialFlowBody(family int, r *rand.Rand) string {
	// Grow expressions with independent operators, operands and depths. The
	// bounded trip counts depend only on the input, never on the mixed state.
	mix := func() string {
		expr := "h"
		for depth := 1 + r.Intn(3); depth > 0; depth-- {
			op := []string{" + ", " ^ ", " * ", " - "}[r.Intn(4)]
			expr = fmt.Sprintf("(%s%s(x + %d))", expr, op, 1+r.Intn(61))
		}
		return expr
	}
	start := fmt.Sprintf("int h = x ^ %d;\n", 1+r.Intn(9999))
	switch family {
	case 0:
		return start + fmt.Sprintf(`outer: for (int i=0; i<5; i++) {
            int j=0;
            while (j<4) {
                j++;
                if (((x+i+j)&3)==0) {
                    if (j==2) continue outer;
                    h=%s;
                } else {
                    if (x==i+j) break outer;
                    h=%s;
                }
            }
        }
        return h;`, mix(), mix())
	case 1:
		stride := 43 + r.Intn(70)
		return start + fmt.Sprintf(`int i=0;
        do {
            switch ((x+i)&3) {
                case 0: h=%s; break;
                case 1: h=%s; break;
                case 2: h=%s; break;
                default: h=%s;
            }
            i++;
        } while (i<3);
        switch (x * %d) {
            case -%d: return h+1;
            case 0: return h-3;
            case %d: return h^5;
            default: return h;
        }`, mix(), mix(), mix(), mix(), stride, stride, stride)
	default:
		return start + fmt.Sprintf(`{
            boolean b=(x>0 && (h&1)==0) || x == -2;
            h += b ? 17 : 11;
        }
        { byte b=(byte)(%s); h+=b; }
        { short s=(short)(%s); h^=s; }
        { char c=(char)(%s); h-=c; }
        { int n=%s; h+=n; }
        { long v=(long)h * 4294967297L; h^=(int)(v >>> 29); }
        { String value=Integer.toHexString(h); h+=value.length(); }
        return h;`, mix(), mix(), mix(), mix())
	}
}

// The external switch reaches every vertex of a directed ring without
// passing through another vertex. A protected division can resume at vertex 1.
func differentialSCC(t *testing.T, name string, entries int, r *rand.Rand) []byte {
	t.Helper()
	c := cf.NewClass(name, "java/lang/Object", cf.ACC_PUBLIC|cf.ACC_SUPER).SetVersion(cf.VersionJava8)
	f := c.AddMethod(cf.ACC_PUBLIC|cf.ACC_STATIC, "walk", "(II)I").Code()
	locals := []cf.VerificationType{{Tag: cf.VerifyInt}, {Tag: cf.VerifyInt}, {Tag: cf.VerifyInt}}
	nodes := make([]*cf.Label, entries)
	for i := range nodes {
		nodes[i] = f.NewLabel()
	}
	done, start, end, handler := f.NewLabel(), f.NewLabel(), f.NewLabel(), f.NewLabel()
	f.Byte(cf.BIPUSH, 1+r.Intn(100)).Store(cf.IntLocal, 2)
	f.Load(cf.IntLocal, 0).TableSwitch(0, nodes[0], nodes...)
	for i, node := range nodes {
		f.Mark(node).AddFrame(node, locals, nil).Load(cf.IntLocal, 1).Branch(cf.IFLE, done).IInc(1, -1)
		f.IInc(2, int16(1+r.Intn(31)))
		if i == 0 {
			f.Load(cf.IntLocal, 2).Load(cf.IntLocal, 0).Mark(start).Emit(cf.IDIV).Mark(end).Store(cf.IntLocal, 2)
		}
	}
	f.Branch(cf.GOTO, nodes[0])
	f.Mark(handler).AddFrame(handler, locals, []cf.VerificationType{{Tag: cf.VerifyObject, Class: "java/lang/ArithmeticException"}})
	f.Emit(cf.POP).IInc(2, -11).Branch(cf.GOTO, nodes[1])
	f.Mark(done).AddFrame(done, locals, nil).Load(cf.IntLocal, 2).Emit(cf.IRETURN)
	f.Catch(start, end, handler, "java/lang/ArithmeticException")
	raw, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	obj, err := classparser.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, attr := range obj.Methods[0].Attributes {
		if code, ok := attr.(*classparser.CodeAttribute); ok {
			graph, err := parseCodeAttributeCFGOracle(code)
			if err != nil {
				t.Fatal(err)
			}
			if graph.Reducible || len(graph.CyclicSCCs) != 1 || len(graph.CyclicSCCs[0].ReachableEntryTargets) != entries {
				t.Fatalf("%s: expected one irreducible SCC with %d reachable entrances, got %+v", name, entries, graph.CyclicSCCs)
			}
			return raw
		}
	}
	t.Fatalf("%s: missing Code attribute", name)
	return raw
}

// Model nested catch/finally by duplicating cleanup on normal and exceptional
// exits and protecting the rethrow with the surrounding handler.
// The extra typed row covers calls 2 and 3, crossing the multi-catch's 1 and
// 2. Three distinct throwing sites make the table order observable.
func differentialProtectedLoop(t *testing.T, name, owner string, r *rand.Rand) []byte {
	t.Helper()
	c := cf.NewClass(name, "java/lang/Object", cf.ACC_PUBLIC|cf.ACC_SUPER).SetVersion(cf.VersionJava8)
	call, err := c.Pool().Methodref(owner, "step", "(I)I")
	if err != nil {
		t.Fatal(err)
	}
	f := c.AddMethod(cf.ACC_PUBLIC|cf.ACC_STATIC, "walk", "(II)I").Code()
	locals := []cf.VerificationType{{Tag: cf.VerifyInt}, {Tag: cf.VerifyInt}, {Tag: cf.VerifyInt}}
	handlerFrame := func(label *cf.Label, typ string) {
		f.Mark(label).AddFrame(label, locals, []cf.VerificationType{{Tag: cf.VerifyObject, Class: typ}})
	}
	loop, first, second, third, last := f.NewLabel(), f.NewLabel(), f.NewLabel(), f.NewLabel(), f.NewLabel()
	multi, crossing, normal, cleanup, outer, done := f.NewLabel(), f.NewLabel(), f.NewLabel(), f.NewLabel(), f.NewLabel(), f.NewLabel()
	onCatch, onCross, onFinally := int16(5+r.Intn(79)), int16(-1-r.Intn(31)), int16(1+r.Intn(20))
	f.Byte(cf.BIPUSH, 1+r.Intn(120)).Store(cf.IntLocal, 2)
	f.Load(cf.IntLocal, 0).Branch(cf.IFLT, second)
	f.Mark(loop).AddFrame(loop, locals, nil).Load(cf.IntLocal, 1).Branch(cf.IFLE, done).IInc(1, -1)
	for i, site := range []*cf.Label{first, second, third} {
		f.Mark(site).Load(cf.IntLocal, 0).Load(cf.IntLocal, 1).Emit(cf.IADD)
		if site == second {
			f.AddFrame(site, locals, nil)
		}
		f.Byte(cf.BIPUSH, i-1).Emit(cf.IADD).CP(cf.INVOKESTATIC, call)
		f.Load(cf.IntLocal, 2).Emit(cf.IADD).Store(cf.IntLocal, 2)
	}
	f.Mark(last).Branch(cf.GOTO, normal)
	handlerFrame(multi, "java/lang/RuntimeException")
	f.Store(cf.RefLocal, 3).IInc(2, onCatch)
	f.Load(cf.IntLocal, 1).Emit(cf.ICONST_1).Emit(cf.IAND).Branch(cf.IFEQ, normal)
	f.Load(cf.RefLocal, 3).Emit(cf.ATHROW)
	handlerFrame(crossing, "java/lang/IllegalArgumentException")
	f.Emit(cf.POP).IInc(2, onCross)
	f.Mark(normal).AddFrame(normal, locals, nil).IInc(2, onFinally).Branch(cf.GOTO, loop)
	handlerFrame(cleanup, "java/lang/Throwable")
	f.IInc(2, onFinally).Emit(cf.ATHROW)
	handlerFrame(outer, "java/lang/RuntimeException")
	f.Emit(cf.POP).IInc(2, -101)
	f.Mark(done).AddFrame(done, locals, nil).Load(cf.IntLocal, 2).Emit(cf.IRETURN)
	f.Catch(first, third, multi, "java/lang/ArithmeticException")
	f.Catch(first, third, multi, "java/lang/IllegalArgumentException")
	f.Catch(second, last, crossing, "java/lang/IllegalArgumentException")
	f.Catch(first, normal, cleanup, "")
	f.Catch(loop, outer, outer, "java/lang/RuntimeException")
	raw, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
