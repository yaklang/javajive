package yserx

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Generated and read back by testdata/write_object/ReviewStreams.java. Keep
// semantic assertions: default77 also roundtripped under the faulty tag heuristic.
func TestJVMWriteObjectBoundaryFixtures(t *testing.T) {
	for _, tt := range []struct {
		name   string
		fields []byte
		count  int
	}{
		{"default77", []byte{0x77, 2, 0, 1}, 1},
		{"default78", []byte{0x78, 0, 0, 1}, 1},
		{"default7a", []byte{0x7a, 0, 0, 1}, 1},
		{"inheritance", []byte{0x77, 2, 0, 1}, 1},
		{"topblock", []byte{0, 0, 0, 1}, 2},
		{"single", []byte{0, 0, 0, 1}, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("testdata", "write_object", tt.name+".ser"))
			if err != nil {
				t.Fatal(err)
			}
			objects, err := ParseJavaSerialized(raw)
			if err != nil || len(objects) != tt.count {
				t.Fatalf("objects=%d err=%v", len(objects), err)
			}
			if !bytes.Equal(raw, MarshalJavaObjects(objects...)) {
				t.Fatal("JVM fixture roundtrip mismatch")
			}
			obj := objects[0].(*JavaObject)
			d := obj.ClassData[len(obj.ClassData)-1].(*JavaClassData)
			if len(d.Fields) != 1 || !bytes.Equal(d.Fields[0].(*JavaFieldValue).Bytes, tt.fields) {
				t.Fatal("JVM field value was not preserved")
			}
			for _, slot := range obj.ClassData[:len(obj.ClassData)-1] {
				base := slot.(*JavaClassData)
				if len(base.Fields) != 0 || len(base.BlockData) != 0 {
					t.Fatal("superclass consumed subclass data")
				}
			}
			switch tt.name {
			case "default77", "default78", "default7a":
				if len(d.BlockData) != 1 {
					t.Fatal("default field was mistaken for block data")
				}
				if end, ok := d.BlockData[0].(*JavaEndBlockData); !ok || end.IsEmpty {
					t.Fatal("missing explicit terminator")
				}
			default:
				if len(d.BlockData) != 0 {
					t.Fatal("ordinary object has unexpected annotation")
				}
			}
			if tt.name == "topblock" {
				block, ok := objects[1].(*JavaBlockData)
				if !ok || !bytes.Equal(block.Contents, []byte{0, 0, 0, 42}) {
					t.Fatal("top-level writeInt data was not preserved")
				}
			}
			if tt.name == "single" {
				r := bytes.NewReader(raw)
				if _, err := ParseSingleJavaSerializedFromReader(r); err != nil {
					t.Fatal(err)
				}
				if r.Len() != 1 {
					t.Fatalf("remaining=%d, want 1", r.Len())
				}
				next, _ := r.ReadByte()
				if next != TC_NULL {
					t.Fatalf("next=%02x, want TC_NULL", next)
				}
			}
		})
	}
}
