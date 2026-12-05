package ir

import (
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

func TestReferenceJoinIsOrderIndependent(t *testing.T) {
	const obj = "Ljava/lang/Object;"
	for _, tc := range [][3]string{
		{"LA;", "LB;", obj}, {obj, "LA;", obj}, {"[LA;", "[LB;", "[" + obj},
		{"[[LA;", "[[LB;", "[[" + obj}, {"[I", "[J", obj}, {"[[I", "[[J", "[" + obj},
		{"[LA;", "[[I", "[" + obj}, {"[I", "[I", "[I"},
	} {
		for _, pair := range [][2]string{{tc[0], tc[1]}, {tc[1], tc[0]}, {tc[2], tc[0]}} {
			c := Category{Kind: Reference, Descriptor: pair[0]}
			joined, changed, err := mergeCategory(c, Category{Kind: Reference, Descriptor: pair[1]})
			if err != nil || joined.Descriptor != tc[2] || changed != (joined != c) {
				t.Errorf("%v: %v, changed=%t, error=%v", pair, joined, changed, err)
			}
		}
	}
}

func TestSharedCatchEntryType(t *testing.T) {
	const a, b, top = "Ljava/lang/ArithmeticException;", "Ljava/lang/NullPointerException;", "Ljava/lang/Throwable;"
	target := uint32(7)
	for _, tc := range []struct {
		types []string
		want  string
	}{
		{[]string{a, a}, a}, {[]string{a, b}, top}, {[]string{b, a}, top}, {[]string{a, ""}, top}, {[]string{"", a}, top},
	} {
		code := &model.Code{}
		for _, desc := range tc.types {
			var h model.CatchHandler
			if desc == "" {
				h.CatchAllAddress = &target
			} else {
				h.Handlers = []model.TypedHandler{{Type: desc, Address: target}}
			}
			code.Tries = append(code.Tries, model.Try{Handler: h})
		}
		if got := exceptionTypes(code)[target]; got != tc.want {
			t.Errorf("%v: %s", tc.types, got)
		}
	}
}
