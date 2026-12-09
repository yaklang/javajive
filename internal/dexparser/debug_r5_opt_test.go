package dexparser

import (
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

func TestParseDebugStreamLazyLocalAllocation(t *testing.T) {
	// Position-only debug stream (no DBG_START_LOCAL): info.Locals must stay nil
	// while positions decode identically.
	posOnly := []byte{
		10,              // line_start = 10
		0,               // parameters_size = 0
		dbgFirstSpecial, // special opcode advancing line/pc
		dbgFirstSpecial + 15,
		dbgEndSequence,
	}
	p := &parser{data: posOnly, file: &model.File{}}
	info, err := p.parseDebugStream(0, 16, 32, 0)
	if err != nil {
		t.Fatalf("parseDebugStream(posOnly) error = %v", err)
	}
	if info.Locals != nil {
		t.Fatalf("expected nil info.Locals for position-only stream, got len=%d cap=%d", len(info.Locals), cap(info.Locals))
	}
	if len(info.Positions) != 2 {
		t.Fatalf("position count = %d, want 2", len(info.Positions))
	}

	// Stream with DBG_START_LOCAL + DBG_END_LOCAL + DBG_RESTART_LOCAL must
	// lazily initialize maps/locals and preserve exact ranges.
	withLocals := []byte{
		1, 0,
		dbgStartLocal, 0, 0, 0,
		dbgAdvancePC, 2,
		dbgEndLocal, 0,
		dbgAdvancePC, 1,
		dbgRestartLocal, 0,
		dbgAdvancePC, 2,
		dbgEndSequence,
	}
	p2 := &parser{data: withLocals, file: &model.File{}}
	info2, err := p2.parseDebugStream(0, 16, 4, 0)
	if err != nil {
		t.Fatalf("parseDebugStream(withLocals) error = %v", err)
	}
	if len(info2.Locals) != 2 {
		t.Fatalf("local count = %d, want 2", len(info2.Locals))
	}
	if info2.Locals[0].Start != 0 || info2.Locals[0].End != 2 || info2.Locals[1].Start != 3 || info2.Locals[1].End != 5 {
		t.Fatalf("unexpected local ranges: %+v", info2.Locals)
	}
}
