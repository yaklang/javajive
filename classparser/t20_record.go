package javaclassparser

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func init() {
	TryRecordLayout = tryRecordLayout
	AfterMembersDumped = afterRecordMembersDumped
}

func afterRecordMembersDumped(c *ClassObjectDumper) {
	if c == nil || c.obj == nil {
		return
	}
	if w := c.recordWork; w != nil {
		applyRecordSkips(c, w.layout, w.components)
		c.recordWork = nil
	}
}

type recordWork struct {
	layout     *RecordLayout
	components []recordComponent
}

type recordComponent struct {
	Name       string
	Descriptor string
	Signature  string
	Annos      []*AnnotationAttribute
}

func tryRecordLayout(c *ClassObjectDumper) *RecordLayout {
	if c == nil || c.obj == nil {
		return nil
	}
	target := c.options.TargetSourceVersion
	if target == 0 {
		target = core.ClassMajorToSourceVersion(c.obj.MajorVersion)
	}
	if target < 16 {
		return nil
	}
	comps, ok := parseRecordComponents(c.obj)
	if !ok {
		return nil
	}
	layout := buildRecordLayout(c, comps)
	if layout == nil {
		return nil
	}
	applyRecordSkips(c, layout, comps)
	c.recordWork = &recordWork{layout: layout, components: comps}
	c.recordReconstructionOK = true
	return layout
}

func parseRecordComponents(obj *ClassObject) ([]recordComponent, bool) {
	info := recordAttributeBytes(obj)
	if info == nil {
		return nil, false
	}
	p := &ClassParser{reader: NewClassReader(info), classObj: obj, attrCtx: attrCtxRecordComponent}
	n := int(p.reader.readUint16())
	if !p.reader.reserve(int64(n), 6) {
		return nil, false
	}
	out := make([]recordComponent, 0, n)
	for i := 0; i < n; i++ {
		nameIdx := p.reader.readUint16()
		descIdx := p.reader.readUint16()
		name, named := sourceBridgeUTF8(obj, nameIdx)
		if !named {
			return nil, false
		}
		desc, typed := sourceBridgeUTF8(obj, descIdx)
		if !typed {
			return nil, false
		}
		rc := recordComponent{Name: name, Descriptor: desc}
		attrs := p.readAttributes()
		if p.reader.Err() != nil {
			return nil, false
		}
		for _, a := range attrs {
			switch t := a.(type) {
			case *SignatureAttribute:
				signature, valid := sourceBridgeUTF8(obj, t.SignatureIndex)
				if !valid {
					return nil, false
				}
				rc.Signature = signature
			case *RuntimeVisibleAnnotationsAttribute:
				if t != nil && !t.IsInvisible {
					rc.Annos = append(rc.Annos, t.Annotations...)
				}
			}
		}
		out = append(out, rc)
	}
	return out, p.reader.Remaining() == 0
}

func recordAttributeBytes(obj *ClassObject) []byte {
	if obj == nil {
		return nil
	}
	for _, a := range obj.Attributes {
		if u, ok := a.(*UnparsedAttribute); ok && u != nil && u.Name == "Record" {
			return u.Info
		}
	}
	return nil
}

func buildRecordLayout(c *ClassObjectDumper, comps []recordComponent) *RecordLayout {
	typeParams := ""
	if c.FuncCtx != nil {
		for _, attr := range c.obj.Attributes {
			if sig, ok := attr.(*SignatureAttribute); ok {
				if s, err := c.obj.getUtf8(sig.SignatureIndex); err == nil && s != "" {
					typeParams = types.ParseClassSignature(s, c.FuncCtx)
				}
				break
			}
		}
	}
	canonicalDesc := canonicalCtorDesc(comps)
	canonicalVarargs := false
	for _, m := range c.obj.Methods {
		name, err1 := c.obj.getUtf8(m.NameIndex)
		desc, err2 := c.obj.getUtf8(m.DescriptorIndex)
		if err1 == nil && err2 == nil && name == "<init>" && desc == canonicalDesc {
			canonicalVarargs = (m.AccessFlags & 0x0080) != 0
			break
		}
	}
	parts := make([]string, 0, len(comps))
	skipFields := map[string]bool{}
	skipMethods := map[string]bool{}
	for i, rc := range comps {
		skipFields[rc.Name] = true
		annos := ""
		for _, an := range rc.Annos {
			if c != nil {
				if s, err := c.DumpAnnotation(an); err == nil && s != "" {
					annos += s + " "
				}
			}
		}
		compType := renderComponentType(c, rc)
		if canonicalVarargs && i == len(comps)-1 && strings.HasPrefix(rc.Descriptor, "[") && strings.HasSuffix(compType, "[]") {
			compType = strings.TrimSuffix(compType, "[]") + "..."
		}
		parts = append(parts, strings.TrimSpace(annos+compType+" "+rc.Name))
	}
	skipMethods["<init>"+canonicalDesc] = true

	for _, m := range c.obj.Methods {
		name, err1 := c.obj.getUtf8(m.NameIndex)
		desc, err2 := c.obj.getUtf8(m.DescriptorIndex)
		if err1 != nil || err2 != nil {
			continue
		}
		if isDefaultRecordAccessor(c.obj, m, name, desc, comps) {
			skipMethods[name+desc] = true
		}
		if isSyntheticObjectMethods(c.obj, m, name, desc) {
			skipMethods[name+desc] = true
		}
		if name == "<init>" && desc == canonicalDesc && !isDefaultCanonicalCtor(c.obj, m, comps) {
			delete(skipMethods, "<init>"+canonicalDesc)
		}
	}

	return &RecordLayout{
		Keyword:           "record",
		Components:        typeParams + "(" + strings.Join(parts, ", ") + ")",
		DropExtendsRecord: true,
		SkipFieldNames:    skipFields,
		SkipMethodKeys:    skipMethods,
	}
}

