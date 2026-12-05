package javaclassparser

import (
	"strconv"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/internal/workbudget"
)

// Native javac8 numbers non-serializable lambda implementations in emitted
// source order, independently in each class. Parameter names alone therefore
// cannot certify regeneration of the method carrying those parameters. Reopen
// the actual body/factory receipts against the final source, after recovery and
// member layout. This query grants no lexical, capture or invocation permission.
type nativeLambdaSourceIdentityEvent struct {
	ordinal int
	parent  *dumpedMethods
	body    *dumpedMethods
	packet  string
}

func (c *ClassObjectDumper) native8LambdaSourceIdentitiesClosed(source string, members []string, methods []*dumpedMethods) bool {
	events, known := c.native8LambdaSourceIdentityEvents(source, members, methods)
	return known && nativeLambdaSourceIdentityOrderClosed(events)
}

func nativeLambdaSourceIdentityOrderClosed(events []nativeLambdaSourceIdentityEvent) bool {
	for ordinal, event := range events {
		if event.ordinal != ordinal {
			return false
		}
	}
	return true
}

func (c *ClassObjectDumper) native8LambdaSourceIdentityEvents(source string, members []string, methods []*dumpedMethods) ([]nativeLambdaSourceIdentityEvent, bool) {
	return c.lambdaSourceIdentityEvents(source, members, methods, true)
}

