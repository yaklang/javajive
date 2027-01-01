package javaclassparser

import (
	"strings"

	"github.com/yaklang/javajive/internal/workbudget"
)

// A static declaration cuts the enclosing-instance and free-type-variable
// paths. It can therefore retain its existing independent binary declaration
// while owning its own named children. Its original outer remains metadata,
// never a member of this source/private scope.
type nativeMemberIndependentRoot struct {
	object       *ClassObject
	lexicalOwner string
	declaration  *nativeMemberClass // completed binding view; not family membership
}

func (c *ClassObjectDumper) originalNativeMemberIndependentRoot() *nativeMemberIndependentRoot {
	if c == nil || c.obj == nil || c.foldSiblingResolver == nil {
		return nil
	}
	obj := c.obj
	owner, name, flags, known := originalMemberOwner(obj)
	if !known || owner == obj.GetClassName() || flags&8 == 0 || flags&6 != 0 || obj.MinorVersion != 0 || obj.MajorVersion < 49 || obj.MajorVersion > 52 {
		return nil
	}
	// Ordinary class or proved static interface headers only. Do not transfer
	// enum, synthetic, assertion-status, modern-nest or private-root protocols.
	header := obj.AccessFlags
	ordinary := header & ^uint16(0x0431) == 0 && header&0x20 != 0 && header&0x410 != 0x410
	staticInterface := flags&0x600 == 0x600 && nativeMemberDeclarationKindRepresentable(obj, flags, c.Work)
	if !(ordinary || staticInterface) || flags != (header & ^uint16(0x20))|8 || !nativeMemberVersionMetadata(obj, c.Work) || !nativeSourceBinaryName(obj.GetClassName()) || !c.nativeMemberAnnotationTablesRepresentable() || !nativeMemberTypeScope(obj, nil, c.Work) {
		return nil
	}
	packet, valid := nativeMemberAssertionProof(obj, owner, c.Work)
	if !valid || packet != nil || !nativeMemberIndependentAssertionReferencesClosed(obj, c.Work) {
		return nil
	}
	for _, method := range obj.Methods {
		if method == nil || !nativeProofWork(c.Work, 1) || method.AccessFlags&2 != 0 {
			return nil
		}
	}
	if !c.nativeIndependentPrivateFieldsClosed(obj) {
		return nil
	}
	raw, found := c.foldSiblingResolver(owner)
	if !found {
		return nil
	}
	outer, err := c.parseResolvedNamed(owner, raw)
	if err != nil || outer.GetClassName() != owner {
		return nil
	}
	rows := 0
	if summary := c.parsedJar.cachedInnerSummary(outer); summary != nil && summary.validInnerTable {
		if row, ok := summary.byBinary[obj.GetClassName()]; ok && row.count == 1 && row.metaOK && row.parent == owner && row.simple == name && row.flags == flags {
			if !nativeProofWork(c.Work, summary.innerRowCount) {
				return nil
			}
			rows = 1
		} else if c.Work == nil || c.Work.Limit(workbudget.CounterGraphScans) <= 0 {
			return nil
		}
	}
	if rows == 0 {
		for _, attr := range outer.Attributes {
			table, ok := attr.(*InnerClassesAttribute)
			if !ok {
				continue
			}
			if table == nil {
				return nil
			}
			for _, row := range table.Classes {
				if row == nil || !nativeProofWork(c.Work, 1) {
					return nil
				}
				binary, known := sourceBridgeClassName(outer, row.InnerClassInfoIndex)
				if !known {
					return nil
				}
				if binary != obj.GetClassName() {
					continue
				}
				parent, pk := sourceBridgeClassName(outer, row.OuterClassInfoIndex)
				simple, nk := sourceBridgeUTF8(outer, row.InnerNameIndex)
				if !pk || !nk || parent != owner || simple != name || row.InnerClassAccessFlags != flags {
					return nil
				}
				rows++
			}
		}
	}
	if rows != 1 {
		return nil
	}
	declaration := c.proveNativeMemberDeclaration(obj, outer, c.originalNativeConstructorAccessBridges(), nil, c.nativeAnnotationDeclarationResolver())
	if declaration == nil || !declaration.static || declaration.owner != owner || declaration.name != name || declaration.flags != flags {
		return nil
	}
	declaration.sourceName = strings.ReplaceAll(obj.GetClassName(), "/", ".")
	return &nativeMemberIndependentRoot{object: obj, lexicalOwner: owner, declaration: declaration}
}