func renderComponentType(c *ClassObjectDumper, rc recordComponent) string {
	ctx := &class_context.ClassContext{}
	if c != nil && c.FuncCtx != nil {
		ctx = c.FuncCtx
	}
	if rc.Signature != "" {
		if t := types.ParseSignature(rc.Signature); t != nil {
			return t.String(ctx)
		}
	}
	t, err := types.ParseDescriptor(rc.Descriptor)
	if err != nil || t == nil {
		return rc.Descriptor
	}
	return t.String(ctx)
}

func applyRecordSkips(c *ClassObjectDumper, layout *RecordLayout, comps []recordComponent) {
	if c == nil || layout == nil {
		return
	}
	if c.recordSkipFields == nil {
		c.recordSkipFields = map[string]bool{}
	}
	if c.recordSkipMethods == nil {
		c.recordSkipMethods = map[string]bool{}
	}
	for k, v := range layout.SkipFieldNames {
		c.recordSkipFields[k] = v
	}
	for k, v := range layout.SkipMethodKeys {
		c.recordSkipMethods[k] = v
	}
	canonical := canonicalCtorDesc(comps)
	for _, m := range c.obj.Methods {
		name, err1 := c.obj.getUtf8(m.NameIndex)
		desc, err2 := c.obj.getUtf8(m.DescriptorIndex)
		if err1 != nil || err2 != nil {
			continue
		}
		key := fmt.Sprintf("name:%s,desc:%s", name, desc)
		dumped, ok := c.dumpedMethodsSet[key]
		if !ok || dumped == nil {
			continue
		}
		if name == "<init>" && desc == canonical && !isDefaultCanonicalCtor(c.obj, m, comps) {
			dumped.code = rewriteRecordCanonicalCtor(dumped, m, comps, c.recordTypeSourcePublic())
			dumped.bodyCode = dumped.code
			continue
		}
		if layout.SkipMethodKeys[name+desc] {
			dumped.code = ""
			dumped.bodyCode = ""
		}
	}
}

func canonicalCtorDesc(comps []recordComponent) string {
	var b strings.Builder
	b.WriteByte('(')
	for _, c := range comps {
		b.WriteString(c.Descriptor)
	}
	b.WriteString(")V")
	return b.String()
}

func isDefaultRecordAccessor(obj *ClassObject, m *MemberInfo, name, desc string, comps []recordComponent) bool {
	var wantDesc string
	found := false
	for _, c := range comps {
		if c.Name == name {
			wantDesc = "()" + c.Descriptor
			found = true
			break
		}
	}
	if !found || desc != wantDesc {
		return false
	}
	code := methodCodeBytes(m)
	if len(code) != 5 || code[0] != core.OP_ALOAD_0 || code[1] != core.OP_GETFIELD || code[4] < core.OP_IRETURN || code[4] > core.OP_ARETURN {
		return false
	}
	ops, err := core.DecodeOpcodesReadOnly(code)
	if err != nil {
		return false
	}
	for _, op := range ops {
		if member := constructorMotionMember(obj, op, core.OP_GETFIELD); member != nil {
			return member.Name == obj.GetClassName() && member.Member == name && desc == "()"+member.Description
		}
	}
	return false
}

