package lower

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

func TestLowerPlatformClassAssignabilityDisprovesPrunedHierarchy(t *testing.T) {
	const (
		prunedDesc = "Ldex/Pruned;"
		subDesc    = "Ldex/SubStream;"
		extSubDesc = "Ldex/ExtSub;"
		emptySup   = "Ldex/NoSuper;"
		hostDesc   = "Ldex/Caller;"
	)
	buildFixture := func(actualDesc, expectedDesc string) (*model.File, *model.Class) {
		file := &model.File{
			Entry: "classes.dex",
			Types: []model.Type{
				{Descriptor: "Ljava/lang/Object;"},
				{Descriptor: actualDesc},
				{Descriptor: expectedDesc},
				{Descriptor: hostDesc},
				{Descriptor: "V"},
			},
			Protos: []model.Proto{
				{ReturnType: "V", Parameters: []string{actualDesc}, ParameterTypes: []uint32{1}},
				{ReturnType: "V", Parameters: []string{expectedDesc}, ParameterTypes: []uint32{2}},
			},
			Methods: []model.MethodID{
				{Class: hostDesc, Name: "call", ProtoIndex: 0},
				{Class: hostDesc, Name: "consume", ProtoIndex: 1},
			},
			Classes: []model.Class{
				{Descriptor: prunedDesc, Superclass: "Ljava/lang/Object;", AccessFlags: dexPublic | dexFinal},
				{Descriptor: subDesc, Superclass: "Ljava/io/InputStream;", AccessFlags: dexPublic},
				{Descriptor: extSubDesc, Superclass: "Lexternal/UnknownStreamBase;", AccessFlags: dexPublic},
				{Descriptor: emptySup, Superclass: "", AccessFlags: dexPublic},
			},
		}
		host := &model.Class{
			Descriptor:  hostDesc,
			Superclass:  "Ljava/lang/Object;",
			AccessFlags: dexPublic,
			DirectMethods: []model.EncodedMethod{
				{
					MethodIndex: 0,
					AccessFlags: dexPublic | dexStatic,
					Method:      file.Methods[0],
					Code: &model.Code{
						RegistersSize: 1, InsSize: 1, OutsSize: 1,
						Instructions: []uint16{
							0x1071, 0x0001, 0x0000, // invoke-static {v0}, consume(expectedDesc)V
							0x000e,
						},
					},
				},
				{
					MethodIndex: 1,
					AccessFlags: dexPublic | dexStatic,
					Method:      file.Methods[1],
					Code: &model.Code{
						RegistersSize: 1, InsSize: 1, OutsSize: 0,
						Instructions: []uint16{0x000e},
					},
				},
			},
		}
		file.Classes = append(file.Classes, *host)
		return file, host
	}

	// Optimizer-pruned class extending java.lang.Object cannot be passed to a
	// known concrete/abstract platform class such as java.io.InputStream.
	for _, tc := range []struct {
		name     string
		actual   string
		expected string
		wantErr  bool
	}{
		{"pruned_object_to_inputstream", prunedDesc, "Ljava/io/InputStream;", true},
		{"platform_unrelated_to_inputstream", "Ljava/io/FileOutputStream;", "Ljava/io/InputStream;", true},
		{"empty_super_to_inputstream", emptySup, "Ljava/io/InputStream;", true},
		{"app_subclass_to_inputstream", subDesc, "Ljava/io/InputStream;", false},
		{"platform_subclass_to_inputstream", "Ljava/io/FileInputStream;", "Ljava/io/InputStream;", false},
		{"unknown_external_super_to_inputstream", extSubDesc, "Ljava/io/InputStream;", false},
		{"pruned_object_to_platform_interface", prunedDesc, "Ljava/lang/Runnable;", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, host := buildFixture(tc.actual, tc.expected)
			_, err := Class(file, host)
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "not provably assignable") {
					t.Fatalf("%s -> %s error = %v, want not provably assignable", tc.actual, tc.expected, err)
				}
			} else if err != nil {
				t.Fatalf("%s -> %s unexpectedly failed: %v", tc.actual, tc.expected, err)
			}
		})
	}

	// Recover policy must stub only the unassignable method so the emitted class
	// remains verifiable.
	file, host := buildFixture(prunedDesc, "Ljava/io/InputStream;")
	res, err := ClassWithPolicy(file, host, ClassOptions{}, Recover)
	if err != nil {
		t.Fatalf("Recover failed: %v", err)
	}
	if len(res.StubbedMethods) != 1 || res.StubbedMethods[0].Method != "call" {
		t.Fatalf("StubbedMethods = %+v, want [call]", res.StubbedMethods)
	}
}
