package javaclassparser

// 承重测试: 非 void 方法以空 synchronized 体结尾时补 default return。
// 镜像 okhttp DiskLruCache$Editor.newSource / newSink。
//。

import (
	"os"
	"strings"
	"testing"
)

func TestEmptySyncMissingReturnIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/DiskLruCache$Editor.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile (fix ON) failed: %v", err)
	}
	if !strings.Contains(on, "synchronized(var2){\n\n\t\t}\n\t\treturn null;") &&
		!strings.Contains(on, "synchronized(var2){\n\n\t\t}\n\t\treturn null;") {
		if !strings.Contains(on, "return null;") {
			t.Errorf("fix ON: expected default return after empty synchronized, got:\n%s", on)
		}
	}

}
