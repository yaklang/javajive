package core

import (
	"slices"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	utils2 "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestStructuringAttemptPreservesNonStaticFunctionType(t *testing.T) {
	// Non-static method: boolean f(boolean flag) { return flag; }
	// 0: iload_1
	// 1: ireturn
	code := []byte{OP_ILOAD_1, OP_IRETURN}
	origParam := types.NewJavaPrimer(types.JavaBoolean)
	origRet := types.NewJavaPrimer(types.JavaBoolean)
	origFuncType := types.NewJavaFuncType("check", []types.JavaType{origParam}, origRet)

	d := NewDecompiler(code, nil)
	d.FunctionContext.ClassName = "example.Box"
	d.FunctionContext.FunctionName = "check"
	d.FunctionContext.IsStatic = false
	d.FunctionType = origFuncType
	d.FunctionContext.FunctionType = origFuncType

	run := func(dec *Decompiler) {
		t.Helper()
		if err := dec.ParseOpcode(); err != nil {
			t.Fatalf("ParseOpcode: %v", err)
		}
		if err := dec.ScanJmp(); err != nil {
			t.Fatalf("ScanJmp: %v", err)
		}
		if err := dec.DropUnreachableOpcode(); err != nil {
			t.Fatalf("DropUnreachableOpcode: %v", err)
		}
		if _, err := dec.BuildSemanticCFG(); err != nil {
			t.Fatalf("BuildSemanticCFG: %v", err)
		}
		if err := dec.CalcOpcodeStackInfo(); err != nil {
			t.Fatalf("CalcOpcodeStackInfo: %v", err)
		}
	}

	run(d)
	if len(origFuncType.ParamTypes) != 1 {
		t.Fatalf("original FunctionType.ParamTypes mutated in place: len=%d, want 1", len(origFuncType.ParamTypes))
	}
	if len(d.FunctionType.ParamTypes) != 2 {
		t.Fatalf("first attempt FunctionType.ParamTypes len=%d, want 2 [this, boolean]", len(d.FunctionType.ParamTypes))
	}

	retry := d.newStructuringAttempt()
	if retry.FunctionType != origFuncType {
		t.Fatal("newStructuringAttempt did not restore original un-prepended FunctionType")
	}
	run(retry)
	if len(origFuncType.ParamTypes) != 1 {
		t.Fatalf("original FunctionType.ParamTypes mutated on retry: len=%d, want 1", len(origFuncType.ParamTypes))
	}
	if len(retry.FunctionType.ParamTypes) != 2 {
		t.Fatalf("retry attempt double-prepended receiver: ParamTypes len=%d, want 2", len(retry.FunctionType.ParamTypes))
	}
	if p, ok := retry.FunctionType.ParamTypes[1].RawType().(*types.JavaPrimer); !ok || p.Name != types.JavaBoolean {
		t.Fatalf("retry ParamTypes[1] = %v, want boolean", retry.FunctionType.ParamTypes[1])
	}
}

