package rewriter

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestSwitchCompletionRequiresItsOwnBreak(t *testing.T) {
	br := statements.NewSourceTransferStatement("break", "")
	ret := statements.NewReturnStatement(nil)
	truth := values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))
	inner := statements.NewSwitchStatement(values.JavaNull, []*statements.CaseItem{{IsDefault: true, Body: []statements.Statement{br}}})
	loop := statements.NewDoWhileStatement(truth, []statements.Statement{br})
	conditional := statements.NewIfStatement(values.JavaNull, []statements.Statement{br}, nil)
	for _, tc := range []struct {
		name string
		body []statements.Statement
		want bool
	}{
		{"own break", []statements.Statement{br}, true},
		{"conditional own break before return", []statements.Statement{conditional, ret}, true},
		{"inner switch break before return", []statements.Statement{inner, ret}, false},
		{"inner loop break before return", []statements.Statement{loop, ret}, false},
		{"loop then own break", []statements.Statement{loop, br}, true},
		{"switch then own break", []statements.Statement{inner, br}, true},
		{"labelled outer break", []statements.Statement{statements.NewSourceTransferStatement("break", "OUTER")}, false},
		{"labelled outer continue", []statements.Statement{statements.NewSourceTransferStatement("continue", "OUTER")}, false},
		{"unreachable own break", []statements.Statement{ret, br}, false},
		{"last inner switch falls out", []statements.Statement{inner}, true},
		{"empty default", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sw := statements.NewSwitchStatement(values.JavaNull, []*statements.CaseItem{{IsDefault: true, Body: tc.body}})
			if got := switchCompletesNormally(sw); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

func TestSwitchCompletionTracksLabelledBreakAndRetarget(t *testing.T) {
	ret := statements.NewReturnStatement(nil)
	brOuter := statements.NewSourceTransferStatement("break", "SWITCH_1")
	brOther := statements.NewSourceTransferStatement("break", "SWITCH_2")
	innerHit := statements.NewSwitchStatement(values.JavaNull, []*statements.CaseItem{
		{IntValue: 1, Body: []statements.Statement{brOuter}},
		{IsDefault: true, Body: []statements.Statement{ret}},
	})
	outer := statements.NewSwitchStatement(values.JavaNull, []*statements.CaseItem{
		{IsDefault: true, Body: []statements.Statement{innerHit, ret}},
	})
	outer.Label = "SWITCH_1"
	if !switchCompletesNormally(outer) {
		t.Fatal("labelled break targeting outer switch from nested switch must complete outer switch normally")
	}

	innerMiss := statements.NewSwitchStatement(values.JavaNull, []*statements.CaseItem{
		{IntValue: 1, Body: []statements.Statement{brOther}},
		{IsDefault: true, Body: []statements.Statement{ret}},
	})
	outerMiss := statements.NewSwitchStatement(values.JavaNull, []*statements.CaseItem{
		{IsDefault: true, Body: []statements.Statement{innerMiss, ret}},
	})
	outerMiss.Label = "SWITCH_1"
	if switchCompletesNormally(outerMiss) {
		t.Fatal("labelled break targeting a different switch must not complete outer switch normally")
	}

	owner, exit, local := core.NewNode(outer), core.NewNode(ret), core.NewNode(innerMiss)
	manager := &RewriteManager{switchBreaks: map[*statements.CustomStatement]switchBreakEdge{
		brOuter: {owner: owner, destination: exit}, brOther: {owner: owner, destination: local},
	}}
	loop := &statements.DoWhileStatement{Label: "LOOP_9"}
	manager.bindSwitchLoopExits(loop, func(n *core.Node) bool { return n == owner }, []*core.Node{exit})
	if _, label, _ := brOther.SourceTransferProtocol(); label != "SWITCH_2" {
		t.Fatalf("switch-local break rebound to %s", label)
	}
	kind, target, ok := brOuter.SourceTransferProtocol()
	if !ok || kind != "break" || target != "LOOP_9" {
		t.Fatalf("expected nested break retargeted to LOOP_9, got (%q, %q, %v)", kind, target, ok)
	}
}
