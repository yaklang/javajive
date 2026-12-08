package yserx

import (
	"fmt"
	"github.com/yaklang/javajive/internal/codec"
	"github.com/yaklang/javajive/internal/log"
	"github.com/yaklang/javajive/internal/mutf8"
	"github.com/yaklang/javajive/internal/utils"
	"io"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf16"
)

// https://docs.oracle.com/javase/7/docs/platform/serialization/spec/protocol.html
// https://docs.oracle.com/en/java/javase/17/docs/specs/serialization/protocol.html
// https://github.com/NickstaDB/SerializationDumper/blob/49dbece69f0b8230aaed4a0c50ca56fecc9376c0/src/nb/deser/SerializationDumper.java

// first class
const (
	TC_OBJECT         byte = 0x73 // s
	TC_CLASS          byte = 0x76 // v
	TC_ARRAY          byte = 0x75 // u
	TC_STRING         byte = 0x74 // t
	TC_LONGSTRING     byte = 0x7c // |
	TC_ENUM           byte = 0x7e // ~
	TC_CLASSDESC      byte = 0x72 // r
	TC_PROXYCLASSDESC byte = 0x7d // }
	TC_EXCEPTION      byte = 0x7b // { - ignore
	TC_RESET          byte = 0x79 // y - ignore
	TC_REFERENCE      byte = 0x71 // q
	TC_NULL           byte = 0x70 // p
	TC_BLOCKDATA      byte = 0x77 // w
	TC_BLOCKDATALONG  byte = 0x7a // z
	TC_ENDBLOCKDATA   byte = 0x78 // x
	TC_UNKNOWN        byte = 0    // 0x00
	X_CLASSDESC       byte = 0
	X_CLASSFIELD      byte = 0
	X_CLASSFIELDS     byte = 0
	X_CLASSDATA       byte = 0
	X_FIELDVALUE      byte = 0
)

func tcVerboseToByte(i string) byte {
	switch i {
	case "TC_OBJECT":
		return TC_OBJECT
	case "TC_CLASS":
		return TC_CLASS
	case "TC_ARRAY":
		return TC_ARRAY
	case "TC_STRING":
		return TC_STRING
	case "TC_LONGSTRING":
		return TC_LONGSTRING
	case "TC_ENUM":
		return TC_ENUM
	case "TC_CLASSDESC":
		return TC_CLASSDESC
	case "TC_PROXYCLASSDESC":
		return TC_PROXYCLASSDESC
	case "TC_EXCEPTION":
		return TC_EXCEPTION
	case "TC_RESET":
		return TC_RESET
	case "TC_REFERENCE":
		return TC_REFERENCE
	case "TC_NULL":
		return TC_NULL
	case "TC_BLOCKDATA":
		return TC_BLOCKDATA
	case "TC_BLOCKDATALONG":
		return TC_BLOCKDATALONG
	case "TC_ENDBLOCKDATA":
		return TC_ENDBLOCKDATA
	default:
		return TC_UNKNOWN
	}
}

func tcToVerbose(n byte) string {
	switch n {
	case TC_OBJECT:
		return `TC_OBJECT`
	case TC_CLASS:
		return `TC_CLASS`
	case TC_ARRAY:
		return `TC_ARRAY`
	case TC_STRING:
		return `TC_STRING`
	case TC_LONGSTRING:
		return `TC_LONGSTRING`
	case TC_ENUM:
		return `TC_ENUM`
	case TC_CLASSDESC:
		return `TC_CLASSDESC`
	case TC_PROXYCLASSDESC:
		return `TC_PROXYCLASSDESC`
	case TC_EXCEPTION:
		return `TC_EXCEPTION`
	case TC_RESET:
		return `TC_RESET`
	case TC_REFERENCE:
		return `TC_REFERENCE`
	case TC_NULL:
		return `TC_NULL`
	case TC_BLOCKDATA:
		return `TC_BLOCKDATA`
	case TC_BLOCKDATALONG:
		return `TC_BLOCKDATALONG`
	case TC_ENDBLOCKDATA:
		return `TC_ENDBLOCKDATA`
	}
	return fmt.Sprintf("TC_UNKNOWN(0x%02x)", n)
}

const (
	JT_BYTE   byte = 'B'
	JT_CHAR   byte = 'C'
	JT_DOUBLE byte = 'D'
	JT_FLOAT  byte = 'F'
	JT_INT    byte = 'I'
	JT_LONG   byte = 'J'
	JT_SHORT  byte = 'S'
	JT_BOOL   byte = 'Z'
	JT_ARRAY  byte = '['
	JT_OBJECT byte = 'L'
)

func jtToVerbose(r byte) string {
	switch r {
	case JT_BYTE:
		return "byte"
	case JT_OBJECT:
		return "object"
	case JT_DOUBLE:
		return "double"
	case JT_FLOAT:
		return "float"
	case JT_INT:
		return "int"
	case JT_LONG:
		return "long"
	case JT_SHORT:
		return "short"
	case JT_BOOL:
		return "boolean"
	case JT_ARRAY:
		return "array"
	case JT_CHAR:
		return "char"
	default:
		return "[N/A]"
	}
}

func clearTypedNil(v JavaSerializable, err error) (JavaSerializable, error) {
	if err != nil {
		return nil, err
	}
	return v, nil
}

/*******************
 * Read a classDesc from the data stream.
 *
 * Could be:
 *	TC_CLASSDESC		(0x72)
 *	TC_PROXYCLASSDESC	(0x7d)
 *	TC_NULL				(0x70)
 *	TC_REFERENCE		(0x71)
 ******************/
