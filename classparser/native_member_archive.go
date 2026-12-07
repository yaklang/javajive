package javaclassparser

import (
	"fmt"
	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/mutf8"
	"github.com/yaklang/javajive/internal/workbudget"
	"strings"
	"sync"
)

// All source protocols share this bounded cache. A participant can need both
// an ordinary and an independent key, plus one shared component entry.
const nativeMemberCacheLimit = 512

type nativeMemberHandleTarget struct {
	kind             uint8
	methodRef        bool
	name, descriptor string
	referencer       string
}

type nativeMemberIndex struct {
	once                    sync.Once
	valid                   bool
	constructors            map[string]map[string]bool
	captureUsers            map[string]map[string]bool
	typeUsers               map[string]map[string]bool
	handles                 map[string]bool
	handleTargets           map[string][]nativeMemberHandleTarget
	accessorDeclarations    map[string]map[string]bool
	getterUsers             map[string]map[string]bool
	getterHandles           map[string]bool
	getterInvalidReferences map[string]bool
}
type nativeMemberCacheEntry struct {
	once                   sync.Once
	standaloneOnce         sync.Once
	standalone             *nativeMemberCacheEntry // published by standaloneOnce; independent nonleaf completion only
	planOnce               sync.Once
	transaction            *nativeMemberTransaction // guarded by nativeMembersMu
	flatSourceCommitted    bool                     // guarded by nativeMembersMu; declaration layout is monotone within policy
	rootSourceDegraded     bool                     // guarded by nativeMembersMu; the root rendered a stub
	originalPlanRefusal    bool                     // planOnce: actual bounded local refusal, never a bare cached false
	planKnown              bool                     // published by planOnce; independent of source completion
	dependenciesOnce       sync.Once
	dependencyHint         *nativeMemberDependencyFact // guarded by nativeMembersMu; completed top-level discovery only
	dependenciesKnown      bool
	dependenciesCyclic     bool
	dependencyParticipants []string // immutable own component; no retained class objects/graph
	independentAcyclicDone bool     // guarded by nativeMembersMu; acyclic independent entry.once completed
	family                 *nativeMemberFamily
	source                 string
}

