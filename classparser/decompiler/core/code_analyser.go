package core

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"os"
	"reflect"
	"runtime/debug"
	"sort"
	"strings"

	"github.com/samber/lo"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	utils2 "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/funk"
	"github.com/yaklang/javajive/internal/log"
	"github.com/yaklang/javajive/internal/omap"
	"github.com/yaklang/javajive/internal/utils"
	"github.com/yaklang/javajive/internal/workbudget"
	"golang.org/x/exp/slices"
)

type BootstrapMethod struct {
	Ref       values.JavaValue
	Arguments []values.JavaValue
}
type ExceptionTableEntry struct {
	StartPc   uint16
	EndPc     uint16
	HandlerPc uint16
	CatchType uint16
}

type branchArrayCall struct {
	call     *values.FunctionCallExpression
	argIndex int
	ref      *values.JavaRef
	array    *values.NewExpression
	// Ordinary call discovery cannot inherit constructor/ternary source
	// permissions. Reopen its own fixed declaration and complete packet at use.
	requiresInvocationSourceView bool
}

// StackPhiKind is the coarse type category proved by the SSA stack model.
type StackPhiKind uint8

const (
	StackPhiUnknown StackPhiKind = iota
	StackPhiPrimitive
	StackPhiReference
	StackPhiNull
)

// StackPhiEvidence is production evidence from MethodIR/SSA for a stack-carried
// acyclic join. Class is the SSA reference class (internal or dotted).
type StackPhiEvidence struct {
	Kind  StackPhiKind
	Class string
}

// StackPhiEvidenceProvider is installed by the classparser package. It must be
// side-effect free apart from the Decompiler-local cache; nil disables SSA
// validation.
var StackPhiEvidenceProvider func(d *Decompiler, merge *OpCode) (StackPhiEvidence, bool)

// RecordComponent is one declared component of a record type.
type RecordComponent struct {
	Name       string
	Descriptor string
}

type Decompiler struct {
	SSATier         SSATier
	ActiveSSA       *ActiveSSAPlan
	localBindings   *ActiveSSAPlan
	mutableReceiver *values.JavaRef
	parameterCopies []statements.Statement
	// OriginalOwnStaticFinalStore proves the exact original CP field identity
	// and own blank-final declaration for a PUTSTATIC. Display names alone
	// cannot certify a nonthrowing store (MUTF-8 names may share a source view).
	OriginalOwnStaticFinalStore    func(pc int, owner, name, descriptor string) bool
	stackValueProducers            map[values.JavaValue]*OpCode
	stackLifetimeUseViews          map[values.JavaValue][]*values.SlotValue
	stackLifetimeCopies            map[values.JavaValue]*values.JavaRef
	comparisonWordInputs           map[*OpCode][]*statements.AssignStatement
	effectfulStackPhiEdges         map[*OpCode]*statements.AssignStatement
	carriedPrimitivePhiSeeds       map[*OpCode]*statements.AssignStatement
	stackPhiSources                map[*values.SlotValue]*OpCode
	pendingStackMergeSlots         map[*values.SlotValue]bool
	stackPhiTypes                  map[*values.SlotValue]types.JavaType
	stackPhiDefinitions            map[*values.JavaRef]*values.SlotValue
	evaluationSnapshots            map[*OpCode][]EvaluationSnapshot
	constructorInitialized         bool
	constructorDelegationPC        int
	constructorDelegationKnown     bool
	unsupportedConstructorPrefix   string
	pendingConstructorPrefixMerges []*OpCode
	placeholderWebLoads            map[int]bool
	// jsrInlined records that inlineJSRSubroutines replaced the opcode stream.
	// ParseStatement may then reuse its pre-inline control-flow validation only
	// when this is false.
	jsrInlined                  bool
	deconstructionHandlersSplit bool
	catchCheckedLen             int
	catchCheckedFirst           *OpCode
	hasCatchOp                  bool
	// RecordComponents supplies the declared component order and descriptors
	// for a record type. Pattern-switch reconstruction uses it to distinguish a
	// deconstruction accessor prefix from an ordinary method call in the case
	// body. Nil means the type's Record attribute is unavailable.
	RecordComponents func(typeName string) ([]RecordComponent, bool)
	// TypeSupertypes resolves direct supertypes by internal name for nested
	// record-pattern subtype proofs. Nil keeps the exact-type requirement.
	TypeSupertypes       func(internalName string) ([]string, bool)
	FunctionType         *types.JavaFuncType
	originalFunctionType *types.JavaFuncType
	// StackPhiEvidenceCache is owned by the installed SSA provider. Core treats
	// it as opaque so the core package does not import the SSA package.
	StackPhiEvidenceCache    any
	unsupportedStackJoin     string
	clinitOwnPutInit         bool
	clinitOwnPutAny          map[string]bool
	clinitOwnStraightLinePut map[string]int
	// Physical lambda capture parameters, in their original descriptor
	// order. This restricts source motion; it grants no factory/binding role.
	LambdaCaptureOrderSlots []int
	// A bound implementation receiver is outside the physical capture prefix.
	// This constrains source preservation, without granting a factory role.
	LambdaReceiverCapture bool
	opcodeToSimulateStack map[*OpCode]*StackSimulationImpl
	// Reusable BFS scratch for singleUseStoreReachesOtherLoad; avoids allocating
	// a fresh map[*OpCode]bool and queue slice on every single-use fold check.
	reachDenseChecked bool
	reachDenseOK      bool
	reachVisitEpoch   uint32
	reachVisitStamp   []uint32
	reachVisitQueue   []*OpCode
	// opcodeByOffset is the unique real-opcode witness per PC, built once after
	// stack simulation. Ambiguous PCs are recorded separately and fail closed.
	// Tests that inject opcodeToSimulateStack directly leave this nil and use
	// the scanning fallback.
	opcodeByOffset      map[int]*OpCode
	ambiguousOffsets    map[int]bool
	opcodeOffsetsSealed bool
	FunctionContext     *class_context.ClassContext
	varTable            map[int]*values.JavaRef
	opcodeIdToRef       map[*OpCode][][2]any

	branchArrayCalls       []branchArrayCall
	branchArrayLeaves      []branchArrayLeaf
	ternaryArmResults      map[*OpCode][]ternaryArmResult
	valueTernaryMerges     map[*values.TernaryExpression]*OpCode
	factoredValueRoutes    map[*values.TernaryExpression]factoredValueRoute
	forcedLoweredStackPhis map[uint16]bool
	conditionToMergePC     map[int]uint16
	// refToCreatingStore identifies the originating assignment during expression folding.
	refToCreatingStore map[*values.JavaRef]*OpCode
	// dupConvertedRefValue records, per dup-family opcode and in the SAME order as the
	// opcodeIdToRef entries appended by checkAndConvertRef, the actual value each synthesized
	// temp was created from. The dup statement-parse handler must use this instead of
	// stackConsumed[i]: when checkAndConvertRef converts a value that is NOT on top of the
	// consume order (e.g. the array reference under the index in `this.f[i] op= v`, whose
	// dup2 pops index first), stackConsumed[i] points at the wrong operand and would emit a
	// bogus assignment like `int t = i; t[i] = ...`.
	dupConvertedRefValue map[*OpCode][]values.JavaValue
	// checkcastInnerArg records, per OP_CHECKCAST opcode, the inner value (the aload SlotValue)
	// BEFORE it was wrapped in the cast CustomValue. This lets phase-2 invoke-arg rebinding reach
	// the original local-load without unpacking the CustomValue's closures (which are opaque).
	// Populated in the phase-1 OP_CHECKCAST handler.
	checkcastInnerArg map[*OpCode]values.JavaValue
	// inlineCheckcast marks a cast kept directly in the operand expression when its next
	// instruction is an exact-owner zero-argument instance call.
	inlineCheckcast map[*OpCode]bool
	// invokeFuncCall retains original invocation expressions for later source proofs.
	invokeFuncCall                map[*OpCode]*values.FunctionCallExpression
	bytecodes                     []byte
	opcodeCodeLength              int // PC space of the current opcode list, including jsr expansion
	opCodes                       []*OpCode
	RootOpCode                    *OpCode
	RootNode                      *Node
	constantPoolGetter            func(id int) values.JavaValue
	ConstantPoolLiteralGetter     func(constantPoolGetterid int) values.JavaValue
	ConstantPoolInvokeDynamicInfo func(id int) (uint16, string, string)
	offsetToOpcodeIndex           map[uint16]int
	// opcodeOffsetsByID maps the stable opcode Id to its bytecode offset. This
	// replaces a per-opcode map (about 4 MB on a large class) with a compact
	// uint16 slice; Ids survive unreachable-code removal while slice positions
	// do not.
	opcodeOffsetsByID []uint16
	// denseOpcodeLimit is max(Id)+1 when every opcode in opCodes (plus CurrentId
	// for synthetic OP_END) has a unique dense non-negative Id. Zero disables the
	// bitset fast path and falls back to pointer-keyed WalkGraph.
	denseOpcodeLimit int
	ExceptionTable   []*ExceptionTableEntry
	BootstrapMethods []*BootstrapMethod
	// Original declaration metadata qualifies source-body rendering. A source
	// request or a method-name convention cannot provide that permission.
	OriginalLambdaDeclaration        func(owner, name, descriptor string) LambdaOriginalDeclaration
	SerializableLambdaSource         func(CallSiteRequest) (SerializableReferenceSource, bool)
	RetainUnprovedSource             bool
	DumpClassLambdaMethod            func(name, desc string, id *utils2.VariableId, captured []values.JavaValue) (string, error)
	DumpClassLambdaMethodWithAdapter func(name, desc string, id *utils2.VariableId, captured []values.JavaValue, adapter *LambdaReferenceAdapter) (string, error)
	// The PC is supplied by the original invokedynamic request, never inferred
	// from captured value names, types, or the implementation descriptor.
	DumpClassLambdaMethodAtOrigin func(name, desc string, id *utils2.VariableId, captured []values.JavaValue, adapter *LambdaReferenceAdapter, pc int) (string, error)
	DumpClassLambdaSourceAtOrigin func(name, desc string, id *utils2.VariableId, captured []values.JavaValue, adapter *LambdaReferenceAdapter, pc int) (LambdaBodySource, error)
	// Scoped only while dispatching an actual original lambda call site. A
	// direct legacy bootstrap invocation has no physical factory certificate.
	lambdaFactoryOrigin *int
	InvokeDynamicName   string
	// A partial SAM cast cannot supply altMetafactory marker identity.
	blockPartialFunctionalTarget bool
	// TargetSourceVersion is the reconstructed Java language level (8/11/17/21/...). Zero
	// means derive from ClassMajor. Threaded from DecompileOptions; T17 capability checks.
	TargetSourceVersion int
	ClassMajor          uint16
	// BootstrapReports records T17 dispatch outcomes for this method. Never implies
	// that a bootstrap handle was executed (ExecutedBootstrap stays false).
	BootstrapReports []DispatchResult
	CurrentId        int
	BodyStartId      int
	BaseVarId        *utils2.VariableId
	Params           []values.JavaValue
	conditionUses    map[*OpCode]*values.TernaryExpression

	varUserMap     *omap.OrderedMap[*values.JavaRef, []*VarFoldRule]
	disFoldRef     []*values.JavaRef
	delRefUserAttr map[string][3]int // [0] = del times,[1] = assign times, [2] = self assign

	// selfOpFoldedRefs holds the VarUid of dup/dup_x1-created temporaries whose only purpose was
	// to carry the old value of a field/static post-increment/decrement (the `x++` / `x--`
	// idiom). When the putfield/putstatic is folded into the post-op expression, the temporary's
	// assignment statement must not be emitted, otherwise it would leave a side-effect statement
	// in a ternary/expression branch and break structuring (multiple next).
	selfOpFoldedRefs map[string]bool
	slotStoreTrace   map[int]slotStoreTraceInfo
	// slotStoreValue retains the original RHS of each local store.
	slotStoreValue   map[*OpCode]values.JavaValue
	nonThisAliasUids map[string]bool
	thisAliasRefs    map[string][]*values.JavaRef

	// Aggressive enables higher-risk reconstruction paths (relaxed merge-condition structuring,
	// bounded node-duplication, synthetic-method rebuilds) that are only used as a SECOND attempt
	// for a method whose conservative decompilation already failed/degraded. It is never set on the
	// first pass, so methods that decompile cleanly are completely unaffected (zero regression by
	// construction). Threaded from ClassObjectDumper.aggressive via the rewriter.
	Aggressive bool

	// cachedSlotWebs memoizes the reaching-definition web partition (dataflow.go) for this method.
	// Computed lazily on first query and reused across the simulation. nil until first slotWebs()
	// call; the makes slotWebs() return nil without caching.
	cachedSlotWebs     *slotWeb
	semanticCFG        *SemanticCFG
	MaxAnalysisUpdates int
	Work               *workbudget.Budget
	Trace              *TraceConfig
	EnableShadowIR     bool
	ShadowObservation  ShadowObservation
	CodeLimits         CodeLimits
	ShadowIRHash       string
	ShadowIRVersion    uint64
}

func resetJavaValueTypeSafe(v values.JavaValue, target types.JavaType) {
	if v == nil || target == nil {
		return
	}
	defer func() {
		_ = recover()
	}()
	if typ := v.Type(); typ != nil {
		typ.ResetType(target)
	}
}

func resetReturnValueTypeSafe(v values.JavaValue, funcCtx *class_context.ClassContext) {
	if funcCtx == nil {
		return
	}
	funcType, ok := funcCtx.FunctionType.(*types.JavaFuncType)
	if !ok || funcType == nil {
		return
	}
	// Z consumes a computational int by taking bit zero. Do not change a
	// shared numeric producer into boolean: earlier IFEQ/IFNE and arithmetic
	// uses must retain the whole word, including noncanonical values 2/-2.
	if values.IsBooleanStackNarrowing(funcType.ReturnType, v) {
		return
	}
	resetJavaValueTypeSafe(v, funcType.ReturnType)
}

type VarFoldRule struct {
	loadView         *values.SlotValue
	Replace          func(v values.JavaValue)
	CurrentOpcode    *OpCode
	UserIsNextOpcode bool
}

type slotStoreTraceInfo struct {
	offset uint16
	ref    *values.JavaRef
}

func NewDecompiler(bytecodes []byte, constantPoolGetter func(id int) values.JavaValue) *Decompiler {
	return &Decompiler{
		FunctionContext:      &class_context.ClassContext{},
		bytecodes:            bytecodes,
		constantPoolGetter:   constantPoolGetter,
		offsetToOpcodeIndex:  map[uint16]int{},
		varTable:             map[int]*values.JavaRef{},
		opcodeIdToRef:        map[*OpCode][][2]any{},
		refToCreatingStore:   map[*values.JavaRef]*OpCode{},
		dupConvertedRefValue: map[*OpCode][]values.JavaValue{},
		checkcastInnerArg:    map[*OpCode]values.JavaValue{},
		inlineCheckcast:      map[*OpCode]bool{},
		invokeFuncCall:       map[*OpCode]*values.FunctionCallExpression{},
		varUserMap:           omap.NewEmptyOrderedMap[*values.JavaRef, []*VarFoldRule](),
		delRefUserAttr:       map[string][3]int{},
		selfOpFoldedRefs:     map[string]bool{},
		slotStoreTrace:       map[int]slotStoreTraceInfo{},
		slotStoreValue:       map[*OpCode]values.JavaValue{},
		nonThisAliasUids:     map[string]bool{},
		thisAliasRefs:        map[string][]*values.JavaRef{},
	}
}

func (d *Decompiler) observeCondyLoad(v values.JavaValue) error {
	cv, ok := v.(*values.CustomValue)
	if !ok || cv == nil {
		return nil
	}
	switch cv.Flag {
	case "condy_invalid":
		rep := DispatchResult{
			Status:            "invalid_input",
			Family:            FamilyCondy,
			DiagnosticCode:    DiagCondyInvalid,
			Reason:            "malformed ConstantDynamic (ldc)",
			ExecutedBootstrap: false,
			Value:             v,
		}
		d.BootstrapReports = append(d.BootstrapReports, rep)
		return fmt.Errorf("invalid_input: %s", rep.Reason)
	case "condy_unsupported":
		d.BootstrapReports = append(d.BootstrapReports, DispatchResult{
			Status:            "unsupported",
			Family:            FamilyCondy,
			DiagnosticCode:    DiagCondyUnsupported,
			Reason:            "legal ConstantDynamic not reconstructed; bootstrap not executed",
			ExecutedBootstrap: false,
			Value:             v,
		})
		// A typed diagnostic constant is not a reconstructed source value.
		// Refuse before LDC can replace lazy linkage with a fabricated value.
		return fmt.Errorf("unsupported_source: legal ConstantDynamic not reconstructed")
	}
	return nil
}

func (d *Decompiler) GetValueFromPool(index int) values.JavaValue {
	return d.constantPoolGetter(index)
}

func (d *Decompiler) GetMethodFromPool(index int) *values.JavaClassMember {
	return d.constantPoolGetter(index).(*values.JavaClassMember)
}

// Operand-stack arguments arrive in reverse descriptor order. Keep integer
// storage intact and project a boolean only at a boolean formal.
func bindInvocationArguments(call *values.FunctionCallExpression) {
	call.Arguments = funk.Reverse(call.Arguments).([]values.JavaValue)
	for i, arg := range call.Arguments {
		if values.IsBooleanStackNarrowing(call.FuncType.ParamTypes[i], arg) {
			call.Arguments[i] = values.NarrowBooleanStackWord(arg)
		}
	}
}

// stampInvokeWitness records invoke-kind and origin PC on a call so overload
// casts and super/ctor rendering can recover bytecode identity after ReplaceVar.
func stampInvokeWitness(call *values.FunctionCallExpression, kind values.InvokeKind, opcode *OpCode) {
	if call == nil {
		return
	}
	call.Kind = kind
	if opcode != nil {
		call.OriginPC = int(opcode.CurrentOffset)
		call.HasOriginPC = true
	}
}

// CountFieldStores parses ONLY the opcode stream of this method and returns, keyed by
// field name, how many times each field is the target of a putfield/putstatic. It is a
// read-only structural scan: it does not build statements, simulate the stack, dump
// lambdas, or touch the FunctionContext, so it has no side effects on the dumper, its
// imports, or its caches and is safe to call on a throwaway Decompiler during a pre-pass.
//
// The caller uses these cross-constructor counts to decide whether a blank-final field is
// safe to lift into a field initializer: a final field assigned in more than one place
// (multiple constructors, or multiple branches) must keep its in-body assignments, because
// emitting a field initializer plus an in-body assignment would compile to an illegal
// double assignment to a final field.
func (d *Decompiler) CountFieldStores() (map[string]int, error) {
	if len(d.opCodes) == 0 {
		if err := d.ParseOpcode(); err != nil {
			return nil, err
		}
	}
	counts := map[string]int{}
	for _, op := range d.opCodes {
		if op == nil || op.Instr == nil {
			continue
		}
		switch op.Instr.OpCode {
		case OP_PUTFIELD, OP_PUTSTATIC:
			if len(op.Data) < 2 {
				continue
			}
			idx := int(Convert2bytesToInt(op.Data))
			val := d.constantPoolGetter(idx)
			if m, ok := val.(*values.JavaClassMember); ok && m != nil {
				counts[m.Member]++
			}
		}
	}
	return counts, nil
}

// DecodeOpcodesReadOnly decodes raw JVM bytecode into an immutable slice of
// OpCode descriptors (prefixed with OP_START) without allocating Decompiler
// state or offset lookup maps. Callers must not mutate the returned opcodes.
func DecodeOpcodesReadOnly(bytecodes []byte) ([]*OpCode, error) {
	opcodes, _, _, err := decodeOpcodes(bytecodes, false)
	return opcodes, err
}

// ScanBytecode validates and streams every JVM instruction (including OP_NOP)
// in bytecodes without allocating OpCode descriptors or operand copies. The
// data slice passed to fn aliases bytecodes and must not be mutated or
// retained. If fn returns false, scanning stops early and ScanBytecode returns
// nil.
func ScanBytecode(bytecodes []byte, fn func(opcode int, pc uint16, isWide bool, data []byte) bool) error {
	if len(bytecodes) == 0 || len(bytecodes) > 65535 {
		return fmt.Errorf("invalid Code length %d", len(bytecodes))
	}
	pos := 0
	isWide := false
	var wideOffset uint16
	for pos < len(bytecodes) {
		current := pos
		b := bytecodes[pos]
		pos++
		instr := instrInfoByByte[b]
		if instr == nil {
			return fmt.Errorf("unknow op: %x", b)
		}
		if isWide && !LocalAccessOf(instr.OpCode).Wide {
			return fmt.Errorf("invalid wide opcode %#x at PC %d", instr.OpCode, wideOffset)
		}
		if instr.OpCode == OP_WIDE {
			isWide = true
			wideOffset = uint16(current)
			continue
		}
		pc := uint16(current)
		wasWide := false
		if isWide {
			wasWide = true
			pc = wideOffset
			isWide = false
		}
		var data []byte
		switch instr.HandleName {
		case "OperationFactoryTableSwitch":
			pad := 0
			if overflow := (pc + 1) % 4; overflow != 0 {
				pad = int(4 - overflow)
			}
			if pos+pad+12 > len(bytecodes) {
				return io.ErrUnexpectedEOF
			}
			pos += pad
			startVal := int32(binary.BigEndian.Uint32(bytecodes[pos+4 : pos+8]))
			highVal := int32(binary.BigEndian.Uint32(bytecodes[pos+8 : pos+12]))
			pos += 12
			targetN := int64(highVal) - int64(startVal) + 1
			if targetN <= 0 || targetN*4 > int64(len(bytecodes)-pos) {
				return fmt.Errorf("invalid tableswitch range %d..%d at PC %d", startVal, highVal, pc)
			}
			pos += int(targetN * 4)
		case "OperationFactoryLookupSwitch":
			pad := 0
			if overflow := (pc + 1) % 4; overflow != 0 {
				pad = int(4 - overflow)
			}
			if pos+pad+8 > len(bytecodes) {
				return io.ErrUnexpectedEOF
			}
			pos += pad
			pairN := int32(binary.BigEndian.Uint32(bytecodes[pos+4 : pos+8]))
			pos += 8
			if pairN < 0 || int64(pairN)*8 > int64(len(bytecodes)-pos) {
				return fmt.Errorf("invalid lookupswitch pair count %d at PC %d", pairN, pc)
			}
			var previous int32
			for i := 0; i < int(pairN); i++ {
				key := int32(binary.BigEndian.Uint32(bytecodes[pos : pos+4]))
				if i > 0 && key <= previous {
					return fmt.Errorf("unsorted lookupswitch keys at PC %d", pc)
				}
				previous = key
				pos += 8
			}
		default:
			length := instr.Length
			if wasWide {
				length *= 2
			}
			if length > 0 {
				if pos+length > len(bytecodes) {
					return io.ErrUnexpectedEOF
				}
				data = bytecodes[pos : pos+length]
				pos += length
			}
		}
		if fn != nil && !fn(instr.OpCode, pc, wasWide, data) {
			return nil
		}
	}
	if isWide {
		return fmt.Errorf("truncated wide at PC %d", wideOffset)
	}
	return nil
}

// ScanBytecodeMotion validates and streams every non-NOP JVM instruction in
// bytecodes without allocating OpCode descriptors or operand copies. The data
// slice passed to fn aliases bytecodes and must not be mutated or retained.
func ScanBytecodeMotion(bytecodes []byte, fn func(opIndex int, opcode int, pc uint16, isWide bool, data []byte)) (int, error) {
	motionCount := 0
	err := ScanBytecode(bytecodes, func(opcode int, pc uint16, isWide bool, data []byte) bool {
		if opcode != OP_NOP {
			if fn != nil {
				fn(motionCount, opcode, pc, isWide, data)
			}
			motionCount++
		}
		return true
	})
	if err != nil {
		return 0, err
	}
	return motionCount, nil
}

func (d *Decompiler) ParseOpcode() (err error) {
	defer func() {
		if len(d.opCodes) > 0 {
			d.RootOpCode = d.opCodes[0]
		}
	}()
	d.jsrInlined = false
	d.deconstructionHandlersSplit = false
	d.opcodeOffsetsSealed = false
	d.opcodeByOffset = nil
	d.ambiguousOffsets = nil
	d.opcodeCodeLength = len(d.bytecodes)
	opcodes, offsetToIndex, id, err := decodeOpcodes(d.bytecodes, true)
	if err != nil {
		return err
	}
	d.offsetToOpcodeIndex = offsetToIndex
	d.CurrentId = id
	d.opCodes = opcodes
	d.rebuildOpcodeOffsetsByID()
	return nil
}

func decodeOpcodes(bytecodes []byte, trackOffsets bool) (opcodes []*OpCode, offsetToIndex map[uint16]int, nextID int, err error) {
	defer func() {
		if e := recover(); e != nil {
			if os.Getenv("DEC_PANIC_STACK") != "" {
				err = fmt.Errorf("%v\n%s", e, debug.Stack())
			} else {
				err = fmt.Errorf("%v", e)
			}
		}
	}()
	// Capacity hint: every opcode consumes at least one bytecode byte, and the
	// shortest instructions are 1-2 bytes, so len(bytecodes)/2 closely tracks the
	// real opcode count for typical code while bounding the worst case. Pre-sizing
	// the slice and offset maps avoids the repeated grow/rehash garbage that made
	// ParseOpcode the single largest core allocator.
	if len(bytecodes) == 0 || len(bytecodes) > 65535 {
		return nil, nil, 0, fmt.Errorf("invalid Code length %d", len(bytecodes))
	}
	exactOps, exactDataBytes, exactOK := countDecodedOpcodes(bytecodes)
	sizeHint := exactOps
	slabHint := exactOps
	var dataSlab []byte
	dataIdx := 0
	if exactOK {
		if exactDataBytes > 0 {
			dataSlab = make([]byte, exactDataBytes)
		}
	} else {
		sizeHint = len(bytecodes)/2 + 5
		slabHint = sizeHint
	}
	if slabHint < 4 {
		slabHint = 4
	}
	opcodes = make([]*OpCode, 0, sizeHint)
	slab := make([]OpCode, slabHint)
	slabIdx := 0
	allocOp := func() *OpCode {
		if slabIdx >= len(slab) {
			chunk := len(bytecodes)/5 + 4
			if chunk < 8 {
				chunk = 8
			}
			slab = make([]OpCode, chunk)
			slabIdx = 0
		}
		op := &slab[slabIdx]
		slabIdx++
		return op
	}
	startOp := allocOp()
	startOp.Instr = &startInstruction
	opcodes = append(opcodes, startOp)
	if trackOffsets {
		mapHint := sizeHint - 1
		if mapHint < 0 {
			mapHint = 0
		}
		offsetToIndex = make(map[uint16]int, mapHint)
	}
	reader := NewJavaByteCodeReader(bytecodes)
	id := 1
	isWide := false
	var wideOffset uint16
	for {
		b, readErr := reader.ReadByte()
		if readErr != nil {
			break
		}
		current := reader.CurrentPos - 1
		instr := instrInfoByByte[b]
		if instr == nil {
			return nil, nil, 0, fmt.Errorf("unknow op: %x", b)
		}
		if isWide && !LocalAccessOf(instr.OpCode).Wide {
			return nil, nil, 0, fmt.Errorf("invalid wide opcode %#x at PC %d", instr.OpCode, wideOffset)
		}
		if instr.OpCode == OP_WIDE {
			isWide = true
			wideOffset = uint16(current)
			continue
		}
		opcode := allocOp()
		opcode.Instr = instr
		opcode.Id = id
		opcode.CurrentOffset = uint16(current)
		if isWide {
			opcode.IsWide = true
			opcode.CurrentOffset = wideOffset
			isWide = false
		}
		switch instr.HandleName {
		case "OperationFactoryTableSwitch":
			if facErr := OperationFactoryTableSwitch(reader, opcode); facErr != nil {
				return nil, nil, 0, facErr
			}
		case "OperationFactoryLookupSwitch":
			if facErr := OperationFactoryLookupSwitch(reader, opcode); facErr != nil {
				return nil, nil, 0, facErr
			}
		default:
			if v, ok := OpFactories[instr.HandleName]; ok && instr.HandleName != "OperationFactoryDefault" {
				if facErr := v(reader, opcode); facErr != nil {
					return nil, nil, 0, facErr
				}
			} else {
				length := instr.Length
				if opcode.IsWide {
					length *= 2
				}
				if length > 0 {
					if dataIdx+length <= len(dataSlab) {
						opcode.Data = dataSlab[dataIdx : dataIdx+length : dataIdx+length]
						dataIdx += length
						if _, facErr := reader.Read(opcode.Data); facErr != nil {
							return nil, nil, 0, facErr
						}
					} else if facErr := DefaultFactory(reader, opcode); facErr != nil {
						return nil, nil, 0, facErr
					}
				}
			}
		}
		opcodes = append(opcodes, opcode)
		if trackOffsets {
			offsetToIndex[opcode.CurrentOffset] = len(opcodes) - 1
		}
		id++
	}
	if isWide {
		return nil, nil, 0, fmt.Errorf("truncated wide at PC %d", wideOffset)
	}
	return opcodes, offsetToIndex, id, nil
}

func countDecodedOpcodes(bytecodes []byte) (opCount int, operandBytes int, ok bool) {
	opCount = 1 // startOp
	pos := 0
	isWide := false
	n := len(bytecodes)
	for pos < n {
		b := bytecodes[pos]
		pos++
		instr := instrInfoByByte[b]
		if instr == nil {
			return 0, 0, false
		}
		if isWide && !LocalAccessOf(instr.OpCode).Wide {
			return 0, 0, false
		}
		if instr.OpCode == OP_WIDE {
			isWide = true
			continue
		}
		curOff := pos - 1
		switch instr.HandleName {
		case "OperationFactoryLookupSwitch":
			pad := 0
			if overflow := (curOff + 1) % 4; overflow != 0 {
				pad = 4 - overflow
			}
			if pos+pad+8 > n {
				return 0, 0, false
			}
			pos += pad
			pairN := int32(binary.BigEndian.Uint32(bytecodes[pos+4 : pos+8]))
			pos += 8
			if pairN < 0 || int64(pairN)*8 > int64(n-pos) {
				return 0, 0, false
			}
			pos += int(pairN) * 8
			opCount++
		case "OperationFactoryTableSwitch":
			pad := 0
			if overflow := (curOff + 1) % 4; overflow != 0 {
				pad = 4 - overflow
			}
			if pos+pad+12 > n {
				return 0, 0, false
			}
			pos += pad
			low := int32(binary.BigEndian.Uint32(bytecodes[pos+4 : pos+8]))
			high := int32(binary.BigEndian.Uint32(bytecodes[pos+8 : pos+12]))
			pos += 12
			targetN := int64(high) - int64(low) + 1
			if targetN <= 0 || targetN*4 > int64(n-pos) {
				return 0, 0, false
			}
			pos += int(targetN) * 4
			opCount++
		default:
			if _, custom := OpFactories[instr.HandleName]; custom && instr.HandleName != "OperationFactoryDefault" {
				return 0, 0, false
			}
			length := instr.Length
			if isWide {
				length *= 2
				isWide = false
			}
			if pos+length > n {
				return 0, 0, false
			}
			pos += length
			operandBytes += length
			opCount++
		}
	}
	if isWide {
		return 0, 0, false
	}
	return opCount, operandBytes, true
}

var startInstruction = Instruction{OpCode: OP_START}

// rebuildOpcodeOffsetsByID indexes offsets by stable opcode Id. Slice order can
// change when unreachable code is removed, so Id is the only safe key.
func (d *Decompiler) rebuildOpcodeOffsetsByID() {
	maxID := d.CurrentId
	denseOK := d.CurrentId >= 0
	for _, op := range d.opCodes {
		if op == nil {
			continue
		}
		if op.Id < 0 {
			denseOK = false
			continue
		}
		if op.Id > maxID {
			maxID = op.Id
		}
	}
	if maxID < 0 {
		maxID = 0
	}
	offsets := make([]uint16, maxID+1)
	var seen []uint64
	if denseOK && maxID <= 1<<20 {
		seen = make([]uint64, maxID/64+1)
	} else {
		denseOK = false
	}
	for _, op := range d.opCodes {
		if op == nil || op.Id < 0 || op.Id >= len(offsets) {
			continue
		}
		offsets[op.Id] = op.CurrentOffset
		if denseOK {
			word := uint(op.Id) >> 6
			mask := uint64(1) << (uint(op.Id) & 63)
			if seen[word]&mask != 0 {
				denseOK = false
			} else {
				seen[word] |= mask
			}
			// scanJmpUnchecked synthesizes an OP_END with Id == d.CurrentId; if an
			// unrelated opcode already occupies d.CurrentId, disable the bitset path.
			if op.Id == d.CurrentId && (op.Instr == nil || op.Instr.OpCode != OP_END) {
				denseOK = false
			}
		}
	}
	d.opcodeOffsetsByID = offsets
	if denseOK {
		d.denseOpcodeLimit = maxID + 1
	} else {
		d.denseOpcodeLimit = 0
	}
}

func (d *Decompiler) walkOpCodes(root *OpCode, next func(*OpCode) ([]*OpCode, error)) error {
	limit := 0
	if d != nil {
		limit = d.denseOpcodeLimit
	}
	return walkOpCodes(root, limit, next)
}

func (d *Decompiler) graphToList(root *OpCode) []*OpCode {
	capHint := 0
	if d != nil {
		capHint = len(d.opCodes)
	}
	res := make([]*OpCode, 0, capHint)
	_ = d.walkOpCodes(root, func(code *OpCode) ([]*OpCode, error) {
		res = append(res, code)
		return code.Target, nil
	})
	return res
}

func (d *Decompiler) opcodeOffsetByID(id int) (uint16, bool) {
	if d == nil || id < 0 || id >= len(d.opcodeOffsetsByID) {
		return 0, false
	}
	return d.opcodeOffsetsByID[id], true
}

func (d *Decompiler) ScanJmp() error {
	if err := d.validateControlFlow(); err != nil {
		return err
	}
	return d.scanJmpUnchecked()
}

