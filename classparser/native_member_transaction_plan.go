package javaclassparser

import (
	"strings"
)

// Planning and rendering are separate phases so a dependency transaction can
// establish source names without publishing any private scope or incomplete
// source. Each participant still performs the same original ownership, bridge,
// allocation and final source certificates as a single family.
type nativeMemberPrepared struct {
	root    *ClassObject
	reader  *ClassObjectDumper
	family  *nativeMemberFamily
	objects map[string]*ClassObject
}

func (z *JarFS) prepareNativeMemberFamily(root *ClassObject) *nativeMemberPrepared {
	prepared := z.prepareNativeMemberFamilyUnpublished(root)
	if prepared == nil || !z.nativeMemberAccessRepresentable(prepared.family, z.originalMemberIndex(), prepared.reader.Work) {
		return nil
	}
	return prepared
}

// A local plan is not a source accessibility certificate. Keep every original
// ownership/allocation proof, but let an atomic dependency transaction establish
// its lexical peers before checking the original protected type users.
func (z *JarFS) prepareNativeMemberFamilyUnpublished(root *ClassObject) *nativeMemberPrepared {
	return z.prepareNativeMemberFamilyFromRoot(root, nil)
}

func (z *JarFS) prepareNativeMemberFamilyFromRoot(root *ClassObject, independent *nativeMemberIndependentRoot) *nativeMemberPrepared {
	if root == nil {
		return nil
	}
	owner := root.GetClassName()
	d := z.nativeMemberReader(root)
	p := d.planNativeMemberFamilyFromRoot(independent)
	if p == nil {
		return nil
	}
	if independent != nil && !independent.familyClosed(p, d.Work) {
		return nil
	}
	if !d.planNativeMemberAnonymousScopes(p) {
		return nil
	}
	var lambdaProjection func(*ClassObject, *MemberInfo) bool
	if d.options.Mode == Precision && !d.options.RetainUnprovedSource && d.options.SourceCompiler.effective() == ModernJavac && d.options.sourceLambdaMetadata == nil {
		lambdaProjection = func(object *ClassObject, method *MemberInfo) bool {
			return z.nativeMemberReader(object).precisionLambdaParametersClosed(method, d.Work)
		}
	}
	if !nativeMemberCompilerMetadataEligibleWithProjection(root, p, d.options.SourceCompiler, d.options.TargetSourceVersion, d.Work, lambdaProjection, d.options.sourceLambdaMetadata) {
		return nil
	}
	// Ordinal completeness is a post-forest invariant. It grants no source
	// access by itself; the following archive and permission proofs still run.
	if !nativeMemberAccessorRegistrationsClosed(p, d.Work) {
		return nil
	}
	if !nativeEnumSwitchOrdinalClosed(p, d.Work) {
		return nil
	}
	// Planning readers intentionally omit the physical-lowering recorder.
	// The owning archive, rather than that temporary reader, defines whether
	// this transaction must preserve original binary constructor ports.
	if !nativeMemberJointBridgeMarkersClosed(p, d.Work, z.sourceConstructorLowering != nil) {
		return nil
	}
	index := z.originalMemberIndex()
	if !z.nativeEnumSwitchSourceUsersClosed(p, root, index, d.Work) {
		return nil
	}
	if p.anonymousForest != nil && !nativeAnonymousForestArchiveClosed(p.anonymousForest, index, d.Work) {
		return nil
	}
	if !z.nativeMethodLocalArchiveClosed(p, index) {
		return nil
	}
	if !index.valid || !z.nativeMemberStaticConstantsReferencesClosed(p, index, d.Work) || !nativeMemberPrivateGetterReferencesClosed(p, index, d.Work) || !z.nativeMemberJointBridgeReferencesClosed(p, index, d.Work) {
		return nil
	}
	if len(p.rootAccessBridges) > 0 && index.handles[owner] {
		// Constructor bridges change a physical constructor protocol. Other
		// handles can survive only with unchanged original method bindings.
		// A lambda additionally needs exclusive bootstrap use, archive closure,
		// and a later receipt from this exact root's rendered implementation.
		p.rootHandleSource = &nativeMemberClass{object: root, lambdaContext: nativeLambdaImplementationContext{resolve: d.nativeAnnotationDeclarationResolver(), metadata: d.buildInvocationMetadata()}}
		if !nativeRootBridgeMethodHandlesClosed(root, index, p.rootHandleSource, d.Work) || !z.nativeMemberLambdaArchiveClosed(p.rootHandleSource, index, d.Work) {
			return nil
		}
	}
	objects := map[string]*ClassObject{owner: root}
	// Use the exact original objects whose constructor packets were proved.
	// A fresh parse with the same binary name is not an ownership witness.
	for name, group := range p.anonymousUnits {
		unit := group.children[name]
		if unit == nil || unit.object == nil || unit.object.GetClassName() != name || !nativeProofWork(d.Work, 1) {
			return nil
		}
		if !z.nativeAnonymousLambdaChildArchiveClosed(unit, index, d.Work) {
			return nil
		}
		objects[name] = unit.object
	}
	for binary, local := range p.methodLocals {
		objects[binary] = local.object
	}
	for name, body := range p.enumConstants {
		if body == nil || !nativeMemberOrdinaryHandlesClosed(body.object, index, d.Work) {
			return nil
		}
		objects[name] = body.object
	}
	if !z.nativeEnumConstantsArchiveClosed(p, index, d.Work) {
		return nil
	}
	rootPrivateConstructor := false
	for _, method := range root.Methods {
		if !nativeProofWork(d.Work, 1) || method == nil {
			return nil
		}
		name, known := sourceBridgeUTF8(root, method.NameIndex)
		if !known {
			return nil
		}
		rootPrivateConstructor = rootPrivateConstructor || name == "<init>" && method.AccessFlags&2 != 0
	}
	if len(p.rootAccessBridges) > 0 || rootPrivateConstructor {
		for user := range index.constructors[owner] {
			if objects[user] != nil {
				continue
			}
			raw, known := z.enumSiblingResolver()(user)
			if !known {
				return nil
			}
			other, err := d.parseResolvedNamed(user, raw)
			if err != nil || other.GetClassName() != user {
				return nil
			}
			objects[user] = other
		}
	}
	for n, child := range p.children {
		objects[n] = child.object
		if !nativeMemberOrdinaryHandlesClosed(child.object, index, d.Work, child) {
			return nil
		}
		if !z.nativeMemberLambdaArchiveClosed(child, index, d.Work) {
			return nil
		}
		for user := range index.captureUsers[nativeMemberCaptureIndexKey(n, child.field)] {
			if user != n {
				if named := p.children[user]; named != nil {
					if _, valid := nativeMemberLexicalReads(named.object, p, d.Work); !valid {
						return nil
					}
				} else if local := p.methodLocals[user]; local != nil {
					if _, valid := nativeMemberLexicalReads(local.object, p, d.Work); !valid {
						return nil
					}
				} else {
					group := p.anonymousUnits[user]
					if group == nil || !nativeMemberProjectedAnonymousCaptureRead(p, group.children[user], n, d.Work) {
						return nil
					}
				}
			}
		}
		for user := range index.constructors[n] {
			if objects[user] != nil {
				continue
			}
			raw, known := z.enumSiblingResolver()(user)
			if !known {
				return nil
			}
			other, e := d.parseResolvedNamed(user, raw)
			if e != nil || other.GetClassName() != user {
				return nil
			}
			objects[user] = other
		}
	}
	for _, object := range objects {
		reader := z.nativeMemberReader(object)
		allocations, known := reader.nativeMemberAllocations(p)
		if !known || !nativeMemberJointBridgeCallersClosed(p, object, allocations, d.Work) {
			return nil
		}
	}
	for name, bridges := range p.bridgeOwners() {
		for descriptor := range bridges {
			if p.bridgeCalls[name+descriptor] == 0 {
				return nil
			}
		}
	}

	if !nativeModernNestSourceScopeClosed(p.modernNestObjects, objects, d.Work) {
		return nil
	}
	if !nativeMemberPrivatePermissionClosed(p, d.nativeAnnotationDeclarationResolver(), d.Work, d.nativePrivatePermissionPlatformParents()) {
		return nil
	}

	return &nativeMemberPrepared{root: root, reader: d, family: p, objects: objects}
}

