package core

import (
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// slotWeb is the precomputed reaching-definition partition for one method.
type slotWeb struct {
	webOf    map[*OpCode]int // store/load opcode -> web id
	entryWeb map[int]int     // slot -> web containing the method-entry definition
}

// unionFind is a tiny disjoint-set over dense int ids used to coalesce store/load opcodes into webs.
type unionFind struct {
	parent []int
}

func newUnionFind(n int) *unionFind {
	p := make([]int, n)
	for i := range p {
		p[i] = i
	}
	return &unionFind{parent: p}
}

func (u *unionFind) find(x int) int {
	for u.parent[x] != x {
		u.parent[x] = u.parent[u.parent[x]] // path halving
		x = u.parent[x]
	}
	return x
}

func (u *unionFind) union(a, b int) {
	ra, rb := u.find(a), u.find(b)
	if ra != rb {
		u.parent[ra] = rb
	}
}

// reachingStoresOf walks Source edges backward from `load` and returns the nearest same-slot store on
// each path (the reaching definitions). It stops expanding past any same-slot store because that store
// dominates everything earlier on its path. Pure CFG/slot structural analysis — no refs needed, so it
// is valid before/during the forward simulation. The bool reports whether method entry was reached
// without crossing any same-slot store (the slot is live-in here, e.g. a parameter or an
// uninitialized-on-some-path read), which the web builder links to a per-slot entry pseudo-def.
func reachingStoresOf(load *OpCode, slot int) (stores []*OpCode, reachesEntry bool) {
	if load == nil {
		return nil, false
	}
	visited := map[*OpCode]bool{load: true}
	queue := append([]*OpCode{}, load.Source...)
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == nil || visited[cur] {
			continue
		}
		visited[cur] = true
		if cur.Instr != nil && isLocalStoreOpcode(cur.Instr.OpCode) && GetStoreIdx(cur) == slot {
			stores = append(stores, cur)
			continue // dominates this path; do not expand past it
		}
		if len(cur.Source) == 0 || cur.CurrentOffset == 0 {
			reachesEntry = true
		}
		queue = append(queue, cur.Source...)
	}
	return stores, reachesEntry
}

// Standalone opcode consumers may request a partition before full parsing.
func (d *Decompiler) computeSlotWebs() *slotWeb {
	g := d.semanticCFG
	if g == nil {
		g = &SemanticCFG{Nodes: d.opCodes}
	}
	p, err := d.untypedLocalPlan(g)
	if err != nil {
		return nil
	}
	return p.slotPartition
}

// A parameter is a real reaching definition even though it has no store opcode.
// Preserve its identity when a conditional assignment rejoins the live-in value.
func (d *Decompiler) parameterWebRefs(webs *slotWeb) map[int]*values.JavaRef {
	result := map[int]*values.JavaRef{}
	slot := 0
	for _, value := range d.Params {
		ref, ok := value.(*values.JavaRef)
		if !ok {
			continue
		}
		if web, ok := webs.entryWeb[slot]; ok && !(d.ActiveSSA != nil && ref.IsThis) {
			result[web] = ref
			d.tracef("var-fold", "parameter slot=%d web=%d type=%s", slot, web, ref.Type().String(d.FunctionContext))
		}
		slot++
		if p, ok := ref.Type().RawType().(*types.JavaPrimer); ok && (p.Name == types.JavaLong || p.Name == types.JavaDouble) {
			slot++
		}
	}
	return result
}

// Source-sensitive consumers share the destination partition used by the emitter.
func (d *Decompiler) slotWebs() *slotWeb {
	if d.localBindings != nil && d.localBindings.slotPartition != nil {
		return d.localBindings.slotPartition
	}

	if d.cachedSlotWebs == nil {
		d.cachedSlotWebs = d.computeSlotWebs()
	}
	return d.cachedSlotWebs
}

// isPureThisAliasStore reports whether storing `this` into `slot` at `store` belongs to a
// reaching-definition web isolated from method-entry slot state and free of non-`this` stores.
func (d *Decompiler) isPureThisAliasStore(store *OpCode, slot int) bool {
	if store == nil || slot <= 0 {
		return false
	}
	webs := d.slotWebs()
	if webs == nil {
		return false
	}
	storeWeb, ok := webs.webOf[store]
	if !ok {
		return false
	}
	if entryWeb, hasEntry := webs.entryWeb[slot]; hasEntry && entryWeb == storeWeb {
		return false
	}
	for op, w := range webs.webOf {
		if w != storeWeb || op == store || op == nil || op.Instr == nil {
			continue
		}
		if !isLocalStoreOpcode(op.Instr.OpCode) || GetStoreIdx(op) != slot {
			continue
		}
		if prevVal, seen := d.slotStoreValue[op]; seen {
			unpacked := values.UnpackSoltValue(prevVal)
			sr, ok := unpacked.(*values.JavaRef)
			if !ok || sr == nil || !(sr.IsThis || (sr.IsThisAlias && !d.nonThisAliasUids[sr.VarUid])) {
				return false
			}
		}
	}
	return true
}

