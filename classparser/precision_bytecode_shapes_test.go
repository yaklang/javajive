package javaclassparser

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

func TestPrecisionActiveSSABytecode(t *testing.T) {
	const owner = "LocalProbe"
	c := classfilebuilder.NewClass(owner, "java/lang/Object", classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_SUPER)
	ref, integer := classfilebuilder.RefLocal, classfilebuilder.IntLocal
	c.AddMethod(classfilebuilder.ACC_NATIVE, "next", "()LLocalProbe;")
	next, err := c.Pool().Methodref(owner, "next", "()LLocalProbe;")
	if err != nil {
		t.Fatal(err)
	}
	c.AddMethod(classfilebuilder.ACC_NATIVE|classfilebuilder.ACC_STATIC, "consume", "(I)V")
	consume, err := c.Pool().Methodref(owner, "consume", "(I)V")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"identity", "replace"} {
		b := c.AddMethod(0, m, "(LLocalProbe;I)LLocalProbe;").Code()
		head, end := b.NewLabel(), b.NewLabel()
		src := uint16(0)
		if m == "replace" {
			src = 1
		}
		b.Mark(head).Load(integer, 2).Branch(classfilebuilder.IFLE, end).Load(ref, src).Store(ref, 0).IInc(2, -1).Branch(classfilebuilder.GOTO, head).
			Mark(end).Load(ref, 0).Emit(classfilebuilder.ARETURN)
	}
	c.AddMethod(classfilebuilder.ACC_STATIC, "dead", "()V").Code().Emit(classfilebuilder.ICONST_0).Store(integer, 1).Emit(classfilebuilder.ICONST_1).Store(integer, 1).Emit(classfilebuilder.RETURN)
	b := c.AddMethod(classfilebuilder.ACC_STATIC, "effects", "(LLocalProbe;Z)V").Code()
	skip := b.NewLabel()
	b.Load(integer, 1).Branch(classfilebuilder.IFEQ, skip).Load(ref, 0).CP(classfilebuilder.INVOKEVIRTUAL, next).Store(ref, 8).
		Load(ref, 8).CP(classfilebuilder.INVOKEVIRTUAL, next).Emit(classfilebuilder.POP).
		Mark(skip).Load(ref, 0).CP(classfilebuilder.INVOKEVIRTUAL, next).Store(ref, 8).Emit(classfilebuilder.RETURN)
	b = c.AddMethod(classfilebuilder.ACC_STATIC, "loop", "(I)V").Code()
	head, end := b.NewLabel(), b.NewLabel()
	b.Emit(classfilebuilder.ICONST_0).Store(integer, 1).Mark(head).Load(integer, 0).Branch(classfilebuilder.IFLE, end).
		Load(integer, 0).Load(integer, 1).Emit(classfilebuilder.ISUB).CP(classfilebuilder.INVOKESTATIC, consume).
		Load(integer, 0).Store(integer, 1).IInc(0, -1).Branch(classfilebuilder.GOTO, head).Mark(end).Emit(classfilebuilder.RETURN)
	c.AddMethod(classfilebuilder.ACC_NATIVE, "tick", "()J")
	c.AddMethod(classfilebuilder.ACC_STATIC|classfilebuilder.ACC_NATIVE, "fallback", "()J")
	tick, e := c.Pool().Methodref(owner, "tick", "()J")
	if e != nil {
		t.Fatal(e)
	}
	fallback, e := c.Pool().Methodref(owner, "fallback", "()J")
	if e != nil {
		t.Fatal(e)
	}
	b = c.AddMethod(classfilebuilder.ACC_STATIC, "time", "(LLocalProbe;)J").Code()
	empty, join := b.NewLabel(), b.NewLabel()
	b.Load(ref, 0).Emit(classfilebuilder.DUP).Branch(classfilebuilder.IFNULL, empty).CP(classfilebuilder.INVOKEVIRTUAL, tick).Branch(classfilebuilder.GOTO, join).
		Mark(empty).Emit(classfilebuilder.POP).CP(classfilebuilder.INVOKESTATIC, fallback).Mark(join).Emit(classfilebuilder.LRETURN)
	str, e := c.Pool().Class("java/lang/String")
	if e != nil {
		t.Fatal(e)
	}
	for _, method := range []string{"array", "stackArray"} {
		b = c.AddMethod(classfilebuilder.ACC_STATIC, method, "(ZLjava/lang/String;)[Ljava/lang/String;").Code()
		one, join := b.NewLabel(), b.NewLabel()
		b.Load(integer, 0).Branch(classfilebuilder.IFEQ, one).Emit(classfilebuilder.ICONST_0).CP(classfilebuilder.ANEWARRAY, str).Branch(classfilebuilder.GOTO, join).
			Mark(one).Emit(classfilebuilder.ICONST_1).CP(classfilebuilder.ANEWARRAY, str)
		if method == "array" {
			b.Store(ref, 2).Load(ref, 2)
		} else {
			b.Emit(classfilebuilder.DUP)
		}
		b.Emit(classfilebuilder.ICONST_0).Load(ref, 1).Emit(classfilebuilder.AASTORE)
		if method == "array" {
			b.Load(ref, 2)
		}
		b.Mark(join).Emit(classfilebuilder.ARETURN)
	}
	result, err := DecompileWithOptions(mustBuildClass(t, c), DecompileOptions{Mode: Precision})
	if err != nil || len(result.StubMethods) != 0 {
		t.Fatalf("decompile: %v %v\n%s", err, result.StubMethods, result.Source)
	}
	body := func(name string) string { return reviewedSourceMethod(t, result.Source, name+`\(`) }
	for _, bad := range []string{"var0", "this ="} {
		if strings.Contains(body("identity"), bad) {
			t.Fatalf("receiver alias: %s", result.Source)
		}
	}
	arrayArm := `\?[^;]*new String\[0\][^;]*:[^;]*new String\[\]\{var1\}`
	for _, want := range []struct{ method, pattern string }{
		{"identity", `return this;`},
		{"replace", `LocalProbe var0 = this;`},
		{"replace", `var0 = var1;`},
		{"replace", `return var0;`},
		{"effects", `\}\s*LocalProbe \w+ = [^;]+\.next\(\);`},
		{"loop", `int \w+ = 0;`},
		{"time", `\.tick\(\)`},
		{"time", `= fallback\(\);`},
		{"array", arrayArm},
		{"stackArray", arrayArm},
	} {
		if !regexp.MustCompile(want.pattern).MatchString(body(want.method)) {
			t.Errorf("%s missing %s\n%s", want.method, want.pattern, result.Source)
		}
	}
	if strings.Contains(body("dead"), " = ") {
		t.Errorf("dead stores survived\n%s", result.Source)
	}
	if _, err := exec.LookPath("javac"); err == nil {
		nativeCompileSourceReleaseClasses(t, map[string]string{owner + ".java": result.Source}, "none", "8")
	}
}