func (z *JarFS) finishNativeMemberFamily(prepared *nativeMemberPrepared, lookup func(string) *nativeMemberClass, dependencyGraphClosed bool, peers ...map[string]*nativeMemberPrepared) *nativeMemberCacheEntry {
	if prepared == nil || lookup == nil || len(peers) != 0 && !dependencyGraphClosed {
		return nil
	}
	root, d, p, objects := prepared.root, prepared.reader, prepared.family, prepared.objects
	owner := p.owner
	if p.independentRoot != nil && (!p.independentRoot.validFor(d) || !p.independentRoot.familyClosed(p, d.Work)) {
		return nil
	}
	if !z.nativeMemberIndependentInvocationsClosed(prepared) {
		return nil
	}
	if !z.nativeMemberAccessRepresentable(p, z.originalMemberIndex(), d.Work, peers...) {
		return nil
	}
	if len(p.getters) > 0 && !z.nativeMemberAccessorAncestorFlagsClosed(prepared, dependencyGraphClosed, peers...) {
		return nil
	}
	// Independent direct families have independent commits to ownership.
	// Complete dependencies contribute declaration and constructor binding
	// views; their private/lexical ownership stays in their own transaction.
	lexicalNames := map[string]bool{}
	for _, child := range p.children {
		lexicalNames[child.name] = true
	}
	packageRoot := strings.SplitN(owner, "/", 2)[0]
	if strings.Contains(owner, "/") && lexicalNames[packageRoot] {
		return nil
	}
	staticDependenciesChecked := false
	dependencyObjects, known := nativeMemberDependencyObjects(root, p, d.Work)
	if !known {
		return nil
	}
	for _, object := range dependencyObjects {
		references, known := nativeMemberSourceBindingNames(object, d.Work)
		if !known {
			return nil
		}
		for _, n := range references {
			// A default-package class has no qualified spelling to escape a
			// same-named lexical member declaration. Retain the flat scope.
			if !strings.Contains(n, "/") && lexicalNames[n] {
				return nil
			}
			if p.children[n] != nil || n == owner {
				continue
			}
			raw, found := z.enumSiblingResolver()(n)
			if !found {
				continue
			}
			other, e := d.parseResolvedNamed(n, raw)
			if e != nil {
				return nil
			}
			otherOwner, _, otherFlags, isMember := originalMemberOwner(other)
			if isMember && otherOwner != owner {
				// Inherited and independently accessible member declarations
				// can both contribute names. Neither contributes ownership.
				static := otherFlags&8 != 0
				if !static && !nativeMemberLexicalAncestorDeclarationDependency(prepared, object, other, d.nativeAnnotationDeclarationResolver(), d.Work) && !nativeMemberIndependentDeclarationDependency(root, other, d.nativeAnnotationDeclarationResolver(), d.Work) && !nativeAnonymousForeignSuperDeclarationUse(p, other, d.Work) {
					return nil
				}
				// A terminal local refusal owns no source completion to wait on.
				// Its separately proved static declaration can keep the physical
				// spelling even if unrelated original type edges form a cycle.
				if static {
					if source := z.terminalFlatStaticDeclaration(prepared, other, peers...); source != "" {
						if p.sourceDependencies == nil {
							p.sourceDependencies = map[string]string{}
						}
						p.sourceDependencies[n] = source
						continue
					}
				}
				if !staticDependenciesChecked {
					if !dependencyGraphClosed {
						_, cyclic, known := z.nativeMemberDependencyAdmission(owner, d.Work)
						if !known || cyclic {
							return nil
						}
					}
					staticDependenciesChecked = true
				}
				dependency := lookup(n)
				if dependency == nil && static {
					if source := z.completedFlatStaticDeclaration(prepared, other, peers...); source != "" {
						if p.sourceDependencies == nil {
							p.sourceDependencies = map[string]string{}
						}
						p.sourceDependencies[n] = source
						continue
					}
				}
				if dependency == nil || dependency.static != static || dependency.owner != otherOwner || dependency.object.GetClassName() != n || dependency.sourceName == "" {
					return nil
				}
				if p.sourceDependencies == nil {
					p.sourceDependencies = map[string]string{}
				}
				// A completed dependency contributes its source name, never
				// membership in this family's private/constructor access scope.
				p.sourceDependencies[n] = dependency.sourceName
				if !static {
					// Constructor metadata is a binding view, not lexical
					// ownership. Allocation proof separately refuses any
					// foreign private bridge protocol.
					if p.allocationDependencies == nil {
						p.allocationDependencies = map[string]*nativeMemberClass{}
					}
					p.allocationDependencies[n] = dependency
				}
			}
			if anonOwner, _, anon := originalAnonymousOwner(other); anon && (anonOwner == owner || p.children[anonOwner] != nil || p.enumConstants[anonOwner] != nil) {
				if body := p.enumConstants[n]; body != nil && body.owner == anonOwner {
					continue
				}
				if p.enumSwitchTables[n] != nil && anonOwner == owner {
					continue
				}
				if p.emptyMarkers[n] != nil && anonOwner == owner && nativeMemberEmptyAccessMarker(other, owner, d.Work) {
					continue
				}
				if group := p.anonymousUnits[n]; group == nil || group.owner != anonOwner {
					// A mixed lexical forest can compose an independently
					// certified flat tail without granting it private scope.
					// It is deliberately absent from anonymousUnits: those
					// units alone are regenerated and suppressed by javac.
					var independent *nativeAnonymousFamily
					if p.anonymousForest != nil {
						independent = p.anonymousForest.groups[anonOwner]
					} else if anonOwner == p.owner {
						independent = p.anonymous
					} else {
						independent = p.memberAnonymous[anonOwner]
					}
					if independent == nil || independent.owner != anonOwner || independent.standalone[n] == nil {
						return nil
					}
				}
			}
		}
	}

	if !nativeMemberExternalSupersClosed(p, d.nativeConstructorOperandMetadata(d.buildInvocationMetadata()), d.nativeAnnotationDeclarationResolver(), d.Work) {
		return nil
	}
	if !nativeAnonymousForeignSupersCommitted(p, d.Work) {
		return nil
	}

	// Dependencies were unavailable during the initial ownership proof.
	// Recheck actual allocations with the completed foreign constructor
	// metadata before any body can publish a projected type spelling.
	for _, object := range dependencyObjects {
		if _, known := z.nativeMemberReader(object).nativeMemberAllocations(p); !known {
			return nil
		}
	}
	for name, object := range objects {
		if name == owner || p.children[name] != nil || p.anonymousUnits[name] != nil || p.enumConstants[name] != nil || p.methodLocals[name] != nil {
			continue
		}
		if !externalCallerNeedsNativeMemberDump(p, object) {
			continue
		}
		reader := z.nativeMemberReader(object)
		reader.nativeMemberRoot = p
		if _, err := reader.DumpClass(); err != nil || p.failed {
			return nil
		}
	}
	d.nativeMemberRoot = p
	d.nativeAnonymousRoot = p.anonymous
	src, e := d.DumpClass()
	if d.sourceDegraded {
		if p.independentRoot == nil && (d.Work == nil || d.Work.Err() == nil) {
			z.nativeMembersMu.Lock()
			if entry := z.nativeMembersCache[owner]; entry != nil {
				entry.rootSourceDegraded = true
			}
			z.nativeMembersMu.Unlock()
		}
		return nil
	}
	if p.rootHandleSource != nil && !nativeMemberLambdaSourceClosed(p.rootHandleSource, d, d.Work) {
		return nil
	}
	if p.anonymousForest != nil && !p.anonymousForest.scopeSourceComplete(src) {
		return nil
	}
	if !nativeEnumConstantsSourceClosed(p) {
		return nil
	}
	if !nativeMethodLocalSourceComplete(p) {
		return nil
	}
	if e != nil || p.failed || !nativeEnumSwitchSourceComplete(p, src, d.Work) || !nativeMemberPrivateGetterSourceClosed(p, src, d.Work) || p.anonymous != nil && !p.anonymous.completeSource(src) {
		return nil
	}

	return &nativeMemberCacheEntry{family: p, source: src}
}