// scanJmpUnchecked builds the structuring CFG from an already validated opcode
// stream. ParseStatement uses it only when JSR inlining left the stream intact.
func (d *Decompiler) scanJmpUnchecked() error {
	opcodes := d.opCodes
	// Exception entries are keyed once by protected-region start. The walk may visit
	// an opcode more than once, but it no longer rescans the complete exception table
	// at every instruction. Entry order inside a start bucket remains classfile order,
	// preserving catch traversal and source output.
	var exceptionsByStart map[uint16][]*ExceptionTableEntry
	var catchTypesByHandler map[int]map[uint16]struct{}
	if len(d.ExceptionTable) > 0 {
		exceptionsByStart = make(map[uint16][]*ExceptionTableEntry, len(d.ExceptionTable))
		for _, entry := range d.ExceptionTable {
			if entry != nil {
				exceptionsByStart[entry.StartPc] = append(exceptionsByStart[entry.StartPc], entry)
			}
		}
	}
	// Plain map (single-goroutine walk) avoids the mutex + interface boxing of utils.Set.
	visitNodeRecord := make(map[*OpCode]struct{}, len(opcodes))
	walkedStart := make(map[int]struct{}, len(opcodes))
	endOp := &OpCode{Instr: InstrInfos[OP_END], Id: d.CurrentId}
	var walkNode func(start int)
	walkNode = func(start int) {
		if _, ok := walkedStart[start]; ok {
			return
		}
		walkedStart[start] = struct{}{}
		var pre *OpCode
		i := start
		for {
			if i >= len(opcodes) {
				break
			}
			opcode := opcodes[i]
			if opcode.Instr.OpCode == OP_START {
				i++
				pre = opcode
				continue
			}
			if pre != nil {
				LinkOpcode(pre, opcode)
			}
			for _, entry := range exceptionsByStart[opcode.CurrentOffset] {
				if entry.StartPc == entry.HandlerPc {
					continue
				}
				gotoOp := d.offsetToOpcodeIndex[entry.HandlerPc]
				d.opCodes[gotoOp].IsCatch = true
				d.opCodes[gotoOp].ExceptionTypeIndex = entry.CatchType
				// Accumulate every catch type that shares this handler PC so multi-catch
				// (`catch (A | B)`) can be reconstructed. The per-handler set keeps
				// dedupe O(1) while the slice retains first-seen classfile order.
				seenTypes := catchTypesByHandler[gotoOp]
				if seenTypes == nil {
					if catchTypesByHandler == nil {
						catchTypesByHandler = make(map[int]map[uint16]struct{})
					}
					seenTypes = make(map[uint16]struct{}, len(d.opCodes[gotoOp].ExceptionTypeIndexes)+1)
					for _, catchType := range d.opCodes[gotoOp].ExceptionTypeIndexes {
						seenTypes[catchType] = struct{}{}
					}
					catchTypesByHandler[gotoOp] = seenTypes
				}
				if _, seen := seenTypes[entry.CatchType]; !seen {
					seenTypes[entry.CatchType] = struct{}{}
					d.opCodes[gotoOp].ExceptionTypeIndexes = append(d.opCodes[gotoOp].ExceptionTypeIndexes, entry.CatchType)
				}
				if _, ok := walkedStart[gotoOp]; !ok {
					walkNode(gotoOp)
				}
				if pre != nil {
					LinkOpcode(pre, d.opCodes[gotoOp])
					pre.IsTryCatchParent = true
					pre.TryNode = opcode
					pre.CatchNode = append(pre.CatchNode, &CatchNode{
						ExceptionTypeIndex: entry.CatchType,
						StartIndex:         entry.StartPc,
						EndIndex:           entry.EndPc,
						OpCode:             d.opCodes[gotoOp],
					})
				}
			}

			if _, ok := visitNodeRecord[opcode]; ok {
				break
			}
			visitNodeRecord[opcode] = struct{}{}
			pre = opcode
			switch opcode.Instr.OpCode {
			case OP_RETURN, OP_IRETURN, OP_ARETURN, OP_LRETURN, OP_DRETURN, OP_FRETURN, OP_ATHROW:
				LinkOpcode(opcode, endOp)
				pre = nil
			case OP_IFEQ, OP_IFNE, OP_IFLE, OP_IFLT, OP_IFGT, OP_IFGE, OP_IF_ACMPEQ, OP_IF_ACMPNE, OP_IF_ICMPLT, OP_IF_ICMPGE, OP_IF_ICMPGT, OP_IF_ICMPNE, OP_IF_ICMPEQ, OP_IF_ICMPLE, OP_IFNONNULL, OP_IFNULL:
				gotoOp := d.offsetToOpcodeIndex[uint16(opcode.BranchTarget)]
				LinkOpcode(opcode, d.opCodes[gotoOp])
				walkNode(gotoOp)
			case OP_GOTO, OP_GOTO_W:
				gotoOp := d.offsetToOpcodeIndex[uint16(opcode.BranchTarget)]
				LinkOpcode(opcode, d.opCodes[gotoOp])
				walkNode(gotoOp)
				return
			case OP_LOOKUPSWITCH, OP_TABLESWITCH:
				linkTarget := func(target int32) int {
					gotoOp := d.offsetToOpcodeIndex[uint16(target)]
					if idx := slices.Index(opcode.Target, d.opCodes[gotoOp]); idx >= 0 {
						return idx
					}
					LinkOpcode(opcode, d.opCodes[gotoOp])
					idx := len(opcode.Target) - 1
					walkNode(gotoOp)
					return idx
				}
				opcode.SwitchJmpCase.ForEach(func(v int, target int32) bool {
					opcode.SwitchJmpCase1.Set(v, linkTarget(target))
					return true
				})
				opcode.SwitchDefaultIndex = linkTarget(opcode.SwitchDefaultOffset)

				return
			}
			i++
		}
	}
	walkNode(0)
	d.anchorJumpEnteredTryCatch()
	d.opCodes = append(d.opCodes, endOp)
	return nil
}

// anchorJumpEnteredTryCatch records jump entries into protected regions so checked exceptions stay inside their handlers.
func (d *Decompiler) anchorJumpEnteredTryCatch() {

	anchored := map[*OpCode]struct{}{}
	for _, op := range d.opCodes {
		if op.IsTryCatchParent && op.TryNode != nil {
			anchored[op.TryNode] = struct{}{}
		}
	}
	postAnchored := map[*OpCode]*OpCode{}
	for _, entry := range d.ExceptionTable {
		if entry.StartPc == entry.HandlerPc {
			continue
		}
		startIdx, ok := d.offsetToOpcodeIndex[entry.StartPc]
		if !ok {
			continue
		}
		tryStart := d.opCodes[startIdx]
		if _, ok := anchored[tryStart]; ok {
			continue
		}
		handlerIdx, ok := d.offsetToOpcodeIndex[entry.HandlerPc]
		if !ok {
			continue
		}
		handler := d.opCodes[handlerIdx]
		// Only repair handlers that are genuinely orphaned: if the handler already has a predecessor
		// edge it is reachable and will be structured by the existing logic (try-with-resources,
		// finally, switch-body try, multi-catch all add their own edges). Re-anchoring those would
		// double-structure them and corrupt the output. The bug we fix is specifically the
		// jump-entered try whose only handler edge (the inline LinkOpcode) was skipped on pre==nil,
		// leaving the handler with zero predecessors so DropUnreachableOpcode prunes it.
		if len(handler.Source) > 0 {
			continue
		}
		anchor, seen := postAnchored[tryStart]
		if !seen {
			// Pick a predecessor of the try body that lies OUTSIDE the protected region
			// [StartPc, EndPc) and is not the handler. It dominates entry into the try and is the
			// correct splice point (mirrors the role `pre` plays on the normal fall-through path).
			// A back-edge predecessor from inside the loop/try body must be skipped.
			for _, src := range tryStart.Source {
				if src == nil || src == tryStart || src == handler {
					continue
				}
				if src.CurrentOffset >= entry.StartPc && src.CurrentOffset < entry.EndPc {
					continue
				}
				anchor = src
				break
			}
			if anchor == nil {
				continue
			}
			postAnchored[tryStart] = anchor
		}
		LinkOpcode(anchor, handler)
		anchor.IsTryCatchParent = true
		anchor.TryNode = tryStart
		anchor.CatchNode = append(anchor.CatchNode, &CatchNode{
			ExceptionTypeIndex: entry.CatchType,
			StartIndex:         entry.StartPc,
			EndIndex:           entry.EndPc,
			OpCode:             handler,
		})
	}
}
func (d *Decompiler) DropUnreachableOpcode() error {
	// DropUnreachableOpcode and nop
	// Track reachability in a dense bitset when opcode IDs are verified unique,
	// falling back to a pointer map otherwise.
	var inlineBits [4]uint64
	var reachableBits []uint64
	limit := d.denseOpcodeLimit
	var visitNodeRecord map[*OpCode]struct{}
	if limit > 0 {
		words := (limit + 63) / 64
		if words <= len(inlineBits) {
			reachableBits = inlineBits[:words]
		} else {
			reachableBits = make([]uint64, words)
		}
	} else {
		visitNodeRecord = make(map[*OpCode]struct{}, len(d.opCodes))
	}
	err := d.walkOpCodes(d.opCodes[0], func(code *OpCode) ([]*OpCode, error) {
		if limit > 0 && code != nil && uint(code.Id) < uint(limit) {
			reachableBits[uint(code.Id)>>6] |= uint64(1) << (uint(code.Id) & 63)
		} else {
			if visitNodeRecord == nil {
				visitNodeRecord = make(map[*OpCode]struct{}, 4)
			}
			visitNodeRecord[code] = struct{}{}
		}
		return code.Target, nil
	})
	if err != nil {
		return err
	}
	newOpcodes := make([]*OpCode, 0, len(d.opCodes))
	for _, code := range d.opCodes {
		reachable := false
		if limit > 0 && code != nil && uint(code.Id) < uint(limit) {
			reachable = reachableBits[uint(code.Id)>>6]&(uint64(1)<<(uint(code.Id)&63)) != 0
		} else if visitNodeRecord != nil {
			_, reachable = visitNodeRecord[code]
		}
		if !reachable {
			continue
		}
		if code.Instr.OpCode == OP_NOP && !code.IsTryCatchParent && !code.IsCatch && len(code.Target) == 1 && code.Target[0] != code {
			for _, source := range code.Source {
				// Edge positions encode conditional polarity and switch indices.
				// Splice in place; removing then appending reverses a branch.
				for i, target := range source.Target {
					if target == code {
						source.Target[i] = code.Target[0]
					}
				}
				if source.Jmp == code.Id {
					source.Jmp = code.Target[0].Id
				}
				for _, target := range code.Target {
					target.Source = funk.Filter(target.Source, func(opCode *OpCode) bool {
						return opCode != code
					}).([]*OpCode)
					if !slices.Contains(target.Source, source) {
						target.Source = append(target.Source, source)
					}
				}
			}
		} else {
			newOpcodes = append(newOpcodes, code)
		}
	}
	d.opCodes = newOpcodes
	return nil
}
func (d *Decompiler) getPoolValue(index int) values.JavaValue {
	return d.constantPoolGetter(index)
}

// isLiteralIntOne reports whether a java literal is the integer constant 1, regardless of the
// concrete numeric Go type produced by the various *const/push opcodes.
func isLiteralIntOne(v values.JavaValue) bool {
	lit, ok := UnpackSoltValue(v).(*values.JavaLiteral)
	if !ok {
		return false
	}
	switch n := lit.Data.(type) {
	case int:
		return n == 1
	case int8:
		return n == 1
	case int16:
		return n == 1
	case int32:
		return n == 1
	case int64:
		return n == 1
	case uint8:
		return n == 1
	case uint16:
		return n == 1
	case uint32:
		return n == 1
	case uint64:
		return n == 1
	default:
		return fmt.Sprint(lit.Data) == "1"
	}
}

// tryFoldPostIncDec recognizes the post-increment / post-decrement idiom for a field or static
// whose stored value is `old (+|-) 1`, where `old` (the loaded field value) was duplicated on the
// stack via dup/dup_x1 and is reused as the expression result. The retained word must be exactly
// that same `old` object and its original field/receiver must match the write destination.
// Only then is putfield/putstatic the post-inc/dec of that field. The caller replaces the bare old
// value on the stack with this expression and drops the standalone assignment, keeping
// ternary/expression branches side-effect-free so the structuring pass can fold them.
func (d *Decompiler) tryFoldPostIncDec(stack StackSimulation, storedValue, destination values.JavaValue, member *values.JavaClassMember) (values.JavaValue, bool) {
	expr, ok := UnpackSoltValue(storedValue).(*values.JavaExpression)
	if !ok || len(expr.Values) != 2 {
		return nil, false
	}
	if expr.Op != ADD && expr.Op != SUB {
		return nil, false
	}
	if !isLiteralIntOne(expr.Values[1]) {
		return nil, false
	}
	if stack.Size() == 0 {
		return nil, false
	}
	// The old field value must be exactly the value currently on top of the stack (placed there
	// by the dup/dup_x1 that captured it for reuse), proving this is the post-op idiom.
	top := stack.Peek()
	if UnpackSoltValue(top) != UnpackSoltValue(expr.Values[0]) {
		return nil, false
	}
	target := originalPostFieldTarget(top, destination, member)
	if target == nil {
		return nil, false
	}
	// Suppress the temporary that dup/dup_x1 created to carry the old value, if any, so its
	// assignment statement is not emitted into the (ternary/expression) branch.
	if ref, ok := UnpackSoltValue(top).(*values.JavaRef); ok {
		d.selfOpFoldedRefs[ref.VarUid] = true
	}
	op := INC
	if expr.Op == SUB {
		op = DEC
	}
	// Render against the real field reference (this.f / Class.f), not the synthetic temporary.
	return values.NewBinaryExpression(target, expr.Values[1], op, target.Type()), true
}

// foldReordersSideEffect checks local interference before single-use folding.
// This is an IR analysis, not a source consumer: rendering here could execute
// deferred lexical/constructor callbacks before their source scope is wired.
// Unknown dependencies retain the temporary instead of guessing from Java text.
// =1.
func (d *Decompiler) foldReordersSideEffect(val values.JavaValue, node *Node, foldedRef *values.JavaRef) bool {

	if val == nil || node == nil || node.Statement == nil {
		return false
	}
	operation := values.InspectAccess(val)
	if operation.Effects&values.EffectOpaque != 0 {
		return true
	}
	if len(operation.Writes) == 0 {
		return false
	}
	use := statementAccess(node.Statement)
	if use.Effects&values.EffectOpaque != 0 {
		return true
	}
	for written := range operation.Writes {
		// The folded reference is replaced by the producer at this site.
		if values.SameLocal(written, foldedRef) {
			continue
		}
		for read := range use.Reads {
			if values.SameLocal(written, read) {
				return true
			}
		}
	}
	return false
}

// isLocalLoadOpcode reports whether op reads a local variable slot onto the operand stack.
func isLocalLoadOpcode(op int) bool { return LocalAccessOf(op).Read && op != OP_IINC && op != OP_RET }

// isReferenceLoadOpcode reports whether op is an ALOAD-family load (reads a reference, not a
// primitive). The JVM uses distinct load opcodes per type category, so the opcode alone tells us
// whether the slot is expected to hold a reference or a primitive at this read.
func isReferenceLoadOpcode(op int) bool {
	switch op {
	case OP_ALOAD, OP_ALOAD_0, OP_ALOAD_1, OP_ALOAD_2, OP_ALOAD_3:
		return true
	}
	return false
}

// isLocalStoreOpcode reports whether op defines a new value into a local slot (excludes IINC, which
// updates an existing slot in place and keeps the same logical variable/ref).
func isLocalStoreOpcode(op int) bool { return LocalAccessOf(op).Write && op != OP_IINC }

// refIsPrimitive reports whether ref currently carries a primitive type.
func refIsPrimitive(ref *values.JavaRef) bool {
	if ref == nil || ref.Type() == nil {
		return false
	}
	_, isPrim := ref.Type().RawType().(*types.JavaPrimer)
	return isPrim
}

// findLoadByRef scans all opcodes for the local-LOAD opcode (aload/iload/etc.) whose opcodeIdToRef
// entry matches the given ref's VarUid. This is used to locate the load that fed a value-returning
// invoke's receiver or argument (whose load is not a direct Source of the invoke because the FCE was
// pushed on the phase-1 stack and consumed later). Returns the matching load opcode or nil.
func (d *Decompiler) findLoadByRef(ref *values.JavaRef) *OpCode {
	if ref == nil {
		return nil
	}
	// Scan for local-load opcodes only (not stores or invokes). opcodeIdToRef is also keyed by
	// stores and dup-converted opcodes, so we must filter to loads to get the right slot via
	// GetRetrieveIdx.
	for _, op := range d.opCodes {
		if op == nil || op.Instr == nil {
			continue
		}
		if !isLocalLoadOpcode(op.Instr.OpCode) {
			continue
		}
		// Loads are NOT in opcodeIdToRef by default. But the load's produced ref is tracked via the
		// SlotValue pushed on the stack. Instead, match by slot: check if the load's slot produces a
		// ref whose opcodeIdToRef entry (from a store) matches. But we don't have a load->ref map.
		// Alternative: scan by offset — find the load nearest to but before the invoke that shares
		// the same slot as a store whose ref matches.
	}
	// No direct load->ref mapping available. Fall through to return nil; the Source-chain fallback
	// (findLocalLoadInSource) handles it.
	return nil
}

// isExactPrimer reports whether t is exactly the named primitive type (e.g. boolean, int).
func isExactPrimer(t types.JavaType, name string) bool {
	if t == nil {
		return false
	}
	p, ok := t.RawType().(*types.JavaPrimer)
	return ok && p.Name == name
}

// intLiteral01 reports whether v (unwrapped) is an int literal whose value is 0 or 1, i.e. a default
// initializer that can be losslessly re-typed to a boolean false/true.
func intLiteral01(v values.JavaValue) (*values.JavaLiteral, bool) {
	lit, ok := values.UnpackSoltValue(v).(*values.JavaLiteral)
	if !ok || lit == nil {
		return nil, false
	}
	if !isExactPrimer(lit.JavaType, types.JavaInteger) {
		return nil, false
	}
	iv, ok := lit.Data.(int)
	if !ok || (iv != 0 && iv != 1) {
		return nil, false
	}
	return lit, true
}

// opcodeStoresBooleanField reports whether a putfield/putstatic opcode targets a field whose declared
// type is exactly boolean (descriptor `Z`).
func (d *Decompiler) opcodeStoresBooleanField(op *OpCode) bool {
	if op == nil || len(op.Data) < 2 || d.constantPoolGetter == nil {
		return false
	}
	idx := int(Convert2bytesToInt(op.Data))
	m, ok := d.constantPoolGetter(idx).(*values.JavaClassMember)
	if !ok || m == nil {
		return false
	}
	return isExactPrimer(m.JavaType, types.JavaBoolean)
}

// functionReturnsBoolean reports whether the method currently being decompiled has return type
// exactly boolean.
func (d *Decompiler) functionReturnsBoolean() bool {
	if d.FunctionContext == nil {
		return false
	}
	ft, ok := d.FunctionContext.FunctionType.(*types.JavaFuncType)
	if !ok || ft == nil || ft.ReturnType == nil {
		return false
	}
	return isExactPrimer(ft.ReturnType, types.JavaBoolean)
}

