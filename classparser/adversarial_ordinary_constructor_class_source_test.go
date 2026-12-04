package javaclassparser

import (
	"bytes"
	"sort"
	"strings"
	"testing"
)

// This unit harness retains packets from the real method publisher. Production
// coordinates come from assemble's actual writes; the whole-unit JVM regression
// exercises that wiring independently. Here locating those known declarations
// gives the lower-level frame checker deliberate malformed span inputs as well.
func ordinaryConstructorClassFrameSetup(t *testing.T, files map[string][]byte) (*ClassObjectDumper, string, []*dumpedMethods, []ordinaryConstructorMethodSourceSpan) {
	t.Helper()
	obj, err := Parse(bytes.Clone(files["ObserveFactory.class"]))
	if err != nil {
		t.Fatal(err)
	}
	d := NewClassObjectDumper(obj)
	d.options = DecompileOptions{Mode: Compatibility, TargetSourceVersion: 8}
	d.foldSiblingResolver = func(name string) ([]byte, bool) { raw, known := files[name+".class"]; return bytes.Clone(raw), known }
	source, err := d.DumpClass()
	if err != nil || strings.Contains(source, DecompileStubMarker) {
		t.Fatalf("actual publisher: %v\n%s", err, source)
	}
	var spans []ordinaryConstructorMethodSourceSpan
	bound := 0
	for _, method := range d.dumpedMethodsSet {
		if method == nil || method.code == "" || method.sourceRequest.role != methodSourceDeclaration || strings.Count(source, method.code) != 1 {
			continue
		}
		spans = append(spans, ordinaryConstructorMethodSourceSpan{method: method, start: strings.Index(source, method.code)})
		if method.ordinaryConstructorSource != nil {
			bound++
		}
	}
	if bound != 1 {
		t.Fatalf("expected one actual bound declaration, got %d", bound)
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	methods := make([]*dumpedMethods, len(spans))
	for i, span := range spans {
		methods[i] = span.method
	}
	return d, source, methods, spans
}

func TestAdversarialOrdinaryConstructorClassRecoveryKeepsDeclarationBindings(t *testing.T) {
	files := nativeCompileDebugClasses(t, ordinaryConstructorLifecycleFixture, "none")
	setup := func(t *testing.T) (*ClassObjectDumper, string, *ordinaryConstructorClassSourceReceipt, []*dumpedMethods, []ordinaryConstructorMethodSourceSpan) {
		t.Helper()
		d, source, methods, spans := ordinaryConstructorClassFrameSetup(t, files)
		s, err := d.newOrdinaryConstructorClassSource(source, methods, spans)
		if err != nil || s == nil || !s.finish(source) {
			t.Fatal("actual class frame", err)
		}
		return d, source, s, methods, spans
	}
	t.Run("changed source cannot reopen a published receipt", func(t *testing.T) {
		_, source, receipt, _, _ := setup(t)
		for _, changed := range []string{strings.Replace(source, "visible", "updated", 1), source + "\nclass Shadow {}"} {
			if changed == source || receipt.finish(changed) {
				t.Fatal("accepted changed class publication")
			}
		}
	})
	t.Run("trusted retry cache copy keeps the same consumed publication", func(t *testing.T) {
		d, source, s, _, _ := setup(t)
		restore := d.snapshotRetryState()
		d.FuncCtx.FunctionName = "discarded-retry"
		restore()
		if !s.finish(source) {
			t.Fatal("copying a cache container revoked an unchanged original publication")
		}
	})
	for _, variant := range []string{"shifted span", "missing span", "reordered spans", "stale body range", "changed packet", "stale original Code", "wrong saved context"} {
		t.Run(variant, func(t *testing.T) {
			d, source, s, methods, spans := setup(t)
			bound := s.bound[0]
			switch variant {
			case "shifted span":
				spans[0].start++
			case "missing span":
				spans = spans[1:]
			case "reordered spans":
				spans[0], spans[1] = spans[1], spans[0]
			case "stale body range":
				for _, m := range methods {
					if m.methodName == "unbound" {
						m.sourceBodyStart++
						break
					}
				}
			case "changed packet":
				copy := *bound
				copy.code += "/*stale cached source*/"
				d.dumpedMethodsSet[bound.sourceCacheKey] = &copy
			case "stale original Code":
				bound.ordinaryConstructorSource.code.MaxStack++
			case "wrong saved context":
				bound.ordinaryConstructorSource.sourceContext.FunctionName = "borrowed"
			}
			if receipt, err := d.newOrdinaryConstructorClassSource(source, methods, spans); err == nil || receipt != nil {
				t.Fatal("stale producer/class facts manufactured a new frame")
			}
		})
	}

}

func TestAdversarialOrdinaryConstructorSourceBodyPortClosure(t *testing.T) {
	for _, source := range []string{"", `return "}[](";`, "// }\nreturn value;", `Runnable r=()->{return;};`, "{ int x=1; }"} {
		if !ordinaryConstructorBodyScopeClosed(source) {
			t.Errorf("valid lexical body rejected: %q", source)
		}
	}
	for _, source := range []string{"}", "{", ")", "]", `\u007d`, `"""text"""`, "// no newline", "/* unclosed", `return "unclosed;`, "}; class Captured {} {"} {
		if ordinaryConstructorBodyScopeClosed(source) {
			t.Errorf("body escaped its lexical port: %q", source)
		}
	}
}
