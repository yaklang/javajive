package classfilebuilder

import (
	"encoding/binary"
	"fmt"
	"math"
	"sync"
	"unicode/utf16"
)

const (
	cpUTF8               = 1
	cpInteger            = 3
	cpFloat              = 4
	cpLong               = 5
	cpDouble             = 6
	cpClass              = 7
	cpString             = 8
	cpFieldref           = 9
	cpMethodref          = 10
	cpInterfaceMethodref = 11
	cpNameAndType        = 12
	cpMethodHandle       = 15
	cpMethodType         = 16
	cpInvokeDynamic      = 18
	// cpPadding marks the unusable second slot a long or double constant
	// occupies. It is never written to the class file.
	cpPadding = 0
)

// JVM CONSTANT_MethodHandle reference_kind values (JVMS §4.4.8).
const (
	RefGetField         byte = 1
	RefGetStatic        byte = 2
	RefPutField         byte = 3
	RefPutStatic        byte = 4
	RefInvokeVirtual    byte = 5
	RefInvokeStatic     byte = 6
	RefInvokeSpecial    byte = 7
	RefNewInvokeSpecial byte = 8
	RefInvokeInterface  byte = 9
)

type cpRefKey struct {
	tag  byte
	a, b uint16
}

type cpNumKey struct {
	tag  byte
	bits uint64
}

type cpEntry struct {
	text string
	i64  int64
	i32  int32
	a, b uint16
	tag  byte
}

// ConstantPool is an append-only, deduplicating JVM constant pool. Index zero
// is never returned. Its methods are deterministic for a deterministic call
// order.
type ConstantPool struct {
	entries   []cpEntry
	utf8Index map[string]uint16
	refIndex  map[cpRefKey]uint16
	numIndex  map[cpNumKey]uint16
}

const (
	maxPooledCPEntries = 2048
	maxPooledCPMapLen  = 1024
)

var constantPoolPool = sync.Pool{
	New: func() any {
		return &ConstantPool{
			entries:   make([]cpEntry, 0, 32),
			utf8Index: make(map[string]uint16, 24),
			refIndex:  make(map[cpRefKey]uint16, 24),
		}
	},
}

func newConstantPool() *ConstantPool {
	return constantPoolPool.Get().(*ConstantPool)
}

func (p *ConstantPool) release() {
	if p == nil {
		return
	}
	if cap(p.entries) > maxPooledCPEntries {
		p.entries = make([]cpEntry, 0, 32)
	} else {
		clear(p.entries)
		p.entries = p.entries[:0]
	}
	if len(p.utf8Index) > maxPooledCPMapLen {
		p.utf8Index = make(map[string]uint16, 24)
	} else {
		clear(p.utf8Index)
	}
	if len(p.refIndex) > maxPooledCPMapLen {
		p.refIndex = make(map[cpRefKey]uint16, 24)
	} else {
		clear(p.refIndex)
	}
	if p.numIndex != nil {
		if len(p.numIndex) > maxPooledCPMapLen {
			p.numIndex = nil
		} else {
			clear(p.numIndex)
		}
	}
	constantPoolPool.Put(p)
}

// Count returns constant_pool_count, including the unusable zero entry.
func (p *ConstantPool) Count() int { return len(p.entries) + 1 }

func (p *ConstantPool) addRef(e cpEntry, key cpRefKey) (uint16, error) {
	if index, ok := p.refIndex[key]; ok {
		return index, nil
	}
	if len(p.entries) >= math.MaxUint16-1 {
		return 0, fmt.Errorf("constant pool limit exceeded: constant_pool_count would exceed 65535")
	}
	p.entries = append(p.entries, e)
	index := uint16(len(p.entries))
	p.refIndex[key] = index
	return index, nil
}

