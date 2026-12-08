package yserx

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"github.com/yaklang/javajive/internal/log"
	"github.com/yaklang/javajive/internal/utils"
	"io"
	"io/ioutil"
	"strings"
)

var MAGIC_BANNER = []byte{0xac, 0xed}

const (
	maxSerialDepth         = 256
	maxSerialElementBytes  = 64 << 20
	maxSerialCollectionLen = 1 << 20
	maxSerialSuperChain    = 1024
)

// WriteObjectLayout describes the supported layouts of SC_WRITE_METHOD class data.
// Java does not encode whether defaultWriteObject was called, so this cannot be
// inferred reliably from the next byte in the stream.
type WriteObjectLayout uint8

const (
	// DefaultFieldsThenAnnotation reads descriptor fields before custom data.
	DefaultFieldsThenAnnotation WriteObjectLayout = iota
	// AnnotationOnly reads custom data without any default field values.
	AnnotationOnly
)

// ParseOptions controls class-specific writeObject parsing. The zero value keeps
// the historical default-fields-first behavior. These layouts do not support
// defaultWriteObject calls interleaved with custom data.
type ParseOptions struct {
	// WriteObjectLayout is called only for SC_SERIALIZABLE | SC_WRITE_METHOD
	// class-data slots, including superclasses and referenced descriptors. A nil
	// callback selects DefaultFieldsThenAnnotation. Treat the descriptor as
	// read-only; match known class names and serialVersionUIDs rather than tags.
	WriteObjectLayout func(*JavaClassDetails) WriteObjectLayout
}

type JavaSerializationParser struct {
	MagicBanner       []byte
	JavaSerialVersion []byte
	ClassDetails      map[uint64]JavaSerializable
	ClassDescriptions []*JavaClassDesc
	_Handler          uint64

	output  io.Writer
	indent  int
	depth   int
	options ParseOptions
}

func (j *JavaSerializationParser) enterDepth() error {
	if j.depth >= maxSerialDepth {
		return utils.Errorf("serialization nesting depth exceeds limit %d", maxSerialDepth)
	}
	j.depth++
	return nil
}

func (j *JavaSerializationParser) leaveDepth() {
	if j.depth > 0 {
		j.depth--
	}
}

func (j *JavaSerializationParser) increaseIndent() {
	j.indent++
}

func (j *JavaSerializationParser) decreaseIndent() {
	j.indent--
}

func (j *JavaSerializationParser) debug(tmp string, item ...interface{}) {
	if j.output != nil {
		_, _ = fmt.Fprintln(j.output, strings.Repeat(INDENT, j.indent)+fmt.Sprintf(tmp, item...))
	}
}
func MarshalJavaObjectWithConfig(serIns JavaSerializable, cfg *MarshalContext) []byte {
	return MarshalJavaObjectsWithConfig(cfg, serIns)
}
func MarshalJavaObjectsWithConfig(cfg *MarshalContext, res ...JavaSerializable) []byte {
	if cfg == nil {
		cfg = NewMarshalContext()
	}
	raw := make([]byte, 0, len(MAGIC_BANNER)+2)
	raw = append(raw, MAGIC_BANNER...)
	raw = append(raw, 0x00, 0x05)
	if cfg.DirtyDataLength > 0 {
		buf := bytes.Buffer{}
		serIns, err := GetJavaObjectArrayIns()
		if err != nil || serIns == nil {
			log.Errorf("generate java object array instance error: %v", err)
		} else {
			arrayObjDescSer := serIns.Marshal(cfg)
			if len(arrayObjDescSer) >= 4 {
				buf.Write(arrayObjDescSer[:len(arrayObjDescSer)-4])
				buf.Write(IntTo4Bytes(2))
				buf.Write([]byte{0x7C})
				buf.Write(Uint64To8Bytes(uint64(cfg.DirtyDataLength)))
				buf.Write([]byte(utils.RandStringBytes(cfg.DirtyDataLength)))
				buf.Write([]byte{0x7b})
				raw = append(raw, buf.Bytes()...)
			}
		}
	}
	for _, i := range res {
		if i == nil {
			continue
		}
		raw = append(raw, i.Marshal(cfg)...)
	}
	return raw
}

