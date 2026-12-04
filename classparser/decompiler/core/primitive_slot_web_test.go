package core

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// Boolean reconstruction happens after stores have been simulated with the
// JVM's int computational type. A later length must not share the first ref,
// or recovering the flag's boolean type also turns the array length boolean.
func TestPrimitiveSlotStoresKeepDisjointIdentitiesBeforeTypeRecovery(t *testing.T) {
	for _, joined := range []bool{false, true} {
		first, read, next, last := op(OP_ISTORE_1, 1), op(OP_ILOAD_1, 2), op(OP_ISTORE_1, 3), op(OP_ILOAD_1, 4)
		read.Source = []*OpCode{first}
		next.Source = []*OpCode{read}
		last.Source = []*OpCode{next}
		if joined {
			last.Source = append(last.Source, first)
		}
		first.Target = []*OpCode{read}
		read.Target = []*OpCode{next}
		next.Target = []*OpCode{last}
		if joined {
			first.Target = append(first.Target, last)
		}
		d := NewDecompiler(nil, nil)
		d.opCodes = []*OpCode{first, read, next, last}
		d.FunctionType = types.NewJavaFuncType("()V", nil, types.NewJavaPrimer(types.JavaVoid))
		sim := NewStackSimulation(NewEmptyStackEntry(), map[int]*values.JavaRef{}, utils.NewRootVariableId())
		sim.Push(values.NewJavaLiteral(0, types.NewJavaPrimer(types.JavaInteger)))
		if err := d.calcOpcodeStackInfo(sim, first); err != nil {
			t.Fatal(err)
		}
		flag := sim.GetVar(1)
		invoke := op(OP_INVOKESTATIC, 2)
		invoke.stackConsumed = []values.JavaValue{values.NewSlotValue(flag, flag.Type())}
		d.invokeFuncCall[invoke] = &values.FunctionCallExpression{FuncType: types.NewJavaFuncType("(Z)V", []types.JavaType{types.NewJavaPrimer(types.JavaBoolean)}, types.NewJavaPrimer(types.JavaVoid))}
		sim.Push(values.NewJavaLiteral(12, types.NewJavaPrimer(types.JavaInteger)))
		if err := d.calcOpcodeStackInfo(sim, next); err != nil {
			t.Fatal(err)
		}
		length := sim.GetVar(1)
		if values.SameLocal(flag, length) != joined {
			t.Fatalf("stores share identity=%v, joined=%v, first=%s/%s next=%s/%s webs=%v", values.SameLocal(flag, length), joined, flag.VarUid, flag.Type().String(d.FunctionContext), length.VarUid, length.Type().String(d.FunctionContext), d.slotWebs().webOf)
		}
		if !joined {
			flag.ResetVarType(types.NewJavaPrimer(types.JavaBoolean))
			if p, ok := length.Type().RawType().(*types.JavaPrimer); !ok || p.Name != types.JavaInteger {
				t.Fatal("late boolean recovery corrupted a disjoint length")
			}
		}
	}
}

