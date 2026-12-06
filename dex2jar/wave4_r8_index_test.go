package dex2jar

import (
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

func TestWave4R8FileIndexPreservesFirstMatchAndMetadataSizes(t *testing.T) {
	f := &model.File{
		Header: model.Header{
			StringIDsSize: 3,
			TypeIDsSize:   2,
			ProtoIDsSize:  2,
			MethodIDsSize: 2,
		},
		Strings: []string{"<init>", "dup", "dup"},
		Types: []model.Type{
			{DescriptorIndex: 1, Descriptor: "La/A;"},
			{DescriptorIndex: 1, Descriptor: "La/A;"},
		},
		Protos: []model.Proto{
			{ReturnType: "V"},
			{ReturnType: "V"},
		},
		Methods: []model.MethodID{
			{Class: "La/A;", Name: "<init>", ProtoIndex: 0},
			{Class: "La/A;", Name: "<init>", ProtoIndex: 0},
		},
	}
	indexes := make(map[*model.File]*r8FileIndex)
	idx := r8GetFileIndex(indexes, f)
	if r8GetFileIndex(indexes, f) != idx {
		t.Fatal("expected r8GetFileIndex to cache per *model.File")
	}
	// Duplicate existing entries must return their first-match index (matching linear scan).
	if got := r8EnsureString(f, idx, "dup"); got != 1 {
		t.Fatalf("r8EnsureString(dup) = %d, want 1", got)
	}
	if got := r8EnsureType(f, idx, "La/A;"); got != 0 {
		t.Fatalf("r8EnsureType(La/A;) = %d, want 0", got)
	}
	if got, ok := r8EnsureProto(f, idx, model.Proto{ReturnType: "V"}); !ok || got != 0 {
		t.Fatalf("r8EnsureProto(()V) = (%d, %v), want (0, true)", got, ok)
	}
	if got, ok := r8EnsureMethod(f, idx, "La/A;", "<init>", 0); !ok || got != 0 {
		t.Fatalf("r8EnsureMethod = (%d, %v), want (0, true)", got, ok)
	}

	// New entries must append, update Header sizes, and be immediately indexed.
	pIdx, ok := r8EnsureProto(f, idx, model.Proto{ReturnType: "V", Parameters: []string{"I", "Ljava/lang/String;"}})
	if !ok || pIdx != 2 {
		t.Fatalf("r8EnsureProto(new) = (%d, %v), want (2, true)", pIdx, ok)
	}
	if got, ok := r8EnsureProto(f, idx, model.Proto{ReturnType: "V", Parameters: []string{"I", "Ljava/lang/String;"}}); !ok || got != pIdx {
		t.Fatalf("r8EnsureProto(repeat) = (%d, %v), want (%d, true)", got, ok, pIdx)
	}
	mIdx, ok := r8EnsureMethod(f, idx, "Lb/B;", "<init>", pIdx)
	if !ok || mIdx != 2 {
		t.Fatalf("r8EnsureMethod(new) = (%d, %v), want (2, true)", mIdx, ok)
	}
	if got, ok := r8EnsureMethod(f, idx, "Lb/B;", "<init>", pIdx); !ok || got != mIdx {
		t.Fatalf("r8EnsureMethod(repeat) = (%d, %v), want (%d, true)", got, ok, mIdx)
	}
	if int(f.Header.StringIDsSize) != len(f.Strings) || int(f.Header.TypeIDsSize) != len(f.Types) ||
		int(f.Header.ProtoIDsSize) != len(f.Protos) || int(f.Header.MethodIDsSize) != len(f.Methods) {
		t.Fatalf("Header table sizes out of sync: %+v", f.Header)
	}
}

func TestWave4HasRawInitInvokePrefilter(t *testing.T) {
	methods := []model.MethodID{
		{Class: "La/A;", Name: "foo", ProtoIndex: 0},
		{Class: "La/A;", Name: "<init>", ProtoIndex: 0},
	}
	if hasRawInitInvoke(&model.Code{Instructions: []uint16{0x000e}}, methods) {
		t.Fatal("return-void should not trigger init prefilter")
	}
	if hasRawInitInvoke(&model.Code{Instructions: []uint16{0x1070, 0x0000, 0x0000}}, methods) {
		t.Fatal("invoke-direct to non-<init> method should not trigger init prefilter")
	}
	if !hasRawInitInvoke(&model.Code{Instructions: []uint16{0x1070, 0x0001, 0x0000}}, methods) {
		t.Fatal("invoke-direct to <init> must trigger init prefilter")
	}
	if !hasRawInitInvoke(&model.Code{Instructions: []uint16{0x0176, 0x0001, 0x0000}}, methods) {
		t.Fatal("invoke-direct/range to <init> must trigger init prefilter")
	}
	if !hasRawInitInvoke(&model.Code{Instructions: []uint16{0x000e}, PatchedMethods: map[uint32]uint32{0: 1}}, methods) {
		t.Fatal("code with PatchedMethods must conservatively trigger prefilter")
	}
}
