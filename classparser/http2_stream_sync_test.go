package javaclassparser

// 承重测试: okhttp Http2Stream.getSink / closeInternal 的 synchronized 体被 CFG 掏空,
// 缺 return。。

import (
	"os"
	"strings"
	"testing"
)

func TestHttp2StreamEmptySyncIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/Http2Stream.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile (fix ON) failed: %v", err)
	}
	if !strings.Contains(on, "return this.sink;") {
		t.Errorf("fix ON: expected getSink to return this.sink, got:\n%s", on)
	}
	if !strings.Contains(on, "this.connection.removeStream(this.id)") {
		t.Errorf("fix ON: expected closeInternal to removeStream, got:\n%s", on)
	}

}