func (p *ConstantPool) addNum(e cpEntry, key cpNumKey) (uint16, error) {
	if p.numIndex != nil {
		if index, ok := p.numIndex[key]; ok {
			return index, nil
		}
	}
	if len(p.entries) >= math.MaxUint16-1 {
		return 0, fmt.Errorf("constant pool limit exceeded: constant_pool_count would exceed 65535")
	}
	if p.numIndex == nil {
		p.numIndex = make(map[cpNumKey]uint16)
	}
	p.entries = append(p.entries, e)
	index := uint16(len(p.entries))
	p.numIndex[key] = index
	return index, nil
}

// addWideNum adds a two-slot numeric constant. A long or double occupies index
// n and the unusable index n+1, so the pool keeps a padding entry for the
// second slot.
func (p *ConstantPool) addWideNum(e cpEntry, key cpNumKey) (uint16, error) {
	if p.numIndex != nil {
		if index, ok := p.numIndex[key]; ok {
			return index, nil
		}
	}
	if len(p.entries)+2 > math.MaxUint16-1 {
		return 0, fmt.Errorf("constant pool limit exceeded: constant_pool_count would exceed 65535")
	}
	if p.numIndex == nil {
		p.numIndex = make(map[cpNumKey]uint16)
	}
	p.entries = append(p.entries, e)
	index := uint16(len(p.entries))
	p.entries = append(p.entries, cpEntry{tag: cpPadding})
	p.numIndex[key] = index
	return index, nil
}

func isPureModifiedUTF8ASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 || s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// UTF8 adds a CONSTANT_Utf8 encoded as JVM modified UTF-8.
func (p *ConstantPool) UTF8(value string) (uint16, error) {
	if isPureModifiedUTF8ASCII(value) {
		if len(value) > math.MaxUint16 {
			return 0, fmt.Errorf("modified UTF-8 payload length %d exceeds 65535", len(value))
		}
		if index, ok := p.utf8Index[value]; ok {
			return index, nil
		}
		if len(p.entries) >= math.MaxUint16-1 {
			return 0, fmt.Errorf("constant pool limit exceeded: constant_pool_count would exceed 65535")
		}
		p.entries = append(p.entries, cpEntry{tag: cpUTF8, text: value})
		index := uint16(len(p.entries))
		p.utf8Index[value] = index
		return index, nil
	}
	return p.UTF16(utf16.Encode([]rune(value)))
}

// UTF16 adds a lossless sequence of UTF-16 code units as CONSTANT_Utf8. This
// form can represent isolated surrogate code units that a Go string cannot.
func (p *ConstantPool) UTF16(units []uint16) (uint16, error) {
	payload := modifiedUTF8(units)
	if len(payload) > math.MaxUint16 {
		return 0, fmt.Errorf("modified UTF-8 payload length %d exceeds 65535", len(payload))
	}
	if index, ok := p.utf8Index[string(payload)]; ok {
		return index, nil
	}
	if len(p.entries) >= math.MaxUint16-1 {
		return 0, fmt.Errorf("constant pool limit exceeded: constant_pool_count would exceed 65535")
	}
	text := string(payload)
	p.entries = append(p.entries, cpEntry{tag: cpUTF8, text: text})
	index := uint16(len(p.entries))
	p.utf8Index[text] = index
	return index, nil
}

// Class adds a CONSTANT_Class. Names use JVM internal form, such as
// java/lang/Object; array descriptors are also accepted by the classfile.
func (p *ConstantPool) Class(name string) (uint16, error) {
	if err := validateClassConstantName(name); err != nil {
		return 0, err
	}
	nameIndex, err := p.UTF8(name)
	if err != nil {
		return 0, err
	}
	return p.addRef(cpEntry{tag: cpClass, a: nameIndex, text: name}, cpRefKey{tag: cpClass, a: nameIndex})
}

// String adds a CONSTANT_String.
func (p *ConstantPool) String(value string) (uint16, error) {
	utf8Index, err := p.UTF8(value)
	if err != nil {
		return 0, err
	}
	return p.addRef(cpEntry{tag: cpString, a: utf8Index, text: value}, cpRefKey{tag: cpString, a: utf8Index})
}

