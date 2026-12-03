package javaclassparser

// 承重测试: okhttp RealConnectionPool.cleanup 的 synchronized 体被 CFG 掏空, long
// 方法缺 return。。

import (
	"os"
	"strings"
	"testing"
)

func TestConnectionPoolCleanupIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/RealConnectionPool.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile (fix ON) failed: %v", err)
	}
	if !strings.Contains(on, "this.pruneAndGetAllocationCount(var8,var1)") {
		t.Errorf("fix ON: expected cleanup to iterate pruneAndGetAllocationCount, got:\n%s", on)
	}
	if strings.Contains(on, "synchronized(this){\n\n\t\t}") {
		t.Errorf("fix ON: empty synchronized cleanup body still present, got:\n%s", on)
	}

	// CFG now keeps pruneAndGetAllocationCount inside the monitor (bytecode
	// monitorenter then invoke pruneAndGetAllocationCount). The leftover
	// reconstruct is still gated on the canned empty-sync shape.

}
