package lower

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/yaklang/javajive/dex2jar/ir"
	"github.com/yaklang/javajive/dex2jar/model"
)

const (
	nullDescriptor        = "<null>"
	maxPooledRefStateSets = 65536
)

// descriptorSet is an immutable sorted set. The common singleton case is stored
// inline in single to avoid heap slice allocations during reference dataflow;
// multi holds 2+ sorted descriptors when sets merge.
type descriptorSet struct {
	single string
	multi  []string
}

func (d descriptorSet) isEmpty() bool {
	return d.single == "" && len(d.multi) == 0
}

func (d descriptorSet) len() int {
	if d.single != "" {
		return 1
	}
	return len(d.multi)
}

// referenceState is a dense slice indexed by DEX register number. Using a flat
// slice eliminates per-block map allocations, hashing, and bucket scanning while
// keeping descriptorSet sharing immutable.
type referenceState []descriptorSet

func (s referenceState) setOne(register uint16, descriptor string) {
	if descriptor == "" || int(register) >= len(s) {
		return
	}
	s[register] = descriptorSet{single: descriptor}
}

func (s referenceState) set(register uint16, descriptors descriptorSet) {
	if int(register) >= len(s) {
		return
	}
	if descriptors.isEmpty() {
		s[register] = descriptorSet{}
		return
	}
	s[register] = descriptors
}

func descriptorSetsEqual(left, right descriptorSet) bool {
	if left.single != right.single {
		return false
	}
	if left.single != "" {
		return true
	}
	return slices.Equal(left.multi, right.multi)
}

func unionDescriptorSets(left, right descriptorSet) descriptorSet {
	if left.isEmpty() {
		return right
	}
	if right.isEmpty() {
		return left
	}
	if left.single != "" && right.single != "" {
		if left.single == right.single {
			return left
		}
		if left.single < right.single {
			return descriptorSet{multi: []string{left.single, right.single}}
		}
		return descriptorSet{multi: []string{right.single, left.single}}
	}
	var leftBuf, rightBuf [1]string
	leftElems := left.multi
	if left.single != "" {
		leftBuf[0] = left.single
		leftElems = leftBuf[:]
	}
	rightElems := right.multi
	if right.single != "" {
		rightBuf[0] = right.single
		rightElems = rightBuf[:]
	}
	if len(leftElems) == 1 && slices.Contains(rightElems, leftElems[0]) {
		return right
	}
	newCount := 0
	for _, descriptor := range rightElems {
		present := false
		for _, existing := range leftElems {
			if existing == descriptor {
				present = true
				break
			}
		}
		if !present {
			newCount++
		}
	}
	if newCount == 0 {
		// No new descriptor: keep sharing the original immutable set instead of
		// retaining a fresh identical copy on every fixpoint pass.
		return left
	}
	out := make([]string, len(leftElems), len(leftElems)+newCount)
	copy(out, leftElems)
	for _, descriptor := range rightElems {
		present := false
		for _, existing := range out {
			if existing == descriptor {
				present = true
				break
			}
		}
		if !present {
			out = append(out, descriptor)
		}
	}
	sort.Strings(out)
	return descriptorSet{multi: out}
}

