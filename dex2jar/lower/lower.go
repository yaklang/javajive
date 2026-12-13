// Package lower translates the strict DEX IR subset into Java 5 class files.
package lower

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/dex2jar/ir"
	"github.com/yaklang/javajive/dex2jar/model"
	"github.com/yaklang/javajive/dex2jar/report"
)

const (
	dexPublic               = uint32(0x0001)
	dexPrivate              = uint32(0x0002)
	dexProtected            = uint32(0x0004)
	dexStatic               = uint32(0x0008)
	dexFinal                = uint32(0x0010)
	dexSynchronized         = uint32(0x0020)
	dexVolatile             = uint32(0x0040)
	dexBridge               = uint32(0x0040)
	dexTransient            = uint32(0x0080)
	dexVarargs              = uint32(0x0080)
	dexNative               = uint32(0x0100)
	dexInterface            = uint32(0x0200)
	dexAbstract             = uint32(0x0400)
	dexStrict               = uint32(0x0800)
	dexSynthetic            = uint32(0x1000)
	dexAnnotation           = uint32(0x2000)
	dexEnum                 = uint32(0x4000)
	dexConstructor          = uint32(0x10000)
	dexDeclaredSynchronized = uint32(0x20000)
)

// ClassOptions controls optional work around a class translation.
type ClassOptions struct {
	// FileValidated reports that the caller already validated File with
	// ir.ValidateFile and will not mutate it. Method lowering then skips the
	// per-method whole-file metadata validation, which is quadratic on large
	// applications.
	FileValidated bool
	// Hierarchy is the application-wide class index across every DEX file.
	// Multidex applications split a superclass or interface from its subclass,
	// so assignability must be provable across files. When nil, only the file
	// being lowered is consulted.
	Hierarchy map[string]*model.Class
	// ForceClassShell skips normal lowering and emits a declaration-preserving
	// shell. Application recovery uses this when a superclass or interface was
	// reduced to a minimal shell.
	ForceClassShell bool
	// RecoveryReason is embedded in diagnostics when ForceClassShell is set.
	RecoveryReason string
}

// FailurePolicy controls whether a method-local unsupported capability aborts
// the class or becomes a verifier-safe throwing stub. Malformed input and
// internal failures are never eligible for stubbing.
type FailurePolicy uint8

const (
	Strict FailurePolicy = iota
	StubUnsupportedMethods
	Recover
)

// StubbedMethod records one concrete method whose body was replaced because
// the DEX construct is outside the translator's supported capability set.
type StubbedMethod struct {
	Method     string
	Descriptor string
	Feature    string
	Message    string
}

// ClassResult is the classfile and any explicit method degradation evidence.
type ClassResult struct {
	Bytes          []byte
	StubbedMethods []StubbedMethod
	Recoveries     []Recovery
	ClassStubbed   bool
	ClassMinimal   bool
}

// Class lowers one parser-neutral DEX class. It never returns partial bytes.
func Class(file *model.File, class *model.Class) ([]byte, error) {
	return ClassWithOptions(file, class, ClassOptions{})
}

// ClassWithOptions is Class with explicit caller-provided guarantees.
func ClassWithOptions(file *model.File, class *model.Class, options ClassOptions) ([]byte, error) {
	result, err := ClassWithPolicy(file, class, options, Strict)
	return result.Bytes, err
}

// ClassWithPolicy lowers one DEX class with an explicit unsupported-capability
// policy. It never returns partial class bytes.
func ClassWithPolicy(file *model.File, class *model.Class, options ClassOptions, policy FailurePolicy) (ClassResult, error) {
	if file == nil {
		return ClassResult{}, report.New("", "", "", -1, "class", fmt.Errorf("nil DEX file"))
	}
	if class == nil {
		return ClassResult{}, report.New(file.Entry, "", "", -1, "class", fmt.Errorf("nil class"))
	}
	if policy != Strict && policy != StubUnsupportedMethods && policy != Recover {
		return ClassResult{}, classDiagnostic(file, class, "class", fmt.Errorf("unknown failure policy %d", policy))
	}
	if policy == Recover {
		if options.ForceClassShell {
			reason := options.RecoveryReason
			if reason == "" {
				reason = "application dependency requires a class shell"
			}
			return emitClassShell(file, class, options, errors.New(reason), false)
		}
		result, err := classWithPolicyOnce(file, class, options, Recover)
		if err == nil {
			return result, nil
		}
		shell, shellErr := emitClassShell(file, class, options, err, false)
		if shellErr == nil {
			return shell, nil
		}
		shell, reducedErr := emitClassShell(file, class, options, err, true)
		if reducedErr == nil {
			return shell, nil
		}
		return emitMinimalClassShell(file, class, fmt.Errorf("normal=%v; declaration shell=%v; reduced shell=%v", err, shellErr, reducedErr))
	}
	return classWithPolicyOnce(file, class, options, policy)
}

func classWithPolicyOnce(file *model.File, class *model.Class, options ClassOptions, policy FailurePolicy) (ClassResult, error) {
	className, err := objectInternalName(class.Descriptor)
	if err != nil {
		return ClassResult{}, classDiagnostic(file, class, "class", err)
	}
	superName, err := superclassName(class)
	if err != nil {
		return ClassResult{}, classDiagnostic(file, class, "class", err)
	}
	access, err := classAccess(class.AccessFlags)
	if err != nil {
		return ClassResult{}, classDiagnostic(file, class, "class", err)
	}
	if class.AccessFlags&dexInterface != 0 && class.Superclass != "Ljava/lang/Object;" {
		return ClassResult{}, classDiagnostic(file, class, "class", fmt.Errorf("interface superclass must be java/lang/Object"))
	}
	builder := classfilebuilder.NewClass(className, superName, access)
	defer builder.Release()
	if version := classMinVersion(file, class, options.Hierarchy); version > classfilebuilder.VersionJava5 {
		builder.SetVersion(version)
	}
	return lowerClassBody(file, class, builder, options, policy)
}