func (p *JavaSerializationParser) readClassDesc(r io.Reader) (JavaSerializable, error) {
	if err := p.enterDepth(); err != nil {
		return nil, err
	}
	defer p.leaveDepth()
	raw, err := ReadByte(r)
	if err != nil {
		if err == io.EOF {
			n := NewJavaNull()
			n.IsEmpty = true
			return n, nil
		}
		return nil, err
	}
	switch raw[0] {
	case TC_CLASSDESC:
		return clearTypedNil(p.readTC_CLASSDESC(r))
	case TC_PROXYCLASSDESC:
		return clearTypedNil(p.readTC_PROXYCLASSDESC(r))
	case TC_NULL:
		return clearTypedNil(p.readTC_NULL(r))
	case TC_REFERENCE:
		return clearTypedNil(p.readPrevObject(r))
	default:
		return nil, utils.Errorf("unsupported classDesc: %v", codec.EncodeToHex(raw))
	}
}

/*******************
 * Read a newClassDesc from the stream.
 *
 * Could be:
 *	TC_CLASSDESC		(0x72)
 *	TC_PROXYCLASSDESC	(0x7d)
 ******************/
func (p *JavaSerializationParser) readNewClassDesc(r io.Reader) (*JavaClassDesc, error) {
	raw, err := ReadByte(r)
	if err != nil {
		return nil, err
	}
	switch raw[0] {
	case TC_CLASSDESC:
		return p.readTC_CLASSDESC(r)
	case TC_PROXYCLASSDESC:
		return p.readTC_PROXYCLASSDESC(r)
	default:
		return nil, utils.Errorf("read new class desc failed")
	}
}

/*******************
 * Read a TC_PROXYCLASSDESC from the stream.
 *
 * TC_PROXYCLASSDESC	newHandle	proxyClassDescInfo
 ******************/
func (p *JavaSerializationParser) readTC_PROXYCLASSDESC(r io.Reader) (*JavaClassDesc, error) {
	g := &JavaClassDesc{}
	p.ClassDescriptions = append(p.ClassDescriptions, g)

	c := newJavaClassDetails()
	g.SetDetails(c)
	c.DynamicProxyClass = true

	p.increaseIndent()
	defer p.decreaseIndent()

	c.Handle = p.newHandler("->", "TC_PROXYCLASSDESC")
	p.ClassDetails[c.Handle] = c

	err := p.readProxyClassDescInfo(r, g)
	if err != nil {
		return nil, err
	}
	return g, nil
}

/*******************
 * Read a proxyClassDescInfo from the stream.
 *
 * (int)count	(utf)proxyInterfaceName[count]	classAnnotation		superClassDesc
 ******************/
func (p *JavaSerializationParser) readProxyClassDescInfo(r io.Reader, c *JavaClassDesc) error {
	ifCount, err := Read4ByteToInt(r)
	if err != nil {
		return err
	}
	if ifCount < 0 || ifCount > maxSerialCollectionLen {
		return utils.Errorf("TC_PROXYCLASSDESC invalid interface count %d", ifCount)
	}

	p.debug("Interface count - %v - 0x%v", ifCount, IntTo4Bytes(ifCount))
	p.increaseIndent()
	var interfaceNames []string
	for keyIndex := 0; keyIndex < ifCount; keyIndex++ {
		p.debug("%v", keyIndex)
		p.increaseIndent()
		str, err := p.readStringUTF(r)
		p.decreaseIndent()
		if err != nil {
			return err
		}

		interfaceNames = append(interfaceNames, str)
	}
	p.decreaseIndent()

	c.Detail.DynamicProxyClass = true
	c.Detail.DynamicProxyClassInterfaceCount = ifCount
	c.Detail.DynamicProxyClassInterfaceNames = interfaceNames

	err = p.readClassAnnotation(r, c)
	if err != nil {
		return err
	}

	newGroup, err := p.readSuperClassDesc(r)
	if err != nil {
		return err
	}
	if newGroup != nil {
		c.Detail.SuperClass = newGroup
		//RETRY:
		//	switch ret := newGroup.(type) {
		//	case *JavaReference:
		//		newGroup, _ = p.ClassDetails[ret.Handle]
		//		goto RETRY
		//	case *JavaClassDesc:
		//		c.AddSuperClassDetails(ret.Detail)
		//		c.AddSuperClassDetails(ret.superClasses...)
		//	case *JavaClassDetails:
		//		c.AddSuperClassDetails(ret)
		//	case *JavaNull:
		//		desc := &JavaClassDesc{}
		//		desc.SetDetails(&JavaClassDetails{IsNull: true})
		//		newGroup = desc
		//		goto RETRY
		//	default:
		//		panic(fmt.Sprintf("cannot use superClass type: %v ", reflect.TypeOf(newGroup)))
		//	}
	}
	return nil
}

/*******************
 * Read a superClassDesc from the stream.
 *
 * classDesc
 ******************/
func (p *JavaSerializationParser) readSuperClassDesc(r io.Reader) (JavaSerializable, error) {
	p.debug("superClassDesc")
	p.increaseIndent()
	defer p.decreaseIndent()
	return p.readClassDesc(r)
	//var err error
	//c.LastDetails.SuperClass, err = p.readClassDesc(r)
	//if err != nil {
	//	return err
	//}
	//return nil
}

func (p *JavaSerializationParser) readClassAnnotation(r io.Reader, c *JavaClassDesc) error {
	if err := p.enterDepth(); err != nil {
		return err
	}
	defer p.leaveDepth()

	p.debug("classAnnotations")
	p.increaseIndent()
	defer p.decreaseIndent()

	var contents []JavaSerializable
	for {
		data, err := p.readContentElement(r)
		if err != nil {
			return err
		}
		if _, ok := data.(*JavaEndBlockData); ok {
			p.debug("TC_ENDBLOCKDATA - 0x78")
			break
		}
		contents = append(contents, data)
	}
	if c.Detail.DynamicProxyClass {
		c.Detail.DynamicProxyAnnotation = contents
	} else {
		c.Detail.Annotations = contents
	}
	return nil
}

