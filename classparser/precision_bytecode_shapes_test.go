package javaclassparser

import (
	"regexp"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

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
