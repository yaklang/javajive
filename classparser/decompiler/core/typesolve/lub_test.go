package typesolve

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssalower"
)

// Join two actual SSA definitions on the stack. Each supplied upper is a
// separate field write so all use constraints reach the same phi.
func referenceJoin(t *testing.T, left, right string, uppers ...string) (*ssalower.CoalescedPlan, ssalower.WebID) {
	t.Helper()
	code := []byte{core.OP_ILOAD_0, core.OP_IFEQ, 0, 0}
	var fields []string
	arm := func(name string) {
		if name == "" {
			code = append(code, core.OP_ACONST_NULL)
			return
		}
		fields = append(fields, descriptor(name))
		code = append(code, core.OP_GETSTATIC, 0, byte(len(fields)))
	}
	arm(left)
	jump := len(code)
	code = append(code, core.OP_GOTO, 0, 0)
	code[3] = byte(len(code) - 1)
	arm(right)
	code[jump+2] = byte(len(code) - jump)
	for _, u := range uppers {
		fields = append(fields, descriptor(u))
		code = append(code, core.OP_DUP, core.OP_PUTSTATIC, 0, byte(len(fields)))
	}
	pc := uint16(len(code))
	code = append(code, core.OP_POP, core.OP_RETURN)
	p := build(t, code, "(Z)V", fields...)
	return p, web(t, p, record(t, p, pc).Uses[0])
}

func TestReferenceBounds(t *testing.T) {
	const (
		method           = "java/lang/reflect/Method"
		ctor             = "java/lang/reflect/Constructor"
		field            = "java/lang/reflect/Field"
		throwable        = "java/lang/Throwable"
		exception        = "java/lang/Exception"
		ioException      = "java/io/IOException"
		runtimeException = "java/lang/RuntimeException"
		str              = "java/lang/String"
		integer          = "java/lang/Integer"
	)
	markers := []string{serializable, cloneable}
	interfaces := []string{serializable, comparableClass}
	for _, tc := range []struct {
		name, a, b         string
		uppers             []string
		want               string
		intersection       []string
		unproved, conflict bool
	}{
		{"reflection", method, ctor, nil, executable, nil, false, false},
		{"member use", method, ctor, []string{member}, executable, nil, false, false},
		{"field member use", method, field, []string{member}, member, nil, false, false},
		{"collections list", "java/util/ArrayList", "java/util/LinkedList", []string{list}, "java/util/AbstractList", nil, false, false},
		{"collections collection", "java/util/ArrayList", "java/util/LinkedList", []string{collection}, "java/util/AbstractList", nil, false, false},
		{"exceptions", ioException, runtimeException, []string{throwable}, exception, nil, false, false},
		{"covariant array", "[Ljava/lang/Integer;", "[Ljava/lang/Double;", nil, "[Ljava/lang/Number;", nil, false, false},
		{"two dimensions", "[[Ljava/lang/Integer;", "[[Ljava/lang/Double;", nil, "[[Ljava/lang/Number;", nil, false, false},
		{"array interface use", "[Ljava/lang/String;", "[Ljava/lang/Integer;", []string{"[Ljava/lang/Comparable;"}, "[Ljava/lang/Comparable;", nil, false, false},
		{"different ranks primitive leaf", "[I", "[[I", nil, object, markers, false, false},
		{"different ranks covariant serializable array", "[[I", "[Ljava/lang/String;", nil, "[Ljava/io/Serializable;", nil, false, false},
		{"different element primitive arrays", "[[I", "[[B", nil, "[Ljava/lang/Object;", []string{"[Ljava/io/Serializable;", "[Ljava/lang/Cloneable;"}, false, false},
		{"different ranks serializable array sink", "[[I", "[Ljava/lang/String;", []string{"[Ljava/io/Serializable;"}, "[Ljava/io/Serializable;", nil, false, false},
		{"primitive arrays", "[I", "[B", nil, object, markers, false, false},
		{"primitive arrays with object use", "[I", "[B", []string{object}, object, markers, false, false},
		{"cloneable arrays", "[I", "[B", []string{cloneable}, cloneable, nil, false, false},
		{"serializable arrays", "[I", "[B", []string{serializable}, serializable, nil, false, false},
		{"mixed elements", "[I", "[Ljava/lang/String;", []string{cloneable}, cloneable, nil, false, false},
		{"shared interfaces", str, integer, nil, object, interfaces, false, false},
		{"interface sink", str, integer, []string{serializable}, serializable, nil, false, false},
		{"two interface sinks", str, integer, interfaces, object, interfaces, true, false},
		{"null bottom", "", str, nil, str, nil, false, false},
		{"null only", "", "", []string{throwable, exception, exception}, exception, nil, false, false},
		{"null interface", "", "", []string{object, "java/lang/Runnable"}, "java/lang/Runnable", nil, false, false},
		{"bad lower", object, "", []string{throwable}, object, nil, true, true},
		{"bad lower class", str, "", []string{integer}, str, nil, true, true},
		{"bad upper pair", "", "", []string{integer, str}, object, []string{integer, str}, true, true},
		{"final class and interface", "", "", []string{str, "java/lang/Runnable"}, object, []string{"java/lang/Runnable", str}, true, true},
		{"unknown lower impossible sinks", "Unknown", "", []string{str, integer}, "Unknown", nil, true, true},
		{"incompatible array and class", "", "", []string{"[I", str}, object, []string{"[I", str}, true, true},
		{"unknown relationship", "MissingChild", "", []string{"MissingParent"}, "MissingChild", nil, true, false},
		{"unknown common super", "MissingChild", "MissingParent", nil, object, nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, id := referenceJoin(t, tc.a, tc.b, tc.uppers...)
			w := solve(t, p).Webs[id]
			wantAmbiguous := len(tc.intersection) != 0 && !tc.conflict
			if w.ResolvedClass != tc.want || w.Descriptor != descriptor(tc.want) ||
				w.RefConflict != tc.conflict || w.SatisfiesUpperBounds == tc.unproved ||
				w.AmbiguousIntersection != wantAmbiguous || !slices.Equal(w.IntersectionClasses, tc.intersection) {
				t.Fatalf("web = %+v", w)
			}
			if slices.Contains(w.LowerClasses, "") || !slices.IsSorted(w.UpperClasses) ||
				!slices.Equal(slices.Compact(slices.Clone(w.UpperClasses)), w.UpperClasses) {
				t.Fatalf("unexpected bounds: %+v", w)
			}
		})
	}
}

