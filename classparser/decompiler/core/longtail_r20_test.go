package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func buildMonitorDecompiler(t *testing.T, code []byte, table []*ExceptionTableEntry, retain bool) *Decompiler {
	t.Helper()
	d := NewDecompiler(code, nil)
	d.RetainUnprovedSource = retain
	if err := d.ParseOpcode(); err != nil {
		t.Fatalf("ParseOpcode: %v", err)
	}
	d.ExceptionTable = table
	g, err := d.buildSemanticCFG()
	if err != nil {
		t.Fatalf("buildSemanticCFG: %v", err)
	}
	d.semanticCFG = g
	return d
}

func TestOriginalMonitorRegisterVMPatternsAndSequentialLocks(t *testing.T) {
	t.Run("astore_aload_monitorenter_covered_strict_and_retained", func(t *testing.T) {
		// 0: aload_0, 1: astore_1, 2: aload_1, 3: monitorenter,
		// 4: aload_1, 5: monitorexit, 6: return,
		// 7: astore_2, 8: aload_1, 9: monitorexit, 10: aload_2, 11: athrow
		code := []byte{
			OP_ALOAD_0, OP_ASTORE_1, OP_ALOAD_1, OP_MONITORENTER,
			OP_ALOAD_1, OP_MONITOREXIT, OP_RETURN,
			OP_ASTORE_2, OP_ALOAD_1, OP_MONITOREXIT, OP_ALOAD_2, OP_ATHROW,
		}
		table := []*ExceptionTableEntry{
			{StartPc: 4, EndPc: 6, HandlerPc: 7},
			{StartPc: 7, EndPc: 10, HandlerPc: 7},
		}
		for _, retain := range []bool{false, true} {
			d := buildMonitorDecompiler(t, code, table, retain)
			got := d.originalMonitorOwners()
			if len(got) != 3 {
				t.Fatalf("retain=%v: got %d monitor entries, want 3: %v", retain, len(got), got)
			}
			for op, owner := range got {
				if owner != 3 || (op.CurrentOffset != 3 && op.CurrentOffset != 5 && op.CurrentOffset != 9) {
					t.Fatalf("retain=%v: unexpected mapping pc=%d owner=%d", retain, op.CurrentOffset, owner)
				}
			}
		}
	})

	t.Run("uncovered_register_vm_monitorexit_gated_on_retain", func(t *testing.T) {
		// 0: aload_0, 1: astore_1, 2: aload_1, 3: monitorenter,
		// 4: aload_0, 5: arraylength (may throw), 6: pop,
		// 7: aload_1, 8: monitorexit, 9: return,
		// 10: astore_2, 11: aload_1, 12: monitorexit, 13: aload_2, 14: athrow
		// Exception table covers [4, 7) only (monitorexit at 8 and 12 uncovered).
		code := []byte{
			OP_ALOAD_0, OP_ASTORE_1, OP_ALOAD_1, OP_MONITORENTER,
			OP_ALOAD_0, OP_ARRAYLENGTH, OP_POP,
			OP_ALOAD_1, OP_MONITOREXIT, OP_RETURN,
			OP_ASTORE_2, OP_ALOAD_1, OP_MONITOREXIT, OP_ALOAD_2, OP_ATHROW,
		}
		table := []*ExceptionTableEntry{{StartPc: 4, EndPc: 7, HandlerPc: 10}}
		strict := buildMonitorDecompiler(t, code, table, false).originalMonitorOwners()
		if len(strict) != 0 {
			t.Fatalf("strict mode admitted uncovered monitorexit: %v", strict)
		}
		retained := buildMonitorDecompiler(t, code, table, true).originalMonitorOwners()
		if len(retained) != 3 {
			t.Fatalf("retain mode rejected proved uncovered monitorexit: %v", retained)
		}
	})

	t.Run("sequential_locks_reusing_same_def", func(t *testing.T) {
		// Two sequential synchronized(lock) blocks reusing slot 1 from a single astore_1:
		// 0: aload_0, 1: astore_1
		// 2: aload_1, 3: monitorenter, 4: aload_1, 5: monitorexit
		// 6: aload_1, 7: monitorenter, 8: aload_1, 9: monitorexit, 10: return
		// 11: astore_2, 12: aload_1, 13: monitorexit, 14: aload_2, 15: athrow
		// 16: astore_2, 17: aload_1, 18: monitorexit, 19: aload_2, 20: athrow
		code := []byte{
			OP_ALOAD_0, OP_ASTORE_1,
			OP_ALOAD_1, OP_MONITORENTER, OP_ALOAD_1, OP_MONITOREXIT,
			OP_ALOAD_1, OP_MONITORENTER, OP_ALOAD_1, OP_MONITOREXIT, OP_RETURN,
			OP_ASTORE_2, OP_ALOAD_1, OP_MONITOREXIT, OP_ALOAD_2, OP_ATHROW,
			OP_ASTORE_2, OP_ALOAD_1, OP_MONITOREXIT, OP_ALOAD_2, OP_ATHROW,
		}
		table := []*ExceptionTableEntry{
			{StartPc: 4, EndPc: 6, HandlerPc: 11},
			{StartPc: 11, EndPc: 14, HandlerPc: 11},
			{StartPc: 8, EndPc: 10, HandlerPc: 16},
			{StartPc: 16, EndPc: 19, HandlerPc: 16},
		}
		got := buildMonitorDecompiler(t, code, table, false).originalMonitorOwners()
		if len(got) != 6 {
			t.Fatalf("got %d entries, want 6: %v", len(got), got)
		}
		want := map[uint16]int{3: 3, 5: 3, 13: 3, 7: 7, 9: 7, 18: 7}
		for op, owner := range got {
			if want[op.CurrentOffset] != owner {
				t.Fatalf("pc %d owner = %d, want %d", op.CurrentOffset, owner, want[op.CurrentOffset])
			}
		}
	})

	t.Run("immutable_parameter_lock_and_overwrite_rejection", func(t *testing.T) {
		// Parameter slot 0 locked directly without dup/astore.
		code := []byte{
			OP_ALOAD_0, OP_MONITORENTER,
			OP_ALOAD_0, OP_MONITOREXIT, OP_RETURN,
			OP_ASTORE_1, OP_ALOAD_0, OP_MONITOREXIT, OP_ALOAD_1, OP_ATHROW,
		}
		table := []*ExceptionTableEntry{
			{StartPc: 2, EndPc: 4, HandlerPc: 5},
			{StartPc: 5, EndPc: 8, HandlerPc: 5},
		}
		got := buildMonitorDecompiler(t, code, table, false).originalMonitorOwners()
		if len(got) != 3 {
			t.Fatalf("parameter lock got %d entries, want 3: %v", len(got), got)
		}

		// Overwriting slot 0 while held must be rejected.
		overwrite := []byte{
			OP_ALOAD_0, OP_MONITORENTER,
			OP_ACONST_NULL, OP_ASTORE_0,
			OP_ALOAD_0, OP_MONITOREXIT, OP_RETURN,
			OP_ASTORE_1, OP_ALOAD_0, OP_MONITOREXIT, OP_ALOAD_1, OP_ATHROW,
		}
		owTable := []*ExceptionTableEntry{
			{StartPc: 2, EndPc: 6, HandlerPc: 7},
			{StartPc: 7, EndPc: 10, HandlerPc: 7},
		}
		if bad := buildMonitorDecompiler(t, overwrite, owTable, true).originalMonitorOwners(); len(bad) != 0 {
			t.Fatalf("lock overwrite while held was admitted: %v", bad)
		}
	})
}

