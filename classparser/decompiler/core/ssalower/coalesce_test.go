package ssalower

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
)

func coalesced(t *testing.T, low *Lowered) *CoalescedPlan {
	t.Helper()
	p, err := Coalesce(low)
	if err != nil {
		t.Fatal(err)
	}
	for i, w := range p.Webs {
		if w.ID != WebID(i+1) || !w.HasDominator || w.Width != w.Type.Width() {
			t.Fatalf("invalid web metadata %+v", w)
		}
		if w.Temporary {
			continue
		}
		if len(w.Members) == 0 || w.CanonicalVar != w.Members[0] {
			t.Fatalf("invalid canonical member %+v", w)
		}
		for j, v := range w.Members {
			if p.WebOf[v] != w.ID || (j > 0 && v <= w.Members[j-1]) {
				t.Fatalf("invalid web membership %+v", w)
			}
		}
	}
	for id, info := range low.Values.Info {
		if _, ok := p.WebOf[id]; ok == info.Temporary {
			t.Fatalf("incorrect Phase I membership for %d: %+v", id, info)
		}
	}
	return p
}

func originWeb(t *testing.T, p *CoalescedPlan, o ssabuild.Origin) WebID {
	t.Helper()
	id, err := p.Lowered.Values.Origin(o)
	if err != nil {
		t.Fatal(err)
	}
	return p.WebOf[id]
}

func phiWeb(t *testing.T, p *CoalescedPlan, phi ssabuild.Phi) WebID {
	t.Helper()
	id, err := p.Lowered.Values.Phi(phi)
	if err != nil {
		t.Fatal(err)
	}
	return p.WebOf[id]
}

func TestCoalesceEliminatesPhiCopies(t *testing.T) {
	for _, tc := range []struct {
		name, desc string
		code       []byte
		phis       int
		critical   bool
	}{
		{"diamond", "(I)I", []byte{core.OP_ILOAD_0, core.OP_IFEQ, 0, 8, core.OP_ICONST_1, core.OP_ISTORE_1, core.OP_GOTO, 0, 5, core.OP_ICONST_2, core.OP_ISTORE_1, core.OP_ILOAD_1, core.OP_IRETURN}, 1, false},
		{"counted sum", "(I)I", []byte{core.OP_ICONST_0, core.OP_ISTORE_1, core.OP_ICONST_0, core.OP_ISTORE_2, core.OP_ILOAD_1, core.OP_ILOAD_0, core.OP_IF_ICMPGE, 0, 13, core.OP_ILOAD_1, core.OP_ILOAD_2, core.OP_IADD, core.OP_ISTORE_2, core.OP_IINC, 1, 1, core.OP_GOTO, 255, 244, core.OP_ILOAD_2, core.OP_IRETURN}, 2, false},
		{"critical backedge", "()I", loopExitBytecode(), 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn, low := ssaDestroy(t, tc.code, tc.desc, nil)
			p := coalesced(t, low)
			if len(fn.Phis) != tc.phis || tc.critical && len(low.Splits) == 0 {
				t.Fatal("unexpected fixture", fn.Normalize())
			}
			if len(p.Splits)+len(p.EntryMoves)+p.Temps != 0 {
				t.Fatalf("residual copies: %+v", p)
			}
			for _, ea := range p.Assigns {
				if ea.Split || ea.SplitID != 0 || len(ea.Moves) != 0 {
					t.Fatalf("residual edge %+v", ea)
				}
			}
			for _, phi := range fn.Phis {
				w := phiWeb(t, p, phi)
				if p.Webs[w-1].PreferredSlot != phi.Slot.Index {
					t.Fatal("lost local affinity")
				}
				for _, op := range phi.Operands {
					if w != originWeb(t, p, op.Origin) {
						t.Fatalf("unmerged operand %+v", op)
					}
				}
			}
			if tc.name == "diamond" {
				branch, _ := fn.IR.BlockOf(1)
				if w := p.Webs[phiWeb(t, p, fn.Phis[0])-1]; w.DominatorBlock != branch.ID {
					t.Fatalf("diamond scope %+v, want block %d", w, branch.ID)
				}
			}
		})
	}
}