func (l *methodLowerer) validateReferenceUses() error {
	numBlocks := len(l.method.Blocks)
	if numBlocks == 0 {
		return nil
	}
	registerCount := int(l.method.Code.RegistersSize)
	initEntry := func(entry referenceState) {
		parameter := int(l.method.Code.RegistersSize - l.method.Code.InsSize)
		if l.encoded.AccessFlags&dexStatic == 0 {
			entry.setOne(uint16(parameter), l.class.Descriptor)
			parameter++
		}
		for _, descriptor := range l.method.Proto.Parameters {
			kind, _ := ir.DescriptorCategory(descriptor)
			if kind == ir.Reference && parameter < registerCount {
				entry.setOne(uint16(parameter), descriptor)
			}
			// A category-2 parameter occupies two registers, so later parameters
			// start after both of them.
			parameter += kind.Words()
		}
	}
	if numBlocks == 1 && len(l.method.Blocks[0].Predecessors) == 0 {
		if !l.method.Blocks[0].Reachable {
			return nil
		}
		var stackEntry [16]descriptorSet
		var entry referenceState
		if registerCount <= len(stackEntry) {
			entry = referenceState(stackEntry[:registerCount])
		} else {
			arena := acquireRefValidateArena()
			defer arena.release()
			arena.slab = allocZeroed(arena.slab, registerCount, 512)
			entry = referenceState(arena.slab[:registerCount])
		}
		initEntry(entry)
		for _, instructionIndex := range l.method.Blocks[0].Instructions {
			if err := l.checkReferenceInstruction(instructionIndex, entry); err != nil {
				return err
			}
			l.transferReferences(instructionIndex, entry)
		}
		return nil
	}
	arena := acquireRefValidateArena()
	defer arena.release()

	slabSize := numBlocks * registerCount
	needTotal := slabSize*2 + registerCount*3
	arena.slab = allocZeroed(arena.slab, needTotal, 512)
	inSlab := arena.slab[:slabSize]
	outSlab := arena.slab[slabSize : slabSize*2]
	entry := referenceState(arena.slab[slabSize*2 : slabSize*2+registerCount])
	merged := referenceState(arena.slab[slabSize*2+registerCount : slabSize*2+registerCount*2])
	state := referenceState(arena.slab[slabSize*2+registerCount*2 : needTotal])
	initEntry(entry)

	arena.in = allocZeroed(arena.in, numBlocks, 32)
	arena.out = allocZeroed(arena.out, numBlocks, 32)
	in := arena.in
	out := arena.out
	for index := range l.method.Blocks {
		in[index] = referenceState(inSlab[index*registerCount : (index+1)*registerCount])
		out[index] = referenceState(outSlab[index*registerCount : (index+1)*registerCount])
	}
	copy(in[0], entry)

	// Precompute handler protected-block indices and reverse notifications once
	// so the dirty worklist never rescans protected lists or unchanged blocks.
	type refHandlerInfo struct {
		normalPreds []int
		byBlock     map[int]map[int]bool
	}
	hasHandlers := false
	for _, block := range l.method.Blocks {
		if block.Handler && block.Reachable {
			hasHandlers = true
			break
		}
	}
	var handlerInfos []*refHandlerInfo
	var protHandlersByBlock [][]int
	if hasHandlers {
		handlerInfos = make([]*refHandlerInfo, numBlocks)
		protHandlersByBlock = make([][]int, numBlocks)
		protSeen := make([]map[int]bool, numBlocks)
		for blockIndex, block := range l.method.Blocks {
			if !block.Handler || !block.Reachable {
				continue
			}
			info := &refHandlerInfo{}
			if len(block.Protected) > 0 {
				info.byBlock = make(map[int]map[int]bool)
				for _, instructionIndex := range block.Protected {
					pb := l.blockOfInstruction(instructionIndex)
					if pb < 0 {
						continue
					}
					if info.byBlock[pb] == nil {
						info.byBlock[pb] = make(map[int]bool)
					}
					info.byBlock[pb][instructionIndex] = true
					if protSeen[pb] == nil {
						protSeen[pb] = make(map[int]bool)
					}
					if !protSeen[pb][blockIndex] {
						protSeen[pb][blockIndex] = true
						protHandlersByBlock[pb] = append(protHandlersByBlock[pb], blockIndex)
					}
				}
				for _, pred := range block.Predecessors {
					if info.byBlock[pred] == nil && l.method.Blocks[pred].Reachable {
						info.normalPreds = append(info.normalPreds, pred)
					}
				}
			} else {
				for _, pred := range block.Predecessors {
					if l.method.Blocks[pred].Reachable {
						info.normalPreds = append(info.normalPreds, pred)
					}
				}
			}
			handlerInfos[blockIndex] = info
		}
	}

	arena.inQueue = allocZeroed(arena.inQueue, numBlocks, 32)
	inQueue := arena.inQueue
	worklist := allocSliceCap(arena.worklist, numBlocks, 32)
	for i := range l.method.Blocks {
		if l.method.Blocks[i].Reachable {
			inQueue[i] = true
			worklist = append(worklist, i)
		}
	}
	stepLimit := (numBlocks*int(l.method.Code.RegistersSize+1) + 1) * (numBlocks + 1)
	if stepLimit < 1024 {
		stepLimit = 1024
	}
	steps := 0
	for head := 0; head < len(worklist); head++ {
		steps++
		if steps > stepLimit {
			arena.worklist = worklist
			return methodDiagnostic(l.method.Context, nil, "cfg", fmt.Errorf("reference descriptor analysis did not converge"))
		}
		blockIndex := worklist[head]
		inQueue[blockIndex] = false
		block := l.method.Blocks[blockIndex]
		inChanged := false
		if blockIndex != 0 || len(block.Predecessors) > 0 {
			if blockIndex == 0 {
				copy(merged, entry)
			} else {
				clear(merged)
			}
			if hasHandlers && block.Handler {
				info := handlerInfos[blockIndex]
				for _, pred := range info.normalPreds {
					mergeReferenceState(merged, out[pred])
				}
				for pb, wanted := range info.byBlock {
					copy(state, in[pb])
					for _, instructionIndex := range l.method.Blocks[pb].Instructions {
						if wanted[instructionIndex] {
							mergeReferenceState(merged, state)
						}
						l.transferReferences(instructionIndex, state)
					}
				}
			} else {
				for _, predecessor := range block.Predecessors {
					if !l.method.Blocks[predecessor].Reachable {
						continue
					}
					mergeReferenceState(merged, out[predecessor])
				}
			}
			if !referenceStatesEqual(in[blockIndex], merged) {
				copy(in[blockIndex], merged)
				inChanged = true
			}
		}
		copy(state, in[blockIndex])
		for _, instructionIndex := range block.Instructions {
			l.transferReferences(instructionIndex, state)
		}
		outChanged := false
		if !referenceStatesEqual(out[blockIndex], state) {
			copy(out[blockIndex], state)
			outChanged = true
		}
		if outChanged {
			for _, succ := range block.Successors {
				if l.method.Blocks[succ].Reachable && !inQueue[succ] {
					inQueue[succ] = true
					worklist = append(worklist, succ)
				}
			}
		}
		if hasHandlers && inChanged {
			for _, h := range protHandlersByBlock[blockIndex] {
				if !inQueue[h] {
					inQueue[h] = true
					worklist = append(worklist, h)
				}
			}
		}
	}
	arena.worklist = worklist
	for blockIndex, block := range l.method.Blocks {
		if !block.Reachable {
			continue
		}
		copy(state, in[blockIndex])
		for _, instructionIndex := range block.Instructions {
			if err := l.checkReferenceInstruction(instructionIndex, state); err != nil {
				return err
			}
			l.transferReferences(instructionIndex, state)
		}
	}
	return nil
}

