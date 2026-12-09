package dex2jar

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"hash/adler32"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

func buildMinimalSpoolDEX(descriptor string) []byte {
	const headerSize = 0x70
	stringsTable := []string{descriptor, "Ljava/lang/Object;"}
	stringIDsOff := headerSize
	typeIDsOff := stringIDsOff + len(stringsTable)*4
	classDefsOff := typeIDsOff + len(stringsTable)*4
	dataOff := classDefsOff + 32
	data := make([]byte, dataOff)
	stringOffsets := make([]uint32, len(stringsTable))
	for index, value := range stringsTable {
		stringOffsets[index] = uint32(len(data))
		data = append(data, byte(len(value)))
		data = append(data, value...)
		data = append(data, 0)
	}
	for len(data)%4 != 0 {
		data = append(data, 0)
	}
	for index, off := range stringOffsets {
		binary.LittleEndian.PutUint32(data[stringIDsOff+index*4:], off)
		binary.LittleEndian.PutUint32(data[typeIDsOff+index*4:], uint32(index))
	}
	binary.LittleEndian.PutUint32(data[classDefsOff:], 0)        // class_idx
	binary.LittleEndian.PutUint32(data[classDefsOff+4:], 0x0001) // ACC_PUBLIC
	binary.LittleEndian.PutUint32(data[classDefsOff+8:], 1)      // superclass_idx
	binary.LittleEndian.PutUint32(data[classDefsOff+16:], ^uint32(0))

	copy(data[0:8], "dex\n035\x00")
	binary.LittleEndian.PutUint32(data[32:36], uint32(len(data)))
	binary.LittleEndian.PutUint32(data[36:40], headerSize)
	binary.LittleEndian.PutUint32(data[40:44], 0x12345678)
	binary.LittleEndian.PutUint32(data[56:60], uint32(len(stringsTable)))
	binary.LittleEndian.PutUint32(data[60:64], uint32(stringIDsOff))
	binary.LittleEndian.PutUint32(data[64:68], uint32(len(stringsTable)))
	binary.LittleEndian.PutUint32(data[68:72], uint32(typeIDsOff))
	binary.LittleEndian.PutUint32(data[96:100], 1)
	binary.LittleEndian.PutUint32(data[100:104], uint32(classDefsOff))
	binary.LittleEndian.PutUint32(data[104:108], uint32(len(data)-dataOff))
	binary.LittleEndian.PutUint32(data[108:112], uint32(dataOff))
	sig := sha1.Sum(data[32:])
	copy(data[12:32], sig[:])
	binary.LittleEndian.PutUint32(data[8:12], adler32.Checksum(data[12:]))
	return data
}

func TestJarSpoolMultiChunkAndReleaseClassCode(t *testing.T) {
	spool, err := newJarSpool()
	if err != nil {
		t.Fatalf("newJarSpool: %v", err)
	}
	defer spool.close()

	payload := bytes.Repeat([]byte("CAFEBABE"), 12*1024) // 96 KiB (> 64 KiB copy chunk)
	off0, len0, err := spool.append(nil)
	if err != nil || off0 != 0 || len0 != 0 {
		t.Fatalf("empty append = (%d, %d, %v)", off0, len0, err)
	}
	off1, len1, err := spool.append(payload)
	if err != nil || len1 != len(payload) {
		t.Fatalf("append payload = (%d, %d, %v)", off1, len1, err)
	}
	if err := spool.flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	var out bytes.Buffer
	if err := spool.copyRange(&out, off1, len1, make([]byte, 8192)); err != nil {
		t.Fatalf("copyRange: %v", err)
	}
	if !bytes.Equal(out.Bytes(), payload) {
		t.Fatalf("copyRange mismatch: got %d bytes, want %d", out.Len(), len(payload))
	}

	cls := &model.Class{
		DirectMethods: []model.EncodedMethod{{
			Code: &model.Code{
				RegistersSize:   2,
				Instructions:    []uint16{0x000e},
				Tries:           []model.Try{{StartAddress: 0, InstructionCount: 1}},
				Debug:           &model.DebugInfo{LineStart: 1},
				PatchedMethods:  map[uint32]uint32{0: 1},
				PatchedNullArgs: map[uint32]int{0: 1},
			},
		}},
		VirtualMethods: []model.EncodedMethod{{
			Code: &model.Code{Instructions: []uint16{0x000e}},
		}},
	}
	releaseClassCode(cls)
	dm := cls.DirectMethods[0].Code
	vm := cls.VirtualMethods[0].Code
	if dm == nil || vm == nil {
		t.Fatal("releaseClassCode cleared Code pointer itself; must preserve Code != nil")
	}
	if dm.Instructions != nil || dm.Tries != nil || dm.Debug != nil || dm.PatchedMethods != nil || dm.PatchedNullArgs != nil || vm.Instructions != nil {
		t.Fatalf("releaseClassCode left heavy payloads attached: dm=%+v vm=%+v", dm, vm)
	}
}

