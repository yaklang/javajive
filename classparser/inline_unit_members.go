package javaclassparser

import (
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

const (
	maxInlineUnitMembers = 64
	maxInlineUnitDepth   = 8
)

type inlineUnitMember struct {
	binaryName  string
	simpleName  string
	outerBinary string
	innerFlags  uint16
	obj         *ClassObject
}

type inlineEnumSwitchField struct {
	enumBinary string
	cases      map[int]string
}

type inlineEnumSwitchHolder struct {
	fields map[string]*inlineEnumSwitchField
}

type inlineUnitState struct {
	rootBinary   string
	rootPackage  string
	declMap      map[string]string // dotted binary name -> dotted source name (pkg.Outer.Inner)
	children     map[string][]*inlineUnitMember
	inlined      map[string]bool
	enumSwitches map[string]*inlineEnumSwitchHolder
}

// detectCrossingExceptionHandlers scans raw JVM exception_table intervals for
// strict crossing overlap: a.Start < b.Start < a.End < b.End (or symmetric).
// Such ranges cannot be structured into nested Java try-catch-finally blocks,
// even when protected blocks contain no MayThrow opcodes.
func detectCrossingExceptionHandlers(table []*ExceptionTableEntry) (*ExceptionTableEntry, *ExceptionTableEntry, bool) {
	if len(table) < 2 {
		return nil, nil, false
	}
	for i := 0; i < len(table); i++ {
		a := table[i]
		if a == nil || a.StartPc >= a.EndPc {
			continue
		}
		for j := i + 1; j < len(table); j++ {
			b := table[j]
			if b == nil || b.StartPc >= b.EndPc {
				continue
			}
			if (a.StartPc < b.StartPc && b.StartPc < a.EndPc && a.EndPc < b.EndPc) ||
				(b.StartPc < a.StartPc && a.StartPc < b.EndPc && b.EndPc < a.EndPc) {
				return a, b, true
			}
		}
	}
	return nil, nil, false
}

func (c *ClassObjectDumper) initInlineUnit() {
	if !c.options.InlineInnerClasses || c.foldSiblingResolver == nil || c.nativeMemberRoot != nil || c.inlineUnit != nil {
		return
	}
	if c.obj == nil {
		return
	}
	rootBin := c.obj.GetClassName()
	if rootBin == "" {
		return
	}
	// Do not inline sibling members if the caller explicitly asked to decompile
	// an inner class itself (where an InnerClasses self-row names an enclosing outer).
	if _, _, _, isNested := originalMemberOwner(c.obj); isNested {
		return
	}
	rootPkg := ""
	if slash := strings.LastIndexByte(rootBin, '/'); slash >= 0 {
		rootPkg = strings.ReplaceAll(rootBin[:slash], "/", ".")
	}
	unit := &inlineUnitState{
		rootBinary:   rootBin,
		rootPackage:  rootPkg,
		declMap:      make(map[string]string),
		children:     make(map[string][]*inlineUnitMember),
		inlined:      make(map[string]bool),
		enumSwitches: make(map[string]*inlineEnumSwitchHolder),
	}

	// CollectInnerClasses maps (binary -> outer, simpleName) across all visited
	// class objects so arbitrary nesting A$B$C resolves cleanly to A.B.C while
	// leaving literal '$' identifiers without InnerClasses provenance untouched.
	type icRow struct {
		outer string
		inner string
	}
	icInfo := make(map[string]icRow)
	recordInnerTable := func(obj *ClassObject) {
		if obj == nil {
			return
		}
		for _, attr := range obj.Attributes {
			ic, ok := attr.(*InnerClassesAttribute)
			if !ok || ic == nil {
				continue
			}
			for _, row := range ic.Classes {
				if row == nil || row.OuterClassInfoIndex == 0 || row.InnerNameIndex == 0 {
					continue
				}
				innerBin, okI := sourceBridgeClassName(obj, row.InnerClassInfoIndex)
				outerBin, okO := sourceBridgeClassName(obj, row.OuterClassInfoIndex)
				simple, okS := sourceBridgeUTF8(obj, row.InnerNameIndex)
				if !okI || !okO || !okS || innerBin == "" || outerBin == "" || simple == "" {
					continue
				}
				if class_context.SafeIdentifier(simple) != simple {
					continue
				}
				if _, exists := icInfo[innerBin]; !exists {
					icInfo[innerBin] = icRow{outer: outerBin, inner: simple}
				}
			}
		}
	}

	type queueItem struct {
		obj   *ClassObject
		depth int
	}
	queue := []queueItem{{obj: c.obj, depth: 0}}
	visited := map[string]bool{rootBin: true}
	recordInnerTable(c.obj)

	for len(queue) > 0 && len(unit.inlined) < maxInlineUnitMembers {
		cur := queue[0]
		queue = queue[1:]
		enclosingBin := cur.obj.GetClassName()
		if cur.depth >= maxInlineUnitDepth {
			continue
		}
		// Inspect InnerClasses rows owned by enclosingBin.
		for _, attr := range cur.obj.Attributes {
			ic, ok := attr.(*InnerClassesAttribute)
			if !ok || ic == nil {
				continue
			}
			for _, row := range ic.Classes {
				if row == nil {
					continue
				}
				innerBin, okI := sourceBridgeClassName(cur.obj, row.InnerClassInfoIndex)
				if !okI || innerBin == "" || innerBin == enclosingBin {
					continue
				}
				// Synthetic anonymous helper class (e.g. Outer$1 holding $SwitchMap$...).
				if row.InnerNameIndex == 0 {
					if strings.HasPrefix(innerBin, enclosingBin+"$") {
						if _, already := unit.enumSwitches[innerBin]; !already {
							if raw, found := c.foldSiblingResolver(innerBin); found && len(raw) > 0 {
								if helperObj, err := c.parseResolved(raw); err == nil && helperObj != nil {
									if holder := parseInlineEnumSwitchHolder(helperObj); holder != nil {
										unit.enumSwitches[innerBin] = holder
									}
								}
							}
						}
					}
					continue
				}
				outerBin, okO := sourceBridgeClassName(cur.obj, row.OuterClassInfoIndex)
				if !okO || outerBin != enclosingBin {
					continue
				}
				// Skip synthetic compiler-generated classes.
				if row.InnerClassAccessFlags&0x1000 != 0 {
					continue
				}
				simple, okS := sourceBridgeUTF8(cur.obj, row.InnerNameIndex)
				if !okS || simple == "" || class_context.SafeIdentifier(simple) != simple {
					continue
				}
				if visited[innerBin] || len(unit.inlined) >= maxInlineUnitMembers {
					continue
				}
				raw, found := c.foldSiblingResolver(innerBin)
				if !found || len(raw) == 0 {
					continue
				}
				childObj, err := c.parseResolved(raw)
				if err != nil || childObj == nil || childObj.GetClassName() != innerBin {
					continue
				}
				visited[innerBin] = true
				unit.inlined[innerBin] = true
				recordInnerTable(childObj)
				member := &inlineUnitMember{
					binaryName:  innerBin,
					simpleName:  simple,
					outerBinary: enclosingBin,
					innerFlags:  row.InnerClassAccessFlags,
					obj:         childObj,
				}
				unit.children[enclosingBin] = append(unit.children[enclosingBin], member)
				queue = append(queue, queueItem{obj: childObj, depth: cur.depth + 1})
			}
		}
	}

	// Build binaryDot -> sourceDot mapping from collected InnerClasses metadata.
	resolveSourceDot := func(bin string) (string, bool) {
		var parts []string
		cur := bin
		seen := make(map[string]bool)
		for len(seen) < 16 {
			if seen[cur] {
				return "", false
			}
			seen[cur] = true
			row, ok := icInfo[cur]
			if !ok {
				break
			}
			parts = append(parts, row.inner)
			cur = row.outer
		}
		if len(parts) == 0 {
			return "", false
		}
		var b strings.Builder
		b.WriteString(strings.ReplaceAll(cur, "/", "."))
		for i := len(parts) - 1; i >= 0; i-- {
			b.WriteByte('.')
			b.WriteString(parts[i])
		}
		return b.String(), true
	}
	for bin := range icInfo {
		if src, ok := resolveSourceDot(bin); ok {
			binDot := strings.ReplaceAll(bin, "/", ".")
			if src != binDot {
				unit.declMap[binDot] = src
			}
		}
	}

	if len(unit.inlined) > 0 || len(unit.declMap) > 0 || len(unit.enumSwitches) > 0 {
		c.inlineUnit = unit
	}
}

func (c *ClassObjectDumper) wireInlineUnit(funcCtx *class_context.ClassContext) {
	if c.inlineUnit == nil || funcCtx == nil {
		return
	}
	unit := c.inlineUnit
	if c.inlineUnitMember != nil {
		funcCtx.LexicalClassName = c.inlineUnitMember.simpleName
	}
	priorDecl := funcCtx.DeclarationSourceName
	funcCtx.DeclarationSourceName = func(binaryName string) (string, bool) {
		key := strings.ReplaceAll(binaryName, "/", ".")
		if src, ok := unit.declMap[key]; ok {
			if funcCtx.PackageName != "" && strings.HasPrefix(src, funcCtx.PackageName+".") {
				return strings.TrimPrefix(src, funcCtx.PackageName+"."), true
			}
			return src, true
		}
		if priorDecl != nil {
			return priorDecl(binaryName)
		}
		return "", false
	}
	if len(unit.enumSwitches) > 0 && funcCtx.SourceEnumSwitch == nil {
		funcCtx.SourceEnumSwitch = func(value any, labels []int) (string, map[int]string, bool) {
			raw, ok := value.(values.JavaValue)
			if !ok || raw == nil {
				return "", nil, false
			}
			arr, ok := values.UnpackSoltValue(raw).(*values.JavaArrayMember)
			if !ok || arr == nil {
				return "", nil, false
			}
			field, ok := values.UnpackSoltValue(arr.Object).(*values.JavaClassMember)
			if !ok || field == nil {
				return "", nil, false
			}
			holderKey := strings.ReplaceAll(field.Name, ".", "/")
			holder := unit.enumSwitches[holderKey]
			if holder == nil {
				return "", nil, false
			}
			info := holder.fields[field.Member]
			if info == nil || len(info.cases) == 0 {
				return "", nil, false
			}
			call, ok := values.UnpackSoltValue(arr.Index).(*values.FunctionCallExpression)
			if !ok || call == nil || call.FunctionName != "ordinal" || len(call.Arguments) != 0 || call.Object == nil {
				return "", nil, false
			}
			mapping := make(map[int]string, len(labels))
			for _, label := range labels {
				constName, found := info.cases[label]
				if !found || constName == "" {
					return "", nil, false
				}
				mapping[label] = constName
			}
			return call.Object.String(funcCtx), mapping, true
		}
	}
}

func (c *ClassObjectDumper) renderInlineUnitMembers() ([]string, error) {
	if c.inlineUnit == nil || c.nativeMemberRoot != nil {
		return nil, nil
	}
	children := c.inlineUnit.children[c.obj.GetClassName()]
	if len(children) == 0 {
		return nil, nil
	}
	rendered := make([]string, 0, len(children))
	for _, m := range children {
		if c.Work != nil {
			if err := c.Work.Check(); err != nil {
				return nil, err
			}
		}
		sub := NewClassObjectDumper(m.obj)
		sub.options = c.options
		sub.Work = c.Work
		sub.report = c.report
		sub.foldSiblingResolver = c.foldSiblingResolver
		sub.declarationResolver = c.declarationResolver
		sub.inlineUnit = c.inlineUnit
		sub.inlineUnitMember = m
		src, err := sub.DumpClass()
		if err != nil {
			if isRequestWorkError(err) {
				return nil, err
			}
			// Do not fail the outer class if one nested member cannot be recovered;
			// record a diagnostic and emit a clear placeholder comment.
			c.appendDiagnostic(DecompileDiagnostic{
				Code:    "inline_member_failed",
				Method:  m.binaryName,
				Message: fmt.Sprintf("failed to inline member class %s: %v", m.simpleName, err),
			})
			continue
		}
		// Merge external imports collected by the child into the enclosing unit.
		if sub.FuncCtx != nil && c.FuncCtx != nil {
			for _, imp := range sub.FuncCtx.GetAllImported() {
				if c.inlineUnit.isInlinedOrRoot(imp) {
					continue
				}
				c.FuncCtx.Import(imp)
			}
			if sub.FuncCtx.StaticMethodImports != nil && c.FuncCtx.StaticMethodImports != nil {
				for _, s := range sub.FuncCtx.StaticMethodImports.Imports() {
					// Static imports are formatted "pkg.Cls.method"; best-effort skip internal members.
					_ = s
				}
			}
		}
		src = strings.TrimSpace(src)
		if src == "" {
			continue
		}
		indented := indentBlock(src, "\t")
		rendered = append(rendered, "\n"+indented+"\n")
	}
	return rendered, nil
}

func (u *inlineUnitState) isInlinedOrRoot(dotted string) bool {
	bin := strings.ReplaceAll(dotted, ".", "/")
	if bin == u.rootBinary || u.inlined[bin] {
		return true
	}
	if _, ok := u.declMap[dotted]; ok {
		return true
	}
	return false
}

func indentBlock(src, prefix string) string {
	lines := strings.Split(src, "\n")
	var b strings.Builder
	b.Grow(len(src) + len(lines)*len(prefix))
	for i, ln := range lines {
		if ln != "" {
			b.WriteString(prefix)
			b.WriteString(ln)
		}
		if i+1 < len(lines) {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// parseInlineEnumSwitchHolder inspects a synthetic anonymous class (e.g. Outer$1)
// for javac's `$SwitchMap$` static int[] tables initialized in <clinit>().
func parseInlineEnumSwitchHolder(obj *ClassObject) *inlineEnumSwitchHolder {
	if obj == nil {
		return nil
	}
	// Check if the class declares at least one static int[] $SwitchMap$ field.
	switchFields := make(map[string]bool)
	for _, f := range obj.Fields {
		if f == nil || f.AccessFlags&0x0008 == 0 {
			continue
		}
		name, err1 := obj.getUtf8(f.NameIndex)
		desc, err2 := obj.getUtf8(f.DescriptorIndex)
		if err1 == nil && err2 == nil && desc == "[I" && strings.Contains(name, "$SwitchMap$") {
			switchFields[name] = true
		}
	}
	if len(switchFields) == 0 {
		return nil
	}
	var clinitCode []byte
	for _, m := range obj.Methods {
		if m == nil {
			continue
		}
		name, err := obj.getUtf8(m.NameIndex)
		if err != nil || name != "<clinit>" {
			continue
		}
		for _, a := range m.Attributes {
			if code, ok := a.(*CodeAttribute); ok && code != nil {
				clinitCode = code.Code
				break
			}
		}
	}
	if len(clinitCode) == 0 {
		return nil
	}

	resolveFieldref := func(cpIdx uint16) (owner, name, desc string, ok bool) {
		ci, err := obj.getConstantInfo(cpIdx)
		if err != nil {
			return "", "", "", false
		}
		fr, ok := ci.(*ConstantFieldrefInfo)
		if !ok || fr == nil {
			return "", "", "", false
		}
		owner, okO := sourceBridgeClassName(obj, fr.ClassIndex)
		if !okO {
			return "", "", "", false
		}
		nti, err := obj.getConstantInfo(fr.NameAndTypeIndex)
		if err != nil {
			return "", "", "", false
		}
		nt, ok := nti.(*ConstantNameAndTypeInfo)
		if !ok || nt == nil {
			return "", "", "", false
		}
		n, err1 := obj.getUtf8(nt.NameIndex)
		d, err2 := obj.getUtf8(nt.DescriptorIndex)
		if err1 != nil || err2 != nil {
			return "", "", "", false
		}
		return owner, n, d, true
	}

	resolveMethodref := func(cpIdx uint16) (owner, name, desc string, ok bool) {
		ci, err := obj.getConstantInfo(cpIdx)
		if err != nil {
			return "", "", "", false
		}
		mr, ok := ci.(*ConstantMethodrefInfo)
		if !ok || mr == nil {
			return "", "", "", false
		}
		owner, okO := sourceBridgeClassName(obj, mr.ClassIndex)
		if !okO {
			return "", "", "", false
		}
		nti, err := obj.getConstantInfo(mr.NameAndTypeIndex)
		if err != nil {
			return "", "", "", false
		}
		nt, ok := nti.(*ConstantNameAndTypeInfo)
		if !ok || nt == nil {
			return "", "", "", false
		}
		n, err1 := obj.getUtf8(nt.NameIndex)
		d, err2 := obj.getUtf8(nt.DescriptorIndex)
		if err1 != nil || err2 != nil {
			return "", "", "", false
		}
		return owner, n, d, true
	}

	resolveIntConst := func(cpIdx uint16) (int, bool) {
		ci, err := obj.getConstantInfo(cpIdx)
		if err != nil {
			return 0, false
		}
		if iv, ok := ci.(*ConstantIntegerInfo); ok && iv != nil {
			return int(iv.Value), true
		}
		return 0, false
	}

	// Walk bytecode recognizing:
	//   getstatic holder.$SwitchMap$... ([I)
	//   getstatic EnumClass.CONST (LEnumClass;)
	//   invokevirtual EnumClass.ordinal()I
	//   iconst_N / bipush / sipush / ldc
	//   iastore
	holder := &inlineEnumSwitchHolder{fields: make(map[string]*inlineEnumSwitchField)}
	curField := ""
	curEnum := ""
	curConst := ""
	sawOrdinal := false
	curVal := 0
	hasVal := false

	pc := 0
	n := len(clinitCode)
	for pc < n {
		op := clinitCode[pc]
		switch op {
		case core.OP_GETSTATIC:
			if pc+2 >= n {
				return finalizeSwitchHolder(holder)
			}
			idx := binary.BigEndian.Uint16(clinitCode[pc+1 : pc+3])
			if owner, fname, fdesc, ok := resolveFieldref(idx); ok {
				if owner == obj.GetClassName() && switchFields[fname] && fdesc == "[I" {
					curField = fname
					curEnum, curConst, sawOrdinal, hasVal = "", "", false, false
				} else if curField != "" && fdesc == "L"+owner+";" {
					curEnum = owner
					curConst = fname
					sawOrdinal, hasVal = false, false
				}
			}
			pc += 3
		case core.OP_INVOKEVIRTUAL:
			if pc+2 >= n {
				return finalizeSwitchHolder(holder)
			}
			idx := binary.BigEndian.Uint16(clinitCode[pc+1 : pc+3])
			if owner, mname, mdesc, ok := resolveMethodref(idx); ok {
				if curField != "" && owner == curEnum && mname == "ordinal" && mdesc == "()I" {
					sawOrdinal = true
				}
			}
			pc += 3
		case core.OP_ICONST_M1, core.OP_ICONST_0, core.OP_ICONST_1, core.OP_ICONST_2, core.OP_ICONST_3, core.OP_ICONST_4, core.OP_ICONST_5:
			if sawOrdinal {
				curVal = int(op) - int(core.OP_ICONST_0)
				hasVal = true
			}
			pc++
		case core.OP_BIPUSH:
			if pc+1 >= n {
				return finalizeSwitchHolder(holder)
			}
			if sawOrdinal {
				curVal = int(int8(clinitCode[pc+1]))
				hasVal = true
			}
			pc += 2
		case core.OP_SIPUSH:
			if pc+2 >= n {
				return finalizeSwitchHolder(holder)
			}
			if sawOrdinal {
				curVal = int(int16(binary.BigEndian.Uint16(clinitCode[pc+1 : pc+3])))
				hasVal = true
			}
			pc += 3
		case core.OP_LDC:
			if pc+1 >= n {
				return finalizeSwitchHolder(holder)
			}
			if sawOrdinal {
				if v, ok := resolveIntConst(uint16(clinitCode[pc+1])); ok {
					curVal = v
					hasVal = true
				}
			}
			pc += 2
		case core.OP_LDC_W:
			if pc+2 >= n {
				return finalizeSwitchHolder(holder)
			}
			if sawOrdinal {
				if v, ok := resolveIntConst(binary.BigEndian.Uint16(clinitCode[pc+1 : pc+3])); ok {
					curVal = v
					hasVal = true
				}
			}
			pc += 3
		case core.OP_IASTORE:
			if curField != "" && curEnum != "" && curConst != "" && sawOrdinal && hasVal {
				entry := holder.fields[curField]
				if entry == nil {
					entry = &inlineEnumSwitchField{enumBinary: curEnum, cases: make(map[int]string)}
					holder.fields[curField] = entry
				}
				entry.cases[curVal] = curConst
			}
			curField, curEnum, curConst, sawOrdinal, hasVal = "", "", "", false, false
			pc++
		default:
			step := jvmOpcodeLen(clinitCode, pc)
			if step <= 0 {
				return finalizeSwitchHolder(holder)
			}
			pc += step
		}
	}
	return finalizeSwitchHolder(holder)
}

func finalizeSwitchHolder(h *inlineEnumSwitchHolder) *inlineEnumSwitchHolder {
	if h == nil || len(h.fields) == 0 {
		return nil
	}
	return h
}

func jvmOpcodeLen(code []byte, pc int) int {
	if pc >= len(code) {
		return 0
	}
	op := code[pc]
	switch op {
	case core.OP_BIPUSH, core.OP_LDC, core.OP_ILOAD, core.OP_LLOAD, core.OP_FLOAD, core.OP_DLOAD, core.OP_ALOAD,
		core.OP_ISTORE, core.OP_LSTORE, core.OP_FSTORE, core.OP_DSTORE, core.OP_ASTORE, core.OP_RET, core.OP_NEWARRAY:
		return 2
	case core.OP_SIPUSH, core.OP_LDC_W, core.OP_LDC2_W, core.OP_IINC,
		core.OP_IFEQ, core.OP_IFNE, core.OP_IFLT, core.OP_IFGE, core.OP_IFGT, core.OP_IFLE,
		core.OP_IF_ICMPEQ, core.OP_IF_ICMPNE, core.OP_IF_ICMPLT, core.OP_IF_ICMPGE, core.OP_IF_ICMPGT, core.OP_IF_ICMPLE,
		core.OP_IF_ACMPEQ, core.OP_IF_ACMPNE, core.OP_GOTO, core.OP_JSR, core.OP_IFNULL, core.OP_IFNONNULL,
		core.OP_GETSTATIC, core.OP_PUTSTATIC, core.OP_GETFIELD, core.OP_PUTFIELD,
		core.OP_INVOKEVIRTUAL, core.OP_INVOKESPECIAL, core.OP_INVOKESTATIC,
		core.OP_NEW, core.OP_ANEWARRAY, core.OP_CHECKCAST, core.OP_INSTANCEOF:
		return 3
	case core.OP_MULTIANEWARRAY:
		return 4
	case core.OP_INVOKEINTERFACE, core.OP_INVOKEDYNAMIC, core.OP_GOTO_W, core.OP_JSR_W:
		return 5
	case core.OP_WIDE:
		if pc+1 < len(code) && code[pc+1] == core.OP_IINC {
			return 6
		}
		return 4
	case core.OP_TABLESWITCH:
		pad := (4 - ((pc + 1) % 4)) % 4
		base := pc + 1 + pad
		if base+12 > len(code) {
			return 0
		}
		low := int32(binary.BigEndian.Uint32(code[base+4 : base+8]))
		high := int32(binary.BigEndian.Uint32(code[base+8 : base+12]))
		if high < low || high-low > 65536 {
			return 0
		}
		return (base + 12 + int(high-low+1)*4) - pc
	case core.OP_LOOKUPSWITCH:
		pad := (4 - ((pc + 1) % 4)) % 4
		base := pc + 1 + pad
		if base+8 > len(code) {
			return 0
		}
		npairs := int32(binary.BigEndian.Uint32(code[base+4 : base+8]))
		if npairs < 0 || npairs > 65536 {
			return 0
		}
		return (base + 8 + int(npairs)*8) - pc
	default:
		return 1
	}
}

func isSyntheticOuterThisFieldName(name string) bool {
	if !strings.HasPrefix(name, "this$") || len(name) <= len("this$") {
		return false
	}
	for i := len("this$"); i < len(name); i++ {
		if name[i] < '0' || name[i] > '9' {
			return false
		}
	}
	return true
}

func inlineMemberHasUnboundOuterTypeVar(obj *ClassObject) bool {
	if obj == nil {
		return false
	}
	classSigStr := ""
	for _, attr := range obj.Attributes {
		if s, ok := attr.(*SignatureAttribute); ok && s != nil {
			if raw, err := obj.getUtf8(s.SignatureIndex); err == nil {
				classSigStr = raw
			}
			break
		}
	}
	own := types.ClassFormalTypeParamNames(classSigStr)
	if len(own) == 0 {
		return false
	}
	ownSet := make(map[string]bool, len(own))
	for _, n := range own {
		ownSet[n] = true
	}
	for _, ref := range types.FreeTypeVarRefsInClassSig(classSigStr) {
		if ref != "" && !ownSet[ref] {
			return true
		}
	}
	for _, f := range obj.Fields {
		if f == nil {
			continue
		}
		for _, attr := range f.Attributes {
			if s, ok := attr.(*SignatureAttribute); ok && s != nil {
				if raw, err := obj.getUtf8(s.SignatureIndex); err == nil {
					for _, ref := range types.TypeVarRefsInFieldSig(raw) {
						if ref != "" && !ownSet[ref] {
							return true
						}
					}
				}
				break
			}
		}
	}
	return false
}

func inlineMemberNeedsStatic(obj *ClassObject, outerBinary string) bool {
	if obj == nil || outerBinary == "" || inlineMemberHasUnboundOuterTypeVar(obj) {
		return false
	}
	outerDesc := "L" + outerBinary + ";"
	for _, f := range obj.Fields {
		if f == nil {
			continue
		}
		name, err1 := obj.getUtf8(f.NameIndex)
		desc, err2 := obj.getUtf8(f.DescriptorIndex)
		if err1 == nil && err2 == nil && desc == outerDesc && isSyntheticOuterThisFieldName(name) {
			return true
		}
	}
	ctorPrefix := "(" + outerDesc
	for _, m := range obj.Methods {
		if m == nil {
			continue
		}
		name, err1 := obj.getUtf8(m.NameIndex)
		desc, err2 := obj.getUtf8(m.DescriptorIndex)
		if err1 == nil && err2 == nil && name == "<init>" && strings.HasPrefix(desc, ctorPrefix) {
			return true
		}
	}
	return false
}

func formatInlineMemberAccessFlags(existing string, innerFlags uint16, isInterface, isEnum, isRecord, forceStatic bool) string {
	var filtered []string
	for _, tok := range strings.Fields(existing) {
		switch tok {
		case "public", "private", "protected", "static":
			continue
		default:
			filtered = append(filtered, tok)
		}
	}
	flags := strings.Join(filtered, " ")
	if !isInterface && !isEnum && !isRecord && (innerFlags&0x0008 != 0 || forceStatic) {
		flags = strings.TrimSpace("static " + flags)
	}
	switch {
	case innerFlags&0x0001 != 0:
		flags = strings.TrimSpace("public " + flags)
	case innerFlags&0x0002 != 0:
		flags = strings.TrimSpace("private " + flags)
	case innerFlags&0x0004 != 0:
		flags = strings.TrimSpace("protected " + flags)
	}
	return flags
}
