package javaclassparser

import (
	"bytes"
	"encoding/binary"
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

type miniCP struct {
	buf   bytes.Buffer
	count uint16
}

func (cp *miniCP) utf8(s string) uint16 {
	cp.count++
	cp.buf.WriteByte(1)
	_ = binary.Write(&cp.buf, binary.BigEndian, uint16(len(s)))
	cp.buf.WriteString(s)
	return cp.count
}

func (cp *miniCP) class(name string) uint16 {
	nIdx := cp.utf8(name)
	cp.count++
	cp.buf.WriteByte(7)
	_ = binary.Write(&cp.buf, binary.BigEndian, nIdx)
	return cp.count
}

func (cp *miniCP) nameAndType(name, desc string) uint16 {
	nIdx := cp.utf8(name)
	dIdx := cp.utf8(desc)
	cp.count++
	cp.buf.WriteByte(12)
	_ = binary.Write(&cp.buf, binary.BigEndian, nIdx)
	_ = binary.Write(&cp.buf, binary.BigEndian, dIdx)
	return cp.count
}

func (cp *miniCP) fieldRef(classIdx, natIdx uint16) uint16 {
	cp.count++
	cp.buf.WriteByte(9)
	_ = binary.Write(&cp.buf, binary.BigEndian, classIdx)
	_ = binary.Write(&cp.buf, binary.BigEndian, natIdx)
	return cp.count
}

func (cp *miniCP) methodRef(classIdx, natIdx uint16) uint16 {
	cp.count++
	cp.buf.WriteByte(10)
	_ = binary.Write(&cp.buf, binary.BigEndian, classIdx)
	_ = binary.Write(&cp.buf, binary.BigEndian, natIdx)
	return cp.count
}

func buildMiniOuterAndInnerClasses() (outerBytes, innerBytes []byte) {
	writeInnerClassesAttr := func(out *bytes.Buffer, attrName, innerCls, outerCls, innerName, innerFlags uint16) {
		_ = binary.Write(out, binary.BigEndian, attrName)
		_ = binary.Write(out, binary.BigEndian, uint32(10))
		_ = binary.Write(out, binary.BigEndian, uint16(1))
		_ = binary.Write(out, binary.BigEndian, innerCls)
		_ = binary.Write(out, binary.BigEndian, outerCls)
		_ = binary.Write(out, binary.BigEndian, innerName)
		_ = binary.Write(out, binary.BigEndian, innerFlags)
	}

	// Build Outer.class with InnerClasses entry (innerFlags=0, non-static).
	{
		var cp miniCP
		outerCls := cp.class("Outer")
		objCls := cp.class("java/lang/Object")
		innerCls := cp.class("Outer$Inner")
		innerSimple := cp.utf8("Inner")
		icAttr := cp.utf8("InnerClasses")

		var out bytes.Buffer
		_ = binary.Write(&out, binary.BigEndian, uint32(0xCAFEBABE))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(55))
		_ = binary.Write(&out, binary.BigEndian, cp.count+1)
		out.Write(cp.buf.Bytes())
		_ = binary.Write(&out, binary.BigEndian, uint16(0x0021))
		_ = binary.Write(&out, binary.BigEndian, outerCls)
		_ = binary.Write(&out, binary.BigEndian, objCls)
		_ = binary.Write(&out, binary.BigEndian, uint16(0)) // interfaces
		_ = binary.Write(&out, binary.BigEndian, uint16(0)) // fields
		_ = binary.Write(&out, binary.BigEndian, uint16(0)) // methods
		_ = binary.Write(&out, binary.BigEndian, uint16(1)) // attributes
		writeInnerClassesAttr(&out, icAttr, innerCls, outerCls, innerSimple, 0)
		outerBytes = out.Bytes()
	}

	// Build Outer$Inner.class with final synthetic Outer this$0; and <init>(LOuter;)V.
	{
		var cp miniCP
		innerCls := cp.class("Outer$Inner")
		objCls := cp.class("java/lang/Object")
		outerCls := cp.class("Outer")
		innerSimple := cp.utf8("Inner")
		icAttr := cp.utf8("InnerClasses")
		this0Name := cp.utf8("this$0")
		this0Desc := cp.utf8("LOuter;")
		this0Ref := cp.fieldRef(innerCls, cp.nameAndType("this$0", "LOuter;"))
		initName := cp.utf8("<init>")
		initDesc := cp.utf8("(LOuter;)V")
		objInitRef := cp.methodRef(objCls, cp.nameAndType("<init>", "()V"))
		codeAttr := cp.utf8("Code")

		// aload_0; aload_1; putfield this0Ref; aload_0; invokespecial objInitRef; return
		code := []byte{
			0x2a, 0x2b, 0xb5, byte(this0Ref >> 8), byte(this0Ref),
			0x2a, 0xb7, byte(objInitRef >> 8), byte(objInitRef),
			0xb1,
		}

		var out bytes.Buffer
		_ = binary.Write(&out, binary.BigEndian, uint32(0xCAFEBABE))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(55))
		_ = binary.Write(&out, binary.BigEndian, cp.count+1)
		out.Write(cp.buf.Bytes())
		_ = binary.Write(&out, binary.BigEndian, uint16(0x0020))
		_ = binary.Write(&out, binary.BigEndian, innerCls)
		_ = binary.Write(&out, binary.BigEndian, objCls)
		_ = binary.Write(&out, binary.BigEndian, uint16(0)) // interfaces
		// 1 field: final synthetic Outer this$0;
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		_ = binary.Write(&out, binary.BigEndian, uint16(0x1010))
		_ = binary.Write(&out, binary.BigEndian, this0Name)
		_ = binary.Write(&out, binary.BigEndian, this0Desc)
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		// 1 method: <init>(LOuter;)V
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, initName)
		_ = binary.Write(&out, binary.BigEndian, initDesc)
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		_ = binary.Write(&out, binary.BigEndian, codeAttr)
		_ = binary.Write(&out, binary.BigEndian, uint32(12+len(code)))
		_ = binary.Write(&out, binary.BigEndian, uint16(2)) // max_stack
		_ = binary.Write(&out, binary.BigEndian, uint16(2)) // max_locals
		_ = binary.Write(&out, binary.BigEndian, uint32(len(code)))
		out.Write(code)
		_ = binary.Write(&out, binary.BigEndian, uint16(0)) // exception_table
		_ = binary.Write(&out, binary.BigEndian, uint16(0)) // code attributes
		// 1 class attribute: InnerClasses
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		writeInnerClassesAttr(&out, icAttr, innerCls, outerCls, innerSimple, 0)
		innerBytes = out.Bytes()
	}
	return outerBytes, innerBytes
}

