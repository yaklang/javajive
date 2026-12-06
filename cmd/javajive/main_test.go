package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"flag"
	"hash/adler32"
	"io"
	stdlog "log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaklang/javajive/internal/jimagefixture"
	"github.com/yaklang/javajive/internal/log"
)

func TestCmdDexToJarHelp(t *testing.T) {
	if err := cmdDexToJar([]string{"-h"}); err != flag.ErrHelp {
		t.Fatalf("cmdDexToJar(-h) error = %v", err)
	}
}

func TestCmdDexToJarArguments(t *testing.T) {
	if err := cmdDexToJar(nil); err == nil || !strings.Contains(err.Error(), "requires -o") {
		t.Fatalf("cmdDexToJar(nil) error = %v", err)
	}
	if err := cmdDexToJar([]string{"input.dex"}); err == nil || !strings.Contains(err.Error(), "requires -o") {
		t.Fatalf("cmdDexToJar without output error = %v", err)
	}
}

func TestCmdDexToJarRejectsMagicWithoutOutput(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "renamed.dex")
	output := filepath.Join(dir, "output.jar")
	if err := os.WriteFile(input, []byte("not dex"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cmdDexToJar([]string{"-o", output, input}); err == nil || !strings.Contains(err.Error(), "unsupported DEX input") {
		t.Fatalf("cmdDexToJar error = %v", err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("output exists after failure: %v", err)
	}
}

func TestCmdDecompileJImage(t *testing.T) {
	classBytes, err := os.ReadFile(filepath.Join("..", "..", "classparser", "testdata", "invisible_anno.class"))
	if err != nil {
		t.Fatal(err)
	}
	image, err := jimagefixture.Build([]jimagefixture.Entry{
		{Path: "/test/InvisibleAnnoSeed.class", Data: classBytes},
	})
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "modules")
	if err := os.WriteFile(src, image, 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	if err := cmdDecompile([]string{"-o", outDir, src}); err != nil {
		t.Fatalf("cmdDecompile JImage: %v", err)
	}
	source, err := os.ReadFile(filepath.Join(outDir, "InvisibleAnnoSeed.java"))
	if err != nil {
		t.Fatalf("read decompiled source: %v", err)
	}
	if !strings.Contains(string(source), "class InvisibleAnnoSeed") {
		t.Fatalf("unexpected source:\n%s", source)
	}
}

func TestCmdJImageToJar(t *testing.T) {
	classBytes, err := os.ReadFile(filepath.Join("..", "..", "classparser", "testdata", "invisible_anno.class"))
	if err != nil {
		t.Fatal(err)
	}
	image, err := jimagefixture.Build([]jimagefixture.Entry{
		{Path: "/test/InvisibleAnnoSeed.class", Data: classBytes},
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "modules")
	if err := os.WriteFile(src, image, 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "jdk.jar")
	if err := cmdJImageToJar([]string{"-o", dst, src}); err != nil {
		t.Fatalf("cmdJImageToJar: %v", err)
	}
	raw, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if len(reader.File) != 1 || reader.File[0].Name != "InvisibleAnnoSeed.class" {
		t.Fatalf("JAR entries = %#v", reader.File)
	}
	stream, err := reader.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(stream)
	stream.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, classBytes) {
		t.Fatal("converted class bytes differ")
	}
}

func TestCmdDecompileAnalysisBudget(t *testing.T) {
	classPath, err := filepath.Abs(filepath.Join("..", "..", "classparser", "testdata", "invisible_anno.class"))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "InvisibleAnnoSeed.java")
	if err := cmdDecompile([]string{"-analysis-budget", "2000000", "-o", out, classPath}); err != nil {
		t.Fatalf("cmdDecompile with budget: %v", err)
	}
	src, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "class InvisibleAnnoSeed") {
		t.Fatalf("unexpected source:\n%s", src)
	}

	if err := cmdDecompile([]string{"-analysis-budget", "-1", classPath}); err == nil ||
		!strings.Contains(err.Error(), "non-negative") {
		t.Fatalf("negative budget error = %v", err)
	}
	if err := cmdDecompile([]string{"--best-effort", classPath}); err == nil ||
		!strings.Contains(err.Error(), "apply only to DEX/Android") {
		t.Fatalf("non-Android recovery policy error = %v", err)
	}

	// Directory inputs route every class through the same budgeted path.
	inDir := t.TempDir()
	raw, err := os.ReadFile(classPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inDir, "InvisibleAnnoSeed.class"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(t.TempDir(), "src")
	if err := cmdDecompile([]string{"-analysis-budget", "2000000", "-o", outDir, inDir}); err != nil {
		t.Fatalf("cmdDecompile directory with budget: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "InvisibleAnnoSeed.java")); err != nil {
		t.Fatalf("directory output missing: %v", err)
	}
}

func TestCmdLogFlags(t *testing.T) {
	dexFixture := filepath.Join("..", "..", "dex2jar", "testdata", "accept", "arithmetic.dex")
	prevLevel := log.GetLevel()
	prevOut := stdlog.Writer()
	defer func() {
		log.SetLevel(prevLevel)
		stdlog.SetOutput(prevOut)
	}()

	var logBuf bytes.Buffer
	stdlog.SetOutput(&logBuf)

	jarOut := filepath.Join(t.TempDir(), "out.jar")
	if err := cmdDexToJar([]string{"-q", "-o", jarOut, dexFixture}); err != nil {
		t.Fatalf("cmdDexToJar -q: %v", err)
	}
	if log.GetLevel() != prevLevel {
		t.Fatalf("log level leaked after cmdDexToJar -q: got %v, want %v", log.GetLevel(), prevLevel)
	}
	if logBuf.Len() != 0 {
		t.Fatalf("expected no log output under -q, got %q", logBuf.String())
	}

	logBuf.Reset()
	srcOut := filepath.Join(t.TempDir(), "src")
	if err := cmdDecompile([]string{"--log-level=warn", "-o", srcOut, dexFixture}); err != nil {
		t.Fatalf("cmdDecompile --log-level=warn: %v", err)
	}
	if strings.Contains(logBuf.String(), "[INFO]") || strings.Contains(logBuf.String(), "[DEBUG]") {
		t.Fatalf("expected info/debug logs suppressed at warn level, got %q", logBuf.String())
	}

	logBuf.Reset()
	quietSrcOut := filepath.Join(t.TempDir(), "quiet-src")
	if err := cmdDecompile([]string{"--log-level", "quiet", "-o", quietSrcOut, dexFixture}); err != nil {
		t.Fatalf("cmdDecompile --log-level quiet: %v", err)
	}
	if logBuf.Len() != 0 {
		t.Fatalf("expected empty log output under --log-level quiet, got %q", logBuf.String())
	}

	if err := cmdDecompile([]string{"--quiet", "--log-level=info", dexFixture}); err == nil ||
		!strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("expected mutual exclusion error, got %v", err)
	}
	if err := cmdDecompile([]string{"--log-level=invalid", dexFixture}); err == nil ||
		!strings.Contains(err.Error(), "invalid log level") {
		t.Fatalf("expected invalid log level error, got %v", err)
	}
	if err := cmdDexToJar([]string{"--log-level=nope", "-o", filepath.Join(t.TempDir(), "bad.jar"), dexFixture}); err == nil ||
		!strings.Contains(err.Error(), "invalid log level") {
		t.Fatalf("cmdDexToJar invalid log level error = %v", err)
	}
	if err := cmdJImageToJar([]string{"--quiet", "--log-level=warn", "-o", filepath.Join(t.TempDir(), "bad.jar"), dexFixture}); err == nil ||
		!strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("cmdJImageToJar mutual exclusion error = %v", err)
	}
}