func TestCoalesceSwapLoop(t *testing.T) {
	// nop; do { (a,b)=(b,a); --n; } while (n>0); return a;
	code := []byte{core.OP_NOP, core.OP_ILOAD_0, core.OP_ILOAD_1, core.OP_ISTORE_0, core.OP_ISTORE_1, core.OP_IINC, 2, 255, core.OP_ILOAD_2, core.OP_IFGT, 255, 248, core.OP_ILOAD_0, core.OP_IRETURN}
	fn, low := ssaDestroy(t, code, "(III)I", nil)
	p := coalesced(t, low)
	if len(p.Splits) != 1 || p.Temps != 1 || len(p.Splits[0].Moves) != 3 || !p.Splits[0].Moves[0].Tmp {
		t.Fatalf("swap was not isolated on critical backedge: %+v", p)
	}
	split := p.Splits[0]
	for _, ea := range p.Assigns {
		if ea.Edge == split.Edge && (!ea.Split || ea.SplitID != split.ID || len(ea.Moves) != 0) {
			t.Fatalf("split ownership: %+v", ea)
		}
	}
	params := []VarID{}
	for i := 0; i < 3; i++ {
		id, err := low.Values.Origin(ssabuild.Origin{Kind: ssabuild.OriginParam, Slot: i})
		if err != nil {
			t.Fatal(err)
		}
		params = append(params, id)
	}
	phis := make([]VarID, 3)
	for _, phi := range fn.Phis {
		id, err := low.Values.Phi(phi)
		if err != nil {
			t.Fatal(err)
		}
		phis[phi.Slot.Index] = id
	}
	for i, id := range phis {
		if id == 0 || p.WebOf[id] != p.WebOf[params[i]] {
			t.Fatalf("missing slot %d coalescence", i)
		}
	}
	if p.WebOf[phis[0]] == p.WebOf[phis[1]] {
		t.Fatal("cross-interfering swap values merged")
	}
	tmp := p.Webs[split.Moves[0].Dst-1]
	host, _ := fn.IR.BlockOf(split.From)
	if !tmp.Temporary || tmp.Width != 1 || tmp.Type.Kind != frametransfer.Int || tmp.DominatorBlock != host.ID || tmp.UseCount != 1 {
		t.Fatalf("bad swap temporary: %+v", tmp)
	}

	// Execute original phi packets in VarIDs and emitted moves in WebIDs.
	// Compare at every header, including the counter updated by iinc.
	back, err := phiCopiesChecked(fn, low.Values, methodir.Edge{ID: split.Edge, To: split.To})
	if err != nil {
		t.Fatal(err)
	}
	increment, err := low.Values.Origin(ssabuild.Origin{Kind: ssabuild.OriginInstr, PC: 5, Slot: 2})
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(907))
	for trial := 0; trial < 200; trial++ {
		x, y, n := rng.Int63(), rng.Int63(), int64(1+rng.Intn(40))
		ssa := map[VarID]int64{phis[0]: x, phis[1]: y, phis[2]: n}
		web := map[VarID]int64{VarID(p.WebOf[params[0]]): x, VarID(p.WebOf[params[1]]): y, VarID(p.WebOf[params[2]]): n}
		for step := int64(0); step < n; step++ {
			for _, id := range phis {
				if ssa[id] != web[VarID(p.WebOf[id])] {
					t.Fatalf("trial %d step %d: SSA %v, webs %v", trial, step, ssa, web)
				}
			}
			ssa[increment] = ssa[phis[2]] - 1
			web[VarID(p.WebOf[increment])] = web[VarID(p.WebOf[phis[2]])] - 1
			if step+1 < n {
				ssa = ParallelEval(back, ssa)
				web = SerialEval(split.Moves, web)
			}
		}
		// The final iteration returns the value stored into a by the swap.
		got := web[VarID(p.WebOf[phis[1]])]
		want := x
		if n%2 == 1 {
			want = y
		}
		if got != want {
			t.Fatalf("return for n=%d: got %d want %d", n, got, want)
		}
	}
}

