package typesolve

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssalower"
)

func build(t *testing.T, code []byte, desc string, members ...string) *ssalower.CoalescedPlan {
	t.Helper()
	ir, err := methodir.BuildFromBytes(code, nil, methodir.MethodMeta{
		ClassName: "T", Name: "f", Descriptor: desc, IsStatic: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Supply the resolved constant-pool metadata before constructing SSA.
	for i := range ir.Instrs {
		ins := &ir.Instrs[i]
		if j := int(ins.CPIndex); j > 0 && j <= len(members) {
			ins.Class, ins.Member, ins.Desc = "T", "m", members[j-1]
			switch ins.Opcode {
			case core.OP_ANEWARRAY, core.OP_MULTIANEWARRAY, core.OP_NEW, core.OP_CHECKCAST:
				ins.Class = members[j-1]
			case core.OP_INVOKESPECIAL:
				if ins.Desc == "<init>" {
					ins.Member, ins.Desc = "<init>", "()V"
				}
			}
		}
	}
	fn, err := ssabuild.Build(ir, ssabuild.Options{})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := ssalower.DestroyCoalesced(fn)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func solve(t *testing.T, p *ssalower.CoalescedPlan) *Solution {
	t.Helper()
	s, err := Solve(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Webs) != len(p.Webs) {
		t.Fatalf("got %d webs, want %d", len(s.Webs), len(p.Webs))
	}
	return s
}

func web(t *testing.T, p *ssalower.CoalescedPlan, o ssabuild.Origin) ssalower.WebID {
	t.Helper()
	v, err := p.Lowered.Values.Origin(o)
	if err != nil {
		t.Fatal(err)
	}
	return p.WebOf[v]
}

func record(t *testing.T, p *ssalower.CoalescedPlan, pc uint16) ssabuild.InstructionValues {
	t.Helper()
	for _, rec := range p.Lowered.SSA.Instructions {
		if rec.PC == pc {
			return rec
		}
	}
	t.Fatalf("missing SSA record at %d", pc)
	return ssabuild.InstructionValues{}
}

func expectInt(t *testing.T, s *Solution, id ssalower.WebID, k IntKind) {
	t.Helper()
	desc := [...]string{"", "Z", "B", "C", "S", "I", "I"}[k]
	w := s.Webs[id]
	if id == 0 || w.Web != id || w.Int != k || w.Descriptor != desc ||
		s.IsProvenBoolean(id) != (k == IntBoolean) || s.IsNonBooleanInt(id) != (k >= IntByte) {
		t.Fatalf("web %d: got %+v, want kind %d (%q)", id, w, k, desc)
	}
}

func TestLoopCounter(t *testing.T) {
	code := []byte{
		core.OP_ICONST_0, core.OP_ISTORE_1,
		core.OP_ALOAD_0, core.OP_ILOAD_1, core.OP_IALOAD, core.OP_POP,
		core.OP_IINC, 1, 1, core.OP_ILOAD_1, core.OP_ALOAD_0, core.OP_ARRAYLENGTH,
		core.OP_IF_ICMPLT, 255, 246, core.OP_RETURN,
	}
	p := build(t, code, "([I)V")
	s := solve(t, p)
	for _, pc := range []uint16{0, 4, 6, 11} {
		rec := record(t, p, pc)
		expectInt(t, s, web(t, p, rec.Results[0]), IntInt)
	}
	expectInt(t, s, web(t, p, record(t, p, 4).Uses[1]), IntInt)
	expectInt(t, s, web(t, p, record(t, p, 6).Uses[0]), IntInt)

	// A straight-line increment isolates the two definitions from phi merging.
	p = build(t, []byte{core.OP_ICONST_0, core.OP_ISTORE_0, core.OP_IINC, 0, 1, core.OP_RETURN}, "()V")
	rec := record(t, p, 2)
	read, written := web(t, p, rec.Uses[0]), web(t, p, rec.Results[0])
	if read == written {
		t.Fatal("increment fixture needs distinct webs")
	}
	s = solve(t, p)
	expectInt(t, s, read, IntInt)
	expectInt(t, s, written, IntInt)
}

func TestIntegerEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, desc string
		code       []byte
		pc         uint16
		kind       IntKind
	}{
		{"boolean local", "()Z", []byte{core.OP_ICONST_0, core.OP_ISTORE_0, core.OP_ILOAD_0, core.OP_IRETURN}, 0, IntBoolean},
		{"one returned", "()Z", []byte{core.OP_ICONST_1, core.OP_IRETURN}, 0, IntBoolean},
		{"zero unconstrained", "()V", []byte{core.OP_ICONST_0, core.OP_POP, core.OP_RETURN}, 0, IntUnknown},
		{"one equality test", "()V", []byte{core.OP_ICONST_1, core.OP_IFEQ, 0, 4, core.OP_RETURN, core.OP_RETURN}, 0, IntUnknown},
		{"two contradicts boolean", "()Z", []byte{core.OP_ICONST_2, core.OP_IRETURN}, 0, IntInt},
		{"minus one", "()Z", []byte{core.OP_ICONST_M1, core.OP_IRETURN}, 0, IntInt},
		{"signed byte", "()Z", []byte{core.OP_BIPUSH, 255, core.OP_IRETURN}, 0, IntInt},
		{"byte one", "()Z", []byte{core.OP_BIPUSH, 1, core.OP_IRETURN}, 0, IntBoolean},
		{"signed short", "()Z", []byte{core.OP_SIPUSH, 255, 0, core.OP_IRETURN}, 0, IntInt},
		{"short one", "()Z", []byte{core.OP_SIPUSH, 0, 1, core.OP_IRETURN}, 0, IntBoolean},
		{"narrow return", "()C", []byte{core.OP_ICONST_1, core.OP_IRETURN}, 0, IntChar},
		{"representable byte", "()B", []byte{core.OP_SIPUSH, 0, 127, core.OP_IRETURN}, 0, IntByte},
		{"unrepresentable byte", "()B", []byte{core.OP_SIPUSH, 0, 128, core.OP_IRETURN}, 0, IntConflictNumeric},
		{"negative char", "()C", []byte{core.OP_ICONST_M1, core.OP_IRETURN}, 0, IntConflictNumeric},
		{"newarray size", "()V", []byte{core.OP_ICONST_1, core.OP_NEWARRAY, 4, core.OP_POP, core.OP_RETURN}, 0, IntInt},
		{"conversion", "()V", []byte{core.OP_ICONST_1, core.OP_I2L, core.OP_POP2, core.OP_RETURN}, 0, IntInt},
		{"relational use", "()V", []byte{core.OP_ICONST_1, core.OP_IFLT, 0, 4, core.OP_RETURN, core.OP_RETURN}, 0, IntInt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := build(t, tc.code, tc.desc)
			expectInt(t, solve(t, p), web(t, p, record(t, p, tc.pc).Results[0]), tc.kind)
		})
	}
}