func TestCmdDecompileModeFlag(t *testing.T) {
	classPath := filepath.Join("..", "..", "classparser", "testdata", "invisible_anno.class")
	for _, mode := range []string{"compatibility", "precision"} {
		outFile := filepath.Join(t.TempDir(), mode+".java")
		if err := cmdDecompile([]string{"--mode", mode, "-o", outFile, classPath}); err != nil {
			t.Fatalf("cmdDecompile --mode %s: %v", mode, err)
		}
		src, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(src), "class InvisibleAnnoSeed") {
			t.Fatalf("--mode %s unexpected output:\n%s", mode, src)
		}
	}
	if err := cmdDecompile([]string{"--mode=bogus", classPath}); err == nil || !strings.Contains(err.Error(), "invalid --mode") {
		t.Fatalf("expected invalid --mode error, got %v", err)
	}
	classBytes, err := os.ReadFile(classPath)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	jarPath := filepath.Join(dir, "fixture.jar")
	var jar bytes.Buffer
	zw := zip.NewWriter(&jar)
	entry, err := zw.Create("InvisibleAnnoSeed.class")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write(classBytes); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jarPath, jar.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	image, err := jimagefixture.Build([]jimagefixture.Entry{{Path: "/test/InvisibleAnnoSeed.class", Data: classBytes}})
	if err != nil {
		t.Fatal(err)
	}
	imagePath := filepath.Join(dir, "fixture.jimage")
	if err := os.WriteFile(imagePath, image, 0o644); err != nil {
		t.Fatal(err)
	}
	dexFixture := filepath.Join("..", "..", "dex2jar", "testdata", "accept", "arithmetic.dex")
	for _, input := range []struct {
		path, source, declaration string
	}{
		{jarPath, "InvisibleAnnoSeed.java", "class InvisibleAnnoSeed"},
		{imagePath, "InvisibleAnnoSeed.java", "class InvisibleAnnoSeed"},
		{dexFixture, "accept/Arithmetic.java", "class Arithmetic"},
	} {
		for _, mode := range []string{"compatibility", "precision"} {
			t.Run(filepath.Ext(input.path)+"/"+mode, func(t *testing.T) {
				dst := t.TempDir()
				if err := cmdDecompile([]string{"--mode", mode, "-o", dst, input.path}); err != nil {
					t.Fatalf("cmdDecompile --mode %s: %v", mode, err)
				}
				source, err := os.ReadFile(filepath.Join(dst, filepath.FromSlash(input.source)))
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(source), input.declaration) {
					t.Fatalf("--mode %s unexpected output:\n%s", mode, source)
				}
			})
		}
	}
}

