package jarwar

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	classparser "github.com/yaklang/javajive/classparser"
	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/internal/jimagefixture"
)

func TestArchiveModeAndRecoveryEvidence(t *testing.T) {
	const owner = "pkg/ModeFixture"
	const entry = owner + ".class"
	const candidate = "hardjar_shape/wrapClassForNameAsRawClass"
	b := classfilebuilder.NewClass(owner, "java/lang/Object", classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_SUPER)
	b.AddMethod(classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_STATIC|classfilebuilder.ACC_NATIVE, "sink", "(Ljava/lang/Class;)V")
	sinkRef, err := b.Pool().Methodref(owner, "sink", "(Ljava/lang/Class;)V")
	if err != nil {
		t.Fatal(err)
	}
	forNameRef, err := b.Pool().Methodref("java/lang/Class", "forName", "(Ljava/lang/String;)Ljava/lang/Class;")
	if err != nil {
		t.Fatal(err)
	}
	b.AddMethod(classfilebuilder.ACC_PUBLIC|classfilebuilder.ACC_STATIC, "read", "(Ljava/lang/String;)V").Code().
		Load(classfilebuilder.RefLocal, 0).CP(classfilebuilder.INVOKESTATIC, forNameRef).CP(classfilebuilder.INVOKESTATIC, sinkRef).Emit(classfilebuilder.RETURN)
	classBytes, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	type zipEntry = struct {
		name string
		body []byte
	}
	nested := t23ZipOrdered(t, []zipEntry{{entry, classBytes}})
	archive := t23WriteArchive(t, t23ZipOrdered(t, []zipEntry{{entry, classBytes}, {"dep.jar", nested}}), ".jar")
	classFile := t23WriteArchive(t, classBytes, ".class")
	wantHash := fmt.Sprintf("%x", sha256.Sum256(classBytes))

	for _, test := range []struct {
		name     string
		mode     classparser.DecompileMode
		evidence bool
	}{
		{"default", "", false},
		{"compatibility", classparser.Compatibility, true},
		{"precision", classparser.Precision, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			dst := t.TempDir()
			options := ArchiveOptions{
				Mode: test.mode, Structured: true, EnableRecoveryEvidence: test.evidence,
			}
			report, err := AutoDecompileWithOptions(archive, dst, options)
			if err != nil {
				t.Fatal(err)
			}
			if len(report.Entries) != 2 {
				t.Fatalf("expected root and nested sources, got %#v", report.Entries)
			}
			for _, result := range report.Entries {
				if result.Status != classparser.ClassDecompileComplete {
					t.Fatalf("%s did not decompile completely: %#v", result.SourcePath, result)
				}
				source, err := os.ReadFile(filepath.Join(dst, filepath.FromSlash(result.OutputPath)))
				if err != nil {
					t.Fatal(err)
				}
				if test.mode == classparser.Precision {
					if len(result.RulesApplied) != 0 || len(result.RecoveryEvidence) != 0 || strings.Contains(string(source), "(Class)(Class.forName(") {
						t.Fatalf("%s ran compatibility recovery: %#v\n%s", result.SourcePath, result, source)
					}
					if !slices.ContainsFunc(result.Diagnostics, func(d classparser.DecompileDiagnostic) bool {
						return d.Code == "legacy_source_recovery_disabled"
					}) {
						t.Fatalf("%s did not report Precision mode: %#v", result.SourcePath, result.Diagnostics)
					}
					continue
				}
				if !slices.ContainsFunc(result.RulesApplied, func(r classparser.RewriteRecord) bool {
					return r.Rule == "fixHardjarShapes" && r.Phase == "class_source" && r.BeforeHash != "" && r.AfterHash != "" && r.BeforeHash != r.AfterHash
				}) || !strings.Contains(string(source), "(Class)(Class.forName(") {
					t.Fatalf("%s missing compatibility rewrite: %#v\n%s", result.SourcePath, result.RulesApplied, source)
				}
				if !test.evidence {
					if len(result.RecoveryEvidence) != 0 {
						t.Fatalf("%s emitted evidence by default: %#v", result.SourcePath, result.RecoveryEvidence)
					}
					continue
				}
				want := classparser.RecoveryObligationObservation{
					Schema: "javajive.recovery-observation/v1", Candidate: candidate, State: classparser.RecoveryRuleUnproved,
					Obligation: "compatibility_source_subrewrite", Scope: "class_source/fixHardjarShapes",
					InputHash: wantHash, Owner: owner, DelegationPC: -1,
				}
				if !slices.ContainsFunc(result.RecoveryEvidence, func(o classparser.RecoveryObligationObservation) bool {
					return reflect.DeepEqual(o, want)
				}) {
					t.Fatalf("%s missing sub-rule evidence: %#v", result.SourcePath, result.RecoveryEvidence)
				}
			}
			options.Structured = false
			flatDir := t.TempDir()
			if _, err := AutoDecompileWithOptions(archive, flatDir, options); err != nil {
				t.Fatal(err)
			}
			classOutput := filepath.Join(t.TempDir(), "ModeFixture.java")
			if _, err := AutoDecompileWithOptions(classFile, classOutput, options); err != nil {
				t.Fatal(err)
			}
			for _, output := range []string{
				filepath.Join(flatDir, owner+".java"),
				filepath.Join(flatDir, "dep.jar", owner+".java"),
				classOutput,
			} {
				source, err := os.ReadFile(output)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(source), "Class.forName(") || strings.Contains(string(source), "(Class)(Class.forName(") != (test.mode != classparser.Precision) {
					t.Fatalf("unexpected source from %s in %s mode:\n%s", output, test.name, source)
				}
			}
		})
	}

	invalid := ArchiveOptions{Mode: "invalid", Structured: true}
	if _, err := AutoDecompileWithOptions(archive, t.TempDir(), invalid); err == nil || !strings.Contains(err.Error(), "unknown decompile mode") {
		t.Fatalf("AutoDecompileWithOptions invalid mode error = %v", err)
	}
	if err := autoDecompileFlat(archive, t.TempDir(), invalid); err == nil || !strings.Contains(err.Error(), "unknown decompile mode") {
		t.Fatalf("autoDecompileFlat invalid mode error = %v", err)
	}
}

