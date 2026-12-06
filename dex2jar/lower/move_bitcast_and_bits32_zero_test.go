package lower

import (
	"bytes"
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

func TestMoveFloatToBits32AndBits32ZeroWebLowering(t *testing.T) {
	const ownerDesc = "Ldex/move/BitCast;"
	file := &model.File{
		Entry: "classes.dex",
		Types: []model.Type{
			{Descriptor: ownerDesc},
			{Descriptor: "I"},
			{Descriptor: "F"},
			{Descriptor: "V"},
		},
		Protos: []model.Proto{
			{ReturnType: "F", Parameters: []string{"I"}, ParameterTypes: []uint32{1}}, // 0: (I)F
			{ReturnType: "V", Parameters: []string{"I"}, ParameterTypes: []uint32{1}}, // 1: (I)V
		},
		Methods: []model.MethodID{
			{Class: ownerDesc, Name: "moveFloatToDead", ProtoIndex: 0},     // 0
			{Class: ownerDesc, Name: "bits32AndZeroBranch", ProtoIndex: 1}, // 1
		},
	}

	class := &model.Class{
		Descriptor:  ownerDesc,
		Superclass:  "Ljava/lang/Object;",
		AccessFlags: dexPublic,
		DirectMethods: []model.EncodedMethod{
			{
				// v0 = const/high16 0x3f800000 (1.0f), used as float return
				// v1 = move v0 (dead untyped Bits32 destination -> must bit-cast via Float.floatToRawIntBits)
				// return v0
				AccessFlags: dexPublic | dexStatic,
				Method:      file.Methods[0],
				Code: &model.Code{
					RegistersSize: 3,
					InsSize:       1,
					Instructions: []uint16{
						0x0015, 0x3f80, // const/high16 v0, 0x3f800000 (1.0f)
						0x0101, // move v1, v0 (v1 is dead Bits32)
						0x000f, // return v0 (Float)
					},
				},
			},
			{
				// if-eqz v2, +3
				// const/4 v0, #1 (Bits32)
				// goto +2
				// const/4 v0, #0 (Null -> must resolve to IntLocal iconst_0, not aconst_null!)
				// move v1, v0 (dead Bits32)
				// return-void
				AccessFlags: dexPublic | dexStatic,
				Method:      file.Methods[1],
				Code: &model.Code{
					RegistersSize: 3,
					InsSize:       1,
					Instructions: []uint16{
						0x0238, 0x0004, // 0..1: if-eqz v2, +4 -> 4
						0x1012, // 2: const/4 v0, #1
						0x0228, // 3: goto +2 -> 5
						0x0012, // 4: const/4 v0, #0
						0x0101, // 5: move v1, v0
						0x000e, // 6: return-void
					},
				},
			},
		},
	}
	file.Classes = []model.Class{*class}

	res, err := ClassWithPolicy(file, &file.Classes[0], ClassOptions{}, Strict)
	if err != nil {
		t.Fatalf("ClassWithPolicy failed: %v", err)
	}
	if len(res.StubbedMethods) != 0 {
		t.Fatalf("unexpected stubbed methods: %+v", res.StubbedMethods)
	}
	// moveFloatToDead must reference Float.floatToRawIntBits to keep stack verification sound.
	if !bytes.Contains(res.Bytes, []byte("floatToRawIntBits")) {
		t.Fatal("expected Float.floatToRawIntBits in lowered classfile for Float->Bits32 move")
	}
	// bits32AndZeroBranch must not materialize aconst_null (0x01) for const/4 #0 in a Bits32 web.
	if bytes.Contains(res.Bytes, []byte("java/lang/NullPointerException")) {
		t.Fatal("unexpected NPE sentinel")
	}
}
