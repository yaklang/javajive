package lower

import (
	"fmt"
	"strings"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/dex2jar/ir"
)

const maxPooledStackMapSlots = 65536

type slotEntry struct {
	vt        classfilebuilder.VerificationType
	cat2Tail  bool
	throwable bool
}

type slotFrame []slotEntry

type stackMapState struct {
	arena            *stackMapArena
	entryFrame       slotFrame
	in               []slotFrame
	scratch1         slotFrame
	visited          []bool
	catchClassByAddr map[uint32]string
	deferred         map[int]*deferredStore
}

func (s *stackMapState) release() {
	if s == nil || s.arena == nil {
		return
	}
	arena := s.arena
	s.arena = nil
	s.entryFrame = nil
	s.in = nil
	s.scratch1 = nil
	s.visited = nil
	arena.release()
}

func (l *methodLowerer) needsStackMapFrames() bool {
	if len(l.method.Blocks) == 0 {
		return false
	}
	if len(l.method.Code.Tries) > 0 {
		return true
	}
	return len(l.method.Blocks) > 1 || len(l.method.Blocks[0].Predecessors) > 0 || len(l.method.Blocks[0].Successors) > 0
}

func topSlotEntry() slotEntry {
	return slotEntry{vt: classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyTop}}
}

func cloneSlotFrame(src slotFrame) slotFrame {
	dst := make(slotFrame, len(src))
	copy(dst, src)
	return dst
}

func slotEntriesEqual(a, b slotEntry) bool {
	if a.cat2Tail != b.cat2Tail || a.throwable != b.throwable || a.vt.Tag != b.vt.Tag || a.vt.NewAt != b.vt.NewAt {
		return false
	}
	if a.vt.Tag == classfilebuilder.VerifyObject && a.vt.Class != b.vt.Class {
		return false
	}
	return true
}

func isCat2Tag(tag classfilebuilder.VerifyTag) bool {
	return tag == classfilebuilder.VerifyLong || tag == classfilebuilder.VerifyDouble
}

func setSlot(frame slotFrame, slot int, vt classfilebuilder.VerificationType) {
	setSlotEntry(frame, slot, slotEntry{vt: vt})
}

func setSlotEntry(frame slotFrame, slot int, entry slotEntry) {
	if slot < 0 || slot >= len(frame) {
		return
	}
	if frame[slot].cat2Tail && slot > 0 {
		frame[slot-1] = topSlotEntry()
	}
	if isCat2Tag(frame[slot].vt.Tag) && slot+1 < len(frame) {
		frame[slot+1] = topSlotEntry()
	}
	frame[slot] = slotEntry{vt: entry.vt, throwable: entry.throwable && entry.vt.Tag == classfilebuilder.VerifyObject}
	if isCat2Tag(entry.vt.Tag) && slot+1 < len(frame) {
		if isCat2Tag(frame[slot+1].vt.Tag) && slot+2 < len(frame) {
			frame[slot+2] = topSlotEntry()
		}
		frame[slot+1] = slotEntry{
			vt:       classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyTop},
			cat2Tail: true,
		}
	}
}

func verifyTypeFromDescriptor(descriptor string) (classfilebuilder.VerificationType, bool, error) {
	switch descriptor {
	case "Z", "B", "C", "S", "I":
		return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyInt}, false, nil
	case "F":
		return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyFloat}, false, nil
	case "J":
		return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyLong}, true, nil
	case "D":
		return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyDouble}, true, nil
	}
	name, err := ir.InternalName(descriptor)
	if err != nil {
		return classfilebuilder.VerificationType{}, false, err
	}
	return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: name}, false, nil
}

func verifyTypeFromCategory(cat ir.Category) classfilebuilder.VerificationType {
	switch cat.Kind {
	case ir.Float:
		return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyFloat}
	case ir.Long, ir.Bits64:
		return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyLong}
	case ir.Double:
		return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyDouble}
	case ir.Null:
		return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyNull}
	case ir.Reference:
		if cat.Descriptor != "" && cat.Descriptor != nullDescriptor {
			if vt, _, err := verifyTypeFromDescriptor(cat.Descriptor); err == nil {
				return vt
			}
		}
		return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: "java/lang/Object"}
	default:
		return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyInt}
	}
}

func verifyTagForLocalKind(lk classfilebuilder.LocalKind) classfilebuilder.VerifyTag {
	switch lk {
	case classfilebuilder.IntLocal:
		return classfilebuilder.VerifyInt
	case classfilebuilder.FloatLocal:
		return classfilebuilder.VerifyFloat
	default:
		return classfilebuilder.VerifyNull
	}
}

func (l *methodLowerer) definitionCategoryAt(index int, register uint16) ir.Category {
	if definition, ok := l.method.DefinitionAt(index); ok && definition.Register == int32(register) {
		return definition.Category
	}
	return l.method.CategoryAt(index, register)
}

func (l *methodLowerer) superclassInternal(internalName string) (string, bool) {
	if c, ok := l.classIndex()["L"+internalName+";"]; ok {
		if c.Superclass == "" {
			return "", false
		}
		superInternal, err := objectInternalName(c.Superclass)
		if err != nil {
			return "", false
		}
		return superInternal, true
	}
	sup, ok := knownPlatformSuperclass[internalName]
	return sup, ok
}

func (l *methodLowerer) commonVerifyClass(a, b string) string {
	if a == b {
		return a
	}
	if a == "" || b == "" || a == "java/lang/Object" || b == "java/lang/Object" {
		return "java/lang/Object"
	}
	if strings.HasPrefix(a, "[") || strings.HasPrefix(b, "[") {
		if strings.HasPrefix(a, "[") && strings.HasPrefix(b, "[") {
			ac, ae := ir.InternalName(a[1:])
			bc, be := ir.InternalName(b[1:])
			if ae == nil && be == nil {
				component := l.commonVerifyClass(ac, bc)
				if strings.HasPrefix(component, "[") {
					return "[" + component
				}
				return "[L" + component + ";"
			}
		}
		return "java/lang/Object"
	}
	ancestorsA := map[string]bool{a: true}
	cur := a
	for step := 0; step < maxAssignabilityDepth; step++ {
		superInternal, ok := l.superclassInternal(cur)
		if !ok {
			break
		}
		ancestorsA[superInternal] = true
		cur = superInternal
	}
	if ancestorsA[b] {
		return b
	}
	cur = b
	for step := 0; step < maxAssignabilityDepth; step++ {
		superInternal, ok := l.superclassInternal(cur)
		if !ok {
			break
		}
		if ancestorsA[superInternal] {
			if superInternal == "java/lang/Object" {
				if common := l.commonVerifyInterface(a, b); common != "" {
					return common
				}
			}
			return superInternal
		}
		cur = superInternal
	}
	return "java/lang/Object"
}