func TestCmdDecompileBestEffortPrecisionRetainUnproved(t *testing.T) {
	fixture := filepath.Join("..", "..", "dex2jar", "testdata", "accept", "arithmetic.dex")
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	// A Java keyword package exposes whether the retained-source exporter was used.
	descriptor := []byte("Laccept/Arithmetic;")
	if bytes.Count(raw, descriptor) != 1 {
		t.Fatal("expected one arithmetic class descriptor")
	}
	raw = bytes.ReplaceAll(raw, descriptor, []byte("Lswitch/Arithmetic;"))
	signature := sha1.Sum(raw[32:])
	copy(raw[12:32], signature[:])
	binary.LittleEndian.PutUint32(raw[8:12], adler32.Checksum(raw[12:]))
	input := filepath.Join(t.TempDir(), "keyword.dex")
	if err := os.WriteFile(input, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, wantPackage, absentPackage string
		flags                            []string
	}{
		{"default", "switch_", "switch", nil},
		{"precision", "switch", "switch_", []string{"--mode", "precision"}},
		{"precision_with_retention", "switch_", "switch", []string{"--mode", "precision", "--retain-unproved"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			dst := t.TempDir()
			args := append([]string{"--best-effort", "-o", dst}, test.flags...)
			if err := cmdDecompile(append(args, input)); err != nil {
				t.Fatal(err)
			}
			source, err := os.ReadFile(filepath.Join(dst, test.wantPackage, "Arithmetic.java"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(source), "class Arithmetic") {
				t.Fatalf("unexpected source:\n%s", source)
			}
			if _, err := os.Stat(filepath.Join(dst, test.absentPackage, "Arithmetic.java")); !os.IsNotExist(err) {
				t.Fatalf("unexpected alternative output: %v", err)
			}
		})
	}
}

func TestCmdDecompileStrictFlagsAndEmptyJar(t *testing.T) {
	dir := t.TempDir()
	emptyJar := filepath.Join(dir, "empty.jar")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(emptyJar, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(dir, "out_empty")
	if err := cmdDecompile([]string{"--quiet", "-o", outDir, emptyJar}); err != nil {
		t.Fatalf("cmdDecompile on empty.jar failed: %v", err)
	}

	// --strict is mutually exclusive with --best-effort and --stub-methods-only.
	if err := cmdDecompile([]string{"--strict", "--best-effort", "-o", outDir, emptyJar}); err == nil {
		t.Fatal("expected error when combining --strict and --best-effort on decompile")
	}
	if err := cmdDecompile([]string{"--strict", "--stub-methods-only", "-o", outDir, emptyJar}); err == nil {
		t.Fatal("expected error when combining --strict and --stub-methods-only on decompile")
	}
	if err := cmdDexToJar([]string{"--strict", "--best-effort", emptyJar}); err == nil {
		t.Fatal("expected error when combining --strict and --best-effort on dex2jar")
	}
}