// StringUTF16 adds a CONSTANT_String from lossless UTF-16 code units, preserving
// isolated surrogates that cannot be represented losslessly as Go UTF-8 strings.
func (p *ConstantPool) StringUTF16(units []uint16) (uint16, error) {
	utf8Index, err := p.UTF16(units)
	if err != nil {
		return 0, err
	}
	return p.addRef(cpEntry{tag: cpString, a: utf8Index}, cpRefKey{tag: cpString | 0x80, a: utf8Index})
}

// Integer adds a CONSTANT_Integer.
func (p *ConstantPool) Integer(value int32) (uint16, error) {
	return p.addNum(cpEntry{tag: cpInteger, i32: value}, cpNumKey{tag: cpInteger, bits: uint64(uint32(value))})
}

// Long adds a CONSTANT_Long.
func (p *ConstantPool) Long(value int64) (uint16, error) {
	return p.addWideNum(cpEntry{tag: cpLong, i64: value}, cpNumKey{tag: cpLong, bits: uint64(value)})
}

// Float adds a CONSTANT_Float from its IEEE-754 bit pattern.
func (p *ConstantPool) Float(bits uint32) (uint16, error) {
	return p.addNum(cpEntry{tag: cpFloat, i32: int32(bits)}, cpNumKey{tag: cpFloat, bits: uint64(bits)})
}

// Double adds a CONSTANT_Double from its IEEE-754 bit pattern.
func (p *ConstantPool) Double(bits uint64) (uint16, error) {
	return p.addWideNum(cpEntry{tag: cpDouble, i64: int64(bits)}, cpNumKey{tag: cpDouble, bits: bits})
}

// NameAndType adds a CONSTANT_NameAndType.
func (p *ConstantPool) NameAndType(name, descriptor string) (uint16, error) {
	if len(descriptor) > 0 && descriptor[0] == '(' {
		if err := validateMethodSymbol(name, descriptor); err != nil {
			return 0, err
		}
	} else if err := validateFieldSymbol(name, descriptor); err != nil {
		return 0, err
	}
	nameIndex, err := p.UTF8(name)
	if err != nil {
		return 0, err
	}
	descriptorIndex, err := p.UTF8(descriptor)
	if err != nil {
		return 0, err
	}
	return p.addRef(cpEntry{tag: cpNameAndType, a: nameIndex, b: descriptorIndex}, cpRefKey{tag: cpNameAndType, a: nameIndex, b: descriptorIndex})
}

func (p *ConstantPool) member(tag byte, kind, owner, name, descriptor string) (uint16, error) {
	// Method owners may be array descriptors ("[I" for array clone); fields
	// never take an array owner.
	if tag == cpFieldref {
		if err := validateInternalName(owner); err != nil {
			return 0, fmt.Errorf("owner %q: %w", owner, err)
		}
	} else if err := validateClassConstantName(owner); err != nil {
		return 0, fmt.Errorf("owner %q: %w", owner, err)
	}
	switch tag {
	case cpFieldref:
		if err := validateFieldSymbol(name, descriptor); err != nil {
			return 0, err
		}
	case cpMethodref:
		if err := validateMethodSymbol(name, descriptor); err != nil {
			return 0, err
		}
		if name == "<clinit>" {
			return 0, fmt.Errorf("method reference name must not be <clinit>")
		}
	case cpInterfaceMethodref:
		if err := validateMethodSymbol(name, descriptor); err != nil {
			return 0, err
		}
		if name == "<init>" || name == "<clinit>" {
			return 0, fmt.Errorf("interface method reference has forbidden name %q", name)
		}
	}
	classIndex, err := p.Class(owner)
	if err != nil {
		return 0, err
	}
	nameTypeIndex, err := p.NameAndType(name, descriptor)
	if err != nil {
		return 0, err
	}
	return p.addRef(cpEntry{tag: tag, a: classIndex, b: nameTypeIndex, text: descriptor}, cpRefKey{tag: tag, a: classIndex, b: nameTypeIndex})
}

