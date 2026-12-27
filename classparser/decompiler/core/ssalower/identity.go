package ssalower

import (
	"fmt"
	"slices"
	"sort"
	"sync"

	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
)

// ValueKey is a structural method-local identity. Domain separates phi
// definitions from origins; no PC/slot/Aux coordinate is arithmetically packed.
type ValueKey struct{ Domain, Kind, PC, Slot, Aux int }

func OriginKey(o ssabuild.Origin) ValueKey {
	return ValueKey{Kind: int(o.Kind), PC: int(o.PC), Slot: o.Slot, Aux: o.Aux}
}
func PhiKey(p ssabuild.Phi) ValueKey { return ValueKey{Domain: 1, Aux: int(p.ID)} }

type ValueInfo struct {
	Type      frametransfer.Type
	Width     int
	Origin    ssabuild.Origin
	Temporary bool
	Source    VarID
}

// ValueRegistry belongs to one lowering request and reserves temporaries after
// ALL method values, including values not read on the currently lowered edge.
type ValueRegistry struct {
	fastIDs map[uint64]VarID
	ids     map[ValueKey]VarID
	Info    map[VarID]ValueInfo
	next    VarID
	temps   int
}

type registryScratch struct {
	keys       []ValueKey
	infos      []ValueInfo
	hasInfo    []bool
	keyIdxFast map[uint64]int
}

var registryScratchPool = sync.Pool{
	New: func() any {
		return &registryScratch{
			keyIdxFast: make(map[uint64]int, 64),
		}
	},
}

func acquireRegistryScratch(est int) *registryScratch {
	s := registryScratchPool.Get().(*registryScratch)
	if cap(s.keys) < est {
		s.keys = make([]ValueKey, 0, est)
	} else {
		s.keys = s.keys[:0]
	}
	if cap(s.infos) < est {
		s.infos = make([]ValueInfo, 0, est)
	} else {
		s.infos = s.infos[:0]
	}
	if cap(s.hasInfo) < est {
		s.hasInfo = make([]bool, 0, est)
	} else {
		s.hasInfo = s.hasInfo[:0]
	}
	if s.keyIdxFast == nil {
		s.keyIdxFast = make(map[uint64]int, est)
	} else {
		clear(s.keyIdxFast)
	}
	return s
}

func releaseRegistryScratch(s *registryScratch) {
	if s == nil || cap(s.infos) > 8192 || len(s.keyIdxFast) > 8192 {
		return
	}
	clear(s.keys)
	s.keys = s.keys[:0]
	clear(s.infos)
	s.infos = s.infos[:0]
	clear(s.hasInfo)
	s.hasInfo = s.hasInfo[:0]
	clear(s.keyIdxFast)
	registryScratchPool.Put(s)
}

func NewValueRegistry(keys []ValueKey, aliases map[ValueKey]ValueKey) (*ValueRegistry, error) {
	return newValueRegistry(keys, aliases, nil)
}

func valueKeyLess(a, b ValueKey) bool {
	if a.Domain != b.Domain {
		return a.Domain < b.Domain
	}
	if a.Kind != b.Kind {
		return a.Kind < b.Kind
	}
	if a.PC != b.PC {
		return a.PC < b.PC
	}
	if a.Slot != b.Slot {
		return a.Slot < b.Slot
	}
	return a.Aux < b.Aux
}

func newValueRegistry(keys []ValueKey, aliases map[ValueKey]ValueKey, counter ssabuild.WorkCounter) (*ValueRegistry, error) {
	return newValueRegistryImpl(keys, aliases, counter, false)
}