/*******************
 * Read a TC_CLASSDESC from the stream.
 *
 * TC_CLASSDESC		className	serialVersionUID	newHandle	classDescInfo
 ******************/
func (p *JavaSerializationParser) readTC_CLASSDESC(r io.Reader) (*JavaClassDesc, error) {
	groups := &JavaClassDesc{}
	p.ClassDescriptions = append(p.ClassDescriptions, groups)
	p.debug("TC_CLASSDESC - 0x%02x", TC_CLASSDESC)
	p.increaseIndent()
	defer p.decreaseIndent()

	c := newJavaClassDetails()

	// className
	p.debug("className")
	p.increaseIndent()
	className, err := p.readStringUTF(r)
	if err != nil {
		return nil, err
	}
	c.ClassName = className
	p.decreaseIndent()

	// read serial version
	verRaw, err := ReadBytesLength(r, 8)
	if err != nil {
		return nil, err
	}
	c.SerialVersion = verRaw
	p.debug("serialVersionUID - 0x%v", codec.EncodeToHex(c.SerialVersion))

	c.Handle = p.newHandler()
	p.ClassDetails[c.Handle] = c

	groups.SetDetails(c)
	err = p.readClassDescInfo(r, groups)
	if err != nil {
		return nil, err
	}

	return groups, nil
}

/*******************
 * Read a classDescInfo from the stream.
 *
 * classDescFlags	fields	classAnnotation	superClassDesc
 ******************/
func (p *JavaSerializationParser) readClassDescInfo(r io.Reader, c *JavaClassDesc) error {
	raw, err := ReadBytesLength(r, 1)
	if err != nil {
		return err
	}

	flag := raw[0]
	var features []string
	if c.Detail != nil {
		c.Detail.DescFlag = flag
		if c.Detail.Is_SC_WRITE_METHOD() {
			features = append(features, "SC_WRITE_METHOD")
		}
		if c.Detail.Is_SC_SERIALIZABLE() {
			features = append(features, "SC_SERIALIZABLE")
		}
		if c.Detail.Is_SC_EXTERNALIZABLE() {
			features = append(features, "SC_EXTERNALIZABLE")
		}
		if c.Detail.Is_SC_BLOCKDATA() {
			features = append(features, "SC_BLOCKDATA")
		}
	}

	p.debug("classDescFlags - 0x%02x - %v", flag, strings.Join(features, " | "))

	err = p.readFields(r, c)
	if err != nil {
		return err
	}

	err = p.readClassAnnotation(r, c)
	if err != nil {
		return err
	}
	result, err := p.readSuperClassDesc(r)
	if err != nil {
		return err
	}
	if result != nil {
		c.Detail.SuperClass = result
		//RETRY:
		//	switch ret := result.(type) {
		//	case *JavaReference:
		//		result, _ = p.ClassDetails[ret.Handle]
		//		goto RETRY
		//	case *JavaClassDesc:
		//		c.AddSuperClassDetails(ret.Detail)
		//		c.AddSuperClassDetails(ret.superClasses...)
		//	case *JavaClassDetails:
		//		c.AddSuperClassDetails(ret)
		//	case *JavaNull:
		//		desc := &JavaClassDesc{}
		//		desc.SetDetails(&JavaClassDetails{IsNull: true})
		//		result = desc
		//		goto RETRY
		//	default:
		//		panic(fmt.Sprintf("cannot use superClass type: %v ", reflect.TypeOf(result)))
		//	}
	}
	return nil
}

/*******************
 * Read a fields element from the stream.
 *
 * (short)count		fieldDesc[count]
 ******************/
func (p *JavaSerializationParser) readFields(r io.Reader, c *JavaClassDesc) error {
	if c.Detail == nil {
		return nil
	}
	i, err := Read2ByteToInt(r)
	if err != nil {
		return err
	}
	if i < 0 || i > maxSerialCollectionLen {
		return utils.Errorf("TC_CLASSDESC invalid field count %d", i)
	}
	p.debug("fieldCount: %v", i)

	c.Detail.Fields.FieldCount = i
	if i > 0 {
		p.debug("Fields")
		p.increaseIndent()
		defer p.decreaseIndent()

		for index := 0; index < i; index++ {
			p.debug("%v: ", index)
			p.increaseIndent()
			err := p.readFieldDesc(r, c)
			if err != nil {
				return err
			}
			p.decreaseIndent()
		}
	}
	return nil
}

/*******************
 * Read a fieldDesc from the stream.
 *
 * Could be either:
 *	prim_typecode	fieldName
 *	obj_typecode	fieldName	className1
 ******************/