// classMinVersion returns the minimum classfile major version required for
// class while preserving Java 5 for ordinary DEX 035/037 classes.
func classMinVersion(file *model.File, class *model.Class, hierarchy map[string]*model.Class) uint16 {
	version := interfaceMinVersion(class)
	if version >= classfilebuilder.VersionJava9 {
		return version
	}
	raise := func(candidate uint16) {
		if candidate > version {
			version = candidate
		}
	}
	index := hierarchy
	isInterfaceTarget := func(descriptor string) bool {
		if descriptor == class.Descriptor {
			return class.AccessFlags&dexInterface != 0
		}
		if index == nil {
			index = classHierarchy(file)
		}
		target, ok := index[descriptor]
		return ok && target.AccessFlags&dexInterface != 0
	}
	needsJava8Handle := func(mhIndex uint64) bool {
		if mhIndex >= uint64(len(file.MethodHandles)) {
			return false
		}
		mh := file.MethodHandles[mhIndex]
		if mh.Kind != model.MethodHandleInvokeStatic && mh.Kind != model.MethodHandleInvokeDirect {
			return false
		}
		if int(mh.TargetIndex) >= len(file.Methods) {
			return false
		}
		return isInterfaceTarget(file.Methods[mh.TargetIndex].Class)
	}
	scanMethod := func(method *model.EncodedMethod) bool {
		if method.Code == nil {
			return false
		}
		methodVersion := version
		raiseMethod := func(candidate uint16) {
			if candidate > methodVersion {
				methodVersion = candidate
			}
		}
		err := ir.ScanOpcodeIndices(method.Code, methodContext(file, class, method), func(_ uint32, opcode byte, insIndex uint32) bool {
			if opcode == 0x6f || opcode == 0x75 {
				if int(insIndex) < len(file.Methods) {
					if index == nil {
						index = classHierarchy(file)
					}
					if _, isIface, ok := resolveInvokeSuperTarget(class, file.Methods[insIndex].Class, index); ok && isIface {
						raiseMethod(classfilebuilder.VersionJava8)
					}
				}
				return true
			}
			if (opcode == 0x71 || opcode == 0x77) && int(insIndex) < len(file.Methods) {
				if isInterfaceTarget(file.Methods[insIndex].Class) {
					raiseMethod(classfilebuilder.VersionJava8)
				}
				return true
			}
			if opcode < 0xfa {
				return true
			}
			raiseMethod(classfilebuilder.VersionJava7)
			switch opcode {
			case 0xfe:
				if needsJava8Handle(uint64(insIndex)) {
					raiseMethod(classfilebuilder.VersionJava8)
				}
			case 0xfc, 0xfd:
				if int(insIndex) < len(file.CallSites) {
					cs := file.CallSites[insIndex]
					if needsJava8Handle(uint64(cs.BootstrapMethodHandle)) {
						raiseMethod(classfilebuilder.VersionJava8)
					}
					for _, arg := range cs.Arguments {
						if arg.Type == model.ValueMethodHandle && needsJava8Handle(arg.Unsigned) {
							raiseMethod(classfilebuilder.VersionJava8)
						}
					}
				}
			}
			return true
		})
		if err != nil {
			// Let lowerMethod surface malformed code under the active FailurePolicy.
			return false
		}
		raise(methodVersion)
		return version >= classfilebuilder.VersionJava8
	}
	for i := range class.DirectMethods {
		if scanMethod(&class.DirectMethods[i]) {
			return version
		}
	}
	for i := range class.VirtualMethods {
		if scanMethod(&class.VirtualMethods[i]) {
			return version
		}
	}
	return version
}

// interfaceMinVersion returns the minimum classfile major version required
// by an interface's declared methods: Java 9 for private interface methods,
// Java 8 for static or default methods, and Java 5 otherwise.
func interfaceMinVersion(class *model.Class) uint16 {
	if class.AccessFlags&dexInterface == 0 {
		return classfilebuilder.VersionJava5
	}
	version := classfilebuilder.VersionJava5
	check := func(methods []model.EncodedMethod) bool {
		for i := range methods {
			method := &methods[i]
			if method.Method.Name == "<clinit>" {
				continue
			}
			if method.AccessFlags&dexPrivate != 0 {
				version = classfilebuilder.VersionJava9
				return true
			}
			if method.Code != nil || method.AccessFlags&dexStatic != 0 || method.AccessFlags&dexAbstract == 0 {
				version = classfilebuilder.VersionJava8
			}
		}
		return false
	}
	if check(class.DirectMethods) {
		return version
	}
	check(class.VirtualMethods)
	return version
}

// lowerClassBody emits members and attributes into an already configured
// builder.
func lowerClassBody(file *model.File, class *model.Class, builder *classfilebuilder.Class, options ClassOptions, policy FailurePolicy) (ClassResult, error) {
	methodAttributes, err := systemAttributes(file, class, builder)
	if err != nil {
		return ClassResult{}, classDiagnostic(file, class, "system annotation", err)
	}
	if class.SourceFile != "" {
		builder.SetSourceFile(class.SourceFile)
	}
	if class.Signature != "" {
		builder.SetClassSignature(class.Signature)
	}
	if class.SourceDebugExtension != "" {
		builder.SetSourceDebugExtension(class.SourceDebugExtension)
	}
	setLexicalAttributes(class, builder)
	if len(class.Annotations) > 0 {
		translated, err := translateAnnotations(file, class.Annotations)
		if err != nil {
			return ClassResult{}, classDiagnostic(file, class, "annotation", err)
		}
		if translated.signature != "" {
			builder.SetClassSignature(translated.signature)
		}
		for index, annotation := range translated.annotations {
			builder.AddClassAnnotation(annotation, translated.visible[index])
		}
	}
	for _, descriptor := range class.Interfaces {
		name, err := objectInternalName(descriptor)
		if err != nil {
			return ClassResult{}, classDiagnostic(file, class, "interface", err)
		}
		builder.AddInterface(name)
	}
	if err := addFields(file, class, options.Hierarchy, builder); err != nil {
		return ClassResult{}, err
	}
	seenMethods := make(map[string]bool)
	var stubbed []StubbedMethod
	var recoveries []Recovery
	var firstRecoveryErr error
	translatedConcrete := 0
	for _, method := range appendMethods(class.DirectMethods, class.VirtualMethods) {
		if int(method.Method.ProtoIndex) >= len(file.Protos) {
			return ClassResult{}, methodDiagnostic(methodContext(file, class, &method), nil, "method", fmt.Errorf("proto index %d is out of range", method.Method.ProtoIndex))
		}
		descriptor, err := methodDescriptor(file.Protos[method.Method.ProtoIndex])
		if err != nil {
			return ClassResult{}, methodDiagnostic(methodContext(file, class, &method), nil, "method", err)
		}
		key := method.Method.Name + "\x00" + descriptor
		if seenMethods[key] {
			return ClassResult{}, methodDiagnostic(methodContext(file, class, &method), nil, "method", fmt.Errorf("duplicate method %s%s", method.Method.Name, descriptor))
		}
		seenMethods[key] = true
		stub, rec, err := addMethod(file, class, &method, builder, options, policy)
		if err != nil {
			if rec != nil {
				recoveries = append(recoveries, *rec)
				stubbed = append(stubbed, *stub)
				if firstRecoveryErr == nil {
					firstRecoveryErr = err
				}
				continue
			}
			return ClassResult{}, err
		}
		if stub != nil {
			stubbed = append(stubbed, *stub)
		} else if method.AccessFlags&(dexAbstract|dexNative) == 0 {
			translatedConcrete++
		}
	}
	if len(recoveries) > 0 {
		if translatedConcrete == 0 {
			return ClassResult{}, firstRecoveryErr
		}
		if err := addRecoveryAttribute(builder, file, class, recoveries); err != nil {
			return ClassResult{}, classDiagnostic(file, class, "class recovery", err)
		}
	}
	if err := applyMethodAttributes(builder, methodAttributes); err != nil {
		return ClassResult{}, classDiagnostic(file, class, "classfile", err)
	}
	raw, err := builder.Bytes()
	if err != nil {
		return ClassResult{}, classDiagnostic(file, class, "classfile", err)
	}
	return ClassResult{Bytes: raw, StubbedMethods: stubbed, Recoveries: recoveries}, nil
}

