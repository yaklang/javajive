package javaclassparser

/*
*
属性表，储存了方法的字节码等信息

	attribute_info {
		u2 attribute_name_index;
		u4 attribute_length;
		u1 Info[attribute_length];
	}
*/
type AttributeInfo interface {
	readInfo(reader *ClassParser)
}

/*
	Signature_attribute {
		u2 attribute_name_index;
		u4 attribute_length;
		u2 signature_index;
	}
*/
type SignatureAttribute struct {
	Type           string
	AttrLen        uint32
	SignatureIndex uint16
}

func (i *SignatureAttribute) readInfo(cp *ClassParser) {
	i.SignatureIndex = cp.reader.readUint16()
	if cp.reader.Err() != nil {
		return
	}
	if err := cp.classObj.checkCPIndex(i.SignatureIndex, false, "signature_index", CONSTANT_Utf8); err != nil {
		cp.reader.fail(ParseCodeCPIndex, err.Error())
	}
}

/*
	InnerClasses_attribute {
	    u2 attribute_name_index;
	    u4 attribute_length;
	    u2 number_of_classes;
	    {   u2 inner_class_info_index;
	        u2 outer_class_info_index;
	        u2 inner_name_index;
	        u2 inner_class_access_flags;
	    } classes[number_of_classes];
	}
*/
type InnerClassesAttribute struct {
	Type            string
	AttrLen         uint32
	NumberOfClasses uint16
	Classes         []*InnerClassInfo
}

type InnerClassInfo struct {
	InnerClassInfoIndex   uint16
	OuterClassInfoIndex   uint16
	InnerNameIndex        uint16
	InnerClassAccessFlags uint16
}

func (i *InnerClassesAttribute) readInfo(cp *ClassParser) {
	i.NumberOfClasses = cp.reader.readUint16()
	if !cp.reader.reserve(int64(i.NumberOfClasses), 8) {
		return
	}
	i.Classes = make([]*InnerClassInfo, i.NumberOfClasses)
	for j := range i.Classes {
		if cp.reader.Err() != nil {
			return
		}
		i.Classes[j] = &InnerClassInfo{
			InnerClassInfoIndex:   cp.reader.readUint16(),
			OuterClassInfoIndex:   cp.reader.readUint16(),
			InnerNameIndex:        cp.reader.readUint16(),
			InnerClassAccessFlags: cp.reader.readUint16(),
		}
	}
}

/*
	BootstrapMethods_attribute {
	    u2 attribute_name_index;
	    u4 attribute_length;
	    u2 num_bootstrap_methods;
	    {   u2 bootstrap_method_ref;
	        u2 num_bootstrap_arguments;
	        u2 bootstrap_arguments[num_bootstrap_arguments];
	    } bootstrap_methods[num_bootstrap_methods];
	}
*/
type BootstrapMethodsAttribute struct {
	AttributeNameIndex  uint16
	AttributeLength     uint32
	NumBootstrapMethods uint16
	BootstrapMethods    []*BootstrapMethod
}

func (r *BootstrapMethodsAttribute) readInfo(cp *ClassParser) {
	r.NumBootstrapMethods = cp.reader.readUint16()
	if !cp.reader.reserve(int64(r.NumBootstrapMethods), 4) {
		return
	}
	r.BootstrapMethods = make([]*BootstrapMethod, r.NumBootstrapMethods)
	for i := range r.BootstrapMethods {
		if cp.reader.Err() != nil {
			return
		}
		m := &BootstrapMethod{
			BootstrapMethodRef:    cp.reader.readUint16(),
			NumBootstrapArguments: cp.reader.readUint16(),
		}
		if err := cp.classObj.checkCPIndex(m.BootstrapMethodRef, false, "bootstrap_method_ref", CONSTANT_MethodHandle); err != nil && cp.reader.Err() == nil {
			cp.reader.fail(ParseCodeCPIndex, err.Error())
		}
		if !cp.reader.reserve(int64(m.NumBootstrapArguments), 2) {
			return
		}
		for j := 0; j < int(m.NumBootstrapArguments); j++ {
			arg := cp.reader.readUint16()
			m.BootstrapArguments = append(m.BootstrapArguments, arg)
		}
		r.BootstrapMethods[i] = m
	}
}

type BootstrapMethod struct {
	BootstrapMethodRef    uint16
	NumBootstrapArguments uint16
	BootstrapArguments    []uint16
}