// MarshalJavaObjects 将一个或多个 Java 序列化对象编码为 Java 序列化字节流
// 在 yak 中通过 java.MarshalJavaObjects 调用，是 java.ParseJavaObjectStream 的逆操作
// 参数:
//   - res: 一个或多个 Java 序列化对象
//
// 返回值:
//   - Java 序列化字节流
//
// Example:
// ```
// s = java.NewJavaString("hello")
// b = java.MarshalJavaObjects(s)
// assert len(b) > 0, "marshaled bytes should not be empty"
// ```
func MarshalJavaObjects(res ...JavaSerializable) []byte {
	return MarshalJavaObjectsWithConfig(nil, res...)
}
func ParseFromBytes(raw []byte) (*JavaObject, error) {
	objs, err := ParseJavaSerialized(raw)
	if err != nil {
		return nil, err
	}
	if len(objs) == 0 {
		return nil, utils.Error("No JavaSerializable struct found")
	}
	obj, ok := objs[0].(*JavaObject)
	if !ok {
		return nil, utils.Error("Object is not a JavaObject")
	}

	return obj, nil
}

func JavaSerializedDumper(raw []byte) string {
	var buf bytes.Buffer
	_, err := ParseJavaSerializedEx(bufio.NewReader(bytes.NewBuffer(raw)), &buf)
	if err != nil {
		buf.Write([]byte("\n\nERROR!" + err.Error()))
	}
	return buf.String()
}
func ParseJavaObject(r io.Reader) (*JavaObject, error) {
	ser, err := ParseSingleJavaSerializedFromReader(r)
	if err != nil {
		return nil, err
	}
	if objIns, ok := ser.(*JavaObject); ok {
		return objIns, nil
	}
	return nil, errors.New("invalid serialize data")
}
func ParseJavaSerializedFromReader(r io.Reader, callback ...func(serializable JavaSerializable)) ([]JavaSerializable, error) {
	return ParseJavaSerializedEx(r, ioutil.Discard, callback...)
}
func ParseSingleJavaSerializedFromReader(r io.Reader, callback ...func(serializable JavaSerializable)) (JavaSerializable, error) {
	serInses, err := ParseMultiJavaSerializedEx(r, ioutil.Discard, 1, callback...)
	if err != nil {
		return nil, err
	}
	if len(serInses) != 1 {
		return nil, utils.Error("invalid serialize data")
	}
	return serInses[0], err
}
func ParseMultiJavaSerializedEx(r io.Reader, writer io.Writer, n int, callback ...func(j JavaSerializable)) ([]JavaSerializable, error) {
	return ParseMultiJavaSerializedWithOptions(r, writer, n, ParseOptions{}, callback...)
}

// ParseJavaSerializedWithOptions parses a complete byte stream with explicit
// class-specific writeObject layouts. Existing parsing APIs use zero options.
func ParseJavaSerializedWithOptions(raw []byte, options ParseOptions) ([]JavaSerializable, error) {
	return ParseMultiJavaSerializedWithOptions(bytes.NewReader(raw), io.Discard, -1, options)
}

// ParseMultiJavaSerializedWithOptions parses up to n top-level elements (-1 for
// all), without reading ahead beyond them. The reader must start at the stream
// header. Options apply throughout this parse, including nested objects.
func ParseMultiJavaSerializedWithOptions(r io.Reader, writer io.Writer, n int, options ParseOptions, callback ...func(j JavaSerializable)) ([]JavaSerializable, error) {
	magicBanner, err := ReadBytesLengthInt(r, 2)
	if err != nil {
		return nil, err
	}

	if !bytes.Equal(magicBanner, MAGIC_BANNER) {
		return nil, utils.Error("not a valid java ser")
	}

	ver, err := ReadBytesLengthInt(r, 2)
	if err != nil {
		return nil, err
	}

	p := JavaSerializationParser{
		_Handler: 0x7e0000, ClassDetails: make(map[uint64]JavaSerializable),
		ClassDescriptions: []*JavaClassDesc{}, output: writer, options: options,
	}
	p.MagicBanner = magicBanner
	p.JavaSerialVersion = ver

	var data []JavaSerializable
	handleResult := func(result JavaSerializable) {
		if result != nil {
			initTCType(result)
			for _, cb := range callback {
				cb(result)
			}
			data = append(data, result)
		}
	}
	var parseErr error
	for i := 0; i != n; i++ {
		result, err := p.readContentElement(r)
		if err == io.EOF {
			break
		}

		if err != nil {
			parseErr = err
			break
		}
		handleResult(result)
	}
	return data, parseErr
}
func ParseJavaSerializedEx(r io.Reader, writer io.Writer, callback ...func(j JavaSerializable)) ([]JavaSerializable, error) {
	return ParseMultiJavaSerializedEx(r, writer, -1, callback...)
}
