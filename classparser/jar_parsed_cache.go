package javaclassparser

import (
	"hash/maphash"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/internal/workbudget"
)

const (
	jarParsedClassCacheMaxBytes   = 32 << 20
	jarParsedClassCacheMaxEntries = 131072
	jarParsedClassMaxEntryBytes   = 1 << 20
)

var (
	parsedClassKeySeed1 = maphash.MakeSeed()
	parsedClassKeySeed2 = maphash.MakeSeed()
)

// parsedClassKey identifies immutable .class byte slices in the process-local
// JarFS parsed-class cache using two independent 64-bit maphash digests plus
// exact byte length (128-bit collision resistance at hardware AES-NI speed).
type parsedClassKey struct {
	h1   uint64
	h2   uint64
	size int
}

func makeParsedClassKey(data []byte) parsedClassKey {
	return parsedClassKey{
		h1:   maphash.Bytes(parsedClassKeySeed1, data),
		h2:   maphash.Bytes(parsedClassKeySeed2, data),
		size: len(data),
	}
}

// estimatedParsedClassBytes approximates the real Go heap footprint of a
// cached ClassObject plus its optional raw bytes so JarFS.parsedClasses stays
// bounded by actual live heap rather than raw .class length (which amplifies
// ~8-12x once constant pools, members, and attributes are decoded).
func estimatedParsedClassBytes(obj *ClassObject, rawLen int, hasRaw bool) int64 {
	if rawLen <= 0 {
		return 0
	}
	est := int64(rawLen)
	if obj != nil {
		objEst := int64(len(obj.ConstantPool))*128 +
			int64(len(obj.Methods)+len(obj.Fields))*512 +
			int64(len(obj.Attributes))*256 + 2048
		if hasRaw {
			objEst += int64(rawLen)
		}
		if objEst > est {
			est = objEst
		}
	}
	if est > jarParsedClassMaxEntryBytes && rawLen <= jarParsedClassMaxEntryBytes {
		est = jarParsedClassMaxEntryBytes
	}
	return est
}

type parsedHashRecord struct {
	sum   parsedClassKey
	bytes int64
}

type parsedInnerRow struct {
	parent string
	simple string
	flags  uint16
	metaOK bool
	count  int
}

type parsedInnerSummary struct {
	validInnerTable bool
	innerRowCount   int64
	topLevelValid   bool
	topLevelWork    int64
	selfOwner       string
	selfName        string
	selfFlags       uint16
	selfValid       bool
	byBinary        map[string]parsedInnerRow
}

type jarParsedClassEntry struct {
	raw         []byte
	rawLen      int
	present     bool
	valid       bool
	obj         *ClassObject
	hash        parsedClassKey
	hasHash     bool
	cachedBytes int64
	inOrder     bool
	used        atomic.Uint32

	bindingMu     sync.Mutex
	bindingCached bool
	bindingValid  bool
	bindingNames  []string

	invocMu     sync.Mutex
	invocCached [2]bool
	invocValid  [2]bool
	invocClass  [2]callbinding.Class

	genSigMu      sync.Mutex
	genSigCached  bool
	genSigClass   string
	genSigMethods map[string]string

	innerMu      sync.Mutex
	innerCached  bool
	innerSummary *parsedInnerSummary
}

func touchParsedEntry(entry *jarParsedClassEntry) {
	if entry != nil && entry.used.Load() == 0 {
		entry.used.Store(1)
	}
}

