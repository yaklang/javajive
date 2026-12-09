package dexparser

import (
	"crypto/sha1"
	"encoding/binary"
	"hash/adler32"
	"strings"
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

func TestProtoShortyMismatchAndTypeListAndDebugPrefixCaches(t *testing.T) {
	if !shortyMatches("VIL", "V", []string{"I", "Ljava/lang/String;"}) {
		t.Fatal("shortyMatches rejected valid shorty")
	}
	if shortyMatches("VI", "V", []string{"I", "I"}) {
		t.Fatal("shortyMatches accepted length mismatch")
	}
	if shortyMatches("VLI", "V", []string{"I", "Ljava/lang/String;"}) {
		t.Fatal("shortyMatches accepted param mismatch")
	}
	if got := protoShorty("V", []string{"I", "[J", "Ljava/lang/Object;"}); got != "VILL" {
		t.Fatalf("protoShorty = %q, want VILL", got)
	}
	if !isPureASCII([]byte("Ljava/lang/Object;")) || isPureASCII([]byte("a\x80b")) {
		t.Fatal("isPureASCII classification mismatch")
	}

	// Build a minimal DEX with a mismatched proto shorty so parseProtos exercises protoShorty error formatting.
	bad := buildSingleProtoDEX("WRONG", "V", "I")
	if _, err := Parse(bad, "bad_shorty.dex"); err == nil || !strings.Contains(err.Error(), `want "VI"`) {
		t.Fatalf("Parse bad shorty error = %v, want shorty mismatch mentioning VI", err)
	}

	// Verify shared pc-to-pc DebugInfo prefix caching returns the same pointer for identical n.
	shared := []byte{
		1, 0, // line_start=1, params=0
		14, 30, 30, 30, 30, // addrs 0..4
		dbgEndSequence,
	}
	p := &parser{data: shared, file: &model.File{}}
	d1, err := p.parseDebugStream(0, 2, 4, 0)
	if err != nil {
		t.Fatalf("parseDebugStream #1: %v", err)
	}
	d2, err := p.parseDebugStream(0, 2, 4, 0)
	if err != nil {
		t.Fatalf("parseDebugStream #2: %v", err)
	}
	if d1 != d2 || len(d1.Positions) != 3 {
		t.Fatalf("expected shared cached prefix *DebugInfo with 3 positions, got %p vs %p (len=%d)", d1, d2, len(d1.Positions))
	}
	dEmpty, err := p.parseDebugStream(0, 0, 4, 0)
	if err != nil {
		t.Fatalf("parseDebugStream #3: %v", err)
	}
	if len(dEmpty.Positions) != 1 {
		t.Fatalf("addr<=0 positions = %d, want 1", len(dEmpty.Positions))
	}

	// Verify translateSystemAnnotations does not mutate shared cached annotation slices.
	cachedAnn := []model.Annotation{
		{Visibility: model.AnnotationRuntime, Type: "Lpkg/Keep;"},
		{Visibility: model.AnnotationSystem, Type: "Ldalvik/annotation/Signature;", Elements: []model.AnnotationElement{
			{Name: "value", Value: model.EncodedValue{Type: model.ValueArray, Array: []model.EncodedValue{{Type: model.ValueString, Unsigned: 0}}}},
		}},
	}
	sharedCap := cachedAnn[:len(cachedAnn):len(cachedAnn)]
	cls := model.Class{Descriptor: "Lpkg/Demo;", Annotations: sharedCap}
	pAnn := &parser{file: &model.File{Strings: []string{"<T:Ljava/lang/Object;>Ljava/lang/Object;"}}}
	if err := pAnn.translateSystemAnnotations(&cls); err != nil {
		t.Fatalf("translateSystemAnnotations: %v", err)
	}
	if len(cls.Annotations) != 1 || cls.Annotations[0].Type != "Lpkg/Keep;" {
		t.Fatalf("filtered annotations = %+v", cls.Annotations)
	}
	if len(sharedCap) != 2 || sharedCap[1].Type != "Ldalvik/annotation/Signature;" {
		t.Fatalf("cached annotation slice was mutated: %+v", sharedCap)
	}
}

func buildSingleProtoDEX(shorty, ret, param string) []byte {
	stringsTable := []string{param, ret, shorty}
	typeIndices := []uint32{0, 1}
	const hdrSize = 0x70
	stringIDsOff := hdrSize
	typeIDsOff := stringIDsOff + len(stringsTable)*4
	protoIDsOff := typeIDsOff + len(typeIndices)*4
	dataOff := protoIDsOff + 12

	buf := make([]byte, dataOff)
	strOffs := make([]uint32, len(stringsTable))
	for i, s := range stringsTable {
		strOffs[i] = uint32(len(buf))
		buf = append(buf, byte(len(s)))
		buf = append(buf, s...)
		buf = append(buf, 0)
	}
	for len(buf)%4 != 0 {
		buf = append(buf, 0)
	}
	paramsOff := uint32(len(buf))
	buf = binary.LittleEndian.AppendUint32(buf, 1) // 1 param
	buf = binary.LittleEndian.AppendUint16(buf, 0) // type_idx 0 = param
	for len(buf)%4 != 0 {
		buf = append(buf, 0)
	}

	for i, off := range strOffs {
		binary.LittleEndian.PutUint32(buf[stringIDsOff+i*4:], off)
	}
	for i, idx := range typeIndices {
		binary.LittleEndian.PutUint32(buf[typeIDsOff+i*4:], idx)
	}
	binary.LittleEndian.PutUint32(buf[protoIDsOff:], 2)   // shorty_idx
	binary.LittleEndian.PutUint32(buf[protoIDsOff+4:], 1) // return_type_idx
	binary.LittleEndian.PutUint32(buf[protoIDsOff+8:], paramsOff)

	copy(buf[0:8], "dex\n035\x00")
	binary.LittleEndian.PutUint32(buf[32:36], uint32(len(buf)))
	binary.LittleEndian.PutUint32(buf[36:40], hdrSize)
	binary.LittleEndian.PutUint32(buf[40:44], 0x12345678)
	binary.LittleEndian.PutUint32(buf[56:60], uint32(len(stringsTable)))
	binary.LittleEndian.PutUint32(buf[60:64], uint32(stringIDsOff))
	binary.LittleEndian.PutUint32(buf[64:68], uint32(len(typeIndices)))
	binary.LittleEndian.PutUint32(buf[68:72], uint32(typeIDsOff))
	binary.LittleEndian.PutUint32(buf[72:76], 1)
	binary.LittleEndian.PutUint32(buf[76:80], uint32(protoIDsOff))
	binary.LittleEndian.PutUint32(buf[104:108], uint32(len(buf)-dataOff))
	binary.LittleEndian.PutUint32(buf[108:112], uint32(dataOff))
	sig := sha1.Sum(buf[32:])
	copy(buf[12:32], sig[:])
	binary.LittleEndian.PutUint32(buf[8:12], adler32.Checksum(buf[12:]))
	return buf
}
