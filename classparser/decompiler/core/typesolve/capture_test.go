package typesolve

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssalower"
)

func TestCaptureProjection(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		bounds                 []string
		sig, lower, sink, want string
		conflict               bool
	}{
		{"unbounded", nil, "", "", object, object, false},
		{"extends number", []string{number}, "", "", number, number, false},
		{"erased signature", nil, "Ljava/util/List<Ljava/lang/Number;>;", "", collection, list, false},
		{"array of generic inner", nil, "[Lpkg/Outer<TT;>.Inner<TU;>;", "", object, "[Lpkg/Outer$Inner;", false},
		{"lower bounded read", nil, "", "Ljava/lang/Integer;", object, object, false},
		{"requires narrower type", []string{number}, "", "", "java/lang/Integer", number, true},
		{"intersection", []string{number, comparableClass}, "", "", comparableClass, comparableClass, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := build(t, []byte{core.OP_INVOKESTATIC, 0, 1, core.OP_ARETURN}, "()Ljava/lang/Object;", "()Ljava/lang/Object;")
			opts := Options{
				Captures: map[uint16]CaptureConstraint{0: {CaptureTokenID: 1}},
				GenericSites: map[uint16]GenericSiteConstraint{
					0: {UpperBoundClasses: tc.bounds, UpperBoundSignature: tc.sig, LowerBoundSignature: tc.lower},
					3: {SinkCaptureTokenID: 1, SinkExpectedDescriptor: descriptor(tc.sink)},
				},
			}
			s, err := SolveWithOptions(p, opts)
			if err != nil {
				t.Fatal(err)
			}
			w := s.Webs[web(t, p, record(t, p, 0).Results[0])]
			sig := tc.sig
			if sig == "" {
				sig = descriptor(tc.want)
			}
			if w.CaptureTokenID != 1 || w.CaptureUpperDescriptor != descriptor(tc.want) ||
				w.CaptureUpperSignature != sig || w.CaptureLowerSignature != tc.lower ||
				w.CaptureConflict || w.RefConflict != tc.conflict || w.SatisfiesUpperBounds == tc.conflict ||
				w.Descriptor != descriptor(tc.want) || slices.Contains(w.LowerClasses, object) {
				t.Fatalf("captured result: %+v", w)
			}
		})
	}
}

func TestCaptureJoinProvenance(t *testing.T) {
	for _, tc := range []struct {
		name, right                       string
		leftID, rightID, expected, wantID int
		wantClass                         string
		conflict                          bool
	}{
		{"same token", object, 1, 1, 1, 1, number, false},
		{"fresh capture", object, 1, 2, 1, 0, number, true},
		{"plain and capture", object, 1, 0, 1, 0, object, true},
		{"capture and null", "", 1, 0, 1, 1, number, false},
		{"wrong sink", "", 1, 0, 2, 1, number, true},
		{"ordinary producer", "", 0, 0, 1, 0, object, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, id := referenceJoin(t, object, tc.right, object)
			opts := Options{Captures: map[uint16]CaptureConstraint{}, GenericSites: map[uint16]GenericSiteConstraint{}}
			for _, ins := range p.Lowered.IR.Instrs {
				switch ins.Opcode {
				case core.OP_GETSTATIC:
					token := tc.leftID
					if ins.CPIndex == 2 {
						token = tc.rightID
					}
					if token != 0 {
						opts.Captures[ins.PC] = CaptureConstraint{CaptureTokenID: token, UpperBoundClasses: []string{number}}
					}
				case core.OP_PUTSTATIC:
					opts.GenericSites[ins.PC] = GenericSiteConstraint{SinkCaptureTokenID: tc.expected}
				}
			}
			full := &ssabuild.LimitCounter{}
			opts.Counter = full
			want, err := SolveWithOptions(p, opts)
			if err != nil {
				t.Fatal(err)
			}
			w := want.Webs[id]
			if w.ResolvedClass != tc.wantClass || w.CaptureTokenID != tc.wantID || w.CaptureConflict != tc.conflict || w.RefConflict {
				t.Fatalf("join: %+v", w)
			}
			slices.Reverse(p.Webs)
			slices.Reverse(p.Lowered.SSA.Instructions)
			opts.Counter = &ssabuild.LimitCounter{Max: full.Used}
			if got, err := SolveWithOptions(p, opts); err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("reversing the join: %+v, %v", got, err)
			}
			opts.Counter = &ssabuild.LimitCounter{Max: full.Used - 1}
			if got, err := SolveWithOptions(p, opts); got != nil || err == nil || !strings.Contains(err.Error(), "analysis_budget_exceeded") {
				t.Fatalf("short budget: %+v, %v", got, err)
			}
		})
	}
}

func TestNullWriteAndIndexedCaptureSink(t *testing.T) {
	p := build(t, []byte{core.OP_ACONST_NULL, core.OP_ALOAD_0, core.OP_INVOKESTATIC, 0, 1, core.OP_RETURN},
		"(Ljava/lang/Object;)V", "(Ljava/lang/Object;Ljava/lang/Object;)V")
	first := 0
	opts := Options{
		Captures:     map[uint16]CaptureConstraint{2: {SinkCaptureTokenID: 2}},
		GenericSites: map[uint16]GenericSiteConstraint{2: {SinkCaptureTokenID: 1, SinkOperandIndex: &first}},
	}
	s, err := SolveWithOptions(p, opts)
	if err != nil {
		t.Fatal(err)
	}
	rec := record(t, p, 2)
	if n, ordinary := s.Webs[web(t, p, rec.Uses[0])], s.Webs[web(t, p, rec.Uses[1])]; n.CaptureConflict || !ordinary.CaptureConflict {
		t.Fatalf("null: %+v, ordinary: %+v", n, ordinary)
	}
}

func TestCaptureAcrossResidualMoveCycle(t *testing.T) {
	p := build(t, []byte{core.OP_GETSTATIC, 0, 1, core.OP_POP, core.OP_ACONST_NULL, core.OP_ARETURN},
		"()Ljava/lang/Object;", "Ljava/lang/Object;")
	src := web(t, p, record(t, p, 0).Results[0])
	dst := web(t, p, record(t, p, 5).Uses[0])
	tmp := ssalower.WebID(len(p.Webs) + 1)
	p.Webs = append(p.Webs, ssalower.WebInfo{ID: tmp, Temporary: true, Type: frametransfer.RefOf(object)})
	move := func(d, s ssalower.WebID) ssalower.Move {
		return ssalower.Move{Src: ssalower.VarID(s), Dst: ssalower.VarID(d)}
	}
	p.EntryMoves = []ssalower.Move{move(tmp, src)}
	p.Assigns = []ssalower.EdgeAssign{{Moves: []ssalower.Move{move(dst, tmp), move(tmp, dst)}}}
	opts := Options{Captures: map[uint16]CaptureConstraint{0: {CaptureTokenID: 3, UpperBoundClasses: []string{number}}, 5: {SinkCaptureTokenID: 4}}}
	s, err := SolveWithOptions(p, opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []ssalower.WebID{src, tmp, dst} {
		w := s.Webs[id]
		if w.CaptureTokenID != 3 || w.CaptureUpperDescriptor != descriptor(number) || !w.CaptureConflict || w.RefConflict {
			t.Fatalf("residual web %d: %+v", id, w)
		}
	}
}
