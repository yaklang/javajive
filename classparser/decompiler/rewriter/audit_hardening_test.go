package rewriter

import (
	"testing"
	"time"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
)

func TestAssertStatementsAcyclicRejectsExponentialDAG(t *testing.T) {
	// 30-level shared IfStatement DAG: only 30 distinct objects, but 2^30 tree paths!
	var cur statements.Statement = statements.NewLabeledBlockStatement("leaf", nil)
	for i := 0; i < 30; i++ {
		cur = statements.NewIfStatement(nil, []statements.Statement{cur}, []statements.Statement{cur})
	}
	start := time.Now()
	panicked := false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		AssertStatementsAcyclic([]statements.Statement{cur})
	}()
	if !panicked {
		t.Fatalf("expected AssertStatementsAcyclic to reject 2^30 exponential shared statement DAG")
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("exponential DAG check took %v", elapsed)
	}
}

func TestNodeRouteCycleSafe(t *testing.T) {
	r1 := NewRootNodeRoute()
	r2 := NewRootNodeRoute()
	n := core.NewNode(statements.NewSourceAnchorStatement())
	r1.AddParent(r2)
	r2.AddParent(r1)
	r1.Children = append(r1.Children, r2)
	r2.Children = append(r2.Children, r1)

	if len(r1.getMapList()) != 2 {
		t.Fatalf("expected 2 unique routes on cyclic NodeRoute")
	}
	if _, ok := r1.Has(n); ok {
		t.Fatalf("unexpected Has hit")
	}
	if r1.ChildrenHas(n) {
		t.Fatalf("unexpected ChildrenHas hit")
	}
	_, _ = r1.HasPre(n)
}