func TestPrecisionRetainedEnumInitializers(t *testing.T) {
	const owner, self, array = "ChoiceProbe", "LChoiceProbe;", "[LChoiceProbe;"
	for _, name := range []string{"array", "assertion", "shared backing", "factory constant"} {
		anon := name == "assertion"
		t.Run(name, func(t *testing.T) {
			index := func(v uint16, err error) uint16 {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			c := classfilebuilder.NewClass(owner, "java/lang/Enum", 0x4021)
			child := owner + "$1"
			p := c.Pool()
			cls := index(p.Class(owner))
			c.SetClassSignature("Ljava/lang/Enum<LChoiceProbe;>;")
			names := []string{"FIRST", "SECOND", "LAST"}
			fields := []uint16{}
			for _, name := range names {
				c.AddField(0x4019, name, self)
				fields = append(fields, index(p.Fieldref(owner, name, self)))
			}
			c.AddField(0x101a, "$VALUES", array)
			backing := index(p.Fieldref(owner, "$VALUES", array))
			factory := c.AddMethod(9, "values", "()"+array).Code().CP(classfilebuilder.GETSTATIC, backing)
			if name != "shared backing" {
				factory.CP(classfilebuilder.INVOKEVIRTUAL, index(p.Methodref(array, "clone", "()Ljava/lang/Object;"))).
					CP(classfilebuilder.CHECKCAST, index(p.Class(array)))
			}
			factory.Emit(classfilebuilder.ARETURN)
			const base = "(Ljava/lang/String;I)V"
			desc := base
			if !anon {
				desc = "(Ljava/lang/String;ILjava/util/List;)V"
			}
			c.AddMethod(2, "<init>", desc).Code().Load(classfilebuilder.RefLocal, 0).Load(classfilebuilder.RefLocal, 1).Load(classfilebuilder.IntLocal, 2).
				CP(classfilebuilder.INVOKESPECIAL, index(p.Methodref("java/lang/Enum", "<init>", base))).Emit(classfilebuilder.RETURN)
			b := c.AddMethod(8, "<clinit>", "()V").Code()
			files := map[string][]byte{}
			if anon {
				c.AddField(0x1018, "$assertionsDisabled", "Z")
				b.LDC(index(p.Class("Outer"))).CP(classfilebuilder.INVOKEVIRTUAL, index(p.Methodref("java/lang/Class", "desiredAssertionStatus", "()Z"))).
					Emit(classfilebuilder.ICONST_1).Emit(classfilebuilder.IXOR).CP(classfilebuilder.PUTSTATIC, index(p.Fieldref(owner, "$assertionsDisabled", "Z")))
				c.SetVersion(55)
				body := classfilebuilder.NewClass(child, owner, 0x4030).SetVersion(55)
				row := classfilebuilder.InnerClassSpec{Inner: "L" + child + ";", Flags: 0x4010}
				c.SetInnerClasses([]classfilebuilder.InnerClassSpec{row})
				body.SetInnerClasses([]classfilebuilder.InnerClassSpec{row}).SetEnclosingMethod(classfilebuilder.EnclosingMethodSpec{Class: self})
				host := index(body.Pool().Class(owner))
				member := index(p.Class(child))
				body.AddClassAttribute("NestHost", []byte{byte(host >> 8), byte(host)})
				c.AddClassAttribute("NestMembers", []byte{0, 1, byte(member >> 8), byte(member)})
				body.AddMethod(2, "<init>", base).Code().Load(classfilebuilder.RefLocal, 0).Load(classfilebuilder.RefLocal, 1).Load(classfilebuilder.IntLocal, 2).
					CP(classfilebuilder.INVOKESPECIAL, index(body.Pool().Methodref(owner, "<init>", base))).Emit(classfilebuilder.RETURN)
				body.AddMethod(1, "score", "()I").Code().Emit(classfilebuilder.ICONST_1).Emit(classfilebuilder.IRETURN)
				files[child] = mustBuildClass(t, body)
			}
			if name == "factory constant" {
				c.AddMethod(0x010a, "first", "()"+self)
				b.CP(classfilebuilder.INVOKESTATIC, index(p.Methodref(owner, "first", "()"+self))).CP(classfilebuilder.PUTSTATIC, fields[0])
			}
			for i, constant := range names {
				if name == "factory constant" && i == 0 {
					continue
				}
				target := owner
				if anon && i == 0 {
					target = child
				}
				b.CP(classfilebuilder.NEW, index(p.Class(target))).Emit(classfilebuilder.DUP).LDC(index(p.String(constant))).Emit(classfilebuilder.ICONST_0 + classfilebuilder.Opcode(i))
				if !anon {
					if i == 2 {
						b.Emit(classfilebuilder.ICONST_2).CP(classfilebuilder.ANEWARRAY, cls)
						for j := 0; j < 2; j++ {
							b.Emit(classfilebuilder.DUP).Emit(classfilebuilder.ICONST_0+classfilebuilder.Opcode(j)).CP(classfilebuilder.GETSTATIC, fields[j]).Emit(classfilebuilder.AASTORE)
						}
						b.Store(classfilebuilder.RefLocal, 0).Load(classfilebuilder.RefLocal, 0).
							CP(classfilebuilder.INVOKESTATIC, index(p.Methodref("java/util/Arrays", "asList", "([Ljava/lang/Object;)Ljava/util/List;")))
					} else {
						b.Emit(classfilebuilder.ACONST_NULL)
					}
				}
				b.CP(classfilebuilder.INVOKESPECIAL, index(p.Methodref(target, "<init>", desc))).CP(classfilebuilder.PUTSTATIC, fields[i])
			}
			b.Emit(classfilebuilder.ICONST_3).CP(classfilebuilder.ANEWARRAY, cls)
			for i, field := range fields {
				b.Emit(classfilebuilder.DUP).Emit(classfilebuilder.ICONST_0+classfilebuilder.Opcode(i)).CP(classfilebuilder.GETSTATIC, field).Emit(classfilebuilder.AASTORE)
			}
			b.CP(classfilebuilder.PUTSTATIC, backing).Emit(classfilebuilder.RETURN)
			raw := mustBuildClass(t, c)
			files[owner] = raw
			if name == "shared backing" || name == "factory constant" {
				reason := "original backing array is unproved"
				if name == "factory constant" {
					reason = "original constant initialization is unproved"
				}
				if _, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision}); err == nil || !strings.Contains(err.Error(), reason) {
					t.Fatalf("strict precision error = %v, want %q", err, reason)
				}
				result, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision, RetainUnprovedSource: true})
				if err != nil || len(result.StubMethods) != 0 {
					t.Fatalf("retained precision: %v, stubs %v", err, result.StubMethods)
				}
				for _, want := range []string{"class ChoiceProbe", "public static final ChoiceProbe FIRST", "public static final ChoiceProbe LAST", "public static ChoiceProbe[] values()"} {
					if !strings.Contains(result.Source, want) {
						t.Fatalf("missing %q:\n%s", want, result.Source)
					}
				}
				return
			}
			result, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision, RetainUnprovedSource: true, Resolve: func(name string) ([]byte, bool) { v, ok := files[name]; return v, ok }})
			if err != nil || len(result.StubMethods) != 0 || !strings.Contains(result.Source, "enum ChoiceProbe") {
				t.Fatalf("decompile: %v\n%s", err, result.Source)
			}
			if anon && !strings.Contains(result.Source, "score()") || !anon && !strings.Contains(result.Source, "asList(new ChoiceProbe[]") {
				t.Fatalf("constant argument or body lost:\n%s", result.Source)
			}
			if _, err := exec.LookPath("javac"); err == nil {
				nativeCompileSourceReleaseClasses(t, map[string]string{owner + ".java": result.Source, "Outer.java": "class Outer {}"}, "none", "11")
			}
		})
	}
}

