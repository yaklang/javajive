package yserx

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"testing"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	raw, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("hex.DecodeString(%q): %v", s, err)
	}
	return raw
}

// assertStringStreamRoundTrip verifies that the serialized stream parses into a
// JavaString with the expected value and that both the binary and JSON
// round-trips reproduce the original stream byte-for-byte.
func assertStringStreamRoundTrip(t *testing.T, stream []byte, wantValue string, wantLong bool) *JavaString {
	t.Helper()

	objs, err := ParseJavaSerialized(stream)
	if err != nil {
		t.Fatalf("ParseJavaSerialized: %v", err)
	}
	if len(objs) != 1 {
		t.Fatalf("expected 1 object, got %d", len(objs))
	}
	js, ok := objs[0].(*JavaString)
	if !ok {
		t.Fatalf("expected *JavaString, got %T", objs[0])
	}
	if js.IsLong != wantLong {
		t.Fatalf("IsLong = %v, want %v", js.IsLong, wantLong)
	}
	if js.Value != wantValue {
		t.Fatalf("Value = %q (len %d), want %q (len %d)", js.Value, len(js.Value), wantValue, len(wantValue))
	}
	if reEncoded := MarshalJavaObjects(objs...); !bytes.Equal(stream, reEncoded) {
		t.Fatalf("binary roundtrip mismatch: got %d bytes, want %d bytes", len(reEncoded), len(stream))
	}

	jsonBytes, err := ToJson(objs)
	if err != nil {
		t.Fatalf("ToJson: %v", err)
	}
	rebuilt, err := FromJson(jsonBytes)
	if err != nil {
		t.Fatalf("FromJson: %v", err)
	}
	if reEncoded := MarshalJavaObjects(rebuilt...); !bytes.Equal(stream, reEncoded) {
		t.Fatalf("JSON roundtrip mismatch: got %d bytes, want %d bytes", len(reEncoded), len(stream))
	}
	return js
}

// TestJavaStringMarshalUsesModifiedUTF8 is the migration gate test: default
// mode must emit JVM Modified UTF-8 for NUL, BMP, supplementary characters and
// mixed content, and must round-trip through parse and JSON.
func TestJavaStringMarshalUsesModifiedUTF8(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		wantHex string
	}{
		{"NUL", "\x00", "740002c080"},
		{"SupplementaryEmoji", "\U0001F600", "740006eda0bdedb880"},
		{"BMPChinese", "中文", "740006e4b8ade69687"},
		{"MixedNULAndEmoji", "\x00\U0001F600", "740008c080eda0bdedb880"},
		{"Empty", "", "740000"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			js := NewJavaString(tc.in)
			got := js.Marshal(nil)
			if want := mustHex(t, tc.wantHex); !bytes.Equal(got, want) {
				t.Fatalf("Marshal = %s, want %s", hex.EncodeToString(got), tc.wantHex)
			}

			stream := MarshalJavaObjects(js)
			if !bytes.Equal(stream[len(MAGIC_BANNER)+2:], got) {
				t.Fatalf("stream payload mismatch: %s", hex.EncodeToString(stream))
			}
			assertStringStreamRoundTrip(t, stream, tc.in, false)
		})
	}
}