// 没解析的属性
type UnparsedAttribute struct {
	Type   string
	Name   string
	Length uint32
	Info   []byte
}

func (self *UnparsedAttribute) readInfo(cp *ClassParser) {
	self.Info = cp.reader.readBytes(self.Length)
}

// 源文件属性
type SourceFileAttribute struct {
	Type                   string
	AttrLen                uint32
	SourceFileIndex        uint16
	SourceFileIndexVerbose string
}

/*
*
用于支持@Deprecated注解
*/
type DeprecatedAttribute struct {
	AttrLen uint32
	MarkerAttribute
}

/*
*
用来标记源文件中不存在的、由编译器生成的类成员，主要为了支持嵌套类（内部类）和嵌套接口
*/
type SyntheticAttribute struct {
	AttrLen uint32
	MarkerAttribute
}

/*
*
上面两个struct的父类，其中没有任何数据
*/
type MarkerAttribute struct {
	Type string
}

func (self *MarkerAttribute) readInfo(reader *ClassParser) {
	//read nothing
}

func (self *SourceFileAttribute) readInfo(cp *ClassParser) {
	self.SourceFileIndex = cp.reader.readUint16()
	if cp.reader.Err() != nil {
		return
	}
	if err := cp.classObj.checkCPIndex(self.SourceFileIndex, false, "sourcefile_index", CONSTANT_Utf8); err != nil {
		cp.reader.fail(ParseCodeCPIndex, err.Error())
	}
}

/*
*
存放方法的行号信息，是调试信息

	LINE_NUMBER_TABLE_ATTRIBUTE {
		u2 attribute_name_index;
		u4 attribute_length;
		u2 line_number_table_length;
		{
			u2 start_pc;
			u2 lint_number;
		} line_number_table[line_number_table_length];
	}
*/
type LineNumberTableAttribute struct {
	Type            string
	AttrLen         uint32
	LineNumberTable []*LineNumberTableEntry
}

type LineNumberTableEntry struct {
	StartPc    uint16
	LineNumber uint16
}

func (self *LineNumberTableAttribute) readInfo(cp *ClassParser) {
	lineNumberTableLength := cp.reader.readUint16()
	if !cp.reader.reserve(int64(lineNumberTableLength), 4) {
		return
	}
	if lineNumberTableLength == 0 {
		self.LineNumberTable = []*LineNumberTableEntry{}
		return
	}
	entries := make([]LineNumberTableEntry, lineNumberTableLength)
	self.LineNumberTable = make([]*LineNumberTableEntry, lineNumberTableLength)
	for i := range self.LineNumberTable {
		if cp.reader.Err() != nil {
			return
		}
		entries[i] = LineNumberTableEntry{
			StartPc:    cp.reader.readUint16(),
			LineNumber: cp.reader.readUint16(),
		}
		self.LineNumberTable[i] = &entries[i]
	}
}

/*
*

	CONSTANTVALUE_ATTRIBUTE {
		u2 attribute_name_index;
		u4 attribute_length;
		u2 constantvalue_index;
	}
*/
type ConstantValueAttribute struct {
	Type                      string
	AttrLen                   uint32
	ConstantValueIndex        uint16
	ConstantValueIndexVerbose string
}

func (self *ConstantValueAttribute) readInfo(cp *ClassParser) {
	self.ConstantValueIndex = cp.reader.readUint16()
	if cp.reader.Err() != nil {
		return
	}
	if err := cp.classObj.checkCPIndex(self.ConstantValueIndex, false, "constantvalue_index",
		CONSTANT_Integer, CONSTANT_Float, CONSTANT_Long, CONSTANT_Double, CONSTANT_String); err != nil {
		cp.reader.fail(ParseCodeCPIndex, err.Error())
	}
}

/*
*

	CODE_ATTRIBUTE {
		u2 attribute_name_index;
		u4 attribute_length;
		u2 max_stack; -> 操作数栈的最大深度
		u2 max_locals; -> 局部变量表大小
		u4 code_length;
		u1 Code[code_length];
		u2 exception_table_length;
		{
			u2 start_pc;
			u2 end_pc;
			u2 handle_pc;
			u2 catch_type;
		} exception_table[exception_table_length];
		u2 attributes_count;
		attribute_info Attributes[attributes_count]
	}
*/
type CodeAttribute struct {
	Type           string
	AttrLen        uint32
	MaxStack       uint16
	MaxLocals      uint16
	Code           []byte
	ExceptionTable []*ExceptionTableEntry
	Attributes     []AttributeInfo
}