func (d *Decompiler) calcOpcodeStackInfo(runtimeStackSimulation StackSimulation, opcode *OpCode) error {
	recordOpcodeHit(opcode.Instr.OpCode)
	funcCtx := d.FunctionContext
	checkAndConvertRef := func(value values.JavaValue) func(int) {
		// Duplicate the null literal directly. Materializing an Object temporary would lose its assignment compatibility with narrower field types.
		// Pending stack-merge slots hold only the first visited branch as a temporary seed until expression planning replaces the slot in place; never treat that seed as a bare null or local ref.
		pendingMerge := d.isPendingStackMergeSlot(value)
		if !pendingMerge {
			if values.IsNullLiteral(UnpackSoltValue(value)) {
				return func(int) {}
			}
		}

		if _, ok := UnpackSoltValue(runtimeStackSimulation.Peek()).(*values.JavaRef); !ok || pendingMerge {
			val := runtimeStackSimulation.Pop().(values.JavaValue)
			ref := runtimeStackSimulation.NewVar(val)
			ref.MarkOriginalStackMaterialization(int(opcode.CurrentOffset), opcode.Instr.OpCode, val)
			d.opcodeIdToRef[opcode] = append(d.opcodeIdToRef[opcode], [2]any{ref, true})
			// Record the real source value so the dup statement-parse handler does not rely on
			// stackConsumed[i] (which is mis-indexed when this is not the top-of-consume operand).
			d.dupConvertedRefValue[opcode] = append(d.dupConvertedRefValue[opcode], val)
			attr := d.delRefUserAttr[ref.VarUid]
			attr[2] = 1
			d.delRefUserAttr[ref.VarUid] = attr
			slotVal := values.NewSlotValue(ref, ref.Type())
			addUser := func(n int) {
				for i := 0; i < n; i++ {
					d.varUserMap.Set(ref, append(d.varUserMap.GetMust(ref), &VarFoldRule{
						Replace: func(v values.JavaValue) {
							slotVal.ResetValue(v)
						},
						CurrentOpcode: opcode,
					}))
				}
			}
			runtimeStackSimulation.Push(slotVal)
			addUser(1)
			return addUser
			//appendNode(statements.NewAssignStatement(ref, val, true))
		}
		return func(n int) {
			if n > 0 {
				// The existing SlotValue is shared by all duplicated stack entries.
				// Its one replacement callback is not a single evaluation site:
				// inlining a checkcast/call into it would execute that call for
				// every consumer. Retain the defining temporary until distinct
				// use sites are represented (this applies to all DUP families).
				if ref, ok := UnpackSoltValue(value).(*values.JavaRef); ok && ref != nil {
					d.disFoldRef = append(d.disFoldRef, ref)
				}
			}
		}
	}
	loadVarBySlot := func(slot int) values.JavaValue {
		varRef := runtimeStackSimulation.GetVar(slot)
		if bound, _ := d.sourceLocalRef(runtimeStackSimulation, opcode, slot, nil, false); bound != nil {
			varRef = bound

		}
		if varRef == nil && d.ActiveSSA != nil && d.ActiveSSA.LoadWebByPC[opcode.CurrentOffset] > 0 {
			web := d.ActiveSSA.LoadWebByPC[opcode.CurrentOffset]
			typ := loadOpcodeFallbackType(opcode.Instr.OpCode, d.ActiveSSA, opcode.CurrentOffset)
			varRef = runtimeStackSimulation.NewVar(values.NewJavaLiteral(nil, typ))
			varRef.ResetVarType(typ)
			if d.placeholderWebLoads == nil {
				d.placeholderWebLoads = map[int]bool{}
			}
			d.placeholderWebLoads[web] = true
		}
		slotvalue := values.NewSlotValue(varRef, varRef.Type())
		users := d.varUserMap.GetMust(varRef)
		d.varUserMap.Set(varRef, append(users, &VarFoldRule{
			loadView: slotvalue,
			Replace: func(v values.JavaValue) {
				slotvalue.ResetValue(v)
			},
			CurrentOpcode: opcode,
		}))
		return slotvalue
	}
	switch opcode.Instr.OpCode {
	case OP_ALOAD, OP_ILOAD, OP_LLOAD, OP_DLOAD, OP_FLOAD, OP_ALOAD_0, OP_ILOAD_0, OP_LLOAD_0, OP_DLOAD_0, OP_FLOAD_0, OP_ALOAD_1, OP_ILOAD_1, OP_LLOAD_1, OP_DLOAD_1, OP_FLOAD_1, OP_ALOAD_2, OP_ILOAD_2, OP_LLOAD_2, OP_DLOAD_2, OP_FLOAD_2, OP_ALOAD_3, OP_ILOAD_3, OP_LLOAD_3, OP_DLOAD_3, OP_FLOAD_3:
		var slot int = -1
		switch opcode.Instr.OpCode {
		case OP_ALOAD_0, OP_ILOAD_0, OP_LLOAD_0, OP_DLOAD_0, OP_FLOAD_0:
			slot = 0
		case OP_ALOAD_1, OP_ILOAD_1, OP_LLOAD_1, OP_DLOAD_1, OP_FLOAD_1:
			slot = 1
		case OP_ALOAD_2, OP_ILOAD_2, OP_LLOAD_2, OP_DLOAD_2, OP_FLOAD_2:
			slot = 2
		case OP_ALOAD_3, OP_ILOAD_3, OP_LLOAD_3, OP_DLOAD_3, OP_FLOAD_3:
			slot = 3
		default:
			slot = GetRetrieveIdx(opcode)
		}

		loaded := loadVarBySlot(slot)
		if len(opcode.Source) == 1 && !d.dispatchLocalMove(opcode.Source[0]) {
			update := opcode.Source[0]
			if delta, closed := d.immediateLocalPreUpdate(update, opcode, loaded); closed {
				if delta == 1 || delta == -1 {
					op := INC
					if delta == -1 {
						op = values.DEC
					}
					loaded = values.NewUnaryExpression(loaded, op, loaded.Type())
				} else {
					// IINC reads and writes this exact int binding and yields the
					// updated word to its private successor. Keep an enumerable
					// assignment, including delta zero, in the consumer's domain.
					// Only a local is admitted, so repeating its source spelling
					// as the assignment target introduces no receiver evaluation.
					rhs := values.NewBinaryExpression(loaded, values.NewJavaLiteral(delta, loaded.Type()), ADD, loaded.Type())
					loaded = values.NewAssignmentExpression(loaded, rhs, int(update.CurrentOffset), nil)
				}
				update.IincFoldedToPreOp = true
			} else if op, proved := d.immediateLocalTypedReloadUpdate(opcode, loaded); proved {
				ref := values.UnpackSoltValue(loaded).(*values.JavaRef)
				loaded = values.NewUnaryExpression(loaded, op, loaded.Type())
				d.disFoldRef = append(d.disFoldRef, ref)
				update.LocalStoreFoldedToTypedPreOp = true
			}
		}
		runtimeStackSimulation.Push(loaded)
		////return mkRetrieve(variableFactory);
	case OP_ACONST_NULL:
		runtimeStackSimulation.Push(values.NewOriginalNullLiteral(int(opcode.CurrentOffset)))
	case OP_ICONST_M1:
		runtimeStackSimulation.Push(values.NewJavaLiteral(-1, types.NewJavaPrimer(types.JavaInteger)))
	case OP_ICONST_0:
		runtimeStackSimulation.Push(values.NewJavaLiteral(0, types.NewJavaPrimer(types.JavaInteger)))
	case OP_ICONST_1:
		runtimeStackSimulation.Push(values.NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger)))
	case OP_ICONST_2:
		runtimeStackSimulation.Push(values.NewJavaLiteral(2, types.NewJavaPrimer(types.JavaInteger)))
	case OP_ICONST_3:
		runtimeStackSimulation.Push(values.NewJavaLiteral(3, types.NewJavaPrimer(types.JavaInteger)))
	case OP_ICONST_4:
		runtimeStackSimulation.Push(values.NewJavaLiteral(4, types.NewJavaPrimer(types.JavaInteger)))
	case OP_ICONST_5:
		runtimeStackSimulation.Push(values.NewJavaLiteral(5, types.NewJavaPrimer(types.JavaInteger)))
	case OP_LCONST_0:
		runtimeStackSimulation.Push(values.NewJavaLiteral(int64(0), types.NewJavaPrimer(types.JavaLong)))
	case OP_LCONST_1:
		runtimeStackSimulation.Push(values.NewJavaLiteral(int64(1), types.NewJavaPrimer(types.JavaLong)))
	case OP_FCONST_0:
		runtimeStackSimulation.Push(values.NewJavaLiteral(float32(0), types.NewJavaPrimer(types.JavaFloat)))
	case OP_FCONST_1:
		runtimeStackSimulation.Push(values.NewJavaLiteral(float32(1), types.NewJavaPrimer(types.JavaFloat)))
	case OP_FCONST_2:
		runtimeStackSimulation.Push(values.NewJavaLiteral(float32(2), types.NewJavaPrimer(types.JavaFloat)))
	case OP_DCONST_0:
		runtimeStackSimulation.Push(values.NewJavaLiteral(float64(0), types.NewJavaPrimer(types.JavaDouble)))
	case OP_DCONST_1:
		runtimeStackSimulation.Push(values.NewJavaLiteral(float64(1), types.NewJavaPrimer(types.JavaDouble)))
	case OP_BIPUSH:
		// The bipush operand is a SIGNED byte. Reading it unsigned turns -5 (0xFB) into 251 and
		// silently corrupts every negative byte literal; sign-extend via int8. Using a plain int
		// (not byte) also lets JavaLiteral.String render boolean 0/1 as false/true.
		runtimeStackSimulation.Push(values.NewJavaLiteral(int(int8(opcode.Data[0])), types.NewJavaPrimer(types.JavaInteger)))
	case OP_SIPUSH:
		// The sipush operand is a SIGNED short. Convert2bytesToInt returns uint16, so -10 (0xFFF6)
		// would become 65526; sign-extend through int16 before widening to int.
		runtimeStackSimulation.Push(values.NewJavaLiteral(int(int16(Convert2bytesToInt(opcode.Data))), types.NewJavaPrimer(types.JavaInteger)))
	case OP_ISTORE, OP_ASTORE, OP_LSTORE, OP_DSTORE, OP_FSTORE, OP_ISTORE_0, OP_ASTORE_0, OP_LSTORE_0, OP_DSTORE_0, OP_FSTORE_0, OP_ISTORE_1, OP_ASTORE_1, OP_LSTORE_1, OP_DSTORE_1, OP_FSTORE_1, OP_ISTORE_2, OP_ASTORE_2, OP_LSTORE_2, OP_DSTORE_2, OP_FSTORE_2, OP_ISTORE_3, OP_ASTORE_3, OP_LSTORE_3, OP_DSTORE_3, OP_FSTORE_3:
		opcode.LocalStoreFoldedToPostOp = false
		opcode.LocalStoreFoldedToTypedPreOp = false
		slot := GetStoreIdx(opcode)
		value := runtimeStackSimulation.Pop().(values.JavaValue)
		d.slotStoreValue[opcode] = value
		oldRef := runtimeStackSimulation.GetVar(slot)
		ref, isFirst := d.sourceLocalRef(runtimeStackSimulation, opcode, slot, value, true)
		if ref == nil {
			ref, isFirst = runtimeStackSimulation.AssignVar(slot, value)
		}
		runtimeStackSimulation.SetVar(slot, ref)
		if d.ActiveSSA == nil && slot == 0 && oldRef != nil && oldRef.IsThis && ref != nil && oldRef.VarUid == ref.VarUid {
			ref.IsThis = false
		}
		d.markThisAliasStore(opcode, slot, value, oldRef, ref, isFirst)
		if d.traceEnabled("slot-version") {
			last := d.slotStoreTrace[slot]
			oldType, newType := "<nil>", "<nil>"
			if oldRef != nil && oldRef.Type() != nil {
				oldType = oldRef.Type().String(d.FunctionContext)
			}
			if value != nil && value.Type() != nil {
				newType = value.Type().String(d.FunctionContext)
			}
			reused := oldRef != nil && ref != nil && oldRef.VarUid == ref.VarUid
			sameType := oldType == newType
			d.tracef("slot-version", "store offset=%d slot=%d reused=%v sameType=%v isFirst=%v lastOffset=%d old=%s new=%s value=%s",
				opcode.CurrentOffset, slot, reused, sameType, isFirst, last.offset, traceRef(oldRef, d.FunctionContext),
				traceRef(ref, d.FunctionContext), traceValue(value, d.FunctionContext))
			if reused && sameType && last.ref != nil {
				d.tracef("slot-version", "shadow-split-candidate slot=%d previousOffset=%d currentOffset=%d ref=%s",
					slot, last.offset, opcode.CurrentOffset, traceRef(ref, d.FunctionContext))
			}
		}
		d.slotStoreTrace[slot] = slotStoreTraceInfo{offset: opcode.CurrentOffset, ref: ref}
		if d.localBindings == nil && ref != nil && !(values.IsBooleanStackNarrowing(ref.Type(), value) && d.localWebHasNumericConsumer(opcode, value)) {
			statements.NewAssignStatement(ref, value, isFirst)
		} else if ref == nil {
			statements.NewAssignStatement(ref, value, isFirst)
		}
		d.opcodeIdToRef[opcode] = append(d.opcodeIdToRef[opcode], [2]any{ref, isFirst})
		if !isFirst && ref != nil && runtimeStackSimulation.Size() > 0 {
			if op, proved := d.immediateLocalPostUpdate(opcode, ref, runtimeStackSimulation.Peek()); proved {
				// Keep the original load's enumerable target: later source binding
				// reconciliation must update this write as well as ordinary reads.
				post := values.NewBinaryExpression(runtimeStackSimulation.Peek(), values.NewJavaLiteral(1, ref.Type()), op, ref.Type())
				d.disFoldRef = append(d.disFoldRef, ref)
				runtimeStackSimulation.ReplaceTop(post)
				// This is the semantic replacement's producer. STORE still
				// has no decoded push in stackProduced or extra consumed word.
				d.stackValueProducers[post] = opcode
				opcode.LocalStoreFoldedToPostOp = true
			} else if duplicate, target, op, proved := d.immediateLocalTypedPreUpdate(opcode, ref, runtimeStackSimulation.Peek(), value); proved {
				pre := values.NewUnaryExpression(target, op, ref.Type())
				d.disFoldRef = append(d.disFoldRef, ref)
				runtimeStackSimulation.ReplaceTop(pre)
				d.stackValueProducers[pre] = opcode
				opcode.LocalStoreFoldedToTypedPreOp = true
				duplicate.LocalUpdateDupFolded = true
			}
		}
		// Track the first store for later origin-sensitive folds.
		if isFirst && ref != nil {
			if _, exists := d.refToCreatingStore[ref]; !exists {
				d.refToCreatingStore[ref] = opcode
			}
		}
		if ref != nil {
			attr := d.delRefUserAttr[ref.VarUid]
			attr[1]++
			d.delRefUserAttr[ref.VarUid] = attr
		}

		if v, ok := value.(*values.CustomValue); ok {
			if v.Flag == "exception" {
				d.disFoldRef = append(d.disFoldRef, ref)
				loadVarBySlot(slot)
			}
		}
		if !isFirst {
			d.disFoldRef = append(d.disFoldRef, ref)
		}
	case OP_NEW:
		n := Convert2bytesToInt(opcode.Data)
		javaClass := d.constantPoolGetter(int(n)).(*values.JavaClassValue)
		//runtimeStackSimulation.Push(javaClass)
		newValue := values.NewNewExpression(javaClass.Type())
		newValue.OriginPC, newValue.HasOriginPC = int(opcode.CurrentOffset), true
		runtimeStackSimulation.Push(newValue)
		//appendNode()
	case OP_NEWARRAY:
		length := runtimeStackSimulation.Pop().(values.JavaValue)
		primerTypeName := types.GetPrimerArrayType(int(opcode.Data[0]))
		newValue := values.NewNewArrayExpression(types.NewJavaArrayType(primerTypeName), length)
		newValue.OriginPC, newValue.HasOriginPC = int(opcode.CurrentOffset), true
		runtimeStackSimulation.Push(newValue)
	case OP_ANEWARRAY:
		value := d.getPoolValue(int(Convert2bytesToInt(opcode.Data)))
		length := runtimeStackSimulation.Pop().(values.JavaValue)
		arrayType := types.NewJavaArrayType(value.(*values.JavaClassValue).Type())
		exp := values.NewNewArrayExpression(arrayType, length)
		exp.OriginPC, exp.HasOriginPC = int(opcode.CurrentOffset), true
		runtimeStackSimulation.Push(exp)
	case OP_MULTIANEWARRAY:
		// The constant-pool entry is ALREADY the full array class type (e.g. "[[I" is
		// int[][]); the third operand byte is the count of explicitly-sized leading
		// dimensions whose lengths are on the stack (always <= the array rank). The
		// type must be used as-is: re-wrapping it once per popped dimension doubled the
		// rank, turning `new int[3][4]` into a 7-dimensional `new int[3][4][][]`.
		typ := d.constantPoolGetter(int(Convert2bytesToInt(opcode.Data[:2]))).(*values.JavaClassValue).Type()
		dims := int(opcode.Data[2])
		lens := make([]values.JavaValue, 0, dims)
		for _, v := range runtimeStackSimulation.PopN(dims) {
			lens = append(lens, v.(values.JavaValue))
		}
		lens = funk.Reverse(lens).([]values.JavaValue)
		exp := values.NewNewArrayExpression(typ, lens...)
		exp.OriginPC, exp.HasOriginPC = int(opcode.CurrentOffset), true
		runtimeStackSimulation.Push(exp)
	case OP_ARRAYLENGTH:
		ref := runtimeStackSimulation.Pop().(values.JavaValue)

		var expectedArr types.JavaType
		if ref != nil && ref.Type() != nil && ref.Type().IsArray() {
			expectedArr = ref.Type()
		}
		runtimeStackSimulation.Push(&values.ArrayLengthExpression{Array: ref, ExpectedArrayType: expectedArr, OriginPC: int(opcode.CurrentOffset), HasOriginPC: true})
	case OP_AALOAD, OP_IALOAD, OP_BALOAD, OP_CALOAD, OP_FALOAD, OP_LALOAD, OP_DALOAD, OP_SALOAD:
		index := runtimeStackSimulation.Pop().(values.JavaValue)
		ref := runtimeStackSimulation.Pop().(values.JavaValue)
		member := values.NewTypedJavaArrayMember(ref, index, expectedArrayTypeForOpcode(opcode.Instr.OpCode, ref))
		member.OriginPC, member.HasOriginPC = int(opcode.CurrentOffset), true
		runtimeStackSimulation.Push(member)
	case OP_AASTORE, OP_IASTORE, OP_BASTORE, OP_CASTORE, OP_FASTORE, OP_LASTORE, OP_DASTORE, OP_SASTORE:
		value := runtimeStackSimulation.Pop().(values.JavaValue)
		index := runtimeStackSimulation.Pop().(values.JavaValue)
		ref := runtimeStackSimulation.Pop().(values.JavaValue)
		member := values.NewTypedJavaArrayMember(ref, index, expectedArrayTypeForOpcode(opcode.Instr.OpCode, ref))
		member.OriginPC, member.HasOriginPC = int(opcode.CurrentOffset), true
		statements.NewArrayMemberAssignStatement(member, value)
	case OP_LCMP, OP_DCMPG, OP_DCMPL, OP_FCMPG, OP_FCMPL:
		right := runtimeStackSimulation.Pop().(values.JavaValue)
		left := runtimeStackSimulation.Pop().(values.JavaValue)
		if comparisonHasDirectZeroBranch(opcode) {
			if opcode.Instr.OpCode == OP_LCMP {
				runtimeStackSimulation.Push(values.NewJavaCompare(left, right))
			} else {
				runtimeStackSimulation.Push(values.NewJavaFloatingCompare(left, right, opcode.Instr.OpCode == OP_FCMPL || opcode.Instr.OpCode == OP_DCMPL))
			}
		} else {
			left, right = d.comparisonWordOperands(runtimeStackSimulation, opcode, left, right)
			runtimeStackSimulation.Push(values.NewJavaComparisonWord(left, right, opcode.Instr.OpCode == OP_FCMPG || opcode.Instr.OpCode == OP_DCMPG))
		}
	case OP_LSUB, OP_ISUB, OP_DSUB, OP_FSUB, OP_LADD, OP_IADD, OP_FADD, OP_DADD, OP_IREM, OP_FREM, OP_LREM, OP_DREM, OP_IDIV, OP_FDIV, OP_DDIV, OP_LDIV, OP_IMUL, OP_DMUL, OP_FMUL, OP_LMUL, OP_LAND, OP_LOR, OP_LXOR, OP_ISHR, OP_ISHL, OP_LSHL, OP_LSHR, OP_IUSHR, OP_LUSHR, OP_IOR, OP_IAND, OP_IXOR:
		var op string
		switch opcode.Instr.OpCode {
		case OP_LSUB, OP_ISUB, OP_DSUB, OP_FSUB:
			op = SUB
		case OP_LADD, OP_IADD, OP_FADD, OP_DADD:
			op = ADD
		case OP_IREM, OP_FREM, OP_LREM, OP_DREM:
			op = REM
		case OP_IDIV, OP_FDIV, OP_DDIV, OP_LDIV:
			op = DIV
		case OP_IMUL, OP_DMUL, OP_FMUL, OP_LMUL:
			op = MUL
		case OP_LAND, OP_IAND:
			op = AND
		case OP_LOR, OP_IOR:
			op = OR
		case OP_LXOR, OP_IXOR:
			op = XOR
		case OP_ISHR, OP_LSHR:
			op = SHR
		case OP_ISHL, OP_LSHL:
			op = SHL
		case OP_IUSHR, OP_LUSHR:
			op = USHR
		default:
			// Unknown shift opcode: default to shift-left as a safe fallback.
			op = SHL
		}
		var2 := runtimeStackSimulation.Pop().(values.JavaValue)
		var1 := runtimeStackSimulation.Pop().(values.JavaValue)
		// JVM integer arithmetic produces int even when both operands have narrower source types.
		resultType := var1.Type()
		switch opcode.Instr.OpCode {
		case OP_IADD, OP_ISUB, OP_IMUL, OP_IDIV, OP_IREM, OP_IAND, OP_IOR, OP_IXOR,
			OP_ISHL, OP_ISHR, OP_IUSHR:
			resultType = types.NewJavaPrimer(types.JavaInteger)
		case OP_LADD, OP_LSUB, OP_LMUL, OP_LDIV, OP_LREM, OP_LAND, OP_LOR, OP_LXOR,
			OP_LSHL, OP_LSHR, OP_LUSHR:
			resultType = types.NewJavaPrimer(types.JavaLong)
		}
		var expression values.JavaValue
		switch opcode.Instr.OpCode {
		case OP_IDIV, OP_IREM, OP_LDIV, OP_LREM:
			expression = values.NewOriginalIntegerTrapExpression(var1, var2, op, resultType, int(opcode.CurrentOffset))
		default:
			expression = values.NewBinaryExpression(var1, var2, op, resultType)
		}
		runtimeStackSimulation.Push(expression)
	case OP_I2B, OP_I2C, OP_I2D, OP_I2F, OP_I2L, OP_I2S, OP_L2D, OP_L2F, OP_L2I, OP_F2D, OP_F2I, OP_F2L, OP_D2F, OP_D2I, OP_D2L:
		var typ types.JavaType
		switch opcode.Instr.OpCode {
		case OP_I2B:
			typ = types.NewJavaPrimer(types.JavaByte)
		case OP_I2C:
			typ = types.NewJavaPrimer(types.JavaChar)
		case OP_I2D:
			typ = types.NewJavaPrimer(types.JavaDouble)
		case OP_I2F:
			typ = types.NewJavaPrimer(types.JavaFloat)
		case OP_I2L:
			typ = types.NewJavaPrimer(types.JavaLong)
		case OP_I2S:
			typ = types.NewJavaPrimer(types.JavaShort)
		case OP_L2D:
			typ = types.NewJavaPrimer(types.JavaDouble)
		case OP_L2F:
			typ = types.NewJavaPrimer(types.JavaFloat)
		case OP_L2I:
			typ = types.NewJavaPrimer(types.JavaInteger)
		case OP_F2D:
			typ = types.NewJavaPrimer(types.JavaDouble)
		case OP_F2I:
			typ = types.NewJavaPrimer(types.JavaInteger)
		case OP_F2L:
			typ = types.NewJavaPrimer(types.JavaLong)
		case OP_D2F:
			typ = types.NewJavaPrimer(types.JavaFloat)
		case OP_D2I:
			typ = types.NewJavaPrimer(types.JavaInteger)
		case OP_D2L:
			typ = types.NewJavaPrimer(types.JavaLong)
		}
		arg := runtimeStackSimulation.Pop().(values.JavaValue)
		cast := values.NewOriginalPrimitiveConversion(arg, typ, int(opcode.CurrentOffset))
		if cast == nil {
			return fmt.Errorf("invalid primitive conversion at PC %d", opcode.CurrentOffset)
		}
		runtimeStackSimulation.Push(cast)
	case OP_INSTANCEOF:
		classInfo := d.constantPoolGetter(int(Convert2bytesToInt(opcode.Data))).(*values.JavaClassValue).Type()
		value := runtimeStackSimulation.Pop().(values.JavaValue)
		instanceOf := values.NewOriginalInstanceOf(value, classInfo, int(opcode.CurrentOffset))
		retain := d.FunctionContext != nil && d.FunctionContext.RetainUnprovedSource
		if instanceOf == nil {
			if !retain {
				return fmt.Errorf("invalid original instanceof at PC %d", opcode.CurrentOffset)
			}
			instanceOf = values.NewCustomValue(func(funcCtx *class_context.ClassContext) string {
				return fmt.Sprintf("%s instanceof %s", values.AssignmentOperand(value, funcCtx), classInfo.String(funcCtx))
			}, func() types.JavaType {
				return types.NewJavaPrimer(types.JavaBoolean)
			})
			instanceOf.Flag = "instanceof"
			instanceOf.CapturesKnown = true
			instanceOf.Captures = []values.JavaValue{value}
			instanceOf.OriginPC, instanceOf.HasOriginPC = int(opcode.CurrentOffset), true
		} else if false {
			instanceOf = values.NewCustomValue(func(funcCtx *class_context.ClassContext) string {
				return fmt.Sprintf("%s instanceof %s", values.AssignmentOperand(value, funcCtx), classInfo.String(funcCtx))
			}, func() types.JavaType {
				return types.NewJavaPrimer(types.JavaBoolean)
			})
			// Diagnostic control: keep the legacy operand without forwarding
			// rebinding. It has no original-type-test proof capability.
			instanceOf.Flag = "instanceof"
			instanceOf.CapturesKnown = true
			instanceOf.Captures = []values.JavaValue{value}
			instanceOf.OriginPC, instanceOf.HasOriginPC = int(opcode.CurrentOffset), true
		}
		runtimeStackSimulation.Push(instanceOf)
	case OP_CHECKCAST:
		classInfo := d.constantPoolGetter(int(Convert2bytesToInt(opcode.Data))).(*values.JavaClassValue).Type()
		arg := runtimeStackSimulation.Pop().(values.JavaValue)
		// Keep the original operand of the checkcast available for source-use analysis.
		d.checkcastInnerArg[opcode] = arg
		value := values.NewOriginalCheckCast(arg, classInfo, int(opcode.CurrentOffset))
		if tv := values.SyntheticBoundErasureTypeVar(funcCtx, arg, classInfo); tv != nil {
			value.ViewAsTypeVar(tv)
		}
		if d.canInlineImmediateZeroArgCheckcast(opcode, classInfo) || d.canInlineCheckcastArgument(opcode) || d.canInlineImmediateCheckcastField(opcode, classInfo) || d.canInlineImmediateCheckcastFieldStore(opcode, classInfo) || d.canInlineCheckcastArrayStore(opcode, classInfo) || d.canInlineImmediateCheckcastThrow(opcode) {
			d.inlineCheckcast[opcode] = true
			runtimeStackSimulation.Push(value)
			break
		}
		ref := runtimeStackSimulation.NewVar(value)
		slotvalue := values.NewSlotValue(ref, ref.Type())
		users := d.varUserMap.GetMust(ref)
		d.varUserMap.Set(ref, append(users, &VarFoldRule{
			Replace: func(v values.JavaValue) {
				slotvalue.ResetValue(v)
			},
			CurrentOpcode:    opcode,
			UserIsNextOpcode: true,
		}))
		runtimeStackSimulation.Push(slotvalue)
	case OP_INVOKESTATIC:
		classInfo := d.GetMethodFromPool(int(Convert2bytesToInt(opcode.Data)))
		funcCallValue := values.NewFunctionCallExpression(nil, classInfo, classInfo.JavaType.FunctionType()) // 不push到栈中
		//funcCallValue.JavaType = classInfo.JavaType
		funcCallValue.Object = values.NewJavaClassValue(types.NewJavaClass(classInfo.Name))
		funcCallValue.IsStatic = true
		stampInvokeWitness(funcCallValue, values.InvokeStatic, opcode)
		for i := 0; i < len(funcCallValue.FuncType.ParamTypes); i++ {
			funcCallValue.Arguments = append(funcCallValue.Arguments, runtimeStackSimulation.Pop().(values.JavaValue))
		}
		bindInvocationArguments(funcCallValue)
		d.retainLambdaStaticQualifier(opcode, funcCallValue)
		funcCallValue.RetainFunctionalReturnSignature(funcCtx)
		d.invokeFuncCall[opcode] = funcCallValue
		if funcCallValue.FuncType.ReturnType.String(funcCtx) != types.NewJavaPrimer(types.JavaVoid).String(funcCtx) {
			runtimeStackSimulation.Push(funcCallValue)
		}
	case OP_INVOKEDYNAMIC:
		index, name, desc := d.ConstantPoolInvokeDynamicInfo(int(Convert2bytesToInt(opcode.Data)))
		callSiteReturnType, err := types.ParseMethodDescriptor(desc)
		if err != nil {
			return err
		}
		args := []values.JavaValue{}
		paramLen := len(callSiteReturnType.FunctionType().ParamTypes)
		for i := 0; i < paramLen; i++ {
			args = append(args, runtimeStackSimulation.Pop())
		}
		resultType := callSiteReturnType.FunctionType().ReturnType
		d.InvokeDynamicName = name
		if int(index) < 0 || int(index) >= len(d.BootstrapMethods) {
			req := CallSiteRequest{
				Identity:            BootstrapIdentity{},
				CallSiteName:        name,
				CallSiteDescriptor:  desc,
				DynamicArgs:         args,
				TargetSourceVersion: d.TargetSourceVersion,
				ClassMajor:          d.ClassMajor,
				OriginPC:            int(opcode.CurrentOffset),
			}
			rep := invalidDispatch(req, FamilyUnknown, DiagBootstrapInvalid,
				fmt.Sprintf("bootstrap_method_attr_index %d out of range [0,%d)", index, len(d.BootstrapMethods)),
				resultType)
			d.BootstrapReports = append(d.BootstrapReports, rep)
			if resultType.String(funcCtx) != types.NewJavaPrimer(types.JavaVoid).String(funcCtx) {
				runtimeStackSimulation.Push(rep.Value)
			}
			return fmt.Errorf("invalid_input: %s", rep.Reason)
		}
		refMethod := d.BootstrapMethods[index]
		memberInfo, ok := refMethod.Ref.(*values.JavaClassMember)
		if !ok || memberInfo == nil {
			req := CallSiteRequest{
				CallSiteName:        name,
				CallSiteDescriptor:  desc,
				StaticArgs:          refMethod.Arguments,
				DynamicArgs:         args,
				TargetSourceVersion: d.TargetSourceVersion,
				ClassMajor:          d.ClassMajor,
				OriginPC:            int(opcode.CurrentOffset),
			}
			rep := invalidDispatch(req, FamilyUnknown, DiagBootstrapInvalid, "bootstrap_method_ref is not a method handle member", resultType)
			d.BootstrapReports = append(d.BootstrapReports, rep)
			if resultType.String(funcCtx) != types.NewJavaPrimer(types.JavaVoid).String(funcCtx) {
				runtimeStackSimulation.Push(rep.Value)
			}
			return fmt.Errorf("invalid_input: %s", rep.Reason)
		}
		id, idErr := IdentityFromMember(memberInfo)
		req := CallSiteRequest{
			Identity:            id,
			CallSiteName:        name,
			CallSiteDescriptor:  desc,
			StaticArgs:          refMethod.Arguments,
			DynamicArgs:         args,
			TargetSourceVersion: d.TargetSourceVersion,
			ClassMajor:          d.ClassMajor,
			OriginPC:            int(opcode.CurrentOffset),
		}
		if idErr != nil {
			rep := invalidDispatch(req, FamilyUnknown, DiagBootstrapInvalid, idErr.Error(), resultType)
			d.BootstrapReports = append(d.BootstrapReports, rep)
			if resultType.String(funcCtx) != types.NewJavaPrimer(types.JavaVoid).String(funcCtx) {
				runtimeStackSimulation.Push(rep.Value)
			}
			return fmt.Errorf("invalid_input: %s", rep.Reason)
		}
		snapshotFamily := id.Normalized() == IdentityMakeConcat || id.Normalized() == IdentityMakeConcatWithConstants || id.Normalized() == IdentityLambdaMetafactory || id.Normalized() == IdentityLambdaAltMetafactory
		if (id.Normalized() == IdentityLambdaMetafactory || id.Normalized() == IdentityLambdaAltMetafactory) &&
			d.canInlineConditionalLambda(opcode, args) {
			snapshotFamily = false
		}
		// Java source cannot declare operand temps before this()/super().
		// Preserve the original constructor-argument expression there; unsafe
		// concat operands remain explicitly unsupported by the adapter.
		if d.FunctionContext != nil && d.FunctionContext.FunctionName == "<init>" && !d.constructorInitialized {
			snapshotFamily = false
		}
		if snapshotFamily {
			req.DynamicArgs, err = d.snapshotDynamicOperands(opcode, runtimeStackSimulation, args, callSiteReturnType.FunctionType().ParamTypes)
			if err != nil {
				return err
			}
		}
		rep := DispatchInvokeDynamic(req, d, runtimeStackSimulation, resultType)
		d.BootstrapReports = append(d.BootstrapReports, rep)
		// Source capability is decided by status, not by the presence of a
		// diagnostic value. Unknown/unsupported adapters may retain a typed
		// opaque value for analysis; emitting it would invent a return value
		// or discard a void call's linkage and effects. Keep the report and
		// refuse this body before consuming any such value.
		if rep.Status == "unsupported" {
			return fmt.Errorf("unsupported_source: %s", rep.Reason)
		}
		if rep.Status == "invalid_input" {
			if resultType.String(funcCtx) != types.NewJavaPrimer(types.JavaVoid).String(funcCtx) {
				runtimeStackSimulation.Push(rep.Value)
			}
			return fmt.Errorf("invalid_input: %s", rep.Reason)
		}
		callResult := rep.Value
		if fc, ok := values.UnpackSoltValue(callResult).(*values.FunctionCallExpression); ok && fc != nil {
			stampInvokeWitness(fc, values.InvokeDynamic, opcode)
			if fc.Descriptor == "" {
				fc.Descriptor = desc
			}
			if fc.FunctionName == "" {
				fc.FunctionName = name
			}
		}
		if snapshotFamily && rep.Status == "" && callResult != nil {
			callResult = d.snapshotDynamicResult(opcode, runtimeStackSimulation, callResult)
		}
		if callResult != nil && callResult.String(funcCtx) != types.NewJavaPrimer(types.JavaVoid).String(funcCtx) {
			runtimeStackSimulation.Push(callResult)
		}
	case OP_INVOKESPECIAL:
		classInfo := d.GetMethodFromPool(int(Convert2bytesToInt(opcode.Data)))
		funcCallValue := values.NewFunctionCallExpression(nil, classInfo, classInfo.JavaType.FunctionType()) // 不push到栈中
		funcCallValue.IsSpecialInvoke = true
		stampInvokeWitness(funcCallValue, values.InvokeSpecial, opcode)
		for i := 0; i < len(funcCallValue.FuncType.ParamTypes); i++ {
			funcCallValue.Arguments = append(funcCallValue.Arguments, runtimeStackSimulation.Pop().(values.JavaValue))
		}
		bindInvocationArguments(funcCallValue)

		funcCallValue.Object = runtimeStackSimulation.Pop().(values.JavaValue)
		if funcCallValue.FunctionName == "<init>" {
			if ref, ok := values.UnpackSoltValue(funcCallValue.Object).(*values.JavaRef); ok && d.isThisOrAliasRef(ref) {
				d.constructorInitialized = true
			}
		}
		funcCallValue.RetainFunctionalReturnSignature(funcCtx)
		d.invokeFuncCall[opcode] = funcCallValue
		if funcCallValue.FuncType.ReturnType.String(funcCtx) != types.NewJavaPrimer(types.JavaVoid).String(funcCtx) {
			runtimeStackSimulation.Push(funcCallValue)
		}
	case OP_INVOKEINTERFACE:
		classInfo := d.GetMethodFromPool(int(Convert2bytesToInt(opcode.Data)))
		funcCallValue := values.NewFunctionCallExpression(nil, classInfo, classInfo.JavaType.FunctionType()) // 不push到栈中
		stampInvokeWitness(funcCallValue, values.InvokeInterface, opcode)
		for i := 0; i < len(funcCallValue.FuncType.ParamTypes); i++ {
			funcCallValue.Arguments = append(funcCallValue.Arguments, runtimeStackSimulation.Pop().(values.JavaValue))
		}
		bindInvocationArguments(funcCallValue)
		funcCallValue.Object = runtimeStackSimulation.Pop().(values.JavaValue)
		funcCallValue.RetainFunctionalReturnSignature(funcCtx)
		d.invokeFuncCall[opcode] = funcCallValue
		if funcCallValue.FuncType.ReturnType.String(funcCtx) != types.NewJavaPrimer(types.JavaVoid).String(funcCtx) {
			runtimeStackSimulation.Push(funcCallValue)
		}
	case OP_INVOKEVIRTUAL:
		classInfo := d.GetMethodFromPool(int(Convert2bytesToInt(opcode.Data)))
		funcCallValue := values.NewFunctionCallExpression(nil, classInfo, classInfo.JavaType.FunctionType()) // 不push到栈中
		stampInvokeWitness(funcCallValue, values.InvokeVirtual, opcode)
		for i := 0; i < len(funcCallValue.FuncType.ParamTypes); i++ {
			funcCallValue.Arguments = append(funcCallValue.Arguments, runtimeStackSimulation.Pop().(values.JavaValue))
		}
		bindInvocationArguments(funcCallValue)
		funcCallValue.Object = runtimeStackSimulation.Pop().(values.JavaValue)
		funcCallValue.RetainFunctionalReturnSignature(funcCtx)
		d.invokeFuncCall[opcode] = funcCallValue
		if funcCallValue.FuncType.ReturnType.String(funcCtx) != types.NewJavaPrimer(types.JavaVoid).String(funcCtx) {
			runtimeStackSimulation.Push(funcCallValue)
		}
	case OP_RETURN:
	case OP_IF_ACMPEQ, OP_IF_ACMPNE, OP_IF_ICMPLT, OP_IF_ICMPGE, OP_IF_ICMPGT, OP_IF_ICMPNE, OP_IF_ICMPEQ, OP_IF_ICMPLE:
		op := GetNotOp(opcode)
		rv := runtimeStackSimulation.Pop().(values.JavaValue)
		lv := runtimeStackSimulation.Pop().(values.JavaValue)

		statements.NewConditionStatement(values.NewJavaCompare(lv, rv), op)
	case OP_IFNONNULL:
		statements.NewConditionStatement(values.NewJavaCompare(runtimeStackSimulation.Pop().(values.JavaValue), values.JavaNull), EQ)
	case OP_IFNULL:
		statements.NewConditionStatement(values.NewJavaCompare(runtimeStackSimulation.Pop().(values.JavaValue), values.JavaNull), NEQ)
	case OP_IFEQ, OP_IFNE, OP_IFLE, OP_IFLT, OP_IFGT, OP_IFGE:
		op := ""
		switch opcode.Instr.OpCode {
		case OP_IFEQ:
			op = "=="
		case OP_IFNE:
			op = "!="
		case OP_IFLE:
			op = "<="
		case OP_IFLT:
			op = "<"
		case OP_IFGT:
			op = ">"
		case OP_IFGE:
			op = ">="
		}
		op = GetReverseOp(op)
		runtimeStackSimulation.Pop()
	case OP_JSR, OP_JSR_W:
		// The JSR inliner should have handled these. If it bailed (e.g. switch + jsr
		// in the same method), treat as no-op rather than failing the entire method.
		// This produces partial output (missing finally body) instead of a full stub.
	case OP_RET:
		// Same as above — no-op if inliner bailed.
	case OP_GOTO, OP_GOTO_W:
	case OP_ATHROW:
		runtimeStackSimulation.Pop()
	case OP_IRETURN:
		v := runtimeStackSimulation.Pop().(values.JavaValue)
		resetReturnValueTypeSafe(v, funcCtx)
		statements.NewReturnStatement(v)
	case OP_ARETURN, OP_LRETURN, OP_DRETURN, OP_FRETURN:
		v := runtimeStackSimulation.Pop().(values.JavaValue)
		resetReturnValueTypeSafe(v, funcCtx)
		statements.NewReturnStatement(v)
	case OP_GETFIELD:
		index := Convert2bytesToInt(opcode.Data)
		member := d.constantPoolGetter(int(index)).(*values.JavaClassMember)
		v := runtimeStackSimulation.Pop().(values.JavaValue)
		v = castAnonSubclassReceiverForOwnField(v, member, funcCtx)
		fieldType := member.JavaType
		// A proven lexical capture supplies the caller's parameterization while
		// the original member descriptor and opcode remain unchanged.
		if funcCtx != nil && funcCtx.SourceCapturedFieldType != nil {
			if ref, ok := values.UnpackSoltValue(v).(*values.JavaRef); ok && d.isThisOrAliasRef(ref) {
				if view, ok := funcCtx.SourceCapturedFieldType(int(opcode.CurrentOffset), strings.ReplaceAll(member.Name, ".", "/"), member.Member, member.Description).(types.JavaType); ok && view != nil {
					fieldType = view.Copy()
				}
			}
		}
		field := values.NewRefMember(v, member.Member, fieldType)
		field.OriginPC, field.HasOriginPC = int(opcode.CurrentOffset), true
		field.MarkOriginalFieldRead(member, int(opcode.CurrentOffset))
		runtimeStackSimulation.Push(field)
	case OP_GETSTATIC:
		index := Convert2bytesToInt(opcode.Data)
		member := d.constantPoolGetter(int(index)).(*values.JavaClassMember)
		// A pool member is shared by every GETSTATIC. Origin belongs to this
		// evaluation, so keep it on a copy rather than overwriting the pool.
		field := *member
		field.OriginPC, field.HasOriginPC = int(opcode.CurrentOffset), true
		field.MarkOriginalFieldRead(member, int(opcode.CurrentOffset))
		if d.clinitOwnReadNeedsQualification(member, int(opcode.CurrentOffset)) {
			field.QualifiedRead = true
		}
		runtimeStackSimulation.Push(&field)
	case OP_PUTSTATIC:
		index := Convert2bytesToInt(opcode.Data)
		staticVal := d.constantPoolGetter(int(index))
		value := runtimeStackSimulation.Pop().(values.JavaValue)
		if selfOp, ok := d.tryFoldPostIncDec(runtimeStackSimulation, value, staticVal, staticVal.(*values.JavaClassMember)); ok {
			// static field post-increment/decrement reused as a value: drop the bare old
			// value left by dup and push `field++` / `field--` instead.
			runtimeStackSimulation.Pop()
			runtimeStackSimulation.Push(selfOp)
			opcode.SelfOpFolded = true
		} else {
			var targetType types.JavaType
			if staticVal != nil {
				targetType = staticVal.Type()
			}
			if !(values.IsBooleanStackNarrowing(targetType, value) && d.localWebHasNumericConsumer(opcode, value)) {
				statements.NewAssignStatement(staticVal, value, false)
			}
		}
	case OP_PUTFIELD:
		index := Convert2bytesToInt(opcode.Data)
		staticVal := d.constantPoolGetter(int(index))
		value := runtimeStackSimulation.Pop().(values.JavaValue)
		cm := staticVal.(*values.JavaClassMember)
		field := values.NewRefMember(runtimeStackSimulation.Pop().(values.JavaValue), cm.Member, cm.JavaType)
		field.MarkOriginalFieldWrite(cm, int(opcode.CurrentOffset))
		if selfOp, ok := d.tryFoldPostIncDec(runtimeStackSimulation, value, field, cm); ok {
			// instance field post-increment/decrement reused as a value (dup_x1 idiom): drop
			// the bare old value and push `field++` / `field--` so the surrounding ternary or
			// expression branch stays side-effect-free and can be structured.
			runtimeStackSimulation.Pop()
			runtimeStackSimulation.Push(selfOp)
			opcode.SelfOpFolded = true
		} else if !(values.IsBooleanStackNarrowing(field.Type(), value) && d.localWebHasNumericConsumer(opcode, value)) {
			statements.NewAssignStatement(field, value, false)
		}
	case OP_SWAP:
		v1 := runtimeStackSimulation.Pop()
		v2 := runtimeStackSimulation.Pop()
		runtimeStackSimulation.Push(v1)
		runtimeStackSimulation.Push(v2)
	case OP_DUP:
		opcode.LocalUpdateDupFolded = false
		// The uninitialized reference in NEW; DUP; invokespecial belongs to
		// one constructor expression. A DUP AFTER that constructor instead
		// shares the initialized object's identity (e.g. (x = new T()).mutate()).
		// Duplicating the NewExpression there would allocate two objects,
		// mutating a fresh copy while x still points to the untouched original.
		top := runtimeStackSimulation.Peek().(values.JavaValue)
		peekVal := UnpackSoltValue(top)
		materialize := true
		if !d.isPendingStackMergeSlot(top) {
			if allocation, ok := peekVal.(*values.NewExpression); ok && !allocation.IsArray() {
				materialize = d.isInitializedAllocationAtDup(allocation, opcode)
			}
		}
		if materialize {
			checkAndConvertRef(top)(1)
		}
		runtimeStackSimulation.Push(runtimeStackSimulation.Peek())
	case OP_DUP_X1:
		checkAndConvertRef(runtimeStackSimulation.Peek().(values.JavaValue))(3)
		v1 := runtimeStackSimulation.Pop()
		v2 := runtimeStackSimulation.Pop()
		runtimeStackSimulation.Push(v1)
		runtimeStackSimulation.Push(v2)
		runtimeStackSimulation.Push(v1)
	case OP_DUP_X2:
		adduser := checkAndConvertRef(runtimeStackSimulation.Peek().(values.JavaValue))
		v1 := runtimeStackSimulation.Pop()
		runtimeStackSimulationPopN := func(n int) []values.JavaValue {
			datas := []values.JavaValue{}
			current := 0
			for {
				if current >= n {
					break
				}
				checkAndConvertRef(runtimeStackSimulation.Peek().(values.JavaValue))
				v := runtimeStackSimulation.Pop()
				current += GetTypeSize(v.(values.JavaValue).Type())
				datas = append(datas, v)
			}
			return datas
		}
		datas := runtimeStackSimulationPopN(2)
		runtimeStackSimulation.Push(v1)
		for i := len(datas) - 1; i >= 0; i-- {
			runtimeStackSimulation.Push(datas[i])
			adduser(1)
		}
		runtimeStackSimulation.Push(v1)
		adduser(1)
	case OP_DUP2:
		opcode.LocalUpdateDupFolded = false
		// dup2 duplicates the top two category-1 slots (or one category-2 value). Each duplicated
		// value must carry its OWN ref-fold callback. The previous code kept a single shared addUser
		// (overwritten to the LAST converted value), so when both pushes reused it, the deeper value's
		// fold rule fired on the shallower value too. For a compound array store on a field array
		// (`this.f[i] op= v`, bytecode getfield;iload;dup2;iaload;...;iastore) that folded the index
		// into the arrayref temp, emitting `int t = i; t[i] = t[i] op v` (an int indexed as an array).
		// Tracking addUser per element keeps each duplicated value's fold rule bound to that value.
		type dup2Item struct {
			val     values.JavaValue
			addUser func(int)
		}
		popItems := func(n int) []dup2Item {
			items := []dup2Item{}
			current := 0
			for current < n {
				au := checkAndConvertRef(runtimeStackSimulation.Peek().(values.JavaValue))
				v := runtimeStackSimulation.Pop()
				current += GetTypeSize(v.(values.JavaValue).Type())
				items = append(items, dup2Item{val: v, addUser: au})
			}
			return items
		}
		pushReverse := func(items []dup2Item) {
			for i := len(items) - 1; i >= 0; i-- {
				runtimeStackSimulation.Push(items[i].val)
				items[i].addUser(1)
			}
		}
		items := popItems(2)
		pushReverse(items)
		pushReverse(items)
	case OP_DUP2_X1:
		type dup2x1Item struct {
			val     values.JavaValue
			addUser func(int)
		}
		popItems := func(n int) []dup2x1Item {
			items := []dup2x1Item{}
			current := 0
			for current < n {
				au := checkAndConvertRef(runtimeStackSimulation.Peek().(values.JavaValue))
				v := runtimeStackSimulation.Pop()
				current += GetTypeSize(v.(values.JavaValue).Type())
				items = append(items, dup2x1Item{val: v, addUser: au})
			}
			return items
		}
		pushReverse := func(items []dup2x1Item) {
			for i := len(items) - 1; i >= 0; i-- {
				runtimeStackSimulation.Push(items[i].val)
				items[i].addUser(1)
			}
		}
		datas := popItems(2)
		v1AddUser := checkAndConvertRef(runtimeStackSimulation.Peek().(values.JavaValue))
		v1 := runtimeStackSimulation.Pop()
		pushReverse(datas)
		runtimeStackSimulation.Push(v1)
		v1AddUser(1)
		pushReverse(datas)
		//checkAndConvertRef(runtimeStackSimulation.Peek().(values.JavaValue))
		//v1 := runtimeStackSimulation.Pop()
		//checkAndConvertRef(runtimeStackSimulation.Peek().(values.JavaValue))
		//v2 := runtimeStackSimulation.Pop()
		//checkAndConvertRef(runtimeStackSimulation.Peek().(values.JavaValue))
		//v3 := runtimeStackSimulation.Pop()
		//runtimeStackSimulation.Push(v2)
		//runtimeStackSimulation.Push(v1)
		//runtimeStackSimulation.Push(v3)
		//runtimeStackSimulation.Push(v2)
		//runtimeStackSimulation.Push(v1)
	case OP_DUP2_X2:
		// Each duplicated value must carry its OWN ref-fold callback. The previous code kept a single
		// shared addUser overwritten by every checkAndConvertRef, so by push time it pointed at the
		// LAST popped operand (the arrayref) instead of the duplicated value. For a consumed long/double
		// array compound assignment (`long r = (a[i] += v)`, bytecode dup2_x2) the duplicated value's
		// two real consumers (lastore + lstore) never registered, so the shared temp folded down to a
		// single use and the consumer re-evaluated the RHS after the store (`(a[i]+v)*k` instead of
		// `r*k`), double-applying the operator (Bug J). Tracking addUser per item keeps each value's
		// fold rule bound to that value, matching the OP_DUP2 fix.
		type dup2x2Item struct {
			val     values.JavaValue
			addUser func(int)
		}
		popItems := func(n int) []dup2x2Item {
			items := []dup2x2Item{}
			current := 0
			for current < n {
				au := checkAndConvertRef(runtimeStackSimulation.Peek().(values.JavaValue))
				v := runtimeStackSimulation.Pop()
				current += GetTypeSize(v.(values.JavaValue).Type())
				items = append(items, dup2x2Item{val: v, addUser: au})
			}
			return items
		}
		pushReverse := func(items []dup2x2Item) {
			for i := len(items) - 1; i >= 0; i-- {
				runtimeStackSimulation.Push(items[i].val)
				items[i].addUser(1)
			}
		}
		datas1 := popItems(2)
		datas2 := popItems(2)
		pushReverse(datas1)
		pushReverse(datas2)
		pushReverse(datas1)
	case OP_LDC:
		v := d.ConstantPoolLiteralGetter(int(opcode.Data[0]))
		if err := d.observeCondyLoad(v); err != nil {
			return err
		}
		if literal, ok := v.(*values.JavaClassValue); ok && literal != nil {
			use := *literal
			use.OriginPC, use.HasOriginPC = int(opcode.CurrentOffset), true
			v = &use
		}
		runtimeStackSimulation.Push(v)
	case OP_LDC_W:
		v := d.ConstantPoolLiteralGetter(int(Convert2bytesToInt(opcode.Data)))
		if err := d.observeCondyLoad(v); err != nil {
			return err
		}
		if literal, ok := v.(*values.JavaClassValue); ok && literal != nil {
			use := *literal
			use.OriginPC, use.HasOriginPC = int(opcode.CurrentOffset), true
			v = &use
		}
		runtimeStackSimulation.Push(v)
	case OP_LDC2_W:
		v := d.ConstantPoolLiteralGetter(int(Convert2bytesToInt(opcode.Data)))
		if err := d.observeCondyLoad(v); err != nil {
			return err
		}
		runtimeStackSimulation.Push(v)
	case OP_MONITORENTER:
		runtimeStackSimulation.Pop()
	case OP_MONITOREXIT:
		runtimeStackSimulation.Pop()
	case OP_NOP:
		return nil
	case OP_POP:
		statements.NewExpressionStatement(runtimeStackSimulation.Pop().(values.JavaValue))
	case OP_POP2:
		val := runtimeStackSimulation.Peek()
		if GetTypeSize(val.Type()) == 1 {
			runtimeStackSimulation.PopN(2)
		} else {
			runtimeStackSimulation.Pop()
		}
	case OP_TABLESWITCH, OP_LOOKUPSWITCH:
		statements.NewMiddleStatement(statements.MiddleSwitch, []any{opcode.SwitchJmpCase1, runtimeStackSimulation.Pop().(values.JavaValue), opcode.SwitchJmpCase, statements.SwitchDefault{Index: opcode.SwitchDefaultIndex, Offset: opcode.SwitchDefaultOffset}})
	case OP_IINC:
		var index int
		var inc int
		if opcode.IsWide {
			index = int(Convert2bytesToInt(opcode.Data))
			inc = int(int16(Convert2bytesToInt(opcode.Data[2:])))
		} else {
			index = int(opcode.Data[0])
			inc = int(int8(opcode.Data[1]))
		}
		ref := runtimeStackSimulation.GetVar(index)
		if bound, _ := d.sourceLocalRef(runtimeStackSimulation, opcode, index, nil, false); bound != nil {
			ref = bound
			runtimeStackSimulation.SetVar(index, ref)
		}
		// IINC performs int arithmetic, including when a previous store inferred a narrower declaration.
		if ref != nil {
			if p, ok := ref.Type().RawType().(*types.JavaPrimer); ok {
				switch p.Name {
				case types.JavaByte, types.JavaShort, types.JavaChar:
					ref.ResetVarType(types.NewJavaPrimer(types.JavaInteger))
				case types.JavaBoolean:
					if !ref.IsParam {
						ref.ResetVarType(types.NewJavaPrimer(types.JavaInteger))
					}
				}
			}
		}
		opcode.Ref = ref
		// iinc is a use AND a definition. A copied local cannot be replaced by its
		// initializer after the update (wide and ordinary forms have identical semantics).
		if ref != nil {
			d.disFoldRef = append(d.disFoldRef, ref)
		}
		// Post-increment / decrement used inside an expression. javac compiles `a[i++] = v`,
		// `int j = i++`, `return i++` as `iload X; iinc X; ...`, so the OLD value of slot X is
		// still live on the operand stack when this iinc runs. Detect that live load (the stack
		// top is a load of the SAME slot) and fold the iinc into an `i++` / `i--` expression that
		// REPLACES the live value, suppressing the standalone statement. Without this the
		// standalone `i++` is emitted BEFORE the consuming statement and the consumer then reads
		// the incremented value (`i++; a[i] = v` instead of `a[i++] = v`), silently changing
		// semantics. A prefix update with no live old value is handled at its
		// private adjacent ILOAD, after that load resolves its original binding.
		if ref != nil && runtimeStackSimulation.Size() > 0 {
			if topRef, ok := UnpackSoltValue(runtimeStackSimulation.Peek()).(*values.JavaRef); ok && topRef.VarUid == ref.VarUid {
				if d.dispatchLocalMove(opcode) || (inc != 1 && inc != -1) {
					// A standalone update takes effect here, while
					// the operand stack still contains the previous integer.
					old := runtimeStackSimulation.Pop().(values.JavaValue)
					saved := runtimeStackSimulation.NewVar(old)
					d.disFoldRef = append(d.disFoldRef, saved)
					if d.evaluationSnapshots == nil {
						d.evaluationSnapshots = map[*OpCode][]EvaluationSnapshot{}
					}
					d.evaluationSnapshots[opcode] = append(d.evaluationSnapshots[opcode], EvaluationSnapshot{Ref: saved, Value: old, OriginPC: int(opcode.CurrentOffset), Operand: true})
					runtimeStackSimulation.Push(saved)
					break
				}
				runtimeStackSimulation.Pop()
				op := INC
				if inc == -1 {
					op = values.DEC
				}
				postOp := values.NewBinaryExpression(ref, values.NewJavaLiteral(1, types.NewJavaPrimer(types.JavaInteger)), op, ref.Type())
				runtimeStackSimulation.Push(postOp)
				opcode.IincFoldedToPostOp = true
			}
		}
	case OP_DNEG, OP_FNEG, OP_LNEG, OP_INEG:
		v := runtimeStackSimulation.Pop().(values.JavaValue)
		// Negation has an ordinary value dependency. An opaque rendering
		// closure hid local uses from renaming and blocked array initializer
		// folding even when the operand was a pure local read.
		// Per JLS 5.6.1 / JVMS 6.5 ineg, integer unary negation always promotes
		// byte/short/char operands to computational int.
		negType := v.Type()
		if opcode.Instr.OpCode == OP_INEG {
			negType = types.NewJavaPrimer(types.JavaInteger)
		}
		runtimeStackSimulation.Push(values.NewUnaryExpression(v, values.SUB, negType))
	case OP_END:
	case OP_START:
	default:
		return fmt.Errorf("not support opcode: %x", opcode.Instr.OpCode)
	}
	return nil
}

