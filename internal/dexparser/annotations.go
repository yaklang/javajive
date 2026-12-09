package dexparser

import (
	"encoding/binary"
	"fmt"

	"github.com/yaklang/javajive/dex2jar/model"
)

const annotationIndexMapThreshold = 8

// parseAnnotationDirectory decodes the annotation_directory_item of one class
// and attaches every annotation set to the class model. Structure, ownership
// and index ranges are validated; translation to JVM attributes happens during
// lowering.
func (p *parser) parseAnnotationDirectory(off uint32, c *model.Class) error {
	if err := p.rangeCheck(off, 16, "annotations_directory"); err != nil {
		return err
	}
	pos := int(off)
	classSetOff := binary.LittleEndian.Uint32(p.data[pos : pos+4])
	fieldsSize := binary.LittleEndian.Uint32(p.data[pos+4 : pos+8])
	methodsSize := binary.LittleEndian.Uint32(p.data[pos+8 : pos+12])
	parametersSize := binary.LittleEndian.Uint32(p.data[pos+12 : pos+16])
	total := uint64(fieldsSize) + uint64(methodsSize) + uint64(parametersSize)
	if total*8 > uint64(len(p.data)) {
		return p.fail(pos, "annotations_directory", "entry counts exceed file size")
	}
	if err := p.rangeCheck(off+16, uint32(total*8), "annotations_directory"); err != nil {
		return err
	}
	if classSetOff != 0 {
		annotations, err := p.annotationSet(classSetOff)
		if err != nil {
			return err
		}
		c.Annotations = annotations
	}
	cursor := pos + 16
	if fieldsSize > 0 {
		if fieldsSize > annotationIndexMapThreshold {
			c.FieldAnnotationIndex = make(map[uint32]int, fieldsSize)
		}
		c.FieldAnnotations = make([]model.FieldAnnotation, 0, fieldsSize)
	}
	if methodsSize > 0 {
		if methodsSize > annotationIndexMapThreshold {
			c.MethodAnnotationIndex = make(map[uint32]int, methodsSize)
		}
		c.MethodAnnotations = make([]model.MethodAnnotation, 0, methodsSize)
	}
	if parametersSize > 0 {
		if parametersSize > annotationIndexMapThreshold {
			c.ParameterAnnotationIndex = make(map[uint32]int, parametersSize)
		}
		c.ParameterAnnotations = make([]model.ParameterAnnotation, 0, parametersSize)
	}
	for i := uint32(0); i < fieldsSize; i++ {
		fieldIdx := binary.LittleEndian.Uint32(p.data[cursor : cursor+4])
		setOff := binary.LittleEndian.Uint32(p.data[cursor+4 : cursor+8])
		cursor += 8
		if fieldIdx >= uint32(len(p.file.Fields)) {
			return p.fail(cursor-8, "annotations_directory field", "field_idx=%d out of range", fieldIdx)
		}
		if c.FieldAnnotationIndex != nil {
			if _, dup := c.FieldAnnotationIndex[fieldIdx]; dup {
				return p.fail(cursor-8, "annotations_directory field", "duplicate field_idx=%d", fieldIdx)
			}
		} else {
			for j := range c.FieldAnnotations {
				if c.FieldAnnotations[j].FieldIndex == fieldIdx {
					return p.fail(cursor-8, "annotations_directory field", "duplicate field_idx=%d", fieldIdx)
				}
			}
		}
		annotations, err := p.annotationSet(setOff)
		if err != nil {
			return err
		}
		if c.FieldAnnotationIndex != nil {
			c.FieldAnnotationIndex[fieldIdx] = len(c.FieldAnnotations)
		}
		c.FieldAnnotations = append(c.FieldAnnotations, model.FieldAnnotation{FieldIndex: fieldIdx, Annotations: annotations})
	}
	for i := uint32(0); i < methodsSize; i++ {
		methodIdx := binary.LittleEndian.Uint32(p.data[cursor : cursor+4])
		setOff := binary.LittleEndian.Uint32(p.data[cursor+4 : cursor+8])
		cursor += 8
		if methodIdx >= uint32(len(p.file.Methods)) {
			return p.fail(cursor-8, "annotations_directory method", "method_idx=%d out of range", methodIdx)
		}
		if c.MethodAnnotationIndex != nil {
			if _, dup := c.MethodAnnotationIndex[methodIdx]; dup {
				return p.fail(cursor-8, "annotations_directory method", "duplicate method_idx=%d", methodIdx)
			}
		} else {
			for j := range c.MethodAnnotations {
				if c.MethodAnnotations[j].MethodIndex == methodIdx {
					return p.fail(cursor-8, "annotations_directory method", "duplicate method_idx=%d", methodIdx)
				}
			}
		}
		annotations, err := p.annotationSet(setOff)
		if err != nil {
			return err
		}
		if c.MethodAnnotationIndex != nil {
			c.MethodAnnotationIndex[methodIdx] = len(c.MethodAnnotations)
		}
		c.MethodAnnotations = append(c.MethodAnnotations, model.MethodAnnotation{MethodIndex: methodIdx, Annotations: annotations})
	}
	for i := uint32(0); i < parametersSize; i++ {
		methodIdx := binary.LittleEndian.Uint32(p.data[cursor : cursor+4])
		setOff := binary.LittleEndian.Uint32(p.data[cursor+4 : cursor+8])
		cursor += 8
		if methodIdx >= uint32(len(p.file.Methods)) {
			return p.fail(cursor-8, "annotations_directory parameter", "method_idx=%d out of range", methodIdx)
		}
		if c.ParameterAnnotationIndex != nil {
			if _, dup := c.ParameterAnnotationIndex[methodIdx]; dup {
				return p.fail(cursor-8, "annotations_directory parameter", "duplicate method_idx=%d", methodIdx)
			}
		} else {
			for j := range c.ParameterAnnotations {
				if c.ParameterAnnotations[j].MethodIndex == methodIdx {
					return p.fail(cursor-8, "annotations_directory parameter", "duplicate method_idx=%d", methodIdx)
				}
			}
		}
		parameters, err := p.annotationRefList(setOff)
		if err != nil {
			return err
		}
		if c.ParameterAnnotationIndex != nil {
			c.ParameterAnnotationIndex[methodIdx] = len(c.ParameterAnnotations)
		}
		c.ParameterAnnotations = append(c.ParameterAnnotations, model.ParameterAnnotation{MethodIndex: methodIdx, Parameters: parameters})
	}
	return nil
}