func TestFlatExportNestedJar(t *testing.T) {
	classBytes := t23ClassFixture(t)
	inner := t23ZipOrdered(t, []struct {
		name string
		body []byte
	}{
		{"lib/Nested.class", classBytes},
	})
	outer := t23ZipOrdered(t, []struct {
		name string
		body []byte
	}{
		{"dep.jar", inner},
		{"root/Kept.class", classBytes},
	})
	src := t23WriteArchive(t, outer, ".jar")
	dst := t.TempDir()
	if err := AutoDecompile(src, dst); err != nil {
		t.Fatalf("AutoDecompile: %v", err)
	}
	want := []string{"dep.jar/lib/Nested.java", "root/Kept.java"}
	if got := t23Files(t, dst); !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %#v, want %#v", got, want)
	}
	for _, name := range want {
		body, err := os.ReadFile(filepath.Join(dst, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if !strings.Contains(string(body), "class") {
			t.Fatalf("%s does not contain decompiled source: %q", name, body)
		}
	}
}

func TestFlatExportWARNestedJar(t *testing.T) {
	classBytes := t23ClassFixture(t)
	inner := t23ZipOrdered(t, []struct {
		name string
		body []byte
	}{
		{"lib/Nested.class", classBytes},
	})
	war := t23ZipOrdered(t, []struct {
		name string
		body []byte
	}{
		{"WEB-INF/classes/app/Outer.class", classBytes},
		{"WEB-INF/lib/dependency.jar", inner},
		{"WEB-INF/web.xml", []byte("<web-app/>\n")},
	})
	src := t23WriteArchive(t, war, ".war")
	dst := t.TempDir()
	if err := AutoDecompile(src, dst); err != nil {
		t.Fatalf("AutoDecompile: %v", err)
	}
	want := []string{
		"WEB-INF/classes/app/Outer.java",
		"WEB-INF/lib/dependency.jar/lib/Nested.java",
		"WEB-INF/web.xml",
	}
	if got := t23Files(t, dst); !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %#v, want %#v", got, want)
	}
}

