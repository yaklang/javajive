package dex2jar

import (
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