func newValueRegistryImpl(keys []ValueKey, aliases map[ValueKey]ValueKey, counter ssabuild.WorkCounter, keysUnique bool) (*ValueRegistry, error) {
	keyCount, aliasCount := uint64(len(keys)), uint64(len(aliases))
	if aliasCount > (^uint64(0)-keyCount)/2 {
		if err := chargeWork(counter, ^uint64(0)); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("analysis_budget_exceeded: value registry work overflow")
	}
	if err := chargeWork(counter, keyCount+2*aliasCount); err != nil {
		return nil, err
	}
	allPackable := true
	for _, k := range keys {
		if _, ok := packValueKey(k); !ok {
			allPackable = false
			break
		}
	}
	if allPackable && len(aliases) > 0 {
		for a, b := range aliases {
			if _, ok := packValueKey(a); !ok {
				allPackable = false
				break
			}
			if _, ok := packValueKey(b); !ok {
				allPackable = false
				break
			}
		}
	}
	if allPackable && len(aliases) == 0 {
		var sorted []uint64
		if keysUnique {
			sorted = make([]uint64, len(keys))
			for i, k := range keys {
				sorted[i], _ = packValueKey(k)
			}
		} else {
			seen := make(map[uint64]struct{}, len(keys))
			sorted = make([]uint64, 0, len(keys))
			for _, k := range keys {
				pk, _ := packValueKey(k)
				if _, ok := seen[pk]; !ok {
					seen[pk] = struct{}{}
					sorted = append(sorted, pk)
				}
			}
		}
		if err := chargeScaledWork(counter, len(sorted), 2); err != nil {
			return nil, err
		}
		if err := chargeWork(counter, uint64(len(sorted))); err != nil {
			return nil, err
		}
		if err := chargeWork(counter, sortWork(len(sorted))); err != nil {
			return nil, err
		}
		slices.Sort(sorted)
		if err := chargeScaledWork(counter, len(sorted), 2); err != nil {
			return nil, err
		}
		r := &ValueRegistry{fastIDs: make(map[uint64]VarID, len(sorted)), Info: make(map[VarID]ValueInfo, len(sorted)), next: 1}
		if err := chargeWork(counter, uint64(len(sorted))); err != nil {
			return nil, err
		}
		for _, pk := range sorted {
			r.fastIDs[pk] = r.next
			r.next++
		}
		if err := chargeScaledWork(counter, len(sorted), 2); err != nil {
			return nil, err
		}
		return r, nil
	}
	if allPackable {
		packedAliases := make(map[uint64]uint64, len(aliases))
		origKeyByPacked := make(map[uint64]ValueKey, len(aliases))
		for a, b := range aliases {
			pa, _ := packValueKey(a)
			pb, _ := packValueKey(b)
			packedAliases[pa] = pb
			origKeyByPacked[pa] = a
		}
		canonicalPacked := func(pk uint64) (uint64, error) {
			start := pk
			for hops := 0; ; hops++ {
				if err := chargeWork(counter, 1); err != nil {
					return 0, err
				}
				if hops > len(packedAliases) {
					return 0, fmt.Errorf("invalid_input: value alias cycle at %+v", origKeyByPacked[start])
				}
				n, ok := packedAliases[pk]
				if !ok {
					return pk, nil
				}
				pk = n
			}
		}
		capHint := len(keys) + len(aliases)*2
		seenAll := make(map[uint64]struct{}, capHint)
		uniqueAll := make([]uint64, 0, capHint)
		for _, k := range keys {
			pk, _ := packValueKey(k)
			if _, ok := seenAll[pk]; !ok {
				seenAll[pk] = struct{}{}
				uniqueAll = append(uniqueAll, pk)
			}
		}
		for pa, pb := range packedAliases {
			if _, ok := seenAll[pa]; !ok {
				seenAll[pa] = struct{}{}
				uniqueAll = append(uniqueAll, pa)
			}
			if _, ok := seenAll[pb]; !ok {
				seenAll[pb] = struct{}{}
				uniqueAll = append(uniqueAll, pb)
			}
		}
		set := make(map[uint64]struct{}, len(uniqueAll))
		sorted := make([]uint64, 0, len(uniqueAll))
		for _, pk := range uniqueAll {
			if err := chargeWork(counter, 1); err != nil {
				return nil, err
			}
			c, err := canonicalPacked(pk)
			if err != nil {
				return nil, err
			}
			if _, ok := set[c]; !ok {
				set[c] = struct{}{}
				sorted = append(sorted, c)
			}
		}
		if err := chargeWork(counter, uint64(len(sorted))); err != nil {
			return nil, err
		}
		if err := chargeWork(counter, sortWork(len(sorted))); err != nil {
			return nil, err
		}
		slices.Sort(sorted)
		if err := chargeScaledWork(counter, len(sorted), 2); err != nil {
			return nil, err
		}
		r := &ValueRegistry{fastIDs: make(map[uint64]VarID, len(uniqueAll)), Info: make(map[VarID]ValueInfo, len(sorted)), next: 1}
		for _, pk := range sorted {
			if err := chargeWork(counter, 1); err != nil {
				return nil, err
			}
			r.fastIDs[pk] = r.next
			r.next++
		}
		for _, pk := range uniqueAll {
			if err := chargeWork(counter, 1); err != nil {
				return nil, err
			}
			c, err := canonicalPacked(pk)
			if err != nil {
				return nil, err
			}
			if c != pk {
				r.fastIDs[pk] = r.fastIDs[c]
			}
		}
		return r, nil
	}
	if len(aliases) == 0 {
		var sorted []ValueKey
		if keysUnique {
			sorted = make([]ValueKey, len(keys))
			copy(sorted, keys)
		} else {
			seen := make(map[ValueKey]struct{}, len(keys))
			sorted = make([]ValueKey, 0, len(keys))
			for _, k := range keys {
				if _, ok := seen[k]; !ok {
					seen[k] = struct{}{}
					sorted = append(sorted, k)
				}
			}
		}
		if err := chargeScaledWork(counter, len(sorted), 2); err != nil {
			return nil, err
		}
		if err := chargeWork(counter, uint64(len(sorted))); err != nil {
			return nil, err
		}
		if err := chargeWork(counter, sortWork(len(sorted))); err != nil {
			return nil, err
		}
		sort.Slice(sorted, func(i, j int) bool { return valueKeyLess(sorted[i], sorted[j]) })
		if err := chargeScaledWork(counter, len(sorted), 2); err != nil {
			return nil, err
		}
		r := &ValueRegistry{ids: make(map[ValueKey]VarID, len(sorted)), Info: make(map[VarID]ValueInfo, len(sorted)), next: 1}
		if err := chargeWork(counter, uint64(len(sorted))); err != nil {
			return nil, err
		}
		for _, k := range sorted {
			r.ids[k] = r.next
			r.next++
		}
		if err := chargeScaledWork(counter, len(sorted), 2); err != nil {
			return nil, err
		}
		return r, nil
	}
	canonical := func(k ValueKey) (ValueKey, error) {
		for hops := 0; ; hops++ {
			if err := chargeWork(counter, 1); err != nil {
				return ValueKey{}, err
			}
			if hops > len(aliases) {
				return ValueKey{}, fmt.Errorf("invalid_input: value alias cycle at %+v", k)
			}
			n, ok := aliases[k]
			if !ok {
				return k, nil
			}
			k = n
		}
	}
	capHint := len(keys) + len(aliases)*2
	seenAll := make(map[ValueKey]struct{}, capHint)
	uniqueAll := make([]ValueKey, 0, capHint)
	for _, k := range keys {
		if _, ok := seenAll[k]; !ok {
			seenAll[k] = struct{}{}
			uniqueAll = append(uniqueAll, k)
		}
	}
	for a, b := range aliases {
		if _, ok := seenAll[a]; !ok {
			seenAll[a] = struct{}{}
			uniqueAll = append(uniqueAll, a)
		}
		if _, ok := seenAll[b]; !ok {
			seenAll[b] = struct{}{}
			uniqueAll = append(uniqueAll, b)
		}
	}
	set := make(map[ValueKey]struct{}, len(uniqueAll))
	sorted := make([]ValueKey, 0, len(uniqueAll))
	for _, k := range uniqueAll {
		if err := chargeWork(counter, 1); err != nil {
			return nil, err
		}
		c, err := canonical(k)
		if err != nil {
			return nil, err
		}
		if _, ok := set[c]; !ok {
			set[c] = struct{}{}
			sorted = append(sorted, c)
		}
	}
	if err := chargeWork(counter, uint64(len(sorted))); err != nil {
		return nil, err
	}
	if err := chargeWork(counter, sortWork(len(sorted))); err != nil {
		return nil, err
	}
	sort.Slice(sorted, func(i, j int) bool { return valueKeyLess(sorted[i], sorted[j]) })
	// Reserve map construction before make; capacities are bounded by the
	// already charged key and alias lists.
	if err := chargeScaledWork(counter, len(sorted), 2); err != nil {
		return nil, err
	}
	r := &ValueRegistry{ids: make(map[ValueKey]VarID, len(uniqueAll)), Info: make(map[VarID]ValueInfo, len(sorted)), next: 1}
	for _, k := range sorted {
		if err := chargeWork(counter, 1); err != nil {
			return nil, err
		}
		r.ids[k] = r.next
		r.next++
	}
	for _, k := range uniqueAll {
		if err := chargeWork(counter, 1); err != nil {
			return nil, err
		}
		c, err := canonical(k)
		if err != nil {
			return nil, err
		}
		if c != k {
			r.ids[k] = r.ids[c]
		}
	}
	return r, nil
}
func (r *ValueRegistry) Lookup(k ValueKey) (VarID, error) {
	if r == nil {
		return 0, fmt.Errorf("invalid_input: nil value registry")
	}
	if pk, ok := packValueKey(k); ok && r.fastIDs != nil {
		if id, found := r.fastIDs[pk]; found {
			return id, nil
		}
	}
	if r.ids != nil {
		if id, ok := r.ids[k]; ok {
			return id, nil
		}
	}
	return 0, fmt.Errorf("invalid_input: unregistered value %+v", k)
}
func (r *ValueRegistry) Origin(o ssabuild.Origin) (VarID, error) { return r.Lookup(OriginKey(o)) }
func (r *ValueRegistry) Phi(p ssabuild.Phi) (VarID, error)       { return r.Lookup(PhiKey(p)) }
func (r *ValueRegistry) Fresh() (VarID, error) {
	if r.next <= 0 || r.next == VarID(int(^uint(0)>>1)) {
		return 0, fmt.Errorf("unsupported: value identity exhausted")
	}
	id := r.next
	r.next++
	r.temps++
	return id, nil
}

