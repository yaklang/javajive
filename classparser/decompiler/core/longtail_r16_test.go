package core

import "testing"

func TestAcyclicPhiHasCatchAncestorScopedToJoinDominator(t *testing.T) {
	mk := func(id int, pc uint16, opcode int) *OpCode {
		return &OpCode{Id: id, CurrentOffset: pc, Instr: &Instruction{OpCode: opcode}}
	}
	link := func(from, to *OpCode) {
		from.Target = append(from.Target, to)
		to.Source = append(to.Source, from)
	}

	t.Run("completed_try_catch_before_switch_allows_phi", func(t *testing.T) {
		// TryStart -> { tryBody, catchBody(IsCatch) } -> postTry -> lookupswitch -> { arm0, arm1, def } -> ireturn
		tryStart := mk(0, 10, OP_NOP)
		tryStart.IsTryCatchParent = true
		tryBody := mk(1, 20, OP_GOTO)
		catchBody := mk(2, 30, OP_ASTORE_1)
		catchBody.IsCatch = true
		postTry := mk(3, 40, OP_ILOAD_2)
		sw := mk(4, 41, OP_LOOKUPSWITCH)
		arm0 := mk(5, 60, OP_GOTO)
		arm1 := mk(6, 70, OP_GOTO)
		def := mk(7, 80, OP_ICONST_0)
		merge := mk(8, 81, OP_IRETURN)

		link(tryStart, tryBody)
		link(tryStart, catchBody)
		link(tryBody, postTry)
		link(catchBody, postTry)
		link(postTry, sw)
		link(sw, arm0)
		link(sw, arm1)
		link(sw, def)
		link(arm0, merge)
		link(arm1, merge)
		link(def, merge)

		if acyclicPhiHasCatchAncestor(merge) {
			t.Fatal("completed try/catch preceding dominating switch must not disable stack-phi lowering")
		}
	})

	t.Run("switch_inside_enclosing_catch_allows_phi", func(t *testing.T) {
		// TryStart -> catchStart(IsCatch) -> lookupswitch -> { arm0, def } -> ireturn
		tryStart := mk(0, 0, OP_NOP)
		tryStart.IsTryCatchParent = true
		catchStart := mk(1, 20, OP_ASTORE_1)
		catchStart.IsCatch = true
		sw := mk(2, 22, OP_TABLESWITCH)
		arm0 := mk(3, 40, OP_GOTO)
		def := mk(4, 45, OP_ICONST_0)
		merge := mk(5, 46, OP_IRETURN)

		link(tryStart, catchStart)
		link(catchStart, sw)
		link(sw, arm0)
		link(sw, def)
		link(arm0, merge)
		link(def, merge)

		if acyclicPhiHasCatchAncestor(merge) {
			t.Fatal("switch expression wholly inside a catch handler must not be rejected")
		}
	})

	t.Run("direct_try_catch_merge_rejected", func(t *testing.T) {
		// TryStart -> { tryPush, catchPush(IsCatch) } -> merge
		tryStart := mk(0, 0, OP_NOP)
		tryStart.IsTryCatchParent = true
		tryPush := mk(1, 10, OP_GOTO)
		catchEntry := mk(2, 20, OP_ASTORE_1)
		catchEntry.IsCatch = true
		catchPush := mk(3, 21, OP_ICONST_0)
		merge := mk(4, 22, OP_IRETURN)

		link(tryStart, tryPush)
		link(tryStart, catchEntry)
		link(catchEntry, catchPush)
		link(tryPush, merge)
		link(catchPush, merge)

		if !acyclicPhiHasCatchAncestor(merge) {
			t.Fatal("direct try/catch stack join must remain owned by protected stack-store lowering")
		}
	})

	t.Run("unclosed_try_catch_inside_switch_arm_rejected", func(t *testing.T) {
		// sw -> { arm0(TryStart -> { tryArm, catchArm(IsCatch) }), def } -> merge
		entry := mk(0, 0, OP_ILOAD_0)
		sw := mk(1, 1, OP_LOOKUPSWITCH)
		tryStart := mk(2, 20, OP_NOP)
		tryStart.IsTryCatchParent = true
		tryArm := mk(3, 25, OP_GOTO)
		catchArm := mk(4, 30, OP_ASTORE_1)
		catchArm.IsCatch = true
		catchGoto := mk(5, 32, OP_GOTO)
		def := mk(6, 40, OP_ICONST_0)
		merge := mk(7, 41, OP_IRETURN)

		link(entry, sw)
		link(sw, tryStart)
		link(sw, def)
		link(tryStart, tryArm)
		link(tryStart, catchArm)
		link(catchArm, catchGoto)
		link(tryArm, merge)
		link(catchGoto, merge)
		link(def, merge)

		if !acyclicPhiHasCatchAncestor(merge) {
			t.Fatal("switch arm with unclosed try/catch merging at switch join must be rejected")
		}
	})
}