func TestArrayDimensions(t *testing.T) {
	for _, tc := range []struct {
		name, class string
		code        []byte
		dimensions  int
	}{
		{"reference array", "T", []byte{core.OP_ICONST_0, core.OP_ANEWARRAY, 0, 1}, 1},
		{"multidimensional array", "[[I", []byte{core.OP_ICONST_0, core.OP_ICONST_1, core.OP_MULTIANEWARRAY, 0, 1, 2}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := build(t, append(tc.code, core.OP_POP, core.OP_RETURN), "()V", tc.class)
			s := solve(t, p)
			for i := 0; i < tc.dimensions; i++ {
				expectInt(t, s, web(t, p, record(t, p, uint16(i)).Results[0]), IntInt)
			}
		})
	}
}

func TestBitwiseAndArithmetic(t *testing.T) {
	for _, tc := range []struct {
		name, desc string
		op         byte
		kind       IntKind
	}{
		{"boolean xor", "(Z)V", core.OP_IXOR, IntBoolean},
		{"numeric xor", "(I)V", core.OP_IXOR, IntInt},
		{"boolean and", "(Z)V", core.OP_IAND, IntBoolean},
		{"numeric or", "(I)V", core.OP_IOR, IntInt},
		{"add overrides boolean", "(Z)V", core.OP_IADD, IntInt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := build(t, []byte{core.OP_ILOAD_0, core.OP_ICONST_1, tc.op, core.OP_POP, core.OP_RETURN}, tc.desc)
			s := solve(t, p)
			rec := record(t, p, 2)
			for _, o := range []ssabuild.Origin{rec.Uses[0], rec.Uses[1], rec.Results[0]} {
				expectInt(t, s, web(t, p, o), tc.kind)
			}
		})
	}
	// Only the final use has numeric evidence. It must reach both operations.
	p := build(t, []byte{core.OP_ICONST_0, core.OP_ICONST_1, core.OP_IXOR, core.OP_ICONST_0, core.OP_IOR, core.OP_IRETURN}, "()I")
	s := solve(t, p)
	for _, w := range p.Webs {
		expectInt(t, s, w.ID, IntInt)
	}
}

