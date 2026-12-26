package javaclassparser

import (
	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/internal/workbudget"
)

// This proves only that an original implementation declaration has exclusively
// factory uses. It grants no capture, invocation, access, lexical scope or
// source-publication permission. Native scopes retain their separate producer
// and ownership proofs. In particular, a request role or ACC_SYNTHETIC alone
// cannot authorize dropping an observable original declaration.
func isSyntheticDeserializeLambdaMethod(object *ClassObject, method *MemberInfo) bool {
	if object == nil || method == nil || !isSyntheticMethod(method.AccessFlags) {
		return false
	}
	name, nk := sourceBridgeUTF8(object, method.NameIndex)
	descriptor, dk := sourceBridgeUTF8(object, method.DescriptorIndex)
	return nk && dk && name == "$deserializeLambda$" && descriptor == "(Ljava/lang/invoke/SerializedLambda;)Ljava/lang/Object;"
}

func nativeLambdaBodyOriginalUseClosed(object *ClassObject, implementation *MemberInfo, work *workbudget.Budget, metadata ...*lambdaParameterMetadata) bool {
	return nativeLambdaBodyOriginalUseClosedWithOptions(object, implementation, work, false, metadata...)
}

func nativeLambdaBodyOriginalUseClosedWithOptions(object *ClassObject, implementation *MemberInfo, work *workbudget.Budget, allowSerializable bool, metadata ...*lambdaParameterMetadata) bool {
	if len(metadata) > 1 {
		return false
	}
	var parameters *lambdaParameterMetadata
	if len(metadata) == 1 {
		parameters = metadata[0]
		if parameters == nil {
			return false
		}
	}
	return nativeLambdaBodyUseProjectionWithOptions(object, implementation, work, parameters, nil, false, allowSerializable)
}

func nativeLambdaBodyUseProjection(object *ClassObject, implementation *MemberInfo, work *workbudget.Budget, parameters *lambdaParameterMetadata, selected *lambdaSourceFactory, declarationOnly bool) bool {
	return nativeLambdaBodyUseProjectionWithOptions(object, implementation, work, parameters, selected, declarationOnly, false)
}

// Classification may inspect a shared declaration without binding a source
// factory. Regeneration instead selects its exact sealed original occurrence.
// Multiple occurrences in that domain must be copies of the same CP protocol
// in the same original Code attribute; ordinary callers retain the single-site
// rule. No table name, implementation name or capture arity picks an origin.
func nativeLambdaBodyUseProjectionWithOptions(object *ClassObject, implementation *MemberInfo, work *workbudget.Budget, parameters *lambdaParameterMetadata, selected *lambdaSourceFactory, declarationOnly bool, allowSerializable bool) bool {
	return nativeLambdaBodyUseProjectionForFactories(object, implementation, work, parameters, selected, declarationOnly, allowSerializable, allowSerializable, allowSerializable, nil)
}

func nativeLambdaBodyUseProjectionWithPolicy(object *ClassObject, implementation *MemberInfo, work *workbudget.Budget, parameters *lambdaParameterMetadata, selected *lambdaSourceFactory, declarationOnly, allowSerializable, allowUnprojectedParameters bool) bool {
	return nativeLambdaBodyUseProjectionForFactories(object, implementation, work, parameters, selected, declarationOnly, allowSerializable, allowUnprojectedParameters, false, nil)
}