func registryFor(fn *ssabuild.Function) (*ValueRegistry, error) {
	return registryForWithCounter(fn, nil)
}

// packValueKey losslessly packs ValueKey coordinates into a uint64 key when
// all fields lie within their disjoint bit ranges, avoiding generic struct
// map hashing on the common path. Out-of-range coordinates fall back to a
// map[ValueKey]int.
func packValueKey(k ValueKey) (uint64, bool) {
	slot := k.Slot + 1
	aux := k.Aux + 1
	if k.Domain < 0 || k.Domain > 3 || k.Kind < 0 || k.Kind > 15 || k.PC < 0 || k.PC > 0xffff ||
		slot < 0 || slot > 0x1fffff || aux < 0 || aux > 0x1fffff {
		return 0, false
	}
	return (uint64(k.Domain) << 62) | (uint64(k.Kind) << 58) | (uint64(k.PC) << 42) | (uint64(slot) << 21) | uint64(aux), true
}

func registryForWithCounter(fn *ssabuild.Function, counter ssabuild.WorkCounter) (*ValueRegistry, error) {
	est := len(fn.Instructions) + len(fn.Phis) + 8
	scratch := acquireRegistryScratch(est)
	keys := scratch.keys
	infos := scratch.infos
	hasInfo := scratch.hasInfo
	keyIdxFast := scratch.keyIdxFast
	defer func() {
		scratch.keys = keys
		scratch.infos = infos
		scratch.hasInfo = hasInfo
		releaseRegistryScratch(scratch)
	}()
	var keyIdxSlow map[ValueKey]int
	lookupKeyIdx := func(k ValueKey) (int, bool) {
		if pk, ok := packValueKey(k); ok {
			idx, found := keyIdxFast[pk]
			return idx, found
		}
		if keyIdxSlow == nil {
			return 0, false
		}
		idx, found := keyIdxSlow[k]
		return idx, found
	}
	setKeyIdx := func(k ValueKey, idx int) {
		if pk, ok := packValueKey(k); ok {
			keyIdxFast[pk] = idx
			return
		}
		if keyIdxSlow == nil {
			keyIdxSlow = make(map[ValueKey]int, 8)
		}
		keyIdxSlow[k] = idx
	}
	// overwriteEpoch increments only when an already-populated ValueInfo entry
	// changes. Starting at 1 reserves 0 for unseen LocalsGen entries. Inserting
	// brand-new keys (e.g. stack operands or instruction uses) cannot alter any
	// previously registered local's ValueInfo, so registerFrame can skip already
	// registered LocalsGen snapshots in O(1) without scanning all nLoc locals.
	overwriteEpoch := uint64(1)
	addKey := func(k ValueKey) int {
		if idx, ok := lookupKeyIdx(k); ok {
			return idx
		}
		idx := len(keys)
		setKeyIdx(k, idx)
		keys = append(keys, k)
		infos = append(infos, ValueInfo{})
		hasInfo = append(hasInfo, false)
		return idx
	}
	var aliases map[ValueKey]ValueKey
	register := func(o ssabuild.Origin, t frametransfer.Type) {
		if !t.Computational() {
			return
		}
		k := OriginKey(o)
		idx, ok := lookupKeyIdx(k)
		if !ok {
			idx = len(keys)
			setKeyIdx(k, idx)
			keys = append(keys, k)
			infos = append(infos, ValueInfo{Type: t.DropValue(), Width: t.Width(), Origin: o})
			hasInfo = append(hasInfo, true)
			return
		}
		if hasInfo[idx] {
			prev := &infos[idx]
			if prev.Type.Kind == frametransfer.Ref && (t.Kind == frametransfer.UninitNew || t.Kind == frametransfer.UninitThis) {
				return
			}
			if prev.Type.Kind == t.Kind && prev.Type.Class == t.Class && prev.Type.NewPC == t.NewPC && prev.Origin == o {
				return
			}
			infos[idx] = ValueInfo{Type: t.DropValue(), Width: t.Width(), Origin: o}
			overwriteEpoch++
			return
		}
		infos[idx] = ValueInfo{Type: t.DropValue(), Width: t.Width(), Origin: o}
		hasInfo[idx] = true
	}
	var genSeenEpoch []uint64
	var genLocalsPtr []*frametransfer.Type
	var genLocalsLen []int
	if fn.MaxLocalsGen > 0 && fn.MaxLocalsGen <= 1<<20 {
		sz := int(fn.MaxLocalsGen) + 1
		genSeenEpoch = make([]uint64, sz)
		genLocalsPtr = make([]*frametransfer.Type, sz)
		genLocalsLen = make([]int, sz)
	}
	var prevLocals []frametransfer.Type
	var prevOrig []ssabuild.Origin
	var prevLocalsEpoch uint64
	hasPrevLocals := false
	registerFrame := func(f frametransfer.Frame, o []ssabuild.Origin, localsGen uint32) error {
		if err := chargeWork(counter, uint64(len(f.Locals)+len(f.Stack))); err != nil {
			return err
		}
		startEpoch := overwriteEpoch
		nLoc := len(f.Locals)
		var locPtr *frametransfer.Type
		if nLoc > 0 {
			locPtr = &f.Locals[0]
		}
		genValid := localsGen > 0 && int(localsGen) < len(genSeenEpoch) && len(o) >= nLoc
		if genValid && genSeenEpoch[localsGen] == overwriteEpoch && genLocalsLen[localsGen] == nLoc && genLocalsPtr[localsGen] == locPtr {
			// Exact immutable locals generation already registered at this
			// overwriteEpoch with identical backing locals array.
		} else {
			canReusePrev := hasPrevLocals && overwriteEpoch == prevLocalsEpoch && nLoc == len(prevLocals) && len(o) >= nLoc && len(prevOrig) >= nLoc
			if canReusePrev && nLoc > 0 && locPtr == &prevLocals[0] && &o[0] == &prevOrig[0] {
				// Exact same backing locals and origins as the previous clean frame,
				// and no existing ValueInfo was overwritten since; every local
				// registration is a no-op.
			} else if canReusePrev && nLoc > 0 && locPtr == &prevLocals[0] {
				// Exact same backing locals slice: types are identical by pointer,
				// so only origins need comparison.
				for i := 0; i < nLoc; i++ {
					if overwriteEpoch == prevLocalsEpoch && o[i] == prevOrig[i] {
						continue
					}
					register(o[i], f.Locals[i])
				}
			} else if canReusePrev {
				for i, t := range f.Locals {
					if overwriteEpoch == prevLocalsEpoch && o[i] == prevOrig[i] && t.Equal(prevLocals[i]) {
						continue
					}
					register(o[i], t)
				}
			} else {
				for i, t := range f.Locals {
					if i < len(o) {
						register(o[i], t)
					}
				}
			}
			if overwriteEpoch == startEpoch && len(o) >= nLoc {
				prevLocals = f.Locals
				prevOrig = o
				prevLocalsEpoch = overwriteEpoch
				hasPrevLocals = true
				if genValid {
					genSeenEpoch[localsGen] = overwriteEpoch
					genLocalsPtr[localsGen] = locPtr
					genLocalsLen[localsGen] = nLoc
				}
			}
		}
		for i, t := range f.Stack {
			j := nLoc + i
			if j < len(o) {
				register(o[j], t)
			}
		}
		return nil
	}
	for i := range fn.Blocks {
		if err := chargeWork(counter, 1); err != nil {
			return nil, err
		}
		b := &fn.Blocks[i]
		if err := registerFrame(b.In, b.InOrig, b.InLocalsGen); err != nil {
			return nil, err
		}
		if err := registerFrame(b.Out, b.OutOrig, b.OutLocalsGen); err != nil {
			return nil, err
		}
	}
	for _, v := range fn.EdgeStates {
		if err := chargeWork(counter, 1); err != nil {
			return nil, err
		}
		if err := registerFrame(v.Frame, v.Origins, v.LocalsGen); err != nil {
			return nil, err
		}
	}
	for i := range fn.Instructions {
		if err := chargeWork(counter, 1); err != nil {
			return nil, err
		}
		v := &fn.Instructions[i]
		if err := registerFrame(v.Before, v.BeforeOrigins, v.BeforeLocalsGen); err != nil {
			return nil, err
		}
		if len(v.Uses) > 0 {
			if err := chargeWork(counter, uint64(len(v.Uses))); err != nil {
				return nil, err
			}
			for _, o := range v.Uses {
				if o.Kind != ssabuild.OriginTop {
					addKey(OriginKey(o))
				}
			}
		}
		if len(v.Results) > 0 {
			if err := chargeWork(counter, uint64(len(v.Results))); err != nil {
				return nil, err
			}
			for _, o := range v.Results {
				if o.Kind != ssabuild.OriginTop {
					addKey(OriginKey(o))
				}
			}
		}
	}
	if err := chargeWork(counter, uint64(len(fn.Blocks))); err != nil {
		return nil, err
	}
	if len(fn.Phis) == 0 {
		if err := chargeWork(counter, uint64(len(fn.Blocks))); err != nil {
			return nil, err
		}
	} else {
		seenPhi := make(map[ssabuild.ValueID]struct{}, len(fn.Phis))
		aliases = make(map[ValueKey]ValueKey, len(fn.Phis))
		blockByID := make(map[methodir.BlockID]*ssabuild.BlockFrame, len(fn.Blocks))
		if err := chargeWork(counter, uint64(len(fn.Blocks))); err != nil {
			return nil, err
		}
		for i := range fn.Blocks {
			b := &fn.Blocks[i]
			if _, found := blockByID[b.ID]; !found {
				blockByID[b.ID] = b
			}
		}
		for _, p := range fn.Phis {
			if err := chargeWork(counter, 1); err != nil {
				return nil, err
			}
			if _, dup := seenPhi[p.ID]; p.ID == 0 || dup || !p.Type.Computational() {
				return nil, fmt.Errorf("invalid_input: duplicate/invalid logical phi %d", p.ID)
			}
			seenPhi[p.ID] = struct{}{}
			b, found := blockByID[p.Block]
			if !found {
				return nil, fmt.Errorf("invalid_input: phi block missing")
			}
			flat := p.Slot.Index
			n := len(b.In.Locals)
			if !p.Slot.Local {
				flat += n
				n = len(b.In.Stack)
			}
			if p.Slot.Index < 0 || p.Slot.Index >= n {
				return nil, fmt.Errorf("invalid_input: phi %d slot out of bounds", p.ID)
			}
			use := OriginKey(ssabuild.Origin{Kind: ssabuild.OriginPhi, PC: b.First, Slot: flat, Aux: int(b.ID)})
			if _, ok := aliases[use]; ok {
				return nil, fmt.Errorf("invalid_input: duplicate phi slot")
			}
			pk := PhiKey(p)
			aliases[use] = pk
			pIdx := addKey(pk)
			infos[pIdx] = ValueInfo{Type: p.Type.DropValue(), Width: p.Type.Width()}
			hasInfo[pIdx] = true
			if len(p.Operands) > 0 {
				if err := chargeWork(counter, uint64(len(p.Operands))); err != nil {
					return nil, err
				}
				for _, op := range p.Operands {
					if op.Origin.Kind == ssabuild.OriginTop {
						return nil, fmt.Errorf("invalid_input: phi %d has top operand", p.ID)
					}
					k := OriginKey(op.Origin)
					oIdx := addKey(k)
					if !hasInfo[oIdx] {
						infos[oIdx] = ValueInfo{Type: p.Type.DropValue(), Width: p.Type.Width(), Origin: op.Origin}
						hasInfo[oIdx] = true
					}
				}
			}
		}
	}
	if err := chargeWork(counter, uint64(len(keys))); err != nil {
		return nil, err
	}
	for _, k := range keys {
		if k.Domain == 0 && k.Kind == int(ssabuild.OriginPhi) {
			if _, ok := aliases[k]; !ok {
				return nil, fmt.Errorf("invalid_input: phi use has no definition %+v", k)
			}
		}
	}
	r, err := newValueRegistryImpl(keys, aliases, counter, true)
	if err != nil {
		return nil, err
	}
	// Definition metadata wins over aliased incoming/use metadata.
	if err := chargeWork(counter, uint64(len(keys))); err != nil {
		return nil, err
	}
	for i, k := range keys {
		if hasInfo[i] {
			id, _ := r.Lookup(k)
			r.Info[id] = infos[i]
		}
	}
	if err := chargeWork(counter, uint64(len(fn.Phis))); err != nil {
		return nil, err
	}
	for _, p := range fn.Phis {
		id, _ := r.Phi(p)
		idx, _ := lookupKeyIdx(PhiKey(p))
		r.Info[id] = infos[idx]
	}
	return r, nil
}

