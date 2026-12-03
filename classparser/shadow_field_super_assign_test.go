package javaclassparser

// Subclass field this.f = this.f is getfield Super.f; putfield This.f.
//.

import (
	"os"
	"strings"
	"testing"
)

func TestShadowFieldSuperAssignRewritesSelfAssign(t *testing.T) {
	in := "this.poolLock = this.poolLock;\nthis.leasedConnections = (Set) (this.leasedConnections);"

	on := fixShadowFieldSuperAssign(in)
	if !strings.Contains(on, "this.poolLock = super.poolLock;") {
		t.Errorf("ON missing super.poolLock, got:\n%s", on)
	}
	if !strings.Contains(on, "this.leasedConnections = (Set) (super.leasedConnections);") {
		t.Errorf("ON missing super.leasedConnections cast form, got:\n%s", on)
	}

}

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