func (z *JarFS) nativeMemberReader(obj *ClassObject) *ClassObjectDumper {
	if obj == nil {
		obj = &ClassObject{}
	}
	d := NewClassObjectDumper(obj)
	d.options.TargetSourceVersion = z.targetSourceVersion
	d.options.SourceCompiler = z.sourceCompiler
	d.options.RetainUnprovedSource = z.retainUnprovedSource
	d.options.Mode = z.decompileMode
	d.options.EnableRecoveryEvidence = z.enableRecoveryEvidence
	d.options.sourceFieldMetadata = z.sourceFieldMetadata
	d.options.sourceLambdaMetadata = z.sourceLambdaMetadata
	if z.sourceConstructorLowering != nil {
		d.options.reconstructionPhysicalRoot = obj
		d.nativeCheckedEscapeRecorder = z.sourceConstructorLowering
	}
	d.foldSiblingResolver = z.enumSiblingResolver()
	d.parsedJar = z
	d.declarationResolver = z.declarationResolver
	if z.archive != nil && z.archive.budget != nil {
		d.Work = z.archive.budget.Work()
		d.options.Context = z.archive.ctx
		d.options.TargetRelease = z.archive.targetRelease
	}
	return d
}
func (z *JarFS) originalMemberIndex() *nativeMemberIndex {
	policy, policyErr := z.boundJarReleaseSelection()
	if policyErr != nil || policy.work(1) != nil {
		return &nativeMemberIndex{}
	}
	idx := &z.nativeMembersIndex
	idx.once.Do(func() {
		idx.constructors = map[string]map[string]bool{}
		idx.captureUsers = map[string]map[string]bool{}
		idx.typeUsers = map[string]map[string]bool{}
		idx.handles = map[string]bool{}
		idx.handleTargets = map[string][]nativeMemberHandleTarget{}
		idx.getterUsers = map[string]map[string]bool{}
		idx.accessorDeclarations = map[string]map[string]bool{}
		idx.getterHandles = map[string]bool{}
		idx.getterInvalidReferences = map[string]bool{}
		effectiveRelease, releaseErr := z.effectiveJarRelease()
		if releaseErr != nil {
			return
		}
		total, classes, edges := int64(0), 0, 0
		memberKeyBytes := int64(0)
		seenClasses := map[string]bool{}
		entries, catalogErr := policy.catalog()
		if catalogErr != nil {
			return
		}
		visit := func(path string) error {
			if !jarCanonicalEntry(path) {
				return nil
			}
			if !strings.HasSuffix(path, ".class") {
				return nil
			}
			logical := path
			if strings.HasPrefix(path, "META-INF/") {
				release, candidate, known := physicalClassNamespace(path)
				if !known || release > effectiveRelease {
					return nil
				}
				logical = candidate
			}
			if seenClasses[logical] {
				return nil
			}
			seenClasses[logical] = true
			classes++
			if classes > 131072 {
				return fmt.Errorf("member index class limit")
			}
			raw, e := z.readJarEntry(logical)
			if e != nil {
				return e
			}
			total += int64(len(raw))
			if total > 512<<20 {
				return fmt.Errorf("member index byte limit")
			}
			reader := z.nativeMemberReader(nil)
			if reader.Work != nil && reader.Work.CheckAlloc(int64(len(raw))) != nil {
				return fmt.Errorf("member index budget")
			}
			obj, e := reader.parseResolvedNamed(strings.TrimSuffix(logical, ".class"), raw)
			if e != nil || obj.GetClassName()+".class" != logical {
				return fmt.Errorf("member index identity")
			}
			referencer := obj.GetClassName()
			var cachedRaw []byte
			if !policy.hasArchiveByteLimit() {
				cachedRaw = raw
			}
			z.storeCachedArchiveClass(referencer, obj, cachedRaw, len(raw))
			record := func(table map[string]map[string]bool, owner string) bool {
				if table[owner][referencer] {
					return true
				}
				edges++
				if edges > 1<<20 || !nativeProofWork(reader.Work, 1) || reader.Work != nil && reader.Work.CheckAlloc(int64(edges)*96) != nil {
					return false
				}
				if table[owner] == nil {
					table[owner] = map[string]bool{}
				}
				table[owner][referencer] = true
				return true
			}
			for _, method := range obj.Methods {
				if method == nil || !nativeProofWork(reader.Work, 1) {
					return fmt.Errorf("accessor declaration metadata")
				}
				n, nk := sourceBridgeUTF8(obj, method.NameIndex)
				if !nk {
					return fmt.Errorf("accessor declaration name")
				}
				if !strings.HasPrefix(n, "access$") {
					continue
				}
				d, dk := sourceBridgeUTF8(obj, method.DescriptorIndex)
				if !dk || len(n) > 65535 || len(d) > 65535 || !nativeProofWork(reader.Work, int64(len(n)+len(d))+1) {
					return fmt.Errorf("accessor declaration type")
				}
				if reader.Work != nil && reader.Work.CheckAlloc(memberKeyBytes+int64(edges+1)*96+int64(len(d))*32+128) != nil {
					return fmt.Errorf("member index accessor descriptor budget")
				}
				if _, _, e := callbinding.Descriptor(d); e != nil {
					return e
				}
				if method.AccessFlags&0x0040 != 0 {
					continue
				}
				retained := int64(len(n)+len(d)+len(referencer)) + 128
				if retained > (128<<20)-memberKeyBytes || !nativeProofWork(reader.Work, retained) {
					return fmt.Errorf("accessor declaration storage")
				}
				memberKeyBytes += retained
				if reader.Work != nil && reader.Work.CheckAlloc(memberKeyBytes+int64(edges+1)*96) != nil {
					return fmt.Errorf("accessor declaration memory")
				}
				if !record(idx.accessorDeclarations, n+"\x00"+d) {
					return fmt.Errorf("accessor declaration edge limit")
				}
			}
			references, closed := nativeMemberDependencyNames(obj, reader.Work)
			if !closed {
				return fmt.Errorf("member index type closure")
			}
			for _, name := range references {
				if !record(idx.typeUsers, name) {
					return fmt.Errorf("member index type edge limit")
				}
			}
			for _, constant := range obj.ConstantPool {
				if !nativeProofWork(reader.Work, 1) {
					return fmt.Errorf("member index work")
				}
				member := nativeConstantMember(constant)
				if member == nil {
					continue
				}
				owner, ok := sourceBridgeClassName(obj, member.ClassIndex)
				if !ok {
					return fmt.Errorf("member index owner")
				}
				if member.NameAndTypeIndex == 0 || int(member.NameAndTypeIndex) > len(obj.ConstantPool) {
					return fmt.Errorf("member index reference")
				}
				nt, ok := obj.ConstantPool[member.NameAndTypeIndex-1].(*ConstantNameAndTypeInfo)
				if !ok || nt == nil {
					return fmt.Errorf("member index name type")
				}
				name, ok := sourceBridgeUTF8(obj, nt.NameIndex)
				if !ok {
					return fmt.Errorf("member index member")
				}
				switch constant.(type) {
				case *ConstantMethodrefInfo, *ConstantInterfaceMethodrefInfo:
					if strings.HasPrefix(name, "access$") {
						desc, known := sourceBridgeUTF8(obj, nt.DescriptorIndex)
						if _, normalMethodRef := constant.(*ConstantMethodrefInfo); !normalMethodRef {
							idx.getterInvalidReferences[nativeMemberGetterKey(owner, name, desc)] = true
						}
						if !known || !record(idx.getterUsers, nativeMemberGetterKey(owner, name, desc)) {
							return fmt.Errorf("member getter reference")
						}
					}
					if name == "<init>" {
						if !record(idx.constructors, owner) {
							return fmt.Errorf("member index edge limit")
						}
					}
				case *ConstantFieldrefInfo:
					// Index physical field users independently of source spelling.
					// Capture roles are proved later from original constructor
					// stores; a val$ capture cannot vanish from archive closure
					// merely because only this$ spellings were indexed.
					keyBytes := int64(len(owner)) + int64(len(name)) + 1
					// Repeated long owner prefixes can make materialized keys much
					// larger than the class input or its edge count. Charge before
					// concatenation/map hashing, with a conservative archive cap
					// even when no caller supplies a request budget.
					if keyBytes > (128<<20)-memberKeyBytes || !nativeProofWork(reader.Work, keyBytes) {
						return fmt.Errorf("member index field-key budget")
					}
					memberKeyBytes += keyBytes
					if reader.Work != nil && reader.Work.CheckAlloc(memberKeyBytes+int64(edges+1)*96) != nil {
						return fmt.Errorf("member index field-key budget")
					}
					if !record(idx.captureUsers, nativeMemberCaptureIndexKey(owner, name)) {
						return fmt.Errorf("member index edge limit")
					}
				}
			}
			for _, constant := range obj.ConstantPool {
				handle, ok := constant.(*ConstantMethodHandleInfo)
				if !ok || handle == nil {
					continue
				}
				if handle.ReferenceIndex == 0 || int(handle.ReferenceIndex) > len(obj.ConstantPool) {
					return fmt.Errorf("member index handle")
				}
				member := nativeConstantMember(obj.ConstantPool[handle.ReferenceIndex-1])
				if member == nil {
					return fmt.Errorf("member index handle kind")
				}
				owner, known := sourceBridgeClassName(obj, member.ClassIndex)
				if !known {
					return fmt.Errorf("member index handle owner")
				}
				idx.handles[owner] = true
				if member.NameAndTypeIndex == 0 || int(member.NameAndTypeIndex) > len(obj.ConstantPool) {
					return fmt.Errorf("member handle name type")
				}
				nt, valid := obj.ConstantPool[member.NameAndTypeIndex-1].(*ConstantNameAndTypeInfo)
				if !valid || nt == nil {
					return fmt.Errorf("member handle name type")
				}
				name, nok := sourceBridgeUTF8(obj, nt.NameIndex)
				desc, dok := sourceBridgeUTF8(obj, nt.DescriptorIndex)
				if !nok || !dok {
					return fmt.Errorf("member handle symbol")
				}
				_, methodRef := obj.ConstantPool[handle.ReferenceIndex-1].(*ConstantMethodrefInfo)
				edges++
				if edges > 1<<20 || len(idx.handleTargets[owner]) >= 4096 || !nativeProofWork(reader.Work, 1) || reader.Work != nil && reader.Work.CheckAlloc(int64(len(idx.handleTargets[owner])+1)*112) != nil {
					return fmt.Errorf("member handle target limit")
				}
				idx.handleTargets[owner] = append(idx.handleTargets[owner], nativeMemberHandleTarget{kind: handle.ReferenceKind, methodRef: methodRef, name: name, descriptor: desc, referencer: referencer})
				idx.getterHandles[nativeMemberGetterKey(owner, name, desc)] = true
			}
			return nil
		}
		for _, entry := range entries {
			if policy.work(1) != nil || visit(entry) != nil {
				return
			}
		}
		idx.valid = true
	})
	if policy.work(1) != nil {
		return &nativeMemberIndex{}
	}
	return idx
}
func (z *JarFS) nativeMemberEntry(obj *ClassObject) *nativeMemberCacheEntry {
	owner, known := z.nativeMemberOriginalSourceOwner(obj)
	if !known {
		return nil
	}
	entry := z.nativeMemberPolicyEntry(owner)
	if entry == nil {
		return nil
	}
	entry.once.Do(func() {
		prepared := z.admitNativeMemberLocal(entry, obj, owner)
		if !entry.planKnown {
			return
		}
		if prepared == nil {
			prepared = z.nativeMemberLocalPlan(obj, owner)
		}
		result := z.finishNativeMemberFamily(prepared, z.nativeMemberLookup, false)
		if result == nil {
			return
		}
		d, p, src := prepared.reader, result.family, result.source
		if d.Work != nil && d.Work.CheckAlloc(int64(len(src))) != nil {
			return
		}
		if !z.reserveOwnershipSource(int64(len(src))) {
			return
		}
		z.nativeMembersMu.Lock()
		if int64(len(src)) > (16<<20)-z.nativeMembersBytes {
			z.nativeMembersMu.Unlock()
			return
		}
		z.nativeMembersBytes += int64(len(src))
		z.nativeMembersMu.Unlock()
		entry.family = p
		entry.source = src
	})
	return entry
}