func isSyntheticObjectMethods(obj *ClassObject, m *MemberInfo, name, desc string) bool {
	switch name {
	case "toString", "equals", "hashCode":
	default:
		return false
	}
	code := methodCodeBytes(m)
	if len(code) == 0 {
		return false
	}
	d := core.NewDecompiler(code, func(id int) values.JavaValue {
		return GetValueFromCP(obj.ConstantPool, id)
	})
	d.ConstantPoolInvokeDynamicInfo = func(index int) (uint16, string, string) {
		constant := obj.ConstantPool[index-1]
		switch ret := constant.(type) {
		case *ConstantInvokeDynamicInfo:
			n, ds := getNameAndType(obj.ConstantPool, ret.NameAndTypeIndex)
			return ret.BootstrapMethodAttrIndex, n, ds
		default:
			return 0, "", ""
		}
	}
	attachBootstrap(d, obj)
	if err := d.ParseOpcode(); err != nil {
		return false
	}
	for _, op := range d.Opcodes() {
		if op == nil || op.Instr == nil || op.Instr.OpCode != core.OP_INVOKEDYNAMIC {
			continue
		}
		if len(op.Data) < 2 {
			continue
		}
		index, csName, _ := d.ConstantPoolInvokeDynamicInfo(int(core.Convert2bytesToInt(op.Data)))
		if csName != name {
			continue
		}
		if int(index) >= 0 && int(index) < len(d.BootstrapMethods) && d.BootstrapMethods[index] != nil {
			if mem, ok := d.BootstrapMethods[index].Ref.(*values.JavaClassMember); ok && mem != nil {
				id, err := core.IdentityFromMember(mem)
				if err == nil && id.Equal(core.IdentityObjectMethods) {
					return true
				}
			}
		}
	}
	return false
}

func isDefaultCanonicalCtor(obj *ClassObject, m *MemberInfo, comps []recordComponent) bool {
	code := methodCodeBytes(m)
	if len(code) == 0 {
		return false
	}
	d := core.NewDecompiler(code, func(id int) values.JavaValue {
		return GetValueFromCP(obj.ConstantPool, id)
	})
	if err := d.ParseOpcode(); err != nil {
		return false
	}
	ops := d.Opcodes()
	putfields := 0
	other := 0
	for _, op := range ops {
		if op == nil || op.Instr == nil || op.Instr.OpCode == core.OP_START {
			continue
		}
		switch op.Instr.OpCode {
		case core.OP_ALOAD, core.OP_ALOAD_0, core.OP_ALOAD_1, core.OP_ALOAD_2, core.OP_ALOAD_3,
			core.OP_ILOAD, core.OP_ILOAD_0, core.OP_ILOAD_1, core.OP_ILOAD_2, core.OP_ILOAD_3,
			core.OP_LLOAD, core.OP_LLOAD_0, core.OP_LLOAD_1, core.OP_LLOAD_2, core.OP_LLOAD_3,
			core.OP_FLOAD, core.OP_FLOAD_0, core.OP_FLOAD_1, core.OP_FLOAD_2, core.OP_FLOAD_3,
			core.OP_DLOAD, core.OP_DLOAD_0, core.OP_DLOAD_1, core.OP_DLOAD_2, core.OP_DLOAD_3,
			core.OP_INVOKESPECIAL, core.OP_RETURN, core.OP_NOP:
			continue
		case core.OP_PUTFIELD:
			putfields++
		default:
			other++
		}
	}
	return other == 0 && putfields == len(comps)
}

var (
	reRecordSuperCall  = regexp.MustCompile(`(?m)^\s*super\s*\(\s*\)\s*;\s*\n?`)
	reRecordReturnStmt = regexp.MustCompile(`(?m)^\s*return\s*;\s*$`)
)

func methodHasParameterAnnotations(m *MemberInfo) bool {
	if m == nil {
		return false
	}
	for _, a := range m.Attributes {
		pa, ok := a.(*RuntimeVisibleParameterAnnotationsAttribute)
		if !ok || pa == nil {
			continue
		}
		for _, list := range pa.ParameterAnnotations {
			if len(list) > 0 {
				return true
			}
		}
	}
	return false
}

func bodyAssignsRecordComponent(body string, comps []recordComponent) bool {
	for _, c := range comps {
		re := regexp.MustCompile(`\bthis\s*\.\s*` + regexp.QuoteMeta(c.Name) + `\s*=(?:[^=]|$)`)
		if re.MatchString(body) {
			return true
		}
	}
	return false
}

