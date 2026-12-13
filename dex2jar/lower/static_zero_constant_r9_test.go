package lower

import (
	"testing"

	javaclassparser "github.com/yaklang/javajive/classparser"
	"github.com/yaklang/javajive/dex2jar/model"
)

func TestStaticFinalZeroConstantValueRestoredFromDEX(t *testing.T) {
	const owner = "Ldex/ZeroConst;"
	fLongOmit := model.FieldID{Class: owner, Name: "SERIAL_UID", Type: "J"}
	fIntZero := model.FieldID{Class: owner, Name: "ZERO_INT", Type: "I"}
	fBoolFalse := model.FieldID{Class: owner, Name: "FLAG_FALSE", Type: "Z"}
	fFloatOmit := model.FieldID{Class: owner, Name: "ZERO_FLOAT", Type: "F"}
	fDoubleOmit := model.FieldID{Class: owner, Name: "ZERO_DOUBLE", Type: "D"}
	fClinitSet := model.FieldID{Class: owner, Name: "FROM_CLINIT", Type: "J"}
	fNonFinal := model.FieldID{Class: owner, Name: "MUTABLE_INT", Type: "I"}
	fRefOmit := model.FieldID{Class: owner, Name: "NULL_REF", Type: "Ljava/lang/Object;"}

	protos := []model.Proto{{ReturnType: "V"}}
	methods := []model.MethodID{{Class: owner, Name: "<clinit>", ProtoIndex: 0}}

	file := &model.File{
		Entry:   "classes.dex",
		Types:   []model.Type{{Descriptor: owner}},
		Protos:  protos,
		Fields:  []model.FieldID{fIntZero, fBoolFalse, fLongOmit, fFloatOmit, fDoubleOmit, fClinitSet, fNonFinal, fRefOmit},
		Methods: methods,
	}
	// StaticValues only carries the first two explicit zeros; trailing zeros
	// (SERIAL_UID, ZERO_FLOAT, ZERO_DOUBLE, FROM_CLINIT, MUTABLE_INT, NULL_REF)
	// are omitted per the DEX static_values_off specification.
	// <clinit> writes FROM_CLINIT (field index 5) via sput-wide v0, field@5.
	class := &model.Class{
		Descriptor:  owner,
		Superclass:  "Ljava/lang/Object;",
		AccessFlags: dexPublic | dexFinal,
		StaticFields: []model.EncodedField{
			{FieldIndex: 0, AccessFlags: dexPublic | dexStatic | dexFinal, Field: fIntZero},
			{FieldIndex: 1, AccessFlags: dexPublic | dexStatic | dexFinal, Field: fBoolFalse},
			{FieldIndex: 2, AccessFlags: dexPrivate | dexStatic | dexFinal, Field: fLongOmit},
			{FieldIndex: 3, AccessFlags: dexPublic | dexStatic | dexFinal, Field: fFloatOmit},
			{FieldIndex: 4, AccessFlags: dexPublic | dexStatic | dexFinal, Field: fDoubleOmit},
			{FieldIndex: 5, AccessFlags: dexPublic | dexStatic | dexFinal, Field: fClinitSet},
			{FieldIndex: 6, AccessFlags: dexPublic | dexStatic, Field: fNonFinal},
			{FieldIndex: 7, AccessFlags: dexPublic | dexStatic | dexFinal, Field: fRefOmit},
		},
		StaticValues: []model.EncodedValue{
			{Type: model.ValueInt, Signed: 0},
			{Type: model.ValueBoolean, Boolean: false},
		},
		DirectMethods: []model.EncodedMethod{{
			MethodIndex: 0,
			AccessFlags: dexStatic | dexConstructor,
			Method:      methods[0],
			Code: &model.Code{
				RegistersSize: 2,
				// const-wide/16 v0, #7; sput-wide v0, field@5; return-void
				Instructions: []uint16{0x0016, 0x0007, 0x0068, 0x0005, 0x000e},
			},
		}},
	}
	file.Classes = []model.Class{*class}

	out, err := LowerClass(file, &file.Classes[0])
	if err != nil {
		t.Fatalf("LowerClass failed: %v", err)
	}
	parsed, err := javaclassparser.Parse(out)
	if err != nil {
		t.Fatalf("parse lowered class: %v", err)
	}

	hasConst := map[string]bool{}
	for _, f := range parsed.Fields {
		name := parsed.ConstantPoolManager.GetUtf8(int(f.NameIndex)).Value
		for _, attr := range f.Attributes {
			if _, ok := attr.(*javaclassparser.ConstantValueAttribute); ok {
				hasConst[name] = true
			}
		}
	}

	for _, wantConst := range []string{"ZERO_INT", "FLAG_FALSE", "SERIAL_UID", "ZERO_FLOAT", "ZERO_DOUBLE"} {
		if !hasConst[wantConst] {
			t.Errorf("expected ConstantValue attribute on %s, got none", wantConst)
		}
	}
	for _, wantNoConst := range []string{"FROM_CLINIT", "MUTABLE_INT", "NULL_REF"} {
		if hasConst[wantNoConst] {
			t.Errorf("unexpected ConstantValue attribute on %s", wantNoConst)
		}
	}
}

