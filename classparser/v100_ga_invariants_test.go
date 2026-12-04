package javaclassparser

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

// kotlinc 1.9+ encodes the enum values() clone owner as Object[]. JVMS 4.9.2
// makes every reference array a subtype of Object[], so the call is the same
// array clone; any other owner is still refused.
func TestNativeEnumValuesCloneOwnerObjectArray(t *testing.T) {
	build := func(t *testing.T, owner string) (*ClassObject, *MemberInfo) {
		t.Helper()
		class := classfilebuilder.NewClass("probe/CloneEnum", "java/lang/Enum", 0x4031)
		pool := class.Pool()
		valuesRef, err := pool.Fieldref("probe/CloneEnum", "$VALUES", "[Lprobe/CloneEnum;")
		if err != nil {
			t.Fatal(err)
		}
		cloneRef, err := pool.Methodref(owner, "clone", "()Ljava/lang/Object;")
		if err != nil {
			t.Fatal(err)
		}
		castRef, err := pool.Class("[Lprobe/CloneEnum;")
		if err != nil {
			t.Fatal(err)
		}
		class.AddField(0x101a, "$VALUES", "[Lprobe/CloneEnum;")
		values := class.AddMethod(0x0009, "values", "()[Lprobe/CloneEnum;")
		values.Code().
			CP(classfilebuilder.GETSTATIC, valuesRef).
			CP(classfilebuilder.INVOKEVIRTUAL, cloneRef).
			CP(classfilebuilder.CHECKCAST, castRef).
			Emit(classfilebuilder.ARETURN)
		obj, err := Parse(mustBuildClass(t, class))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range obj.Methods {
			if name, ok := sourceBridgeUTF8(obj, m.NameIndex); ok && name == "values" {
				return obj, m
			}
		}
		t.Fatal("values() not found")
		return nil, nil
	}
	for _, tc := range []struct {
		owner string
		want  bool
	}{
		{"[Lprobe/CloneEnum;", true},
		{"[Ljava/lang/Object;", true},
		{"java/lang/Object", true},
		{"[Ljava/lang/String;", false},
	} {
		obj, method := build(t, tc.owner)
		got := nativeEnumValuesFactoryBackingWithParameterNames(obj, method, nil, true) != nil
		if got != tc.want {
			t.Fatalf("clone owner %s: accepted=%v, want %v", tc.owner, got, tc.want)
		}
	}
}

// JLS 8.4.2: a source class cannot declare two methods with one name and one
// erased parameter list. A compiler-synthetic overload that differs from a
// source method by return type alone is not source; retained rendering keeps
// exactly one declaration.
func TestRetainedSourceDropsSyntheticReturnTypeOverload(t *testing.T) {
	class := classfilebuilder.NewClass("probe/DupSig", "java/lang/Object", 0x0021)
	source := class.AddMethod(0x0009, "pick", "(I)Ljava/lang/Object;")
	source.Code().Emit(classfilebuilder.ACONST_NULL).Emit(classfilebuilder.ARETURN)
	hidden := class.AddMethod(0x1009, "pick", "(I)Ljava/lang/String;")
	hidden.Code().Emit(classfilebuilder.ACONST_NULL).Emit(classfilebuilder.ARETURN)
	raw := mustBuildClass(t, class)

	res, err := DecompileWithOptions(raw, DecompileOptions{Mode: Compatibility, RetainUnprovedSource: true})
	if err != nil {
		t.Fatalf("retained decompile: %v", err)
	}
	if n := strings.Count(res.Source, " pick("); n != 1 {
		t.Fatalf("expected exactly one pick declaration, got %d:\n%s", n, res.Source)
	}
	if !strings.Contains(res.Source, "Object pick(") {
		t.Fatalf("the source-level declaration must survive:\n%s", res.Source)
	}
}

func TestMethodParamSigKeyIgnoresReturnType(t *testing.T) {
	a := methodParamSigKey("m", "(ILjava/lang/String;)Ljava/lang/Object;")
	b := methodParamSigKey("m", "(ILjava/lang/String;)V")
	if a != b {
		t.Fatalf("keys differ across return types: %q vs %q", a, b)
	}
	if a == methodParamSigKey("m", "(I)V") || a == methodParamSigKey("n", "(ILjava/lang/String;)V") {
		t.Fatal("key must distinguish parameters and names")
	}
}

func TestLeadingTypeParamHeaderNestedGenerics(t *testing.T) {
	sig := "<T::Lpkg/Proc<-TK;>;U:Ljava/lang/Object;>(TT;)TT;"
	if got, want := leadingTypeParamHeader(sig), "<T::Lpkg/Proc<-TK;>;U:Ljava/lang/Object;>"; got != want {
		t.Fatalf("leadingTypeParamHeader = %q, want %q", got, want)
	}
	if got := leadingTypeParamHeader("(Ljava/lang/Object;)V"); got != "" {
		t.Fatalf("non-generic signature returned %q", got)
	}
}