// annotationRefList decodes one annotation_set_ref_list_item: a list of
// annotation sets, one per declared parameter.
func (p *parser) annotationRefList(off uint32) ([][]model.Annotation, error) {
	if cached, ok := p.annotationRefListCache[off]; ok {
		return cached, nil
	}
	if err := p.rangeCheck(off, 4, "annotation_set_ref_list"); err != nil {
		return nil, err
	}
	size := binary.LittleEndian.Uint32(p.data[off : off+4])
	if uint64(size)*4 > uint64(len(p.data)) {
		return nil, p.fail(int(off), "annotation_set_ref_list", "size=%d exceeds file size", size)
	}
	if err := p.rangeCheck(off+4, size*4, "annotation_set_ref_list"); err != nil {
		return nil, err
	}
	var sets [][]model.Annotation
	if size > 0 {
		sets = make([][]model.Annotation, size)
		for i := range sets {
			setOff := binary.LittleEndian.Uint32(p.data[int(off)+4+i*4 : int(off)+8+i*4])
			annotations, err := p.annotationSet(setOff)
			if err != nil {
				return nil, err
			}
			sets[i] = annotations
		}
		sets = sets[:size:size]
	}
	if p.annotationRefListCache == nil {
		p.annotationRefListCache = make(map[uint32][][]model.Annotation)
	}
	p.annotationRefListCache[off] = sets
	return sets, nil
}

