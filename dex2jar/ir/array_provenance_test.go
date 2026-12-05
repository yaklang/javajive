package ir

import (
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

func TestBooleanAndByteArrayConstraints(t *testing.T) {
	for _, tc := range []struct {
		element, array string
		get, put       uint16
	}{
		{"Z", "[Z", 0x47, 0x4e},
		{"B", "[B", 0x48, 0x4f},
	} {
		for _, desc := range []string{"Ljava/lang/Object;", tc.array, ""} {
			t.Run(tc.element+"/"+desc, func(t *testing.T) {
				proto := model.Proto{ReturnType: tc.element}
				var init []uint16
				var ins uint16
				if desc != "" {
					proto.Parameters, proto.ParameterTypes = []string{desc}, []uint32{0}
					ins = 1
				} else {
					init = []uint16{0x0212} // v2 = null
				}
				code := append(init, 0x0112, tc.get, 0x0102, tc.put, 0x0102, 0x000f)
				in := fixture(code, 3, ins, proto, dexAccessStatic)
				m, err := Build(in)
				if err != nil {
					t.Fatal(err)
				}
				get := len(init) + 1
				for _, i := range []int{get, get + 1} {
					if got := m.demands[i][0].category.Descriptor; got != tc.array {
						t.Fatalf("array use descriptor = %q, want %q", got, tc.array)
					}
				}
				if got, ok := m.DefinitionAt(get); !ok || got.Category != (Category{Kind: Int, Descriptor: tc.element}) {
					t.Fatalf("load definition = %#v, %v", got, ok)
				}
			})
		}
	}
}
