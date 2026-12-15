package javaclassparser

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

func TestLongtailParsedCacheHeapWeightAndCloseRelease(t *testing.T) {
	makeClass := func(name string) (*ClassObject, []byte) {
		cb := classfilebuilder.NewClass(name, "java/lang/Object", 0x0021)
		cb.AddMethod(0x0001, "m", "()V").Code().Emit(classfilebuilder.RETURN)
		raw, err := cb.Bytes()
		if err != nil {
			t.Fatalf("Bytes(%s): %v", name, err)
		}
		obj, err := Parse(raw)
		if err != nil {
			t.Fatalf("Parse(%s): %v", name, err)
		}
		return obj, raw
	}

	obj, raw := makeClass("pkg/WeightSample")
	estNoRaw := estimatedParsedClassBytes(obj, len(raw), false)
	estWithRaw := estimatedParsedClassBytes(obj, len(raw), true)
	if estNoRaw <= int64(len(raw)) {
		t.Fatalf("expected estimatedParsedClassBytes(%d) > rawLen(%d)", estNoRaw, len(raw))
	}
	if estWithRaw <= estNoRaw {
		t.Fatalf("expected hasRaw estimate (%d) > without-raw estimate (%d)", estWithRaw, estNoRaw)
	}
	if capped := estimatedParsedClassBytes(obj, jarParsedClassMaxEntryBytes, true); capped != jarParsedClassMaxEntryBytes {
		t.Fatalf("expected capped estimate == %d, got %d", jarParsedClassMaxEntryBytes, capped)
	}

	z := &JarFS{
		nativeMembersIndex: nativeMemberIndex{
			valid:     true,
			typeUsers: map[string]map[string]bool{"pkg/Owner": {"pkg/Ref": true}},
		},
		sourceOwnership: &sourceOwnershipCache{},
	}
	z.desugaredCandidates.Store("pkg/Candidate", true)
	z.cacheMissingArchiveClass("pkg/MissingA")
	z.cacheMissingArchiveClass("pkg/MissingB")
	z.parsedClassMu.RLock()
	ea := z.parsedClasses["pkg/MissingA"]
	eb := z.parsedClasses["pkg/MissingB"]
	z.parsedClassMu.RUnlock()
	if ea != missingArchiveClassEntry || eb != missingArchiveClassEntry {
		t.Fatalf("expected shared missingArchiveClassEntry sentinel, got %p vs %p", ea, eb)
	}

	// Populating a previously-missing name must NOT mutate missingArchiveClassEntry.
	z.storeCachedArchiveClass("pkg/MissingA", obj, raw, len(raw))
	if missingArchiveClassEntry.present || missingArchiveClassEntry.obj != nil || missingArchiveClassEntry.raw != nil {
		t.Fatal("shared missingArchiveClassEntry sentinel was mutated")
	}
	if got := z.lookupParsedByNameRaw("pkg/MissingA", raw); got != obj {
		t.Fatalf("expected populated entry hit after missing sentinel, got %v", got)
	}

	// Close must release all archive-level caches and indices.
	if err := z.Close(); err != nil {
		t.Fatalf("JarFS.Close: %v", err)
	}
	if z.parsedClasses != nil || z.parsedByHash != nil || z.parsedOrder != nil || z.parsedClassBytes != 0 {
		t.Fatalf("JarFS.Close did not clear parsed class cache (bytes=%d)", z.parsedClassBytes)
	}
	if z.nativeMembersIndex.valid || z.nativeMembersIndex.typeUsers != nil || z.sourceOwnership != nil {
		t.Fatal("JarFS.Close did not release nativeMembersIndex/sourceOwnership")
	}
	if _, stillPresent := z.desugaredCandidates.Load("pkg/Candidate"); stillPresent {
		t.Fatal("JarFS.Close did not clear desugaredCandidates")
	}
}