// Root admission is shared by ordinary and transactional source planning.
// A compiler enum table has an unnamed synthetic InnerClasses row; omitting
// that role in only one path lets a helper select a transaction its root
// cannot subsequently read. Admission grants no ownership: the original
// family, dependency, final-source and ordinal proofs still have to close.
func (z *JarFS) nativeMemberRootCandidate(obj *ClassObject) bool {
	if z == nil || obj == nil {
		return false
	}
	owner := obj.GetClassName()
	candidate := false
	for _, attribute := range obj.Attributes {
		if inner, ok := attribute.(*InnerClassesAttribute); ok && inner != nil {
			for _, row := range inner.Classes {
				if row == nil {
					return false
				}
				outer, known := sourceBridgeClassName(obj, row.OuterClassInfoIndex)
				if known && outer == owner && row.InnerNameIndex != 0 || row.OuterClassInfoIndex == 0 && row.InnerNameIndex != 0 || row.InnerNameIndex == 0 && row.InnerClassAccessFlags == 0x1008 {
					candidate = true
				}
			}
		}
	}
	return candidate || z.nativeMemberReader(obj).nativeMemberHasAnonymousDeclarations()
}

func (z *JarFS) nativeMemberPolicyEntry(key string) *nativeMemberCacheEntry {
	z.nativeMembersMu.Lock()
	defer z.nativeMembersMu.Unlock()
	entry := z.nativeMembersCache[key]
	if entry == nil {
		if len(z.nativeMembersCache)+len(z.nativeMemberTransactions) >= nativeMemberCacheLimit {
			return nil
		}
		if z.nativeMembersCache == nil {
			z.nativeMembersCache = map[string]*nativeMemberCacheEntry{}
		}
		entry = &nativeMemberCacheEntry{}
		z.nativeMembersCache[key] = entry
	}
	return entry
}

