package javaclassparser

import (
	"bytes"
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/internal/workbudget"
)

// TestLongtailParsedCacheClockEvictionAndInnerSummary exercises bounded Clock
// eviction in JarFS parsed class cache (keeping hot touched classes resident
// while evicting cold entries under the byte budget), concurrent race safety,
// and exact work-budget equivalence of cachedInnerSummary against the raw
// InnerClasses attribute scans.
func TestLongtailParsedCacheClockEvictionAndInnerSummary(t *testing.T) {
	makeClass := func(name string) (*ClassObject, []byte) {
		cb := classfilebuilder.NewClass(name, "java/lang/Object", 0x0021)
		cb.AddMethod(0x0001, "f", "()V").Code().Emit(classfilebuilder.RETURN)
		raw, err := cb.Bytes()
		if err != nil {
			t.Fatalf("Bytes(%s): %v", name, err)
		}
		obj, err := Parse(raw)
		if err != nil {
			t.Fatalf("Parse(%s): %v", name, err)
		}
		return obj, raw
	}

	t.Run("clock-eviction-retains-hot-entry", func(t *testing.T) {
		z := &JarFS{}
		hotObj, hotRaw := makeClass("pkg/HotOuter")
		const entryWeight = jarParsedClassMaxEntryBytes // 2 MiB per entry; 32 entries = 64 MiB cap
		z.storeCachedArchiveClass("pkg/HotOuter", hotObj, hotRaw, entryWeight)
		for i := 0; i < 31; i++ {
			name := fmt.Sprintf("pkg/Cold%d", i)
			obj, raw := makeClass(name)
			z.storeCachedArchiveClass(name, obj, raw, entryWeight)
		}
		// Touch HotOuter so its second-chance bit is set even after one sweep.
		if got := z.lookupParsedByNameRaw("pkg/HotOuter", hotRaw); got != hotObj {
			t.Fatalf("expected HotOuter hit before eviction, got %v", got)
		}
		// Insert 8 more entries exceeding the 64 MiB cap; cold entries must be evicted
		// while HotOuter stays resident and parsedClassBytes stays <= cap.
		for i := 31; i < 39; i++ {
			name := fmt.Sprintf("pkg/Cold%d", i)
			obj, raw := makeClass(name)
			z.storeCachedArchiveClass(name, obj, raw, entryWeight)
			// Re-touch HotOuter between insertions to simulate a hot working set.
			_ = z.lookupParsedByNameRaw("pkg/HotOuter", hotRaw)
		}
		if got := z.lookupParsedByNameRaw("pkg/HotOuter", hotRaw); got != hotObj {
			t.Fatalf("HotOuter was evicted despite repeated hits")
		}
		z.parsedClassMu.RLock()
		bytesUsed := z.parsedClassBytes
		count := len(z.parsedClasses)
		z.parsedClassMu.RUnlock()
		if bytesUsed > jarParsedClassCacheMaxBytes {
			t.Fatalf("parsedClassBytes = %d exceeds cap %d", bytesUsed, jarParsedClassCacheMaxBytes)
		}
		if count > 32 {
			t.Fatalf("expected cold entries to be evicted, still have %d entries", count)
		}
	})

	t.Run("hash-only-fifo-eviction-and-concurrent-summary", func(t *testing.T) {
		z := &JarFS{}
		obj, raw := makeClass("pkg/Outer")
		// Attach a synthetic valid InnerClassesAttribute with one static child row.
		innerNameIdx := uint16(len(obj.ConstantPool) + 1)
		obj.ConstantPool = append(obj.ConstantPool, &ConstantUtf8Info{Value: "pkg/Outer$Child"})
		innerClsIdx := uint16(len(obj.ConstantPool) + 1)
		obj.ConstantPool = append(obj.ConstantPool, &ConstantClassInfo{NameIndex: innerNameIdx})
		outerNameIdx := uint16(len(obj.ConstantPool) + 1)
		obj.ConstantPool = append(obj.ConstantPool, &ConstantUtf8Info{Value: "pkg/Outer"})
		outerClsIdx := uint16(len(obj.ConstantPool) + 1)
		obj.ConstantPool = append(obj.ConstantPool, &ConstantClassInfo{NameIndex: outerNameIdx})
		simpleIdx := uint16(len(obj.ConstantPool) + 1)
		obj.ConstantPool = append(obj.ConstantPool, &ConstantUtf8Info{Value: "Child"})
		obj.Attributes = append(obj.Attributes, &InnerClassesAttribute{
			Classes: []*InnerClassInfo{
				{
					InnerClassInfoIndex:   innerClsIdx,
					OuterClassInfoIndex:   outerClsIdx,
					InnerNameIndex:        simpleIdx,
					InnerClassAccessFlags: 0x0009,
				},
			},
		})
		z.storeCachedArchiveClass("pkg/Outer", obj, raw, len(raw))

		// Exact work-budget equivalence between raw and cached top-level evidence.
		rawBudget := workbudget.New(context.Background(), workbudget.Limits{MaxGraphScans: 100})
		cachedBudget := workbudget.New(context.Background(), workbudget.Limits{MaxGraphScans: 100})
		rawOK := nativeMemberTopLevelEvidence(obj, rawBudget)
		cachedOK := z.nativeMemberTopLevelEvidenceCached(obj, cachedBudget)
		if rawOK != cachedOK || !cachedOK {
			t.Fatalf("topLevelEvidence mismatch: raw=%v cached=%v", rawOK, cachedOK)
		}
		if rawBudget.Used(workbudget.CounterGraphScans) != cachedBudget.Used(workbudget.CounterGraphScans) {
			t.Fatalf("work charged mismatch: raw=%d cached=%d",
				rawBudget.Used(workbudget.CounterGraphScans), cachedBudget.Used(workbudget.CounterGraphScans))
		}

		// Verify owner summary matches originalMemberOwner and concurrent reads are race-free.
		var wg sync.WaitGroup
		for g := 0; g < 6; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 32; i++ {
					s := z.cachedInnerSummary(obj)
					if s == nil || !s.validInnerTable || s.innerRowCount != 1 {
						t.Errorf("unexpected summary: %+v", s)
						return
					}
					row, ok := s.byBinary["pkg/Outer$Child"]
					if !ok || row.count != 1 || !row.metaOK || row.parent != "pkg/Outer" || row.simple != "Child" || row.flags != 0x0009 {
						t.Errorf("unexpected inner row: %+v ok=%v", row, ok)
						return
					}
					_, _, _, valid := z.originalMemberOwnerCached(obj)
					if valid {
						t.Errorf("top-level outer unexpectedly reported member owner")
						return
					}
				}
			}()
		}
		wg.Wait()

		// Exercise standalone storeParsedByHash FIFO eviction under byte cap.
		z2 := &JarFS{}
		for i := 0; i < 38; i++ {
			sum := parsedClassKey{h1: uint64(i + 1), size: jarParsedClassMaxEntryBytes}
			z2.storeParsedByHash(sum, obj, jarParsedClassMaxEntryBytes)
		}
		z2.parsedClassMu.RLock()
		hBytes := z2.parsedClassBytes
		hLen := len(z2.parsedByHash)
		z2.parsedClassMu.RUnlock()
		if hBytes > jarParsedClassCacheMaxBytes || hLen > 32 {
			t.Fatalf("storeParsedByHash did not evict: bytes=%d len=%d", hBytes, hLen)
		}
		if err := z.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if got := z.lookupParsedByNameRaw("pkg/Outer", bytes.Clone(raw)); got != nil {
			t.Fatalf("expected nil after Close, got %v", got)
		}
	})
}
