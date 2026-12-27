package ssalower

import (
	"reflect"
	"sync"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/methodir"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
)

func TestLongtailR26PackedValueRegistryAndPooledCoalescerDeterminism(t *testing.T) {
	// 1. Verify packed uint64 fastIDs assigns identical VarIDs to unpacked ValueKey slow path,
	// both without aliases and with multi-hop alias chains.
	keys := []ValueKey{
		{Domain: 0, Kind: 3, PC: 40, Slot: 2, Aux: 0},
		{Domain: 0, Kind: 1, PC: 0, Slot: 0, Aux: 0},
		{Domain: 1, Kind: 0, PC: 0, Slot: 0, Aux: 7},
		{Domain: 0, Kind: 2, PC: 12, Slot: -1, Aux: 40},
	}
	aliases := map[ValueKey]ValueKey{
		{Domain: 0, Kind: 3, PC: 40, Slot: 2, Aux: 0}: {Domain: 1, Kind: 0, PC: 0, Slot: 0, Aux: 7},
	}
	fastReg, err := newValueRegistryImpl(keys, aliases, nil, false)
	if err != nil {
		t.Fatalf("newValueRegistryImpl(fast): %v", err)
	}
	if fastReg.fastIDs == nil || fastReg.ids != nil {
		t.Fatal("expected packable ValueKeys to use fastIDs without allocating slow ValueKey map")
	}

	// Force slow path by adding one out-of-range sentinel key after the highest domain, then verify
	// the relative ordering and VarIDs of all in-range keys match 1-for-1.
	sentinel := ValueKey{Domain: 99, Kind: 0, PC: 0, Slot: 0, Aux: 0}
	slowKeys := append(append([]ValueKey(nil), keys...), sentinel)
	slowReg, err := newValueRegistryImpl(slowKeys, aliases, nil, false)
	if err != nil {
		t.Fatalf("newValueRegistryImpl(slow): %v", err)
	}
	if slowReg.ids == nil || slowReg.fastIDs != nil {
		t.Fatal("expected out-of-range ValueKey to fall back to slow ValueKey map")
	}
	for _, k := range keys {
		gotFast, err1 := fastReg.Lookup(k)
		gotSlow, err2 := slowReg.Lookup(k)
		if err1 != nil || err2 != nil || gotFast != gotSlow {
			t.Fatalf("Lookup(%+v): fast=(%d,%v) slow=(%d,%v)", k, gotFast, err1, gotSlow, err2)
		}
	}

	// Verify alias cycle detection still fails closed on the packed fast path.
	cycA := ValueKey{Domain: 0, Kind: 3, PC: 10, Slot: 1, Aux: 1}
	cycB := ValueKey{Domain: 0, Kind: 3, PC: 20, Slot: 1, Aux: 2}
	if _, err := newValueRegistryImpl([]ValueKey{cycA}, map[ValueKey]ValueKey{cycA: cycB, cycB: cycA}, nil, false); err == nil {
		t.Fatal("expected packed alias cycle to fail closed")
	}

	// 2. Concurrent pooling stress test across registryScratchPool and coalesceScratchPool:
	// interleave two distinct methods across goroutines and verify zero slab contamination.
	codeA := []byte{
		core.OP_ILOAD_0,
		core.OP_IFEQ, 0, 7,
		core.OP_ILOAD_1,
		core.OP_ICONST_2,
		core.OP_IADD,
		core.OP_IRETURN,
		core.OP_ILOAD_1,
		core.OP_ICONST_5,
		core.OP_ISUB,
		core.OP_IRETURN,
	}
	codeB := []byte{
		core.OP_ICONST_0,
		core.OP_ISTORE_1,
		core.OP_ILOAD_1,
		core.OP_ILOAD_0,
		core.OP_IF_ICMPGE, 0, 9,
		core.OP_IINC, 1, 1,
		core.OP_GOTO, 0xff, 0xf8,
		core.OP_ILOAD_1,
		core.OP_IRETURN,
	}
	buildFn := func(code []byte, name, desc string) *ssabuild.Function {
		d := core.NewDecompiler(code, nil)
		d.FunctionContext.IsStatic = true
		if err := d.ParseOpcode(); err != nil {
			t.Fatalf("ParseOpcode(%s): %v", name, err)
		}
		cfg, err := d.BuildSemanticCFG()
		if err != nil {
			t.Fatalf("BuildSemanticCFG(%s): %v", name, err)
		}
		ir, err := methodir.BuildFromCFG(cfg, methodir.MethodMeta{
			ClassName:  "PoolSpec",
			Name:       name,
			Descriptor: desc,
			Bytecode:   code,
			IsStatic:   true,
		}, d)
		if err != nil {
			t.Fatalf("BuildFromCFG(%s): %v", name, err)
		}
		fn, err := ssabuild.Build(ir, ssabuild.Options{})
		if err != nil {
			t.Fatalf("ssabuild.Build(%s): %v", name, err)
		}
		return fn
	}
	fnA := buildFn(codeA, "branchAddSub", "(II)I")
	fnB := buildFn(codeB, "countLoop", "(I)I")

	refA, err := DestroyCoalesced(fnA)
	if err != nil {
		t.Fatalf("DestroyCoalesced(fnA): %v", err)
	}
	refB, err := DestroyCoalesced(fnB)
	if err != nil {
		t.Fatalf("DestroyCoalesced(fnB): %v", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan string, 16)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for iter := 0; iter < 16; iter++ {
				fn, want := fnA, refA
				if (id+iter)&1 == 1 {
					fn, want = fnB, refB
				}
				got, err := DestroyCoalesced(fn)
				if err != nil {
					errCh <- err.Error()
					return
				}
				if !reflect.DeepEqual(got.Webs, want.Webs) || !reflect.DeepEqual(got.Assigns, want.Assigns) {
					errCh <- "pooled DestroyCoalesced diverged from reference plan"
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for msg := range errCh {
		t.Fatal(msg)
	}
}
