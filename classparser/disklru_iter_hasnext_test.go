package javaclassparser

// 承重测试: okhttp DiskLruCache$3.hasNext 的 else 分支空 synchronized 缺 return。
//。

import (
	"os"
	"strings"
	"testing"
)

func TestDiskLruIteratorHasNextIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/DiskLruCache$3.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile (fix ON) failed: %v", err)
	}
	if !strings.Contains(on, "this.nextSnapshot =") {
		t.Errorf("fix ON: expected hasNext to assign nextSnapshot, got:\n%s", on)
	}

}