func TestInegShortUnaryNumericPromotionCast(t *testing.T) {
	class := classfilebuilder.NewClass("probe/NegShort", "java/lang/Object", 0x0021)
	m := class.AddMethod(0x0009, "absShort", "([S)S")
	c := m.Code()
	c.Load(classfilebuilder.RefLocal, 0).
		Emit(classfilebuilder.ICONST_0).
		Emit(classfilebuilder.SALOAD).
		Store(classfilebuilder.IntLocal, 1).
		Load(classfilebuilder.IntLocal, 1).
		Emit(classfilebuilder.INEG).
		Emit(classfilebuilder.I2S).
		Store(classfilebuilder.IntLocal, 1).
		Load(classfilebuilder.IntLocal, 1).
		Emit(classfilebuilder.IRETURN)
	raw := mustBuildClass(t, class)
	res, err := DecompileWithOptions(raw, DecompileOptions{Mode: Compatibility, RetainUnprovedSource: true})
	if err != nil {
		t.Fatalf("decompile NegShort: %v", err)
	}
	if !strings.Contains(res.Source, "(short)") {
		t.Fatalf("expected (short) narrowing cast on unary-negated short:\n%s", res.Source)
	}
}

func TestImportedSuffixLUBRejectsCrossPackageMatch(t *testing.T) {
	in := "package org.example.render;\nimport java.util.regex.Matcher;\nimport org.example.text.AsciiMatcher;\nimport org.example.text.CharMatcher;\nclass C {\n\tprivate final AsciiMatcher a;\n\tprivate final CharMatcher b;\n\tvoid m(boolean flag) {\n\t\tCharMatcher var1 = (flag) ? (this.b) : (this.a);\n\t}\n}\n"
	out := retypeTernaryThisFieldsToImportedLUB(in)
	if out != in {
		t.Fatalf("cross-package suffix match clobbered proved supertype:\n%s", out)
	}
}

// JLS 14.15: an inner switch nested inside an `if` inside an outer switch arm
// may both break out of the outer switch (skipping the post-if code) and fall
// out of the inner switch into the post-if code. Both Precision and
// Compatibility modes must emit a labelled break on the outer switch and
// preserve the post-if continuation outside the `if`.
func TestNestedSwitchLabelledBreakRoundtrip(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("javac not in PATH")
	}
	javaExe, err := exec.LookPath("java")
	if err != nil {
		t.Skip("java not in PATH")
	}
	const src = `public class NestedSwitchOracle {
    public static String run(String s, boolean perl) {
        StringBuilder out = new StringBuilder();
        int i = 0;
        while (i < s.length()) {
            char c = s.charAt(i);
            outer:
            switch (c) {
                case '\\': {
                    int mark = i;
                    i++;
                    if (perl && i < s.length()) {
                        char n = s.charAt(i++);
                        switch (n) {
                            case 'A': out.append("[BEGIN]"); break outer;
                            case 'b': out.append("[WB]"); break outer;
                            case 'B': out.append("[NWB]"); break outer;
                            case 'Q': {
                                int end = s.indexOf('E', i);
                                if (end < 0) end = s.length();
                                while (i < end) {
                                    out.append('{').append(s.charAt(i++)).append('}');
                                }
                                if (i < s.length()) i++;
                                break outer;
                            }
                            case 'z': out.append("[END]"); break outer;
                            case 'C': throw new IllegalArgumentException("bad");
                            default:
                                i = mark;
                                break;
                        }
                    }
                    // Post-if continuation: must execute when perl==false OR inner switch hits default.
                    if (i < s.length() && s.charAt(i) == '\\') {
                        i++;
                    }
                    if (i < s.length()) {
                        out.append("<ESC:").append(s.charAt(i++)).append('>');
                    }
                    break;
                }
                default:
                    out.append(c);
                    i++;
                    break;
            }
        }
        return out.toString();
    }

    public static void main(String[] args) {
        String[] inputs = {
            "a\\.b\\A\\b\\B\\QxyE\\z\\d",
            "hello\\.",
            "\\w+\\.\\d*",
        };
        for (String in : inputs) {
            System.out.println("T|" + in + "|" + run(in, true));
            System.out.println("F|" + in + "|" + run(in, false));
        }
    }
}
`
	tmp := t.TempDir()
	origDir := filepath.Join(tmp, "orig")
	if err := os.MkdirAll(origDir, 0o755); err != nil {
		t.Fatal(err)
	}
	origJava := filepath.Join(origDir, "NestedSwitchOracle.java")
	if err := os.WriteFile(origJava, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javac, "--release", "8", "-d", origDir, origJava).CombinedOutput(); err != nil {
		t.Fatalf("javac orig: %v\n%s", err, out)
	}
	origOut, err := exec.Command(javaExe, "-Xverify:all", "-cp", origDir, "NestedSwitchOracle").CombinedOutput()
	if err != nil {
		t.Fatalf("java orig: %v\n%s", err, origOut)
	}
	classBytes, err := os.ReadFile(filepath.Join(origDir, "NestedSwitchOracle.class"))
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		opts DecompileOptions
	}{
		{"precision", DecompileOptions{Mode: Precision}},
		{"compatibility", DecompileOptions{Mode: Compatibility, RetainUnprovedSource: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := DecompileWithOptions(classBytes, tc.opts)
			if err != nil {
				t.Fatalf("decompile (%s): %v", tc.name, err)
			}
			rebuiltDir := filepath.Join(tmp, "rebuilt_"+tc.name)
			if err := os.MkdirAll(rebuiltDir, 0o755); err != nil {
				t.Fatal(err)
			}
			rebuiltJava := filepath.Join(rebuiltDir, "NestedSwitchOracle.java")
			if err := os.WriteFile(rebuiltJava, []byte(res.Source), 0o644); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(javac, "--release", "8", "-d", rebuiltDir, rebuiltJava).CombinedOutput(); err != nil {
				t.Fatalf("javac rebuilt (%s): %v\n%s\nSOURCE:\n%s", tc.name, err, out, res.Source)
			}
			rebuiltOut, err := exec.Command(javaExe, "-Xverify:all", "-cp", rebuiltDir, "NestedSwitchOracle").CombinedOutput()
			if err != nil {
				t.Fatalf("java rebuilt (%s): %v\n%s\nSOURCE:\n%s", tc.name, err, rebuiltOut, res.Source)
			}
			if string(rebuiltOut) != string(origOut) {
				t.Fatalf("runtime output mismatch (%s):\norig:\n%s\nrebuilt:\n%s\nSOURCE:\n%s", tc.name, origOut, rebuiltOut, res.Source)
			}
		})
	}
}

