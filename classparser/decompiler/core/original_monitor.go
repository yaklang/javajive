package core

import "github.com/yaklang/javajive/internal/workbudget"

// A monitor snapshot is either javac's DUP; ASTORE; MONITORENTER or a
// register-VM ALOAD; MONITORENTER whose slot has a single reaching definition
// (or an un-reassigned entry parameter). Each paired exit's ALOAD must share
// that exact reaching definition in the immutable CFG, including exceptional
// input states. Text spelling and mutable ref.Val are deliberately irrelevant.
// Then an owner-labeled dataflow analysis proves each acquisition/release and
// every exceptional boundary over the entire method.
func (d *Decompiler) originalMonitorOwners() map[*OpCode]int {
	out := map[*OpCode]int{}
	g := d.semanticCFG
	if g == nil || g.Err != nil || d.opcodeCodeLength != len(d.bytecodes) || len(g.Nodes) == 0 || len(g.Nodes) > 16384 {
		return out
	}
	charge := func() bool { return d.Work == nil || d.Work.Charge(workbudget.CounterGraphScans, 1) == nil }
	previous := func(at *OpCode) *OpCode {
		var p *OpCode
		for _, i := range g.incoming[at] {
			e := g.Edges[i]
			if e.Kind == EdgeException || e.Kind != EdgeFallthrough || p != nil {
				return nil
			}
			p = e.From
		}
		return p
	}
	type lockKey struct {
		def  *OpCode
		slot int
	}
	var keys []lockKey
	keyEnters := map[lockKey][]*OpCode{}
	totalEnters := 0
	for _, enter := range g.Nodes {
		if !charge() {
			return out
		}
		if enter == nil || enter.Instr == nil || enter.IsCustom || enter.Instr.OpCode != OP_MONITORENTER {
			continue
		}
		prev := previous(enter)
		if prev == nil || prev.Instr == nil || prev.IsCustom {
			continue
		}
		var key lockKey
		matched := false
		if isReferenceStoreOpcode(prev.Instr.OpCode) {
			dup := previous(prev)
			if dup != nil && dup.Instr != nil && !dup.IsCustom && dup.Instr.OpCode == OP_DUP {
				key = lockKey{def: prev, slot: GetStoreIdx(prev)}
				matched = true
			}
		} else if isReferenceLoadOpcode(prev.Instr.OpCode) {
			slot := GetRetrieveIdx(prev)
			defs, entry := g.ReachingDefinitions(prev, slot)
			if !entry && len(defs) == 1 {
				key = lockKey{def: defs[0], slot: slot}
				matched = true
			} else if entry && len(defs) == 0 {
				key = lockKey{def: nil, slot: slot}
				matched = true
			}
		}
		if !matched {
			continue
		}
		if totalEnters == 0 && d.Work != nil && d.Work.CheckAlloc(int64(len(g.Nodes))*512) != nil {
			return out
		}
		if len(keyEnters[key]) == 0 {
			keys = append(keys, key)
		}
		keyEnters[key] = append(keyEnters[key], enter)
		totalEnters++
	}
	if totalEnters == 0 || totalEnters > 64 {
		return out
	}
	keyExits := map[lockKey][]*OpCode{}
	ambiguous := map[lockKey]bool{}
	for _, exit := range g.Nodes {
		if !charge() {
			return out
		}
		if exit == nil || exit.Instr == nil || exit.IsCustom || exit.Instr.OpCode != OP_MONITOREXIT {
			continue
		}
		load := previous(exit)
		if load == nil || load.Instr == nil || load.IsCustom || !isReferenceLoadOpcode(load.Instr.OpCode) {
			continue
		}
		slot := GetRetrieveIdx(load)
		defs, entry := g.ReachingDefinitions(load, slot)
		if !entry && len(defs) == 1 {
			key := lockKey{def: defs[0], slot: slot}
			if len(keyEnters[key]) > 0 {
				keyExits[key] = append(keyExits[key], exit)
			}
			continue
		}
		if entry && len(defs) == 0 {
			key := lockKey{def: nil, slot: slot}
			if len(keyEnters[key]) > 0 {
				keyExits[key] = append(keyExits[key], exit)
			}
			continue
		}
		for _, def := range defs {
			key := lockKey{def: def, slot: slot}
			if len(keyEnters[key]) > 0 {
				ambiguous[key] = true
			}
		}
		if entry {
			key := lockKey{def: nil, slot: slot}
			if len(keyEnters[key]) > 0 {
				ambiguous[key] = true
			}
		}
	}
	firstAll := map[*OpCode]int{}
	for _, edge := range g.Edges {
		if !charge() {
			return out
		}
		if edge.Kind != EdgeException {
			continue
		}
		if edge.HandlerOrder < 0 || edge.HandlerOrder >= len(d.ExceptionTable) || d.ExceptionTable[edge.HandlerOrder] == nil {
			return out
		}
		if d.ExceptionTable[edge.HandlerOrder].CatchType == 0 {
			if current, known := firstAll[edge.From]; !known || edge.HandlerOrder < current {
				firstAll[edge.From] = edge.HandlerOrder
			}
		}
	}
	firstCatchAll := func(n *OpCode) int {
		if first, known := firstAll[n]; known {
			return first
		}
		return -1
	}
	const (
		ownerUnseen   = 0
		ownerNone     = -1
		ownerConflict = -2
	)
	joinOwner := func(a, b int) int {
		if a == ownerUnseen {
			return b
		}
		if b == ownerUnseen || a == b {
			return a
		}
		return ownerConflict
	}
	for _, key := range keys {
		enters := keyEnters[key]
		exits := keyExits[key]
		if ambiguous[key] || len(exits) == 0 {
			continue
		}
		enterID := make(map[*OpCode]int, len(enters))
		for idx, enter := range enters {
			enterID[enter] = idx + 1
		}
		paired := make(map[*OpCode]bool, len(exits))
		for _, exit := range exits {
			paired[exit] = true
		}
		// ownerNone: no held acquisition. >0: uniquely held by enters[id-1].
		// ownerConflict: ambiguous or re-entrant ownership; refuse the lock key.
		state := map[*OpCode]int{g.Nodes[0]: ownerNone}
		queue := []*OpCode{g.Nodes[0]}
		queued := map[*OpCode]bool{g.Nodes[0]: true}
		valid := true
		for len(queue) > 0 {
			n := queue[0]
			queue = queue[1:]
			delete(queued, n)
			if !charge() {
				return map[*OpCode]int{}
			}
			before := state[n]
			after := before
			if id, isEnter := enterID[n]; isEnter {
				if before == ownerNone {
					after = id
				} else {
					after = ownerConflict
				}
			} else if paired[n] {
				if before > 0 {
					after = ownerNone
				} else {
					after = ownerConflict
				}
			}
			for _, i := range g.outgoing[n] {
				e := g.Edges[i]
				if first := firstCatchAll(n); e.Kind == EdgeException && first >= 0 && e.HandlerOrder > first {
					continue
				}
				s := after
				if e.Kind == EdgeException {
					s = before
				}
				joined := joinOwner(state[e.To], s)
				if joined != state[e.To] {
					state[e.To] = joined
					if !queued[e.To] {
						queued[e.To] = true
						queue = append(queue, e.To)
					}
				}
			}
		}
		for _, enter := range enters {
			if state[enter] != ownerNone {
				valid = false
				break
			}
		}
		exitCount := make([]int, len(enters))
		for _, n := range g.Nodes {
			if !valid {
				break
			}
			if !charge() {
				return map[*OpCode]int{}
			}
			s := state[n]
			if s == ownerUnseen {
				continue
			}
			if s == ownerConflict {
				valid = false
				break
			}
			if paired[n] {
				if s <= 0 {
					valid = false
					break
				}
				exitCount[s-1]++
			}
			if s <= 0 {
				continue
			}
			if n.Instr != nil && LocalAccessOf(n.Instr.OpCode).Write && GetStoreIdx(n) == key.slot {
				valid = false
				break
			}
			if len(g.outgoing[n]) == 0 {
				valid = false
				break
			}
			if n.Instr != nil && MayThrowOpcode(n.Instr.OpCode) {
				// Register-VM compilers emit paired monitor-exit outside the
				// try range without a self-catching row; once non-null single
				// ownership is proved, RetainUnprovedSource admits that exit.
				if !(paired[n] && d.RetainUnprovedSource) && firstCatchAll(n) < 0 {
					valid = false
					break
				}
			}
		}
		if valid {
			for _, c := range exitCount {
				if c == 0 {
					valid = false
					break
				}
			}
		}
		if valid {
			for _, enter := range enters {
				out[enter] = int(enter.CurrentOffset)
			}
			for _, exit := range exits {
				if s := state[exit]; s > 0 {
					out[exit] = int(enters[s-1].CurrentOffset)
				}
			}
		}
	}
	return out
}