// externalCallerNeedsNativeMemberDump reports whether an external class outside
// p's lexical ownership can trigger any source-rewrite or family-validation hook
// when rendered with reader.nativeMemberRoot = p. External callers that only
// instantiate plain static nested classes (no enclosing receiver rewrite, no
// constructor access bridges, no private accessor/enum-switch/anonymous-named
// hook) have zero callbacks wired against p during DumpClass, so re-decompiling
// them from scratch for each referenced static member family is redundant O(N*M)
// work.
func externalCallerNeedsNativeMemberDump(p *nativeMemberFamily, obj *ClassObject) bool {
	if p == nil || obj == nil {
		return true
	}
	if len(p.getters) > 0 || len(p.retainedAccessors) > 0 || len(p.enumSwitchTables) > 0 || len(p.rootAccessBridges) > 0 {
		return true
	}
	var nonStaticTargets map[string]bool
	for name, child := range p.children {
		if child == nil {
			return true
		}
		if len(child.accessBridges) > 0 || p.anonymousNamedAnchor(name) != "" {
			return true
		}
		if !child.static {
			if nonStaticTargets == nil {
				nonStaticTargets = map[string]bool{}
			}
			nonStaticTargets[name] = true
		}
	}
	for name, dep := range p.allocationDependencies {
		if dep == nil {
			return true
		}
		if len(dep.accessBridges) > 0 {
			return true
		}
		if !dep.static {
			if nonStaticTargets == nil {
				nonStaticTargets = map[string]bool{}
			}
			nonStaticTargets[name] = true
		}
	}
	if len(nonStaticTargets) == 0 {
		return false
	}
	for _, constant := range obj.ConstantPool {
		cls, ok := constant.(*ConstantClassInfo)
		if !ok || cls == nil {
			continue
		}
		name, known := sourceBridgeUTF8(obj, cls.NameIndex)
		if !known {
			return true
		}
		if nonStaticTargets[name] {
			return true
		}
	}
	return false
}
