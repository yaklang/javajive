package lower

import (
	"testing"

	javaclassparser "github.com/yaklang/javajive/classparser"
	"github.com/yaklang/javajive/dex2jar/model"
)

func TestLowerBlock0LoopHeaderPreservesSuperclassInvokeTarget(t *testing.T) {
	// Reproduces a loop header at PC 0 whose parameter starts as IOException
	// and is reassigned to Throwable.getCause() along the back-edge to PC 0.
	// Lowering must keep invokevirtual java/lang/Throwable.getCause (not retarget
	// to java/io/IOException.getCause) and must emit a valid StackMapTable frame.
	file := &model.File{
		Entry: "classes.dex",
		Types: []model.Type{
			{Descriptor: "Ljava/io/IOException;"},
			{Descriptor: "Ljava/lang/Throwable;"},
		},
		Protos: []model.Proto{
			{ReturnType: "Z", Parameters: []string{"Ljava/io/IOException;"}, ParameterTypes: []uint32{0}},
			{ReturnType: "Ljava/lang/Throwable;"},
		},
		Methods: []model.MethodID{
			{Class: "Ldemo/ExceptionLoop;", Name: "walkCauses", ProtoIndex: 0},
			{Class: "Ljava/lang/Throwable;", Name: "getCause", ProtoIndex: 1},
		},
	}
	cls := model.Class{
		Descriptor:  "Ldemo/ExceptionLoop;",
		Superclass:  "Ljava/lang/Object;",
		AccessFlags: dexPublic,
		DirectMethods: []model.EncodedMethod{
			{
				AccessFlags: dexPublic | dexStatic,
				Method:      file.Methods[0],
				Code: &model.Code{
					RegistersSize: 2,
					InsSize:       1,
					OutsSize:      1,
					Instructions: []uint16{
						0x0138, 0x0007, // 0: if-eqz v1, +7 -> pc 7
						0x106e, 0x0001, 0x0001, // 2: invoke-virtual {v1}, Throwable.getCause()
						0x010c, // 5: move-result-object v1
						0xfa28, // 6: goto -6 -> pc 0
						0x0012, // 7: const/4 v0, 0
						0x000f, // 8: return v0
					},
				},
			},
		},
	}
	file.Classes = []model.Class{cls}
	hierarchy := map[string]*model.Class{cls.Descriptor: &file.Classes[0]}
	raw, err := ClassWithOptions(file, &file.Classes[0], ClassOptions{Hierarchy: hierarchy})
	if err != nil {
		t.Fatalf("ClassWithOptions() failed: %v", err)
	}
	parsed, err := javaclassparser.Parse(raw)
	if err != nil {
		t.Fatalf("Parse() failed: %v", err)
	}
	foundInvoke := false
	for _, m := range parsed.Methods {
		utf8 := parsed.ConstantPoolManager.GetUtf8(int(m.NameIndex))
		if utf8 == nil || utf8.Value != "walkCauses" {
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
						owner := parsed.ConstantPoolManager.GetClassName(int(ref.ClassIndex))
						foundInvoke = true
						if owner != "java/lang/Throwable" {
							t.Fatalf("walkCauses INVOKEVIRTUAL owner = %q, want java/lang/Throwable", owner)
						}
					}
				}
			}
		}
	}
	if !foundInvoke {
		t.Fatal("walkCauses did not emit INVOKEVIRTUAL")
	}
}