func rewriteRecordCanonicalCtor(dumped *dumpedMethods, m *MemberInfo, comps []recordComponent, forcePublic bool) string {
	if dumped == nil {
		return ""
	}
	code := dumped.code
	var annoPrefix, declPrefix, paramsPart, afterParams, originalBody string
	if dumped.hasSourceHeaderRange && dumped.hasSourceBodyRange &&
		dumped.sourceHeaderStart >= 0 &&
		dumped.sourceHeaderStart <= dumped.sourceParamsStart &&
		dumped.sourceParamsStart+1 <= dumped.sourceParamsEnd-1 &&
		dumped.sourceParamsEnd <= dumped.sourceBlockStart &&
		dumped.sourceBlockStart < len(code) &&
		code[dumped.sourceParamsStart] == '(' &&
		code[dumped.sourceParamsEnd-1] == ')' &&
		code[dumped.sourceBlockStart] == '{' {
		annoPrefix = code[:dumped.sourceHeaderStart]
		declPrefix = code[dumped.sourceHeaderStart:dumped.sourceParamsStart]
		paramsPart = code[dumped.sourceParamsStart+1 : dumped.sourceParamsEnd-1]
		afterParams = code[dumped.sourceParamsEnd:dumped.sourceBlockStart]
		originalBody = code[dumped.sourceBlockStart:]
	} else {
		var ok bool
		annoPrefix, declPrefix, paramsPart, afterParams, originalBody, ok = splitCtorHeaderFallback(code)
		if !ok {
			return code
		}
	}

	params := splitParams(paramsPart)
	body := originalBody
	for i, p := range params {
		if i >= len(comps) {
			break
		}
		name := paramIdent(p)
		if name == "" || name == comps[i].Name {
			continue
		}
		body = wordReplace(body, name, comps[i].Name)
	}
	for _, c := range comps {
		re := regexp.MustCompile(`(?m)^\s*this\.` + regexp.QuoteMeta(c.Name) + `\s*=\s*` + regexp.QuoteMeta(c.Name) + `\s*;\s*\n?`)
		body = re.ReplaceAllString(body, "")
	}
	body = reRecordSuperCall.ReplaceAllString(body, "")

	// JLS 8.10.4.2 forbids compact constructors from carrying parameter
	// annotations, throws clauses, return statements, or explicit assignments
	// to this.<component>. Fall back to an explicit canonical constructor in
	// those cases, preserving constructor/parameter annotations and component
	// field assignments while removing only the implicit super() call.
	needsExplicit := methodHasParameterAnnotations(m) ||
		strings.TrimSpace(afterParams) != "" ||
		reRecordReturnStmt.MatchString(body) ||
		bodyAssignsRecordComponent(body, comps)

	if forcePublic {
		declPrefix = ensurePublicDeclPrefix(declPrefix)
	}

	if needsExplicit {
		explicit := reRecordSuperCall.ReplaceAllString(originalBody, "")
		rebuiltParams := make([]string, len(params))
		copy(rebuiltParams, params)
		for i, p := range params {
			if i >= len(comps) {
				break
			}
			name := paramIdent(p)
			if name == "" || name == comps[i].Name {
				continue
			}
			rebuiltParams[i] = replaceTrailingIdent(p, name, comps[i].Name)
			explicit = wordReplace(explicit, name, comps[i].Name)
		}
		throwsPart := strings.TrimSpace(afterParams)
		if throwsPart != "" {
			throwsPart = " " + throwsPart
		}
		return annoPrefix + strings.TrimSpace(declPrefix) + "(" + strings.Join(rebuiltParams, ", ") + ")" + throwsPart + " " + strings.TrimSpace(explicit)
	}
	return annoPrefix + strings.TrimSpace(declPrefix) + " " + strings.TrimSpace(body)
}

func rewriteCompactCtor(code string, comps []recordComponent, forcePublic bool) string {
	return rewriteRecordCanonicalCtor(&dumpedMethods{code: code}, nil, comps, forcePublic)
}

func splitCtorHeaderFallback(code string) (annoPrefix, declPrefix, paramsPart, afterParams, body string, ok bool) {
	// Skip leading annotations (which may contain parenthesized arguments or
	// array braces) before locating the constructor's parameter list and body.
	i := 0
	for i < len(code) {
		for i < len(code) && (code[i] == ' ' || code[i] == '\t' || code[i] == '\n' || code[i] == '\r') {
			i++
		}
		if i >= len(code) || code[i] != '@' {
			break
		}
		i++
		for i < len(code) && (code[i] != '(' && code[i] != ' ' && code[i] != '\t' && code[i] != '\n' && code[i] != '\r') {
			i++
		}
		if i < len(code) && code[i] == '(' {
			end := matchBalancedJava(code, i, '(', ')')
			if end < 0 {
				return "", "", "", "", "", false
			}
			i = end + 1
		}
	}
	headerStart := i
	openRel := strings.IndexByte(code[headerStart:], '(')
	if openRel < 0 {
		return "", "", "", "", "", false
	}
	open := headerStart + openRel
	closeIdx := matchBalancedJava(code, open, '(', ')')
	if closeIdx < 0 {
		return "", "", "", "", "", false
	}
	blkRel := strings.IndexByte(code[closeIdx+1:], '{')
	if blkRel < 0 {
		return "", "", "", "", "", false
	}
	blk := closeIdx + 1 + blkRel
	return code[:headerStart], code[headerStart:open], code[open+1 : closeIdx], code[closeIdx+1 : blk], code[blk:], true
}