func (p *nativeMemberIndependentRoot) validFor(c *ClassObjectDumper) bool {
	if p == nil || p.object == nil || p.declaration == nil || c == nil || c.obj != p.object || p.declaration.object != p.object || p.declaration.owner != p.lexicalOwner || !p.declaration.static || p.declaration.sourceName != strings.ReplaceAll(p.object.GetClassName(), "/", ".") {
		return false
	}
	fresh := c.originalNativeMemberIndependentRoot()
	return fresh != nil && fresh.lexicalOwner == p.lexicalOwner && fresh.declaration.flags == p.declaration.flags && fresh.declaration.name == p.declaration.name
}

func (p *nativeMemberIndependentRoot) familyClosed(f *nativeMemberFamily, work *workbudget.Budget) bool {
	if p == nil || p.object == nil || f == nil || f.failed || f.independentRoot != p || f.owner != p.object.GetClassName() || f.lexicalObjects[f.owner] != p.object || f.lexicalObjects[p.lexicalOwner] != nil || len(f.modernNestObjects) != 0 || len(f.enumConstants) != 0 || len(f.enumSwitchTables) != 0 || len(f.methodLocals) != 0 || !p.anonymousForestClosed(f, work) {
		return false
	}
	for _, child := range f.children {
		if child == nil || child.enumSynthesis != nil || child.assertions != nil || child.object == nil || child.object.MinorVersion != 0 || child.object.MajorVersion < 49 || child.object.MajorVersion > 52 || !nativeProofWork(work, 1) {
			return false
		}
		packet, known := nativeMemberAssertionProof(child.object, p.lexicalOwner, work)
		if !known || packet != nil || !nativeMemberIndependentAssertionReferencesClosed(child.object, work) {
			return false
		}
	}
	return true
}

// Reopen every anonymous parent from its original EnclosingMethod and bind it
// to exactly the same jointly prepared object/group. Reaching this static cut
// closes the path; its physical outer must never enter the private/source scope.
func (p *nativeMemberIndependentRoot) anonymousForestClosed(f *nativeMemberFamily, work *workbudget.Budget) bool {
	forest := f.anonymousForest
	if forest == nil {
		if len(f.anonymousUnits) != 0 || f.anonymous != nil {
			return false
		}
		for _, group := range f.memberAnonymous {
			if group != nil {
				return false
			}
		}
		return true
	}
	if forest.root != f.owner || forest.members != f || forest.objects[f.owner] != p.object || forest.objects[p.lexicalOwner] != nil || f.anonymous != forest.groups[f.owner] || len(f.anonymousUnits) != len(forest.units) || len(forest.units) > 64 || len(forest.objects) != 1+len(f.children)+len(forest.units) || len(f.lexicalObjects) != len(forest.objects) || !nativeProofWork(work, 1) || work != nil && work.CheckAlloc(int64(len(forest.objects))*512) != nil {
		return false
	}
	for name, object := range forest.objects {
		if object == nil || object.GetClassName() != name || f.lexicalObjects[name] != object || !nativeProofWork(work, 1) {
			return false
		}
		if name == f.owner {
			continue
		}
		if child := f.children[name]; child != nil && child.object == object {
			continue
		}
		if unit := forest.units[name]; unit != nil && unit.object == object {
			continue
		}
		return false
	}
	for owner, group := range forest.groups {
		if group == nil || group.failed || group.forest != forest || group.owner != owner || len(group.standalone) != 0 || forest.objects[owner] == nil || f.lexicalObjects[owner] != forest.objects[owner] || !nativeProofWork(work, 1) {
			return false
		}
	}
	for name, unit := range forest.units {
		if unit == nil || unit.object == nil || unit.object.GetClassName() != name || forest.objects[name] != unit.object || f.lexicalObjects[name] != unit.object || unit.assertions != nil || !nativeMemberJointAnonymousAccess(f, name, work) || !nativeMemberIndependentAssertionReferencesClosed(unit.object, work) {
			return false
		}
		current := name
		seen := map[string]bool{}
		for current != f.owner {
			if len(seen) >= 64 || seen[current] || !nativeProofWork(work, 1) {
				return false
			}
			seen[current] = true
			object := forest.objects[current]
			if object == nil {
				return false
			}
			if owner, _, known := originalAnonymousOwner(object); known {
				if forest.units[current] == nil || !nativeMemberJointAnonymousAccess(f, current, work) {
					return false
				}
				current = owner
				continue
			}
			child := f.children[current]
			owner, _, _, known := originalMemberOwner(object)
			if child == nil || !known || child.owner != owner || child.object != object {
				return false
			}
			current = owner
		}
	}
	for owner, group := range f.memberAnonymous {
		if group != forest.groups[owner] {
			return false
		}
	}
	return true
}

