package javaclassparser

import "testing"

// JLS 15.27.1: the formal parameters of a lambda are ordinary variables and may
// be assigned unless the parameter is declared final or is a captured local
// (captures are effectively-final copies). A local of the lambda body is never a
// formal. lambdaWritesOnlyMutableFormals must encode exactly that invariant over
// the synthetic method's local slots.
func TestLambdaWritesOnlyMutableFormals(t *testing.T) {
	// synthetic lambda$x(captured I, formal J, formal Ljava/lang/Object;)
	// slots: 0 = captured int, 1-2 = long formal, 3 = reference formal
	params := &lambdaParameterMetadata{
		parameters: []string{"I", "J", "Ljava/lang/Object;"},
		flags:      []uint16{0, 0, 0},
		words:      4,
	}
	finalLong := &lambdaParameterMetadata{
		parameters: []string{"I", "J", "Ljava/lang/Object;"},
		flags:      []uint16{0, 0x0010, 0},
		words:      4,
	}
	cases := []struct {
		name     string
		meta     *lambdaParameterMetadata
		writes   []int
		known    bool
		captures []string
		want     bool
	}{
		{"no writes", params, nil, true, []string{"x"}, true},
		{"write mutable formal (long, first word)", params, []int{1}, true, []string{"x"}, true},
		{"write mutable formal (long, second word)", params, []int{2}, true, []string{"x"}, true},
		{"write mutable reference formal", params, []int{3}, true, []string{"x"}, true},
		{"write captured copy", params, []int{0}, true, []string{"x"}, false},
		{"write final formal", finalLong, []int{2}, true, []string{"x"}, false},
		{"write body local beyond formals", params, []int{4, 9}, true, []string{"x"}, true},
		{"captures unknown", params, []int{3}, false, []string{"x"}, false},
		{"nil metadata", nil, []int{3}, true, nil, false},
		{"more captures than parameters", params, nil, true, []string{"a", "b", "c", "d"}, false},
	}
	for _, c := range cases {
		if got := lambdaWritesOnlyMutableFormals(c.meta, c.writes, c.known, c.captures); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
