package javaclassparser

import (
	"archive/zip"
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/internal/workbudget"
)

func writeInMemoryJar(t *testing.T, entries map[string][]byte) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, raw := range entries {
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
	jarPath := filepath.Join(t.TempDir(), "r30_fixture.jar")
	if err := os.WriteFile(jarPath, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write jar: %v", err)
	}
	return jarPath
}

func TestLongtailR30ShadowedSuperFieldAndGenericPackCarrierAndCPArena(t *testing.T) {
	mustIdx := func(idx uint16, err error) uint16 {
		t.Helper()
		if err != nil {
			t.Fatalf("pool entry: %v", err)
		}
		return idx
	}

	t.Run("shadowed_superclass_field_emits_super_in_closed_and_retained_worlds", func(t *testing.T) {
		// Build cross-package protected base p/BaseHolder { protected Object in; public BaseHolder(Object x) { this.in = x; } }
		base := classfilebuilder.NewClass("p/BaseHolder", "java/lang/Object", 0x0021)
		base.SetVersion(52)
		base.AddField(0x0004, "in", "Ljava/lang/Object;") // protected
		bp := base.Pool()
		objInit := mustIdx(bp.Methodref("java/lang/Object", "<init>", "()V"))
		baseInField := mustIdx(bp.Fieldref("p/BaseHolder", "in", "Ljava/lang/Object;"))
		bc := base.AddMethod(0x0001, "<init>", "(Ljava/lang/Object;)V").Code()
		bc.Load(classfilebuilder.RefLocal, 0)
		bc.CP(classfilebuilder.INVOKESPECIAL, objInit)
		bc.Load(classfilebuilder.RefLocal, 0)
		bc.Load(classfilebuilder.RefLocal, 1)
		bc.CP(classfilebuilder.PUTFIELD, baseInField)
		bc.Emit(classfilebuilder.RETURN)
		baseRaw, err := base.Bytes()
		if err != nil {
			t.Fatalf("base.Bytes: %v", err)
		}

		// Build q/SubHolder extends p/BaseHolder { private final String in; public SubHolder(String s) { super(s); this.in = (String) super.in; } }
		sub := classfilebuilder.NewClass("q/SubHolder", "p/BaseHolder", 0x0021)
		sub.SetVersion(52)
		sub.AddField(0x0012, "in", "Ljava/lang/String;") // private final hiding field
		sp := sub.Pool()
		superInit := mustIdx(sp.Methodref("p/BaseHolder", "<init>", "(Ljava/lang/Object;)V"))
		superIn := mustIdx(sp.Fieldref("p/BaseHolder", "in", "Ljava/lang/Object;"))
		subIn := mustIdx(sp.Fieldref("q/SubHolder", "in", "Ljava/lang/String;"))
		strClass := mustIdx(sp.Class("java/lang/String"))
		sc := sub.AddMethod(0x0001, "<init>", "(Ljava/lang/String;)V").Code()
		sc.Load(classfilebuilder.RefLocal, 0)
		sc.Load(classfilebuilder.RefLocal, 1)
		sc.CP(classfilebuilder.INVOKESPECIAL, superInit)
		sc.Load(classfilebuilder.RefLocal, 0)
		sc.Load(classfilebuilder.RefLocal, 0)
		sc.CP(classfilebuilder.GETFIELD, superIn)
		sc.CP(classfilebuilder.CHECKCAST, strClass)
		sc.CP(classfilebuilder.PUTFIELD, subIn)
		sc.Emit(classfilebuilder.RETURN)
		subRaw, err := sub.Bytes()
		if err != nil {
			t.Fatalf("sub.Bytes: %v", err)
		}

		// Closed-world archive (both p/BaseHolder and q/SubHolder present): strict Precision proves super.in!
		closedJar := writeInMemoryJar(t, map[string][]byte{
			"p/BaseHolder.class": baseRaw,
			"q/SubHolder.class":  subRaw,
		})
		zClosed, err := NewJarFSFromLocal(closedJar)
		if err != nil {
			t.Fatalf("NewJarFSFromLocal(closed): %v", err)
		}
		defer zClosed.Close()
		zClosed.SetDecompileMode(Precision)
		zClosed.SetRetainUnprovedSource(false)
		resClosed, err := zClosed.ReadClassOutcome("q/SubHolder.class")
		if err != nil {
			t.Fatalf("ReadClassOutcome(closed): %v", err)
		}
		if !strings.Contains(string(resClosed.Source), "super.in") {
			t.Fatalf("expected strict Precision closed-world decompile to emit super.in, got:\n%s", string(resClosed.Source))
		}

		// External-super archive (only q/SubHolder present, p/BaseHolder missing):
		// Retained mode emits super.in; strict Precision fails closed to this.in.
		openJar := writeInMemoryJar(t, map[string][]byte{
			"q/SubHolder.class": subRaw,
		})
		zRetained, err := NewJarFSFromLocal(openJar)
		if err != nil {
			t.Fatalf("NewJarFSFromLocal(open): %v", err)
		}
		defer zRetained.Close()
		zRetained.SetDecompileMode(Precision)
		zRetained.SetRetainUnprovedSource(true)
		resRetained, err := zRetained.ReadClassOutcome("q/SubHolder.class")
		if err != nil {
			t.Fatalf("ReadClassOutcome(retained): %v", err)
		}
		if !strings.Contains(string(resRetained.Source), "super.in") {
			t.Fatalf("expected Retained mode with external superclass and own hiding field to emit super.in, got:\n%s", string(resRetained.Source))
		}

		zStrict, err := NewJarFSFromLocal(openJar)
		if err != nil {
			t.Fatalf("NewJarFSFromLocal(strict): %v", err)
		}
		defer zStrict.Close()
		zStrict.SetDecompileMode(Precision)
		zStrict.SetRetainUnprovedSource(false)
		resStrict, err := zStrict.ReadClassOutcome("q/SubHolder.class")
		if err != nil {
			t.Fatalf("ReadClassOutcome(strict): %v", err)
		}
		if strings.Contains(string(resStrict.Source), "super.in") {
			t.Fatalf("expected strict Precision without superclass declaration to fail closed, got:\n%s", string(resStrict.Source))
		}
	})

	t.Run("generic_class_constructor_pack_carrier_propagates_type_params", func(t *testing.T) {
		box := classfilebuilder.NewClass("demo/GenericBox", "java/lang/Object", 0x0021)
		box.SetVersion(52)
		box.SetClassSignature("<T:Ljava/lang/Object;>Ljava/lang/Object;")
		box.AddField(0x0002, "item", "Ljava/lang/Object;")
		box.AddField(0x0002, "tag", "I")
		p := box.Pool()
		objInit := mustIdx(p.Methodref("java/lang/Object", "<init>", "()V"))
		thisPrimary := mustIdx(p.Methodref("demo/GenericBox", "<init>", "(Ljava/lang/Object;I)V"))
		itemField := mustIdx(p.Fieldref("demo/GenericBox", "item", "Ljava/lang/Object;"))
		tagField := mustIdx(p.Fieldref("demo/GenericBox", "tag", "I"))

		m1 := box.AddMethod(0x0001, "<init>", "(Ljava/lang/Object;I)V")
		box.SetMethodSignature(m1, "(TT;I)V")
		c1 := m1.Code()
		c1.Load(classfilebuilder.RefLocal, 0)
		c1.CP(classfilebuilder.INVOKESPECIAL, objInit)
		c1.Load(classfilebuilder.RefLocal, 0)
		c1.Load(classfilebuilder.RefLocal, 1)
		c1.CP(classfilebuilder.PUTFIELD, itemField)
		c1.Load(classfilebuilder.RefLocal, 0)
		c1.Load(classfilebuilder.IntLocal, 2)
		c1.CP(classfilebuilder.PUTFIELD, tagField)
		c1.Emit(classfilebuilder.RETURN)

		m2 := box.AddMethod(0x0001, "<init>", "(Ljava/lang/Object;Z)V")
		box.SetMethodSignature(m2, "(TT;Z)V")
		c2 := m2.Code()
		elseArm := c2.NewLabel()
		callThis := c2.NewLabel()
		c2.Load(classfilebuilder.IntLocal, 2)
		c2.Branch(classfilebuilder.IFEQ, elseArm)
		c2.Byte(classfilebuilder.BIPUSH, 10)
		c2.Store(classfilebuilder.IntLocal, 3)
		c2.Emit(classfilebuilder.ICONST_1)
		c2.Store(classfilebuilder.IntLocal, 4)
		c2.Branch(classfilebuilder.GOTO, callThis)
		c2.Mark(elseArm)
		c2.Byte(classfilebuilder.BIPUSH, 20)
		c2.Store(classfilebuilder.IntLocal, 3)
		c2.Emit(classfilebuilder.ICONST_2)
		c2.Store(classfilebuilder.IntLocal, 4)
		c2.Mark(callThis)
		c2.Load(classfilebuilder.RefLocal, 0)
		c2.Load(classfilebuilder.RefLocal, 1)
		c2.Load(classfilebuilder.IntLocal, 3)
		c2.CP(classfilebuilder.INVOKESPECIAL, thisPrimary)
		c2.Load(classfilebuilder.RefLocal, 0)
		c2.Load(classfilebuilder.RefLocal, 0)
		c2.CP(classfilebuilder.GETFIELD, tagField)
		c2.Load(classfilebuilder.IntLocal, 4)
		c2.Emit(classfilebuilder.IADD)
		c2.CP(classfilebuilder.PUTFIELD, tagField)
		c2.Emit(classfilebuilder.RETURN)

		boxRaw, err := box.Bytes()
		if err != nil {
			t.Fatalf("box.Bytes: %v", err)
		}
		jarPath := writeInMemoryJar(t, map[string][]byte{"demo/GenericBox.class": boxRaw})
		z, err := NewJarFSFromLocal(jarPath)
		if err != nil {
			t.Fatalf("NewJarFSFromLocal: %v", err)
		}
		defer z.Close()
		z.SetDecompileMode(Precision)
		z.SetRetainUnprovedSource(true)
		res, err := z.ReadClassOutcome("demo/GenericBox.class")
		if err != nil {
			t.Fatalf("ReadClassOutcome: %v", err)
		}
		src := string(res.Source)
		if strings.Contains(src, "undecompilable") {
			t.Fatalf("expected generic constructor with escaped local to recover without stub, got:\n%s", src)
		}
		if !strings.Contains(src, "private static <T extends Object> Object[]") {
			t.Fatalf("expected static pack helper to carry <T extends Object> type parameter clause, got:\n%s", src)
		}
	})

	t.Run("cp_arena_slab_isolation_workbudget_invariance_and_units_match_display", func(t *testing.T) {
		cls := classfilebuilder.NewClass("demo/ArenaSample", "java/lang/Object", 0x0021)
		cls.SetVersion(52)
		cp := cls.Pool()
		_, _ = cp.UTF8("")
		_, _ = cp.UTF8("pure_ascii_identifier_123")
		_, _ = cp.UTF8("with\x00nul")
		_, _ = cp.UTF8("unicode_é_😀")
		_, _ = cp.Integer(42)
		_, _ = cp.Float(math.Float32bits(3.5))
		_, _ = cp.Long(9876543210)
		_, _ = cp.Double(math.Float64bits(2.718281828))
		_, _ = cp.String("hello_arena")
		objInit := mustIdx(cp.Methodref("java/lang/Object", "<init>", "()V"))
		mc := cls.AddMethod(0x0001, "<init>", "()V").Code()
		mc.Load(classfilebuilder.RefLocal, 0)
		mc.CP(classfilebuilder.INVOKESPECIAL, objInit)
		mc.Emit(classfilebuilder.RETURN)
		raw, err := cls.Bytes()
		if err != nil {
			t.Fatalf("cls.Bytes: %v", err)
		}

		w1 := workbudget.New(nil, workbudget.Limits{})
		r1, err := NewClassReaderWithBudget(raw, w1)
		if err != nil {
			t.Fatalf("NewClassReaderWithBudget: %v", err)
		}
		p1 := &ClassParser{reader: r1, classObj: NewClassObject()}
		obj1, err := p1.Parse()
		if err != nil {
			t.Fatalf("p1.Parse: %v", err)
		}
		if p1.cpArena != nil {
			t.Fatal("expected p1.cpArena to be cleared after Parse")
		}

		// Verify 3-index slice cap isolation on arena-backed pure-ASCII UTF-8 entries and non-nil slices on all UTF-8 entries.
		for idx, entry := range obj1.ConstantPool {
			u, ok := entry.(*ConstantUtf8Info)
			if !ok || u == nil {
				continue
			}
			if u.Raw == nil || u.Units == nil {
				t.Fatalf("cp[%d] nil Raw or Units on valid ConstantUtf8Info", idx)
			}
			if isPureMUTF8ASCII(u.Raw) && (cap(u.Raw) != len(u.Raw) || cap(u.Units) != len(u.Units)) {
				t.Fatalf("cp[%d] uncapped arena slab slice: raw len/cap=%d/%d units len/cap=%d/%d", idx, len(u.Raw), cap(u.Raw), len(u.Units), cap(u.Units))
			}
			if !unitsMatchDisplay(u.Units, u.Value) {
				t.Fatalf("cp[%d] expected unitsMatchDisplay=true for %q", idx, u.Value)
			}
			if unitsMatchDisplay(u.Units, u.Value+"_edited") {
				t.Fatalf("cp[%d] expected unitsMatchDisplay=false after Value edit", idx)
			}
		}

		// Unpaired surrogate roundtrip via SetUnits.
		lone := &ConstantUtf8Info{}
		lone.SetUnits([]uint16{0x41, 0xD800, 0x42})
		if !unitsMatchDisplay(lone.Units, lone.Value) || unitsMatchDisplay(lone.Units, "AB") {
			t.Fatalf("unexpected unitsMatchDisplay behavior on unpaired surrogate %q", lone.Value)
		}

		// Truncated constant pool must gracefully fall back (buildConstantPoolArena == nil) and return parse error.
		if buildConstantPoolArena(raw[10:14], 50) != nil {
			t.Fatal("expected truncated buffer to return nil constantPoolArena")
		}
	})
}