func TestCoalesceDisjointSlotReuse(t *testing.T) {
	// Two do/while loops reuse slot 1, including the same numeric category.
	code := []byte{core.OP_ICONST_0, core.OP_ISTORE_1, core.OP_IINC, 1, 1, core.OP_ILOAD_1, core.OP_ICONST_3, core.OP_IF_ICMPLT, 255, 251,
		core.OP_ICONST_5, core.OP_ISTORE_1, core.OP_IINC, 1, 255, core.OP_ILOAD_1, core.OP_IFGT, 255, 252, core.OP_ILOAD_1, core.OP_IRETURN}
	fn, low := ssaDestroy(t, code, "()I", nil)
	p := coalesced(t, low)
	if len(fn.Phis) != 2 {
		t.Fatal(fn.Normalize())
	}
	a, b := phiWeb(t, p, fn.Phis[0]), phiWeb(t, p, fn.Phis[1])
	if a == b || p.Webs[a-1].PreferredSlot != 1 || p.Webs[b-1].PreferredSlot != 1 {
		t.Fatalf("unrelated slot-1 lifetimes: %+v, %+v", p.Webs[a-1], p.Webs[b-1])
	}
}

func TestCoalesceImmutableThis(t *testing.T) {
	for _, source := range []byte{core.OP_ALOAD_0, core.OP_ALOAD_1} {
		// Read this at the header, assign slot 0, and optionally go around again.
		code := []byte{core.OP_ALOAD_0, core.OP_POP, source, core.OP_ASTORE_0, core.OP_ILOAD_2, core.OP_IFNE, 255, 251, core.OP_ALOAD_0, core.OP_ARETURN}
		ir, err := methodir.BuildFromBytes(code, nil, methodir.MethodMeta{ClassName: "T", Name: "f", Descriptor: "(LT;I)LT;", Bytecode: code}, nil)
		if err != nil {
			t.Fatal(err)
		}
		fn, err := ssabuild.Build(ir, ssabuild.Options{})
		if err != nil {
			t.Fatal(err)
		}
		low, err := Destroy(fn)
		if err != nil {
			t.Fatal(err)
		}
		p := coalesced(t, low)
		w := originWeb(t, p, ssabuild.Origin{Kind: ssabuild.OriginParam, Slot: 0})
		count := 0
		for _, info := range p.Webs {
			if info.IsThis {
				count++
			}
		}
		if count != 1 || !p.Webs[w-1].IsThis || p.Webs[w-1].ParamSlot != 0 {
			t.Fatalf("bad this metadata %+v", p.Webs)
		}
		if source == core.OP_ALOAD_0 {
			if len(fn.Phis) != 0 || len(p.EntryMoves) != 0 {
				t.Fatal("self assignment left entry copies")
			}
			continue
		}
		if len(fn.Phis) != 1 {
			t.Fatal(fn.Normalize())
		}
		mutable := phiWeb(t, p, fn.Phis[0])
		if mutable == w || p.Webs[mutable-1].IsThis || !reflect.DeepEqual(p.EntryMoves, []Move{{Dst: VarID(mutable), Src: VarID(w)}}) {
			t.Fatalf("lost immutable receiver: %+v", p)
		}
		q, err := CoalesceWithOptions(low, CoalesceOptions{})
		if err != nil || len(q.EntryMoves) != 0 {
			t.Fatalf("explicit mutable receiver: %v %+v", err, q)
		}
	}
}

