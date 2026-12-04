package javaclassparser

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCtorDelegationArgumentSpillsRoundTrip(t *testing.T) {
	original, classes := t04CompileRun(t, "17", "CtorDelegationSpillMain", map[string]string{
		"CtorDelegationSpillMain.java": `public class CtorDelegationSpillMain {
  static final class Pair<F, S> {
    final F first;
    final S second;
    Pair(F first, S second) { this.first = first; this.second = second; }
    F first() { System.out.print("A"); return first; }
    S second() { System.out.print("B"); return second; }
  }

  static final class Target {
    final int seed;
    final double[] first;
    final double[] second;
    Target(int seed, Pair<double[], double[]> pair) { this(seed, pair.first(), pair.second()); }
    Target(int seed, double[] first, double[] second) { this.seed = seed; this.first = first; this.second = second; }
    double total() { return seed + first[0] + second[0]; }
  }

  public static void main(String[] args) {
    Target target = new Target(2, new Pair<>(new double[]{2}, new double[]{5}));
    System.out.println(":" + target.total());
  }
}`,
	})
	if original != "AB:9.0\n" {
		t.Fatalf("independent javac/java oracle changed: got %q", original)
	}
	javac, java := t04Tools(t)
	resolver := func(internalName string) ([]byte, bool) {
		base := internalName
		if i := strings.LastIndexByte(internalName, '/'); i >= 0 {
			base = internalName[i+1:]
		}
		b, ok := classes[base]
		return b, ok
	}
	reDir, outDir := t.TempDir(), t.TempDir()
	var javaFiles []string
	var allSource strings.Builder
	for name, raw := range classes {
		result, err := DecompileWithOptions(raw, DecompileOptions{Mode: Compatibility, Resolve: resolver})
		if err != nil {
			t.Fatalf("decompile %s: %v", name, err)
		}
		allSource.WriteString(result.Source)
		allSource.WriteByte('\n')
		path := filepath.Join(reDir, name+".java")
		if err := os.WriteFile(path, []byte(result.Source), 0o644); err != nil {
			t.Fatal(err)
		}
		javaFiles = append(javaFiles, path)
	}
	source := allSource.String()
	args := append([]string{"-proc:none", "-encoding", "UTF-8", "--release", "17", "-d", outDir}, javaFiles...)
	cmd := exec.Command(javac, args...)
	cmd.Dir = reDir
	cmd.Env = append(os.Environ(), "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("recompile compatibility output: %v\n%s\n----- source -----\n%s", err, out, source)
	}
	if strings.Contains(source, "this(var2,") || !strings.Contains(source, "this(var1,((double[])(var2.first())),((double[])(var2.second())));") {
		t.Fatalf("delegating constructor spills were not folded in evaluation order:\n%s", source)
	}
	if got := t04RunJava(t, java, outDir, "CtorDelegationSpillMain"); got != original {
		t.Fatalf("delegating constructor runtime mismatch: got %q want %q", got, original)
	}
}
