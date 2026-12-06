package lower

import (
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
	"github.com/yaklang/javajive/dex2jar/model"
)

func TestStackMapThrowableProvenanceAndAndroidExceptions(t *testing.T) {
	lowerer := &methodLowerer{hierarchy: map[string]*model.Class{}}

	if got := lowerer.commonVerifyClass("android/accounts/AccountsException", "java/io/IOException"); got != "java/lang/Exception" {
		t.Fatalf("LCA(AccountsException, IOException) = %q, want java/lang/Exception", got)
	}
	if got := lowerer.commonVerifyClass("android/accounts/AuthenticatorException", "android/accounts/OperationCanceledException"); got != "android/accounts/AccountsException" {
		t.Fatalf("LCA(AuthenticatorException, OperationCanceledException) = %q, want android/accounts/AccountsException", got)
	}
	if !lowerer.isProvablyThrowable("android/hardware/camera2/CameraAccessException") {
		t.Fatal("expected android/hardware/camera2/CameraAccessException to be provably throwable")
	}

	// Joining two unknown external exception classes that both carry catch/throwable
	// provenance must stay assignable to java/lang/Throwable instead of widening to Object.
	frameA := slotFrame{
		{vt: classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: "ext/CustomFaultA"}, throwable: true},
	}
	frameB := slotFrame{
		{vt: classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: "ext/CustomFaultB"}, throwable: true},
	}
	joined, changed := lowerer.joinSlotFrames(frameA, true, frameB)
	if !changed {
		t.Fatal("expected frame join to report change")
	}
	if joined[0].vt.Tag != classfilebuilder.VerifyObject || joined[0].vt.Class != "java/lang/Throwable" || !joined[0].throwable {
		t.Fatalf("joined throwable slot = %+v, want java/lang/Throwable with throwable=true", joined[0])
	}

	// Ordinary non-throwable external classes must still join to java/lang/Object.
	plainA := slotFrame{
		{vt: classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: "ext/Alpha"}},
	}
	plainB := slotFrame{
		{vt: classfilebuilder.VerificationType{Tag: classfilebuilder.VerifyObject, Class: "ext/Beta"}},
	}
	plainJoined, _ := lowerer.joinSlotFrames(plainA, true, plainB)
	if plainJoined[0].vt.Class != "java/lang/Object" || plainJoined[0].throwable {
		t.Fatalf("joined non-throwable slot = %+v, want java/lang/Object with throwable=false", plainJoined[0])
	}
}
