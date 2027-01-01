package javaclassparser

import (
	"fmt"
	"io/ioutil"
	"strings"
	"unicode/utf16"

	"github.com/yaklang/javajive/internal/codec"
	"github.com/yaklang/javajive/internal/utils"
	"github.com/yaklang/javajive/internal/workbudget"
)

type ClassObject struct {
	//魔数 class的魔术 -> 0xCAFEBABE
	Type                string
	Magic               uint32
	MinorVersion        uint16
	MajorVersion        uint16
	ConstantPool        []ConstantInfo
	ConstantPoolManager *ConstantPool
	AccessFlags         uint16
	AccessFlagsVerbose  []string
	AccessFlagsToCode   string
	ThisClass           uint16
	ThisClassVerbose    string
	SuperClass          uint16
	SuperClassVerbose   string
	Interfaces          []uint16
	InterfacesVerbose   []string
	Fields              []*MemberInfo
	Methods             []*MemberInfo
	Attributes          []AttributeInfo
	rawByteLen          int
}

func NewClassObject() *ClassObject {
	ins := &ClassObject{}
	ins.ConstantPoolManager = NewConstantPoolWithConstant(&ins.ConstantPool)
	return ins
}

//type CLassObjectJson struct {
//	Version      string        `json:"version"`
//	ConstantPool []interface{} `json:"constantPool"`
//	AccessFlags  uint16
//
//	ThisClass      string
//	SuperClass string
//	Interfaces     []string
//	Fields         []*MemberInfo
//	Methods        []*MemberInfo
//	Attributes     []AttributeInfo
//}

//	func (this *ClassObject) MarshalJSON() ([]byte, error) {
//		js := CLassObjectJson{
//			Version: fmt.Sprintf("%d.%d", this.MajorVersion, this.MinorVersion),
//		}
//		return json.MarshalIndent(js, "", " ")
//	}
func (this *ClassObject) Bytes() []byte {
	return _MarshalJavaClass(this, 1)
}
func (this *ClassObject) ToBytesByCustomStringChar(charLength int) []byte {
	return _MarshalJavaClass(this, charLength)
}
func (this *ClassObject) Json() (string, error) {
	s, err := _MarshalToJson(this)
	return string(s), err
}

func (this *ClassObject) Dump() (_ string, err error) {
	defer func() {
		if e := recover(); e != nil {
			err = utils.ErrorStack(e)
		}
	}()
	result, err := NewClassObjectDumper(this).DumpClass()
	if err != nil {
		return "", err
	}
	return result, nil
}

func (this *ClassObject) Bcel() (string, error) {
	bytes := this.Bytes()
	return bytes2bcel(bytes)
}

// 获取
func (this *ClassObject) GetClassName() string {
	name, err := this.getUtf8(this.ThisClass)
	if err != nil {
		return ""
	}
	return name
}
func (this *ClassObject) GetSupperClassName() string {
	name, err := this.getUtf8(this.SuperClass)
	if err != nil {
		return ""
	}
	return name
}
func (this *ClassObject) GetInterfacesName() []string {
	var names []string
	for _, interfaceIndex := range this.Interfaces {
		name, err := this.getUtf8(interfaceIndex)
		if err == nil {
			names = append(names, name)
		}
	}
	return names
}

// 查找
func (this *ClassObject) FindConstStringFromPool(v string) *ConstantUtf8Info {
	n := this.findUtf8IndexFromPool(v)
	if n == -1 {
		return nil
	}
	return this.ConstantPool[n].(*ConstantUtf8Info)
}
func (this *ClassObject) FindFields(v string) *MemberInfo {
	//this.Fields
	return nil
}
func (this *ClassObject) FindMethods(v string) *MemberInfo {
	return nil
}

// SetClassName 修改类名
func (this *ClassObject) SetClassName(name string) error {
	constantInfo, err := this.getConstantInfo(this.ThisClass)
	if err != nil {
		return err
	}

	classInfo, ok := constantInfo.(*ConstantClassInfo)
	if !ok {
		return utils.Errorf("index %d is not ConstantClassInfo", this.ThisClass)
	}
	oldName, ok := this.ConstantPool[classInfo.NameIndex-1].(*ConstantUtf8Info)
	if !ok {
		return utils.Errorf("index %d is not ConstantUtf8Info", this.ThisClass)
	}
	oldName.SetString(name)
	return nil
}

