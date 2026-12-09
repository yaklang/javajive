package lower

import (
	"testing"

	javaclassparser "github.com/yaklang/javajive/classparser"
	"github.com/yaklang/javajive/dex2jar/model"
)

func TestLowerCrossPackageProtectedVirtualInvokeRetargetsSubclass(t *testing.T) {
	const (
		// External known platform superclass hierarchy:
		// app/ui/CustomPanel extends android/view/ViewGroup extends android/view/View
		// app/widget/CustomSwitch extends android/widget/CompoundButton -> Button -> TextView -> View
		panelDesc   = "Lapp/ui/CustomPanel;"
		switchDesc  = "Lapp/widget/CustomSwitch;"
		pkgPrivDesc = "Lapp/other/HiddenSwitch;"
		shadowDesc  = "Lapp/other/ShadowSwitch;"

		// In-DEX protected superclass hierarchy:
		// base/Base declares protected hook()V and public open()V
		// base/SamePkgCaller extends base/Base (same package as Base)
		// caller/CrossPkgCaller extends base/Base (different package from Base)
		// sub/PublicSub extends base/Base (overrides hook()V as public)
		baseDesc        = "Lbase/Base;"
		samePkgDesc     = "Lbase/SamePkgCaller;"
		crossCallerDesc = "Lcaller/CrossPkgCaller;"
		publicSubDesc   = "Lsub/PublicSub;"
		subCallerDesc   = "Lcaller/SubOfCrossCaller;"
	)

	file := &model.File{
		Entry: "classes.dex",
		Types: []model.Type{
			{Descriptor: switchDesc},      // 0
			{Descriptor: pkgPrivDesc},     // 1
			{Descriptor: shadowDesc},      // 2
			{Descriptor: publicSubDesc},   // 3
			{Descriptor: subCallerDesc},   // 4
			{Descriptor: crossCallerDesc}, // 5
		},
		Protos: []model.Proto{
			{ReturnType: "V"}, // 0: ()V
			{ReturnType: "V", Parameters: []string{switchDesc}, ParameterTypes: []uint32{0}},    // 1: (CustomSwitch)V
			{ReturnType: "V", Parameters: []string{pkgPrivDesc}, ParameterTypes: []uint32{1}},   // 2: (HiddenSwitch)V
			{ReturnType: "V", Parameters: []string{shadowDesc}, ParameterTypes: []uint32{2}},    // 3: (ShadowSwitch)V
			{ReturnType: "V", Parameters: []string{publicSubDesc}, ParameterTypes: []uint32{3}}, // 4: (PublicSub)V
			{ReturnType: "V", Parameters: []string{subCallerDesc}, ParameterTypes: []uint32{4}}, // 5: (SubOfCrossCaller)V
		},
		Methods: []model.MethodID{
			{Class: "Landroid/view/View;", Name: "onSaveInstanceState", ProtoIndex: 0}, // 0
			{Class: baseDesc, Name: "hook", ProtoIndex: 0},                             // 1
			{Class: baseDesc, Name: "open", ProtoIndex: 0},                             // 2
			{Class: "Ljava/lang/Object;", Name: "finalize", ProtoIndex: 0},             // 3
			{Class: panelDesc, Name: "callPublicSwitch", ProtoIndex: 1},                // 4
			{Class: panelDesc, Name: "callHiddenSwitch", ProtoIndex: 2},                // 5
			{Class: panelDesc, Name: "callShadowSwitch", ProtoIndex: 3},                // 6
			{Class: crossCallerDesc, Name: "callProtectedCrossPkg", ProtoIndex: 4},     // 7
			{Class: crossCallerDesc, Name: "callPublicCrossPkg", ProtoIndex: 4},        // 8
			{Class: crossCallerDesc, Name: "callProtectedOnSub", ProtoIndex: 5},        // 9
			{Class: crossCallerDesc, Name: "callFinalize", ProtoIndex: 4},              // 10
			{Class: samePkgDesc, Name: "callProtectedSamePkg", ProtoIndex: 4},          // 11
			{Class: shadowDesc, Name: "onSaveInstanceState", ProtoIndex: 0},            // 12 (private shadow)
			{Class: publicSubDesc, Name: "hook", ProtoIndex: 0},                        // 13
		},
	}

	invokeVoid := func(methodIdx uint16) *model.Code {
		return &model.Code{
			RegistersSize: 1,
			InsSize:       1,
			OutsSize:      1,
			Instructions: []uint16{
				0x106e, methodIdx, 0x0000, // invoke-virtual {v0}, methodIdx
				0x000e, // return-void
			},
		}
	}

	panelClass := model.Class{
		Descriptor:  panelDesc,
		Superclass:  "Landroid/view/ViewGroup;",
		AccessFlags: dexPublic,
		DirectMethods: []model.EncodedMethod{
			{AccessFlags: dexPublic | dexStatic, Method: file.Methods[4], Code: invokeVoid(0)},
			{AccessFlags: dexPublic | dexStatic, Method: file.Methods[5], Code: invokeVoid(0)},
			{AccessFlags: dexPublic | dexStatic, Method: file.Methods[6], Code: invokeVoid(0)},
		},
	}
	switchClass := model.Class{
		Descriptor:  switchDesc,
		Superclass:  "Landroid/widget/CompoundButton;",
		AccessFlags: dexPublic,
	}
	// Package-private class in another package extending public CompoundButton:
	// must skip HiddenSwitch and target accessible public platform ancestor CompoundButton.
	pkgPrivClass := model.Class{
		Descriptor:  pkgPrivDesc,
		Superclass:  "Landroid/widget/CompoundButton;",
		AccessFlags: 0,
	}
	// Public class declaring a private method with the same name as the protected base:
	// must skip ShadowSwitch and target CompoundButton above it.
	shadowClass := model.Class{
		Descriptor:  shadowDesc,
		Superclass:  "Landroid/widget/CompoundButton;",
		AccessFlags: dexPublic,
		DirectMethods: []model.EncodedMethod{
			{AccessFlags: dexPrivate, Method: file.Methods[12]},
		},
	}
	baseClass := model.Class{
		Descriptor:  baseDesc,
		Superclass:  "Ljava/lang/Object;",
		AccessFlags: dexPublic,
		VirtualMethods: []model.EncodedMethod{
			{AccessFlags: dexProtected, Method: file.Methods[1]},
			{AccessFlags: dexPublic, Method: file.Methods[2]},
		},
	}
	publicSubClass := model.Class{
		Descriptor:  publicSubDesc,
		Superclass:  baseDesc,
		AccessFlags: dexPublic,
		VirtualMethods: []model.EncodedMethod{
			{AccessFlags: dexPublic, Method: file.Methods[13]},
		},
	}
	crossCallerClass := model.Class{
		Descriptor:  crossCallerDesc,
		Superclass:  baseDesc,
		AccessFlags: dexPublic,
		DirectMethods: []model.EncodedMethod{
			{AccessFlags: dexPublic | dexStatic, Method: file.Methods[7], Code: invokeVoid(1)},
			{AccessFlags: dexPublic | dexStatic, Method: file.Methods[8], Code: invokeVoid(2)},
			{AccessFlags: dexPublic | dexStatic, Method: file.Methods[9], Code: invokeVoid(1)},
			{AccessFlags: dexPublic | dexStatic, Method: file.Methods[10], Code: invokeVoid(3)},
		},
	}
	subCallerClass := model.Class{
		Descriptor:  subCallerDesc,
		Superclass:  crossCallerDesc,
		AccessFlags: dexPublic,
	}
	samePkgClass := model.Class{
		Descriptor:  samePkgDesc,
		Superclass:  baseDesc,
		AccessFlags: dexPublic,
		DirectMethods: []model.EncodedMethod{
			{AccessFlags: dexPublic | dexStatic, Method: file.Methods[11], Code: invokeVoid(1)},
		},
	}

	file.Classes = []model.Class{
		panelClass, switchClass, pkgPrivClass, shadowClass,
		baseClass, publicSubClass, crossCallerClass, subCallerClass, samePkgClass,
	}
	hierarchy := make(map[string]*model.Class, len(file.Classes))
	for i := range file.Classes {
		hierarchy[file.Classes[i].Descriptor] = &file.Classes[i]
	}
	opts := ClassOptions{Hierarchy: hierarchy}

	inspectVirtualOwner := func(raw []byte, methodName string) string {
		t.Helper()
		parsed, err := javaclassparser.Parse(raw)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		for _, m := range parsed.Methods {
			utf8 := parsed.ConstantPoolManager.GetUtf8(int(m.NameIndex))
			if utf8 == nil || utf8.Value != methodName {
				continue
			}
			for _, attr := range m.Attributes {
				ca, ok := attr.(*javaclassparser.CodeAttribute)
				if !ok {
					continue
				}
				for i := 0; i+2 < len(ca.Code); i++ {
					if ca.Code[i] == 0xb6 {
						cpIdx := int(ca.Code[i+1])<<8 | int(ca.Code[i+2])
						if ref, ok := parsed.ConstantPool[cpIdx-1].(*javaclassparser.ConstantMethodrefInfo); ok {
							return parsed.ConstantPoolManager.GetClassName(int(ref.ClassIndex))
						}
					}
				}
			}
		}
		t.Fatalf("method %q did not emit INVOKEVIRTUAL", methodName)
		return ""
	}

	rawPanel, err := ClassWithOptions(file, &file.Classes[0], opts)
	if err != nil {
		t.Fatalf("lower panel: %v", err)
	}
	if got := inspectVirtualOwner(rawPanel, "callPublicSwitch"); got != "app/widget/CustomSwitch" {
		t.Fatalf("callPublicSwitch owner = %q, want app/widget/CustomSwitch", got)
	}
	if got := inspectVirtualOwner(rawPanel, "callHiddenSwitch"); got != "android/widget/CompoundButton" {
		t.Fatalf("callHiddenSwitch owner = %q, want android/widget/CompoundButton", got)
	}
	if got := inspectVirtualOwner(rawPanel, "callShadowSwitch"); got != "android/widget/CompoundButton" {
		t.Fatalf("callShadowSwitch owner = %q, want android/widget/CompoundButton", got)
	}

	rawCross, err := ClassWithOptions(file, &file.Classes[6], opts)
	if err != nil {
		t.Fatalf("lower crossCaller: %v", err)
	}
	if got := inspectVirtualOwner(rawCross, "callProtectedCrossPkg"); got != "sub/PublicSub" {
		t.Fatalf("callProtectedCrossPkg owner = %q, want sub/PublicSub", got)
	}
	if got := inspectVirtualOwner(rawCross, "callPublicCrossPkg"); got != "base/Base" {
		t.Fatalf("callPublicCrossPkg owner = %q, want base/Base", got)
	}
	if got := inspectVirtualOwner(rawCross, "callProtectedOnSub"); got != "base/Base" {
		t.Fatalf("callProtectedOnSub owner = %q, want base/Base (assignable to current class)", got)
	}
	if got := inspectVirtualOwner(rawCross, "callFinalize"); got != "sub/PublicSub" {
		t.Fatalf("callFinalize owner = %q, want sub/PublicSub", got)
	}

	rawSame, err := ClassWithOptions(file, &file.Classes[8], opts)
	if err != nil {
		t.Fatalf("lower samePkg: %v", err)
	}
	if got := inspectVirtualOwner(rawSame, "callProtectedSamePkg"); got != "base/Base" {
		t.Fatalf("callProtectedSamePkg owner = %q, want base/Base (same package)", got)
	}
}