func TestCoalesceDeadLocalStores(t *testing.T) {
	for _, tc := range []struct {
		name, desc string
		code       []byte
		dead, live []uint16
	}{
		{"unread", "()V", []byte{core.OP_ICONST_1, core.OP_ISTORE_1, core.OP_RETURN}, []uint16{1}, nil},
		{"one branch reads", "(I)I", []byte{core.OP_ICONST_1, core.OP_ISTORE_1, core.OP_ILOAD_0, core.OP_IFEQ, 0, 5, core.OP_ILOAD_1, core.OP_IRETURN, core.OP_ICONST_0, core.OP_IRETURN}, nil, []uint16{1}},
		{"same value overwritten", "(I)I", []byte{core.OP_ILOAD_0, core.OP_ISTORE_1, core.OP_ILOAD_0, core.OP_ISTORE_1, core.OP_ILOAD_1, core.OP_IRETURN}, []uint16{1}, []uint16{3}},
		{"other slot reads same origin", "(I)I", []byte{core.OP_ILOAD_0, core.OP_ISTORE_1, core.OP_ILOAD_0, core.OP_IRETURN}, []uint16{1}, nil},
		{"increment", "()V", []byte{core.OP_ICONST_1, core.OP_ISTORE_1, core.OP_IINC, 1, 1, core.OP_RETURN}, nil, []uint16{1}},
		{"unread loop phi", "(I)V", []byte{
			core.OP_ICONST_0, core.OP_ISTORE_1,
			core.OP_ILOAD_0, core.OP_IFLE, 0, 11,
			core.OP_ICONST_1, core.OP_ISTORE_1,
			core.OP_IINC, 0, 255, core.OP_GOTO, 255, 247,
			core.OP_RETURN,
		}, []uint16{1, 7}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, low := ssaDestroy(t, tc.code, tc.desc, nil)
			p := coalesced(t, low)
			for _, pc := range tc.dead {
				if !p.IsDeadLocalStore(pc) {
					t.Fatalf("store at %d is dead", pc)
				}
			}
			for _, pc := range tc.live {
				if p.IsDeadLocalStore(pc) {
					t.Fatalf("store at %d has a consumer", pc)
				}
			}
			if p.IsDeadLocalStore(0) || p.IsDeadLocalStore(65535) {
				t.Fatal("non-store marked dead")
			}
			if tc.name == "unread" {
				w := originWeb(t, p, ssabuild.Origin{Kind: ssabuild.OriginInstr, PC: 0})
				if p.Webs[w-1].UseCount != 0 {
					t.Fatal("pure local alias counted as a read")
				}
			}
		})
	}
}

func TestCoalesceExceptionExecution(t *testing.T) {
	fn := exceptionFixture(t)
	low, err := Destroy(fn)
	if err != nil {
		t.Fatal(err)
	}
	p := coalesced(t, low)
	if len(p.Exception.Sites) != 2 || len(p.Exception.Catch) != 1 || p.IsDeadLocalStore(2) || p.IsDeadLocalStore(9) {
		t.Fatalf("lost exception observations %+v", p.Exception)
	}
	binding := p.Exception.Catch[0]
	if p.Webs[binding.Destination-1].DominatorBlock != binding.Handler {
		t.Fatal("catch scope should start at handler")
	}
	for _, s := range p.Exception.Sites {
		if len(s.Moves) != 0 || len(s.Spills) != 1 || s.Spills[0].Source != s.Spills[0].Destination || s.Spills[0].Destination == binding.Destination {
			t.Fatalf("bad coalesced spill %+v", s)
		}
	}
	// Adapt only the evaluator's phi lookup to the new namespace. It still
	// executes the emitted spills and binds the catch parameter at dispatch.
	reg := &ValueRegistry{ids: map[ValueKey]VarID{}}
	for _, phi := range fn.Phis {
		reg.ids[PhiKey(phi)] = VarID(phiWeb(t, p, phi))
	}
	view := &Lowered{Values: reg, Exception: p.Exception}
	for _, args := range [][2]int64{{0, 1}, {1, 0}, {1, 1}, {0, 0}, {-3, -4}} {
		want, n := executeExceptionFixture(t, fn, nil, args[0], args[1])
		got, m := executeExceptionFixture(t, fn, view, args[0], args[1])
		if got != want || m != n {
			t.Fatalf("args %v: got %d/%d want %d/%d", args, got, m, want, n)
		}
	}
}

