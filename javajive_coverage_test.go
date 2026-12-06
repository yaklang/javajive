package javajive_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	jj "github.com/yaklang/javajive"
	"github.com/yaklang/javajive/internal/jimagefixture"
)

func TestFacadeFullSurfaceAndConcurrency(t *testing.T) {
	cls := testdataClass(t)
	dir := t.TempDir()

	// Input classification & container predicates.
	if kind := jj.DetectInputKind(cls); kind != jj.InputClass {
		t.Fatalf("DetectInputKind(class) = %v", kind)
	}
	if kind := jj.ClassifyInput(cls, "Sample.class"); kind != jj.ContainerClass {
		t.Fatalf("ClassifyInput(class) = %v", kind)
	}
	if !jj.IsAndroidContainer(jj.ContainerAPK) || jj.IsAndroidContainer(jj.ContainerJAR) {
		t.Fatal("IsAndroidContainer mismatch")
	}
	if !jj.IsJavaArchiveContainer(jj.ContainerJAR) || jj.IsJavaArchiveContainer(jj.ContainerAPK) {
		t.Fatal("IsJavaArchiveContainer mismatch")
	}
	_ = jj.HasEmbeddedJDKConstructorBundle()

	// ParseClassFile + DecompileWithOptions + DecompileWithResolver.
	clsPath := filepath.Join(dir, "InvisibleAnnoSeed.class")
	if err := os.WriteFile(clsPath, cls, 0o644); err != nil {
		t.Fatal(err)
	}
	if kind, err := jj.ClassifyInputFile(clsPath); err != nil || kind != jj.ContainerClass {
		t.Fatalf("ClassifyInputFile = (%v, %v)", kind, err)
	}
	if obj, err := jj.ParseClassFile(clsPath); err != nil || obj.GetClassName() != "InvisibleAnnoSeed" {
		t.Fatalf("ParseClassFile = (%v, %v)", obj, err)
	}
	if res, err := jj.DecompileWithOptions(cls, jj.DecompileOptions{Mode: jj.Precision}); err != nil || !strings.Contains(res.Source, "InvisibleAnnoSeed") {
		t.Fatalf("DecompileWithOptions = (%+v, %v)", res, err)
	}
	if src, err := jj.DecompileWithResolver(cls, func(string) ([]byte, bool) { return nil, false }); err != nil || !strings.Contains(src, "InvisibleAnnoSeed") {
		t.Fatalf("DecompileWithResolver = (%q, %v)", src, err)
	}

	// Archive helpers (flat, budget, structured) + concurrency check.
	jarBytes := zipWith(t, map[string][]byte{
		"InvisibleAnnoSeed.class": cls,
		"META-INF/MANIFEST.MF":    []byte("Manifest-Version: 1.0\r\n\r\n"),
	})
	jarPath := filepath.Join(dir, "sample.jar")
	if err := os.WriteFile(jarPath, jarBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := jj.DecompileArchive(jarPath, filepath.Join(dir, "flat")); err != nil {
		t.Fatalf("DecompileArchive: %v", err)
	}
	if err := jj.DecompileArchiveWithAnalysisBudget(jarPath, filepath.Join(dir, "budget"), 50000); err != nil {
		t.Fatalf("DecompileArchiveWithAnalysisBudget: %v", err)
	}
	if rep, err := jj.DecompileArchiveWithOptions(jarPath, filepath.Join(dir, "structured"), jj.ArchiveOptions{
		Structured:           true,
		Mode:                 jj.Precision,
		RetainUnprovedSource: true,
	}); err != nil || len(rep.Entries) == 0 {
		t.Fatalf("DecompileArchiveWithOptions = (%+v, %v)", rep, err)
	}

	// JImage OpenJImageFile + JImageToJar.
	jimgBytes, err := jimagefixture.Build([]jimagefixture.Entry{
		{Path: "/java.base/demo/InvisibleAnnoSeed.class", Data: cls},
	})
	if err != nil {
		t.Fatalf("jimagefixture.Build: %v", err)
	}
	jimgPath := filepath.Join(dir, "modules")
	if err := os.WriteFile(jimgPath, jimgBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if r, err := jj.OpenJImageFile(jimgPath); err != nil {
		t.Fatalf("OpenJImageFile: %v", err)
	} else if err := r.Close(); err != nil {
		t.Fatalf("OpenJImageFile Close: %v", err)
	}
	if err := jj.JImageToJar(jimgPath, filepath.Join(dir, "jimage.jar")); err != nil {
		t.Fatalf("JImageToJar: %v", err)
	}

	// Serialization binary ParseSerialized + MarshalSerialized.
	objs, err := jj.ParseSerializedHex(helloStringStream)
	if err != nil {
		t.Fatalf("ParseSerializedHex: %v", err)
	}
	raw := jj.MarshalSerialized(objs...)
	if parsed, err := jj.ParseSerialized(raw); err != nil || len(parsed) != 1 {
		t.Fatalf("ParseSerialized = (%d, %v)", len(parsed), err)
	}

	// DEX error paths on non-DEX bytes (no panics).
	if _, _, err := jj.DexToJar([]byte("not-dex"), jj.DexOptions{}); err == nil {
		t.Fatal("expected DexToJar error on invalid bytes")
	}
	if _, _, err := jj.DexToJarWithOptions([]byte("not-dex"), jj.DexConvertOptions{Policy: jj.DexFailureRecover}); err == nil {
		t.Fatal("expected DexToJarWithOptions error on invalid bytes")
	}
	if _, err := jj.DexFileToJar(jarPath, filepath.Join(dir, "bad.jar"), jj.DexOptions{}); err == nil {
		t.Fatal("expected DexFileToJar error on non-DEX jar")
	}
	if err := jj.DecompileDEXFile(jarPath, filepath.Join(dir, "bad-src"), jj.DexOptions{}); err == nil {
		t.Fatal("expected DecompileDEXFile error on non-DEX jar")
	}
	if _, err := jj.DecompileDEXFileWithPolicy(jarPath, filepath.Join(dir, "bad-src2"), jj.DexConvertOptions{Policy: jj.DexFailureRecover}, 0); err == nil {
		t.Fatal("expected DecompileDEXFileWithPolicy error on non-DEX jar")
	}

	// Concurrent stress on shared facade functions.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 4; i++ {
				if _, err := jj.DecompileWithOptions(cls, jj.DecompileOptions{Mode: jj.Precision}); err != nil {
					t.Errorf("worker %d decompile: %v", id, err)
				}
				if _, err := jj.ParseSerialized(raw); err != nil {
					t.Errorf("worker %d serial: %v", id, err)
				}
			}
		}(g)
	}
	wg.Wait()
}