// annotationSet decodes one annotation_set_item.
func (p *parser) annotationSet(off uint32) ([]model.Annotation, error) {
	if off == 0 {
		return nil, nil
	}
	if cached, ok := p.annotationSetCache[off]; ok {
		return cached, nil
	}
	if err := p.rangeCheck(off, 4, "annotation_set"); err != nil {
		return nil, err
	}
	size := binary.LittleEndian.Uint32(p.data[off : off+4])
	if uint64(size)*4 > uint64(len(p.data)) {
		return nil, p.fail(int(off), "annotation_set", "size=%d exceeds file size", size)
	}
	if err := p.rangeCheck(off+4, size*4, "annotation_set"); err != nil {
		return nil, err
	}
	var annotations []model.Annotation
	if size > 0 {
		annotations = make([]model.Annotation, size)
		for i := range annotations {
			itemOff := binary.LittleEndian.Uint32(p.data[int(off)+4+i*4 : int(off)+8+i*4])
			annotation, err := p.annotationItem(itemOff)
			if err != nil {
				return nil, err
			}
			annotations[i] = annotation
		}
		annotations = annotations[:size:size]
	}
	if p.annotationSetCache == nil {
		p.annotationSetCache = make(map[uint32][]model.Annotation)
	}
	p.annotationSetCache[off] = annotations
	return annotations, nil
}

// annotationItem decodes one annotation_item.
func (p *parser) annotationItem(off uint32) (model.Annotation, error) {
	if cached, ok := p.annotationItemCache[off]; ok {
		return cached, nil
	}
	if err := p.rangeCheck(off, 1, "annotation_item"); err != nil {
		return model.Annotation{}, err
	}
	visibility := p.data[off]
	if visibility > model.AnnotationSystem {
		return model.Annotation{}, p.fail(int(off), "annotation_item", "invalid visibility=%d", visibility)
	}
	cur := int(off) + 1
	encoded, err := p.encodedAnnotation(&cur, 0)
	if err != nil {
		return model.Annotation{}, err
	}
	ann := model.Annotation{Visibility: visibility, Type: encoded.Type, Elements: encoded.Elements}
	if p.annotationItemCache == nil {
		p.annotationItemCache = make(map[uint32]model.Annotation)
	}
	p.annotationItemCache[off] = ann
	return ann, nil
}

// systemAnnotationPrefix marks DEX system annotations.
const systemAnnotationPrefix = "Ldalvik/annotation/"

func isSystemAnnotation(annotation model.Annotation) bool {
	return annotation.Visibility == model.AnnotationSystem || len(annotation.Type) > len(systemAnnotationPrefix) && annotation.Type[:len(systemAnnotationPrefix)] == systemAnnotationPrefix
}

func annotationElement(annotation model.Annotation, name string) (model.EncodedValue, bool) {
	for _, element := range annotation.Elements {
		if element.Name == name {
			return element.Value, true
		}
	}
	return model.EncodedValue{}, false
}

func (p *parser) stringElement(annotation model.Annotation, name, field string) (string, error) {
	value, ok := annotationElement(annotation, name)
	if !ok {
		return "", p.fail(0, "system annotation", "%s is missing element %q", field, name)
	}
	if value.Type == model.ValueNull {
		// Anonymous classes carry a null InnerClass name.
		return "", nil
	}
	if value.Type != model.ValueString {
		return "", p.fail(0, "system annotation", "%s element %q is not a string", field, name)
	}
	index := value.Unsigned
	if index >= uint64(len(p.file.Strings)) {
		return "", p.fail(0, "system annotation", "%s element %q string index %d is out of range", field, name, index)
	}
	return p.file.Strings[index], nil
}

