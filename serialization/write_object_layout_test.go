package yserx

import (
	"bytes"
	"fmt"
	"io"
	"testing"
)

func TestWriteObjectDefaultFieldsWithTagBytes(t *testing.T) {
	for _, first := range []byte{TC_BLOCKDATA, TC_ENDBLOCKDATA, TC_BLOCKDATALONG} {
		t.Run(fmt.Sprintf("%02x", first), func(t *testing.T) {
			fields := []byte{first, 2, 0, 1}
			raw := annotationStream(3, fields, []byte{TC_ENDBLOCKDATA})
			for _, options := range []ParseOptions{{}, {WriteObjectLayout: func(*JavaClassDetails) WriteObjectLayout {
				return DefaultFieldsThenAnnotation
			}}} {
				objects := checkAnnotationRoundTripWithOptions(t, raw, options)
				obj := objects[0].(*JavaObject)
				d := obj.ClassData[len(obj.ClassData)-1].(*JavaClassData)
				if len(d.Fields) != 1 || !bytes.Equal(d.Fields[0].(*JavaFieldValue).Bytes, fields) {
					t.Fatal("primitive field mistaken for custom data")
				}
				if len(d.BlockData) != 1 {
					t.Fatal("expected only the explicit terminator")
				}
			}
		})
	}
}

func TestSerializableTrailingContentOwnership(t *testing.T) {
	for _, trailing := range [][]byte{
		{TC_BLOCKDATA, 2, 0, 1},
		{TC_BLOCKDATALONG, 0, 0, 0, 2, 0, 1},
		{TC_ENDBLOCKDATA},
	} {
		raw := annotationStream(2, []byte{0, 0, 0, 1}, trailing)
		objects := checkAnnotationRoundTrip(t, raw)
		if len(objects) != 2 {
			t.Fatalf("got %d elements, want object and independent content", len(objects))
		}
		for _, slot := range objects[0].(*JavaObject).ClassData {
			if len(slot.(*JavaClassData).BlockData) != 0 {
				t.Fatal("ordinary object stole top-level content")
			}
		}
	}
}

func TestSuperclassDoesNotConsumeSubclassField(t *testing.T) {
	for _, first := range []byte{TC_BLOCKDATA, TC_ENDBLOCKDATA, TC_BLOCKDATALONG} {
		// Replace A's null superclass with a fieldless serializable B descriptor.
		raw := annotationStream(2, nil, nil)
		raw = append(raw[:len(raw)-1], TC_CLASSDESC, 0, 1, 'B', 0, 0, 0, 0, 0, 0, 0, 1, 2, 0, 0, TC_ENDBLOCKDATA, TC_NULL)
		fields := []byte{first, 2, 0, 1}
		raw = append(raw, fields...)
		objects := checkAnnotationRoundTrip(t, raw)
		obj := objects[0].(*JavaObject)
		if len(obj.ClassData) != 3 {
			t.Fatalf("got %d slots, want null/B/A", len(obj.ClassData))
		}
		base := obj.ClassData[1].(*JavaClassData)
		child := obj.ClassData[2].(*JavaClassData)
		if len(base.Fields) != 0 || len(base.BlockData) != 0 || len(child.Fields) != 1 ||
			!bytes.Equal(child.Fields[0].(*JavaFieldValue).Bytes, fields) {
			t.Fatal("incorrect superclass/subclass field ownership")
		}
	}
}

func TestLimitedParsePreservesFollowingBytes(t *testing.T) {
	for _, tail := range [][]byte{{TC_NULL}, {TC_BLOCKDATA, 1, 42}, {0xac, 0xed, 0, 5, TC_NULL}} {
		raw := append(annotationStream(2, []byte{0, 0, 0, 1}, nil), tail...)
		for _, single := range []bool{false, true} {
			r := bytes.NewReader(raw)
			var err error
			if single {
				_, err = ParseSingleJavaSerializedFromReader(r)
			} else {
				_, err = ParseMultiJavaSerializedEx(r, io.Discard, 1)
			}
			if err != nil {
				t.Fatal(err)
			}
			rest, _ := io.ReadAll(r)
			if !bytes.Equal(rest, tail) {
				t.Fatalf("single=%v remaining=%x, want %x", single, rest, tail)
			}
		}
	}
}