// LowerClass is an explicit-name alias for Class.
func LowerClass(file *model.File, class *model.Class) ([]byte, error) {
	return Class(file, class)
}

func appendMethods(first, second []model.EncodedMethod) []model.EncodedMethod {
	methods := make([]model.EncodedMethod, 0, len(first)+len(second))
	methods = append(methods, first...)
	methods = append(methods, second...)
	return methods
}

func addFields(file *model.File, class *model.Class, hierarchy map[string]*model.Class, builder *classfilebuilder.Class) error {
	seen := make(map[string]bool)
	type fieldEntry struct {
		field        model.EncodedField
		isStatic     bool
		hasStaticVal bool
		staticVal    model.EncodedValue
	}
	entries := make([]fieldEntry, 0, len(class.StaticFields)+len(class.InstanceFields))
	for i, sf := range class.StaticFields {
		item := fieldEntry{field: sf, isStatic: true}
		if i < len(class.StaticValues) {
			item.hasStaticVal = true
			item.staticVal = class.StaticValues[i]
		}
		entries = append(entries, item)
	}
	for _, inf := range class.InstanceFields {
		entries = append(entries, fieldEntry{field: inf})
	}
	if class.AccessFlags&dexEnum != 0 && class.Superclass == "Ljava/lang/Enum;" && len(class.StaticFields) > 1 {
		if ordinals := inferEnumFieldOrdinals(file, class, hierarchy); len(ordinals) > 0 {
			var enumPositions []int
			for i := 0; i < len(class.StaticFields); i++ {
				sf := class.StaticFields[i]
				if sf.AccessFlags&dexEnum != 0 && sf.Field.Type == class.Descriptor {
					enumPositions = append(enumPositions, i)
				}
			}
			if len(enumPositions) == len(ordinals) && len(enumPositions) > 1 {
				seenOrd := make([]bool, len(enumPositions))
				valid := true
				for _, pos := range enumPositions {
					ord, ok := ordinals[entries[pos].field.Field.Name]
					if !ok || ord < 0 || ord >= len(enumPositions) || seenOrd[ord] {
						valid = false
						break
					}
					seenOrd[ord] = true
				}
				if valid {
					ordered := make([]fieldEntry, len(enumPositions))
					for i, pos := range enumPositions {
						ordered[i] = entries[pos]
					}
					sort.Slice(ordered, func(i, j int) bool {
						return ordinals[ordered[i].field.Field.Name] < ordinals[ordered[j].field.Field.Name]
					})
					for i, pos := range enumPositions {
						entries[pos] = ordered[i]
					}
				}
			}
		}
	}
	var (
		clinitChecked bool
		clinitDecoded bool
		clinitWrites  map[string]bool
	)
	for index := range entries {
		entry := entries[index]
		field := entry.field
		if field.Field.Class != class.Descriptor {
			return classDiagnostic(file, class, "field", fmt.Errorf("field %q owner %q does not match class", field.Field.Name, field.Field.Class))
		}
		if field.Field.Name == "" {
			return classDiagnostic(file, class, "field", fmt.Errorf("field name is empty"))
		}
		if _, err := fieldKind(field.Field.Type); err != nil {
			return classDiagnostic(file, class, "field", fmt.Errorf("field %q: %w", field.Field.Name, err))
		}
		if err := classfilebuilder.ValidateFieldSymbol(field.Field.Name, field.Field.Type); err != nil {
			return classDiagnostic(file, class, "field", fmt.Errorf("field %q: %w", field.Field.Name, err))
		}
		key := field.Field.Name + "\x00" + field.Field.Type
		if seen[key] {
			return classDiagnostic(file, class, "field", fmt.Errorf("duplicate field %s %s", field.Field.Name, field.Field.Type))
		}
		seen[key] = true
		access, err := fieldAccess(field.AccessFlags)
		if err != nil {
			return classDiagnostic(file, class, "field", fmt.Errorf("field %q: %w", field.Field.Name, err))
		}
		if entry.isStatic != (field.AccessFlags&dexStatic != 0) {
			return classDiagnostic(file, class, "field", fmt.Errorf("field %q static membership and access flag disagree", field.Field.Name))
		}
		if err := validateInterfaceFieldShape(class, field.AccessFlags); err != nil {
			return classDiagnostic(file, class, "field", fmt.Errorf("field %q: %w", field.Field.Name, err))
		}
		member := builder.AddField(access, field.Field.Name, field.Field.Type)
		if entry.isStatic && entry.hasStaticVal {
			if err := applyStaticValue(file, class, &entries[index].field, member, builder, entry.staticVal); err != nil {
				return err
			}
		}
		if entry.isStatic && needsDefaultZeroStaticConstant(&entries[index].field, entry.hasStaticVal, entry.staticVal) {
			if !clinitChecked {
				clinitWrites, clinitDecoded = clinitWrittenStaticFields(file, class)
				clinitChecked = true
			}
			if clinitDecoded && !clinitWrites[key] {
				applyDefaultZeroStaticConstant(&entries[index].field, member, builder)
			}
		}
		if annotations := fieldAnnotationsOf(class, field.FieldIndex); len(annotations) > 0 {
			translated, err := translateAnnotations(file, annotations)
			if err != nil {
				return classDiagnostic(file, class, "field annotation", fmt.Errorf("field %q: %w", field.Field.Name, err))
			}
			if translated.signature != "" {
				builder.SetFieldSignature(member, translated.signature)
			}
			for i, annotation := range translated.annotations {
				builder.AddFieldAnnotation(member, annotation, translated.visible[i])
			}
		}
	}
	return nil
}