func (p *JavaSerializationParser) readFieldDesc(r io.Reader, c *JavaClassDesc) error {
	if c.Detail == nil {
		return utils.Errorf("buffer class details failed")
	}

	raw, err := ReadBytesLength(r, 1)
	if err != nil {
		return err
	}
	field := &JavaClassField{}
	field.FieldType = raw[0]
	field.FieldTypeVerbose = jtToVerbose(raw[0])
	switch raw[0] {
	case JT_BYTE:
		p.debug("Byte - B - 0x%02x", raw[0])
	case JT_CHAR:
		p.debug("Char - C - 0x%02x", raw[0])
	case JT_DOUBLE:
		p.debug("Double - D - 0x%02x", raw[0])
	case JT_FLOAT:
		p.debug("Float - F - 0x%02x", raw[0])
	case JT_INT:
		p.debug("Int - I - 0x%02x", raw[0])
	case JT_LONG:
		p.debug("Long - L - 0x%02x", raw[0])
	case JT_SHORT:
		p.debug("Short - S - 0x%02x", raw[0])
	case JT_BOOL:
		p.debug("Boolean - Z - 0x%02x", raw[0])
	case JT_ARRAY:
		p.debug("Array - [ - 0x%02x", raw[0])
		//peeked, err := r.Peek(1)
		//if err != nil {
		//	return err
		//}
		//switch peeked[0] {
		//case JT_BYTE, JT_CHAR, JT_DOUBLE, JT_OBJECT,
		//	JT_FLOAT, JT_INT, JT_LONG, JT_SHORT, JT_BOOL:
		//
		//case JT_ARRAY:
		//	return utils.Errorf("[[ is not supported")
		//}
	case JT_OBJECT:
		p.debug("Object - L - 0x%02x", raw[0])
	default:
		return utils.Errorf("invalid type[%v]", utils.EscapeInvalidUTF8Byte(raw))
	}

	p.debug("fieldName")
	p.increaseIndent()
	field.Name, err = p.readStringUTF(r)
	if err != nil {
		return err
	}
	p.decreaseIndent()

	//log.Infof("read field: %v type: %v", field.Name, field.TypeVerbose)
	switch raw[0] {
	// https://github.com/NickstaDB/SerializationDumper/blob/49dbece69f0b8230aaed4a0c50ca56fecc9376c0/src/nb/deser/SerializationDumper.java#L834
	case JT_ARRAY:
		fallthrough
	case JT_OBJECT:
		p.debug("className1")
		p.increaseIndent()
		str, err := p.readStringObject(r)
		if err != nil {
			return utils.Errorf("read string/type failed: %s", err)
		}
		field.ClassName1 = str
		p.decreaseIndent()
	}
	c.Detail.Fields.Fields = append(c.Detail.Fields.Fields, field)

	return nil
}

/*******************
 * Read a TC_ARRAY from the stream.
 *
 * TC_ARRAY		classDesc	newHandle	(int)size	values[size]
 ******************/
func (p *JavaSerializationParser) readTC_ARRAY(r io.Reader) (*JavaArray, error) {
	if err := p.enterDepth(); err != nil {
		return nil, err
	}
	defer p.leaveDepth()
	p.debug("TC_ARRAY - 0x%02x", TC_ARRAY)
	p.increaseIndent()
	defer p.decreaseIndent()

	c, err := p.readClassDesc(r)
	if err != nil {
		return nil, err
	}

	handler := p.newHandler()
	p.ClassDetails[handler] = c

	arr := &JavaArray{
		Handle: handler,
	}
	arr.ClassDesc = c

	size, err := Read4ByteToInt(r)
	if err != nil {
		return nil, err
	}
	if size < 0 || size > maxSerialCollectionLen {
		return nil, utils.Errorf("TC_ARRAY invalid size %d", size)
	}

	p.debug("Array size - %v - 0x%v", size, codec.EncodeToHex(IntTo4Bytes(size)))
	arr.Size = size

	visitedHandles := map[uint64]bool{}
	for steps := 0; steps < maxSerialDepth; steps++ {
		switch ret := c.(type) {
		case *JavaClassDetails:
			desc := &JavaClassDesc{}
			desc.SetDetails(ret)
			c = desc
		case *JavaClassDesc:
			if ret == nil || ret.Detail == nil || len(ret.Detail.ClassName) < 2 {
				return nil, utils.Error("TC_ARRAY className invalid or too short")
			}
			elemType := ret.Detail.ClassName[1]
			p.debug("Values")
			p.increaseIndent()
			defer p.decreaseIndent()

			for i := 0; i < size; i++ {
				p.debug("Index %v:", i)
				p.increaseIndent()
				value, err := p.readFieldValue(r, elemType)
				p.decreaseIndent()

				if err != nil {
					return nil, err
				}
				arr.Values = append(arr.Values, value)
			}
			arr.fixBytescode()
			return arr, nil
		case *JavaReference:
			if visitedHandles[ret.Handle] {
				return nil, utils.Errorf("TC_ARRAY cyclic TC_REFERENCE handle 0x%x", ret.Handle)
			}
			visitedHandles[ret.Handle] = true
			next, ok := p.ClassDetails[ret.Handle]
			if !ok || next == nil {
				return nil, utils.Errorf("TC_ARRAY unresolved TC_REFERENCE handle 0x%x", ret.Handle)
			}
			c = next
		default:
			return nil, utils.Errorf("TC_ARRAY cannot support classDesc type: %v", reflect.TypeOf(c))
		}
	}
	return nil, utils.Errorf("TC_ARRAY reference resolution exceeded depth limit %d", maxSerialDepth)
}

/*******************
 * Read a field value based on the type code.
 *
 * @param typeCode The field type code.
 ******************/
