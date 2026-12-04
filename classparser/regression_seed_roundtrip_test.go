package javaclassparser

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestImmediateZeroArgCheckcastInvokeRoundTrip(t *testing.T) {
	if _, err := exec.LookPath("javac"); err != nil {
		t.Skipf("javac unavailable: %v", err)
	}
	if _, err := exec.LookPath("java"); err != nil {
		t.Skipf("java unavailable: %v", err)
	}

	dir := t.TempDir()
	sourcePath := filepath.Join(dir, "ImmediateCheckcast.java")
	source := `import java.lang.reflect.Method;
public final class ImmediateCheckcast {
  static boolean isDefault(Object value) { return Boolean.TRUE.equals(value); }
  public static boolean present(Method method, Object target, Object value) throws Exception {
    return method == null ? !isDefault(value) : ((Boolean) method.invoke(target)).booleanValue();
  }
  public static void main(String[] args) throws Exception {
    Method method = args.length == 0 ? null : Boolean.class.getMethod("booleanValue");
    Object value = args.length == 0 ? Boolean.TRUE : Boolean.FALSE;
    System.out.print(present(method, Boolean.TRUE, value));
  }
}`
	if err := os.WriteFile(sourcePath, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	compile := exec.Command("javac", "--release", "8", "-d", dir, sourcePath)
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile fixture: %v\n%s", err, output)
	}
	classBytes, err := os.ReadFile(filepath.Join(dir, "ImmediateCheckcast.class"))
	if err != nil {
		t.Fatal(err)
	}

	on, err := Decompile(classBytes)
	if err != nil {
		t.Fatalf("decompile enabled: %v", err)
	}
	if !strings.Contains(on, "((Boolean)") || !strings.Contains(on, ").booleanValue()") {
		t.Fatalf("expected branch-local checked cast in invocation expression, got:\n%s", on)
	}
	decompiledPath := filepath.Join(dir, "roundtrip", "ImmediateCheckcast.java")
	if err := os.MkdirAll(filepath.Dir(decompiledPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(decompiledPath, []byte(on), 0o644); err != nil {
		t.Fatal(err)
	}
	compileDecompiled := exec.Command("javac", "--release", "8", "-d", filepath.Dir(decompiledPath), decompiledPath)
	if output, err := compileDecompiled.CombinedOutput(); err != nil {
		t.Fatalf("compile decompiled fixture: %v\n%s\n%s", err, output, on)
	}

	run := func(classPath string, args ...string) string {
		t.Helper()
		cmdArgs := append([]string{"-Xverify:all", "-cp", classPath, "ImmediateCheckcast"}, args...)
		output, err := exec.Command("java", cmdArgs...).CombinedOutput()
		if err != nil {
			t.Fatalf("run fixture %v: %v\n%s", args, err, output)
		}
		return string(output)
	}
	for _, args := range [][]string{nil, {"present"}} {
		original := run(dir, args...)
		rebuilt := run(filepath.Dir(decompiledPath), args...)
		if original != rebuilt {
			t.Errorf("args=%v: original %q, rebuilt %q", args, original, rebuilt)
		}
	}

}

func TestNonConditionalForkDiamondRoundTrip(t *testing.T) {
	if _, err := exec.LookPath("javac"); err != nil {
		t.Skipf("javac unavailable: %v", err)
	}
	if _, err := exec.LookPath("java"); err != nil {
		t.Skipf("java unavailable: %v", err)
	}

	dir := t.TempDir()
	sourcePath := filepath.Join(dir, "WeakPhi.java")
	source := `import java.lang.ref.WeakReference;
public final class WeakPhi {
  static String select(WeakReference<String> ref) {
    String value = ref == null ? null : ref.get();
    return value == null ? "missing" : value;
  }
  public static void main(String[] args) {
    System.out.print(select(null) + "," + select(new WeakReference<String>("alive")));
  }
}`
	if err := os.WriteFile(sourcePath, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	compile := exec.Command("javac", "--release", "8", "-d", dir, sourcePath)
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile fixture: %v\n%s", err, output)
	}
	classBytes, err := os.ReadFile(filepath.Join(dir, "WeakPhi.class"))
	if err != nil {
		t.Fatal(err)
	}
	reconstructed, err := Decompile(classBytes)
	if err != nil {
		t.Fatalf("decompile fixture: %v", err)
	}
	rebuiltDir := filepath.Join(dir, "rebuilt")
	if err := os.MkdirAll(rebuiltDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rebuiltPath := filepath.Join(rebuiltDir, "WeakPhi.java")
	if err := os.WriteFile(rebuiltPath, []byte(reconstructed), 0o644); err != nil {
		t.Fatal(err)
	}
	compileRebuilt := exec.Command("javac", "--release", "8", "-d", rebuiltDir, rebuiltPath)
	if output, err := compileRebuilt.CombinedOutput(); err != nil {
		t.Fatalf("compile reconstructed fixture: %v\n%s\n%s", err, output, reconstructed)
	}
	run := func(classPath, name string) string {
		t.Helper()
		output, err := exec.Command("java", "-Xverify:all", "-cp", classPath, "WeakPhi").CombinedOutput()
		if err != nil {
			t.Fatalf("run %s fixture: %v\n%s\n%s", name, err, output, reconstructed)
		}
		return string(output)
	}
	if original, rebuilt := run(dir, "original"), run(rebuiltDir, "reconstructed"); original != rebuilt {
		t.Fatalf("original output %q differs from reconstructed output %q\n%s", original, rebuilt, reconstructed)
	}
}