func (p *parser) typeElement(annotation model.Annotation, name, field string) (string, error) {
	value, ok := annotationElement(annotation, name)
	if !ok {
		return "", p.fail(0, "system annotation", "%s is missing element %q", field, name)
	}
	if value.Type != model.ValueTypeRef {
		return "", p.fail(0, "system annotation", "%s element %q is not a type", field, name)
	}
	index := value.Unsigned
	if index >= uint64(len(p.file.Types)) {
		return "", p.fail(0, "system annotation", "%s element %q type index %d is out of range", field, name, index)
	}
	return p.file.Types[index].Descriptor, nil
}

func (p *parser) typeArrayElement(annotation model.Annotation, name, field string) ([]string, error) {
	value, ok := annotationElement(annotation, name)
	if !ok {
		return nil, p.fail(0, "system annotation", "%s is missing element %q", field, name)
	}
	if value.Type != model.ValueArray {
		return nil, p.fail(0, "system annotation", "%s element %q is not an array", field, name)
	}
	descriptors := make([]string, 0, len(value.Array))
	for _, item := range value.Array {
		if item.Type != model.ValueTypeRef {
			return nil, p.fail(0, "system annotation", "%s element %q contains a non-type item", field, name)
		}
		if item.Unsigned >= uint64(len(p.file.Types)) {
			return nil, p.fail(0, "system annotation", "%s element %q type index %d is out of range", field, name, item.Unsigned)
		}
		descriptors = append(descriptors, p.file.Types[item.Unsigned].Descriptor)
	}
	return descriptors, nil
}

func (p *parser) stringArrayElement(annotation model.Annotation, name, field string) ([]string, error) {
	value, ok := annotationElement(annotation, name)
	if !ok {
		return nil, p.fail(0, "system annotation", "%s is missing element %q", field, name)
	}
	if value.Type != model.ValueArray {
		return nil, p.fail(0, "system annotation", "%s element %q is not an array", field, name)
	}
	parts := make([]string, 0, len(value.Array))
	for _, item := range value.Array {
		if item.Type != model.ValueString {
			return nil, p.fail(0, "system annotation", "%s element %q contains a non-string item", field, name)
		}
		if item.Unsigned >= uint64(len(p.file.Strings)) {
			return nil, p.fail(0, "system annotation", "%s element %q string index %d is out of range", field, name, item.Unsigned)
		}
		parts = append(parts, p.file.Strings[item.Unsigned])
	}
	return parts, nil
}

