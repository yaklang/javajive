package dexparser

import (
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

func TestParseDebugStreamSharedPositionCacheAndOutOfRangeClamping(t *testing.T) {
	// Shared pc-to-pc position-only debug stream with 5 entries at addresses 0, 1, 2, 3, 4.
	// special opcode = dbgFirstSpecial + addressDelta*15 + (lineDelta + 4).
	// addr+0, line+0 -> 0x0a + 4 = 14
	// addr+1, line+1 -> 0x0a + 15 + 5 = 30
	shared := []byte{
		1,  // line_start = 1
		1,  // parameters_size = 1
		0,  // param 0 name = NO_INDEX
		14, // addr=0, line=1
		30, // addr=1, line=2
		30, // addr=2, line=3
		30, // addr=3, line=4
		30, // addr=4, line=5
		dbgEndSequence,
	}
	p := &parser{data: shared, file: &model.File{}}

	// First method has insnsSize=2: must receive ONLY addresses <= 2 (0, 1, 2) and zero duplicates.
	infoSmall, err := p.parseDebugStream(0, 2, 4, 1)
	if err != nil {
		t.Fatalf("parseDebugStream(small) error = %v", err)
	}
	if len(p.debugPosCache) != 1 {
		t.Fatalf("debugPosCache size = %d, want 1", len(p.debugPosCache))
	}
	if len(infoSmall.Positions) != 3 {
		t.Fatalf("small positions = %+v, want 3 entries (addrs 0..2)", infoSmall.Positions)
	}
	for i, wantAddr := range []uint32{0, 1, 2} {
		if infoSmall.Positions[i].Address != wantAddr || infoSmall.Positions[i].Line != wantAddr+1 {
			t.Fatalf("small pos[%d] = %+v, want addr=%d line=%d", i, infoSmall.Positions[i], wantAddr, wantAddr+1)
		}
	}

	// Second method sharing offset 0 with insnsSize=10: must serve all 5 positions from cache.
	infoLarge, err := p.parseDebugStream(0, 10, 4, 1)
	if err != nil {
		t.Fatalf("parseDebugStream(large) error = %v", err)
	}
	if len(infoLarge.Positions) != 5 {
		t.Fatalf("large positions = %+v, want 5 entries (addrs 0..4)", infoLarge.Positions)
	}

	// Cache hit must still reject parameter_count > declaredParameters.
	if _, err := p.parseDebugStream(0, 10, 4, 0); err == nil {
		t.Fatal("expected cache hit with declaredParameters=0 < parameters_size=1 to fail")
	}

	// Direct local-bearing stream must also stop appending once address passes insnsSize.
	withLocals := []byte{
		1, 0,
		dbgStartLocal, 0, 0, 0,
		14, // addr=0, line=1
		30, // addr=1, line=2
		30, // addr=2 > insnsSize=1 -> out of range, must NOT append duplicate
		30, // addr=3 > insnsSize=1 -> out of range, must NOT append duplicate
		dbgEndSequence,
	}
	p2 := &parser{data: withLocals, file: &model.File{}}
	infoDirect, err := p2.parseDebugStream(0, 1, 2, 0)
	if err != nil {
		t.Fatalf("parseDebugStream(direct) error = %v", err)
	}
	if len(infoDirect.Positions) != 2 {
		t.Fatalf("direct positions = %+v, want 2 entries without out-of-range duplicates", infoDirect.Positions)
	}
}
