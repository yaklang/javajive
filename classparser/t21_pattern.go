package javaclassparser

import (
	"bytes"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func reconstructPatternMethod(c *ClassObjectDumper, m *MemberInfo, name, desc string) (string, bool, string) {
	if core.EffectiveTargetSource(c.options.TargetSourceVersion, c.obj.MajorVersion) < 21 {
		return "", false, "target < 21"
	}
	code := methodCodeBytes(m)
	if len(code) == 0 {
		return "", false, "no code"
	}
	d := core.NewDecompiler(code, func(id int) values.JavaValue {
		return GetValueFromCP(c.obj.ConstantPool, id)
	})
	d.Work = c.Work
	d.ConstantPoolLiteralGetter = func(id int) values.JavaValue {
		return GetLiteralFromCP(c.obj.ConstantPool, id)
	}
	d.ConstantPoolInvokeDynamicInfo = func(index int) (uint16, string, string) {
		if index <= 0 || index > len(c.obj.ConstantPool) {
			return 0, "", ""
		}
		constant := c.obj.ConstantPool[index-1]
		switch ret := constant.(type) {
		case *ConstantInvokeDynamicInfo:
			n, ds := getNameAndType(c.obj.ConstantPool, ret.NameAndTypeIndex)
			return ret.BootstrapMethodAttrIndex, n, ds
		default:
			return 0, "", ""
		}
	}
	ft, err := types.ParseMethodDescriptor(desc)
	if err != nil || ft == nil {
		return "", false, "invalid method descriptor"
	}
	d.FunctionType = ft.FunctionType()
	d.RecordComponents = c.recordComponentsForType
	for _, entry := range methodCodeAttribute(m).ExceptionTable {
		if entry == nil {
			continue
		}
		d.ExceptionTable = append(d.ExceptionTable, &core.ExceptionTableEntry{
			StartPc: entry.StartPc, EndPc: entry.EndPc,
			HandlerPc: entry.HandlerPc, CatchType: entry.CatchType,
		})
	}
	attachBootstrap(d, c.obj)
	if c.FuncCtx != nil {
		d.FunctionContext = c.FuncCtx
		savedName := c.FuncCtx.FunctionName
		savedStatic := c.FuncCtx.IsStatic
		c.FuncCtx.FunctionName = name
		c.FuncCtx.IsStatic = m.AccessFlags&StaticFlag == StaticFlag
		defer func() {
			c.FuncCtx.FunctionName = savedName
			c.FuncCtx.IsStatic = savedStatic
		}()
	}
	rew, ok := core.TryReconstructPatternSwitch(d)
	if !ok || !rew.Complete || strings.TrimSpace(rew.Body) == "" {
		if rew.Reason != "" {
			return "", false, rew.Reason
		}
		return "", false, "pattern switch not reconstructed"
	}
	return rew.Body, true, ""
}

func methodHasPatternSwitch(obj *ClassObject, m *MemberInfo) bool {
	code := methodCodeBytes(m)
	if len(code) == 0 || bytes.IndexByte(code, byte(core.OP_INVOKEDYNAMIC)) < 0 {
		return false
	}
	var bms []*BootstrapMethod
	for _, a := range obj.Attributes {
		if b, ok := a.(*BootstrapMethodsAttribute); ok && b != nil {
			bms = b.BootstrapMethods
			break
		}
	}
	if len(bms) == 0 {
		return false
	}
	hasSwitchBSM := false
	for _, bm := range bms {
		if bm == nil {
			continue
		}
		if mem, ok := GetValueFromCP(obj.ConstantPool, int(bm.BootstrapMethodRef)).(*values.JavaClassMember); ok && mem != nil {
			if id, err := core.IdentityFromMember(mem); err == nil && (id.Equal(core.IdentityTypeSwitch) || id.Equal(core.IdentityEnumSwitch)) {
				hasSwitchBSM = true
				break
			}
		}
	}
	if !hasSwitchBSM {
		return false
	}
	found := false
	err := core.ScanBytecode(code, func(opcode int, _ uint16, _ bool, data []byte) bool {
		if found || opcode != core.OP_INVOKEDYNAMIC || len(data) < 2 {
			return true
		}
		cpIdx := int(core.Convert2bytesToInt(data))
		if cpIdx <= 0 || cpIdx > len(obj.ConstantPool) {
			return true
		}
		ind, ok := obj.ConstantPool[cpIdx-1].(*ConstantInvokeDynamicInfo)
		if !ok || ind == nil {
			return true
		}
		name, _ := getNameAndType(obj.ConstantPool, ind.NameAndTypeIndex)
		if name != "typeSwitch" && name != "enumSwitch" {
			return true
		}
		if int(ind.BootstrapMethodAttrIndex) >= 0 && int(ind.BootstrapMethodAttrIndex) < len(bms) && bms[ind.BootstrapMethodAttrIndex] != nil {
			if mem, ok := GetValueFromCP(obj.ConstantPool, int(bms[ind.BootstrapMethodAttrIndex].BootstrapMethodRef)).(*values.JavaClassMember); ok && mem != nil {
				id, err := core.IdentityFromMember(mem)
				if err == nil && (name == "typeSwitch" && id.Equal(core.IdentityTypeSwitch) || name == "enumSwitch" && id.Equal(core.IdentityEnumSwitch)) {
					found = true
				}
			}
		}
		return true
	})
	return err == nil && found
}

// recordComponentsForType resolves a record type through the same archive
// resolver used for enum folding. The Record attribute is the authority for
// component order and erased descriptors; an arbitrary no-arg accessor is not
// accepted as a deconstruction component.
func (c *ClassObjectDumper) recordComponentsForType(typeName string) ([]core.RecordComponent, bool) {
	if c == nil || c.obj == nil || typeName == "" {
		return nil, false
	}
	internal := strings.ReplaceAll(typeName, ".", "/")
	var object *ClassObject
	if internal == strings.ReplaceAll(c.obj.GetClassName(), ".", "/") {
		object = c.obj
	} else if c.foldSiblingResolver != nil {
		raw, ok := c.foldSiblingResolver(internal)
		if !ok || len(raw) == 0 {
			return nil, false
		}
		parsed, err := Parse(raw)
		if err != nil || parsed == nil {
			return nil, false
		}
		object = parsed
	}
	if object == nil {
		return nil, false
	}
	components, ok := parseRecordComponents(object)
	if !ok || len(components) == 0 {
		return nil, false
	}
	out := make([]core.RecordComponent, 0, len(components))
	for _, component := range components {
		out = append(out, core.RecordComponent{Name: component.Name, Descriptor: component.Descriptor})
	}
	return out, true
}

func methodCodeAttribute(m *MemberInfo) *CodeAttribute {
	if m == nil {
		return nil
	}
	for _, a := range m.Attributes {
		if c, ok := a.(*CodeAttribute); ok && c != nil {
			return c
		}
	}
	return nil
}

func replaceMethodBody(methodCode, newBody string) string {
	i := strings.Index(methodCode, "{")
	if i < 0 {
		return methodCode
	}
	header := strings.TrimRight(methodCode[:i], " \t")
	return header + " {\n\t" + newBody + "\n}"
}