// singleUseStoreReachesOtherLoad reports whether a local store candidate for single-use folding
// reaches any slot load (or IINC) other than `soleUseOp`, so deleting the store statement would leave
// a downstream read on an unskipped/unbranching path uninitialized (T4b).
func (d *Decompiler) singleUseStoreReachesOtherLoad(storeOp, soleUseOp *OpCode, slot int, arrayVal *values.NewExpression) bool {
	if storeOp == nil || slot < 0 {
		return false
	}
	if !d.reachDenseChecked {
		d.reachDenseChecked = true
		if len(d.opCodes) > 0 {
			maxID := 0
			dense := true
			seenID := make([]bool, len(d.opCodes)*2+1)
			for _, op := range d.opCodes {
				if op == nil || op.Id < 0 || op.Id >= len(seenID) || seenID[op.Id] {
					dense = false
					break
				}
				seenID[op.Id] = true
				if op.Id > maxID {
					maxID = op.Id
				}
			}
			if dense {
				d.reachDenseOK = true
				d.reachVisitStamp = make([]uint32, maxID+1)
			}
		}
	}
	useStamp := d.reachDenseOK && storeOp.Id >= 0 && storeOp.Id < len(d.reachVisitStamp)
	var epoch uint32
	var visited map[*OpCode]bool
	if useStamp {
		d.reachVisitEpoch++
		if d.reachVisitEpoch == 0 {
			clear(d.reachVisitStamp)
			d.reachVisitEpoch = 1
		}
		epoch = d.reachVisitEpoch
		d.reachVisitStamp[storeOp.Id] = epoch
	} else {
		visited = map[*OpCode]bool{storeOp: true}
	}
	queue := append(d.reachVisitQueue[:0], storeOp.Target...)
	defer func() {
		clear(queue)
		d.reachVisitQueue = queue[:0]
	}()
	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		if cur == nil || cur.Instr == nil {
			continue
		}
		if useStamp && cur.Id >= 0 && cur.Id < len(d.reachVisitStamp) {
			if d.reachVisitStamp[cur.Id] == epoch {
				continue
			}
			d.reachVisitStamp[cur.Id] = epoch
		} else {
			if visited == nil {
				visited = map[*OpCode]bool{storeOp: true}
			}
			if visited[cur] {
				continue
			}
			visited[cur] = true
		}
		if isLocalStoreOpcode(cur.Instr.OpCode) && GetStoreIdx(cur) == slot {
			continue
		}
		isLoad := isLocalLoadOpcode(cur.Instr.OpCode) && GetRetrieveIdx(cur) == slot
		isIinc := cur.Instr.OpCode == OP_IINC && GetStoreIdx(cur) == slot
		if isLoad || isIinc {
			skipWindow := arrayVal != nil && arrayVal.IsArray() && arrayVal.HasEvaluationEndPC && int(cur.CurrentOffset) <= arrayVal.EvaluationEndPC
			if cur != soleUseOp && !skipWindow {
				stores, _ := d.reachingStores(cur, slot)
				for _, st := range stores {
					if st == storeOp {
						return true
					}
				}
			}
		}
		if isIinc {
			continue
		}
		queue = append(queue, cur.Target...)
	}
	return false
}

func (d *Decompiler) isThisOrAliasRef(ref *values.JavaRef) bool {
	if ref == nil {
		return false
	}
	if ref.IsThis {
		return true
	}
	return ref.IsThisAlias && !d.nonThisAliasUids[ref.VarUid]
}

func (d *Decompiler) markThisAliasStore(opcode *OpCode, slot int, value values.JavaValue, oldRef, ref *values.JavaRef, isFirst bool) {
	if d.FunctionContext == nil || d.FunctionContext.IsStatic || ref == nil {
		return
	}
	if d.nonThisAliasUids == nil {
		d.nonThisAliasUids = map[string]bool{}
	}
	if d.thisAliasRefs == nil {
		d.thisAliasRefs = map[string][]*values.JavaRef{}
	}
	clearUidAlias := func(uid string) {
		if uid == "" {
			return
		}
		d.nonThisAliasUids[uid] = true
		ref.IsThisAlias = false
		for _, tracked := range d.thisAliasRefs[uid] {
			if tracked != nil {
				tracked.IsThisAlias = false
			}
		}
	}
	if slot == 0 {
		if oldRef != nil && oldRef.IsThis && oldRef.VarUid == ref.VarUid {
			clearUidAlias(ref.VarUid)
		}
		return
	}
	unpacked := values.UnpackSoltValue(value)
	srcRef, ok := unpacked.(*values.JavaRef)
	isThisVal := ok && srcRef != nil && (srcRef.IsThis || (srcRef.IsThisAlias && !d.nonThisAliasUids[srcRef.VarUid]))
	if isFirst {
		if isThisVal && !d.nonThisAliasUids[ref.VarUid] && d.isPureThisAliasStore(opcode, slot) {
			ref.IsThisAlias = true
			d.thisAliasRefs[ref.VarUid] = append(d.thisAliasRefs[ref.VarUid], ref)
		} else if !isThisVal {
			d.nonThisAliasUids[ref.VarUid] = true
		}
		return
	}
	if !isThisVal {
		clearUidAlias(ref.VarUid)
		return
	}
	if ref.IsThisAlias && !d.nonThisAliasUids[ref.VarUid] {
		d.thisAliasRefs[ref.VarUid] = append(d.thisAliasRefs[ref.VarUid], ref)
	}
}
