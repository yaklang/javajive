package main

import (
	"archive/zip"
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCmdClassInfoSerialAndDirDecompile(t *testing.T) {
	clsBytes, err := os.ReadFile(filepath.Join("..", "..", "classparser", "testdata", "invisible_anno.class"))
	if err != nil {
		t.Fatalf("read testdata class: %v", err)
	}
	dir := t.TempDir()
	clsPath := filepath.Join(dir, "InvisibleAnnoSeed.class")
	if err := os.WriteFile(clsPath, clsBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// classinfo happy path & error path.
	if err := cmdClassInfo([]string{clsPath}); err != nil {
		t.Fatalf("cmdClassInfo: %v", err)
	}
	if err := cmdClassInfo(nil); err == nil {
		t.Fatal("expected cmdClassInfo error with no args")
	}

	// Single .class decompile to output file.
	singleOut := filepath.Join(dir, "InvisibleAnnoSeed.java")
	if err := cmdDecompile([]string{"-q", "-o", singleOut, clsPath}); err != nil {
		t.Fatalf("cmdDecompile single class: %v", err)
	}
	src, err := os.ReadFile(singleOut)
	if err != nil || !strings.Contains(string(src), "InvisibleAnnoSeed") {
		t.Fatalf("unexpected single class output: err=%v src=%q", err, string(src))
	}

	// Directory decompile containing one healthy class and one corrupt class (must skip corrupt, emit healthy).
	inDir := filepath.Join(dir, "classes_dir")
	if err := os.MkdirAll(inDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inDir, "InvisibleAnnoSeed.class"), clsBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inDir, "Broken.class"), []byte{0xca, 0xfe, 0xba, 0xbe, 0, 0}, 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(dir, "dir_out")
	if err := cmdDecompile([]string{"-q", "-o", outDir, inDir}); err != nil {
		t.Fatalf("cmdDecompile dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "InvisibleAnnoSeed.java")); err != nil {
		t.Fatalf("expected healthy class from dir decompile: %v", err)
	}

	// Structured JAR decompile via CLI.
	var jarBuf bytes.Buffer
	zw := zip.NewWriter(&jarBuf)
	w, _ := zw.Create("InvisibleAnnoSeed.class")
	_, _ = w.Write(clsBytes)
	_ = zw.Close()
	jarPath := filepath.Join(dir, "sample.jar")
	if err := os.WriteFile(jarPath, jarBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cmdDecompile([]string{"-q", "--structured", "-o", filepath.Join(dir, "jar_struct"), jarPath}); err != nil {
		t.Fatalf("cmdDecompile --structured jar: %v", err)
	}

	// serial tojson + fromjson (binary and --hex) + error paths.
	rawSer, _ := hex.DecodeString("aced000574000568656c6c6f")
	serBin := filepath.Join(dir, "sample.ser")
	serJSON := filepath.Join(dir, "sample.json")
	serRebuilt := filepath.Join(dir, "rebuilt.ser")
	serHexOut := filepath.Join(dir, "rebuilt.hex")
	if err := os.WriteFile(serBin, rawSer, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cmdSerial([]string{"tojson", "-o", serJSON, serBin}); err != nil {
		t.Fatalf("cmdSerial tojson: %v", err)
	}
	if err := cmdSerial([]string{"fromjson", "-o", serRebuilt, serJSON}); err != nil {
		t.Fatalf("cmdSerial fromjson: %v", err)
	}
	rebuilt, err := os.ReadFile(serRebuilt)
	if err != nil || !bytes.Equal(rebuilt, rawSer) {
		t.Fatalf("serial CLI roundtrip mismatch: err=%v got=%x want=%x", err, rebuilt, rawSer)
	}
	if err := cmdSerial([]string{"fromjson", "--hex", "-o", serHexOut, serJSON}); err != nil {
		t.Fatalf("cmdSerial fromjson --hex: %v", err)
	}
	if err := cmdSerial([]string{"tojson", "--hex", "-o", serJSON, serHexOut}); err != nil {
		t.Fatalf("cmdSerial tojson --hex: %v", err)
	}
	if err := cmdSerial(nil); err == nil {
		t.Fatal("expected cmdSerial error with no subcommand")
	}
	if err := cmdSerial([]string{"unknown"}); err == nil {
		t.Fatal("expected cmdSerial error with unknown subcommand")
	}
}