func nativeLambdaBodyUseProjectionForFactories(object *ClassObject, implementation *MemberInfo, work *workbudget.Budget, parameters *lambdaParameterMetadata, selected *lambdaSourceFactory, declarationOnly, allowSerializable, allowUnprojectedParameters, allowReflective bool, parents map[*MemberInfo]bool) bool {
	if declarationOnly && selected != nil {
		return false
	}
	if parameters != nil && !parameters.schemaMatches(object, implementation, work) {
		return false
	}
	if selected != nil && (!selected.closed() || !selected.sealed || selected.object != object || selected.pc+5 > len(selected.code.Code) || selected.code.Code[selected.pc] != core.OP_INVOKEDYNAMIC || selected.code.Code[selected.pc+3] != 0 || selected.code.Code[selected.pc+4] != 0) {
		return false
	}
	allowedImplFlags := uint16(0x100a)
	if allowSerializable {
		allowedImplFlags = 0x101a
	}
	if object == nil || implementation == nil || len(object.Methods) > 65536 || len(object.ConstantPool) > 65535 || implementation.AccessFlags&^allowedImplFlags != 0 || implementation.AccessFlags&0x1002 != 0x1002 || !nativeProofWork(work, int64(len(object.Methods)+len(object.ConstantPool))) {
		return false
	}
	name, named := sourceBridgeUTF8(object, implementation.NameIndex)
	descriptor, typed := sourceBridgeUTF8(object, implementation.DescriptorIndex)
	if !named || !typed || name == "<init>" || name == "<clinit>" {
		return false
	}
	for _, attribute := range implementation.Attributes {
		switch attribute.(type) {
		case *CodeAttribute, *ExceptionsAttribute:
		case *UnparsedAttribute:
			if parameters == nil || attribute != parameters.table {
				// A retained-unproved body may drop the names of its physical
				// formals (the table holds names and modifier bits only).
				raw, _ := attribute.(*UnparsedAttribute)
				if parameters == nil && allowUnprojectedParameters && raw != nil && raw.Name == "MethodParameters" {
					continue
				}
				return false
			}
		default:
			// Generic signatures, annotations and unknown implementation metadata
			// have no regeneration receipt in this body-source domain.
			return false
		}
	}
	bytes, declarations, implementationCodes := 0, 0, 0
	for _, method := range object.Methods {
		if method == nil || !nativeProofWork(work, 1) {
			return false
		}
		n, nk := sourceBridgeUTF8(object, method.NameIndex)
		d, dk := sourceBridgeUTF8(object, method.DescriptorIndex)
		if !nk || !dk {
			return false
		}
		if n == name && d == descriptor {
			if method != implementation {
				return false
			}
			declarations++
		}
		codes := 0
		for _, attribute := range method.Attributes {
			if raw, ok := attribute.(*UnparsedAttribute); ok && (raw == nil || raw.Name == "Code") {
				return false
			}
			if code, ok := attribute.(*CodeAttribute); ok {
				if code == nil || len(code.Code) > (1<<20)-bytes {
					return false
				}
				codes++
				bytes += len(code.Code)
			}
		}
		if codes > 1 {
			return false
		}
		if method == implementation {
			implementationCodes = codes
		}
	}
	if declarations != 1 || implementationCodes != 1 || work != nil && work.CheckAlloc(int64(bytes)*32+int64(len(object.ConstantPool))*32) != nil {
		return false
	}
	constant := func(index uint16) ConstantInfo {
		if index == 0 || int(index) > len(object.ConstantPool) {
			return nil
		}
		return object.ConstantPool[index-1]
	}
	handles := map[uint16]bool{}
	textBytes := 0
	for index, item := range object.ConstantPool {
		if !nativeProofWork(work, 1) {
			return false
		}
		if text, ok := item.(*ConstantUtf8Info); ok {
			if text == nil || len(text.Value) > (8<<20)-textBytes {
				return false
			}
			textBytes += len(text.Value)
			// This inventory reads the constant's kind and O(1) string
			// length; it never scans the unused UTF8 payload. Keep the
			// aggregate payload cap, and charge the actual CP-entry visit
			// above. Named packets separately hash every consumed CP byte.
		}
		handle, ok := item.(*ConstantMethodHandleInfo)
		if !ok {
			continue
		}
		if handle == nil {
			return false
		}
		target, valid := nativeLambdaOriginalHandleTarget(object, handle)
		if !allowReflective && valid && nativeLambdaReflectiveLookup(target.owner, target.name) {
			return false
		}
		if valid && target.owner == object.GetClassName() && target.name == name && target.descriptor == descriptor {
			if !nativeLambdaImplementationHandle(object, implementation, handle, target) {
				return false
			}
			handles[uint16(index+1)] = true
		}
	}
	if len(handles) != 1 {
		return false
	}
	var bootstrap *BootstrapMethodsAttribute
	for _, attribute := range object.Attributes {
		if table, ok := attribute.(*BootstrapMethodsAttribute); ok {
			if table == nil || bootstrap != nil {
				return false
			}
			bootstrap = table
		}
	}
	if bootstrap == nil || len(bootstrap.BootstrapMethods) > 4096 || int(bootstrap.NumBootstrapMethods) != len(bootstrap.BootstrapMethods) {
		return false
	}
	var deserOnlyBSM map[int]bool
	if allowSerializable {
		hasDeser := false
		for _, method := range object.Methods {
			if isSyntheticDeserializeLambdaMethod(object, method) {
				hasDeser = true
				break
			}
		}
		if hasDeser {
			deserRows := map[int]bool{}
			nonDeserRows := map[int]bool{}
			for _, item := range object.ConstantPool {
				if dynamic, ok := item.(*ConstantDynamicInfo); ok && dynamic != nil {
					nonDeserRows[int(dynamic.BootstrapMethodAttrIndex)] = true
				}
			}
			for _, method := range object.Methods {
				isDeser := isSyntheticDeserializeLambdaMethod(object, method)
				for _, attribute := range method.Attributes {
					code, ok := attribute.(*CodeAttribute)
					if !ok || code == nil {
						continue
					}
					summary := summarizeLambdaMethodOpcodesCached(code.Code)
					if !summary.valid {
						return false
					}
					for _, ev := range summary.events {
						if ev.kind != lambdaSummaryEventIndy || ev.bad {
							continue
						}
						if dyn, ok := constant(ev.cpIndex).(*ConstantInvokeDynamicInfo); ok && dyn != nil {
							row := int(dyn.BootstrapMethodAttrIndex)
							if isDeser {
								deserRows[row] = true
							} else {
								nonDeserRows[row] = true
							}
						}
					}
				}
			}
			for row := range deserRows {
				if !nonDeserRows[row] {
					if deserOnlyBSM == nil {
						deserOnlyBSM = map[int]bool{}
					}
					deserOnlyBSM[row] = true
				}
			}
		}
	}
	allowed := map[int]bool{}
	arguments := 0
	for index, row := range bootstrap.BootstrapMethods {
		if row == nil || len(row.BootstrapArguments) > 65535-arguments || int(row.NumBootstrapArguments) != len(row.BootstrapArguments) || handles[row.BootstrapMethodRef] || !nativeProofWork(work, int64(len(row.BootstrapArguments)+1)) {
			return false
		}
		arguments += len(row.BootstrapArguments)
		if deserOnlyBSM[index] {
			continue
		}
		uses := 0
		for ordinal, arg := range row.BootstrapArguments {
			if handles[arg] {
				if ordinal != 1 {
					return false
				}
				uses++
			}
		}
		if uses == 0 {
			continue
		}
		if uses != 1 || len(allowed) >= 64 || len(row.BootstrapArguments) < 3 {
			return false
		}
		handle, ok := constant(row.BootstrapMethodRef).(*ConstantMethodHandleInfo)
		if !ok || handle == nil || handle.ReferenceKind != 6 {
			return false
		}
		target, valid := nativeLambdaOriginalHandleTarget(object, handle)
		if !valid || target.interfaceRef || target.owner != "java/lang/invoke/LambdaMetafactory" {
			return false
		}
		n, d := target.name, target.descriptor
		if n == "metafactory" {
			if len(row.BootstrapArguments) != 3 || d != "(Ljava/lang/invoke/MethodHandles$Lookup;Ljava/lang/String;Ljava/lang/invoke/MethodType;Ljava/lang/invoke/MethodType;Ljava/lang/invoke/MethodHandle;Ljava/lang/invoke/MethodType;)Ljava/lang/invoke/CallSite;" {
				return false
			}
		} else if n == "altMetafactory" {
			if d != "(Ljava/lang/invoke/MethodHandles$Lookup;Ljava/lang/String;Ljava/lang/invoke/MethodType;[Ljava/lang/Object;)Ljava/lang/invoke/CallSite;" || !nativeLambdaBodyMarkerArgumentsWithOptions(row.BootstrapArguments, constant, allowSerializable) {
				return false
			}
		} else {
			return false
		}
		for _, ordinal := range []int{0, 2} {
			kind, ok := constant(row.BootstrapArguments[ordinal]).(*ConstantMethodTypeInfo)
			if !ok || kind == nil {
				return false
			}
			if _, valid := sourceBridgeUTF8(object, kind.DescriptorIndex); !valid {
				return false
			}
		}
		allowed[index] = true
	}
	if len(allowed) == 0 {
		return false
	}
	for _, item := range object.ConstantPool {
		if dynamic, ok := item.(*ConstantDynamicInfo); ok && (dynamic == nil || allowed[int(dynamic.BootstrapMethodAttrIndex)]) {
			return false
		}
	}
	sites := 0
	usedRows := map[int]bool{}
	var implementationWrites []int
	var captureTypesKnown bool
	var sitesCaptures []string
	var factory *lambdaSourceFactory
	className := object.GetClassName()
	for _, method := range object.Methods {
		if allowSerializable && isSyntheticDeserializeLambdaMethod(object, method) {
			continue
		}
		checkWrites := method == implementation && parameters != nil
		for _, attribute := range method.Attributes {
			code, ok := attribute.(*CodeAttribute)
			if !ok {
				continue
			}
			if !nativeProofWork(work, int64(len(code.Code))) {
				return false
			}
			summary := summarizeLambdaMethodOpcodesCached(code.Code)
			if !summary.valid {
				return false
			}
			charged := 0
			for _, ev := range summary.events {
				if ev.kind == lambdaSummaryEventWrite && !checkWrites {
					continue
				}
				if delta := int(ev.opIndex) + 1 - charged; delta > 0 {
					if !nativeProofWork(work, int64(delta)) {
						return false
					}
					charged += delta
				}
				switch ev.kind {
				case lambdaSummaryEventLDC, lambdaSummaryEventInvoke:
					if !nativeLambdaExclusiveSummaryEvent(object, className, name, descriptor, handles, ev, allowReflective) {
						return false
					}
				case lambdaSummaryEventWrite:
					// A captured word is effectively final in the lexical scope
					// (JLS 15.27.2) and a source SAM formal declared final is
					// immutable, but an ordinary SAM formal is a mutable local
					// (JLS 15.27.1). Which words are captures is only known at the
					// factory below, so the write set is judged after the scan.
					if ev.slot < 0 {
						return false
					}
					implementationWrites = append(implementationWrites, int(ev.slot))
				case lambdaSummaryEventIndy:
					if ev.bad {
						return false
					}
					dynamic, ok := constant(ev.cpIndex).(*ConstantInvokeDynamicInfo)
					if !ok || dynamic == nil {
						return false
					}
					row := int(dynamic.BootstrapMethodAttrIndex)
					if !allowed[row] {
						continue
					}
					if sites >= 64 || parents != nil && !parents[method] {
						return false
					}
					if parameters != nil {
						origin := &lambdaSourceFactory{object: object, method: method, code: code, pc: int(ev.pc)}
						_, named := lambdaFactoryNameComponent(origin)
						nt, typed := constant(dynamic.NameAndTypeIndex).(*ConstantNameAndTypeInfo)
						// A nested factory may reside in an actual synthetic body.
						// This use query grants no lexical permission: its caller must
						// close that body's own factory chain and source registration.
						if !declarationOnly && selected == nil && factory != nil || !named || method.AccessFlags&(0x0040|0x0100|0x0400) != 0 || method.AccessFlags&0x1000 != 0 && (method.AccessFlags&^allowedImplFlags != 0 || method.AccessFlags&0x1002 != 0x1002) || !typed || nt == nil {
							return false
						}
						if selected != nil && (origin.method != selected.method || origin.code != selected.code || ev.cpIndex != core.Convert2bytesToInt(selected.code.Code[selected.pc+1:selected.pc+3])) {
							return false
						}
						factoryDescriptor, known := sourceBridgeUTF8(object, nt.DescriptorIndex)
						captures, result, err := callbinding.Descriptor(factoryDescriptor)
						if !known || err != nil || len(captures) > 64 || len(result) < 3 || result[0] != 'L' || result[len(result)-1] != ';' {
							return false
						}
						if parameters.receiverWords != 0 {
							if len(captures) == 0 || captures[0] != "L"+className+";" || method.AccessFlags&8 != 0 {
								return false
							}
							captures = captures[1:]
						}
						if !declarationOnly && (selected == nil || origin.same(selected)) {
							parameters.captureTypes = captures
							factory = origin
						}
						captureTypesKnown, sitesCaptures = true, captures
					}
					usedRows[row] = true
					sites++
				}
			}
			if rem := summary.motionCount - charged; rem > 0 {
				if !nativeProofWork(work, int64(rem)) {
					return false
				}
			}
		}
	}
	closed := sites != 0 && len(usedRows) == len(allowed)
	if closed && parameters != nil && len(implementationWrites) != 0 && !lambdaWritesOnlyMutableFormals(parameters, implementationWrites, captureTypesKnown, sitesCaptures) {
		return false
	}
	if closed && parameters != nil && !declarationOnly {
		if factory == nil || len(factory.code.Code) > 65535 || work != nil && work.CheckAlloc(int64(len(factory.code.Code))) != nil {
			return false
		}
		if !factory.seal(work) {
			return false
		}
		parameters.factory = factory
	}
	return closed
}