// evictParsedCacheLocked bounds parsedClassBytes and parsedClasses entry count
// using second-chance Clock eviction over named entries (keeping frequently
// referenced outer/base classes resident on large archives) with FIFO fallback
// for standalone hash-only entries. Caller must hold z.parsedClassMu.Lock().
func (z *JarFS) evictParsedCacheLocked(needBytes int64, needSlot bool) {
	if needBytes > jarParsedClassCacheMaxBytes {
		return
	}
	for (z.parsedClassBytes+needBytes > jarParsedClassCacheMaxBytes || (needSlot && len(z.parsedClasses) >= jarParsedClassCacheMaxEntries)) &&
		(len(z.parsedOrder) > 0 || len(z.parsedHashOrder) > 0) {
		if len(z.parsedOrder) > 0 {
			if z.parsedClockHand >= len(z.parsedOrder) {
				z.parsedClockHand = 0
			}
			key := z.parsedOrder[z.parsedClockHand]
			entry := z.parsedClasses[key]
			if entry == nil {
				last := len(z.parsedOrder) - 1
				z.parsedOrder[z.parsedClockHand] = z.parsedOrder[last]
				z.parsedOrder[last] = ""
				z.parsedOrder = z.parsedOrder[:last]
				continue
			}
			if entry.used.Swap(0) != 0 {
				z.parsedClockHand++
				continue
			}
			delete(z.parsedClasses, key)
			if entry.hasHash {
				delete(z.parsedByHash, entry.hash)
			}
			z.parsedClassBytes -= entry.cachedBytes
			if z.parsedClassBytes < 0 {
				z.parsedClassBytes = 0
			}
			last := len(z.parsedOrder) - 1
			z.parsedOrder[z.parsedClockHand] = z.parsedOrder[last]
			z.parsedOrder[last] = ""
			z.parsedOrder = z.parsedOrder[:last]
			continue
		}
		rec := z.parsedHashOrder[0]
		z.parsedHashOrder = z.parsedHashOrder[1:]
		if len(z.parsedHashOrder) == 0 {
			z.parsedHashOrder = nil
		}
		delete(z.parsedByHash, rec.sum)
		z.parsedClassBytes -= rec.bytes
		if z.parsedClassBytes < 0 {
			z.parsedClassBytes = 0
		}
	}
}

// jarClassExists checks whether internalName maps to a physical class entry in
// this JarFS view without decompressing the ZIP entry. It always meters release
// selection work so cancellation and budgets fail closed even on cache hits.
func (z *JarFS) jarClassExists(internalName string) (present bool, ok bool) {
	if z == nil || internalName == "" {
		return false, true
	}
	p, err := z.boundJarReleaseSelection()
	if err != nil {
		return false, false
	}
	if err := p.work(1); err != nil {
		return false, false
	}
	z.parsedClassMu.RLock()
	entry, cached := z.parsedClasses[internalName]
	var presentVal bool
	if cached {
		presentVal = entry.present
	}
	z.parsedClassMu.RUnlock()
	if cached {
		return presentVal, true
	}
	name := jarLogicalPath(internalName + ".class")
	chosen := name
	if !strings.HasPrefix(name, "META-INF/") {
		target, err := z.effectiveJarRelease()
		if err != nil {
			return false, false
		}
		chosen, err = p.selectPath(name, target, z.jarReleaseRole)
		if err != nil {
			return false, false
		}
	}
	if _, err := p.catalog(); err != nil {
		return false, false
	}
	idx, found := p.exact[chosen]
	if !found || idx < 0 {
		z.cacheMissingArchiveClass(internalName)
		return false, true
	}
	return true, true
}

var missingArchiveClassEntry = &jarParsedClassEntry{present: false}

func (z *JarFS) cacheMissingArchiveClass(internalName string) {
	z.parsedClassMu.Lock()
	defer z.parsedClassMu.Unlock()
	if z.parsedClasses == nil {
		z.parsedClasses = make(map[string]*jarParsedClassEntry)
	}
	if _, exists := z.parsedClasses[internalName]; exists || len(z.parsedClasses) >= jarParsedClassCacheMaxEntries {
		return
	}
	z.parsedClasses[internalName] = missingArchiveClassEntry
}

