package class_context

import "testing"

func TestLongtailR28NameHasSameArityOverloadMapZeroAlloc(t *testing.T) {
	sigs := map[string]string{
		"resolve(Ljava/lang/Object;)Ljava/lang/Object;": "(TT;)TT;",
		"resolve(Ljava/lang/String;)Ljava/lang/String;": "(Ljava/lang/String;)Ljava/lang/String;",
		"resolve(II)I":               "(II)I",
		"resolve/1":                  "(TT;)TT;",
		"other(Ljava/lang/Object;)V": "(TT;)V",
	}
	boolKeys := make(map[string]bool, len(sigs))
	for k := range sigs {
		boolKeys[k] = true
	}

	cases := []struct {
		name string
		desc string
		want bool
	}{
		{"resolve", "(Ljava/lang/Object;)Ljava/lang/Object;", true},
		{"resolve", "(Ljava/lang/Integer;)Ljava/lang/Integer;", true},
		{"resolve", "(II)I", false},
		{"other", "(Ljava/lang/Object;)V", false},
		{"other", "(Ljava/lang/String;)V", true},
		{"missing", "(I)V", false},
		{"", "(I)V", false},
		{"resolve", "", false},
	}

	for _, tc := range cases {
		gotMap := NameHasSameArityOverloadMap(tc.name, tc.desc, sigs)
		gotBool := NameHasSameArityOverload(tc.name, tc.desc, boolKeys)
		if gotMap != tc.want || gotBool != tc.want {
			t.Fatalf("NameHasSameArityOverload(%q, %q) = map:%v bool:%v, want %v",
				tc.name, tc.desc, gotMap, gotBool, tc.want)
		}
	}

	if NameHasSameArityOverloadMap[string]("resolve", "(I)V", nil) {
		t.Fatal("nil map must return false")
	}

	allocs := testing.AllocsPerRun(200, func() {
		_ = NameHasSameArityOverloadMap("resolve", "(Ljava/lang/Object;)Ljava/lang/Object;", sigs)
		_ = NameHasSameArityOverloadMap("resolve", "(II)I", sigs)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocations per NameHasSameArityOverloadMap scan, got %v", allocs)
	}
}
