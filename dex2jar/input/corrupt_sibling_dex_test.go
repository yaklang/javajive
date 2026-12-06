package input

import (
	"testing"
)

func TestParseApplicationToleratesCorruptSiblingDEX(t *testing.T) {
	validDEX := buildDEX(t, "Lapp/Healthy;")
	corruptDEX := []byte("dex\n039\x00corrupted-second-dex")

	mixedAPK := buildAPK(t, []zipEntry{
		{name: "AndroidManifest.xml", data: []byte("stub")},
		{name: "classes.dex", data: validDEX},
		{name: "classes2.dex", data: corruptDEX},
	})

	// Strict mode (default) must reject the corrupt sibling DEX.
	if _, _, err := ParseApplicationWithOptions(mixedAPK, "mixed.apk", Options{}); err == nil {
		t.Fatal("expected strict ParseApplicationWithOptions to fail on corrupt classes2.dex")
	}

	// Recovery mode must skip corrupt classes2.dex and keep healthy classes.dex.
	app, _, err := ParseApplicationWithOptions(mixedAPK, "mixed.apk", Options{TolerateCorruptDEXEntries: true})
	if err != nil {
		t.Fatalf("expected recovery ParseApplicationWithOptions to succeed, got: %v", err)
	}
	if len(app.Files) != 1 || len(app.Files[0].Classes) != 1 || app.Files[0].Classes[0].Descriptor != "Lapp/Healthy;" {
		t.Fatalf("unexpected recovered app files: %+v", app.Files)
	}
	if len(app.ParseWarnings) != 1 || app.ParseWarnings[0].Action != "skip_dex" || app.ParseWarnings[0].Entry != "classes2.dex" {
		t.Fatalf("unexpected ParseWarnings: %+v", app.ParseWarnings)
	}

	// Duplicate class across classes.dex and classes2.dex: strict rejects,
	// recovery keeps the first definition and records a warning.
	dupAPK := buildAPK(t, []zipEntry{
		{name: "AndroidManifest.xml", data: []byte("stub")},
		{name: "classes.dex", data: validDEX},
		{name: "classes2.dex", data: validDEX},
	})
	if _, _, err := ParseApplicationWithOptions(dupAPK, "dup.apk", Options{}); err == nil {
		t.Fatal("expected strict ParseApplicationWithOptions to fail on duplicate APK class")
	}
	dupApp, _, err := ParseApplicationWithOptions(dupAPK, "dup.apk", Options{TolerateCorruptDEXEntries: true})
	if err != nil {
		t.Fatalf("expected recovery ParseApplicationWithOptions to tolerate duplicate class, got: %v", err)
	}
	if len(dupApp.ParseWarnings) != 1 || dupApp.ParseWarnings[0].Action != "skip_duplicate_class" {
		t.Fatalf("unexpected duplicate ParseWarnings: %+v", dupApp.ParseWarnings)
	}

	// If every DEX entry is corrupt, recovery mode must still return an error.
	allCorruptAPK := buildAPK(t, []zipEntry{
		{name: "AndroidManifest.xml", data: []byte("stub")},
		{name: "classes.dex", data: corruptDEX},
	})
	if _, _, err := ParseApplicationWithOptions(allCorruptAPK, "broken.apk", Options{TolerateCorruptDEXEntries: true}); err == nil {
		t.Fatal("expected error when all DEX entries in APK are corrupt")
	}
}