func (p *JavaSerializationParser) readFieldValue(r io.Reader, t byte) (*JavaFieldValue, error) {
	v := &JavaFieldValue{
		FieldType: t, FieldTypeVerbose: jtToVerbose(t),
	}
	var err error
	switch t {
	case JT_BYTE:
		v.Bytes, err = ReadBytesLengthInt(r, 1)
		if err != nil {
			return nil, err
		}
		p.ShowByte(v.Bytes)
		return v, nil
	case JT_BOOL: // 1
		v.Bytes, err = ReadBytesLengthInt(r, 1)
		if err != nil {
			return nil, err
		}
		p.ShowBool(v.Bytes)
		return v, nil
	case JT_SHORT:
		v.Bytes, err = ReadBytesLengthInt(r, 2)
		if err != nil {
			return nil, err
		}
		p.ShowShort(v.Bytes)
		return v, nil
	case JT_CHAR: // 2
		v.Bytes, err = ReadBytesLengthInt(r, 2)
		if err != nil {
			return nil, err
		}
		p.ShowChar(v.Bytes)
		return v, nil
	case JT_FLOAT:
		v.Bytes, err = ReadBytesLengthInt(r, 4)
		if err != nil {
			return nil, err
		}
		p.ShowFloat(v.Bytes)
		return v, nil
	case JT_INT:
		v.Bytes, err = ReadBytesLengthInt(r, 4)
		if err != nil {
			return nil, err
		}
		p.ShowInt(v.Bytes)
		return v, nil
	case JT_DOUBLE:
		v.Bytes, err = ReadBytesLengthInt(r, 8)
		if err != nil {
			return nil, err
		}
		p.ShowDouble(v.Bytes)
		return v, nil
	case JT_LONG:
		v.Bytes, err = ReadBytesLengthInt(r, 8)
		if err != nil {
			return nil, err
		}
		p.ShowLong(v.Bytes)
		return v, nil
	case JT_ARRAY:
		v.Object, err = p.readArrayField(r)
		if err != nil {
			return nil, err
		}
		return v, nil
	case JT_OBJECT:
		v.Object, err = p.readObjectField(r)
		if err != nil {
			return nil, err
		}
		return v, nil
	}
	return nil, utils.Errorf("failed for fieldtype %v", codec.EncodeToHex(t))
}

func (p *JavaSerializationParser) readTC_NULL(r io.Reader) (*JavaNull, error) {
	p.debug("TC_NULL - 0x%02x", TC_NULL)
	return &JavaNull{}, nil
}

func (p *JavaSerializationParser) readStringObject(r io.Reader) (JavaSerializable, error) {
	raw, err := ReadByte(r)
	if err != nil {
		return nil, err
	}
	switch raw[0] {
	case TC_STRING:
		return clearTypedNil(p.readTC_STRING(r))
	case TC_LONGSTRING:
		return clearTypedNil(p.readTC_LONGSTRING(r))
	case TC_REFERENCE:
		return clearTypedNil(p.readPrevObject(r))
	default:
		return nil, utils.Errorf("String object should be TC_STRING/LONGSTRING/REFERENCE, but got: %v", tcToVerbose(raw[0]))
	}
}

/*******************
 * Read a newString element from the stream.
 *
 * Could be:
 *	TC_STRING		(0x74)
 *	TC_LONGSTRING	(0x7c)
 ******************/
func (p *JavaSerializationParser) readNewString(r io.Reader) (*JavaString, error) {
	raw, err := ReadByte(r)
	if err != nil {
		return nil, err
	}
	switch raw[0] {
	case TC_STRING:
		return p.readTC_STRING(r)
	case TC_LONGSTRING:
		return p.readTC_LONGSTRING(r)
	//case TC_REFERENCE:
	//	data, err := p.readPrevObject(r)
	//	if err != nil {
	//		return nil, utils.Errorf("prev object failed: %s", err)
	//	}
	//	return &JavaString{
	//		IsReference:    true,
	//		ReferenceValue: data,
	//	}, nil
	default:
		return nil, utils.Errorf("invalid new string... %v", codec.EncodeToHex(raw[0]))
	}
}

// TC_REF
func (p *JavaSerializationParser) readPrevObject(r io.Reader) (*JavaReference, error) {
	p.debug("TC_REFERENCE - 0x%02x", TC_REFERENCE)
	p.increaseIndent()
	defer p.decreaseIndent()

	handle, err := Read4ByteToUint64(r)
	if err != nil {
		return nil, err
	}
	p.debug("Handle - 0x%v", codec.EncodeToHex(Uint64To4Bytes(handle)))
	return &JavaReference{Value: Uint64To4Bytes(handle), Handle: handle}, nil
}

// decodeMUTF8String decodes JVM Modified UTF-8 wire bytes into a clean Go
// (standard UTF-8) string. The bool is false when the bytes are not valid
// MUTF-8, in which case callers should use a permissive fallback.
func decodeMUTF8String(wire []byte) (string, bool) {
	units, err := mutf8.Decode(wire)
	if err != nil {
		return "", false
	}
	return string(utf16.Decode(units)), true
}

func (p *JavaSerializationParser) readTC_STRING(r io.Reader) (*JavaString, error) {
	p.debug("TC_STRING - 0x%02x", TC_STRING)
	p.increaseIndent()
	defer p.decreaseIndent()

	handler := p.newHandler()
	stringLen, err := Read2ByteToInt(r)
	if err != nil {
		return nil, err
	}
	wire, err := ReadBytesLength(r, uint64(stringLen))
	if err != nil {
		return nil, err
	}

	obj := &JavaString{IsLong: false, Size: uint64(len(wire))}
	if value, ok := decodeMUTF8String(wire); ok {
		// Keep the exact MUTF-8 wire bytes so re-marshaling is lossless,
		// including for NUL and supplementary/surrogate content.
		obj.Raw = wire
		obj.Value = value
	} else {
		// Legacy / non-MUTF-8 bytes (overlong UTF-8, truncated input, ...)
		// retain the historical normalization behavior.
		simplified, err := utils.SimplifyUtf8(wire)
		if err != nil {
			return nil, err
		}
		obj.Raw = simplified
		obj.Value = string(simplified)
		obj.Size = uint64(len(simplified))
	}
	p.debug("Length - %v", stringLen)
	p.debug("Value  - %v", strconv.Quote(obj.Value))
	p.ClassDetails[handler] = obj
	return obj, nil
}