// EnableLegacyMergeReconstruction selects the original heuristic if-merge / ternary value
// reconstruction (the dual structural-probe + chain combiner). When false (default), value merges
// whose conditions converge on shared leaf values (short-circuit &&/|| predicates) are rebuilt by a
// principled recursive ternary-tree builder that allows shared leaves, so the operand-stack value
// at the merge is always reconstructed instead of leaking an "empty slot value" placeholder. The
// flag exists so the old path can be restored for A/B comparison if a regression surfaces.
var EnableLegacyMergeReconstruction = false

func (d *Decompiler) CalcOpcodeStackInfo() error {
	// Pre-sized to the opcode count: this map gets one entry per opcode, so sizing it up
	// front avoids the incremental rehash-growth garbage (it was a top per-opcode allocator).
	opcodeToSim := make(map[*OpCode]*StackSimulationImpl, len(d.opCodes))
	//dominatorMap := GenerateDominatorTree(d.RootOpCode)
	//codes := GraphToList(d.RootOpCode)
	//codes = lo.Filter(codes, func(code *OpCode, index int) bool {
	//	switch code.Instr.OpCode {
	//	case OP_IFEQ, OP_IFNE, OP_IFLE, OP_IFLT, OP_IFGT, OP_IFGE, OP_IF_ACMPEQ, OP_IF_ACMPNE, OP_IF_ICMPLT, OP_IF_ICMPGE, OP_IF_ICMPGT, OP_IF_ICMPNE, OP_IF_ICMPEQ, OP_IF_ICMPLE, OP_IFNONNULL, OP_IFNULL:
	//		return true
	//	default:
	//		return false
	//	}
	//})
	mergeToIfNode := map[*OpCode][]*OpCode{}
	//for _, ifNode := range codes {
	//	if len(dominatorMap[ifNode]) == 3 {
	//		mergeNode := funk.Filter(dominatorMap[ifNode], func(code *OpCode) bool {
	//			return code != ifNode.Target[0] && code != ifNode.Target[1]
	//		}).([]*OpCode)[0]
	//		mergeToIfNode[mergeNode] = append(mergeToIfNode[mergeNode], ifNode)
	//	}
	//}
	//
	//isIfMergeNode := func(code *OpCode) bool {
	//	_, ok := mergeToIfNode[code]
	//	return ok
	//}
	//getIfMergeNodeCondition := func(code *OpCode) values.JavaValue {
	//	ifs := mergeToIfNode[code]
	//	if len(ifs) > 0 {
	//		ifNode := ifs[0]
	//		ifs = ifs[1:]
	//		return ifNode.stackConsumed[0]
	//	}
	//	return nil
	//}
	ternaryExpMergeNode := []*OpCode{}
	ternaryExpMergeNodeSlot := map[*OpCode]*values.SlotValue{}
	acyclicStackMergeSlot := map[*OpCode]*values.SlotValue{}
	d.pendingStackMergeSlots = map[*values.SlotValue]bool{}
	defer func() { d.pendingStackMergeSlots = nil }()
	retainedReferenceJoins := map[*OpCode]*OpCode{}
	carriedPrimitiveJoins := map[*OpCode]*OpCode{}
	if !d.FunctionContext.IsStatic && d.FunctionType != nil {
		if d.originalFunctionType == nil {
			d.originalFunctionType = d.FunctionType
		}
		ftCopy := *d.originalFunctionType
		ftCopy.ParamTypes = append([]types.JavaType{types.NewJavaClass(d.FunctionContext.ClassName)}, d.originalFunctionType.ParamTypes...)
		d.FunctionType = &ftCopy
	}

	initMethodVar := func(runtimeSim StackSimulation) {
		params := []values.JavaValue{}
		slotIndex := 0
		for _, paramType := range d.FunctionType.ParamTypes {
			//assignStackVar(values.NewJavaRef(stackVarIndex, paramType))
			var isDouble bool
			if v, ok := paramType.RawType().(*types.JavaPrimer); ok {
				isDouble = v.Name == types.JavaDouble || v.Name == types.JavaLong
			}
			paramPlaceholder := values.NewCustomValue(func(funcCtx *class_context.ClassContext) string {
				return ""
			}, func() types.JavaType {
				return paramType
			})
			// Tag the seed value so GetRealValue stops at the parameter ref (rendered by name)
			// instead of unwrapping into this empty placeholder. Without the tag, folding a temp
			// that copies a parameter (`var2 = param; this.f = var2;`) inlined the empty string
			// and produced `this.f = ;` (invalid Java -> stub).
			paramPlaceholder.Flag = "param_placeholder"
			runtimeSim.AssignVar(slotIndex, paramPlaceholder)
			val := runtimeSim.GetVar(slotIndex)
			val.IsParam = true
			val.MarkOriginalParameter(slotIndex)
			params = append(params, val)
			if isDouble {
				slotIndex += 2
			} else {
				slotIndex += 1
			}
		}
		d.Params = params
		if !d.FunctionContext.IsStatic {
			runtimeSim.GetVar(0).IsThis = true
			runtimeSim.GetVar(0).MarkOriginalReceiver()
			if p := d.ActiveSSA; p != nil && p.NeedsReceiverLocal {
				ref := runtimeSim.NewVar(params[0])
				ref.SolvedWebIdentity = p.Webs[p.MutableThisWeb].VariableID
				if ref.SolvedWebIdentity == nil {
					ref.SolvedWebIdentity = utils2.NewRootVariableId()
				}
				ref.WebDeclType = ref.Type()
				ref.Id.SetName("var0")
				d.mutableReceiver = ref
				d.disFoldRef = append(d.disFoldRef, ref)
			}
		}
		d.BodyStartId = len(params)
	}
	isIfNode := func(code *OpCode) bool {
		switch code.Instr.OpCode {
		case OP_IFEQ, OP_IFNE, OP_IFLE, OP_IFLT, OP_IFGT, OP_IFGE, OP_IF_ACMPEQ, OP_IF_ACMPNE, OP_IF_ICMPLT, OP_IF_ICMPGE, OP_IF_ICMPGT, OP_IF_ICMPNE, OP_IF_ICMPEQ, OP_IF_ICMPLE, OP_IFNONNULL, OP_IFNULL:
			return true
		default:
			return false
		}
	}
	conditionSlotForIfNode := func(ifNode *OpCode) values.JavaValue {
		var condition values.JavaValue
		if ifNode != nil {
			switch ifNode.Instr.OpCode {
			case OP_IF_ACMPEQ, OP_IF_ACMPNE, OP_IF_ICMPLT, OP_IF_ICMPGE, OP_IF_ICMPGT, OP_IF_ICMPNE, OP_IF_ICMPEQ, OP_IF_ICMPLE:
				if len(ifNode.stackConsumed) == 2 {
					rv := ifNode.stackConsumed[0]
					lv := ifNode.stackConsumed[1]
					condition = statements.NewConditionStatement(values.NewJavaCompare(lv, rv), GetNotOp(ifNode)).Condition
				}
			case OP_IFNONNULL:
				if len(ifNode.stackConsumed) == 1 {
					condition = statements.NewConditionStatement(values.NewJavaCompare(ifNode.stackConsumed[0], values.JavaNull), EQ).Condition
				}
			case OP_IFNULL:
				if len(ifNode.stackConsumed) == 1 {
					condition = statements.NewConditionStatement(values.NewJavaCompare(ifNode.stackConsumed[0], values.JavaNull), NEQ).Condition
				}
			case OP_IFEQ, OP_IFNE, OP_IFLE, OP_IFLT, OP_IFGT, OP_IFGE:
				if len(ifNode.stackConsumed) == 1 {
					op := GetReverseOp(GetOp(ifNode))
					v := ifNode.stackConsumed[0]
					if cmp, ok := v.(*values.JavaCompare); ok {
						condition = statements.NewConditionStatement(cmp, op).Condition
					} else {
						condition = statements.NewConditionStatement(values.NewJavaCompare(v, values.NewJavaLiteral(0, types.NewJavaPrimer(types.JavaInteger))), op).Condition
					}
				}
			}
		}
		return values.NewSlotValue(condition, types.NewJavaPrimer(types.JavaBoolean))
	}
	opcodes := d.graphToList(d.RootOpCode)
	var ifOpcodes []*OpCode
	for _, code := range opcodes {
		if isIfNode(code) {
			ifOpcodes = append(ifOpcodes, code)
		}
	}

	var ifNodeToMergeNode map[*OpCode]*OpCode
	mergeNodeToIfNode := map[*OpCode][]*OpCode{}
	if len(ifOpcodes) > 0 {
		ifNodeToMergeNode = OpcodeMergePoints(opcodes, d.RootOpCode)
		//DumpOpcodesToDotExp(d.RootOpCode)
		for _, opcode := range ifOpcodes {
			mergeNode := ifNodeToMergeNode[opcode]
			if mergeNode != nil {
				ifNodeToMergeNode[opcode] = mergeNode
				mergeNodeToIfNode[mergeNode] = append(mergeNodeToIfNode[mergeNode], opcode)
			}
		}
	}
	// One scope entry per opcode; pre-size to avoid rehash-growth garbage (see opcodeToSim).
	nodeToVarScope := make(map[*OpCode]*Scope, len(d.opCodes))
	scopeSlab := make([]Scope, len(d.opCodes))
	scopeSlabIdx := 0
	allocScope := func(varId *utils2.VariableId, vt map[int]*values.JavaRef) *Scope {
		var s *Scope
		if scopeSlabIdx < len(scopeSlab) {
			s = &scopeSlab[scopeSlabIdx]
			scopeSlabIdx++
		} else {
			s = &Scope{}
		}
		s.VarId = varId
		s.VarTable = vt
		return s
	}
	getVarScope := func(code *OpCode) *Scope {
		if vt, ok := nodeToVarScope[code]; ok {
			return vt
		}
		// Fallback: create a new scope with an empty var table and root var id.
		// This avoids panicking on complex CFG paths where the scope wasn't set.
		vt := &Scope{VarTable: map[int]*values.JavaRef{}, VarId: utils2.NewRootVariableId()}
		nodeToVarScope[code] = vt
		return vt
	}
	setVarScope := func(code *OpCode, scope *Scope) {
		nodeToVarScope[code] = scope
	}
	preferConcreteMergeVars := func(base map[int]*values.JavaRef, sources []*OpCode) map[int]*values.JavaRef {
		merged := make(map[int]*values.JavaRef, len(base))
		for slot, ref := range base {
			merged[slot] = ref
		}
		for slot, ref := range merged {
			if ref == nil || !ref.IsNullInitialized() {
				continue
			}
			for _, source := range sources {
				candidate := getVarScope(source).VarTable[slot]
				if candidate == nil || candidate.IsNullInitialized() {
					continue
				}
				if _, isPrim := candidate.Type().RawType().(*types.JavaPrimer); isPrim {
					continue
				}
				merged[slot] = candidate
				break
			}
		}
		return merged
	}
	conditionUses := map[*OpCode]*values.TernaryExpression{}
	projection := d.StructuringInput()
	mergeConditions := newMergeConditionIndex()
	varTable := map[int]*values.JavaRef{}
	err := d.walkOpCodes(d.RootOpCode, func(code *OpCode) ([]*OpCode, error) {
		dispatchCatch := projection != nil && projection.PerSite && projection.reachable[code] && projection.catchTypes[code.CurrentOffset] != nil
		// NOTE: do not sort code.Target for switch opcodes. The previous sort.Slice used an
		// invalid comparator (always returning true), which scrambled the case successor order
		// (which must stay aligned with SwitchJmpCase1's case-value -> index mapping). That made
		// every case map to the wrong body. Target is already in the correct case-index order.
		var runtimeStackSimulation *StackSimulationImpl
		if code.Instr.OpCode == OP_START {
			// OP_START is the synthetic method entry and must seed the local-variable table from
			// the descriptor. Some irreducible/loop CFGs can leave a backlink to the synthetic
			// entry; inheriting stack state from that source drops method parameters and creates
			// nil-id locals.
			emptySim := NewEmptyStackEntry()
			varId := d.BaseVarId
			if varId == nil {
				varId = utils2.NewRootVariableId()
			}
			runtimeStackSimulation = NewStackSimulation(emptySim, varTable, varId)
			initMethodVar(runtimeStackSimulation)
		} else if len(code.Source) == 0 {
			return nil, fmt.Errorf("opcode %d has no source", code.Id)
		} else if len(code.Source) == 1 {
			if IsSwitchOpcode(code.Source[0].Instr.OpCode) {
				// Every switch successor inherits the stack after the selector has been consumed.
				entry := code.Source[0].StackEntry
				if entry == nil {
					entry = NewEmptyStackEntry()
				}
				scope := getVarScope(code.Source[0])
				runtimeStackSimulation = NewStackSimulation(entry, scope.VarTable, scope.VarId)
			} else {
				entry := code.Source[0].StackEntry
				if entry == nil {
					// The source opcode's stack entry is nil (e.g. from an unvisited
					// predecessor in a complex CFG). Use an empty stack to continue
					// rather than failing the entire method.
					entry = NewEmptyStackEntry()
				}
				scope := getVarScope(code.Source[0])
				runtimeStackSimulation = NewStackSimulation(entry, scope.VarTable, scope.VarId)
			}
		} else if len(code.Source) > 0 {
			//ifNodes := mergeNodeToIfNode[code]
			//for _, opCode := range code.Source {
			//	WalkGraph[*OpCode](opCode, func(code *OpCode) ([]*OpCode, error) {
			//		switch code.Instr.OpCode {
			//		case OP_IFEQ, OP_IFNE, OP_IFLE, OP_IFLT, OP_IFGT, OP_IFGE, OP_IF_ACMPEQ, OP_IF_ACMPNE, OP_IF_ICMPLT, OP_IF_ICMPGE, OP_IF_ICMPGT, OP_IF_ICMPNE, OP_IF_ICMPEQ, OP_IF_ICMPLE, OP_IFNONNULL, OP_IFNULL:
			//			if !slices.Contains(ifNodes, code) {
			//				ifNodes = append(ifNodes, code)
			//			}
			//			return nil, nil
			//		default:
			//		}
			//		return code.Source, nil
			//	})
			//}
			//ifNodes = lo.Filter(ifNodes, func(item *OpCode, index int) bool {
			//	return item.StackEntry != nil
			//})
			sources := lo.Filter(code.Source, func(item *OpCode, index int) bool {
				return item.StackEntry != nil
			})
			validSources := []*OpCode{}
			for _, source := range sources {
				entry := source.StackEntry
				if entry == nil {
					entry = NewEmptyStackEntry()
				}
				validSources = append(validSources, source)
			}
			//sourceIfCodes := []*OpCode{}
			//for _, opCode := range code.Source {
			//	WalkGraph[*OpCode](opCode, func(code *OpCode) ([]*OpCode, error) {
			//		switch code.Instr.OpCode {
			//		case OP_IFEQ, OP_IFNE, OP_IFLE, OP_IFLT, OP_IFGT, OP_IFGE, OP_IF_ACMPEQ, OP_IF_ACMPNE, OP_IF_ICMPLT, OP_IF_ICMPGE, OP_IF_ICMPGT, OP_IF_ICMPNE, OP_IF_ICMPEQ, OP_IF_ICMPLE, OP_IFNONNULL, OP_IFNULL:
			//			if !slices.Contains(sourceIfCodes, code) {
			//				sourceIfCodes = append(sourceIfCodes, code)
			//			}
			//			return nil, nil
			//		default:
			//		}
			//		return code.Source, nil
			//	})
			//}
			//sourceIfCodes = lo.Filter(sourceIfCodes, func(item *OpCode, index int) bool {
			//	return slices.Contains(ifNodes, item)
			//})
			//ifStackEntries := []*StackItem{}
			//for _, ifNode := range sourceIfCodes {
			//	entry := ifNode.StackEntry
			//	if entry == nil {
			//		return nil, fmt.Errorf("not found simuation stack for opcode %d", ifNode.Id)
			//	}
			//	ifStackEntries = append(stackEntries, entry)
			//}

			size := -1
			sourceSizeMismatch := false
			for _, vs := range validSources {
				vsScope := getVarScope(vs)
				vsSize := NewStackSimulation(vs.StackEntry, vsScope.VarTable, vsScope.VarId).Size()
				if size == -1 {
					size = vsSize
				} else if size != vsSize {
					sourceSizeMismatch = true
				}
			}
			if len(validSources) == 0 {
				runtimeStackSimulation = NewStackSimulation(NewEmptyStackEntry(), varTable, utils2.NewRootVariableId())
			} else {
				validSource := validSources[0]
				vscope := getVarScope(validSource)
				runtimeStackSimulation = NewStackSimulation(validSource.StackEntry, preferConcreteMergeVars(vscope.VarTable, validSources), vscope.VarId)
			}
			ifNodes := mergeConditions.collect(code.Source)
			ifNodes = lo.Filter(ifNodes, func(item *OpCode, index int) bool {
				return slices.Contains(mergeNodeToIfNode[code], item)
			})
			var isIfMergeNode bool
			if len(ifNodes) > 0 && code.Instr.OpCode != OP_END && !sourceSizeMismatch {
				ifSize := -1
				ifSizeMismatch := false
				for _, ifNode := range ifNodes {
					if ifNode.StackEntry == nil {
						continue
					}
					scope := getVarScope(ifNode)
					stackSize := NewStackSimulation(ifNode.StackEntry, scope.VarTable, scope.VarId).Size()
					if ifSize == -1 {
						ifSize = stackSize
					} else {
						if ifSize != stackSize {
							// Paths with different stack heights cannot form a value ternary.
							ifSizeMismatch = true
							break
						}
					}
				}
				if ifSize != -1 && !ifSizeMismatch {
					isIfMergeNode = ifSize < size
					if ifSize == 1 && size == 1 {
						if root := d.carriedPrimitiveRoutingRoot(code, ifNodes); root != nil {
							isIfMergeNode = true
							carriedPrimitiveJoins[code] = root
						}
						if root := d.retainedReferenceRoutingRoot(code, ifNodes); root != nil {
							isIfMergeNode = true
							retainedReferenceJoins[code] = root
						}
					}
					if !isIfMergeNode && ifSize == size && size >= 1 && d.isPureBypassValueTernaryRoot(code, ifNodes) {
						isIfMergeNode = true
					}
					// A value merge whose producers are independent case arms
					// (for example each arm of a switch expression ends in its
					// own ternary) has if predecessors but no single closed
					// condition tree. Treating it as a ternary loses every arm
					// except the one the combiner happens to pick. Multi-source
					// joins require the closed-tree certificate; otherwise the
					// acyclic stack-phi lowering below owns the join.
					if isIfMergeNode && len(code.Source) > 2 && (d.FunctionContext == nil || d.FunctionContext.FunctionName != "<init>") &&
						d.closedNestedValueRoot(code, ifNodes) == nil && !ifNodesFormSingleDecisionTree(ifNodes, code) {
						isIfMergeNode = false
						delete(carriedPrimitiveJoins, code)
						delete(retainedReferenceJoins, code)
					}
				}
			}
			if len(validSources) == 0 || dispatchCatch {
				// Keep the initial simulation. Handler ingress supplies its own
				// stack word, independently of the visited predecessors.
			} else if in := d.StructuringInput(); in != nil && in.PerSite && !code.IsCatch && size > 0 && (isIfMergeNode || size == 1 && d.ActiveSSA.StackPhiByPC[code.CurrentOffset].Kind != StackPhiUnknown) {
				// In a dispatcher the selected edge, including a short-circuit
				// bypass, owns the incoming stack value. Reconstructing a ternary
				// here would evaluate a predicate again in a later state.
				top := runtimeStackSimulation.Peek()
				ref := runtimeStackSimulation.NewVar(top)
				ref.Val = nil
				if phi := d.ActiveSSA.StackPhiByPC[code.CurrentOffset]; size == 1 && phi.Kind == StackPhiReference && phi.Class != "" {
					if strings.HasPrefix(phi.Class, "[") {
						if typ, err := types.ParseDescriptor(strings.ReplaceAll(phi.Class, ".", "/")); err == nil {
							ref.ResetVarType(typ)
						}
					} else {
						ref.ResetVarType(types.NewJavaClass(phi.Class))
					}
				}
				ref.MarkStackMergePhi()
				in.stackInputs[code.CurrentOffset] = ref
				runtimeStackSimulation.ReplaceTop(ref)
				d.disFoldRef = append(d.disFoldRef, ref)
			} else if isIfMergeNode && !d.isProtectedStackStore(code) {
				validSource := validSources[0]
				scope := getVarScope(validSource)
				preSim := NewStackSimulation(validSource.StackEntry, scope.VarTable, scope.VarId)
				preSim.Pop()
				if d.FunctionContext != nil && d.FunctionContext.RetainUnprovedSource && len(validSources) == len(code.Source) && len(validSources) >= 2 {
					preSim.stackEntry = d.canonicalizeSpilledStackPrefix(code, validSources, preSim.stackEntry)
				}
				runtimeStackSimulation = NewStackSimulation(preSim.stackEntry, preferConcreteMergeVars(scope.VarTable, validSources), scope.VarId)
				// Seed the merge slot with a concrete arm value as a conservative fallback. The
				// ternary reconstruction below will replace it when it can prove the full value tree;
				// if reconstruction declines, this avoids leaking the internal empty-slot marker into
				// terminal consumers such as ireturn.
				slotVal := values.NewSlotValue(validSource.StackEntry.value, validSource.StackEntry.value.Type())
				runtimeStackSimulation.Push(slotVal)
				ternaryExpMergeNodeSlot[code] = slotVal
				d.pendingStackMergeSlots[slotVal] = true
				ternaryExpMergeNode = append(ternaryExpMergeNode, code)
				mergeToIfNode[code] = append(mergeToIfNode[code], ifNodes...)
			} else {
				validSource := validSources[0]
				scope := getVarScope(validSource)
				runtimeStackSimulation = NewStackSimulation(validSource.StackEntry, preferConcreteMergeVars(scope.VarTable, validSources), scope.VarId)
				if len(validSources) >= 1 && len(code.Source) >= 2 && size > 0 {
					if slotVal := d.prepareAcyclicStackMergeSlot(code, validSources, runtimeStackSimulation); slotVal != nil {
						runtimeStackSimulation.ReplaceTop(slotVal)
						acyclicStackMergeSlot[code] = slotVal
						d.pendingStackMergeSlots[slotVal] = true
					}
				}
			}
		} else {
			for _, opCode := range code.Source {
				if opCode.StackEntry != nil {
					scope := getVarScope(opCode)
					runtimeStackSimulation = NewStackSimulation(opCode.StackEntry, scope.VarTable, scope.VarId)
					break
				}
			}
		}
		opcodeToSim[code] = runtimeStackSimulation

		var lifetimeUseErr error
		sim := NewStackSimulationProxy(runtimeStackSimulation, func(value values.JavaValue) {
			runtimeStackSimulation.Push(value)
			code.stackProduced = append(code.stackProduced, value)
			if d.stackValueProducers == nil {
				d.stackValueProducers = make(map[values.JavaValue]*OpCode, len(d.opCodes))
			}
			if value != nil && d.stackValueProducers[value] == nil {
				d.stackValueProducers[value] = code
			}
		}, func() values.JavaValue {
			val := runtimeStackSimulation.Pop()
			// A consumer owns a source view of an already evaluated stack word.
			// Later DFS arms can require a copy even after this consumer was
			// visited. Keep the immutable predecessor evidence separate from
			// that view; stack permutations still move the original word.
			if !isDupFamily(code.Instr.OpCode) && code.Instr.OpCode != OP_SWAP {
				var err error
				val, err = d.stackLifetimeUseView(val)
				if err != nil {
					lifetimeUseErr = err
				}
			}
			code.stackConsumed = append(code.stackConsumed, val)
			return val
		})
		if dispatchCatch {
			d.pushDispatchCatch(projection, code, runtimeStackSimulation)
		} else if code.IsCatch && (projection == nil || !projection.PerSite || !projection.reachable[code]) {
			var typ types.JavaType
			// Reconstruct a multi-catch clause when several catch types share this handler.
			multiTypes := make([]types.JavaType, 0, len(code.ExceptionTypeIndexes))
			for _, idx := range code.ExceptionTypeIndexes {
				if idx != 0 {
					multiTypes = append(multiTypes, d.GetValueFromPool(int(idx)).Type())
				}
			}
			switch {
			case slices.Contains(code.ExceptionTypeIndexes, uint16(0)):
				typ = types.NewJavaClass("java.lang.Throwable")
			case len(multiTypes) > 1:
				typ = types.NewMultiCatchType(multiTypes)
			case len(multiTypes) == 1:
				typ = multiTypes[0]
			case code.ExceptionTypeIndex != 0:
				typ = d.GetValueFromPool(int(code.ExceptionTypeIndex)).Type()
			default:
				typ = types.NewJavaClass("java.lang.Throwable")
			}
			handlerPC := int(code.CurrentOffset)
			runtimeStackSimulation.Push(values.NewCaughtExceptionValue(handlerPC, typ))
		}
		if d.traceEnabled("var-table") {
			d.tracef("var-table", "before offset=%d opcode=%s sources=%d targets=%d stackSize=%d vars=%s",
				code.CurrentOffset, code.Instr.Name, len(code.Source), len(code.Target), runtimeStackSimulation.Size(),
				traceVarTable(runtimeStackSimulation.varTable, d.FunctionContext))
		}
		runtimeStackSimulation.varTable = varTable
		err := d.calcOpcodeStackInfo(sim, code)
		if err != nil {
			return nil, err
		}
		if input := d.StructuringInput(); input != nil && input.PerSite {
			if err := d.materializeDispatchResult(code, runtimeStackSimulation); err != nil {
				return nil, err
			}
		}
		if lifetimeUseErr != nil {
			return nil, lifetimeUseErr
		}
		if err := d.preserveStackAcrossWrite(runtimeStackSimulation, code); err != nil {
			return nil, err
		}
		if d.traceEnabled("var-table") {
			produced := make([]string, 0, len(code.stackProduced))
			for _, v := range code.stackProduced {
				produced = append(produced, traceValue(v, d.FunctionContext))
			}
			consumed := make([]string, 0, len(code.stackConsumed))
			for _, v := range code.stackConsumed {
				consumed = append(consumed, traceValue(v, d.FunctionContext))
			}
			d.tracef("var-table", "after offset=%d opcode=%s stackSize=%d produced=[%s] consumed=[%s] vars=%s",
				code.CurrentOffset, code.Instr.Name, runtimeStackSimulation.Size(), strings.Join(produced, ";"),
				strings.Join(consumed, ";"), traceVarTable(runtimeStackSimulation.varTable, d.FunctionContext))
		}
		code.StackEntry = runtimeStackSimulation.stackEntry
		setVarScope(code, allocScope(runtimeStackSimulation.currentVarId, varTable))
		return code.Target, nil
	})
	if err != nil {
		return err
	}
	d.opCodes = d.graphToList(d.RootOpCode)
	d.opcodeToSimulateStack = opcodeToSim
	d.opcodeByOffset = nil
	d.ambiguousOffsets = nil
	d.opcodeOffsetsSealed = true
	d.lowerAcyclicStackMerges(acyclicStackMergeSlot)
	ternaryExpMergeNode = utils.NewSet(ternaryExpMergeNode).List()
	sort.Slice(ternaryExpMergeNode, func(i, j int) bool {
		return ternaryExpMergeNode[i].Id > ternaryExpMergeNode[j].Id
	})
	d.conditionUses = conditionUses
	// isTernaryArmStore reports whether an opcode writes a local/field/array element. A store on an
	// arm path means the "merge" is statement dispatch (e.g. a lexer assigning a token in each branch
	// then converging), not a value ternary, so the principled builder declines it.
	isTernaryArmStore := func(op int) bool {
		switch op {
		case OP_ISTORE, OP_ASTORE, OP_LSTORE, OP_DSTORE, OP_FSTORE,
			OP_ISTORE_0, OP_ASTORE_0, OP_LSTORE_0, OP_DSTORE_0, OP_FSTORE_0,
			OP_ISTORE_1, OP_ASTORE_1, OP_LSTORE_1, OP_DSTORE_1, OP_FSTORE_1,
			OP_ISTORE_2, OP_ASTORE_2, OP_LSTORE_2, OP_DSTORE_2, OP_FSTORE_2,
			OP_ISTORE_3, OP_ASTORE_3, OP_LSTORE_3, OP_DSTORE_3, OP_FSTORE_3,
			OP_IINC, OP_PUTFIELD, OP_PUTSTATIC,
			OP_AASTORE, OP_IASTORE, OP_BASTORE, OP_CASTORE, OP_FASTORE, OP_LASTORE, OP_DASTORE, OP_SASTORE:
			return true
		default:
			return false
		}
	}
	// isInlineArrayInitStore reports whether cur is the javac inline array-literal idiom's element
	// store (`anewarray; dup; idx; val; Xastore`, repeated per element) building a FRESH array that is
	// consumed inline as an expression operand (the canonical varargs-call argument). Unlike a store
	// into an escaping local/field array, this store is part of materializing a single VALUE (the new
	// array), not statement dispatch, so the ternary arm walk must step over it instead of declining.
	// Without this, a short-circuit operand whose value is a varargs/array-building call forces the
	// shared-leaf builder to bail, dropping into the fallback combiner and mis-wiring the leading
	// condition.
	isInlineArrayInitStore := d.isInlineArrayInitStore

	// A value-merge leaf may be the temporary created for OP_CHECKCAST. Keeping that
	// ref in the ternary can strand its definition inside one branch; RewriteVar then
	// hoists an uninitialized declaration and the merged expression reads null or an
	// undeclared temp. Inline only a non-parameter CastExpression temp with exactly
	// one registered use and a proven load/cast or call/cast suffix that stays
	// on its original arm. Adopt the producer too: CHECKCAST can throw even
	// when its operand is pure. Other effectful cast motion across a merge can
	// alter generic typing, exception flow, or definite assignment even when one
	// bytecode arm appears to feed the merge.
	dupSharedRefs := map[string]bool{}
	for op, infos := range d.opcodeIdToRef {
		if op == nil || op.Instr == nil {
			continue
		}
		switch op.Instr.OpCode {
		case OP_DUP, OP_DUP_X1, OP_DUP_X2, OP_DUP2, OP_DUP2_X1, OP_DUP2_X2:
			for _, info := range infos {
				if ref, ok := info[0].(*values.JavaRef); ok && ref != nil {
					dupSharedRefs[ref.VarUid] = true
				}
			}
		}
	}
	inlineSingleUseMergeLeaf := func(value values.JavaValue, entry, leaf, merge, selection *OpCode, adopted map[*OpCode]*values.JavaRef) values.JavaValue {
		if planned, casts := d.branchNestedCastExpression(value, entry, leaf, merge, func(ref *values.JavaRef) bool {
			if ref == nil || ref.IsThis || ref.IsParam || ref.Id == nil || ref.Val == nil || dupSharedRefs[ref.VarUid] || len(d.varUserMap.GetMust(ref)) != 1 {
				return false
			}
			for _, protected := range d.disFoldRef {
				if protected != nil && protected.VarUid == ref.VarUid {
					return false
				}
			}
			return true
		}); len(casts) > 0 {
			for check, ref := range casts {
				adopted[check] = ref
			}
			return planned
		}
		ref, ok := UnpackSoltValue(value).(*values.JavaRef)
		if !ok || ref == nil || ref.IsThis || ref.IsParam || ref.Id == nil || ref.Val == nil || dupSharedRefs[ref.VarUid] {
			return value
		}
		if len(d.varUserMap.GetMust(ref)) != 1 {
			return value
		}
		for _, protected := range d.disFoldRef {
			if protected != nil && protected.VarUid == ref.VarUid {
				return value
			}
		}
		resolved := UnpackSoltValue(ref.Val)
		cast, isCast := resolved.(*values.CastExpression)
		if !isCast {
			return value
		}
		var check *OpCode
		if values.IsPure(cast.Value) {
			check = d.branchPureCastLeaf(ref, cast, entry, leaf, merge)
			// Resolving a pure operand does not by itself authorize removing
			// its CHECKCAST statement. Keep the original producer when it is
			// outside this arm (or has a more complex prefix), so its original
			// evaluation and local definitions remain available. The branch
			// proof only controls adoption of that producer into the ternary.
			if check == nil {
				if cast.OriginPC >= int(entry.CurrentOffset) && cast.OriginPC < int(merge.CurrentOffset) {
					return value
				}
				return resolved
			}
		} else {
			check = d.branchCallCastLeaf(ref, cast, entry, leaf, merge)
			if check == nil {
				check = d.branchExpressionCastLeaf(ref, cast, entry, leaf, merge, selection)
			}
		}
		if check == nil {
			return value
		}
		adopted[check] = ref
		return resolved
	}
	// buildSharedLeafTernary rebuilds the value left on the operand stack at mergeNode as a nested
	// ternary tree. It is the principled replacement for the legacy chain combiner on short-circuit
	// shapes: each conditional arm is walked straight-line; an if-node whose BOTH branches converge on
	// mergeNode becomes a nested ternary condition (discovered dynamically, so chains the bottom-up
	// merge detection under-reports are still picked up), and a node flowing into mergeNode is a leaf
	// whose produced stack value is the arm value. Unlike the legacy structural probe it ALLOWS shared
	// leaves (the canonical short-circuit shape where many conditions converge on the same iconst_0 /
	// iconst_1) - a ternary only evaluates its chosen arm, so textually reusing the shared leaf object
	// is semantically exact.
	//
	// detectedIfNodes seeds the root search. Returns (root, builtConditions, sharedLeaf, ok). ok=false
	// means the shape is irreducible (a store on an arm, a non-conditional fork, a cycle, or an
	// unresolved leaf) and the caller falls back to the legacy path unchanged. sharedLeaf=false means
	// it is a plain tree the legacy probe already handles, so the caller also defers to avoid churn.
	unadoptedBranchCast := false
	var unadoptedCastRoot *OpCode
	nestedValueRoots := map[*OpCode]*OpCode{}
	nestedValueRootsResolved := map[*OpCode]bool{}
	buildSharedLeafTernary := func(mergeNode *OpCode, detectedIfNodes []*OpCode) (root *values.TernaryExpression, built map[*OpCode]*values.TernaryExpression, sharedLeaf bool, hasMiddleCond bool, ok bool) {
		adoptedCasts := map[*OpCode]*values.JavaRef{}
		adoptedFieldStores := map[*OpCode]bool{}
		var arrayLeaves []branchArrayLeaf
		// valueMergeSet is every node the merge detection registered as carrying a value across control
		// flow (a ternary / short-circuit result on the operand stack). It is the principled signal for
		// an INNER value computation: if two branches of a condition reconverge on such a node (other
		// than our own mergeNode), that condition produces a sub-value consumed downstream and is opaque
		// to this merge. A plain control reconvergence (e.g. the next range check in an ||-chain) is NOT
		// in this set, so the condition is correctly recognised as a real arm of this ternary.
		valueMergeSet := map[*OpCode]bool{}
		for _, m := range ternaryExpMergeNode {
			valueMergeSet[m] = true
		}
		// canReachMerge reports whether EVERY forward path from node (under the straight-line / nested-
		// condition discipline, no stores) reaches mergeNode. It identifies value-ternary conditions:
		// a fork qualifies only if both its arms post-converge on mergeNode. Memoized; a node currently
		// on the DFS stack (a cycle / loop back-edge) is treated as not-reaching, so loops are declined.
		const (
			reachUnknown = iota
			reachTrue
			reachFalse
			reachVisiting
		)
		var innerValueMerge func(*OpCode) *OpCode
		reachMemo := map[*OpCode]int{}
		var canReachMerge func(n *OpCode) bool
		canReachMerge = func(n *OpCode) bool {
			cur := n
			for step := 0; cur != nil && step < (1<<16); step++ {
				if cur == mergeNode || (len(cur.Target) == 1 && cur.Target[0] == mergeNode) ||
					(cur.Instr.OpCode == OP_PUTFIELD && len(cur.Target) == 1 &&
						cur.Target[0].Instr.OpCode == OP_GOTO && slices.Contains(cur.Target[0].Target, mergeNode)) {
					return true
				}
				switch reachMemo[cur] {
				case reachTrue:
					return true
				case reachFalse, reachVisiting:
					return false
				}
				// An inner value diamond owns its stores and stack result. Its
				// postdominator is an opaque operand boundary for this routing
				// tree, just as in arm() below. Inspecting inside it here while
				// skipping it there incorrectly rejects the outer short circuit.
				if inner := innerValueMerge(cur); inner != nil {
					cur = inner
					continue
				}
				if isTernaryArmStore(cur.Instr.OpCode) && !isInlineArrayInitStore(cur) {
					reachMemo[cur] = reachFalse
					return false
				}
				if isIfNode(cur) && len(cur.Target) >= 2 {
					reachMemo[cur] = reachVisiting
					res := canReachMerge(cur.Target[0]) && canReachMerge(cur.Target[1])
					if res {
						reachMemo[cur] = reachTrue
					} else {
						reachMemo[cur] = reachFalse
					}
					return res
				}
				if len(cur.Target) != 1 {
					reachMemo[cur] = reachFalse
					return false
				}
				cur = cur.Target[0]
			}
			return false
		}
		// A common reachable node may be bypassed on another arm. Use the
		// immediate postdominator already proved on the original opcode CFG
		// to delimit a nested value computation, preserving its stack slot.
		innerValueMerge = func(n *OpCode) *OpCode {
			if !isIfNode(n) || len(n.Target) != 2 {
				return nil
			}
			m := ifNodeToMergeNode[n]
			if m != nil && m != mergeNode && valueMergeSet[m] {
				return m
			}
			return nil
		}
		isInnerValueTernary := func(n *OpCode) bool { return innerValueMerge(n) != nil }
		isTernaryCondition := func(n *OpCode) bool {
			return isIfNode(n) && len(n.Target) >= 2 && !isInnerValueTernary(n) &&
				canReachMerge(n.Target[0]) && canReachMerge(n.Target[1])
		}

		built = map[*OpCode]*values.TernaryExpression{}
		usedLeaf := map[*OpCode]bool{}
		leafValues := map[*OpCode]values.JavaValue{}
		nonLiteralShared := false
		failed := false
		putFieldLeafValue := func(cur *OpCode) values.JavaValue {
			if cur == nil || cur.Instr.OpCode != OP_PUTFIELD || len(cur.stackConsumed) < 2 || cur.StackEntry == nil {
				return nil
			}
			stackValue := cur.stackConsumed[0]
			if UnpackSoltValue(cur.StackEntry.value) != UnpackSoltValue(stackValue) {
				return nil
			}
			storedValue := GetRealValue(stackValue)
			index := Convert2bytesToInt(cur.Data)
			staticVal, ok := d.constantPoolGetter(int(index)).(*values.JavaClassMember)
			if !ok {
				return nil
			}
			field := values.NewRefMember(cur.stackConsumed[1], staticVal.Member, staticVal.JavaType)
			field.MarkOriginalFieldWrite(staticVal, int(cur.CurrentOffset))
			adoptedFieldStores[cur] = true
			// Keep the field store enumerable and use the same assignment
			// lowering as a standalone putfield. A CustomValue string hid its
			// target Signature and bypassed invariant-generic store repair.
			return values.NewOriginalFieldAssignmentExpression(field, storedValue, staticVal, int(cur.CurrentOffset), func(ctx *class_context.ClassContext) string {
				return "(" + statements.NewAssignStatement(field, storedValue, false).String(ctx) + ")"
			})
		}
		var arm func(entry *OpCode) values.JavaValue
		var probe func(ifNode *OpCode) *values.TernaryExpression
		var rootNode *OpCode
		arm = func(entry *OpCode) values.JavaValue {
			cur := entry
			var armChecks []*OpCode
			for step := 0; cur != nil && step < (1<<16); step++ {
				if failed {
					return nil
				}
				reachesMerge := len(cur.Target) == 1 && cur.Target[0] == mergeNode
				if !reachesMerge && cur.Instr.OpCode == OP_PUTFIELD && len(cur.Target) == 1 &&
					cur.Target[0].Instr.OpCode == OP_GOTO && slices.Contains(cur.Target[0].Target, mergeNode) {
					reachesMerge = true
				}
				// A node flowing straight into mergeNode is a leaf; its produced stack value is the
				// arm value. Checked first so a leaf that also happens to be a store target is still
				// taken as the (already side-effect-accounted) stack value.
				if reachesMerge {
					if cur.StackEntry == nil {
						failed = true
						return nil
					}
					if usedLeaf[cur] {
						sharedLeaf = true
						if _, literal := UnpackSoltValue(cur.StackEntry.value).(*values.JavaLiteral); !literal {
							nonLiteralShared = true
						}
						return leafValues[cur]
					}
					usedLeaf[cur] = true
					value := putFieldLeafValue(cur)
					if value == nil {
						value = inlineSingleUseMergeLeaf(cur.StackEntry.value, entry, cur, mergeNode, rootNode, adoptedCasts)
					}
					if ref, isRef := UnpackSoltValue(value).(*values.JavaRef); isRef && ref != nil && !ref.IsParam && !ref.IsThis {
						if array, isArray := UnpackSoltValue(ref.Val).(*values.NewExpression); isArray && array.IsArray() && array.HasOriginPC {
							// Initializer stores are folded later on the statement graph.
							// Keep a distinct arm slot so that pass can transfer ownership
							// of the completed value without rebinding other local reads.
							slot := values.NewSlotValue(value, nil)
							arrayLeaves = append(arrayLeaves, branchArrayLeaf{ref, array, slot, entry, cur, mergeNode})
							value = slot
						}
					}
					// An expression cannot read a temporary whose definition is
					// removed with this selected arm. If full cast ownership was
					// declined (e.g. a nested value diamond), retain the original
					// CFG and materialize its outgoing stack values instead.
					if ref, ok := UnpackSoltValue(value).(*values.JavaRef); ok && ref != nil {
						if cast, ok := UnpackSoltValue(ref.Val).(*values.CastExpression); ok && cast != nil &&
							cast.OriginPC >= int(entry.CurrentOffset) && cast.OriginPC < int(mergeNode.CurrentOffset) {
							check := d.opcodeAtOffset(cast.OriginPC)
							if check != nil && adoptedCasts[check] != ref && !d.inlineCheckcast[check] && d.opcodeProducesLocal(check, ref) {
								unadoptedBranchCast, failed = true, true
								return nil
							}
						}
					}
					for _, check := range armChecks {
						if adoptedCasts[check] == nil && !d.inlineCheckcast[check] {
							unadoptedBranchCast, failed = true, true
							return nil
						}
					}
					leafValues[cur] = value
					return value
				}
				if isTernaryCondition(cur) {
					for _, check := range armChecks {
						if adoptedCasts[check] == nil && !d.inlineCheckcast[check] {
							unadoptedBranchCast, failed = true, true
							return nil
						}
					}
					return probe(cur)
				}
				// An inner value ternary (diamond) computes a value that is consumed downstream (it is
				// reconstructed by its OWN merge pass); skip the whole sub-region to its reconvergence
				// point and keep walking toward this merge's conditions/leaves.
				if isInnerValueTernary(cur) {
					inner := innerValueMerge(cur)
					// An earlier merge may have materialized its selected values
					// as statements on incoming edges. An outer expression cannot
					// erase that region while keeping a read of its initialized slot.
					// Retain the routing CFG and lower this enclosing value too.
					for _, pred := range inner.Source {
						if d.effectfulStackPhiEdges[pred] != nil {
							unadoptedBranchCast, failed = true, true
							return nil
						}
					}
					cur = inner
					continue
				}
				if isTernaryArmStore(cur.Instr.OpCode) && !isInlineArrayInitStore(cur) {
					failed = true
					return nil
				}
				if cur.Instr != nil && cur.Instr.OpCode == OP_CHECKCAST && !d.inlineCheckcast[cur] {
					armChecks = append(armChecks, cur)
				}
				if len(cur.Target) != 1 {
					failed = true
					return nil
				}
				cur = cur.Target[0]
			}
			failed = true
			return nil
		}
		bypassLeaf := func(ifNode *OpCode) values.JavaValue {
			if ifNode == nil || ifNode.StackEntry == nil || ifNode.StackEntry.value == nil {
				failed = true
				return nil
			}
			if usedLeaf[ifNode] {
				sharedLeaf = true
				if _, literal := UnpackSoltValue(ifNode.StackEntry.value).(*values.JavaLiteral); !literal {
					nonLiteralShared = true
				}
				return leafValues[ifNode]
			}
			usedLeaf[ifNode] = true
			leafValues[ifNode] = ifNode.StackEntry.value
			return ifNode.StackEntry.value
		}
		probe = func(ifNode *OpCode) *values.TernaryExpression {
			if t, found := built[ifNode]; found {
				return t // condition reached twice: reuse the same sub-expression (still a correct value)
			}
			if len(ifNode.Target) < 2 {
				failed = true
				return nil
			}
			t := values.NewTernaryExpression(conditionSlotForIfNode(ifNode), nil, nil)
			built[ifNode] = t
			if ifNode.Target[1] == mergeNode && d.isPureBypassValueTernaryRoot(mergeNode, []*OpCode{ifNode}) {
				t.TrueValue = bypassLeaf(ifNode)
			} else {
				t.TrueValue = arm(ifNode.Target[1])
			}
			if ifNode.Target[0] == mergeNode && d.isPureBypassValueTernaryRoot(mergeNode, []*OpCode{ifNode}) {
				t.FalseValue = bypassLeaf(ifNode)
			} else {
				t.FalseValue = arm(ifNode.Target[0])
			}
			// A "middle" condition has BOTH arms leading to further conditions (no direct leaf arm).
			// The legacy chain combiner only attaches a callback to conditions with a direct leaf route,
			// so a middle condition that becomes the MergeIf survivor leaks an empty slot. Its presence
			// is exactly the signal that the legacy path fails and the principled rebuild is needed.
			if _, t1 := t.TrueValue.(*values.TernaryExpression); t1 {
				if _, t0 := t.FalseValue.(*values.TernaryExpression); t0 {
					hasMiddleCond = true
				}
			}
			return t
		}
		// nearestIfAncestor walks back through single-source straight-line predecessors to the closest
		// dominating condition (nil if the chain forks / merges before reaching one).
		nearestIfAncestor := func(n *OpCode) *OpCode {
			cur := n
			for step := 0; cur != nil && step < (1<<16); step++ {
				// A closed inner diamond is one operand boundary. Contract it
				// only for reverse routing; arm planning still owns its effects.
				if cur != mergeNode && valueMergeSet[cur] {
					if !nestedValueRootsResolved[cur] {
						nestedValueRoots[cur] = d.closedNestedValueRoot(cur, mergeToIfNode[cur])
						nestedValueRootsResolved[cur] = true
					}
					if innerRoot := nestedValueRoots[cur]; innerRoot != nil {
						cur = innerRoot
						continue
					}
				}
				if len(cur.Source) != 1 {
					return nil
				}
				p := cur.Source[0]
				if isIfNode(p) {
					return p
				}
				cur = p
			}
			return nil
		}
		// Seed the root with the lowest-id detected condition, then climb to the outermost enclosing
		// ternary condition (both arms still converge on mergeNode). probe(root) then discovers the
		// entire condition set top-down, including chain links the bottom-up detection missed.
		for _, n := range detectedIfNodes {
			if rootNode == nil || n.Id < rootNode.Id {
				rootNode = n
			}
		}
		if rootNode == nil {
			return nil, nil, false, false, false
		}
		// nearestMultiSourceReconverge walks back through single-source predecessors from n (n excluded)
		// to the FIRST node that has more than one predecessor (a control reconvergence), or nil if the
		// chain reaches a fork-free entry. The single-source walk is only entered after nearestIfAncestor
		// already returned nil, so it never steps over an if-node.
		nearestMultiSourceReconverge := func(n *OpCode) *OpCode {
			cur := n
			for step := 0; cur != nil && step < (1<<16); step++ {
				if len(cur.Source) >= 2 {
					return cur
				}
				if len(cur.Source) != 1 {
					return nil
				}
				cur = cur.Source[0]
			}
			return nil
		}
		// Climb to the outermost enclosing ternary condition. Two shapes are climbed:
		//   (1) a single-source straight-line dominating condition (nearestIfAncestor); and
		//   (2) a multi-source reconvergence whose EVERY predecessor is itself a clean ternary condition
		//       of THIS merge. Shape (2) is the canonical "||-chain whose leading operand is a compound
		//       `A && B` / range check": both the A-true jump and the B-false fall-through land on the
		//       NEXT operand's check (more precisely on the block that loads the operand for that check),
		//       giving that block two predecessors. The straight-line climb stops there, so without this
		//       the leading operand is peeled into an outer if-statement with an empty arm and the shared
		//       post-merge continuation (e.g. a loop increment) is dropped -> infinite loop. The "every
		//       predecessor is a clean ternary condition" guard is essential: a loop back-edge or a
		//       statement path has non-condition predecessors, so it is NOT climbed (that prevents
		//       folding a loop body into the value, which would emit an empty do{}while(true)).
		for {
			anc := nearestIfAncestor(rootNode)
			if anc != nil {
				if !isTernaryCondition(anc) {
					break
				}
				rootNode = anc
				continue
			}
			recon := nearestMultiSourceReconverge(rootNode)
			if recon == nil {
				break
			}
			allClean := true
			var lowest *OpCode
			for _, p := range recon.Source {
				if !isTernaryCondition(p) {
					allClean = false
					break
				}
				if lowest == nil || p.Id < lowest.Id {
					lowest = p
				}
			}
			if !allClean || lowest == nil || lowest.Id >= rootNode.Id {
				break
			}
			rootNode = lowest
		}
		if !isTernaryCondition(rootNode) {
			seenAnc := utils.NewSet[*OpCode]()
			for _, start := range detectedIfNodes {
				WalkGraph[*OpCode](start, func(n *OpCode) ([]*OpCode, error) {
					if seenAnc.Has(n) {
						return nil, nil
					}
					seenAnc.Add(n)
					if isTernaryCondition(n) {
						if rootNode == nil || n.Id < rootNode.Id {
							rootNode = n
						}
						return nil, nil
					}
					return n.Source, nil
				})
			}
		}
		if !isTernaryCondition(rootNode) {
			return nil, nil, false, false, false
		}
		unadoptedCastRoot = rootNode
		root = probe(rootNode)
		if failed || root == nil {
			return nil, nil, false, false, false
		}
		if nonLiteralShared {
			// Factor two shared value leaves behind a boolean routing tree.
			// Duplicating an effectful leaf textually can explode output; the
			// legacy fallback can also invert short-circuit polarity. A tree
			// of conditions with two terminal values needs each value only once.
			if len(leafValues) != 2 {
				// More than two values cannot use boolean routing. A closed
				// condition tree still emits linear source, even when several
				// mutually exclusive paths select the same terminal producer.
				if !closedValueDecisionTree(root, built, leafValues, d.Work) {
					return nil, nil, false, false, false
				}
			} else {
				leaves := make([]*OpCode, 0, 2)
				for leaf := range leafValues {
					leaves = append(leaves, leaf)
				}
				sort.Slice(leaves, func(i, j int) bool { return leaves[i].CurrentOffset < leaves[j].CurrentOffset })
				var factored bool
				root, built, factored = factorSharedValueTernary(root, built, leafValues[leaves[0]], leafValues[leaves[1]], d.Work)
				if !factored {
					return nil, nil, false, false, false
				}
				d.recordFactoredValueRoute(root, rootNode, leaves[0], leaves[1])
			}
		}
		// Publish only after the complete routing graph has been accepted.
		for store := range adoptedFieldStores {
			store.SelfOpFolded = true
		}
		for check, ref := range adoptedCasts {
			d.inlineCheckcast[check] = true
			// The branch expression has consumed this proven sole use. Retire
			// the producer's old fold callback together with its statement:
			// otherwise statement lookup maps both ends of that stale fold
			// to the next GOTO and splices the jump into itself.
			d.varUserMap.Delete(ref)
		}
		d.branchArrayLeaves = append(d.branchArrayLeaves, arrayLeaves...)
		return root, built, sharedLeaf, hasMiddleCond, true
	}
	// Resolve statement-owned inner values before an enclosing expression can
	// consume their routing region. Expression reconstruction runs outer-first;
	// deferring this proof until that walk makes the later edge writes orphaned.
	loweredStackPhis := map[*OpCode]bool{}
	d.stackPhiSources = map[*values.SlotValue]*OpCode{}
	for merge, slot := range ternaryExpMergeNodeSlot {
		d.stackPhiSources[slot] = merge
	}
	d.refineClosedStackPhiDefinitions()
	defer func() { d.stackPhiSources, d.stackPhiTypes, d.stackPhiDefinitions = nil, nil, nil }()
	d.conditionToMergePC = nil
	recordConditionMerge := func(cond, merge *OpCode) {
		if cond == nil || merge == nil {
			return
		}
		if d.conditionToMergePC == nil {
			d.conditionToMergePC = map[int]uint16{}
		}
		d.conditionToMergePC[int(cond.CurrentOffset)] = merge.CurrentOffset
	}
	for _, merge := range ternaryExpMergeNode {
		if root := carriedPrimitiveJoins[merge]; root != nil {
			if !d.lowerCarriedPrimitiveJoin(merge, root, ternaryExpMergeNodeSlot[merge]) {
				return fmt.Errorf("unsupported carried primitive stack join at pc %d", merge.CurrentOffset)
			}
			loweredStackPhis[merge] = true
			continue
		}
		if root := retainedReferenceJoins[merge]; root != nil {
			if d.retainedReferenceJoinRoot(merge, []*OpCode{root}) == nil || !d.lowerClosedStackPhi(merge, []*OpCode{root}, ternaryExpMergeNodeSlot[merge], false) {
				return fmt.Errorf("unsupported retained-reference stack join at pc %d", merge.CurrentOffset)
			}
			retained, _ := retainedJoinValue(root.StackEntry.value)
			d.disFoldRef = append(d.disFoldRef, retained.(*values.JavaRef))
			loweredStackPhis[merge] = true
			continue
		}
		if d.forcedLoweredStackPhis[merge.CurrentOffset] {
			if !d.lowerClosedStackPhi(merge, mergeToIfNode[merge], ternaryExpMergeNodeSlot[merge], false) &&
				!d.lowerForcedAcyclicStackPhi(merge, ternaryExpMergeNodeSlot[merge]) {
				return fmt.Errorf("unsupported forced stack phi lowering at pc %d", merge.CurrentOffset)
			}
			loweredStackPhis[merge] = true
			continue
		}
		if d.lowerEffectfulStackPhi(merge, mergeToIfNode[merge], ternaryExpMergeNodeSlot[merge]) {
			loweredStackPhis[merge] = true
			continue
		}
		if mergeHasBackwardBranchIfNode(mergeToIfNode[merge]) {
			if d.lowerClosedStackPhi(merge, mergeToIfNode[merge], ternaryExpMergeNodeSlot[merge], false) ||
				d.lowerForcedAcyclicStackPhi(merge, ternaryExpMergeNodeSlot[merge]) {
				loweredStackPhis[merge] = true
			}
		}
	}
	for _, code := range ternaryExpMergeNode {
		mergeNode := code
		ifNodes := mergeToIfNode[code]
		if loweredStackPhis[mergeNode] {
			continue
		}
		if len(ifNodes) == 0 {
			continue
		}
		if !EnableLegacyMergeReconstruction {
			unadoptedBranchCast, unadoptedCastRoot = false, nil
			rootTern, built, sharedLeaf, hasMiddleCond, ok := buildSharedLeafTernary(mergeNode, ifNodes)
			if unadoptedBranchCast {
				if d.lowerClosedStackPhi(mergeNode, []*OpCode{unadoptedCastRoot}, ternaryExpMergeNodeSlot[code], false) {
					continue
				}
				if d.FunctionContext != nil && d.FunctionContext.FunctionName == "<init>" {
					if delegation := d.constructorDelegationOffset(); delegation < 0 || int(mergeNode.CurrentOffset) <= delegation {
						d.unsupportedConstructorPrefix = "constructor prefix stack join cannot be expressed before super()/this()"
						continue
					}
				}
				return fmt.Errorf("unsupported branch-local cast at stack join pc %d", mergeNode.CurrentOffset)
			}
			if os.Getenv("DEBUG_TERNARY") != "" {
				log.Errorf("TERNARY %s.%s %v merge=%d offset=%d ifNodes=%d ok=%v sharedLeaf=%v middle=%v built=%d",
					d.FunctionContext.ClassName, d.FunctionContext.FunctionName, d.FunctionContext.FunctionType,
					mergeNode.Id, mergeNode.CurrentOffset, len(ifNodes), ok, sharedLeaf, hasMiddleCond, len(built))
			}
			// Intercept every value ternary the principled builder can fully rebuild. The builder already
			// rejects statement-dispatch paths (stores), cycles, unresolved arms, and shared values that
			// cannot be factored, so an ok result is a self-contained expression tree with callbacks for every adopted
			// condition. The legacy combiner is kept only for shapes the probe cannot prove.
			// The legacy chain combiner only attaches a condition callback to if-nodes with a direct leaf
			// arm; any chain whose detection under-reports an interior condition leaks an empty slot
			// (CronPattern.match etc.). The rebuilt nested tree wires a callback to EVERY adopted
			// condition, and TernaryExpression.String folds the shared-leaf shape back into idiomatic
			// &&/|| at render time, so this is both more complete and equally readable.
			if ok {
				// Remember branch-local arrays whose DUP temporary may disappear when
				// this value-merge is structured. Decide whether to inline only after
				// the final statement tree tells us whether its definition survived.
				firstIfPC := int(^uint(0) >> 1)
				for ifNode := range built {
					if int(ifNode.CurrentOffset) < firstIfPC {
						firstIfPC = int(ifNode.CurrentOffset)
					}
				}
				for ifNode := range built {
					if len(ifNode.stackConsumed) != 1 {
						continue
					}
					call, isCall := UnpackSoltValue(ifNode.stackConsumed[0]).(*values.FunctionCallExpression)
					if !isCall || call == nil {
						continue
					}
					for i, arg := range call.Arguments {
						ref, isRef := UnpackSoltValue(arg).(*values.JavaRef)
						if !isRef || ref == nil || !dupSharedRefs[ref.VarUid] {
							continue
						}
						array, isArray := GetRealValue(ref).(*values.NewExpression)
						if isArray && array != nil && array.HasOriginPC && array.OriginPC > firstIfPC {
							d.branchArrayCalls = append(d.branchArrayCalls, branchArrayCall{call: call, argIndex: i, ref: ref, array: array})
						}
					}
				}
				// Value ternaries can contain a branch-local invocation whose
				// array argument is not itself a condition (c ? f(array) : null).
				// Register those calls too; final inlining still requires the
				// private bytecode suffix and a unique, missing definition.
				seenValues := map[values.JavaValue]bool{}
				pendingValues := []values.JavaValue{rootTern}
				for len(pendingValues) > 0 {
					v := pendingValues[len(pendingValues)-1]
					pendingValues = pendingValues[:len(pendingValues)-1]
					if v == nil || seenValues[v] {
						continue
					}
					seenValues[v] = true
					if call, ok := v.(*values.FunctionCallExpression); ok && call != nil {
						for i, arg := range call.Arguments {
							ref, isRef := UnpackSoltValue(arg).(*values.JavaRef)
							if !isRef || ref == nil || !dupSharedRefs[ref.VarUid] {
								continue
							}
							array, isArray := GetRealValue(ref).(*values.NewExpression)
							if isArray && array != nil && array.HasOriginPC && array.OriginPC > firstIfPC {
								d.branchArrayCalls = append(d.branchArrayCalls, branchArrayCall{call: call, argIndex: i, ref: ref, array: array})
							}
						}
					}
					if children, known := values.Children(v); known {
						pendingValues = append(pendingValues, children...)
					}
				}
				// Wire every condition: its statement's Callback fills its own nested ternary's
				// Condition (post-MergeIf). Marking TernaryChainArm keeps MergeIf from folding the
				// condition NODES (which would unfire some callbacks and leak), so each condition is
				// dissolved individually into its ternary arm. The &&/|| rendering is recovered purely
				// at the value level by TernaryExpression.String's short-circuit fold.
				for ifNode, t := range built {
					d.recordTernaryArms(ifNode, code, t)
					recordConditionMerge(ifNode, code)
					t.ConditionFromOp = ifNode.Id
					ifNode.TernaryChainArm = true
					conditionUses[ifNode] = t
				}
				d.resetClosedStackPhiValue(ternaryExpMergeNodeSlot[code], rootTern)
				if d.valueTernaryMerges == nil {
					d.valueTernaryMerges = map[*values.TernaryExpression]*OpCode{}
				}
				d.valueTernaryMerges[rootTern] = code
				code.conditionOpId = 0
				continue
			}
		}
		// A conditional (?:) converges all of its arms at a single mergeNode; the if-nodes feeding it
		// form a binary tree (outer condition = root, a ternary nested in an arm = subtree). The legacy
		// combiner below walks them as a right-leaning chain and also reconstructs short-circuit &&/||
		// (which compile to a DAG that shares a boolean value node), and it handles those correctly.
		// It only breaks when BOTH arms are nested ternaries (a balanced tree c?(a?:):(b?:)): the
		// bottom-up merge detection records only the if-nodes nearest the leaves, so the outer
		// condition - which has no direct leaf arm - is missing, and an arm is silently dropped. We
		// detect exactly that case by trying to adopt missing dominating conditions (the expansion
		// below); if it grows the if-set we rebuild the tree structurally, otherwise we keep the proven
		// legacy path so short-circuit and simple/chain ternaries are unaffected.
		ifSet := map[*OpCode]bool{}
		for _, n := range ifNodes {
			ifSet[n] = true
		}
		// branchReachesNestedIf reports whether the straight-line path from entry reaches an existing
		// condition node of THIS merge (a nested ternary) before anything else. We deliberately do NOT
		// accept a branch that flows directly into mergeNode (a plain leaf value): adopting an ancestor
		// is only correct for the balanced BOTH-arms shape c?(a?:):(b?:), where each arm is itself a
		// nested ternary. Accepting a leaf arm would also match ordinary if/else dispatch (e.g. a lexer
		// nextToken) whose branches merely converge, and committing that as a ternary corrupts the CFG.
		branchReachesNestedIf := func(entry *OpCode) bool {
			cur := entry
			for step := 0; cur != nil && step < 1<<16; step++ {
				if ifSet[cur] {
					return true
				}
				if slices.Contains(cur.Target, mergeNode) {
					return false
				}
				if len(cur.Target) != 1 {
					return false
				}
				cur = cur.Target[0]
			}
			return false
		}
		// nearestIfAncestor walks straight back through the single-predecessor chain to the condition
		// node that branches into n (n's dominating if), or nil if the chain forks first.
		nearestIfAncestor := func(n *OpCode) *OpCode {
			cur := n
			for step := 0; cur != nil && step < 1<<16; step++ {
				if len(cur.Source) != 1 {
					return nil
				}
				p := cur.Source[0]
				if isIfNode(p) {
					return p
				}
				cur = p
			}
			return nil
		}
		// The bottom-up merge detection records only the if-nodes nearest the leaves. An outer
		// condition whose arms are BOTH nested ternaries (a balanced tree, c?(a?:):(b?:)) has no
		// direct leaf arm and is therefore absent from ifNodes, leaving two disconnected sub-ternaries
		// with no common root. Walk up from each known condition to its nearest condition ancestor and
		// adopt it when both of its branches feed this same merge, repeating until a fixpoint. The
		// both-branches guard prevents adopting an enclosing if-statement (whose other branch escapes).
		adopted := []*OpCode{}
		for changed := true; changed; {
			changed = false
			for _, n := range append(append([]*OpCode{}, ifNodes...), adopted...) {
				p := nearestIfAncestor(n)
				if p == nil || ifSet[p] || len(p.Target) < 2 {
					continue
				}
				if branchReachesNestedIf(p.Target[0]) && branchReachesNestedIf(p.Target[1]) {
					ifSet[p] = true
					adopted = append(adopted, p)
					changed = true
				}
			}
		}
		if len(adopted) > 0 {
			// A dominating condition was missing (its arms are BOTH nested ternaries), so the legacy
			// combiner would drop an arm. Probe a structural rebuild WITHOUT global side effects and
			// commit only if it forms a clean ternary TREE. Short-circuit &&/|| compile to a DAG that
			// shares a boolean value node; the probe detects the shared leaf (dag) and declines, so we
			// fall through to the proven legacy path rather than regressing those shapes to a stub.
			treeNodes := append(append([]*OpCode{}, ifNodes...), adopted...)
			built := map[*OpCode]*values.TernaryExpression{}
			visited := map[*OpCode]bool{}
			usedLeaf := map[*OpCode]bool{}
			var failed, dag bool
			var probe func(ifNode *OpCode) *values.TernaryExpression
			// A genuine ?: arm leaves its value on the operand stack and never writes a local/field. A
			// store on an arm path means the "merge" is really statement dispatch (e.g. a lexer's
			// if/else chain assigning a token, all branches converging via astore;goto), not a value
			// ternary. Committing that as a tree steals the branch conditions and orphans the stores
			// ("multiple next"), so the probe declines and we keep the legacy path.
			isStoreOp := func(op int) bool {
				switch op {
				case OP_ISTORE, OP_ASTORE, OP_LSTORE, OP_DSTORE, OP_FSTORE,
					OP_ISTORE_0, OP_ASTORE_0, OP_LSTORE_0, OP_DSTORE_0, OP_FSTORE_0,
					OP_ISTORE_1, OP_ASTORE_1, OP_LSTORE_1, OP_DSTORE_1, OP_FSTORE_1,
					OP_ISTORE_2, OP_ASTORE_2, OP_LSTORE_2, OP_DSTORE_2, OP_FSTORE_2,
					OP_ISTORE_3, OP_ASTORE_3, OP_LSTORE_3, OP_DSTORE_3, OP_FSTORE_3,
					OP_IINC, OP_PUTFIELD, OP_PUTSTATIC,
					OP_AASTORE, OP_IASTORE, OP_BASTORE, OP_CASTORE, OP_FASTORE, OP_LASTORE, OP_DASTORE, OP_SASTORE:
					return true
				default:
					return false
				}
			}
			arm := func(entry *OpCode) values.JavaValue {
				cur := entry
				for step := 0; cur != nil && step < 1<<16; step++ {
					if failed {
						return nil
					}
					if ifSet[cur] {
						return probe(cur)
					}
					if isStoreOp(cur.Instr.OpCode) {
						failed = true
						return nil
					}
					if slices.Contains(cur.Target, mergeNode) {
						if cur.StackEntry == nil {
							failed = true
							return nil
						}
						if usedLeaf[cur] {
							dag = true // a leaf shared by two branches => not a tree (short-circuit)
						}
						usedLeaf[cur] = true
						return cur.StackEntry.value
					}
					if len(cur.Target) != 1 {
						failed = true
						return nil
					}
					cur = cur.Target[0]
				}
				failed = true
				return nil
			}
			probe = func(ifNode *OpCode) *values.TernaryExpression {
				if t, ok := built[ifNode]; ok {
					dag = true // a condition reached from two parents => not a tree
					return t
				}
				if len(ifNode.Target) < 2 {
					failed = true
					return nil
				}
				visited[ifNode] = true
				tern := values.NewTernaryExpression(conditionSlotForIfNode(ifNode), nil, nil)
				built[ifNode] = tern
				tern.TrueValue = arm(ifNode.Target[1])
				tern.FalseValue = arm(ifNode.Target[0])
				return tern
			}
			root := treeNodes[0]
			for _, n := range treeNodes {
				if n.Id < root.Id {
					root = n
				}
			}
			rootTern := probe(root)
			allVisited := rootTern != nil
			for _, n := range treeNodes {
				if !visited[n] {
					allVisited = false
				}
			}
			if !failed && !dag && allVisited {
				// Clean tree: wire each condition callback and publish the tree as the merge value.
				// Iterate treeNodes (a stable slice), not the built map, so callback wiring is
				// deterministic; built's keys equal treeNodes for a committed tree.
				for _, ifNode := range treeNodes {
					t := built[ifNode]
					d.recordTernaryArms(ifNode, code, t)
					recordConditionMerge(ifNode, code)
					t.ConditionFromOp = ifNode.Id
					ifNode.TernaryChainArm = true
					conditionUses[ifNode] = t
				}
				d.resetClosedStackPhiValue(ternaryExpMergeNodeSlot[code], rootTern)
				code.conditionOpId = 0
				continue
			}
			// Probe declined (DAG / unresolved arm); fall through to the legacy reconstruction.
		}
		// Legacy chain/short-circuit reconstruction. Handles simple, chained, and short-circuit &&/||
		// shapes, and is the safe fallback when the structural probe above declines.

		sort.Slice(ifNodes, func(i, j int) bool {
			return ifNodes[i].Id > ifNodes[j].Id
		})
		var trueFalseValuePair []values.JavaValue
		ifNode := ifNodes[0]
		var source []*OpCode
		falseSource := []*OpCode{}
		trueSource := []*OpCode{}
		if ifNode.Target[0] == mergeNode {
			if d.isPureBypassValueTernaryRoot(mergeNode, []*OpCode{ifNode}) {
				falseSource = append(falseSource, ifNode)
			}
		} else {
			WalkGraph[*OpCode](ifNode.Target[0], func(code *OpCode) ([]*OpCode, error) {
				if slices.Contains(code.Target, mergeNode) {
					falseSource = append(falseSource, code)
					return nil, nil
				}
				return code.Target, nil
			})
		}
		if ifNode.Target[1] == mergeNode {
			if d.isPureBypassValueTernaryRoot(mergeNode, []*OpCode{ifNode}) {
				trueSource = append(trueSource, ifNode)
			}
		} else {
			WalkGraph[*OpCode](ifNode.Target[1], func(code *OpCode) ([]*OpCode, error) {
				if slices.Contains(code.Target, mergeNode) {
					trueSource = append(trueSource, code)
					return nil, nil
				}
				return code.Target, nil
			})
		}
		source = utils.NewSet(append(trueSource, falseSource...)).List()
		if len(source) != 2 {
			isTernaryExp := false
			if len(source) == 1 {
				if _, ok := source[0].StackEntry.value.(*values.TernaryExpression); ok {
					isTernaryExp = true
				}
			}
			if !isTernaryExp {
				continue
			}
		} else if len(falseSource) == 0 || len(trueSource) == 0 {
			continue
		}
		var defaultTarnaryValue *values.TernaryExpression
		for i, opCode := range ifNodes {
			if i == 0 {
				var falseRouteEnd, trueRouteEnd *OpCode
				if slices.Contains(falseSource, source[0]) {
					falseRouteEnd = source[0]
					trueRouteEnd = source[1]
				} else {
					falseRouteEnd = source[1]
					trueRouteEnd = source[0]
				}
				if falseRouteEnd == nil || trueRouteEnd == nil ||
					falseRouteEnd.StackEntry == nil || falseRouteEnd.StackEntry.value == nil ||
					trueRouteEnd.StackEntry == nil || trueRouteEnd.StackEntry.value == nil {
					break
				}
				trueFalseValuePair = []values.JavaValue{falseRouteEnd.StackEntry.value, trueRouteEnd.StackEntry.value}
				ternaryValue := values.NewTernaryExpression(conditionSlotForIfNode(opCode), trueRouteEnd.StackEntry.value, falseRouteEnd.StackEntry.value)
				d.recordTernaryArms(opCode, code, ternaryValue)
				recordConditionMerge(opCode, code)
				code.conditionOpId = opCode.Id
				d.resetClosedStackPhiValue(ternaryExpMergeNodeSlot[code], ternaryValue)
				conditionUses[opCode] = ternaryValue
				defaultTarnaryValue = ternaryValue
			}
			if i != 0 {
				var routeToCode bool
				var target *OpCode
				WalkGraph[*OpCode](opCode.Target[0], func(code *OpCode) ([]*OpCode, error) {
					if isIfNode(code) {
						return nil, nil
					}
					for _, t := range code.Target {
						if t == mergeNode {
							routeToCode = true
							target = code
							return nil, nil
						}
					}
					return code.Target, nil
				})
				if routeToCode {
					recordConditionMerge(opCode, code)
					if GetRealValue(target.StackEntry.value) == GetRealValue(trueFalseValuePair[0]) {
						conditionUses[opCode] = defaultTarnaryValue
					} else if GetRealValue(target.StackEntry.value) == GetRealValue(trueFalseValuePair[1]) {
						opCode.Negative = !opCode.Negative
						conditionUses[opCode] = defaultTarnaryValue
					} else {
						newValue := values.NewTernaryExpression(conditionSlotForIfNode(opCode), ternaryExpMergeNodeSlot[code].GetValue(), target.StackEntry.value)
						resetJavaValueTypeSafe(newValue, ternaryExpMergeNodeSlot[code].TmpType)
						d.recordTernaryArms(opCode, code, newValue)
						newValue.ConditionFromOp = opCode.Id
						opCode.TernaryChainArm = true
						conditionUses[opCode] = newValue
						d.resetClosedStackPhiValue(ternaryExpMergeNodeSlot[code], newValue)
						code.conditionOpId = 0
					}
				}
				routeToCode = false
				WalkGraph[*OpCode](opCode.Target[1], func(code *OpCode) ([]*OpCode, error) {
					if isIfNode(code) {
						return nil, nil
					}
					for _, t := range code.Target {
						if t == mergeNode {
							routeToCode = true
							target = code
							return nil, nil
						}
					}
					return code.Target, nil
				})
				if routeToCode {
					recordConditionMerge(opCode, code)
					if GetRealValue(target.StackEntry.value) == GetRealValue(trueFalseValuePair[1]) {
						conditionUses[opCode] = defaultTarnaryValue
					} else if GetRealValue(target.StackEntry.value) == GetRealValue(trueFalseValuePair[0]) {
						opCode.Negative = !opCode.Negative
						conditionUses[opCode] = defaultTarnaryValue
					} else {
						newValue := values.NewTernaryExpression(conditionSlotForIfNode(opCode), target.StackEntry.value, ternaryExpMergeNodeSlot[code].GetValue())
						resetJavaValueTypeSafe(newValue, ternaryExpMergeNodeSlot[code].TmpType)
						d.recordTernaryArms(opCode, code, newValue)
						newValue.ConditionFromOp = opCode.Id
						opCode.TernaryChainArm = true
						conditionUses[opCode] = newValue
						d.resetClosedStackPhiValue(ternaryExpMergeNodeSlot[code], newValue)
						code.conditionOpId = 0
					}
				}
			}
		}
		continue

	}
	for _, slotVal := range ternaryExpMergeNodeSlot {
		ternaryExp, ok := slotVal.GetValue().(*values.TernaryExpression)
		if !ok || ternaryExp == nil || ternaryExp.TrueValue == nil || ternaryExp.FalseValue == nil {
			continue
		}
		trueType, falseType := ternaryExp.TrueValue.Type(), ternaryExp.FalseValue.Type()
		if trueType == nil || falseType == nil {
			continue
		}
		types.MergeTypes(trueType, falseType)
	}
	return nil
}

