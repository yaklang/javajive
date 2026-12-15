package ssabuild

import (
	"slices"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestRPOOrderConvergenceAndFrontierHighPruning(t *testing.T) {
	t.Run("frontier-high-pruned-on-refcount-zero", func(t *testing.T) {
		mem := newRetainedMemory(DefaultMaxRetainedBytes, nil)
		fh := make(map[*Origin]int)
		mem.frontierHigh = fh

		s1 := make([]Origin, 2, 6)
		s1[0] = Origin{Kind: OriginParam, Slot: 0}
		s1[1] = Origin{Kind: OriginInstr, PC: 1}
		s2 := make([]Origin, 2, 6)
		s2[0] = Origin{Kind: OriginParam, Slot: 0}
		s2[1] = Origin{Kind: OriginInstr, PC: 2}

		fh[&s1[0]] = 2
		fh[&s2[0]] = 2

		// Install two references to s1.
		_ = mem.replaceOrigins(nil, s1)
		_ = mem.replaceOrigins(nil, s1[:1])
		if _, ok := fh[&s1[0]]; !ok {
			t.Fatal("frontierHigh lost entry while still referenced")
		}

		// Drop first reference to s1 -> refcount still 1, must stay in frontierHigh.
		_ = mem.replaceOrigins(s1, s2)
		if _, ok := fh[&s1[0]]; !ok {
			t.Fatal("frontierHigh pruned entry prematurely while refcount == 1")
		}

		// Drop final reference to s1 -> refcount hits 0, must be deleted immediately.
		_ = mem.replaceOrigins(s1[:1], s2)
		if _, ok := fh[&s1[0]]; ok {
			t.Fatal("frontierHigh leaked freed backing pointer after refcount reached 0")
		}
		if _, ok := fh[&s2[0]]; !ok {
			t.Fatal("live backing pointer s2 was unexpectedly deleted from frontierHigh")
		}
	})

	t.Run("rpo-matches-lifo-and-shuffle-with-minimal-work", func(t *testing.T) {
		// Sequential diamonds followed by a counting loop:
		//   0: iload_0
		//   1: ifeq 9
		//   4: iconst_1
		//   5: istore_1
		//   6: goto 11
		//   9: iconst_2
		//  10: istore_1
		//  11: iload_0
		//  12: ifge 20
		//  15: iconst_3
		//  16: istore_2
		//  17: goto 22
		//  20: iconst_4
		//  21: istore_2
		//  22: iload_1
		//  23: iload_2
		//  24: iadd
		//  25: istore_1
		//  26: iinc 0, -1
		//  29: iload_0
		//  30: ifgt 22
		//  33: iload_1
		//  34: ireturn
		code := []byte{
			core.OP_ILOAD_0,
			core.OP_IFEQ, 0, 8,
			core.OP_ICONST_1,
			core.OP_ISTORE_1,
			core.OP_GOTO, 0, 5,
			core.OP_ICONST_2,
			core.OP_ISTORE_1,
			core.OP_ILOAD_0,
			core.OP_IFGE, 0, 8,
			core.OP_ICONST_3,
			core.OP_ISTORE_2,
			core.OP_GOTO, 0, 5,
			core.OP_ICONST_4,
			core.OP_ISTORE_2,
			core.OP_ILOAD_1,
			core.OP_ILOAD_2,
			core.OP_IADD,
			core.OP_ISTORE_1,
			core.OP_IINC, 0, 0xff,
			core.OP_ILOAD_0,
			core.OP_IFGT, 0xff, 0xf8,
			core.OP_ILOAD_1,
			core.OP_IRETURN,
		}
		ir := irOf(t, code, "(I)I", nil)
		ir.Limits = core.CodeLimits{Present: true, MaxLocals: 16, MaxStack: 4}

		fnRPO, err := Build(ir, Options{})
		if err != nil {
			t.Fatalf("Build(RPO): %v", err)
		}
		fnLIFO, err := Build(ir, Options{LIFO: true})
		if err != nil {
			t.Fatalf("Build(LIFO): %v", err)
		}
		fnShuf, err := Build(ir, Options{Shuffle: true, ShuffleSeed: 7})
		if err != nil {
			t.Fatalf("Build(Shuffle): %v", err)
		}

		for name, other := range map[string]*Function{"LIFO": fnLIFO, "Shuffle": fnShuf} {
			if len(fnRPO.Phis) != len(other.Phis) {
				t.Fatalf("RPO vs %s phi count mismatch: %d vs %d", name, len(fnRPO.Phis), len(other.Phis))
			}
			for i := range fnRPO.Phis {
				a, b := fnRPO.Phis[i], other.Phis[i]
				if a.ID != b.ID || a.Block != b.Block || a.Slot != b.Slot || !a.Type.Equal(b.Type) || !slices.Equal(a.Operands, b.Operands) {
					t.Fatalf("RPO vs %s phi[%d] mismatch:\n  rpo=%+v\n  oth=%+v", name, i, a, b)
				}
			}
			if len(fnRPO.Instructions) != len(other.Instructions) {
				t.Fatalf("RPO vs %s instr count mismatch: %d vs %d", name, len(fnRPO.Instructions), len(other.Instructions))
			}
			for i := range fnRPO.Instructions {
				a, b := fnRPO.Instructions[i], other.Instructions[i]
				if a.PC != b.PC || !slices.Equal(a.UseIDs, b.UseIDs) || !slices.Equal(a.ResultIDs, b.ResultIDs) || !slices.Equal(a.BeforeOrigins, b.BeforeOrigins) {
					t.Fatalf("RPO vs %s instr[%d] pc=%d mismatch", name, i, a.PC)
				}
			}
		}
		if fnRPO.Work > fnLIFO.Work {
			t.Fatalf("expected RPO work (%d) <= LIFO work (%d)", fnRPO.Work, fnLIFO.Work)
		}
	})
}
