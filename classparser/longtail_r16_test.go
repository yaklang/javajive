package javaclassparser

import (
	"context"
	"encoding/binary"
	"testing"

	"github.com/yaklang/javajive/internal/workbudget"
)

func TestLongtailJava21NestedAnonymousForestVersion(t *testing.T) {
	utf8 := func(s string) *ConstantUtf8Info {
		return &ConstantUtf8Info{Value: s, Raw: []byte(s)}
	}
	buildObj := func(major uint16, withNest bool) *ClassObject {
		// 1-indexed constant pool (slice index 0 is #1 in ClassObject.ConstantPool).
		obj := &ClassObject{
			MajorVersion: major,
			ThisClass:    2,
			ConstantPool: []ConstantInfo{
				utf8("example/Outer$1$1"),        // #1
				&ConstantClassInfo{NameIndex: 1}, // #2
				utf8("example/Outer"),            // #3
				&ConstantClassInfo{NameIndex: 3}, // #4
			},
		}
		if withNest {
			info := make([]byte, 2)
			binary.BigEndian.PutUint16(info, 4)
			obj.Attributes = append(obj.Attributes, &UnparsedAttribute{Name: "NestHost", Length: 2, Info: info})
		}
		return obj
	}

	for _, tc := range []struct {
		name     string
		major    uint16
		withNest bool
		want     bool
	}{
		{"java8_v52", 52, false, true},
		{"java11_v55_with_nest", 55, true, true},
		{"java17_v61_with_nest", 61, true, true},
		{"java21_v65_with_nest", 65, true, true},
		{"java21_v65_without_nest_rejected", 65, false, false},
		{"java22_v66_rejected", 66, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj := buildObj(tc.major, tc.withNest)
			budget := workbudget.New(context.Background(), workbudget.Limits{})
			if got := nativeAnonymousForestVersion(obj, budget); got != tc.want {
				t.Fatalf("nativeAnonymousForestVersion(v%d, nest=%v) = %v, want %v", tc.major, tc.withNest, got, tc.want)
			}
		})
	}
}
