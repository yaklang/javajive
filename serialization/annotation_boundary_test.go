package yserx

import "testing"

func TestObjectAnnotationEnclosingBoundary(t *testing.T) {
	// The inner serializable object must not steal its enclosing writeObject's
	// block data or end marker, whether it is a field or annotation content.
	inner := annotationStream(2, []byte{0, 0, 0, 1}, nil)[4:]
	for _, asField := range []bool{false, true} {
		outer := annotationStream(3, nil, nil)
		if asField {
			// Replace the int field with an object field and its type string.
			outer = append(outer[:20], 'L', 0, 1, 'o', TC_STRING, 0, 1, 'A', TC_ENDBLOCKDATA, TC_NULL)
		} else {
			outer = append(outer, TC_BLOCKDATA, 1, 0)
		}
		outer = append(outer, inner...)
		outer = append(outer, TC_BLOCKDATA, 1, 1, TC_ENDBLOCKDATA)
		objects := checkAnnotationRoundTrip(t, outer)
		obj := objects[0].(*JavaObject)
		data := obj.ClassData[len(obj.ClassData)-1].(*JavaClassData)
		if len(data.BlockData) < 2 {
			t.Fatal("inner object stole enclosing annotation")
		}
	}
}

func TestObjectAnnotationLegacyEmptyEOF(t *testing.T) {
	// Preserve the existing representation of an omitted, empty advertised
	// annotation at EOF. This is distinct from a started but unterminated block.
	objects := checkAnnotationRoundTrip(t, annotationStream(3, []byte{0, 0, 0, 1}, nil))
	obj := objects[0].(*JavaObject)
	data := obj.ClassData[len(obj.ClassData)-1].(*JavaClassData)
	if len(data.BlockData) != 1 || !data.BlockData[0].(*JavaEndBlockData).IsEmpty {
		t.Fatal("missing legacy empty EOF marker")
	}
}