// translateSystemAnnotations folds DEX system annotations into class metadata
// that the classfile can express.
func (p *parser) translateSystemAnnotations(c *model.Class) error {
	hasSystem := false
	for _, annotation := range c.Annotations {
		if isSystemAnnotation(annotation) {
			hasSystem = true
			break
		}
	}
	if !hasSystem {
		return nil
	}
	var kept []model.Annotation
	dropped := false
	for i, annotation := range c.Annotations {
		if !isSystemAnnotation(annotation) {
			if dropped {
				kept = append(kept, annotation)
			}
			continue
		}
		switch annotation.Type {
		case "Ldalvik/annotation/Signature;":
			parts, err := p.stringArrayElement(annotation, "value", "Signature")
			if err != nil {
				return err
			}
			for _, part := range parts {
				c.Signature += part
			}
		case "Ldalvik/annotation/Throws;":
			descriptors, err := p.typeArrayElement(annotation, "value", "Throws")
			if err != nil {
				return err
			}
			c.Throws = append(c.Throws, descriptors...)
		case "Ldalvik/annotation/SourceDebugExtension;":
			value, err := p.stringElement(annotation, "value", "SourceDebugExtension")
			if err != nil {
				return err
			}
			c.SourceDebugExtension = value
		case "Ldalvik/annotation/EnclosingClass;":
			descriptor, err := p.typeElement(annotation, "value", "EnclosingClass")
			if err != nil {
				return err
			}
			enclosing := model.EnclosingMethod{Class: descriptor}
			if c.Enclosing != nil {
				enclosing.Method, enclosing.Proto = c.Enclosing.Method, c.Enclosing.Proto
			}
			c.Enclosing = &enclosing
		case "Ldalvik/annotation/EnclosingMethod;":
			if err := p.applyEnclosingMethod(c, annotation); err != nil {
				return err
			}
		case "Ldalvik/annotation/InnerClass;":
			if err := p.applyInnerClass(c, annotation); err != nil {
				return err
			}
		case "Ldalvik/annotation/MemberClasses;":
			descriptors, err := p.typeArrayElement(annotation, "value", "MemberClasses")
			if err != nil {
				return err
			}
			for _, descriptor := range descriptors {
				c.InnerClasses = append(c.InnerClasses, model.InnerClass{Inner: descriptor, Outer: c.Descriptor})
			}
		case "Ldalvik/annotation/AnnotationDefault;":
			if err := p.applyAnnotationDefaults(c, annotation); err != nil {
				return err
			}
		case "Ldalvik/annotation/NestHost;", "Ldalvik/annotation/NestMembers;",
			"Ldalvik/annotation/Record;", "Ldalvik/annotation/PermittedSubclasses;":
			// Keep the encoded elements with their owning file's index tables.
			if dropped {
				kept = append(kept, annotation)
			}
			continue
		}
		if !dropped {
			dropped = true
			if i > 0 {
				kept = make([]model.Annotation, 0, len(c.Annotations)-1)
				kept = append(kept, c.Annotations[:i]...)
			}
		}
	}
	if dropped {
		c.Annotations = kept
	}
	return nil
}

func (p *parser) applyAnnotationDefaults(c *model.Class, annotation model.Annotation) error {
	value, ok := annotationElement(annotation, "value")
	if !ok {
		return p.fail(0, "system annotation", "AnnotationDefault is missing element %q", "value")
	}
	if value.Type != model.ValueAnnotation || value.Annotation == nil {
		return p.fail(0, "system annotation", "AnnotationDefault element %q is not an annotation", "value")
	}
	methods := make(map[string]uint32)
	addMethods := func(encoded []model.EncodedMethod) error {
		for index := range encoded {
			method := &encoded[index]
			if previous, exists := methods[method.Method.Name]; exists && previous != method.MethodIndex {
				return p.fail(0, "system annotation", "AnnotationDefault method name %q is ambiguous", method.Method.Name)
			}
			methods[method.Method.Name] = method.MethodIndex
		}
		return nil
	}
	if err := addMethods(c.DirectMethods); err != nil {
		return err
	}
	if err := addMethods(c.VirtualMethods); err != nil {
		return err
	}
	for _, element := range value.Annotation.Elements {
		methodIndex, exists := methods[element.Name]
		if !exists {
			if p.options.TolerateOrphanAnnotationDefault {
				p.file.ParseWarnings = append(p.file.ParseWarnings, model.ParseWarning{
					Entry:   p.entry,
					Class:   c.Descriptor,
					Code:    "annotation.orphan_default",
					Action:  "drop_attribute",
					Feature: "system-annotation",
					Message: fmt.Sprintf("AnnotationDefault element %q has no annotation method", element.Name),
				})
				continue
			}
			return p.fail(0, "system annotation", "AnnotationDefault element %q has no annotation method", element.Name)
		}
		annotation := model.Annotation{
			Visibility: model.AnnotationSystem,
			Type:       "Ldalvik/annotation/AnnotationDefault;",
			Elements:   []model.AnnotationElement{{Name: "value", Value: element.Value}},
		}
		position, exists := c.MethodAnnotationIndex[methodIndex]
		if !exists {
			for index := range c.MethodAnnotations {
				if c.MethodAnnotations[index].MethodIndex == methodIndex {
					position, exists = index, true
					break
				}
			}
		}
		if exists {
			c.MethodAnnotations[position].Annotations = append(c.MethodAnnotations[position].Annotations, annotation)
			continue
		}
		if c.MethodAnnotationIndex == nil {
			c.MethodAnnotationIndex = make(map[uint32]int)
		}
		c.MethodAnnotationIndex[methodIndex] = len(c.MethodAnnotations)
		c.MethodAnnotations = append(c.MethodAnnotations, model.MethodAnnotation{MethodIndex: methodIndex, Annotations: []model.Annotation{annotation}})
	}
	return nil
}

