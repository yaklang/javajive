package class_context

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
)

func TestStaticImportPrefixQualifiesRestrictedYield(t *testing.T) {
	f := &ClassContext{
		ClassName:            "probe.Probe",
		PackageName:          "probe",
		RetainUnprovedSource: true,
		StaticMethodImports:  NewStaticMethodImports(),
	}
	decls := map[string]callbinding.Class{
		"a/Api": {
			Name:            "a/Api",
			Public:          true,
			IsInterface:     true,
			MembersComplete: true,
			ParentsComplete: true,
			Methods: []callbinding.Method{
				{Name: "yield", Desc: "()V", Public: true, Static: true},
				{Name: "helper", Desc: "()V", Public: true, Static: true},
			},
		},
		"probe/Probe":      {Name: "probe/Probe", MembersComplete: true, ParentsComplete: true, Parents: []string{"java/lang/Object"}},
		"java/lang/Object": {Name: "java/lang/Object", MembersComplete: true, ParentsComplete: true},
	}
	f.InvocationMetadata = func(name string) (callbinding.Class, bool) {
		c, ok := decls[name]
		return c, ok
	}
	// Force the static-import path by shadowing both `a` and `Api` with local value names.
	f.SourceValueNameShadow = func(name string) bool { return name == "a" || name == "Api" }

	if prefix := f.StaticInterfaceCallPrefix("a.Api", "helper", "()V"); prefix != "" {
		t.Fatalf("ordinary member static import prefix = %q, want empty", prefix)
	}
	if prefix := f.StaticInterfaceCallPrefix("a.Api", "yield", "()V"); prefix == "" {
		t.Fatalf("restricted identifier yield must keep a qualified owner prefix, got empty")
	}
}

func TestClassContextLexicalErasureMemoAndCloneIsolation(t *testing.T) {
	var nilCtx *ClassContext
	if _, _, hit := nilCtx.LookupLexicalMethodErasure("a", "b", ""); hit {
		t.Fatal("nil context should not report cache hit")
	}
	nilCtx.StoreLexicalMethodErasure("a", "b", "", "()V", true)

	f := &ClassContext{ClassName: "pkg.Host", FunctionName: "m"}
	f.StoreLexicalMethodErasure("<T:Ljava/lang/Object;>Ljava/lang/Object;", "(TT;)V", "", "(Ljava/lang/Object;)V", true)
	if got, ok, hit := f.LookupLexicalMethodErasure("<T:Ljava/lang/Object;>Ljava/lang/Object;", "(TT;)V", ""); !hit || !ok || got != "(Ljava/lang/Object;)V" {
		t.Fatalf("no-scope lookup = (%q,%t,%t)", got, ok, hit)
	}
	f.StoreLexicalMethodErasure("O", "S", "scope1", "(I)V", true)
	if got, ok, hit := f.LookupLexicalMethodErasure("O", "S", "scope1"); !hit || !ok || got != "(I)V" {
		t.Fatalf("scoped lookup = (%q,%t,%t)", got, ok, hit)
	}

	cloned := f.CloneForRetry()
	if _, _, hit := cloned.LookupLexicalMethodErasure("<T:Ljava/lang/Object;>Ljava/lang/Object;", "(TT;)V", ""); hit {
		t.Fatal("CloneForRetry must reset no-scope memo map")
	}
	if _, _, hit := cloned.LookupLexicalMethodErasure("O", "S", "scope1"); hit {
		t.Fatal("CloneForRetry must reset scoped memo map")
	}
}
