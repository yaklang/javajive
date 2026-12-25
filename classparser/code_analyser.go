package javaclassparser

import (
	"fmt"

	"github.com/yaklang/javajive/classparser/decompiler"
	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/log"
)

func getNameAndType(pool []ConstantInfo, index uint16) (string, string) {
	indexFromPool := func(i int) ConstantInfo {
		return pool[i-1]
	}
	nameAndTypeInfo := pool[index-1].(*ConstantNameAndTypeInfo)
	name := indexFromPool(int(nameAndTypeInfo.NameIndex)).(*ConstantUtf8Info).Value
	desc := indexFromPool(int(nameAndTypeInfo.DescriptorIndex)).(*ConstantUtf8Info).Value
	return name, desc
}
func showOpcodes(codes []*core.OpCode) {
	for i, opCode := range codes {
		if opCode.Instr.Name == "if_icmpge" || opCode.Instr.Name == "goto" {
			fmt.Printf("%d %s jmpto:%d\n", i, opCode.Instr.Name, opCode.Jmp)
		} else {
			fmt.Printf("%d %s %v\n", i, opCode.Instr.Name, opCode.Data)
		}
	}
}

func GetValueFromCP(pool []ConstantInfo, index int) values.JavaValue {
	indexFromPool := func(i int) ConstantInfo {
		return pool[i-1]
	}
	constant := pool[index-1]
	getClassName := func(index uint16) string {
		classInfo := indexFromPool(int(index)).(*ConstantClassInfo)
		nameInfo := indexFromPool(int(classInfo.NameIndex)).(*ConstantUtf8Info)
		return nameInfo.Value
	}
	convertMemberInfo := func(classMemberInfo *ConstantMemberrefInfo) values.JavaValue {
		className := getClassName(classMemberInfo.ClassIndex)
		className = types.SlashToDot(className)
		name, desc := getNameAndType(pool, classMemberInfo.NameAndTypeIndex)
		typ, err := types.ParseMethodDescriptor(desc)
		if err != nil {
			log.Errorf("parse descriptor failed:%s", desc)
		}
		val := values.NewJavaClassMember(className, name, desc, typ)
		return val
	}
	switch ret := constant.(type) {
	case *ConstantMethodHandleInfo:
		v := GetValueFromCP(pool, int(ret.ReferenceIndex))
		if m, ok := v.(*values.JavaClassMember); ok && m != nil {
			m.RefKind = ret.ReferenceKind
		}
		return v
	case *ConstantDynamicInfo:
		return literalFromDynamic(pool, ret)
	case *ConstantMemberrefInfo:
		return convertMemberInfo(ret)
	case *ConstantInterfaceMethodrefInfo:
		memberInfo := ret.ConstantMemberrefInfo
		value := convertMemberInfo(&memberInfo).(*values.JavaClassMember)
		value.MethodOwnerKind = values.MethodOwnerInterface
		return value
	case *ConstantFieldrefInfo:
		classInfo := indexFromPool(int(ret.ClassIndex)).(*ConstantClassInfo)
		nameInfo := indexFromPool(int(classInfo.NameIndex)).(*ConstantUtf8Info)
		nameAndType := indexFromPool(int(ret.NameAndTypeIndex)).(*ConstantNameAndTypeInfo)
		refNameInfo := indexFromPool(int(nameAndType.NameIndex)).(*ConstantUtf8Info)
		descInfo := indexFromPool(int(nameAndType.DescriptorIndex)).(*ConstantUtf8Info)
		typeName := nameInfo.Value
		typeName = types.SlashToDot(typeName)
		typ, err := types.ParseDescriptor(descInfo.Value)
		if err != nil {
			log.Errorf("parse descriptor failed:%s", descInfo.Value)
		}
		classIns := values.NewJavaClassMember(typeName, refNameInfo.Value, descInfo.Value, typ)
		return classIns
	case *ConstantMethodrefInfo:
		classInfo := indexFromPool(int(ret.ClassIndex)).(*ConstantClassInfo)
		nameInfo := indexFromPool(int(classInfo.NameIndex)).(*ConstantUtf8Info)

		nameAndType := indexFromPool(int(ret.NameAndTypeIndex)).(*ConstantNameAndTypeInfo)
		refNameInfo := indexFromPool(int(nameAndType.NameIndex)).(*ConstantUtf8Info)
		descInfo := indexFromPool(int(nameAndType.DescriptorIndex)).(*ConstantUtf8Info)
		typeName := nameInfo.Value
		typeName = types.SlashToDot(typeName)
		typ, err := types.ParseMethodDescriptor(descInfo.Value)
		if err != nil {
			log.Errorf("parse descriptor failed:%s", descInfo.Value)
		}
		classIns := values.NewJavaClassMember(typeName, refNameInfo.Value, descInfo.Value, typ)
		classIns.MethodOwnerKind = values.MethodOwnerClass
		return classIns
	case *ConstantClassInfo:
		nameInfo := indexFromPool(int(ret.NameIndex)).(*ConstantUtf8Info)
		typeName := nameInfo.Value
		typeName = types.SlashToDot(typeName)
		return values.NewJavaClassValue(types.NewJavaClass(typeName))
	case *ConstantModuleInfo:
		nameInfo := indexFromPool(int(ret.NameIndex)).(*ConstantUtf8Info)
		typeName := nameInfo.Value
		typeName = types.SlashToDot(typeName)
		log.Warn("TODO: the java module should be a new java type")
		return values.NewJavaClassValue(types.NewJavaClass(typeName))
	case *ConstantPackageInfo:
		nameInfo := indexFromPool(int(ret.NameIndex)).(*ConstantUtf8Info)
		typeName := nameInfo.Value
		typeName = types.SlashToDot(typeName)
		log.Warn("TODO: the java module should be a new java type")
		return values.NewJavaClassValue(types.NewJavaClass(typeName))
	case *ConstantMethodTypeInfo:
		descInfo := indexFromPool(int(ret.DescriptorIndex)).(*ConstantUtf8Info)
		typ, err := types.ParseMethodDescriptor(descInfo.Value)
		if err != nil {
			log.Errorf("parse descriptor failed:%s", descInfo.Value)
		}
		_ = typ
		return values.NewCustomValue(func(funcCtx *class_context.ClassContext) string {
			// Return the descriptor itself so lambda type inference can read it.
			// Other consumers (non-lambda bootstraps) ignore the string value.
			return descInfo.Value
		}, func() types.JavaType {
			return types.NewJavaClass("java.lang.invoke.MethodType")
		})
	default:
		panic("failed")
	}
}
func GetLiteralFromCP(pool []ConstantInfo, index int) values.JavaValue {
	constant := pool[index-1]
	switch ret := constant.(type) {
	case *ConstantStringInfo:
		utf := pool[ret.StringIndex-1].(*ConstantUtf8Info)
		lit := values.NewJavaLiteral(utf.Value, types.NewJavaPrimer(types.JavaString))
		lit.Units = utf.CodeUnits()
		return lit
	case *ConstantLongInfo:
		return values.NewJavaLiteral(ret.Value, types.NewJavaPrimer(types.JavaLong))
	case *ConstantIntegerInfo:
		return values.NewJavaLiteral(ret.Value, types.NewJavaPrimer(types.JavaInteger))
	case *ConstantDoubleInfo:
		return values.NewJavaLiteral(ret.Value, types.NewJavaPrimer(types.JavaDouble))
	case *ConstantFloatInfo:
		return values.NewJavaLiteral(ret.Value, types.NewJavaPrimer(types.JavaFloat))
	case *ConstantClassInfo:
		return GetValueFromCP(pool, index)
	case *ConstantModuleInfo:
		return GetValueFromCP(pool, index)
	case *ConstantPackageInfo:
		return GetValueFromCP(pool, index)
	case *ConstantDynamicInfo:
		return literalFromDynamic(pool, ret)
	default:
		return GetValueFromCP(pool, index)
	}
}