func (l *methodLowerer) checkReferenceInstruction(index int, state referenceState) error {
	instruction := &l.method.Instructions[index]
	if allocation, ok := l.allocationByCtor[index]; ok {
		// The constructor consumes the value new-instance produced: the alias
		// registers hold that object, not whatever an earlier lifetime left
		// behind.
		for _, register := range allocation.AliasRegisters {
			state.setOne(register, allocation.Descriptor)
		}
	}
	check := func(register uint16, expected, role string) error {
		if !isReferenceKind(l.method.CategoryAt(index, register).Kind) {
			return methodDiagnostic(l.method.Context, instruction, "", fmt.Errorf("%s v%d is not a reference", role, register))
		}
		ds := state[register]
		if ds.isEmpty() {
			return methodDiagnostic(l.method.Context, instruction, "", fmt.Errorf("%s v%d has no provable reference descriptor", role, register))
		}
		if ds.single != "" {
			if !l.provablyAssignable(ds.single, expected) {
				return methodDiagnostic(l.method.Context, instruction, "", fmt.Errorf("%s v%d descriptor %q is not provably assignable to %q", role, register, ds.single, expected))
			}
			return nil
		}
		for _, actual := range ds.multi {
			if !l.provablyAssignable(actual, expected) {
				return methodDiagnostic(l.method.Context, instruction, "", fmt.Errorf("%s v%d descriptor %q is not provably assignable to %q", role, register, actual, expected))
			}
		}
		return nil
	}
	checkInvokeArgs := func(proto model.Proto, start int) error {
		argument := start
		for _, descriptor := range proto.Parameters {
			kind, _ := ir.DescriptorCategory(descriptor)
			if argument >= len(instruction.Regs) {
				break
			}
			if kind == ir.Reference {
				if err := check(instruction.Regs[argument], descriptor, "invoke argument"); err != nil {
					return err
				}
			}
			argument += kind.Words()
		}
		return nil
	}
	switch {
	case instruction.Opcode == 0x11:
		return check(instruction.Regs[0], l.method.Proto.ReturnType, "return value")
	case instruction.Opcode == 0x27:
		return check(instruction.Regs[0], "Ljava/lang/Throwable;", "thrown value")
	case instruction.Opcode == 0x21:
		return l.checkArrayDescriptors(instruction, state[instruction.Regs[1]], "")
	case instruction.Opcode == 0x44 || instruction.Opcode == 0x4b:
		return l.checkArrayDescriptors(instruction, state[instruction.Regs[1]], "I")
	case instruction.Opcode == 0x46 || instruction.Opcode == 0x4d:
		if err := l.checkArrayDescriptors(instruction, state[instruction.Regs[1]], "reference"); err != nil {
			return err
		}
		if instruction.Opcode == 0x4d {
			// aastore performs a runtime array-store check, so the verifier
			// accepts any reference value; only the array itself must be a
			// reference array.
			if kind := l.method.CategoryAt(index, instruction.Regs[0]).Kind; !isReferenceKind(kind) {
				return methodDiagnostic(l.method.Context, instruction, "", fmt.Errorf("array value v%d is not a reference", instruction.Regs[0]))
			}
		}
	case instruction.Opcode >= 0x52 && instruction.Opcode <= 0x5f:
		field := l.file.Fields[instruction.Index]
		if err := check(instruction.Regs[1], field.Class, "field receiver"); err != nil {
			return err
		}
		if instruction.Opcode >= 0x59 {
			kind, _ := ir.DescriptorCategory(field.Type)
			if kind == ir.Reference {
				return check(instruction.Regs[0], field.Type, "field value")
			}
		}
	case instruction.Opcode >= 0x67 && instruction.Opcode <= 0x6d:
		field := l.file.Fields[instruction.Index]
		kind, _ := ir.DescriptorCategory(field.Type)
		if kind == ir.Reference {
			return check(instruction.Regs[0], field.Type, "field value")
		}
	case instruction.Opcode == 0xfa || instruction.Opcode == 0xfb:
		callee := l.file.Methods[instruction.Index]
		if err := check(instruction.Regs[0], callee.Class, "invoke-polymorphic receiver"); err != nil {
			return err
		}
		return checkInvokeArgs(l.file.Protos[instruction.ProtoIndex], 1)
	case instruction.Opcode == 0xfc || instruction.Opcode == 0xfd:
		cs := l.file.CallSites[instruction.Index]
		return checkInvokeArgs(l.file.Protos[cs.MethodTypeIndex], 0)
	case isInvoke(instruction.Opcode):
		callee := l.file.Methods[instruction.Index]
		proto := l.file.Protos[callee.ProtoIndex]
		argument := 0
		if !isStaticInvoke(instruction.Opcode) {
			if err := check(instruction.Regs[0], callee.Class, "invoke receiver"); err != nil {
				return err
			}
			argument++
		}
		return checkInvokeArgs(proto, argument)
	}
	return nil
}