func (z *JarFS) storeCachedArchiveClass(internalName string, obj *ClassObject, raw []byte, rawLen int) {
	if z == nil || internalName == "" || obj == nil || rawLen <= 0 || rawLen > jarParsedClassMaxEntryBytes {
		return
	}
	var sum parsedClassKey
	haveSum := len(raw) > 0
	if haveSum {
		sum = makeParsedClassKey(raw)
	}
	z.parsedClassMu.Lock()
	defer z.parsedClassMu.Unlock()
	if z.parsedClasses == nil {
		z.parsedClasses = make(map[string]*jarParsedClassEntry)
	}
	if haveSum && z.parsedByHash == nil {
		z.parsedByHash = make(map[parsedClassKey]*ClassObject)
	}
	need := estimatedParsedClassBytes(obj, rawLen, len(raw) > 0)
	if existing, ok := z.parsedClasses[internalName]; ok && existing != missingArchiveClassEntry {
		touchParsedEntry(existing)
		targetBytes := estimatedParsedClassBytes(obj, rawLen, existing.raw != nil || len(raw) > 0)
		delta := int64(0)
		if targetBytes > existing.cachedBytes {
			delta = targetBytes - existing.cachedBytes
		}
		if delta > 0 {
			z.evictParsedCacheLocked(delta, false)
			existing, ok = z.parsedClasses[internalName]
		}
		if ok && existing != missingArchiveClassEntry {
			if existing.obj == nil {
				existing.obj = obj
				existing.valid = true
				existing.present = true
				existing.rawLen = rawLen
			}
			if existing.raw == nil && len(raw) > 0 && z.parsedClassBytes+delta <= jarParsedClassCacheMaxBytes {
				existing.raw = raw
				if delta > 0 {
					existing.cachedBytes += delta
					z.parsedClassBytes += delta
					delta = 0
				}
			} else if delta > 0 && z.parsedClassBytes+delta <= jarParsedClassCacheMaxBytes {
				existing.cachedBytes += delta
				z.parsedClassBytes += delta
			}
			if existing.cachedBytes > 0 && !existing.inOrder {
				existing.inOrder = true
				z.parsedOrder = append(z.parsedOrder, internalName)
			}
			if haveSum && !existing.hasHash {
				if _, exists := z.parsedByHash[sum]; !exists && len(z.parsedByHash) < jarParsedClassCacheMaxEntries {
					z.parsedByHash[sum] = obj
					existing.hash = sum
					existing.hasHash = true
				}
			}
			return
		}
	}
	z.evictParsedCacheLocked(need, true)
	if len(z.parsedClasses) >= jarParsedClassCacheMaxEntries || z.parsedClassBytes+need > jarParsedClassCacheMaxBytes {
		return
	}
	entry := &jarParsedClassEntry{
		raw:         raw,
		rawLen:      rawLen,
		present:     true,
		valid:       true,
		obj:         obj,
		cachedBytes: need,
		inOrder:     true,
	}
	if haveSum {
		if _, exists := z.parsedByHash[sum]; !exists && len(z.parsedByHash) < jarParsedClassCacheMaxEntries {
			z.parsedByHash[sum] = obj
			entry.hash = sum
			entry.hasHash = true
		}
	}
	z.parsedClasses[internalName] = entry
	z.parsedOrder = append(z.parsedOrder, internalName)
	z.parsedClassBytes += need
}

func (z *JarFS) lookupParsedByHash(sum parsedClassKey) *ClassObject {
	if z == nil {
		return nil
	}
	z.parsedClassMu.RLock()
	obj := z.parsedByHash[sum]
	z.parsedClassMu.RUnlock()
	return obj
}

// lookupParsedByNameRaw avoids SHA-256 hashing when data is the exact
// read-only byte slice previously served by readCachedSiblingRaw for
// internalName. Any different slice backing array or length falls back to
// full content hashing.
func (z *JarFS) lookupParsedByNameRaw(internalName string, data []byte) *ClassObject {
	if z == nil || internalName == "" || len(data) == 0 {
		return nil
	}
	z.parsedClassMu.RLock()
	entry := z.parsedClasses[internalName]
	var obj *ClassObject
	if entry != nil && entry.obj != nil && len(entry.raw) == len(data) && &entry.raw[0] == &data[0] {
		touchParsedEntry(entry)
		obj = entry.obj
	}
	z.parsedClassMu.RUnlock()
	return obj
}