// inferEnumFieldOrdinals decodes an enum class initializer and maps each ACC_ENUM
// static field name to the ordinal passed to Enum(String, int) before sput-object.
func inferEnumFieldOrdinals(file *model.File, class *model.Class, hierarchy map[string]*model.Class) map[string]int {
	if file == nil || class == nil {
		return nil
	}
	enumFields := make(map[string]bool)
	for _, sf := range class.StaticFields {
		if sf.AccessFlags&dexEnum != 0 && sf.Field.Type == class.Descriptor {
			enumFields[sf.Field.Name] = true
		}
	}
	if len(enumFields) < 2 {
		return nil
	}
	var clinit *model.EncodedMethod
	for i := range class.DirectMethods {
		m := &class.DirectMethods[i]
		if m.Method.Name == "<clinit>" && m.Code != nil {
			clinit = m
			break
		}
	}
	if clinit == nil {
		return nil
	}
	insns, err := ir.Decode(clinit.Code, methodContext(file, class, clinit))
	if err != nil || len(insns) == 0 {
		return nil
	}

	prefix := strings.TrimSuffix(class.Descriptor, ";") + "$"
	isEnumSubclass := func(desc string) bool {
		if desc == class.Descriptor || strings.HasPrefix(desc, prefix) {
			return true
		}
		if hierarchy != nil {
			if sub, ok := hierarchy[desc]; ok && sub != nil && sub.Superclass == class.Descriptor {
				return true
			}
		}
		for i := range file.Classes {
			if file.Classes[i].Descriptor == desc && file.Classes[i].Superclass == class.Descriptor {
				return true
			}
		}
		return false
	}

	intVals := make(map[uint16]int32)
	enumOrd := make(map[uint16]int)
	ordinals := make(map[string]int, len(enumFields))

	for i := range insns {
		ins := insns[i]
		op := ins.Opcode
		switch {
		case op >= 0x12 && op <= 0x15 && len(ins.Regs) > 0:
			intVals[ins.Regs[0]] = int32(ins.Literal)
			delete(enumOrd, ins.Regs[0])
		case op >= 0x01 && op <= 0x03 && len(ins.Regs) >= 2:
			if v, ok := intVals[ins.Regs[1]]; ok {
				intVals[ins.Regs[0]] = v
			} else {
				delete(intVals, ins.Regs[0])
			}
			delete(enumOrd, ins.Regs[0])
		case op >= 0x07 && op <= 0x09 && len(ins.Regs) >= 2:
			if ord, ok := enumOrd[ins.Regs[1]]; ok {
				enumOrd[ins.Regs[0]] = ord
			} else {
				delete(enumOrd, ins.Regs[0])
			}
			delete(intVals, ins.Regs[0])
		case (op == 0x70 || op == 0x76) && int(ins.Index) < len(file.Methods):
			callee := file.Methods[ins.Index]
			if callee.Name == "<init>" && int(callee.ProtoIndex) < len(file.Protos) && len(ins.Regs) >= 3 && isEnumSubclass(callee.Class) {
				proto := file.Protos[callee.ProtoIndex]
				if len(proto.Parameters) >= 2 && proto.Parameters[0] == "Ljava/lang/String;" && proto.Parameters[1] == "I" {
					if ord, ok := intVals[ins.Regs[2]]; ok {
						enumOrd[ins.Regs[0]] = int(ord)
						delete(intVals, ins.Regs[0])
						continue
					}
				}
			}
			_, defs := ir.InstructionEffects(ins)
			for _, r := range defs {
				delete(intVals, r)
				delete(enumOrd, r)
			}
		case op == 0x69 && len(ins.Regs) > 0 && int(ins.Index) < len(file.Fields):
			f := file.Fields[ins.Index]
			if f.Class == class.Descriptor && f.Type == class.Descriptor && enumFields[f.Name] {
				if ord, ok := enumOrd[ins.Regs[0]]; ok {
					ordinals[f.Name] = ord
				}
			}
		default:
			_, defs := ir.InstructionEffects(ins)
			for _, r := range defs {
				delete(intVals, r)
				delete(enumOrd, r)
			}
		}
	}
	return ordinals
}

func fieldAnnotationsOf(class *model.Class, index uint32) []model.Annotation {
	if position, ok := class.FieldAnnotationIndex[index]; ok && position >= 0 && position < len(class.FieldAnnotations) {
		return class.FieldAnnotations[position].Annotations
	}
	for position := range class.FieldAnnotations {
		entry := &class.FieldAnnotations[position]
		if entry.FieldIndex == index {
			return entry.Annotations
		}
	}
	return nil
}

func methodAnnotationsOf(class *model.Class, index uint32) []model.Annotation {
	if position, ok := class.MethodAnnotationIndex[index]; ok && position >= 0 && position < len(class.MethodAnnotations) {
		return class.MethodAnnotations[position].Annotations
	}
	for position := range class.MethodAnnotations {
		entry := &class.MethodAnnotations[position]
		if entry.MethodIndex == index {
			return entry.Annotations
		}
	}
	return nil
}

func parameterAnnotationsOf(class *model.Class, index uint32) [][]model.Annotation {
	if position, ok := class.ParameterAnnotationIndex[index]; ok && position >= 0 && position < len(class.ParameterAnnotations) {
		return class.ParameterAnnotations[position].Parameters
	}
	for position := range class.ParameterAnnotations {
		entry := &class.ParameterAnnotations[position]
		if entry.MethodIndex == index {
			return entry.Parameters
		}
	}
	return nil
}

