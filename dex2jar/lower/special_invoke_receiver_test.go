package lower

import (
	"testing"

	javaclassparser "github.com/yaklang/javajive/classparser"
	"github.com/yaklang/javajive/dex2jar/model"
)

// inspectSpecialInvokeCheckcast checks whether methodName emits CHECKCAST
// immediately before INVOKESPECIAL (for 0-arg callees, where CHECKCAST sits
// directly before INVOKESPECIAL) and returns the cast target internal name.
func inspectSpecialInvokeCheckcast(t *testing.T, raw []byte, methodName string) (hasCheckcast bool, castTarget string) {
	t.Helper()
	parsed, err := javaclassparser.Parse(raw)
	if err != nil {
		t.Fatalf("Parse class: %v", err)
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
			code := ca.Code
			for i := 0; i < len(code); {
				op := code[i]
				switch op {
				case 0xc0: // CHECKCAST u2
					if i+2 >= len(code) {
						t.Fatalf("truncated CHECKCAST in %s", methodName)
					}
					cpIdx := int(code[i+1])<<8 | int(code[i+2])
					target := parsed.ConstantPoolManager.GetClassName(cpIdx)
					if i+3 < len(code) && code[i+3] == 0xb7 { // immediately followed by INVOKESPECIAL
						return true, target
					}
					i += 3
				case 0xb7: // INVOKESPECIAL u2
					return false, ""
				case 0x15, 0x16, 0x17, 0x18, 0x19, 0x36, 0x37, 0x38, 0x39, 0x3a: // local load/store u1
					i += 2
				case 0x2a, 0x2b, 0x2c, 0x2d, 0x4b, 0x4c, 0x4d, 0x4e,
					0x1a, 0x1b, 0x1c, 0x1d, 0x3b, 0x3c, 0x3d, 0x3e,
					0xac, 0xb1, 0x03, 0x04: // 1-byte opcodes
					i++
				default:
					i++
				}
			}
		}
	}
	t.Fatalf("method %q did not emit INVOKESPECIAL", methodName)
	return false, ""
}