func TestDispatchAllocationEscapeAndStatementMentionGuards(t *testing.T) {
	objType := types.NewJavaClass("java.lang.Object")
	alloc := values.NewNewExpression(objType)
	h1 := values.NewJavaRef(utils.NewRootVariableId(), nil, objType)
	h2 := values.NewJavaRef(utils.NewRootVariableId(), nil, objType)
	other := values.NewJavaRef(utils.NewRootVariableId(), nil, objType)
	holders := []*values.JavaRef{h1, h2}

	if !allocationEscapesIntoValues([]values.JavaValue{alloc}, alloc, holders) {
		t.Fatal("direct NewExpression must be reported as escaping")
	}
	if !allocationEscapesIntoValues([]values.JavaValue{values.NewSlotValue(h2, objType)}, alloc, holders) {
		t.Fatal("closure holder ref wrapped in SlotValue must be reported as escaping")
	}
	if allocationEscapesIntoValues([]values.JavaValue{other}, alloc, holders) {
		t.Fatal("unrelated ref must not be reported as escaping")
	}
	if !statementMentionsAllocation(statements.NewAssignStatement(other, h1, false), alloc, holders) {
		t.Fatal("assignment reading holder ref must mention allocation")
	}
	if statementMentionsAllocation(statements.NewAssignStatement(other, values.JavaNull, false), alloc, holders) {
		t.Fatal("unrelated assignment must not mention allocation")
	}
	// Unknown custom statement must fail closed.
	if !statementMentionsAllocation(&statements.CustomStatement{}, alloc, holders) {
		t.Fatal("opaque custom statement must fail closed")
	}
}