// TestJavaStringMarshalAcceptsPreEncodedWireBytes verifies that already
// encoded MUTF-8 wire bytes are not double-encoded, and that lone surrogates
// survive a parse/re-marshal cycle.
func TestJavaStringMarshalAcceptsPreEncodedWireBytes(t *testing.T) {
	cases := []struct {
		name    string
		raw     []byte
		wantHex string
	}{
		{"NUL", []byte{0xc0, 0x80}, "740002c080"},
		{"Supplementary", []byte{0xed, 0xa0, 0xbd, 0xed, 0xb8, 0x80}, "740006eda0bdedb880"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := (&JavaString{Raw: tc.raw}).Marshal(nil)
			if want := mustHex(t, tc.wantHex); !bytes.Equal(got, want) {
				t.Fatalf("Marshal = %s, want %s", hex.EncodeToString(got), tc.wantHex)
			}
		})
	}

	// A JVM stream carrying a lone surrogate must round-trip byte-for-byte.
	loneSurrogate := append(append([]byte{}, MAGIC_BANNER...), 0x00, 0x05, TC_STRING, 0x00, 0x03, 0xed, 0xa0, 0x80)
	objs, err := ParseJavaSerialized(loneSurrogate)
	if err != nil {
		t.Fatalf("ParseJavaSerialized lone surrogate: %v", err)
	}
	js, ok := objs[0].(*JavaString)
	if !ok {
		t.Fatalf("expected *JavaString, got %T", objs[0])
	}
	if js.Value != "\uFFFD" {
		t.Fatalf("lone surrogate Value = %q, want replacement char", js.Value)
	}
	if !bytes.Equal(js.Raw, []byte{0xed, 0xa0, 0x80}) {
		t.Fatalf("lone surrogate Raw = %s, want eda080", hex.EncodeToString(js.Raw))
	}
	if reEncoded := MarshalJavaObjects(objs...); !bytes.Equal(loneSurrogate, reEncoded) {
		t.Fatalf("lone surrogate roundtrip mismatch: got %s, want %s",
			hex.EncodeToString(reEncoded), hex.EncodeToString(loneSurrogate))
	}

	// Value-only structs (empty Raw) must be encoded as MUTF-8.
	valueOnly := (&JavaString{Value: "\x00\U0001F600"}).Marshal(nil)
	if want := mustHex(t, "740008c080eda0bdedb880"); !bytes.Equal(valueOnly, want) {
		t.Fatalf("value-only Marshal = %s, want %s", hex.EncodeToString(valueOnly), hex.EncodeToString(want))
	}
}

func TestJavaStringMarshalNilHandlingAndDefaultContext(t *testing.T) {
	var nilString *JavaString
	if got := nilString.Marshal(nil); got != nil {
		t.Fatalf("nil receiver Marshal = %v, want nil", got)
	}

	js := NewJavaString("\x00")
	want := mustHex(t, "740002c080")
	if got := js.Marshal(nil); !bytes.Equal(got, want) {
		t.Fatalf("nil context Marshal = %s, want %s", hex.EncodeToString(got), hex.EncodeToString(want))
	}
	if got := js.Marshal(&MarshalContext{}); !bytes.Equal(got, want) {
		t.Fatalf("zero-value context Marshal = %s, want %s", hex.EncodeToString(got), hex.EncodeToString(want))
	}
	if got := js.Marshal(&MarshalContext{StringCharLength: 1}); !bytes.Equal(got, want) {
		t.Fatalf("StringCharLength=1 Marshal = %s, want %s", hex.EncodeToString(got), hex.EncodeToString(want))
	}
}

func TestJavaStringExplicitLongString(t *testing.T) {
	const in = "\x00\U0001F600"
	js := NewJavaLongString(in)
	wire := js.Marshal(nil)

	want := append([]byte{TC_LONGSTRING}, Uint64To8Bytes(8)...)
	want = append(want, 0xc0, 0x80, 0xed, 0xa0, 0xbd, 0xed, 0xb8, 0x80)
	if !bytes.Equal(wire, want) {
		t.Fatalf("long string Marshal = %s, want %s", hex.EncodeToString(wire), hex.EncodeToString(want))
	}
	if got := binary.BigEndian.Uint64(wire[1:9]); got != 8 {
		t.Fatalf("encoded length = %d, want 8", got)
	}

	stream := MarshalJavaObjects(js)
	assertStringStreamRoundTrip(t, stream, in, true)

	// Empty long strings still emit TC_LONGSTRING with a zero length.
	emptyWire := NewJavaLongString("").Marshal(nil)
	emptyWant := append([]byte{TC_LONGSTRING}, make([]byte, 8)...)
	if !bytes.Equal(emptyWire, emptyWant) {
		t.Fatalf("empty long string Marshal = %s, want %s",
			hex.EncodeToString(emptyWire), hex.EncodeToString(emptyWant))
	}
	assertStringStreamRoundTrip(t, MarshalJavaObjects(NewJavaLongString("")), "", true)

	// Synthetic header-only structs fall back to the recorded Size.
	synthetic := (&JavaString{IsLong: true, Size: 5}).Marshal(nil)
	syntheticWant := append([]byte{TC_LONGSTRING}, Uint64To8Bytes(5)...)
	if !bytes.Equal(synthetic, syntheticWant) {
		t.Fatalf("synthetic long string Marshal = %s, want %s",
			hex.EncodeToString(synthetic), hex.EncodeToString(syntheticWant))
	}
}