func literalFromDynamic(pool []ConstantInfo, dyn *ConstantDynamicInfo) values.JavaValue {
	name, desc := "", ""
	reason := ""
	if dyn == nil {
		return core.NewCondyValue("", "", 0, true, "nil CONSTANT_Dynamic")
	}
	idx := int(dyn.NameAndTypeIndex)
	if idx <= 0 || idx > len(pool) {
		reason = "condy NameAndType index out of range"
	} else if nt, ok := pool[idx-1].(*ConstantNameAndTypeInfo); ok && nt != nil {
		if int(nt.NameIndex) > 0 && int(nt.NameIndex) <= len(pool) {
			if u, ok := pool[nt.NameIndex-1].(*ConstantUtf8Info); ok && u != nil {
				name = u.Value
			}
		}
		if int(nt.DescriptorIndex) > 0 && int(nt.DescriptorIndex) <= len(pool) {
			if u, ok := pool[nt.DescriptorIndex-1].(*ConstantUtf8Info); ok && u != nil {
				desc = u.Value
			}
		}
	} else {
		reason = "condy NameAndType is not CONSTANT_NameAndType"
	}
	malformed := name == "" || desc == ""
	if malformed && reason == "" {
		reason = "condy missing name or descriptor"
	}
	return core.NewCondyValue(name, desc, dyn.BootstrapMethodAttrIndex, malformed, reason)
}