// commonVerifyInterface picks the unique most specific shared interface when
// both concrete superclass chains reach Object. Interface frame types retain
// Object as their concrete supertype, so Object receiver uses remain valid.
func (l *methodLowerer) commonVerifyInterface(a, b string) string {
	left, right := "L"+a+";", "L"+b+";"
	index := l.classIndex()
	if index[left] == nil || index[right] == nil {
		return ""
	}
	leftInterfaces := l.verifyInterfaces(left)
	common := make(map[string]bool)
	for iface := range l.verifyInterfaces(right) {
		if leftInterfaces[iface] {
			common[iface] = true
		}
	}
	if len(common) > 1 {
		shadowed := make(map[string]bool)
		for iface := range common {
			for parent := range l.verifyInterfaces(iface) {
				if parent != iface && common[parent] {
					shadowed[parent] = true
				}
			}
		}
		for iface := range shadowed {
			delete(common, iface)
		}
	}
	if len(common) == 1 {
		for iface := range common {
			return iface[1 : len(iface)-1]
		}
	}
	return ""
}

func (l *methodLowerer) verifyInterfaces(root string) map[string]bool {
	index := l.classIndex()
	interfaces, visited := make(map[string]bool), make(map[string]bool)
	pending := []string{root}
	for len(pending) != 0 {
		desc := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		class := index[desc]
		if class == nil || visited[desc] {
			continue
		}
		visited[desc] = true
		if class.AccessFlags&dexInterface != 0 {
			interfaces[desc] = true
		} else if class.Superclass != "" {
			pending = append(pending, class.Superclass)
		}
		pending = append(pending, class.Interfaces...)
	}
	return interfaces
}

func (l *methodLowerer) isVerifySubtype(sub, sup string) bool {
	if sub == sup || sup == "java/lang/Object" {
		return true
	}
	if sub == "" || sup == "" {
		return false
	}
	desc := "L" + sup + ";"
	if class := l.classIndex()[desc]; class != nil && class.AccessFlags&dexInterface != 0 {
		return l.verifyInterfaces("L" + sub + ";")[desc]
	}
	if strings.HasPrefix(sub, "[") || strings.HasPrefix(sup, "[") {
		return false
	}
	cur := sub
	for step := 0; step < maxAssignabilityDepth; step++ {
		superInternal, ok := l.superclassInternal(cur)
		if !ok {
			break
		}
		if superInternal == sup {
			return true
		}
		cur = superInternal
	}
	return false
}

func (l *methodLowerer) slotFrameCompatibleWithHandler(cur, handler slotFrame) bool {
	for s := 0; s < len(handler); s++ {
		h := handler[s]
		if h.cat2Tail || h.vt.Tag == classfilebuilder.VerifyTop {
			continue
		}
		if s >= len(cur) {
			return false
		}
		c := cur[s]
		if c.cat2Tail || c.vt.Tag == classfilebuilder.VerifyTop {
			return false
		}
		switch h.vt.Tag {
		case classfilebuilder.VerifyObject:
			if c.vt.Tag == classfilebuilder.VerifyNull {
				continue
			}
			if c.vt.Tag != classfilebuilder.VerifyObject || (!l.isVerifySubtype(c.vt.Class, h.vt.Class) && !(h.vt.Class == "java/lang/Throwable" && l.isSlotThrowable(c))) {
				return false
			}
		case classfilebuilder.VerifyUninitialized:
			if c.vt.Tag != classfilebuilder.VerifyUninitialized || c.vt.NewAt != h.vt.NewAt {
				return false
			}
		default:
			if c.vt.Tag != h.vt.Tag {
				return false
			}
		}
	}
	return true
}

func (l *methodLowerer) isProvablyThrowable(internalName string) bool {
	if internalName == "java/lang/Throwable" || internalName == "java/lang/Exception" ||
		internalName == "java/lang/RuntimeException" || internalName == "java/lang/Error" {
		return true
	}
	cur := internalName
	for step := 0; step < maxAssignabilityDepth; step++ {
		sup, ok := l.superclassInternal(cur)
		if !ok {
			break
		}
		if sup == "java/lang/Throwable" || sup == "java/lang/Exception" ||
			sup == "java/lang/RuntimeException" || sup == "java/lang/Error" {
			return true
		}
		cur = sup
	}
	return false
}

func (l *methodLowerer) isSlotThrowable(e slotEntry) bool {
	if e.vt.Tag != classfilebuilder.VerifyObject {
		return false
	}
	return e.throwable || l.isProvablyThrowable(e.vt.Class)
}

func (l *methodLowerer) mergeCatchClass(cur, next string) string {
	if cur == "" {
		return next
	}
	if next == "" || cur == "java/lang/Throwable" || next == "java/lang/Throwable" {
		return "java/lang/Throwable"
	}
	if cur == next {
		return cur
	}
	lca := l.commonVerifyClass(cur, next)
	if l.isProvablyThrowable(lca) {
		return lca
	}
	return "java/lang/Throwable"
}

type prologueZeroSlot struct {
	slot uint16
	kind classfilebuilder.LocalKind
}

func verifyTypeForZeroSlot(lk classfilebuilder.LocalKind) classfilebuilder.VerificationType {
	switch lk {
	case classfilebuilder.IntLocal:
		return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyInt}
	case classfilebuilder.FloatLocal:
		return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyFloat}
	case classfilebuilder.LongLocal:
		return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyLong}
	case classfilebuilder.DoubleLocal:
		return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyDouble}
	default:
		return classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyNull}
	}
}

func (l *methodLowerer) joinSlotFramesInto(dst slotFrame, src slotFrame) bool {
	changed := false
	for i := range dst {
		a, b := dst[i], src[i]
		if slotEntriesEqual(a, b) {
			continue
		}
		var next slotEntry
		if a.cat2Tail || b.cat2Tail || a.vt.Tag == classfilebuilder.VerifyTop || b.vt.Tag == classfilebuilder.VerifyTop {
			next = topSlotEntry()
		} else {
			switch {
			case a.vt.Tag == classfilebuilder.VerifyNull && b.vt.Tag == classfilebuilder.VerifyObject:
				next = b
			case a.vt.Tag == classfilebuilder.VerifyObject && b.vt.Tag == classfilebuilder.VerifyNull:
				continue
			case a.vt.Tag == classfilebuilder.VerifyObject && b.vt.Tag == classfilebuilder.VerifyObject:
				bothThrowable := l.isSlotThrowable(a) && l.isSlotThrowable(b)
				lca := l.commonVerifyClass(a.vt.Class, b.vt.Class)
				if bothThrowable && !l.isProvablyThrowable(lca) {
					lca = "java/lang/Throwable"
				}
				next = slotEntry{
					vt: classfilebuilder.VerificationType{
						Tag:   classfilebuilder.VerifyObject,
						Class: lca,
					},
					throwable: bothThrowable,
				}
			default:
				next = topSlotEntry()
			}
		}
		if !slotEntriesEqual(a, next) {
			dst[i] = next
			changed = true
		}
	}
	// If the low half of a wide local joined to VerifyTop, clear its paired tail.
	for i := 0; i+1 < len(dst); i++ {
		if dst[i+1].cat2Tail && !isCat2Tag(dst[i].vt.Tag) {
			dst[i+1] = topSlotEntry()
			changed = true
		}
	}
	return changed
}