func TestInlinePrivateBranchPrimitiveArrayDefinitions(t *testing.T) {
	charArrTyp := types.NewJavaArrayType(types.NewJavaPrimer(types.JavaChar))
	buildCase := func(storeOpCode int) (*Decompiler, *values.FunctionCallExpression, *values.NewExpression, *Node) {
		array := values.NewNewExpression(charArrTyp)
		array.Length = []values.JavaValue{values.NewJavaLiteral(2, types.NewJavaPrimer(types.JavaInteger))}
		array.Initializer = []values.JavaValue{
			values.NewJavaLiteral('+', types.NewJavaPrimer(types.JavaChar)),
			values.NewJavaLiteral('-', types.NewJavaPrimer(types.JavaChar)),
		}
		array.HasOriginPC, array.OriginPC = true, 4
		array.HasEvaluationEndPC, array.EvaluationEndPC = true, 14

		ref := values.NewJavaRef(utils2.NewRootVariableId(), array, charArrTyp)
		ref.VarUid = "arr_tmp"
		call := &values.FunctionCallExpression{
			Kind:         values.InvokeStatic,
			IsStatic:     true,
			ClassName:    "example.Matcher",
			FunctionName: "hasAny",
			Descriptor:   "([C)Z",
			FuncType:     types.NewJavaFuncType("hasAny", []types.JavaType{charArrTyp}, types.NewJavaPrimer(types.JavaBoolean)),
			HasOriginPC:  true,
			OriginPC:     16,
			Arguments:    []values.JavaValue{ref},
		}

		alloc := &OpCode{Id: 1, CurrentOffset: 4, Instr: &Instruction{OpCode: OP_NEWARRAY}}
		store0 := &OpCode{Id: 2, CurrentOffset: 8, Instr: &Instruction{OpCode: storeOpCode}, stackConsumed: []values.JavaValue{array.Initializer[0], values.NewJavaLiteral(0, types.NewJavaPrimer(types.JavaInteger)), ref}}
		store1 := &OpCode{Id: 3, CurrentOffset: 14, Instr: &Instruction{OpCode: storeOpCode}, stackConsumed: []values.JavaValue{array.Initializer[1], values.NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger)), ref}}
		invoke := &OpCode{Id: 4, CurrentOffset: 16, Instr: &Instruction{OpCode: OP_INVOKESTATIC}, stackConsumed: []values.JavaValue{ref}}
		LinkOpcode(alloc, store0)
		LinkOpcode(store0, store1)
		LinkOpcode(store1, invoke)

		entry := NewNode(statements.NewMiddleStatement("start", nil))
		entry.Id = 0
		assignNode := NewNode(statements.NewAssignStatement(ref, array, true))
		assignNode.Id = 1
		invokeNode := NewNode(statements.NewReturnStatement(call))
		invokeNode.Id = 2
		entry.AddNext(assignNode)
		assignNode.AddNext(invokeNode)

		d := NewDecompiler(nil, nil)
		d.opCodes = []*OpCode{alloc, store0, store1, invoke}
		d.opcodeToSimulateStack = map[*OpCode]*StackSimulationImpl{
			alloc:  nil,
			store0: nil,
			store1: nil,
			invoke: nil,
		}
		d.CurrentId = 5
		d.rebuildOpcodeOffsetsByID()
		d.RootNode = entry
		d.branchArrayCalls = []branchArrayCall{{
			call:     call,
			argIndex: 0,
			ref:      ref,
			array:    array,
		}}
		return d, call, array, entry
	}

	// Valid primitive OP_NEWARRAY + OP_CASTORE must inline cleanly.
	d, call, array, entry := buildCase(OP_CASTORE)
	if inlined := d.InlinePrivateBranchArrayDefinitions(); inlined != 1 {
		t.Fatalf("InlinePrivateBranchArrayDefinitions() = %d, want 1", inlined)
	}
	if call.Arguments[0] != array {
		t.Fatalf("expected primitive newarray to inline into call argument, got %T", call.Arguments[0])
	}
	if len(entry.Next) != 1 || entry.Next[0].Id != 2 {
		t.Fatalf("expected definition node spliced out between entry and invoke, got %v", entry.Next)
	}

	// Mismatched store opcode (OP_AASTORE against OP_NEWARRAY) must be rejected.
	dBad, callBad, arrayBad, _ := buildCase(OP_AASTORE)
	if inlined := dBad.InlinePrivateBranchArrayDefinitions(); inlined != 0 {
		t.Fatalf("mismatched OP_AASTORE against OP_NEWARRAY must not inline, got %d", inlined)
	}
	if callBad.Arguments[0] == arrayBad {
		t.Fatal("mismatched store opcode unexpectedly replaced call argument")
	}
}

