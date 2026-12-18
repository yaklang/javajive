package javaclassparser

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/internal/workbudget"
)

// TestLongtailScanBytecodeFastPaths verifies the zero-allocation ScanBytecode
// conversions for methodHasPatternSwitch (BootstrapMethods pre-filter + invalid
// bytecode fail-closed) and nativeLegacyForestCode (methodref validation +
// MajorVersion < 51 invokedynamic rejection + corrupt bytecode rejection).
func TestLongtailScanBytecodeFastPaths(t *testing.T) {
	utf8 := func(s string) *ConstantUtf8Info {
		return &ConstantUtf8Info{Value: s, Raw: []byte(s)}
	}
	// 1. methodHasPatternSwitch rejects classes whose BootstrapMethods only
	//    contain non-switch bootstraps (e.g. StringConcatFactory) without
	//    decoding method bytecode, and fails closed on corrupt bytecode even
	//    when SwitchBootstraps is present.
	makeBSMClass := func(owner, method, desc, callName string) *ClassObject {
		return &ClassObject{
			MajorVersion: 65,
			ConstantPool: []ConstantInfo{
				utf8(owner),                      // #1
				&ConstantClassInfo{NameIndex: 1}, // #2
				utf8(method),                     // #3
				utf8(desc),                       // #4
				&ConstantNameAndTypeInfo{NameIndex: 3, DescriptorIndex: 4},                                               // #5
				&ConstantMethodrefInfo{ConstantMemberrefInfo: ConstantMemberrefInfo{ClassIndex: 2, NameAndTypeIndex: 5}}, // #6
				&ConstantMethodHandleInfo{ReferenceKind: 6, ReferenceIndex: 6},                                           // #7
				utf8(callName),                 // #8
				utf8("(Ljava/lang/Object;I)I"), // #9
				&ConstantNameAndTypeInfo{NameIndex: 8, DescriptorIndex: 9},                    // #10
				&ConstantInvokeDynamicInfo{BootstrapMethodAttrIndex: 0, NameAndTypeIndex: 10}, // #11
			},
			Attributes: []AttributeInfo{
				&BootstrapMethodsAttribute{
					BootstrapMethods: []*BootstrapMethod{{BootstrapMethodRef: 7}},
				},
			},
		}
	}

	validIndyCode := []byte{byte(core.OP_INVOKEDYNAMIC), 0, 11, 0, 0, byte(core.OP_IRETURN)}
	corruptIndyCode := []byte{byte(core.OP_INVOKEDYNAMIC), 0, 11, 0, 0, 0xFF} // invalid trailing opcode

	concatObj := makeBSMClass("java/lang/invoke/StringConcatFactory", "makeConcatWithConstants", "(Ljava/lang/invoke/MethodHandles$Lookup;Ljava/lang/String;Ljava/lang/invoke/MethodType;Ljava/lang/String;[Ljava/lang/Object;)Ljava/lang/invoke/CallSite;", "makeConcatWithConstants")
	mConcat := &MemberInfo{Attributes: []AttributeInfo{&CodeAttribute{Code: validIndyCode}}}
	if methodHasPatternSwitch(concatObj, mConcat) {
		t.Fatal("StringConcatFactory bootstrap must not be classified as pattern switch")
	}

	switchObj := makeBSMClass("java/lang/runtime/SwitchBootstraps", "typeSwitch", "(Ljava/lang/invoke/MethodHandles$Lookup;Ljava/lang/String;Ljava/lang/invoke/MethodType;[Ljava/lang/Object;)Ljava/lang/invoke/CallSite;", "typeSwitch")
	mSwitch := &MemberInfo{Attributes: []AttributeInfo{&CodeAttribute{Code: validIndyCode}}}
	if !methodHasPatternSwitch(switchObj, mSwitch) {
		t.Fatal("valid SwitchBootstraps.typeSwitch must be detected")
	}
	mCorrupt := &MemberInfo{Attributes: []AttributeInfo{&CodeAttribute{Code: corruptIndyCode}}}
	if methodHasPatternSwitch(switchObj, mCorrupt) {
		t.Fatal("corrupt trailing bytecode must fail closed in methodHasPatternSwitch")
	}

	// 2. nativeLegacyForestCode validates ConstantMethodrefInfo for
	//    invokestatic/invokespecial, rejects invokedynamic before class major 51,
	//    and rejects truncated/corrupt bytecode.
	legacyObj := &ClassObject{
		MajorVersion: 50,
		ConstantPool: []ConstantInfo{
			utf8("pkg/A"),                    // #1
			&ConstantClassInfo{NameIndex: 1}, // #2
			utf8("m"),                        // #3
			utf8("()V"),                      // #4
			&ConstantNameAndTypeInfo{NameIndex: 3, DescriptorIndex: 4},                                               // #5
			&ConstantMethodrefInfo{ConstantMemberrefInfo: ConstantMemberrefInfo{ClassIndex: 2, NameAndTypeIndex: 5}}, // #6
		},
	}
	budget := workbudget.New(nil, workbudget.Limits{})
	if !nativeLegacyForestCode(legacyObj, &CodeAttribute{Code: []byte{byte(core.OP_INVOKESTATIC), 0, 6, byte(core.OP_RETURN)}}, budget) {
		t.Fatal("valid invokestatic methodref must pass nativeLegacyForestCode")
	}
	if nativeLegacyForestCode(legacyObj, &CodeAttribute{Code: []byte{byte(core.OP_INVOKEDYNAMIC), 0, 1, 0, 0, byte(core.OP_RETURN)}}, budget) {
		t.Fatal("invokedynamic in MajorVersion 50 must be rejected")
	}
	if nativeLegacyForestCode(legacyObj, &CodeAttribute{Code: []byte{byte(core.OP_INVOKESPECIAL), 0, 2, byte(core.OP_RETURN)}}, budget) {
		t.Fatal("non-Methodref invokespecial target must be rejected")
	}
	if nativeLegacyForestCode(legacyObj, &CodeAttribute{Code: []byte{byte(core.OP_INVOKESTATIC), 0}}, budget) {
		t.Fatal("truncated bytecode must be rejected")
	}
}
