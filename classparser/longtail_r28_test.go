package javaclassparser

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/internal/workbudget"
)

func buildArchiveWithSizedOuterAndStaticChild(t *testing.T, targetOuterMinBytes int) (string, []byte, []byte) {
	t.Helper()
	outer := classfilebuilder.NewClass("demo/BigOuter", "java/lang/Object", 0x0021)
	outer.SetVersion(52)
	outer.SetInnerClasses([]classfilebuilder.InnerClassSpec{
		{Inner: "Ldemo/BigOuter$Entry;", Outer: "Ldemo/BigOuter;", Name: "Entry", Flags: 0x0009},
	})
	mustIdx := func(idx uint16, err error) uint16 {
		t.Helper()
		if err != nil {
			t.Fatalf("pool entry: %v", err)
		}
		return idx
	}
	op := outer.Pool()
	objInit := mustIdx(op.Methodref("java/lang/Object", "<init>", "()V"))
	oc := outer.AddMethod(0x0001, "<init>", "()V").Code()
	oc.Load(classfilebuilder.RefLocal, 0)
	oc.CP(classfilebuilder.INVOKESPECIAL, objInit)
	oc.Emit(classfilebuilder.RETURN)

	// Pad constant pool UTF-8 entries deterministically to reach targetOuterMinBytes.
	chunk := strings.Repeat("X", 40000)
	for i := 0; (i+1)*40000 < targetOuterMinBytes+80000; i++ {
		if _, err := op.UTF8(fmt.Sprintf("P%04d_%s", i, chunk)); err != nil {
			t.Fatalf("pad utf8 %d: %v", i, err)
		}
		rawCheck, err := outer.Bytes()
		if err != nil {
			t.Fatalf("outer.Bytes check: %v", err)
		}
		if len(rawCheck) >= targetOuterMinBytes {
			break
		}
	}
	outerRaw, err := outer.Bytes()
	if err != nil {
		t.Fatalf("outer.Bytes: %v", err)
	}
	if len(outerRaw) < targetOuterMinBytes {
		t.Fatalf("outerRaw size %d < target %d", len(outerRaw), targetOuterMinBytes)
	}

	child := classfilebuilder.NewClass("demo/BigOuter$Entry", "java/lang/Object", 0x0021)
	child.SetVersion(52)
	child.SetInnerClasses([]classfilebuilder.InnerClassSpec{
		{Inner: "Ldemo/BigOuter$Entry;", Outer: "Ldemo/BigOuter;", Name: "Entry", Flags: 0x0009},
	})
	child.AddField(0x0000, "code", "I")
	cp := child.Pool()
	cObjInit := mustIdx(cp.Methodref("java/lang/Object", "<init>", "()V"))
	codeField := mustIdx(cp.Fieldref("demo/BigOuter$Entry", "code", "I"))
	cc := child.AddMethod(0x0000, "<init>", "(I)V").Code()
	cc.Load(classfilebuilder.RefLocal, 0)
	cc.CP(classfilebuilder.INVOKESPECIAL, cObjInit)
	cc.Load(classfilebuilder.RefLocal, 0)
	cc.Load(classfilebuilder.IntLocal, 1)
	cc.CP(classfilebuilder.PUTFIELD, codeField)
	cc.Emit(classfilebuilder.RETURN)
	childRaw, err := child.Bytes()
	if err != nil {
		t.Fatalf("child.Bytes: %v", err)
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, item := range []struct {
		name string
		raw  []byte
	}{
		{"demo/BigOuter.class", outerRaw},
		{"demo/BigOuter$Entry.class", childRaw},
	} {
		w, err := zw.Create(item.name)
		if err != nil {
			t.Fatalf("zip create %s: %v", item.name, err)
		}
		if _, err := w.Write(item.raw); err != nil {
			t.Fatalf("zip write %s: %v", item.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	jarPath := filepath.Join(t.TempDir(), "sized_outer.jar")
	if err := os.WriteFile(jarPath, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write jar: %v", err)
	}
	return jarPath, outerRaw, childRaw
}

func TestLongtailR28OuterInnerArchiveSizeSymmetryAndSiblingOwnerSummary(t *testing.T) {
	t.Run("1.1MiB outer inlines child and suppresses standalone child symmetrically", func(t *testing.T) {
		jarPath, outerRaw, _ := buildArchiveWithSizedOuterAndStaticChild(t, (1<<20)+100_000)
		if len(outerRaw) <= jarParsedClassMaxEntryBytes || len(outerRaw) > jarArchiveClassMaxEntryBytes {
			t.Fatalf("unexpected outer size %d", len(outerRaw))
		}
		// Order 1: child read before outer.
		z1, err := NewJarFSFromLocal(jarPath)
		if err != nil {
			t.Fatalf("NewJarFSFromLocal(1): %v", err)
		}
		defer z1.Close()
		childOut1, err := z1.ReadClassOutcome("demo/BigOuter$Entry.class")
		if err != nil {
			t.Fatalf("ReadClassOutcome(child 1): %v", err)
		}
		outerOut1, err := z1.ReadClassOutcome("demo/BigOuter.class")
		if err != nil {
			t.Fatalf("ReadClassOutcome(outer 1): %v", err)
		}
		if !strings.Contains(string(outerOut1.Source), "class Entry") {
			t.Fatalf("expected 1.1MiB outer to inline class Entry, got:\n%.400s", outerOut1.Source)
		}
		if strings.Contains(string(childOut1.Source), "class BigOuter$Entry") || strings.Contains(string(childOut1.Source), "class Entry") {
			t.Fatalf("expected child unit to be suppressed once inlined in outer, got:\n%s", childOut1.Source)
		}

		// Order 2: outer read before child must produce byte-identical sources.
		z2, err := NewJarFSFromLocal(jarPath)
		if err != nil {
			t.Fatalf("NewJarFSFromLocal(2): %v", err)
		}
		defer z2.Close()
		outerOut2, err := z2.ReadClassOutcome("demo/BigOuter.class")
		if err != nil {
			t.Fatalf("ReadClassOutcome(outer 2): %v", err)
		}
		childOut2, err := z2.ReadClassOutcome("demo/BigOuter$Entry.class")
		if err != nil {
			t.Fatalf("ReadClassOutcome(child 2): %v", err)
		}
		if !bytes.Equal(outerOut1.Source, outerOut2.Source) || !bytes.Equal(childOut1.Source, childOut2.Source) {
			t.Fatal("order-dependent outer/child output mismatch")
		}

		// Evict parsedClasses while retaining siblingMeta ownerSummary: workbudget charges must match warm hit.
		childObj, err := Parse(mustReadZipEntry(t, jarPath, "demo/BigOuter$Entry.class"))
		if err != nil {
			t.Fatalf("Parse(child): %v", err)
		}
		warmBudget := workbudget.New(context.Background(), workbudget.Limits{MaxGraphScans: 10000})
		ownerWarm, okWarm := z2.nativeMemberOutermostNamedOwner("demo/BigOuter", warmBudget)
		indWarm := z2.nativeMemberIndependentObject(childObj)

		z2.parsedClassMu.Lock()
		delete(z2.parsedClasses, "demo/BigOuter")
		z2.parsedOrder = nil
		z2.parsedClassBytes = 0
		z2.parsedClassMu.Unlock()

		metaBudget := workbudget.New(context.Background(), workbudget.Limits{MaxGraphScans: 10000})
		ownerMeta, okMeta := z2.nativeMemberOutermostNamedOwner("demo/BigOuter", metaBudget)
		indMeta := z2.nativeMemberIndependentObject(childObj)
		if !okWarm || !okMeta || ownerWarm != "demo/BigOuter" || ownerMeta != "demo/BigOuter" {
			t.Fatalf("outermost owner mismatch: warm=(%q,%v) meta=(%q,%v)", ownerWarm, okWarm, ownerMeta, okMeta)
		}
		if warmBudget.Used(workbudget.CounterGraphScans) != metaBudget.Used(workbudget.CounterGraphScans) {
			t.Fatalf("workbudget mismatch: warm=%d meta=%d",
				warmBudget.Used(workbudget.CounterGraphScans), metaBudget.Used(workbudget.CounterGraphScans))
		}
		if indWarm == nil || indMeta == nil || indWarm.GetClassName() != indMeta.GetClassName() {
			t.Fatalf("independent boundary mismatch: warm=%v meta=%v", indWarm, indMeta)
		}
	})

	t.Run("2.1MiB outer declines inlining symmetrically and negative-caches oversized archive entry", func(t *testing.T) {
		jarPath, outerRaw, _ := buildArchiveWithSizedOuterAndStaticChild(t, (2<<20)+100_000)
		if len(outerRaw) <= jarArchiveClassMaxEntryBytes {
			t.Fatalf("expected outer > %d, got %d", jarArchiveClassMaxEntryBytes, len(outerRaw))
		}
		z, err := NewJarFSFromLocal(jarPath)
		if err != nil {
			t.Fatalf("NewJarFSFromLocal: %v", err)
		}
		defer z.Close()

		outerOut, err := z.ReadClassOutcome("demo/BigOuter.class")
		if err != nil {
			t.Fatalf("ReadClassOutcome(outer): %v", err)
		}
		childOut, err := z.ReadClassOutcome("demo/BigOuter$Entry.class")
		if err != nil {
			t.Fatalf("ReadClassOutcome(child): %v", err)
		}
		if strings.Contains(string(outerOut.Source), "class Entry") {
			t.Fatalf("oversized >2MiB outer must not inline child while child flattens:\n%.400s", outerOut.Source)
		}
		if !strings.Contains(string(childOut.Source), "class BigOuter$Entry") {
			t.Fatalf("expected flat standalone child class when outer exceeds 2MiB cap, got:\n%s", childOut.Source)
		}
		z.parsedClassMu.RLock()
		negEntry := z.parsedClasses["demo/BigOuter"]
		z.parsedClassMu.RUnlock()
		if negEntry == nil || !negEntry.present || negEntry.valid || negEntry.obj != nil || negEntry.raw != nil || negEntry.rawLen != len(outerRaw) {
			t.Fatalf("expected metadata-only negative cache entry for oversized class, got %+v", negEntry)
		}
	})
}

func TestLongtailR28RecordMembersIndexedLedgerEquivalence(t *testing.T) {
	cb := classfilebuilder.NewClass("demo/LedgerTarget", "java/lang/Object", 0x0021)
	cb.AddField(0x0001, "alpha", "I")
	cb.AddField(0x0001, "9field", "I") // leading-digit identifier normalized by SafeIdentifier
	cb.AddField(0x0001, "omitted", "I")
	cb.AddMethod(0x0001, "keep", "()V").Code().Emit(classfilebuilder.RETURN)
	cb.AddMethod(0x0001, "broken", "(I)V").Code().Emit(classfilebuilder.RETURN)
	raw, err := cb.Bytes()
	if err != nil {
		t.Fatalf("cb.Bytes: %v", err)
	}
	obj, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	d := NewClassObjectDumper(obj)
	d.report = &DecompileResult{
		Members:     newMemberLedger(obj),
		StubMethods: []string{"broken(I)V"},
	}
	d.recordMembers(
		[]*dumpedMethods{{methodName: "keep", descriptor: "()V"}},
		[]dumpedFields{{fieldName: "alpha"}, {fieldName: "_9field"}},
	)
	states := map[string]string{}
	for _, m := range d.report.Members {
		states[m.Kind+":"+m.Name+":"+m.Descriptor] = m.State
	}
	if states["field:alpha:I"] != "preserved" || states["field:9field:I"] != "preserved" || states["field:omitted:I"] != "unsupported" {
		t.Fatalf("unexpected field ledger states: %v", states)
	}
	if states["method:keep:()V"] != "preserved" || states["method:broken:(I)V"] != "stub" {
		t.Fatalf("unexpected method ledger states: %v", states)
	}
}

func mustReadZipEntry(t *testing.T, jarPath, entryName string) []byte {
	t.Helper()
	zr, err := zip.OpenReader(jarPath)
	if err != nil {
		t.Fatalf("zip.OpenReader: %v", err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == entryName {
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("open %s: %v", entryName, err)
			}
			defer rc.Close()
			var b bytes.Buffer
			if _, err := b.ReadFrom(rc); err != nil {
				t.Fatalf("read %s: %v", entryName, err)
			}
			return b.Bytes()
		}
	}
	t.Fatalf("missing entry %s", entryName)
	return nil
}