// SetSourceFileName 设置文件名
func (this *ClassObject) SetSourceFileName(name string) error {
	if !strings.HasSuffix(name, ".java") {
		name = name + ".java"
	}
	var index uint16
	for _, v := range this.Attributes {
		switch v.(type) {
		case *SourceFileAttribute:
			index = v.(*SourceFileAttribute).SourceFileIndex
		}
	}
	oldSourceFileName, ok := this.ConstantPool[index-1].(*ConstantUtf8Info)
	if !ok {
		return utils.Errorf("index %d is not ConstantUtf8Info", index)
	}
	oldSourceFileName.SetString(name)
	return nil
}

// SetMethodName 设置函数名
func (this *ClassObject) SetMethodName(old, name string) error {
	var index uint16
	for _, v := range this.Methods {
		constantInfo, err := this.getConstantInfo(v.NameIndex)
		if err != nil {
			return err
		}
		utf8Info, ok := constantInfo.(*ConstantUtf8Info)
		if !ok {
			return utils.Errorf("index %d is not ConstantUtf8Info", v.NameIndex)
		}
		if old == utf8Info.Value {
			index = v.NameIndex
		}
	}
	oldMethodName, ok := this.ConstantPool[index-1].(*ConstantUtf8Info)
	if !ok {
		return utils.Errorf("index %d is not ConstantUtf8Info", index)
	}
	oldMethodName.SetString(name)
	return nil
}

func (this *ClassObject) findUtf8IndexFromPool(v string) int {
	for i := 1; i < len(this.ConstantPool); i++ {
		s, ok := this.ConstantPool[i].(*ConstantUtf8Info)
		if ok {
			if s.Value == v {
				return i
			}
		}
	}
	return -1
}
func (this *ClassObject) getUtf8Units(index uint16) ([]uint16, error) {
	utf8Info, err := this.getConstantInfo(index)
	if err != nil {
		return nil, err
	}
	switch ret := utf8Info.(type) {
	case *ConstantUtf8Info:
		su := ret.semanticUnits()
		out := make([]uint16, len(su))
		copy(out, su)
		return out, nil
	case *ConstantStringInfo:
		return this.getUtf8Units(ret.StringIndex)
	default:
		s, err := this.getUtf8(index)
		if err != nil {
			return nil, err
		}
		return utf16.Encode([]rune(s)), nil
	}
}

// getUtf8String returns a lossless Utf8String for annotation 's' elements,
// reusing ConstantUtf8Info's already-decoded Units and Value without copying
// when they match (always true for freshly parsed classfiles).
func (this *ClassObject) getUtf8String(index uint16) (Utf8String, error) {
	utf8Info, err := this.getConstantInfo(index)
	if err != nil {
		return Utf8String{}, err
	}
	switch ret := utf8Info.(type) {
	case *ConstantUtf8Info:
		if ret.Units != nil && unitsMatchDisplay(ret.Units, ret.Value) {
			return Utf8String{Units: ret.Units, Value: ret.Value}, nil
		}
		return utf8StringFromUnits(ret.semanticUnits()), nil
	case *ConstantStringInfo:
		return this.getUtf8String(ret.StringIndex)
	default:
		s, err := this.getUtf8(index)
		if err != nil {
			return Utf8String{}, err
		}
		return Utf8String{Units: utf16.Encode([]rune(s)), Value: s}, nil
	}
}

func (this *ClassObject) getUtf8(index uint16) (string, error) {
	utf8Info, err := this.getConstantInfo(index)
	if err != nil {
		return "", err
	}
	switch ret := utf8Info.(type) {
	case *ConstantIntegerInfo:
	case *ConstantFloatInfo:
	case *ConstantLongInfo:
	case *ConstantDoubleInfo:
	case *ConstantUtf8Info:
		return ret.Value, nil
	case *ConstantStringInfo:
		return this.getUtf8(ret.StringIndex)
	case *ConstantClassInfo:
		return this.getUtf8(ret.NameIndex)
	case *ConstantModuleInfo:
		return this.getUtf8(ret.NameIndex)
	case *ConstantPackageInfo:
		return this.getUtf8(ret.NameIndex)
	case *ConstantFieldrefInfo:
		return this.getUtf8(ret.ClassIndex)
	case *ConstantMethodrefInfo:
		return this.getUtf8(ret.ClassIndex)
	case *ConstantInterfaceMethodrefInfo:
		return this.getUtf8(ret.ClassIndex)
	case *ConstantNameAndTypeInfo:
		return this.getUtf8(ret.NameIndex)
	case *ConstantMethodTypeInfo:
		return this.getUtf8(ret.DescriptorIndex)
	case *ConstantMethodHandleInfo:
	case *ConstantInvokeDynamicInfo:
	}
	return "", utils.Errorf("index %d is not utf8", index)
}
func (this *ClassObject) getConstantInfo(index uint16) (ConstantInfo, error) {
	if index == 0 {
		return nil, &ClassParseError{Code: ParseCodeCPIndex, Stage: "constant_pool", Field: "index", Msg: "CP index 0 is not a valid reference"}
	}
	i := int(index) - 1
	if i < 0 || i >= len(this.ConstantPool) {
		return nil, &ClassParseError{Code: ParseCodeCPIndex, Stage: "constant_pool", Field: "index", Msg: fmt.Sprintf("Invalid constant pool index %d", index)}
	}
	info := this.ConstantPool[i]
	if info == nil {
		return nil, &ClassParseError{Code: ParseCodeCPIndex, Stage: "constant_pool", Field: "index", Msg: fmt.Sprintf("CP index %d is an unusable long/double slot", index)}
	}
	return info, nil
}
func ParseFromBCEL(data string) (cf *ClassObject, err error) {
	bytes, err := Bcel2bytes(data)
	if err != nil {
		return nil, err
	}
	return Parse(bytes)
}
func ParseFromBase64(base string) (cf *ClassObject, err error) {
	bytes, err := codec.DecodeBase64(base)
	if err != nil {
		return nil, err
	}
	return Parse(bytes)
}
func ParseFromJson(jsonData string) (cf *ClassObject, err error) {
	return _UnmarshalToClassObject(jsonData)
}
func ParseFromFile(path string) (cf *ClassObject, err error) {
	bytes, err := ioutil.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(bytes)
}
func Parse(classData []byte) (cf *ClassObject, err error) {
	return ParseWithBudget(classData, nil)
}