/*
*
异常表
*/
type ExceptionTableEntry struct {
	StartPc   uint16
	EndPc     uint16
	HandlerPc uint16
	CatchType uint16
}
type ElementValuePairAttribute struct {
	Tag   uint8
	Name  string
	Value any
}
type AnnotationAttribute struct {
	TypeName          string
	ElementValuePairs []*ElementValuePairAttribute
}

/*
		RuntimeVisibleParameterAnnotations_attribute {
	    u2 attribute_name_index;
	    u4 attribute_length;
	    u1 num_parameters;
	    {   u2         num_annotations;
	        annotation annotations[num_annotations];
	    } parameter_annotations[num_parameters];
	}
*/
type RuntimeVisibleParameterAnnotationsAttribute struct {
	Type                 string
	AttrLen              uint32
	IsInvisible          bool
	NumParameters        uint8
	ParameterAnnotations [][]*AnnotationAttribute
	Info                 []byte
}

/*
	RuntimeInvisibleParameterAnnotations_attribute {
	    u2 attribute_name_index;
	    u4 attribute_length;
	    u1 num_parameters;
	    {   u2         num_annotations;
	        annotation annotations[num_annotations];
	    } parameter_annotations[num_parameters];
	}
*/
type RuntimeInvisibleParameterAnnotationsAttribute struct {
}

/*
	AnnotationDefault_attribute {
	    u2            attribute_name_index;
	    u4            attribute_length;
	    element_value default_value;
	}
*/
type AnnotationDefaultAttribute struct {
	AttrLen uint32
	// DefaultValue is the single element_value carrying this annotation element's default (the
	// `default <value>` clause). Without parsing it the decompiled @interface dropped every
	// `default`, so any use site that omitted such an element ("@GwtCompatible(emulated=true)")
	// failed to recompile ("annotation @X is missing a default value for the element 'serializable'").
	DefaultValue *ElementValuePairAttribute
	// Info is the raw attribute body, captured verbatim so re-marshaling stays byte-exact (this
	// attribute previously fell through to UnparsedAttribute, which round-tripped raw bytes).
	Info []byte
}

func (a *AnnotationDefaultAttribute) readInfo(cp *ClassParser) {
	before := cp.reader.data
	a.DefaultValue = ParseAnnotationElementValue(cp)
	consumed := len(before) - len(cp.reader.data)
	if consumed >= 0 && consumed <= len(before) {
		a.Info = before[:consumed]
	}
}

/*
	RuntimeVisibleTypeAnnotations_attribute {
	    u2 attribute_name_index;
	    u4 attribute_length;
	    u2 num_annotations;
	    type_annotation annotations[num_annotations];
	}
*/
type RuntimeVisibleTypeAnnotationsAttribute struct {
	RuntimeVisibleAnnotationsAttribute
}
type RuntimeVisibleAnnotationsAttribute struct {
	Type    string
	AttrLen uint32
	// IsInvisible records whether this attribute was actually a RuntimeInvisibleAnnotations
	// (RetentionPolicy.CLASS) entry. Both visible/invisible share the identical binary layout and
	// reuse this struct, but they MUST be re-marshalled under their own attribute-name index;
	// otherwise re-serializing a parsed class flips invisible annotations to visible (retention
	// silently widened, bytes diverge). See Bug AF.
	IsInvisible bool
	Annotations []*AnnotationAttribute
}
type EnumConstValue struct {
	TypeName  string
	ConstName string
}

func (r *RuntimeVisibleAnnotationsAttribute) readInfo(cp *ClassParser) {
	annotationsCount := cp.reader.readUint16()
	if !cp.reader.reserve(int64(annotationsCount), 4) {
		return
	}
	if annotationsCount == 0 {
		r.Annotations = []*AnnotationAttribute{}
		return
	}
	slab := make([]AnnotationAttribute, annotationsCount)
	r.Annotations = make([]*AnnotationAttribute, annotationsCount)
	for i := range r.Annotations {
		if cp.reader.Err() != nil {
			return
		}
		parseAnnotationInto(cp, &slab[i])
		r.Annotations[i] = &slab[i]
	}
}