// applyStaticValue turns a representable encoded static initializer into a
// ConstantValue attribute. Values that have no compatible classfile encoding
// are rejected before mutating the builder.
func applyStaticValue(file *model.File, class *model.Class, field *model.EncodedField, member *classfilebuilder.Field, builder *classfilebuilder.Class, value model.EncodedValue) error {
	kind, err := fieldKind(field.Field.Type)
	if err != nil {
		return classDiagnostic(file, class, "static-value", fmt.Errorf("field %q: %w", field.Field.Name, err))
	}
	if kind == ir.Reference {
		switch value.Type {
		case model.ValueNull:
			return nil
		case model.ValueString:
			if field.Field.Type != "Ljava/lang/String;" {
				return classDiagnostic(file, class, "static-value", fmt.Errorf("field %q descriptor %q cannot use a String ConstantValue", field.Field.Name, field.Field.Type))
			}
			index := value.Unsigned
			if index >= uint64(len(file.Strings)) {
				return classDiagnostic(file, class, "static-value", fmt.Errorf("field %q string index %d is out of range", field.Field.Name, index))
			}
			if units, ok := file.StringUnits[uint32(index)]; ok {
				builder.SetConstantStringUTF16(member, units)
			} else {
				builder.SetConstantString(member, file.Strings[index])
			}
			return nil
		default:
			return classDiagnostic(file, class, "static-value", fmt.Errorf("field %q has unsupported reference initializer", field.Field.Name))
		}
	}
	switch kind {
	case ir.Long:
		if value.Type != model.ValueLong && value.Type != model.ValueInt {
			return classDiagnostic(file, class, "static-value", fmt.Errorf("field %q has incompatible long initializer kind %#x", field.Field.Name, value.Type))
		}
		builder.SetConstantLong(member, value.Signed)
		return nil
	case ir.Float:
		if value.Type != model.ValueFloat {
			return classDiagnostic(file, class, "static-value", fmt.Errorf("field %q has incompatible float initializer kind %#x", field.Field.Name, value.Type))
		}
		builder.SetConstantFloat(member, uint32(value.Unsigned))
		return nil
	case ir.Double:
		if value.Type != model.ValueDouble {
			return classDiagnostic(file, class, "static-value", fmt.Errorf("field %q has incompatible double initializer kind %#x", field.Field.Name, value.Type))
		}
		builder.SetConstantDouble(member, value.Unsigned)
		return nil
	}
	switch value.Type {
	case model.ValueBoolean:
		if !value.Boolean {
			return nil
		}
		builder.SetConstantInt(member, 1)
	case model.ValueByte, model.ValueShort, model.ValueChar, model.ValueInt:
		if value.Signed == 0 && value.Unsigned == 0 {
			return nil
		}
		builder.SetConstantInt(member, shrinkSigned(field.Field.Type, value))
	case model.ValueNull:
		return classDiagnostic(file, class, "static-value", fmt.Errorf("field %q has a null initializer for a primitive type", field.Field.Name))
	default:
		return classDiagnostic(file, class, "static-value", fmt.Errorf("field %q has unsupported initializer kind %#x", field.Field.Name, value.Type))
	}
	return nil
}

// needsDefaultZeroStaticConstant reports whether a static final primitive field
// has no emitted ConstantValue yet because DEX omitted a trailing zero entry in
// static_values_off or applyStaticValue skipped an explicit 0/false entry.
func needsDefaultZeroStaticConstant(field *model.EncodedField, hasStaticVal bool, value model.EncodedValue) bool {
	if field == nil || field.AccessFlags&(dexStatic|dexFinal) != dexStatic|dexFinal {
		return false
	}
	switch field.Field.Type {
	case "Z", "B", "C", "S", "I", "J", "F", "D":
	default:
		return false
	}
	if !hasStaticVal {
		return true
	}
	switch value.Type {
	case model.ValueBoolean:
		return !value.Boolean
	case model.ValueByte, model.ValueShort, model.ValueChar, model.ValueInt:
		return value.Signed == 0 && value.Unsigned == 0
	default:
		return false
	}
}

func applyDefaultZeroStaticConstant(field *model.EncodedField, member *classfilebuilder.Field, builder *classfilebuilder.Class) {
	switch field.Field.Type {
	case "J":
		builder.SetConstantLong(member, 0)
	case "F":
		builder.SetConstantFloat(member, 0)
	case "D":
		builder.SetConstantDouble(member, 0)
	default:
		builder.SetConstantInt(member, 0)
	}
}

// clinitWrittenStaticFields collects static fields of class written by sput*
// instructions in <clinit>. Returns (_, false) when <clinit> exists but cannot
// be decoded cleanly so callers fail closed rather than guessing.
func clinitWrittenStaticFields(file *model.File, class *model.Class) (map[string]bool, bool) {
	if file == nil || class == nil {
		return nil, true
	}
	var clinit *model.EncodedMethod
	for i := range class.DirectMethods {
		m := &class.DirectMethods[i]
		if m.Method.Name == "<clinit>" {
			clinit = m
			break
		}
	}
	if clinit == nil {
		return nil, true
	}
	if clinit.Code == nil {
		return nil, false
	}
	insns, err := ir.Decode(clinit.Code, methodContext(file, class, clinit))
	if err != nil {
		return nil, false
	}
	written := make(map[string]bool)
	for i := range insns {
		op := insns[i].Opcode
		if op >= 0x67 && op <= 0x6d && int(insns[i].Index) < len(file.Fields) {
			f := file.Fields[insns[i].Index]
			if f.Class == class.Descriptor {
				written[f.Name+"\x00"+f.Type] = true
			}
		}
	}
	return written, true
}

// shrinkSigned narrows the encoded constant to the field's storage width so the
// ConstantValue matches the descriptor instead of silently truncating later.
func shrinkSigned(descriptor string, value model.EncodedValue) int32 {
	switch descriptor {
	case "Z":
		if value.Signed != 0 || value.Unsigned != 0 {
			return 1
		}
		return 0
	case "B":
		return int32(int8(value.Signed))
	case "S":
		return int32(int16(value.Signed))
	case "C":
		return int32(uint16(value.Unsigned))
	default:
		return int32(value.Signed)
	}
}

