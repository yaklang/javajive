package javaclassparser

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	coreutils "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR31RecordVarargsCtorRetainAndWalkerAndParserFastPaths(t *testing.T) {
	mustIdx := func(idx uint16, err error) uint16 {
		t.Helper()
		if err != nil {
			t.Fatalf("pool entry: %v", err)
		}
		return idx
	}

	buildRecordClass := func(name string, ctorFlags uint16) []byte {
		cb := classfilebuilder.NewClass(name, "java/lang/Record", 0x0031) // public final super
		cb.SetVersion(65)                                                 // Java 21
		p := cb.Pool()
		labelName := mustIdx(p.UTF8("label"))
		labelDesc := mustIdx(p.UTF8("Ljava/lang/String;"))
		itemsName := mustIdx(p.UTF8("items"))
		itemsDesc := mustIdx(p.UTF8("[Ljava/lang/String;"))
		cb.AddField(0x0012, "label", "Ljava/lang/String;")
		cb.AddField(0x0012, "items", "[Ljava/lang/String;")

		// Record attribute payload: u2 count=2 + two components (name_idx, desc_idx, attr_count=0)
		var recBuf bytes.Buffer
		_ = binary.Write(&recBuf, binary.BigEndian, uint16(2))
		_ = binary.Write(&recBuf, binary.BigEndian, labelName)
		_ = binary.Write(&recBuf, binary.BigEndian, labelDesc)
		_ = binary.Write(&recBuf, binary.BigEndian, uint16(0))
		_ = binary.Write(&recBuf, binary.BigEndian, itemsName)
		_ = binary.Write(&recBuf, binary.BigEndian, itemsDesc)
		_ = binary.Write(&recBuf, binary.BigEndian, uint16(0))
		cb.AddClassAttribute("Record", recBuf.Bytes())

		recInit := mustIdx(p.Methodref("java/lang/Record", "<init>", "()V"))
		fLabel := mustIdx(p.Fieldref(name, "label", "Ljava/lang/String;"))
		fItems := mustIdx(p.Fieldref(name, "items", "[Ljava/lang/String;"))
		c := cb.AddMethod(ctorFlags, "<init>", "(Ljava/lang/String;[Ljava/lang/String;)V").Code()
		c.Load(classfilebuilder.RefLocal, 0)
		c.CP(classfilebuilder.INVOKESPECIAL, recInit)
		c.Load(classfilebuilder.RefLocal, 0)
		c.Load(classfilebuilder.RefLocal, 1)
		c.CP(classfilebuilder.PUTFIELD, fLabel)
		c.Load(classfilebuilder.RefLocal, 0)
		c.Load(classfilebuilder.RefLocal, 2)
		c.CP(classfilebuilder.PUTFIELD, fItems)
		c.Emit(classfilebuilder.RETURN)

		raw, err := cb.Bytes()
		if err != nil {
			t.Fatalf("record bytes: %v", err)
		}
		return raw
	}

	t.Run("varargs_record_emits_ellipsis_on_last_component", func(t *testing.T) {
		varargsRaw := buildRecordClass("p/VarRec", 0x0081) // ACC_PUBLIC | ACC_VARARGS
		res, err := DecompileWithOptions(varargsRaw, DecompileOptions{Mode: Precision, TargetSourceVersion: 21})
		if err != nil {
			t.Fatalf("decompile varargs record: %v", err)
		}
		if !strings.Contains(res.Source, "record VarRec(String label, String... items)") {
			t.Fatalf("expected varargs record header with String... items, got:\n%s", res.Source)
		}

		plainRaw := buildRecordClass("p/PlainRec", 0x0001) // ACC_PUBLIC only
		res2, err := DecompileWithOptions(plainRaw, DecompileOptions{Mode: Precision, TargetSourceVersion: 21})
		if err != nil {
			t.Fatalf("decompile plain record: %v", err)
		}
		if !strings.Contains(res2.Source, "record PlainRec(String label, String[] items)") {
			t.Fatalf("expected array record header with String[] items, got:\n%s", res2.Source)
		}
	})

	t.Run("pre_delegation_generic_checked_call_retained_only_when_RetainUnprovedSource", func(t *testing.T) {
		base := classfilebuilder.NewClass("p/SuperArgBase", "java/lang/Object", 0x0021)
		base.SetVersion(61)
		bp := base.Pool()
		objInit := mustIdx(bp.Methodref("java/lang/Object", "<init>", "()V"))
		bc := base.AddMethod(0x0001, "<init>", "(Ljava/lang/Object;)V").Code()
		bc.Load(classfilebuilder.RefLocal, 0)
		bc.CP(classfilebuilder.INVOKESPECIAL, objInit)
		bc.Emit(classfilebuilder.RETURN)
		baseRaw, err := base.Bytes()
		if err != nil {
			t.Fatalf("base bytes: %v", err)
		}

		helper := classfilebuilder.NewClass("p/ArgHelper", "java/lang/Object", 0x0021)
		helper.SetVersion(61)
		hm := helper.AddMethod(0x0009, "pick", "(Ljava/lang/Object;)Ljava/lang/Object;")
		helper.SetMethodExceptions(hm, []string{"Ljava/lang/Throwable;"})
		helper.SetMethodSignature(hm, "<X:Ljava/lang/Throwable;>(Ljava/lang/Object;)Ljava/lang/Object;^TX;")
		hc := hm.Code()
		hc.Load(classfilebuilder.RefLocal, 0)
		hc.Emit(classfilebuilder.ARETURN)
		helperRaw, err := helper.Bytes()
		if err != nil {
			t.Fatalf("helper bytes: %v", err)
		}

		sub := classfilebuilder.NewClass("p/SuperArgSub", "p/SuperArgBase", 0x0021)
		sub.SetVersion(61)
		sp := sub.Pool()
		pickRef := mustIdx(sp.Methodref("p/ArgHelper", "pick", "(Ljava/lang/Object;)Ljava/lang/Object;"))
		superInit := mustIdx(sp.Methodref("p/SuperArgBase", "<init>", "(Ljava/lang/Object;)V"))
		sc := sub.AddMethod(0x0001, "<init>", "(Ljava/lang/Object;)V").Code()
		sc.Load(classfilebuilder.RefLocal, 0)
		sc.Load(classfilebuilder.RefLocal, 1)
		sc.CP(classfilebuilder.INVOKESTATIC, pickRef)
		sc.CP(classfilebuilder.INVOKESPECIAL, superInit)
		sc.Emit(classfilebuilder.RETURN)
		subRaw, err := sub.Bytes()
		if err != nil {
			t.Fatalf("sub bytes: %v", err)
		}

		resolve := func(n string) ([]byte, bool) {
			switch n {
			case "p/SuperArgBase":
				return bytes.Clone(baseRaw), true
			case "p/ArgHelper":
				return bytes.Clone(helperRaw), true
			case "p/SuperArgSub":
				return bytes.Clone(subRaw), true
			default:
				return nil, false
			}
		}

		strictRes, err := DecompileWithOptions(bytes.Clone(subRaw), DecompileOptions{Mode: Precision, TargetSourceVersion: 17, Resolve: resolve})
		if err != nil {
			t.Fatalf("strict decompile err: %v", err)
		}
		if !strings.Contains(strictRes.Source, DecompileStubMarker) {
			t.Fatalf("strict Precision must stay fail-closed on unproved generic pre-delegation throws, got:\n%s", strictRes.Source)
		}

		retRes, err := DecompileWithOptions(bytes.Clone(subRaw), DecompileOptions{Mode: Precision, RetainUnprovedSource: true, TargetSourceVersion: 17, Resolve: resolve})
		if err != nil {
			t.Fatalf("retained decompile err: %v", err)
		}
		if strings.Contains(retRes.Source, DecompileStubMarker) {
			t.Fatalf("RetainUnprovedSource should retain super(ArgHelper.pick(...)) without stub, got:\n%s", retRes.Source)
		}
		if !strings.Contains(retRes.Source, "super(") || !strings.Contains(retRes.Source, "ArgHelper.pick(") {
			t.Fatalf("expected super(ArgHelper.pick(...)), got:\n%s", retRes.Source)
		}
	})

	t.Run("boolean_field_xor_1_in_int_method_preserves_boolean_field_type", func(t *testing.T) {
		cb := classfilebuilder.NewClass("p/BoolXorRet", "java/lang/Object", 0x0021)
		cb.SetVersion(52)
		cb.AddField(0x0001, "eof", "Z")
		p := cb.Pool()
		eofRef := mustIdx(p.Fieldref("p/BoolXorRet", "eof", "Z"))
		c := cb.AddMethod(0x0001, "available", "()I").Code()
		c.Load(classfilebuilder.RefLocal, 0)
		c.CP(classfilebuilder.GETFIELD, eofRef)
		c.Store(classfilebuilder.IntLocal, 1)
		c.Load(classfilebuilder.IntLocal, 1)
		c.Emit(classfilebuilder.ICONST_1)
		c.Emit(classfilebuilder.IXOR)
		c.Store(classfilebuilder.IntLocal, 1)
		c.Load(classfilebuilder.IntLocal, 1)
		c.Emit(classfilebuilder.IRETURN)
		raw, err := cb.Bytes()
		if err != nil {
			t.Fatalf("boolxor bytes: %v", err)
		}

		res, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision, RetainUnprovedSource: true, TargetSourceVersion: 21})
		if err != nil {
			t.Fatalf("decompile boolxor: %v", err)
		}
		if strings.Contains(res.Source, "this.eof) ^ (1)") {
			t.Fatalf("boolean field must not be emitted directly as LHS of `^ 1`, got:\n%s", res.Source)
		}
		if !strings.Contains(res.Source, "? (1) : (0)") && !strings.Contains(res.Source, "? 1 : 0") {
			t.Fatalf("expected int coercion ternary for boolean xor return, got:\n%s", res.Source)
		}
	})

	t.Run("walkCtorStatements_covers_labeled_block_and_switch_barriers", func(t *testing.T) {
		id := &coreutils.VariableId{Name: "v3"}
		intType := types.NewJavaPrimer(types.JavaInteger)
		ref := values.NewJavaRef(id, nil, intType)
		labeled := &statements.LabeledBlockStatement{
			Label: "L1",
			Body:  []statements.Statement{statements.NewAssignStatement(ref, values.NewJavaLiteral(7, intType), true)},
		}
		vars := map[*coreutils.VariableId]bool{}
		ok := true
		collectStmtVars([]statements.Statement{labeled}, nil, vars, nil, nil, &ok, 0)
		if !ok || !vars[id] {
			t.Fatalf("collectStmtVars failed to descend into LabeledBlockStatement (ok=%v, has=%v)", ok, vars[id])
		}

		sw := &statements.SwitchStatement{
			Value: ref,
			Cases: []*statements.CaseItem{
				{Body: []statements.Statement{&statements.SynchronizedStatement{Argument: ref}}},
			},
		}
		if !prefixStmtHasBarrier([]statements.Statement{sw}, 0) {
			t.Fatalf("prefixStmtHasBarrier failed to detect SynchronizedStatement barrier inside SwitchStatement case")
		}
	})

	t.Run("parser_subreader_and_utf8_zero_copy_roundtrip", func(t *testing.T) {
		cb := classfilebuilder.NewClass("p/ParserFast", "java/lang/Object", 0x0021)
		cb.SetVersion(52)
		p := cb.Pool()
		objInit := mustIdx(p.Methodref("java/lang/Object", "<init>", "()V"))
		mc := cb.AddMethod(0x0001, "<init>", "()V").Code()
		mc.Load(classfilebuilder.RefLocal, 0)
		mc.CP(classfilebuilder.INVOKESPECIAL, objInit)
		mc.Emit(classfilebuilder.RETURN)
		raw, err := cb.Bytes()
		if err != nil {
			t.Fatalf("bytes: %v", err)
		}
		obj, err := NewClassParser(raw).Parse()
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		for i, cp := range obj.ConstantPool {
			u, ok := cp.(*ConstantUtf8Info)
			if !ok || u == nil {
				continue
			}
			idx := uint16(i + 1)
			s1, err := obj.getUtf8(idx)
			if err != nil {
				t.Fatalf("getUtf8(%d): %v", idx, err)
			}
			s2, err := obj.getUtf8String(idx)
			if err != nil {
				t.Fatalf("getUtf8String(%d): %v", idx, err)
			}
			if s1 != s2.Value {
				t.Fatalf("utf8 mismatch at %d: %q vs %q", idx, s1, s2.Value)
			}
		}
	})
}