func (z *JarFS) attachParsedByNameRaw(internalName string, data []byte, obj *ClassObject) {
	if z == nil || internalName == "" || len(data) == 0 || obj == nil {
		return
	}
	z.parsedClassMu.Lock()
	defer z.parsedClassMu.Unlock()
	entry := z.parsedClasses[internalName]
	if entry == nil || entry.obj != nil || len(entry.raw) != len(data) || &entry.raw[0] != &data[0] {
		return
	}
	touchParsedEntry(entry)
	targetBytes := estimatedParsedClassBytes(obj, len(data), true)
	delta := int64(0)
	if targetBytes > entry.cachedBytes {
		delta = targetBytes - entry.cachedBytes
	}
	if delta > 0 {
		z.evictParsedCacheLocked(delta, false)
		entry = z.parsedClasses[internalName]
		if entry == nil || entry.obj != nil || len(entry.raw) != len(data) || &entry.raw[0] != &data[0] {
			return
		}
		if z.parsedClassBytes+delta > jarParsedClassCacheMaxBytes {
			return
		}
		entry.cachedBytes += delta
		z.parsedClassBytes += delta
	}
	entry.obj = obj
	entry.valid = true
	entry.present = true
	entry.rawLen = len(data)
}

func (z *JarFS) cachedInvocationMetadata(internalName string, obj *ClassObject, samePackage bool, work *workbudget.Budget, build func() (callbinding.Class, bool)) (callbinding.Class, bool) {
	if work != nil && work.Check() != nil {
		return callbinding.Class{}, false
	}
	if z == nil || internalName == "" || obj == nil {
		return build()
	}
	z.parsedClassMu.RLock()
	entry := z.parsedClasses[internalName]
	matches := entry != nil && entry.obj == obj
	if matches {
		touchParsedEntry(entry)
	}
	z.parsedClassMu.RUnlock()
	if !matches {
		return build()
	}
	idx := 0
	if samePackage {
		idx = 1
	}
	entry.invocMu.Lock()
	if entry.invocCached[idx] {
		cl, ok := entry.invocClass[idx], entry.invocValid[idx]
		entry.invocMu.Unlock()
		return cl, ok
	}
	entry.invocMu.Unlock()

	cl, ok := build()
	if work == nil || work.Check() == nil {
		entry.invocMu.Lock()
		if !entry.invocCached[idx] {
			entry.invocClass[idx] = cl
			entry.invocValid[idx] = ok
			entry.invocCached[idx] = true
		}
		entry.invocMu.Unlock()
	}
	return cl, ok
}

func (z *JarFS) cachedGenericDeclarationSignatures(internalName string, obj *ClassObject, work *workbudget.Budget, build func() (string, map[string]string, bool)) (string, map[string]string, bool) {
	if work != nil && work.Check() != nil {
		return "", nil, false
	}
	if z == nil || internalName == "" || obj == nil {
		cs, ms, _ := build()
		return cs, ms, true
	}
	z.parsedClassMu.RLock()
	entry := z.parsedClasses[internalName]
	matches := entry != nil && entry.obj == obj
	if matches {
		touchParsedEntry(entry)
	}
	z.parsedClassMu.RUnlock()
	if !matches {
		cs, ms, _ := build()
		return cs, ms, true
	}
	entry.genSigMu.Lock()
	if entry.genSigCached {
		cs, ms := entry.genSigClass, entry.genSigMethods
		entry.genSigMu.Unlock()
		return cs, ms, true
	}
	entry.genSigMu.Unlock()

	cs, ms, cacheable := build()
	if cacheable && (work == nil || work.Check() == nil) {
		entry.genSigMu.Lock()
		if !entry.genSigCached {
			entry.genSigClass = cs
			entry.genSigMethods = ms
			entry.genSigCached = true
		}
		entry.genSigMu.Unlock()
	}
	return cs, ms, true
}

func (z *JarFS) storeParsedByHash(sum parsedClassKey, obj *ClassObject, rawLen int) {
	if z == nil || obj == nil || rawLen <= 0 || rawLen > jarParsedClassMaxEntryBytes {
		return
	}
	z.parsedClassMu.Lock()
	defer z.parsedClassMu.Unlock()
	if z.parsedByHash == nil {
		z.parsedByHash = make(map[parsedClassKey]*ClassObject)
	}
	if _, exists := z.parsedByHash[sum]; exists {
		return
	}
	need := estimatedParsedClassBytes(obj, rawLen, false)
	z.evictParsedCacheLocked(need, false)
	if len(z.parsedByHash) >= jarParsedClassCacheMaxEntries || z.parsedClassBytes+need > jarParsedClassCacheMaxBytes {
		return
	}
	z.parsedByHash[sum] = obj
	z.parsedHashOrder = append(z.parsedHashOrder, parsedHashRecord{sum: sum, bytes: need})
	z.parsedClassBytes += need
}

