package javaclassparser

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strconv"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/internal/workbudget"
)

// A physical implementation is not the source SAM declaration. This narrow
// projection covers a javac8 body with one actual factory. Physical
// captures and source SAM formals retain separate roles in each original
// lexical scope. Their entry words must remain unwritten. Shared factories,
// other metadata and other compiler profiles need separate proofs.
type lambdaParameterMetadata struct {
	object        *ClassObject
	method        *MemberInfo
	table         *UnparsedAttribute
	info          []byte
	name          string
	descriptor    string
	names         []string
	flags         []uint16
	parameters    []string
	parentNames   []string
	parent        *lambdaParameterMetadata
	words         int
	captureTypes  []string
	captures      []*nativeEnumSelectorProducer
	receiver      *nativeEnumSelectorProducer
	receiverWords int
	samDescriptor string
	factory       *lambdaSourceFactory
}

// The actual callback supplies this origin. A matching descriptor or capture
// count cannot substitute a different method, Code packet or instruction PC.
type lambdaSourceFactory struct {
	object                            *ClassObject
	method                            *MemberInfo
	code                              *CodeAttribute
	pc                                int
	sealed                            bool
	flags, nameIndex, descriptorIndex uint16
	codeBytes                         []byte
	sealedPC                          int
}

func (f *lambdaSourceFactory) same(other *lambdaSourceFactory) bool {
	return f.closed() && other.closed() && f.object == other.object && f.method == other.method && f.code == other.code && f.pc == other.pc
}

func (f *lambdaSourceFactory) closed() bool {
	if f == nil || f.object == nil || f.method == nil || f.code == nil || f.pc < 0 || f.pc >= len(f.code.Code) {
		return false
	}
	return !f.sealed || f.pc == f.sealedPC && f.method.AccessFlags == f.flags && f.method.NameIndex == f.nameIndex && f.method.DescriptorIndex == f.descriptorIndex && bytes.Equal(f.codeBytes, f.code.Code)
}

func (f *lambdaSourceFactory) seal(work *workbudget.Budget) bool {
	if !f.closed() || len(f.code.Code) > 65535 || !nativeProofWork(work, int64(len(f.code.Code))+1) || work != nil && work.CheckAlloc(int64(len(f.code.Code))+128) != nil {
		return false
	}
	f.flags, f.nameIndex, f.descriptorIndex, f.sealedPC = f.method.AccessFlags, f.method.NameIndex, f.method.DescriptorIndex, f.pc
	f.codeBytes = bytes.Clone(f.code.Code)
	f.sealed = true
	return true
}

func readLambdaParameterMetadata(object *ClassObject, method *MemberInfo, work *workbudget.Budget) (*lambdaParameterMetadata, bool) {
	if object == nil || method == nil || len(object.Methods) > 4096 || len(object.ConstantPool) > 65535 || len(method.Attributes) > 65535 || !nativeProofWork(work, int64(len(method.Attributes))+1) {
		return nil, false
	}
	var table *UnparsedAttribute
	for _, attribute := range method.Attributes {
		if raw, ok := attribute.(*UnparsedAttribute); ok {
			if raw == nil {
				return nil, false
			}
			if raw.Name == "MethodParameters" {
				if table != nil {
					return nil, false
				}
				table = raw
			}
		}
	}
	if table == nil {
		return nil, true
	}
	// ClassWriter adds ACC_SYNTHETIC to each implementation parameter. The
	// source formal controls only its name and FINAL bit (OpenJDK javac8).
	if object.MajorVersion < 52 || method.AccessFlags != 0x100a && method.AccessFlags != 0x1002 {
		return nil, false
	}
	name, named := sourceBridgeUTF8(object, method.NameIndex)
	descriptor, typed := sourceBridgeUTF8(object, method.DescriptorIndex)
	parameters, _, err := callbinding.Descriptor(descriptor)
	if !named || !typed || name == "<init>" || name == "<clinit>" || err != nil || len(parameters) == 0 || len(parameters) > 255 || table.Length != uint32(len(table.Info)) || len(table.Info) != 1+4*len(parameters) || int(table.Info[0]) != len(parameters) || !nativeProofWork(work, int64(len(table.Info))) || work != nil && work.CheckAlloc(int64(len(parameters))*192+int64(len(table.Info))) != nil {
		return nil, false
	}
	projection := &lambdaParameterMetadata{object: object, method: method, table: table, info: bytes.Clone(table.Info), name: name, descriptor: descriptor, parameters: parameters}
	if method.AccessFlags&8 == 0 {
		// The implicit receiver consumes a local word, never a descriptor or
		// MethodParameters row. Its actual factory operand is proved later.
		projection.receiverWords, projection.words = 1, 1
	}
	seen := map[string]bool{}
	nameBytes := 0
	for i, parameter := range parameters {
		entry := table.Info[1+4*i : 5+4*i]
		text, known := sourceBridgeUTF8(object, binary.BigEndian.Uint16(entry[:2]))
		flags := binary.BigEndian.Uint16(entry[2:])
		nameBytes += len(text)
		if !known || text == "_" || !class_context.PreservesJava8Identifier(text) || seen[text] || flags&^uint16(0x1010) != 0 || flags&0x1000 == 0 || nameBytes > methodParameterNamePoolPayloadLimit || !nativeProofWork(work, int64(len(text))+1) {
			return nil, false
		}
		projection.names = append(projection.names, text)
		projection.flags = append(projection.flags, flags)
		seen[text] = true
		projection.words++
		if parameter == "J" || parameter == "D" {
			projection.words++
		}
	}
	return projection, projection.words <= 255
}