func addMethod(file *model.File, class *model.Class, method *model.EncodedMethod, builder *classfilebuilder.Class, options ClassOptions, policy FailurePolicy) (*StubbedMethod, *Recovery, error) {
	ctx := methodContext(file, class, method)
	if method.Method.Class != class.Descriptor {
		return nil, nil, methodDiagnostic(ctx, nil, "method", fmt.Errorf("method owner %q does not match class", method.Method.Class))
	}
	if method.Method.Name == "" {
		return nil, nil, methodDiagnostic(ctx, nil, "method", fmt.Errorf("method name is empty"))
	}
	if int(method.Method.ProtoIndex) >= len(file.Protos) {
		return nil, nil, methodDiagnostic(ctx, nil, "method", fmt.Errorf("proto index %d is out of range", method.Method.ProtoIndex))
	}
	proto := file.Protos[method.Method.ProtoIndex]
	descriptor, err := methodDescriptor(proto)
	if err != nil {
		return nil, nil, methodDiagnostic(ctx, nil, "method", err)
	}
	if err := classfilebuilder.ValidateMethodSymbol(method.Method.Name, descriptor); err != nil {
		return nil, nil, methodDiagnostic(ctx, nil, "method", err)
	}
	if incomingWords(proto, method.AccessFlags) > 255 {
		return nil, nil, methodDiagnostic(ctx, nil, "method", fmt.Errorf("parameter word count plus receiver exceeds 255"))
	}
	access, err := methodAccess(method.AccessFlags, method.Method.Name)
	if err != nil {
		return nil, nil, methodDiagnostic(ctx, nil, "method", err)
	}
	declarationOnly := method.AccessFlags&(dexAbstract|dexNative) != 0
	if declarationOnly && method.Code != nil {
		return nil, nil, methodDiagnostic(ctx, nil, "method", fmt.Errorf("abstract/native method has code"))
	}
	if !declarationOnly && method.Code == nil {
		return nil, nil, methodDiagnostic(ctx, nil, "method", fmt.Errorf("concrete method has no code"))
	}
	if method.Method.Name == "<init>" {
		if method.AccessFlags&dexStatic != 0 || proto.ReturnType != "V" {
			return nil, nil, methodDiagnostic(ctx, nil, "method", fmt.Errorf("constructor must be non-static and return void"))
		}
	} else if method.AccessFlags&dexConstructor != 0 && method.Method.Name != "<clinit>" {
		return nil, nil, methodDiagnostic(ctx, nil, "method", fmt.Errorf("constructor access flag is set on a non-initializer method"))
	}
	if method.Method.Name == "<clinit>" {
		if method.AccessFlags&dexStatic == 0 || len(proto.Parameters) != 0 || proto.ReturnType != "V" {
			return nil, nil, methodDiagnostic(ctx, nil, "method", fmt.Errorf("class initializer must be static with descriptor ()V"))
		}
	}
	if err := validateInterfaceMethodShape(class, method, builder.Version()); err != nil {
		return nil, nil, methodDiagnostic(ctx, nil, "method", err)
	}

	var built *ir.Method
	var stub *StubbedMethod
	var recovery *Recovery
	var recoveryCause error
	if !declarationOnly {
		built, err = ir.Build(ir.Input{File: file, Class: class, Method: method, SkipFileValidation: options.FileValidated})
		if built != nil {
			defer built.Release()
		}
		if err != nil {
			if report.IsUnsupported(err) && (policy == StubUnsupportedMethods || policy == Recover) {
				var capability *report.CapabilityError
				if !errors.As(err, &capability) {
					return nil, nil, err
				}
				stub = &StubbedMethod{
					Method:     method.Method.Name,
					Descriptor: descriptor,
					Feature:    capability.Feature,
					Message:    capability.Error(),
				}
			} else if policy == Recover {
				msg := err.Error()
				stub = &StubbedMethod{
					Method:     method.Method.Name,
					Descriptor: descriptor,
					Feature:    "method-body-recovery",
					Message:    msg,
				}
				recovery = &Recovery{
					Code:       "method.body_stubbed",
					Action:     "stub_method",
					Scope:      "method",
					Member:     method.Method.Name,
					Descriptor: descriptor,
					Feature:    "method-body-recovery",
					Message:    msg,
				}
				recoveryCause = err
			} else {
				return nil, nil, err
			}
		}
	}

	member := builder.AddMethod(access, method.Method.Name, descriptor)
	if method.Signature != "" {
		builder.SetMethodSignature(member, method.Signature)
	}
	if annotations := methodAnnotationsOf(class, method.MethodIndex); len(annotations) > 0 {
		translated, err := translateAnnotations(file, annotations)
		if err != nil {
			return nil, nil, methodDiagnostic(ctx, nil, "method annotation", err)
		}
		if translated.signature != "" {
			builder.SetMethodSignature(member, translated.signature)
		}
		if len(translated.throws) > 0 {
			builder.SetMethodExceptions(member, translated.throws)
		}
		if translated.defaultVal != nil {
			builder.SetMethodAnnotationDefault(member, *translated.defaultVal)
		}
		for index, annotation := range translated.annotations {
			builder.AddMethodAnnotation(member, annotation, translated.visible[index])
		}
	}
	if parameters := parameterAnnotationsOf(class, method.MethodIndex); len(parameters) > 0 {
		if len(parameters) != len(proto.Parameters) {
			if policy == Recover {
				if method.Method.Name == "<init>" && len(parameters) < len(proto.Parameters) {
					aligned := make([][]model.Annotation, len(proto.Parameters))
					copy(aligned[len(proto.Parameters)-len(parameters):], parameters)
					converted, visible, err := translateParameterAnnotations(file, aligned, len(proto.Parameters))
					if err == nil {
						builder.SetMethodParameterAnnotations(member, converted, visible)
					}
				}
			} else {
				_, _, err := translateParameterAnnotations(file, parameters, len(proto.Parameters))
				return nil, nil, methodDiagnostic(ctx, nil, "parameter annotation", err)
			}
		} else {
			converted, visible, err := translateParameterAnnotations(file, parameters, len(proto.Parameters))
			if err != nil {
				return nil, nil, methodDiagnostic(ctx, nil, "parameter annotation", err)
			}
			builder.SetMethodParameterAnnotations(member, converted, visible)
		}
	}
	if declarationOnly {
		return nil, nil, nil
	}
	if stub != nil {
		if err := emitUnsupportedStub(builder, member, stub.Message); err != nil {
			return nil, nil, methodDiagnostic(ctx, nil, "method stub", err)
		}
		return stub, recovery, recoveryCause
	}
	lowerer := methodLowerer{
		file:      file,
		class:     class,
		encoded:   method,
		method:    built,
		builder:   builder,
		code:      member.Code(),
		homeBase:  incomingWords(proto, method.AccessFlags),
		hierarchy: options.Hierarchy,
	}
	if err := lowerer.lower(); err != nil {
		if policy == Recover {
			member.ResetCode()
			msg := err.Error()
			if stubErr := emitUnsupportedStub(builder, member, msg); stubErr != nil {
				return nil, nil, methodDiagnostic(ctx, nil, "method stub", stubErr)
			}
			stub = &StubbedMethod{
				Method:     method.Method.Name,
				Descriptor: descriptor,
				Feature:    "method-body-recovery",
				Message:    msg,
			}
			recovery = &Recovery{
				Code:       "method.body_stubbed",
				Action:     "stub_method",
				Scope:      "method",
				Member:     method.Method.Name,
				Descriptor: descriptor,
				Feature:    "method-body-recovery",
				Message:    msg,
			}
			return stub, recovery, err
		}
		return nil, nil, err
	}
	return nil, nil, nil
}