func (r *ValueRegistry) sequentialize(copies []Copy) ([]Move, error) {
	return r.sequentializeWithCounter(copies, nil)
}

func (r *ValueRegistry) sequentializeWithCounter(copies []Copy, counter ssabuild.WorkCounter) ([]Move, error) {
	for _, c := range copies {
		if err := chargeWork(counter, 1); err != nil {
			return nil, err
		}
		d, dok := r.Info[c.Dst]
		s, sok := r.Info[c.Src]
		if !dok || !sok || !d.Type.Computational() || !s.Type.Computational() || d.Width != d.Type.Width() || s.Width != s.Type.Width() || d.Width != s.Width {
			return nil, fmt.Errorf("invalid_input: copy %d <- %d lacks compatible logical widths", c.Dst, c.Src)
		}
		// A slot category is not a value type: int/float/reference and
		// long/double pairs share widths but require different JVM operations.
		// A copy performs no numeric conversion or initialization. Null may
		// enter an initialized reference; a distinct NEW identity may not.
		compatible := d.Type.Kind == s.Type.Kind || d.Type.Kind == frametransfer.Ref && s.Type.Kind == frametransfer.Null
		if d.Type.Kind == frametransfer.UninitNew {
			compatible = d.Type.DropValue().Equal(s.Type.DropValue())
		}
		if !compatible {
			return nil, fmt.Errorf("invalid_input: copy %d <- %d changes computational category or uninitialized identity", c.Dst, c.Src)
		}
		// Reference-class assignability remains a separate SSA/type proof.
		// This registry has no hierarchy resolver and must not invent one.
	}

	var freshErr error
	moves, err := sequentializeChecked(copies, func() VarID {
		id, e := r.Fresh()
		if e != nil {
			freshErr = e
		}
		return id
	}, counter)
	if freshErr != nil {
		return nil, freshErr
	}
	if err != nil {
		return nil, err
	}
	for _, m := range moves {
		if err := chargeWork(counter, 1); err != nil {
			return nil, err
		}
		if m.Tmp {
			info, ok := r.Info[m.Src]
			if !ok || info.Width == 0 {
				return nil, fmt.Errorf("invalid_input: temporary source %d lacks logical type", m.Src)
			}
			info.Temporary = true
			info.Source = m.Src
			r.Info[m.Dst] = info
		}
	}
	return moves, nil
}
