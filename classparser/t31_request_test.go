package javaclassparser

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yaklang/javajive/classparser/classes"
)

func TestT31C01OpposingRequests(t *testing.T) {
	raw, err := classes.FS.ReadFile("LongTest.class")
	if err != nil {
		t.Fatal(err)
	}
	const n = 100
	var wg sync.WaitGroup
	errCh := make(chan string, n*2)
	for i := 0; i < n; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			r, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision, MaxAnalysisUpdates: 1})
			if r.Mode != Precision {
				errCh <- "precision mode leaked"
			}
			if len(r.RulesApplied) != 0 {
				errCh <- "precision applied compatibility rules"
			}
			if r.Status == "complete" && len(r.StubMethods) == 0 {
				errCh <- "low budget reported complete"
			}
			if r.Status == "unsupported" {
				errCh <- "budget disguised as unsupported"
			}
			if err != nil && r.Status != "resource_limit" && r.Status != "partial" && r.Status != "canceled" {
				errCh <- err.Error()
			}
		}()
		go func() {
			defer wg.Done()
			r, err := DecompileWithOptions(raw, DecompileOptions{Mode: Compatibility})
			if err != nil {
				errCh <- err.Error()
				return
			}
			if r.Mode != Compatibility {
				errCh <- "compatibility mode leaked"
			}
			if r.Status == "resource_limit" {
				errCh <- "high-budget compatibility hit resource_limit"
			}
		}()
	}
	wg.Wait()
	close(errCh)
	var msgs []string
	for m := range errCh {
		msgs = append(msgs, m)
	}
	if len(msgs) > 0 {
		t.Fatalf("T31-C01 opposing request isolation failed: %s", strings.Join(msgs, "; "))
	}
}

func TestT31C02ResolverIsolation(t *testing.T) {
	implBytes, err := os.ReadFile("testdata/regression/InheritedThisSeed.class")
	if err != nil {
		t.Fatal(err)
	}
	superBytes, err := os.ReadFile("testdata/regression/SuperSeed.class")
	if err != nil {
		t.Fatal(err)
	}
	emptySuper := func(string) ([]byte, bool) { return nil, false }
	realSuper := func(internalName string) ([]byte, bool) {
		if internalName == "SuperSeed" {
			return superBytes, true
		}
		return nil, false
	}
	const n = 40
	var wg sync.WaitGroup
	errCh := make(chan string, n*2)
	for i := 0; i < n; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			r, err := DecompileWithOptions(implBytes, DecompileOptions{Mode: Precision, Resolve: realSuper})
			if err != nil {
				errCh <- err.Error()
				return
			}
			if !inheritedThisMethodArgCastRe.MatchString(r.Source) {
				errCh <- "real resolver lost SuperSeed identity"
			}
		}()
		go func() {
			defer wg.Done()
			r, err := DecompileWithOptions(implBytes, DecompileOptions{Mode: Precision, Resolve: emptySuper})
			if err != nil {
				errCh <- err.Error()
				return
			}
			if inheritedThisMethodArgCastRe.MatchString(r.Source) {
				errCh <- "empty resolver mixed SuperSeed cache"
			}
		}()
	}
	wg.Wait()
	close(errCh)
	var msgs []string
	for m := range errCh {
		msgs = append(msgs, m)
	}
	if len(msgs) > 0 {
		t.Fatalf("T31-C02 resolver isolation failed: %s", strings.Join(msgs, "; "))
	}
}

func TestT31C03InvalidOptions(t *testing.T) {
	raw, err := classes.FS.ReadFile("LongTest.class")
	if err != nil {
		t.Fatal(err)
	}
	r, err := DecompileWithOptions(raw, DecompileOptions{Mode: "nope"})
	if err == nil || r.Status != "invalid_input" {
		t.Fatalf("T31-C03 unknown mode: %+v %v", r, err)
	}
	if strings.Contains(strings.ToLower(err.Error()), "invalid class") {
		t.Fatalf("T31-C03 unknown mode reported as invalid class: %v", err)
	}
	r, err = DecompileWithOptions(raw, DecompileOptions{MaxAnalysisUpdates: -3})
	if err == nil || r.Status != "invalid_input" {
		t.Fatalf("T31-C03 negative budget: %+v %v", r, err)
	}
	zero, err := DecompileWithOptions(raw, DecompileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if zero.Mode != Precision {
		t.Fatalf("T31-C03 zero-value mode default: %q", zero.Mode)
	}
	if zero.Status == "invalid_input" {
		t.Fatalf("T31-C03 zero-value treated as invalid class: %+v", zero)
	}
}

func TestT31C05LegacyDecompileEntry(t *testing.T) {
	raw, err := classes.FS.ReadFile("LongTest.class")
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	precise, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision})
	if err != nil {
		t.Fatal(err)
	}
	compat, err := DecompileWithOptions(raw, DecompileOptions{Mode: Compatibility})
	if err != nil {
		t.Fatal(err)
	}
	if precise.Status != "complete" && precise.Status != "partial" {
		t.Fatalf("T31-C05 precision status: %+v", precise)
	}
	if legacy == "" {
		t.Fatal("T31-C05 legacy Decompile empty")
	}
	// Compatibility may rewrite; Precision must not apply those rules.
	if len(precise.RulesApplied) != 0 {
		t.Fatalf("T31-C05 precision applied rules: %+v", precise.RulesApplied)
	}
	_ = compat
}