func TestFlatExportAAR(t *testing.T) {
	classBytes := t23ClassFixture(t)
	classesJAR := t23ZipOrdered(t, []struct {
		name string
		body []byte
	}{
		{"lib/Nested.class", classBytes},
	})
	extraJAR := t23ZipOrdered(t, []struct {
		name string
		body []byte
	}{
		{"lib/Extra.class", classBytes},
	})
	aar := t23ZipOrdered(t, []struct {
		name string
		body []byte
	}{
		{"AndroidManifest.xml", []byte("<manifest/>\n")},
		{"classes.jar", classesJAR},
		{"libs/extra.jar", extraJAR},
	})
	src := t23WriteArchive(t, aar, ".aar")
	dst := t.TempDir()
	if err := AutoDecompile(src, dst); err != nil {
		t.Fatalf("AutoDecompile: %v", err)
	}
	want := []string{
		"AndroidManifest.xml",
		"classes.jar/lib/Nested.java",
		"libs/extra.jar/lib/Extra.java",
	}
	if got := t23Files(t, dst); !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %#v, want %#v", got, want)
	}
}

func TestStructuredExportAAR(t *testing.T) {
	classBytes := t23ClassFixture(t)
	classesJAR := t23ZipOrdered(t, []struct {
		name string
		body []byte
	}{
		{"lib/Nested.class", classBytes},
	})
	aar := t23ZipOrdered(t, []struct {
		name string
		body []byte
	}{
		{"AndroidManifest.xml", []byte("<manifest/>\n")},
		{"classes.jar", classesJAR},
	})
	src := t23WriteArchive(t, aar, ".aar")
	dst := t.TempDir()
	report, err := AutoDecompileWithOptions(src, dst, ArchiveOptions{Structured: true})
	if err != nil {
		t.Fatalf("structured export: %v", err)
	}
	if len(report.Archives) != 1 || report.Archives[0].Path != "classes.jar" {
		t.Fatalf("archives = %#v", report.Archives)
	}
	want := []string{
		"archives/classes.jar",
		"resources/AndroidManifest.xml",
		"sources/classes.jar!/lib/Nested.java",
	}
	if got := t23Files(t, dst); !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %#v, want %#v", got, want)
	}
}

func TestFlatAndStructuredExportJMOD(t *testing.T) {
	classBytes := t23ClassFixture(t)
	payload := t23ZipOrdered(t, []struct {
		name string
		body []byte
	}{
		{"classes/lib/Nested.class", classBytes},
		{"conf/example.properties", []byte("key=value\n")},
	})
	jmod := append([]byte{'J', 'M', 1, 0}, payload...)
	src := t23WriteArchive(t, jmod, ".jmod")

	flat := t.TempDir()
	if err := AutoDecompile(src, flat); err != nil {
		t.Fatalf("flat AutoDecompile: %v", err)
	}
	wantFlat := []string{"classes/lib/Nested.java", "conf/example.properties"}
	if got := t23Files(t, flat); !reflect.DeepEqual(got, wantFlat) {
		t.Fatalf("flat files = %#v, want %#v", got, wantFlat)
	}

	structured := t.TempDir()
	if _, err := AutoDecompileWithOptions(src, structured, ArchiveOptions{Structured: true}); err != nil {
		t.Fatalf("structured AutoDecompile: %v", err)
	}
	wantStructured := []string{"resources/conf/example.properties", "sources/classes/lib/Nested.java"}
	if got := t23Files(t, structured); !reflect.DeepEqual(got, wantStructured) {
		t.Fatalf("structured files = %#v, want %#v", got, wantStructured)
	}
}

