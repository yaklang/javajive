package lower

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/dex2jar/model"
)

type methodRawAttribute struct {
	name string
	data []byte
}

func applyMethodAttributes(builder *classfilebuilder.Class, attrs map[int]methodRawAttribute) error {
	for i, attr := range attrs {
		m := builder.MethodAt(i)
		if m == nil {
			return fmt.Errorf("missing builder method at index %d for %s", i, attr.name)
		}
		m.AddAttribute(attr.name, attr.data)
	}
	return nil
}

func setLexicalAttributes(class *model.Class, builder *classfilebuilder.Class) {
	enclosing := class.Enclosing
	local := enclosing != nil && enclosing.Method != ""
	specs := make([]classfilebuilder.InnerClassSpec, 0, len(class.InnerClasses))
	for _, row := range class.InnerClasses {
		if row.Inner == class.Descriptor && enclosing != nil {
			local = local || row.Name == ""
			if local {
				row.Outer = ""
			} else {
				row.Outer = enclosing.Class
			}
		}
		if row.Name == "" {
			row.Outer = ""
		}
		specs = append(specs, classfilebuilder.InnerClassSpec(row))
	}
	builder.SetInnerClasses(specs)
	if local {
		builder.SetEnclosingMethod(classfilebuilder.EnclosingMethodSpec(*enclosing))
	}
}

