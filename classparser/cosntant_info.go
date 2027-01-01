package javaclassparser

import (
	"encoding/binary"
	"fmt"
)

/*
* See: https://docs.oracle.com/javase/specs/jvms/se9/html/jvms-4.html#jvms-4.4.11
*
常量数据结构如下

	cp_info {
		u1 tag; -> 用来区分常量类型
		u2 Info[];
	}
*/
const (
	CONSTANT_Class              = 7
	CONSTANT_String             = 8
	CONSTANT_Fieldref           = 9
	CONSTANT_Methodref          = 10
	CONSTANT_InterfaceMethodref = 11
	CONSTANT_Integer            = 3
	CONSTANT_Float              = 4
	CONSTANT_Long               = 5
	CONSTANT_Double             = 6
	CONSTANT_NameAndType        = 12
	CONSTANT_Utf8               = 1
	CONSTANT_MethodHandle       = 15
	CONSTANT_MethodType         = 16
	CONSTANT_Dynamic            = 17
	CONSTANT_InvokeDynamic      = 18
	CONSTANT_Module             = 19
	CONSTANT_Package            = 20
)

/*
*
constant info类型的接口
*/
type ConstantInfo interface {
	//从class data中读取常量信息
	readInfo(reader *ClassParser)
}

/**
从class data中读取并创建对应tag的constant Info
*/
//func readConstantInfo(reader *ClassReader) ConstantInfo {
//	tag := reader.readUint8()
//	c := newConstantInfo(tag)
//	c.readInfo(reader)
//	return c
//}

/*
*
根据tag创建不同的constant Info
*/
func newConstantInfo(tag uint8) (ConstantInfo, error) {
	switch tag {
	case CONSTANT_Integer:
		return &ConstantIntegerInfo{}, nil
	case CONSTANT_Float:
		return &ConstantFloatInfo{}, nil
	case CONSTANT_Long:
		return &ConstantLongInfo{}, nil
	case CONSTANT_Double:
		return &ConstantDoubleInfo{}, nil
	case CONSTANT_Utf8:
		return &ConstantUtf8Info{}, nil
	case CONSTANT_String:
		return &ConstantStringInfo{}, nil
	case CONSTANT_Class:
		return &ConstantClassInfo{}, nil
	case CONSTANT_Fieldref:
		return &ConstantFieldrefInfo{
			ConstantMemberrefInfo: ConstantMemberrefInfo{},
		}, nil
	case CONSTANT_Methodref:
		return &ConstantMethodrefInfo{
			ConstantMemberrefInfo: ConstantMemberrefInfo{},
		}, nil
	case CONSTANT_InterfaceMethodref:
		return &ConstantInterfaceMethodrefInfo{
			ConstantMemberrefInfo: ConstantMemberrefInfo{},
		}, nil
	case CONSTANT_NameAndType:
		return &ConstantNameAndTypeInfo{}, nil
	case CONSTANT_MethodType:
		return &ConstantMethodTypeInfo{}, nil
	case CONSTANT_MethodHandle:
		return &ConstantMethodHandleInfo{}, nil
	case CONSTANT_Dynamic:
		return &ConstantDynamicInfo{}, nil
	case CONSTANT_InvokeDynamic:
		return &ConstantInvokeDynamicInfo{}, nil
	case CONSTANT_Module:
		return &ConstantModuleInfo{}, nil
	case CONSTANT_Package:
		return &ConstantPackageInfo{}, nil
	default:
		return nil, fmt.Errorf("java.lang.ClassFormatError: constant pool tag! met 0x%x", tag)
	}
}

// constantPoolArena batches constant-pool struct and pure-ASCII UTF-8 backing
// allocations into contiguous typed slabs per classfile in pure Go.
type constantPoolArena struct {
	utf8s           []ConstantUtf8Info
	ints            []ConstantIntegerInfo
	floats          []ConstantFloatInfo
	longs           []ConstantLongInfo
	doubles         []ConstantDoubleInfo
	classes         []ConstantClassInfo
	strings         []ConstantStringInfo
	fieldrefs       []ConstantFieldrefInfo
	methodrefs      []ConstantMethodrefInfo
	ifaceMethodrefs []ConstantInterfaceMethodrefInfo
	nameAndTypes    []ConstantNameAndTypeInfo
	methodTypes     []ConstantMethodTypeInfo
	methodHandles   []ConstantMethodHandleInfo
	dynamics        []ConstantDynamicInfo
	invokeDynamics  []ConstantInvokeDynamicInfo
	modules         []ConstantModuleInfo
	packages        []ConstantPackageInfo

	iUtf8, iInt, iFloat, iLong, iDouble        int
	iClass, iString, iFieldref, iMethodref     int
	iIfaceMethodref, iNameAndType, iMethodType int
	iMethodHandle, iDynamic, iInvokeDynamic    int
	iModule, iPackage                          int

	asciiRaw    []byte
	asciiUnits  []uint16
	asciiStr    string
	asciiCursor int
}

var (
	emptyCPBytes = make([]byte, 0)
	emptyCPUnits = make([]uint16, 0)
)