func (l *methodLowerer) transferReferences(index int, state referenceState) {
	instruction := l.method.Instructions[index]
	// descriptorSets are immutable, so assigning one shares it instead of
	// copying every descriptor on every instruction.
	set := func(register uint16, descriptors descriptorSet) {
		state.set(register, descriptors)
	}
	setOne := func(register uint16, descriptor string) {
		state.setOne(register, descriptor)
	}
	if allocation, ok := l.allocationByCtor[index]; ok {
		for _, register := range allocation.AliasRegisters {
			setOne(register, allocation.Descriptor)
		}
		return
	}
	if allocation, ok := l.allocationByNew[index]; ok {
		// new-instance defines the register, whether lowering keeps the value in
		// the home or fuses allocation and initialization.
		setOne(instruction.Regs[0], allocation.Descriptor)
		return
	}
	switch {
	case instruction.Opcode >= 0x01 && instruction.Opcode <= 0x09:
		set(instruction.Regs[0], state[instruction.Regs[1]])
	case instruction.Opcode == 0x0c:
		if index > 0 {
			previous := l.method.Instructions[index-1]
			switch {
			case previous.Opcode == 0x24 || previous.Opcode == 0x25:
				// filled-new-array yields the array type itself; its Index names
				// a type, not a method.
				setOne(instruction.Regs[0], l.file.Types[previous.Index].Descriptor)
			case previous.Opcode == 0xfa || previous.Opcode == 0xfb:
				setOne(instruction.Regs[0], l.file.Protos[previous.ProtoIndex].ReturnType)
			case previous.Opcode == 0xfc || previous.Opcode == 0xfd:
				cs := l.file.CallSites[previous.Index]
				setOne(instruction.Regs[0], l.file.Protos[cs.MethodTypeIndex].ReturnType)
			default:
				callee := l.file.Methods[previous.Index]
				setOne(instruction.Regs[0], l.file.Protos[callee.ProtoIndex].ReturnType)
			}
		}
	case instruction.Opcode >= 0x12 && instruction.Opcode <= 0x15 && instruction.Literal == 0:
		// The null constant types the register it defines, not its previous
		// lifetime, so the definition category decides.
		if definition, ok := l.method.DefinitionAt(index); ok && isReferenceKind(definition.Category.Kind) {
			setOne(instruction.Regs[0], nullDescriptor)
		}
	case instruction.Opcode == 0x0d:
		setOne(instruction.Regs[0], l.method.ExceptionType(instruction.Offset))
	case instruction.Opcode == 0x1a || instruction.Opcode == 0x1b:
		setOne(instruction.Regs[0], "Ljava/lang/String;")
	case instruction.Opcode == 0x1c:
		setOne(instruction.Regs[0], "Ljava/lang/Class;")
	case instruction.Opcode == 0xfe:
		setOne(instruction.Regs[0], "Ljava/lang/invoke/MethodHandle;")
	case instruction.Opcode == 0xff:
		setOne(instruction.Regs[0], "Ljava/lang/invoke/MethodType;")
	case instruction.Opcode == 0x1f:
		setOne(instruction.Regs[0], l.file.Types[instruction.Index].Descriptor)
	case instruction.Opcode == 0x22 || instruction.Opcode == 0x23:
		setOne(instruction.Regs[0], l.file.Types[instruction.Index].Descriptor)
	case instruction.Opcode == 0x46:
		ds := state[instruction.Regs[1]]
		if ds.single != "" {
			if ds.single == nullDescriptor {
				setOne(instruction.Regs[0], nullDescriptor)
			} else if strings.HasPrefix(ds.single, "[") {
				setOne(instruction.Regs[0], ds.single[1:])
			} else {
				set(instruction.Regs[0], descriptorSet{})
			}
		} else {
			var components descriptorSet
			for _, array := range ds.multi {
				if array == nullDescriptor {
					components = unionDescriptorSets(components, descriptorSet{single: nullDescriptor})
				} else if strings.HasPrefix(array, "[") {
					components = unionDescriptorSets(components, descriptorSet{single: array[1:]})
				}
			}
			set(instruction.Regs[0], components)
		}
	case instruction.Opcode >= 0x52 && instruction.Opcode <= 0x58 || instruction.Opcode >= 0x60 && instruction.Opcode <= 0x66:
		field := l.file.Fields[instruction.Index]
		kind, _ := ir.DescriptorCategory(field.Type)
		if kind == ir.Reference {
			setOne(instruction.Regs[0], field.Type)
		}
	}
}