func TestJavaStringEncodedLengthBoundary(t *testing.T) {
	t.Run("EncodedLength65535StaysTCString", func(t *testing.T) {
		in := strings.Repeat("a", 65535)
		wire := NewJavaString(in).Marshal(nil)
		if wire[0] != TC_STRING {
			t.Fatalf("tag = %#x, want TC_STRING", wire[0])
		}
		if got := int(wire[1])<<8 | int(wire[2]); got != 65535 {
			t.Fatalf("encoded length = %d, want 65535", got)
		}
		if len(wire) != 3+65535 {
			t.Fatalf("wire length = %d, want %d", len(wire), 3+65535)
		}
		assertStringStreamRoundTrip(t, MarshalJavaObjects(NewJavaString(in)), in, false)
	})

	t.Run("NULExpansionUpgradesToTCLongString", func(t *testing.T) {
		in := strings.Repeat("a", 65534) + "\x00"
		if len(in) != 65535 {
			t.Fatalf("raw UTF-8 length = %d, want 65535", len(in))
		}
		wire := NewJavaString(in).Marshal(nil)
		if wire[0] != TC_LONGSTRING {
			t.Fatalf("tag = %#x, want TC_LONGSTRING", wire[0])
		}
		if got := binary.BigEndian.Uint64(wire[1:9]); got != 65536 {
			t.Fatalf("encoded length = %d, want 65536", got)
		}
		assertStringStreamRoundTrip(t, MarshalJavaObjects(NewJavaString(in)), in, true)
	})

	t.Run("AstralExpansionUpgradesToTCLongString", func(t *testing.T) {
		in := strings.Repeat("\U0001F600", 10923)
		if len(in) != 43692 {
			t.Fatalf("raw UTF-8 length = %d, want 43692", len(in))
		}
		wire := NewJavaString(in).Marshal(nil)
		if wire[0] != TC_LONGSTRING {
			t.Fatalf("tag = %#x, want TC_LONGSTRING", wire[0])
		}
		if got := binary.BigEndian.Uint64(wire[1:9]); got != 65538 {
			t.Fatalf("encoded length = %d, want 65538", got)
		}
		assertStringStreamRoundTrip(t, MarshalJavaObjects(NewJavaString(in)), in, true)
	})
}