func buildConstantPoolArena(buf []byte, cpCount int) *constantPoolArena {
	if cpCount <= 1 {
		return nil
	}
	var (
		nUtf8, nInt, nFloat, nLong, nDouble        int
		nClass, nString, nFieldref, nMethodref     int
		nIfaceMethodref, nNameAndType, nMethodType int
		nMethodHandle, nDynamic, nInvokeDynamic    int
		nModule, nPackage                          int
		asciiBytes                                 int
	)
	off := 0
	for i := 0; i < cpCount-1; i++ {
		if off >= len(buf) {
			return nil
		}
		tag := buf[off]
		off++
		switch tag {
		case CONSTANT_Utf8:
			if off+2 > len(buf) {
				return nil
			}
			n := int(binary.BigEndian.Uint16(buf[off : off+2]))
			off += 2
			if off+n > len(buf) {
				return nil
			}
			nUtf8++
			if isPureMUTF8ASCII(buf[off : off+n]) {
				asciiBytes += n
			}
			off += n
		case CONSTANT_Integer:
			if off+4 > len(buf) {
				return nil
			}
			nInt++
			off += 4
		case CONSTANT_Float:
			if off+4 > len(buf) {
				return nil
			}
			nFloat++
			off += 4
		case CONSTANT_Long:
			if off+8 > len(buf) {
				return nil
			}
			nLong++
			off += 8
			i++
		case CONSTANT_Double:
			if off+8 > len(buf) {
				return nil
			}
			nDouble++
			off += 8
			i++
		case CONSTANT_Class:
			if off+2 > len(buf) {
				return nil
			}
			nClass++
			off += 2
		case CONSTANT_String:
			if off+2 > len(buf) {
				return nil
			}
			nString++
			off += 2
		case CONSTANT_Fieldref:
			if off+4 > len(buf) {
				return nil
			}
			nFieldref++
			off += 4
		case CONSTANT_Methodref:
			if off+4 > len(buf) {
				return nil
			}
			nMethodref++
			off += 4
		case CONSTANT_InterfaceMethodref:
			if off+4 > len(buf) {
				return nil
			}
			nIfaceMethodref++
			off += 4
		case CONSTANT_NameAndType:
			if off+4 > len(buf) {
				return nil
			}
			nNameAndType++
			off += 4
		case CONSTANT_MethodHandle:
			if off+3 > len(buf) {
				return nil
			}
			nMethodHandle++
			off += 3
		case CONSTANT_MethodType:
			if off+2 > len(buf) {
				return nil
			}
			nMethodType++
			off += 2
		case CONSTANT_Dynamic:
			if off+4 > len(buf) {
				return nil
			}
			nDynamic++
			off += 4
		case CONSTANT_InvokeDynamic:
			if off+4 > len(buf) {
				return nil
			}
			nInvokeDynamic++
			off += 4
		case CONSTANT_Module:
			if off+2 > len(buf) {
				return nil
			}
			nModule++
			off += 2
		case CONSTANT_Package:
			if off+2 > len(buf) {
				return nil
			}
			nPackage++
			off += 2
		default:
			return nil
		}
	}

	a := &constantPoolArena{
		asciiRaw:   emptyCPBytes,
		asciiUnits: emptyCPUnits,
	}
	if nUtf8 > 0 {
		a.utf8s = make([]ConstantUtf8Info, nUtf8)
	}
	if nInt > 0 {
		a.ints = make([]ConstantIntegerInfo, nInt)
	}
	if nFloat > 0 {
		a.floats = make([]ConstantFloatInfo, nFloat)
	}
	if nLong > 0 {
		a.longs = make([]ConstantLongInfo, nLong)
	}
	if nDouble > 0 {
		a.doubles = make([]ConstantDoubleInfo, nDouble)
	}
	if nClass > 0 {
		a.classes = make([]ConstantClassInfo, nClass)
	}
	if nString > 0 {
		a.strings = make([]ConstantStringInfo, nString)
	}
	if nFieldref > 0 {
		a.fieldrefs = make([]ConstantFieldrefInfo, nFieldref)
	}
	if nMethodref > 0 {
		a.methodrefs = make([]ConstantMethodrefInfo, nMethodref)
	}
	if nIfaceMethodref > 0 {
		a.ifaceMethodrefs = make([]ConstantInterfaceMethodrefInfo, nIfaceMethodref)
	}
	if nNameAndType > 0 {
		a.nameAndTypes = make([]ConstantNameAndTypeInfo, nNameAndType)
	}
	if nMethodType > 0 {
		a.methodTypes = make([]ConstantMethodTypeInfo, nMethodType)
	}
	if nMethodHandle > 0 {
		a.methodHandles = make([]ConstantMethodHandleInfo, nMethodHandle)
	}
	if nDynamic > 0 {
		a.dynamics = make([]ConstantDynamicInfo, nDynamic)
	}
	if nInvokeDynamic > 0 {
		a.invokeDynamics = make([]ConstantInvokeDynamicInfo, nInvokeDynamic)
	}
	if nModule > 0 {
		a.modules = make([]ConstantModuleInfo, nModule)
	}
	if nPackage > 0 {
		a.packages = make([]ConstantPackageInfo, nPackage)
	}
	if asciiBytes > 0 {
		rawSlab := make([]byte, asciiBytes)
		unitSlab := make([]uint16, asciiBytes)
		w := 0
		off = 0
		for i := 0; i < cpCount-1; i++ {
			tag := buf[off]
			off++
			switch tag {
			case CONSTANT_Utf8:
				n := int(binary.BigEndian.Uint16(buf[off : off+2]))
				off += 2
				if n > 0 && isPureMUTF8ASCII(buf[off:off+n]) {
					copy(rawSlab[w:w+n], buf[off:off+n])
					for k := 0; k < n; k++ {
						unitSlab[w+k] = uint16(buf[off+k])
					}
					w += n
				}
				off += n
			case CONSTANT_Integer, CONSTANT_Float, CONSTANT_Fieldref, CONSTANT_Methodref, CONSTANT_InterfaceMethodref, CONSTANT_NameAndType, CONSTANT_Dynamic, CONSTANT_InvokeDynamic:
				off += 4
			case CONSTANT_Long, CONSTANT_Double:
				off += 8
				i++
			case CONSTANT_Class, CONSTANT_String, CONSTANT_MethodType, CONSTANT_Module, CONSTANT_Package:
				off += 2
			case CONSTANT_MethodHandle:
				off += 3
			}
		}
		a.asciiRaw = rawSlab
		a.asciiUnits = unitSlab
		a.asciiStr = string(rawSlab)
	}
	return a
}