// readCachedSiblingRaw resolves sibling class raw bytes for enumSiblingResolver.
// When the archive does not enforce CounterArchiveTotalBytes/CounterRequestWork
// limits, it serves cached read-only bytes and negative-cached misses without
// repeated ZIP decompression, while still metering release selection work.
func (z *JarFS) readCachedSiblingRaw(internalName string) ([]byte, bool) {
	if z == nil || internalName == "" {
		return nil, false
	}
	p, err := z.boundJarReleaseSelection()
	if err != nil || p.work(1) != nil {
		return nil, false
	}
	if p.hasArchiveByteLimit() {
		raw, err := z.readJarEntry(internalName + ".class")
		if err != nil || len(raw) == 0 {
			return nil, false
		}
		return raw, true
	}
	z.parsedClassMu.RLock()
	entry, cached := z.parsedClasses[internalName]
	var present bool
	var cachedRaw []byte
	if cached {
		present = entry.present
		cachedRaw = entry.raw
		if present && len(cachedRaw) > 0 {
			touchParsedEntry(entry)
		}
	}
	z.parsedClassMu.RUnlock()
	if cached {
		if !present {
			return nil, false
		}
		if len(cachedRaw) > 0 {
			return cachedRaw, true
		}
	}
	exists, ok := z.jarClassExists(internalName)
	if !ok || !exists {
		return nil, false
	}
	raw, err := z.readJarEntry(internalName + ".class")
	if err != nil || len(raw) == 0 {
		if err == nil || os.IsNotExist(err) {
			z.cacheMissingArchiveClass(internalName)
		}
		return nil, false
	}
	if len(raw) <= jarParsedClassMaxEntryBytes {
		z.parsedClassMu.Lock()
		if z.parsedClasses == nil {
			z.parsedClasses = make(map[string]*jarParsedClassEntry)
		}
		need := int64(len(raw))
		if existing, ok := z.parsedClasses[internalName]; ok && existing != missingArchiveClassEntry {
			touchParsedEntry(existing)
			if len(existing.raw) == 0 {
				targetBytes := estimatedParsedClassBytes(existing.obj, len(raw), true)
				delta := int64(0)
				if targetBytes > existing.cachedBytes {
					delta = targetBytes - existing.cachedBytes
				}
				if delta > 0 {
					z.evictParsedCacheLocked(delta, false)
					existing, ok = z.parsedClasses[internalName]
				}
				if ok && existing != missingArchiveClassEntry && len(existing.raw) == 0 && z.parsedClassBytes+delta <= jarParsedClassCacheMaxBytes {
					existing.raw = raw
					existing.rawLen = len(raw)
					existing.present = true
					if delta > 0 {
						existing.cachedBytes += delta
						z.parsedClassBytes += delta
					}
					if existing.cachedBytes > 0 && !existing.inOrder {
						existing.inOrder = true
						z.parsedOrder = append(z.parsedOrder, internalName)
					}
				}
			}
		} else {
			z.evictParsedCacheLocked(need, true)
			if len(z.parsedClasses) < jarParsedClassCacheMaxEntries && z.parsedClassBytes+need <= jarParsedClassCacheMaxBytes {
				e := &jarParsedClassEntry{
					raw:         raw,
					rawLen:      len(raw),
					present:     true,
					cachedBytes: need,
					inOrder:     true,
				}
				z.parsedClasses[internalName] = e
				z.parsedOrder = append(z.parsedOrder, internalName)
				z.parsedClassBytes += need
			}
		}
		z.parsedClassMu.Unlock()
	}
	return raw, true
}