func TestPrecisionBooleanZeroLiteral(t *testing.T) {
	const owner = "FlagProbe"
	class := classfilebuilder.NewClass(owner, "java/lang/Object", classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_SUPER)
	class.AddMethod(classfilebuilder.ACC_STATIC|classfilebuilder.ACC_NATIVE, "flag", "()Z")
	class.AddMethod(classfilebuilder.ACC_STATIC|classfilebuilder.ACC_NATIVE, "accept", "(Z)V")
	flag, err := class.Pool().Methodref(owner, "flag", "()Z")
	if err != nil {
		t.Fatal(err)
	}
	accept, err := class.Pool().Methodref(owner, "accept", "(Z)V")
	if err != nil {
		t.Fatal(err)
	}
	code := class.AddMethod(classfilebuilder.ACC_STATIC, "run", "()V").Code()
	done := code.NewLabel()
	code.CP(classfilebuilder.INVOKESTATIC, flag).Branch(classfilebuilder.IFEQ, done).
		Emit(classfilebuilder.ICONST_0).CP(classfilebuilder.INVOKESTATIC, accept).
		Mark(done).Emit(classfilebuilder.RETURN)

	result, err := DecompileWithOptions(mustBuildClass(t, class), DecompileOptions{Mode: Precision})
	if err != nil {
		t.Fatal(err)
	}
	body := reviewedSourceMethod(t, result.Source, `static void run\(\)`)
	if strings.Count(body, "flag()") != 1 || !strings.Contains(body, "accept(false);") || regexp.MustCompile(`(?:==|!=)\s*\(?0\b`).MatchString(body) {
		t.Fatalf("boolean branch or call argument lost its type:\n%s", body)
	}
}