func translateParameterAnnotations(file *model.File, parameters [][]model.Annotation, parameterCount int) ([][]classfilebuilder.Annotation, [][]bool, error) {
	if len(parameters) != parameterCount {
		return nil, nil, fmt.Errorf("parameter annotation count %d does not match descriptor parameter count %d", len(parameters), parameterCount)
	}
	converted := make([][]classfilebuilder.Annotation, len(parameters))
	visible := make([][]bool, len(parameters))
	for index, set := range parameters {
		converted[index] = make([]classfilebuilder.Annotation, 0, len(set))
		visible[index] = make([]bool, 0, len(set))
		for _, annotation := range set {
			if isSystemAnnotation(annotation) {
				continue
			}
			value, err := builderAnnotation(file, annotation)
			if err != nil {
				return nil, nil, err
			}
			converted[index] = append(converted[index], value)
			visible[index] = append(visible[index], annotation.Visibility == model.AnnotationRuntime)
		}
	}
	return converted, visible, nil
}

func emitUnsupportedStub(builder *classfilebuilder.Class, member *classfilebuilder.Method, reason string) error {
	const exception = "java/lang/UnsupportedOperationException"
	reason = sanitizeStubReason(reason)
	classIndex, err := builder.Pool().Class(exception)
	if err != nil {
		return err
	}
	messageIndex, err := builder.Pool().String("javajive dex2jar stub: " + reason)
	if err != nil {
		return err
	}
	constructor, err := builder.Pool().Methodref(exception, "<init>", "(Ljava/lang/String;)V")
	if err != nil {
		return err
	}
	member.Code().CP(classfilebuilder.NEW, classIndex).
		Emit(classfilebuilder.DUP).
		LDC(messageIndex).
		CP(classfilebuilder.INVOKESPECIAL, constructor).
		Emit(classfilebuilder.ATHROW)
	return nil
}

func sanitizeStubReason(reason string) string {
	reason = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, reason)
	runes := []rune(strings.TrimSpace(reason))
	if len(runes) > 240 {
		runes = runes[:240]
	}
	return string(runes)
}

func methodDescriptor(proto model.Proto) (string, error) {
	var descriptor strings.Builder
	descriptor.WriteByte('(')
	for _, parameter := range proto.Parameters {
		if parameter == "V" {
			return "", fmt.Errorf("void method parameter")
		}
		if _, err := fieldKind(parameter); err != nil {
			return "", fmt.Errorf("parameter descriptor: %w", err)
		}
		descriptor.WriteString(parameter)
	}
	descriptor.WriteByte(')')
	if proto.ReturnType == "V" {
		descriptor.WriteByte('V')
	} else {
		if _, err := fieldKind(proto.ReturnType); err != nil {
			return "", fmt.Errorf("return descriptor: %w", err)
		}
		descriptor.WriteString(proto.ReturnType)
	}
	return descriptor.String(), nil
}

func incomingWords(proto model.Proto, flags uint32) uint16 {
	words := 0
	for _, parameter := range proto.Parameters {
		words += descriptorWords(parameter)
	}
	if flags&dexStatic == 0 {
		words++
	}
	return uint16(words)
}

// descriptorWords is the JVM local and DEX register width of a descriptor.
func descriptorWords(descriptor string) int {
	if len(descriptor) == 1 && (descriptor[0] == 'J' || descriptor[0] == 'D') {
		return 2
	}
	return 1
}

func superclassName(class *model.Class) (string, error) {
	if class.Descriptor == "Ljava/lang/Object;" {
		if class.Superclass != "" {
			return "", fmt.Errorf("java/lang/Object must not declare a superclass")
		}
		return "", nil
	}
	if class.Superclass == "" {
		return "", fmt.Errorf("non-Object class has no superclass")
	}
	return objectInternalName(class.Superclass)
}

func objectInternalName(descriptor string) (string, error) {
	if !strings.HasPrefix(descriptor, "L") || !strings.HasSuffix(descriptor, ";") {
		return "", fmt.Errorf("descriptor %q is not an object type", descriptor)
	}
	return ir.InternalName(descriptor)
}

// memberOwnerName converts a member owner. Array descriptors are legal owners
// for methods (javac emits invokevirtual on a class constant such as "[I" for
// array clone), while fields only ever belong to object types.
func memberOwnerName(descriptor string) (string, error) {
	if strings.HasPrefix(descriptor, "[") {
		return descriptor, nil
	}
	return objectInternalName(descriptor)
}

func classAccess(flags uint32) (uint16, error) {
	const allowed = dexPublic | dexFinal | dexInterface | dexAbstract | dexSynthetic | dexAnnotation | dexEnum
	if flags&^allowed != 0 {
		return 0, fmt.Errorf("unsupported class access flags 0x%x", flags&^allowed)
	}
	access := uint16(flags)
	if flags&dexInterface == 0 {
		access |= classfilebuilder.ACC_SUPER
	} else if flags&dexAbstract == 0 {
		return 0, fmt.Errorf("interface is not abstract")
	}
	if flags&dexAnnotation != 0 && flags&dexInterface == 0 {
		return 0, fmt.Errorf("annotation is not an interface")
	}
	if flags&dexFinal != 0 && flags&dexAbstract != 0 {
		return 0, fmt.Errorf("class is both final and abstract")
	}
	if flags&dexInterface != 0 && flags&(dexFinal|dexEnum) != 0 {
		return 0, fmt.Errorf("interface has incompatible final/enum flags")
	}
	return access, nil
}

