package dex2jar

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

// javac forbids extending java.lang.Enum explicitly (JLS 8.1.4, 8.9) and the JVM
// gives Enum.<init> to enum classes alone, so a class whose direct superclass is
// java.lang.Enum was an enum declaration even when R8 dropped ACC_ENUM. The flag
// is restored on those classes and on nothing else.
func TestNormalizeR8EnumRestoresFlagOnDirectEnumSubclasses(t *testing.T) {
	const (
		accPublic    = 0x0001
		accFinal     = 0x0010
		accInterface = 0x0200
		accAbstract  = 0x0400
		accAnnot     = 0x2000
	)
	file := &model.File{Entry: "classes.dex", Classes: []model.Class{
		{Descriptor: "Lp/Stripped;", Superclass: "Ljava/lang/Enum;", AccessFlags: accPublic | accFinal},
		{Descriptor: "Lp/Kept;", Superclass: "Ljava/lang/Enum;", AccessFlags: accPublic | accFinal | r8DexEnum},
		{Descriptor: "Lp/Plain;", Superclass: "Ljava/lang/Object;", AccessFlags: accPublic},
		{Descriptor: "Lp/Iface;", Superclass: "Ljava/lang/Enum;", AccessFlags: accPublic | accInterface | accAbstract},
		{Descriptor: "Lp/Anno;", Superclass: "Ljava/lang/Enum;", AccessFlags: accPublic | accInterface | accAnnot},
		{Descriptor: "Lp/Body;", Superclass: "Lp/Stripped;", AccessFlags: accFinal},
	}}
	app := &model.Application{Files: []*model.File{file}}
	diags := normalizeR8EnumDeclarations(app, nil)

	want := map[string]bool{
		"Lp/Stripped;": true,
		"Lp/Kept;":     true,
		"Lp/Plain;":    false,
		"Lp/Iface;":    false,
		"Lp/Anno;":     false,
		"Lp/Body;":     false,
	}
	for _, c := range file.Classes {
		if got := c.AccessFlags&r8DexEnum != 0; got != want[c.Descriptor] {
			t.Errorf("%s: ACC_ENUM=%v, want %v", c.Descriptor, got, want[c.Descriptor])
		}
	}
	restored := 0
	for _, d := range diags {
		if d.Code == "r8.enum_flag_restored" {
			restored++
			if d.Class != "Lp/Stripped;" {
				t.Errorf("unexpected restore diagnostic for %s", d.Class)
			}
		}
	}
	if restored != 1 {
		t.Errorf("restore diagnostics = %d, want exactly 1 (only the stripped enum)", restored)
	}
	if normalizeR8EnumDeclarations(nil, nil) != nil {
		t.Error("nil application must be a no-op")
	}
}

func TestRecoverEnumConstantBodyAcrossFiles(t *testing.T) {
	const enum, body, other = "Le/E;", "Le/Body;", "Le/Other;"
	proto := model.Proto{ReturnType: "V", Parameters: []string{"Ljava/lang/String;", "I"}, ParameterTypes: []uint32{0, 1}}
	types := []model.Type{{Descriptor: "Ljava/lang/String;"}, {Descriptor: "I"}, {Descriptor: body}}
	ctor := func(owner string) model.MethodID { return model.MethodID{Class: owner, Name: "<init>", ProtoIndex: 1} }
	constructor := func(id model.MethodID, target uint16) model.EncodedMethod {
		return model.EncodedMethod{Method: id, AccessFlags: 0x10004, Code: &model.Code{RegistersSize: 3, InsSize: 3, OutsSize: 3,
			Instructions: []uint16{0x3070, target, 0x0210, 0x000e}}}
	}
	f := &model.File{Entry: "classes.dex", Strings: []string{"one"}, Types: types, Protos: []model.Proto{{ReturnType: "V"}, proto},
		Methods: []model.MethodID{ctor(enum), ctor("Ljava/lang/Enum;"), ctor(body), {Class: enum, Name: "<clinit>"}}}
	f.Classes = []model.Class{{Descriptor: enum, Superclass: "Ljava/lang/Enum;", AccessFlags: 0x401,
		DirectMethods: []model.EncodedMethod{constructor(f.Methods[0], 1),
			{MethodIndex: 3, Method: f.Methods[3], AccessFlags: 8, Code: &model.Code{RegistersSize: 3, OutsSize: 3,
				Instructions: []uint16{0x0022, 2, 0x011a, 0, 0x0212, 0x3070, 2, 0x0210, 0xe}}}}}}
	g := &model.File{Entry: "classes2.dex", Types: types, Protos: f.Protos, Methods: []model.MethodID{ctor(body), ctor(enum)},
		Classes: []model.Class{{Descriptor: body, Superclass: enum, AccessFlags: 17, DirectMethods: []model.EncodedMethod{constructor(ctor(body), 1)}},
			{Descriptor: other, Superclass: enum, AccessFlags: 17}}}
	app := &model.Application{Files: []*model.File{g, f}}
	raw, report, err := applicationToJarWithPolicy(app, FailureRecover)
	if err != nil || report.Summary.TranslatedMethods != 3 || len(report.Diagnostics) != 2 {
		t.Fatalf("recovery: %+v, %v", report, err)
	}
	if g.Classes[0].AccessFlags&r8DexEnum == 0 || g.Classes[1].AccessFlags&r8DexEnum != 0 {
		t.Fatalf("subclass flags: %#v", g.Classes)
	}
	dir := t.TempDir()
	jar := filepath.Join(dir, "enum.jar")
	if err := os.WriteFile(jar, raw, 0644); err != nil {
		t.Fatal(err)
	}
	java, err := exec.LookPath("java")
	if err != nil {
		return
	}
	driver := filepath.Join(dir, "Verify.java")
	src := "class Verify { public static void main(String[] args) throws Exception { Class.forName(\"e.E\"); if ((Class.forName(\"e.Body\").getModifiers() & 0x4000) == 0) throw new AssertionError(); } }"
	if err := os.WriteFile(driver, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(java, "-Xverify:all", "-cp", jar, driver).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
