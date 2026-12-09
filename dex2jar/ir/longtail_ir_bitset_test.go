package ir

import (
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

// TestBitsetLivenessAndMultiWordRegisters exercises multi-word (>64 register)
// bitset liveness, exception-handler register propagation, direct final-pass
// category materialization, and multi-pass constant/allocation buffer reuse.
func TestBitsetLivenessAndMultiWordRegisters(t *testing.T) {
	const owner = "Ldex/BitsetLiveness;"
	file := &model.File{
		Entry: "classes.dex",
		Types: []model.Type{
			{Descriptor: owner},
			{Descriptor: "I"},
			{Descriptor: "V"},
			{Descriptor: "Ljava/lang/Object;"},
			{Descriptor: "Ljava/lang/Exception;"},
		},
		Protos: []model.Proto{
			{ReturnType: "I", Parameters: []string{"I"}, ParameterTypes: []uint32{1}},
			{ReturnType: "V", Parameters: nil},
		},
		Methods: []model.MethodID{
			{Class: "Ljava/lang/Object;", Name: "<init>", ProtoIndex: 1},
		},
		Classes: []model.Class{
			{
				Descriptor:  owner,
				AccessFlags: 0x0001,
				Superclass:  "Ljava/lang/Object;",
			},
		},
	}

	// RegistersSize = 72 exercises 2 uint64 bitset words (word 0: v0..v63, word 1: v64..v71).
	// v71 is the incoming int parameter; v65 holds an untyped constant refined across
	// a try/catch handler; v0 and v1 alias a new-instance to exercise multi-def sorting.
	code := &model.Code{
		RegistersSize: 72,
		InsSize:       1,
		OutsSize:      1,
		Instructions: []uint16{
			// pc 0..1: const/16 v65, 42
			0x4113, 0x002a,
			// pc 2..3: new-instance v0, Object (type 3)
			0x0022, 0x0003,
			// pc 4: move-object v1, v0
			0x0107,
			// pc 5..7: invoke-direct {v0}, Object.<init>()V (method 0)
			0x1070, 0x0000, 0x0000,
			// pc 8..9: if-eq v0, v1, +2 (keeps both initialized aliases live post-ctor)
			0x1032, 0x0002,
			// pc 10..11: add-int v66, v65, v71
			0x4290, 0x4741,
			// pc 12: return v66
			0x420f,
			// pc 13 (catch handler): move-exception v2
			0x020d,
			// pc 14: return v65 (forces v65 live across try handler in word 1!)
			0x410f,
		},
		Tries: []model.Try{
			{
				StartAddress:     2,
				InstructionCount: 6,
				Handler: model.CatchHandler{
					Handlers: []model.TypedHandler{
						{TypeIndex: 4, Type: "Ljava/lang/Exception;", Address: 13},
					},
				},
			},
		},
	}

	enc := &model.EncodedMethod{
		Method:      model.MethodID{Class: owner, Name: "probe", ProtoIndex: 0},
		AccessFlags: 0x0009,
		Code:        code,
	}

	m, err := Build(Input{File: file, Class: &file.Classes[0], Method: enc})
	if err != nil {
		t.Fatalf("ir.Build failed: %v", err)
	}
	if m.CategoryStride != 72 {
		t.Fatalf("CategoryStride = %d, want 72", m.CategoryStride)
	}
	// At the handler return (last instruction), v65 must be typed Int via word-1 propagation.
	lastIdx := len(m.Instructions) - 1
	if got := m.CategoryAt(lastIdx, 65).Kind; got != Int {
		t.Fatalf("handler return v65 category = %v, want Int", got)
	}
	// Constructor at pc 5 initialized both aliases v0 and v1 in ascending register order.
	ctorIdx := -1
	for i := range m.Instructions {
		if m.Instructions[i].Offset == 5 {
			ctorIdx = i
			break
		}
	}
	if ctorIdx < 0 {
		t.Fatalf("missing constructor instruction at offset 5")
	}
	// After constructor (at pc 8), both v0 and v1 must be Reference(Object).
	addIdx := ctorIdx + 1
	if got := m.CategoryAt(addIdx, 0); got.Kind != Reference || got.Descriptor != "Ljava/lang/Object;" {
		t.Fatalf("post-ctor v0 = %+v, want Reference(Ljava/lang/Object;)", got)
	}
	if got := m.CategoryAt(addIdx, 1); got.Kind != Reference || got.Descriptor != "Ljava/lang/Object;" {
		t.Fatalf("post-ctor v1 = %+v, want Reference(Ljava/lang/Object;)", got)
	}
	// Exercise zero-word edge case of computeLivenessBits directly.
	computeLivenessBits(&Method{}, nil, nil, nil, 0)
}