type VarMap struct {
	id  int
	val values.JavaValue
}

func ParseBytesCode(dumper *ClassObjectDumper, codeAttr *CodeAttribute, id *utils.VariableId) ([]values.JavaValue, []statements.Statement, error) {
	return parseBytesCodeWithLambdaCaptureOrder(dumper, codeAttr, id, nil, false)
}

func parseBytesCodeWithLambdaCaptureOrder(dumper *ClassObjectDumper, codeAttr *CodeAttribute, id *utils.VariableId, captures []string, receiver bool) ([]values.JavaValue, []statements.Statement, error) {
	pool := dumper.ConstantPool
	parser := core.NewDecompiler(codeAttr.Code, func(id int) values.JavaValue {
		return GetValueFromCP(dumper.ConstantPool, id)
	})
	parser.LambdaReceiverCapture = receiver
	word := 0
	if dumper.FuncCtx != nil && !dumper.FuncCtx.IsStatic {
		word = 1
	}
	for _, descriptor := range captures {
		parser.LambdaCaptureOrderSlots = append(parser.LambdaCaptureOrderSlots, word)
		word++
		if descriptor == "J" || descriptor == "D" {
			word++
		}
	}
	parser.OriginalLambdaDeclaration = dumper.originalLambdaDeclaration
	originalMethod := dumper.CurrentMethod
	originalObject := dumper.obj
	parser.OriginalOwnStaticFinalStore = func(pc int, owner, name, descriptor string) bool {
		return originalOwnStaticFinalStore(originalObject, originalMethod, codeAttr, pc, owner, name, descriptor, dumper.Work)
	}
	parser.SerializableLambdaSource = func(request core.CallSiteRequest) (core.SerializableReferenceSource, bool) {
		return dumper.serializableReferenceFactorySource(originalMethod, codeAttr, request)
	}
	parser.RetainUnprovedSource = dumper.options.RetainUnprovedSource
	dumpLambda := func(name, desc string, id *utils.VariableId, captured []values.JavaValue, adapter *core.LambdaReferenceAdapter, pc int, hasPC bool) (core.LambdaBodySource, error) {
		if dumper.originalLambdaDeclaration(dumper.obj.GetClassName(), name, desc) != core.LambdaDeclarationSyntheticBody {
			return core.LambdaBodySource{}, fmt.Errorf("lambda source body is not an eligible original synthetic declaration")
		}
		site, closed := dumper.recordNativeLambdaFactorySource(name, desc, codeAttr, captured, pc, hasPC)
		if !closed {
			return core.LambdaBodySource{}, fmt.Errorf("original lambda local capture source is not closed")
		}
		dumper.lambdaMethods[name] = append(dumper.lambdaMethods[name], desc)
		dumper.lambdaCaptureCount[name+desc] = len(captured)
		capturedTypes := make([]types.JavaType, len(captured))
		for i, value := range captured {
			if value == nil {
				continue
			}
			if dumper.options.RetainUnprovedSource {
				if ref, ok := values.UnpackSoltValue(value).(*values.JavaRef); ok && ref != nil && ref.WebDeclType != nil {
					capturedTypes[i] = ref.WebDeclType.Copy()
					continue
				}
			}
			if value.Type() != nil {
				capturedTypes[i] = value.Type().Copy()
			}
		}
		dumper.lambdaCaptureTypes[name+desc] = capturedTypes
		// A lambda body is dumped LAZILY, mid-parse of the ENCLOSING method: the bootstrap closure
		// runs while the enclosing method's invokedynamic value is built during its stack
		// simulation. The recursive DumpMethodWithInitialId overwrites the SHARED dumper.FuncCtx
		// (FunctionName / FunctionType / IsStatic) and dumper.MethodType / CurrentMethod with the
		// lambda's own (e.g. a `void lambda$...`). Because parser.FunctionContext IS this same
		// dumper.FuncCtx pointer, the enclosing method's REMAINING opcodes — notably a trailing
		// `return false/true` that sits AFTER the invokedynamic (javac: `iconst_0/1; ireturn`) —
		// would then reset their return type against the lambda's `void` context instead of the
		// enclosing method's `boolean`, so resetReturnValueTypeSafe no-ops and the literal renders
		// as a numeric literal instead of a boolean literal. Save the enclosing
		// method's per-method identity and restore it after the re-entrant dump so the enclosing
		// parse resumes with its own context. (TypeParams is also restored by DumpMethod's own
		// defer; we save/restore it defensively in case that path is skipped.)
		savedFunctionName := dumper.FuncCtx.FunctionName
		savedFunctionType := dumper.FuncCtx.FunctionType
		savedIsStatic := dumper.FuncCtx.IsStatic
		savedTypeParams := dumper.FuncCtx.TypeParams
		savedClassTypeParams := dumper.FuncCtx.ClassTypeParams
		savedMethodType := dumper.MethodType
		savedCurrentMethod := dumper.CurrentMethod
		defer func() {
			dumper.FuncCtx.FunctionName = savedFunctionName
			dumper.FuncCtx.FunctionType = savedFunctionType
			dumper.FuncCtx.IsStatic = savedIsStatic
			dumper.FuncCtx.TypeParams = savedTypeParams
			dumper.FuncCtx.ClassTypeParams = savedClassTypeParams
			dumper.MethodType = savedMethodType
			dumper.CurrentMethod = savedCurrentMethod
		}()
		previousCaptured := dumper.nativeLambdaBodyCapturedValues
		dumper.nativeLambdaBodyCapturedValues = captured
		defer func() { dumper.nativeLambdaBodyCapturedValues = previousCaptured }()
		previousSite := dumper.nativeLambdaBodySite
		dumper.nativeLambdaBodySite = site
		defer func() { dumper.nativeLambdaBodySite = previousSite }()
		request, known := dumper.newLambdaMethodSourceRequest(len(captured))
		if !known {
			return core.LambdaBodySource{}, fmt.Errorf("lambda source request exceeds budget")
		}
		if hasPC {
			request.factory = &lambdaSourceFactory{object: dumper.obj, method: dumper.CurrentMethod, code: codeAttr, pc: pc}
			if !request.factory.seal(dumper.Work) {
				return core.LambdaBodySource{}, fmt.Errorf("original lambda factory origin cannot be retained")
			}
			if name, known := sourceBridgeUTF8(dumper.obj, dumper.CurrentMethod.NameIndex); known && name == "<clinit>" {
				dumper.lambdaInitializerFactorySeen = true
			}
		}
		if source, closed := dumper.dumpCompilerVarargsReference(name, desc, captured, request); closed {
			return source, nil
		}
		if hasPC && len(captured) == 0 && dumper.ordinaryArrowChangesStaticImplementationPorts(name, desc, request) {
			request.checkedInput = dumper.proveLambdaCheckedInputAdapter(name, desc, request)
			if request.checkedInput == nil && !dumper.options.RetainUnprovedSource {
				return core.LambdaBodySource{}, fmt.Errorf("%w: ordinary arrow changes original static implementation input types", core.ErrLambdaSourceUnsupported)
			}
		}
		dumped, err := dumper.dumpMethodWithSourceRequest(name, desc, id, adapter, request)
		if err != nil {
			return core.LambdaBodySource{}, err
		}
		if !dumper.recordLambdaMethodSourceBody(name, desc, request, dumped) {
			return core.LambdaBodySource{}, fmt.Errorf("successful lambda source body receipt is not closed")
		}
		if site != nil {
			dumper.nativeLambdaFactorySources[site].implementationBody = dumped
		}
		receipt := dumper.lambdaMethodSourceBodies[dumped.member]
		if receipt == nil || receipt.body != dumped || receipt.identity == nil {
			return core.LambdaBodySource{}, fmt.Errorf("original lambda body identity is unavailable")
		}
		source := core.LambdaBodySource{Code: dumped.code, Identity: receipt.identity, FixedParameterTypes: dumped.lambdaParameterBinding != nil}
		if ports, closed := dumper.lambdaParameterLexicalFieldCaptures(dumped.lambdaParameterBinding); closed {
			source.LexicalFieldCaptures = ports
		} else {
			return core.LambdaBodySource{}, fmt.Errorf("original lambda lexical field capture is unavailable")
		}
		recordPacket := dumped.lambdaParameterBinding != nil && dumped.lambdaParameterBinding.metadata != nil && dumped.lambdaParameterBinding.metadata.factoryCaptureCount() != 0 || dumper.nativeAnonymousLambdaCurrent != nil && dumper.nativeMemberRoot != nil && len(dumper.nativeMemberRoot.getters) != 0
		if dumper.options.SourceCompiler == NativeJavac8 || dumper.options.SourceCompiler == ModernJavac || recordPacket {
			template := dumped.code
			// A metadata-bound nested capture needs the same structured writer
			// observations even when its final compiler metadata is restored
			// by an explicit artifact. A plain packet loses the parent ports.
			if (dumper.options.SourceCompiler == NativeJavac8 || dumper.artifactLambdaMetadataAllowed() || dumper.retainLambdaParameterMetadataAllowed(dumped.member.AccessFlags)) && dumper.lambdaCaptureCompositionRequired(dumped) {
				source.RecordRenderedWithCaptures = func(observation core.LambdaSourceRender) {
					if !dumper.selectLambdaWriterReceipt(dumped, receipt) {
						return
					}
					dumper.recordLambdaCaptureProjection(dumped, template, observation, recordPacket)
				}
			} else {
				source.RecordRendered = func(rendered string) {
					if !dumper.selectLambdaWriterReceipt(dumped, receipt) {
						return
					}
					if recordPacket {
						dumper.recordNativeLambdaRenderedPacket(dumped, template, rendered)
					}
					dumper.recordLambdaMethodEmission(dumped, template, rendered)
				}
			}
		}
		return source, nil
	}
	parser.DumpClassLambdaMethod = func(name, desc string, id *utils.VariableId, captured []values.JavaValue) (string, error) {
		source, err := dumpLambda(name, desc, id, captured, nil, 0, false)
		return source.Code, err
	}
	parser.DumpClassLambdaMethodWithAdapter = func(name, desc string, id *utils.VariableId, captured []values.JavaValue, adapter *core.LambdaReferenceAdapter) (string, error) {
		source, err := dumpLambda(name, desc, id, captured, adapter, 0, false)
		return source.Code, err
	}
	parser.DumpClassLambdaMethodAtOrigin = func(name, desc string, id *utils.VariableId, captured []values.JavaValue, adapter *core.LambdaReferenceAdapter, pc int) (string, error) {
		source, err := dumpLambda(name, desc, id, captured, adapter, pc, true)
		return source.Code, err
	}
	parser.DumpClassLambdaSourceAtOrigin = func(name, desc string, id *utils.VariableId, captured []values.JavaValue, adapter *core.LambdaReferenceAdapter, pc int) (core.LambdaBodySource, error) {
		return dumpLambda(name, desc, id, captured, adapter, pc, true)
	}
	parser.BaseVarId = id
	parser.Aggressive = dumper.aggressive
	parser.FunctionContext = dumper.FuncCtx
	parser.FunctionType = dumper.MethodType
	//parser.FunctionContext.FunctionName
	parser.ConstantPoolLiteralGetter = func(id int) values.JavaValue {
		return GetLiteralFromCP(dumper.ConstantPool, id)
	}
	for _, entry := range codeAttr.ExceptionTable {
		parser.ExceptionTable = append(parser.ExceptionTable, &core.ExceptionTableEntry{
			StartPc:   entry.StartPc,
			EndPc:     entry.EndPc,
			HandlerPc: entry.HandlerPc,
			CatchType: entry.CatchType,
		})
	}
	var bootstrapMethod []*BootstrapMethod
	for _, attribute := range dumper.obj.Attributes {
		if methods, ok := attribute.(*BootstrapMethodsAttribute); ok {
			bootstrapMethod = methods.BootstrapMethods
			break
		}
	}
	if len(bootstrapMethod) > 0 {
		var poolPtr *ConstantInfo
		if len(pool) > 0 {
			poolPtr = &pool[0]
		}
		bsmPtr := &bootstrapMethod[0]
		if cache := dumper.dumpClassCache; cache != nil && cache.bsmValid &&
			cache.bsmPoolPtr == poolPtr && cache.bsmPoolLen == len(pool) &&
			cache.bsmRawPtr == bsmPtr && cache.bsmRawLen == len(bootstrapMethod) {
			parser.BootstrapMethods = cache.bsmDecoded
		} else {
			decodedBSM := make([]*core.BootstrapMethod, 0, len(bootstrapMethod))
			for bmIdx, method := range bootstrapMethod {
				if method == nil {
					return nil, nil, fmt.Errorf("invalid bootstrap method #%d: nil entry", bmIdx)
				}
				bmRef, bmArgs, bmErr := func() (ref values.JavaValue, args []values.JavaValue, err error) {
					defer func() {
						if r := recover(); r != nil {
							err = fmt.Errorf("invalid bootstrap method #%d constant pool reference: %v", bmIdx, r)
						}
					}()
					ref = GetValueFromCP(pool, int(method.BootstrapMethodRef))
					args = make([]values.JavaValue, len(method.BootstrapArguments))
					for i, arg := range method.BootstrapArguments {
						args[i] = GetLiteralFromCP(pool, int(arg))
					}
					return ref, args, nil
				}()
				if bmErr != nil {
					return nil, nil, bmErr
				}
				decodedBSM = append(decodedBSM, &core.BootstrapMethod{
					Ref:       bmRef,
					Arguments: bmArgs,
				})
			}
			parser.BootstrapMethods = decodedBSM
			if cache := dumper.dumpClassCache; cache != nil {
				cache.bsmValid = true
				cache.bsmPoolPtr = poolPtr
				cache.bsmPoolLen = len(pool)
				cache.bsmRawPtr = bsmPtr
				cache.bsmRawLen = len(bootstrapMethod)
				cache.bsmDecoded = decodedBSM
			}
		}
	}

	parser.ConstantPoolInvokeDynamicInfo = func(index int) (uint16, string, string) {
		constant := pool[index-1]
		switch ret := constant.(type) {
		case *ConstantInvokeDynamicInfo:
			name, desc := getNameAndType(dumper.ConstantPool, ret.NameAndTypeIndex)
			return ret.BootstrapMethodAttrIndex, name, desc
		default:
			panic("error")
		}
	}
	parser.MaxAnalysisUpdates = dumper.options.MaxAnalysisUpdates
	parser.TargetSourceVersion = dumper.options.TargetSourceVersion
	if dumper.obj != nil {
		parser.ClassMajor = dumper.obj.MajorVersion
	}
	if dumper.FuncCtx != nil {
		traceCfg := dumper.options.Trace
		dumper.FuncCtx.TraceRewriteVar = func(className, methodName, format string, args ...any) {
			core.TraceRewriteVar(traceCfg, className, methodName, format, args...)
		}
	}
	parser.Work = dumper.Work
	parser.Trace = dumper.options.Trace
	parser.CodeLimits = core.CodeLimits{Present: true, MaxLocals: int(codeAttr.MaxLocals), MaxStack: int(codeAttr.MaxStack), DirectSuperClass: dumper.obj.GetSupperClassName()}
	parser.EnableShadowIR = dumper.options.EnableShadowIR
	st, err := decompiler.ParseBytesCode(parser)
	if err == nil && dumper.FuncCtx.FunctionName == "<clinit>" && dumper.isGenuineEnum() {
		constants := map[string]int{}
		for _, field := range dumper.obj.Fields {
			if field.AccessFlags&0x4000 != 0 {
				name := dumper.obj.ConstantPoolManager.GetUtf8(int(field.NameIndex)).Value
				constants[name] = len(constants)
			}
		}
		parser.InlineEnumLambdaArgumentTemps(&st, constants)
		if failure := dumper.projectNativeEnumBacking(parser, codeAttr, originalMethod, &st); failure != nil {
			return parser.Params, st, failure
		}
	}
	// One bounded original context per method; report count must not multiply
	// copies of a long method name/descriptor. Failed parser reports still need
	// the original method identity, never a generated source spelling.
	methodIdentity := ""
	if len(parser.BootstrapReports) != 0 && dumper.CurrentMethod != nil {
		name, named := sourceBridgeUTF8(dumper.obj, dumper.CurrentMethod.NameIndex)
		descriptor, typed := sourceBridgeUTF8(dumper.obj, dumper.CurrentMethod.DescriptorIndex)
		if named && typed {
			size := int64(len(name)) + int64(len(descriptor))
			if dumper.Work != nil {
				if failure := dumper.Work.CheckAlloc(size); failure != nil {
					return parser.Params, st, failure
				}
				if !nativeProofWork(dumper.Work, size+1) {
					return parser.Params, st, dumper.Work.Err()
				}
			}
			methodIdentity = name + descriptor
		}
	}
	for _, report := range parser.BootstrapReports {
		report.Method = methodIdentity
		dumper.bootstrapReports = append(dumper.bootstrapReports, report)
	}
	if dumper.options.EnableShadowIR && dumper.report != nil {
		observation := parser.ShadowObservation
		if observation.Status == "" {
			observation = core.ShadowObservation{Method: dumper.FuncCtx.FunctionName + dumper.FuncCtx.CurrentMethodDesc, Status: "unavailable", Error: "decompilation did not reach shadow capture"}
		}
		dumper.report.Shadow = append(dumper.report.Shadow, observation)
		if parser.ShadowIRVersion != 0 {
			dumper.report.ShadowIRVersion = parser.ShadowIRVersion
		}
		if parser.ShadowIRHash != "" {
			dumper.report.ShadowIRHash = methodir.CombineHashes(dumper.report.ShadowIRHash, parser.ShadowIRHash)
		}
	}
	return parser.Params, st, err
}
