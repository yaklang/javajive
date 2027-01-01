package fieldbinding

import (
	"context"
	"testing"

	"github.com/yaklang/javajive/internal/workbudget"
)

func TestLongtailR30SuperSelectionCrossPackageProtectedAndShadowing(t *testing.T) {
	baseClasses := func() map[string]Class {
		return map[string]Class{
			"java/lang/Object": {Name: "java/lang/Object", Accessible: true, Complete: true},
			"p/FilterBase": {
				Name:       "p/FilterBase",
				Super:      "java/lang/Object",
				Accessible: true,
				Complete:   true,
				Fields:     []Field{{Name: "in", Descriptor: "Ljava/io/InputStream;", Access: 0x0004}}, // protected
			},
			"q/StreamChild": {
				Name:       "q/StreamChild",
				Super:      "p/FilterBase",
				Accessible: true,
				Complete:   true,
				Fields:     []Field{{Name: "in", Descriptor: "Ljava/io/PushbackInputStream;", Access: 0x0012}}, // private final hiding field
			},
		}
	}
	widen := func(a, b string) bool {
		return a == b ||
			(a == "q/StreamChild" && (b == "q/Middle" || b == "p/FilterBase" || b == "java/lang/Object")) ||
			(a == "q/Middle" && (b == "p/FilterBase" || b == "java/lang/Object")) ||
			(a == "p/FilterBase" && b == "java/lang/Object")
	}

	t.Run("cross_package_protected_hidden_by_child_uses_super", func(t *testing.T) {
		classes := baseClasses()
		provider := func(n string) (Class, bool) { c, ok := classes[n]; return c, ok }
		// ((FilterBase) this).in across packages p vs q is forbidden by JLS 6.6.2, so Selection fails closed.
		if cast, known := Selection(provider, widen, "q/StreamChild", "p/FilterBase", "in", "Ljava/io/InputStream;", "q/StreamChild", nil); known || cast != "" {
			t.Fatalf("expected cast Selection to reject cross-package protected receiver, got (%q, %v)", cast, known)
		}
		// super.in inside q/StreamChild is permitted by JLS 15.11.2 + 6.6.2.1.
		if !SuperSelection(provider, widen, "q/StreamChild", "p/FilterBase", "in", "Ljava/io/InputStream;", nil) {
			t.Fatal("expected SuperSelection to prove super.in for cross-package protected superclass field hidden by child")
		}
	})

	t.Run("unshadowed_field_does_not_emit_super", func(t *testing.T) {
		classes := baseClasses()
		child := classes["q/StreamChild"]
		child.Fields = nil
		classes["q/StreamChild"] = child
		provider := func(n string) (Class, bool) { c, ok := classes[n]; return c, ok }
		if SuperSelection(provider, widen, "q/StreamChild", "p/FilterBase", "in", "Ljava/io/InputStream;", nil) {
			t.Fatal("expected SuperSelection=false when this.in already resolves to target field without hiding")
		}
	})

	t.Run("intermediate_superclass_hiding_fails_closed_for_super", func(t *testing.T) {
		classes := baseClasses()
		classes["q/Middle"] = Class{
			Name:       "q/Middle",
			Super:      "p/FilterBase",
			Accessible: true,
			Complete:   true,
			Fields:     []Field{{Name: "in", Descriptor: "J", Access: 0x0004}},
		}
		child := classes["q/StreamChild"]
		child.Super = "q/Middle"
		classes["q/StreamChild"] = child
		provider := func(n string) (Class, bool) { c, ok := classes[n]; return c, ok }
		if SuperSelection(provider, widen, "q/StreamChild", "p/FilterBase", "in", "Ljava/io/InputStream;", nil) {
			t.Fatal("expected SuperSelection=false when direct superclass hides grand-superclass field")
		}
	})

	t.Run("cross_package_package_private_and_budget_fail_closed", func(t *testing.T) {
		classes := baseClasses()
		base := classes["p/FilterBase"]
		base.Fields = []Field{{Name: "in", Descriptor: "Ljava/io/InputStream;", Access: 0x0000}} // package-private
		classes["p/FilterBase"] = base
		provider := func(n string) (Class, bool) { c, ok := classes[n]; return c, ok }
		if SuperSelection(provider, widen, "q/StreamChild", "p/FilterBase", "in", "Ljava/io/InputStream;", nil) {
			t.Fatal("expected cross-package package-private field to fail SuperSelection")
		}

		classes2 := baseClasses()
		provider2 := func(n string) (Class, bool) { c, ok := classes2[n]; return c, ok }
		tight := workbudget.New(nil, workbudget.Limits{MaxGraphScans: 1})
		if SuperSelection(provider2, widen, "q/StreamChild", "p/FilterBase", "in", "Ljava/io/InputStream;", tight) {
			t.Fatal("expected exhausted graph-scan budget to fail closed")
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if SuperSelection(provider2, widen, "q/StreamChild", "p/FilterBase", "in", "Ljava/io/InputStream;", workbudget.New(ctx, workbudget.Limits{})) {
			t.Fatal("expected canceled context to fail closed")
		}
	})
}