func TestParameters(t *testing.T) {
	p := build(t, []byte{core.OP_RETURN}, "(JZDBCSI[ZLT;)V")
	s := solve(t, p)
	for _, tc := range []struct {
		slot int
		kind IntKind
	}{{2, IntBoolean}, {5, IntByte}, {6, IntChar}, {7, IntShort}, {8, IntInt}} {
		expectInt(t, s, web(t, p, ssabuild.Origin{Kind: ssabuild.OriginParam, Slot: tc.slot}), tc.kind)
	}
	for _, tc := range []struct {
		slot  int
		class string
	}{{9, "[Z"}, {10, "T"}} {
		w := s.Webs[web(t, p, ssabuild.Origin{Kind: ssabuild.OriginParam, Slot: tc.slot})]
		if !slices.Equal(w.LowerClasses, []string{tc.class}) {
			t.Fatalf("parameter %d: %+v", tc.slot, w)
		}
	}
}

func TestSolveEmptyBlocksWithParameters(t *testing.T) {
	// Start with an origin table that has no entry parameters.
	p := build(t, []byte{core.OP_RETURN}, "()V")
	p.Lowered.IR.Descriptor = "(IZLT;)V"
	p.Lowered.SSA.Blocks = nil
	p.Lowered.SSA.Instructions = nil
	if s := solve(t, p); len(s.Webs) != 0 {
		t.Fatalf("empty method has SSA webs: %+v", s.Webs)
	}
}

