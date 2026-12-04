package core_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	parser "github.com/yaklang/javajive/classparser"
	bc "github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/classparser/decompiler/core"
)

// Four Java boolean sinks consume the same computational int. The numeric
// copy must retain every bit after iinc, including for noncanonical inputs.
func buildWordLocalsClass(t *testing.T) ([]byte, parser.DecompileResult) {
	t.Helper()
	c := bc.NewClass("WordLocals", "java/lang/Object", bc.ACC_PUBLIC|bc.ACC_SUPER)
	c.AddField(9, "flag", "Z")
	field, err := c.Pool().Fieldref("WordLocals", "flag", "Z")
	if err != nil {
		t.Fatal(err)
	}
	c.AddMethod(9, "save", "(Z)V").Code().Load(bc.IntLocal, 0).CP(bc.PUTSTATIC, field).Emit(bc.RETURN)
	save, err := c.Pool().Methodref("WordLocals", "save", "(Z)V")
	if err != nil {
		t.Fatal(err)
	}
	c.AddMethod(9, "saveCall", "(I)V").Code().Load(bc.IntLocal, 0).CP(bc.INVOKESTATIC, save).Emit(bc.RETURN)
	c.AddMethod(9, "asFlag", "(I)Z").Code().Load(bc.IntLocal, 0).Emit(bc.IRETURN)
	c.AddMethod(9, "array", "([ZI)V").Code().Load(bc.RefLocal, 0).Emit(bc.ICONST_0).Load(bc.IntLocal, 1).Emit(core.OP_BASTORE).Emit(bc.RETURN)
	c.AddMethod(9, "numeric", "(I)I").Code().Load(bc.IntLocal, 0).Store(bc.IntLocal, 1).Load(bc.IntLocal, 1).CP(bc.PUTSTATIC, field).IInc(1, 1).Load(bc.IntLocal, 1).Emit(bc.IRETURN)
	c.AddMethod(9, "step", "(Z)I").Code().IInc(0, 1).Load(bc.IntLocal, 0).Emit(bc.IRETURN)
	join := c.AddMethod(9, "choose", "(Ljava/lang/String;Ljava/lang/Object;I)Ljava/lang/Object;").Code()
	end := join.NewLabel()
	join.Load(bc.IntLocal, 2).Branch(bc.IFEQ, end).Load(bc.RefLocal, 1).Store(bc.RefLocal, 0).Mark(end).Load(bc.RefLocal, 0).Emit(bc.ARETURN)
	raw, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	result, err := parser.DecompileWithOptions(raw, parser.DecompileOptions{Mode: parser.Precision})
	if err != nil || len(result.StubMethods) != 0 {
		t.Fatalf("%v, %v", err, result.StubMethods)
	}
	return raw, result
}

func TestSSALocalBooleanSinksPureGo(t *testing.T) {
	_, result := buildWordLocalsClass(t)
	if result.Source == "" {
		t.Fatal("empty decompiled source")
	}
}

func TestSSALocalBooleanSinksCompileAndExecute(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("requires javac")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("requires java")
	}
	raw, result := buildWordLocalsClass(t)
	driver := `class Driver { public static void main(String[] args) { for(int n=-3;n<=3;n++){ boolean[] a={false}; WordLocals.array(a,n); int v=WordLocals.numeric(n); boolean f=WordLocals.flag; WordLocals.saveCall(~n); System.out.println(n+":"+v+":"+f+":"+a[0]+":"+WordLocals.flag+":"+WordLocals.asFlag(n)+":"+WordLocals.step(f)+":"+WordLocals.choose("s",Integer.valueOf(n),n)); } } }`
	run := func(source bool) []byte {
		dir := t.TempDir()
		put := func(name string, b []byte) {
			if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
				t.Fatal(err)
			}
		}
		put("Driver.java", []byte(driver))
		args := []string{"-proc:none", "-g:none", "-cp", dir, "-d", dir, filepath.Join(dir, "Driver.java")}
		if source {
			put("WordLocals.java", []byte(result.Source))
			args = append(args, filepath.Join(dir, "WordLocals.java"))
		} else {
			put("WordLocals.class", raw)
		}
		if out, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s\n%s", out, result.Source)
		}
		out, err := exec.Command(java, "-Xverify:all", "-cp", dir, "Driver").CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return out
	}
	want, got := run(false), run(true)
	if !bytes.Equal(want, got) {
		t.Fatalf("original %q, reconstructed %q\n%s", want, got, result.Source)
	}
}
