package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

// TestClassEnumReturnRawBridgeIsLoadBearing pins wildcardObjectReturnRawBridge on
// Class<Enum<?>> vs Class<?>. Real hit: jackson EnumResolver._enumClass.
func TestClassEnumReturnRawBridgeIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/ClassEnumRetSeed.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "(Class<Enum<?>>)") || !strings.Contains(on, "(Class)") {
		t.Errorf("fix ON: expected (Class<Enum<?>>)(Class) bridge, got:\n%s", on)
	}

}

// TestClassCmpRawCastIsLoadBearing pins incomparableClassCmpRawCast.
// Class<T> vs BigDecimal.class is incomparable. Real hit: jackson NumberSerializer.
//.
func TestClassCmpRawCastIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/ClassCmpSeed.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "(Class)(this.handledType())") && !strings.Contains(on, "(Class) (this.handledType())") {
		t.Errorf("fix ON: expected (Class) handledType(), got:\n%s", on)
	}

}

// TestClassTypeVarFieldStoreCastIsLoadBearing pins classTypeVarFieldStoreCast.
// Class<T> field assigned getRawClass() (Class<?>). Real hit: jackson StdSerializer.
//.
func TestClassTypeVarFieldStoreCastIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/ClassTVFieldSeed.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "(Class)") {
		t.Errorf("fix ON: expected (Class) field store cast, got:\n%s", on)
	}

}