func TestCoalesceTransactionalBudget(t *testing.T) {
	fn := exceptionFixture(t)
	low, err := Destroy(fn)
	if err != nil {
		t.Fatal(err)
	}
	pristine, err := Destroy(exceptionFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	opt := CoalesceOptions{PreserveImmutableThis: true}
	full := &ssabuild.LimitCounter{}
	want, err := CoalesceWithWorkCounter(low, opt, full)
	if err != nil || full.Used == 0 {
		t.Fatalf("unmetered run: %v", err)
	}
	for _, limit := range []uint64{1, full.Used / 4, full.Used / 2, full.Used - 1} {
		p, err := CoalesceWithWorkCounter(low, opt, &ssabuild.LimitCounter{Max: limit})
		if p != nil || err == nil || !strings.Contains(err.Error(), "analysis_budget_exceeded") {
			t.Fatalf("partial success at %d: %v", limit, err)
		}
		if !reflect.DeepEqual(low, pristine) {
			t.Fatal("budget exhaustion mutated Phase I or its SSA")
		}
	}
	for i := 0; i < 10; i++ {
		counter := &ssabuild.LimitCounter{Max: full.Used}
		got, err := CoalesceWithWorkCounter(low, opt, counter)
		if err != nil || counter.Used != full.Used || !reflect.DeepEqual(got, want) {
			t.Fatalf("nondeterminism at run %d: %v", i, err)
		}
	}
	both := &ssabuild.LimitCounter{}
	got, err := DestroyCoalescedWithWorkCounter(fn, Options{MaxSpills: 2}, opt, both)
	if err != nil || !reflect.DeepEqual(got, want) || both.Used <= full.Used {
		t.Fatalf("combined phases: %v", err)
	}
	got, err = DestroyCoalescedWithWorkCounter(fn, Options{MaxSpills: 2}, opt, &ssabuild.LimitCounter{Max: both.Used - 1})
	if got != nil || err == nil || !reflect.DeepEqual(low, pristine) {
		t.Fatal("combined budget did not fail transactionally")
	}
}

func TestCoalesceLiveThroughPhi(t *testing.T) {
	// x = flag ? original : 3; return x + original;
	code := []byte{
		core.OP_ILOAD_0, core.OP_IFEQ, 0, 7,
		core.OP_ILOAD_1, core.OP_GOTO, 0, 4,
		core.OP_ICONST_3, core.OP_ILOAD_1, core.OP_IADD, core.OP_IRETURN,
	}
	fn, low := ssaDestroy(t, code, "(II)I", nil)
	p := coalesced(t, low)
	if len(fn.Phis) != 1 {
		t.Fatal(fn.Normalize())
	}
	merged := phiWeb(t, p, fn.Phis[0])
	original := originWeb(t, p, ssabuild.Origin{Kind: ssabuild.OriginParam, Slot: 1})
	literal := originWeb(t, p, ssabuild.Origin{Kind: ssabuild.OriginInstr, PC: 8})
	if merged == original || merged != literal {
		t.Fatalf("incoming copy overwrites live parameter: %+v", p.Webs)
	}
	moves := []Move{}
	for _, ea := range p.Assigns {
		moves = append(moves, ea.Moves...)
	}
	if !reflect.DeepEqual(moves, []Move{{Dst: VarID(merged), Src: VarID(original)}}) {
		t.Fatalf("bad residual copies: %+v", moves)
	}
}

func TestCoalescePrethrowInterference(t *testing.T) {
	for _, handlerRead := range []bool{false, true} {
		// slot1 holds 7 at the first throw and 11 at the second. slot2
		// preserves 7. Its final use is either the second idiv itself or
		// a handler read reached from both throw sites without a slot2 phi.
		divisor := byte(core.OP_ILOAD_2)
		if handlerRead {
			divisor = core.OP_ILOAD_0
		}
		code := []byte{core.OP_BIPUSH, 7, core.OP_DUP, core.OP_ISTORE_1, core.OP_ISTORE_2,
			core.OP_ICONST_1, core.OP_ILOAD_0, core.OP_IDIV, core.OP_POP,
			core.OP_BIPUSH, 11, core.OP_ISTORE_1, core.OP_ICONST_1, divisor, core.OP_IDIV, core.OP_IRETURN,
			core.OP_ASTORE_3, core.OP_ILOAD_1}
		if handlerRead {
			code = append(code, core.OP_ILOAD_2, core.OP_IADD)
		}
		code = append(code, core.OP_IRETURN)
		_, low := ssaDestroy(t, code, "(I)I", []*core.ExceptionTableEntry{{StartPc: 5, EndPc: 15, HandlerPc: 16}})
		p := coalesced(t, low)
		seven := originWeb(t, p, ssabuild.Origin{Kind: ssabuild.OriginInstr, PC: 0})
		eleven := originWeb(t, p, ssabuild.Origin{Kind: ssabuild.OriginInstr, PC: 9})
		sites := p.Exception.Sites
		if len(sites) != 2 || len(sites[0].Spills) != 1 || len(sites[1].Spills) != 1 {
			t.Fatalf("unexpected spills %+v", sites)
		}
		if seven == eleven || sites[0].Spills[0].Destination != VarID(eleven) || !reflect.DeepEqual(sites[0].Moves, []Move{{Dst: VarID(eleven), Src: VarID(seven)}}) || len(sites[1].Moves) != 0 {
			t.Fatalf("handlerRead=%t: spill overlaps live original: %+v", handlerRead, sites)
		}
		if p.IsDeadLocalStore(4) {
			t.Fatalf("lost read of slot2, handlerRead=%t", handlerRead)
		}
	}
}

func TestCoalesceTypeCompatibility(t *testing.T) {
	code := []byte{core.OP_ILOAD_0, core.OP_IFEQ, 0, 7, core.OP_ALOAD_1, core.OP_GOTO, 0, 4, core.OP_ACONST_NULL, core.OP_ARETURN}
	fn, low := ssaDestroy(t, code, "(ILjava/lang/String;)Ljava/lang/Object;", nil)
	p := coalesced(t, low)
	if len(fn.Phis) != 1 {
		t.Fatal(fn.Normalize())
	}
	w := p.Webs[phiWeb(t, p, fn.Phis[0])-1]
	if len(w.Members) != 3 || w.Type != frametransfer.RefOf("java/lang/String") {
		t.Fatalf("bad reference join: %+v", w)
	}
	for _, tc := range []struct {
		x, y frametransfer.Type
		ok   bool
	}{
		{frametransfer.UninitAt(3), frametransfer.UninitAt(3), true},
		{frametransfer.UninitAt(3), frametransfer.UninitAt(4), false},
		{frametransfer.T(frametransfer.UninitThis), frametransfer.RefOf("T"), false},
		{frametransfer.T(frametransfer.Float), frametransfer.T(frametransfer.Int), false},
		{frametransfer.T(frametransfer.Long), frametransfer.T(frametransfer.Double), false},
		{frametransfer.T(frametransfer.Int), frametransfer.T(frametransfer.Long), false},
	} {
		x := &webNode{WebInfo: WebInfo{Type: tc.x, Width: tc.x.Width()}}
		y := &webNode{WebInfo: WebInfo{Type: tc.y, Width: tc.y.Width()}}
		if _, ok := joinWebTypes(x, y); ok != tc.ok {
			t.Fatalf("join(%v,%v) = %v", tc.x, tc.y, ok)
		}
	}
	// Unrelated reference types reusing a local slot before and inside a loop
	// must not merge through the dead loop-header phi.
	refReuse := []byte{
		core.OP_ALOAD_0, core.OP_ASTORE_3, core.OP_ALOAD_3, core.OP_POP,
		core.OP_ILOAD_2, core.OP_IFLE, 0, 13,
		core.OP_ALOAD_1, core.OP_ASTORE_3, core.OP_ALOAD_3, core.OP_POP,
		core.OP_IINC, 2, 255, core.OP_GOTO, 255, 245,
		core.OP_RETURN,
	}
	fnReuse, lowReuse := ssaDestroy(t, refReuse, "(Ljava/util/Iterator;Ljava/lang/String;I)V", nil)
	pReuse := coalesced(t, lowReuse)
	firstWeb := originWeb(t, pReuse, ssabuild.Origin{Kind: ssabuild.OriginParam, Slot: 0})
	secondWeb := originWeb(t, pReuse, ssabuild.Origin{Kind: ssabuild.OriginParam, Slot: 1})
	if firstWeb == secondWeb {
		t.Fatalf("dead loop phi merged unrelated reference types into one web: %+v", pReuse.Webs)
	}
	for _, phi := range fnReuse.Phis {
		if phi.Slot.Local && phi.Slot.Index == 3 && pReuse.IsLivePhi(phi.ID) {
			t.Fatalf("unread loop-header phi %d marked live", phi.ID)
		}
	}
	// JLS 15.27.2 effectively-final capture slots passed in ImmutableParamSlots
	// must never coalesce with a written phi web.
	capLoop := []byte{
		core.OP_ILOAD_0, core.OP_IFLE, 0, 10,
		core.OP_ILOAD_0, core.OP_ICONST_1, core.OP_ISUB, core.OP_ISTORE_0,
		core.OP_GOTO, 255, 248,
		core.OP_ILOAD_0, core.OP_IRETURN,
	}
	_, lowCap := ssaDestroy(t, capLoop, "(I)I", nil)
	pCap, err := CoalesceWithOptions(lowCap, CoalesceOptions{PreserveImmutableThis: true, ImmutableParamSlots: map[int]bool{0: true}})
	if err != nil {
		t.Fatal(err)
	}
	paramWeb := originWeb(t, pCap, ssabuild.Origin{Kind: ssabuild.OriginParam, Slot: 0})
	if len(pCap.Webs[paramWeb-1].Members) != 1 {
		t.Fatalf("immutable capture parameter coalesced with written web: %+v", pCap.Webs[paramWeb-1])
	}
}

func TestCoalesceRejectsInvalidInput(t *testing.T) {
	if p, err := Coalesce(nil); p != nil || err == nil {
		t.Fatal("accepted nil input")
	}
	for _, tc := range []struct {
		name   string
		change func(*Lowered)
	}{
		{"missing record", func(low *Lowered) { low.SSA.Instructions = low.SSA.Instructions[1:] }},
		{"unknown operand", func(low *Lowered) {
			low.SSA.Phis[0].Operands[0].Origin = ssabuild.Origin{Kind: ssabuild.OriginInstr, PC: 65535}
		}},
		{"incomplete packet", func(low *Lowered) { low.Exception.Sites[1].Moves = nil }},
		{"wrong local", func(low *Lowered) { low.Exception.Sites[0].Spills[0].LocalSlot++ }},
		{"missing binding", func(low *Lowered) { low.Exception.Catch = nil }},
		{"overwritten edge", func(low *Lowered) { low.Assigns[1] = low.Assigns[0] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := func() *Lowered {
				low, err := Destroy(exceptionFixture(t))
				if err != nil {
					t.Fatal(err)
				}
				tc.change(low)
				return low
			}
			low, unchanged := fixture(), fixture()
			if p, err := Coalesce(low); p != nil || err == nil || !strings.Contains(err.Error(), "invalid_input") {
				t.Fatalf("unexpected result %+v %v", p, err)
			}
			if !reflect.DeepEqual(low, unchanged) {
				t.Fatal("failed transaction mutated input")
			}
		})
	}
}