func TestSolveReceiverAndCastBounds(t *testing.T) {
	for _, tc := range []struct {
		name string
		desc string
		code []byte
		pc   uint16
		want []string
	}{
		{"getfield", "I", []byte{core.OP_ALOAD_0, core.OP_GETFIELD, 0, 1, core.OP_POP}, 1, []string{"T"}},
		{"putfield", "I", []byte{core.OP_ALOAD_0, core.OP_ICONST_0, core.OP_PUTFIELD, 0, 1}, 2, []string{"T"}},
		{"virtual", "()V", []byte{core.OP_ALOAD_0, core.OP_INVOKEVIRTUAL, 0, 1}, 1, []string{"T"}},
		{"interface", "()V", []byte{core.OP_ALOAD_0, core.OP_INVOKEINTERFACE, 0, 1, 1, 0}, 1, []string{"T"}},
		{"special", "()V", []byte{core.OP_ALOAD_0, core.OP_INVOKESPECIAL, 0, 1}, 1, []string{"T"}},
		{"constructor", "<init>", []byte{core.OP_NEW, 0, 2, core.OP_INVOKESPECIAL, 0, 1}, 3, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := build(t, append(tc.code, core.OP_RETURN), "(LT;)V", tc.desc, "T")
			receiver := web(t, p, record(t, p, tc.pc).Uses[0])
			if got := solve(t, p).Webs[receiver].UpperClasses; !slices.Equal(got, tc.want) {
				t.Fatalf("receiver upper bounds = %v, want %v", got, tc.want)
			}
		})
	}
	for _, class := range []string{"Target", "[I"} {
		t.Run(class, func(t *testing.T) {
			p := build(t, []byte{core.OP_ALOAD_0, core.OP_CHECKCAST, 0, 1, core.OP_POP, core.OP_RETURN}, "(LT;)V", class)
			cast := record(t, p, 1)
			id, err := p.Lowered.Values.Origin(cast.Results[0])
			if err != nil {
				t.Fatal(err)
			}
			// Leave the cast instruction as the only source of the class bound.
			info := p.Lowered.Values.Info[id]
			info.Type.Class = ""
			p.Lowered.Values.Info[id] = info
			s := solve(t, p)
			if got := s.Webs[p.WebOf[id]].LowerClasses; !slices.Equal(got, []string{class}) {
				t.Fatalf("cast lower bounds = %v, want %q", got, class)
			}
			if got := s.Webs[web(t, p, cast.Uses[0])].UpperClasses; len(got) != 0 {
				t.Fatalf("cast input upper bounds = %v", got)
			}
		})
	}
}

func TestArrayElements(t *testing.T) {
	t.Run("null byte or boolean array store", func(t *testing.T) {
		p := build(t, []byte{core.OP_ACONST_NULL, core.OP_ICONST_0, core.OP_ICONST_1, core.OP_BASTORE, core.OP_RETURN}, "()V")
		s := solve(t, p)
		expectInt(t, s, web(t, p, record(t, p, 2).Results[0]), IntUnknown)
	})
	for _, tc := range []struct {
		desc        string
		load, store byte
		kind        IntKind
	}{
		{"[Z", core.OP_BALOAD, core.OP_BASTORE, IntBoolean},
		{"[B", core.OP_BALOAD, core.OP_BASTORE, IntByte},
		{"[C", core.OP_CALOAD, core.OP_CASTORE, IntChar},
		{"[S", core.OP_SALOAD, core.OP_SASTORE, IntShort},
		{"[I", core.OP_IALOAD, core.OP_IASTORE, IntInt},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			p := build(t, []byte{core.OP_ALOAD_0, core.OP_ICONST_0, tc.load, core.OP_POP,
				core.OP_ALOAD_0, core.OP_ICONST_0, core.OP_ICONST_1, tc.store, core.OP_RETURN}, "("+tc.desc+")V")
			s := solve(t, p)
			for _, item := range []struct {
				pc uint16
				k  IntKind
			}{{1, IntInt}, {2, tc.kind}, {5, IntInt}, {6, tc.kind}} {
				expectInt(t, s, web(t, p, record(t, p, item.pc).Results[0]), item.k)
			}
		})
	}
}

