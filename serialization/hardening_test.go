package yserx

import (
	"bytes"
	"strings"
	"testing"
)

func TestSerializationAdversarialHardening(t *testing.T) {
	ser := func(body ...byte) []byte {
		return append([]byte{0xac, 0xed, 0x00, 0x05}, body...)
	}

	// Build 2000-level deep TC_OBJECT chain to exercise recursion depth guard.
	var deepBuf bytes.Buffer
	deepBuf.Write([]byte{0xac, 0xed, 0x00, 0x05})
	deepBuf.Write([]byte{
		0x73, 0x72, 0x00, 0x01, 'N',
		0, 0, 0, 0, 0, 0, 0, 1,
		0x02, 0x00, 0x01,
		'L', 0x00, 0x01, 'n',
		0x74, 0x00, 0x03, 'L', 'N', ';',
		0x78, 0x70,
	})
	for i := 0; i < 600; i++ {
		deepBuf.Write([]byte{0x73, 0x71, 0x00, 0x7e, 0x00, 0x00})
	}
	deepBuf.WriteByte(0x70)

	cases := []struct {
		name    string
		payload []byte
		wantSub string
	}{
		{"proxy_huge_ifcount", ser(0x7d, 0x7f, 0xff, 0xff, 0xff), "invalid interface count"},
		{"longstring_huge_len", ser(0x7c, 0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff), "exceeds safety limit"},
		{"longstring_truncated_stream", ser(0x7c, 0x00, 0x00, 0x00, 0x00, 0x00, 0x02, 0x00, 0x00, 'a', 'b'), "EOF"},
		{"blockdatalong_huge_len", ser(0x7a, 0x7f, 0xff, 0xff, 0xff), "exceeds safety limit"},
		{"blockdatalong_neg_len", ser(0x7a, 0xff, 0xff, 0xff, 0xff), "negative length"},
		{"array_non_classdesc_ref", ser(0x74, 0x00, 0x01, 'a', 0x75, 0x71, 0x00, 0x7e, 0x00, 0x00, 0, 0, 0, 1), "cannot support"},
		{"array_short_classname", ser(0x75, 0x72, 0x00, 0x01, '[', 0, 0, 0, 0, 0, 0, 0, 1, 0x02, 0, 0, 0x78, 0x70, 0, 0, 0, 1), "className"},
		{"array_huge_size", ser(0x75, 0x72, 0x00, 0x02, '[', 'B', 0, 0, 0, 0, 0, 0, 0, 1, 0x02, 0, 0, 0x78, 0x70, 0x7f, 0xff, 0xff, 0xff), "invalid size"},
		{"array_neg_size", ser(0x75, 0x72, 0x00, 0x02, '[', 'B', 0, 0, 0, 0, 0, 0, 0, 1, 0x02, 0, 0, 0x78, 0x70, 0xff, 0xff, 0xff, 0xff), "invalid size"},
		{"object_cyclic_superclass", ser(0x73, 0x72, 0x00, 0x01, 'A', 0, 0, 0, 0, 0, 0, 0, 1, 0x02, 0, 0, 0x78, 0x71, 0x00, 0x7e, 0x00, 0x00), "cyclic superClass"},
		{"array_cyclic_ref", ser(0x75, 0x71, 0x00, 0x7e, 0x00, 0x00, 0, 0, 0, 1), "cyclic TC_REFERENCE"},
		{"object_deep_nesting", deepBuf.Bytes(), "nesting depth"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseJavaSerialized(tc.payload)
			if err == nil {
				t.Fatalf("%s: expected error, got nil", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("%s: err = %q, want substring %q", tc.name, err.Error(), tc.wantSub)
			}
		})
	}

	// Nil-safety across Marshal and initTCType.
	out := MarshalJavaObjects(
		nil,
		&JavaObject{},
		&JavaArray{},
		&JavaClass{},
		&JavaClassDesc{},
		&JavaClassDetails{},
		&JavaClassData{Fields: []JavaSerializable{nil}, BlockData: []JavaSerializable{nil}},
		&JavaClassFields{Fields: []*JavaClassField{nil, {FieldType: JT_OBJECT}}},
		&JavaEnumDesc{},
		&JavaFieldValue{FieldType: JT_OBJECT},
	)
	if len(out) < 4 {
		t.Fatalf("unexpected short marshaled output: %d", len(out))
	}
	initTCType((*JavaObject)(nil))
	initTCType((*JavaClassFields)(nil))
	initTCType((*JavaClassDetails)(nil))

	// Malformed JSON inputs must return errors or safe objects without panicking.
	badJSONs := [][]byte{
		[]byte(`[{"type_verbose":"TC_OBJECT"}]`),
		[]byte(`[{"type_verbose":"TC_ARRAY","size":-1}]`),
		[]byte(`[{"type_verbose":"TC_CLASSDESC","fields":null}]`),
		[]byte(`[{"type_verbose":"X_CLASSDATA","fields":null,"block_data":null}]`),
		[]byte(`[{"type_verbose":"X_FIELDVALUE","field_type":76}]`),
		[]byte(`[{"type_verbose":"TC_CLASS"}]`),
		[]byte(`[{"type_verbose":"TC_ENUM"}]`),
		[]byte(`[{"type_verbose":"TC_ENDBLOCKDATA","is_empty":true}]`),
	}
	for _, raw := range badJSONs {
		objs, err := FromJson(raw)
		if err == nil {
			_ = MarshalJavaObjects(objs...)
		}
	}
}