func (c *ClassObjectDumper) lambdaSourceIdentityEvents(source string, members []string, methods []*dumpedMethods, exactNames bool) ([]nativeLambdaSourceIdentityEvent, bool) {
	if c == nil {
		return nil, false
	}
	// A failed/mutated receipt must not erase the requirement it carried.
	// This latch records only an attempted original initializer factory; every
	// positive body, ordinal and source-occurrence proof is still reopened.
	required := c.compilerReferenceFactorySeen || c.lambdaInitializerFactorySeen
	if len(c.lambdaMethodSourceBodies) != 0 && c.artifactLambdaMetadataAllowed() {
		required = true
	}
	hasReference := c.compilerReferenceFactorySeen
	for _, receipt := range c.lambdaMethodSourceBodies {
		if receipt != nil && receipt.body != nil && receipt.body.compilerReference != nil {
			required, hasReference = true, true
		}
		if receipt != nil && receipt.body != nil && c.options.SourceCompiler == NativeJavac8 && receipt.body.lambdaParameterBinding != nil {
			required = true
		}
		// Modern javac does not emit the native implementation parameter
		// tables, but its initializer factories still share the class-wide
		// implementation ordinal. Observe the actual factory, never a name
		// prefix in a synthetic declaration which may have been dropped.
		if receipt != nil && receipt.request.factory.closed() && c.options.SourceCompiler == ModernJavac {
			name, known := sourceBridgeUTF8(c.obj, receipt.request.factory.method.NameIndex)
			required = required || known && name == "<clinit>"
		}
	}
	if !required {
		return nil, true
	}
	// A zero language level means class-major inference throughout the source
	// pipeline. Reopen that same policy here; zero is not a compiler capability
	// refusal, and it must not silently disable an original identity obligation.
	if c.obj == nil || c.options.TargetSourceVersion < 0 {
		return nil, false
	}
	// LambdaToMethod's per-class counter and enclosing-method naming are
	// compiler rules, not --release 8 rules. The modern backend uses the same
	// registration at the supported language levels; the native backend can
	// only compile source 8. Keep future/unknown compilers outside this proof.
	level := core.EffectiveTargetSource(c.options.TargetSourceVersion, c.obj.MajorVersion)
	compilerKnown := c.options.SourceCompiler == NativeJavac8 && level == 8 || c.options.SourceCompiler == ModernJavac && level >= 8 && level <= 21
	if !compilerKnown || len(c.obj.Methods) > 4096 || len(source) > 16<<20 || len(members) > 4096 || len(methods) > 4096 || len(c.lambdaMethodSourceBodies) > 4096 || !nativeProofWork(c.Work, int64(len(source))+int64(len(members))+1) || c.Work != nil && c.Work.CheckAlloc(int64(len(source))*2+4096*128) != nil {
		return nil, false
	}
	declared := map[*MemberInfo]bool{}
	if !exactNames {
		for _, body := range methods {
			if body != nil && !body.sourceReconstructionFailed() {
				declared[body.member] = true
			}
		}
	}
	var stubbed map[*MemberInfo]bool
	if !exactNames {
		stubbed = c.stubbedInterfaceLambdaMembers(source, methods)
	}
	for _, method := range c.obj.Methods {
		if method == nil || !nativeProofWork(c.Work, 1) {
			return nil, false
		}
		// A dropped trailing implementation would leave every remaining
		// ordinal apparently correct. Private synthetic declarations
		// still need actual consumed body receipts, not just a matching prefix.
		if (method.AccessFlags == 0x100a || method.AccessFlags == 0x1002) && c.lambdaMethodSourceBodies[method] == nil && !(c.serializableReferenceSourceClosed && c.serializableReferencePlan != nil && c.serializableReferencePlan.helper == method) && !(c.allowRetainedSerializableLambda(c.Work) && isSyntheticDeserializeLambdaMethod(c.obj, method)) {
			if !exactNames && (declared[method] || stubbed[method]) {
				continue
			}
			// Enum regeneration separately owns its original backing-array
			// helper. A private synthetic flag alone does not make that helper
			// a consumed lambda body. Reopen its existing typed compiler proof;
			// no other missing declaration acquires an exemption.
			if c.obj.AccessFlags&0x4000 == 0 || c.obj.GetSupperClassName() != "java/lang/Enum" {
				return nil, false
			}
			name, named := sourceBridgeUTF8(c.obj, method.NameIndex)
			descriptor, typed := sourceBridgeUTF8(c.obj, method.DescriptorIndex)
			regenerated, err := nativeEnumRegeneratedMethod(c.obj, method, name, descriptor, c.Work)
			if !named || !typed || !regenerated || err != nil {
				return nil, false
			}
		}
	}
	// Bound aggregate searches even for internal callers without a request
	// budget. Per-packet bounds alone allow a quadratic class-wide scan.
	scanned := int64(len(source))
	charge := func(bytes int64) bool {
		if bytes < 0 || bytes > (128<<20)-scanned {
			return false
		}
		scanned += bytes
		return nativeProofWork(c.Work, bytes)
	}
	// Completed member declarations have their own compiler counters. Their
	// actual emitted packets, never dollar-name guesses, identify these spans.
	own := []byte(source)
	for _, member := range members {
		if member == "" || !charge(int64(len(source))+int64(len(member))) {
			return nil, false
		}
		start := strings.Index(source, member)
		if start < 0 || strings.Index(source[start+len(member):], member) >= 0 {
			return nil, false
		}
		for i := start; i < start+len(member); i++ {
			if own[i] != source[i] {
				return nil, false
			}
			if own[i] != '\n' && own[i] != '\r' {
				own[i] = ' '
			}
		}
	}
	text := string(own)
	arrows, known := c.lambdaOwnImplementationTokens(text, hasReference)
	if known && hasReference {
		arrows, known = c.lambdaClassWithoutOrdinaryReferences(text, methods, arrows, charge)
	}
	if !known || len(arrows) == 0 {
		return nil, false
	}
	for _, receipt := range c.lambdaMethodSourceBodies {
		if receipt != nil && receipt.request.factory != nil && receipt.request.factory.method != nil && (receipt.request.factory.method.AccessFlags == 0x100a || receipt.request.factory.method.AccessFlags == 0x1002) {
			if hasReference {
				if !c.compilerReferenceCounterScopeClosed() {
					return nil, false
				}
				return c.nestedLambdaSourceFactoryEventsWithNames(text, arrows, methods, charge, true, exactNames)
			}
			return c.nestedLambdaSourceFactoryEventsWithNames(text, arrows, methods, charge, false, exactNames)
		}
	}
	byArrow := map[int]nativeLambdaSourceIdentityEvent{}
	receipts, published := c.publishedFlatLambdaReceipts(methods)
	if !published {
		return nil, false
	}
	consumed := map[*MemberInfo]bool{}
	for _, receipt := range receipts {
		method := receipt.method
		if receipt == nil || receipt.object != c.obj || receipt.method != method || receipt.body == nil || !c.lambdaMethodSourcePacketClosed(method, receipt.body, c.Work) {
			return nil, false
		}
		factory := receipt.request.factory
		if !factory.closed() || !factory.sealed || factory.object != c.obj {
			return nil, false
		}
		var parent *dumpedMethods
		for _, candidate := range methods {
			if !nativeProofWork(c.Work, 1) {
				return nil, false
			}
			if candidate != nil && candidate.member == factory.method {
				if parent != nil {
					return nil, false
				}
				parent = candidate
			}
		}
		if parent == nil || parent.sourceDumper != c || parent.sourceObject != c.obj || parent.sourceRequest.role != methodSourceDeclaration || parent.sourceCacheKey == "" || c.dumpedMethodsSet[parent.sourceCacheKey] != parent || parent.sourceReconstructionFailed() || !c.methodParameterNameCacheClosed(parent.parameterNameStamp) || parent.code == "" && !c.interfaceLambdaInitializerClosed(parent) && !c.enumLambdaInitializerClosed(parent) || receipt.body.code == "" || !charge(int64(len(text))+int64(len(parent.code))+int64(len(receipt.body.code))) {
			return nil, false
		}
		if receipt.body.compilerReference != nil && !c.compilerReferenceFinalCaptureClosed(receipt.body, parent) {
			return nil, false
		}
		packet := receipt.body.code
		if binding := receipt.body.lambdaParameterBinding; binding != nil && binding.metadata != nil && binding.metadata.factoryCaptureCount() != 0 {
			if !binding.capturedNamesClosed(c.Work) || receipt.renderedUnknown || receipt.renderedTemplate != packet {
				return nil, false
			}
			if parent.lambdaEmission != nil {
				var closed bool
				packet, closed = c.lambdaCompletedCapturePacket(parent, receipt, charge)
				if !closed {
					return nil, false
				}
			} else {
				packet = ""
				for _, rendered := range receipt.renderedPackets {
					if !charge(int64(len(source))) {
						return nil, false
					}
					if strings.Contains(text, rendered) {
						if packet != "" {
							return nil, false
						}
						packet = rendered
					}
				}
				if packet == "" {
					return nil, false
				}
			}
		}
		declaration, start, owned := c.lambdaParentDeclaration(text, parent)
		if !owned {
			return nil, false
		}
		if c.options.SourceCompiler == ModernJavac && parent.lambdaEmission == nil {
			return nil, false
		}
		position, known := 0, false
		if parent.lambdaEmission != nil {
			position, known = c.lambdaEmissionPosition(parent, receipt.body, declaration, charge)
		} else {
			position, known = nativeLambdaSourcePacketArrow(declaration, packet, c.Work, charge)
		}
		if !known {
			return nil, false
		}
		position += start
		if _, duplicate := byArrow[position]; duplicate {
			return nil, false
		}
		ordinal := 0
		if exactNames {
			component, named := c.originalLambdaFactoryNameComponent(factory, receipt.method)
			var known bool
			ordinal, known = c.lambdaSourceOrdinal(receipt.method, component)
			if !named || !known || component == "static" && parent.lambdaEmission == nil {
				return nil, false
			}
		}
		block := ""
		if canonical := c.lambdaMethodSourceBodies[method]; canonical != nil && len(canonical.shared) != 0 {
			var closed bool
			block, closed = c.sharedLambdaFinalBlock(parent, receipt.body, declaration, position-start, charge)
			if !closed {
				return nil, false
			}
		}
		byArrow[position] = nativeLambdaSourceIdentityEvent{ordinal: ordinal, parent: parent, body: receipt.body, packet: block}
		consumed[method] = true
	}
	if len(byArrow) != len(arrows) || len(consumed) != len(c.lambdaMethodSourceBodies) {
		return nil, false
	}
	ordered := make([]nativeLambdaSourceIdentityEvent, 0, len(arrows))
	for _, position := range arrows {
		event, known := byArrow[position]
		if !known {
			return nil, false
		}
		ordered = append(ordered, event)
	}
	if exactNames {
		return c.normalizeSharedLambdaCounters(ordered)
	}
	return ordered, true
}

