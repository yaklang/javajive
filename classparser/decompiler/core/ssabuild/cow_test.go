package ssabuild

import (
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
)

func TestTransferOriginsSharesUnchangedPrefixes(t *testing.T) {
	f := frametransfer.NewFrame(1600)
	locals := ParameterOrigins(f)
	if n := testing.AllocsPerRun(20, func() {
		out, _, err := TransferOrigins(locals, f, f, methodir.Instr{Opcode: core.OP_NOP})
		if err != nil || &out[0] != &locals[0] {
			t.Fatalf("empty stack transfer: %v", err)
		}
	}); n != 0 {
		t.Fatalf("unchanged origins allocated %v times", n)
	}
	top := Origin{Kind: OriginInstr, PC: 9}
	before := append(slices.Clone(locals), top)
	stacked := f.ShareClone()
	stacked.Stack = []frametransfer.Type{frametransfer.T(frametransfer.Int)}
	out, record, err := TransferOrigins(before, stacked, f, methodir.Instr{Opcode: core.OP_PUTSTATIC, Desc: "I"})
	if err != nil || &out[0] != &before[0] || !slices.Equal(out, locals) || !slices.Equal(record.Uses, []Origin{top}) {
		t.Fatalf("pop did not preserve the prefix and operand: %v", err)
	}
}

func TestSolverSnapshotsIsolateLocalWrites(t *testing.T) {
	code := []byte{core.OP_ICONST_1, core.OP_ISTORE_0, core.OP_IINC, 0, 1, core.OP_ILOAD_0,
		core.OP_ICONST_1, core.OP_IDIV, core.OP_POP, core.OP_RETURN, core.OP_POP, core.OP_RETURN}
	fn := ssaOf(t, irOf(t, code, "()V", []*core.ExceptionTableEntry{{StartPc: 7, EndPc: 8, HandlerPc: 10}}))
	var snapshots []frametransfer.Frame
	for _, r := range fn.Instructions {
		snapshots = append(snapshots, r.Before)
		if r.PC == 2 && r.Before.Locals[0] != frametransfer.IntConst(1) {
			t.Fatal("iinc overwrote its own input")
		}
	}
	for _, b := range fn.Blocks {
		snapshots = append(snapshots, b.In, b.Out)
	}
	for id, e := range fn.EdgeStates {
		if id.Kind == core.EdgeException && e.Frame.Locals[0] != frametransfer.IntConst(2) {
			t.Fatal("incorrect local at throwing instruction")
		}
		snapshots = append(snapshots, e.Frame)
	}
	for i, f := range snapshots {
		saved := make([]frametransfer.Type, len(snapshots))
		for j, other := range snapshots {
			saved[j] = other.Locals[0]
		}
		if err := f.StoreLocal(0, frametransfer.IntConst(99)); err != nil {
			t.Fatal(err)
		}
		for j, other := range snapshots {
			if i != j && other.Locals[0] != saved[j] {
				t.Fatalf("write to snapshot %d changed snapshot %d", i, j)
			}
		}
	}
}

func TestPhiRewriteOfSharedOriginPrefixes(t *testing.T) {
	phi := Origin{Kind: OriginPhi}
	param := Origin{Kind: OriginParam, Slot: 3}
	shared := []Origin{phi, param, phi}
	original := slices.Clone(shared)
	edge := methodir.EdgeID{Kind: core.EdgeTaken}
	fn := &Function{
		Blocks:       []BlockFrame{{InOrig: shared[:1], OutOrig: shared}},
		Phis:         []Phi{{Slot: SlotKey{Local: true}, Operands: []PhiOperand{{Origin: param}}}},
		Instructions: []InstructionValues{{BeforeOrigins: shared, Uses: shared[1:2], Results: shared[2:]}},
		EdgeStates:   map[methodir.EdgeID]EdgeState{edge: {Origins: shared[:2]}},
	}
	if err := simplifyPhiCopies(fn, nil); err != nil {
		t.Fatal(err)
	}
	b, r := fn.Blocks[0], fn.Instructions[0]
	for _, tc := range []struct {
		field     string
		got, want []Origin
	}{
		{"in", b.InOrig, []Origin{param}}, {"out", b.OutOrig, []Origin{param, param, param}},
		{"before", r.BeforeOrigins, []Origin{param, param, param}}, {"uses", r.Uses, []Origin{param}},
		{"results", r.Results, []Origin{param}}, {"edge", fn.EdgeStates[edge].Origins, []Origin{param, param}},
	} {
		if !slices.Equal(tc.got, tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.field, tc.got, tc.want)
		}
	}
	if !slices.Equal(shared, original) || len(fn.Phis) != 0 {
		t.Fatal("rewrite changed an external snapshot or retained the copied phi")
	}
	if &r.Uses[0] != &shared[1] || &b.OutOrig[0] != &r.BeforeOrigins[0] {
		t.Fatal("rewrite lost sharing")
	}
}