func TestInlineInnerClassesPromotesExplicitOuterCaptureToStatic(t *testing.T) {
	if got := formatInlineMemberAccessFlags("final", 0, false, false, false, true); got != "static final" {
		t.Fatalf("forceStatic package-private final = %q, want %q", got, "static final")
	}
	if got := formatInlineMemberAccessFlags("public final", 0x0002, false, false, false, true); got != "private static final" {
		t.Fatalf("forceStatic private final = %q, want %q", got, "private static final")
	}
	if got := formatInlineMemberAccessFlags("static final", 0x0008, false, false, false, true); got != "static final" {
		t.Fatalf("already static = %q, want %q", got, "static final")
	}
	if got := formatInlineMemberAccessFlags("abstract", 0, true, false, false, true); got != "abstract" {
		t.Fatalf("interface must not get static = %q", got)
	}
	if got := formatInlineMemberAccessFlags("final", 0, false, true, false, true); got != "final" {
		t.Fatalf("enum must not get static = %q", got)
	}
	if got := formatInlineMemberAccessFlags("final", 0, false, false, true, true); got != "final" {
		t.Fatalf("record must not get static = %q", got)
	}

	outerBytes, innerBytes := buildMiniOuterAndInnerClasses()
	innerObj, err := Parse(innerBytes)
	if err != nil {
		t.Fatalf("Parse(inner): %v", err)
	}
	if !inlineMemberNeedsStatic(innerObj, "Outer") {
		t.Fatal("expected inlineMemberNeedsStatic = true for this$0 field")
	}
	if inlineMemberNeedsStatic(innerObj, "Other") {
		t.Fatal("expected inlineMemberNeedsStatic = false for mismatched outer descriptor")
	}

	// Java 18+ elided this$0 case: constructor still takes (LOuter;I)V.
	{
		var cp miniCP
		innerCls := cp.class("Outer$Elided")
		objCls := cp.class("java/lang/Object")
		initName := cp.utf8("<init>")
		initDesc := cp.utf8("(LOuter;I)V")
		var out bytes.Buffer
		_ = binary.Write(&out, binary.BigEndian, uint32(0xCAFEBABE))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(62))
		_ = binary.Write(&out, binary.BigEndian, cp.count+1)
		out.Write(cp.buf.Bytes())
		_ = binary.Write(&out, binary.BigEndian, uint16(0x0020))
		_ = binary.Write(&out, binary.BigEndian, innerCls)
		_ = binary.Write(&out, binary.BigEndian, objCls)
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, initName)
		_ = binary.Write(&out, binary.BigEndian, initDesc)
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		elidedObj, err := Parse(out.Bytes())
		if err != nil {
			t.Fatalf("Parse(elided): %v", err)
		}
		if !inlineMemberNeedsStatic(elidedObj, "Outer") {
			t.Fatal("expected inlineMemberNeedsStatic = true for Java 18+ <init>(LOuter;I)V")
		}
	}

	// Ordinary static nested class with no outer capture returns false.
	{
		var cp miniCP
		innerCls := cp.class("Outer$Plain")
		objCls := cp.class("java/lang/Object")
		initName := cp.utf8("<init>")
		initDesc := cp.utf8("()V")
		var out bytes.Buffer
		_ = binary.Write(&out, binary.BigEndian, uint32(0xCAFEBABE))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(55))
		_ = binary.Write(&out, binary.BigEndian, cp.count+1)
		out.Write(cp.buf.Bytes())
		_ = binary.Write(&out, binary.BigEndian, uint16(0x0020))
		_ = binary.Write(&out, binary.BigEndian, innerCls)
		_ = binary.Write(&out, binary.BigEndian, objCls)
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, initName)
		_ = binary.Write(&out, binary.BigEndian, initDesc)
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		plainObj, err := Parse(out.Bytes())
		if err != nil {
			t.Fatalf("Parse(plain): %v", err)
		}
		if inlineMemberNeedsStatic(plainObj, "Outer") {
			t.Fatal("expected inlineMemberNeedsStatic = false for plain nested class")
		}
	}

	res, err := DecompileWithOptions(outerBytes, DecompileOptions{
		Resolve: func(internal string) ([]byte, bool) {
			if internal == "Outer$Inner" {
				return innerBytes, true
			}
			return nil, false
		},
		InlineInnerClasses: true,
		Limits:             Limits{MaxASTDepth: 512, MaxOutputBytes: 32 << 20},
	})
	if err != nil {
		t.Fatalf("DecompileWithOptions: %v", err)
	}
	if !strings.Contains(res.Source, "static class Inner") {
		t.Fatalf("expected inlined Inner to be declared static, got:\n%s", res.Source)
	}
	if !strings.Contains(res.Source, "final Outer this$0;") {
		t.Fatalf("expected explicit synthetic this$0 field preserved, got:\n%s", res.Source)
	}
}

