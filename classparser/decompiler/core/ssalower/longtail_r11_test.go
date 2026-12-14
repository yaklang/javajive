package ssalower

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
)

func TestRegistryForOverwriteEpochHandlesSharedLocalsAndInfoOverwrite(t *testing.T) {
	intT := frametransfer.T(frametransfer.Int)
	uninitT := frametransfer.UninitAt(4)
	refT := frametransfer.RefOf("java/lang/String")

	p0 := ssabuild.Origin{Kind: ssabuild.OriginParam, Slot: 0}
	p1 := ssabuild.Origin{Kind: ssabuild.OriginParam, Slot: 1}
	s1 := ssabuild.Origin{Kind: ssabuild.OriginInstr, PC: 4}
	s2 := ssabuild.Origin{Kind: ssabuild.OriginInstr, PC: 8}

	// Shared locals backing slice across consecutive instructions while stack pushes new origins.
	sharedLocals := []frametransfer.Type{intT, uninitT}
	sharedOrigPrefix := []ssabuild.Origin{p0, p1}
	origWithS1 := append(append([]ssabuild.Origin(nil), sharedOrigPrefix...), s1)
	// Next instruction overwrites p1's ValueInfo from UninitNew -> Ref, which MUST bump overwriteEpoch.
	refinedLocals := []frametransfer.Type{intT, refT}
	origWithS2 := append(append([]ssabuild.Origin(nil), sharedOrigPrefix...), s2)

	fn := &ssabuild.Function{
		Blocks: []ssabuild.BlockFrame{
			{
				ID:        0,
				Reachable: true,
				In:        frametransfer.Frame{Locals: sharedLocals},
				InOrig:    sharedOrigPrefix,
				Out:       frametransfer.Frame{Locals: refinedLocals},
				OutOrig:   sharedOrigPrefix,
			},
		},
		Instructions: []ssabuild.InstructionValues{
			{
				PC:            0,
				Before:        frametransfer.Frame{Locals: sharedLocals, Stack: []frametransfer.Type{intT}},
				BeforeOrigins: origWithS1,
			},
			{
				PC:            4,
				Before:        frametransfer.Frame{Locals: sharedLocals, Stack: []frametransfer.Type{intT}},
				BeforeOrigins: origWithS1,
			},
			{
				PC:            8,
				Before:        frametransfer.Frame{Locals: refinedLocals, Stack: []frametransfer.Type{refT}},
				BeforeOrigins: origWithS2,
			},
		},
	}

	reg, err := registryForWithCounter(fn, nil)
	if err != nil {
		t.Fatal(err)
	}
	id1, err := reg.Origin(p1)
	if err != nil {
		t.Fatal(err)
	}
	info := reg.Info[id1]
	if info.Type.Kind != frametransfer.Ref || info.Type.Class != "java/lang/String" {
		t.Fatalf("expected overwritten p1 info to retain Ref(java/lang/String), got %+v", info.Type)
	}
	if _, err := reg.Origin(s1); err != nil {
		t.Fatalf("missing stack origin s1: %v", err)
	}
	if _, err := reg.Origin(s2); err != nil {
		t.Fatalf("missing stack origin s2: %v", err)
	}
}