// A `while` loop placed immediately after a `switch` starts at the switch's
// merge node, so the loop's back-edge enters mergeNode from a node dominated by
// mergeNode (and transitively by the switch). SwitchRewriter1 must not mistake
// that post-switch back-edge for a switch case break.
func TestPostSwitchWhileLoopPreservesBackEdge(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("javac not in PATH")
	}
	javaExe, err := exec.LookPath("java")
	if err != nil {
		t.Skip("java not in PATH")
	}
	const src = `public class PostSwitchLoopOracle {
    public static String decode(String desc) {
        int dims = 0;
        int i = 0;
        while (i < desc.length() && desc.charAt(i) == '[') {
            dims++;
            i++;
        }
        StringBuilder sb = new StringBuilder();
        switch (desc.charAt(i)) {
            case 'I': sb.append("int"); break;
            case 'J': sb.append("long"); break;
            case 'B': sb.append("byte"); break;
            case 'Z': sb.append("boolean"); break;
            default: throw new IllegalArgumentException(desc);
        }
        while (dims > 0) {
            sb.append("[]");
            dims--;
        }
        return sb.toString();
    }

    public static void main(String[] args) {
        System.out.println(decode("I"));
        System.out.println(decode("[J"));
        System.out.println(decode("[[[B"));
        System.out.println(decode("[[[[Z"));
    }
}
`
	tmp := t.TempDir()
	origDir := filepath.Join(tmp, "orig")
	if err := os.MkdirAll(origDir, 0o755); err != nil {
		t.Fatal(err)
	}
	origJava := filepath.Join(origDir, "PostSwitchLoopOracle.java")
	if err := os.WriteFile(origJava, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javac, "--release", "8", "-d", origDir, origJava).CombinedOutput(); err != nil {
		t.Fatalf("javac orig: %v\n%s", err, out)
	}
	origOut, err := exec.Command(javaExe, "-Xverify:all", "-cp", origDir, "PostSwitchLoopOracle").CombinedOutput()
	if err != nil {
		t.Fatalf("java orig: %v\n%s", err, origOut)
	}
	classBytes, err := os.ReadFile(filepath.Join(origDir, "PostSwitchLoopOracle.class"))
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		opts DecompileOptions
	}{
		{"precision", DecompileOptions{Mode: Precision}},
		{"compatibility", DecompileOptions{Mode: Compatibility, RetainUnprovedSource: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := DecompileWithOptions(classBytes, tc.opts)
			if err != nil {
				t.Fatalf("decompile (%s): %v", tc.name, err)
			}
			rebuiltDir := filepath.Join(tmp, "rebuilt_"+tc.name)
			if err := os.MkdirAll(rebuiltDir, 0o755); err != nil {
				t.Fatal(err)
			}
			rebuiltJava := filepath.Join(rebuiltDir, "PostSwitchLoopOracle.java")
			if err := os.WriteFile(rebuiltJava, []byte(res.Source), 0o644); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(javac, "--release", "8", "-d", rebuiltDir, rebuiltJava).CombinedOutput(); err != nil {
				t.Fatalf("javac rebuilt (%s): %v\n%s\nSOURCE:\n%s", tc.name, err, out, res.Source)
			}
			rebuiltOut, err := exec.Command(javaExe, "-Xverify:all", "-cp", rebuiltDir, "PostSwitchLoopOracle").CombinedOutput()
			if err != nil {
				t.Fatalf("java rebuilt (%s): %v\n%s\nSOURCE:\n%s", tc.name, err, rebuiltOut, res.Source)
			}
			if string(rebuiltOut) != string(origOut) {
				t.Fatalf("runtime output mismatch (%s):\norig:\n%s\nrebuilt:\n%s\nSOURCE:\n%s", tc.name, origOut, rebuiltOut, res.Source)
			}
		})
	}
}
