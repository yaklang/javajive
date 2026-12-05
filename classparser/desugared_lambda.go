package javaclassparser

import (
	"encoding/binary"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	coreutils "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

// All descriptors in a forwarder are JVM descriptors or JVMS signatures.
// Capture order comes from constructor parameter slots, independently of field
// declaration order. The source type and the stack word after adaptation can
// differ, for example when an Object formal is cast to Long and unboxed.
type desugaredForwarder struct {
	owner, iface, sam, descriptor, constructor, singleton string
	captures, parameters                                  []string
	result                                                string
	target                                                *values.JavaClassMember
	opcode                                                int
	inputs                                                []desugaredInput
	output                                                desugaredInput
	interfaceType, methodSignature                        string
	serializable                                          bool
	markers                                               []string
	exceptions                                            []string
	bridges                                               []*inheritedBridgePacket
}

type desugaredInput struct {
	source, word string
	adapt        []string // successive JVM conversion result descriptors
}

func desugaredOps(method *MemberInfo, work *workbudget.Budget) []*core.OpCode {
	code := methodCodeAttribute(method)
	if code == nil || len(code.Code) > 4096 || len(code.ExceptionTable) != 0 || !nativeProofWork(work, int64(len(code.Code))+1) {
		return nil
	}
	decoder := core.NewDecompiler(code.Code, nil)
	decoder.Work = work
	if decoder.ParseOpcode() != nil {
		return nil
	}
	return constructorMotionOps(decoder)
}

func desugaredLoad(op *core.OpCode, slot int, desc string) bool {
	return constructorMotionLoad(op, desc) && core.GetRetrieveIdx(op) == slot
}

func desugaredClassOperand(obj *ClassObject, op *core.OpCode) string {
	if len(op.Data) < 2 {
		return ""
	}
	name, _ := sourceBridgeClassName(obj, binary.BigEndian.Uint16(op.Data))
	return name
}

func desugaredSlots(desc string) int {
	if desc == "J" || desc == "D" {
		return 2
	}
	return 1
}

func desugaredClassType(owner string) string {
	if strings.HasPrefix(owner, "[") {
		return owner
	}
	return "L" + owner + ";"
}

func (c *ClassObjectDumper) desugaredForwarder() *desugaredForwarder {
	obj := c.obj
	if obj.AccessFlags&0x1010 != 0x1010 || obj.AccessFlags&(0x200|0x400|0x2000|0x4000) != 0 || obj.GetSupperClassName() != "java/lang/Object" || len(obj.Interfaces) == 0 || recordAttributeBytes(obj) != nil {
		return nil
	}
	f := &desugaredForwarder{owner: obj.GetClassName()}
	fields := map[string]string{}
	for _, field := range obj.Fields {
		name, nk := sourceBridgeUTF8(obj, field.NameIndex)
		desc, dk := sourceBridgeUTF8(obj, field.DescriptorIndex)
		if !nk || !dk || field.AccessFlags&0x10 == 0 || field.AccessFlags&0x40 != 0 {
			return nil
		}
		if field.AccessFlags&8 != 0 {
			if f.singleton != "" || desc != desugaredClassType(f.owner) {
				return nil
			}
			f.singleton = name
		} else {
			if _, duplicate := fields[name]; duplicate {
				return nil
			}
			fields[name] = desc
		}
	}
	var ctor, clinit, sam *MemberInfo
	for _, m := range obj.Methods {
		name, _ := sourceBridgeUTF8(obj, m.NameIndex)
		desc, _ := sourceBridgeUTF8(obj, m.DescriptorIndex)
		switch name {
		case "<init>":
			if ctor != nil || m.AccessFlags&8 != 0 {
				return nil
			}
			ctor = m
			f.constructor = desc
		case "<clinit>":
			if clinit != nil || desc != "()V" {
				return nil
			}
			clinit = m
		default:
			if m.AccessFlags&(2|8|0x20|0x100|0x400) != 0 {
				return nil
			}
			if m.AccessFlags&0x40 != 0 {
				if m.AccessFlags&0x1000 == 0 {
					return nil
				}
				continue
			}
			if sam != nil || m.AccessFlags&1 == 0 {
				return nil
			}
			sam = m
			f.sam = name
			f.descriptor = desc
		}
	}
	if ctor == nil || sam == nil || (clinit == nil) != (f.singleton == "") || f.singleton != "" && len(fields) > 0 {
		return nil
	}
	for _, m := range obj.Methods {
		if m.AccessFlags&0x40 == 0 {
			continue
		}
		b := inheritedBridgeForwardPacket(obj, m, core.OP_INVOKEVIRTUAL, c.Work)
		if b == nil || b.name != f.sam || b.targetOwner != f.owner || b.targetDescriptor != f.descriptor {
			return nil
		}
		f.bridges = append(f.bridges, b)
	}
	params, ret, err := callbinding.Descriptor(f.constructor)
	if err != nil || ret != "V" || len(params) != len(fields) {
		return nil
	}
	f.captures = params
	ops := desugaredOps(ctor, c.Work)
	if len(ops) != 3*len(params)+3 || ops[len(ops)-1].Instr.OpCode != core.OP_RETURN {
		return nil
	}
	slots := constructorParameterSlots(params)
	names := make([]string, len(params))
	super := false
	for i := 0; i < len(ops)-1; {
		if !desugaredLoad(ops[i], 0, "Ljava/lang/Object;") {
			return nil
		}
		if m := constructorMotionMember(obj, ops[i+1], core.OP_INVOKESPECIAL); m != nil {
			if super || m.Name != "java/lang/Object" || m.Member != "<init>" || m.Description != "()V" {
				return nil
			}
			super = true
			i += 2
			continue
		}
		if i+2 >= len(ops) {
			return nil
		}
		j, ok := slots[core.GetRetrieveIdx(ops[i+1])]
		m := constructorMotionMember(obj, ops[i+2], core.OP_PUTFIELD)
		if !ok || !constructorMotionLoad(ops[i+1], params[j]) || names[j] != "" || m == nil || m.Name != f.owner || m.Description != params[j] || fields[m.Member] != params[j] {
			return nil
		}
		names[j] = m.Member
		delete(fields, m.Member)
		i += 3
	}
	if !super || len(fields) != 0 {
		return nil
	}
	if clinit != nil {
		s := desugaredOps(clinit, c.Work)
		if len(s) != 5 || s[0].Instr.OpCode != core.OP_NEW || desugaredClassOperand(obj, s[0]) != f.owner || s[1].Instr.OpCode != core.OP_DUP || s[4].Instr.OpCode != core.OP_RETURN {
			return nil
		}
		init := constructorMotionMember(obj, s[2], core.OP_INVOKESPECIAL)
		field := constructorMotionMember(obj, s[3], core.OP_PUTSTATIC)
		if init == nil || init.Name != f.owner || init.Member != "<init>" || init.Description != "()V" || field == nil || field.Name != f.owner || field.Member != f.singleton || field.Description != desugaredClassType(f.owner) {
			return nil
		}
	}
	f.parameters, f.result, err = callbinding.Descriptor(f.descriptor)
	if err != nil || !f.forwardingBody(obj, desugaredOps(sam, c.Work), names, c.buildInvocationMetadata()) {
		return nil
	}
	return f
}

var desugaredWrappers = map[string]string{"Z": "Boolean", "B": "Byte", "C": "Character", "S": "Short", "I": "Integer", "J": "Long", "F": "Float", "D": "Double"}
var desugaredUnbox = map[string]string{"Z": "booleanValue", "B": "byteValue", "C": "charValue", "S": "shortValue", "I": "intValue", "J": "longValue", "F": "floatValue", "D": "doubleValue"}

func desugaredBox(desc string) string {
	if w := desugaredWrappers[desc]; w != "" {
		return "Ljava/lang/" + w + ";"
	}
	return desc
}

func (a *desugaredInput) conversion(obj *ClassObject, op *core.OpCode, output bool) bool {
	word := ""
	switch op.Instr.OpCode {
	case core.OP_CHECKCAST:
		name := desugaredClassOperand(obj, op)
		if name == "" || !strings.Contains("L[", a.word[:1]) {
			return false
		}
		word = desugaredClassType(name)
		if !output {
			a.source = word
		}
	case core.OP_INVOKEVIRTUAL, core.OP_INVOKESTATIC:
		m := constructorMotionMember(obj, op, op.Instr.OpCode)
		if m == nil {
			return false
		}
		for primitive, wrapper := range desugaredWrappers {
			if m.Name != "java/lang/"+wrapper {
				continue
			}
			box := desugaredBox(primitive)
			if !output && op.Instr.OpCode == core.OP_INVOKEVIRTUAL && a.word == box && m.Member == desugaredUnbox[primitive] && m.Description == "()"+primitive {
				word = primitive
			}
			if output && op.Instr.OpCode == core.OP_INVOKESTATIC && a.word == primitive && m.Member == "valueOf" && m.Description == "("+primitive+")"+box {
				word = box
			}
		}
	case core.OP_I2L, core.OP_I2F, core.OP_I2D:
		if !strings.Contains("BCSI", a.word) {
			return false
		}
		word = []string{"J", "F", "D"}[op.Instr.OpCode-core.OP_I2L]
	case core.OP_L2F, core.OP_L2D:
		if a.word != "J" {
			return false
		}
		word = []string{"F", "D"}[op.Instr.OpCode-core.OP_L2F]
	case core.OP_F2D:
		if a.word != "F" {
			return false
		}
		word = "D"
	}
	if word == "" {
		return false
	}
	a.word = word
	a.adapt = append(a.adapt, word)
	return true
}

func (f *desugaredForwarder) forwardingBody(obj *ClassObject, ops []*core.OpCode, names []string, meta callbinding.Provider) bool {
	if len(ops) < 2 || ops[len(ops)-1].Instr.OpCode != int(bridgeReturnOpcode(f.descriptor)) {
		return false
	}
	end := len(ops) - 1
	pos := 0
	allocation := ""
	if ops[0].Instr.OpCode == core.OP_NEW {
		allocation = desugaredClassOperand(obj, ops[0])
		if allocation == "" || ops[1].Instr.OpCode != core.OP_DUP {
			return false
		}
		pos = 2
	}
	slot := 1
	inputs := append(slices.Clone(f.captures), f.parameters...)
	for j, desc := range inputs {
		if pos >= end {
			return false
		}
		if j < len(names) {
			if pos+1 >= end || !desugaredLoad(ops[pos], 0, "Ljava/lang/Object;") {
				return false
			}
			m := constructorMotionMember(obj, ops[pos+1], core.OP_GETFIELD)
			if m == nil || m.Name != f.owner || m.Member != names[j] || m.Description != desc {
				return false
			}
			pos += 2
		} else {
			if !desugaredLoad(ops[pos], slot, desc) {
				return false
			}
			slot += desugaredSlots(desc)
			pos++
		}
		a := desugaredInput{source: desc, word: desc}
		for pos < end {
			// The last operand's unboxing call can itself be the target.
			if j == len(inputs)-1 && ops[pos].Instr.OpCode == core.OP_INVOKEVIRTUAL && f.finishForward(obj, ops[pos:end], allocation, append(slices.Clone(f.inputs), a), meta) {
				return true
			}
			if !a.conversion(obj, ops[pos], false) {
				break
			}
			pos++
		}
		f.inputs = append(f.inputs, a)
	}
	return f.finishForward(obj, ops[pos:end], allocation, f.inputs, meta)
}

func (f *desugaredForwarder) finishForward(obj *ClassObject, ops []*core.OpCode, allocation string, inputs []desugaredInput, meta callbinding.Provider) bool {
	if len(ops) == 0 {
		return false
	}
	op := ops[0].Instr.OpCode
	if op < core.OP_INVOKEVIRTUAL || op > core.OP_INVOKEINTERFACE {
		return false
	}
	m := constructorMotionMember(obj, ops[0], op)
	if m == nil {
		return false
	}
	params, ret, err := callbinding.Descriptor(m.Description)
	if err != nil {
		return false
	}
	if m.Member == "<init>" {
		if op != core.OP_INVOKESPECIAL || allocation != m.Name || ret != "V" {
			return false
		}
		ret = desugaredClassType(allocation)
	} else {
		if allocation != "" || strings.HasPrefix(m.Member, "<") {
			return false
		}
		if op != core.OP_INVOKESTATIC {
			params = append([]string{desugaredClassType(m.Name)}, params...)
		}
	}
	if len(inputs) != len(params) {
		return false
	}
	words := 0
	for i, p := range params {
		words += desugaredSlots(p)
		if !desugaredAssignable(inputs[i].word, p, meta) {
			return false
		}
	}
	if op == core.OP_INVOKEINTERFACE && int(ops[0].Data[2]) != words {
		return false
	}
	out := desugaredInput{source: ret, word: ret}
	for _, next := range ops[1:] {
		if out.word == "V" {
			return false
		}
		if next.Instr.OpCode == core.OP_POP || next.Instr.OpCode == core.OP_POP2 {
			if f.result != "V" || (next.Instr.OpCode == core.OP_POP2) != (desugaredSlots(out.word) == 2) {
				return false
			}
			out.word = "V"
			continue
		}
		if !out.conversion(obj, next, true) {
			return false
		}
	}
	if !desugaredAssignable(out.word, f.result, meta) {
		return false
	}
	f.target = m
	f.opcode = op
	f.inputs = inputs
	f.output = out
	return true
}

func desugaredAssignable(actual, formal string, meta callbinding.Provider) bool {
	return actual == formal || actual == "B" && formal == "S" || (actual == "B" || actual == "S" || actual == "C") && formal == "I" || callbinding.Assignable(actual, formal, meta)
}

// The signature parser validates the grammar. Keep slices of the original
// spelling for attributes so nested argument and array signatures survive.
func desugaredTypeEnd(s string) int {
	i := 0
	for i < len(s) && s[i] == '[' {
		i++
	}
	if i == len(s) {
		return 0
	}
	if s[i] != 'T' && s[i] != 'L' {
		if strings.ContainsRune("VZBCSIJFD", rune(s[i])) {
			return i + 1
		}
		return 0
	}
	depth := 0
	for ; i < len(s); i++ {
		switch s[i] {
		case '<':
			depth++
		case '>':
			depth--
		case ';':
			if depth == 0 {
				return i + 1
			}
		}
	}
	return 0
}

func desugaredMethodTypes(sig string) ([]string, string, bool) {
	if _, _, ok := types.SignatureTypeVariableReferences(sig); !ok {
		return nil, "", false
	}
	open := strings.IndexByte(sig, '(')
	if open < 0 {
		return nil, "", false
	}
	sig = sig[open+1:]
	var params []string
	for len(sig) > 0 && sig[0] != ')' {
		end := desugaredTypeEnd(sig)
		if end == 0 {
			return nil, "", false
		}
		params = append(params, sig[:end])
		sig = sig[end:]
	}
	if len(sig) < 2 {
		return nil, "", false
	}
	end := desugaredTypeEnd(sig[1:])
	return params, sig[1 : 1+end], end > 0
}

func desugaredErasure(sig string) string {
	var b strings.Builder
	depth := 0
	for _, r := range sig {
		switch r {
		case '<':
			depth++
		case '>':
			depth--
		default:
			if depth == 0 {
				if r == '.' {
					r = '$'
				}
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// Walk corresponding signature type arguments. Raw target descriptors can
// witness an outer type, but cannot supply missing nested arguments.
func desugaredUnify(pattern, actual string, bindings map[string]string) bool {
	if strings.HasPrefix(pattern, "T") {
		name := pattern[1 : len(pattern)-1]
		actual = desugaredBox(actual)
		if !callbinding.Reference(actual) || len(types.TypeVarRefsInFieldSig(actual)) != 0 {
			return false
		}
		old, ok := bindings[name]
		if !ok || old != "" && old != actual {
			return false
		}
		bindings[name] = actual
		return true
	}
	if strings.HasPrefix(pattern, "[") && strings.HasPrefix(actual, "[") {
		return desugaredUnify(pattern[1:], actual[1:], bindings)
	}
	i, j := strings.IndexByte(pattern, '<'), strings.IndexByte(actual, '<')
	if i < 0 {
		return true
	}
	if j < 0 || pattern[:i] != actual[:j] {
		return false
	}
	p, a := pattern[i+1:], actual[j+1:]
	for len(p) > 0 && len(a) > 0 && p[0] != '>' && a[0] != '>' {
		if p[0] == '+' || p[0] == '-' || p[0] == '*' {
			if p[0] != a[0] {
				return false
			}
			wildcard := p[0]
			p, a = p[1:], a[1:]
			if wildcard == '*' {
				continue
			}
		}
		x, y := desugaredTypeEnd(p), desugaredTypeEnd(a)
		if x == 0 || y == 0 || !desugaredUnify(p[:x], a[:y], bindings) {
			return false
		}
		p, a = p[x:], a[y:]
	}
	return p == ">;" && a == ">;"
}

func desugaredSubstitute(sig string, bindings map[string]string) string {
	var b strings.Builder
	for i := 0; i < len(sig); {
		switch sig[i] {
		case 'L', '.':
			end := strings.IndexAny(sig[i+1:], "<.;")
			if end < 0 {
				return ""
			}
			b.WriteString(sig[i : i+1+end])
			i += 1 + end
		case 'T':
			end := strings.IndexByte(sig[i:], ';')
			if end < 1 {
				return ""
			}
			actual := bindings[sig[i+1:i+end]]
			if actual == "" {
				return ""
			}
			b.WriteString(actual)
			i += end + 1
		default:
			b.WriteByte(sig[i])
			i++
		}
	}
	return b.String()
}

func desugaredDeclaration(meta callbinding.Provider, owner, name, desc string) (callbinding.Class, callbinding.Method, bool) {
	class, ok := meta(owner)
	if ok {
		for _, m := range class.Methods {
			if m.Name == name && m.Desc == desc {
				return class, m, true
			}
		}
	}
	return class, callbinding.Method{}, false
}

// An inherited SAM is instantiated through each declared interface edge.
// For example UnaryOperator<T> inherits Function<T,T>. Both occurrences
// of T constrain the same class formal at the implementing declaration.
func desugaredSAM(meta callbinding.Provider, owner, name, desc string) (callbinding.Class, callbinding.Method, bool) {
	remaining := 128
	var lookup func(string, int) (callbinding.Class, callbinding.Method, bool)
	lookup = func(n string, depth int) (callbinding.Class, callbinding.Method, bool) {
		remaining--
		if remaining < 0 || depth > 24 {
			return callbinding.Class{}, callbinding.Method{}, false
		}
		cls, m, found := desugaredDeclaration(meta, n, name, desc)
		if found || !cls.IsInterface {
			return cls, m, found
		}
		edges := map[string]string{}
		sig := cls.Signature
		if strings.HasPrefix(sig, "<") {
			end := desugaredFormalsEnd(sig)
			if end < 0 {
				return cls, m, false
			}
			sig = sig[end+1:]
		}
		for len(sig) > 0 {
			end := desugaredTypeEnd(sig)
			if end == 0 {
				return cls, m, false
			}
			edges[desugaredErasure(sig[:end])] = sig[:end]
			sig = sig[end:]
		}
		for _, parent := range cls.Parents {
			if parent == "java/lang/Object" {
				continue
			}
			base, method, ok := lookup(parent, depth+1)
			if !ok {
				continue
			}
			if _, _, valid := desugaredMethodTypes(method.Signature); valid {
				names := types.ClassFormalTypeParamNames(base.Signature)
				if len(names) > 0 {
					edge := edges[desugaredClassType(parent)]
					start := strings.IndexByte(edge, '<')
					if start < 0 {
						method.Signature = method.Desc
					} else {
						args := edge[start+1:]
						bindings := map[string]string{}
						for _, key := range names {
							end := desugaredTypeEnd(args)
							if end == 0 {
								return cls, m, false
							}
							bindings[key] = args[:end]
							args = args[end:]
						}
						if args != ">;" || strings.HasPrefix(method.Signature, "<") {
							return cls, m, false
						}
						method.Signature = desugaredSubstitute(method.Signature, bindings)
						if method.Signature == "" {
							return cls, m, false
						}
					}
				}
			}
			if found && m.Signature != method.Signature {
				return cls, m, false
			}
			m, found = method, true
		}
		return cls, m, found
	}
	return lookup(owner, 0)
}

func (f *desugaredForwarder) bind(c *ClassObjectDumper) bool {
	meta := c.buildInvocationMetadata()
	var iface callbinding.Class
	var sam callbinding.Method
	for _, owner := range c.obj.GetInterfacesName() {
		if owner == "java/io/Serializable" {
			f.serializable = true
			continue
		}
		cls, m, ok := desugaredSAM(meta, owner, f.sam, f.descriptor)
		if !ok && cls.IsInterface && cls.MembersComplete && len(cls.Methods) == 0 && (len(cls.Parents) == 0 || slices.Equal(cls.Parents, []string{"java/lang/Object"})) {
			f.markers = append(f.markers, owner)
			continue
		}
		if !ok || !cls.IsInterface || m.Static || m.AccessFlagsKnown && m.AccessFlags&0x400 == 0 {
			// A specialized declaration can implement an erased SAM through a
			// compiler bridge. Require its exact forwarding member identity.
			found := false
			for _, bridge := range f.bridges {
				cls, m, found = desugaredSAM(meta, owner, bridge.name, bridge.descriptor)
				if found && cls.IsInterface {
					break
				}
				found = false
			}
			if !found {
				return false
			}
		}
		if f.iface != "" {
			return false
		}
		f.iface, iface, sam = owner, cls, m
	}
	if f.iface == "" {
		return false
	}
	for _, m := range iface.Methods {
		if m.AccessFlagsKnown && m.AccessFlags&0x400 != 0 && !m.Bridge && (m.Name != sam.Name || m.Desc != sam.Desc) && !(m.Name == "equals" && m.Desc == "(Ljava/lang/Object;)Z") && !(m.Name == "hashCode" && m.Desc == "()I") && !(m.Name == "toString" && m.Desc == "()Ljava/lang/String;") {
			return false
		}
	}
	f.interfaceType = desugaredClassType(f.iface)
	f.exceptions = sam.Exceptions
	f.methodSignature = f.descriptor
	formals := types.ClassFormalTypeParamNames(iface.Signature)
	if len(formals) == 0 {
		if sam.Signature != "" {
			params, result, valid := desugaredMethodTypes(sam.Signature)
			if !valid || strings.HasPrefix(sam.Signature, "<") || len(types.TypeVarRefsInMethodSig(sam.Signature)) != 0 {
				return false
			}
			f.methodSignature = "(" + strings.Join(params, "") + ")" + result
		}
		return true
	}
	patterns, result, ok := desugaredMethodTypes(sam.Signature)
	if !ok || len(patterns) != len(f.parameters) || strings.HasPrefix(sam.Signature, "<") {
		return false
	}
	var targetParams []string
	var targetReturn string
	if _, m, known := desugaredDeclaration(meta, f.target.Name, f.target.Member, f.target.Description); known {
		targetParams, targetReturn, _ = desugaredMethodTypes(m.Signature)
		if f.opcode != core.OP_INVOKESTATIC && f.target.Member != "<init>" {
			targetParams = append([]string{desugaredClassType(f.target.Name)}, targetParams...)
		}
	}
	bindings := map[string]string{}
	for _, name := range formals {
		bindings[name] = ""
	}
	// An existing class Signature fixes the target type, even when the body
	// deliberately checks a narrower input than its declared SAM.
	explicit, valid := nativeLexicalOriginalSignature(c.obj, c.obj.Attributes, c.Work)
	if !valid {
		return false
	}
	if explicit != "" {
		if !strings.HasPrefix(explicit, "Ljava/lang/Object;") {
			return false
		}
		supers := strings.TrimPrefix(explicit, "Ljava/lang/Object;")
		for len(supers) > 0 {
			end := desugaredTypeEnd(supers)
			if end == 0 {
				return false
			}
			typ := supers[:end]
			supers = supers[end:]
			if desugaredErasure(typ) != desugaredClassType(f.iface) {
				continue
			}
			if typ == desugaredClassType(f.iface) {
				f.methodSignature = sam.Desc
				return true
			}
			vars := make([]string, len(formals))
			for i, n := range formals {
				vars[i] = "T" + n + ";"
			}
			if !desugaredUnify("L"+f.iface+"<"+strings.Join(vars, "")+">;", typ, bindings) {
				return false
			}
			break
		}
	} else {
		for idx, p := range patterns {
			i := idx + len(f.captures)
			actual := f.inputs[i].source
			if i < len(targetParams) && desugaredErasure(targetParams[i]) == actual && len(types.TypeVarRefsInFieldSig(targetParams[i])) == 0 {
				actual = targetParams[i]
			}
			if !desugaredUnify(p, actual, bindings) {
				return false
			}
		}
		actual := f.output.word
		if desugaredErasure(targetReturn) == actual && len(types.TypeVarRefsInFieldSig(targetReturn)) == 0 {
			actual = targetReturn
		}
		if !desugaredUnify(result, actual, bindings) {
			return false
		}
	}
	var args []string
	for _, name := range formals {
		if bindings[name] == "" {
			return false
		}
		args = append(args, bindings[name])
	}
	for name, bounds := range types.DeclaredFormalTypeParamBounds(iface.Signature) {
		for _, bound := range bounds {
			n, known := types.ClassFQNOf(bound)
			if !known || !desugaredAssignable(desugaredErasure(bindings[name]), desugaredClassType(strings.ReplaceAll(n, ".", "/")), meta) {
				return false
			}
		}
	}
	f.interfaceType = "L" + f.iface + "<" + strings.Join(args, "") + ">;"
	for i, p := range patterns {
		patterns[i] = desugaredSubstitute(p, bindings)
		if patterns[i] == "" {
			return false
		}
	}
	f.methodSignature = "(" + strings.Join(patterns, "") + ")" + desugaredSubstitute(result, bindings)
	return true
}

// Copy only declaration tables that receive synthesized attributes. The pool
// manager must point at the view, even when append has spare capacity.
func (c *ClassObjectDumper) desugaredDeclarationView() *ClassObject {
	obj := c.obj
	if obj.AccessFlags&0x1000 == 0 {
		return nil
	}
	classSig := ""
	methods := map[*MemberInfo]string{}
	if sig, known := nativeLexicalOriginalSignature(obj, obj.Attributes, c.Work); known && sig == "" {
		if f := c.desugaredForwarder(); f != nil && f.bind(c) && (f.interfaceType != desugaredClassType(f.iface) || f.methodSignature != f.descriptor) {
			var b strings.Builder
			b.WriteString("Ljava/lang/Object;")
			for _, n := range obj.GetInterfacesName() {
				if n == f.iface {
					b.WriteString(f.interfaceType)
				} else {
					b.WriteString(desugaredClassType(n))
				}
			}
			if f.interfaceType != desugaredClassType(f.iface) {
				classSig = b.String()
			}
			for _, m := range obj.Methods {
				n, _ := sourceBridgeUTF8(obj, m.NameIndex)
				if n == f.sam && m.AccessFlags&0x40 == 0 {
					methods[m] = f.methodSignature
				}
			}
		}
	}
	if classSig == "" && len(methods) == 0 {
		methods = c.desugaredCompanionMethods()
	}
	if classSig == "" && len(methods) == 0 || len(obj.ConstantPool)+len(methods)+2 >= 65535 {
		return nil
	}
	view := *obj
	view.ConstantPool = slices.Clone(obj.ConstantPool)
	view.ConstantPoolManager = NewConstantPoolWithConstant(&view.ConstantPool)
	signature := func(attrs []AttributeInfo, sig string) []AttributeInfo {
		result := make([]AttributeInfo, 0, len(attrs)+1)
		for _, a := range attrs {
			if _, ok := a.(*SignatureAttribute); !ok {
				result = append(result, a)
			}
		}
		return append(result, &SignatureAttribute{Type: "Signature", AttrLen: 2, SignatureIndex: uint16(view.ConstantPoolManager.AddUtf8Info(sig))})
	}
	if classSig != "" {
		view.Attributes = signature(obj.Attributes, classSig)
	}
	view.Methods = slices.Clone(obj.Methods)
	for i, m := range obj.Methods {
		if sig := methods[m]; sig != "" {
			copy := *m
			copy.Attributes = signature(m.Attributes, sig)
			view.Methods[i] = &copy
		}
	}
	return &view
}

func (c *ClassObjectDumper) desugaredCompanionMethods() map[*MemberInfo]string {
	result := map[*MemberInfo]string{}
	meta := c.buildInvocationMetadata()
	suffix := strings.HasSuffix(c.obj.GetClassName(), "$-CC")
	for _, m := range c.obj.Methods {
		name, _ := sourceBridgeUTF8(c.obj, m.NameIndex)
		desc, _ := sourceBridgeUTF8(c.obj, m.DescriptorIndex)
		if !strings.HasPrefix(name, "$default$") || m.AccessFlags&8 == 0 {
			if suffix || name == "<init>" {
				continue
			}
			return nil
		}
		if sig, known := nativeLexicalOriginalSignature(c.obj, m.Attributes, c.Work); known && sig != "" && len(types.TypeVarRefsInMethodSig(sig)) == 0 {
			erased, _, valid := types.EraseClassBoundMethodSignatureWithThrows("", sig)
			if valid && erased == desc {
				continue
			}
		}
		args, ret, err := callbinding.Descriptor(desc)
		if err != nil || len(args) == 0 || args[0][0] != 'L' {
			return nil
		}
		owner := args[0][1 : len(args[0])-1]
		cls, decl, ok := desugaredDeclaration(meta, owner, strings.TrimPrefix(name, "$default$"), "("+strings.Join(args[1:], "")+")"+ret)
		if !ok || !cls.IsInterface || decl.Static {
			return nil
		}
		method := decl.Signature
		if method == "" {
			method = decl.Desc
		}
		classFormals := types.ClassFormalTypeParamNames(cls.Signature)
		var formal, receiver strings.Builder
		receiver.WriteString("L" + owner)
		if len(classFormals) > 0 {
			end := desugaredFormalsEnd(cls.Signature)
			if end < 0 {
				return nil
			}
			scope := map[string]string{}
			taken := map[string]bool{}
			for _, n := range classFormals {
				taken[n] = true
			}
			methodFormals := types.MethodFormalTypeParamNames(method)
			for _, n := range methodFormals {
				taken[n] = true
			}
			receiver.WriteByte('<')
			for _, n := range classFormals {
				alias := n
				if slices.Contains(methodFormals, n) {
					alias = n + "$receiver"
					for taken[alias] {
						alias += "$"
					}
					taken[alias] = true
				}
				scope[n] = "T" + alias + ";"
				receiver.WriteString(scope[n])
			}
			receiver.WriteByte('>')
			bounds := cls.Signature[1:end]
			for _, n := range classFormals {
				var found bool
				bounds, found = strings.CutPrefix(bounds, n+":")
				if !found {
					return nil
				}
				v := scope[n]
				formal.WriteString(v[1 : len(v)-1])
				formal.WriteByte(':')
				for {
					if len(bounds) > 0 && (bounds[0] == 'L' || bounds[0] == 'T' || bounds[0] == '[') {
						length := desugaredTypeEnd(bounds)
						if length == 0 {
							return nil
						}
						bound := desugaredSubstitute(bounds[:length], scope)
						if bound == "" {
							return nil
						}
						formal.WriteString(bound)
						bounds = bounds[length:]
					}
					if !strings.HasPrefix(bounds, ":") {
						break
					}
					formal.WriteByte(':')
					bounds = bounds[1:]
				}
			}
			if bounds != "" {
				return nil
			}
		}
		receiver.WriteByte(';')
		if strings.HasPrefix(method, "<") {
			end := desugaredFormalsEnd(method)
			if end < 0 {
				return nil
			}
			formal.WriteString(method[1:end])
			method = method[end+1:]
		}
		if formal.Len() == 0 || !strings.HasPrefix(method, "(") {
			continue
		}
		result[m] = "<" + formal.String() + ">(" + receiver.String() + method[1:]
	}
	return result
}

func desugaredFormalsEnd(sig string) int {
	depth := 0
	for i, r := range sig {
		if r == '<' {
			depth++
		}
		if r == '>' {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

type desugaredSite struct {
	f               *desugaredForwarder
	method          string
	pc, init        int
	inline, emitted bool
}

type desugaredCaller struct {
	sites         map[string]map[int]*desugaredSite
	omit          map[string]bool
	elidedImports map[string]bool
	failed        bool
}

func desugaredMember(obj *ClassObject, constant ConstantInfo) (owner, name, desc string) {
	m := nativeConstantMember(constant)
	if m == nil {
		return
	}
	owner, _ = sourceBridgeClassName(obj, m.ClassIndex)
	nt, ok := obj.ConstantPoolManager.IndexInfo(int(m.NameAndTypeIndex)).(*ConstantNameAndTypeInfo)
	if !ok {
		return
	}
	name, _ = sourceBridgeUTF8(obj, nt.NameIndex)
	desc, _ = sourceBridgeUTF8(obj, nt.DescriptorIndex)
	return
}

// A helper without an implementation handle may have ordinary callers in
// another class. Preserve it until a committed fold also owns its declaration.
func desugaredRetainedHelpers(obj *ClassObject) map[string]bool {
	var keep map[string]bool
	for _, m := range obj.Methods {
		if m.AccessFlags&0x1000 == 0 {
			continue
		}
		name, _ := sourceBridgeUTF8(obj, m.NameIndex)
		if strings.HasPrefix(name, "lambda$") {
			if keep == nil {
				keep = map[string]bool{}
			}
			desc, _ := sourceBridgeUTF8(obj, m.DescriptorIndex)
			keep[name+desc] = true
		}
	}
	if len(keep) > 0 {
		for _, cp := range obj.ConstantPool {
			if h, ok := cp.(*ConstantMethodHandleInfo); ok {
				owner, n, d := desugaredMember(obj, obj.ConstantPoolManager.IndexInfo(int(h.ReferenceIndex)))
				if owner == obj.GetClassName() {
					delete(keep, n+d)
				}
			}
		}
	}
	return keep
}

// Probe only allocation and self-typed static-field owners. Most archives
// never need a whole-archive lambda use index. Negative probes are immutable
// for the lifetime of this release view.
func (z *JarFS) desugaredArchiveOutcome(obj *ClassObject, root string) (ClassDecompileOutcome, bool) {
	ownerName := obj.GetClassName()
	if ready := z.desugaredSources.Load(); ready != nil {
		return desugaredCachedOutcome(*ready, ownerName)
	}
	if z.ZipFS == nil {
		return ClassDecompileOutcome{}, false
	}
	reader := z.desugaredReader(obj, root)
	candidate := func(owner string) bool {
		if owner == "" || jdkConstructorNameCandidate(owner) {
			return false
		}
		if v, ok := z.desugaredCandidates.Load(root + owner); ok {
			return v.(bool)
		}
		other := obj
		if owner != ownerName {
			var ok bool
			other, ok = reader.resolveBridgeClass(owner)
			if !ok {
				return false
			}
		}
		ok := other.AccessFlags&0x1010 == 0x1010 && len(other.Interfaces) > 0 && other.GetSupperClassName() == "java/lang/Object"
		z.desugaredCandidates.Store(root+owner, ok)
		return ok
	}
	needed := candidate(ownerName)
	for _, cp := range obj.ConstantPool {
		if needed {
			break
		}
		owner, n, d := desugaredMember(obj, cp)
		if owner == "" {
			continue
		}
		if n == "<init>" || d == desugaredClassType(owner) {
			needed = candidate(owner)
		}
	}
	if !needed {
		return ClassDecompileOutcome{}, false
	}
	z.desugaredOnce.Do(func() {
		result := z.buildDesugaredSources(reader.Work, root)
		z.desugaredSources.Store(&result)
	})
	if ready := z.desugaredSources.Load(); ready != nil {
		return desugaredCachedOutcome(*ready, ownerName)
	}
	return ClassDecompileOutcome{}, false
}

func desugaredArchiveRoot(entry, owner string) (string, bool) {
	for _, root := range []string{"", "WEB-INF/classes/", "BOOT-INF/classes/"} {
		if entry == root+owner+".class" {
			return root, true
		}
	}
	return "", false
}

func (z *JarFS) desugaredRootResolver(root string) func(string) ([]byte, bool) {
	return func(owner string) ([]byte, bool) {
		if !nativeSourceBinaryName(owner) {
			return nil, false
		}
		raw, err := z.readJarEntry(root + owner + ".class")
		return raw, err == nil
	}
}

func (z *JarFS) desugaredReader(obj *ClassObject, root string) *ClassObjectDumper {
	d := z.nativeMemberReader(obj)
	if root != "" {
		d.foldSiblingResolver = z.desugaredRootResolver(root)
	}
	return d
}

func desugaredCachedOutcome(sources map[string]ClassDecompileOutcome, name string) (ClassDecompileOutcome, bool) {
	out, ok := sources[name]
	if ok {
		out.Source = slices.Clone(out.Source)
		out.RulesApplied = slices.Clone(out.RulesApplied)
		out.Diagnostics = slices.Clone(out.Diagnostics)
		out.RecoveryEvidence = slices.Clone(out.RecoveryEvidence)
		for i := range out.RecoveryEvidence {
			r := &out.RecoveryEvidence[i]
			if r.Budget != nil {
				v := *r.Budget
				r.Budget = &v
			}
			if r.BlockedBy != nil {
				v := *r.BlockedBy
				r.BlockedBy = &v
			}
		}
	}
	return out, ok
}

type desugaredArchiveProof struct {
	forwarders  map[string]*desugaredForwarder
	blocked     map[string]bool
	users       map[string]map[string][]*desugaredSite // forwarder -> caller
	helperUsers map[string]map[string]bool
	work        *workbudget.Budget
}

func (z *JarFS) buildDesugaredSources(work *workbudget.Budget, root string) map[string]ClassDecompileOutcome {
	policy, err := z.boundJarReleaseSelection()
	if err != nil {
		return nil
	}
	entries, err := policy.catalog()
	if err != nil {
		return nil
	}
	p := desugaredArchiveProof{forwarders: map[string]*desugaredForwarder{}, blocked: map[string]bool{}, users: map[string]map[string][]*desugaredSite{}, helperUsers: map[string]map[string]bool{}, work: work}
	var classes []string
	var total int64
	for _, entry := range entries {
		if !strings.HasSuffix(entry, ".class") {
			continue
		}
		// Different release roots and repackaged classes can have different
		// callers for the same binary name. Such a tree needs separate closure.
		if !jarCanonicalEntry(entry) || strings.HasPrefix(entry, "META-INF/versions/") || !strings.HasPrefix(entry, root) {
			return nil
		}
		info, err := z.ZipFS.Stat(entry)
		if err != nil {
			return nil
		}
		total += info.Size()
		if total > 128<<20 || len(classes) >= 32768 || !nativeProofWork(work, 1) {
			return nil
		}
		classes = append(classes, entry)
		owner := strings.TrimSuffix(strings.TrimPrefix(entry, root), ".class")
		if known, ok := z.desugaredCandidates.Load(root + owner); ok && !known.(bool) {
			continue
		}
		raw, e := z.readJarEntry(entry)
		if e != nil {
			return nil
		}
		obj, e := ParseWithBudget(raw, work)
		if e != nil || obj.GetClassName() != owner {
			return nil
		}
		reader := z.desugaredReader(obj, root)
		f := reader.desugaredForwarder()
		if f != nil && f.bind(reader) {
			// Every additional bridge must belong to the recovered interface
			// method and dispatch to the same specialized SAM declaration.
			bridgeClosed := true
			for _, b := range f.bridges {
				_, _, known := desugaredSAM(reader.buildInvocationMetadata(), f.iface, b.name, b.descriptor)
				bridgeClosed = bridgeClosed && known
			}
			if !bridgeClosed {
				continue
			}
			p.forwarders[owner] = f
			p.users[owner] = map[string][]*desugaredSite{}
			if desugaredHelperName(f.target.Member) {
				p.helperUsers[desugaredHelperKey(f.target.Name, f.target.Member, f.target.Description)] = map[string]bool{}
			}
		}
	}
	if len(p.forwarders) == 0 {
		return nil
	}
	// The replacement itself references its target owner. A forwarder that
	// constructs another forwarder introduces a source dependency in the new
	// caller, even when the intermediate class is subsequently elided.
	for _, f := range p.forwarders {
		if p.forwarders[f.target.Name] != nil {
			p.blocked[f.target.Name] = true
		}
	}
	for _, entry := range classes {
		raw, e := z.readJarEntry(entry)
		if e != nil {
			return nil
		}
		obj, e := ParseWithBudget(raw, work)
		if e != nil || root+obj.GetClassName()+".class" != entry || ValidateSupportedClassMajor(obj.MajorVersion) != nil || !p.inspect(obj) {
			return nil
		}
	}
	return p.publish(z, root)
}

func desugaredHelperName(s string) bool {
	return s != "<init>" && s != "<clinit>" && strings.Contains(s, "lambda$")
}
func desugaredHelperKey(owner, name, desc string) string { return owner + "\x00" + name + desc }

func (p *desugaredArchiveProof) inspect(obj *ClassObject) bool {
	caller := obj.GetClassName()
	relevant := false
	for _, cp := range obj.ConstantPool {
		if !nativeProofWork(p.work, 1) {
			return false
		}
		switch v := cp.(type) {
		case *ConstantStringInfo:
			s, _ := sourceBridgeUTF8(obj, v.StringIndex)
			n := strings.ReplaceAll(s, ".", "/")
			if strings.HasPrefix(n, "[") {
				n = strings.TrimLeft(n, "[")
				n = strings.TrimSuffix(strings.TrimPrefix(n, "L"), ";")
			}
			if n != caller && p.forwarders[n] != nil {
				p.blocked[n] = true
			}
		case *ConstantMethodHandleInfo:
			owner, n, d := desugaredMember(obj, obj.ConstantPoolManager.IndexInfo(int(v.ReferenceIndex)))
			if p.forwarders[owner] != nil {
				p.blocked[owner] = true
			}
			if desugaredHelperName(n) {
				if users := p.helperUsers[desugaredHelperKey(owner, n, d)]; users != nil {
					users[""] = true
				}
			}
		}
		owner, n, d := desugaredMember(obj, cp)
		if owner != caller && p.forwarders[owner] != nil {
			f := p.forwarders[owner]
			relevant = true
			switch cp.(type) {
			case *ConstantMethodrefInfo:
				if n != "<init>" || d != f.constructor {
					p.blocked[owner] = true
				}
			case *ConstantFieldrefInfo:
				if n != f.singleton || d != desugaredClassType(owner) {
					p.blocked[owner] = true
				}
			default:
				p.blocked[owner] = true
			}
		}
		if desugaredHelperName(n) {
			if users := p.helperUsers[desugaredHelperKey(owner, n, d)]; users != nil {
				users[caller] = true
			}
		}
	}
	for _, a := range obj.Attributes {
		if inner, ok := a.(*InnerClassesAttribute); ok {
			for _, row := range inner.Classes {
				for _, index := range []uint16{row.InnerClassInfoIndex, row.OuterClassInfoIndex} {
					n, known := sourceBridgeClassName(obj, index)
					if known && n != caller && p.forwarders[n] != nil {
						p.blocked[n] = true
					}
				}
			}
		}
	}
	// Erase only approved symbolic roots in a dependency-analysis copy. The
	// existing class dependency walker still sees every other original root,
	// including handlers, stack maps, signatures, annotations and bootstraps.
	view := *obj
	if relevant {
		view.Methods = slices.Clone(obj.Methods)
		for i, m := range obj.Methods {
			code := methodCodeAttribute(m)
			if code == nil {
				continue
			}
			decoder := core.NewDecompiler(code.Code, nil)
			decoder.Work = p.work
			if decoder.ParseOpcode() != nil {
				return false
			}
			body := *code
			body.Code = slices.Clone(code.Code)
			method := *m
			method.Attributes = slices.Clone(m.Attributes)
			for j, attr := range method.Attributes {
				if attr == code {
					method.Attributes[j] = &body
				}
			}
			view.Methods[i] = &method
			mn, _ := sourceBridgeUTF8(obj, m.NameIndex)
			md, _ := sourceBridgeUTF8(obj, m.DescriptorIndex)
			key := mn + md
			pending := map[string][]int{}
			var inMethod []*desugaredSite
			observesIdentity := false
			for _, op := range constructorMotionOps(decoder) {
				if !nativeProofWork(p.work, 1) {
					return false
				}
				pc := int(op.CurrentOffset)
				opcode := op.Instr.OpCode
				switch opcode {
				case core.OP_IF_ACMPEQ, core.OP_IF_ACMPNE, core.OP_MONITORENTER:
					observesIdentity = true
				case core.OP_INVOKEVIRTUAL, core.OP_INVOKESTATIC:
					m := constructorMotionMember(obj, op, opcode)
					if m != nil && (m.Name == "java/lang/System" && m.Member == "identityHashCode" || m.Name == "java/lang/Object" && (m.Member == "getClass" || m.Member == "hashCode" || m.Member == "equals" || m.Member == "toString")) {
						observesIdentity = true
					}
				}
				if opcode == core.OP_NEW {
					n := desugaredClassOperand(obj, op)
					if n != caller && p.forwarders[n] != nil {
						pending[n] = append(pending[n], pc)
						clear(body.Code[pc : pc+3])
					}
					continue
				}
				if opcode != core.OP_GETSTATIC && opcode != core.OP_INVOKESPECIAL {
					continue
				}
				m := constructorMotionMember(obj, op, opcode)
				if m == nil {
					return false
				}
				f := p.forwarders[m.Name]
				if f == nil || f.owner == caller {
					continue
				}
				s := &desugaredSite{f: f, method: key, pc: pc, init: -1}
				switch {
				case opcode == core.OP_GETSTATIC && m.Member == f.singleton && m.Description == desugaredClassType(f.owner):
				case opcode == core.OP_INVOKESPECIAL && m.Member == "<init>" && m.Description == f.constructor:
					starts := pending[f.owner]
					if len(starts) == 0 {
						p.blocked[f.owner] = true
						continue
					}
					s.pc, s.init = starts[len(starts)-1], pc
					pending[f.owner] = starts[:len(starts)-1]
				default:
					p.blocked[f.owner] = true
					continue
				}
				clear(body.Code[pc : pc+3])
				inMethod = append(inMethod, s)
				p.users[f.owner][caller] = append(p.users[f.owner][caller], s)
			}
			if observesIdentity {
				for _, s := range inMethod {
					p.blocked[s.f.owner] = true
				}
			}
			for n, pcs := range pending {
				if len(pcs) > 0 {
					p.blocked[n] = true
				}
			}
		}
	}
	names, ok := nativeMemberSourceBindingNames(&view, p.work)
	if !ok {
		return false
	}
	for _, n := range names {
		if n != caller && p.forwarders[n] != nil {
			p.blocked[n] = true
		}
	}
	return true
}

// Caller source, omitted helpers, and all forwarders sharing these callers
// commit as one component. A later read of any member sees the same decision.
func (p *desugaredArchiveProof) publish(z *JarFS, root string) map[string]ClassDecompileOutcome {
	callers := map[string]*desugaredCaller{}
	for name, users := range p.users {
		if p.blocked[name] {
			continue
		}
		for caller, sites := range users {
			c := callers[caller]
			if c == nil {
				c = &desugaredCaller{sites: map[string]map[int]*desugaredSite{}, omit: map[string]bool{}, elidedImports: map[string]bool{}}
				callers[caller] = c
			}
			for _, s := range sites {
				c.elidedImports[strings.ReplaceAll(s.f.owner, "/", ".")] = true
				if c.sites[s.method] == nil {
					c.sites[s.method] = map[int]*desugaredSite{}
				}
				c.sites[s.method][s.pc] = s
			}
		}
	}
	out := map[string]ClassDecompileOutcome{}
	var ordered []string
	for caller := range callers {
		ordered = append(ordered, caller)
	}
	slices.Sort(ordered)
	var trialBytes int64
	for _, caller := range ordered {
		c := callers[caller]
		raw, err := z.readJarEntry(root + caller + ".class")
		if err != nil {
			return nil
		}
		obj, err := ParseWithBudget(raw, p.work)
		if err != nil {
			return nil
		}
		if isSyntheticEnumConstantSubclass(obj) {
			c.failed = true
			continue
		}
		if root == "" {
			if _, owned := z.nativeMemberSource(obj); owned {
				c.failed = true
				continue
			}
			if _, owned := z.nativeAnonymousSource(obj); owned {
				c.failed = true
				continue
			}
		}
		reader := z.desugaredReader(obj, root)
		if i := strings.LastIndexByte(caller, '/'); i >= 0 {
			reader.PackageName = strings.ReplaceAll(caller[:i], "/", ".")
		}
		meta := reader.buildInvocationMetadata()
		for _, sites := range c.sites {
			for _, s := range sites {
				f := s.f
				cls, m, ok := desugaredDeclaration(meta, f.target.Name, f.target.Member, f.target.Description)
				iface, resolved := meta(f.iface)
				canInvoke := ok && cls.Public && m.Static == (f.opcode == core.OP_INVOKESTATIC) && (m.Public || f.target.Name == caller)
				canDispatch := f.opcode != core.OP_INVOKESPECIAL || f.target.Member == "<init>" || f.target.Name == caller && m.AccessFlags&2 != 0
				if !canInvoke || !canDispatch || !resolved || !iface.Public || !f.permitsExceptions(m, meta) {
					c.failed = true
					continue
				}
				if desugaredHelperName(m.Name) && m.AccessFlags&0x1000 != 0 {
					users := p.helperUsers[desugaredHelperKey(caller, m.Name, m.Desc)]
					uniqueDispatch := m.Static || m.AccessFlags&(0x2|0x10) != 0 || cls.Final || f.opcode == core.OP_INVOKESPECIAL
					if f.target.Name != caller || !users[f.owner] || len(users) != 1 || len(p.users[f.owner]) != 1 || m.AccessFlags&(0x20|0x100) != 0 || !uniqueDispatch {
						continue
					}
					s.inline = true
					c.omit[m.Name+m.Desc] = true
				}
			}
		}
		if c.failed {
			continue
		}
		var work *workbudget.Budget
		result, err := z.dumpParsedArchiveClass(root+caller+".class", raw, obj, &work, c)
		if err != nil || result.Status != ClassDecompileComplete {
			c.failed = true
		}
		for _, sites := range c.sites {
			for _, s := range sites {
				if !s.emitted {
					c.failed = true
				}
			}
		}
		if int64(len(result.Source)) > (16<<20)-trialBytes {
			c.failed = true
		}
		if !c.failed {
			out[caller] = result
			trialBytes += int64(len(result.Source))
		}
	}
	// Propagate a failed trial to each dependent caller via shared forwarders.
	var queue []string
	for name, c := range callers {
		if c.failed {
			queue = append(queue, name)
		}
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		delete(out, name)
		for _, sites := range callers[name].sites {
			for _, s := range sites {
				if p.blocked[s.f.owner] {
					continue
				}
				p.blocked[s.f.owner] = true
				for peer := range p.users[s.f.owner] {
					if c := callers[peer]; c != nil && !c.failed {
						c.failed = true
						queue = append(queue, peer)
					}
				}
			}
		}
	}
	for name, users := range p.users {
		if !p.blocked[name] && len(users) > 0 {
			out[name] = ClassDecompileOutcome{Status: ClassDecompileComplete, Folded: true}
		}
	}
	var retained int64
	for _, result := range out {
		retained += int64(len(result.Source))
	}
	if !z.reserveOwnershipSource(retained) {
		return nil
	}
	return out
}

func (f *desugaredForwarder) permitsExceptions(m callbinding.Method, meta callbinding.Provider) bool {
	if !m.ExceptionsKnown {
		return false
	}
	for _, ex := range m.Exceptions {
		if originalExceptionUnchecked(ex, meta) {
			continue
		}
		covered := false
		for _, allowed := range f.exceptions {
			if originalExceptionCovered(ex, allowed, meta) {
				covered = true
				break
			}
		}
		if !covered {
			return false
		}
	}
	return true
}

// Rewrite expression operands by identity after variable recovery. A site
// only commits if the writer actually renders its replacement. Unsupported
// graph shapes leave the original archive component available.
func (c *ClassObjectDumper) foldDesugaredLambdaSites(method string, body []statements.Statement, params []values.JavaValue) {
	sites := c.desugaredCaller.sites[method]
	if len(sites) == 0 {
		return
	}
	param := map[*values.JavaRef]bool{}
	for _, v := range params {
		if r, ok := v.(*values.JavaRef); ok {
			param[r] = true
		}
	}
	left := 32768
	matched := map[*desugaredSite]bool{}
	var value func(*values.JavaValue, int)
	value = func(ptr *values.JavaValue, depth int) {
		if ptr == nil || *ptr == nil {
			return
		}
		left--
		if left < 0 || depth > 128 || !nativeProofWork(c.Work, 1) {
			c.desugaredCaller.failed = true
			return
		}
		v := values.UnpackSoltValue(*ptr)
		var s *desugaredSite
		var captures []values.JavaValue
		switch x := v.(type) {
		case *values.NewExpression:
			for i := range x.Initializer {
				value(&x.Initializer[i], depth+1)
			}
			call := x.ConstructorCall
			if call == nil {
				return
			}
			s = sites[x.OriginPC]
			if s == nil || !x.HasOriginPC || s.init < 0 || !call.HasOriginPC || s.init != call.OriginPC || s.f.owner != strings.ReplaceAll(call.ClassName, ".", "/") || s.f.constructor != call.Descriptor || call.Object != x || call.Kind != values.InvokeSpecial {
				s = nil
			}
			for i := range call.Arguments {
				value(&call.Arguments[i], depth+1)
			}
			captures = call.Arguments
		case *values.JavaClassMember:
			s = sites[x.OriginPC]
			if s == nil || s.init >= 0 || !x.OriginalStaticFieldRead(s.pc, s.f.owner, s.f.singleton, desugaredClassType(s.f.owner)) {
				s = nil
			}
		case *values.FunctionCallExpression:
			value(&x.Object, depth+1)
			for i := range x.Arguments {
				value(&x.Arguments[i], depth+1)
			}
		case *values.JavaExpression:
			for i := range x.Values {
				value(&x.Values[i], depth+1)
			}
		case *values.TernaryExpression:
			value(&x.Condition, depth+1)
			value(&x.TrueValue, depth+1)
			value(&x.FalseValue, depth+1)
		case *values.CastExpression:
			value(&x.Value, depth+1)
		case *values.JavaRef:
			value(&x.StackVar, depth+1)
		case *values.RefMember:
			value(&x.Object, depth+1)
		case *values.JavaArrayMember:
			value(&x.Object, depth+1)
			value(&x.Index, depth+1)
		}
		if s == nil || len(captures) != len(s.f.captures) {
			return
		}
		for _, arg := range captures {
			switch r := values.UnpackSoltValue(arg).(type) {
			case *values.JavaLiteral:
			case *values.JavaRef:
				if _, ok := r.OriginalReceiverSlot(); ok && param[r] {
					continue
				}
				if r.Id == nil || r.CustomValue != nil || r.StackVar != nil {
					return
				}
				if _, ok := nativeCaptureDeclaration(body, r, param[r], c.Work); !ok {
					return
				}
			default:
				return // Effectful capture evaluation belongs at construction time.
			}
		}
		if matched[s] {
			c.desugaredCaller.failed = true
			return
		}
		matched[s] = true
		*ptr = c.desugaredLambdaValue(s, captures, v)
	}
	var walk func([]statements.Statement, int)
	walk = func(list []statements.Statement, depth int) {
		if depth > 128 || left < 0 {
			return
		}
		for _, st := range list {
			left--
			switch x := st.(type) {
			case *statements.ReturnStatement:
				value(&x.JavaValue, 0)
			case *statements.ExpressionStatement:
				value(&x.Expression, 0)
			case *statements.AssignStatement:
				value(&x.JavaValue, 0)
				if cv, ok := x.JavaValue.(*values.CustomValue); ok && cv.Flag == "lambda" {
					if r, ok := values.UnpackSoltValue(x.LeftValue).(*values.JavaRef); ok {
						if old, ok := types.RawClassFQN(r.Type()); ok && sites[cv.OriginPC] != nil && strings.ReplaceAll(old, ".", "/") == sites[cv.OriginPC].f.owner {
							r.ResetVarType(cv.Type())
							r.WebDeclType = cv.Type()
						}
					}
				}
			case *statements.IfStatement:
				value(&x.Condition, 0)
			case *statements.ConditionStatement:
				value(&x.Condition, 0)
			case *statements.SwitchStatement:
				value(&x.Value, 0)
			case *statements.WhileStatement:
				value(&x.ConditionValue, 0)
			case *statements.DoWhileStatement:
				value(&x.ConditionValue, 0)
			}
			_, children, known := nativeSourceNameChildren(st)
			if known {
				for _, child := range children {
					walk(child, depth+1)
				}
			}
		}
	}
	walk(body, 0)
}

func (c *ClassObjectDumper) desugaredLambdaValue(s *desugaredSite, captures []values.JavaValue, original values.JavaValue) values.JavaValue {
	f := s.f
	fi := types.ParseSignature(f.interfaceType)
	// Every generated name is outside the ordinary dumper local namespace.
	// Reject collisions with retained parameter, field and local metadata.
	prefix := "$lambda"
	for {
		used := false
		for _, cp := range c.obj.ConstantPool {
			if u, ok := cp.(*ConstantUtf8Info); ok && strings.HasPrefix(u.Value, prefix) {
				used = true
				break
			}
		}
		if !used {
			break
		}
		prefix += "$"
		if len(prefix) > 64 {
			c.desugaredCaller.failed = true
			break
		}
	}
	return &values.CustomValue{Flag: "lambda", OriginPC: s.pc, HasOriginPC: true, Captures: captures, CapturesKnown: true, TypeFunc: func() types.JavaType { return fi }, WriteFunc: func(ctx *class_context.ClassContext, out *workbudget.Writer) error {
		source, ok := c.desugaredArrow(ctx, s, captures, prefix)
		if !ok {
			c.desugaredCaller.failed = true
			return out.WriteString(original.String(ctx))
		}
		s.emitted = true
		return out.WriteString(source)
	}}
}

func desugaredTypeSource(sig string, ctx *class_context.ClassContext) string {
	return types.ParseSignature(sig).String(ctx)
}

func (c *ClassObjectDumper) bindDesugaredBodyNames(body []statements.Statement, params []values.JavaValue) bool {
	if len(params) != len(c.desugaredBodyNames) {
		return false
	}
	protected := map[*coreutils.VariableId]bool{}
	for i, v := range params {
		ref, ok := v.(*values.JavaRef)
		if !ok || ref.Id == nil {
			return false
		}
		ref.Id.SetName(c.desugaredBodyNames[i])
		protected[ref.Id] = true
	}
	return c.prepareNativeSourceNamesInNamespace(body, params, nil, protected, c.desugaredBodyNamespace)
}

func desugaredConvert(expr string, a desugaredInput, ctx *class_context.ClassContext) string {
	word := a.source
	for _, d := range a.adapt {
		if d != word {
			if desugaredBox(d) == word && d != word {
				expr = "(" + expr + ")." + desugaredUnbox[d] + "()"
			} else if desugaredBox(word) == d && word != d {
				expr = desugaredTypeSource(d, ctx) + ".valueOf(" + expr + ")"
			} else {
				expr = "((" + desugaredTypeSource(d, ctx) + ") (" + expr + "))"
			}
		}
		word = d
	}
	return expr
}

func (c *ClassObjectDumper) desugaredArrow(ctx *class_context.ClassContext, s *desugaredSite, captures []values.JavaValue, prefix string) (string, bool) {
	f := s.f
	formals, _, ok := desugaredMethodTypes(f.methodSignature)
	if !ok {
		return "", false
	}
	var args, arrow []string
	for _, v := range captures {
		args = append(args, v.String(ctx))
	}
	for i, t := range formals {
		n := fmt.Sprintf("%s%d", prefix, i)
		arrow = append(arrow, desugaredTypeSource(t, ctx)+" "+n)
		args = append(args, n)
	}
	for i, a := range f.inputs {
		if i < len(f.captures) {
			a.source = f.captures[i]
		} else {
			a.source = desugaredErasure(formals[i-len(f.captures)])
		}
		args[i] = desugaredConvert(args[i], a, ctx)
	}
	params, ret, err := callbinding.Descriptor(f.target.Description)
	if err != nil {
		return "", false
	}
	var receiver string
	if f.opcode != core.OP_INVOKESTATIC && f.target.Member != "<init>" {
		receiver = args[0]
		args = args[1:]
	}
	owner := desugaredTypeSource(desugaredClassType(f.target.Name), ctx)
	var body string
	if s.inline {
		implicitBox := len(f.output.adapt) == 1 && desugaredBox(ret) == f.output.word
		if f.opcode != core.OP_INVOKESTATIC {
			if len(captures) == 0 || len(f.inputs[0].adapt) > 0 {
				return "", false
			}
			ref, ok := values.UnpackSoltValue(captures[0]).(*values.JavaRef)
			if !ok {
				return "", false
			}
			if _, ok := ref.OriginalReceiverSlot(); !ok {
				return "", false
			}
		}
		if f.output.word == "V" && ret != "V" || len(f.output.adapt) != 0 && !implicitBox {
			return "", false
		}
		// Assign the original target's parameters at lambda entry. This keeps
		// conversions, evaluation order and reassignment local to that body.
		var declarations strings.Builder
		names := make([]string, len(args))
		for i, expr := range args {
			names[i] = fmt.Sprintf("%sArg%d", prefix, i)
			declarations.WriteString(desugaredTypeSource(params[i], ctx) + " " + names[i] + " = " + expr + "; ")
		}
		d := NewClassObjectDumper(c.obj)
		d.options = c.options
		d.Work = c.Work
		d.PackageName = c.PackageName
		d.ClassName = c.ClassName
		d.foldSiblingResolver = c.foldSiblingResolver
		d.declarationResolver = c.declarationResolver
		d.archiveDeclarationResolver = c.archiveDeclarationResolver
		scope := *ctx
		scope.LocalNames = maps.Clone(ctx.LocalNames)
		d.FuncCtx = &scope
		d.desugaredBodyNames = names
		d.desugaredBodyNamespace = prefix + "Local"
		compiled, e := d.DumpMethod(f.target.Member, f.target.Description)
		if e != nil || compiled == nil || compiled.isStub || compiled.incompleteValue || compiled.malformedTry {
			return "", false
		}
		body = "{ " + declarations.String() + compiled.bodyCode + " }"
	} else {
		// Pin each operand's static type to the physical overload. A cast at
		// the lambda boundary also supplies a target in Object/raw contexts.
		for i, p := range params {
			args[i] = "((" + desugaredTypeSource(p, ctx) + ") (" + args[i] + "))"
		}
		target := owner + "." + class_context.SafeIdentifier(f.target.Member)
		if receiver != "" {
			target = "((" + owner + ") (" + receiver + "))." + class_context.SafeIdentifier(f.target.Member)
		}
		if f.target.Member == "<init>" {
			target = "new " + owner
		}
		body = target + "(" + strings.Join(args, ", ") + ")"
		if f.output.word != "V" {
			body = desugaredConvert(body, f.output, ctx)
		} else if len(f.output.adapt) > 0 {
			last := f.output.adapt[len(f.output.adapt)-1]
			body = "{ " + desugaredTypeSource(last, ctx) + " " + prefix + "Discard = " + desugaredConvert(body, f.output, ctx) + "; }"
		}
	}
	cast := desugaredTypeSource(f.interfaceType, ctx)
	for _, marker := range f.markers {
		cast += " & " + desugaredTypeSource(desugaredClassType(marker), ctx)
	}
	if f.serializable && !callbinding.Assignable(desugaredClassType(f.iface), "Ljava/io/Serializable;", ctx.InvocationMetadata) {
		cast += " & " + desugaredTypeSource("Ljava/io/Serializable;", ctx)
	}
	return "((" + cast + ") (" + strings.Join(arrow, ", ") + ") -> " + body + ")", true
}