// Admission is a pure planning phase: it neither follows source cache entries
// nor reserves/publishes source. Rendering always uses its own fresh mutable
// plan after another caller has consumed the original admission attempt.
// A bare failed cache decision is not affirmative evidence of a physical
// declaration layout. Record an actual original local-plan refusal separately,
// with resource failures remaining unproved. The same once synchronizes this
// fact across ordinary reads, transactions and declaration-only queries.
func (z *JarFS) admitNativeMemberLocal(entry *nativeMemberCacheEntry, obj *ClassObject, owner string) *nativeMemberPrepared {
	if z == nil || entry == nil {
		return nil
	}
	var plan *nativeMemberPrepared
	entry.planOnce.Do(func() {
		plan = z.nativeMemberLocalPlan(obj, owner)
		entry.planKnown = plan != nil
		work := z.nativeMemberReader(obj).Work
		entry.originalPlanRefusal = plan == nil && (work == nil || work.Check() == nil)
	})
	return plan
}

func (z *JarFS) nativeMemberLocalPlan(obj *ClassObject, owner string) *nativeMemberPrepared {
	root := obj
	if root == nil || root.GetClassName() != owner {
		var valid bool
		root, _, _, valid = z.loadCachedArchiveClass(owner, z.nativeMemberReader(obj).Work)
		if !valid || root == nil || root.GetClassName() != owner {
			return nil
		}
	}
	return z.prepareNativeMemberFamilyUnpublished(root)
}

