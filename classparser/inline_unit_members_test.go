package javaclassparser

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetectCrossingExceptionHandlers(t *testing.T) {
	a, b, ok := detectCrossingExceptionHandlers([]*ExceptionTableEntry{
		{StartPc: 6, EndPc: 12, HandlerPc: 20, CatchType: 1},
		{StartPc: 9, EndPc: 15, HandlerPc: 25, CatchType: 2},
	})
	if !ok || a.StartPc != 6 || b.StartPc != 9 {
		t.Fatalf("expected crossing [6,12) and [9,15), got ok=%v a=%+v b=%+v", ok, a, b)
	}
	if _, _, ok := detectCrossingExceptionHandlers([]*ExceptionTableEntry{
		{StartPc: 6, EndPc: 15, HandlerPc: 20, CatchType: 1},
		{StartPc: 9, EndPc: 12, HandlerPc: 25, CatchType: 2},
	}); ok {
		t.Fatal("nested exception ranges must not be flagged as crossing")
	}
	if _, _, ok := detectCrossingExceptionHandlers([]*ExceptionTableEntry{
		{StartPc: 0, EndPc: 5, HandlerPc: 20, CatchType: 1},
		{StartPc: 5, EndPc: 10, HandlerPc: 25, CatchType: 2},
	}); ok {
		t.Fatal("disjoint exception ranges must not be flagged as crossing")
	}
}

func TestInlineInnerClassesResolvesNestmateAndEnumSwitch(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("javac not in PATH")
	}
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src", "demo")
	outDir := filepath.Join(dir, "classes")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	javaSrc := `package demo;
public class OuterUnit {
    private int secret = 7;
    enum Kind { A, B }
    static class Peer {
        static int read(OuterUnit o, Kind k) {
            int $local = o.secret;
            switch (k) {
                case A: return $local + 1;
                case B: return $local + 2;
                default: return 0;
            }
        }
    }
    public static int run() {
        return Peer.read(new OuterUnit(), Kind.B);
    }
}
`
	srcFile := filepath.Join(srcDir, "OuterUnit.java")
	if err := os.WriteFile(srcFile, []byte(javaSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(javac, "--release", "17", "-d", outDir, srcFile)
	if out, err := cmd.CombinedOutput(); err != nil {
		cmd = exec.Command(javac, "-d", outDir, srcFile)
		if out2, err2 := cmd.CombinedOutput(); err2 != nil {
			t.Fatalf("javac failed: %v\n%s\n%s", err2, out, out2)
		}
	}
	outerBytes, err := os.ReadFile(filepath.Join(outDir, "demo", "OuterUnit.class"))
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(internal string) ([]byte, bool) {
		p := filepath.Join(outDir, filepath.FromSlash(internal)+".class")
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, false
		}
		return b, true
	}
	res, err := DecompileWithOptions(outerBytes, DecompileOptions{
		Resolve:            resolve,
		InlineInnerClasses: true,
		Limits:             Limits{MaxASTDepth: 512, MaxOutputBytes: 32 << 20},
	})
	if err != nil {
		t.Fatalf("DecompileWithOptions: %v", err)
	}
	if strings.Contains(res.Source, "OuterUnit$Peer") || strings.Contains(res.Source, "OuterUnit$Kind") {
		t.Fatalf("expected binary '$' inner-class names to be resolved to '.', got:\n%s", res.Source)
	}
	if !strings.Contains(res.Source, "static class Peer") || !strings.Contains(res.Source, "enum Kind") {
		t.Fatalf("expected inlined Peer and Kind declarations, got:\n%s", res.Source)
	}
	if strings.Contains(res.Source, "$SwitchMap$") {
		t.Fatalf("expected synthetic $SwitchMap$ to fold into enum switch, got:\n%s", res.Source)
	}
	// Verify round-trip compilation with javac.
	recompDir := filepath.Join(dir, "recomp")
	recompSrc := filepath.Join(recompDir, "demo", "OuterUnit.java")
	if err := os.MkdirAll(filepath.Dir(recompSrc), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(recompSrc, []byte(res.Source), 0o644); err != nil {
		t.Fatal(err)
	}
	recompCmd := exec.Command(javac, "-d", recompDir, recompSrc)
	if out, err := recompCmd.CombinedOutput(); err != nil {
		t.Fatalf("recompiled javac failed: %v\n%s\nSource:\n%s", err, out, res.Source)
	}
}