func (d *Decompiler) HasDeferredConditions() bool {
	return len(d.conditionUses) != 0
}

func (d *Decompiler) ParseStatement() error {
	err := d.parseStatement(nil, false)
	var missing *missingTryBody
	if !errors.As(err, &missing) || d.ActiveSSA == nil {
		return err
	}
	if err := d.Work.Check(); err != nil {
		return err
	}
	// Re-enter from original instruction bytes. Only inputs and the shared
	// request budget cross attempts. No partially rewritten node is reused.
	retry := d.newStructuringAttempt()
	if err = retry.parseStatement(missing, true); err != nil {
		return err
	}
	*d = *retry
	return nil
}

// PreparePerSiteStructuringAttempt rebuilds normal and exceptional transfers
// from the original instruction bytes under the request's remaining budget.
func (d *Decompiler) PreparePerSiteStructuringAttempt() (attempt *Decompiler, err error) {
	defer func() {
		if e := recover(); e != nil {
			err = utils.ErrorStack(e)
		}
	}()
	if d == nil || d.ActiveSSA == nil {
		return nil, errors.New("per-site structuring unavailable")
	}
	if err := d.Work.Check(); err != nil {
		return nil, err
	}
	retry := d.newStructuringAttempt()
	if err := retry.parseStatement(nil, true); err != nil {
		return nil, err
	}
	return retry, nil
}