// A declaration-kind/planning query can recognize an original factory-owned
// body without claiming that a chosen source compiler can regenerate it. A
// present parameter table must be its exact bounded original schema; the body
// emitter still owns capture binding, lexical registration and publication.
func nativeLambdaBodyDeclarationSchema(object *ClassObject, method *MemberInfo, work *workbudget.Budget) (*lambdaParameterMetadata, bool) {
	return nativeLambdaBodyDeclarationSchemaWithOptions(object, method, work, false)
}

func nativeLambdaBodyDeclarationSchemaWithOptions(object *ClassObject, method *MemberInfo, work *workbudget.Budget, allowSerializable bool) (*lambdaParameterMetadata, bool) {
	parameters, known := readLambdaParameterMetadata(object, method, work)
	if !known {
		if !allowSerializable {
			return nil, false
		}
		return nil, nativeLambdaBodyOriginalUseClosedWithOptions(object, method, work, allowSerializable)
	}
	if parameters != nil {
		return parameters, nativeLambdaBodyOriginalUseClosedWithOptions(object, method, work, allowSerializable, parameters)
	}
	return nil, nativeLambdaBodyOriginalUseClosedWithOptions(object, method, work, allowSerializable)
}

func nativeLambdaBodyMarkerArguments(args []uint16, constant func(uint16) ConstantInfo) bool {
	return nativeLambdaBodyMarkerArgumentsWithOptions(args, constant, false)
}