func TestInlineInnerClassesNonStaticInnerCompilesAndRuns(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("javac not in PATH")
	}
	javaBin, err := exec.LookPath("java")
	if err != nil {
		t.Skip("java not in PATH")
	}
	dir := t.TempDir()
	outDir := filepath.Join(dir, "classes")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	javaSrc := `public class NestedCases {
    private int secret = 41;

    class Inner {
        int bump(int delta) {
            secret += delta;
            return secret * 2;
        }
    }

    class Mid {
        class Leaf {
            int sum() {
                return secret + 1;
            }
        }
        int runLeaf() {
            return new Leaf().sum();
        }
    }

    class NoRead {
        int val(int x) {
            return x + 3;
        }
    }

    int runInstance() {
        return new Inner().bump(1);
    }

    public static void main(String[] args) {
        NestedCases n = new NestedCases();
        System.out.println(n.new Inner().bump(9));
        System.out.println(n.runInstance());
        System.out.println(n.new Mid().runLeaf());
        System.out.println(n.new NoRead().val(4));
    }
}
`
	srcFile := filepath.Join(dir, "NestedCases.java")
	if err := os.WriteFile(srcFile, []byte(javaSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javac, "-d", outDir, srcFile).CombinedOutput(); err != nil {
		t.Fatalf("javac failed: %v\n%s", err, out)
	}
	outerBytes, err := os.ReadFile(filepath.Join(outDir, "NestedCases.class"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := DecompileWithOptions(outerBytes, DecompileOptions{
		Resolve: func(internal string) ([]byte, bool) {
			b, err := os.ReadFile(filepath.Join(outDir, filepath.FromSlash(internal)+".class"))
			if err != nil {
				return nil, false
			}
			return b, true
		},
		InlineInnerClasses: true,
		Limits:             Limits{MaxASTDepth: 512, MaxOutputBytes: 32 << 20},
	})
	if err != nil {
		t.Fatalf("DecompileWithOptions: %v", err)
	}
	recompDir := filepath.Join(dir, "recomp")
	if err := os.MkdirAll(recompDir, 0o755); err != nil {
		t.Fatal(err)
	}
	recompSrc := filepath.Join(recompDir, "NestedCases.java")
	if err := os.WriteFile(recompSrc, []byte(res.Source), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javac, "-d", recompDir, recompSrc).CombinedOutput(); err != nil {
		t.Fatalf("recompiled javac failed: %v\n%s\nSource:\n%s", err, out, res.Source)
	}
	runOut, err := exec.Command(javaBin, "-Xverify:all", "-cp", recompDir, "NestedCases").CombinedOutput()
	if err != nil {
		t.Fatalf("java failed: %v\n%s\nSource:\n%s", err, runOut, res.Source)
	}
	got := strings.ReplaceAll(strings.TrimSpace(string(runOut)), "\r\n", "\n")
	want := "100\n102\n52\n7"
	if got != want {
		t.Fatalf("stdout = %q, want %q\nSource:\n%s", got, want, res.Source)
	}
}
