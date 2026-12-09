package ssalower

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
)

type countingWork uint64

func (c *countingWork) Charge(n uint64) error {
	*c += countingWork(n)
	return nil
}

func TestLongtailWave2BitsetLivenessAndFastPaths(t *testing.T) {
	t.Run("sequentialize_0_and_1_copy_work_and_moves", func(t *testing.T) {
		var w0 countingWork
		m0, err := sequentializeChecked(nil, nil, &w0)
		if err != nil || len(m0) != 0 || w0 != 0 {
			t.Fatalf("0-copy: moves=%+v work=%d err=%v", m0, w0, err)
		}
		var wSelf countingWork
		mSelf, err := sequentializeChecked([]Copy{{Dst: 3, Src: 3}}, nil, &wSelf)
		if err != nil || len(mSelf) != 0 || wSelf != 5 {
			t.Fatalf("1-self-copy: moves=%+v work=%d err=%v", mSelf, wSelf, err)
		}
		var wOne countingWork
		mOne, err := sequentializeChecked([]Copy{{Dst: 4, Src: 2}}, nil, &wOne)
		if err != nil || len(mOne) != 1 || mOne[0] != (Move{Dst: 4, Src: 2}) || wOne != 9 {
			t.Fatalf("1-copy: moves=%+v work=%d err=%v", mOne, wOne, err)
		}
	})

	t.Run("exception_plan_duplicate_edge_unsorted_fallback", func(t *testing.T) {
		e1 := methodir.Edge{ID: methodir.EdgeID{From: 5, To: 10, Kind: core.EdgeFallthrough}, From: 5, To: 10, Kind: core.EdgeFallthrough}
		e2 := methodir.Edge{ID: methodir.EdgeID{From: 1, To: 2, Kind: core.EdgeTaken}, From: 1, To: 2, Kind: core.EdgeTaken}
		fn := &ssabuild.Function{
			IR: &methodir.MethodIR{
				Edges: []methodir.Edge{e1, e2, e1}, // unsorted with duplicate
			},
			EdgeStates: map[methodir.EdgeID]ssabuild.EdgeState{},
		}
		if _, err := exceptionPlanWithPhis(fn, nil, nil, 100, nil, nil); err == nil || !strings.Contains(err.Error(), "duplicate edge") {
			t.Fatalf("expected duplicate edge error on unsorted edges, got %v", err)
		}
	})

	t.Run("multiword_bitset_liveness", func(t *testing.T) {
		// Diamond with 70 local phis on compact slots 1..70 exercises multi-word
		// copy-var bitsets (copyWords >= 2 and copyLastMask) well within budget.
		var buf bytes.Buffer
		emitStore := func(slot byte) { buf.Write([]byte{core.OP_ISTORE, slot}) }
		emitLoad := func(slot byte) { buf.Write([]byte{core.OP_ILOAD, slot}) }
		buf.WriteByte(core.OP_ILOAD_0)
		ifeqPos := buf.Len()
		buf.Write([]byte{core.OP_IFEQ, 0, 0})
		for s := byte(1); s <= 70; s++ {
			buf.WriteByte(core.OP_ICONST_1)
			emitStore(s)
		}
		gotoPos := buf.Len()
		buf.Write([]byte{core.OP_GOTO, 0, 0})
		elsePos := buf.Len()
		for s := byte(1); s <= 70; s++ {
			buf.WriteByte(core.OP_ICONST_2)
			emitStore(s)
		}
		joinPos := buf.Len()
		emitLoad(1)
		for s := byte(2); s <= 70; s++ {
			emitLoad(s)
			buf.WriteByte(core.OP_IADD)
		}
		buf.WriteByte(core.OP_IRETURN)

		code := buf.Bytes()
		binary.BigEndian.PutUint16(code[ifeqPos+1:ifeqPos+3], uint16(elsePos-ifeqPos))
		binary.BigEndian.PutUint16(code[gotoPos+1:gotoPos+3], uint16(joinPos-gotoPos))

		fn, low := ssaDestroy(t, code, "(I)I", nil)
		if len(fn.Phis) < 70 {
			t.Fatalf("expected >=70 phis for multi-word bitset test, got %d", len(fn.Phis))
		}
		p := coalesced(t, low)
		if len(p.Webs) == 0 {
			t.Fatal("expected non-empty coalesced webs")
		}
	})

	t.Run("sparse_slot_above_512_liveness", func(t *testing.T) {
		// Accessing slots 600 (dead) and 601 (live) exercises the sparse
		// slotBitMap fallback when maxSlot > 512.
		var buf bytes.Buffer
		emitWideStore := func(slot uint16) {
			buf.WriteByte(core.OP_WIDE)
			buf.WriteByte(core.OP_ISTORE)
			_ = binary.Write(&buf, binary.BigEndian, slot)
		}
		emitWideLoad := func(slot uint16) {
			buf.WriteByte(core.OP_WIDE)
			buf.WriteByte(core.OP_ILOAD)
			_ = binary.Write(&buf, binary.BigEndian, slot)
		}
		buf.WriteByte(core.OP_ICONST_0)
		deadStorePC := uint16(buf.Len())
		emitWideStore(600)
		buf.WriteByte(core.OP_ICONST_1)
		liveStorePC := uint16(buf.Len())
		emitWideStore(601)
		emitWideLoad(601)
		buf.WriteByte(core.OP_IRETURN)

		_, low := ssaDestroy(t, buf.Bytes(), "()I", nil)
		p := coalesced(t, low)
		if !p.IsDeadLocalStore(deadStorePC) {
			t.Fatalf("expected sparse slot 600 store at PC %d to be dead", deadStorePC)
		}
		if p.IsDeadLocalStore(liveStorePC) {
			t.Fatalf("expected sparse slot 601 store at PC %d to be live", liveStorePC)
		}
	})
}