// loadCachedArchiveClass parses and caches an immutable archive ClassObject
// keyed by internal name within this JarFS release view. Every call—including
// cache hits—checks both the caller's work budget and the archive's release
// selection work so cancellation and limits fail closed.
func (z *JarFS) loadCachedArchiveClass(internalName string, work *workbudget.Budget) (obj *ClassObject, rawLen int, present bool, valid bool) {
	if z == nil || internalName == "" || !nativeProofWork(work, 1) {
		return nil, 0, false, false
	}
	p, err := z.boundJarReleaseSelection()
	if err != nil || p.work(1) != nil {
		return nil, 0, false, false
	}
	z.parsedClassMu.RLock()
	entry, cached := z.parsedClasses[internalName]
	var eObj *ClassObject
	var eRaw []byte
	var eRawLen int
	var ePresent, eValid bool
	if cached {
		eObj, eRaw, eRawLen, ePresent, eValid = entry.obj, entry.raw, entry.rawLen, entry.present, entry.valid
		if eObj != nil || len(eRaw) > 0 {
			touchParsedEntry(entry)
		}
	}
	z.parsedClassMu.RUnlock()
	if cached && (!ePresent || eObj != nil || (ePresent && !eValid && eRaw == nil)) {
		return eObj, eRawLen, ePresent, eValid
	}
	var raw []byte
	if cached && len(eRaw) > 0 && !p.hasArchiveByteLimit() {
		raw = eRaw
	} else {
		exists, ok := z.jarClassExists(internalName)
		if !ok || !exists {
			return nil, 0, false, false
		}
		var readErr error
		raw, readErr = z.readJarEntry(internalName + ".class")
		if readErr != nil {
			if os.IsNotExist(readErr) {
				z.cacheMissingArchiveClass(internalName)
			}
			return nil, 0, false, false
		}
	}
	if len(raw) == 0 {
		z.cacheMissingArchiveClass(internalName)
		return nil, 0, false, false
	}
	if len(raw) > jarParsedClassMaxEntryBytes {
		return nil, len(raw), true, false
	}
	reader := z.nativeMemberReader(nil)
	if work != nil {
		reader.Work = work
	}
	parsed, parseErr := reader.parseResolvedNamed(internalName, raw)
	if parseErr != nil || parsed == nil || parsed.GetClassName() != internalName {
		if work == nil || work.Check() == nil {
			z.parsedClassMu.Lock()
			if z.parsedClasses == nil {
				z.parsedClasses = make(map[string]*jarParsedClassEntry)
			}
			if _, exists := z.parsedClasses[internalName]; !exists && len(z.parsedClasses) < jarParsedClassCacheMaxEntries {
				z.parsedClasses[internalName] = &jarParsedClassEntry{
					rawLen:  len(raw),
					present: true,
					valid:   false,
				}
			}
			z.parsedClassMu.Unlock()
		}
		return nil, len(raw), true, false
	}
	var cachedRaw []byte
	if !p.hasArchiveByteLimit() {
		cachedRaw = raw
	}
	z.storeCachedArchiveClass(internalName, parsed, cachedRaw, len(raw))
	return parsed, len(raw), true, true
}

func (z *JarFS) cachedSourceBindingNames(internalName string, object *ClassObject, work *workbudget.Budget) ([]string, bool) {
	if object == nil || !nativeProofWork(work, 1) {
		return nil, false
	}
	if work != nil && work.CheckAlloc(int64(len(object.ConstantPool))*32) != nil {
		return nil, false
	}
	if z == nil || internalName == "" {
		return nativeMemberSourceBindingNames(object, work)
	}
	z.parsedClassMu.RLock()
	entry := z.parsedClasses[internalName]
	matches := entry != nil && entry.obj == object
	if matches {
		touchParsedEntry(entry)
	}
	z.parsedClassMu.RUnlock()
	if !matches {
		return nativeMemberSourceBindingNames(object, work)
	}
	entry.bindingMu.Lock()
	if entry.bindingCached {
		names, valid := entry.bindingNames, entry.bindingValid
		entry.bindingMu.Unlock()
		if !nativeProofWork(work, int64(len(names))+1) {
			return nil, false
		}
		return names, valid
	}
	entry.bindingMu.Unlock()

	names, valid := nativeMemberSourceBindingNames(object, work)
	if work == nil || work.Check() == nil {
		entry.bindingMu.Lock()
		if !entry.bindingCached {
			entry.bindingNames = names
			entry.bindingValid = valid
			entry.bindingCached = true
		}
		entry.bindingMu.Unlock()
	}
	return names, valid
}