func TestPrimitiveStoreDisjointWebProof(t *testing.T) {
	for _, kind := range []string{"disjoint", "same web", "shared identity", "missing target", "missing owner", "unknown identity", "reference", "ambiguous zero", "ambiguous one", "numeric sink", "numeric comparison", "missing operand", "parameter reuse", "parameter phi", "unknown parameter"} {
		t.Run(kind, func(t *testing.T) {
			first, next := op(OP_ISTORE_1, 1), op(OP_ISTORE_1, 3)
			ref := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaBoolean))
			value := values.NewJavaLiteral(12, types.NewJavaPrimer(types.JavaInteger))
			d := &Decompiler{cachedSlotWebs: &slotWeb{webOf: map[*OpCode]int{first: 1, next: 2}, entryWeb: map[int]int{0: 1}}, opcodeIdToRef: map[*OpCode][][2]any{first: {{ref, true}}}}
			invoke := op(OP_INVOKESTATIC, 2)
			invoke.stackConsumed = []values.JavaValue{values.NewSlotValue(ref, ref.Type())}
			call := &values.FunctionCallExpression{FuncType: types.NewJavaFuncType("(Z)V", []types.JavaType{types.NewJavaPrimer(types.JavaBoolean)}, types.NewJavaPrimer(types.JavaVoid))}
			d.invokeFuncCall = map[*OpCode]*values.FunctionCallExpression{invoke: call}
			switch kind {
			case "same web":
				d.cachedSlotWebs.webOf[next] = 1
			case "shared identity":
				third := op(OP_ISTORE_1, 2)
				d.cachedSlotWebs.webOf[third] = 2
				d.opcodeIdToRef[third] = [][2]any{{ref, false}}
			case "missing target":
				delete(d.cachedSlotWebs.webOf, next)
			case "missing owner":
				delete(d.cachedSlotWebs.webOf, first)
			case "unknown identity":
				d.opcodeIdToRef = nil
			case "reference":
				value = values.NewJavaLiteral(nil, types.NewJavaClass("java.lang.Object"))
			case "ambiguous zero":
				value = values.NewJavaLiteral(0, types.NewJavaPrimer(types.JavaInteger))
			case "ambiguous one":
				value = values.NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger))
			case "numeric sink":
				call.FuncType.ParamTypes[0] = types.NewJavaPrimer(types.JavaInteger)
			case "numeric comparison":
				invoke.stackConsumed[0] = values.NewBinaryExpression(ref, value, values.NE, types.NewJavaPrimer(types.JavaBoolean))
			case "missing operand":
				invoke.stackConsumed = nil
			case "parameter reuse", "parameter phi", "unknown parameter":
				ref.IsParam = true
				d.opcodeIdToRef = nil
				d.Params = []values.JavaValue{ref}
				if kind == "parameter phi" {
					d.cachedSlotWebs.entryWeb[0] = 2
				} else if kind == "unknown parameter" {
					delete(d.cachedSlotWebs.entryWeb, 0)
				}
			}
			want := kind == "disjoint" || kind == "parameter reuse"
			if got := d.primitiveStoreStartsDisjointWeb(next, ref, value); got != want {
				t.Fatalf("disjoint proof=%v want=%v", got, want)
			}
		})
	}
}

func TestPrimitiveStoreUsesSolverEvidence(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		literal, oldSSA, oldSlot int
		proven, want             bool
	}{
		{"zero", 0, 1, 1, true, true},
		{"one", 1, 1, 1, true, true},
		{"same SSA web", 1, 2, 1, true, false},
		{"same slot partition", 1, 1, 2, true, false},
		{"unproved", 1, 1, 1, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, next := op(OP_ISTORE_1, 1), op(OP_ISTORE_1, 3)
			ref := values.NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaPrimer(types.JavaBoolean))
			value := values.NewJavaLiteral(tc.literal, types.NewJavaPrimer(types.JavaInteger))
			d := &Decompiler{
				ActiveSSA: &ActiveSSAPlan{
					StoreWebByPC:   map[uint16]int{1: tc.oldSSA, 3: 2},
					NonBooleanWebs: map[int]bool{2: tc.proven},
				},
				cachedSlotWebs: &slotWeb{webOf: map[*OpCode]int{first: tc.oldSlot, next: 2}},
				opcodeIdToRef:  map[*OpCode][][2]any{first: {{ref, true}}},
			}
			if got := d.primitiveStoreStartsDisjointWeb(next, ref, value); got != tc.want {
				t.Fatalf("disjoint proof=%v want=%v", got, tc.want)
			}
		})
	}
	t.Run("numeric consumer guards", func(t *testing.T) {
		store, load, sink := op(OP_ISTORE_1, 1), op(OP_ILOAD_1, 2), op(OP_PUTSTATIC, 3)
		sink.Source = []*OpCode{load}
		d := &Decompiler{ActiveSSA: &ActiveSSAPlan{
			StoreWebByPC: map[uint16]int{1: 1}, LoadWebByPC: map[uint16]int{2: 1},
			NonBooleanWebs: map[int]bool{1: true},
		}}
		value := values.NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger))
		if !d.storeWebHasNumericConsumer(store) || !d.localWebHasNumericConsumer(store, value) || !d.localWebHasNumericConsumer(sink, value) {
			t.Fatal("store and producer load should retain their numeric evidence")
		}
	})
}

