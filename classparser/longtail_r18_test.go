package javaclassparser

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/internal/workbudget"
)

func TestLongtailR18StaticMethodInGenericClassDoesNotLeakClassTypeVar(t *testing.T) {
	mustIdx := func(idx uint16, err error) uint16 {
		t.Helper()
		if err != nil {
			t.Fatalf("pool entry: %v", err)
		}
		return idx
	}

	// class example.Box<T> {
	//   static String[] copyToArray(List<String> list) {
	//     return (String[]) list.toArray(new String[0]);
	//   }
	// }
	// Both List.toArray(T[])'s callee method-formal T[] and Box<T>'s class
	// formal T must never leak an illegal `(T[])` cast into the static method.
	cb := classfilebuilder.NewClass("example/Box", "java/lang/Object", 0x0021)
	cb.SetClassSignature("<T:Ljava/lang/Object;>Ljava/lang/Object;")
	m := cb.AddMethod(0x0009, "copyToArray", "(Ljava/util/List;)[Ljava/lang/String;")
	cb.SetMethodSignature(m, "(Ljava/util/List<Ljava/lang/String;>;)[Ljava/lang/String;")
	strCls := mustIdx(cb.Pool().Class("java/lang/String"))
	strArrCls := mustIdx(cb.Pool().Class("[Ljava/lang/String;"))
	toArrayRef := mustIdx(cb.Pool().InterfaceMethodref("java/util/List", "toArray", "([Ljava/lang/Object;)[Ljava/lang/Object;"))
	mc := m.Code()
	mc.Load(classfilebuilder.RefLocal, 0)
	mc.Emit(classfilebuilder.ICONST_0)
	mc.CP(classfilebuilder.ANEWARRAY, strCls)
	mc.InvokeInterface(toArrayRef)
	mc.CP(classfilebuilder.CHECKCAST, strArrCls)
	mc.Emit(classfilebuilder.ARETURN)

	raw, err := cb.Bytes()
	if err != nil {
		t.Fatalf("Bytes: %v", err)
	}
	src, err := Decompile(raw)
	if err != nil {
		t.Fatalf("Decompile: %v", err)
	}
	if strings.Contains(src, "(T[])") || strings.Contains(src, "(T)") {
		t.Fatalf("static method leaked enclosing class type variable T into cast:\n%s", src)
	}
	if !strings.Contains(src, "toArray(") {
		t.Fatalf("expected toArray invocation in decompiled output:\n%s", src)
	}
}

func TestLongtailR18ClinitForwardStaticFieldReadQualified(t *testing.T) {
	mustIdx := func(idx uint16, err error) uint16 {
		t.Helper()
		if err != nil {
			t.Fatalf("pool entry: %v", err)
		}
		return idx
	}

	// class example.ForwardInit {
	//   public static final Object FIRST;
	//   public static final Object SECOND;
	//   public static final Object THIRD;
	//   static {
	//     FIRST = ForwardInit.SECOND; // forward read before SECOND assignment
	//     SECOND = new Object();      // straight-line assignment
	//     THIRD = SECOND;             // post-assignment read stays bare
	//   }
	// }
	cb := classfilebuilder.NewClass("example/ForwardInit", "java/lang/Object", 0x0021)
	cb.AddField(0x0019, "FIRST", "Ljava/lang/Object;")
	cb.AddField(0x0019, "SECOND", "Ljava/lang/Object;")
	cb.AddField(0x0019, "THIRD", "Ljava/lang/Object;")
	fFirst := mustIdx(cb.Pool().Fieldref("example/ForwardInit", "FIRST", "Ljava/lang/Object;"))
	fSecond := mustIdx(cb.Pool().Fieldref("example/ForwardInit", "SECOND", "Ljava/lang/Object;"))
	fThird := mustIdx(cb.Pool().Fieldref("example/ForwardInit", "THIRD", "Ljava/lang/Object;"))
	objCls := mustIdx(cb.Pool().Class("java/lang/Object"))
	objInit := mustIdx(cb.Pool().Methodref("java/lang/Object", "<init>", "()V"))
	clinit := cb.AddMethod(0x0008, "<clinit>", "()V")
	cc := clinit.Code()
	cc.CP(classfilebuilder.GETSTATIC, fSecond)
	cc.CP(classfilebuilder.PUTSTATIC, fFirst)
	cc.CP(classfilebuilder.NEW, objCls)
	cc.Emit(classfilebuilder.DUP)
	cc.CP(classfilebuilder.INVOKESPECIAL, objInit)
	cc.CP(classfilebuilder.PUTSTATIC, fSecond)
	cc.CP(classfilebuilder.GETSTATIC, fSecond)
	cc.CP(classfilebuilder.PUTSTATIC, fThird)
	cc.Emit(classfilebuilder.RETURN)

	raw, err := cb.Bytes()
	if err != nil {
		t.Fatalf("Bytes: %v", err)
	}
	src, err := Decompile(raw)
	if err != nil {
		t.Fatalf("Decompile: %v", err)
	}
	if !strings.Contains(src, "FIRST = ForwardInit.SECOND;") {
		t.Fatalf("expected forward read in <clinit> to be qualified as ForwardInit.SECOND:\n%s", src)
	}
	if !strings.Contains(src, "SECOND = new Object();") {
		t.Fatalf("expected LHS putstatic to remain unqualified SECOND = ...:\n%s", src)
	}
	if !strings.Contains(src, "THIRD = SECOND;") {
		t.Fatalf("expected post-assignment straight-line read to remain bare THIRD = SECOND;:\n%s", src)
	}
}