func (l *methodLowerer) joinSlotFrames(dst slotFrame, visitedDst bool, src slotFrame) (slotFrame, bool) {
	if !visitedDst {
		return cloneSlotFrame(src), true
	}
	out := cloneSlotFrame(dst)
	changed := l.joinSlotFramesInto(out, src)
	return out, changed
}

func compactStackMapLocals(frame slotFrame) []classfilebuilder.VerificationType {
	lastNonTop := -1
	for i := 0; i < len(frame); i++ {
		if frame[i].cat2Tail {
			continue
		}
		if frame[i].vt.Tag != classfilebuilder.VerifyTop {
			lastNonTop = i
		}
	}
	if lastNonTop < 0 {
		return nil
	}
	out := make([]classfilebuilder.VerificationType, 0, lastNonTop+1)
	for i := 0; i <= lastNonTop; i++ {
		if frame[i].cat2Tail {
			continue
		}
		out = append(out, frame[i].vt)
	}
	return out
}

func (l *methodLowerer) transferSlotFrame(blockIdx, insnIdx int, frame slotFrame, deferred map[int]*deferredStore, catchClassByAddr map[uint32]string) {
	if l.fusedNoLocals[insnIdx] {
		return
	}
	insn := &l.method.Instructions[insnIdx]
	if store, ok := deferred[insnIdx]; ok {
		if !store.direct {
			lk := localKind(store.category.Kind)
			entry := slotEntry{vt: verifyTypeFromCategory(store.category)}
			srcSlot := int(l.loadSlotAt(insnIdx, store.register, lk))
			if store.category.Kind == ir.Reference && srcSlot >= 0 && srcSlot < len(frame) && frame[srcSlot].vt.Tag != classfilebuilder.VerifyTop {
				entry = frame[srcSlot]
			}
			setSlotEntry(frame, int(store.temp), entry)
		}
		return
	}
	if alloc, ok := l.allocationByNew[insnIdx]; ok {
		if alloc.Fused {
			return
		}
		newLabel := l.allocationNewLabels[alloc.ID]
		dstSlot := int(l.storeSlotAt(insnIdx, insn.Regs[0], classfilebuilder.RefLocal))
		setSlot(frame, dstSlot, classfilebuilder.VerificationType{
			Tag:   classfilebuilder.VerifyUninitialized,
			NewAt: newLabel,
		})
		return
	}
	if l.allocationAliasOps[insnIdx] {
		return
	}
	if alloc, ok := l.allocationByCtor[insnIdx]; ok {
		className, err := objectInternalName(alloc.Descriptor)
		if err != nil {
			className = "java/lang/Object"
		}
		objVT := classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: className}
		if alloc.Fused {
			for _, reg := range alloc.AliasRegisters {
				setSlot(frame, int(l.loadSlotAt(insnIdx, reg, classfilebuilder.RefLocal)), objVT)
			}
			return
		}
		newLabel := l.allocationNewLabels[alloc.ID]
		for i := range frame {
			if frame[i].vt.Tag == classfilebuilder.VerifyUninitialized && frame[i].vt.NewAt == newLabel {
				frame[i].vt = objVT
			}
		}
		return
	}
	if l.isDelegationSite(insnIdx) {
		thisName, err := objectInternalName(l.class.Descriptor)
		if err != nil {
			thisName = "java/lang/Object"
		}
		thisVT := classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: thisName}
		for i := range frame {
			if frame[i].vt.Tag == classfilebuilder.VerifyUninitializedThis {
				frame[i].vt = thisVT
			}
		}
		return
	}

	switch {
	case insn.Opcode >= 0x01 && insn.Opcode <= 0x09:
		kind := l.resolvedDefCategoryAt(insnIdx, insn.Regs[0]).Kind
		if kind == ir.Unknown {
			kind = l.resolvedUseCategoryAt(insnIdx, insn.Regs[1]).Kind
		}
		if kind == ir.Unknown {
			return
		}
		if insn.Opcode <= 0x03 {
			if rawSrc := l.method.CategoryAt(insnIdx, insn.Regs[1]); rawSrc.Kind == ir.Null {
				dst, src := insn.Regs[0], insn.Regs[1]
				hasDstPoly := false
				for _, lk := range []classfilebuilder.LocalKind{classfilebuilder.RefLocal, classfilebuilder.IntLocal, classfilebuilder.FloatLocal} {
					if _, ok := l.slotIfCompanion(insnIdx, dst, lk, true); ok {
						hasDstPoly = true
						break
					}
				}
				srcResolvedLK := localKind(l.resolvedUseCategoryAt(insnIdx, src).Kind)
				if hasDstPoly {
					for _, lk := range []classfilebuilder.LocalKind{classfilebuilder.RefLocal, classfilebuilder.IntLocal, classfilebuilder.FloatLocal} {
						dstSlot, ok := l.slotIfCompanion(insnIdx, dst, lk, true)
						if !ok {
							continue
						}
						vt := classfilebuilder.VerificationType{Tag: verifyTagForLocalKind(lk)}
						if srcSlot, srcOK := l.slotIfCompanion(insnIdx, src, lk, false); srcOK {
							if int(srcSlot) < len(frame) && frame[srcSlot].vt.Tag != classfilebuilder.VerifyTop {
								vt = frame[srcSlot].vt
							}
						} else if srcResolvedLK == lk && rawSrc.Allocation != ir.PolyZeroAllocation {
							srcSlot := int(l.loadSlotAt(insnIdx, src, lk))
							if srcSlot >= 0 && srcSlot < len(frame) && frame[srcSlot].vt.Tag != classfilebuilder.VerifyTop {
								vt = frame[srcSlot].vt
							}
						}
						setSlot(frame, int(dstSlot), vt)
					}
					return
				}
				dstLK := localKind(kind)
				dstSlot := int(l.storeSlotAt(insnIdx, dst, dstLK))
				vt := classfilebuilder.VerificationType{Tag: verifyTagForLocalKind(dstLK)}
				if srcSlot, srcOK := l.slotIfCompanion(insnIdx, src, dstLK, false); srcOK {
					if int(srcSlot) < len(frame) && frame[srcSlot].vt.Tag != classfilebuilder.VerifyTop {
						vt = frame[srcSlot].vt
					}
				} else if srcResolvedLK == dstLK && rawSrc.Allocation != ir.PolyZeroAllocation {
					srcSlot := int(l.loadSlotAt(insnIdx, src, dstLK))
					if srcSlot >= 0 && srcSlot < len(frame) && frame[srcSlot].vt.Tag != classfilebuilder.VerifyTop {
						vt = frame[srcSlot].vt
					}
				}
				setSlot(frame, dstSlot, vt)
				return
			} else if rawSrc.Kind == ir.Bits32 || rawSrc.Kind == ir.Int || rawSrc.Kind == ir.Float {
				dst, src := insn.Regs[0], insn.Regs[1]
				srcResolvedLK := localKind(l.resolvedUseCategoryAt(insnIdx, src).Kind)
				setBits32Slot := func(dstSlot uint16, dstLK classfilebuilder.LocalKind) {
					vt := classfilebuilder.VerificationType{Tag: verifyTagForLocalKind(dstLK)}
					if rawSrc.Kind == ir.Bits32 || srcResolvedLK == dstLK {
						if srcSlot, srcOK := l.slotIfCompanion(insnIdx, src, dstLK, false); srcOK {
							if int(srcSlot) < len(frame) && frame[srcSlot].vt.Tag != classfilebuilder.VerifyTop {
								vt = frame[srcSlot].vt
							}
						} else if srcResolvedLK == dstLK {
							srcSlot := int(l.loadSlotAt(insnIdx, src, dstLK))
							if srcSlot >= 0 && srcSlot < len(frame) && frame[srcSlot].vt.Tag != classfilebuilder.VerifyTop {
								vt = frame[srcSlot].vt
							}
						}
					}
					setSlot(frame, int(dstSlot), vt)
				}
				hasDstPoly := false
				for _, lk := range []classfilebuilder.LocalKind{classfilebuilder.IntLocal, classfilebuilder.FloatLocal} {
					if _, ok := l.slotIfCompanion(insnIdx, dst, lk, true); ok {
						hasDstPoly = true
						break
					}
				}
				if hasDstPoly {
					for _, lk := range []classfilebuilder.LocalKind{classfilebuilder.IntLocal, classfilebuilder.FloatLocal} {
						if dstSlot, ok := l.slotIfCompanion(insnIdx, dst, lk, true); ok {
							setBits32Slot(dstSlot, lk)
						}
					}
					return
				}
				dstLK := localKind(kind)
				if rawSrc.Kind == ir.Bits32 || srcResolvedLK != dstLK {
					setBits32Slot(l.storeSlotAt(insnIdx, dst, dstLK), dstLK)
					return
				}
			}
		}
		srcCat := l.resolvedUseCategoryAt(insnIdx, insn.Regs[1])
		srcLK := localKind(srcCat.Kind)
		srcSlot := int(l.loadSlotAt(insnIdx, insn.Regs[1], srcLK))
		dstCat := l.resolvedDefCategoryAt(insnIdx, insn.Regs[0])
		dstLK := localKind(dstCat.Kind)
		dstSlot := int(l.storeSlotAt(insnIdx, insn.Regs[0], dstLK))
		entry := slotEntry{vt: verifyTypeFromCategory(dstCat)}
		if srcLK == dstLK && srcSlot >= 0 && srcSlot < len(frame) && frame[srcSlot].vt.Tag != classfilebuilder.VerifyTop {
			entry = frame[srcSlot]
		}
		setSlotEntry(frame, dstSlot, entry)

	case insn.Opcode == 0x0d:
		catchCls := catchClassByAddr[l.method.Blocks[blockIdx].Start]
		if catchCls == "" {
			catchCls = "java/lang/Throwable"
		}
		dstLK := localKind(l.definitionCategoryAt(insnIdx, insn.Regs[0]).Kind)
		dstSlot := int(l.storeSlotAt(insnIdx, insn.Regs[0], dstLK))
		setSlotEntry(frame, dstSlot, slotEntry{
			vt:        classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: catchCls},
			throwable: true,
		})

	case insn.Opcode >= 0x12 && insn.Opcode <= 0x15:
		rawDef := l.definitionCategoryAt(insnIdx, insn.Regs[0])
		defCat := l.resolvedDefCategoryAt(insnIdx, insn.Regs[0])
		if (defCat.Kind == ir.Null || rawDef.Kind == ir.Null) && insn.Literal == 0 {
			stored := false
			for _, entry := range []struct {
				lk  classfilebuilder.LocalKind
				tag classfilebuilder.VerifyTag
			}{
				{classfilebuilder.RefLocal, classfilebuilder.VerifyNull},
				{classfilebuilder.IntLocal, classfilebuilder.VerifyInt},
				{classfilebuilder.FloatLocal, classfilebuilder.VerifyFloat},
			} {
				if slot, ok := l.slotIfCompanion(insnIdx, insn.Regs[0], entry.lk, true); ok {
					setSlot(frame, int(slot), classfilebuilder.VerificationType{Tag: entry.tag})
					stored = true
				}
			}
			if stored {
				return
			}
		} else if defCat.Kind == ir.Bits32 || rawDef.Kind == ir.Bits32 {
			stored := false
			for _, entry := range []struct {
				lk  classfilebuilder.LocalKind
				tag classfilebuilder.VerifyTag
			}{
				{classfilebuilder.IntLocal, classfilebuilder.VerifyInt},
				{classfilebuilder.FloatLocal, classfilebuilder.VerifyFloat},
			} {
				if slot, ok := l.slotIfCompanion(insnIdx, insn.Regs[0], entry.lk, true); ok {
					setSlot(frame, int(slot), classfilebuilder.VerificationType{Tag: entry.tag})
					stored = true
				}
			}
			if stored {
				return
			}
		}
		vt := classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyInt}
		switch {
		case defCat.Kind == ir.Float:
			vt = classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyFloat}
		case isReferenceKind(defCat.Kind):
			vt = classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyNull}
		}
		setSlot(frame, int(l.storeSlotAt(insnIdx, insn.Regs[0], localKind(defCat.Kind))), vt)

	case insn.Opcode >= 0x16 && insn.Opcode <= 0x19:
		defCat := l.definitionCategoryAt(insnIdx, insn.Regs[0])
		vt := classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyLong}
		if defCat.Kind == ir.Double {
			vt = classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyDouble}
		}
		setSlot(frame, int(l.storeSlotAt(insnIdx, insn.Regs[0], localKind(defCat.Kind))), vt)

	case insn.Opcode == 0x1a || insn.Opcode == 0x1b:
		defCat := l.definitionCategoryAt(insnIdx, insn.Regs[0])
		setSlot(frame, int(l.storeSlotAt(insnIdx, insn.Regs[0], localKind(defCat.Kind))),
			classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: "java/lang/String"})

	case insn.Opcode == 0x1c:
		defCat := l.definitionCategoryAt(insnIdx, insn.Regs[0])
		setSlot(frame, int(l.storeSlotAt(insnIdx, insn.Regs[0], localKind(defCat.Kind))),
			classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: "java/lang/Class"})

	case insn.Opcode == 0xfe:
		defCat := l.definitionCategoryAt(insnIdx, insn.Regs[0])
		setSlot(frame, int(l.storeSlotAt(insnIdx, insn.Regs[0], localKind(defCat.Kind))),
			classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: "java/lang/invoke/MethodHandle"})

	case insn.Opcode == 0xff:
		defCat := l.definitionCategoryAt(insnIdx, insn.Regs[0])
		setSlot(frame, int(l.storeSlotAt(insnIdx, insn.Regs[0], localKind(defCat.Kind))),
			classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: "java/lang/invoke/MethodType"})

	case insn.Opcode == 0x1f || insn.Opcode == 0x23:
		vt, _, err := verifyTypeFromDescriptor(l.file.Types[insn.Index].Descriptor)
		if err != nil {
			vt = classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: "java/lang/Object"}
		}
		defCat := l.definitionCategoryAt(insnIdx, insn.Regs[0])
		setSlot(frame, int(l.storeSlotAt(insnIdx, insn.Regs[0], localKind(defCat.Kind))), vt)

	case insn.Opcode == 0x20 || insn.Opcode == 0x21 ||
		(insn.Opcode >= 0x2d && insn.Opcode <= 0x31) ||
		(insn.Opcode >= 0x47 && insn.Opcode <= 0x4a):
		defCat := l.definitionCategoryAt(insnIdx, insn.Regs[0])
		setSlot(frame, int(l.storeSlotAt(insnIdx, insn.Regs[0], localKind(defCat.Kind))),
			classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyInt})

	case insn.Opcode == 0x24 || insn.Opcode == 0x25:
		if insnIdx+1 < len(l.method.Instructions) && l.method.Instructions[insnIdx+1].Opcode == 0x0c {
			next := &l.method.Instructions[insnIdx+1]
			vt, _, err := verifyTypeFromDescriptor(l.file.Types[insn.Index].Descriptor)
			if err != nil {
				vt = classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: "java/lang/Object"}
			}
			defCat := l.definitionCategoryAt(insnIdx+1, next.Regs[0])
			setSlot(frame, int(l.storeSlotAt(insnIdx+1, next.Regs[0], localKind(defCat.Kind))), vt)
		}

	case insn.Opcode == 0x44:
		vt := classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyInt}
		arr := l.method.CategoryAt(insnIdx, insn.Regs[1])
		if strings.HasPrefix(arr.Descriptor, "[") && arr.Descriptor[1:] == "F" {
			vt = classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyFloat}
		}
		defCat := l.definitionCategoryAt(insnIdx, insn.Regs[0])
		setSlot(frame, int(l.storeSlotAt(insnIdx, insn.Regs[0], localKind(defCat.Kind))), vt)

	case insn.Opcode == 0x45:
		vt := classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyLong}
		arr := l.method.CategoryAt(insnIdx, insn.Regs[1])
		if strings.HasPrefix(arr.Descriptor, "[") && arr.Descriptor[1:] == "D" {
			vt = classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyDouble}
		}
		defCat := l.definitionCategoryAt(insnIdx, insn.Regs[0])
		setSlot(frame, int(l.storeSlotAt(insnIdx, insn.Regs[0], localKind(defCat.Kind))), vt)

	case insn.Opcode == 0x46:
		vt := classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: "java/lang/Object"}
		arrSlot := int(l.loadSlotAt(insnIdx, insn.Regs[1], classfilebuilder.RefLocal))
		if arrSlot >= 0 && arrSlot < len(frame) && frame[arrSlot].vt.Tag == classfilebuilder.VerifyNull {
			vt = classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyNull}
		} else if arrSlot >= 0 && arrSlot < len(frame) && frame[arrSlot].vt.Tag == classfilebuilder.VerifyObject &&
			strings.HasPrefix(frame[arrSlot].vt.Class, "[") && len(frame[arrSlot].vt.Class) >= 2 {
			if elemVT, _, err := verifyTypeFromDescriptor(frame[arrSlot].vt.Class[1:]); err == nil {
				vt = elemVT
			}
		} else if arr := l.method.CategoryAt(insnIdx, insn.Regs[1]); arr.Kind == ir.Null || (arr.Kind == ir.Reference && arr.Descriptor == "") {
			vt = classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyNull}
		} else if strings.HasPrefix(arr.Descriptor, "[") && len(arr.Descriptor) >= 2 {
			if elemVT, _, err := verifyTypeFromDescriptor(arr.Descriptor[1:]); err == nil {
				vt = elemVT
			}
		}
		defCat := l.definitionCategoryAt(insnIdx, insn.Regs[0])
		setSlot(frame, int(l.storeSlotAt(insnIdx, insn.Regs[0], localKind(defCat.Kind))), vt)

	case (insn.Opcode >= 0x52 && insn.Opcode <= 0x58) || (insn.Opcode >= 0x60 && insn.Opcode <= 0x66):
		field := l.file.Fields[insn.Index]
		vt, _, err := verifyTypeFromDescriptor(field.Type)
		if err != nil {
			vt = verifyTypeFromCategory(l.definitionCategoryAt(insnIdx, insn.Regs[0]))
		}
		defCat := l.definitionCategoryAt(insnIdx, insn.Regs[0])
		setSlot(frame, int(l.storeSlotAt(insnIdx, insn.Regs[0], localKind(defCat.Kind))), vt)

	case isInvoke(insn.Opcode) || (insn.Opcode >= 0xfa && insn.Opcode <= 0xfd):
		if insnIdx+1 < len(l.method.Instructions) {
			next := &l.method.Instructions[insnIdx+1]
			if next.Opcode == 0x0a || next.Opcode == 0x0b || next.Opcode == 0x0c {
				var retType string
				switch {
				case insn.Opcode == 0xfa || insn.Opcode == 0xfb:
					retType = l.file.Protos[insn.ProtoIndex].ReturnType
				case insn.Opcode == 0xfc || insn.Opcode == 0xfd:
					retType = l.file.Protos[l.file.CallSites[insn.Index].MethodTypeIndex].ReturnType
				default:
					retType = l.file.Protos[l.file.Methods[insn.Index].ProtoIndex].ReturnType
				}
				if retType != "" && retType != "V" {
					vt, _, err := verifyTypeFromDescriptor(retType)
					if err != nil {
						vt = verifyTypeFromCategory(l.definitionCategoryAt(insnIdx+1, next.Regs[0]))
					}
					defCat := l.definitionCategoryAt(insnIdx+1, next.Regs[0])
					setSlot(frame, int(l.storeSlotAt(insnIdx+1, next.Regs[0], localKind(defCat.Kind))), vt)
				}
			}
		}

	case (insn.Opcode >= 0x7b && insn.Opcode <= 0x8f) || (insn.Opcode >= 0x90 && insn.Opcode <= 0xe2):
		defCat := l.definitionCategoryAt(insnIdx, insn.Regs[0])
		vt := verifyTypeFromCategory(defCat)
		setSlot(frame, int(l.storeSlotAt(insnIdx, insn.Regs[0], localKind(defCat.Kind))), vt)
	}
}

