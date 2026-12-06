package jarwar

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStructuredAndFlatFaultIsolationAndFailedEntries(t *testing.T) {
	classBytes, err := os.ReadFile(filepath.Join("..", "testdata", "invisible_anno.class"))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, data []byte) {
		w, werr := zw.Create(name)
		if werr != nil {
			t.Fatal(werr)
		}
		if _, werr := w.Write(data); werr != nil {
			t.Fatal(werr)
		}
	}
	add("WEB-INF/classes/InvisibleAnnoSeed.class", classBytes)
	add("WEB-INF/classes/Corrupt.class", []byte{0xca, 0xfe, 0xba, 0xbe, 0x00, 0x00, 0x00, 0x34, 0xff})
	add("WEB-INF/lib/corrupt_inner.jar", []byte("not-a-valid-zip"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	warPath := filepath.Join(dir, "faulty.war")
	if err := os.WriteFile(warPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	// Structured mode with RetainUnprovedSource=true must isolate corrupt nested JAR & corrupt class.
	structOut := filepath.Join(dir, "structured_retained")
	rep, err := AutoDecompileWithOptions(warPath, structOut, ArchiveOptions{
		Structured:           true,
		RetainUnprovedSource: true,
	})
	if err != nil {
		t.Fatalf("structured retained WAR export failed: %v", err)
	}
	var sawHealthy, sawFailedNested bool
	for _, e := range rep.Entries {
		if strings.HasSuffix(e.SourcePath, "InvisibleAnnoSeed.class") && e.Kind == "source" {
			sawHealthy = true
		}
		if e.SourcePath == "WEB-INF/lib/corrupt_inner.jar" && e.Kind == "failed" && len(e.Diagnostics) > 0 {
			sawFailedNested = true
		}
	}
	if !sawHealthy || !sawFailedNested {
		t.Fatalf("unexpected structured report entries: sawHealthy=%v sawFailedNested=%v entries=%+v", sawHealthy, sawFailedNested, rep.Entries)
	}

	// Structured mode with RetainUnprovedSource=false must still fail closed on corrupt nested JAR.
	if _, err := AutoDecompileWithOptions(warPath, filepath.Join(dir, "structured_strict"), ArchiveOptions{
		Structured:           true,
		RetainUnprovedSource: false,
	}); err == nil {
		t.Fatal("expected strict structured WAR export to fail on corrupt nested JAR")
	}

	// JarWar direct flat API must record failed entry reasons in FailedEntries().
	jw, err := New(warPath)
	if err != nil {
		t.Fatalf("New(warPath): %v", err)
	}
	defer jw.Close()
	jw.bestEffort = true
	if err := jw.DumpToLocalFileSystem(filepath.Join(dir, "flat")); err != nil {
		t.Fatalf("DumpToLocalFileSystem: %v", err)
	}
	failed := jw.FailedEntries()
	if len(failed) == 0 {
		t.Fatal("expected FailedEntries() to record corrupt nested JAR")
	}
	if reason := failed["WEB-INF/lib/corrupt_inner.jar"]; !strings.Contains(reason, "zip") {
		t.Fatalf("expected zip failure reason for corrupt nested JAR, got %q (all=%+v)", reason, failed)
	}
}