func (p *lambdaParameterMetadata) schemaMatches(object *ClassObject, method *MemberInfo, work *workbudget.Budget) bool {
	if p == nil || p.object != object || p.method != method || p.factory != nil {
		return false
	}
	fresh, known := readLambdaParameterMetadata(object, method, work)
	return known && fresh != nil && fresh.table == p.table && bytes.Equal(fresh.info, p.info) && fresh.name == p.name && fresh.descriptor == p.descriptor && fresh.words == p.words && fresh.receiverWords == p.receiverWords && slices.Equal(fresh.names, p.names) && slices.Equal(fresh.flags, p.flags) && slices.Equal(fresh.parameters, p.parameters)
}

// Metadata is admitted only as a regeneration requirement on the actual body
// request. It grants no capture, access, lexical membership or publication role.
func (c *ClassObjectDumper) originalLambdaParameterMetadata(method *MemberInfo, work *workbudget.Budget) (*lambdaParameterMetadata, bool) {
	return c.originalLambdaParameterMetadataAtFactory(method, nil, work)
}

func (c *ClassObjectDumper) originalLambdaParameterMetadataAtFactory(method *MemberInfo, factory *lambdaSourceFactory, work *workbudget.Budget) (*lambdaParameterMetadata, bool) {
	if factory != nil && !factory.sealed {
		// Older callback callers can reopen an already unique original site.
		// A loose origin never selects among copies: the legacy query must
		// independently find one sealed factory and match that exact origin.
		projection, known := c.lambdaParameterMetadataInScope(method, work, map[*MemberInfo]bool{})
		if !known || projection != nil && !projection.factory.same(factory) {
			return nil, false
		}
		return projection, true
	}
	return c.lambdaParameterMetadataInFactoryScope(method, work, map[*MemberInfo]bool{}, factory)
}

// The original factory edges, rather than implementation name prefixes, define
// nested lexical scopes. Follow each unique edge to an ordinary source method;
// cycles, shared factories and an exhausted depth/work budget remain unknown.
func (c *ClassObjectDumper) lambdaParameterMetadataInScope(method *MemberInfo, work *workbudget.Budget, active map[*MemberInfo]bool) (*lambdaParameterMetadata, bool) {
	return c.lambdaParameterMetadataInFactoryScope(method, work, active, nil)
}

func (c *ClassObjectDumper) retainLambdaParameterMetadataAllowed(flags uint16) bool {
	return c != nil && c.obj != nil && c.obj.MajorVersion >= 52 &&
		c.options.RetainUnprovedSource &&
		sourceLambdaImplementationFlags(flags)

}

func (c *ClassObjectDumper) lambdaParameterMetadataInFactoryScope(method *MemberInfo, work *workbudget.Budget, active map[*MemberInfo]bool, factory *lambdaSourceFactory) (*lambdaParameterMetadata, bool) {
	projection, known := c.lambdaParameterMetadataInFactoryScopeStrict(method, work, active, factory)
	if !known && c.precisionLambdaParametersClosed(method, work) {
		return nil, true
	}
	if known || c == nil || !c.options.RetainUnprovedSource || c.checkWork() != nil {
		return projection, known
	}
	// A parameter table names the physical formals; it carries no behavior. When
	// the selected compiler cannot regenerate it, a retained-unproved request
	// keeps the arrow with its canonical synthesized formal names. Requests with
	// RetainUnprovedSource=false never take this branch.
	return nil, true
}