func TestT31C04StatusTruth(t *testing.T) {
	raw, err := classes.FS.ReadFile("LongTest.class")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("invalid_class", func(t *testing.T) {
		r, err := DecompileWithOptions([]byte{0xca, 0xfe, 0xba}, DecompileOptions{Mode: Precision})
		if err == nil || r.Status != "invalid_input" {
			t.Fatalf("T31-C04 invalid class: %+v %v", r, err)
		}
		if r.EffectiveConfig == nil || r.EffectiveConfig.Mode != Precision {
			t.Fatalf("T31-C04 missing effective config: %+v", r.EffectiveConfig)
		}
	})

	t.Run("budget_exhausted", func(t *testing.T) {
		r, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision, Limits: Limits{MaxRequestWork: 1}})
		if r.Status != "resource_limit" {
			t.Fatalf("T31-C04 budget status=%s err=%v", r.Status, err)
		}
		if err == nil || (!isBudgetErr(err) && r.Status != "resource_limit") {
			t.Fatalf("T31-C04 budget err missing: %v", err)
		}
		if r.Status == "unsupported" {
			t.Fatal("T31-C04 budget disguised as unsupported")
		}
	})

	t.Run("method_local_partial", func(t *testing.T) {
		r, err := DecompileWithOptions(raw, DecompileOptions{MaxAnalysisUpdates: 1})
		if err != nil {
			t.Fatal(err)
		}
		if r.Status != "partial" || len(r.StubMethods) == 0 {
			t.Fatalf("T31-C04 method-local budget: %+v", r)
		}
	})

	t.Run("complete_sample", func(t *testing.T) {
		r, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision})
		if err != nil {
			t.Fatal(err)
		}
		if r.Status != "complete" {
			t.Fatalf("T31-C04 complete sample: %+v", r)
		}
		if r.EffectiveConfig == nil {
			t.Fatal("T31-C04 complete missing EffectiveConfig")
		}
	})

	t.Run("unknown_bootstrap", func(t *testing.T) {
		src, err := os.ReadFile(filepath.Join("testdata", "task_contracts", "ConcatProbe.java"))
		if err != nil {
			t.Fatal(err)
		}
		classBytes := compileJavaClassRelease(t, "ConcatProbe", string(src), "17")
		old := []byte("StringConcatFactory")
		repl := []byte("XxxxxxConcatFactory")
		if len(old) != len(repl) || bytes.Count(classBytes, old) == 0 {
			t.Fatalf("T31-C04 cannot rewrite bootstrap utf8")
		}
		mutated := bytes.ReplaceAll(classBytes, old, repl)
		r, err := DecompileWithOptions(mutated, DecompileOptions{Mode: Precision})
		if r.Status == "complete" {
			t.Fatalf("T31-C04 unknown bootstrap counted complete: %+v err=%v", r, err)
		}
		if r.Status != "unsupported" && r.Status != "partial" {
			t.Fatalf("T31-C04 unknown bootstrap status=%s err=%v", r.Status, err)
		}
		found := false
		for _, d := range r.Diagnostics {
			if d.Code == "unsupported_bootstrap" || strings.Contains(d.Message, "unsupported_bootstrap") {
				found = true
			}
		}
		if r.Status == "unsupported" && !found {
			t.Fatalf("T31-C04 unsupported without bootstrap diagnostic: %+v", r.Diagnostics)
		}
		if r.Status == "complete" {
			t.Fatal("stub/unknown counted as round-trip")
		}
	})
}

func compileJavaClassRelease(t *testing.T, className, src, release string) []byte {
	t.Helper()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Fatalf("T31-C04 javac required: %v", err)
	}
	dir := t.TempDir()
	srcPath := filepath.Join(dir, className+".java")
	if err := os.WriteFile(srcPath, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(javac, "--release", release, "-d", dir, srcPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("javac %s: %v\n%s", className, err, out)
	}
	raw, err := os.ReadFile(filepath.Join(dir, className+".class"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