type retainedProbe struct {
	LimitCounter
	err  error
	peak int64
}

func (c *retainedProbe) CheckAlloc(n int64) error {
	c.peak = max(c.peak, n)
	return c.err
}

func TestRetainedAllocationLimits(t *testing.T) {
	ir := irOf(t, []byte{core.OP_ICONST_1, core.OP_ISTORE_0, core.OP_RETURN}, "()V", nil)
	probe := &retainedProbe{}
	if _, err := Build(ir, Options{Counter: probe}); err != nil || probe.peak <= 96 {
		t.Fatalf("missing snapshot allocations: peak=%d err=%v", probe.peak, err)
	}
	if _, err := Build(ir, Options{MaxRetainedBytes: probe.peak}); err != nil {
		t.Fatalf("exact limit: %v", err)
	}
	if _, err := Build(ir, Options{MaxRetainedBytes: probe.peak - 1}); err == nil || !strings.HasPrefix(err.Error(), "work_limit: ssa retained bytes ") {
		t.Fatalf("wrong per-method limit: %v", err)
	}
	probe.err = errors.New("request allocation limit")
	if _, err := Build(ir, Options{Counter: probe, MaxRetainedBytes: 1}); err != probe.err {
		t.Fatalf("expected original request error before method limit, got %v", err)
	}
}

func TestRetainedAccountingReleasesReplacedArrays(t *testing.T) {
	probe := &retainedProbe{}
	m := newRetainedMemory(128, probe)
	shared := make([]Origin, 4)
	replace := func(old, next []Origin, want int64) {
		t.Helper()
		if err := m.replaceState(frametransfer.Frame{}, frametransfer.Frame{}, old, next); err != nil || m.bytes != want {
			t.Fatalf("retained=%d want=%d err=%v", m.bytes, want, err)
		}
	}
	replace(nil, shared, 128)
	replace(nil, shared[:2], 128)
	replace(shared, nil, 128)
	replace(shared[:2], shared[:0], 128)
	replace(shared[:0], make([]Origin, 2), 64)
	if probe.peak != 128 {
		t.Fatalf("wrong high water %d", probe.peak)
	}
}

func TestLargeFrameAllocation(t *testing.T) {
	// Repeated field stores, calls and forward branches. Protect the first
	// group with a catch-all handler that consumes the exception.
	var code []byte
	var endTry uint16
	for group := 0; group < 300; group++ {
		code = append(code, core.OP_LDC, 1)
		if group%8 == 1 {
			code = append(code, core.OP_IFEQ, 0, 6)
		} else {
			code = append(code, core.OP_PUTSTATIC, 0, 2)
		}
		calls := 8
		if group == 299 {
			calls -= 3 // normal return and the two handler instructions
		}
		for i := 0; i < calls; i++ {
			code = append(code, core.OP_INVOKESTATIC, 0, 3)
		}
		if group == 0 {
			endTry = uint16(len(code))
		}
	}
	code = append(code, core.OP_RETURN)
	handler := uint16(len(code))
	code = append(code, core.OP_POP, core.OP_RETURN)
	ir := irOf(t, code, "(I)V", []*core.ExceptionTableEntry{{StartPc: 0, EndPc: endTry, HandlerPc: handler}})
	ir.Limits = core.CodeLimits{Present: true, MaxLocals: 1600, MaxStack: 1}
	for i := range ir.Instrs {
		in := &ir.Instrs[i]
		switch in.Opcode {
		case core.OP_LDC:
			in.Const = methodir.Const{Kind: methodir.ConstInt, Int: 42}
		case core.OP_PUTSTATIC:
			in.Desc = "I"
		case core.OP_INVOKESTATIC:
			in.Desc = "()V"
		}
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn, err := Build(ir, Options{MaxUpdates: 200_000_000})
	runtime.GC()
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if len(fn.Instructions) != 3000 || fn.Instructions[2998].PC != handler || len(fn.Instructions[2998].Before.Stack) != 1 {
		t.Fatal("incomplete large-frame fixture or unreachable handler")
	}
	delta := after.TotalAlloc - before.TotalAlloc
	t.Logf("Build allocated %d bytes", delta)
	if delta >= 32<<20 {
		t.Fatalf("Build allocation %d exceeds 32 MiB regression threshold", delta)
	}
}
