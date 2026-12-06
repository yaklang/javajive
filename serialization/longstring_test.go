package yserx

import (
	"bytes"
	"strings"
	"testing"
)

func TestLongStringRoundTripAndUpgrade(t *testing.T) {
	longText := strings.Repeat("a", 70000) + "日本語"
	orig := NewJavaString(longText)
	rawItem := orig.Marshal(nil)
	if len(rawItem) == 0 || rawItem[0] != TC_LONGSTRING {
		t.Fatalf("expected TC_LONGSTRING tag %#x, got %#x (len=%d)", TC_LONGSTRING, rawItem[0], len(rawItem))
	}

	stream := MarshalJavaObjects(orig)
	objs, err := ParseJavaSerialized(stream)
	if err != nil {
		t.Fatalf("ParseJavaSerialized TC_LONGSTRING failed: %v", err)
	}
	if len(objs) != 1 {
		t.Fatalf("expected 1 object, got %d", len(objs))
	}
	js, ok := objs[0].(*JavaString)
	if !ok {
		t.Fatalf("expected *JavaString, got %T", objs[0])
	}
	if !js.IsLong {
		t.Fatalf("expected IsLong=true after parsing TC_LONGSTRING")
	}
	if js.Value != longText {
		t.Fatalf("parsed Value length=%d, want %d", len(js.Value), len(longText))
	}
	reEncoded := MarshalJavaObjects(objs...)
	if !bytes.Equal(stream, reEncoded) {
		t.Fatalf("re-encoded stream mismatch: got %d bytes, want %d bytes", len(reEncoded), len(stream))
	}

	jsonBytes, err := ToJson(objs)
	if err != nil {
		t.Fatalf("ToJson TC_LONGSTRING failed: %v", err)
	}
	rebuilt, err := FromJson(jsonBytes)
	if err != nil {
		t.Fatalf("FromJson TC_LONGSTRING failed: %v", err)
	}
	rebuiltBytes := MarshalJavaObjects(rebuilt...)
	if !bytes.Equal(stream, rebuiltBytes) {
		t.Fatalf("JSON roundtrip mismatch: got %d bytes, want %d bytes", len(rebuiltBytes), len(stream))
	}
}

func TestLongStringInObjectField(t *testing.T) {
	longText := strings.Repeat("x", 66000)
	longRaw := NewJavaString(longText).Marshal(nil)
	if longRaw[0] != TC_LONGSTRING {
		t.Fatalf("expected TC_LONGSTRING tag, got %#x", longRaw[0])
	}

	var buf bytes.Buffer
	buf.Write([]byte{0xac, 0xed, 0x00, 0x05})
	buf.WriteByte(TC_OBJECT)
	buf.WriteByte(TC_CLASSDESC)
	writeUTF := func(s string) {
		buf.WriteByte(byte(len(s) >> 8))
		buf.WriteByte(byte(len(s)))
		buf.WriteString(s)
	}
	writeUTF("demo.Holder")
	buf.Write(make([]byte, 8))
	buf.WriteByte(0x02) // SC_SERIALIZABLE
	buf.Write([]byte{0x00, 0x01})
	buf.WriteByte('L')
	writeUTF("payload")
	buf.WriteByte(TC_STRING)
	writeUTF("Ljava/lang/String;")
	buf.WriteByte(TC_ENDBLOCKDATA)
	buf.WriteByte(TC_NULL)
	buf.Write(longRaw)

	stream := buf.Bytes()
	objs, err := ParseJavaSerialized(stream)
	if err != nil {
		t.Fatalf("ParseJavaSerialized object with TC_LONGSTRING field failed: %v", err)
	}
	reEncoded := MarshalJavaObjects(objs...)
	if !bytes.Equal(stream, reEncoded) {
		t.Fatalf("object field TC_LONGSTRING roundtrip mismatch: got %d bytes, want %d bytes", len(reEncoded), len(stream))
	}
}

func TestBlockDataLongRoundTripAndUpgrade(t *testing.T) {
	payload := bytes.Repeat([]byte{0xde, 0xad, 0xbe, 0xef}, 300) // 1200 bytes > 255
	orig := NewJavaBlockDataBytes(payload)
	if !orig.IsLong || orig.Type != TC_BLOCKDATALONG {
		t.Fatalf("expected TC_BLOCKDATALONG, got type=%#x isLong=%v", orig.Type, orig.IsLong)
	}

	stream := MarshalJavaObjects(orig)
	objs, err := ParseJavaSerialized(stream)
	if err != nil {
		t.Fatalf("ParseJavaSerialized TC_BLOCKDATALONG failed: %v", err)
	}
	jsonBytes, err := ToJson(objs)
	if err != nil {
		t.Fatalf("ToJson TC_BLOCKDATALONG failed: %v", err)
	}
	rebuilt, err := FromJson(jsonBytes)
	if err != nil {
		t.Fatalf("FromJson TC_BLOCKDATALONG failed: %v", err)
	}
	rebuiltBytes := MarshalJavaObjects(rebuilt...)
	if !bytes.Equal(stream, rebuiltBytes) {
		t.Fatalf("TC_BLOCKDATALONG JSON roundtrip mismatch: got %d bytes, want %d bytes", len(rebuiltBytes), len(stream))
	}

	// Auto-upgrade a TC_BLOCKDATA whose Contents exceed 255 bytes.
	upgraded := (&JavaBlockData{IsLong: false, Contents: payload}).Marshal(nil)
	if len(upgraded) != 1+4+len(payload) || upgraded[0] != TC_BLOCKDATALONG {
		t.Fatalf("expected auto-upgraded TC_BLOCKDATALONG (len=%d), got tag=%#x len=%d", 5+len(payload), upgraded[0], len(upgraded))
	}
}
