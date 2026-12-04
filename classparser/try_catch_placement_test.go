package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

func TestGenericMessageEndpointCompatibilityParsesShape(t *testing.T) {
	data, err := os.ReadFile("testdata/GenericMessageEndpoint.class")
	if err != nil {
		t.Fatal(err)
	}
	res, err := DecompileWithOptions(data, DecompileOptions{Mode: Compatibility})
	if err != nil {
		t.Fatal(err)
	}
	src := res.Source
	if !strings.Contains(src, "catch(ResourceException var3){\n\t\t\t\tif (ReflectionUtils.declaresException(var1.getMethod(),var3.getClass())){") {
		t.Fatalf("catch lost its if:\n%s", src)
	}
	if !strings.Contains(src, "try{\n\t\t\t\t\tthis.afterDelivery();") {
		t.Fatalf("afterDelivery is not the try body:\n%s", src)
	}
}
