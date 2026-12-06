package yserx

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"github.com/yaklang/javajive/internal/codec"
	"github.com/yaklang/javajive/internal/log"
	"github.com/yaklang/javajive/internal/utils"
	"io"
	"math"
	"reflect"
	"strconv"
	"strings"
)

func addPrefixToLine(r string, indent int) string {
	var lines []string
	for _, line := range utils.ParseStringToLines(r) {
		lines = append(lines, strings.Repeat(INDENT, indent)+line)
	}
	return strings.Join(lines, "\n") + "\n"
}

// ToJson 将解析得到的 Java 序列化对象转换为可读的 JSON 字节数组
// 在 yak 中通过 java.ToJson 调用，便于查看序列化对象的内部结构
// 参数:
//   - i: 已解析的 Java 序列化对象(或其切片)
//
// 返回值:
//   - JSON 字节数组
//   - 错误信息，失败时非 nil
//
// Example:
// ```
// s = java.NewJavaString("hello")
// b = java.MarshalJavaObjects(s)
// objs = java.ParseJavaObjectStream(b)~
// j = java.ToJson(objs)~
// assert len(j) > 0, "json output should not be empty"
// ```
func ToJson(i interface{}) ([]byte, error) {
	return json.MarshalIndent(i, "", "  ")
}

func marshalString(str string, l int) []byte {
	byts := utils.Utf8EncodeBySpecificLength([]byte(str), l)
	return append(IntTo2Bytes(len(byts)), byts...)
}

// utils method
func ReadBytesLength(r io.Reader, length uint64) ([]byte, error) {
	if length == 0 {
		return []byte{}, nil
	}
	if length > maxSerialElementBytes {
		return nil, utils.Errorf("yserx readBytes length %d exceeds safety limit %d", length, maxSerialElementBytes)
	}
	const directAllocCap = 64 << 10
	if length <= directAllocCap {
		buf := make([]byte, int(length))
		n, err := io.ReadFull(r, buf)
		if err != nil {
			return buf[:n], err
		}
		return buf, nil
	}
	// Stream larger declared lengths in bounded chunks so a truncated malicious
	// header cannot trigger an upfront multi-megabyte allocation.
	var out bytes.Buffer
	out.Grow(directAllocCap)
	n, err := io.Copy(&out, io.LimitReader(r, int64(length)))
	if err != nil {
		return out.Bytes(), err
	}
	if uint64(n) < length {
		return out.Bytes(), io.ErrUnexpectedEOF
	}
	return out.Bytes(), nil
}

func ReadBytesLengthInt(r io.Reader, length int) ([]byte, error) {
	if length < 0 {
		return nil, utils.Errorf("yserx readBytes negative length %d", length)
	}
	return ReadBytesLength(r, uint64(length))
}

func Read2ByteToInt(r io.Reader) (int, error) {
	raw, err := ReadBytesLength(r, 2)
	if err != nil {
		return 0, utils.Errorf("read bytes length failed: %s", err)
	}
	return int(binary.BigEndian.Uint16(raw)), nil
}

func ReadByteToInt(r io.Reader) (int, error) {
	raw, err := ReadBytesLength(r, 1)
	if err != nil {
		return 0, utils.Errorf("read bytes length failed: %s", err)
	}
	return int(raw[0]), nil
}

func Read4ByteToInt(r io.Reader) (int, error) {
	i, err := Read4ByteToUint64(r)
	if err != nil {
		return 0, err
	}
	return int(int32(uint32(i))), nil
}
func ReadByte(r io.Reader) ([]byte, error) {
	raw := make([]byte, 1)
	n, err := io.ReadFull(r, raw)
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, utils.Errorf("read class desc failed")
	}
	return raw, nil
}
func Read4ByteToUint64(r io.Reader) (uint64, error) {
	raw, err := ReadBytesLength(r, 4)
	if err != nil {
		return 0, utils.Errorf("read bytes length failed: %s", err)
	}
	return uint64(binary.BigEndian.Uint32(raw)), nil
}

func Read8BytesToUint64(r io.Reader) (uint64, error) {
	raw, err := ReadBytesLength(r, 8)
	if err != nil {
		return 0, utils.Errorf("read bytes length failed: %s", err)
	}
	return binary.BigEndian.Uint64(raw), nil
}

func IntTo2Bytes(i int) []byte {
	var buf = make([]byte, 2)
	buf[0] = byte(i >> 8)
	buf[1] = byte(i)
	return buf[:]
}