func TestPrecisionReadLengthLocal(t *testing.T) {
	class := classfilebuilder.NewClass("ReadProbe", "java/lang/Object", classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_SUPER)
	read, err := class.Pool().Methodref("java/io/InputStream", "read", "([BII)I")
	if err != nil {
		t.Fatal(err)
	}
	code := class.AddMethod(classfilebuilder.ACC_STATIC, "length", "(Ljava/io/InputStream;[B)I").Code()
	end := code.NewLabel()
	code.Load(classfilebuilder.RefLocal, 0).Load(classfilebuilder.RefLocal, 1).
		Emit(classfilebuilder.ICONST_0).Load(classfilebuilder.RefLocal, 1).Emit(classfilebuilder.ARRAYLENGTH).
		CP(classfilebuilder.INVOKEVIRTUAL, read).Emit(classfilebuilder.DUP).Store(classfilebuilder.IntLocal, 2).
		Emit(classfilebuilder.ICONST_M1).Branch(classfilebuilder.IF_ICMPEQ, end).
		Load(classfilebuilder.IntLocal, 2).Emit(classfilebuilder.IRETURN).
		Mark(end).Emit(classfilebuilder.ICONST_0).Emit(classfilebuilder.IRETURN)

	result, err := DecompileWithOptions(mustBuildClass(t, class), DecompileOptions{Mode: Precision})
	if err != nil {
		t.Fatal(err)
	}
	body := reviewedSourceMethod(t, result.Source, `static int length\(`)
	local := requireReviewedPattern(t, body, `\bint\s+(\w+)\s*=\s*\w+\.read\([^;]*\.length\);`)[1]
	if strings.Count(body, ".read(") != 1 {
		t.Fatalf("expected one read:\n%s", body)
	}
	requireReviewedPattern(t, body, `\(?`+regexp.QuoteMeta(local)+`\)?\s*!=\s*\(?-1\)?`)
	returned := requireReviewedPattern(t, body, `return\s+\(?(\w+)\)?;`)[1]
	if returned != local {
		requireReviewedPattern(t, body, `\bint\s+`+regexp.QuoteMeta(returned)+`\s*=\s*`+regexp.QuoteMeta(local)+`;`)
	}
}