// altMetafactory's marker-only strict domain permits flags&^6==0. Under
// RetainUnprovedSource (allowSerializable=true), FLAG_SERIALIZABLE (bit 0) is
// also accepted so lambda declarations render as `(T & Serializable) (...)`.
func nativeLambdaBodyMarkerArgumentsWithOptions(args []uint16, constant func(uint16) ConstantInfo, allowSerializable bool) bool {
	integer := func(index int) (int, bool) {
		if index >= len(args) {
			return 0, false
		}
		value, ok := constant(args[index]).(*ConstantIntegerInfo)
		if !ok || value == nil {
			return 0, false
		}
		return int(value.Value), true
	}
	flags, valid := integer(3)
	allowedMask := 6
	if allowSerializable {
		allowedMask = 7
	}
	if !valid || flags&^allowedMask != 0 {
		return false
	}
	index := 4
	if flags&2 != 0 {
		count, valid := integer(index)
		index++
		if !valid || count < 0 || count > 64 || count > len(args)-index {
			return false
		}
		for end := index + count; index < end; index++ {
			if value, ok := constant(args[index]).(*ConstantClassInfo); !ok || value == nil {
				return false
			}
		}
	}
	if flags&4 != 0 {
		count, valid := integer(index)
		index++
		if !valid || count < 0 || count > 64 || count > len(args)-index {
			return false
		}
		if count != 0 && !allowSerializable {
			return false
		}
		for end := index + count; index < end; index++ {
			if value, ok := constant(args[index]).(*ConstantMethodTypeInfo); !ok || value == nil {
				return false
			}
		}
	}
	return index == len(args)
}

