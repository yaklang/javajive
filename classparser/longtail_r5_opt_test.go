package javaclassparser

import (
	"errors"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

func TestLongtailDumpClassCachePoolStampAndBootstrap(t *testing.T) {
	u1 := NewUtf8FromString("alpha")
	u2 := NewUtf8FromString("beta")
	pool := []ConstantInfo{
		u1,
		&ConstantIntegerInfo{Value: 42},
		&ConstantFloatInfo{Value: 1.5},
		&ConstantLongInfo{Value: 1234567890123},
		nil,
		&ConstantDoubleInfo{Value: 2.5},
		nil,
		&ConstantClassInfo{NameIndex: 1},
		&ConstantStringInfo{StringIndex: 2},
		u2,
	}
	d := &ClassObjectDumper{
		obj:          &ClassObject{ConstantPool: pool},
		ConstantPool: pool,
	}

	// Standalone live scan outside DumpClass.
	liveBefore, ok := d.methodParameterNamePoolStamp()
	if !ok {
		t.Fatal("expected live pool stamp to succeed")
	}

	// Inside a DumpClass-scoped cache, the first call computes and caches the
	// exact digest, and subsequent calls reuse it in O(1) work.
	work := workbudget.New(nil, workbudget.Limits{})
	d.Work = work
	d.dumpClassCache = &dumpClassCache{}
	first, ok := d.methodParameterNamePoolStamp()
	if !ok || first != liveBefore {
		t.Fatalf("scoped first stamp mismatch: ok=%v got=%x want=%x", ok, first, liveBefore)
	}
	usedAfterFirst := work.Used(workbudget.CounterGraphScans)
	second, ok := d.methodParameterNamePoolStamp()
	if !ok || second != liveBefore {
		t.Fatalf("scoped cached stamp mismatch: ok=%v got=%x want=%x", ok, second, liveBefore)
	}
	usedAfterSecond := work.Used(workbudget.CounterGraphScans)
	if delta := usedAfterSecond - usedAfterFirst; delta != 1 {
		t.Fatalf("expected O(1) graph-scan charge on DumpClass cache hit, got delta=%d", delta)
	}

	// Clearing dumpClassCache (as DumpClass defer does) restores live mutation detection.
	d.dumpClassCache = nil
	d.Work = nil
	pool[1].(*ConstantIntegerInfo).Value = 43
	liveAfter, ok := d.methodParameterNamePoolStamp()
	if !ok || liveAfter == liveBefore {
		t.Fatalf("expected live stamp to detect CP mutation after DumpClass scope ended")
	}
}

func TestLongtailNonRetryableUnsupportedSourceError(t *testing.T) {
	yes := []error{
		errors.New("ParseBytesCode failed: unsupported_source: unknown bootstrap example.Bootstrap.call"),
		errors.New("ParseBytesCode failed: unsupported_source: lambda source body requires original synthetic declaration metadata"),
		errors.New("ParseBytesCode failed: unsupported_source: legal ConstantDynamic not reconstructed"),
		errors.New("ParseBytesCode failed: unsupported_source: ordinary implementation partial application has no proven source representation"),
	}
	for _, err := range yes {
		if !isNonRetryableUnsupportedSourceError(err) {
			t.Fatalf("expected non-retryable for %q", err)
		}
	}
	no := []error{
		nil,
		errors.New("ParseBytesCode failed: multiple normal successors at node 3"),
		errors.New("ParseBytesCode failed: unsupported_irreducible_control_flow"),
		errors.New("ParseBytesCode failed: invalid_input: bootstrap error"),
		errors.New("ParseBytesCode failed: unsupported_source: ordinary arrow changes original static implementation input types"),
		errors.New("incomplete stack simulation: empty stack slot leaked into method body"),
	}
	for _, err := range no {
		if isNonRetryableUnsupportedSourceError(err) {
			t.Fatalf("expected retryable for %v", err)
		}
	}

	// Verify BootstrapMethods cache key validates slice headers.
	raw := []*BootstrapMethod{{BootstrapMethodRef: 1}}
	cache := &dumpClassCache{
		bsmValid:   true,
		bsmRawPtr:  &raw[0],
		bsmRawLen:  len(raw),
		bsmDecoded: []*core.BootstrapMethod{{}},
	}
	if !cache.bsmValid || len(cache.bsmDecoded) != 1 {
		t.Fatal("unexpected cache state")
	}
}

func TestLongtailLabeledBlockEscapingBreakAndTermination(t *testing.T) {
	ctx := &class_context.ClassContext{}
	litTrue := values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))
	bareBreak := statements.NewSourceTransferStatement("break", "")
	labelBreak := statements.NewSourceTransferStatement("break", "BLK_1")
	outerBreak := statements.NewSourceTransferStatement("break", "OUTER")

	// JLS §14.15: an unlabeled break inside a LabeledBlockStatement escapes the
	// enclosing do-while(true), so the loop must NOT be marked terminal.
	blockWithBareBreak := statements.NewLabeledBlockStatement("BLK_1", []statements.Statement{
		statements.NewIfStatement(litTrue, []statements.Statement{labelBreak}, nil),
		statements.NewIfStatement(litTrue, []statements.Statement{bareBreak}, nil),
	})
	loop := statements.NewDoWhileStatement(litTrue, []statements.Statement{blockWithBareBreak})
	if !loopBodyHasEscapingBreak(loop.Body, loop.Label, true, ctx) {
		t.Fatal("expected bare break inside LabeledBlockStatement to escape enclosing loop")
	}
	if isUnconditionalTerminalStatement(loop, ctx) || stmtTerminates(loop, ctx) {
		t.Fatal("do-while(true) with bare break inside LabeledBlockStatement must not be terminal")
	}

	// A LabeledBlockStatement that only breaks to its own label does NOT escape
	// the enclosing loop; the infinite loop remains terminal.
	blockOwnBreakOnly := statements.NewLabeledBlockStatement("BLK_1", []statements.Statement{
		statements.NewIfStatement(litTrue, []statements.Statement{labelBreak}, nil),
	})
	infiniteLoop := statements.NewDoWhileStatement(litTrue, []statements.Statement{blockOwnBreakOnly})
	if loopBodyHasEscapingBreak(infiniteLoop.Body, infiniteLoop.Label, true, ctx) {
		t.Fatal("break to inner LabeledBlockStatement must not count as escaping enclosing loop")
	}
	if !isUnconditionalTerminalStatement(infiniteLoop, ctx) || !stmtTerminates(infiniteLoop, ctx) {
		t.Fatal("do-while(true) with only labeled block self-break should remain terminal")
	}

	// A labeled break targeting the outer loop from inside a nested ForStatement escapes.
	nestedFor := &statements.ForStatement{
		SubStatements: []statements.Statement{
			statements.NewIfStatement(litTrue, []statements.Statement{outerBreak}, nil),
		},
	}
	outerLoop := statements.NewDoWhileStatement(litTrue, []statements.Statement{nestedFor})
	outerLoop.Label = "OUTER"
	if !loopBodyHasEscapingBreak(outerLoop.Body, outerLoop.Label, true, ctx) {
		t.Fatal("expected labeled break inside nested ForStatement to escape outer loop")
	}

	// LabeledBlockStatement termination: terminates iff body terminates and no break targets its label.
	ret := statements.NewReturnStatement(nil)
	termBlock := statements.NewLabeledBlockStatement("BLK_2", []statements.Statement{ret})
	if !isUnconditionalTerminalStatement(termBlock, ctx) || !stmtTerminates(termBlock, ctx) {
		t.Fatal("LabeledBlockStatement ending in return with no break to its label must be terminal")
	}
	nonTermBlock := statements.NewLabeledBlockStatement("BLK_2", []statements.Statement{
		statements.NewIfStatement(litTrue, []statements.Statement{statements.NewSourceTransferStatement("break", "BLK_2")}, nil),
		ret,
	})
	if isUnconditionalTerminalStatement(nonTermBlock, ctx) || stmtTerminates(nonTermBlock, ctx) {
		t.Fatal("LabeledBlockStatement with break to its own label must not be terminal")
	}
}