func (l *methodLowerer) computeStackMapFrames() (*stackMapState, error) {
	numBlocks := len(l.method.Blocks)
	if numBlocks == 0 {
		return &stackMapState{}, nil
	}
	frameLen := int(l.homeBase + l.homeLimit + l.tempLimit)
	arena := acquireStackMapArena()
	needSlots := (numBlocks + 3) * frameLen
	arena.slab = allocZeroedCapped(arena.slab, needSlots, 512, maxPooledStackMapSlots)
	inSlab := arena.slab[:numBlocks*frameLen]
	entryFrame := slotFrame(arena.slab[numBlocks*frameLen : (numBlocks+1)*frameLen])
	st := slotFrame(arena.slab[(numBlocks+1)*frameLen : (numBlocks+2)*frameLen])
	exBuf := slotFrame(arena.slab[(numBlocks+2)*frameLen : needSlots])
	for i := range entryFrame {
		entryFrame[i] = topSlotEntry()
	}

	slot := 0
	if l.encoded.AccessFlags&dexStatic == 0 {
		if l.encoded.Method.Name == "<init>" {
			setSlot(entryFrame, slot, classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyUninitializedThis})
		} else {
			thisName, err := objectInternalName(l.class.Descriptor)
			if err != nil {
				thisName = "java/lang/Object"
			}
			setSlot(entryFrame, slot, classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: thisName})
		}
		slot++
	}
	for _, descriptor := range l.method.Proto.Parameters {
		vt, wide, err := verifyTypeFromDescriptor(descriptor)
		if err != nil {
			arena.release()
			return nil, methodDiagnostic(l.method.Context, nil, "stackmap", err)
		}
		setSlot(entryFrame, slot, vt)
		slot++
		if wide {
			slot++
		}
	}

	// Mirror emitPrologue() stores before block 0 runs.
	paramReg := l.method.Code.RegistersSize - l.method.Code.InsSize
	jvmLocal := 0
	if l.encoded.AccessFlags&dexStatic == 0 {
		if int(paramReg) >= len(l.directParamSlots) || l.directParamSlots[paramReg] < 0 {
			setSlot(entryFrame, int(l.prologueStoreSlot(paramReg, classfilebuilder.RefLocal)), entryFrame[jvmLocal].vt)
		}
		paramReg++
		jvmLocal++
	}
	for _, descriptor := range l.method.Proto.Parameters {
		kind, err := fieldKind(descriptor)
		if err != nil {
			arena.release()
			return nil, methodDiagnostic(l.method.Context, nil, "stackmap", err)
		}
		words := kind.Words()
		if int(paramReg) >= len(l.directParamSlots) || l.directParamSlots[paramReg] < 0 {
			setSlot(entryFrame, int(l.prologueStoreSlot(paramReg, localKind(kind))), entryFrame[jvmLocal].vt)
		}
		paramReg += uint16(words)
		jvmLocal += words
	}
	for _, z := range l.prologueZeroSlots {
		setSlot(entryFrame, int(z.slot), verifyTypeForZeroSlot(z.kind))
	}

	var deferred map[int]*deferredStore
	if len(l.deferredStores) > 0 {
		deferred = make(map[int]*deferredStore, len(l.deferredStores))
		for i := range l.deferredStores {
			deferred[l.deferredStores[i].index] = &l.deferredStores[i]
		}
	}

	var catchClassByAddr map[uint32]string
	var handlersForInsn [][]int
	if len(l.method.Code.Tries) > 0 {
		catchClassByAddr = make(map[uint32]string, len(l.method.Code.Tries))
		handlersForInsn = make([][]int, len(l.method.Instructions))
		for _, try := range l.method.Code.Tries {
			var tryHandlers []uint32
			seenAddr := make(map[uint32]bool)
			addAddr := func(addr uint32, catchDesc string) {
				if catchDesc == "" {
					catchClassByAddr[addr] = "java/lang/Throwable"
				} else {
					name, err := objectInternalName(catchDesc)
					if err != nil {
						name = "java/lang/Throwable"
					}
					if existing, ok := catchClassByAddr[addr]; !ok {
						catchClassByAddr[addr] = name
					} else {
						catchClassByAddr[addr] = l.mergeCatchClass(existing, name)
					}
				}
				if !seenAddr[addr] {
					seenAddr[addr] = true
					tryHandlers = append(tryHandlers, addr)
				}
			}
			for _, handler := range try.Handler.Handlers {
				addAddr(handler.Address, handler.Type)
			}
			if try.Handler.CatchAllAddress != nil {
				addAddr(*try.Handler.CatchAllAddress, "")
			}
			startAddr := try.StartAddress
			endAddr := try.StartAddress + uint32(try.InstructionCount)
			for idx := l.findInsnAtOrAfter(startAddr); idx < len(l.method.Instructions); idx++ {
				insn := &l.method.Instructions[idx]
				off := insn.Offset
				if off >= endAddr {
					break
				}
				alloc, isNew := l.allocationByNew[idx]
				if ir.MayThrow(insn.Opcode) && !(isNew && alloc.Fused) && !l.deferredInsn[idx] {
					for _, addr := range tryHandlers {
						if hb, ok := l.blockIndexByStart(addr); ok {
							handlersForInsn[idx] = append(handlersForInsn[idx], hb)
						}
					}
				}
			}
		}
	}

	arena.in = allocZeroed(arena.in, numBlocks, 32)
	arena.visited = allocZeroed(arena.visited, numBlocks, 32)
	in := arena.in
	visited := arena.visited
	in[0] = inSlab[0:frameLen:frameLen]
	copy(in[0], entryFrame)
	visited[0] = true

	arena.inQueue = allocZeroed(arena.inQueue, numBlocks, 32)
	inQueue := arena.inQueue
	worklist := allocSliceCap(arena.worklist, numBlocks, 32)
	worklist = append(worklist, 0)
	inQueue[0] = true

	maxSteps := numBlocks*64 + 1024
	steps := 0
	for head := 0; head < len(worklist); head++ {
		steps++
		if steps > maxSteps {
			arena.worklist = worklist
			arena.release()
			return nil, methodDiagnostic(l.method.Context, nil, "stackmap", fmt.Errorf("stack map frame analysis did not converge"))
		}
		b := worklist[head]
		inQueue[b] = false

		copy(st, in[b])
		for _, insnIdx := range l.method.Blocks[b].Instructions {
			if handlersForInsn != nil {
				if handlers := handlersForInsn[insnIdx]; len(handlers) > 0 {
					exState := st
					if alloc, ok := l.allocationByCtor[insnIdx]; ok && !alloc.Fused {
						newLabel := l.allocationNewLabels[alloc.ID]
						copy(exBuf, st)
						exState = exBuf
						for i := range exState {
							if exState[i].vt.Tag == classfilebuilder.VerifyUninitialized && exState[i].vt.NewAt == newLabel {
								exState[i] = topSlotEntry()
							}
						}
					} else if l.isDelegationSite(insnIdx) {
						copy(exBuf, st)
						exState = exBuf
						for i := range exState {
							if exState[i].vt.Tag == classfilebuilder.VerifyUninitializedThis {
								exState[i] = topSlotEntry()
							}
						}
					}
					for _, hb := range handlers {
						var changed bool
						if !visited[hb] {
							base := hb * frameLen
							in[hb] = inSlab[base : base+frameLen : base+frameLen]
							copy(in[hb], exState)
							visited[hb] = true
							changed = true
						} else {
							changed = l.joinSlotFramesInto(in[hb], exState)
						}
						if changed && !inQueue[hb] {
							inQueue[hb] = true
							worklist = append(worklist, hb)
						}
					}
				}
			}
			l.transferSlotFrame(b, insnIdx, st, deferred, catchClassByAddr)
		}
		for _, succ := range l.method.Blocks[b].Successors {
			if !l.blockHasNormalEdgeTo(b, succ) {
				continue
			}
			var changed bool
			if !visited[succ] {
				base := succ * frameLen
				in[succ] = inSlab[base : base+frameLen : base+frameLen]
				copy(in[succ], st)
				visited[succ] = true
				changed = true
			} else {
				changed = l.joinSlotFramesInto(in[succ], st)
			}
			if changed && !inQueue[succ] {
				inQueue[succ] = true
				worklist = append(worklist, succ)
			}
		}
	}
	arena.worklist = worklist

	return &stackMapState{
		arena:            arena,
		entryFrame:       entryFrame,
		in:               in,
		scratch1:         st,
		visited:          visited,
		catchClassByAddr: catchClassByAddr,
		deferred:         deferred,
	}, nil
}