// Fieldref adds a CONSTANT_Fieldref.
func (p *ConstantPool) Fieldref(owner, name, descriptor string) (uint16, error) {
	return p.member(cpFieldref, "f", owner, name, descriptor)
}

// Methodref adds a CONSTANT_Methodref.
func (p *ConstantPool) Methodref(owner, name, descriptor string) (uint16, error) {
	return p.member(cpMethodref, "m", owner, name, descriptor)
}

// InterfaceMethodref adds a CONSTANT_InterfaceMethodref.
func (p *ConstantPool) InterfaceMethodref(owner, name, descriptor string) (uint16, error) {
	return p.member(cpInterfaceMethodref, "im", owner, name, descriptor)
}

// MethodHandle adds a CONSTANT_MethodHandle (JVMS §4.4.8).
func (p *ConstantPool) MethodHandle(kind byte, refIndex uint16) (uint16, error) {
	entry, err := p.entry(refIndex)
	if err != nil {
		return 0, fmt.Errorf("method handle reference: %w", err)
	}
	valid := false
	switch kind {
	case RefGetField, RefGetStatic, RefPutField, RefPutStatic:
		valid = entry.tag == cpFieldref
	case RefInvokeVirtual, RefNewInvokeSpecial:
		valid = entry.tag == cpMethodref
	case RefInvokeStatic, RefInvokeSpecial:
		valid = entry.tag == cpMethodref || entry.tag == cpInterfaceMethodref
	case RefInvokeInterface:
		valid = entry.tag == cpInterfaceMethodref
	default:
		return 0, fmt.Errorf("unsupported method handle reference_kind %d", kind)
	}
	if !valid {
		return 0, fmt.Errorf("method handle kind %d does not accept constant pool index %d (tag %d)", kind, refIndex, entry.tag)
	}
	return p.addRef(cpEntry{tag: cpMethodHandle, a: uint16(kind), b: refIndex}, cpRefKey{tag: cpMethodHandle, a: uint16(kind), b: refIndex})
}

// MethodType adds a CONSTANT_MethodType.
func (p *ConstantPool) MethodType(descriptor string) (uint16, error) {
	if err := validateUTF8Constant(descriptor, "method type descriptor"); err != nil {
		return 0, err
	}
	if _, _, err := methodDescriptorWords(descriptor); err != nil {
		return 0, err
	}
	descIndex, err := p.UTF8(descriptor)
	if err != nil {
		return 0, err
	}
	return p.addRef(cpEntry{tag: cpMethodType, a: descIndex, text: descriptor}, cpRefKey{tag: cpMethodType, a: descIndex})
}

// InvokeDynamic adds a CONSTANT_InvokeDynamic referencing an entry in the
// class's BootstrapMethods attribute.
func (p *ConstantPool) InvokeDynamic(bootstrapMethodAttrIndex uint16, name, descriptor string) (uint16, error) {
	if name == "<init>" || name == "<clinit>" {
		return 0, fmt.Errorf("invokedynamic method name must not be %q", name)
	}
	if _, _, err := methodDescriptorWords(descriptor); err != nil {
		return 0, err
	}
	natIndex, err := p.NameAndType(name, descriptor)
	if err != nil {
		return 0, err
	}
	return p.addRef(cpEntry{
		tag:  cpInvokeDynamic,
		a:    bootstrapMethodAttrIndex,
		b:    natIndex,
		text: descriptor,
	}, cpRefKey{tag: cpInvokeDynamic, a: bootstrapMethodAttrIndex, b: natIndex})
}

