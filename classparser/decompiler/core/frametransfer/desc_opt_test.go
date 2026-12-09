package frametransfer

import (
	"testing"
	"unsafe"
)

func TestParseDescriptorKindsAndCountParityAndZeroAlloc(t *testing.T) {
	if sz := unsafe.Sizeof(Type{}); sz > 48 {
		t.Fatalf("sizeof(Type) = %d, want <= 48", sz)
	}
	valid := []string{
		"()V",
		"(I)I",
		"(ZBSCIJFDLjava/lang/String;[I[[Ljava/lang/Object;)Ljava/lang/String;",
		"(JJDD)[B",
	}
	var buf [16]Kind
	for _, desc := range valid {
		wantArgs, wantRet, wantHasRet, err := ParseDescriptor(desc)
		if err != nil {
			t.Fatalf("ParseDescriptor(%q) unexpected err: %v", desc, err)
		}
		gotKinds, gotRet, gotHasRet, err := ParseDescriptorKinds(buf[:0], desc)
		if err != nil {
			t.Fatalf("ParseDescriptorKinds(%q) unexpected err: %v", desc, err)
		}
		if len(gotKinds) != len(wantArgs) || gotHasRet != wantHasRet || !gotRet.Equal(wantRet) {
			t.Fatalf("ParseDescriptorKinds(%q) mismatch", desc)
		}
		for i, wt := range wantArgs {
			if gotKinds[i] != wt.Kind {
				t.Fatalf("ParseDescriptorKinds(%q)[%d] = %v, want %v", desc, i, gotKinds[i], wt.Kind)
			}
		}
		gotCount, gotCountRet, err := CountDescriptor(desc)
		if err != nil || gotCount != len(wantArgs) || gotCountRet != wantHasRet {
			t.Fatalf("CountDescriptor(%q) = (%d,%v,%v), want (%d,%v,nil)", desc, gotCount, gotCountRet, err, len(wantArgs), wantHasRet)
		}
	}
	invalid := []string{
		"",
		"I)V",
		"(I",
		"(I)",
		"(I)VV",
		"(I)II",
		"(L;)V",
		"(Ljava/lang/String)V",
		"([)V",
		"(Q)V",
	}
	for _, desc := range invalid {
		if _, _, _, err := ParseDescriptorKinds(buf[:0], desc); err == nil {
			t.Fatalf("ParseDescriptorKinds(%q) expected error", desc)
		}
		if _, _, err := CountDescriptor(desc); err == nil {
			t.Fatalf("CountDescriptor(%q) expected error", desc)
		}
	}
	if allocs := testing.AllocsPerRun(50, func() {
		if n, hasRet, err := CountDescriptor("(ILjava/lang/String;[J)Z"); err != nil || n != 3 || !hasRet {
			t.Fatalf("unexpected count result: %d %v %v", n, hasRet, err)
		}
	}); allocs != 0 {
		t.Fatalf("CountDescriptor allocated %v times, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		var localBuf [8]Kind
		if args, _, hasRet, err := ParseDescriptorKinds(localBuf[:0], "(ILjava/lang/String;[J)Z"); err != nil || len(args) != 3 || !hasRet {
			t.Fatalf("unexpected kinds result: %d %v %v", len(args), hasRet, err)
		}
	}); allocs != 0 {
		t.Fatalf("ParseDescriptorKinds allocated %v times, want 0", allocs)
	}
}