// findUninitReadSlots detects non-parameter JVM local slots that are read when
// their merged verification type is VerifyTop (typically because a register is
// assigned inside a protected try range after an earlier instruction that cannot
// throw the caught exception type at runtime, yet the JVM verifier merges all
// instructions in [from, to) into the handler frame). Pre-initializing such
// single-kind slots with their type-matching zero constant in the prologue
// satisfies both inference (Java 5) and StackMapTable (Java 7+) verifiers
// without affecting runtime values on any reachable execution path.
func (l *methodLowerer) findUninitReadSlots(state *stackMapState) []prologueZeroSlot {
	if state == nil || len(state.entryFrame) == 0 {
		return nil
	}
	numSlots := len(state.entryFrame)
	const (
		kindUnseen   int8 = 0
		kindConflict int8 = -1
		kindInt      int8 = 1
		kindFloat    int8 = 2
		kindLong     int8 = 3
		kindDouble   int8 = 4
		kindRef      int8 = 5
	)
	encodeKind := func(lk classfilebuilder.LocalKind) int8 {
		switch lk {
		case classfilebuilder.IntLocal:
			return kindInt
		case classfilebuilder.FloatLocal:
			return kindFloat
		case classfilebuilder.LongLocal:
			return kindLong
		case classfilebuilder.DoubleLocal:
			return kindDouble
		default:
			return kindRef
		}
	}
	decodeKind := func(code int8) classfilebuilder.LocalKind {
		switch code {
		case kindInt:
			return classfilebuilder.IntLocal
		case kindFloat:
			return classfilebuilder.FloatLocal
		case kindLong:
			return classfilebuilder.LongLocal
		case kindDouble:
			return classfilebuilder.DoubleLocal
		default:
			return classfilebuilder.RefLocal
		}
	}
	var stackKind [64]int8
	var slotKind []int8
	if numSlots <= len(stackKind) {
		slotKind = stackKind[:numSlots]
	} else {
		slotKind = make([]int8, numSlots)
	}
	for i := 0; i < numSlots; i++ {
		if i < int(l.homeBase) || state.entryFrame[i].vt.Tag != classfilebuilder.VerifyTop || state.entryFrame[i].cat2Tail {
			slotKind[i] = kindConflict
		}
	}
	recordKind := func(slot int, lk classfilebuilder.LocalKind) {
		if slot < int(l.homeBase) || slot >= numSlots {
			return
		}
		code := encodeKind(lk)
		if slotKind[slot] == kindUnseen {
			slotKind[slot] = code
		} else if slotKind[slot] != code {
			slotKind[slot] = kindConflict
		}
		if lk == classfilebuilder.LongLocal || lk == classfilebuilder.DoubleLocal {
			if slot+1 >= numSlots {
				slotKind[slot] = kindConflict
			} else if slotKind[slot+1] != kindUnseen && slotKind[slot+1] != kindConflict {
				slotKind[slot] = kindConflict
				slotKind[slot+1] = kindConflict
			}
		}
	}
	var stackUninit [64]bool
	var uninitRead []bool
	if numSlots <= len(stackUninit) {
		uninitRead = stackUninit[:numSlots]
	} else {
		uninitRead = make([]bool, numSlots)
	}
	anyUninit := false
	st := state.scratch1
	if len(st) != numSlots {
		st = make(slotFrame, numSlots)
	}
	for b, block := range l.method.Blocks {
		if !block.Reachable || !state.visited[b] {
			continue
		}
		copy(st, state.in[b])
		for _, index := range block.Instructions {
			if !l.deferredInsn[index] && !l.allocationAliasOps[index] {
				uses, defs := l.method.EffectsAt(index)
				for _, u := range uses {
					rawCat := l.method.CategoryAt(index, u)
					if rawCat.Kind == ir.Unknown || rawCat.Kind == ir.WideUpper {
						continue
					}
					if rawCat.Kind == ir.Null && rawCat.Allocation == ir.PolyZeroAllocation {
						continue
					}
					cat := l.resolvedUseCategoryAt(index, u)
					if cat.Kind == ir.Unknown || cat.Kind == ir.WideUpper || cat.Kind == ir.Null {
						continue
					}
					lk := localKind(cat.Kind)
					slot := int(l.loadSlotAt(index, u, lk))
					if slot >= int(l.homeBase) && slot < numSlots {
						recordKind(slot, lk)
						if st[slot].vt.Tag == classfilebuilder.VerifyTop || st[slot].cat2Tail {
							uninitRead[slot] = true
							anyUninit = true
						}
					}
				}
				if len(defs) > 0 {
					d := defs[0]
					dcat := l.resolvedDefCategoryAt(index, d)
					if dcat.Kind != ir.Unknown && dcat.Kind != ir.WideUpper && dcat.Kind != ir.Null {
						lk := localKind(dcat.Kind)
						slot := int(l.storeSlotAt(index, d, lk))
						if slot >= int(l.homeBase) && slot < numSlots {
							recordKind(slot, lk)
						}
					}
				}
			}
			l.transferSlotFrame(b, index, st, state.deferred, state.catchClassByAddr)
		}
	}
	if !anyUninit {
		return nil
	}
	var result []prologueZeroSlot
	for slot := int(l.homeBase); slot < numSlots; slot++ {
		if !uninitRead[slot] {
			continue
		}
		code := slotKind[slot]
		if code <= 0 {
			continue
		}
		lk := decodeKind(code)
		if (lk == classfilebuilder.LongLocal || lk == classfilebuilder.DoubleLocal) &&
			(slot+1 >= numSlots || slotKind[slot+1] != kindUnseen) {
			continue
		}
		result = append(result, prologueZeroSlot{slot: uint16(slot), kind: lk})
	}
	return result
}