func TestPrecisionConstructorDelegationFirst(t *testing.T) {
	const owner = "DelegationProbe"
	const descriptor = "([I)V"
	class := classfilebuilder.NewClass(owner, "java/lang/Object", classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_SUPER)
	superInit, err := class.Pool().Methodref("java/lang/Object", "<init>", "()V")
	if err != nil {
		t.Fatal(err)
	}
	thisInit, err := class.Pool().Methodref(owner, "<init>", descriptor)
	if err != nil {
		t.Fatal(err)
	}
	class.AddMethod(classfilebuilder.ACC_PUBLIC, "<init>", descriptor).Code().
		Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.INVOKESPECIAL, superInit).Emit(classfilebuilder.RETURN)
	class.AddMethod(classfilebuilder.ACC_PUBLIC, "<init>", "()V").Code().
		Load(classfilebuilder.RefLocal, 0).Emit(classfilebuilder.ICONST_1).Byte(classfilebuilder.NEWARRAY, 10).
		Emit(classfilebuilder.DUP).Emit(classfilebuilder.ICONST_0).Emit(classfilebuilder.ICONST_5).Emit(classfilebuilder.IASTORE).
		CP(classfilebuilder.INVOKESPECIAL, thisInit).Emit(classfilebuilder.RETURN)

	result, err := DecompileWithOptions(mustBuildClass(t, class), DecompileOptions{Mode: Precision})
	if err != nil {
		t.Fatal(err)
	}
	body := reviewedSourceMethod(t, result.Source, `public DelegationProbe\(\)`)
	requireReviewedPattern(t, body, `^public DelegationProbe\(\)\s*\{\s*this\(new int\[\]\s*\{\s*5\s*\}\);`)
	if strings.Count(body, "this(") != 1 {
		t.Fatalf("expected one constructor delegation:\n%s", body)
	}
}