// Install class attributes before lowering code so the assembler emits stack
// maps for every method when metadata raises the classfile version.
func systemAttributes(file *model.File, c *model.Class, b *classfilebuilder.Class) (map[int]methodRawAttribute, error) {
	seen := make(map[string]bool)
	for _, a := range c.Annotations {
		var version uint16
		switch a.Type {
		case "Ldalvik/annotation/NestHost;", "Ldalvik/annotation/NestMembers;":
			version = 55
		case "Ldalvik/annotation/Record;":
			version = 60
		case "Ldalvik/annotation/PermittedSubclasses;":
			version = 61
			if c.AccessFlags&dexFinal != 0 {
				return nil, fmt.Errorf("final class has PermittedSubclasses")
			}
		default:
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(a.Type, "Ldalvik/annotation/"), ";")
		if seen[name] || name == "NestHost" && seen["NestMembers"] || name == "NestMembers" && seen["NestHost"] {
			return nil, fmt.Errorf("duplicate or incompatible %s attribute", name)
		}
		seen[name] = true
		var data []byte
		var err error
		if name == "Record" {
			data, err = recordAttribute(file, a, b.Pool())
		} else {
			data, err = classListAttribute(file, a, b.Pool(), name == "NestHost")
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		b.SetVersion(max(b.Version(), version)).AddClassAttribute(name, data)
	}
	var parameters map[uint32]model.Annotation
	for _, set := range c.MethodAnnotations {
		for _, a := range set.Annotations {
			if a.Type == "Ldalvik/annotation/MethodParameters;" {
				if parameters == nil {
					parameters = make(map[uint32]model.Annotation)
				}
				if _, exists := parameters[set.MethodIndex]; exists {
					return nil, fmt.Errorf("duplicate MethodParameters on method %d", set.MethodIndex)
				}
				parameters[set.MethodIndex] = a
			}
		}
	}
	if len(parameters) == 0 {
		return nil, nil
	}
	b.SetVersion(max(b.Version(), classfilebuilder.VersionJava8))
	if _, err := b.Pool().UTF8("MethodParameters"); err != nil {
		return nil, err
	}
	attrs := make(map[int]methodRawAttribute)
	for i, m := range appendMethods(c.DirectMethods, c.VirtualMethods) {
		a, ok := parameters[m.MethodIndex]
		if !ok {
			continue
		}
		if int(m.Method.ProtoIndex) >= len(file.Protos) {
			return nil, fmt.Errorf("missing prototype for %s", m.Method.Name)
		}
		data, err := parameterAttribute(file, a, len(file.Protos[m.Method.ProtoIndex].Parameters), b.Pool())
		if err != nil {
			return nil, fmt.Errorf("MethodParameters on %s: %w", m.Method.Name, err)
		}
		attrs[i] = methodRawAttribute{name: "MethodParameters", data: data}
	}
	return attrs, nil
}

func classListAttribute(file *model.File, a model.Annotation, pool *classfilebuilder.ConstantPool, single bool) ([]byte, error) {
	v, ok := annotationElement(a, "value")
	if !ok {
		return nil, fmt.Errorf("missing value")
	}
	values := []model.EncodedValue{v}
	var data []byte
	if !single {
		if v.Type != model.ValueArray || len(v.Array) > math.MaxUint16 {
			return nil, fmt.Errorf("invalid class list")
		}
		values = v.Array
		data = binary.BigEndian.AppendUint16(data, uint16(len(values)))
	}
	for _, item := range values {
		if item.Type != model.ValueTypeRef || item.Unsigned >= uint64(len(file.Types)) {
			return nil, fmt.Errorf("invalid class reference")
		}
		name, err := objectInternalName(file.Types[item.Unsigned].Descriptor)
		if err != nil {
			return nil, err
		}
		index, err := pool.Class(name)
		if err != nil {
			return nil, err
		}
		data = binary.BigEndian.AppendUint16(data, index)
	}
	return data, nil
}

func arrayElement(a model.Annotation, key string, count int, optional bool) ([]model.EncodedValue, error) {
	v, ok := annotationElement(a, key)
	if !ok && optional {
		return nil, nil
	}
	if !ok || v.Type != model.ValueArray || len(v.Array) != count {
		return nil, fmt.Errorf("%s must be an array of length %d", key, count)
	}
	return v.Array, nil
}

func parameterAttribute(file *model.File, a model.Annotation, count int, pool *classfilebuilder.ConstantPool) ([]byte, error) {
	if count > math.MaxUint8 {
		return nil, fmt.Errorf("parameter count exceeds 255")
	}
	names, err := arrayElement(a, "names", count, false)
	if err != nil {
		return nil, err
	}
	flags, err := arrayElement(a, "accessFlags", count, false)
	if err != nil {
		return nil, err
	}
	data := []byte{byte(count)}
	for i, v := range names {
		var index uint16
		if v.Type != model.ValueNull {
			if v.Type != model.ValueString || v.Unsigned >= uint64(len(file.Strings)) {
				return nil, fmt.Errorf("invalid parameter name at %d", i)
			}
			name := file.Strings[v.Unsigned]
			if name == "" || strings.ContainsAny(name, ".;[/") {
				return nil, fmt.Errorf("invalid parameter name %q", name)
			}
			index, err = pool.UTF8(name)
			if err != nil {
				return nil, err
			}
		}
		if flags[i].Type != model.ValueInt || flags[i].Signed&^0x9010 != 0 {
			return nil, fmt.Errorf("invalid parameter flags at %d", i)
		}
		data = binary.BigEndian.AppendUint16(data, index)
		data = binary.BigEndian.AppendUint16(data, uint16(flags[i].Signed))
	}
	return data, nil
}

func recordAttribute(file *model.File, a model.Annotation, pool *classfilebuilder.ConstantPool) ([]byte, error) {
	names, err := stringArrayElement(file, a, "componentNames")
	if err != nil {
		return nil, err
	}
	count := len(names)
	if count > math.MaxUint16 {
		return nil, fmt.Errorf("record component count exceeds 65535")
	}
	types, err := arrayElement(a, "componentTypes", count, false)
	if err != nil {
		return nil, err
	}
	signatures, err := arrayElement(a, "componentSignatures", count, true)
	if err != nil {
		return nil, err
	}
	annotations, err := arrayElement(a, "componentAnnotations", count, true)
	if err != nil {
		return nil, err
	}
	visibility, err := arrayElement(a, "componentAnnotationVisibilities", count, true)
	if err != nil {
		return nil, err
	}
	if len(annotations) != len(visibility) {
		return nil, fmt.Errorf("record annotation and visibility counts differ")
	}
	components := make([]classfilebuilder.RecordComponent, count)
	for i, t := range types {
		if t.Type != model.ValueTypeRef || t.Unsigned >= uint64(len(file.Types)) {
			return nil, fmt.Errorf("invalid record component type at %d", i)
		}
		c := &components[i]
		c.Name, c.Descriptor = names[i], file.Types[t.Unsigned].Descriptor
		if err := classfilebuilder.ValidateFieldSymbol(c.Name, c.Descriptor); err != nil {
			return nil, err
		}
		if len(signatures) > 0 && signatures[i].Type != model.ValueNull {
			s := signatures[i]
			if s.Type != model.ValueAnnotation || s.Annotation == nil || s.Annotation.Type != "Ldalvik/annotation/Signature;" {
				return nil, fmt.Errorf("invalid record component signature at %d", i)
			}
			parts, err := stringArrayElement(file, model.Annotation{Elements: s.Annotation.Elements}, "value")
			if err != nil {
				return nil, err
			}
			c.Signature = strings.Join(parts, "")
		}
		if len(annotations) > 0 {
			if err := recordAnnotations(file, c, annotations[i], visibility[i]); err != nil {
				return nil, err
			}
		}
	}
	return classfilebuilder.RecordAttribute(pool, components)
}

func recordAnnotations(file *model.File, c *classfilebuilder.RecordComponent, set, vis model.EncodedValue) error {
	if set.Type != model.ValueArray || vis.Type != model.ValueArray || len(set.Array) != len(vis.Array) {
		return fmt.Errorf("invalid annotations for component %q", c.Name)
	}
	for i, item := range set.Array {
		if item.Type != model.ValueAnnotation || item.Annotation == nil || vis.Array[i].Type != model.ValueByte {
			return fmt.Errorf("invalid annotation on component %q", c.Name)
		}
		annotation, err := builderAnnotation(file, model.Annotation{Type: item.Annotation.Type, Elements: item.Annotation.Elements})
		if err != nil {
			return err
		}
		switch vis.Array[i].Signed {
		case int64(model.AnnotationRuntime):
			c.Visible = append(c.Visible, annotation)
		case int64(model.AnnotationBuild):
			c.Invisible = append(c.Invisible, annotation)
		default:
			return fmt.Errorf("invalid annotation visibility on component %q", c.Name)
		}
	}
	return nil
}
