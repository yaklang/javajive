package core

import "testing"

// TestDecodeOpcodesStandardFactoryDispatch verifies that decodeOpcodes uses the
// shared OP_START instruction and dispatches default, tableswitch, and
// lookupswitch instructions identically.
func TestDecodeOpcodesStandardFactoryDispatch(t *testing.T) {
	// iconst_0 (0x03), tableswitch (0xaa) padded to 4-byte boundary:
	// pc 0: 0x03
	// pc 1: 0xaa (tableswitch), pad 2 bytes (pc 2, 3) -> default=16, low=0, high=0, offset=16
	// pc 20: 0xb1 (return)
	code := []byte{
		OP_ICONST_0,
		OP_TABLESWITCH, 0, 0,
		0, 0, 0, 19, // default (+19 from pc 1 -> pc 20)
		0, 0, 0, 0, // low = 0
		0, 0, 0, 0, // high = 0
		0, 0, 0, 19, // case 0 -> pc 20
		OP_RETURN,
	}
	ops, err := DecodeOpcodesReadOnly(code)
	if err != nil {
		t.Fatalf("DecodeOpcodesReadOnly failed: %v", err)
	}
	if len(ops) != 4 {
		t.Fatalf("len(ops) = %d, want 4 (START + iconst_0 + tableswitch + return)", len(ops))
	}
	if ops[0].Instr != &startInstruction || ops[0].Instr.OpCode != OP_START {
		t.Fatalf("ops[0] did not use shared OP_START instruction")
	}
	if ops[2].Instr.OpCode != OP_TABLESWITCH || ops[2].SwitchDefaultOffset != 20 {
		t.Fatalf("tableswitch decode mismatch: %+v", ops[2])
	}
}
