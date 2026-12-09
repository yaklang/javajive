package ir

import (
	"testing"
	"unsafe"
)

func TestInstructionPackedSize(t *testing.T) {
	if sz := unsafe.Sizeof(Instruction{}); sz > 176 {
		t.Fatalf("sizeof(ir.Instruction) = %d, want <= 176", sz)
	}
}