func TestWalkOpCodesDenseBitsetOrderFallbackAndRPO(t *testing.T) {
	makeGraph := func(n int) []*OpCode {
		ops := make([]*OpCode, n)
		for i := range ops {
			ops[i] = &OpCode{Id: i, CurrentOffset: uint16(i), Instr: &Instruction{OpCode: OP_NOP}}
		}
		for i := 0; i < n-1; i++ {
			ops[i].Target = append(ops[i].Target, ops[i+1])
			ops[i+1].Source = append(ops[i+1].Source, ops[i])
			if i%7 == 0 && i+3 < n {
				ops[i].Target = append(ops[i].Target, ops[i+3])
				ops[i+3].Source = append(ops[i+3].Source, ops[i])
			}
		}
		if n > 4 {
			ops[n-1].Target = append(ops[n-1].Target, ops[1])
			ops[1].Source = append(ops[1].Source, ops[n-1])
		}
		return ops
	}

	for _, size := range []int{12, 320} {
		ops := makeGraph(size)
		var want, got []int
		if err := WalkGraph[*OpCode](ops[0], func(op *OpCode) ([]*OpCode, error) {
			want = append(want, op.Id)
			return op.Target, nil
		}); err != nil {
			t.Fatalf("WalkGraph(size=%d): %v", size, err)
		}
		if err := walkOpCodes(ops[0], size, func(op *OpCode) ([]*OpCode, error) {
			got = append(got, op.Id)
			return op.Target, nil
		}); err != nil {
			t.Fatalf("walkOpCodes(size=%d): %v", size, err)
		}
		if !slices.Equal(want, got) {
			t.Fatalf("walkOpCodes(size=%d) order mismatch: got len=%d want len=%d", size, len(got), len(want))
		}
	}

	// Out-of-range IDs (-1 and >limit) use overflow map without dropping or revisiting.
	a := &OpCode{Id: 0, Instr: &Instruction{OpCode: OP_NOP}}
	b := &OpCode{Id: -1, Instr: &Instruction{OpCode: OP_NOP}}
	c := &OpCode{Id: 500, Instr: &Instruction{OpCode: OP_NOP}}
	a.Target = []*OpCode{b, c}
	b.Target = []*OpCode{c, a}
	c.Target = []*OpCode{b}
	var wantOV, gotOV []*OpCode
	_ = WalkGraph[*OpCode](a, func(op *OpCode) ([]*OpCode, error) { wantOV = append(wantOV, op); return op.Target, nil })
	_ = walkOpCodes(a, 10, func(op *OpCode) ([]*OpCode, error) { gotOV = append(gotOV, op); return op.Target, nil })
	if !slices.Equal(wantOV, gotOV) {
		t.Fatalf("overflow walk mismatch: got %v, want %v", gotOV, wantOV)
	}

	// rebuildOpcodeOffsetsByID enables denseOpcodeLimit only for unique IDs.
	d := NewDecompiler(nil, nil)
	d.opCodes = []*OpCode{{Id: 0, CurrentOffset: 0}, {Id: 1, CurrentOffset: 1}}
	d.CurrentId = 2
	d.rebuildOpcodeOffsetsByID()
	if d.denseOpcodeLimit != 3 {
		t.Fatalf("unique IDs denseOpcodeLimit = %d, want 3", d.denseOpcodeLimit)
	}
	d.opCodes = append(d.opCodes, &OpCode{Id: 1, CurrentOffset: 2})
	d.rebuildOpcodeOffsetsByID()
	if d.denseOpcodeLimit != 0 {
		t.Fatalf("duplicate IDs must disable denseOpcodeLimit, got %d", d.denseOpcodeLimit)
	}

	// reversePostorderInto pre-sized scratch parity across chain + diamond.
	const n = 300
	succs := make([][]int, n)
	for i := 0; i < n-1; i++ {
		succs[i] = []int{i + 1}
		if i%10 == 0 && i+2 < n {
			succs[i] = append(succs[i], i+2)
		}
	}
	rpoNil := reversePostorderInto(n, succs, []int{0}, nil)
	scratch := &dominatorScratch{}
	rpoFirst := slices.Clone(reversePostorderInto(n, succs, []int{0}, scratch))
	rpoReuse := reversePostorderInto(n, succs, []int{0}, scratch)
	if len(rpoNil) != n || !slices.Equal(rpoNil, rpoFirst) || !slices.Equal(rpoFirst, rpoReuse) {
		t.Fatalf("reversePostorderInto mismatch: nil=%d first=%d reuse=%d", len(rpoNil), len(rpoFirst), len(rpoReuse))
	}

	// SemanticCFG.initAdjacency shares normal/exception lists only when no exception edges exist.
	n0 := &OpCode{Id: 0, CurrentOffset: 0, Instr: &Instruction{OpCode: OP_NOP}}
	n1 := &OpCode{Id: 1, CurrentOffset: 1, Instr: &Instruction{OpCode: OP_RETURN}}
	cfgPlain := &SemanticCFG{
		Nodes: []*OpCode{n0, n1},
		Edges: []SemanticEdge{{From: n0, To: n1, Kind: EdgeFallthrough}},
	}
	cfgPlain.initAdjacency()
	if len(cfgPlain.successors[0][0]) != 1 || len(cfgPlain.successors[1][0]) != 1 || cfgPlain.successors[1][0][0] != 1 {
		t.Fatalf("plain SemanticCFG adjacency mismatch: normal=%v ex=%v", cfgPlain.successors[0], cfgPlain.successors[1])
	}
	n2 := &OpCode{Id: 2, CurrentOffset: 2, Instr: &Instruction{OpCode: OP_ATHROW}}
	cfgEx := &SemanticCFG{
		Nodes: []*OpCode{n0, n1, n2},
		Edges: []SemanticEdge{
			{From: n0, To: n1, Kind: EdgeFallthrough},
			{From: n0, To: n2, Kind: EdgeException},
		},
	}
	cfgEx.initAdjacency()
	if len(cfgEx.successors[0][0]) != 1 || len(cfgEx.successors[1][0]) != 2 {
		t.Fatalf("exception SemanticCFG adjacency mismatch: normal=%v ex=%v", cfgEx.successors[0], cfgEx.successors[1])
	}
}