// The table describes a private implementation, and the source SAM has its
// own formals. Discarding the table requires closure of the implementation's
// original linkage and reflective uses.
func (c *ClassObjectDumper) precisionLambdaParametersClosed(method *MemberInfo, work *workbudget.Budget) bool {
	if c == nil || c.obj == nil || method == nil || c.options.Mode != Precision ||
		c.options.SourceCompiler.effective() != ModernJavac || c.artifactLambdaMetadataAllowed() ||
		!sourceLambdaImplementationFlags(method.AccessFlags) {
		return false
	}
	textWork := int64(0)
	_, present, err := sourceParameterRows(c.obj, method, work, &textWork)
	return present && err == nil && c.lambdaOriginalNestUsesClosed(method, work) &&
		nativeLambdaBodyUseProjectionForFactories(c.obj, method, work, nil, nil, true, c.serializableArrowImplementationClosed(method), true, c.allowRetainedSerializableLambda(work), nil)
}

func (c *ClassObjectDumper) lambdaParameterMetadataInFactoryScopeStrict(method *MemberInfo, work *workbudget.Budget, active map[*MemberInfo]bool, factory *lambdaSourceFactory) (*lambdaParameterMetadata, bool) {
	if c == nil {
		return nil, false
	}
	if len(active) >= methodSourceLambdaDepthLimit || active[method] || !nativeProofWork(work, 1) {
		return nil, false
	}
	active[method] = true
	defer delete(active, method)
	projection, known := readLambdaParameterMetadata(c.obj, method, work)
	if !known {
		return projection, known
	}
	if projection == nil {
		if c.options.SourceCompiler == NativeJavac8 && (c.options.TargetSourceVersion != 8 || !native8UnmarkedLambdaParametersClosed(c.obj, method, work)) {
			return nil, false
		}
		return nil, true
	}
	compilerClosed := c.options.SourceCompiler == NativeJavac8 && c.options.TargetSourceVersion == 8 ||
		(c.artifactLambdaMetadataAllowed() || c.retainLambdaParameterMetadataAllowed(method.AccessFlags)) && sourceLambdaImplementationFlags(method.AccessFlags)
	if !compilerClosed || !native8LambdaParameterCompilerFlagClosed(c.obj, work) || !nativeLambdaBodyUseProjectionWithOptions(c.obj, method, work, projection, factory, false, c.allowRetainedSerializableLambda(work)) || projection.factory == nil {
		return nil, false
	}
	factoryName, named := lambdaFactoryNameComponent(projection.factory)
	// This is a compiler-name regeneration constraint after the actual factory
	// proof. A name prefix alone never identifies a lambda implementation.
	prefix := "lambda$" + factoryName + "$"
	if !named || !strings.HasPrefix(projection.name, prefix) {
		return nil, false
	}
	ordinal := strings.TrimPrefix(projection.name, prefix)
	index, err := strconv.ParseUint(ordinal, 10, 32)
	if err != nil || ordinal != strconv.FormatUint(index, 10) || index >= uint64(len(c.obj.Methods)) {
		return nil, false
	}
	parentDescriptor, typed := sourceBridgeUTF8(c.obj, projection.factory.method.DescriptorIndex)
	// Reuse the ordinary declaration reader without borrowing another proof
	// caller's budget. This query mutates neither the dumper nor its input.
	var parentNames []string
	if projection.factory.method.AccessFlags == 0x100a || projection.factory.method.AccessFlags == 0x1002 {
		projection.parent, known = c.lambdaParameterMetadataInScope(projection.factory.method, work, active)
		if !known || projection.parent == nil {
			return nil, false
		}
		parentNames = projection.parent.names
	} else {
		reader := ClassObjectDumper{obj: c.obj, Work: work}
		parentNames, known = reader.originalOrdinaryMethodParameterNames(projection.factory.method, parentDescriptor)
	}
	if !typed || !known {
		return nil, false
	}
	if !c.native8LambdaParameterCaptures(projection, parentDescriptor, parentNames, work) {
		return nil, false
	}
	projection.parentNames = slices.Clone(parentNames)
	if projection.parent != nil {
		if !nativeProofWork(work, int64(len(projection.parent.parentNames))+1) || work != nil && work.CheckAlloc(int64(len(parentNames)+len(projection.parent.parentNames))*32) != nil {
			return nil, false
		}
		for _, name := range projection.parent.parentNames {
			if !slices.Contains(projection.parentNames, name) {
				projection.parentNames = append(projection.parentNames, name)
			}
		}
	}
	for i, operand := range projection.captures {
		if operand.local != nil || lambdaParameterFieldCapture(operand) {
			if slices.Contains(projection.parentNames, projection.names[i]) || !nativeProofWork(work, 1) {
				return nil, false
			}
			projection.parentNames = append(projection.parentNames, projection.names[i])
		}
	}
	for _, name := range projection.names[len(projection.captures):] {
		if slices.Contains(projection.parentNames, name) {
			return nil, false
		}
	}
	return projection, true
}