func buildParsedInnerSummary(obj *ClassObject) *parsedInnerSummary {
	className := obj.GetClassName()
	s := &parsedInnerSummary{
		validInnerTable: true,
		topLevelValid:   true,
	}
	hasEnclosing := false
	selfOK := true
	selfCount := 0
	var selfOwner, selfName string
	var selfFlags uint16
	for _, a := range obj.Attributes {
		s.topLevelWork++
		if raw, ok := a.(*UnparsedAttribute); ok && raw != nil && raw.Name == "EnclosingMethod" {
			hasEnclosing = true
			s.topLevelValid = false
			continue
		}
		if inner, ok := a.(*InnerClassesAttribute); ok {
			if inner == nil {
				s.validInnerTable = false
				s.topLevelValid = false
				continue
			}
			if s.byBinary == nil && len(inner.Classes) > 0 {
				s.byBinary = make(map[string]parsedInnerRow, len(inner.Classes))
			}
			for _, row := range inner.Classes {
				s.innerRowCount++
				s.topLevelWork++
				if row == nil {
					s.validInnerTable = false
					s.topLevelValid = false
					selfOK = false
					continue
				}
				binary, known := sourceBridgeClassName(obj, row.InnerClassInfoIndex)
				if !known {
					s.validInnerTable = false
					s.topLevelValid = false
					selfOK = false
					continue
				}
				parent, pk := sourceBridgeClassName(obj, row.OuterClassInfoIndex)
				simple, nk := sourceBridgeUTF8(obj, row.InnerNameIndex)
				prev := s.byBinary[binary]
				prev.count++
				if prev.count == 1 {
					prev.parent = parent
					prev.simple = simple
					prev.flags = row.InnerClassAccessFlags
					prev.metaOK = pk && nk
				} else {
					prev.metaOK = false
				}
				s.byBinary[binary] = prev
				if binary == className {
					s.topLevelValid = false
					selfCount++
					if !pk || !nk {
						selfOK = false
					} else {
						selfOwner = parent
						selfName = simple
						selfFlags = row.InnerClassAccessFlags
					}
				}
			}
		}
	}
	if !hasEnclosing && selfOK && selfCount == 1 && selfOwner != "" && selfName != "" &&
		class_context.PreservesJava8Identifier(selfName) && className == selfOwner+"$"+selfName {
		s.selfOwner = selfOwner
		s.selfName = selfName
		s.selfFlags = selfFlags
		s.selfValid = true
	}
	return s
}

func (z *JarFS) cachedInnerSummary(obj *ClassObject) *parsedInnerSummary {
	if z == nil || obj == nil {
		return nil
	}
	name := obj.GetClassName()
	if name == "" {
		return nil
	}
	z.parsedClassMu.RLock()
	entry := z.parsedClasses[name]
	matches := entry != nil && entry.obj == obj
	if matches {
		touchParsedEntry(entry)
	}
	z.parsedClassMu.RUnlock()
	if !matches {
		return nil
	}
	entry.innerMu.Lock()
	if !entry.innerCached {
		entry.innerSummary = buildParsedInnerSummary(obj)
		entry.innerCached = true
	}
	summary := entry.innerSummary
	entry.innerMu.Unlock()
	return summary
}

func (z *JarFS) originalMemberOwnerCached(obj *ClassObject) (owner, name string, flags uint16, valid bool) {
	if s := z.cachedInnerSummary(obj); s != nil {
		return s.selfOwner, s.selfName, s.selfFlags, s.selfValid
	}
	return originalMemberOwner(obj)
}

func (z *JarFS) nativeMemberTopLevelEvidenceCached(obj *ClassObject, work *workbudget.Budget) bool {
	if s := z.cachedInnerSummary(obj); s != nil && s.topLevelValid {
		return nativeProofWork(work, s.topLevelWork)
	}
	return nativeMemberTopLevelEvidence(obj, work)
}
