package jarwar

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestEmptyJarDecompileSucceeds(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	emptyJar := filepath.Join(dir, "empty.jar")
	if err := os.WriteFile(emptyJar, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	flatOut := filepath.Join(dir, "flat")
	if err := AutoDecompile(emptyJar, flatOut); err != nil {
		t.Fatalf("AutoDecompile(empty.jar) failed: %v", err)
	}
	entries, err := os.ReadDir(flatOut)
	if err != nil {
		t.Fatalf("read flat output dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected 0 entries for empty.jar, got %d", len(entries))
	}

	structOut := filepath.Join(dir, "structured")
	report, err := AutoDecompileWithOptions(emptyJar, structOut, ArchiveOptions{Structured: true})
	if err != nil {
		t.Fatalf("AutoDecompileWithOptions(empty.jar, structured) failed: %v", err)
	}
	if len(report.Entries) != 0 || len(report.Archives) != 0 {
		t.Fatalf("expected empty report, got %#v", report)
	}
}

func TestBestEffortSurvivesCorruptNestedJar(t *testing.T) {
	classBytes, err := os.ReadFile(filepath.Join("..", "testdata", "invisible_anno.class"))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w1, err := zw.Create("WEB-INF/classes/InvisibleAnnoSeed.class")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w1.Write(classBytes); err != nil {
		t.Fatal(err)
	}
	w2, err := zw.Create("WEB-INF/lib/corrupt.jar")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w2.Write([]byte("not-a-valid-zip-archive")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	warPath := filepath.Join(dir, "mixed.war")
	if err := os.WriteFile(warPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(dir, "out")
	if _, err := AutoDecompileWithOptions(warPath, outDir, ArchiveOptions{RetainUnprovedSource: true}); err != nil {
		t.Fatalf("best-effort WAR with corrupt nested JAR failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "WEB-INF", "classes", "InvisibleAnnoSeed.java")); err != nil {
		t.Fatalf("expected valid class to still be decompiled despite corrupt sibling JAR: %v", err)
	}
}