// Every body emitted in the joint source unit contributes binding dependencies,
// including anonymous declarations whose referenced types occur only in a
// descriptor or Signature. Reuse the already proved ownership; do not consult
// the family cache recursively or import an external class into its private nest.
func nativeMemberDependencyObjects(root *ClassObject, p *nativeMemberFamily, work *workbudget.Budget) ([]*ClassObject, bool) {
	if root == nil || p == nil || p.failed || root.GetClassName() != p.owner ||
		len(p.children) > nativeMemberLayoutNodeLimit || len(p.anonymousUnits) > 64 || len(p.enumConstants) > 64 || len(p.methodLocals) > 64 ||
		!nativeProofWork(work, int64(len(p.children)+len(p.anonymousUnits)+len(p.enumConstants)+len(p.methodLocals)+1)) ||
		work != nil && work.CheckAlloc(int64(len(p.children)+len(p.anonymousUnits)+len(p.enumConstants)+len(p.methodLocals)+1)*128) != nil {
		return nil, false
	}
	objects := []*ClassObject{root}
	seen := map[string]bool{p.owner: true}
	add := func(name string, object *ClassObject) bool {
		if object == nil || object.GetClassName() != name || seen[name] {
			return false
		}
		seen[name] = true
		objects = append(objects, object)
		return true
	}
	for name, child := range p.children {
		if child == nil || !add(name, child.object) {
			return nil, false
		}
	}
	for name, group := range p.anonymousUnits {
		if group == nil || group.failed || group.children[name] == nil || !add(name, group.children[name].object) {
			return nil, false
		}
	}
	for name, local := range p.methodLocals {
		if local == nil || !add(name, local.object) {
			return nil, false
		}
	}
	for name, body := range p.enumConstants {
		if body == nil || !add(name, body.object) {
			return nil, false
		}
	}
	return objects, true
}
func (z *JarFS) nativeMemberLookup(name string) *nativeMemberClass {
	return z.nativeMemberLookupMode(name, true)
}

func (z *JarFS) nativeMemberStandardLookup(name string) *nativeMemberClass {
	return z.nativeMemberLookupMode(name, false)
}

