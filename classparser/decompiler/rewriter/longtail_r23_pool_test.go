package rewriter

import (
	"sync"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestCommonLoopExitPoolConcurrentAndNestedLoop(t *testing.T) {
	buildCFG := func() (exits []*core.Node, merge *core.Node) {
		end := &core.Node{Id: 99}
		merge = &core.Node{Id: 10, Statement: &statements.ExpressionStatement{}}
		merge.Next = []*core.Node{end}
		end.Source = []*core.Node{merge}

		// Exit A passes through a nested DoWhileStatement cycle before reaching merge
		// (exercises canReach + covered with allowNestedLoops=true).
		nestedHeader := &core.Node{Id: 1, Statement: &statements.DoWhileStatement{}}
		nestedBody := &core.Node{Id: 2, Statement: &statements.ExpressionStatement{}}
		nestedHeader.Next = []*core.Node{nestedBody, merge}
		nestedBody.Source = []*core.Node{nestedHeader}
		nestedBody.Next = []*core.Node{nestedHeader}
		nestedHeader.Source = []*core.Node{nestedBody}
		merge.Source = append(merge.Source, nestedHeader)

		// Exit B can either early-return or flow to merge.
		retNode := &core.Node{Id: 3, Statement: &statements.ReturnStatement{}}
		exitB := &core.Node{Id: 4, Statement: &statements.ExpressionStatement{}}
		exitB.Next = []*core.Node{retNode, merge}
		retNode.Source = []*core.Node{exitB}
		merge.Source = append(merge.Source, exitB)

		return []*core.Node{nestedHeader, exitB}, merge
	}

	var wg sync.WaitGroup
	errs := make(chan string, 16)
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for iter := 0; iter < 50; iter++ {
				exits, want := buildCFG()
				if got := commonLoopExitWithOptions(exits, true); got != want {
					errs <- "allowNestedLoops=true did not find merge node"
					return
				}
				if got := commonLoopExitWithOptions(exits, false); got != nil {
					errs <- "allowNestedLoops=false accepted cyclic nested loop bypass"
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
}

func TestProbeClassContextPoolResetAndConcurrentSafety(t *testing.T) {
	ctx := getProbeClassContext()
	ctx.ClassName = "probe.Dirty"
	ctx.FunctionName = "dirty"
	ctx.RetainUnprovedSource = true
	putProbeClassContext(ctx)
	if ctx.ClassName != "" || ctx.FunctionName != "" || ctx.RetainUnprovedSource {
		t.Fatalf("putProbeClassContext did not zero fields: %+v", ctx)
	}
	putProbeClassContext(nil)

	var wg sync.WaitGroup
	errs := make(chan string, 16)
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for iter := 0; iter < 50; iter++ {
				id := utils.NewRootVariableId()
				id.SetName("localVar")
				ref := values.NewJavaRef(id, nil, types.NewJavaClass("java.lang.Object"))
				uses := opaqueReferencesIdentity(func(c *class_context.ClassContext) string {
					return "call(" + ref.String(c) + ")"
				}, id)
				if !uses {
					errs <- "opaqueReferencesIdentity missed reference"
					return
				}
				if id.Name != "localVar" {
					errs <- "opaqueReferencesIdentity failed to restore variable name"
					return
				}
				// Panic path must remain conservative (uses == true) and restore name.
				panicked := opaqueReferencesIdentity(func(*class_context.ClassContext) string {
					panic("boom")
				}, id)
				if !panicked || id.Name != "localVar" {
					errs <- "opaqueReferencesIdentity panic path broken"
					return
				}
				text, ok := renderValueForUseProbe(ref)
				if !ok || text != "localVar" {
					errs <- "renderValueForUseProbe returned unexpected result"
					return
				}
				panicVal := values.NewCustomValue(func(*class_context.ClassContext) string {
					panic("boom")
				}, func() types.JavaType { return types.NewJavaClass("java.lang.Object") })
				if _, ok := renderValueForUseProbe(panicVal); ok {
					errs <- "renderValueForUseProbe did not recover panic"
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
}