// ParseWithBudget shares cancellation, input, read and allocation work with the
// enclosing decompile/archive request. Standalone Parse keeps legacy defaults.
func ParseWithBudget(classData []byte, work *workbudget.Budget) (cf *ClassObject, err error) {
	reader, err := NewClassReaderWithBudget(classData, work)
	if err != nil {
		return nil, err
	}
	return parseWithReader(reader)
}

func parseWithReader(reader *ClassReader) (cf *ClassObject, err error) {
	return parseWithFieldFlagOffsets(reader, nil)
}

func parseWithFieldFlagOffsets(reader *ClassReader, offsets map[*MemberInfo]int) (cf *ClassObject, err error) {
	return parseWithMetadataLayout(reader, offsets, nil)
}

func parseWithMetadataLayout(reader *ClassReader, offsets map[*MemberInfo]int, layout *compiledMetadataLayout) (cf *ClassObject, err error) {
	defer func() {
		if r := recover(); r != nil {
			var ok bool
			var e error
			e, ok = r.(error)
			if !ok {
				e = utils.Errorf("%v", r)
			}
			err = fmt.Errorf("parse class error: %w", e)
		}
	}()
	cp := &ClassParser{reader: reader, classObj: NewClassObject(), fieldFlagOffsets: offsets, metadataLayout: layout}
	obj, err := cp.Parse()
	if err != nil {
		return nil, err
	}
	if obj != nil {
		if reader != nil {
			obj.rawByteLen = len(reader.orig)
		}
		if err := obj.CheckUtf8UseSites(); err != nil {
			return nil, err
		}
		if err := obj.CheckConstantPoolLinks(); err != nil {
			return nil, err
		}
	}
	if err := reader.work.CheckContext(reader.context); err != nil {
		return nil, err
	}
	return obj, nil
}

func Decompile(i []byte) (string, error) {
	obj, err := Parse(i)
	if err != nil {
		return "", err
	}
	return obj.Dump()
}

// DumpWithResolver decompiles this class with enum constant-body cross-class folding enabled. When
// the class is an enum whose constants carry constant-specific bodies, javac compiles each body into
// a synthetic `Outer$N` subclass; `resolve` maps that subclass's binary internal name (slash form,
// e.g. "ev/EnumBody$1") to its class bytes so the body can be inlined back into the enum constant.
// A nil resolve is identical to Dump (folding OFF).
func (this *ClassObject) DumpWithResolver(resolve func(internalName string) ([]byte, bool)) (result string, err error) {
	defer func() {
		if e := recover(); e != nil {
			err = utils.ErrorStack(e)
		}
	}()
	d := NewClassObjectDumper(this)
	d.foldSiblingResolver = resolve
	return d.DumpClass()
}

// DecompileWithResolver parses then decompiles `i`, folding enum constant bodies via `resolve` (see
// ClassObject.DumpWithResolver). With resolve == nil it behaves exactly like Decompile.
func DecompileWithResolver(i []byte, resolve func(internalName string) ([]byte, bool)) (string, error) {
	obj, err := Parse(i)
	if err != nil {
		return "", err
	}
	return obj.DumpWithResolver(resolve)
}