func TestPrecisionPostDelegationDiscardedTernary(t *testing.T) {
	const owner = "DiscardProbe"
	class := classfilebuilder.NewClass(owner, "java/lang/Object", classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_SUPER)
	superInit, err := class.Pool().Methodref("java/lang/Object", "<init>", "()V")
	if err != nil {
		t.Fatal(err)
	}
	stringType, err := class.Pool().Class("java/lang/String")
	if err != nil {
		t.Fatal(err)
	}
	code := class.AddMethod(classfilebuilder.ACC_PUBLIC, "<init>", "(ZLjava/lang/Object;)V").Code()
	otherwise, discard := code.NewLabel(), code.NewLabel()
	code.Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.INVOKESPECIAL, superInit).
		Load(classfilebuilder.IntLocal, 1).Branch(classfilebuilder.IFEQ, otherwise).
		Load(classfilebuilder.RefLocal, 2).CP(classfilebuilder.CHECKCAST, stringType).Branch(classfilebuilder.GOTO, discard).
		Mark(otherwise).Emit(classfilebuilder.ACONST_NULL).
		Mark(discard).Emit(classfilebuilder.POP).Emit(classfilebuilder.RETURN)

	result, err := DecompileWithOptions(mustBuildClass(t, class), DecompileOptions{Mode: Precision, RetainUnprovedSource: false})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.StubMethods) != 0 {
		t.Fatalf("unexpected stubs %v:\n%s", result.StubMethods, result.Source)
	}
	body := reviewedSourceMethod(t, result.Source, `public DiscardProbe\(boolean\s+\w+,\s*Object\s+\w+\)`)
	requireReviewedPattern(t, body, `\bboolean\s+\w+\s*=\s*[^;]*\?[^;]*:[^;]*==\s*\(?null\)?\s*;`)
	if regexp.MustCompile(`(?m)^\s*\([^;\n]*\?[^;\n]*:[^;\n]*\);`).MatchString(body) {
		t.Fatalf("discarded ternary emitted as a bare statement:\n%s", body)
	}
}

func TestPrecisionSuperNewParentArgDoesNotPrematurelyDelegate(t *testing.T) {
	for _, tc := range []struct {
		name        string
		discardLate bool
	}{
		{"super_new_parent_arg_then_post_super_discard", true},
		{"discard_before_real_super_after_new_parent_rejected", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			class := classfilebuilder.NewClass("Child", "Parent", classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_SUPER)
			parent, err := class.Pool().Class("Parent")
			if err != nil {
				t.Fatal(err)
			}
			parentInit, err := class.Pool().Methodref("Parent", "<init>", "()V")
			if err != nil {
				t.Fatal(err)
			}
			parentInitWithArg, err := class.Pool().Methodref("Parent", "<init>", "(LParent;)V")
			if err != nil {
				t.Fatal(err)
			}
			stringType, err := class.Pool().Class("java/lang/String")
			if err != nil {
				t.Fatal(err)
			}
			code := class.AddMethod(classfilebuilder.ACC_PUBLIC, "<init>", "(ZLjava/lang/Object;)V").Code()
			code.Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.NEW, parent).
				Emit(classfilebuilder.DUP).CP(classfilebuilder.INVOKESPECIAL, parentInit)
			if tc.discardLate {
				code.Emit(classfilebuilder.ICONST_0).Emit(classfilebuilder.POP).
					CP(classfilebuilder.INVOKESPECIAL, parentInitWithArg)
			} else {
				code.Emit(classfilebuilder.POP)
			}
			otherwise, discard := code.NewLabel(), code.NewLabel()
			code.Load(classfilebuilder.IntLocal, 1).Branch(classfilebuilder.IFEQ, otherwise).
				Load(classfilebuilder.RefLocal, 2).CP(classfilebuilder.CHECKCAST, stringType).Branch(classfilebuilder.GOTO, discard).
				Mark(otherwise).Emit(classfilebuilder.ACONST_NULL).
				Mark(discard).Emit(classfilebuilder.POP)
			if !tc.discardLate {
				code.CP(classfilebuilder.INVOKESPECIAL, parentInit)
			}
			code.Emit(classfilebuilder.RETURN)

			result, err := DecompileWithOptions(mustBuildClass(t, class), DecompileOptions{Mode: Precision, RetainUnprovedSource: false})
			if err != nil {
				t.Fatal(err)
			}
			const sink = `\bboolean\s+var\w*\s*=\s*[^;]*\?[^;]*:[^;]*==\s*\(?null\)?\s*;`
			if tc.discardLate {
				if len(result.StubMethods) != 0 {
					t.Fatalf("unexpected stubs %v:\n%s", result.StubMethods, result.Source)
				}
				body := reviewedSourceMethod(t, result.Source, `public Child\(boolean\s+\w+,\s*Object\s+\w+\)`)
				requireReviewedPattern(t, body, `^public Child\([^)]*\)\s*\{\s*super\(new Parent\(\)\);`)
				requireReviewedPattern(t, body, sink)
			} else {
				prefix, _, _ := strings.Cut(result.Source, "super();")
				if regexp.MustCompile(`\bboolean\s+var\w*\s*=`).MatchString(prefix) {
					t.Fatalf("discard materialized before constructor delegation:\n%s", result.Source)
				}
			}
		})
	}
}
