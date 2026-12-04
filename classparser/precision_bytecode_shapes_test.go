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