func TestFieldsAndCalls(t *testing.T) {
	for _, tc := range []struct {
		name           string
		op             byte
		instance, call bool
	}{
		{"static field", core.OP_PUTSTATIC, false, false},
		{"instance field", core.OP_PUTFIELD, true, false},
		{"static call", core.OP_INVOKESTATIC, false, true},
		{"virtual call", core.OP_INVOKEVIRTUAL, true, true},
		{"special call", core.OP_INVOKESPECIAL, true, true},
		{"interface call", core.OP_INVOKEINTERFACE, true, true},
		{"dynamic call", core.OP_INVOKEDYNAMIC, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var code []byte
			if tc.instance {
				code = append(code, core.OP_ALOAD_0)
			}
			argPC := uint16(len(code))
			code = append(code, core.OP_ICONST_1)
			desc := "Z"
			if tc.call {
				code = append(code, core.OP_LCONST_0, core.OP_ICONST_0, core.OP_ALOAD_0)
				desc = "(ZJSLT;)C"
			}
			pc := uint16(len(code))
			code = append(code, tc.op, 0, 1)
			switch tc.op {
			case core.OP_INVOKEINTERFACE:
				code = append(code, 6, 0)
			case core.OP_INVOKEDYNAMIC:
				code = append(code, 0, 0)
			}
			if tc.call {
				code = append(code, core.OP_POP)
			}
			code = append(code, core.OP_RETURN)
			p := build(t, code, "(LT;)V", desc)
			s := solve(t, p)
			expectInt(t, s, web(t, p, record(t, p, argPC).Results[0]), IntBoolean)
			if tc.call {
				expectInt(t, s, web(t, p, record(t, p, argPC+2).Results[0]), IntShort)
				expectInt(t, s, web(t, p, record(t, p, pc).Results[0]), IntChar)
				w := s.Webs[web(t, p, ssabuild.Origin{Kind: ssabuild.OriginParam})]
				if !slices.Equal(w.UpperClasses, []string{"T"}) {
					t.Fatal(w)
				}
			}
		})
	}
	for _, op := range []byte{core.OP_GETFIELD, core.OP_GETSTATIC} {
		code := []byte{}
		if op == core.OP_GETFIELD {
			code = append(code, core.OP_ALOAD_0)
		}
		pc := uint16(len(code))
		code = append(code, op, 0, 1, core.OP_POP, core.OP_RETURN)
		p := build(t, code, "(LT;)V", "B")
		expectInt(t, solve(t, p), web(t, p, record(t, p, pc).Results[0]), IntByte)
	}
}

func TestReferenceJoin(t *testing.T) {
	for _, tc := range []struct {
		name, ret, upper string
		exit             byte
	}{
		{"return", "LBase;", "Base", core.OP_ARETURN},
		{"throw", "V", "java/lang/Throwable", core.OP_ATHROW},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := []byte{core.OP_ILOAD_2, core.OP_IFEQ, 0, 8,
				core.OP_ALOAD_0, core.OP_ASTORE_3, core.OP_GOTO, 0, 5,
				core.OP_ALOAD_1, core.OP_ASTORE_3, core.OP_ALOAD_0, core.OP_ALOAD_3,
				core.OP_PUTFIELD, 0, 1, core.OP_ALOAD_3, tc.exit}
			merged := build(t, code, "(LLeft;LRight;Z)"+tc.ret, "LSink;")
			residual, err := ssalower.CoalesceWithOptions(merged.Lowered, ssalower.CoalesceOptions{ImmutableParamSlots: map[int]bool{0: true, 1: true}})
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range []*ssalower.CoalescedPlan{merged, residual} {
				s := solve(t, p)
				dst := web(t, p, record(t, p, 17).Uses[0])
				wantUpper := []string{"Sink", tc.upper}
				slices.Sort(wantUpper)
				if w := s.Webs[dst]; !slices.Equal(w.LowerClasses, []string{"Left", "Right"}) || !slices.Equal(w.UpperClasses, wantUpper) {
					t.Fatalf("join: %+v", w)
				}
				if p == residual {
					for slot, class := range []string{"Left", "Right"} {
						src := web(t, p, ssabuild.Origin{Kind: ssabuild.OriginParam, Slot: slot})
						w := s.Webs[src]
						sourceUpper := wantUpper
						if slot == 0 {
							// This source is also the receiver of the field write.
							sourceUpper = append(slices.Clone(wantUpper), "T")
							slices.Sort(sourceUpper)
						}
						if src == dst || !slices.Equal(w.LowerClasses, []string{class}) || !slices.Equal(w.UpperClasses, sourceUpper) {
							t.Fatalf("source %d: %+v, join %d", slot, w, dst)
						}
					}
				}
			}
		})
	}
}