func TestFlatAndStructuredExportJImage(t *testing.T) {
	classBytes := t23ClassFixture(t)
	image, err := jimagefixture.Build([]jimagefixture.Entry{
		{
			Path:       "/test/org/sonatype/plexus/components/cipher/PlexusCipherException.class",
			Data:       classBytes,
			Compressed: true,
		},
		{Path: "/test/conf/app.properties", Data: []byte("key=value\n")},
	})
	if err != nil {
		t.Fatalf("build JImage: %v", err)
	}
	src := t23WriteArchive(t, image, ".jimage")

	flat := t.TempDir()
	if err := AutoDecompile(src, flat); err != nil {
		t.Fatalf("flat AutoDecompile: %v", err)
	}
	wantFlat := []string{
		"org/sonatype/plexus/components/cipher/PlexusCipherException.java",
		"test/conf/app.properties",
	}
	if got := t23Files(t, flat); !reflect.DeepEqual(got, wantFlat) {
		t.Fatalf("flat files = %#v, want %#v", got, wantFlat)
	}

	structured := t.TempDir()
	if _, err := AutoDecompileWithOptions(src, structured, ArchiveOptions{Structured: true}); err != nil {
		t.Fatalf("structured AutoDecompile: %v", err)
	}
	wantStructured := []string{
		"resources/test/conf/app.properties",
		"sources/org/sonatype/plexus/components/cipher/PlexusCipherException.java",
	}
	if got := t23Files(t, structured); !reflect.DeepEqual(got, wantStructured) {
		t.Fatalf("structured files = %#v, want %#v", got, wantStructured)
	}
}

func TestJImageUnsupportedCompressor(t *testing.T) {
	classBytes := t23ClassFixture(t)
	image, err := jimagefixture.Build([]jimagefixture.Entry{
		{
			Path:       "/test/org/sonatype/plexus/components/cipher/PlexusCipherException.class",
			Data:       classBytes,
			Compressed: true,
			Compressor: "lzma",
		},
	})
	if err != nil {
		t.Fatalf("build JImage: %v", err)
	}
	src := t23WriteArchive(t, image, ".jimage")
	err = AutoDecompile(src, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "lzma") {
		t.Fatalf("error = %v, want lzma diagnostic", err)
	}
}

func TestJarFSReadsJMOD(t *testing.T) {
	classBytes := t23ClassFixture(t)
	payload := t23ZipOrdered(t, []struct {
		name string
		body []byte
	}{
		{"classes/lib/Nested.class", classBytes},
	})
	jmod := append([]byte{'J', 'M', 1, 0}, payload...)
	path := t23WriteArchive(t, jmod, ".jmod")
	jarFS, err := classparser.NewJarFSFromLocal(path)
	if err != nil {
		t.Fatalf("NewJarFSFromLocal: %v", err)
	}
	defer jarFS.Close()
	source, err := jarFS.ReadFile("classes/lib/Nested.class")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(source), "class") {
		t.Fatalf("source = %q", source)
	}
}

func TestFlatExportNestedJMOD(t *testing.T) {
	classBytes := t23ClassFixture(t)
	payload := t23ZipOrdered(t, []struct {
		name string
		body []byte
	}{
		{"lib/Nested.class", classBytes},
	})
	nested := append([]byte{'J', 'M', 1, 0}, payload...)
	outer := t23ZipOrdered(t, []struct {
		name string
		body []byte
	}{
		{"lib/dependency.jmod", nested},
	})
	src := t23WriteArchive(t, outer, ".jar")
	dst := t.TempDir()
	if err := AutoDecompile(src, dst); err != nil {
		t.Fatalf("AutoDecompile: %v", err)
	}
	want := []string{"lib/dependency.jmod/lib/Nested.java"}
	if got := t23Files(t, dst); !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %#v, want %#v", got, want)
	}
}

func TestFlatExportPAR(t *testing.T) {
	classBytes := t23ClassFixture(t)
	archive := t23ZipOrdered(t, []struct {
		name string
		body []byte
	}{
		{"lib/Nested.class", classBytes},
	})
	src := t23WriteArchive(t, archive, ".par")
	dst := t.TempDir()
	if err := AutoDecompile(src, dst); err != nil {
		t.Fatalf("AutoDecompile: %v", err)
	}
	want := []string{"lib/Nested.java"}
	if got := t23Files(t, dst); !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %#v, want %#v", got, want)
	}
}