// lambdaWritesOnlyMutableFormals reports whether every local-word store in the
// implementation hits an ordinary (non-final) source SAM formal. The first
// receiver word and every physical capture word keep their entry value.
func lambdaWritesOnlyMutableFormals(parameters *lambdaParameterMetadata, writes []int, capturesKnown bool, captures []string) bool {
	if parameters == nil || !capturesKnown || len(captures) > len(parameters.parameters) || len(parameters.flags) != len(parameters.parameters) {
		return false
	}
	words := parameters.receiverWords
	owner := make(map[int]int, parameters.words)
	for index, descriptor := range parameters.parameters {
		owner[words] = index
		words++
		if descriptor == "J" || descriptor == "D" {
			owner[words] = index
			words++
		}
	}
	for _, slot := range writes {
		if slot >= words {
			continue // an ordinary local of the lambda body
		}
		index, ok := owner[slot]
		if !ok || index < len(captures) || parameters.flags[index]&0x0010 != 0 {
			return false
		}
	}
	return true
}

// Shared by the original native scope proof and the source-body declaration
// proof. Inspect every original opcode, including unreachable uses.
func nativeLambdaExclusiveOpcodeUse(object *ClassObject, owner, name, descriptor string, handles map[uint16]bool, op *core.OpCode) bool {
	return nativeLambdaExclusiveOpcodeUseWithOptions(object, owner, name, descriptor, handles, op, false)
}

