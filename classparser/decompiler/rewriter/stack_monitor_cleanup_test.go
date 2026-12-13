package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestTryRewriterStackCarriedMonitorCleanupSynchronized(t *testing.T) {
	// Bytecode for synchronized(lock) { return value; } where the catch-all
	// handler releases the monitor without spilling the caught Throwable to a
	// local slot (aload_2; monitorexit; athrow).
	code := []byte{
		core.OP_ALOAD_0, core.OP_DUP, core.OP_ASTORE_2, core.OP_MONITORENTER,
		core.OP_ILOAD_1, core.OP_ALOAD_2, core.OP_MONITOREXIT, core.OP_IRETURN,
		core.OP_ALOAD_2, core.OP_MONITOREXIT, core.OP_ATHROW,
	}
	table := []*core.ExceptionTableEntry{
		{StartPc: 4, EndPc: 7, HandlerPc: 8, CatchType: 0},
		{StartPc: 8, EndPc: 10, HandlerPc: 8, CatchType: 0},
	}

	d := core.NewDecompiler(code, func(int) values.JavaValue { return nil })
	d.FunctionContext.IsStatic = true
	d.FunctionContext.ClassName, d.FunctionContext.FunctionName = "MonitorDemo", "read"
	d.FunctionContext.CurrentMethodDesc = "(Ljava/lang/Object;I)I"
	d.FunctionType = types.NewJavaFuncType(
		"(Ljava/lang/Object;I)I",
		[]types.JavaType{types.NewJavaClass("java/lang/Object"), types.NewJavaPrimer(types.JavaInteger)},
		types.NewJavaPrimer(types.JavaInteger),
	)
	d.ExceptionTable = table
	if err := d.ParseStatement(); err != nil {
		t.Fatalf("ParseStatement() failed: %v", err)
	}
	m := NewRootStatementManager(d.RootNode)
	m.SetOriginalExceptionTable(table)
	if err := m.Rewrite(); err != nil {
		t.Fatalf("Rewrite() failed: %v", err)
	}
	nodes, err := m.ToStatements(func(*core.Node) bool { return true })
	if err != nil {
		t.Fatalf("ToStatements() failed: %v", err)
	}
	stmts := core.NodesToStatements(nodes)
	var syncCount, tryCount int
	var walk func([]statements.Statement)
	walk = func(body []statements.Statement) {
		for _, st := range body {
			switch st.(type) {
			case *statements.SynchronizedStatement:
				syncCount++
			case *statements.TryCatchStatement:
				tryCount++
			}
			for _, child := range childStatementLists(st) {
				walk(*child)
			}
		}
	}
	walk(stmts)
	if syncCount != 1 || tryCount != 0 {
		t.Fatalf("expected 1 SynchronizedStatement and 0 TryCatchStatement, got sync=%d try=%d", syncCount, tryCount)
	}
}