func (l *methodLowerer) checkArrayDescriptors(instruction *ir.Instruction, descriptors descriptorSet, component string) error {
	if descriptors.isEmpty() {
		return methodDiagnostic(l.method.Context, instruction, "", fmt.Errorf("array register has no provable descriptor"))
	}
	checkOne := func(descriptor string) error {
		if descriptor == nullDescriptor {
			return nil
		}
		if !strings.HasPrefix(descriptor, "[") || len(descriptor) < 2 {
			return methodDiagnostic(l.method.Context, instruction, "", fmt.Errorf("descriptor %q is not an array", descriptor))
		}
		if component == "I" && descriptor != "[I" && descriptor != "[F" {
			return methodDiagnostic(l.method.Context, instruction, "", fmt.Errorf("int array opcode does not match descriptor %q", descriptor))
		}
		if component == "reference" && descriptor[1] != 'L' && descriptor[1] != '[' {
			return methodDiagnostic(l.method.Context, instruction, "", fmt.Errorf("object array opcode does not match descriptor %q", descriptor))
		}
		return nil
	}
	if descriptors.single != "" {
		return checkOne(descriptors.single)
	}
	for _, descriptor := range descriptors.multi {
		if err := checkOne(descriptor); err != nil {
			return err
		}
	}
	return nil
}