func TestClinitWrittenStaticFieldsAndRecoveryZeroConstant(t *testing.T) {
	// Nil inputs and missing <clinit> return (nil, true).
	if w, ok := clinitWrittenStaticFields(nil, nil); !ok || w != nil {
		t.Fatalf("nil clinitWrittenStaticFields = (%v, %v), want (nil, true)", w, ok)
	}

	const owner = "Ldex/FailClosedZero;"
	fLong := model.FieldID{Class: owner, Name: "UID", Type: "J"}
	protos := []model.Proto{{ReturnType: "V"}}
	methods := []model.MethodID{{Class: owner, Name: "<clinit>", ProtoIndex: 0}}
	file := &model.File{
		Entry:   "classes.dex",
		Types:   []model.Type{{Descriptor: owner}},
		Protos:  protos,
		Fields:  []model.FieldID{fLong},
		Methods: methods,
	}

	// <clinit> with nil Code must fail closed (decoded=false).
	clsNilCode := &model.Class{
		Descriptor:   owner,
		Superclass:   "Ljava/lang/Object;",
		AccessFlags:  dexPublic,
		StaticFields: []model.EncodedField{{FieldIndex: 0, AccessFlags: dexPublic | dexStatic | dexFinal, Field: fLong}},
		DirectMethods: []model.EncodedMethod{{
			MethodIndex: 0,
			AccessFlags: dexStatic | dexConstructor,
			Method:      methods[0],
			Code:        nil,
		}},
	}
	if _, ok := clinitWrittenStaticFields(file, clsNilCode); ok {
		t.Fatal("expected clinit with nil Code to fail closed")
	}

	// <clinit> with undecodable bytecode (truncated wide opcode) must fail closed.
	clsBadCode := *clsNilCode
	clsBadCode.DirectMethods = []model.EncodedMethod{{
		MethodIndex: 0,
		AccessFlags: dexStatic | dexConstructor,
		Method:      methods[0],
		Code:        &model.Code{RegistersSize: 1, Instructions: []uint16{0x0016}}, // const-wide/16 truncated
	}}
	if _, ok := clinitWrittenStaticFields(file, &clsBadCode); ok {
		t.Fatal("expected undecodable clinit bytecode to fail closed")
	}

	// No <clinit> returns (nil, true) and recovery path restores trailing-zero ConstantValue.
	clsRecovery := &model.Class{
		Descriptor:   owner,
		Superclass:   "Ljava/lang/Object;",
		AccessFlags:  dexPublic,
		StaticFields: []model.EncodedField{{FieldIndex: 0, AccessFlags: dexPublic | dexStatic | dexFinal, Field: fLong}},
		DirectMethods: []model.EncodedMethod{{
			MethodIndex: 0,
			AccessFlags: dexPublic | dexStatic,
			Method:      model.MethodID{Class: owner, Name: "broken", ProtoIndex: 0},
			Code:        &model.Code{RegistersSize: 1, Instructions: []uint16{0x00ff}},
		}},
	}
	file.Classes = []model.Class{*clsRecovery}
	if _, ok := clinitWrittenStaticFields(file, &file.Classes[0]); !ok {
		t.Fatal("expected class without <clinit> to succeed")
	}
	if needsDefaultZeroStaticConstant(nil, false, model.EncodedValue{}) {
		t.Fatal("nil field should return false")
	}
	if needsDefaultZeroStaticConstant(&clsRecovery.StaticFields[0], true, model.EncodedValue{Type: model.ValueLong, Signed: 1}) {
		t.Fatal("explicit ValueLong should not request default zero")
	}

	res, err := ClassWithPolicy(file, &file.Classes[0], ClassOptions{}, Recover)
	if err != nil {
		t.Fatalf("ClassWithPolicy Recover failed: %v", err)
	}
	parsed, err := javaclassparser.Parse(res.Bytes)
	if err != nil {
		t.Fatalf("parse recovered class: %v", err)
	}
	found := false
	for _, f := range parsed.Fields {
		for _, attr := range f.Attributes {
			if _, ok := attr.(*javaclassparser.ConstantValueAttribute); ok {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("expected recovery lowering to restore ConstantValue=0L on UID")
	}
}