func (p *JavaSerializationParser) readTC_LONGSTRING(r io.Reader) (*JavaString, error) {
	p.debug("TC_LONGSTRING - 0x%v", codec.EncodeToHex(TC_LONGSTRING))
	p.increaseIndent()
	defer p.decreaseIndent()

	handler := p.newHandler()
	stringLen, err := Read8BytesToUint64(r)
	if err != nil {
		return nil, err
	}
	wire, err := ReadBytesLength(r, stringLen)
	if err != nil {
		return nil, err
	}

	obj := &JavaString{
		IsLong: true,
		Size:   uint64(len(wire)),
		Raw:    wire,
	}
	if value, ok := decodeMUTF8String(wire); ok {
		obj.Value = value
	} else {
		// Preserve the historical permissive behavior for long strings that
		// are not valid MUTF-8.
		obj.Value = string(wire)
	}
	p.ClassDetails[handler] = obj
	return obj, nil
}

/*******************
 * Read a UTF string from the stream.
 *
 * (short: 2 byte)length	contents
 ******************/
func (p *JavaSerializationParser) readStringUTF(r io.Reader) (string, error) {
	stringLen, err := Read2ByteToInt(r)
	if err != nil {
		return "", err
	}

	raw, err := ReadBytesLength(r, uint64(stringLen))
	if err != nil {
		return "", err
	}
	value, ok := decodeMUTF8String(raw)
	if !ok {
		simplified, err := utils.SimplifyUtf8(raw)
		if err != nil {
			return "", err
		}
		value = string(simplified)
	}
	p.debug("Length - %v", stringLen)
	p.debug("Value  - %v", strconv.Quote(value))
	// https://github.com/NickstaDB/SerializationDumper/blob/49dbece69f0b8230aaed4a0c50ca56fecc9376c0/src/nb/deser/SerializationDumper.java#L1295
	return value, nil
}

/*******************
 * Read a content element from the data stream.
 *
 * Could be any of:
 *	TC_OBJECT			(0x73)
 *	TC_CLASS			(0x76)
 *	TC_ARRAY			(0x75)
 *	TC_STRING			(0x74)
 *	TC_LONGSTRING		(0x7c)
 *	TC_ENUM				(0x7e)
 *	TC_CLASSDESC		(0x72)
 *	TC_PROXYCLASSDESC	(0x7d)
 *	TC_REFERENCE		(0x71)
 *	TC_NULL				(0x70)
 *	TC_EXCEPTION		(0x7b)
 *	TC_RESET			(0x79)
 *	TC_BLOCKDATA		(0x77)
 *	TC_BLOCKDATALONG	(0x7a)
 ******************/
func (p *JavaSerializationParser) readContentElement(r io.Reader) (value JavaSerializable, err error) {
	if err := p.enterDepth(); err != nil {
		return nil, err
	}
	defer p.leaveDepth()
	raw, err := ReadByte(r)
	if err != nil {
		return nil, err
	}

	// EOF is a clean boundary only before a tag has been consumed. In
	// particular, an incomplete first annotation element is not an empty one.
	defer func() {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
	}()

	//log.Infof("start to handle: %v", tcToVerbose(raw[0]))
	switch raw[0] {
	case TC_STRING:
		return clearTypedNil(p.readTC_STRING(r))
	case TC_LONGSTRING:
		return clearTypedNil(p.readTC_LONGSTRING(r))
	case TC_NULL: // done
		return clearTypedNil(p.readTC_NULL(r))
	case TC_OBJECT:
		return clearTypedNil(p.readNewObject(r))
	case TC_CLASS:
		return clearTypedNil(p.readNewClass(r))
	case TC_ARRAY:
		return clearTypedNil(p.readTC_ARRAY(r))
	case TC_ENUM:
		return clearTypedNil(p.readTC_ENUM(r))
	case TC_CLASSDESC:
		return clearTypedNil(p.readTC_CLASSDESC(r))
	case TC_PROXYCLASSDESC:
		return clearTypedNil(p.readTC_PROXYCLASSDESC(r))
	case TC_REFERENCE: // done
		return clearTypedNil(p.readPrevObject(r))
	case TC_BLOCKDATA:
		return clearTypedNil(p.readBlockData(r))
	case TC_BLOCKDATALONG:
		return clearTypedNil(p.readLongBlockData(r))
	case TC_ENDBLOCKDATA:
		return &JavaEndBlockData{}, nil
	}
	return nil, utils.Errorf("error for read 0x%v", codec.EncodeToHex(raw))
}

/*******************
 * Read an enum element from the data stream.
 *
 * TC_ENUM		classDesc	newHandle	enumConstantName
 ******************/
func (p *JavaSerializationParser) readTC_ENUM(r io.Reader) (*JavaEnumDesc, error) {
	d := &JavaEnumDesc{}
	classDesc, err := p.readClassDesc(r)
	if err != nil {
		return nil, err
	}
	d.Handle = p.newHandler()
	p.ClassDetails[d.Handle] = d

	d.TypeClassDesc = classDesc
	d.ConstantName, err = p.readStringObject(r)
	if err != nil {
		return nil, err
	}
	return d, nil
}

/*******************
 * Read an object element from the data stream.
 *
 * TC_OBJECT	classDesc	newHandle	classdata[]
 ******************/