// TestJavaStringStringCharLengthCompatibility guards the historical non-default
// (forced overlong UTF-8) encoding mode.
func TestJavaStringStringCharLengthCompatibility(t *testing.T) {
	cases := []struct {
		charLen int
		wantHex string
	}{
		{2, "0002c1a1"},
		{3, "0003e081a1"},
	}
	for _, tc := range cases {
		cfg := NewMarshalContext()
		cfg.StringCharLength = tc.charLen

		// JavaString path.
		wire := NewJavaString("a").Marshal(cfg)
		want := mustHex(t, "74"+tc.wantHex)
		if !bytes.Equal(wire, want) {
			t.Fatalf("charLen=%d Marshal = %s, want %s", tc.charLen, hex.EncodeToString(wire), hex.EncodeToString(want))
		}

		stream := MarshalJavaObjectsWithConfig(cfg, NewJavaString("a"))
		objs, err := ParseJavaSerialized(stream)
		if err != nil {
			t.Fatalf("charLen=%d ParseJavaSerialized: %v", tc.charLen, err)
		}
		js, ok := objs[0].(*JavaString)
		if !ok {
			t.Fatalf("charLen=%d expected *JavaString, got %T", tc.charLen, objs[0])
		}
		if js.Value != "a" {
			t.Fatalf("charLen=%d parsed Value = %q, want %q", tc.charLen, js.Value, "a")
		}

		// marshalString (class/interface/field names) path.
		if got := marshalString("a", tc.charLen); !bytes.Equal(got, mustHex(t, tc.wantHex)) {
			t.Fatalf("charLen=%d marshalString = %s, want %s",
				tc.charLen, hex.EncodeToString(got), tc.wantHex)
		}

		// Class descriptor names must still parse cleanly.
		fields := NewJavaClassFields(NewJavaClassField("a", JT_INT, nil))
		desc := NewJavaClassDesc("a", make([]byte, 8), 0x02, fields, nil, nil)
		descObjs, err := ParseJavaSerialized(MarshalJavaObjectsWithConfig(cfg, desc))
		if err != nil {
			t.Fatalf("charLen=%d ParseJavaSerialized class desc: %v", tc.charLen, err)
		}
		cd, ok := descObjs[0].(*JavaClassDesc)
		if !ok {
			t.Fatalf("charLen=%d expected *JavaClassDesc, got %T", tc.charLen, descObjs[0])
		}
		if cd.Detail.ClassName != "a" {
			t.Fatalf("charLen=%d ClassName = %q, want %q", tc.charLen, cd.Detail.ClassName, "a")
		}
		if len(cd.Detail.Fields.Fields) != 1 || cd.Detail.Fields.Fields[0].Name != "a" {
			t.Fatalf("charLen=%d field names not preserved: %#v", tc.charLen, cd.Detail.Fields.Fields)
		}
	}

	// Default mode must use MUTF-8, not overlong encoding.
	if got := marshalString("\x00", 1); !bytes.Equal(got, mustHex(t, "0002c080")) {
		t.Fatalf("default marshalString = %s, want 0002c080", hex.EncodeToString(got))
	}
	if got := marshalString("\U0001F600", 1); !bytes.Equal(got, mustHex(t, "0006eda0bdedb880")) {
		t.Fatalf("default marshalString emoji = %s, want 0006eda0bdedb880", hex.EncodeToString(got))
	}
}

// TestClassDescriptorNamesUseModifiedUTF8 verifies class and field descriptor
// names containing NUL and supplementary characters round-trip through
// TC_CLASSDESC.
func TestClassDescriptorNamesUseModifiedUTF8(t *testing.T) {
	const className = "demo.C\x00\U0001F600"
	const fieldName = "f\x00\U0001F600"

	fields := NewJavaClassFields(NewJavaClassField(fieldName, JT_INT, nil))
	desc := NewJavaClassDesc(className, make([]byte, 8), 0x02, fields, nil, nil)

	stream := MarshalJavaObjects(desc)

	objs, err := ParseJavaSerialized(stream)
	if err != nil {
		t.Fatalf("ParseJavaSerialized: %v", err)
	}
	if len(objs) != 1 {
		t.Fatalf("expected 1 object, got %d", len(objs))
	}
	cd, ok := objs[0].(*JavaClassDesc)
	if !ok {
		t.Fatalf("expected *JavaClassDesc, got %T", objs[0])
	}
	if cd.Detail.ClassName != className {
		t.Fatalf("ClassName = %q, want %q", cd.Detail.ClassName, className)
	}
	if len(cd.Detail.Fields.Fields) != 1 {
		t.Fatalf("expected 1 field, got %d", len(cd.Detail.Fields.Fields))
	}
	if got := cd.Detail.Fields.Fields[0].Name; got != fieldName {
		t.Fatalf("Field.Name = %q, want %q", got, fieldName)
	}

	if reEncoded := MarshalJavaObjects(objs...); !bytes.Equal(stream, reEncoded) {
		t.Fatalf("class desc roundtrip mismatch: got %s, want %s",
			hex.EncodeToString(reEncoded), hex.EncodeToString(stream))
	}
}
