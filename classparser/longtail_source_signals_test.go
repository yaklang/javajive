package javaclassparser

import "testing"

func TestLongtailLeakedExceptionSentinelBoundaryPrecheck(t *testing.T) {
	cases := []struct {
		name     string
		src      string
		possible bool
		leaked   bool
	}{
		{
			name:     "assign_direct_semicolon",
			src:      "void f() { Object e = Exception; }",
			possible: true,
			leaked:   true,
		},
		{
			name:     "assign_block_comment_delimiters",
			src:      "void f() { Object e =/*c*/Exception/*c*/; }",
			possible: true,
			leaked:   true,
		},
		{
			name:     "assign_newline_terminated",
			src:      "void f() { Object e = Exception\n; }",
			possible: true,
			leaked:   true,
		},
		{
			name:     "throw_direct",
			src:      "void f() { throw Exception; }",
			possible: true,
			leaked:   true,
		},
		{
			name:     "return_comment_delimited",
			src:      "Object f() { return/*c*/Exception; }",
			possible: true,
			leaked:   true,
		},
		{
			name:     "declared_local_named_Exception",
			src:      "void f() { int Exception = 1; int x = Exception; }",
			possible: true,
			leaked:   false,
		},
		{
			name:     "string_literal_shielded",
			src:      `void f() { String s = "x = Exception;"; }`,
			possible: true,
			leaked:   false,
		},
		{
			name:     "unrelated_identifier_prefix",
			src:      "void f() { Object x = MyException; }",
			possible: false,
			leaked:   false,
		},
		{
			name:     "param_type_no_sentinel_boundary",
			src:      "void f(Exception e) { throw e; }",
			possible: false,
			leaked:   false,
		},
		{
			name:     "throws_clause_boundary_not_leaked",
			src:      "void f(Exception e) throws Exception { throw e; }",
			possible: true,
			leaked:   false,
		},
		{
			name:     "call_argument_boundary",
			src:      "void f() { log(Exception); }",
			possible: false,
			leaked:   false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasPossibleLeakedExceptionSentinel(tc.src); got != tc.possible {
				t.Fatalf("hasPossibleLeakedExceptionSentinel(%q) = %v, want %v", tc.src, got, tc.possible)
			}
			if got := hasLeakedExceptionSentinel(tc.src); got != tc.leaked {
				t.Fatalf("hasLeakedExceptionSentinel(%q) = %v, want %v", tc.src, got, tc.leaked)
			}
		})
	}
}