func (p *JavaSerializationParser) readNewObject(r io.Reader) (*JavaObject, error) {
	if err := p.enterDepth(); err != nil {
		return nil, err
	}
	defer p.leaveDepth()
	p.debug("TC_OBJECT - 0x%02x", TC_OBJECT)
	p.increaseIndent()
	defer p.decreaseIndent()

	obj := &JavaObject{}
	c, err := p.readClassDesc(r)
	if err != nil {
		return nil, err
	}

	obj.Handle = p.newHandler()
	p.ClassDetails[obj.Handle] = obj
	obj.Class = c

	visitedHandles := map[uint64]bool{}
	for steps := 0; steps < maxSerialDepth; steps++ {
		switch ret := c.(type) {
		case *JavaClassDesc:
			values, err := p.readClassData(r, ret)
			if err != nil {
				return nil, err
			}
			obj.ClassData = values
			return obj, nil
		case *JavaReference:
			if visitedHandles[ret.Handle] {
				return nil, utils.Errorf("TC_OBJECT cyclic TC_REFERENCE handle 0x%x", ret.Handle)
			}
			visitedHandles[ret.Handle] = true
			next, ok := p.ClassDetails[ret.Handle]
			if !ok || next == nil {
				return nil, utils.Errorf("TC_OBJECT unresolved TC_REFERENCE handle 0x%x", ret.Handle)
			}
			c = next
		case *JavaClassDetails:
			desc := &JavaClassDesc{}
			desc.SetDetails(ret)
			c = desc
		default:
			return nil, utils.Errorf("object classDesc type: %v is not supported", reflect.TypeOf(ret))
		}
	}
	return nil, utils.Errorf("TC_OBJECT reference resolution exceeded depth limit %d", maxSerialDepth)
}

/*******************
 * Read classdata from the stream.
 *
 * Consists of data for each class making up the object starting with the
 * most super class first. The length and type of data depends on the
 * classDescFlags and field descriptions.
 ******************/
func (p *JavaSerializationParser) readClassData(r io.Reader, c *JavaClassDesc) ([]JavaSerializable, error) {
	if c == nil || c.Detail == nil {
		return nil, utils.Error("classdata requires non-nil classDesc detail")
	}
	p.debug("classdata")
	p.increaseIndent()
	defer p.decreaseIndent()

	// 从 super class 开始
	var classDataArray []JavaSerializable
	targets := []*JavaClassDetails{c.Detail}
	visitedDetails := map[*JavaClassDetails]bool{c.Detail: true}
	var temp = c.Detail
	for {
		if temp == nil || temp.SuperClass == nil {
			break
		}
		if len(targets) >= maxSerialSuperChain {
			return nil, utils.Errorf("superClass chain exceeds limit %d", maxSerialSuperChain)
		}
		var tempSuperClass = temp.SuperClass
		visitedRef := map[uint64]bool{}
		var nextDetail *JavaClassDetails
		resolved := false
		for steps := 0; steps < maxSerialDepth; steps++ {
			switch ret := tempSuperClass.(type) {
			case *JavaReference:
				if visitedRef[ret.Handle] {
					return nil, utils.Errorf("cyclic superClass TC_REFERENCE handle 0x%x", ret.Handle)
				}
				visitedRef[ret.Handle] = true
				newGroup, ok := p.ClassDetails[ret.Handle]
				if !ok || newGroup == nil {
					return nil, utils.Errorf("cannot found classDetails by TC_REFERENCE")
				}
				if superClass, ok := newGroup.(*JavaClassDetails); ok {
					nextDetail = superClass
					resolved = true
				} else {
					tempSuperClass = newGroup
				}
			case *JavaClassDesc:
				nextDetail = ret.Detail
				resolved = true
			case *JavaClassDetails:
				nextDetail = ret
				resolved = true
			case *JavaNull:
				nextDetail = &JavaClassDetails{IsNull: true}
				resolved = true
			default:
				return nil, utils.Errorf("cannot handle superClass type: %v", reflect.TypeOf(ret))
			}
			if resolved {
				break
			}
		}
		if !resolved {
			return nil, utils.Errorf("superClass TC_REFERENCE resolution exceeded depth limit %d", maxSerialDepth)
		}
		if nextDetail == nil {
			break
		}
		if !nextDetail.IsNull {
			if visitedDetails[nextDetail] {
				return nil, utils.Errorf("cyclic superClass hierarchy detected at %q", nextDetail.ClassName)
			}
			visitedDetails[nextDetail] = true
		}
		temp = nextDetail
		targets = append(targets, nextDetail)
	}
	for i := len(targets) - 1; i >= 0; i-- {
		details := targets[i]
		if details == nil {
			continue
		}
		arr := &JavaClassData{}
		classDataArray = append(classDataArray, arr)

		if details.DynamicProxyClass {
			p.debug("<dynamic proxy class>")
		} else {
			if details.ClassName != "" {
				p.debug("%v - [%v/%v]", details.ClassName, i, len(targets))
			}
		}
		p.increaseIndent()

		advertisedAnnotation := (details.Is_SC_WRITE_METHOD() && details.Is_SC_SERIALIZABLE()) || (details.Is_SC_EXTERNALIZABLE() && details.Is_SC_BLOCKDATA())
		readDefaultFields := details.Is_SC_SERIALIZABLE()
		if readDefaultFields && details.Is_SC_WRITE_METHOD() && p.options.WriteObjectLayout != nil {
			switch layout := p.options.WriteObjectLayout(details); layout {
			case DefaultFieldsThenAnnotation:
			case AnnotationOnly:
				readDefaultFields = false
			default:
				return nil, utils.Errorf("unsupported writeObject layout %d for %q", layout, details.ClassName)
			}
		}
		if readDefaultFields && details.Fields != nil {
			p.debug("values")
			p.increaseIndent()
			for _, f := range details.Fields.Fields {
				if f == nil {
					continue
				}
				value, err := p.readClassDataField(r, f)
				if err != nil {
					return nil, err
				}
				arr.Fields = append(arr.Fields, value)
			}
			p.decreaseIndent()
		}

		// Only advertised custom data belongs to this class slot. A following
		// block may instead be top-level data or bytes of a subclass field.
		if advertisedAnnotation {
			p.debug("objectAnnotation")
			p.increaseIndent()

			isEmptyBlockData := false
			for {
				value, err := p.readContentElement(r)
				if err != nil {
					if err == io.EOF {
						// Preserve the legacy omitted-empty annotation at EOF,
						// but never accept a started block without its terminator.
						if len(arr.BlockData) == 0 {
							isEmptyBlockData = true
							break
						}
						return nil, io.ErrUnexpectedEOF
					}
					log.Errorf("read byte failed: %s", err)
					return nil, err
				}

				if _, ok := value.(*JavaEndBlockData); ok {
					p.debug("TC_ENDBLOCKDATA - 0x%02x", TC_ENDBLOCKDATA)
					break
				}
				arr.BlockData = append(arr.BlockData, value)
				//data = append(data, value)
				//haveBlockData = true
			}
			arr.BlockData = append(arr.BlockData, &JavaEndBlockData{IsEmpty: isEmptyBlockData})
			p.decreaseIndent()
		}

		p.decreaseIndent()
	}

	return classDataArray, nil
}

