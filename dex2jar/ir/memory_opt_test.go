package ir

import (
	"reflect"
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

func TestIRMethodReleaseReuseSelfLoopAndDecodeInto(t *testing.T) {
	// Single-block self-loop (nop; goto -1 -> addr 0) must keep its 0 -> 0 CFG edge even with 1 block.
	selfLoop := fixture([]uint16{0x0000, 0xff28}, 1, 0, model.Proto{ReturnType: "V"}, dexAccessStatic)
	m, err := Build(selfLoop)
	if err != nil {
		t.Fatalf("Build(self-loop): %v", err)
	}
	if len(m.Blocks) != 1 || len(m.Blocks[0].Successors) != 1 || m.Blocks[0].Successors[0] != 0 || len(m.Blocks[0].Predecessors) != 1 || m.Blocks[0].Predecessors[0] != 0 {
		t.Fatalf("self-loop CFG edges lost: %+v", m.Blocks)
	}
	m.Release()

	// Straight-line + branch reuse across Release() must produce identical EffectsAt & Block.Entry.
	code := []uint16{
		0x0012,         // const/4 v0, 0
		0x0038, 0x0004, // if-eqz v0, +4
		0x1012, // const/4 v0, 1
		0x000f, // return v0
		0x2012, // const/4 v0, 2
		0x000f, // return v0
	}
	in := fixture(code, 1, 0, model.Proto{ReturnType: "I"}, dexAccessStatic)
	var firstEntries [][]Category
	for iter := 0; iter < 6; iter++ {
		built, err := Build(in)
		if err != nil {
			t.Fatalf("iter %d Build: %v", iter, err)
		}
		var entries [][]Category
		for bi := range built.Blocks {
			cp := append([]Category(nil), built.Blocks[bi].Entry...)
			entries = append(entries, cp)
		}
		if iter == 0 {
			firstEntries = entries
		} else if !reflect.DeepEqual(entries, firstEntries) {
			t.Fatalf("iter %d Block.Entry mismatch after pool reuse: got %+v want %+v", iter, entries, firstEntries)
		}
		for i := range built.Instructions {
			u1, d1 := built.EffectsAt(i)
			u2, d2 := InstructionEffects(built.Instructions[i])
			if !reflect.DeepEqual(u1, u2) || !reflect.DeepEqual(d1, d2) {
				t.Fatalf("ins %d EffectsAt=(%v,%v) != InstructionEffects=(%v,%v)", i, u1, d1, u2, d2)
			}
		}
		built.Release()
	}

	// Verify DecodeInto reuses backing slices cleanly across different code items.
	var insnBuf []Instruction
	var regBuf []uint16
	for iter := 0; iter < 4; iter++ {
		var decErr error
		insnBuf, regBuf, decErr = DecodeInto(in.Method.Code, Context{Entry: "classes.dex"}, insnBuf, regBuf)
		if decErr != nil || len(insnBuf) != 6 {
			t.Fatalf("DecodeInto iter %d: len=%d err=%v", iter, len(insnBuf), decErr)
		}
	}
}