func TestDexFileToJarSpoolParityWithMemoryAcrossPolicies(t *testing.T) {
	srcBytes := buildMinimalSpoolDEX("Lexample/SpoolSample;")
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "sample.dex")
	if err := os.WriteFile(srcPath, srcBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	for _, policy := range []FailurePolicy{FailureStrict, FailureStubUnsupportedMethods, FailureRecover} {
		memJar, memReport, err := DexToJarWithOptions(srcBytes, ConvertOptions{Policy: policy})
		if err != nil {
			t.Fatalf("DexToJarWithOptions(%s): %v", policy, err)
		}
		dstPath := filepath.Join(dir, "out-"+string(policy)+".jar")
		fileReport, err := DexFileToJarWithOptions(srcPath, dstPath, ConvertOptions{Policy: policy})
		if err != nil {
			t.Fatalf("DexFileToJarWithOptions(%s): %v", policy, err)
		}
		fileJar, err := os.ReadFile(dstPath)
		if err != nil {
			t.Fatalf("read output JAR: %v", err)
		}
		if !bytes.Equal(memJar, fileJar) {
			t.Fatalf("policy %s: spool JAR (%dB) differs from in-memory JAR (%dB)", policy, len(fileJar), len(memJar))
		}
		if !reflect.DeepEqual(memReport, fileReport) {
			t.Fatalf("policy %s: report mismatch:\nmem = %+v\nfile= %+v", policy, memReport, fileReport)
		}
	}

	// Verify spool handles minimal-shell dependency closure identically to memory.
	depApp := func() *model.Application {
		file := &model.File{
			Entry:  "classes.dex",
			Protos: []model.Proto{{ReturnType: "V"}},
			Classes: []model.Class{
				{
					Descriptor:  "Lexample/BrokenBase;",
					Superclass:  "Lexample/BrokenBase;", // self-cycle forces minimal shell
					AccessFlags: 0x0001,
				},
				{
					Descriptor:  "Lexample/Child;",
					Superclass:  "Lexample/BrokenBase;",
					AccessFlags: 0x0001,
					DirectMethods: []model.EncodedMethod{{
						AccessFlags: 0x0009,
						Method:      model.MethodID{Class: "Lexample/Child;", Name: "ping", ProtoIndex: 0},
						Code:        &model.Code{Instructions: []uint16{0x000e}},
					}},
				},
			},
		}
		return &model.Application{Files: []*model.File{file}}
	}

	memJar, memRep, err := applicationToJarWithPolicy(depApp(), FailureRecover)
	if err != nil {
		t.Fatalf("in-memory dependency closure: %v", err)
	}
	spool, err := newJarSpool()
	if err != nil {
		t.Fatal(err)
	}
	defer spool.close()
	entries, spoolRep, err := convertApplication(depApp(), FailureRecover, nil, spool)
	if err != nil {
		t.Fatalf("spool dependency closure: %v", err)
	}
	if err := spool.flush(); err != nil {
		t.Fatal(err)
	}
	var spoolOut bytes.Buffer
	if err := writeJarEntries(&spoolOut, spool, entries); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(memJar, spoolOut.Bytes()) {
		t.Fatalf("dependency closure spool JAR (%dB) != memory JAR (%dB)", spoolOut.Len(), len(memJar))
	}
	if spoolRep.Summary != memRep.Summary || spoolRep.StubbedClasses != memRep.StubbedClasses {
		t.Fatalf("dependency closure report mismatch: spool=%+v mem=%+v", spoolRep, memRep)
	}
}
