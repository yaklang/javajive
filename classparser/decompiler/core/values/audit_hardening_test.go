package values

import (
	"testing"
	"time"

	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestJavaExpressionLinearChainRender(t *testing.T) {
	// Build a 10,000-deep left-leaning addition chain. Without iterative
	// strings.Builder rendering this overflows the stack or allocates O(N^2) GB.
	var cur JavaValue = NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger))
	one := NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger))
	for i := 0; i < 10000; i++ {
		cur = &JavaExpression{
			Op:     ADD,
			Values: []JavaValue{cur, one},
		}
	}
	start := time.Now()
	out := cur.String(nil)
	elapsed := time.Since(start)
	if elapsed > 500*time.Millisecond {
		t.Fatalf("10,000-deep JavaExpression.String took %v (expected O(N) < 500ms)", elapsed)
	}
	if len(out) < 50000 {
		t.Fatalf("unexpectedly short rendered expression: %d bytes", len(out))
	}
}

func TestReplaceVarSharedDAGBudgeted(t *testing.T) {
	// 30-level shared expression DAG (2^30 paths without visit budget).
	oldID := utils.NewRootVariableId()
	newID := utils.NewRootVariableId()
	var cur JavaValue = NewJavaRef(oldID, nil, types.NewJavaPrimer(types.JavaInteger))
	for i := 0; i < 30; i++ {
		cur = &JavaExpression{
			Op:     ADD,
			Values: []JavaValue{cur, cur},
		}
	}
	start := time.Now()
	cur.ReplaceVar(oldID, newID)
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("ReplaceVar on 30-level shared DAG took %v (expected budgeted < 200ms)", elapsed)
	}
}