func (l *methodLowerer) emitStackMapTable(state *stackMapState) error {
	if !l.needsStackMapFrames() {
		return nil
	}
	if state == nil {
		var err error
		state, err = l.computeStackMapFrames()
		if err != nil {
			return err
		}
		defer state.release()
	}
	entryFrame := state.entryFrame
	frameLen := len(entryFrame)
	in := state.in
	visited := state.visited
	catchClassByAddr := state.catchClassByAddr
	deferred := state.deferred
	numBlocks := len(l.method.Blocks)

	var blockEmitsBytes, targetBlocks, handlerBlocks, resolvedVisited, resolvedOwned []bool
	var resolvedTarget []int
	var resolvedLocals []slotFrame
	if arena := state.arena; arena != nil {
		arena.blockEmitsBytes = allocZeroed(arena.blockEmitsBytes, numBlocks, 32)
		arena.targetBlocks = allocZeroed(arena.targetBlocks, numBlocks, 32)
		arena.handlerBlocks = allocZeroed(arena.handlerBlocks, numBlocks, 32)
		arena.resolvedTarget = allocZeroed(arena.resolvedTarget, numBlocks, 32)
		arena.resolvedLocals = allocZeroed(arena.resolvedLocals, numBlocks, 32)
		arena.resolvedVisited = allocZeroed(arena.resolvedVisited, numBlocks, 32)
		arena.resolvedOwned = allocZeroed(arena.resolvedOwned, numBlocks, 32)
		blockEmitsBytes = arena.blockEmitsBytes
		targetBlocks = arena.targetBlocks
		handlerBlocks = arena.handlerBlocks
		resolvedTarget = arena.resolvedTarget
		resolvedLocals = arena.resolvedLocals
		resolvedVisited = arena.resolvedVisited
		resolvedOwned = arena.resolvedOwned
	} else {
		blockEmitsBytes = make([]bool, numBlocks)
		targetBlocks = make([]bool, numBlocks)
		handlerBlocks = make([]bool, numBlocks)
		resolvedTarget = make([]int, numBlocks)
		resolvedLocals = make([]slotFrame, numBlocks)
		resolvedVisited = make([]bool, numBlocks)
		resolvedOwned = make([]bool, numBlocks)
	}

	for b, block := range l.method.Blocks {
		if !block.Reachable {
			continue
		}
		for _, insnIdx := range block.Instructions {
			if store, ok := deferred[insnIdx]; ok {
				if !store.direct {
					blockEmitsBytes[b] = true
					break
				}
				continue
			}
			if alloc, ok := l.allocationByNew[insnIdx]; ok && alloc.Fused {
				continue
			}
			if l.allocationAliasOps[insnIdx] {
				continue
			}
			op := l.method.Instructions[insnIdx].Opcode
			if op >= 0x0a && op <= 0x0c {
				continue
			}
			if op >= 0x01 && op <= 0x09 {
				kind := l.method.CategoryAt(insnIdx, l.method.Instructions[insnIdx].Regs[0]).Kind
				if def, ok := l.method.DefinitionAt(insnIdx); ok && def.Register == int32(l.method.Instructions[insnIdx].Regs[0]) {
					kind = def.Category.Kind
				}
				if kind == ir.Unknown {
					kind = l.method.CategoryAt(insnIdx, l.method.Instructions[insnIdx].Regs[1]).Kind
				}
				if kind == ir.Unknown {
					continue
				}
			}
			blockEmitsBytes[b] = true
			break
		}
	}

	resolveBlock := func(b int) int {
		for k := b; k < numBlocks; k++ {
			if blockEmitsBytes[k] {
				return k
			}
		}
		return -1
	}

	for _, block := range l.method.Blocks {
		if !block.Reachable {
			continue
		}
		for _, idx := range block.Instructions {
			insn := l.method.Instructions[idx]
			if isBranchOpcode(insn.Opcode) && insn.Target >= 0 {
				if tb, ok := l.blockIndexByStart(uint32(insn.Target)); ok {
					targetBlocks[tb] = true
				}
			} else if insn.Opcode == 0x2b || insn.Opcode == 0x2c {
				if tb, ok := l.blockIndexByStart(insn.End()); ok {
					targetBlocks[tb] = true
				}
				for _, t := range insn.Targets {
					if tb, ok := l.blockIndexByStart(uint32(t)); ok {
						targetBlocks[tb] = true
					}
				}
			}
		}
	}
	for b, block := range l.method.Blocks {
		if !block.Reachable {
			continue
		}
		if _, isHandler := catchClassByAddr[block.Start]; isHandler {
			handlerBlocks[b] = true
			if _, hasTrampoline := l.handlerTrampolines[block.Start]; hasTrampoline {
				// Trampoline itself branches to block.Start.
				targetBlocks[b] = true
			}
		}
		if len(block.Instructions) > 0 && b+1 < numBlocks {
			lastOp := l.method.Instructions[block.Instructions[len(block.Instructions)-1]].Opcode
			if lastOp == 0x27 || (lastOp >= 0x0e && lastOp <= 0x11) || (lastOp >= 0x28 && lastOp <= 0x2c) {
				if next := resolveBlock(b + 1); next >= 0 {
					targetBlocks[next] = true
				}
			}
		}
	}

	for i := range resolvedTarget {
		resolvedTarget[i] = -1
	}
	var resolvedSlab []slotEntry
	if state.arena != nil {
		resolvedSlab = state.arena.resolvedSlab[:0]
	}

	for b := 0; b < numBlocks; b++ {
		if !l.method.Blocks[b].Reachable || (!targetBlocks[b] && !handlerBlocks[b]) {
			continue
		}
		frame := in[b]
		if !visited[b] {
			frame = entryFrame
		}
		if handlerBlocks[b] {
			block := l.method.Blocks[b]
			catchCls := catchClassByAddr[block.Start]
			if catchCls == "" {
				catchCls = "java/lang/Throwable"
			}
			stackTop := []classfilebuilder.VerificationType{{Tag: classfilebuilder.VerifyObject, Class: catchCls}}
			if trampoline, ok := l.handlerTrampolines[block.Start]; ok {
				l.code.AddFrame(trampoline, compactStackMapLocals(frame), stackTop)
			} else if len(block.Instructions) > 0 && l.method.Instructions[block.Instructions[0]].Opcode == 0x0d {
				k := resolveBlock(b)
				if k >= 0 {
					l.code.AddFrame(l.blockLabels[k], compactStackMapLocals(frame), stackTop)
				}
				continue
			}
		}
		if !targetBlocks[b] {
			continue
		}
		k := resolveBlock(b)
		if k < 0 {
			continue
		}
		resolvedTarget[k] = k
		if !resolvedVisited[k] {
			resolvedLocals[k] = frame
			resolvedVisited[k] = true
		} else {
			if !resolvedOwned[k] {
				start := len(resolvedSlab)
				resolvedSlab = append(resolvedSlab, resolvedLocals[k]...)
				resolvedLocals[k] = slotFrame(resolvedSlab[start : start+frameLen : start+frameLen])
				resolvedOwned[k] = true
			}
			l.joinSlotFramesInto(resolvedLocals[k], frame)
		}
	}
	if state.arena != nil {
		state.arena.resolvedSlab = resolvedSlab
	}

	for k := 0; k < numBlocks; k++ {
		if resolvedTarget[k] < 0 {
			continue
		}
		l.code.AddFrame(l.blockLabels[k], compactStackMapLocals(resolvedLocals[k]), nil)
	}
	return nil
}