func TestLongtailSiblingClassSigNoImportLeak(t *testing.T) {
	mustIdx := func(idx uint16, err error) uint16 {
		t.Helper()
		if err != nil {
			t.Fatalf("pool entry: %v", err)
		}
		return idx
	}

	// Sibling class with a generic constructor bound referencing
	// java/lang/reflect/AccessibleObject and java/lang/reflect/Member.
	holder := classfilebuilder.NewClass("pkg/Holder", "java/lang/Object", 0x0021)
	holder.SetClassSignature("<T:Ljava/lang/Object;>Ljava/lang/Object;")
	ctor := holder.AddMethod(0x0001, "<init>", "(Ljava/lang/reflect/AccessibleObject;)V")
	holder.SetMethodSignature(ctor, "<M:Ljava/lang/reflect/AccessibleObject;:Ljava/lang/reflect/Member;>(TM;)V")
	cc := ctor.Code()
	cc.Load(classfilebuilder.RefLocal, 0)
	cc.CP(classfilebuilder.INVOKESPECIAL, mustIdx(holder.Pool().Methodref("java/lang/Object", "<init>", "()V")))
	cc.Emit(classfilebuilder.RETURN)
	getM := holder.AddMethod(0x0001, "get", "()Ljava/lang/Object;")
	holder.SetMethodSignature(getM, "()TT;")
	gc := getM.Code()
	gc.Emit(classfilebuilder.ACONST_NULL)
	gc.Emit(classfilebuilder.ARETURN)
	holderBytes, err := holder.Bytes()
	if err != nil {
		t.Fatalf("holder.Bytes: %v", err)
	}

	caller := classfilebuilder.NewClass("pkg/Caller", "java/lang/Object", 0x0021)
	f := caller.AddField(0x0012, "h", "Lpkg/Holder;")
	caller.SetFieldSignature(f, "Lpkg/Holder<Ljava/lang/String;>;")
	readM := caller.AddMethod(0x0001, "read", "()Ljava/lang/String;")
	rc := readM.Code()
	rc.Load(classfilebuilder.RefLocal, 0)
	rc.CP(classfilebuilder.GETFIELD, mustIdx(caller.Pool().Fieldref("pkg/Caller", "h", "Lpkg/Holder;")))
	rc.CP(classfilebuilder.INVOKEVIRTUAL, mustIdx(caller.Pool().Methodref("pkg/Holder", "get", "()Ljava/lang/Object;")))
	rc.CP(classfilebuilder.CHECKCAST, mustIdx(caller.Pool().Class("java/lang/String")))
	rc.Emit(classfilebuilder.ARETURN)
	callerBytes, err := caller.Bytes()
	if err != nil {
		t.Fatalf("caller.Bytes: %v", err)
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, raw := range map[string][]byte{
		"pkg/Holder.class": holderBytes,
		"pkg/Caller.class": callerBytes,
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(raw); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	jarPath := filepath.Join(t.TempDir(), "sigleak.jar")
	if err := os.WriteFile(jarPath, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write jar: %v", err)
	}

	// Cold order: decompile Caller first (cache miss on Holder).
	zCold, err := NewJarFSFromLocal(jarPath)
	if err != nil {
		t.Fatalf("NewJarFSFromLocal(cold): %v", err)
	}
	defer zCold.Close()
	outCold, err := zCold.ReadClassOutcome("pkg/Caller.class")
	if err != nil {
		t.Fatalf("ReadClassOutcome(cold): %v", err)
	}

	// Warm order: decompile Holder first, then Caller (cache hit on Holder).
	zWarm, err := NewJarFSFromLocal(jarPath)
	if err != nil {
		t.Fatalf("NewJarFSFromLocal(warm): %v", err)
	}
	defer zWarm.Close()
	if _, err := zWarm.ReadClassOutcome("pkg/Holder.class"); err != nil {
		t.Fatalf("ReadClassOutcome(Holder): %v", err)
	}
	outWarm, err := zWarm.ReadClassOutcome("pkg/Caller.class")
	if err != nil {
		t.Fatalf("ReadClassOutcome(warm): %v", err)
	}

	if !bytes.Equal(outCold.Source, outWarm.Source) {
		t.Fatalf("cache-order nondeterminism on pkg/Caller:\n--- cold ---\n%s\n--- warm ---\n%s", outCold.Source, outWarm.Source)
	}
	src := string(outCold.Source)
	if strings.Contains(src, "AccessibleObject") || strings.Contains(src, "java.lang.reflect.Member") {
		t.Fatalf("sibling constructor bound types leaked into caller imports:\n%s", src)
	}
}
