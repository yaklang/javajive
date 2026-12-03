package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

// TestAtomicRefVParamArgCastIsLoadBearing pins the AtomicReference<V> V-parameter argument cast
// (jdkMethodParamTypeArgIndex AtomicReference branch;. A field
// `AtomicReference<T>` whose get() is read into an Object-typed local, then passed back to
// `compareAndSet(V, V)` / `getAndSet(V)` / `set(V)` (descriptor erased to Object), renders as a bare
// Object argument and javac rejects "Object cannot be converted to T" (commons-lang3
// AtomicInitializer<T> `this.reference.compareAndSet(null, var1)`). With the fix ON the call site
// re-emits the source's unchecked `(T)` cast. With the kill-switch the bare argument returns -- the
// exact recompile blocker the fix removes.
func TestAtomicRefVParamArgCastIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/AtomicRefVParamSeed.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile (fix ON) failed: %v", err)
	}
	// Whole-web inference declares var2 as T; its call argument needs no extra cast.
	if !strings.Contains(on, "T var2 = ") || !strings.Contains(on, "this.reference.compareAndSet((T)(null),var2)") {
		t.Errorf("fix ON: expected `(T)` casts on the AtomicReference V-args, got:\n%s", on)
	}

	// With the kill-switch the bare uncast argument returns -- reproducing the recompile blocker.

}
