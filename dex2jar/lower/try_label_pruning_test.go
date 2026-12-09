package lower

import (
	"testing"

	javaclassparser "github.com/yaklang/javajive/classparser"
	"github.com/yaklang/javajive/dex2jar/model"
)

func TestLowerTryLabelPruningPreservesTryFreeAndProtectedMethods(t *testing.T) {
	file := &model.File{
		Types: []model.Type{
			{Descriptor: "LDemo;"},
			{Descriptor: "Ljava/lang/Object;"},
			{Descriptor: "Ljava/lang/ArithmeticException;"},
			{Descriptor: "I"},
		},
		Protos: []model.Proto{
			{ReturnType: "I", Parameters: []string{"I", "I"}, ParameterTypes: []uint32{3, 3}},
		},
		Classes: []model.Class{{
			Descriptor: "LDemo;",
			Superclass: "Ljava/lang/Object;",
			DirectMethods: []model.EncodedMethod{
				{
					// Try-free method: must lower cleanly with zero per-insn try labels.
					Method:      model.MethodID{Class: "LDemo;", Name: "add", ProtoIndex: 0},
					AccessFlags: 0x0009, // public static
					Code: &model.Code{
						RegistersSize: 3,
						InsSize:       2,
						Instructions: []uint16{
							0x0090, 0x0201, // add-int v0, v1, v2
							0x000f, // return v0
						},
					},
				},
				{
					// Try-protected method: mixes non-throwing const/4 and throwing div-int.
					Method:      model.MethodID{Class: "LDemo;", Name: "safeDiv", ProtoIndex: 0},
					AccessFlags: 0x0009, // public static
					Code: &model.Code{
						RegistersSize: 3,
						InsSize:       2,
						Instructions: []uint16{
							0x0012,         // 0: const/4 v0, 0 (non-throwing inside try)
							0x0093, 0x0201, // 1: div-int v0, v1, v2 (throwing inside try)
							0x000f, // 3: return v0
							0x000d, // 4: move-exception v0
							0x1012, // 5: const/4 v0, 1
							0x000f, // 6: return v0
						},
						Tries: []model.Try{{
							StartAddress:     0,
							InstructionCount: 4,
							Handler: model.CatchHandler{
								Handlers: []model.TypedHandler{{
									Type:    "Ljava/lang/ArithmeticException;",
									Address: 4,
								}},
							},
						}},
					},
				},
			},
		}},
	}

	raw, err := Class(file, &file.Classes[0])
	if err != nil {
		t.Fatalf("lower.Class failed: %v", err)
	}
	parsed, err := javaclassparser.Parse(raw)
	if err != nil {
		t.Fatalf("javaclassparser.Parse failed: %v", err)
	}
	var sawAdd, sawSafeDiv bool
	for _, m := range parsed.Methods {
		name := parsed.ConstantPoolManager.GetUtf8(int(m.NameIndex)).Value
		var code *javaclassparser.CodeAttribute
		for _, attr := range m.Attributes {
			if c, ok := attr.(*javaclassparser.CodeAttribute); ok {
				code = c
				break
			}
		}
		if code == nil {
			continue
		}
		switch name {
		case "add":
			sawAdd = true
			if len(code.ExceptionTable) != 0 {
				t.Fatalf("add expected 0 exception entries, got %d", len(code.ExceptionTable))
			}
		case "safeDiv":
			sawSafeDiv = true
			if len(code.ExceptionTable) != 1 {
				t.Fatalf("safeDiv expected 1 exception entry, got %d", len(code.ExceptionTable))
			}
			entry := code.ExceptionTable[0]
			if entry.StartPc >= entry.EndPc {
				t.Fatalf("safeDiv invalid exception range [%d,%d)", entry.StartPc, entry.EndPc)
			}
		}
	}
	if !sawAdd || !sawSafeDiv {
		t.Fatalf("missing lowered methods: add=%v safeDiv=%v", sawAdd, sawSafeDiv)
	}
}
