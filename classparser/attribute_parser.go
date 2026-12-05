package javaclassparser

import (
	"fmt"
	"slices"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

const PermittedSubclassesAttributeType = "PermittedSubclassesAttribute"

type PermittedSubclassesAttribute struct {
	Type    string
	Classes []uint16
}

func (a *PermittedSubclassesAttribute) readInfo(p *ClassParser) {
	if p.classObj.AccessFlags&0x0010 != 0 && p.classObj.MajorVersion >= 61 {
		p.reader.fail(ParseCodeInvalidInput, "final class has PermittedSubclasses")
		return
	}
	a.Classes = p.reader.readUint16s()
	for i, index := range a.Classes {
		if err := p.classObj.checkCPIndex(index, false, fmt.Sprintf("classes[%d]", i), CONSTANT_Class); err != nil {
			p.reader.fail(ParseCodeCPIndex, err.Error())
			return
		}
	}
}

func permittedClassNames(obj *ClassObject) ([]string, bool) {
	if obj.MajorVersion < 61 {
		return nil, false
	}
	for _, attr := range obj.Attributes {
		if a, ok := attr.(*PermittedSubclassesAttribute); ok {
			var names []string
			seen := map[string]bool{}
			for _, index := range a.Classes {
				name, known := sourceBridgeClassName(obj, index)
				if !known || strings.HasPrefix(name, "[") || seen[name] {
					return nil, true
				}
				seen[name] = true
				names = append(names, name)
			}
			return names, true
		}
	}
	return nil, false
}

func (c *ClassObjectDumper) sealedDeclaration() (string, string) {
	obj := c.obj
	if core.EffectiveTargetSource(c.options.TargetSourceVersion, obj.MajorVersion) < 17 ||
		obj.AccessFlags&(0x0010|0x2000|0x4000) != 0 || classLooksLikeRecord(obj) {
		return "", ""
	}
	if names, present := permittedClassNames(obj); present {
		if len(names) == 0 {
			return "", ""
		}
		for i, n := range names {
			names[i] = c.FuncCtx.ShortTypeName(strings.ReplaceAll(n, "/", "."))
		}
		return "sealed", " permits " + strings.Join(names, ", ")
	}
	for _, index := range append(slices.Clone(obj.Interfaces), obj.SuperClass) {
		name, ok := sourceBridgeClassName(obj, index)
		if !ok || name == "java/lang/Object" {
			continue
		}
		if parent, ok := c.resolveBridgeClass(name); ok {
			if names, _ := permittedClassNames(parent); slices.Contains(names, obj.GetClassName()) {
				return "non-sealed", ""
			}
		}
	}
	return "", ""
}
