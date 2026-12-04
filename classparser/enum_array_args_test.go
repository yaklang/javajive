package javaclassparser

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Rebuilding enum argument arrays must preserve contents and effect order.
func TestEnumArrayConstructorArgsRoundTrip(t *testing.T) {
	original, classes := t04CompileRun(t, "17", "EnumArrayArgsMain", map[string]string{
		"EnumArrayArgsMain.java": `public class EnumArrayArgsMain {
  enum Tag {
    FIRST(mark(1), new int[]{mark(2)}, new String[]{markText(3)}, mark(4)),
    SECOND(mark(5), new int[]{mark(6)}, new String[]{markText(7)}, mark(8));

    static int sequence;
    final int lead;
    final int[] values;
    final String[] aliases;
    final int stamp;

    Tag(int lead, int[] values, String[] aliases, int stamp) {
      this.lead = lead;
      this.values = values;
      this.aliases = aliases;
      this.stamp = stamp;
    }

    static int mark(int value) {
      sequence = sequence * 10 + value;
      return value;
    }

    static String markText(int value) {
      sequence = sequence * 10 + value;
      return "alias-" + value;
    }

    int total() {
      int total = lead + stamp;
      for (int value : values) total += value;
      return total;
    }
  }

  public static void main(String[] args) {
    System.out.println(Tag.FIRST.total() + ":" + Tag.SECOND.total() + ":" + Tag.FIRST.aliases[0] + ":" + Tag.sequence);
  }
}`,
	})
	if strings.TrimSpace(original) != "7:19:alias-3:12345678" {
		t.Fatalf("fixture oracle changed: %q, want 7:19:alias-3:12345678", original)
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
		result, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision, Resolve: resolver})
		if err != nil {
			t.Fatalf("decompile %s: %v", name, err)
		}
		if result.Source == "" {
			t.Fatalf("decompile %s produced empty source (status=%s)", name, result.Status)
		}
		allSource.WriteString(result.Source)
		allSource.WriteByte('\n')
		javaFile := filepath.Join(reDir, name+".java")
		if err := os.WriteFile(javaFile, []byte(result.Source), 0o644); err != nil {
			t.Fatal(err)
		}
		javaFiles = append(javaFiles, javaFile)
	}
	source := allSource.String()
	args := append([]string{"-proc:none", "-encoding", "UTF-8", "--release", "17", "-d", outDir}, javaFiles...)
	cmd := exec.Command(javac, args...)
	cmd.Dir = reDir
	cmd.Env = append(os.Environ(), "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("recompile Precision output: %v\n%s\n----- source -----\n%s", err, out, source)
	}
	if !strings.Contains(source, "FIRST(mark(1), new int[]{mark(2)}, new String[]{markText(3)}, mark(4))") || !strings.Contains(source, "SECOND(mark(5), new int[]{mark(6)}, new String[]{markText(7)}, mark(8))") {
		t.Fatalf("enum constant array arguments were not reconstructed:\n%s", source)
	}
	if strings.Contains(source, "FIRST = new Tag(") || strings.Contains(source, "SECOND = new Tag(") {
		t.Fatalf("enum <clinit> still instantiates enum constants:\n%s", source)
	}
	if got := t04RunJava(t, java, outDir, "EnumArrayArgsMain"); got != original {
		t.Fatalf("enum round-trip stdout mismatch: got %q, want %q", got, original)
	}
}

func TestEnumMultipleSpilledArrayArgumentsRoundTrip(t *testing.T) {
	original, classes := t04CompileRun(t, "17", "probe.enumargs.EnumArraySpillMain", map[string]string{
		"EnumArraySpillMain.java": `package probe.enumargs;
public class EnumArraySpillMain {
  enum Code {
    FIRST(new int[]{mark(1), mark(2)}, new String[0]),
    SECOND(new int[]{mark(3), mark(4)}, new String[]{markText(5)}),
    THIRD(new int[]{mark(6)}, new String[0]);

    static int sequence;
    final int[] values;
    final String[] aliases;

    Code(int[] values, String... aliases) {
      this.values = values;
      this.aliases = aliases;
    }

    static int mark(int value) {
      sequence = sequence * 10 + value;
      return value;
    }

    static String markText(int value) {
      sequence = sequence * 10 + value;
      return "alias-" + value;
    }

    int total() {
      int total = 0;
      for (int value : values) total += value;
      return total;
    }
  }

  public static void main(String[] args) {
    System.out.println(Code.FIRST.total() + ":" + Code.SECOND.total() + ":" +
        Code.THIRD.total() + ":" + Code.SECOND.aliases[0] + ":" + Code.sequence);
  }
}`,
	})
	want := "3:7:6:alias-5:123456\n"
	if strings.ReplaceAll(original, "\r\n", "\n") != want {
		t.Fatalf("independent javac/java oracle changed: got %q want %q", original, want)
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
		result, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision, Resolve: resolver})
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
	if !strings.Contains(allSource.String(), "SECOND(new int[]{mark(3),mark(4)}") || !strings.Contains(allSource.String(), "markText(5)") {
		t.Fatalf("enum spill arguments were not restored at their source positions:\n%s", allSource.String())
	}
	if strings.Contains(allSource.String(), "SECOND(var") || strings.Contains(allSource.String(), "THIRD(var") {
		t.Fatalf("enum constants still reference <clinit> locals:\n%s", allSource.String())
	}
	args := append([]string{"-proc:none", "-encoding", "UTF-8", "--release", "17", "-d", outDir}, javaFiles...)
	cmd := exec.Command(javac, args...)
	cmd.Dir = reDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("recompile Precision output: %v\n%s\n----- source -----\n%s", err, out, allSource.String())
	}
	if got := t04RunJava(t, java, outDir, "probe.enumargs.EnumArraySpillMain"); got != original {
		t.Fatalf("enum spill runtime mismatch: got %q want %q", got, want)
	}
}
