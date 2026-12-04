package javaclassparser

import (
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