func (p *JavaSerializationParser) readClassDataField(r io.Reader, f *JavaClassField) (*JavaFieldValue, error) {

	p.debug(f.Name)
	p.increaseIndent()
	defer p.decreaseIndent()
	return p.readFieldValue(r, f.FieldType)
}

func (p *JavaSerializationParser) readNewClass(r io.Reader) (*JavaClass, error) {
	p.debug("TC_CLASS - 0x%02x", TC_CLASS)
	p.increaseIndent()

	cl := &JavaClass{}
	d, err := p.readClassDesc(r)
	if err != nil {
		return nil, err
	}
	cl.Desc = d

	p.decreaseIndent()
	// newHandle
	cl.Handle = p.newHandler(" -> TC_CLASS")
	p.ClassDetails[cl.Handle] = cl
	return cl, nil
}

/*
******************
  - Read a blockdatashort element from the stream.
    *
  - TC_BLOCKDATA		(unsigned byte)size		contents
*/
func (p *JavaSerializationParser) readBlockData(r io.Reader) (*JavaBlockData, error) {
	l, err := ReadByteToInt(r)
	if err != nil {
		return nil, err
	}

	raw, err := ReadBytesLengthInt(r, l)
	if err != nil {
		return nil, err
	}
	return &JavaBlockData{IsLong: false, Size: uint64(l), Contents: raw}, nil
}

/*******************
 * Read a blockdatalong element from the stream.
 *
 * TC_BLOCKDATALONG		(int)size	contents
 ******************/
func (p *JavaSerializationParser) readLongBlockData(r io.Reader) (*JavaBlockData, error) {
	l, err := Read4ByteToInt(r)
	if err != nil {
		return nil, err
	}

	raw, err := ReadBytesLengthInt(r, l)
	if err != nil {
		return nil, err
	}
	return &JavaBlockData{
		IsLong:   true,
		Size:     uint64(l),
		Contents: raw,
	}, nil
}

/*******************
 * Read an array field.
 ******************/
func (p *JavaSerializationParser) readArrayField(r io.Reader) (JavaSerializable, error) {
	if err := p.enterDepth(); err != nil {
		return nil, err
	}
	defer p.leaveDepth()
	raw, err := ReadByte(r)
	if err != nil {
		return nil, err
	}

	p.debug("(array)")
	p.increaseIndent()
	defer p.decreaseIndent()

	switch raw[0] {
	case TC_NULL:
		return clearTypedNil(p.readTC_NULL(r))
	case TC_ARRAY:
		return clearTypedNil(p.readTC_ARRAY(r))
	case TC_REFERENCE:
		return clearTypedNil(p.readPrevObject(r))
	}
	return nil, utils.Errorf("unexpected array fieldtype: %v", codec.EncodeToHex(raw))
}

/*******************
 * Read an object field.
 ******************/
func (p *JavaSerializationParser) readObjectField(r io.Reader) (JavaSerializable, error) {
	if err := p.enterDepth(); err != nil {
		return nil, err
	}
	defer p.leaveDepth()
	p.debug("(object)")
	p.increaseIndent()
	defer p.decreaseIndent()

	raw, err := ReadByte(r)
	if err != nil {
		return nil, err
	}

	switch raw[0] {
	case TC_OBJECT:
		return clearTypedNil(p.readNewObject(r))
	case TC_REFERENCE:
		return clearTypedNil(p.readPrevObject(r))
	case TC_NULL:
		return clearTypedNil(p.readTC_NULL(r))
	case TC_STRING:
		return clearTypedNil(p.readTC_STRING(r))
	case TC_LONGSTRING:
		return clearTypedNil(p.readTC_LONGSTRING(r))
	case TC_CLASS:
		return clearTypedNil(p.readNewClass(r))
	case TC_ARRAY:
		return clearTypedNil(p.readTC_ARRAY(r))
	case TC_ENUM:
		return clearTypedNil(p.readTC_ENUM(r))
	default:
		return nil, utils.Errorf("unexpected object field value: 0x%v", codec.EncodeToHex(raw))
	}
}

func (p *JavaSerializationParser) newHandler(extra ...string) uint64 {
	originValue := p._Handler
	p.debug("newHandle 0x%v %v", codec.EncodeToHex(Uint64To4Bytes(originValue)), strings.Join(extra, " "))
	p._Handler++
	return originValue
}