// Absence constrains regeneration too. Any nonempty original parameter table
// requires native javac8's class-wide -parameters flag. Under that flag an
// emitted lambda implementation with physical parameters receives a table,
// even when the input implementation had none. Zero-parameter implementations
// remain table-free, but other ordinary headers must still agree on the flag.
func native8UnmarkedLambdaParametersClosed(object *ClassObject, method *MemberInfo, work *workbudget.Budget) bool {
	if object == nil || method == nil || len(object.Methods) > 4096 || !nativeProofWork(work, int64(len(object.Methods))+1) {
		return false
	}
	descriptor, typed := sourceBridgeUTF8(object, method.DescriptorIndex)
	if !typed || len(descriptor) > 65535 || !nativeProofWork(work, int64(len(descriptor))+1) || work != nil && work.CheckAlloc(int64(len(descriptor))*32+256) != nil {
		return false
	}
	parameters, _, err := callbinding.Descriptor(descriptor)
	if err != nil || len(parameters) > 255 {
		return false
	}
	requiresNames := false
	for _, original := range object.Methods {
		if original == nil || len(original.Attributes) > 65535 || !nativeProofWork(work, int64(len(original.Attributes))+1) {
			return false
		}
		for _, attribute := range original.Attributes {
			if table, ok := attribute.(*UnparsedAttribute); ok {
				if table == nil {
					return false
				}
				if table.Name != "MethodParameters" {
					continue
				}
				if len(table.Info) == 0 || table.Length != uint32(len(table.Info)) || len(table.Info) != 1+4*int(table.Info[0]) || !nativeProofWork(work, int64(len(table.Info))) {
					return false
				}
				requiresNames = requiresNames || table.Info[0] != 0
			}
		}
	}
	return !requiresNames || len(parameters) == 0 && native8LambdaParameterCompilerFlagClosed(object, work)
}

// javac8's -parameters option applies to every source method declaration.
// Regenerating an implementation table must not also invent observable names
// on another original ordinary header that had no table or unnamed entries.
// This necessary class-wide condition grants no binding or declaration role;
// compiler-owned headers retain their separate regeneration proofs.
func native8LambdaParameterCompilerFlagClosed(object *ClassObject, work *workbudget.Budget) bool {
	if object == nil || len(object.Methods) > 4096 || !nativeProofWork(work, int64(len(object.Methods))+1) {
		return false
	}
	for _, method := range object.Methods {
		if method == nil || len(method.Attributes) > 65535 || !nativeProofWork(work, 1) {
			return false
		}
		if method.AccessFlags&(0x1000|0x0040) != 0 {
			continue
		}
		descriptor, typed := sourceBridgeUTF8(object, method.DescriptorIndex)
		if !typed || len(descriptor) > 65535 || !nativeProofWork(work, int64(len(descriptor)+len(method.Attributes))+1) || work != nil && work.CheckAlloc(int64(len(descriptor))*32+256) != nil {
			return false
		}
		parameters, _, err := callbinding.Descriptor(descriptor)
		if err != nil || len(parameters) > 255 {
			return false
		}
		if len(parameters) == 0 {
			continue
		}
		var table *UnparsedAttribute
		for _, attribute := range method.Attributes {
			if raw, ok := attribute.(*UnparsedAttribute); ok {
				if raw == nil {
					return false
				}
				if raw.Name == "MethodParameters" {
					if table != nil {
						return false
					}
					table = raw
				}
			}
		}
		if table == nil || table.Length != uint32(len(table.Info)) || len(table.Info) != 1+4*len(parameters) || int(table.Info[0]) != len(parameters) || !nativeProofWork(work, int64(len(table.Info))) {
			return false
		}
		for i := range parameters {
			name, known := sourceBridgeUTF8(object, binary.BigEndian.Uint16(table.Info[1+4*i:3+4*i]))
			if !known || name == "" || !nativeProofWork(work, int64(len(name))+1) {
				return false
			}
		}
	}
	return true
}
