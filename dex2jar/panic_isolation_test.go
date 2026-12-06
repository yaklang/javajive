package dex2jar

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"github.com/yaklang/javajive/dex2jar/lower"
	"github.com/yaklang/javajive/dex2jar/model"
)

func TestFailureRecoverIsolatesClassPanicAndInvalidDescriptor(t *testing.T) {
	file := &model.File{
		Entry: "classes.dex",
		Types: []model.Type{
			{Descriptor: "Lapp/Bad;"},
			{Descriptor: "Lapp/Good;"},
			{Descriptor: "Ljava/lang/Object;"},
		},
		Classes: []model.Class{
			{Descriptor: "Lapp/Bad;", Superclass: "Ljava/lang/Object;", AccessFlags: 0x1},
			{Descriptor: "Lapp/Good;", Superclass: "Ljava/lang/Object;", AccessFlags: 0x1},
		},
	}
	app := &model.Application{Files: []*model.File{file}}

	panickingLower := func(f *model.File, c *model.Class, opts lower.ClassOptions, policy lower.FailurePolicy) (lower.ClassResult, error) {
		if c.Descriptor == "Lapp/Bad;" {
			panic("simulated lowering boom")
		}
		return lower.ClassWithPolicy(f, c, opts, policy)
	}

	// Under FailureRecover, a single panicked class must be isolated while healthy classes survive.
	jarBytes, detailed, err := applicationToJarWithLower(app, FailureRecover, panickingLower)
	if err != nil {
		t.Fatalf("FailureRecover should isolate single-class panic, got err: %v", err)
	}
	if detailed.Status != "partial" {
		t.Fatalf("expected status=partial, got %q", detailed.Status)
	}
	if detailed.Summary.Classes != 1 {
		t.Fatalf("expected 1 healthy class emitted, got %d", detailed.Summary.Classes)
	}
	foundPanicDiag := false
	for _, d := range detailed.Diagnostics {
		if d.Category == "internal" && d.Action == "skip_class_panic" && d.Class == "Lapp/Bad;" && strings.Contains(d.Message, "simulated lowering boom") {
			foundPanicDiag = true
		}
	}
	if !foundPanicDiag {
		t.Fatalf("missing forensic skip_class_panic diagnostic: %+v", detailed.Diagnostics)
	}
	zr, err := zip.NewReader(bytes.NewReader(jarBytes), int64(len(jarBytes)))
	if err != nil {
		t.Fatalf("invalid output JAR: %v", err)
	}
	foundGood := false
	for _, f := range zr.File {
		if f.Name == "app/Good.class" {
			foundGood = true
		}
	}
	if !foundGood {
		t.Fatal("expected app/Good.class in recovered JAR")
	}

	// Under FailureStrict, the panic must surface with class/entry/location details.
	var strictPanic any
	func() {
		defer func() { strictPanic = recover() }()
		_, _, _ = applicationToJarWithLower(app, FailureStrict, panickingLower)
	}()
	if strictPanic == nil || !strings.Contains(strictPanic.(string), "Lapp/Bad;") || !strings.Contains(strictPanic.(string), "simulated lowering boom") {
		t.Fatalf("unexpected strict panic value: %v", strictPanic)
	}

	// Duplicate / invalid descriptors under FailureRecover must skip only the bad entry.
	dupFile := &model.File{
		Entry: "classes.dex",
		Types: []model.Type{
			{Descriptor: "Lapp/Good;"},
			{Descriptor: "Ljava/lang/Object;"},
		},
		Classes: []model.Class{
			{Descriptor: "bad_descriptor", Superclass: "Ljava/lang/Object;", AccessFlags: 0x1},
			{Descriptor: "Lapp/Good;", Superclass: "Ljava/lang/Object;", AccessFlags: 0x1},
			{Descriptor: "Lapp/Good;", Superclass: "Ljava/lang/Object;", AccessFlags: 0x1},
		},
	}
	dupApp := &model.Application{Files: []*model.File{dupFile}}
	if _, rep, err := applicationToJarWithPolicy(dupApp, FailureRecover); err != nil || rep.Summary.Classes != 1 || rep.Summary.Warnings < 2 {
		t.Fatalf("FailureRecover duplicate/invalid descriptor handling failed: err=%v rep=%+v", err, rep)
	}
}