func matchBalancedJava(s string, start int, openCh, closeCh byte) int {
	depth := 0
	inStr := byte(0)
	for i := start; i < len(s); i++ {
		c := s[i]
		if inStr != 0 {
			if c == '\\' {
				i++
				continue
			}
			if c == inStr {
				inStr = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			inStr = c
			continue
		}
		if c == openCh {
			depth++
		} else if c == closeCh {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func ensurePublicDeclPrefix(declPrefix string) string {
	trimmed := strings.TrimSpace(declPrefix)
	if trimmed == "" {
		return trimmed
	}
	fields := strings.Fields(trimmed)
	switch fields[0] {
	case "public":
		return trimmed
	case "protected", "private":
		fields[0] = "public"
		return strings.Join(fields, " ")
	default:
		return "public " + trimmed
	}
}

func replaceTrailingIdent(param, oldName, newName string) string {
	trimmed := strings.TrimRight(param, " \t\r\n")
	if strings.HasSuffix(trimmed, oldName) {
		return trimmed[:len(trimmed)-len(oldName)] + newName
	}
	return wordReplace(param, oldName, newName)
}

// recordTypeSourcePublic reports the visibility the record declaration will
// carry after flattening. A nested record's real visibility lives in
// InnerClasses; package-private nested types are promoted to public by the
// standalone-unit renderer unless the corresponding kill switch is set. The
// canonical constructor must have at least that access (JLS 8.10.4), even when
// javac encoded the original ctor as package-private.
func (c *ClassObjectDumper) recordTypeSourcePublic() bool {
	if c == nil || c.obj == nil {
		return false
	}
	if c.obj.AccessFlags&0x0001 != 0 {
		return true
	}
	if !strings.Contains(c.obj.GetClassName(), "$") {
		return false
	}
	flags, nested := c.selfInnerClassAccessFlags()
	if !nested {
		return false
	}
	if flags&0x0001 != 0 || flags&0x0004 != 0 {
		return true
	}
	return true
}

func splitParams(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var out []string
	paren, angle, brace := 0, 0, 0
	inStr := byte(0)
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr != 0 {
			if c == '\\' {
				i++
				continue
			}
			if c == inStr {
				inStr = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			inStr = c
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '<':
			angle++
		case '>':
			if angle > 0 {
				angle--
			}
		case '{':
			brace++
		case '}':
			if brace > 0 {
				brace--
			}
		case ',':
			if paren == 0 && angle == 0 && brace == 0 {
				if p := strings.TrimSpace(s[start:i]); p != "" {
					out = append(out, p)
				}
				start = i + 1
			}
		}
	}
	if p := strings.TrimSpace(s[start:]); p != "" {
		out = append(out, p)
	}
	return out
}

func paramIdent(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	fs := strings.Fields(p)
	if len(fs) == 0 {
		return ""
	}
	return fs[len(fs)-1]
}

func wordReplace(s, old, neu string) string {
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(old) + `\b`)
	return re.ReplaceAllString(s, neu)
}

func methodCodeBytes(m *MemberInfo) []byte {
	if m == nil {
		return nil
	}
	for _, a := range m.Attributes {
		if c, ok := a.(*CodeAttribute); ok && c != nil {
			return c.Code
		}
	}
	return nil
}

func attachBootstrap(d *core.Decompiler, obj *ClassObject) {
	var methods []*BootstrapMethod
	for _, a := range obj.Attributes {
		if b, ok := a.(*BootstrapMethodsAttribute); ok && b != nil {
			methods = b.BootstrapMethods
			break
		}
	}
	for _, method := range methods {
		val := GetValueFromCP(obj.ConstantPool, int(method.BootstrapMethodRef))
		arguments := make([]values.JavaValue, len(method.BootstrapArguments))
		for i, arg := range method.BootstrapArguments {
			arguments[i] = GetLiteralFromCP(obj.ConstantPool, int(arg))
		}
		d.BootstrapMethods = append(d.BootstrapMethods, &core.BootstrapMethod{Ref: val, Arguments: arguments})
	}
}