func (z *JarFS) nativeMemberLookupMode(name string, independent bool) *nativeMemberClass {
	name = strings.ReplaceAll(name, ".", "/")
	if !strings.Contains(name, "$") {
		return nil
	}
	obj, _, _, valid := z.loadCachedArchiveClass(name, z.nativeMemberReader(nil).Work)
	if !valid || obj == nil || obj.GetClassName() != name {
		return nil
	}
	if _, _, _, known := z.originalMemberOwnerCached(obj); !known {
		return nil
	}
	entry := z.nativeMemberEntry(obj)
	if entry == nil || entry.family == nil {
		entry = z.nativeMemberTransactionEntry(obj)
	}
	if (entry == nil || entry.family == nil) && independent {
		entry = z.nativeMemberIndependentEntry(obj)
	}
	if entry == nil || entry.family == nil {
		return nil
	}
	if root := entry.family.independentRoot; root != nil && name == entry.family.owner {
		return root.declaration
	}
	return entry.family.children[name]
}
func (z *JarFS) nativeMemberSource(obj *ClassObject) ([]byte, bool) {
	entry := z.nativeMemberEntry(obj)
	if entry == nil || entry.family == nil {
		entry = z.nativeMemberTransactionEntry(obj)
	}
	if entry == nil || entry.family == nil {
		entry = z.nativeMemberIndependentEntry(obj)
	}
	if entry == nil || entry.family == nil {
		return nil, false
	}
	if z.archive != nil && z.archive.budget != nil {
		work := z.archive.budget.Work()
		if work.CheckAlloc(int64(len(entry.source))) != nil || work.CheckOutput(int64(len(entry.source))) != nil {
			return nil, false
		}
	}
	if obj.GetClassName() == entry.family.owner {
		return []byte(entry.source), true
	}
	if local := entry.family.methodLocals[obj.GetClassName()]; local != nil && local.source != "" {
		return []byte("// original method-local declaration regenerated in its proved owning method\n"), true
	}
	if entry.family.enumConstants[obj.GetClassName()] != nil {
		return []byte("// original constant-specific body owned by proved member enum; javac regenerates its binary class\n"), true
	}
	if entry.family.children[obj.GetClassName()] != nil {
		return []byte("// original member body owned by " + entry.family.owner + "; javac regenerates its binary class\n"), true
	}
	if entry.family.emptyMarkers[obj.GetClassName()] != nil {
		if entry.family.usesNestAccess {
			return nil, false
		}
		return []byte("// original private-constructor marker body owned by " + entry.family.owner + "; javac regenerates its binary class\n"), true
	}
	if entry.family.enumSwitchTables[obj.GetClassName()] != nil {
		return []byte("// original enum-switch table regenerated by the proved source unit\n"), true
	}
	if group := entry.family.anonymousUnits[obj.GetClassName()]; group != nil {
		return []byte("// original anonymous body owned by " + group.owner + "; javac regenerates its binary class\n"), true
	}
	return nil, false
}

func (z *JarFS) nativeMemberRootSourceDegraded(owner string) bool {
	z.nativeMembersMu.Lock()
	defer z.nativeMembersMu.Unlock()
	entry := z.nativeMembersCache[owner]
	return entry != nil && entry.rootSourceDegraded
}

// Scope dependencies also occur only in field/method descriptors or Signature
// bounds. A CONSTANT_Class-only closure misses those source type bindings.
func nativeMemberDependencyNames(obj *ClassObject, work *workbudget.Budget) ([]string, bool) {
	return nativeMemberDependencyNamesWithoutStandaloneClass(obj, "", work)
}

// A protected type's redundant CONSTANT_Class/InnerClasses entry is not a
// Java source use. Keep every descriptor, Signature and annotation dependency;
// the caller separately checks actual class operands and member owners.
func nativeMemberDependencyNamesWithoutStandaloneClass(obj *ClassObject, omitted string, work *workbudget.Budget) ([]string, bool) {
	return nativeMemberDependencyNamesWithClassMask(obj, omitted, nil, work)
}

// A nil mask preserves the immutable archive/index overapproximation. Source
// transactions may restrict standalone class constants to original consumers.
// Declarations, generic signatures and annotations remain unconditional roots.
func nativeMemberDependencyNamesWithClassMask(obj *ClassObject, omitted string, classMask map[uint16]bool, work *workbudget.Budget) ([]string, bool) {
	return nativeMemberDependencyNamesWithConstantMasks(obj, omitted, classMask, nil, work)
}