func TestLowerSpecialInvokeReceiverCastForSuperAndInterface(t *testing.T) {
	const (
		baseDesc       = "Ldex/spec/Base;"
		subDesc        = "Ldex/spec/Sub;"
		grandChildDesc = "Ldex/spec/GrandChild;"
		superIfaceDesc = "Ldex/spec/SuperIface;"
		ifaceDesc      = "Ldex/spec/Iface;"
		implDesc       = "Ldex/spec/Impl;"
		objDesc        = "Ljava/lang/Object;"
	)

	file := &model.File{
		Entry: "classes.dex",
		Types: []model.Type{
			{Descriptor: baseDesc},       // 0
			{Descriptor: grandChildDesc}, // 1
			{Descriptor: objDesc},        // 2
			{Descriptor: implDesc},       // 3
			{Descriptor: superIfaceDesc}, // 4
		},
		Protos: []model.Proto{
			{ReturnType: "I"}, // 0: ()I
			{ReturnType: "I", Parameters: []string{baseDesc}, ParameterTypes: []uint32{0}},       // 1: (Base)I
			{ReturnType: "I", Parameters: []string{grandChildDesc}, ParameterTypes: []uint32{1}}, // 2: (GrandChild)I
			{ReturnType: "I", Parameters: []string{objDesc}, ParameterTypes: []uint32{2}},        // 3: (Object)I
			{ReturnType: "I", Parameters: []string{implDesc}, ParameterTypes: []uint32{3}},       // 4: (Impl)I
			{ReturnType: "I", Parameters: []string{superIfaceDesc}, ParameterTypes: []uint32{4}}, // 5: (SuperIface)I
		},
		Methods: []model.MethodID{
			{Class: baseDesc, Name: "helper", ProtoIndex: 0},                 // 0
			{Class: objDesc, Name: "hashCode", ProtoIndex: 0},                // 1
			{Class: subDesc, Name: "callWithSuper", ProtoIndex: 1},           // 2
			{Class: subDesc, Name: "callWithThis", ProtoIndex: 0},            // 3
			{Class: subDesc, Name: "callWithGrandChild", ProtoIndex: 2},      // 4
			{Class: subDesc, Name: "callSuperOnObject", ProtoIndex: 3},       // 5
			{Class: superIfaceDesc, Name: "ping", ProtoIndex: 0},             // 6
			{Class: ifaceDesc, Name: "callSuperOnImpl", ProtoIndex: 4},       // 7
			{Class: ifaceDesc, Name: "callSuperOnSuperIface", ProtoIndex: 5}, // 8
		},
	}

	constZeroReturn := &model.Code{
		RegistersSize: 2,
		InsSize:       1,
		Instructions: []uint16{
			0x0012, // const/4 v0, #0
			0x000f, // return v0
		},
	}

	baseClass := model.Class{
		Descriptor:  baseDesc,
		Superclass:  objDesc,
		AccessFlags: dexPublic,
		VirtualMethods: []model.EncodedMethod{
			{AccessFlags: dexPublic, Method: file.Methods[0], Code: constZeroReturn},
		},
	}

	subClass := model.Class{
		Descriptor:  subDesc,
		Superclass:  baseDesc,
		AccessFlags: dexPublic,
		VirtualMethods: []model.EncodedMethod{
			{
				// v1=this(Sub), v2=param0(Base); invoke-super {v2}, Base.helper()I -> needs CHECKCAST dex/spec/Sub
				AccessFlags: dexPublic,
				Method:      file.Methods[2],
				Code: &model.Code{
					RegistersSize: 3,
					InsSize:       2,
					OutsSize:      1,
					Instructions: []uint16{
						0x106f, 0x0000, 0x0002, // invoke-super {v2}, Base.helper()I
						0x000a, // move-result v0
						0x000f, // return v0
					},
				},
			},
			{
				// v1=this(Sub); invoke-super {v1}, Base.helper()I -> no CHECKCAST
				AccessFlags: dexPublic,
				Method:      file.Methods[3],
				Code: &model.Code{
					RegistersSize: 2,
					InsSize:       1,
					OutsSize:      1,
					Instructions: []uint16{
						0x106f, 0x0000, 0x0001, // invoke-super {v1}, Base.helper()I
						0x000a, // move-result v0
						0x000f, // return v0
					},
				},
			},
			{
				// v1=this(Sub), v2=param0(GrandChild); invoke-super {v2}, Base.helper()I -> GrandChild <: Sub, no CHECKCAST
				AccessFlags: dexPublic,
				Method:      file.Methods[4],
				Code: &model.Code{
					RegistersSize: 3,
					InsSize:       2,
					OutsSize:      1,
					Instructions: []uint16{
						0x106f, 0x0000, 0x0002, // invoke-super {v2}, Base.helper()I
						0x000a, // move-result v0
						0x000f, // return v0
					},
				},
			},
			{
				// v1=this(Sub), v2=param0(Object); invoke-super {v2}, Object.hashCode()I -> needs CHECKCAST dex/spec/Sub
				AccessFlags: dexPublic,
				Method:      file.Methods[5],
				Code: &model.Code{
					RegistersSize: 3,
					InsSize:       2,
					OutsSize:      1,
					Instructions: []uint16{
						0x106f, 0x0001, 0x0002, // invoke-super {v2}, Object.hashCode()I
						0x000a, // move-result v0
						0x000f, // return v0
					},
				},
			},
		},
	}

	grandChildClass := model.Class{
		Descriptor:  grandChildDesc,
		Superclass:  subDesc,
		AccessFlags: dexPublic,
	}

	superIfaceClass := model.Class{
		Descriptor:  superIfaceDesc,
		Superclass:  objDesc,
		AccessFlags: dexPublic | dexInterface | dexAbstract,
		VirtualMethods: []model.EncodedMethod{
			{AccessFlags: dexPublic, Method: file.Methods[6], Code: constZeroReturn},
		},
	}

	ifaceClass := model.Class{
		Descriptor:  ifaceDesc,
		Superclass:  objDesc,
		Interfaces:  []string{superIfaceDesc},
		AccessFlags: dexPublic | dexInterface | dexAbstract,
		DirectMethods: []model.EncodedMethod{
			{
				// static (Impl)I: v1=param0(Impl); invoke-super {v1}, SuperIface.ping()I -> Impl implements Iface, no CHECKCAST
				AccessFlags: dexPublic | dexStatic,
				Method:      file.Methods[7],
				Code: &model.Code{
					RegistersSize: 2,
					InsSize:       1,
					OutsSize:      1,
					Instructions: []uint16{
						0x106f, 0x0006, 0x0001, // invoke-super {v1}, SuperIface.ping()I
						0x000a, // move-result v0
						0x000f, // return v0
					},
				},
			},
			{
				// static (SuperIface)I: v1=param0(SuperIface); invoke-super {v1}, SuperIface.ping()I -> needs CHECKCAST dex/spec/Iface
				AccessFlags: dexPublic | dexStatic,
				Method:      file.Methods[8],
				Code: &model.Code{
					RegistersSize: 2,
					InsSize:       1,
					OutsSize:      1,
					Instructions: []uint16{
						0x106f, 0x0006, 0x0001, // invoke-super {v1}, SuperIface.ping()I
						0x000a, // move-result v0
						0x000f, // return v0
					},
				},
			},
		},
	}

	implClass := model.Class{
		Descriptor:  implDesc,
		Superclass:  objDesc,
		Interfaces:  []string{ifaceDesc},
		AccessFlags: dexPublic,
	}

	file.Classes = []model.Class{baseClass, subClass, grandChildClass, superIfaceClass, ifaceClass, implClass}
	hierarchy := make(map[string]*model.Class, len(file.Classes))
	for i := range file.Classes {
		hierarchy[file.Classes[i].Descriptor] = &file.Classes[i]
	}

	subRaw, err := ClassWithOptions(file, &file.Classes[1], ClassOptions{Hierarchy: hierarchy})
	if err != nil {
		t.Fatalf("lower Sub: %v", err)
	}
	for _, tc := range []struct {
		method     string
		wantCast   bool
		wantTarget string
	}{
		{method: "callWithSuper", wantCast: true, wantTarget: "dex/spec/Sub"},
		{method: "callWithThis", wantCast: false},
		{method: "callWithGrandChild", wantCast: false},
		{method: "callSuperOnObject", wantCast: true, wantTarget: "dex/spec/Sub"},
	} {
		gotCast, gotTarget := inspectSpecialInvokeCheckcast(t, subRaw, tc.method)
		if gotCast != tc.wantCast || gotTarget != tc.wantTarget {
			t.Errorf("%s: checkcast=(%v, %q), want (%v, %q)", tc.method, gotCast, gotTarget, tc.wantCast, tc.wantTarget)
		}
	}

	ifaceRaw, err := ClassWithOptions(file, &file.Classes[4], ClassOptions{Hierarchy: hierarchy})
	if err != nil {
		t.Fatalf("lower Iface: %v", err)
	}
	for _, tc := range []struct {
		method     string
		wantCast   bool
		wantTarget string
	}{
		{method: "callSuperOnImpl", wantCast: false},
		{method: "callSuperOnSuperIface", wantCast: true, wantTarget: "dex/spec/Iface"},
	} {
		gotCast, gotTarget := inspectSpecialInvokeCheckcast(t, ifaceRaw, tc.method)
		if gotCast != tc.wantCast || gotTarget != tc.wantTarget {
			t.Errorf("%s: checkcast=(%v, %q), want (%v, %q)", tc.method, gotCast, gotTarget, tc.wantCast, tc.wantTarget)
		}
	}
}