func (d *Decompiler) parseStatement(layout *missingTryBody, perSite bool) error {
	funcCtx := d.FunctionContext
	err := d.ParseOpcode()
	if err != nil {
		return err
	}
	// Reject missing or wrong-kind constant-pool operands before stack
	// simulation indexes the pool or asserts a member/class type. Malformed
	// input must yield a structured method error, not a recovered panic.
	if err := d.validateConstantPoolReferences(); err != nil {
		return err
	}
	// Validate encoded offsets before a normalizer changes the instruction PC space.
	if err := d.validateControlFlow(); err != nil {
		return err
	}
	// Rewrite pre-Java-6 jsr/ret finally subroutines into the modern inlined-duplicate form so the
	// CFG/structuring below never sees jsr/ret. No-op when the method has none; conservatively
	// leaves the bytecode (and thus the existing stub path) untouched for non-canonical shapes.
	if err := d.inlineJSRSubroutines(); err != nil {
		return err
	}
	d.splitCompilerDeconstructionHandlers()
	// The encoded edges were validated before JSR inlining or deconstruction-handler
	// splitting. If neither rewrote the stream, both graph builders can reuse that
	// validation instead of rescanning every opcode, switch and exception entry twice.
	if d.jsrInlined || d.deconstructionHandlersSplit {
		d.semanticCFG, err = d.buildSemanticCFG()
	} else {
		d.semanticCFG, err = d.buildSemanticCFGUnchecked()
	}
	if err != nil {
		return err
	}
	if perSite {
		if d.semanticCFG.structuring == nil {
			d.semanticCFG.structuring = &StructuringEvidence{}
		}
		d.semanticCFG.structuring.PerSite = true
	}
	if layout != nil {
		d.semanticCFG.structuring.MissingTryBody = &layout.PC
		d.semanticCFG.IrreducibleError = layout
	}
	if err := d.buildActiveSSA(); err != nil {
		return err
	}
	if err := d.prepareLocalBindings(); err != nil {
		return err
	}

	if err := d.certifyStructuring(); err != nil {
		return err
	}
	if d.EnableShadowIR {
		d.captureShadowIR()
	}
	d.cachedSlotWebs = nil
	if d.jsrInlined || d.deconstructionHandlersSplit {
		err = d.ScanJmp()
	} else {
		err = d.scanJmpUnchecked()
	}
	if err != nil {
		return err
	}
	err = d.DropUnreachableOpcode()
	if err != nil {
		return err
	}
	err = d.CalcOpcodeStackInfo()
	if err != nil {
		return err
	}
	if d.unsupportedConstructorPrefix != "" {
		return fmt.Errorf("%s", d.unsupportedConstructorPrefix)
	}
	if d.unsupportedStackJoin != "" {
		return fmt.Errorf("%s", d.unsupportedStackJoin)
	}
	if in := d.StructuringInput(); in != nil && (in.PerSite || d.semanticCFG.IrreducibleError != nil) && !d.irreducibleBoundaryStackSupported() {
		return fmt.Errorf("unsupported_irreducible_control_flow: unsupported normal boundary stack")
	}
	if input := d.StructuringInput(); input != nil {
		input.DelegationPC = d.ConstructorDelegationPC()
	}
	// convert opcode to statement
	var nodes []*Node
	statementsIndex := 0
	var tryCatchOpcode *OpCode
	refToNewExpressionAssignNode := map[*utils2.VariableId]*Node{}
	storeOpToAssignNode := map[*OpCode]*Node{}
	conditionOpToAssignNode := map[int]int{}
	appendNodeWithOpcode := func(statement statements.Statement, opcode *OpCode) *Node {
		if opcode.conditionOpId != 0 {
			conditionOpToAssignNode[opcode.conditionOpId] = opcode.Id
		}
		if conditionSt, ok := statement.(*statements.ConditionStatement); ok && opcode.Negative {
			conditionSt.Condition = values.NewUnaryExpression(conditionSt.Condition, values.Not, conditionSt.Condition.Type())
			conditionSt.Neg = !conditionSt.Neg
		}
		if use := d.conditionUses[opcode]; use != nil {
			if conditionSt, ok := statement.(*statements.ConditionStatement); ok {
				conditionSt.BindTernaryCondition(use)
				conditionSt.TernaryChainArm = opcode.TernaryChainArm
			}
		}
		node := NewNode(statement)
		node.OriginPC = int(opcode.CurrentOffset)
		node.HasOriginPC = opcode.Instr != nil && !opcode.IsCustom &&
			opcode.Instr.OpCode != OP_START && opcode.Instr.OpCode != OP_END
		switch terminal := statement.(type) {
		case *statements.CustomStatement:
			if terminal.ThrownValue != nil {
				terminal.OriginPC, terminal.HasOriginPC = node.OriginPC, node.HasOriginPC
			}
		case *statements.ReturnStatement:
			terminal.OriginPC, terminal.HasOriginPC = node.OriginPC, node.HasOriginPC
			terminal.KeepEmptyBody = d.ActiveSSA != nil && (len(d.ActiveSSA.DeadLocalStorePCs) != 0 || len(d.ActiveSSA.IdentityThisStores) != 0)
		}
		if v, ok := statement.(*statements.AssignStatement); ok {
			v.OriginPC = int(opcode.CurrentOffset)
			v.HasOriginPC = true
			if opcode != nil && opcode.Instr != nil && isLocalStoreOpcode(opcode.Instr.OpCode) {
				if _, seen := storeOpToAssignNode[opcode]; !seen {
					storeOpToAssignNode[opcode] = node
				}
			}
			if node.HasOriginPC && opcode.Instr.OpCode == OP_PUTFIELD && len(opcode.Data) == 2 {
				if member, known := d.constantPoolGetter(int(Convert2bytesToInt(opcode.Data))).(*values.JavaClassMember); known {
					v.MarkOriginalInstanceFieldStore(member, node.OriginPC)
				}
			}
			if v1, ok := v.LeftValue.(*values.JavaRef); ok {
				if node.HasOriginPC && v.ArrayMember == nil && LocalAccessOf(opcode.Instr.OpCode).Write {
					v.MarkOriginalLocalStore(node.OriginPC, GetStoreIdx(opcode))
					v.MarkOriginalParameterStore(node.OriginPC, GetStoreIdx(opcode))
				}
				if node.HasOriginPC && v.ArrayMember == nil && (v.IsDeclare || v.IsFirst) && opcode.Instr.OpCode == OP_INVOKEDYNAMIC {
					v1.MarkOriginalDynamicOperandDeclaration(node.OriginPC, v.JavaValue)
				}
				if node.HasOriginPC && v.ArrayMember == nil && (v.IsDeclare || v.IsFirst) && LocalAccessOf(opcode.Instr.OpCode).Write {
					v1.MarkOriginalLocalDeclaration(node.OriginPC, GetStoreIdx(opcode), v.JavaValue)
				}
				refToNewExpressionAssignNode[v1.Id] = node
			}
		}
		node.Id = statementsIndex
		nodes = append(nodes, node)
		if tryCatchOpcode != nil {
			node.IsTryCatch = true
			node.TryNodeId = tryCatchOpcode.TryNode.Id
			for _, code := range tryCatchOpcode.CatchNode {
				node.CatchNodeInfo = append(node.CatchNodeInfo, code)
			}
			tryCatchOpcode = nil
		}
		return node
	}
	//DumpOpcodesToDotExp(d.RootOpCode)
	if d.localBindings != nil {
		if err := d.finishSourceLocalTypes(); err != nil {
			return err
		}
	}
	d.refineNullLambdaCaptureOperands()
	d.propagateNullOnlyLocalLoads()
	d.refreshReferenceOperandSnapshotTypes()
	d.restoreOptionalSupplierDefinitionViews()
	protectedStores, protectedEdges, err := d.lowerProtectedStackStores()
	if err != nil {
		return err
	}
	allocPlan := d.planConstructorAllocations(protectedStores)
	retireForwardedAssignNode := func(n *Node) {
		if n == nil {
			return
		}
		if n.IsTryCatch {
			n.Statement = statements.NewSourceAnchorStatement()
			return
		}
		n.IsDel = true
	}
	if d.semanticCFG != nil && d.semanticCFG.Err != nil {
		return d.semanticCFG.Err
	}
	monitorOwners := d.originalMonitorOwners()
	monitorReturns, monitorSnapshots, err := d.snapshotOriginalMonitorReturns(monitorOwners)
	if err != nil {
		return err
	}
	var runCode func(startNode *OpCode) error
	var parseOpcode func(opcode *OpCode) error
	parseOpcode = func(opcode *OpCode) error {
		appendNode := func(statement statements.Statement) *Node {
			return appendNodeWithOpcode(statement, opcode)
		}
		if opcode.IsTryCatchParent {
			tryCatchOpcode = opcode
			// Some anchors have no source statement (for example the implicit
			// no-argument super constructor call). Keep their original CFG edges
			// on an empty structural node rather than attaching handler metadata
			// to a later producer inside the protected region.
			defer func() {
				if tryCatchOpcode == opcode {
					appendNode(statements.NewSourceAnchorStatement())
				}
			}()
		}
		//opcodeIndex := opcode.Id
		statementsIndex = opcode.Id
		if assign := d.effectfulStackPhiEdges[opcode]; assign != nil {
			defer func() { appendNode(assign) }()
		}
		if initial := d.carriedPrimitivePhiSeeds[opcode]; initial != nil {
			appendNode(initial)
		}
		for _, snap := range d.evaluationSnapshots[opcode] {
			if !snap.Operand {
				d.inlineUnchangedLambdaLocalOperands(opcode, snap.Value)
			}
		}
		emitSnapshot := func(snap EvaluationSnapshot) {
			if view, target, known := snap.Ref.OriginalDynamicOperandSourceView(snap.Value); known {
				// Null's bottom type is separate from the declared capture type. Do not
				// let NewAssignStatement reset it to String and quote the null keyword.
				snap.Ref.ResetVarType(target)
				appendNode(&statements.AssignStatement{LeftValue: snap.Ref, JavaValue: view, IsFirst: true})
			} else {
				appendNode(statements.NewAssignStatement(snap.Ref, snap.Value, true))
			}
		}
		var postCheckcastSnaps []EvaluationSnapshot
		var checkcastRef *values.JavaRef
		if opcode.Instr.OpCode == OP_CHECKCAST && !d.inlineCheckcast[opcode] && len(opcode.stackProduced) == 1 {
			checkcastRef, _ = UnpackSoltValue(opcode.stackProduced[0]).(*values.JavaRef)
		}
		for _, snap := range d.evaluationSnapshots[opcode] {
			if checkcastRef != nil && UnpackSoltValue(snap.Value) == checkcastRef {
				postCheckcastSnaps = append(postCheckcastSnaps, snap)
				continue
			}
			emitSnapshot(snap)
		}
		switch opcode.Instr.OpCode {
		case OP_ISTORE, OP_ASTORE, OP_LSTORE, OP_DSTORE, OP_FSTORE, OP_ISTORE_0, OP_ASTORE_0, OP_LSTORE_0, OP_DSTORE_0, OP_FSTORE_0, OP_ISTORE_1, OP_ASTORE_1, OP_LSTORE_1, OP_DSTORE_1, OP_FSTORE_1, OP_ISTORE_2, OP_ASTORE_2, OP_LSTORE_2, OP_DSTORE_2, OP_FSTORE_2, OP_ISTORE_3, OP_ASTORE_3, OP_LSTORE_3, OP_DSTORE_3, OP_FSTORE_3:
			if protectedStores[opcode] || opcode.LocalStoreFoldedToPostOp || opcode.LocalStoreFoldedToTypedPreOp {
				break
			}
			refInfos := d.opcodeIdToRef[opcode]
			for i, refInfo := range refInfos {
				value := opcode.stackConsumed[i]
				ref := refInfo[0].(*values.JavaRef)
				isFirst := refInfo[1].(bool)
				if p := d.ActiveSSA; p != nil {
					if p.IsIdentityThisStore(opcode.CurrentOffset) ||
						p.DeadLocalStorePCs[opcode.CurrentOffset] && d.discardableDeadStore(value) && (!isFirst || len(d.varUserMap.GetMust(ref)) == 0) {
						d.dropUnusedLoad(value)
						continue
					}
					if p.DeadLocalStorePCs[opcode.CurrentOffset] && !isFirst {
						ref = values.NewJavaRef(utils2.NewRootVariableId(), value, slotDeclType(value))
						ref.SolvedWebIdentity, ref.WebDeclType = ref.Id, ref.Type()
						isFirst = true
					} else if first := d.refToCreatingStore[ref]; first != nil && p.DeadLocalStorePCs[first.CurrentOffset] &&
						len(d.varUserMap.GetMust(ref)) == 0 && len(first.stackConsumed) == 1 && d.discardableDeadStore(first.stackConsumed[0]) {
						isFirst = true
					}
				}
				var assignSt *statements.AssignStatement
				if d.localBindings != nil || values.IsBooleanStackNarrowing(ref.Type(), value) && d.localWebHasNumericConsumer(opcode, value) {
					assignSt = statements.NewAssignStatementPreserveSourceType(ref, value, isFirst)
				} else {
					assignSt = statements.NewAssignStatement(ref, value, isFirst)
				}
				appendNode(assignSt)
			}
		case OP_CHECKCAST:
			if d.inlineCheckcast[opcode] {
				break
			}
			slotVal := opcode.stackProduced[0]
			leftRef := UnpackSoltValue(slotVal).(*values.JavaRef)
			val := GetRealValue(leftRef.Val)
			// The produced SlotValue is also the target of the checkcast single-use fold. If the
			// assignment keeps that slot as its left side, folding rewrites the declaration name into
			// the cast expression itself (`String ((String) x) = ...`). Use the stable ref as LHS.
			appendNode(statements.NewAssignStatement(leftRef, val, true))
			if len(postCheckcastSnaps) > 0 {
				d.disFoldRef = append(d.disFoldRef, leftRef)
				for _, snap := range postCheckcastSnaps {
					emitSnapshot(snap)
				}
			}
		case OP_INVOKESTATIC:
			if len(opcode.stackProduced) == 0 {
				classInfo := d.GetMethodFromPool(int(Convert2bytesToInt(opcode.Data)))
				funcCallValue := values.NewFunctionCallExpression(nil, classInfo, classInfo.JavaType.FunctionType()) // 不push到栈中
				//funcCallValue.JavaType = classInfo.JavaType
				funcCallValue.Object = values.NewJavaClassValue(types.NewJavaClass(classInfo.Name))
				funcCallValue.IsStatic = true
				stampInvokeWitness(funcCallValue, values.InvokeStatic, opcode)
				n := 0
				for i := 0; i < len(funcCallValue.FuncType.ParamTypes); i++ {
					funcCallValue.Arguments = append(funcCallValue.Arguments, opcode.stackConsumed[n])
					n++
				}
				bindInvocationArguments(funcCallValue)
				d.retainLambdaStaticQualifier(opcode, funcCallValue)
				appendNode(statements.NewExpressionStatement(funcCallValue))
			}
		case OP_INVOKESPECIAL:
			if len(opcode.stackProduced) == 0 {
				classInfo := d.GetMethodFromPool(int(Convert2bytesToInt(opcode.Data)))
				methodName := classInfo.Member
				funcCallValue := values.NewFunctionCallExpression(nil, classInfo, classInfo.JavaType.FunctionType()) // 不push到栈中
				funcCallValue.IsSpecialInvoke = true
				stampInvokeWitness(funcCallValue, values.InvokeSpecial, opcode)
				n := 0
				for i := 0; i < len(funcCallValue.FuncType.ParamTypes); i++ {
					funcCallValue.Arguments = append(funcCallValue.Arguments, opcode.stackConsumed[n])
					n++
				}
				bindInvocationArguments(funcCallValue)
				funcCallValue.Object = opcode.stackConsumed[n]
				handled := false
				if methodName == "<init>" {
					if entry := allocPlan.entryFor(opcode); entry != nil {
						ready := len(entry.closure) > 0
						if entry.multiInit && entry.retired {
							ready = ready && len(entry.origAssigns) == len(entry.closure)
						} else {
							for _, defOp := range entry.closure {
								n := storeOpToAssignNode[defOp]
								if n == nil || n.IsDel {
									ready = false
									break
								}
								if _, ok := n.Statement.(*statements.AssignStatement); !ok {
									ready = false
									break
								}
							}
						}
						if ready {
							if val, ok := UnpackSoltValue(funcCallValue.Object).(*values.JavaRef); ok && val != nil {
								attr := d.delRefUserAttr[val.VarUid]
								attr[0]++
								d.delRefUserAttr[val.VarUid] = attr
							}
							if !entry.multiInit {
								entry.ne.ArgumentsGetter = func() string { return funcCallValue.ArgumentString(funcCtx) }
								entry.ne.ConstructorCall = funcCallValue
								for _, defOp := range entry.closure {
									assignNode := storeOpToAssignNode[defOp]
									assignSt := assignNode.Statement.(*statements.AssignStatement)
									retireForwardedAssignNode(assignNode)
									if lhsRef, ok := UnpackSoltValue(assignSt.LeftValue).(*values.JavaRef); ok && lhsRef != nil {
										users := d.varUserMap.GetMust(lhsRef)
										for _, user := range users {
											if user == nil {
												continue
											}
											user.CurrentOpcode = opcode
										}
									}
									appendNode(statements.NewSourceAssignmentForward(assignSt))
								}
							} else {
								if !entry.retired {
									entry.origAssigns = make([]*statements.AssignStatement, len(entry.closure))
									for i, defOp := range entry.closure {
										assignNode := storeOpToAssignNode[defOp]
										origAssign := assignNode.Statement.(*statements.AssignStatement)
										entry.origAssigns[i] = origAssign
										if origAssign.IsFirst {
											assignNode.Statement = statements.NewDeclareStatement(origAssign.LeftValue)
										} else {
											retireForwardedAssignNode(assignNode)
										}
									}
									entry.retired = true
								}
								neClone := values.NewNewExpression(entry.ne.Type())
								neClone.OriginPC, neClone.HasOriginPC = entry.ne.OriginPC, entry.ne.HasOriginPC
								neClone.ArgumentsGetter = func() string { return funcCallValue.ArgumentString(funcCtx) }
								neClone.ConstructorCall = funcCallValue
								for i, origAssign := range entry.origAssigns {
									rhsVal := origAssign.JavaValue
									if i == 0 {
										rhsVal = neClone
									}
									cloned := &statements.AssignStatement{
										LeftValue:   origAssign.LeftValue,
										JavaValue:   rhsVal,
										IsFirst:     false,
										OriginPC:    origAssign.OriginPC,
										HasOriginPC: origAssign.HasOriginPC,
									}
									if lhsRef, ok := UnpackSoltValue(origAssign.LeftValue).(*values.JavaRef); ok && lhsRef != nil {
										d.disFoldRef = append(d.disFoldRef, lhsRef)
									}
									appendNode(statements.NewSourceAssignmentForward(cloned))
								}
							}
							handled = true
						}
					}
				}
				if handled {
					break
				}
				var skip bool
				func() {
					if methodName != "<init>" {
						return
					}
					value := GetRealValue(funcCallValue.Object)
					if v, ok := value.(*values.NewExpression); ok {
						v.ArgumentsGetter = func() string { return funcCallValue.ArgumentString(funcCtx) }
						// Retain the exact invokespecial witness even for no-argument
						// constructors: allocation and initialization can both throw.
						v.ConstructorCall = funcCallValue
						skip = true
					} else if len(funcCallValue.Arguments) == 0 && !funcCtx.IsOwnClassOwner(funcCallValue.ClassName) && !funcCtx.RetainImplicitConstructorCalls && !d.HasDeferredIrreducibleControlFlow() {
						// An implicit no-argument super call is inserted by javac.
						// A this() delegation is not: it executes another constructor
						// and must retain that initialization and its effects.
						skip = true
					}
				}()
				if skip {
					// for _, argument := range append(funcCallValue.Arguments, funcCallValue.Object) {
					// 	val := values.UnpackSoltValue(argument)
					// 	println(val.String(funcCtx))
					// 	println(funcCallValue.String(funcCtx))
					// 	if v, ok := val.(*values.JavaRef); ok {
					// 		attr := d.delRefUserAttr[v.VarUid]
					// 		attr[0]++
					// 		d.delRefUserAttr[v.VarUid] = attr
					// 	}
					// }
					val := UnpackSoltValue(funcCallValue.Object)
					// println(val.String(funcCtx))
					// println(funcCallValue.String(funcCtx))
					if v, ok := val.(*values.JavaRef); ok && v != nil {
						attr := d.delRefUserAttr[v.VarUid]
						attr[0]++
						d.delRefUserAttr[v.VarUid] = attr
					}
					if refVal, ok := val.(*values.JavaRef); ok && refVal != nil {
						assignNode := refToNewExpressionAssignNode[refVal.Id]
						if assignNode != nil {
							assignSt := assignNode.Statement
							assignNode.IsDel = true

							users := d.varUserMap.GetMust(refVal)
							for _, user := range users {
								if user == nil {
									continue
								}
								user.CurrentOpcode = opcode
							}
							appendNode(statements.NewSourceAssignmentForward(assignSt.(*statements.AssignStatement)))
						}
					} else if directNew, ok := val.(*values.NewExpression); ok && directNew != nil &&
						d.stackLifetimeCopies[directNew] == nil && d.stackLifetimeCopies[funcCallValue.Object] == nil {
						stillOnStack := false
						for item := opcode.StackEntry; item != nil && item.parent != nil; item = item.parent {
							if UnpackSoltValue(item.value) == directNew || GetRealValue(item.value) == directNew {
								stillOnStack = true
								break
							}
						}
						if !stillOnStack {
							appendNode(statements.NewExpressionStatement(directNew))
						}
					}
				} else {
					appendNode(statements.NewExpressionStatement(funcCallValue))
				}
			}
		case OP_INVOKEINTERFACE:
			if len(opcode.stackProduced) == 0 {
				classInfo := d.GetMethodFromPool(int(Convert2bytesToInt(opcode.Data)))
				funcCallValue := values.NewFunctionCallExpression(nil, classInfo, classInfo.JavaType.FunctionType()) // 不push到栈中
				stampInvokeWitness(funcCallValue, values.InvokeInterface, opcode)
				n := 0
				for i := 0; i < len(funcCallValue.FuncType.ParamTypes); i++ {
					funcCallValue.Arguments = append(funcCallValue.Arguments, opcode.stackConsumed[n])
					n++
				}
				bindInvocationArguments(funcCallValue)
				funcCallValue.Object = opcode.stackConsumed[n]
				appendNode(statements.NewExpressionStatement(funcCallValue))
			}
		case OP_INVOKEVIRTUAL:
			if len(opcode.stackProduced) == 0 {
				classInfo := d.GetMethodFromPool(int(Convert2bytesToInt(opcode.Data)))
				funcCallValue := values.NewFunctionCallExpression(nil, classInfo, classInfo.JavaType.FunctionType()) // 不push到栈中
				stampInvokeWitness(funcCallValue, values.InvokeVirtual, opcode)
				n := 0
				for i := 0; i < len(funcCallValue.FuncType.ParamTypes); i++ {
					funcCallValue.Arguments = append(funcCallValue.Arguments, opcode.stackConsumed[n])
					n++
				}
				bindInvocationArguments(funcCallValue)
				funcCallValue.Object = opcode.stackConsumed[n]
				appendNode(statements.NewExpressionStatement(funcCallValue))
			}
		case OP_RETURN:
			appendNode(statements.NewReturnStatement(nil))
		case OP_LCMP, OP_DCMPG, OP_DCMPL, OP_FCMPG, OP_FCMPL:
			for _, input := range d.comparisonWordInputs[opcode] {
				appendNode(input)
			}
		case OP_IF_ACMPEQ, OP_IF_ACMPNE, OP_IF_ICMPLT, OP_IF_ICMPGE, OP_IF_ICMPGT, OP_IF_ICMPNE, OP_IF_ICMPEQ, OP_IF_ICMPLE:
			op := GetNotOp(opcode)
			rv := opcode.stackConsumed[0]
			lv := opcode.stackConsumed[1]
			st := statements.NewConditionStatement(values.NewJavaCompare(lv, rv), op)
			appendNode(st)
		case OP_IFNONNULL:
			st := statements.NewConditionStatement(values.NewJavaCompare(opcode.stackConsumed[0], values.JavaNull), EQ)
			appendNode(st)
		case OP_IFNULL:
			st := statements.NewConditionStatement(values.NewJavaCompare(opcode.stackConsumed[0], values.JavaNull), NEQ)
			appendNode(st)
		case OP_AASTORE, OP_IASTORE, OP_BASTORE, OP_CASTORE, OP_FASTORE, OP_LASTORE, OP_DASTORE, OP_SASTORE:
			value := opcode.stackConsumed[0]
			index := opcode.stackConsumed[1]
			ref := opcode.stackConsumed[2]
			member := values.NewTypedJavaArrayMember(ref, index, expectedArrayTypeForOpcode(opcode.Instr.OpCode, ref))
			member.OriginPC, member.HasOriginPC = int(opcode.CurrentOffset), true
			if opcode.Instr.OpCode == OP_BASTORE && values.IsBooleanStackNarrowing(member.Type(), value) {
				value = values.NarrowBooleanStackWord(value)
			}
			st := statements.NewArrayMemberAssignStatement(member, value)
			st.ReferenceArrayStore = opcode.Instr.OpCode == OP_AASTORE
			appendNode(st)
		case OP_IFEQ, OP_IFNE, OP_IFLE, OP_IFLT, OP_IFGT, OP_IFGE:
			op := ""
			switch opcode.Instr.OpCode {
			case OP_IFEQ:
				op = "=="
			case OP_IFNE:
				op = "!="
			case OP_IFLE:
				op = "<="
			case OP_IFLT:
				op = "<"
			case OP_IFGT:
				op = ">"
			case OP_IFGE:
				op = ">="
			}
			op = GetReverseOp(op)
			v := opcode.stackConsumed[0]
			if v == nil {
				// Stack consumed value is nil (incomplete simulation for this path).
				// Skip this opcode rather than panicking — the method may still produce
				// partial output for other opcodes.
				return nil
			}
			cmp, ok := v.(*values.JavaCompare)
			if ok {
				st := statements.NewConditionStatement(cmp, op)
				appendNode(st)
			} else {
				st := statements.NewConditionStatement(values.NewJavaCompare(v, values.NewJavaLiteral(0, types.NewJavaPrimer(types.JavaInteger))), op)
				appendNode(st)
			}
		case OP_JSR, OP_JSR_W:
			// No-op if JSR inliner bailed (see CalcOpcodeStackInfo handler).
		case OP_RET:
			// No-op if JSR inliner bailed.
		case OP_GOTO, OP_GOTO_W:
			if d.effectfulStackPhiEdges[opcode] != nil {
				break
			}
			if assign := protectedEdges[opcode]; assign != nil {
				appendNode(assign)
				break
			}
			st := statements.NewGOTOStatement()
			appendNode(st)
		case OP_ATHROW:
			val := opcode.stackConsumed[0]
			throw := statements.NewThrowStatement(val)
			appendNode(throw)
		case OP_IRETURN, OP_ARETURN, OP_LRETURN, OP_DRETURN, OP_FRETURN:
			v := opcode.stackConsumed[0]
			if snapshot := monitorReturns[opcode]; snapshot != nil {
				v = snapshot
			}
			resetReturnValueTypeSafe(v, funcCtx)
			appendNode(statements.NewReturnStatement(v))
		case OP_GETFIELD:
		case OP_GETSTATIC:
		case OP_PUTSTATIC:
			if !opcode.SelfOpFolded {
				index := Convert2bytesToInt(opcode.Data)
				staticVal := d.constantPoolGetter(int(index))
				value := opcode.stackConsumed[0]
				var targetType types.JavaType
				if cm, ok := staticVal.(*values.JavaClassMember); ok && cm != nil {
					targetType = cm.JavaType
				} else if staticVal != nil {
					targetType = staticVal.Type()
				}
				if values.IsBooleanStackNarrowing(targetType, value) && d.localWebHasNumericConsumer(opcode, value) {
					appendNode(statements.NewAssignStatementPreserveSourceType(staticVal, value, false))
				} else {
					appendNode(statements.NewAssignStatement(staticVal, value, false))
				}
			}
		case OP_PUTFIELD:
			if !opcode.SelfOpFolded {
				index := Convert2bytesToInt(opcode.Data)
				staticVal := d.constantPoolGetter(int(index))
				value := opcode.stackConsumed[0]
				cm, _ := staticVal.(*values.JavaClassMember)
				field := values.NewRefMember(opcode.stackConsumed[1], staticVal.(*values.JavaClassMember).Member, staticVal.(*values.JavaClassMember).JavaType)
				field.MarkOriginalFieldWrite(cm, int(opcode.CurrentOffset))
				if cm != nil {
				}
				var assignSt *statements.AssignStatement
				if values.IsBooleanStackNarrowing(field.Type(), value) && d.localWebHasNumericConsumer(opcode, value) {
					assignSt = statements.NewAssignStatementPreserveSourceType(field, value, false)
				} else {
					assignSt = statements.NewAssignStatement(field, value, false)
				}
				appendNode(assignSt)
			}
		case OP_DUP, OP_DUP_X1, OP_DUP_X2, OP_DUP2, OP_DUP2_X1, OP_DUP2_X2:
			if opcode.LocalUpdateDupFolded {
				break
			}
			refInfos := d.opcodeIdToRef[opcode]
			convertedVals := d.dupConvertedRefValue[opcode]
			for i, refInfo := range refInfos {
				// Prefer the value checkAndConvertRef actually converted; stackConsumed[i] is only
				// aligned when the converted operand sat on top of the consume order. For a compound
				// store on a FIELD array (`this.f[i] op= v`) the dup2 pops the index before the
				// array reference, so stackConsumed[0] is the index and using it would emit
				// `int t = i; t[i] = ...`. The recorded value is the true array reference.
				var value values.JavaValue
				if i < len(convertedVals) {
					value = convertedVals[i]
				} else {
					value = opcode.stackConsumed[i]
				}
				ref := refInfo[0].(*values.JavaRef)
				// This temporary only carried the old value of a folded field/static
				// post-increment/decrement; its `x++` / `x--` expression already embeds the
				// field reference, so emitting the assignment would be both redundant and a
				// branch side-effect that breaks structuring.
				if d.selfOpFoldedRefs[ref.VarUid] {
					continue
				}
				isFirst := refInfo[1].(bool)
				assignSt := statements.NewAssignStatement(ref, value, isFirst)
				appendNode(assignSt)
			}
			//for i, value := range opcode.stackConsumed {
			//	appendNode(statements.NewAssignStatement(opcode.stackProduced[i], value, true))
			//}
		case OP_MONITORENTER:
			v := opcode.stackConsumed[0]
			st := statements.NewMiddleStatement("monitor_enter", v)
			if owner, known := monitorOwners[opcode]; known {
				st = statements.NewOriginalMonitorStatement("monitor_enter", v, int(opcode.CurrentOffset), owner)
			}
			appendNode(st)
		case OP_MONITOREXIT:
			st := statements.NewMiddleStatement("monitor_exit", nil)
			if owner, known := monitorOwners[opcode]; known {
				st = statements.NewOriginalMonitorStatement("monitor_exit", nil, int(opcode.CurrentOffset), owner)
			}
			appendNode(st)
		case OP_NOP:
			if opcode.IsTryCatchParent {
				// This NOP owns exception-table edges. Retain its structural
				// node even though it has no JVM value or execution effect.
				appendNode(statements.NewSourceAnchorStatement())
			}
			return nil
		case OP_POP:
			// A discarded value can appear as a Java statement only when its expression form permits it.
			if st := d.materializeDiscardedValue(opcode, opcode.stackConsumed[0]); st != nil {
				appendNode(st)
			} else if keepDiscardedStackValue(opcode.stackConsumed[0]) {
				appendNode(statements.NewExpressionStatement(opcode.stackConsumed[0]))
			}
		case OP_POP2:
			for _, value := range opcode.stackConsumed {
				if st := d.materializeDiscardedValue(opcode, value); st != nil {
					appendNode(st)
				} else if keepDiscardedStackValue(value) {
					appendNode(statements.NewExpressionStatement(value))
				}
			}
		case OP_TABLESWITCH, OP_LOOKUPSWITCH:
			// SwitchJmpCase maps each real case value to the ABSOLUTE bytecode
			// offset of its body. javac lays case bodies out in source order at increasing offsets
			// and fall-through follows that physical layout, so the switch rewriter needs the offset
			// (not the value, and not the graph-traversal Node.Id which is unreliable) to emit cases
			// in their true physical order and preserve descending fall-through (Bug G).
			switchStatement := statements.NewMiddleStatement(statements.MiddleSwitch, []any{opcode.SwitchJmpCase1, opcode.stackConsumed[0], opcode.SwitchJmpCase, statements.SwitchDefault{Index: opcode.SwitchDefaultIndex, Offset: opcode.SwitchDefaultOffset}})
			appendNode(switchStatement)
		case OP_IINC:
			// Folded into a post-increment/decrement expression left on the operand stack
			// (`a[i++] = v`, `int j = i++`, `return i++`): the side effect now rides inside the
			// consuming expression, so emitting the standalone statement here would double-apply
			// and mis-order the increment (the historical `i++; a[i] = v` semantic bug).
			if opcode.IincFoldedToPostOp || opcode.IincFoldedToPreOp {
				return nil
			}
			// The iinc increment is a SIGNED constant. Reading it unsigned turns `i--`
			// (iinc i, -1 => byte 0xFF) into `i + 255`, and because the renderer prints any
			// INC op as `i++` it silently became `i++`, inverting every descending loop.
			// Sign-extend (int8 / int16) and pick the faithful form: ++ / -- / += k / -= k.
			var inc int
			if opcode.IsWide {
				inc = int(int16(Convert2bytesToInt(opcode.Data[2:])))
			} else {
				inc = int(int8(opcode.Data[1]))
			}
			ref := opcode.Ref
			intType := types.NewJavaPrimer(types.JavaInteger)
			switch {
			case inc == 1:
				appendNode(values.NewBinaryExpression(ref, values.NewJavaLiteral(1, intType), INC, ref.Type()))
			case inc == -1:
				appendNode(values.NewBinaryExpression(ref, values.NewJavaLiteral(1, intType), values.DEC, ref.Type()))
			case inc >= 0:
				appendNode(statements.NewAssignStatement(ref, values.NewBinaryExpression(ref, values.NewJavaLiteral(inc, intType), ADD, ref.Type()), false))
			default:
				appendNode(statements.NewAssignStatement(ref, values.NewBinaryExpression(ref, values.NewJavaLiteral(-inc, intType), SUB, ref.Type()), false))
			}
			if in := d.StructuringInput(); in != nil && in.PerSite {
				web := d.ActiveSSA.StoreWebByPC[opcode.CurrentOffset]
				if in.MoveWebs[web] {
					dst, _ := d.perSiteWebRef(nil, web, intType)
					if dst != nil && dst != ref {
						appendNode(statements.NewAssignStatement(dst, ref, false))
					}
				}
			}
		case OP_END:
			endNode := statements.NewMiddleStatement("end", nil)
			appendNode(endNode)
		case OP_START:
			endNode := statements.NewMiddleStatement("start", nil)
			appendNode(endNode)
		default:
			return nil
		}
		return nil
	}

	runCode = func(startNode *OpCode) error {
		return d.walkOpCodes(startNode, func(node *OpCode) ([]*OpCode, error) {
			err := parseOpcode(node)
			if err != nil {
				return nil, err
			}
			return node.Target, nil
		})
	}
	err = runCode(d.opCodes[0])
	if err != nil {
		return err
	}
	if input := d.StructuringInput(); input != nil {
		if input.PerSite {
			return d.projectDispatchOperations(nodes)
		}
		if err := d.verifyDispatchAllocations(nil); err != nil {
			return err
		}
	}
	// generate to statement
	sort.SliceStable(nodes, func(i, j int) bool {
		return nodes[i].Id < nodes[j].Id
	})

	idToNode := make(map[int]*Node, len(nodes))
	for _, node := range nodes {
		idToNode[node.Id] = node
	}
	getStatementNextIdByOpcodeId := func(id int) int {
		if v, ok := idToNode[id]; ok {
			return v.Id
		}
		idx := sort.Search(len(nodes), func(i int) bool {
			return nodes[i].Id > id
		})
		if idx >= len(nodes) || idx < 0 {
			return -1
		}
		return nodes[idx].Id
	}
	idToOpcode := map[int]*OpCode{}
	for _, opcode := range d.opCodes {
		idToOpcode[opcode.Id] = opcode
	}
	for _, node := range nodes {
		node := node
		opcode := idToOpcode[node.Id]

		var getTarget func(code *OpCode) []*OpCode
		getTarget = func(code *OpCode) []*OpCode {
			targetList := []*OpCode{}
			if code == nil {
				return nil
			}
			for _, target := range code.Target {
				if target.IsCustom {
					targetList = append(targetList, getTarget(target)...)
				} else {
					targetList = append(targetList, target)
				}
			}
			return targetList
		}
		for _, code := range getTarget(opcode) {
			id := getStatementNextIdByOpcodeId(code.Id)
			if id == -1 {
				continue
			}
			node.Next = append(node.Next, idToNode[id])
			if opcode.Jmp == code.Id {
				node.JmpNode = idToNode[id]
			}
			idToNode[id].Source = append(idToNode[id].Source, node)
		}
		if opcode.Instr.OpCode == OP_TABLESWITCH || opcode.Instr.OpCode == OP_LOOKUPSWITCH {
			node.SwitchCases = omap.NewEmptyOrderedMap[int, *Node]()
			node.SwitchJumpOnlyCases = map[int]bool{}
			opcode.SwitchJmpCase1.ForEach(func(key, index int) bool {
				if index >= 0 && index < len(node.Next) {
					node.SwitchCases.Set(key, node.Next[index])
				}
				if index >= 0 && index < len(opcode.Target) {
					entry := opcode.Target[index]
					if entry != nil && entry.Instr != nil && (entry.Instr.OpCode == OP_GOTO || entry.Instr.OpCode == OP_GOTO_W) {
						node.SwitchJumpOnlyCases[key] = true
					}
				}
				return true
			})
			if opcode.SwitchDefaultIndex >= 0 && opcode.SwitchDefaultIndex < len(node.Next) {
				node.SwitchDefault = node.Next[opcode.SwitchDefaultIndex]
			}
			if opcode.SwitchDefaultIndex >= 0 && opcode.SwitchDefaultIndex < len(opcode.Target) {
				entry := opcode.Target[opcode.SwitchDefaultIndex]
				if entry != nil && entry.Instr != nil && (entry.Instr.OpCode == OP_GOTO || entry.Instr.OpCode == OP_GOTO_W) {
					node.SwitchJumpOnlyDefault = true
				}
			}
		}

		// Pin the condition's true-branch by node identity at build time. A two-way conditional jump
		// builds node.Next as [falseBranch, trueBranch] (opcode.Target order: the FALSE/jump-or-fall
		// edge first per the javac branch sense already baked into the condition), so Next[1] is the
		// true branch here. Later passes rebuild/reorder the node graph; when they swap node.Next the
		// position-based trueIndex in RemoveGotoStatement would silently pick the wrong branch (the
		// Md5Crypt "salt ignored" / inverted ifnonnull family). Recording JmpNode lets RemoveGoto
		// recover the true branch by identity. This is a strict no-op when the order is preserved
		// (Next[0] != JmpNode keeps trueIndex=1) and degrades to the legacy fallback if the captured
		// node is later replaced rather than merely reordered, so it cannot regress working cases.
		switch opcode.Instr.OpCode {
		case OP_IFEQ, OP_IFNE, OP_IFLE, OP_IFLT, OP_IFGT, OP_IFGE,
			OP_IF_ACMPEQ, OP_IF_ACMPNE, OP_IF_ICMPLT, OP_IF_ICMPGE,
			OP_IF_ICMPGT, OP_IF_ICMPNE, OP_IF_ICMPEQ, OP_IF_ICMPLE,
			OP_IFNONNULL, OP_IFNULL:
			if node.JmpNode == nil && len(node.Next) >= 2 {
				node.JmpNode = node.Next[1]
			}
		}
	}

	d.normalizeSameSuccessorConditions(nodes, idToOpcode)

	// Splice each materialization of a multi-value DUP into the statement graph to retain both the index and the array reference.

	idGroups := map[int][]*Node{}
	groupOrder := []int{}
	for _, n := range nodes {
		if _, seen := idGroups[n.Id]; !seen {
			groupOrder = append(groupOrder, n.Id)
		}
		idGroups[n.Id] = append(idGroups[n.Id], n)
	}
	for _, id := range groupOrder {
		group := idGroups[id]
		if len(group) < 2 {
			continue
		}
		op := idToOpcode[id]
		if op == nil || op.Instr == nil {
			continue
		}
		switch op.Instr.OpCode {
		case OP_DUP, OP_DUP_X1, OP_DUP_X2, OP_DUP2, OP_DUP2_X1, OP_DUP2_X2, OP_INVOKEDYNAMIC, OP_LCMP, OP_FCMPL, OP_FCMPG, OP_DCMPL, OP_DCMPG, OP_INVOKESPECIAL:
		default:
			// An edge-materialized phi is emitted after this opcode's
			// own statement. Preserve both in their original order, e.g.
			// CHECKCAST's definition followed by the incoming assignment.
			if d.effectfulStackPhiEdges[op] == nil && d.carriedPrimitivePhiSeeds[op] == nil && monitorSnapshots[op].Ref == nil {
				continue
			}
		}
		primary := idToNode[id]
		if primary == nil {
			continue
		}
		// Chain = every emitted node except the primary, in emission order, then the primary last.
		chain := make([]*Node, 0, len(group))
		for _, n := range group {
			if n != primary {
				chain = append(chain, n)
			}
		}
		chain = append(chain, primary)
		// Only splice plain temp assignments (plus forwarded assignments at
		// OP_INVOKESPECIAL); bail on anything else to avoid reshaping
		// control-flow nodes.
		allAssign := true
		for _, n := range chain {
			if _, ok := n.Statement.(*statements.AssignStatement); ok {
				continue
			}
			if op.Instr.OpCode == OP_INVOKESPECIAL {
				if cs, ok := n.Statement.(*statements.CustomStatement); ok {
					if _, isFwd := cs.SourceAssignmentForward(); isFwd {
						continue
					}
				}
			}
			allAssign = false
			break
		}
		if !allAssign && !d.carriedPrimitiveSourceChain(chain, primary, op) && !originalMonitorSnapshotChain(chain, primary, idToOpcode[primary.Id], monitorOwners, monitorSnapshots) {
			continue
		}
		// Detach the orphan nodes from whatever the wiring loop hooked them to.
		for _, n := range chain[:len(chain)-1] {
			n.RemoveAllNext()
			n.RemoveAllSource()
		}
		// Redirect the primary's predecessors to the head of the chain, preserving edge order.
		head := chain[0]
		for _, pred := range slices.Clone(primary.Source) {
			pred.ReplaceNext(primary, head)
			if pred.JmpNode == primary {
				pred.JmpNode = head
			}
			primary.RemoveSource(pred)
			head.AddSource(pred)
		}
		// Link the chain head -> ... -> primary (primary keeps its existing successors).
		for i := 0; i+1 < len(chain); i++ {
			chain[i].AddNext(chain[i+1])
		}
	}

	for conditionId, toNodeId := range conditionOpToAssignNode {
		conditionId = getStatementNextIdByOpcodeId(conditionId)
		toNodeId = getStatementNextIdByOpcodeId(toNodeId)
		idToNode[toNodeId].SourceConditionNode = idToNode[conditionId]
	}
	d.RootNode = nodes[0]
	d.inlinePrivateDelegationBranchArray(idToOpcode)
	allowArrayEffects := func(first, last *Node) bool {
		a, b := idToOpcode[first.Id], idToOpcode[last.Id]
		if a == nil || b == nil || a.CurrentOffset > b.CurrentOffset {
			return false
		}
		for _, h := range d.ExceptionTable {
			if a.CurrentOffset < h.EndPc && b.CurrentOffset >= h.StartPc {
				return d.privateArrayFillUnobservable(first, last, a, b)
			}
		}
		return true
	}
	MiscRewriter(d.RootNode, d.delRefUserAttr, allowArrayEffects)
	arrayUses := d.arrayRefUses()
	for d.inlineNestedArrayInitializers(idToOpcode, arrayUses) {
		MiscRewriter(d.RootNode, d.delRefUserAttr, allowArrayEffects)
	}
	d.inlinePrivateArrayReceiverReads(idToOpcode)
	d.inlineBranchArrayLeaves()
	d.inlineBranchConstructorArrays()
	// A private conditional array arm may first need its own completed
	// initializer folded into a constructor operand. Revisit the outer
	// delegation packet only after those independently proved leaves are
	// attached; the same original store/consumer/exception proofs still gate
	// this transfer. Each phase runs once, without a speculative rewrite loop.
	d.inlinePrivateDelegationBranchArray(idToOpcode)
	d.recoverGenericArrayDeclarations(idToOpcode)
	uidToPairs := omap.NewEmptyOrderedMap[string, []*VarFoldRule]()
	uidToRef := map[string]*values.JavaRef{}
	WalkGraph[*Node](d.RootNode, func(node *Node) ([]*Node, error) {
		if v, ok := node.Statement.(*statements.ConditionStatement); ok && v.Neg {
			node.Next[0], node.Next[1] = node.Next[1], node.Next[0]
		}
		if node.IsDel {
			sources := slices.Clone(node.Source)
			next := slices.Clone(node.Next)
			if len(next) == 1 {
				for _, source := range sources {
					source.ReplaceSwitchTarget(node, next[0])
				}
			}
			node.RemoveAllSource()
			node.RemoveAllNext()
			for _, source := range sources {
				for _, n := range next {
					n.AddSource(source)
				}
			}
			return next, nil
		}
		return node.Next, nil
	})
	idToNode = map[int]*Node{}
	nodes = []*Node{}
	WalkGraph[*Node](d.RootNode, func(node *Node) ([]*Node, error) {
		nodes = append(nodes, node)
		idToNode[node.Id] = node
		return node.Next, nil
	})
	sort.SliceStable(nodes, func(i, j int) bool {
		return nodes[i].Id < nodes[j].Id
	})
	// A typed-nil *JavaRef can end up as a varUserMap key when loadVarBySlot loads an
	// uninitialized local slot (GetVar returns nil). The variable-fold walker below
	// dereferences ref.VarUid / ref.Val, which would panic and crash the whole decompile.
	// This indicates an upstream stack-simulation gap on a malformed/complex CFG; surface it as an
	// ordinary error so the method degrades to a tagged stub (the same end state as the old panic,
	// but reached cleanly without a Go panic that the recover net has to catch).
	if _, hasNil := d.varUserMap.Get(nil); hasNil {
		return errors.New("variable-fold: nil ref key in varUserMap (uninitialized local slot)")
	}
	d.varUserMap.ForEach(func(ref *values.JavaRef, pairs []*VarFoldRule) bool {
		uidToPairs.Set(ref.VarUid, append(uidToPairs.GetMust(ref.VarUid), pairs...))
		uidToRef[ref.VarUid] = ref
		return true
	})
	disRefUid := lo.Map(d.disFoldRef, func(item *values.JavaRef, index int) string {
		return item.VarUid
	})
	// Fold one definition at a time. A copy's RHS is a local read, not the
	// initializer of that local. Following JavaRef.Val transitively duplicates
	// calls/allocations and loses intervening writes to the object. Keep the
	// original SlotValue as well: its registered replacement callback must
	// remain live if the source's own single-use fold runs later.
	uidToPairs.ForEach(func(uid string, pairs []*VarFoldRule) bool {
		ref := uidToRef[uid]
		val := foldDefinitionValue(ref)
		// An unproved declaration conversion retains its explicit store.
		if val == ref {
			return true
		}
		attr := d.delRefUserAttr[ref.VarUid]
		if slices.Contains(disRefUid, ref.VarUid) {
			d.tracef("var-fold", "skip disabled ref=%s pairs=%d", traceRef(ref, d.FunctionContext), len(pairs))
			return true
		}
		if d.traceEnabled("var-fold") {
			pairOffsets := make([]string, 0, len(pairs))
			for _, pair := range pairs {
				offset := -1
				opName := "<nil>"
				userNext := false
				if pair != nil && pair.CurrentOpcode != nil {
					offset = int(pair.CurrentOpcode.CurrentOffset)
					opName = pair.CurrentOpcode.Instr.Name
					userNext = pair.UserIsNextOpcode
				}
				pairOffsets = append(pairOffsets, fmt.Sprintf("%d:%s:next=%v", offset, opName, userNext))
			}
			d.tracef("var-fold", "candidate ref=%s val=%s pairs=%d attr=%v pairOffsets=[%s]",
				traceRef(ref, d.FunctionContext), traceValue(val, d.FunctionContext), len(pairs), attr, strings.Join(pairOffsets, ","))
		}

		func() {
			if len(pairs) != 2 {
				return
			}
			// A newly created array (new T[...]) assigned through javac's dup idiom must not go through
			// the chained-assignment dup-collapse: that path assumes the duplicated value feeds two
			// plain assignment statements (a = b = expr) and, for an array whose element stores are
			// later folded into an initializer, it drops the array's own declaration, leaving the
			// local undefined. Let it fall through to the normal single-use fold instead.
			if ne, ok := val.(*values.NewExpression); ok && ne.IsArray() {
				return
			}
			isDup := pairs[0].CurrentOpcode.Instr.OpCode == OP_DUP && pairs[1].CurrentOpcode.Instr.OpCode == OP_DUP
			isSameCode := pairs[0].CurrentOpcode.Id == pairs[1].CurrentOpcode.Id
			if !isDup || !isSameCode {
				return
			}
			nodeId := getStatementNextIdByOpcodeId(pairs[0].CurrentOpcode.Id)
			currentNode := idToNode[nodeId]
			if currentNode == nil {
				return
			}
			v, ok := currentNode.Statement.(*statements.AssignStatement)
			if !ok || v == nil || v.LeftValue == nil {
				return
			}
			dupRef, ok := v.LeftValue.(*values.JavaRef)
			if !ok {
				return
			}

			if len(currentNode.Next) != 1 || currentNode.Next[0] == nil {
				return
			}
			nextNode := currentNode.Next[0]
			nextAssign, ok := nextNode.Statement.(*statements.AssignStatement)
			if !ok || nextAssign == nil || nextAssign.LeftValue == nil {
				return
			}
			rightRef, ok := UnpackSoltValue(nextAssign.JavaValue).(*values.JavaRef)
			if !ok {
				return
			}
			if dupRef.VarUid != ref.VarUid || rightRef.VarUid != ref.VarUid {
				return
			}
			// Statement lookup can skip intervening expressions. A reference
			// store followed by an integer/boolean consumer is not `a = b = v`.
			// Do not redirect that consumer's assignment to the reference slot.
			if val == nil {
				return
			}
			sourceType, leftType, targetType := val.Type(), v.LeftValue.Type(), nextAssign.LeftValue.Type()
			if sourceType == nil || leftType == nil || targetType == nil {
				return
			}
			_, sourcePrimitive := sourceType.RawType().(*types.JavaPrimer)
			_, targetPrimitive := targetType.RawType().(*types.JavaPrimer)
			if sourcePrimitive != targetPrimitive {
				return
			}
			// JVM DUP duplicates the producer's value, not an assignment's
			// converted source type. Collapsing Sub a=v; Base b=v into
			// a=(b=v) changes the RHS to Base and loses the shared Sub value.
			// Preserve the separate stores when their declaration views differ.
			if !reflect.DeepEqual(leftType.RawType(), targetType.RawType()) {
				return
			}
			if len(nextNode.Next) != 1 {
				return
			}
			if len(currentNode.Source) != 1 {
				return
			}
			currentNodeSource := currentNode.Source[0]
			nnext := nextNode.Next[0]
			// Chained-assignment dup-collapse (`tmp; a = tmp; b = tmp` -> `b = (a = expr)`) is only
			// safe when the inlined target slot is not read again. It is the correct rendering for a
			// terminal chain such as `int b = a = 1;` (ContinuousAssign) and for the assignment-in-
			// ternary idiom `(cond ? (x = a) : (x = b)).foo()`. But for a plain sequential chain whose
			// values ARE consumed (`a = b = 7; return a*10 + b;`, or any `a = b = c = expr` whose
			// locals are read), the later single-use fold re-injects the `a = expr` CustomValue into
			// the use site and the local loses its real declaration, so the dumper synthesizes a bogus
			// `Object a = null` and emits non-recompilable `(Object a = 7) * 10` (and, for deeper
			// chains, a phantom loop). Distinguish the buggy case with two signals:
			//   1. naLeft (nextAssign.LeftValue) appears in uidToRef, i.e. it has fold-eligible
			//      downstream reads -- this separates `two/three` (reads) from `ContinuousAssign`
			//      (no reads, naLeft absent).
			//   2. currentNodeSource is a linear value producer, not a branch. The ternary idiom's
			//      stores sit under a ConditionStatement; a real sequential chain flows from a plain
			//      MiddleStatement -- this separates `two/three` from the ternary.
			// When both hold, skip the collapse and let the normal single-use folds reduce the chain
			// to the natural, compilable `T t = expr; ... t ... t ...` shape (every chained local
			// equals the same value, so folding their single-use reads into the shared temp is
			// value-faithful).=1.

			if naLeft, ok := nextAssign.LeftValue.(*values.JavaRef); ok {
				_, naReadDownstream := uidToRef[naLeft.VarUid]
				_, srcIsCondition := currentNodeSource.Statement.(*statements.ConditionStatement)
				if naReadDownstream && !srcIsCondition {
					d.tracef("var-fold", "skip dup-collapse (sequential chained slot read downstream) ref=%s naLeft=%s",
						traceRef(ref, d.FunctionContext), naLeft.VarUid)
					return
				}
			}

			if !d.canInlineValue(val, currentNode, nextNode, idToOpcode, ref, idToOpcode[currentNode.Id]) {
				return
			}
			currentNode.RemoveNext(nextNode)
			nextNode.RemoveNext(nnext)
			currentNode.AddNext(nnext)
			currentNodeSource.ReplaceSwitchTarget(currentNode, nnext)
			if currentNodeSource.JmpNode == currentNode {
				currentNodeSource.JmpNode = nnext
			}
			if currentNodeSource.HideNext == currentNode {
				currentNodeSource.HideNext = nnext
			}
			currentNodeSource.RemoveNext(currentNode)
			currentNodeSource.AddNext(nnext)

			d.tracef("var-fold", "dup-collapse ref=%s currentNode=%d nextNode=%d", traceRef(ref, d.FunctionContext), currentNode.Id, nextNode.Id)
			assignment := &values.AssignmentExpression{
				Target: nextAssign.LeftValue, Value: val,
				OriginPC: nextAssign.OriginPC, HasOriginPC: nextAssign.HasOriginPC,
				Render: func(ctx *class_context.ClassContext) string {
					return statements.NewAssignStatement(nextAssign.LeftValue, val, false).String(ctx)
				},
			}
			if field, ok := nextAssign.LeftValue.(*values.RefMember); ok && nextAssign.HasOriginPC {
				store := d.opcodeAtOffset(nextAssign.OriginPC)
				if store != nil && !store.IsCustom && store.Instr != nil && store.Instr.OpCode == OP_PUTFIELD && len(store.Data) == 2 {
					if member, ok := d.constantPoolGetter(int(Convert2bytesToInt(store.Data))).(*values.JavaClassMember); ok {
						assignment = values.NewOriginalFieldAssignmentExpression(field, val, member, nextAssign.OriginPC, assignment.Render)
					}
				}
			}
			pairs[1].Replace(assignment)

		}()
		if len(pairs)-attr[0] == 1 {
			// A bare array allocation (new T[n], no inline initializer) whose elements are populated
			// by separate a[i]=... stores must NOT be folded into its single load. Folding splices
			// only the `new T[n]` expression into the use (e.g. a foreach's `arr$ = dpairs` copy,
			// bytecode aload;astore), dropping every element store and yielding an empty array - a
			// silent NPE at run time. An array WITH an inline initializer (new T[]{...}) carries its
			// elements in the expression itself, so folding it stays correct and is left enabled.
			if ne, ok := val.(*values.NewExpression); ok && ne.IsArray() && len(ne.Initializer) == 0 {
				d.tracef("var-fold", "skip bare-array-alloc ref=%s val=%s", traceRef(ref, d.FunctionContext), traceValue(val, d.FunctionContext))
				return true
			}
			pair := pairs[0]
			if array, ok := values.UnpackSoltValue(val).(*values.NewExpression); ok && array.IsArray() && attr[0] > 0 {
				// Array folding removed its element stores, but their old load
				// callbacks still exist in pairs. Replacing one of those dead
				// reads and deleting the declaration loses the live array.
				pair = soleArrayUseAfterInitializer(array, pairs)
				if pair == nil {
					return true
				}
			}
			soleLoad := pair.CurrentOpcode
			if soleLoad != nil && soleLoad.Instr != nil && !isLocalLoadOpcode(soleLoad.Instr.OpCode) {
				if found := d.findLoadByRef(ref); found != nil {
					soleLoad = found
				}
			}
			if d.ActiveSSA != nil && soleLoad != nil {
				if d.ActiveSSA.LoadReadsPhi[soleLoad.CurrentOffset] {
					return true
				}
				if storeOp := d.refToCreatingStore[ref]; storeOp != nil && values.InspectAccess(val).Effects != 0 {
					loadCov := d.handlersAt(soleLoad)
					if !sameHandlerCoverage(d.handlersAt(storeOp), loadCov) || !d.valueMatchesHandlerCoverage(val, loadCov) {
						return true
					}
				}
			}
			var sourceNode, node *Node
			if pair.UserIsNextOpcode {
				if len(pair.CurrentOpcode.Target) != 1 {
					return true
				}
				opCodeId := pair.CurrentOpcode.Target[0].Id
				nodeId := getStatementNextIdByOpcodeId(opCodeId)
				node = idToNode[nodeId]
				sourceNode = idToNode[getStatementNextIdByOpcodeId(pair.CurrentOpcode.Id)]
			} else {
				opCodeId := pair.CurrentOpcode.Id
				node = idToNode[getStatementNextIdByOpcodeId(opCodeId)]
				if len(node.Source) == 1 && len(node.Source[0].Next) == 1 {
					if v, ok := node.Source[0].Statement.(*statements.AssignStatement); ok && UnpackSoltValue(v.LeftValue) == ref {
						sourceNode = node.Source[0]
					}
				}
			}
			// Bug T (side-effect reorder): val may carry an embedded assignment to a local, e.g. a
			// ternary whose arms store to a slot (`(cond) ? (x = a) : (x = b)`), baked into a
			// typed assignment expression. Folding such a value into a use site that ALSO
			// references the assigned local reorders the store relative to that read: the canonical
			// `int y = (cond)?(x=a):(x=b); return x + y;` becomes `return x + ((cond)?(x=a):(x=b))`,
			// which evaluates the left `x` BEFORE the store and yields the pre-store value. Keep y as
			// an explicit local in that case so the store still happens first. Conservative (may keep
			// a temp where the read is actually after the use, which is harmless) and rare (only fires
			// when a folded value embeds a local update, or its dependencies are opaque).
			if node != nil && d.foldReordersSideEffect(val, node, ref) {
				d.tracef("var-fold", "skip single-use-fold (side-effect reorder) ref=%s val=%s",
					traceRef(ref, d.FunctionContext), traceValue(val, d.FunctionContext))
				return true
			}
			if sourceNode != nil && node != nil {
				var storeOp *OpCode
				if assignStmt, ok := sourceNode.Statement.(*statements.AssignStatement); ok && assignStmt != nil && assignStmt.HasOriginPC {
					storeOp = d.opcodeAtOffset(assignStmt.OriginPC)
				}
				if storeOp == nil {
					storeOp = idToOpcode[sourceNode.Id]
				}
				if storeOp == nil || storeOp.Instr == nil || !isLocalStoreOpcode(storeOp.Instr.OpCode) {
					storeOp = d.refToCreatingStore[ref]
				}
				if storeOp != nil && storeOp.Instr != nil && isLocalStoreOpcode(storeOp.Instr.OpCode) {
					var arrayVal *values.NewExpression
					if arr, ok := values.UnpackSoltValue(val).(*values.NewExpression); ok && arr.IsArray() {
						arrayVal = arr
					}
					if d.singleUseStoreReachesOtherLoad(storeOp, soleLoad, GetStoreIdx(storeOp), arrayVal) {
						d.tracef("var-fold", "skip single-use-fold (live across branch) ref=%s storePC=%d usePC=%d",
							traceRef(ref, d.FunctionContext), storeOp.CurrentOffset, pair.CurrentOpcode.CurrentOffset)
						return true
					}
				}
			}
			if !d.canInlineValue(val, sourceNode, node, idToOpcode, ref, pair.CurrentOpcode) {
				sourceNodeID, targetNodeID := -1, -1
				sourceKind, targetKind, targetOpName := "<nil>", "<nil>", "<nil>"
				targetPC := -1
				if sourceNode != nil {
					sourceNodeID, sourceKind = sourceNode.Id, fmt.Sprintf("%T", sourceNode.Statement)
				}
				if node != nil {
					targetNodeID, targetKind = node.Id, fmt.Sprintf("%T", node.Statement)
					if op := idToOpcode[node.Id]; op != nil && op.Instr != nil {
						targetPC, targetOpName = int(op.CurrentOffset), op.Instr.Name
					}
				}
				d.tracef("var-fold", "single-use-fold blocked sourceNode=%d/%s targetNode=%d/%s targetPC=%d/%s originPC=%d originOp=%s ref=%s value=%s", sourceNodeID, sourceKind, targetNodeID, targetKind, targetPC, targetOpName, pair.CurrentOpcode.CurrentOffset, pair.CurrentOpcode.Instr.Name, traceRef(ref, d.FunctionContext), traceValue(val, d.FunctionContext))
				return true
			}
			rewriteIsOk := false
			if sourceNode != nil && node != nil {
				assignNode := sourceNode
				beforeNodes := slices.Clone(assignNode.Source)
				assignNode.RemoveAllNext()
				for _, beforeNode := range beforeNodes {
					if beforeNode == nil {
						continue
					}
					// Bug M (early-return guard branch swap): when the folded local store sits on one
					// branch of an if-guard whose OTHER branch is a terminal `return`, the old
					// RemoveNext + AddNext(append) pushed the rewired successor to the end of the
					// condition's Next, reversing its [falseBranch, trueBranch] order. Because
					// if-opcodes never populate JmpNode (opcode.Jmp stays 0), the TrueNode/FalseNode
					// wiring depends purely on that order, so the then/else bodies got swapped
					// (`if (extIndex == -1) { ...folder logic... } else { return path; }`). We replace
					// the slot in place to preserve the order. This is scoped to the early-return-guard
					// shape (sibling branch is a bare `return`) so loop back-edge rewiring, which relies
					// on the historical append order for do-while normalization, is left untouched.
					if isEarlyReturnGuardFold(beforeNode, assignNode, node) {
						beforeNode.ReplaceNextSliceKeepOrder(assignNode, []*Node{node})
					} else {
						beforeNode.ReplaceSwitchTarget(assignNode, node)
						if beforeNode.JmpNode == assignNode {
							beforeNode.JmpNode = node
						}
						if beforeNode.HideNext == assignNode {
							beforeNode.HideNext = node
						}
						beforeNode.RemoveNext(assignNode)
						beforeNode.AddNext(node)
					}
				}
				// canInlineValue above owns evaluation/exception safety. Preserve
				// the consumer's separate original STORE receipt when its entire
				// RHS is this exact temporary, before replacing that operand.
				if target, ok := node.Statement.(*statements.AssignStatement); ok {
					if definition, ok := assignNode.Statement.(*statements.AssignStatement); ok {
						target.ProjectOriginalLocalStoreInline(definition, ref, val)
					}
				}
				ref.Id.Delete()
				pair.Replace(val)
				node.SourceConditionNode = assignNode.SourceConditionNode
				rewriteIsOk = true
				d.tracef("var-fold", "single-use-fold ref=%s useOffset=%d sourceNode=%d targetNode=%d val=%s",
					traceRef(ref, d.FunctionContext), pair.CurrentOpcode.CurrentOffset, assignNode.Id, node.Id, traceValue(val, d.FunctionContext))
			}
			if !rewriteIsOk && node != nil && attr[2] == 1 {
				source := slices.Clone(node.Source)
				next := slices.Clone(node.Next)
				// Keep the predecessor edge position when splicing a node. Reordering conditional successors would invert its branch.
				orderPreserved := map[*Node]bool{}
				if len(next) == 1 {
					for _, src := range source {
						if src != nil && isEarlyReturnGuardFold(src, node, next[0]) {
							src.ReplaceNextSliceKeepOrder(node, next)
							orderPreserved[src] = true
						}
					}
				}
				node.RemoveAllSource()
				node.RemoveAllNext()
				for _, source := range source {
					if orderPreserved[source] {
						continue
					}
					if len(next) > 0 {
						same := true
						for _, n := range next {
							same = same && n == next[0]
						}
						if same {
							source.ReplaceSwitchTarget(node, next[0])
							if source.JmpNode == node {
								source.JmpNode = next[0]
							}
							if source.HideNext == node {
								source.HideNext = next[0]
							}
						}
					}
					for _, n := range next {
						source.AddNext(n)
					}
				}
				ref.Id.Delete()
				pair.Replace(val)
				rewriteIsOk = true
				d.tracef("var-fold", "self-op-fold ref=%s useOffset=%d node=%d val=%s",
					traceRef(ref, d.FunctionContext), pair.CurrentOpcode.CurrentOffset, node.Id, traceValue(val, d.FunctionContext))
			}
			// if !rewriteIsOk {
			// 	DumpNodesToDotExp(d.RootNode)
			// 	(pair[0]).(func(value values.JavaValue))(val)
			// 	sources := slices.Clone(node.Source)
			// 	nexts := slices.Clone(node.Next)
			// 	for _, s := range sources {
			// 		s.RemoveNext(node)
			// 		for _, n := range nexts {
			// 			s.AddNext(n)
			// 			node.RemoveNext(n)
			// 		}
			// 	}
			// 	DumpNodesToDotExp(d.RootNode)
			// 	// for _, source := range slices.Clone(node.Source) {
			// 	// 	for i, n := range source.Next {
			// 	// 		if n == node {
			// 	// 			source.Next[i] = next
			// 	// 			next.Source = append(next.Source, source)
			// 	// 			next.RemoveSource(node)
			// 	// 			node.RemoveSource(source)
			// 	// 		}
			// 	// 	}
			// 	// }
			// }
		} else if len(pairs)-attr[0] == 0 {

		}
		return true
	})
	if d.Work != nil && d.Work.Err() != nil {
		return d.Work.Err()
	}
	if d.inlineDelegatingConstructorArrayTemp(idToOpcode) {
		d.tracef("ctor-array-inline", "inlined first-statement array temporary into constructor delegation")
	}

	idToNode = map[int]*Node{}
	nodes = []*Node{}
	WalkGraph[*Node](d.RootNode, func(node *Node) ([]*Node, error) {
		nodes = append(nodes, node)
		idToNode[node.Id] = node
		return node.Next, nil
	})
	sort.SliceStable(nodes, func(i, j int) bool {
		return nodes[i].Id < nodes[j].Id
	})
	sharedHandlerRanges := map[[2]uint16][]HandlerRange{}
	for _, entry := range d.ExceptionTable {
		key := [2]uint16{entry.HandlerPc, entry.CatchType}
		sharedHandlerRanges[key] = append(sharedHandlerRanges[key], HandlerRange{entry.StartPc, entry.EndPc, entry.HandlerPc, entry.CatchType})
	}
	// Parsing follows CFG traversal order, so statementsIndex is not a high-water
	// mark. Synthetic try entries must never alias an existing handler identity:
	// later sibling-region lookup matches successors by Id.
	for _, node := range nodes {
		if statementsIndex <= node.Id {
			statementsIndex = node.Id + 1
		}
	}
	err = WalkGraph[*Node](d.RootNode, func(node *Node) ([]*Node, error) {
		if node.IsTryCatch {
			node.tryDispatchLowered = nil
			var loweredRegions []*Node
			// A switch predecessor can enter several distinct protected regions.
			// Keep their start identities separate instead of attaching every
			// handler to the last TryNode written onto that predecessor.
			groups := map[uint16][]*CatchNode{}
			starts := []uint16{}
			for _, info := range node.CatchNodeInfo {
				if _, ok := groups[info.StartIndex]; !ok {
					starts = append(starts, info.StartIndex)
				}
				groups[info.StartIndex] = append(groups[info.StartIndex], info)
			}
			slices.Sort(starts)
			for _, start := range starts {
				startID := node.TryNodeId
				if len(starts) > 1 {
					for _, op := range d.opCodes {
						if op.CurrentOffset == start && op.Instr.OpCode != OP_START {
							startID = op.Id
							break
						}
					}
				}
				tryNodeId := getStatementNextIdByOpcodeId(startID)
				tryNodes := NodeFilter(node.Next, func(n *Node) bool {
					return n.Id == tryNodeId
				})
				if len(tryNodes) == 0 {
					return nil, &missingTryBody{PC: start}
				}
				tryStartNode := tryNodes[0]
				catchInfos := slices.Clone(groups[start])
				// group by endIndex
				catchNodeMap := map[int][]*Node{}
				for _, catchInfo := range catchInfos {
					// Multiple catch handlers can protect the same try region (same end index): a real
					// catch (e.g. ArrayIndexOutOfBoundsException) plus the synthetic catch-all `any`
					// handler that javac emits for a `finally`. These must be APPENDED into one group so
					// they all become successors of a single tryStart node; the previous code overwrote
					// the slot, dropping the earlier handler and leaving it dangling on the pre-try
					// statement node with two successors ("multiple next"). The raw NodeFilter result is
					// appended without deduping on purpose: a multi-catch (`A | B`) shares one handler PC
					// and therefore appears as two identical edges in node.Next, and the construction
					// below removes one edge per group entry, so preserving the multiplicity is required
					// to clear both edges. AddNext on the try node dedupes the successor side, and any
					// surplus RemoveNext calls are safe no-ops.
					found := NodeFilter(node.Next, func(n *Node) bool {
						return n.Id == getStatementNextIdByOpcodeId(catchInfo.OpCode.Id)
					})
					for _, handler := range found {
						witness := &statements.CatchHandler{EntryPC: int(catchInfo.OpCode.CurrentOffset), CatchAll: true}
						for _, row := range d.ExceptionTable {
							if row.HandlerPc == catchInfo.OpCode.CurrentOffset {
								witness.ProtectedRanges = append(witness.ProtectedRanges, [2]int{int(row.StartPc), int(row.EndPc)})
								witness.CatchAll = witness.CatchAll && row.CatchType == 0
							}
						}
						handler.CatchHandler = witness
					}
					// Keep sharing evidence on each handler as well as the try.
					// A shared finally handler must not obscure an independent
					// retry catch that protects only this interval.
					for _, entry := range d.ExceptionTable {
						if entry.HandlerPc == catchInfo.OpCode.CurrentOffset && entry.StartPc != start {
							for _, handler := range found {
								handler.SharedProtectedHandler = true
							}
						}
					}
					endIndex := int(catchInfo.EndIndex)
					catchNodeMap[endIndex] = append(catchNodeMap[endIndex], found...)
				}
				endIndexes := []int{}
				for endIndex := range catchNodeMap {
					endIndexes = append(endIndexes, endIndex)
				}
				sort.Slice(endIndexes, func(i, j int) bool {
					return endIndexes[i] < endIndexes[j]
				})
				// build try node
				// When the try region is entered via a jump (guard-return / loop / branch body), the
				// try-catch is anchored on the *condition* that jumps to the try body (see the pre==nil
				// fallback in ScanJmp). Splicing the MiddleTryStart in must preserve that condition's
				// branch order and jump-target identity: a condition's true/false branch is index-based
				// (node.Next[trueIndex]) and RemoveGotoStatement picks the index by matching node.JmpNode.
				// The legacy steal (remove + append) moved the try body to the end of the predecessor's
				// successor list and left JmpNode dangling on the now-detached body, inverting the if.
				// Replace the edge in place and re-point JmpNode/HideNext instead. Equivalent to the old
				// behavior for single-successor anchors (OP_START / plain statement). Kill-switch:
				// legacy option restores the legacy steal.

				currentTryNode := tryStartNode
				for _, endIndex := range endIndexes {
					catchNodes := catchNodeMap[endIndex]
					tryNode := NewNode(statements.NewMiddleStatement(statements.MiddleTryStart, nil))
					tryNode.Id = statementsIndex
					tryNode.ProtectedStartPC, tryNode.ProtectedEndPC = int(start), endIndex
					tryNode.HasProtectedRange = true
					loweredRegions = append(loweredRegions, tryNode)
					var soleHandler *CatchNode
					handlerRows := 0
					for _, info := range catchInfos {
						if int(info.EndIndex) == endIndex && slices.ContainsFunc(catchNodes, func(n *Node) bool {
							return n.CatchHandler != nil && n.CatchHandler.EntryPC == int(info.OpCode.CurrentOffset)
						}) {
							soleHandler = info
							handlerRows++
						}
					}
					if handlerRows == 1 {
						key := [2]uint16{soleHandler.OpCode.CurrentOffset, soleHandler.ExceptionTypeIndex}
						tryNode.SharedProtectedRanges = sharedHandlerRanges[key]
					}

					for _, info := range catchInfos {
						for _, entry := range d.ExceptionTable {
							if entry.HandlerPc == info.OpCode.CurrentOffset && entry.StartPc != start {
								tryNode.SharedProtectedHandler = true
							}
						}
					}
					for _, op := range d.opCodes {
						if int(op.CurrentOffset) == endIndex && op.Instr.OpCode != OP_START {
							tryNode.ProtectedEnd = idToNode[getStatementNextIdByOpcodeId(op.Id)]
							break
						}
					}

					for _, n := range slices.Clone(currentTryNode.Source) {
						n.ReplaceNext(currentTryNode, tryNode)
						if n.JmpNode == currentTryNode {
							n.JmpNode = tryNode
						}
						if n.HideNext == currentTryNode {
							n.HideNext = tryNode
						}
						tryNode.Source = append(tryNode.Source, n)
					}
					currentTryNode.Source = nil

					tryNode.AddNext(currentTryNode)
					statementsIndex++
					for _, catchNode := range catchNodes {
						// Mark the handler entry so TryRewriter can identify it structurally even when the
						// handler body has no leading exception-store (e.g. an empty `catch` that discards
						// the unused exception with `pop`).
						catchNode.IsCatchStart = true
						tryNode.AddNext(catchNode)
						node.RemoveNext(catchNode)
					}
					node.AddNext(tryNode)
					currentTryNode = tryNode
				}
				// tryNode := NewNode(statements.NewMiddleStatement(statements.MiddleTryStart, nil))
				// tryNode.Id = statementsIndex
				// statementsIndex++
				// node.RemoveNext(tryNode)
				// node.AddNext(tryNode)
				// tryNode.AddNext(tryStartNode)
				// for _, catchNode := range catchNodes {
				// 	tryNode.AddNext(catchNode)
				// 	node.RemoveNext(catchNode)
				// }
				// source := funk.Filter(tryStartNode.Source, func(item *Node) bool {
				// 	return item != tryNode
				// }).([]*Node)
				// for _, n := range source {
				// 	tryStartNode.RemoveSource(n)
				// }
				// for _, n := range source {
				// 	tryNode.AddSource(n)
				// }
			}
			node.recordLoweredTryDispatch(loweredRegions, d.ExceptionTable, true)
		}
		return node.Next, nil
	})
	if err != nil {
		return err
	}
	err = d.RemoveGotoStatement()
	if err != nil {
		return err
	}
	err = d.ReGenerateNodeId()
	if err != nil {
		return err
	}
	return nil
}