func TestResidualMovesAndBudget(t *testing.T) {
	p := build(t, []byte{core.OP_ICONST_0, core.OP_POP, core.OP_ICONST_1, core.OP_IRETURN}, "()I")
	src := web(t, p, record(t, p, 0).Results[0])
	dst := web(t, p, record(t, p, 2).Results[0])
	first := ssalower.WebID(len(p.Webs) + 1)
	second := first + 1
	for _, id := range []ssalower.WebID{first, second} {
		p.Webs = append(p.Webs, ssalower.WebInfo{ID: id, Temporary: true, Type: frametransfer.T(frametransfer.Int)})
	}
	move := func(d, s ssalower.WebID) ssalower.Move {
		return ssalower.Move{Dst: ssalower.VarID(d), Src: ssalower.VarID(s)}
	}
	p.EntryMoves = []ssalower.Move{move(first, src)}
	p.Splits = []ssalower.SplitBlock{{Moves: []ssalower.Move{move(second, first)}}}
	p.Assigns = []ssalower.EdgeAssign{{Moves: []ssalower.Move{move(dst, second)}}}
	full := &ssabuild.LimitCounter{}
	want, err := SolveWithWorkCounter(p, full)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range p.Webs {
		expectInt(t, want, w.ID, IntInt)
	}
	for _, budget := range []uint64{1, full.Used / 2, full.Used - 1, full.Used} {
		c := &ssabuild.LimitCounter{Max: budget}
		got, err := SolveWithWorkCounter(p, c)
		if budget < full.Used {
			if got != nil || err == nil || !strings.Contains(err.Error(), "analysis_budget_exceeded") {
				t.Fatalf("budget %d returned %+v, %v", budget, got, err)
			}
		} else if err != nil || !reflect.DeepEqual(got, want) || c.Used != full.Used {
			t.Fatalf("exact budget %d used %d: %+v, %v", budget, c.Used, got, err)
		}
	}
}

func TestClassBoundsIndependentOfTraversalOrder(t *testing.T) {
	// Both branches feed the same local. Two stores impose the same upper
	// bound, and the array descriptor must survive the verifier join.
	p := build(t, []byte{
		core.OP_ILOAD_0, core.OP_IFEQ, 0, 10,
		core.OP_GETSTATIC, 0, 1, core.OP_ASTORE_1, core.OP_GOTO, 0, 7,
		core.OP_INVOKESTATIC, 0, 2, core.OP_ASTORE_1,
		core.OP_ALOAD_1, core.OP_DUP, core.OP_PUTSTATIC, 0, 3,
		core.OP_DUP, core.OP_PUTSTATIC, 0, 3, core.OP_ARETURN,
	}, "(Z)Ljava/lang/Object;", "[I", "()LItem;", "Ljava/io/Serializable;")
	out := web(t, p, record(t, p, 15).Uses[0])
	first := &ssabuild.LimitCounter{}
	want, err := SolveWithWorkCounter(p, first)
	if err != nil {
		t.Fatal(err)
	}
	w := want.Webs[out]
	if !slices.Equal(w.LowerClasses, []string{"Item", "[I"}) || !slices.Equal(w.UpperClasses, []string{"java/io/Serializable", "java/lang/Object"}) {
		t.Fatal(w)
	}
	slices.Reverse(p.Webs)
	slices.Reverse(p.Lowered.SSA.Instructions)
	slices.Reverse(p.Assigns)
	second := &ssabuild.LimitCounter{Max: first.Used}
	got, err := SolveWithWorkCounter(p, second)
	if err != nil || second.Used != first.Used || !reflect.DeepEqual(got, want) {
		t.Fatalf("reversed traversal used %d/%d: %+v, %v", second.Used, first.Used, got, err)
	}
}
