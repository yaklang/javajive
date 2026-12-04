package javaclassparser

// Subclass field this.f = this.f is getfield Super.f; putfield This.f.
//.

import (
	"os"
	"strings"
	"testing"
)

func TestConnPoolByRouteShadowFieldIsLoadBearing(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/ConnPoolByRoute.class")
	if err != nil {
		t.Fatal(err)
	}

	on, err := Decompile(raw)
	if err != nil {
		t.Fatalf("ON: %v", err)
	}
	if strings.Contains(on, "this.poolLock = this.poolLock") {
		t.Errorf("ON still self-assigns poolLock")
	}
	if !strings.Contains(on, "this.poolLock = super.poolLock") {
		t.Errorf("ON missing super.poolLock:\n%s", on)
	}

}