func TestWriteObjectLayoutReferencedDescriptor(t *testing.T) {
	// Class A's descriptor has handle 0x7e0000. The second instance reuses it.
	raw := annotationStream(3, nil, []byte{TC_STRING, 0, 1, 'a', TC_ENDBLOCKDATA})
	raw = append(raw, TC_OBJECT, TC_REFERENCE, 0, 0x7e, 0, 0, TC_NULL, TC_ENDBLOCKDATA)
	calls := 0
	options := ParseOptions{WriteObjectLayout: func(d *JavaClassDetails) WriteObjectLayout {
		calls++
		if d.ClassName != "A" {
			t.Fatalf("unexpected descriptor %q", d.ClassName)
		}
		return AnnotationOnly
	}}
	r := bytes.NewReader(append(raw, TC_NULL))
	callbacks := 0
	objects, err := ParseMultiJavaSerializedWithOptions(r, io.Discard, 2, options, func(JavaSerializable) { callbacks++ })
	if err != nil || len(objects) != 2 || calls != 2 || callbacks != 2 || r.Len() != 1 {
		t.Fatalf("objects=%d calls=%d callbacks=%d remaining=%d err=%v", len(objects), calls, callbacks, r.Len(), err)
	}
	if !bytes.Equal(raw, MarshalJavaObjects(objects...)) {
		t.Fatal("referenced descriptor roundtrip mismatch")
	}
}

func TestWriteObjectLayoutObjectFirst(t *testing.T) {
	// A omits its declared field and writes an ordinary B as its first custom
	// element, with no leading block tag. The policy must not affect B.
	inner := annotationStream(2, []byte{0, 0, 0, 42}, nil)[4:]
	inner[4] = 'B'
	raw := annotationStream(3, nil, append(inner, TC_ENDBLOCKDATA))
	objects := checkAnnotationRoundTripWithOptions(t, raw, annotationOnlyOptions())
	outer := objects[0].(*JavaObject)
	data := outer.ClassData[len(outer.ClassData)-1].(*JavaClassData)
	if len(data.Fields) != 0 || len(data.BlockData) != 2 {
		t.Fatal("object-first annotation parsed as default fields")
	}
	nested := data.BlockData[0].(*JavaObject)
	d := nested.ClassData[len(nested.ClassData)-1].(*JavaClassData)
	if len(d.Fields) != 1 || len(d.BlockData) != 0 ||
		!bytes.Equal(d.Fields[0].(*JavaFieldValue).Bytes, []byte{0, 0, 0, 42}) {
		t.Fatal("nested ordinary object's fields were not preserved")
	}
}

func TestWriteObjectLayoutInvalidValue(t *testing.T) {
	options := ParseOptions{WriteObjectLayout: func(*JavaClassDetails) WriteObjectLayout {
		return WriteObjectLayout(255)
	}}
	if _, err := ParseJavaSerializedWithOptions(annotationStream(3, nil, nil), options); err == nil {
		t.Fatal("unsupported layout must fail")
	}
}

func TestWriteObjectLayoutOnlyAppliesToWriteMethod(t *testing.T) {
	options := ParseOptions{WriteObjectLayout: func(*JavaClassDetails) WriteObjectLayout {
		t.Fatal("layout callback invoked without SC_WRITE_METHOD | SC_SERIALIZABLE")
		return AnnotationOnly
	}}
	checkAnnotationRoundTripWithOptions(t, annotationStream(2, []byte{0, 0, 0, 1}, nil), options)
	checkAnnotationRoundTripWithOptions(t, annotationStream(12, nil, []byte{TC_ENDBLOCKDATA}), options)
}
