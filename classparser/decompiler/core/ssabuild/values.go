package ssabuild

import (
	"fmt"
	"sort"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
)

// packOrigin losslessly packs Origin coordinates into a uint64 key when Slot
// and Aux lie in [-1, 0x3ffffe] and Kind in [0, 15], avoiding generic struct
// map hashing on the common path. Callers fall back to a map[Origin] otherwise.
func packOrigin(o Origin) (uint64, bool) {
	k := uint64(o.Kind)
	slot := o.Slot + 1
	aux := o.Aux + 1
	if k > 0xf || slot < 0 || slot > 0x3fffff || aux < 0 || aux > 0x3fffff {
		return 0, false
	}
	return (k << 60) | (uint64(o.PC) << 44) | (uint64(slot) << 22) | uint64(aux), true
}

// bindValues assigns IDs only after convergence. Phi identities are structural;
// instruction result identities are method-local (PC, result index), so revisiting
// a block changes operand bindings without allocating another definition.
func bindValues(fn *Function, ctr WorkCounter) error {
	for _, b := range fn.Blocks {
		if err := charge(ctr, uint64(1+len(b.InOrig)+len(b.OutOrig))); err != nil {
			return err
		}
	}
	for _, r := range fn.Instructions {
		if err := charge(ctr, uint64(1+len(r.Uses)+len(r.Results)+len(r.BeforeOrigins))); err != nil {
			return err
		}
	}
	for _, s := range fn.EdgeStates {
		if err := charge(ctr, uint64(1+len(s.Origins))); err != nil {
			return err
		}
	}
	est := len(fn.Instructions) + len(fn.Phis) + 8
	idsFast := make(map[uint64]ValueID, est)
	var idsSlow map[Origin]ValueID
	getID := func(o Origin) (ValueID, bool) {
		if pk, ok := packOrigin(o); ok {
			id, found := idsFast[pk]
			return id, found
		}
		if idsSlow == nil {
			return 0, false
		}
		id, found := idsSlow[o]
		return id, found
	}
	setID := func(o Origin, id ValueID) {
		if pk, ok := packOrigin(o); ok {
			idsFast[pk] = id
			return
		}
		if idsSlow == nil {
			idsSlow = make(map[Origin]ValueID, 8)
		}
		idsSlow[o] = id
	}

	if len(fn.Phis) > 0 {
		blockByID := make(map[methodir.BlockID]*BlockFrame, len(fn.Blocks))
		for i := range fn.Blocks {
			if _, exists := blockByID[fn.Blocks[i].ID]; !exists {
				blockByID[fn.Blocks[i].ID] = &fn.Blocks[i]
			}
		}
		for _, p := range fn.Phis {
			block := blockByID[p.Block]
			if block == nil {
				return fmt.Errorf("invalid_input: missing phi block")
			}
			slot := p.Slot.Index
			if !p.Slot.Local {
				slot += len(block.In.Locals)
			}
			setID(Origin{Kind: OriginPhi, PC: block.First, Slot: slot, Aux: int(p.Block)}, p.ID)
		}
	}

	allFast := make(map[uint64]struct{}, est)
	var allSlow map[Origin]struct{}
	origins := make([]Origin, 0, est)
	addOne := func(o Origin) {
		if o.Kind == OriginTop {
			return
		}
		if pk, ok := packOrigin(o); ok {
			if _, exists := allFast[pk]; !exists {
				allFast[pk] = struct{}{}
				origins = append(origins, o)
			}
			return
		}
		if allSlow == nil {
			allSlow = make(map[Origin]struct{}, 8)
		}
		if _, exists := allSlow[o]; !exists {
			allSlow[o] = struct{}{}
			origins = append(origins, o)
		}
	}
	var prevSlice []Origin
	scannedLen := make(map[*Origin]int, 16)
	add := func(slice []Origin) {
		if len(slice) == 0 {
			return
		}
		base := &slice[0]
		start := scannedLen[base]
		if start >= len(slice) {
			return
		}
		scannedLen[base] = len(slice)
		for i := start; i < len(slice); i++ {
			o := slice[i]
			if o.Kind == OriginTop {
				continue
			}
			if i < len(prevSlice) && o == prevSlice[i] {
				continue
			}
			addOne(o)
		}
		prevSlice = slice
	}
	for i := range fn.Blocks {
		b := &fn.Blocks[i]
		add(b.InOrig)
		add(b.OutOrig)
	}
	for i := range fn.Instructions {
		r := &fn.Instructions[i]
		for _, o := range r.Uses {
			addOne(o)
		}
		for _, o := range r.Results {
			addOne(o)
		}
		add(r.BeforeOrigins)
	}
	for _, s := range fn.EdgeStates {
		add(s.Origins)
	}
	for _, p := range fn.Phis {
		for _, o := range p.Operands {
			addOne(o.Origin)
		}
	}
	sort.Slice(origins, func(i, j int) bool { return core.CompareOriginKeyLex(origins[i], origins[j]) < 0 })
	next := ValueID(len(fn.Phis) + 1)
	for _, o := range origins {
		if _, ok := getID(o); ok {
			continue
		}
		if o.Kind == OriginPhi {
			return fmt.Errorf("invalid_input: undefined phi origin %s", o.Key())
		}
		setID(o, next)
		next++
	}
	fn.Values = make([]ValueDefinition, 0, len(origins))
	for _, o := range origins {
		id, _ := getID(o)
		fn.Values = append(fn.Values, ValueDefinition{ID: id, Origin: o})
	}
	sort.Slice(fn.Values, func(i, j int) bool { return fn.Values[i].ID < fn.Values[j].ID })
	for i := range fn.Phis {
		for j := range fn.Phis[i].Operands {
			op := &fn.Phis[i].Operands[j]
			op.Val, _ = getID(op.Origin)
		}
	}
	for i := range fn.Instructions {
		r := &fn.Instructions[i]
		if len(r.Uses) > 0 {
			r.UseIDs = make([]ValueID, len(r.Uses))
			for j, o := range r.Uses {
				r.UseIDs[j], _ = getID(o)
			}
		}
		if len(r.Results) > 0 {
			r.ResultIDs = make([]ValueID, len(r.Results))
			for j, o := range r.Results {
				r.ResultIDs[j], _ = getID(o)
			}
		}
	}
	if fn.entryEdge != nil {
		entry := fn.EdgeStates[fn.entryEdge.ID]
		for i, t := range entry.Frame.Locals {
			if t.Computational() {
				id, _ := getID(entry.Origins[i])
				fn.Params = append(fn.Params, id)
			}
		}
	}
	return nil
}