func (p *ConstantPool) entry(index uint16) (cpEntry, error) {
	if index == 0 || int(index) > len(p.entries) {
		return cpEntry{}, fmt.Errorf("constant pool index %d is out of range", index)
	}
	entry := p.entries[index-1]
	if entry.tag == cpPadding {
		return cpEntry{}, fmt.Errorf("constant pool index %d is the unusable half of a long/double constant", index)
	}
	return entry, nil
}

func (p *ConstantPool) encodedSize() int {
	size := 2
	for _, e := range p.entries {
		if e.tag == cpPadding {
			continue
		}
		size++
		switch e.tag {
		case cpUTF8:
			size += 2 + len(e.text)
		case cpInteger, cpFloat, cpFieldref, cpMethodref, cpInterfaceMethodref, cpNameAndType, cpInvokeDynamic:
			size += 4
		case cpLong, cpDouble:
			size += 8
		case cpClass, cpString, cpMethodType:
			size += 2
		case cpMethodHandle:
			size += 3
		}
	}
	return size
}

func (p *ConstantPool) write(dst *byteWriter) error {
	if p.Count() > math.MaxUint16 {
		return fmt.Errorf("constant_pool_count %d exceeds 65535", p.Count())
	}
	dst.u2(uint16(p.Count()))
	for _, e := range p.entries {
		if e.tag == cpPadding {
			continue
		}
		dst.u1(e.tag)
		switch e.tag {
		case cpUTF8:
			dst.u2(uint16(len(e.text)))
			dst.str(e.text)
		case cpInteger, cpFloat:
			dst.u4(uint32(e.i32))
		case cpLong, cpDouble:
			dst.u4(uint32(uint64(e.i64) >> 32))
			dst.u4(uint32(e.i64))
		case cpClass, cpString, cpMethodType:
			dst.u2(e.a)
		case cpFieldref, cpMethodref, cpInterfaceMethodref, cpNameAndType, cpInvokeDynamic:
			dst.u2(e.a)
			dst.u2(e.b)
		case cpMethodHandle:
			dst.u1(byte(e.a))
			dst.u2(e.b)
		default:
			return fmt.Errorf("unsupported internal constant pool tag %d", e.tag)
		}
	}
	return nil
}

func modifiedUTF8(units []uint16) []byte {
	exactLen := 0
	for _, unit := range units {
		switch {
		case unit == 0:
			exactLen += 2
		case unit <= 0x7f:
			exactLen++
		case unit <= 0x7ff:
			exactLen += 2
		default:
			exactLen += 3
		}
	}
	out := make([]byte, 0, exactLen)
	if exactLen == len(units) {
		for _, unit := range units {
			out = append(out, byte(unit))
		}
		return out
	}
	for _, unit := range units {
		switch {
		case unit == 0:
			out = append(out, 0xc0, 0x80)
		case unit <= 0x7f:
			out = append(out, byte(unit))
		case unit <= 0x7ff:
			out = append(out, byte(0xc0|(unit>>6)), byte(0x80|(unit&0x3f)))
		default:
			out = append(out, byte(0xe0|(unit>>12)), byte(0x80|((unit>>6)&0x3f)), byte(0x80|(unit&0x3f)))
		}
	}
	return out
}

type byteWriter struct{ data []byte }

func (w *byteWriter) u1(v byte)      { w.data = append(w.data, v) }
func (w *byteWriter) bytes(v []byte) { w.data = append(w.data, v...) }
func (w *byteWriter) str(v string)   { w.data = append(w.data, v...) }
func (w *byteWriter) u2(v uint16)    { w.data = binary.BigEndian.AppendUint16(w.data, v) }
func (w *byteWriter) u4(v uint32)    { w.data = binary.BigEndian.AppendUint32(w.data, v) }
func (w *byteWriter) i2(v int16)     { w.u2(uint16(v)) }
func (w *byteWriter) i4(v int32)     { w.u4(uint32(v)) }