func (a *constantPoolArena) alloc(tag uint8) (ConstantInfo, error) {
	switch tag {
	case CONSTANT_Utf8:
		if a.iUtf8 < len(a.utf8s) {
			c := &a.utf8s[a.iUtf8]
			a.iUtf8++
			return c, nil
		}
	case CONSTANT_Integer:
		if a.iInt < len(a.ints) {
			c := &a.ints[a.iInt]
			a.iInt++
			return c, nil
		}
	case CONSTANT_Float:
		if a.iFloat < len(a.floats) {
			c := &a.floats[a.iFloat]
			a.iFloat++
			return c, nil
		}
	case CONSTANT_Long:
		if a.iLong < len(a.longs) {
			c := &a.longs[a.iLong]
			a.iLong++
			return c, nil
		}
	case CONSTANT_Double:
		if a.iDouble < len(a.doubles) {
			c := &a.doubles[a.iDouble]
			a.iDouble++
			return c, nil
		}
	case CONSTANT_Class:
		if a.iClass < len(a.classes) {
			c := &a.classes[a.iClass]
			a.iClass++
			return c, nil
		}
	case CONSTANT_String:
		if a.iString < len(a.strings) {
			c := &a.strings[a.iString]
			a.iString++
			return c, nil
		}
	case CONSTANT_Fieldref:
		if a.iFieldref < len(a.fieldrefs) {
			c := &a.fieldrefs[a.iFieldref]
			a.iFieldref++
			return c, nil
		}
	case CONSTANT_Methodref:
		if a.iMethodref < len(a.methodrefs) {
			c := &a.methodrefs[a.iMethodref]
			a.iMethodref++
			return c, nil
		}
	case CONSTANT_InterfaceMethodref:
		if a.iIfaceMethodref < len(a.ifaceMethodrefs) {
			c := &a.ifaceMethodrefs[a.iIfaceMethodref]
			a.iIfaceMethodref++
			return c, nil
		}
	case CONSTANT_NameAndType:
		if a.iNameAndType < len(a.nameAndTypes) {
			c := &a.nameAndTypes[a.iNameAndType]
			a.iNameAndType++
			return c, nil
		}
	case CONSTANT_MethodType:
		if a.iMethodType < len(a.methodTypes) {
			c := &a.methodTypes[a.iMethodType]
			a.iMethodType++
			return c, nil
		}
	case CONSTANT_MethodHandle:
		if a.iMethodHandle < len(a.methodHandles) {
			c := &a.methodHandles[a.iMethodHandle]
			a.iMethodHandle++
			return c, nil
		}
	case CONSTANT_Dynamic:
		if a.iDynamic < len(a.dynamics) {
			c := &a.dynamics[a.iDynamic]
			a.iDynamic++
			return c, nil
		}
	case CONSTANT_InvokeDynamic:
		if a.iInvokeDynamic < len(a.invokeDynamics) {
			c := &a.invokeDynamics[a.iInvokeDynamic]
			a.iInvokeDynamic++
			return c, nil
		}
	case CONSTANT_Module:
		if a.iModule < len(a.modules) {
			c := &a.modules[a.iModule]
			a.iModule++
			return c, nil
		}
	case CONSTANT_Package:
		if a.iPackage < len(a.packages) {
			c := &a.packages[a.iPackage]
			a.iPackage++
			return c, nil
		}
	}
	return newConstantInfo(tag)
}