func (d *Decompiler) ReGenerateNodeId() error {
	id := 0
	return WalkGraph[*Node](d.RootNode, func(node *Node) ([]*Node, error) {
		node.Id = id
		id++
		return node.Next, nil
	})
}
func (d *Decompiler) RemoveGotoStatement() error {
	return WalkGraph[*Node](d.RootNode, func(node *Node) ([]*Node, error) {
		if _, ok := node.Statement.(*statements.GOTOStatement); ok {
			for _, source := range node.Source {
				source.ReplaceNext(node, node.Next[0])
			}
			source := node.Next[0].Source
			for i, n := range node.Next[0].Source {
				if n == node {
					source = append(source[:i], source[i+1:]...)
					break
				}
			}
			node.Next[0].Source = source
			for _, n := range node.Source {
				node.Next[0].Source = append(node.Next[0].Source, n)
			}
		}
		if _, ok := node.Statement.(*statements.ConditionStatement); ok {
			var trueIndex, falseIndex int
			if node.Next[0] == node.JmpNode {
				trueIndex = 0
				falseIndex = 1
			} else {
				trueIndex = 1
				falseIndex = 0
			}
			node.TrueNode = func() *Node {
				if trueIndex >= len(node.Next) {
					return nil
				}
				return node.Next[trueIndex]
			}
			node.FalseNode = func() *Node {
				if falseIndex >= len(node.Next) {
					return nil
				}
				return node.Next[falseIndex]
			}
		}
		return node.Next, nil
	})
}