// maxHierarchyCacheEntries bounds the per-file class graphs kept alive while an
// application is lowered; inspect walks one file at a time, so a small window is
// enough and a long-lived process cannot grow this without limit.
const maxHierarchyCacheEntries = 8

var hierarchyCache = struct {
	sync.Mutex
	entries map[*model.File]map[string]*model.Class
	order   []*model.File
}{entries: make(map[*model.File]map[string]*model.Class)}

// classIndex returns the application-wide hierarchy when the caller provided
// one, and otherwise the classes of the file being lowered.
func (l *methodLowerer) classIndex() map[string]*model.Class {
	if l.hierarchy != nil {
		return l.hierarchy
	}
	return classHierarchy(l.file)
}

// classHierarchy indexes one DEX file's classes once. Rebuilding the graph for
// every method would be quadratic on large applications.
func classHierarchy(file *model.File) map[string]*model.Class {
	hierarchyCache.Lock()
	if cached, ok := hierarchyCache.entries[file]; ok {
		hierarchyCache.Unlock()
		return cached
	}
	hierarchyCache.Unlock()

	index := make(map[string]*model.Class, len(file.Classes))
	for position := range file.Classes {
		class := &file.Classes[position]
		index[class.Descriptor] = class
	}

	hierarchyCache.Lock()
	if len(hierarchyCache.order) >= maxHierarchyCacheEntries {
		evicted := hierarchyCache.order[0]
		hierarchyCache.order = hierarchyCache.order[1:]
		delete(hierarchyCache.entries, evicted)
	}
	hierarchyCache.entries[file] = index
	hierarchyCache.order = append(hierarchyCache.order, file)
	hierarchyCache.Unlock()
	return index
}

// maxAssignabilityDepth bounds the ancestry walk so pathological or cyclic
// hierarchies cannot stall translation.
const maxAssignabilityDepth = 32

func isPlatformDescriptor(desc string) bool {
	for _, prefix := range []string{
		"Landroid/",
		"Ldalvik/",
		"Ljava/",
		"Ljavax/",
		"Lj$/",
		"Lorg/xml/",
		"Lorg/w3c/",
		"Lorg/json/",
		"Lorg/apache/http/",
	} {
		if strings.HasPrefix(desc, prefix) {
			return true
		}
	}
	return false
}

func isKnownFinalPlatformDescriptor(desc string) bool {
	switch desc {
	case "Ljava/lang/Object;",
		"Ljava/lang/String;",
		"Ljava/lang/Class;",
		"Ljava/lang/Boolean;",
		"Ljava/lang/Byte;",
		"Ljava/lang/Character;",
		"Ljava/lang/Short;",
		"Ljava/lang/Integer;",
		"Ljava/lang/Long;",
		"Ljava/lang/Float;",
		"Ljava/lang/Double;",
		"Ljava/lang/Void;",
		"Ljava/lang/StringBuilder;",
		"Ljava/lang/StringBuffer;",
		"Ljava/lang/Math;",
		"Ljava/lang/StrictMath;",
		"Ljava/lang/System;":
		return true
	default:
		return false
	}
}