func IntToByte(i int) []byte {
	var buf = make([]byte, 1)
	buf[0] = byte(i)
	return buf[:]
}

func IntTo4Bytes(i int) []byte {
	var buf = make([]byte, 4)
	buf[0] = byte(i >> 24)
	buf[1] = byte(i >> 16)
	buf[2] = byte(i >> 8)
	buf[3] = byte(i)
	return buf[:]
}

func Uint64To4Bytes(i uint64) []byte {
	var buf = make([]byte, 4)
	buf[0] = byte(i >> 24)
	buf[1] = byte(i >> 16)
	buf[2] = byte(i >> 8)
	buf[3] = byte(i)
	return buf[:]
}

func Uint64To8Bytes(i uint64) []byte {
	var buf = make([]byte, 8)
	buf[0] = byte(i >> 56)
	buf[1] = byte(i >> 48)
	buf[2] = byte(i >> 40)
	buf[3] = byte(i >> 32)
	buf[4] = byte(i >> 24)
	buf[5] = byte(i >> 16)
	buf[6] = byte(i >> 8)
	buf[7] = byte(i)
	return buf[:]
}

func Float32To4Byte(float float32) []byte {
	bits := math.Float32bits(float)
	bytes := make([]byte, 4)
	binary.LittleEndian.PutUint32(bytes, bits)

	return bytes
}

func Float64To8Byte(float float64) []byte {
	bits := math.Float64bits(float)
	bytes := make([]byte, 8)
	binary.LittleEndian.PutUint64(bytes, bits)

	return bytes
}

func (p *JavaSerializationParser) ShowByte(raw []byte) {
	if len(raw) == 0 {
		return
	}
	b := raw[0]
	if b > 0x20 && b <= 0x7e {
		p.debug("(byte) 0x%02x (ASCII: %v)", b, string(raw))
	} else {
		p.debug("(byte) 0x%02x (ASCII: %v)", b, strconv.Quote(string(raw)))
	}
}

func (p *JavaSerializationParser) ShowChar(raw []byte) {
	p.debug("(char) 0x%v (ASCII: %v)", codec.EncodeToHex(raw), strconv.Quote(string(raw)))
}

func (p *JavaSerializationParser) ShowDouble(raw []byte) {
	if len(raw) == 8 {
		value, _ := Read8BytesToUint64(bufio.NewReader(bytes.NewBuffer(raw)))
		p.debug("(double) 0x%v (Value: %v)", codec.EncodeToHex(raw), float32(value))
	} else {
		p.debug("(double) 0x%v (ASCII: %v)", codec.EncodeToHex(raw), strconv.Quote(string(raw)))
	}
}

func (p *JavaSerializationParser) ShowFloat(raw []byte) {
	if len(raw) == 4 {
		value, _ := Read4ByteToInt(bufio.NewReader(bytes.NewBuffer(raw)))
		p.debug("(float) 0x%v (Value: %v)", codec.EncodeToHex(raw), float32(value))
	} else {
		p.debug("(float) 0x%v (ASCII: %v)", codec.EncodeToHex(raw), strconv.Quote(string(raw)))
	}
}

func (p *JavaSerializationParser) ShowInt(raw []byte) {
	i, _ := Read4ByteToInt(bufio.NewReader(bytes.NewBuffer(raw)))
	p.debug("(int) 0x%v (INT: %v)", codec.EncodeToHex(raw), i)
}

func (p *JavaSerializationParser) ShowLong(raw []byte) {
	i, _ := Read8BytesToUint64(bufio.NewReader(bytes.NewBuffer(raw)))
	p.debug("(long) 0x%v (INT: %v)", codec.EncodeToHex(raw), i)
}

func (p *JavaSerializationParser) ShowShort(raw []byte) {
	i, _ := Read2ByteToInt(bufio.NewReader(bytes.NewBuffer(raw)))
	p.debug("(long) 0x%v (INT: %v)", codec.EncodeToHex(raw), i)
}

func (p *JavaSerializationParser) ShowBool(raw []byte) {
	p.debug("(long) 0x%v (BOOL: %v)", codec.EncodeToHex(raw), strconv.Quote(string(raw)))
}

type _middleSerialization struct {
	TypeVerbose string `json:"type_verbose"`
}

func _getBytes(m map[string]json.RawMessage, key string) []byte {
	o, ok := m[key]
	if !ok {
		return nil
	}
	return o
}
func _rawIdentToJavaSerializable(raw []byte) (JavaSerializable, error) {
	return _rawIdentToJavaSerializableDepth(raw, 0)
}

