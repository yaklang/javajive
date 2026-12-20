package statements

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestMultiCatchLocalTypeSoundLUB(t *testing.T) {
	cases := []struct {
		name string
		alts []string
		want string
	}{
		{
			name: "exception_and_error_widens_to_throwable",
			alts: []string{"java.lang.RuntimeException", "java.io.IOException", "java.lang.LinkageError"},
			want: "java.lang.Throwable",
		},
		{
			name: "two_errors_widen_to_error",
			alts: []string{"java.lang.AssertionError", "java.lang.LinkageError"},
			want: "java.lang.Error",
		},
		{
			name: "linkage_subtypes_widen_to_linkage_error",
			alts: []string{"java.lang.NoClassDefFoundError", "java.lang.VerifyError"},
			want: "java.lang.LinkageError",
		},
		{
			name: "two_exceptions_widen_to_exception",
			alts: []string{"java.io.IOException", "java.lang.IllegalArgumentException"},
			want: "java.lang.Exception",
		},
		{
			name: "explicit_throwable_alternative",
			alts: []string{"java.lang.Throwable", "java.lang.RuntimeException"},
			want: "java.lang.Throwable",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			alts := make([]types.JavaType, 0, len(tc.alts))
			for _, cls := range tc.alts {
				alts = append(alts, types.NewJavaClass(cls))
			}
			got := localDeclType(&types.JavaMultiCatchType{Types: alts}, nil)
			if got == nil {
				t.Fatalf("localDeclType returned nil")
			}
			fqn, ok := types.RawClassFQN(got)
			if !ok || fqn != tc.want {
				t.Fatalf("localDeclType(%v) = %q (ok=%v), want %q", tc.alts, fqn, ok, tc.want)
			}
		})
	}
}