func TestLongtailR18DecoupledRawAndSiblingMetaCacheLifecycle(t *testing.T) {
	makeClass := func(name string) (*ClassObject, []byte) {
		cb := classfilebuilder.NewClass(name, "java/lang/Object", 0x0021)
		cb.SetClassSignature("<E:Ljava/lang/Object;>Ljava/lang/Object;")
		m := cb.AddMethod(0x0001, "id", "(Ljava/lang/Object;)Ljava/lang/Object;")
		cb.SetMethodSignature(m, "(TE;)TE;")
		mc := m.Code()
		mc.Load(classfilebuilder.RefLocal, 1)
		mc.Emit(classfilebuilder.ARETURN)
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

	obj, raw := makeClass("pkg/HotSibling")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("pkg/HotSibling.class")
	if err != nil {
		t.Fatalf("zip create: %v", err)
	}
	if _, err := w.Write(raw); err != nil {
		t.Fatalf("zip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	jarPath := filepath.Join(t.TempDir(), "decoupled.jar")
	if err := os.WriteFile(jarPath, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write jar: %v", err)
	}

	z, err := NewJarFSFromLocal(jarPath)
	if err != nil {
		t.Fatalf("NewJarFSFromLocal: %v", err)
	}
	defer z.Close()

	// Populate parsed, raw, and siblingMeta caches.
	z.storeCachedArchiveClass("pkg/HotSibling", obj, raw, len(raw))
	z.storeRawClass("pkg/HotSibling", raw)
	z.storeMissingRawClass("pkg/AbsentSibling")
	meta := callbinding.Class{Name: "pkg/HotSibling"}
	z.storeSiblingInvocationMetadata("pkg/HotSibling", true, meta, true, nil)
	z.storeSiblingGenericSignatures("pkg/HotSibling", "<E:Ljava/lang/Object;>Ljava/lang/Object;", map[string]string{"id\x00(Ljava/lang/Object;)Ljava/lang/Object;": "(TE;)TE;"}, nil)

	// Simulate heavy *ClassObject cache eviction: clear parsedClasses completely.
	z.parsedClassMu.Lock()
	z.parsedClasses = nil
	z.parsedByHash = nil
	z.parsedOrder = nil
	z.parsedClassBytes = 0
	z.parsedClassMu.Unlock()

	// Decoupled rawClasses and siblingMeta caches MUST still hit after parsedClasses eviction.
	gotRaw, present, hit := z.lookupRawClass("pkg/HotSibling")
	if !hit || !present || !bytes.Equal(gotRaw, raw) {
		t.Fatalf("expected rawClasses hit after parsedClasses eviction: hit=%v present=%v len=%d", hit, present, len(gotRaw))
	}
	if _, missPresent, missHit := z.lookupRawClass("pkg/AbsentSibling"); !missHit || missPresent {
		t.Fatalf("expected negative rawClasses cache hit for missing sibling: hit=%v present=%v", missHit, missPresent)
	}
	gotMeta, gotValid, metaHit := z.lookupSiblingInvocationMetadata("pkg/HotSibling", true, nil)
	if !metaHit || !gotValid || gotMeta.Name != "pkg/HotSibling" {
		t.Fatalf("expected siblingMeta invocation hit after parsedClasses eviction: hit=%v valid=%v meta=%+v", metaHit, gotValid, gotMeta)
	}
	gotSig, gotMethods, sigHit := z.lookupSiblingGenericSignatures("pkg/HotSibling", nil)
	if !sigHit || gotSig != "<E:Ljava/lang/Object;>Ljava/lang/Object;" || gotMethods["id\x00(Ljava/lang/Object;)Ljava/lang/Object;"] != "(TE;)TE;" {
		t.Fatalf("expected siblingMeta generic sig hit after parsedClasses eviction: hit=%v sig=%q methods=%v", sigHit, gotSig, gotMethods)
	}

	// Cancelled work budget must bypass siblingMeta cleanly (fail-closed).
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelledWork := workbudget.New(ctx, workbudget.Limits{MaxRequestWork: 100})
	if _, _, ok := z.lookupSiblingInvocationMetadata("pkg/HotSibling", true, cancelledWork); ok {
		t.Fatal("expected cancelled work budget to bypass siblingMeta")
	}

	// Concurrent safety under -race across rawClasses and siblingMeta.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 64; i++ {
				z.lookupRawClass("pkg/HotSibling")
				z.storeRawClass("pkg/HotSibling", raw)
				z.lookupSiblingInvocationMetadata("pkg/HotSibling", true, nil)
				z.lookupSiblingGenericSignatures("pkg/HotSibling", nil)
			}
		}()
	}
	wg.Wait()

	// Close must release both decoupled caches cleanly.
	if err := z.Close(); err != nil {
		t.Fatalf("JarFS.Close: %v", err)
	}
	if z.rawClasses != nil || z.rawOrder != nil || z.rawClassBytes != 0 {
		t.Fatalf("JarFS.Close did not release rawClasses (bytes=%d)", z.rawClassBytes)
	}
	if z.siblingMeta != nil || z.siblingMetaOrder != nil {
		t.Fatal("JarFS.Close did not release siblingMeta")
	}
}