func (self *CodeAttribute) readInfo(cp *ClassParser) {
	self.MaxStack = cp.reader.readUint16()
	self.MaxLocals = cp.reader.readUint16()
	codeLength := cp.reader.readUint32()
	self.Code = cp.reader.readBytes(codeLength)
	self.ExceptionTable = readExceptionTable(cp.reader)
	saved := cp.attrCtx
	cp.attrCtx = attrCtxCode
	self.Attributes = cp.readAttributes()
	cp.attrCtx = saved
	self.validateStatic(cp)
}

func readExceptionTable(reader *ClassReader) []*ExceptionTableEntry {
	exceptionTableLength := reader.readUint16()
	if !reader.reserve(int64(exceptionTableLength), 8) {
		return nil
	}
	if exceptionTableLength == 0 {
		return []*ExceptionTableEntry{}
	}
	slab := make([]ExceptionTableEntry, exceptionTableLength)
	exceptionTable := make([]*ExceptionTableEntry, exceptionTableLength)
	for i := range exceptionTable {
		if reader.Err() != nil {
			return nil
		}
		slab[i] = ExceptionTableEntry{
			StartPc:   reader.readUint16(),
			EndPc:     reader.readUint16(),
			HandlerPc: reader.readUint16(),
			CatchType: reader.readUint16(),
		}
		exceptionTable[i] = &slab[i]
	}
	return exceptionTable
}

func newAttributeInfo(attrName string, attrLen uint32) AttributeInfo {
	switch attrName {
	case "Code":
		return &CodeAttribute{AttrLen: attrLen}
	case "ConstantValue":
		return &ConstantValueAttribute{AttrLen: attrLen}
	case "Deprecated":
		return &DeprecatedAttribute{AttrLen: attrLen}
	case "PermittedSubclasses":
		return &PermittedSubclassesAttribute{}
	case "Exceptions":
		return &ExceptionsAttribute{AttrLen: attrLen}
	case "LineNumberTable":
		return &LineNumberTableAttribute{AttrLen: attrLen}
	//case "LocalVariableTable":
	//	return &LocalVariableTableAttribute{}
	case "SourceFile":
		return &SourceFileAttribute{AttrLen: attrLen}
	case "Synthetic":
		return &SyntheticAttribute{AttrLen: attrLen}
	case "RuntimeVisibleAnnotations":
		return &RuntimeVisibleAnnotationsAttribute{AttrLen: attrLen}
	case "RuntimeInvisibleAnnotations":
		// RuntimeInvisibleAnnotations has the same binary layout as RuntimeVisibleAnnotations;
		// reuse the same struct so invisible annotations (compiler-only, e.g. @Override, @Lazy)
		// are parsed without falling through to UnparsedAttribute. Flag it so re-marshalling writes
		// the correct attribute-name index back (see Bug AF).
		return &RuntimeVisibleAnnotationsAttribute{AttrLen: attrLen, IsInvisible: true}
	case "AnnotationDefault":
		// The default value of an annotation element (`boolean serializable() default false;`).
		// Parsing it lets the dumper re-emit the `default <value>` clause; without it the
		// @interface drops all defaults and use sites that omit the element no longer compile.
		return &AnnotationDefaultAttribute{AttrLen: attrLen}
	case "BootstrapMethods":
		return &BootstrapMethodsAttribute{AttributeLength: attrLen}
	case "InnerClasses":
		return &InnerClassesAttribute{AttrLen: attrLen}
	case "Signature":
		return &SignatureAttribute{AttrLen: attrLen}
	case "RuntimeVisibleParameterAnnotations":
		return &RuntimeVisibleParameterAnnotationsAttribute{AttrLen: attrLen}
	case "RuntimeInvisibleParameterAnnotations":
		return &RuntimeVisibleParameterAnnotationsAttribute{AttrLen: attrLen, IsInvisible: true}
	case "RuntimeVisibleTypeAnnotations":
		return &TypeAnnotationsAttribute{Name: attrName, AttrLen: attrLen}
	case "RuntimeInvisibleTypeAnnotations":
		return &TypeAnnotationsAttribute{Name: attrName, AttrLen: attrLen, IsInvisible: true}
	default:
		return &UnparsedAttribute{Name: attrName, Length: attrLen, Info: nil}

	}
}