func (l *methodLowerer) provablyAssignable(actual, expected string) bool {
	if actual == nullDescriptor || actual == expected || expected == "Ljava/lang/Object;" {
		return true
	}
	if strings.HasPrefix(actual, "[") {
		if expected == "Ljava/lang/Cloneable;" || expected == "Ljava/io/Serializable;" {
			return true
		}
		// Array covariance: a reference array is assignable to another reference
		// array when its component is, while primitive arrays are invariant.
		if strings.HasPrefix(expected, "[") {
			actualComponent, expectedComponent := actual[1:], expected[1:]
			if actualComponent == expectedComponent {
				return true
			}
			actualReference := strings.HasPrefix(actualComponent, "L") || strings.HasPrefix(actualComponent, "[")
			expectedReference := strings.HasPrefix(expectedComponent, "L") || strings.HasPrefix(expectedComponent, "[")
			if actualReference && expectedReference {
				return l.provablyAssignable(actualComponent, expectedComponent)
			}
		}
		return false
	}
	if actual == l.class.Descriptor {
		if expected == l.class.Superclass {
			return true
		}
		for _, implemented := range l.class.Interfaces {
			if expected == implemented {
				return true
			}
		}
	}
	index := l.classIndex()
	expectedClass, ok := index[expected]
	if !ok {
		// The expected type lives outside the application. When expected is a
		// known non-interface platform class and actual's complete superclass
		// chain resolves all the way to java.lang.Object without passing through
		// expected, JVMS §4.10.1.2 verification rejects the assignment (for
		// example, an optimizer-pruned uninstantiated class reduced to extending
		// Object). Unknown external types and platform interfaces stay accepted.
		if len(expected) > 2 && expected[0] == 'L' && expected[len(expected)-1] == ';' {
			if _, expectedKnownClass := knownPlatformSuperclass[expected[1:len(expected)-1]]; expectedKnownClass {
				return l.provablyAssignableToKnownPlatformClass(actual, expected, index)
			}
		}
		return true
	}
	if expectedClass.AccessFlags&dexInterface != 0 {
		// Under JVMS §4.10.1.2 verification assignability, every object reference
		// is assignable to an interface type (runtime invokeinterface / checkcast
		// enforces implementation).
		return true
	}
	if _, actualInApp := index[actual]; !actualInApp && expectedClass.AccessFlags&dexFinal == 0 &&
		isPlatformDescriptor(expected) && !isKnownFinalPlatformDescriptor(actual) {
		// Actual is an external class outside the DEX hierarchy (for example an
		// Android platform subclass extending a bundled non-final API stub class);
		// the DEX file lacks external superclass edges to disprove assignability.
		return true
	}
	// Fast path: walk the single-inheritance superclass chain without allocating.
	cur := actual
	for depth := 0; depth < maxAssignabilityDepth; depth++ {
		class, ok := index[cur]
		if !ok || class.Superclass == "" {
			break
		}
		if class.Superclass == expected {
			return true
		}
		cur = class.Superclass
	}
	// The expected type is declared in this application, so the declared
	// hierarchy must prove the relation. A platform ancestor cannot introduce an
	// application type, so an unresolved ancestor cannot rescue the assignment.
	visited := map[string]bool{actual: true}
	queue := []string{actual}
	for depth := 0; depth < maxAssignabilityDepth && len(queue) > 0; depth++ {
		var next []string
		for _, current := range queue {
			class, ok := index[current]
			if !ok {
				continue
			}
			if class.Superclass == expected {
				return true
			}
			for _, implemented := range class.Interfaces {
				if implemented == expected {
					return true
				}
			}
			if sup := class.Superclass; sup != "" && !visited[sup] {
				visited[sup] = true
				next = append(next, sup)
			}
			for _, candidate := range class.Interfaces {
				if candidate == "" || visited[candidate] {
					continue
				}
				visited[candidate] = true
				next = append(next, candidate)
			}
		}
		queue = next
	}
	return false
}

func (l *methodLowerer) provablyAssignableToKnownPlatformClass(actual, expected string, index map[string]*model.Class) bool {
	cur := actual
	for depth := 0; depth < maxAssignabilityDepth; depth++ {
		if cur == expected {
			return true
		}
		if cur == "Ljava/lang/Object;" {
			return false
		}
		if appClass, ok := index[cur]; ok {
			if appClass.Superclass == "" {
				return false
			}
			cur = appClass.Superclass
			continue
		}
		if len(cur) > 2 && cur[0] == 'L' && cur[len(cur)-1] == ';' {
			if sup, ok := knownPlatformSuperclass[cur[1:len(cur)-1]]; ok {
				cur = "L" + sup + ";"
				continue
			}
		}
		return true
	}
	return true
}

func newReferenceState(registers int) referenceState {
	if registers < 0 {
		registers = 0
	}
	return make(referenceState, registers)
}

func copyReferenceState(source referenceState) referenceState {
	result := make(referenceState, len(source))
	copy(result, source)
	return result
}

func mergeReferenceState(destination, source referenceState) {
	limit := len(destination)
	if len(source) < limit {
		limit = len(source)
	}
	for register := 0; register < limit; register++ {
		if source[register].isEmpty() {
			continue
		}
		destination[register] = unionDescriptorSets(destination[register], source[register])
	}
}

func referenceStatesEqual(left, right referenceState) bool {
	if len(left) != len(right) {
		return false
	}
	for register := range left {
		if !descriptorSetsEqual(left[register], right[register]) {
			return false
		}
	}
	return true
}
