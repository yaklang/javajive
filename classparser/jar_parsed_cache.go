package javaclassparser

import (
	"crypto/sha256"
	"os"
	"strings"
	"sync"

	"github.com/yaklang/javajive/internal/workbudget"
)

const (
	jarParsedClassCacheMaxBytes   = 64 << 20
	jarParsedClassCacheMaxEntries = 131072
	jarParsedClassMaxEntryBytes   = 2 << 20
)

type jarParsedClassEntry struct {
	raw     []byte
	rawLen  int
	present bool
	valid   bool
	obj     *ClassObject

	bindingMu     sync.Mutex
	bindingCached bool
	bindingValid  bool
	bindingNames  []string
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
	z.parsedClassMu.RUnlock()
	if cached {
		return entry.present, true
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

func (z *JarFS) cacheMissingArchiveClass(internalName string) {
	z.parsedClassMu.Lock()
	defer z.parsedClassMu.Unlock()
	if z.parsedClasses == nil {
		z.parsedClasses = make(map[string]*jarParsedClassEntry)
	}
	if _, exists := z.parsedClasses[internalName]; exists || len(z.parsedClasses) >= jarParsedClassCacheMaxEntries {
		return
	}
	z.parsedClasses[internalName] = &jarParsedClassEntry{present: false}
}

func (z *JarFS) storeCachedArchiveClass(internalName string, obj *ClassObject, raw []byte, rawLen int) {
	if z == nil || internalName == "" || obj == nil || rawLen <= 0 || rawLen > jarParsedClassMaxEntryBytes {
		return
	}
	var sum [32]byte
	haveSum := len(raw) > 0
	if haveSum {
		sum = sha256.Sum256(raw)
	}
	z.parsedClassMu.Lock()
	defer z.parsedClassMu.Unlock()
	if z.parsedClasses == nil {
		z.parsedClasses = make(map[string]*jarParsedClassEntry)
	}
	if haveSum {
		if z.parsedByHash == nil {
			z.parsedByHash = make(map[[32]byte]*ClassObject)
		}
		if _, exists := z.parsedByHash[sum]; !exists && len(z.parsedByHash) < jarParsedClassCacheMaxEntries && z.parsedClassBytes+int64(rawLen) <= jarParsedClassCacheMaxBytes {
			z.parsedByHash[sum] = obj
		}
	}
	if existing, ok := z.parsedClasses[internalName]; ok {
		if existing.obj == nil {
			existing.obj = obj
			existing.valid = true
			existing.present = true
			existing.rawLen = rawLen
		}
		if existing.raw == nil && len(raw) > 0 && z.parsedClassBytes+int64(len(raw)) <= jarParsedClassCacheMaxBytes {
			existing.raw = raw
			z.parsedClassBytes += int64(len(raw))
		}
		return
	}
	if len(z.parsedClasses) >= jarParsedClassCacheMaxEntries || z.parsedClassBytes+int64(rawLen) > jarParsedClassCacheMaxBytes {
		return
	}
	z.parsedClasses[internalName] = &jarParsedClassEntry{
		raw:     raw,
		rawLen:  rawLen,
		present: true,
		valid:   true,
		obj:     obj,
	}
	z.parsedClassBytes += int64(rawLen)
}

func (z *JarFS) lookupParsedByHash(sum [32]byte) *ClassObject {
	if z == nil {
		return nil
	}
	z.parsedClassMu.RLock()
	obj := z.parsedByHash[sum]
	z.parsedClassMu.RUnlock()
	return obj
}

func (z *JarFS) storeParsedByHash(sum [32]byte, obj *ClassObject, rawLen int) {
	if z == nil || obj == nil || rawLen <= 0 || rawLen > jarParsedClassMaxEntryBytes {
		return
	}
	z.parsedClassMu.Lock()
	defer z.parsedClassMu.Unlock()
	if z.parsedByHash == nil {
		z.parsedByHash = make(map[[32]byte]*ClassObject)
	}
	if _, exists := z.parsedByHash[sum]; exists {
		return
	}
	if len(z.parsedByHash) >= jarParsedClassCacheMaxEntries || z.parsedClassBytes+int64(rawLen) > jarParsedClassCacheMaxBytes {
		return
	}
	z.parsedByHash[sum] = obj
	z.parsedClassBytes += int64(rawLen)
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
	z.parsedClassMu.RUnlock()
	if cached {
		if !entry.present {
			return nil, false
		}
		if len(entry.raw) > 0 {
			return entry.raw, true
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
		if existing, ok := z.parsedClasses[internalName]; ok {
			if len(existing.raw) == 0 && z.parsedClassBytes+int64(len(raw)) <= jarParsedClassCacheMaxBytes {
				existing.raw = raw
				existing.rawLen = len(raw)
				existing.present = true
				z.parsedClassBytes += int64(len(raw))
			}
		} else if len(z.parsedClasses) < jarParsedClassCacheMaxEntries && z.parsedClassBytes+int64(len(raw)) <= jarParsedClassCacheMaxBytes {
			z.parsedClasses[internalName] = &jarParsedClassEntry{
				raw:     raw,
				rawLen:  len(raw),
				present: true,
			}
			z.parsedClassBytes += int64(len(raw))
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
	z.parsedClassMu.RUnlock()
	if cached && (!entry.present || entry.obj != nil || (entry.present && !entry.valid && entry.raw == nil)) {
		return entry.obj, entry.rawLen, entry.present, entry.valid
	}
	var raw []byte
	if cached && len(entry.raw) > 0 && !p.hasArchiveByteLimit() {
		raw = entry.raw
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
	parsed, parseErr := reader.parseResolved(raw)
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
	z.parsedClassMu.RUnlock()
	if entry == nil || entry.obj != object {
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