func TestSerializationBuildersAndJRMPMarshaler(t *testing.T) {
	fields := NewJavaClassFields(
		NewJavaClassField("b", JT_BYTE, nil),
		NewJavaClassField("z", JT_BOOL, nil),
		NewJavaClassField("s", JT_SHORT, nil),
		NewJavaClassField("c", JT_CHAR, nil),
		NewJavaClassField("i", JT_INT, nil),
		NewJavaClassField("j", JT_LONG, nil),
		NewJavaClassField("f", JT_FLOAT, nil),
		NewJavaClassField("d", JT_DOUBLE, nil),
		NewJavaClassField("arr", JT_ARRAY, NewJavaString("[B")),
		NewJavaClassField("obj", JT_OBJECT, NewJavaString("Ljava/lang/String;")),
	)
	desc := NewJavaClassDesc("demo.Sample", []byte{0, 0, 0, 0, 0, 0, 0, 7}, 0x02, fields, nil, nil)
	data := NewJavaClassData([]JavaSerializable{
		NewJavaFieldByteValue(0x41),
		NewJavaFieldBoolValue(true),
		NewJavaFieldShortValue(12),
		NewJavaFieldCharValue('Z'),
		NewJavaFieldIntValue(42),
		NewJavaFieldLongValue(9999999999),
		NewJavaFieldFloatValue(1.5),
		NewJavaFieldDoubleValue(3.25),
		NewJavaFieldBytes("hello"),
		NewJavaFieldObjectValue(NewJavaString("world")),
	}, nil)
	obj := NewJavaObject(desc, data)

	raw := obj.Bytes()
	if _, err := obj.Json(); err != nil {
		t.Fatalf("obj.Json: %v", err)
	}
	parsedObj, err := ParseFromBytes(raw)
	if err != nil {
		t.Fatalf("ParseFromBytes: %v", err)
	}
	if !bytes.Equal(MarshalJavaObjects(parsedObj), raw) {
		t.Fatalf("ParseFromBytes -> MarshalJavaObjects mismatch")
	}
	if _, err := ParseJavaObject(bytes.NewReader(raw)); err != nil {
		t.Fatalf("ParseJavaObject: %v", err)
	}
	dump := JavaSerializedDumper(raw)
	if !strings.Contains(dump, "demo.Sample") {
		t.Fatalf("JavaSerializedDumper missing class name:\n%s", dump)
	}

	// Enum & Class & JRMPMarshaler coverage.
	enumObj := NewJavaEnum(NewJavaClassDesc("demo.Color", []byte{0, 0, 0, 0, 0, 0, 0, 0}, 0x12, NewJavaClassFields(), nil, nil), NewJavaString("RED"))
	clsObj := NewJavaClass(NewJavaClassDesc("demo.Sample", []byte{0, 0, 0, 0, 0, 0, 0, 7}, 0x02, NewJavaClassFields(), nil, nil))
	jrmpCtx := &MarshalContext{
		JavaMarshaler:    &JRMPMarshaler{CodeBase: "http://example.invalid/", CommonMarshaler: &CommonMarshaler{}},
		StringCharLength: 1,
	}
	jrmpBytes := MarshalJavaObjectsWithConfig(jrmpCtx, obj, enumObj, clsObj)
	if len(jrmpBytes) <= len(raw) {
		t.Fatalf("expected JRMPMarshaler codebase annotation to grow output")
	}
}

func FuzzParseSerializedNeverPanics(f *testing.F) {
	f.Add([]byte{0xac, 0xed, 0x00, 0x05, 0x74, 0x00, 0x05, 'h', 'e', 'l', 'l', 'o'})
	f.Add([]byte{0xac, 0xed, 0x00, 0x05, 0x7c, 0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
	f.Add([]byte{0xac, 0xed, 0x00, 0x05, 0x7a, 0x00, 0x00, 0x00, 0x04, 1, 2, 3, 4})
	f.Add([]byte{0xac, 0xed, 0x00, 0x05, 0x7d, 0x00, 0x00, 0x00, 0x01})
	f.Add([]byte(`[{"type_verbose":"TC_OBJECT"}]`))
	f.Fuzz(func(t *testing.T, data []byte) {
		objs, err := ParseJavaSerialized(data)
		if err == nil && len(objs) > 0 {
			_ = MarshalJavaObjects(objs...)
			if j, jerr := ToJson(objs); jerr == nil {
				_, _ = FromJson(j)
			}
		}
		_, _ = FromJson(data)
	})
}