func (c *ClassObjectDumper) lambdaSourceOrdinal(method *MemberInfo, component string) (int, bool) {
	implementation, known := sourceBridgeUTF8(c.obj, method.NameIndex)
	suffix, prefixed := strings.CutPrefix(implementation, "lambda$"+component+"$")
	ordinal, err := strconv.Atoi(suffix)
	return ordinal, known && prefixed && err == nil && ordinal >= 0 && suffix == strconv.Itoa(ordinal)
}

// Capture substitution is observed by the existing completed writer. Reopen
// that receipt before the occurrence graph uses its source position. A cached
// template with capture markers is never a final emitted packet.
func (c *ClassObjectDumper) native8LambdaRenderedIdentityPacketClosed(receipt *lambdaMethodSourceReceipt, source string, charge func(int64) bool, parent ...*dumpedMethods) bool {
	if receipt == nil || receipt.body == nil || charge == nil {
		return false
	}
	binding := receipt.body.lambdaParameterBinding
	if binding == nil || binding.metadata == nil || binding.metadata.factoryCaptureCount() == 0 {
		return true
	}
	if !binding.capturedNamesClosed(c.Work) || receipt.renderedUnknown || receipt.renderedTemplate != receipt.body.code {
		return false
	}
	if len(parent) == 1 {
		_, closed := c.lambdaCompletedCapturePacket(parent[0], receipt, charge)
		return closed
	}
	if len(parent) != 0 {
		return false
	}
	matches := 0
	for _, packet := range receipt.renderedPackets {
		if !charge(int64(len(source))) {
			return false
		}
		if strings.Contains(source, packet) {
			matches++
		}
	}
	return matches == 1
}

