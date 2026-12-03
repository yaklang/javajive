package cross

import (
	"strings"
	"testing"

	classparser "github.com/yaklang/javajive/classparser"
)

// TestEnumSwitchFoldIsLoadBearing pins the Bug V enum-switch ($SwitchMap) cross-class fold.
// Seed: commons-codec PhoneticEngine, whose `switch(nameType)`
// javac lowered to `switch(PhoneticEngine$1.$SwitchMap$...NameType[nameType.ordinal()]){case 1:...}`.
func TestEnumSwitchFoldIsLoadBearing(t *testing.T) {
	jar := resolveJar("commons-codec/commons-codec/1.15/commons-codec-1.15.jar")
	if jar == "" {
		t.Skip("commons-codec jar not found under ~/.m2")
	}
	entry := "org/apache/commons/codec/language/bm/PhoneticEngine.class"

	jfs, err := classparser.NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatalf("NewJarFSFromLocal: %v", err)
	}
	raw, err := jfs.ReadFile(entry)
	if err != nil {
		t.Fatalf("ReadFile %s: %v", entry, err)
	}
	on := string(raw)

	// Idiomatic enum switch, no $SwitchMap selector.
	if !strings.Contains(on, "switch (this.nameType)") {
		t.Errorf("expected `switch (this.nameType)`, not found")
	}
	for _, c := range []string{"case SEPHARDIC:", "case ASHKENAZI:", "case GENERIC:"} {
		if !strings.Contains(on, c) {
			t.Errorf("expected %q, not found", c)
		}
	}
	if strings.Contains(on, "$SwitchMap$org$apache$commons$codec$language$bm$NameType[") {
		t.Errorf("$SwitchMap selector should have been folded away")
	}
}