func fieldAccess(flags uint32) (uint16, error) {
	const allowed = dexPublic | dexPrivate | dexProtected | dexStatic | dexFinal | dexVolatile | dexTransient | dexSynthetic | dexEnum
	if flags&^allowed != 0 {
		return 0, fmt.Errorf("unsupported access flags 0x%x", flags&^allowed)
	}
	if err := validateVisibility(flags); err != nil {
		return 0, err
	}
	if flags&dexFinal != 0 && flags&dexVolatile != 0 {
		return 0, fmt.Errorf("field is both final and volatile")
	}
	return uint16(flags), nil
}

func validateInterfaceFieldShape(class *model.Class, flags uint32) error {
	if class.AccessFlags&dexInterface == 0 {
		return nil
	}
	const required = dexPublic | dexStatic | dexFinal
	const allowed = required | dexSynthetic
	if flags&required != required || flags&^allowed != 0 {
		return fmt.Errorf("interface field must be public static final with only synthetic as an optional flag")
	}
	return nil
}

func validateInterfaceMethodShape(class *model.Class, method *model.EncodedMethod, version uint16) error {
	if class.AccessFlags&dexInterface == 0 {
		return nil
	}
	if method.Method.Name == "<clinit>" {
		return nil
	}
	if method.Method.Name == "<init>" {
		return fmt.Errorf("interface must not declare an instance constructor")
	}
	if version < classfilebuilder.VersionJava8 {
		const required = dexPublic | dexAbstract
		const allowed = required | dexBridge | dexVarargs | dexSynthetic
		if method.AccessFlags&required != required || method.AccessFlags&^allowed != 0 {
			return fmt.Errorf("Java 5 interface method must be public abstract with only bridge, varargs, and synthetic as optional flags")
		}
		return nil
	}
	if version >= classfilebuilder.VersionJava9 {
		const allowed = dexPublic | dexPrivate | dexStatic | dexAbstract | dexStrict | dexBridge | dexVarargs | dexSynthetic
		vis := method.AccessFlags & (dexPublic | dexPrivate)
		if vis == 0 || vis == (dexPublic|dexPrivate) || method.AccessFlags&^allowed != 0 {
			return fmt.Errorf("Java 9 interface method has illegal access flags")
		}
		if method.AccessFlags&dexPrivate != 0 && method.AccessFlags&dexAbstract != 0 {
			return fmt.Errorf("private interface method cannot be abstract")
		}
		if method.AccessFlags&dexAbstract == 0 && method.Code == nil {
			return fmt.Errorf("interface method has neither code nor the abstract flag")
		}
		return nil
	}
	const allowed = dexPublic | dexStatic | dexAbstract | dexStrict | dexBridge | dexVarargs | dexSynthetic
	if method.AccessFlags&dexPublic == 0 || method.AccessFlags&^allowed != 0 {
		return fmt.Errorf("Java 8 interface method has illegal access flags")
	}
	if method.AccessFlags&dexAbstract == 0 && method.Code == nil {
		return fmt.Errorf("interface method has neither code nor the abstract flag")
	}
	return nil
}

func methodAccess(flags uint32, name string) (uint16, error) {
	const allowed = dexPublic | dexPrivate | dexProtected | dexStatic | dexFinal | dexSynchronized | dexBridge | dexVarargs | dexNative | dexAbstract | dexStrict | dexSynthetic | dexConstructor | dexDeclaredSynchronized
	if flags&^allowed != 0 {
		return 0, fmt.Errorf("unsupported access flags 0x%x", flags&^allowed)
	}
	if err := validateVisibility(flags); err != nil {
		return 0, err
	}
	if flags&dexAbstract != 0 && flags&(dexPrivate|dexStatic|dexFinal|dexSynchronized|dexNative|dexStrict|dexDeclaredSynchronized) != 0 {
		return 0, fmt.Errorf("abstract method has incompatible access flags")
	}
	if name == "<clinit>" {
		// The JVM ignores class-initializer access flags except ACC_STATIC, and
		// DEX compilers routinely set public/private/synthetic/constructor bits
		// that carry no JVM meaning.
		return classfilebuilder.ACC_STATIC, nil
	}
	if flags&dexSynchronized != 0 && flags&dexNative == 0 {
		return 0, fmt.Errorf("DEX synchronized flag requires native method")
	}
	if flags&dexConstructor != 0 && name != "<init>" && name != "<clinit>" {
		return 0, fmt.Errorf("constructor access flag is set on %q", name)
	}
	if name == "<init>" && flags&(dexStatic|dexFinal|dexSynchronized|dexBridge|dexNative|dexAbstract|dexStrict|dexDeclaredSynchronized) != 0 {
		return 0, fmt.Errorf("constructor has incompatible access flags")
	}
	access := uint16(flags & 0xffff)
	if flags&dexDeclaredSynchronized != 0 {
		access |= classfilebuilder.ACC_SYNCHRONIZED
	}
	return access, nil
}

func validateVisibility(flags uint32) error {
	visibility := flags & (dexPublic | dexPrivate | dexProtected)
	if visibility != 0 && visibility&(visibility-1) != 0 {
		return fmt.Errorf("multiple visibility flags are set")
	}
	return nil
}

func fieldKind(descriptor string) (ir.CategoryKind, error) {
	kind, err := ir.DescriptorCategory(descriptor)
	if err != nil {
		return ir.Unknown, err
	}
	if kind == ir.Unknown {
		return ir.Unknown, fmt.Errorf("invalid field descriptor %q", descriptor)
	}
	return kind, nil
}

func classDiagnostic(file *model.File, class *model.Class, op string, err error) error {
	entry, descriptor := "", ""
	if file != nil {
		entry = file.Entry
	}
	if class != nil {
		descriptor = class.Descriptor
	}
	return report.New(entry, descriptor, "", -1, op, err)
}

func methodContext(file *model.File, class *model.Class, method *model.EncodedMethod) ir.Context {
	ctx := ir.Context{}
	if file != nil {
		ctx.Entry = file.Entry
	}
	if class != nil {
		ctx.Class = class.Descriptor
	}
	if method != nil {
		ctx.Method = method.Method.Name
	}
	return ctx
}

func methodDiagnostic(ctx ir.Context, instruction *ir.Instruction, op string, err error) error {
	offset := int64(-1)
	if instruction != nil {
		offset = int64(instruction.Offset)
		if op == "" {
			op = fmt.Sprintf("%s(0x%02x)", instruction.Name, instruction.Opcode)
		}
	}
	return report.New(ctx.Entry, ctx.Class, ctx.Method, offset, op, err)
}