func (d *Decompiler) ParseSourceCode() error {
	err := d.ParseStatement()
	if err != nil {
		return err
	}
	return nil
}
func DumpOpcodesToDotExp(code *OpCode) string {
	var visitor func(node *OpCode, visited map[*OpCode]bool, sb *strings.Builder)
	visitor = func(node *OpCode, visited map[*OpCode]bool, sb *strings.Builder) {
		if node == nil {
			return
		}
		if visited[node] {
			return
		}
		visited[node] = true
		for _, nextNode := range node.Target {
			sb.WriteString(fmt.Sprintf("  \"%d%s\" -> \"%d%s\";\n", node.Id, node.Instr.Name, nextNode.Id, nextNode.Instr.Name))
			visitor(nextNode, visited, sb)
		}
	}
	var sb strings.Builder
	sb.WriteString("digraph G {\n")
	visited := make(map[*OpCode]bool)
	visitor(code, visited, &sb)
	sb.WriteString("}\n")
	println(sb.String())
	return sb.String()
}

// castAnonSubclassReceiverForOwnField uses resolved JVM ancestry before adding
// a cast to the field owner. A '$' naming prefix is nesting syntax, not evidence
// of inheritance; unrelated nested classes must never be treated as subtypes.
func castAnonSubclassReceiverForOwnField(recv values.JavaValue, member *values.JavaClassMember, funcCtx *class_context.ClassContext) values.JavaValue {

	if recv == nil || member == nil || funcCtx == nil {
		return recv
	}
	// 仅本类自身字段才可能对本类 private。
	if member.Name == "" || member.Name != funcCtx.ClassName {
		return recv
	}
	rt := recv.Type()
	if rt == nil {
		return recv
	}
	jc, ok := rt.RawType().(*types.JavaClass)
	if !ok || jc == nil {
		return recv
	}
	// Require a proven receiver subtype, independently of its binary spelling.
	if jc.Name == member.Name || !types.IsReferenceSubtypeBridged(jc.Name, member.Name, funcCtx.SiblingSuperTypes) {
		return recv
	}
	owner := member.Name
	inner := recv
	return values.NewCustomValue(
		func(fc *class_context.ClassContext) string {
			return fmt.Sprintf("((%s)%s)", fc.ShortTypeName(owner), inner.String(fc))
		},
		func() types.JavaType { return types.NewJavaClass(owner) },
		func(oldId *utils2.VariableId, newId *utils2.VariableId) { inner.ReplaceVar(oldId, newId) },
	)
}

func expectedArrayTypeForOpcode(opCode int, arr values.JavaValue) types.JavaType {
	switch opCode {
	case OP_IALOAD, OP_IASTORE:
		return types.NewJavaArrayType(types.NewJavaPrimer(types.JavaInteger))
	case OP_LALOAD, OP_LASTORE:
		return types.NewJavaArrayType(types.NewJavaPrimer(types.JavaLong))
	case OP_FALOAD, OP_FASTORE:
		return types.NewJavaArrayType(types.NewJavaPrimer(types.JavaFloat))
	case OP_DALOAD, OP_DASTORE:
		return types.NewJavaArrayType(types.NewJavaPrimer(types.JavaDouble))
	case OP_CALOAD, OP_CASTORE:
		return types.NewJavaArrayType(types.NewJavaPrimer(types.JavaChar))
	case OP_SALOAD, OP_SASTORE:
		return types.NewJavaArrayType(types.NewJavaPrimer(types.JavaShort))
	case OP_BALOAD, OP_BASTORE:
		if arr != nil && arr.Type() != nil && arr.Type().IsArray() {
			return arr.Type()
		}
		return types.NewJavaArrayType(types.NewJavaPrimer(types.JavaByte))
	case OP_AALOAD, OP_AASTORE:
		if arr != nil && arr.Type() != nil && arr.Type().IsArray() {
			return arr.Type()
		}
		return types.NewJavaArrayType(types.NewJavaClass("java.lang.Object"))
	default:
		return nil
	}
}

// clinitOwnReadNeedsQualification reports whether an OP_GETSTATIC of an own-class
// static field at readPC inside <clinit> occurs before any guaranteed straight-line
// OP_PUTSTATIC to that field (for example a forward reference, self-reference, or
// branch-conditional write). JLS 8.3.3/16.8 requires such reads of blank static final
// fields to be qualified by the class name (Owner.FIELD).
func (d *Decompiler) clinitOwnReadNeedsQualification(member *values.JavaClassMember, readPC int) bool {
	if d == nil || member == nil || d.FunctionContext == nil || d.FunctionContext.FunctionName != "<clinit>" {
		return false
	}
	if !d.FunctionContext.IsOwnClassOwner(member.Name) {
		return false
	}
	if !d.clinitOwnPutInit {
		d.clinitOwnPutInit = true
		d.clinitOwnPutAny = make(map[string]bool)
		d.clinitOwnStraightLinePut = make(map[string]int)
		straightLine := true
		for _, op := range d.opCodes {
			if op == nil || op.Instr == nil {
				continue
			}
			pc := int(op.CurrentOffset)
			if straightLine && len(d.ExceptionTable) > 0 {
				for _, entry := range d.ExceptionTable {
					if entry != nil && ((pc >= int(entry.StartPc) && pc < int(entry.EndPc)) || pc == int(entry.HandlerPc)) {
						straightLine = false
						break
					}
				}
			}
			code := op.Instr.OpCode
			if code == OP_PUTSTATIC && d.constantPoolGetter != nil && len(op.Data) >= 2 {
				if v := d.constantPoolGetter(int(Convert2bytesToInt(op.Data))); v != nil {
					if m, ok := v.(*values.JavaClassMember); ok && m != nil && d.FunctionContext.IsOwnClassOwner(m.Name) {
						d.clinitOwnPutAny[m.Member] = true
						if straightLine {
							if _, exists := d.clinitOwnStraightLinePut[m.Member]; !exists {
								d.clinitOwnStraightLinePut[m.Member] = pc
							}
						}
					}
				}
			}
			if straightLine && ((code >= OP_IFEQ && code <= OP_JSR) ||
				code == OP_IFNULL || code == OP_IFNONNULL ||
				code == OP_GOTO_W || code == OP_JSR_W ||
				code == OP_TABLESWITCH || code == OP_LOOKUPSWITCH ||
				code == OP_RET || code == OP_ATHROW ||
				(code >= OP_IRETURN && code <= OP_RETURN)) {
				straightLine = false
			}
		}
	}
	if !d.clinitOwnPutAny[member.Member] {
		return false
	}
	firstPC, ok := d.clinitOwnStraightLinePut[member.Member]
	return !ok || firstPC >= readPC
}