// Locate an already closed body packet only at actual lexical arrows. A formal
// name can legitimately recur in several lambdas, so its header is not a unique
// locator. Prefer the complete sealed packet when it identifies one occurrence.
// A consumer may independently adapt the return expression to its own binder;
// in that case only a unique sealed header can locate the event. Neither text
// comparison grants body, factory or binding permission to its caller.
func nativeLambdaSourcePacketArrow(source, packet string, work *workbudget.Budget, charge func(int64) bool) (int, bool) {
	local, known := nativeLambdaSourceArrows(packet, work)
	// Nested inline scopes require their own registration evidence.
	if !known || len(local) != 1 || charge == nil {
		return 0, false
	}
	arrows, known := nativeLambdaSourceArrows(source, work)
	if !known {
		return 0, false
	}
	header := packet[:local[0]+2]
	headers, packets, headerPosition, packetPosition := 0, 0, 0, 0
	for _, arrow := range arrows {
		start := arrow + 2 - len(header)
		if start < 0 {
			continue
		}
		if !charge(int64(len(header))) {
			return 0, false
		}
		if source[start:arrow+2] != header {
			continue
		}
		headers++
		headerPosition = arrow
		if len(packet) > len(source)-start {
			continue
		}
		if !charge(int64(len(packet))) {
			return 0, false
		}
		if source[start:start+len(packet)] == packet {
			packets++
			packetPosition = arrow
		}
	}
	if packets == 1 {
		return packetPosition, true
	}
	return headerPosition, packets == 0 && headers == 1
}

// Source spelling only locates already certified body packets. It never
// identifies an original method or grants permission to reconstruct a body.
func nativeLambdaSourceArrows(source string, work *workbudget.Budget) ([]int, bool) {
	if len(source) > 16<<20 || !nativeProofWork(work, int64(len(source))+1) {
		return nil, false
	}
	var positions []int
	state, depth := scanNormal, 0
	for i := 0; i < len(source); i++ {
		state = scanAdvance(source, &i, state, &depth)
		if state != scanNormal || i >= len(source) {
			continue
		}
		if source[i] == '-' && i+1 < len(source) && source[i+1] == '>' {
			if len(positions) == 4096 {
				return nil, false
			}
			if len(positions) == cap(positions) {
				capacity := max(1, 2*cap(positions))
				if work != nil && work.CheckAlloc(int64(capacity)*8) != nil {
					return nil, false
				}
				grown := make([]int, len(positions), capacity)
				copy(grown, positions)
				positions = grown
			}
			positions = append(positions, i)
			i++
		}
	}
	return positions, state == scanNormal || state == scanLineComment
}