func TestDeepArrayProjection(t *testing.T) {
	dims := strings.Repeat("[", 255)
	p, id := referenceJoin(t, dims+"Ljava/lang/Integer;", dims+"Ljava/lang/Double;", object)
	w := solve(t, p).Webs[id]
	if w.Descriptor != dims+"Ljava/lang/Number;" || !w.SatisfiesUpperBounds {
		t.Fatal(w)
	}
}

type endlessHierarchy struct{ calls int }

func (h *endlessHierarchy) Superclass(name string) (string, bool) {
	h.calls++
	n, err := strconv.Atoi(name)
	if err != nil {
		return "", false
	}
	return strconv.Itoa(n + 1), true
}
func (*endlessHierarchy) Interfaces(string) []string      { return nil }
func (*endlessHierarchy) IsInterface(string) (bool, bool) { return false, false }

func TestHierarchyWalkLimit(t *testing.T) {
	p, _ := referenceJoin(t, "0", "1", object)
	for _, budget := range []uint64{512, 0} {
		h := &endlessHierarchy{}
		out, err := SolveWithOptions(p, Options{Hierarchy: h, Counter: &ssabuild.LimitCounter{Max: budget}})
		if out != nil || err == nil || !strings.Contains(err.Error(), "analysis_budget_exceeded") {
			t.Fatalf("limit %d: %+v, %v", budget, out, err)
		}
		if h.calls == 0 || h.calls > maxHierarchyNodes || budget != 0 && h.calls >= maxHierarchyNodes {
			t.Fatalf("limit %d queried %d classes", budget, h.calls)
		}
	}
}

type testHierarchy map[string]hierarchyNode

func (h testHierarchy) Superclass(n string) (string, bool) {
	v, ok := h[n]
	return v.parent, ok
}
func (h testHierarchy) Interfaces(n string) []string { return h[n].interfaces }
func (h testHierarchy) IsInterface(n string) (bool, bool) {
	v, ok := h[n]
	return v.iface, ok
}

func TestIncompleteHierarchyProofs(t *testing.T) {
	h := testHierarchy{"Child": class(number, "MissingInterface")}
	for _, tc := range []struct {
		upper    string
		conflict bool
	}{
		{"java/lang/String", true}, {"java/lang/Runnable", false}, {"MissingUpper", false},
	} {
		p, id := referenceJoin(t, "Child", "", tc.upper)
		out, err := SolveWithOptions(p, Options{Hierarchy: h})
		if err != nil {
			t.Fatal(err)
		}
		if w := out.Webs[id]; w.SatisfiesUpperBounds || w.RefConflict != tc.conflict || w.ResolvedClass != "Child" {
			t.Fatalf("upper %s: %+v", tc.upper, w)
		}
	}
}

func TestHierarchyCompositionAndBudget(t *testing.T) {
	h := testHierarchy{
		"A": class("java/io/IOException", "I"),
		"B": class("java/lang/RuntimeException", "J"),
		"I": iface("J"),
		"J": iface("I"),
	}
	p, id := referenceJoin(t, "A", "B", "java/lang/Throwable")
	full := &ssabuild.LimitCounter{}
	opts := Options{Hierarchy: h, Counter: full}
	want, err := SolveWithOptions(p, opts)
	if err != nil {
		t.Fatal(err)
	}
	if w := want.Webs[id]; w.ResolvedClass != "java/lang/Exception" || !w.SatisfiesUpperBounds {
		t.Fatal(w)
	}
	slices.Reverse(p.Webs)
	slices.Reverse(p.Lowered.SSA.Instructions)
	for _, max := range []uint64{1, full.Used / 2, full.Used - 1, full.Used} {
		c := &ssabuild.LimitCounter{Max: max}
		opts.Counter = c
		got, err := SolveWithOptions(p, opts)
		if max < full.Used {
			if got != nil || err == nil || !strings.Contains(err.Error(), "analysis_budget_exceeded") {
				t.Fatalf("max %d: got %+v, %v", max, got, err)
			}
		} else if err != nil || c.Used != full.Used || !reflect.DeepEqual(got, want) {
			t.Fatalf("exact budget %d, used %d: %+v, %v", max, c.Used, got, err)
		}
	}
}