func (p *parser) applyEnclosingMethod(c *model.Class, annotation model.Annotation) error {
	value, ok := annotationElement(annotation, "value")
	if !ok {
		return p.fail(0, "system annotation", "EnclosingMethod is missing element %q", "value")
	}
	if value.Type != model.ValueMethod {
		return p.fail(0, "system annotation", "EnclosingMethod element %q is not a method", "value")
	}
	index := value.Unsigned
	if index >= uint64(len(p.file.Methods)) {
		return p.fail(0, "system annotation", "EnclosingMethod method index %d is out of range", index)
	}
	method := p.file.Methods[index]
	enclosing := model.EnclosingMethod{Class: method.Class}
	if int(method.ProtoIndex) < len(p.file.Protos) {
		proto, err := protoDescriptor(p.file.Protos[method.ProtoIndex])
		if err != nil {
			return p.fail(0, "system annotation", "EnclosingMethod proto: %v", err)
		}
		enclosing.Method, enclosing.Proto = method.Name, proto
	}
	c.Enclosing = &enclosing
	return nil
}

func (p *parser) applyInnerClass(c *model.Class, annotation model.Annotation) error {
	name, err := p.stringElement(annotation, "name", "InnerClass")
	if err != nil {
		return err
	}
	flags := uint16(0)
	if value, ok := annotationElement(annotation, "accessFlags"); ok {
		if value.Type != model.ValueInt {
			return p.fail(0, "system annotation", "InnerClass accessFlags is not an int")
		}
		flags = uint16(value.Signed)
	}
	// The InnerClass annotation carries only the simple name and flags. The
	// declaring class comes from a MemberClasses row on the outer class or an
	// EnclosingClass annotation; ReconcileInnerClasses links it afterwards
	// instead of parsing "$" out of the descriptor.
	c.InnerClasses = append(c.InnerClasses, model.InnerClass{
		Inner: c.Descriptor, Name: name, Flags: flags,
	})
	return nil
}

func protoDescriptor(proto model.Proto) (string, error) {
	descriptor := "("
	for _, parameter := range proto.Parameters {
		descriptor += parameter
	}
	descriptor += ")" + proto.ReturnType
	return descriptor, nil
}

func (p *parser) checkAnnotationMethodMembership() error {
	for ci := range p.file.Classes {
		class := &p.file.Classes[ci]
		if len(class.MethodAnnotations) == 0 && len(class.ParameterAnnotations) == 0 {
			continue
		}
		owned := make(map[uint32]bool, len(class.DirectMethods)+len(class.VirtualMethods))
		for index := range class.DirectMethods {
			owned[class.DirectMethods[index].MethodIndex] = true
		}
		for index := range class.VirtualMethods {
			owned[class.VirtualMethods[index].MethodIndex] = true
		}
		for _, annotation := range class.MethodAnnotations {
			if !owned[annotation.MethodIndex] {
				return p.fail(0, "annotations_directory method", "method_idx=%d is not a member of %s", annotation.MethodIndex, class.Descriptor)
			}
		}
		for _, annotation := range class.ParameterAnnotations {
			if !owned[annotation.MethodIndex] {
				return p.fail(0, "annotations_directory parameter", "method_idx=%d is not a member of %s", annotation.MethodIndex, class.Descriptor)
			}
		}
	}
	return nil
}