func nativeLambdaExclusiveOpcodeUseWithOptions(object *ClassObject, owner, name, descriptor string, handles map[uint16]bool, op *core.OpCode, allowReflective bool) bool {
	if object == nil || op == nil || op.Instr == nil {
		return false
	}
	switch op.Instr.OpCode {
	case core.OP_LDC, core.OP_LDC_W, core.OP_LDC2_W:
		var index uint16
		if len(op.Data) == 1 {
			index = uint16(op.Data[0])
		} else if len(op.Data) == 2 {
			index = core.Convert2bytesToInt(op.Data)
		} else {
			return false
		}
		return !handles[index]
	case core.OP_INVOKESTATIC, core.OP_INVOKEVIRTUAL, core.OP_INVOKEINTERFACE, core.OP_INVOKESPECIAL:
		ref := constructorMotionMember(object, op, op.Instr.OpCode)
		return ref != nil && (allowReflective || !nativeLambdaReflectiveLookup(ref.Name, ref.Member)) && (ref.Name != owner || ref.Member != name || ref.Description != descriptor)
	}
	return true
}

func nativeLambdaExclusiveSummaryEvent(object *ClassObject, owner, name, descriptor string, handles map[uint16]bool, ev lambdaSummaryEvent, allowReflective bool) bool {
	if object == nil {
		return false
	}
	switch ev.kind {
	case lambdaSummaryEventLDC:
		return !ev.bad && !handles[ev.cpIndex]
	case lambdaSummaryEventInvoke:
		if ev.bad {
			return false
		}
		refOwner, refMember, refDesc, ok := constructorMotionMemberStrings(object, int(ev.opcode), ev.cpIndex)
		return ok && (allowReflective || !nativeLambdaReflectiveLookup(refOwner, refMember)) && (refOwner != owner || refMember != name || refDesc != descriptor)
	}
	return true
}

func nativeLambdaReflectiveLookup(owner, name string) bool {
	switch owner {
	case "java/lang/Class":
		return name == "getDeclaredMethod" || name == "getDeclaredMethods"
	case "java/lang/invoke/MethodHandles$Lookup":
		return name == "findStatic" || name == "findSpecial" || name == "findVirtual" || name == "unreflect" || name == "unreflectSpecial"
	}
	return false
}