func _rawIdentToJavaSerializableDepth(raw []byte, depth int) (JavaSerializable, error) {
	if depth >= maxSerialDepth {
		return nil, utils.Errorf("serialization JSON nesting depth exceeds limit %d", maxSerialDepth)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal([]byte("null"), trimmed) {
		return nil, nil
	}
	var mj _middleSerialization
	err := json.Unmarshal(trimmed, &mj)
	if err != nil {
		return nil, err
	}
	var m = make(map[string]json.RawMessage)
	err = json.Unmarshal(trimmed, &m)
	if err != nil {
		return nil, err
	}

	haveIsEmptyField := func() bool {
		if m == nil {
			return false
		}
		if isEmpty, ok := m["is_empty"]; ok {
			var b bool
			_ = json.Unmarshal(isEmpty, &b)
			return b
		}
		return false
	}

	unmarshalOptional := func(key string, dst any) error {
		b := bytes.TrimSpace(_getBytes(m, key))
		if len(b) == 0 || bytes.Equal(b, []byte("null")) {
			return nil
		}
		return json.Unmarshal(b, dst)
	}

	switch mj.TypeVerbose {
	case "TC_NULL":
		nullObj := NewJavaNull()
		nullObj.IsEmpty = haveIsEmptyField()
		return nullObj, nil
	case "TC_STRING", "TC_LONGSTRING":
		var n JavaString
		err := json.Unmarshal(trimmed, &n)
		if err != nil {
			return nil, err
		}
		if mj.TypeVerbose == "TC_LONGSTRING" {
			n.IsLong = true
		}
		if n.Value != "" {
			n.Raw = []byte(n.Value)
			n.Size = uint64(len(n.Raw))
		} else if len(n.Raw) > 0 {
			n.Size = uint64(len(n.Raw))
		}
		if len(n.Raw) > 0xffff {
			n.IsLong = true
		}
		return &n, nil
	case "TC_PROXYCLASSDESC":
		fallthrough
	case "TC_CLASSDESC":
		j := &JavaClassDetails{}
		if mj.TypeVerbose == "TC_PROXYCLASSDESC" {
			j.DynamicProxyClass = true
		}

		if err = unmarshalOptional("class_name", &j.ClassName); err != nil {
			return nil, err
		}
		if err = unmarshalOptional("serial_version", &j.SerialVersion); err != nil {
			return nil, err
		}
		if err = unmarshalOptional("handle", &j.Handle); err != nil {
			return nil, err
		}
		if err = unmarshalOptional("desc_flag", &j.DescFlag); err != nil {
			return nil, err
		}

		obj, err := _rawIdentToJavaSerializableDepth(_getBytes(m, "fields"), depth+1)
		if err != nil {
			return nil, err
		}
		if obj == nil {
			j.Fields = NewJavaClassFields()
		} else {
			var ok bool
			j.Fields, ok = obj.(*JavaClassFields)
			if !ok {
				return nil, utils.Errorf("parse TC_CLASSDESC/PROXYCLASSDESC's fields failed: obj[%v]", reflect.TypeOf(obj))
			}
		}

		// general super class
		j.SuperClass, err = _rawIdentToJavaSerializableDepth(_getBytes(m, "super_class"), depth+1)
		if err != nil {
			return nil, err
		}

		if !j.DynamicProxyClass {
			var annotations []json.RawMessage
			if err = unmarshalOptional("annotations", &annotations); err != nil {
				return nil, err
			}
			for _, a := range annotations {
				obj, err := _rawIdentToJavaSerializableDepth(a, depth+1)
				if err != nil {
					return nil, err
				}
				if obj != nil {
					j.Annotations = append(j.Annotations, obj)
				}
			}

		} else {
			var proxyAnnotations []json.RawMessage
			if err = unmarshalOptional("dynamic_proxy_annotation", &proxyAnnotations); err != nil {
				return nil, err
			}
			for _, a := range proxyAnnotations {
				obj, err := _rawIdentToJavaSerializableDepth(a, depth+1)
				if err != nil {
					return nil, err
				}
				if obj != nil {
					j.DynamicProxyAnnotation = append(j.DynamicProxyAnnotation, obj)
				}
			}
			if err = unmarshalOptional("dynamic_proxy_class_interface_names", &j.DynamicProxyClassInterfaceNames); err != nil {
				return nil, err
			}
			j.DynamicProxyClassInterfaceCount = len(j.DynamicProxyClassInterfaceNames)
		}
		return j, nil
	case "TC_BLOCKDATA", "TC_BLOCKDATALONG":
		var j JavaBlockData
		err = json.Unmarshal(trimmed, &j)
		if err != nil {
			return nil, err
		}
		if mj.TypeVerbose == "TC_BLOCKDATALONG" || len(j.Contents) > 0xff {
			j.IsLong = true
		}
		j.Size = uint64(len(j.Contents))
		return &j, nil
	case "X_CLASSDESC":
		obj, err := _rawIdentToJavaSerializableDepth(_getBytes(m, "detail"), depth+1)
		if err != nil {
			return nil, err
		}
		details, ok := obj.(*JavaClassDetails)
		if !ok || details == nil {
			return nil, utils.Errorf("javaClassDesc need javaClassDetails but got: %v", reflect.TypeOf(obj))
		}
		j := &JavaClassDesc{}
		j.SetDetails(details)
		return j, nil
	case "X_CLASSFIELD":
		j := &JavaClassField{}
		if err = unmarshalOptional("name", &j.Name); err != nil {
			return nil, err
		}
		if err = unmarshalOptional("field_type", &j.FieldType); err != nil {
			return nil, err
		}
		if err = unmarshalOptional("field_type_verbose", &j.FieldTypeVerbose); err != nil {
			return nil, err
		}
		j.ClassName1, err = _rawIdentToJavaSerializableDepth(_getBytes(m, "class_name_1"), depth+1)
		if err != nil {
			return nil, err
		}
		return j, nil
	case "X_CLASSFIELDS":
		var objs []json.RawMessage
		j := &JavaClassFields{}
		if err = unmarshalOptional("fields", &objs); err != nil {
			return nil, err
		}
		for _, o := range objs {
			newObj, err := _rawIdentToJavaSerializableDepth(o, depth+1)
			if err != nil {
				return nil, err
			}
			field, ok := newObj.(*JavaClassField)
			if !ok || field == nil {
				return nil, utils.Errorf("need javaClassField but got: %v", reflect.TypeOf(newObj))
			}
			j.Fields = append(j.Fields, field)
		}
		j.FieldCount = len(j.Fields)
		return j, nil
	case "TC_ENUM":
		j := &JavaEnumDesc{}
		if err = unmarshalOptional("handle", &j.Handle); err != nil {
			return nil, err
		}
		j.TypeClassDesc, err = _rawIdentToJavaSerializableDepth(_getBytes(m, "type_class_desc"), depth+1)
		if err != nil {
			return nil, err
		}
		j.ConstantName, err = _rawIdentToJavaSerializableDepth(_getBytes(m, "constant_name"), depth+1)
		if err != nil {
			return nil, err
		}
		return j, nil
	case "TC_ARRAY":
		j := &JavaArray{}
		j.ClassDesc, err = _rawIdentToJavaSerializableDepth(_getBytes(m, "class_desc"), depth+1)
		if err != nil {
			return nil, err
		}
		if err = unmarshalOptional("size", &j.Size); err != nil {
			return nil, err
		}
		if j.Size < 0 || j.Size > maxSerialCollectionLen {
			return nil, utils.Errorf("TC_ARRAY invalid size %d", j.Size)
		}
		if err = unmarshalOptional("handle", &j.Handle); err != nil {
			return nil, err
		}

		//	这儿有点特殊，如果是 TC_ARRAY 需要针对 [B 的 bytescode 做优化，不然大的离谱了
		_ = unmarshalOptional("bytescode", &j.Bytescode)
		if j.Bytescode {
			if err = unmarshalOptional("bytes", &j.Bytes); err != nil {
				return nil, err
			}
			return j, nil
		}

		var objs []json.RawMessage
		if err = unmarshalOptional("values", &objs); err != nil {
			return nil, err
		}
		for _, o := range objs {
			obj, err := _rawIdentToJavaSerializableDepth(o, depth+1)
			if err != nil {
				return nil, err
			}
			f, ok := obj.(*JavaFieldValue)
			if !ok || f == nil {
				return nil, utils.Errorf("need *JavaFieldValue but got: %v", reflect.TypeOf(obj))
			}
			j.Values = append(j.Values, f)
		}
		return j, nil
	case "TC_REFERENCE":
		var j JavaReference
		err := json.Unmarshal(trimmed, &j)
		if err != nil {
			return nil, err
		}
		return &j, nil
	case "TC_OBJECT":
		var j = &JavaObject{}
		j.Class, err = _rawIdentToJavaSerializableDepth(_getBytes(m, "class_desc"), depth+1)
		if err != nil {
			return nil, err
		}
		var objs []json.RawMessage
		if err = unmarshalOptional("class_data", &objs); err != nil {
			return nil, err
		}
		for _, o := range objs {
			obj, err := _rawIdentToJavaSerializableDepth(o, depth+1)
			if err != nil {
				return nil, err
			}
			if obj != nil {
				j.ClassData = append(j.ClassData, obj)
			}
		}
		if err = unmarshalOptional("handle", &j.Handle); err != nil {
			return nil, err
		}
		return j, nil
	case "X_CLASSDATA":
		j := &JavaClassData{}
		var objs []json.RawMessage
		if err = unmarshalOptional("fields", &objs); err != nil {
			return nil, err
		}
		for _, o := range objs {
			obj, err := _rawIdentToJavaSerializableDepth(o, depth+1)
			if err != nil {
				return nil, err
			}
			if obj != nil {
				j.Fields = append(j.Fields, obj)
			}
		}

		objs = nil
		if err = unmarshalOptional("block_data", &objs); err != nil {
			return nil, err
		}
		for _, o := range objs {
			obj, err := _rawIdentToJavaSerializableDepth(o, depth+1)
			if err != nil {
				return nil, err
			}
			if obj != nil {
				j.BlockData = append(j.BlockData, obj)
			}
		}
		return j, nil
	case "X_FIELDVALUE":
		j := &JavaFieldValue{}
		if err = unmarshalOptional("field_type", &j.FieldType); err != nil {
			return nil, err
		}
		if err = unmarshalOptional("field_type_verbose", &j.FieldTypeVerbose); err != nil {
			return nil, err
		}
		if j.FieldType == JT_OBJECT || j.FieldType == JT_ARRAY {
			j.Object, err = _rawIdentToJavaSerializableDepth(_getBytes(m, "object"), depth+1)
			if err != nil {
				return nil, err
			}
		} else {
			if err = unmarshalOptional("bytes", &j.Bytes); err != nil {
				return nil, err
			}
		}
		return j, nil
	case "TC_CLASS":
		j := &JavaClass{}
		if err = unmarshalOptional("handle", &j.Handle); err != nil {
			return nil, err
		}
		j.Desc, err = _rawIdentToJavaSerializableDepth(_getBytes(m, "class_desc"), depth+1)
		if err != nil {
			return nil, err
		}
		return j, nil
	case "TC_ENDBLOCKDATA":
		endblock := NewJavaEndBlockData()
		endblock.IsEmpty = haveIsEmptyField()
		return endblock, nil
	default:
		log.Infof("parse bytes to JavaSerializable failed: %v", string(trimmed))
		return nil, utils.Errorf("unsupported type: %v", mj.TypeVerbose)
	}
}

func initTCType(j JavaSerializable) {
	initTCTypeDepth(j, 0)
}

func initTCTypeDepth(j JavaSerializable, depth int) {
	if j == nil || depth >= maxSerialDepth {
		return
	}
	switch ret := j.(type) {
	case *JavaNull:
		if ret == nil {
			return
		}
		ret.Type = TC_NULL
		ret.TypeVerbose = tcToVerbose(TC_NULL)
	case *JavaString:
		if ret == nil {
			return
		}
		if ret.IsLong {
			ret.Type = TC_LONGSTRING
			ret.TypeVerbose = tcToVerbose(TC_LONGSTRING)
		} else {
			ret.Type = TC_STRING
			ret.TypeVerbose = tcToVerbose(TC_STRING)
		}
	case *JavaClassDetails:
		if ret == nil {
			return
		}
		if ret.IsJavaNull() {
			ret = &JavaClassDetails{}
			ret.TypeVerbose = tcToVerbose(TC_NULL)
			ret.Type = TC_NULL
		} else {
			if ret.DynamicProxyClass {
				ret.TypeVerbose = tcToVerbose(TC_PROXYCLASSDESC)
				ret.Type = TC_PROXYCLASSDESC
			} else {
				ret.TypeVerbose = tcToVerbose(TC_CLASSDESC)
				ret.Type = TC_CLASSDESC
			}
		}

		if ret.Fields == nil {
			ret.Fields = NewJavaClassFields()
		}
		initTCTypeDepth(ret.Fields, depth+1)
		initTCTypeDepth(ret.SuperClass, depth+1)

		if ret.DynamicProxyClass {
			for _, i := range ret.DynamicProxyAnnotation {
				initTCTypeDepth(i, depth+1)
			}
		} else {
			for _, i := range ret.Annotations {
				initTCTypeDepth(i, depth+1)
			}
		}
	case *JavaClass:
		if ret == nil {
			return
		}
		ret.TypeVerbose = tcToVerbose(TC_CLASS)
		ret.Type = TC_CLASS
		initTCTypeDepth(ret.Desc, depth+1)
	case *JavaBlockData:
		if ret == nil {
			return
		}
		if ret.IsLong {
			ret.TypeVerbose = tcToVerbose(TC_BLOCKDATALONG)
			ret.Type = TC_BLOCKDATALONG
		} else {
			ret.TypeVerbose = tcToVerbose(TC_BLOCKDATA)
			ret.Type = TC_BLOCKDATA
		}
	case *JavaClassDesc:
		if ret == nil {
			return
		}
		ret.TypeVerbose = "X_CLASSDESC"
		initTCTypeDepth(ret.Detail, depth+1)
	case *JavaClassField:
		if ret == nil {
			return
		}
		ret.TypeVerbose = "X_CLASSFIELD"
		initTCTypeDepth(ret.ClassName1, depth+1)
	case *JavaClassFields:
		if ret == nil {
			return
		}
		ret.TypeVerbose = "X_CLASSFIELDS"
		for _, i := range ret.Fields {
			initTCTypeDepth(i, depth+1)
		}
	case *JavaEnumDesc:
		if ret == nil {
			return
		}
		ret.TypeVerbose = tcToVerbose(TC_ENUM)
		ret.Type = TC_ENUM
		initTCTypeDepth(ret.ConstantName, depth+1)
		initTCTypeDepth(ret.TypeClassDesc, depth+1)
	case *JavaArray:
		if ret == nil {
			return
		}
		ret.TypeVerbose = tcToVerbose(TC_ARRAY)
		ret.Type = TC_ARRAY
		initTCTypeDepth(ret.ClassDesc, depth+1)

		for _, v := range ret.Values {
			initTCTypeDepth(v, depth+1)
		}
	case *JavaReference:
		if ret == nil {
			return
		}
		ret.TypeVerbose = tcToVerbose(TC_REFERENCE)
		ret.Type = TC_REFERENCE
	case *JavaObject:
		if ret == nil {
			return
		}
		ret.TypeVerbose = tcToVerbose(TC_OBJECT)
		ret.Type = TC_OBJECT
		for _, d := range ret.ClassData {
			initTCTypeDepth(d, depth+1)
		}
		initTCTypeDepth(ret.Class, depth+1)
	case *JavaClassData:
		if ret == nil {
			return
		}
		ret.TypeVerbose = "X_CLASSDATA"
		for _, f := range ret.Fields {
			initTCTypeDepth(f, depth+1)
		}
		for _, b := range ret.BlockData {
			initTCTypeDepth(b, depth+1)
		}
	case *JavaFieldValue:
		if ret == nil {
			return
		}
		ret.TypeVerbose = "X_FIELDVALUE"
		initTCTypeDepth(ret.Object, depth+1)
	case *JavaEndBlockData:
		if ret == nil {
			return
		}
		ret.TypeVerbose = tcToVerbose(TC_ENDBLOCKDATA)
		ret.Type = TC_ENDBLOCKDATA
	}
}

var dirtyDataHeaderByOverLongString []byte

func init() {
	bs, err := codec.DecodeBase64("rO0ABXVyACbBm8GMwarBocG2waHArsGswaHBrsGnwK7Bj8GiwarBpcGjwbTAu5DOWJ8QcylsAgAAeHA=")
	if err != nil {
		log.Errorf("init dirtyDataHeader failed: %v", err)
	}
	dirtyDataHeaderByOverLongString = bs
}
func GetJavaObjectArrayIns() (JavaSerializable, error) {
	data := "rO0ABXVyABNbTGphdmEubGFuZy5PYmplY3Q7kM5YnxBzKWwCAAB4cAAAAAA="
	byts, err := codec.DecodeBase64(data)
	if err != nil {
		return nil, err
	}
	objIns, err := ParseJavaSerialized(byts)
	if len(objIns) != 1 {
		return nil, errors.New("generate object array failed")
	}
	return objIns[0], nil
}
