package core

import (
	"slices"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

type delegationWord uint32

const (
	wordUnusable delegationWord = iota
	wordNormal1
	wordWide
	wordWideTail // locals only
	wordUninitThis
	wordUninitNew // add the NEW instruction's PC to identify its aliases
)

type delegationFrame struct {
	thisUninit bool
	stack      []delegationWord // a category-2 value occupies a single entry
	locals     []delegationWord
}

// The semantic CFG preserves the original JVM branches and handler edges when
// the structurer rewrites OpCode.Target. Follow both kinds of edges to a fixed
// point, applying JVMS 4.10.1.9 initialization to the normal successor only.
func (d *Decompiler) proveConstructorDelegation() int {
	g := d.semanticCFG
	if g == nil || g.Err != nil || len(g.Nodes) == 0 || len(g.Nodes) > 8192 ||
		d.FunctionContext.IsStatic || d.FunctionContext.ClassName == "" {
		return -1
	}
	params, ret, err := callbinding.Descriptor(d.FunctionContext.CurrentMethodDesc)
	if err != nil || ret != "V" {
		return -1
	}
	maxLocals, maxStack := d.CodeLimits.MaxLocals, d.CodeLimits.MaxStack
	if !d.CodeLimits.Present {
		// Standalone core callers may omit the Code attribute limits.
		maxLocals, maxStack = 1+2*len(params), 65535
		for _, op := range g.Nodes {
			if access := LocalAccessOf(op.Instr.OpCode); access.Read || access.Write {
				maxLocals = max(maxLocals, localSlot(op, access.Read)+access.Width)
			}
		}
	}
	if maxLocals < 1 || maxLocals > 65535 || maxStack < 0 || maxStack > 65535 ||
		d.Work.CheckAlloc(int64(len(g.Nodes))*64+int64(maxLocals)*4) != nil {
		return -1
	}
	self := strings.ReplaceAll(d.FunctionContext.ClassName, ".", "/")
	super := strings.ReplaceAll(d.CodeLimits.DirectSuperClass, ".", "/")
	entry := delegationFrame{thisUninit: true, locals: make([]delegationWord, maxLocals)}
	entry.locals[0] = wordUninitThis
	slot := 1
	for _, param := range params {
		word := delegationDescriptorWord(param)
		if slot >= maxLocals || word == wordWide && slot+1 >= maxLocals {
			return -1
		}
		entry.storeLocal(slot, word)
		slot++
		if word == wordWide {
			slot++
		}
	}

	states := make([]delegationFrame, len(g.Nodes))
	queued := make([]bool, len(g.Nodes))
	states[0], queued[0] = entry, true
	queue := []int{0}
	remaining := 1 << 20
	charge := func(work int) bool {
		remaining -= work
		return remaining >= 0 && d.Work.Charge(workbudget.CounterGraphScans, int64(work)) == nil
	}
	merge := func(op *OpCode, in delegationFrame) bool {
		index, ok := g.order[op]
		if !ok {
			return false
		}
		current := &states[index]
		changed := current.locals == nil
		if changed {
			*current = delegationFrame{in.thisUninit, slices.Clone(in.stack), slices.Clone(in.locals)}
		} else {
			if current.thisUninit != in.thisUninit || !slices.Equal(current.stack, in.stack) {
				return false
			}
			for i, word := range in.locals {
				if current.locals[i] != word && current.locals[i] != wordUnusable {
					if !changed {
						current.locals = slices.Clone(current.locals)
						changed = true
					}
					current.locals[i] = wordUnusable
				}
			}
		}
		if changed && !queued[index] {
			queue = append(queue, index)
			queued[index] = true
		}
		return true
	}

	delegationSite, lastUninitialized := -1, -1
	allocations := make(map[delegationWord]string)
	for head := 0; head < len(queue); head++ {
		index := queue[head]
		queued[index] = false
		op, before := g.Nodes[index], states[index]
		pc := int(op.CurrentOffset)
		if before.thisUninit {
			lastUninitialized = max(lastUninitialized, pc)
		}
		if !charge(1 + len(before.locals) + len(before.stack)) {
			return -1
		}
		after := delegationFrame{before.thisUninit, slices.Clone(before.stack), slices.Clone(before.locals)}
		initialized, ok := d.transferDelegation(op, &after, self, super, allocations)
		if !ok || !after.fitsStack(maxStack) {
			return -1
		}
		if initialized == wordUninitThis {
			if delegationSite >= 0 && delegationSite != index {
				return -1
			}
			delegationSite = index
		}
		normalSuccessor := false
		var handler delegationFrame
		for _, edgeIndex := range g.outgoing[op] {
			edge := g.Edges[edgeIndex]
			if !charge(1 + len(before.locals) + len(after.stack)) {
				return -1
			}
			if edge.Kind == EdgeException {
				if handler.locals == nil {
					handler = delegationFrame{before.thisUninit, []delegationWord{wordNormal1}, before.locals}
					if initialized != wordUnusable {
						handler.locals = slices.Clone(before.locals)
						replaceDelegationWord(handler.locals, initialized, wordUnusable)
					}
				}
				if maxStack < 1 || !merge(edge.To, handler) {
					return -1
				}
			} else {
				normalSuccessor = true
				if !merge(edge.To, after) {
					return -1
				}
			}
		}
		if !normalSuccessor && op.Instr.OpCode != OP_RETURN && op.Instr.OpCode != OP_ATHROW {
			return -1
		}
	}
	if delegationSite < 0 {
		return -1
	}
	pc := int(g.Nodes[delegationSite].CurrentOffset)
	if lastUninitialized > pc {
		return -1
	}
	return pc
}

func delegationDescriptorWord(desc string) delegationWord {
	if desc == "J" || desc == "D" {
		return wordWide
	}
	return wordNormal1
}

func replaceDelegationWord(words []delegationWord, old, replacement delegationWord) {
	for i, word := range words {
		if word == old {
			words[i] = replacement
		}
	}
}

func (f *delegationFrame) fitsStack(limit int) bool {
	slots := len(f.stack)
	for _, word := range f.stack {
		if word == wordWide {
			slots++
		}
	}
	return slots <= limit
}

func (f *delegationFrame) pop(want delegationWord) bool {
	n := len(f.stack)
	if n == 0 || f.stack[n-1] != want {
		return false
	}
	f.stack = f.stack[:n-1]
	return true
}

func (f *delegationFrame) storeLocal(slot int, word delegationWord) {
	if f.locals[slot] == wordWideTail {
		f.locals[slot-1] = wordUnusable
	}
	if f.locals[slot] == wordWide {
		f.locals[slot+1] = wordUnusable
	}
	if word == wordWide {
		if f.locals[slot+1] == wordWide {
			f.locals[slot+2] = wordUnusable
		}
		f.locals[slot+1] = wordWideTail
	}
	f.locals[slot] = word
}

func (f *delegationFrame) transferLocal(op *OpCode, access LocalAccess) bool {
	code := op.Instr.OpCode
	slot := localSlot(op, access.Read)
	if slot < 0 || slot+access.Width > len(f.locals) || code == OP_RET {
		return false
	}
	word := wordNormal1
	if access.Width == 2 {
		word = wordWide
	}
	if access.Read {
		actual := f.locals[slot]
		if actual != word && !(isReferenceLoadOpcode(code) && actual >= wordUninitThis) {
			return false
		}
		if code != OP_IINC {
			f.stack = append(f.stack, actual)
		}
		return true
	}
	if n := len(f.stack); n > 0 && isReferenceStoreOpcode(code) && f.stack[n-1] >= wordUninitThis {
		word = f.stack[n-1]
	}
	if !f.pop(word) {
		return false
	}
	f.storeLocal(slot, word)
	return true
}

// stackGroup finds the start of a group of complete values totaling slots.
func (f *delegationFrame) stackGroup(end, slots int) int {
	for end > 0 && slots > 0 {
		end--
		slots--
		if f.stack[end] == wordWide {
			slots--
		}
	}
	if slots != 0 {
		return -1
	}
	return end
}

func (f *delegationFrame) manipulateStack(code int) bool {
	top, below := 1, 0
	switch code {
	case OP_POP2, OP_DUP2:
		top = 2
	case OP_DUP_X1, OP_SWAP:
		below = 1
	case OP_DUP_X2:
		below = 2
	case OP_DUP2_X1:
		top, below = 2, 1
	case OP_DUP2_X2:
		top, below = 2, 2
	}
	end := len(f.stack)
	middle := f.stackGroup(end, top)
	if middle < 0 {
		return false
	}
	start := f.stackGroup(middle, below)
	if start < 0 {
		return false
	}
	switch code {
	case OP_POP, OP_POP2:
		f.stack = f.stack[:middle]
	case OP_SWAP:
		f.stack[start], f.stack[middle] = f.stack[middle], f.stack[start]
	default:
		var moved [2]delegationWord
		n := copy(moved[:], f.stack[middle:])
		f.stack = append(f.stack, moved[:n]...)
		copy(f.stack[start+n:], f.stack[start:end])
		copy(f.stack[start:], moved[:n])
	}
	return true
}

func (d *Decompiler) transferDelegation(op *OpCode, f *delegationFrame, self, super string, allocations map[delegationWord]string) (delegationWord, bool) {
	code := op.Instr.OpCode
	if access := LocalAccessOf(code); access.Read || access.Write {
		return wordUnusable, f.transferLocal(op, access)
	}
	switch code {
	case OP_NOP, OP_GOTO, OP_GOTO_W:
		return wordUnusable, true
	case OP_RETURN:
		return wordUnusable, !f.thisUninit
	case OP_IRETURN, OP_LRETURN, OP_FRETURN, OP_DRETURN, OP_ARETURN:
		return wordUnusable, false
	case OP_POP, OP_POP2, OP_DUP, OP_DUP_X1, OP_DUP_X2, OP_DUP2, OP_DUP2_X1, OP_DUP2_X2, OP_SWAP:
		return wordUnusable, f.manipulateStack(code)
	case OP_LDC, OP_LDC_W, OP_LDC2_W:
		index, _, ok := constantPoolOperand(op)
		if !ok {
			return wordUnusable, false
		}
		value, err := safeConstantPoolLookup(d.ConstantPoolLiteralGetter, index)
		if err != nil {
			return wordUnusable, false
		}
		typ := value.Type()
		if typ == nil {
			return wordUnusable, false
		}
		word := wordNormal1
		if _, classLiteral := value.(*values.JavaClassValue); !classLiteral {
			if primitive, ok := typ.RawType().(*types.JavaPrimer); ok &&
				(primitive.Name == types.JavaLong || primitive.Name == types.JavaDouble) {
				word = wordWide
			}
		}
		if (word == wordWide) != (code == OP_LDC2_W) {
			return wordUnusable, false
		}
		f.stack = append(f.stack, word)
		return wordUnusable, true
	case OP_NEW:
		index, _, ok := constantPoolOperand(op)
		if !ok {
			return wordUnusable, false
		}
		value, _ := safeConstantPoolLookup(d.constantPoolGetter, index)
		class, ok := value.(*values.JavaClassValue)
		if !ok || class == nil {
			return wordUnusable, false
		}
		name, ok := types.ClassFQNOf(class.JavaType)
		word := wordUninitNew + delegationWord(op.CurrentOffset)
		if !ok || slices.Contains(f.stack, word) {
			return wordUnusable, false
		}
		allocations[word] = strings.ReplaceAll(name, ".", "/")
		replaceDelegationWord(f.locals, word, wordUnusable)
		f.stack = append(f.stack, word)
		return wordUnusable, true
	case OP_INVOKEVIRTUAL, OP_INVOKESPECIAL, OP_INVOKESTATIC, OP_INVOKEINTERFACE, OP_INVOKEDYNAMIC:
		return d.transferDelegationInvoke(op, f, self, super, allocations)
	case OP_GETSTATIC, OP_PUTSTATIC, OP_GETFIELD, OP_PUTFIELD:
		return wordUnusable, d.transferDelegationField(op, f, self)
	case OP_MULTIANEWARRAY:
		if len(op.Data) != 3 || op.Data[2] == 0 {
			return wordUnusable, false
		}
	}

	pops, pushes, known := d.opcodeStackDelta(op)
	if !known {
		return wordUnusable, false
	}
	first, second, result := wordNormal1, wordNormal1, wordNormal1
	switch code {
	case OP_LCONST_0, OP_LCONST_1, OP_DCONST_0, OP_DCONST_1, OP_LALOAD, OP_DALOAD,
		OP_I2L, OP_I2D, OP_F2L, OP_F2D:
		result = wordWide
	case OP_LADD, OP_LSUB, OP_LMUL, OP_LDIV, OP_LREM, OP_LAND, OP_LOR, OP_LXOR,
		OP_DADD, OP_DSUB, OP_DMUL, OP_DDIV, OP_DREM:
		first, second, result = wordWide, wordWide, wordWide
	case OP_LSHL, OP_LSHR, OP_LUSHR:
		second, result = wordWide, wordWide
	case OP_LNEG, OP_DNEG, OP_L2D, OP_D2L:
		first, result = wordWide, wordWide
	case OP_L2I, OP_L2F, OP_D2I, OP_D2F, OP_LASTORE, OP_DASTORE:
		first = wordWide
	case OP_LCMP, OP_DCMPL, OP_DCMPG:
		first, second = wordWide, wordWide
	}
	for i := 0; i < pops; i++ {
		if !f.pop(first) {
			return wordUnusable, false
		}
		first, second = second, wordNormal1
	}
	if pushes == 1 {
		f.stack = append(f.stack, result)
	}
	return wordUnusable, true
}

func (d *Decompiler) delegationMember(op *OpCode) *values.JavaClassMember {
	index, _, ok := constantPoolOperand(op)
	if !ok {
		return nil
	}
	value, _ := safeConstantPoolLookup(d.constantPoolGetter, index)
	member, _ := value.(*values.JavaClassMember)
	return member
}

func (d *Decompiler) transferDelegationInvoke(op *OpCode, f *delegationFrame, self, super string, allocations map[delegationWord]string) (initialized delegationWord, ok bool) {
	code := op.Instr.OpCode
	var owner, name, desc string
	if code == OP_INVOKEDYNAMIC {
		if d.ConstantPoolInvokeDynamicInfo == nil || len(op.Data) != 4 {
			return wordUnusable, false
		}
		// The dynamic call-site getter panics on invalid pool entries.
		defer func() {
			if recover() != nil {
				initialized, ok = wordUnusable, false
			}
		}()
		_, name, desc = d.ConstantPoolInvokeDynamicInfo(int(Convert2bytesToInt(op.Data)))
	} else {
		member := d.delegationMember(op)
		if member == nil {
			return wordUnusable, false
		}
		owner, name, desc = strings.ReplaceAll(member.Name, ".", "/"), member.Member, member.Description
	}
	params, ret, err := callbinding.Descriptor(desc)
	if err != nil {
		return wordUnusable, false
	}
	for i := len(params) - 1; i >= 0; i-- {
		if !f.pop(delegationDescriptorWord(params[i])) {
			return wordUnusable, false
		}
	}
	if name == "<init>" {
		n := len(f.stack)
		if code != OP_INVOKESPECIAL || ret != "V" || n == 0 {
			return wordUnusable, false
		}
		receiver := f.stack[n-1]
		switch {
		case receiver == wordUninitThis:
			if !f.thisUninit || (owner != self && (super == "" || owner != super)) {
				return wordUnusable, false
			}
			f.thisUninit = false
		case receiver >= wordUninitNew:
			if owner == "" || allocations[receiver] != owner {
				return wordUnusable, false
			}
		default:
			return wordUnusable, false
		}
		f.stack = f.stack[:n-1]
		replaceDelegationWord(f.stack, receiver, wordNormal1)
		replaceDelegationWord(f.locals, receiver, wordNormal1)
		return receiver, true
	}
	if code != OP_INVOKESTATIC && code != OP_INVOKEDYNAMIC && !f.pop(wordNormal1) {
		return wordUnusable, false
	}
	if ret != "V" {
		f.stack = append(f.stack, delegationDescriptorWord(ret))
	}
	return wordUnusable, true
}

func (d *Decompiler) transferDelegationField(op *OpCode, f *delegationFrame, self string) bool {
	member := d.delegationMember(op)
	if member == nil {
		return false
	}
	_, desc, err := callbinding.Descriptor("()" + member.Description)
	if err != nil || desc == "V" {
		return false
	}
	word := delegationDescriptorWord(desc)
	switch op.Instr.OpCode {
	case OP_PUTSTATIC:
		return f.pop(word)
	case OP_PUTFIELD:
		if !f.pop(word) {
			return false
		}
		if f.pop(wordNormal1) {
			return true
		}
		return strings.ReplaceAll(member.Name, ".", "/") == self && f.pop(wordUninitThis)
	case OP_GETFIELD:
		if !f.pop(wordNormal1) {
			return false
		}
	}
	f.stack = append(f.stack, word)
	return true
}
