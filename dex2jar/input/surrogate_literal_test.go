package input

import (
	"encoding/binary"
	"reflect"
	"testing"
	"unicode/utf16"

	"github.com/yaklang/javajive/internal/mutf8"
)

func TestParseDEXStringLiteralAllowsLoneSurrogates(t *testing.T) {
	loneUnits := []uint16{'a', 0xd800, 'b', 0xdc00, 'c'}
	stringUnits := [][]uint16{
		utf16.Encode([]rune("Lapp/Demo;")),
		utf16.Encode([]rune("Ljava/lang/Object;")),
		loneUnits,
	}
	const (
		headerSize   = 0x70
		stringIDsOff = headerSize
	)
	typeIDsOff := stringIDsOff + len(stringUnits)*4
	classDefsOff := typeIDsOff + 2*4
	dataOff := classDefsOff + 32

	data := make([]byte, dataOff)
	strOffs := make([]uint32, len(stringUnits))
	for i, units := range stringUnits {
		strOffs[i] = uint32(len(data))
		data = appendULEB(data, uint32(len(units)))
		data = append(data, mutf8.Encode(units)...)
		data = append(data, 0)
	}
	data = align(data, 4)

	mapOff := len(data)
	items := []struct {
		t uint16
		n uint32
		o uint32
	}{
		{0x0000, 1, 0},
		{0x0001, uint32(len(stringUnits)), stringIDsOff},
		{0x0002, 2, uint32(typeIDsOff)},
		{0x0006, 1, uint32(classDefsOff)},
		{0x1000, 1, uint32(mapOff)},
	}
	data = append(data, make([]byte, 4+len(items)*12)...)
	putU32(data, mapOff, uint32(len(items)))
	for i, it := range items {
		p := mapOff + 4 + i*12
		binary.LittleEndian.PutUint16(data[p:p+2], it.t)
		putU32(data, p+4, it.n)
		putU32(data, p+8, it.o)
	}

	copy(data[:8], "dex\n035\x00")
	putU32(data, 32, uint32(len(data)))
	putU32(data, 36, headerSize)
	putU32(data, 40, 0x12345678)
	putU32(data, 52, uint32(mapOff))
	putU32(data, 56, uint32(len(stringUnits)))
	putU32(data, 60, stringIDsOff)
	putU32(data, 64, 2)
	putU32(data, 68, uint32(typeIDsOff))
	putU32(data, 96, 1)
	putU32(data, 100, uint32(classDefsOff))
	putU32(data, 104, uint32(len(data)-dataOff))
	putU32(data, 108, uint32(dataOff))
	for i, off := range strOffs {
		putU32(data, stringIDsOff+i*4, off)
	}
	putU32(data, typeIDsOff, 0)
	putU32(data, typeIDsOff+4, 1)
	putU32(data, classDefsOff, 0)
	putU32(data, classDefsOff+4, 1)
	putU32(data, classDefsOff+8, 1)
	putU32(data, classDefsOff+16, ^uint32(0))
	refreshDEXIntegrity(data)

	file, err := ParseDEX(data, "literal_surrogate.dex")
	if err != nil {
		t.Fatalf("ParseDEX rejected literal lone surrogate: %v", err)
	}
	if len(file.Strings) != 3 {
		t.Fatalf("len(Strings) = %d, want 3", len(file.Strings))
	}
	if got := file.StringUnits[2]; !reflect.DeepEqual(got, loneUnits) {
		t.Fatalf("StringUnits[2] = %#x, want %#x", got, loneUnits)
	}
}
