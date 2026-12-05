package rewriter_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cp "github.com/yaklang/javajive/classparser"
	cf "github.com/yaklang/javajive/classparser/classfilebuilder"
)

func TestDispatcherPrecisionExecution(t *testing.T) {
	for _, name := range []string{"ResumeCall", "ResumeThrow", "ResumeStore", "ResumeStack", "ResumeShared", "ResumePop", "ClosedCatch", "ClosedStore", "BooleanLoop", "CappedLoop"} {
		t.Run(name, func(t *testing.T) {
			java, err := exec.LookPath("java")
			if err != nil {
				t.Skip("java unavailable")
			}
			javac, err := exec.LookPath("javac")
			if err != nil {
				t.Skip("javac unavailable")
			}
			c := cf.NewClass(name, "java/lang/Object", cf.ACC_PUBLIC|cf.ACC_SUPER)
			pool := c.Pool()
			index := func(id uint16, err error) uint16 {
				if err != nil {
					t.Fatal(err)
				}
				return id
			}
			counter := index(pool.Fieldref(name, "calls", "I"))
			c.AddField(cf.ACC_PUBLIC|cf.ACC_STATIC, "calls", "I")
			mark := index(pool.Methodref(name, "mark", "(I)I"))
			m := c.AddMethod(cf.ACC_PUBLIC|cf.ACC_STATIC, "mark", "(I)I").Code()
			m.CP(cf.GETSTATIC, counter).Emit(cf.ICONST_1).Emit(cf.IADD).CP(cf.PUTSTATIC, counter)
			m.Byte(cf.BIPUSH, 12).Load(cf.IntLocal, 0).Emit(cf.IDIV).Emit(cf.IRETURN)
			desc := "(Ljava/lang/ArithmeticException;)I"
			if name == "ResumeShared" {
				desc = "(Ljava/lang/Object;)I"
			}
			recover := index(pool.Methodref(name, "recover", desc))
			h := c.AddMethod(cf.ACC_PUBLIC|cf.ACC_STATIC, "recover", desc).Code()
			nonnull := h.NewLabel()
			h.Load(cf.RefLocal, 0)
			if name == "ResumeShared" {
				h.CP(cf.INSTANCEOF, index(pool.Class("java/lang/String"))).Branch(cf.IFNE, nonnull)
			} else {
				h.Branch(cf.IFNONNULL, nonnull)
			}
			h.Byte(cf.BIPUSH, 91).Emit(cf.IRETURN).Mark(nonnull).Byte(cf.BIPUSH, 77).Emit(cf.IRETURN)
			f := c.AddMethod(cf.ACC_PUBLIC|cf.ACC_STATIC, "run", "(II)I").Code()
			a, b, exit := f.NewLabel(), f.NewLabel(), f.NewLabel()
			start, end, handler := f.NewLabel(), f.NewLabel(), f.NewLabel()
			f.Emit(cf.ICONST_1).Store(cf.IntLocal, 2)
			switch name {
			case "CappedLoop":
				for i := 0; i < 300; i++ {
					f.IInc(2, 1)
				}
				f.Load(cf.IntLocal, 0).Branch(cf.IFEQ, a).Branch(cf.GOTO, b)
				f.Mark(a).IInc(2, 3)
			case "ClosedCatch", "ClosedStore":
				join := f.NewLabel()
				f.Mark(start).Byte(cf.BIPUSH, 12).Load(cf.IntLocal, 0).Emit(cf.IDIV).Store(cf.IntLocal, 2).Mark(end).Branch(cf.GOTO, join)
				f.Mark(handler)
				if name == "ClosedStore" {
					f.Store(cf.RefLocal, 3).Load(cf.RefLocal, 3).CP(cf.INVOKESTATIC, recover)
				} else {
					f.Emit(cf.POP).Byte(cf.BIPUSH, 19)
				}
				f.Store(cf.IntLocal, 2)
				f.Mark(join).Load(cf.IntLocal, 0).Branch(cf.IFEQ, a).Branch(cf.GOTO, b)
				f.Mark(a).IInc(2, 3)
			case "BooleanLoop":
				yes, no, join := f.NewLabel(), f.NewLabel(), f.NewLabel()
				f.Load(cf.IntLocal, 0).Branch(cf.IFLT, yes).Load(cf.IntLocal, 1).Branch(cf.IFLE, no)
				f.Load(cf.IntLocal, 0).CP(cf.INVOKESTATIC, mark).Branch(cf.IFLE, no)
				f.Mark(yes).Emit(cf.ICONST_1).Branch(cf.GOTO, join).Mark(no).Emit(cf.ICONST_0)
				f.Mark(join).Store(cf.IntLocal, 2).Load(cf.IntLocal, 0).Branch(cf.IFEQ, a).Branch(cf.GOTO, b)
				f.Mark(a).IInc(2, 3)
			default:
				cls := index(pool.Class("Box"))
				value := index(pool.Fieldref("Box", "value", "I"))
				init := index(pool.Methodref("Box", "<init>", "(II)V"))
				dispatch := f.NewLabel()
				f.Load(cf.IntLocal, 0).Byte(cf.BIPUSH, -2).Branch(cf.IF_ICMPNE, dispatch)
				if name == "ResumeShared" {
					f.LDC(index(pool.String("normal ingress")))
				} else {
					f.Emit(cf.ACONST_NULL)
				}
				f.Branch(cf.GOTO, handler)
				f.Mark(dispatch).Load(cf.IntLocal, 0).TableSwitch(0, start, a, b)
				f.Mark(start).IInc(2, 1)
				f.Mark(a).CP(cf.NEW, cls).Emit(cf.DUP).Load(cf.IntLocal, 0).CP(cf.INVOKESTATIC, mark)
				f.Emit(cf.DUP).Store(cf.IntLocal, 3).Load(cf.IntLocal, 3).CP(cf.INVOKESPECIAL, init)
				f.Store(cf.RefLocal, 4).Mark(end).Load(cf.RefLocal, 4).CP(cf.GETFIELD, value).Store(cf.IntLocal, 2)
			}
			f.Mark(b).IInc(1, -1).Load(cf.IntLocal, 1).Branch(cf.IFLE, exit).Branch(cf.GOTO, a)
			f.Mark(exit).Load(cf.IntLocal, 2).Emit(cf.IRETURN)
			switch name {
			case "ResumeThrow":
				f.Mark(handler).Emit(cf.ATHROW)
			case "ResumePop":
				f.Mark(handler).Emit(cf.POP).Byte(cf.BIPUSH, 53).Emit(cf.IRETURN)
			case "ResumeStore", "ResumeStack", "ResumeCall", "ResumeShared":
				f.Mark(handler)
				if name == "ResumeStore" {
					f.Store(cf.RefLocal, 5).Load(cf.RefLocal, 5)
				}
				if name == "ResumeStack" {
					f.Emit(cf.ICONST_0).Emit(cf.POP)
				}
				f.CP(cf.INVOKESTATIC, recover).Emit(cf.IRETURN)
			}
			if name != "BooleanLoop" && name != "CappedLoop" {
				f.Catch(start, end, handler, "java/lang/ArithmeticException")
			}
			raw, err := c.Bytes()
			if err != nil {
				t.Fatal(err)
			}
			old, rebuilt, driver := t.TempDir(), t.TempDir(), t.TempDir()
			write := func(dir, filename string, data []byte) {
				if err := os.WriteFile(filepath.Join(dir, filename), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			run := func(dir, tool string, args ...string) string {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, tool, args...)
				cmd.Dir = dir
				data, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("%v: %s", err, data)
				}
				return string(data)
			}
			write(old, name+".class", raw)
			write(driver, "Driver.java", []byte(`class Driver {
				public static void main(String[] args) {
					for (int i=-2; i<=2; i++) for (int j=0; j<=3; j++) {
						try { System.out.print(`+name+`.run(i,j)); }
						catch (RuntimeException ex) { System.out.print(ex.getClass().getName()); }
						System.out.println("/" + `+name+`.calls);
					}
				}
			}`))
			write(driver, "Box.java", []byte(`class Box {
				static { `+name+`.calls = 10 * `+name+`.calls + 5; }
				final int value;
				Box(int x, int y) { value = x + y; }
			}`))
			run(driver, javac, "-proc:none", "-cp", old, "Driver.java", "Box.java")
			execute := func(dir string) string {
				return run(driver, java, "-Xverify:all", "-cp", dir+string(os.PathListSeparator)+driver, "Driver")
			}
			want := execute(old)
			result, err := cp.DecompileWithOptions(raw, cp.DecompileOptions{Mode: cp.Precision})
			if err != nil || strings.Contains(result.Source, "yak-decompiler") {
				t.Fatalf("decompile: %v %+v\n%s", err, result.Diagnostics, result.Source)
			}
			if (name == "ClosedCatch" || name == "ClosedStore") && (strings.Contains(result.Source, "jdecState") || !strings.Contains(result.Source, "catch(ArithmeticException")) {
				t.Fatalf("closed region was not structured locally\n%s", result.Source)
			}
			if name == "CappedLoop" && !strings.Contains(result.Source, "jdecState") {
				t.Fatal("expected dispatcher after the local splitting limit")
			}
			write(rebuilt, name+".java", []byte(result.Source))
			run(rebuilt, javac, "-proc:none", "-cp", driver, name+".java")
			if got := execute(rebuilt); got != want {
				t.Fatalf("original\n%srebuilt\n%s", want, got)
			}
		})
	}
}
