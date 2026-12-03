package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

// TestWildcardObjectReturnRawBridgeIsLoadBearing pins wildcardObjectReturnRawBridge.
// Declared `Ser<Object>` vs helper() returning `Ser<?>` needs `(Ser<Object>)(Ser) helper()`.
//. Real hit: jackson SerializerProvider
// handleSecondaryContextualization → JsonSerializer<Object>.
func TestWildcardObjectReturnRawBridgeIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/WildcardObjectRetSeed.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "(Ser<Object>)") || !strings.Contains(on, "(Ser)") {
		t.Errorf("fix ON: expected raw-erasure bridge (Ser<Object>)(Ser), got:\n%s", on)
	}

}

// TestWildcardObjectFieldStoreRawBridgeIsLoadBearing pins the field-store side of
// wildcardObjectAssignRawBridge. A same-class `Ser<Object> field` assigned from
// `this.secondary(...)` (generic return `Ser<?>`) needs `(Ser) this.secondary(...)`.
// Bytecode drops the checkcast (same erasure). Real hit: jackson UntypedObjectDeserializer
// `_mapDeserializer = ctxt.handleSecondaryContextualization(...)` and POJOPropertyBuilder
// `var7._fields = var8.withNext(...)`.
func TestWildcardObjectFieldStoreRawBridgeIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/WildcardObjectFieldSeed.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "this.field = (Ser)") && !strings.Contains(on, "this.field = (Ser<Object>)") {
		t.Errorf("fix ON: expected raw field-store cast, got:\n%s", on)
	}

}

// TestWildcardClassEnumParamRawCastIsLoadBearing pins Class<?> passed to Class<Enum<?>>
// (jackson EnumSerializer.construct -> EnumValues.constructFromName). A raw `(Class)` cast
// is an unchecked conversion..
func TestWildcardClassEnumParamRawCastIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/WildcardClassEnumSeed.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "take((Class)") && !strings.Contains(on, "take((Class<") {
		t.Errorf("fix ON: expected raw Class arg cast, got:\n%s", on)
	}

}
