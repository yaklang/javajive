package ir

import (
	"testing"

	"github.com/yaklang/javajive/dex2jar/model"
)

func TestCategorySolverMergesBlock0LoopHeaderBackEdge(t *testing.T) {
	// Loop header at PC 0:
	//   0000: if-eqz v0, +0006 (pc 6)
	//   0002: invoke-virtual {v0}, Ljava/lang/Throwable;->getCause()Ljava/lang/Throwable;
	//   0005: move-result-object v0
	//   0006: if-nez v0, -0006 (pc 0)
	//   0008: return-void
	// Parameter v0 enters as Ljava/io/IOException;, while the back-edge to PC 0
	// carries Ljava/lang/Throwable;. Block 0 must merge the back-edge with entry.
	file := &model.File{
		Entry: "classes.dex",
		Types: []model.Type{
			{Descriptor: "Ljava/io/IOException;"},
			{Descriptor: "Ljava/lang/Throwable;"},
		},
		Protos: []model.Proto{
			{ReturnType: "V", Parameters: []string{"Ljava/io/IOException;"}, ParameterTypes: []uint32{0}},
			{ReturnType: "Ljava/lang/Throwable;"},
		},
		Methods: []model.MethodID{
			{Class: "Ldemo/LoopHeader;", Name: "walk", ProtoIndex: 0},
			{Class: "Ljava/lang/Throwable;", Name: "getCause", ProtoIndex: 1},
		},
	}
	cls := &model.Class{Descriptor: "Ldemo/LoopHeader;"}
	method := &model.EncodedMethod{
		AccessFlags: dexAccessStatic,
		Method:      file.Methods[0],
		Code: &model.Code{
			RegistersSize: 1,
			InsSize:       1,
			OutsSize:      1,
			Instructions: []uint16{
				0x0038, 0x0008, // 0: if-eqz v0, +8 -> pc 8 (return-void)
				0x106e, 0x0001, 0x0000, // 2: invoke-virtual {v0}, Throwable.getCause()
				0x000c, // 5: move-result-object v0
				0xfa28, // 6: goto -6 -> pc 0
				0x000e, // 7: unreachable pad? wait: 6 is 1-unit goto (pc 6 -> 6-6=0), pc 7 is return-void!
			},
		},
	}
	// Fix branch target at pc 0 to jump +7 -> pc 7 (return-void).
	method.Code.Instructions[1] = 0x0007

	fn, err := Build(Input{File: file, Class: cls, Method: method})
	if err != nil {
		t.Fatalf("Build() failed: %v", err)
	}
	if len(fn.Blocks) < 2 {
		t.Fatalf("expected >= 2 blocks, got %d", len(fn.Blocks))
	}
	if len(fn.Blocks[0].Predecessors) == 0 {
		t.Fatalf("expected block 0 to have loop back-edge predecessor")
	}
	got := fn.Blocks[0].Entry[0]
	if got.Kind != Reference || got.Descriptor == "Ljava/io/IOException;" {
		t.Fatalf("block 0 entry[0] = %+v, want merged reference (not stale Ljava/io/IOException;)", got)
	}
	if got.Descriptor != "Ljava/lang/Object;" {
		t.Fatalf("block 0 entry[0] descriptor = %q, want Ljava/lang/Object;", got.Descriptor)
	}
}

func TestCategorySolverMergesBlock0SelfLoopBackEdge(t *testing.T) {
	// Single-block self-loop at PC 0:
	//   0000: invoke-virtual {v0}, Ljava/lang/Throwable;->getCause()Ljava/lang/Throwable;
	//   0003: move-result-object v0
	//   0004: goto -4 (pc 0)
	file := &model.File{
		Entry: "classes.dex",
		Types: []model.Type{
			{Descriptor: "Ljava/io/IOException;"},
			{Descriptor: "Ljava/lang/Throwable;"},
		},
		Protos: []model.Proto{
			{ReturnType: "V", Parameters: []string{"Ljava/io/IOException;"}, ParameterTypes: []uint32{0}},
			{ReturnType: "Ljava/lang/Throwable;"},
		},
		Methods: []model.MethodID{
			{Class: "Ldemo/SelfLoop;", Name: "spin", ProtoIndex: 0},
			{Class: "Ljava/lang/Throwable;", Name: "getCause", ProtoIndex: 1},
		},
	}
	cls := &model.Class{Descriptor: "Ldemo/SelfLoop;"}
	method := &model.EncodedMethod{
		AccessFlags: dexAccessStatic,
		Method:      file.Methods[0],
		Code: &model.Code{
			RegistersSize: 1,
			InsSize:       1,
			OutsSize:      1,
			Instructions: []uint16{
				0x106e, 0x0001, 0x0000, // 0: invoke-virtual {v0}, Throwable.getCause()
				0x000c, // 3: move-result-object v0
				0xfc28, // 4: goto -4 -> pc 0
			},
		},
	}
	fn, err := Build(Input{File: file, Class: cls, Method: method})
	if err != nil {
		t.Fatalf("Build() failed: %v", err)
	}
	if len(fn.Blocks) != 1 {
		t.Fatalf("expected single self-loop block, got %d", len(fn.Blocks))
	}
	got := fn.Blocks[0].Entry[0]
	if got.Kind != Reference || got.Descriptor != "Ljava/lang/Object;" {
		t.Fatalf("single-block self-loop entry[0] = %+v, want Reference Ljava/lang/Object;", got)
	}
}
