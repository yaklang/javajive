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

func annotationOnlyOptions() ParseOptions {
	return ParseOptions{WriteObjectLayout: func(d *JavaClassDetails) WriteObjectLayout {
		if d.ClassName == "A" {
			return AnnotationOnly
		}
		return DefaultFieldsThenAnnotation
	}}
}

func checkAnnotationRoundTrip(t *testing.T, raw []byte) []JavaSerializable {
	t.Helper()
	return checkAnnotationRoundTripWithOptions(t, raw, ParseOptions{})
}

func checkAnnotationRoundTripWithOptions(t *testing.T, raw []byte, options ParseOptions) []JavaSerializable {
	t.Helper()
	objects, err := ParseJavaSerializedWithOptions(raw, options)
	if err != nil {
		t.Fatal(err)
	}
	encoded := MarshalJavaObjects(objects...)
	if !bytes.Equal(raw, encoded) {
		t.Fatalf("roundtrip mismatch:\nwant %x\n got %x", raw, encoded)
	}
	if _, err := ParseJavaSerializedWithOptions(encoded, options); err != nil {
		t.Fatalf("reparse: %v", err)
	}
	return objects
}

func TestObjectAnnotations(t *testing.T) {
	for _, tt := range []struct {
		name               string
		flags              byte
		fields, annotation []byte
		options            ParseOptions
	}{
		{"no_annotation", 2, []byte{0, 0, 0, 1}, nil, ParseOptions{}},
		{"default_fields", 3, []byte{0, 0, 0, 1}, []byte{TC_BLOCKDATA, 2, 0, 1, TC_ENDBLOCKDATA}, ParseOptions{}},
		{"custom_short", 3, nil, []byte{TC_BLOCKDATA, 2, 0, 1, TC_ENDBLOCKDATA}, annotationOnlyOptions()},
		{"custom_long", 3, nil, []byte{TC_BLOCKDATALONG, 0, 0, 0, 2, 0, 1, TC_ENDBLOCKDATA}, annotationOnlyOptions()},
		{"custom_empty", 3, nil, []byte{TC_ENDBLOCKDATA}, annotationOnlyOptions()},
		{"custom_string", 3, nil, []byte{TC_STRING, 0, 1, 's', TC_ENDBLOCKDATA}, annotationOnlyOptions()},
		{"custom_null", 3, nil, []byte{TC_NULL, TC_ENDBLOCKDATA}, annotationOnlyOptions()},
		{"externalizable", 12, nil, []byte{TC_BLOCKDATA, 2, 0, 1, TC_ENDBLOCKDATA}, ParseOptions{}},
		{"externalizable_empty", 12, nil, []byte{TC_ENDBLOCKDATA}, ParseOptions{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw := append(annotationStream(tt.flags, tt.fields, tt.annotation), TC_NULL)
			objects := checkAnnotationRoundTripWithOptions(t, raw, tt.options)
			if len(objects) != 2 {
				t.Fatalf("got %d top-level elements, want object and null", len(objects))
			}
			obj := objects[0].(*JavaObject)
			data := obj.ClassData[len(obj.ClassData)-1].(*JavaClassData)
			if len(tt.fields) == 0 {
				if len(data.Fields) != 0 {
					t.Fatal("custom data was misread as declared fields")
				}
			} else if len(data.Fields) != 1 || !bytes.Equal(data.Fields[0].(*JavaFieldValue).Bytes, tt.fields) {
				t.Fatalf("incorrect default fields: %+v", data.Fields)
			}
			if len(tt.annotation) == 0 {
				if len(data.BlockData) != 0 {
					t.Fatal("unexpected annotation")
				}
				return
			}
			if len(data.BlockData) == 0 {
				t.Fatal("annotation not attached to class data")
			}
			end, ok := data.BlockData[len(data.BlockData)-1].(*JavaEndBlockData)
			if !ok || end.IsEmpty {
				t.Fatal("explicit end marker must be retained")
			}
		})
	}
}

func TestObjectAnnotationTruncated(t *testing.T) {
	for _, annotation := range [][]byte{
		{TC_BLOCKDATA}, {TC_BLOCKDATA, 2}, {TC_BLOCKDATA, 2, 0}, {TC_BLOCKDATA, 2, 0, 1},
		{TC_BLOCKDATALONG, 0, 0}, {TC_BLOCKDATALONG, 0, 0, 0, 2},
		{TC_STRING, 0, 1}, {TC_OBJECT},
	} {
		for _, flags := range []byte{3, 12} {
			for _, custom := range []bool{false, true} {
				fields := []byte{0, 0, 0, 1}
				options := ParseOptions{}
				if custom {
					options = annotationOnlyOptions()
				}
				if flags == 12 || custom {
					fields = nil
				}
				if _, err := ParseJavaSerializedWithOptions(annotationStream(flags, fields, annotation), options); err == nil {
					t.Errorf("flags=%02x custom=%v annotation=%x: expected error", flags, custom, annotation)
				}
			}
		}
	}
}

// This fixture-specific policy is intentionally not built into the parser.
// Match the known class, serialVersionUID and field layout, not wire tags.
func c3p0FixtureOptions() ParseOptions {
	return ParseOptions{WriteObjectLayout: func(d *JavaClassDetails) WriteObjectLayout {
		if d.ClassName != "com.mchange.v2.c3p0.impl.PoolBackedDataSourceBase" ||
			!bytes.Equal(d.SerialVersion, []byte{0, 0, 0, 0, 0, 0, 0, 1}) || d.Fields == nil {
			return DefaultFieldsThenAnnotation
		}
		names := []string{"numHelperThreads", "connectionPoolDataSource", "dataSourceName", "extensions", "factoryClassLocation", "identityToken", "pcs", "vcs"}
		if len(d.Fields.Fields) != len(names) {
			return DefaultFieldsThenAnnotation
		}
		for i, f := range d.Fields.Fields {
			typ := byte(JT_OBJECT)
			if i == 0 {
				typ = JT_INT
			}
			if f == nil || f.Name != names[i] || f.FieldType != typ {
				return DefaultFieldsThenAnnotation
			}
		}
		return AnnotationOnly
	}}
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
			objects := checkAnnotationRoundTripWithOptions(t, raw, c3p0FixtureOptions())
			if len(objects) != 1 {
				t.Fatalf("got %d objects, want 1", len(objects))
			}
			obj := objects[0].(*JavaObject)
			if len(obj.ClassData) != 4 {
				t.Fatalf("got %d class slots, want null/base/abstract/leaf", len(obj.ClassData))
			}
			for i, slot := range obj.ClassData {
				d := slot.(*JavaClassData)
				if len(d.Fields) != 0 {
					t.Fatalf("slot %d: unexpected default fields", i)
				}
				if i == 1 || i == 2 {
					if len(d.BlockData) < 2 {
						t.Fatalf("slot %d: missing custom data", i)
					}
					if _, ok := d.BlockData[0].(*JavaBlockData); !ok {
						t.Fatalf("slot %d: custom version block missing", i)
					}
					end, ok := d.BlockData[len(d.BlockData)-1].(*JavaEndBlockData)
					if !ok || end.IsEmpty {
						t.Fatalf("slot %d: explicit terminator missing", i)
					}
				} else if len(d.BlockData) != 0 {
					t.Fatalf("slot %d: stole another class's custom data", i)
				}
			}
		})
	}
}
