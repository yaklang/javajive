package core

import (
	"reflect"
	"testing"

	"github.com/yaklang/javajive/internal/workbudget"
)

func TestLongtailR5SparseReachingDenseCSRAndSingletonParity(t *testing.T) {
	// Loop + branch + exception edge + category-2 overlap.
	code := []byte{
		OP_ICONST_0, OP_ISTORE_0,
		OP_LCONST_0, OP_LSTORE_1,
		OP_ILOAD_0, OP_IFEQ, 0, 7,
		OP_ICONST_1, OP_ISTORE_0,
		OP_ICONST_2, OP_ISTORE_2,
		OP_ILOAD_0, OP_IRETURN,
	}
	d := auditCFG(t, code)
	g, err := d.buildSemanticCFG()
	if err != nil {
		t.Fatal(err)
	}
	ret := g.Nodes[len(g.Nodes)-1]
	sparse := NewSparseReaching(g)
	for _, slot := range []int{0, 1, 2} {
		prod, pe := g.ReachingDefinitions(ret, slot)
		got, ge, err := sparse.Definitions(ret, slot)
		if err != nil {
			t.Fatalf("slot %d: %v", slot, err)
		}
		oracle, oe, _ := IndependentReachingOracle(g, ret, slot)
		if pe != ge || ge != oe || !reflect.DeepEqual(defOffsets(prod), defOffsets(got)) || !reflect.DeepEqual(defOffsets(got), defOffsets(oracle)) {
			t.Fatalf("slot %d mismatch: prod=%v/%v sparse=%v/%v oracle=%v/%v",
				slot, defOffsets(prod), pe, defOffsets(got), ge, defOffsets(oracle), oe)
		}
	}
	// Verify budget enforcement still fires with dense CSR.
	g2, err := d.buildSemanticCFG()
	if err != nil {
		t.Fatal(err)
	}
	g2.Work = workbudget.New(nil, workbudget.Limits{MaxSetElementWork: 2})
	if _, _, err := NewSparseReaching(g2).Definitions(ret, 0); !workbudget.Is(err) {
		t.Fatalf("expected workbudget error under tiny MaxSetElementWork, got %v", err)
	}
}

func TestLongtailR5PlanConstructorAllocationsPrecheck(t *testing.T) {
	// Method with INVOKESPECIAL <init> (e.g. super()) but no local-slot NewExpression store
	// must short-circuit to nil without running reaching-definition solves.
	aload0 := op(OP_ALOAD_0, 0)
	initOp := op(OP_INVOKESPECIAL, 1)
	initOp.Data = []byte{0, 1}
	retOp := op(OP_RETURN, 4)
	aload0.Target, initOp.Source = []*OpCode{initOp}, []*OpCode{aload0}
	initOp.Target, retOp.Source = []*OpCode{retOp}, []*OpCode{initOp}

	d := &Decompiler{
		opCodes: []*OpCode{aload0, initOp, retOp},
	}
	if plan := d.planConstructorAllocations(nil); plan != nil {
		t.Fatalf("expected nil plan when no local NewExpression store exists, got %+v", plan)
	}
}