// A helper-owned assertion field also carries lexical status, even when the
// current interface/class has no local synthetic field. Its status owner needs
// a separate compiler proof before an independent source scope may use it.
func nativeMemberIndependentAssertionReferencesClosed(obj *ClassObject, work *workbudget.Budget) bool {
	if obj == nil {
		return false
	}
	for _, constant := range obj.ConstantPool {
		if !nativeProofWork(work, 1) {
			return false
		}
		ref, ok := constant.(*ConstantFieldrefInfo)
		if !ok {
			continue
		}
		if ref == nil || ref.NameAndTypeIndex == 0 || int(ref.NameAndTypeIndex) > len(obj.ConstantPool) {
			return false
		}
		symbol, ok := obj.ConstantPool[ref.NameAndTypeIndex-1].(*ConstantNameAndTypeInfo)
		if !ok || symbol == nil {
			return false
		}
		name, known := sourceBridgeUTF8(obj, symbol.NameIndex)
		if !known || name == nativeAssertionField {
			return false
		}
	}
	return true
}

// Find a static boundary using original self rows. Binary dollar spelling is
// never evidence of ownership. Choose the outermost static cut on that path:
// a nearer static child must not be independently emitted while the parent
// source family regenerates it. The existing depth and cycle bounds apply.
func (z *JarFS) nativeMemberIndependentObject(obj *ClassObject) *ClassObject {
	reader := z.nativeMemberReader(obj)
	seen := map[string]bool{}
	var boundary *ClassObject
	for depth := 0; depth < 64 && obj != nil; depth++ {
		binary := obj.GetClassName()
		if seen[binary] || !nativeProofWork(reader.Work, 1) {
			return nil
		}
		seen[binary] = true
		owner, _, flags, known := z.originalMemberOwnerCached(obj)
		if !known {
			// Anonymous children carry no named InnerClasses owner. Their original
			// EnclosingMethod establishes the path; completed forest publication
			// still proves exact ownership before suppressing a separate source.
			if enclosing, method, anonymous := originalAnonymousOwner(obj); anonymous && method != "" {
				owner, known = enclosing, true
			}
		}
		if !known {
			if z.nativeMemberTopLevelEvidenceCached(obj, reader.Work) {
				return boundary
			}
			return nil
		}
		if flags&8 != 0 {
			boundary = obj
		}
		if depth+1 < 64 && !seen[owner] {
			if s := z.lookupSiblingOwnerSummary(owner); s != nil && !s.selfValid && !s.hasEnclosing && s.topLevelValid {
				if p, err := z.boundJarReleaseSelection(); err == nil && !p.hasArchiveByteLimit() {
					if !nativeProofWork(reader.Work, 1) || p.work(1) != nil {
						return nil
					}
					if !nativeProofWork(reader.Work, 1) || !nativeProofWork(reader.Work, s.topLevelWork) {
						return nil
					}
					return boundary
				}
			}
		}
		var valid bool
		obj, _, _, valid = z.loadCachedArchiveClass(owner, reader.Work)
		if !valid || obj == nil || obj.GetClassName() != owner {
			return nil
		}
	}
	return nil
}

