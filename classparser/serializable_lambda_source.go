package javaclassparser

import (
	"strconv"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

var serializableMetafactory = core.BootstrapIdentity{Owner: "java.lang.invoke.LambdaMetafactory", Name: "altMetafactory", Descriptor: "(Ljava/lang/invoke/MethodHandles$Lookup;Ljava/lang/String;Ljava/lang/invoke/MethodType;[Ljava/lang/Object;)Ljava/lang/invoke/CallSite;", RefKind: 6}

// The core callback normally dispatches a certified static reference. An
// arrow receipt selects its normal lambda renderer for this factory only.
func init() {
	render := core.FamilyAdapter(core.FamilyLambda)
	core.SetFamilyAdapter(core.FamilyLambda, func(req core.CallSiteRequest, d *core.Decompiler, sim core.StackSimulation, result types.JavaType) core.DispatchResult {
		if d == nil || d.SerializableLambdaSource == nil || !req.Identity.Equal(serializableMetafactory) {
			return render(req, d, sim, result)
		}
		source := d.SerializableLambdaSource
		packet, known := source(req)
		if !known || packet.Metadata != nil || packet.Retain != nil || packet.Target.Owner == "" {
			return render(req, d, sim, result)
		}
		// The original deserializer and the exact synthetic target have
		// already closed. Keep the ordinary arrow and marker construction.
		retained := d.RetainUnprovedSource
		d.RetainUnprovedSource = true
		d.SerializableLambdaSource = nil
		defer func() {
			d.RetainUnprovedSource = retained
			d.SerializableLambdaSource = source
		}()
		out := render(req, d, sim, result)
		if out.Status != "" {
			return out
		}
		value := values.UnpackSoltValue(out.Value)
		if intersection, ok := value.(*values.LambdaIntersection); ok {
			value = values.UnpackSoltValue(intersection.Value)
		}
		if arrow, ok := value.(*values.CustomValue); ok && !arrow.IsMethodRef && arrow.Flag == "lambda" && arrow.WriteFunc != nil {
			// Expose the factory to the original unchanged-parameter proof.
			// Its intersection is restored on the completed return value.
			arrow.RequireLambdaParameterNames()
			if !strings.HasPrefix(req.CallSiteDescriptor, "()") {
				out.Value = arrow
			}
			return out
		}
		return core.DispatchResult{Status: "unsupported", Family: core.FamilyLambda, Identity: req.Identity, Reason: "serialized factory did not produce a proved lambda body", DiagnosticCode: core.DiagBootstrapUnknown}
	})
}

type serializableReferencePacket struct {
	plan  *serializableReferenceProtocol
	index int
}

type serializableReferenceMethodGraph struct {
	plan          *serializableReferenceProtocol
	method        *MemberInfo
	code          *CodeAttribute
	counts        map[*serializableReferencePacket]int
	renderedBody  string
	publishedCode string
}

// A direct serialized handle must name the actual ordinary declaring member.
// Merely finding an inherited method is insufficient: javac could emit the
// ancestor's handle, changing the SerializedLambda implementation identity.
// This is distinct from the local synthetic-body ownership query used by arrows.
func (c *ClassObjectDumper) serializableReferenceOriginalTarget(target nativeLambdaHandleTarget) bool {
	if c == nil || c.obj == nil || target.name == "<init>" || target.name == "<clinit>" {
		return false
	}
	object, known := c.resolveBridgeClass(target.owner)
	if !known || object == nil || object.GetClassName() != target.owner || (object.AccessFlags&0x0200 != 0) != target.interfaceRef || len(object.Methods) > 4096 || !nativeProofWork(c.Work, int64(len(object.Methods))+1) {
		return false
	}
	if object != c.obj {
		// The first external domain consists of actual top-level declarations.
		// Public inner flags alone do not prove enclosing-type accessibility.
		for _, attribute := range object.Attributes {
			if table, ok := attribute.(*InnerClassesAttribute); ok {
				if table == nil || len(table.Classes) > 4096 {
					return false
				}
				for _, row := range table.Classes {
					if row == nil || !nativeProofWork(c.Work, 1) {
						return false
					}
					owner, known := sourceBridgeClassName(object, row.InnerClassInfoIndex)
					if !known || owner == target.owner {
						return false
					}
				}
			}
		}
	}
	matches := 0
	for _, method := range object.Methods {
		if method == nil || !nativeProofWork(c.Work, 1) {
			return false
		}
		name, named := sourceBridgeUTF8(object, method.NameIndex)
		descriptor, typed := sourceBridgeUTF8(object, method.DescriptorIndex)
		if !named || !typed {
			return false
		}
		if name != target.name || descriptor != target.descriptor {
			continue
		}
		if method.AccessFlags&8 == 0 || method.AccessFlags&(0x1000|0x0040|0x0400) != 0 {
			return false
		}
		matches++
	}
	return matches == 1
}

func (c *ClassObjectDumper) prepareSerializableReferenceProtocol() {
	if c == nil || c.serializableReferenceReady {
		return
	}
	c.serializableReferenceReady = true
	if c.obj == nil {
		return
	}
	level := core.EffectiveTargetSource(c.options.TargetSourceVersion, c.obj.MajorVersion)
	arrows := c.options.Mode == Precision && c.options.SourceCompiler.effective() == ModernJavac
	if (level != 8 && !arrows) || level < 8 || level > 21 || (c.options.SourceCompiler != "" && c.options.SourceCompiler != ModernJavac && c.options.SourceCompiler != NativeJavac8) {
		return
	}
	hasHelper := false
	for _, method := range c.obj.Methods {
		if method == nil || !nativeProofWork(c.Work, 1) {
			return
		}
		name, known := sourceBridgeUTF8(c.obj, method.NameIndex)
		if known && name == "$deserializeLambda$" {
			hasHelper = true
		}
	}
	if !hasHelper {
		return
	}
	plan := buildSerializableLambdaProtocol(c.obj, c.Work, arrows)
	if !c.serializableLambdaTargetsClosed(plan, level) {
		return
	}
	c.serializableReferencePlan = plan
	c.serializableReferencePackets = map[int]*serializableReferencePacket{}
}

func (c *ClassObjectDumper) serializableLambdaTargetsClosed(plan *serializableReferenceProtocol, level int) bool {
	if plan == nil || !serializableCapturingNameWritable(plan.owner) || !c.serializableOtherFactoriesClosed(plan) {
		return false
	}
	provider := c.buildInvocationMetadata()
	ordinals := map[string]int{}
	checked := map[*MemberInfo]bool{}
	for _, site := range plan.sites {
		tuple := site.tuple
		if tuple.arrow == nil {
			if level != 8 || !c.serializableReferenceOriginalTarget(tuple.implementation) {
				return false
			}
			continue
		}
		if _, complete := core.LambdaInterfaceSerializable(provider, tuple.functional, c.Work); !complete {
			return false
		}
		if checked[tuple.arrow] || !c.serializableArrowIdentityClosed(site, provider, ordinals) {
			return false
		}
		if !c.lambdaOriginalNestUsesClosed(tuple.arrow, c.Work) || !c.lambdaOriginalNestUsesClosed(plan.helper, c.Work) ||
			!nativeLambdaBodyUseProjectionWithPolicy(c.obj, tuple.arrow, c.Work, nil, nil, true, true, true) {
			return false
		}
		textWork := int64(0)
		if _, _, err := sourceParameterRows(c.obj, tuple.arrow, c.Work, &textWork); err != nil {
			return false
		}
		checked[tuple.arrow] = true
	}
	return true
}

// SerializedLambda carries the implementation name. Its compiler hash can
// depend on captured local names, even when those names are absent from the
// class file. Close direct-return factories with denotable method types and
// named entry-parameter captures before replacing their deserializer routes.
func (c *ClassObjectDumper) serializableArrowIdentityClosed(site serializableReferenceSite, provider callbinding.Provider, ordinals map[string]int) bool {
	name, named := sourceBridgeUTF8(c.obj, site.method.NameIndex)
	descriptor, typed := sourceBridgeUTF8(c.obj, site.method.DescriptorIndex)
	params, result, err := callbinding.Descriptor(descriptor)
	captures, functional, captureErr := callbinding.Descriptor(site.tuple.descriptor)
	if !named || !typed || !class_context.PreservesJava8Identifier(name) || site.method.AccessFlags&0x1040 != 0 ||
		err != nil || captureErr != nil || len(captures) != 0 && result != functional {
		return false
	}
	hashDescriptor := descriptor
	hashParams := params
	for _, a := range site.method.Attributes {
		if attr, ok := a.(*SignatureAttribute); ok {
			sig, ok := sourceBridgeUTF8(c.obj, attr.SignatureIndex)
			generic, _, valid := desugaredMethodTypes(sig)
			if !ok || !valid || len(generic) != len(params) {
				return false
			}
			hashDescriptor, hashParams = sig, generic
		}
	}
	samOwner, known := serializableArrowSAMOwner(provider, site.tuple, c.Work)
	if !known {
		return false
	}
	origin, ops, known := serializableOriginalCode(c.obj, site.method, c.Work)
	if !known || origin != site.code {
		return false
	}
	if len(captures) != 0 {
		if len(ops) < len(captures)+2 || len(origin.ExceptionTable) != 0 || !nativeEnumOpcode(ops[len(captures)], core.OP_INVOKEDYNAMIC) ||
			int(ops[len(captures)].CurrentOffset) != site.pc || !nativeEnumOpcode(ops[len(ops)-1], core.OP_ARETURN) {
			return false
		}
		for _, op := range ops[len(captures)+1 : len(ops)-1] {
			if !nativeEnumOpcode(op, core.OP_CHECKCAST) {
				return false
			}
		}
	}
	key := hashDescriptor + ":" + strings.ReplaceAll(samOwner, "/", ".") + " "
	first, slot := 0, 0
	if site.method.AccessFlags&8 == 0 {
		slot = 1
	}
	if site.tuple.kind != 6 {
		if slot != 1 || len(captures) == 0 || core.GetRetrieveIdx(ops[0]) != 0 || !constructorMotionLoad(ops[0], captures[0]) {
			return false
		}
		first = 1
	}
	if len(captures) > first {
		names, known := c.ordinarySourceParameterNames(site.method, descriptor)
		if !known || len(names) != len(params) {
			return false
		}
		indices := map[int]int{}
		for i, parameter := range params {
			indices[slot] = i
			slot += constructorEffectType(parameter).width()
		}
		for i := first; i < len(captures); i++ {
			parameter, known := indices[core.GetRetrieveIdx(ops[i])]
			if !known || params[parameter] != captures[i] || !constructorMotionLoad(ops[i], captures[i]) {
				return false
			}
			key += hashParams[parameter] + " " + names[parameter] + ","
		}
	}
	expected := "lambda$" + name + "$" + strconv.FormatUint(uint64(serializableStringHash(key)), 16)
	ordinals[expected]++
	return site.tuple.implementation.name == expected+"$"+strconv.Itoa(ordinals[expected])
}

func serializableArrowSAMOwner(provider callbinding.Provider, tuple serializableReferenceTuple, work *workbudget.Budget) (string, bool) {
	seen := map[string]bool{"java/lang/Object": true}
	pending := []string{tuple.functional}
	owner := ""
	for len(pending) > 0 {
		name := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[name] {
			continue
		}
		if len(seen) >= 128 || !nativeProofWork(work, 1) {
			return "", false
		}
		seen[name] = true
		declaration, known := provider(name)
		if !known || declaration.Name != name || !declaration.IsInterface || !declaration.MembersComplete || !declaration.ParentsComplete ||
			len(declaration.Parents) > 64 || !nativeProofWork(work, int64(len(declaration.Methods)+len(declaration.Parents))) {
			return "", false
		}
		for _, method := range declaration.Methods {
			if method.Name != tuple.name || method.Desc != tuple.sam || method.Static || method.Bridge {
				continue
			}
			if owner != "" || !method.Public || method.AccessFlagsKnown && method.AccessFlags&0x0400 == 0 {
				return "", false
			}
			owner = name
		}
		pending = append(pending, declaration.Parents...)
	}
	return owner, owner != ""
}

func (c *ClassObjectDumper) serializableArrowImplementationClosed(method *MemberInfo) bool {
	if method == nil {
		return false
	}
	c.prepareSerializableReferenceProtocol()
	if plan := c.serializableReferencePlan; plan != nil {
		for _, site := range plan.sites {
			if site.tuple.arrow == method {
				return true
			}
		}
	}
	return false
}

// CHECKCAST can materialize an operand-stack value as a source local. Keeping
// that local as the lambda's initializer changes its serialized compiler name.
// The certified factory has only ordered capture loads, casts and one return.
// Compose exactly that value chain into the return and keep its casts in order.
func (c *ClassObjectDumper) projectSerializableArrowReturn(method *MemberInfo, code *CodeAttribute, body []statements.Statement) ([]statements.Statement, bool) {
	plan := c.serializableReferencePlan
	if plan == nil {
		return body, true
	}
	var site *serializableReferenceSite
	for i := range plan.sites {
		candidate := &plan.sites[i]
		if candidate.method == method && candidate.tuple.arrow != nil && (!strings.HasPrefix(candidate.tuple.descriptor, "()") || candidate.pc == 0 && candidate.directReturn) {
			if site != nil || candidate.code != code {
				return nil, false
			}
			site = candidate
		}
	}
	if site == nil {
		return c.projectSerializableArrowLocals(method, body)
	}
	if !nativeProofWork(c.Work, int64(len(body))+1) {
		return nil, false
	}
	markers, known := c.serializableArrowMarkers(site.tuple)
	if !known {
		return nil, false
	}
	var value values.JavaValue
	var local *values.JavaRef
	var terminal *statements.ReturnStatement
	for _, statement := range body {
		switch st := statement.(type) {
		case *statements.MiddleStatement:
			if st == nil || st.Data != nil || st.Flag != "start" && st.Flag != "end" {
				return nil, false
			}
		case *statements.AssignStatement:
			if st == nil || st.ArrayMember != nil || terminal != nil {
				return nil, false
			}
			ref, ok := values.UnpackSoltValue(st.LeftValue).(*values.JavaRef)
			if !ok || ref == nil || ref.IsParam || ref.IsThis || ref.CustomValue != nil {
				return nil, false
			}
			value, ok = composeSerializableArrowReturn(st.JavaValue, value, local, markers, site.pc, 0, c.Work)
			if !ok {
				return nil, false
			}
			local = ref
		case *statements.ReturnStatement:
			if st == nil || terminal != nil {
				return nil, false
			}
			var ok bool
			value, ok = composeSerializableArrowReturn(st.JavaValue, value, local, markers, site.pc, 0, c.Work)
			if !ok {
				return nil, false
			}
			copy := *st
			copy.JavaValue = value
			terminal = &copy
		default:
			return nil, false
		}
	}
	if terminal == nil {
		return nil, false
	}
	return []statements.Statement{terminal}, true
}

func (c *ClassObjectDumper) serializableArrowMarkers(tuple serializableReferenceTuple) ([]types.JavaType, bool) {
	dynamic, known := serializableConstant(c.obj, tuple.index).(*ConstantInvokeDynamicInfo)
	if !known || dynamic == nil || c.FuncCtx == nil || c.FuncCtx.InvocationMetadata == nil {
		return nil, false
	}
	var row *BootstrapMethod
	for _, a := range c.obj.Attributes {
		if table, ok := a.(*BootstrapMethodsAttribute); ok && table != nil && int(dynamic.BootstrapMethodAttrIndex) < len(table.BootstrapMethods) {
			row = table.BootstrapMethods[dynamic.BootstrapMethodAttrIndex]
		}
	}
	constant := func(i uint16) ConstantInfo { return serializableConstant(c.obj, i) }
	if row == nil || !nativeLambdaBodyMarkerArgumentsWithOptions(row.BootstrapArguments, constant, true) {
		return nil, false
	}
	args := row.BootstrapArguments
	flags := constant(args[3]).(*ConstantIntegerInfo).Value
	provider := c.FuncCtx.InvocationMetadata
	serializable, complete := core.LambdaInterfaceSerializable(provider, tuple.functional, c.Work)
	if flags&1 == 0 || !complete {
		return nil, false
	}
	var markers []types.JavaType
	if flags&2 != 0 {
		count := int(constant(args[4]).(*ConstantIntegerInfo).Value)
		for _, index := range args[5 : 5+count] {
			name, known := sourceBridgeClassName(c.obj, index)
			if !known {
				return nil, false
			}
			serial, complete := core.LambdaInterfaceSerializable(provider, name, c.Work)
			if !complete {
				return nil, false
			}
			serializable = serializable || serial
			markers = append(markers, types.NewJavaClass(name))
		}
	}
	if !serializable {
		markers = append(markers, types.NewJavaClass("java.io.Serializable"))
	}
	return markers, true
}

func composeSerializableArrowReturn(value, prior values.JavaValue, local *values.JavaRef, markers []types.JavaType, pc, depth int, work *workbudget.Budget) (values.JavaValue, bool) {
	if depth >= 64 || !nativeProofWork(work, 1) {
		return nil, false
	}
	switch v := values.UnpackSoltValue(value).(type) {
	case *values.LambdaIntersection:
		if v == nil || v.OriginPC != pc {
			return nil, false
		}
		return composeSerializableArrowReturn(v.Value, prior, local, markers, pc, depth+1, work)
	case *values.JavaRef:
		return prior, values.SameLocal(v, local)
	case *values.CastExpression:
		if v == nil {
			return nil, false
		}
		inner, known := composeSerializableArrowReturn(v.Value, prior, local, markers, pc, depth+1, work)
		copy := *v
		copy.Value = inner
		return &copy, known
	case *values.CustomValue:
		if v == nil || local != nil || v.IsMethodRef || v.Flag != "lambda" {
			return nil, false
		}
		origin, _, known := v.OriginalLambdaFactoryEvaluation()
		if known && origin == pc && len(markers) != 0 {
			return &values.LambdaIntersection{Value: v, Primary: v.Type(), Markers: markers, OriginPC: pc}, true
		}
		return v, known && origin == pc
	}
	return nil, false
}

func serializableCapturingNameWritable(owner string) bool {
	if owner == "" || len(owner) > 65535 {
		return false
	}
	// Source-safe renaming is not a valid transformation of a serialized
	// capturing class. Check both package and binary simple name with the
	// very same identifier policy used by the concrete declaration writer.
	for _, component := range strings.Split(owner, "/") {
		if component == "" || class_context.SafeIdentifier(component) != component {
			return false
		}
	}
	return true
}

func (c *ClassObjectDumper) serializableReferenceFactorySource(method *MemberInfo, code *CodeAttribute, request core.CallSiteRequest) (core.SerializableReferenceSource, bool) {
	var none core.SerializableReferenceSource
	c.prepareSerializableReferenceProtocol()
	plan := c.serializableReferencePlan
	if plan == nil || plan.object != c.obj || c.FuncCtx == nil || c.FuncCtx.InvocationMetadata == nil || method == nil || code == nil || !request.Identity.Equal(serializableMetafactory) || request.ClassMajor != c.obj.MajorVersion || !nativeProofWork(c.Work, int64(len(plan.sites))+1) {
		return none, false
	}
	index := -1
	for i, site := range plan.sites {
		if site.method == method && site.code == code && site.pc == request.OriginPC && site.tuple.name == request.CallSiteName && site.tuple.descriptor == request.CallSiteDescriptor {
			if index != -1 {
				return none, false
			}
			index = i
		}
	}
	if index < 0 || c.Work != nil && c.Work.CheckAlloc(512) != nil {
		return none, false
	}
	site := plan.sites[index]
	impl := site.tuple.implementation
	target := callbinding.Witness{Owner: impl.owner, Name: impl.name, Desc: impl.descriptor, Kind: callbinding.Static, PC: site.pc}
	if site.tuple.arrow != nil {
		if len(request.StaticArgs) < 4 {
			return none, false
		}
		handle, known := request.StaticArgs[1].(*values.JavaClassMember)
		if !known || handle == nil || core.NormalizeBootstrapOwner(handle.Name) != core.NormalizeBootstrapOwner(impl.owner) ||
			handle.RefKind != site.tuple.kind || handle.Member != impl.name || handle.Description != impl.descriptor {
			return none, false
		}
		return core.SerializableReferenceSource{Target: target}, true
	}
	if len(request.DynamicArgs) != 0 || core.EffectiveTargetSource(request.TargetSourceVersion, request.ClassMajor) != 8 {
		return none, false
	}
	packet := c.serializableReferencePackets[index]
	if packet == nil {
		packet = &serializableReferencePacket{plan: plan, index: index}
		c.serializableReferencePackets[index] = packet
	}
	if packet.plan != plan || packet.index != index {
		return none, false
	}
	return core.SerializableReferenceSource{Metadata: c.compilerReferenceAccessProvider(c.FuncCtx.InvocationMetadata), Target: target, Retain: func(value *values.CustomValue) (*values.CustomValue, bool) {
		if c.serializableReferencePlan != plan || packet.plan.object != c.obj || packet.index != index || value == nil || value.WriteFunc == nil || value.InstantiatedMtdDesc != plan.sites[index].tuple.instantiated || !nativeProofWork(c.Work, 1) {
			return nil, false
		}
		emission, recorded := c.serializableReferenceEmission(packet)
		if !recorded || emission.attempts >= 16 {
			return nil, false
		}
		pc, captures, known := value.OriginalLambdaFactoryEvaluation()
		if !known || pc != plan.sites[index].pc || len(captures) != 0 {
			return nil, false
		}
		retained := values.NewSerializableReferenceSource(value, packet)
		if retained == nil {
			return nil, false
		}
		emission.attempts++
		write := retained.WriteFunc
		retained.WriteFunc = func(context *class_context.ClassContext, out *workbudget.Writer) error {
			start := out.Len()
			if err := write(context, out); err != nil {
				return err
			}
			return c.recordSerializableReferenceEmission(packet, out.String()[start:])
		}
		return retained, true
	}}, true
}

func (c *ClassObjectDumper) recordSerializableReferenceGraph(body *dumpedMethods, method *MemberInfo, code *CodeAttribute, graph []statements.Statement, rendered string) bool {
	plan := c.serializableReferencePlan
	if plan == nil {
		return true
	}
	required := false
	for _, site := range plan.sites {
		if site.method == method && site.tuple.arrow == nil {
			required = true
			if site.code != code {
				return false
			}
		}
	}
	if !required {
		return true
	}
	if body == nil || body.sourceRequest.role != methodSourceDeclaration || rendered == "" || len(rendered) > 16<<20 || len(graph) > 65536 || !nativeProofWork(c.Work, int64(len(graph))+1) {
		return false
	}
	sealed := &serializableReferenceMethodGraph{plan: plan, method: method, code: code, renderedBody: rendered}
	counts, known := c.serializableReferenceGraphCounts(sealed, graph)
	if !known {
		return false
	}
	sealed.counts = counts
	body.serializableReferences = sealed
	return true
}

func (c *ClassObjectDumper) closeSerializableReferenceSource(source string, bodies []*dumpedMethods) bool {
	c.serializableReferenceSourceClosed = false
	plan := c.serializableReferencePlan
	if plan == nil {
		return true
	}
	if plan.object != c.obj || len(source) > 16<<20 || len(bodies) > 4096 || !nativeProofWork(c.Work, int64(len(source))+int64(len(bodies))+1) || c.Work != nil && c.Work.CheckAlloc(int64(len(bodies))*64+256) != nil {
		return false
	}
	// Reopen executable protocol authority at publication. Cached positive
	// metadata cannot authorize changed original code or a different object.
	arrows := c.options.Mode == Precision && c.options.SourceCompiler.effective() == ModernJavac
	reopened := buildSerializableLambdaProtocol(c.obj, c.Work, arrows)
	if reopened == nil || reopened.owner != plan.owner || reopened.helper != plan.helper || len(reopened.sites) != len(plan.sites) ||
		!c.serializableLambdaTargetsClosed(reopened, core.EffectiveTargetSource(c.options.TargetSourceVersion, c.obj.MajorVersion)) {
		return false
	}
	for i, site := range reopened.sites {
		if site != plan.sites[i] {
			return false
		}
	}
	parents := map[*MemberInfo]*dumpedMethods{}
	arrowParents := map[*MemberInfo]*dumpedMethods{}
	for _, body := range bodies {
		if body == nil || body.member == nil {
			continue
		}
		if body.member == plan.helper {
			return false
		}
		arrowParents[body.member] = body
		if body.serializableReferences != nil {
			if parents[body.member] != nil {
				return false
			}
			parents[body.member] = body
		}
	}
	scanned := int64(0)
	charge := func(n int64) bool {
		if n < 0 || n > (128<<20)-scanned {
			return false
		}
		scanned += n
		return nativeProofWork(c.Work, n)
	}
	for method, parent := range parents {
		graph := parent.serializableReferences
		if graph.plan != plan || graph.method != method || parent.sourceDumper != c || parent.sourceObject != c.obj || parent.sourceRequest.role != methodSourceDeclaration || parent.sourceCacheKey == "" || c.dumpedMethodsSet[parent.sourceCacheKey] != parent || parent.sourceReconstructionFailed() || graph.renderedBody == "" || graph.renderedBody != parent.bodyCode || graph.publishedCode == "" || graph.publishedCode != parent.code || !charge(int64(len(source))+int64(len(parent.code))) || serializableJavaPacketCount(source, parent.code, true) != 1 {
			return false
		}
		packetCounts := map[serializableReferenceFingerprint]int{}
		required := 0
		for index, site := range plan.sites {
			if site.method != method || site.tuple.arrow != nil {
				continue
			}
			packet := c.serializableReferencePackets[index]
			if graph.code != site.code || packet == nil || packet.plan != plan || packet.index != index || graph.counts[packet] != 1 {
				return false
			}
			required++
			emission := c.serializableReferenceEmissions[packet]
			if emission == nil || len(emission.fingerprints) == 0 || len(emission.fingerprints) > 16 {
				return false
			}
			selected, found := serializableReferenceFingerprint{}, false
			for _, fingerprint := range emission.fingerprints {
				count, known := serializableReferenceFingerprintCount(parent.code, fingerprint, charge)
				if !known {
					return false
				}
				if count > 0 {
					if found {
						return false
					}
					selected, found = fingerprint, true
				}
			}
			if !found {
				return false
			}
			packetCounts[selected]++
		}
		if len(graph.counts) != required {
			return false
		}
		for fingerprint, want := range packetCounts {
			if count, known := serializableReferenceFingerprintCount(parent.code, fingerprint, charge); !known || count != want {
				return false
			}
		}
	}
	lastPosition := map[string]int{}
	for index, site := range plan.sites {
		if site.tuple.arrow != nil {
			pos, ok := c.serializableArrowSourcePosition(source, arrowParents[site.method], site, charge)
			name := site.tuple.implementation.name
			sep := strings.LastIndexByte(name, '$')
			if !ok || sep < 0 || pos <= lastPosition[name[:sep]] {
				return false
			}
			lastPosition[name[:sep]] = pos
			continue
		}
		if parents[site.method] == nil || c.serializableReferencePackets[index] == nil {
			return false
		}
	}
	c.serializableReferenceSourceClosed = true
	return true
}

func (c *ClassObjectDumper) serializableArrowSourcePosition(source string, parent *dumpedMethods, site serializableReferenceSite, charge func(int64) bool) (int, bool) {
	if parent == nil || parent.sourceReconstructionFailed() || !parent.lambdaEmission.closed() || !c.methodParameterNameCacheClosed(parent.parameterNameStamp) ||
		!charge(int64(len(source))+int64(len(parent.code))) || serializableJavaPacketCount(source, parent.code, true) != 1 {
		return 0, false
	}
	declaration, start, known := c.lambdaParentDeclaration(source, parent)
	if !known {
		return 0, false
	}
	var body *dumpedMethods
	for _, event := range parent.lambdaEmission.children {
		factory := event.request.factory
		if !factory.closed() || factory.object != c.obj || factory.method != site.method || factory.code != site.code || factory.pc != site.pc {
			continue
		}
		if body != nil || event.body == nil || event.body.member != site.tuple.arrow ||
			!c.lambdaMethodSourcePacketClosed(event.body.member, event.body, c.Work) {
			return 0, false
		}
		body = event.body
	}
	pos, located := c.lambdaEmissionPosition(parent, body, declaration, charge)
	return start + pos, body != nil && located
}

func (c *ClassObjectDumper) serializableReferenceGraphCounts(graph *serializableReferenceMethodGraph, body []statements.Statement) (map[*serializableReferencePacket]int, bool) {
	counts := map[*serializableReferencePacket]int{}
	activeValues := map[values.JavaValue]bool{}
	activeStatements := map[statements.Statement]bool{}
	remaining := 65536
	step := func() bool { remaining--; return remaining >= 0 && nativeProofWork(c.Work, 1) }
	scratch := func() bool {
		return c.Work == nil || c.Work.CheckAlloc(int64(len(activeValues)+len(activeStatements)+len(counts)+1)*96+256) == nil
	}
	var value func(values.JavaValue) bool
	value = func(v values.JavaValue) bool {
		if sourceProofNil(v) {
			return true
		}
		if !step() || activeValues[v] || !scratch() {
			return false
		}
		activeValues[v] = true
		defer delete(activeValues, v)
		if custom, ok := v.(*values.CustomValue); ok {
			if token, known := custom.SerializableReferenceSource(); known {
				packet, ok := token.(*serializableReferencePacket)
				if !ok || packet == nil || packet.plan != graph.plan || packet.index < 0 || packet.index >= len(graph.plan.sites) || c.serializableReferencePackets[packet.index] != packet {
					return false
				}
				site := graph.plan.sites[packet.index]
				if site.method != graph.method || site.code != graph.code {
					return false
				}
				counts[packet]++
				if counts[packet] > 1 {
					return false
				}
			}
		}
		children, known := values.Children(v)
		if !known {
			return false
		}
		for _, child := range children {
			if !value(child) {
				return false
			}
		}
		return true
	}
	var walk func([]statements.Statement) bool
	walk = func(body []statements.Statement) bool {
		for _, statement := range body {
			if sourceProofNil(statement) || !step() || activeStatements[statement] || !scratch() {
				return false
			}
			activeStatements[statement] = true
			roots, children, known := nativeSourceNameChildren(statement)
			if !known {
				return false
			}
			for _, root := range roots {
				if !value(root) {
					return false
				}
			}
			for _, child := range children {
				if !walk(child) {
					return false
				}
			}
			delete(activeStatements, statement)
		}
		return true
	}
	return counts, walk(body)
}

// Exact writer packets are only located in Java code, after original graph
// ownership is established. A quoted spelling or a nested member cannot stand
// in for the capturing class's actual retained method declaration.
func serializableJavaPacketCount(source, packet string, ownMethod bool) int {
	// This compiler certificate is for source 8. A text block cannot occur
	// in its emitted code, and must never offer a quoted packet as evidence.
	if packet == "" || len(source) > 16<<20 || strings.Contains(source, `"""`) {
		return 0
	}
	state, depth, count := scanNormal, 0, 0
	start, end := 0, len(source)
	if ownMethod {
		open := javaIndexTopBrace(source)
		if open < 0 {
			return 0
		}
		close := javaMatchBrace(source, open)
		if close < 0 {
			return 0
		}
		start, end, depth = open+1, close, 1
	}
	for i := start; i < end; i++ {
		state = scanAdvance(source, &i, state, &depth)
		if state != scanNormal || i >= end {
			continue
		}
		// scanAdvance handles lexical quoting, not brace nesting. The
		// caller must maintain the actual owning class's brace depth.
		switch source[i] {
		case '{':
			depth++
		case '}':
			depth--
		}
		if (!ownMethod || depth == 1) && strings.HasPrefix(source[i:], packet) {
			count++
			i += len(packet) - 1
		}
	}
	return count
}

func serializableReturnSuffix(ops []*core.OpCode) bool {
	if len(ops) == 0 || !nativeEnumOpcode(ops[len(ops)-1], core.OP_ARETURN) {
		return false
	}
	for _, op := range ops[:len(ops)-1] {
		if !nativeEnumOpcode(op, core.OP_CHECKCAST) {
			return false
		}
	}
	return true
}

// A synthetic stack local is absent from the compiler's serialized-name hash.
// Separate its declaration from the factory evaluation so the compiler does
// not register the temporary's name as a variable initializer.
func (c *ClassObjectDumper) projectSerializableArrowLocals(method *MemberInfo, body []statements.Statement) ([]statements.Statement, bool) {
	sites := map[int]bool{}
	for _, site := range c.serializableReferencePlan.sites {
		if site.method == method && site.tuple.arrow != nil && strings.HasPrefix(site.tuple.descriptor, "()") {
			sites[site.pc] = true
		}
	}
	if len(sites) == 0 {
		return body, true
	}
	var result []statements.Statement
	for _, st := range body {
		a, ok := st.(*statements.AssignStatement)
		if ok && a.IsFirst && !a.IsDeclare && a.ArrayMember == nil {
			v := values.UnpackSoltValue(a.JavaValue)
			if intersection, ok := v.(*values.LambdaIntersection); ok {
				v = values.UnpackSoltValue(intersection.Value)
			}
			if value, ok := v.(*values.CustomValue); ok {
				pc, _, known := value.OriginalLambdaFactoryEvaluation()
				if known && sites[pc] {
					decl := &statements.AssignStatement{LeftValue: a.LeftValue, IsDeclare: true}
					assign := *a
					assign.IsFirst = false
					result = append(result, decl, &assign)
					continue
				}
			}
		}
		result = append(result, st)
	}
	return result, true
}
