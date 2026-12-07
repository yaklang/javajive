package yserx

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// One int field, an inline descriptor and no superclass.
func annotationStream(flags byte, fields, annotation []byte) []byte {
	raw := []byte{0xac, 0xed, 0, 5, TC_OBJECT, TC_CLASSDESC, 0, 1, 'A', 0, 0, 0, 0, 0, 0, 0, 1, flags, 0, 1, 'I', 0, 1, 'i', TC_ENDBLOCKDATA, TC_NULL}
	raw = append(raw, fields...)
	raw = append(raw, annotation...)
	return raw
}

func checkAnnotationRoundTrip(t *testing.T, raw []byte) []JavaSerializable {
	t.Helper()
	objects, err := ParseJavaSerialized(raw)
	if err != nil {
		t.Fatal(err)
	}
	encoded := MarshalJavaObjects(objects...)
	if !bytes.Equal(raw, encoded) {
		t.Fatalf("roundtrip mismatch:\nwant %x\n got %x", raw, encoded)
	}
	if _, err := ParseJavaSerialized(encoded); err != nil {
		t.Fatalf("reparse: %v", err)
	}
	return objects
}

func TestObjectAnnotations(t *testing.T) {
	for _, tt := range []struct {
		name               string
		flags              byte
		fields, annotation []byte
	}{
		{"unadvertised_short", 2, []byte{0, 0, 0, 1}, []byte{TC_BLOCKDATA, 2, 0, 1, TC_ENDBLOCKDATA}},
		{"unadvertised_long", 2, []byte{0, 0, 0, 1}, []byte{TC_BLOCKDATALONG, 0, 0, 0, 2, 0, 1, TC_ENDBLOCKDATA}},
		{"unadvertised_empty", 2, []byte{0, 0, 0, 1}, []byte{TC_ENDBLOCKDATA}},
		{"no_annotation", 2, []byte{0, 0, 0, 1}, nil},
		{"write_method_default_fields", 3, []byte{0, 0, 0, 1}, []byte{TC_BLOCKDATA, 2, 0, 1, TC_ENDBLOCKDATA}},
		{"write_method_custom_fields", 3, nil, []byte{TC_BLOCKDATA, 2, 0, 1, TC_ENDBLOCKDATA}},
		{"write_method_empty", 3, nil, []byte{TC_ENDBLOCKDATA}},
		{"externalizable", 12, nil, []byte{TC_BLOCKDATA, 2, 0, 1, TC_ENDBLOCKDATA}},
		{"externalizable_empty", 12, nil, []byte{TC_ENDBLOCKDATA}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw := append(annotationStream(tt.flags, tt.fields, tt.annotation), TC_NULL)
			objects := checkAnnotationRoundTrip(t, raw)
			if len(objects) != 2 {
				t.Fatalf("got %d top-level elements, want object and null", len(objects))
			}
			obj := objects[0].(*JavaObject)
			var blocks []JavaSerializable
			if tt.name == "write_method_custom_fields" {
				for _, data := range obj.ClassData {
					if len(data.(*JavaClassData).Fields) != 0 {
						t.Fatal("custom block data was misread as declared fields")
					}
				}
			}
			for _, data := range obj.ClassData {
				blocks = append(blocks, data.(*JavaClassData).BlockData...)
			}
			if len(tt.annotation) == 0 {
				if len(blocks) != 0 {
					t.Fatal("unexpected annotation")
				}
				return
			}
			if len(blocks) == 0 {
				t.Fatal("annotation not attached to class data")
			}
			end, ok := blocks[len(blocks)-1].(*JavaEndBlockData)
			if !ok || end.IsEmpty {
				t.Fatal("explicit end marker must be retained")
			}
		})
	}
}

func TestObjectAnnotationTruncated(t *testing.T) {
	for _, annotation := range [][]byte{{TC_BLOCKDATA, 2, 0}, {TC_BLOCKDATA, 2, 0, 1}, {TC_BLOCKDATALONG, 0, 0}} {
		for _, flags := range []byte{2, 3, 12} {
			fields := []byte{0, 0, 0, 1}
			if flags == 12 {
				fields = nil
			}
			if _, err := ParseJavaSerialized(annotationStream(flags, fields, annotation)); err == nil {
				t.Errorf("flags=%02x annotation=%x: expected error", flags, annotation)
			}
		}
	}
}

func TestC3P0ObjectAnnotationFixtures(t *testing.T) {
	files, err := filepath.Glob("testdata/transform_*_C3P0.ser")
	if err != nil || len(files) != 3 {
		t.Fatalf("fixtures: %v %v", files, err)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			checkAnnotationRoundTrip(t, raw)
		})
	}
}