func (z *JarFS) nativeMemberIndependentEntry(obj *ClassObject) *nativeMemberCacheEntry {
	root := z.nativeMemberIndependentObject(obj)
	if root == nil {
		return nil
	}
	rootName := root.GetClassName()
	key := "independent-static\x00" + rootName
	reader := z.nativeMemberReader(root)
	unbounded := reader.Work == nil || (reader.Work.Check() == nil && !reader.Work.HasReadLimits() &&
		reader.Work.Limit(workbudget.CounterGraphScans) <= 0 && reader.Work.Limit(workbudget.CounterRequestWork) <= 0)
	if unbounded {
		z.nativeMembersMu.Lock()
		existing := z.nativeMembersCache[key]
		if existing == nil {
			if len(z.nativeMembersCache)+len(z.nativeMemberTransactions) >= nativeMemberCacheLimit {
				z.nativeMembersMu.Unlock()
				return nil
			}
		} else {
			if existing.standalone != nil {
				res := existing.standalone
				z.nativeMembersMu.Unlock()
				return res
			}
			if existing.independentAcyclicDone {
				z.nativeMembersMu.Unlock()
				return existing
			}
			if tx := existing.transaction; tx != nil && tx.completed && tx.independent {
				res := tx.entries[rootName]
				z.nativeMembersMu.Unlock()
				return res
			}
		}
		z.nativeMembersMu.Unlock()
	}
	certificate := reader.originalNativeMemberIndependentRoot()
	if certificate == nil {
		return nil
	}
	entry := z.nativeMemberPolicyEntry(key)
	if entry == nil {
		return nil
	}
	if result := z.nativeIndependentStandaloneEntry(entry, root, certificate); result != nil {
		return result
	}
	participants, cyclic, known := z.nativeMemberDependencyAdmission(rootName, reader.Work)
	if !known {
		return nil
	}
	if cyclic {
		return z.nativeIndependentTransactionEntry(root, participants)
	}
	entry.once.Do(func() {
		prepared := z.prepareNativeMemberFamilyFromRoot(root, certificate)
		// The independently keyed original graph proved this component acyclic.
		// Every other source dependency therefore follows the condensation DAG.
		lookup := z.nativeMemberLookup
		result := z.finishNativeMemberFamily(prepared, lookup, false)
		if result == nil {
			return
		}
		src := result.source
		if reader.Work != nil && reader.Work.CheckAlloc(int64(len(src))) != nil {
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
		entry.family = result.family
		entry.source = src
	})
	if reader.Work == nil || reader.Work.Err() == nil {
		z.nativeMembersMu.Lock()
		entry.independentAcyclicDone = true
		z.nativeMembersMu.Unlock()
	}
	return entry
}

// A nonleaf boundary may already close without activating an independent peer:
// terminal physical declarations and ordinary completed families suffice. Keep
// that original completion path before asking for a larger dependency domain.
// The separate once publishes only its own result, never an in-progress SCC
// entry. A successful source partition is pinned before any SCC may claim it.
func (z *JarFS) nativeIndependentStandaloneEntry(entry *nativeMemberCacheEntry, root *ClassObject, certificate *nativeMemberIndependentRoot) *nativeMemberCacheEntry {
	if z == nil || entry == nil || root == nil || certificate == nil {
		return nil
	}
	entry.standaloneOnce.Do(func() {
		prepared := z.prepareNativeMemberFamilyFromRoot(root, certificate)
		if prepared == nil || prepared.family == nil {
			return
		}
		f := prepared.family
		if len(f.children) == 0 && len(f.methodLocals) == 0 && len(f.enumConstants) == 0 && len(f.enumSwitchTables) == 0 && len(f.anonymousUnits) == 0 && f.anonymous == nil && f.anonymousForest == nil {
			// Leaves retain the dependency protocol, including atomic peer cycles.
			return
		}
		result := z.finishNativeMemberFamily(prepared, z.nativeMemberStandardLookup, false)
		if result == nil {
			return
		}
		size := int64(len(result.source))
		if prepared.reader.Work != nil && prepared.reader.Work.CheckAlloc(size) != nil {
			return
		}
		z.nativeMembersMu.Lock()
		defer z.nativeMembersMu.Unlock()
		ordinary := z.nativeMembersCache[root.GetClassName()]
		if entry.transaction != nil || entry.flatSourceCommitted || ordinary != nil && (ordinary.transaction != nil || ordinary.flatSourceCommitted) || size > (16<<20)-z.nativeMembersBytes || !z.reserveOwnershipSource(size) {
			return
		}
		z.nativeMembersBytes += size
		entry.flatSourceCommitted = true
		entry.standalone = result
	})
	return entry.standalone
}

// A proved independent static boundary retains its original ClassFile
// visibility. Its physical outer remains metadata, so the broad flat-unit
// visibility policy must not widen this separately proved source scope.
func (c *ClassObjectDumper) nativeMemberIndependentSourceHeader() bool {
	if c == nil || c.obj == nil || c.nativeMemberCurrent != nil || c.nativeMemberRoot == nil {
		return false
	}
	p := c.nativeMemberRoot
	return p.owner == c.obj.GetClassName() && p.independentRoot != nil && p.independentRoot.validFor(c) && p.independentRoot.familyClosed(p, c.Work)
}