func TestReferenceStoreDisjointSSAWebProof(t *testing.T) {
	for _, tc := range []string{"disjoint", "same slot partition", "same SSA web", "unknown SSA store", "same class bounds",
		"single class bound", "no previous store", "parameter", "receiver", "primitive value", "without SSA", "another overlapping store"} {
		t.Run(tc, func(t *testing.T) {
			first, next, other := op(OP_ASTORE_1, 1), op(OP_ASTORE_1, 3), op(OP_ASTORE_1, 5)
			typ := types.NewJavaClass("Left")
			ref := values.NewJavaRef(utils.NewRootVariableId(), nil, typ)
			value := values.NewJavaLiteral("left", typ)
			p := &ActiveSSAPlan{
				StoreWebByPC: map[uint16]int{1: 1, 3: 2, 5: 3},
				Webs: map[int]ActiveSSAWeb{
					1: {LowerClasses: []string{"Left"}},
					2: {LowerClasses: []string{"Left", "Right"}},
					3: {LowerClasses: []string{"Other", "Right"}},
				},
			}
			d := &Decompiler{
				ActiveSSA:      p,
				cachedSlotWebs: &slotWeb{webOf: map[*OpCode]int{first: 1, next: 2, other: 3}},
				opcodeIdToRef:  map[*OpCode][][2]any{first: {{ref, true}}, other: {{ref, false}}},
			}
			switch tc {
			case "same slot partition":
				d.cachedSlotWebs.webOf[first] = 2
			case "same SSA web":
				p.StoreWebByPC[1] = 2
			case "unknown SSA store":
				delete(p.StoreWebByPC, 1)
			case "same class bounds":
				p.Webs[1] = p.Webs[2]
			case "single class bound":
				p.Webs[2] = p.Webs[1]
			case "no previous store":
				d.opcodeIdToRef = nil
			case "parameter":
				ref.IsParam = true
			case "receiver":
				ref.IsThis = true
			case "primitive value":
				value = values.NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger))
			case "without SSA":
				d.ActiveSSA = nil
			case "another overlapping store":
				d.cachedSlotWebs.webOf[other] = 2
			}
			if got, want := d.referenceStoreStartsDisjointSSAWeb(next, ref, value), tc == "disjoint"; got != want {
				t.Fatalf("disjoint proof=%v want=%v", got, want)
			}
		})
	}
	t.Run("fresh reference on store", func(t *testing.T) {
		first, next := op(OP_ASTORE_1, 1), op(OP_ASTORE_1, 3)
		d := NewDecompiler(nil, nil)
		d.cachedSlotWebs = &slotWeb{webOf: map[*OpCode]int{first: 1, next: 2}}
		d.ActiveSSA = &ActiveSSAPlan{
			StoreWebByPC: map[uint16]int{1: 1, 3: 2},
			Webs: map[int]ActiveSSAWeb{
				1: {LowerClasses: []string{"Left"}},
				2: {LowerClasses: []string{"Left", "Right"}},
			},
		}
		typ := types.NewJavaClass("Left")
		sim := NewStackSimulation(NewEmptyStackEntry(), map[int]*values.JavaRef{}, utils.NewRootVariableId())
		sim.Push(values.NewJavaLiteral("first", typ))
		if err := d.calcOpcodeStackInfo(sim, first); err != nil {
			t.Fatal(err)
		}
		oldRef := sim.GetVar(1)
		sim.Push(values.NewJavaLiteral("second", typ))
		if err := d.calcOpcodeStackInfo(sim, next); err != nil {
			t.Fatal(err)
		}
		if newRef := sim.GetVar(1); oldRef == nil || newRef == nil || values.SameLocal(oldRef, newRef) {
			t.Fatal("the polymorphic store reused the concrete local")
		}
	})
}