func nativeMemberDependencyNamesWithConstantMasks(obj *ClassObject, omitted string, classMask, symbolicMask map[uint16]bool, work *workbudget.Budget) ([]string, bool) {
	names := []string{}
	seen := map[string]bool{}
	signatures := map[string]bool{}
	validatedDescriptors := map[uint16][]string{}
	requiredDescriptors := map[uint16]bool{}
	descriptorReferences := int64(0)
	add := func(n string) {
		n = strings.ReplaceAll(n, ".", "/")
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	signature := func(text string) bool {
		if signatures[text] {
			return true
		}
		signatures[text] = true
		if !nativeProofWork(work, int64(len(text))) {
			return false
		}
		refs, known := types.SignatureClassReferences(text)
		if !known {
			return false
		}
		for _, n := range refs {
			add(n)
		}
		return true
	}
	// Runtime descriptors have no generic nesting. Validate their exact JVM
	// grammar (including dimensions/parameter words), then scan reference leaves
	// iteratively. The Signature parser's generic depth cap is a separate domain.
	descriptor := func(index uint16, methodOnly, required bool) bool {
		text, known := sourceBridgeUTF8(obj, index)
		if !known || methodOnly && !strings.HasPrefix(text, "(") {
			return false
		}
		if refs, validated := validatedDescriptors[index]; validated {
			if required && !requiredDescriptors[index] {
				if !nativeProofWork(work, int64(len(refs))) {
					return false
				}
				for _, name := range refs {
					add(name)
				}
				requiredDescriptors[index] = true
			}
			return true
		}
		utf := obj.ConstantPool[index-1].(*ConstantUtf8Info)
		units := utf.semanticUnits()
		if !nativeProofWork(work, int64(len(units))+int64(len(text))) || work != nil && work.CheckAlloc(int64(len(validatedDescriptors)+1)*16) != nil {
			return false
		}
		var err error
		if strings.HasPrefix(text, "(") {
			err = mutf8.ValidateMethodDescriptor(units)
		} else {
			err = mutf8.ValidateFieldDescriptor(units)
		}
		if err != nil {
			return false
		}
		var refs []string
		for i := 0; i < len(text); i++ {
			if text[i] != 'L' {
				continue
			}
			end := strings.IndexByte(text[i+1:], ';')
			if end <= 0 {
				return false
			}
			if work != nil && work.CheckAlloc((descriptorReferences+int64(len(refs))+1)*32+int64(len(validatedDescriptors)+1)*32) != nil {
				return false
			}
			refs = append(refs, text[i+1:i+1+end])
			i += end + 1
		}
		descriptorReferences += int64(len(refs))
		validatedDescriptors[index] = refs
		if required {
			for _, name := range refs {
				add(name)
			}
			requiredDescriptors[index] = true
		}
		return true
	}
	for index, constant := range obj.ConstantPool {
		if !nativeProofWork(work, 1) {
			return nil, false
		}
		// Member and bootstrap descriptors can contain UTF8-only reference
		// types. Validate every symbol, even unused ones, but contribute its
		// binding edges only when an original consumer roots that symbol.
		// Declarations below contribute edges independently of this mask.
		var descriptorIndex uint16
		hasDescriptor, methodOnly := false, false
		switch constant := constant.(type) {
		case *ConstantNameAndTypeInfo:
			if constant == nil {
				return nil, false
			}
			descriptorIndex = constant.DescriptorIndex
			hasDescriptor = true
		case *ConstantMethodTypeInfo:
			if constant == nil {
				return nil, false
			}
			descriptorIndex = constant.DescriptorIndex
			hasDescriptor, methodOnly = true, true
		}
		if hasDescriptor && !descriptor(descriptorIndex, methodOnly, symbolicMask == nil || symbolicMask[uint16(index+1)]) {
			return nil, false
		}
		if cls, ok := constant.(*ConstantClassInfo); ok && cls != nil {
			n, known := sourceBridgeUTF8(obj, cls.NameIndex)
			if !known {
				return nil, false
			}
			if strings.HasPrefix(n, "[") {
				if !descriptor(cls.NameIndex, false, true) {
					return nil, false
				}
			} else {
				if n != omitted && (classMask == nil || classMask[uint16(index+1)]) {
					add(n)
				}
			}
		}
	}
	if work != nil && work.CheckAlloc(int64(len(obj.Fields)+len(obj.Methods))*8) != nil {
		return nil, false
	}
	declarations := append(append([]*MemberInfo(nil), obj.Fields...), obj.Methods...)
	for _, member := range declarations {
		if member == nil || !nativeProofWork(work, 1) {
			return nil, false
		}
		if !descriptor(member.DescriptorIndex, false, true) {
			return nil, false
		}
		if !nativeAnnotationDependencies(member.Attributes, work, add) {
			return nil, false
		}
		for _, attribute := range member.Attributes {
			if sig, ok := attribute.(*SignatureAttribute); ok {
				desc, known := sourceBridgeUTF8(obj, sig.SignatureIndex)
				if !known || !signature(desc) {
					return nil, false
				}
			}
		}
	}
	if !nativeAnnotationDependencies(obj.Attributes, work, add) {
		return nil, false
	}
	for _, attribute := range obj.Attributes {
		if sig, ok := attribute.(*SignatureAttribute); ok {
			desc, known := sourceBridgeUTF8(obj, sig.SignatureIndex)
			if !known || !signature(desc) {
				return nil, false
			}
		}
	}
	return names, true
}
