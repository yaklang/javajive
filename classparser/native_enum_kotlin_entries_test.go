package javaclassparser

import (
	"regexp"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestPrecisionProjectsEnumEntriesBackingOperand(t *testing.T) {
	sources := map[string]string{
		"EntryChoice.java": `public enum EntryChoice {
 LEFT, RIGHT;
 static final kotlin.enums.EnumEntries ENTRIES = kotlin.enums.EnumEntriesKt.enumEntries((Enum[]) (Object) values());
 static final int OTHER = Foreign.$VALUES;
 static String literal() { return "$VALUES"; }
}`,
		"Foreign.java": `class Foreign { static int $VALUES = 37; }`,
		"EntryDriver.java": `class EntryDriver {
 public static void main(String[] args) {
  System.out.println(EntryChoice.ENTRIES.order + ":" + EntryChoice.OTHER + ":" + EntryChoice.literal());
 }
}`,
		"EnumEntriesKt.java": `package kotlin.enums;
public class EnumEntriesKt {
 public static EnumEntries enumEntries(Enum[] values) { return new EnumEntries(values[0].name() + "," + values[1].name()); }
}`,
		"EnumEntries.java": `package kotlin.enums;
public class EnumEntries {
 public final String order;
 EnumEntries(String order) { this.order = order; }
}`,
	}
	files := nativeCompileSourceReleaseClasses(t, sources, "none", "8")
	obj, err := Parse(files["EntryChoice.class"])
	if err != nil {
		t.Fatal(err)
	}
	var read, invoke *core.OpCode
	var initializer *CodeAttribute
	for _, method := range obj.Methods {
		name, _ := sourceBridgeUTF8(obj, method.NameIndex)
		if name != "values" && name != "<clinit>" {
			continue
		}
		code := constructorLoweringCode(method)
		decoder := core.NewDecompiler(code.Code, nil)
		if err := decoder.ParseOpcode(); err != nil {
			t.Fatal(err)
		}
		for _, op := range decoder.Opcodes() {
			if name == "values" && nativeEnumMemberOperand(obj, op, core.OP_GETSTATIC, "EntryChoice", "$VALUES", "[LEntryChoice;") {
				read = op
			}
			if name == "<clinit>" && nativeEnumMemberOperand(obj, op, core.OP_INVOKESTATIC, "EntryChoice", "values", "()[LEntryChoice;") {
				initializer, invoke = code, op
			}
		}
	}
	if read == nil || invoke == nil {
		t.Fatal("fixture must have a backing read and a factory invocation")
	}
	pc := int(invoke.CurrentOffset)
	if pc+3 >= len(initializer.Code) || initializer.Code[pc+3] != core.OP_CHECKCAST {
		t.Fatal("fixture lacks the original erased checkcast")
	}
	initializer.Code[pc] = core.OP_GETSTATIC
	copy(initializer.Code[pc+1:pc+3], read.Data)
	resolve := func(name string) ([]byte, bool) { raw, ok := files[name+".class"]; return raw, ok }
	result, err := DecompileWithOptions(obj.Bytes(), DecompileOptions{Mode: Precision, Resolve: resolve})
	if err != nil || len(result.StubMethods) != 0 || len(result.RulesApplied) != 0 {
		t.Fatalf("entries initialization did not reconstruct: %v, %+v", err, result)
	}
	if !regexp.MustCompile(`enumEntries\([^;]*values\(\)`).MatchString(result.Source) ||
		!strings.Contains(result.Source, "Foreign.$VALUES") || !strings.Contains(result.Source, `"$VALUES"`) {
		t.Fatalf("entries projection changed unrelated occurrences or lost its factory operand:\n%s", result.Source)
	}
	sources["EntryChoice.java"] = result.Source
	got, _ := t04CompileRun(t, "8", "EntryDriver", sources)
	if strings.ReplaceAll(got, "\r\n", "\n") != "LEFT,RIGHT:37:$VALUES\n" {
		t.Fatalf("entries order or sibling references changed: %q", got)
	}
}

// enumEntriesProtocolFixture builds the erased enum entries initializer.
func enumEntriesProtocolFixture(t *testing.T, callOwner, callDescriptor, castName string) (*ClassObject, []*core.OpCode) {
	t.Helper()
	class := classfilebuilder.NewClass("probe/KEnum", "java/lang/Enum", 0x4031)
	pool := class.Pool()
	valuesRef, err := pool.Fieldref("probe/KEnum", "$VALUES", "[Lprobe/KEnum;")
	if err != nil {
		t.Fatal(err)
	}
	entriesRef, err := pool.Fieldref("probe/KEnum", "$ENTRIES", "Lkotlin/enums/EnumEntries;")
	if err != nil {
		t.Fatal(err)
	}
	castRef, err := pool.Class(castName)
	if err != nil {
		t.Fatal(err)
	}
	callRef, err := pool.Methodref(callOwner, "enumEntries", callDescriptor)
	if err != nil {
		t.Fatal(err)
	}
	class.AddField(0x101a, "$VALUES", "[Lprobe/KEnum;")
	class.AddField(0x101a, "$ENTRIES", "Lkotlin/enums/EnumEntries;")
	initializer := class.AddMethod(0x0008, "<clinit>", "()V")
	initializer.Code().
		CP(classfilebuilder.GETSTATIC, valuesRef).
		CP(classfilebuilder.CHECKCAST, castRef).
		CP(classfilebuilder.INVOKESTATIC, callRef).
		CP(classfilebuilder.PUTSTATIC, entriesRef).
		Emit(classfilebuilder.RETURN)
	raw, err := class.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	obj, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range obj.Methods {
		name, ok := sourceBridgeUTF8(obj, method.NameIndex)
		if !ok || name != "<clinit>" {
			continue
		}
		for _, attribute := range method.Attributes {
			code, ok := attribute.(*CodeAttribute)
			if !ok {
				continue
			}
			decoder := core.NewDecompiler(code.Code, nil)
			if err := decoder.ParseOpcode(); err != nil {
				t.Fatal(err)
			}
			return obj, constructorMotionOps(decoder)
		}
	}
	t.Fatal("fixture <clinit> has no Code attribute")
	return nil, nil
}

func TestNativeEnumEntriesProtocolRecognition(t *testing.T) {
	const descriptor = "([Ljava/lang/Enum;)Lkotlin/enums/EnumEntries;"

	t.Run("accepts exact enum entries shape", func(t *testing.T) {
		obj, ops := enumEntriesProtocolFixture(t, "kotlin/enums/EnumEntriesKt", descriptor, "[Ljava/lang/Enum;")
		recognized := false
		for i, op := range ops {
			if op.Instr == nil || op.Instr.OpCode != core.OP_GETSTATIC {
				continue
			}
			shape := nativeEnumEntriesRead(obj, ops, i)
			if shape == nil {
				t.Fatalf("exact enum entries shape rejected at op %d", i)
			}
			if shape.field != "$ENTRIES" {
				t.Fatalf("entries field = %q, want $ENTRIES", shape.field)
			}
			recognized = true
		}
		if !recognized {
			t.Fatal("fixture has no getstatic")
		}
	})

	t.Run("rejects foreign helper", func(t *testing.T) {
		obj, ops := enumEntriesProtocolFixture(t, "kotlin/enums/OtherKt", descriptor, "[Ljava/lang/Enum;")
		assertEnumEntriesProtocolRejected(t, obj, ops)
	})

	t.Run("rejects erased checkcast", func(t *testing.T) {
		obj, ops := enumEntriesProtocolFixture(t, "kotlin/enums/EnumEntriesKt", descriptor, "[Ljava/lang/Object;")
		assertEnumEntriesProtocolRejected(t, obj, ops)
	})

	t.Run("rejects different descriptor", func(t *testing.T) {
		obj, ops := enumEntriesProtocolFixture(t,
			"kotlin/enums/EnumEntriesKt", "([Ljava/lang/Enum;)Ljava/util/List;", "[Ljava/lang/Enum;")
		assertEnumEntriesProtocolRejected(t, obj, ops)
	})
}

func assertEnumEntriesProtocolRejected(t *testing.T, obj *ClassObject, ops []*core.OpCode) {
	t.Helper()
	for i, op := range ops {
		if op.Instr == nil || op.Instr.OpCode != core.OP_GETSTATIC {
			continue
		}
		if shape := nativeEnumEntriesRead(obj, ops, i); shape != nil {
			t.Fatalf("foreign enum entries shape accepted at op %d as %q", i, shape.field)
		}
	}
}
