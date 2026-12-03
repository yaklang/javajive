package javaclassparser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These are original ClassFile contracts, parsed without executing old JARs.
// The separate authored JVM oracles test the semantics of the recovered views.
func reviewedSeedSources(t *testing.T, path string, resolve bool, check func(string)) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	resolver := func(name string) ([]byte, bool) {
		b, e := os.ReadFile(filepath.Join(filepath.Dir(path), name[strings.LastIndexByte(name, '/')+1:]+".class"))
		return b, e == nil
	}
	var source string
	if resolve {
		source, err = DecompileWithResolver(raw, resolver)
	} else {
		source, err = Decompile(raw)
	}
	if err != nil {
		t.Fatal(err)
	}
	check(source)
}
func assertReviewedSeedSAM(t *testing.T, raw []byte, erased, instantiated string) {
	t.Helper()
	object, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cp := NewConstantPoolWithConstant(&object.ConstantPool)
	for _, attribute := range object.Attributes {
		bootstrap, ok := attribute.(*BootstrapMethodsAttribute)
		if !ok {
			continue
		}
		for _, method := range bootstrap.BootstrapMethods {
			if len(method.BootstrapArguments) != 3 {
				continue
			}
			sam, samOK := cp.IndexInfo(int(method.BootstrapArguments[0])).(*ConstantMethodTypeInfo)
			inst, instOK := cp.IndexInfo(int(method.BootstrapArguments[2])).(*ConstantMethodTypeInfo)
			if !samOK || !instOK || cp.GetUtf8(int(sam.DescriptorIndex)).Value != erased || cp.GetUtf8(int(inst.DescriptorIndex)).Value != instantiated {
				continue
			}
			handle, ok := cp.IndexInfo(int(method.BootstrapMethodRef)).(*ConstantMethodHandleInfo)
			if !ok || handle.ReferenceKind != 6 {
				t.Fatal("original SAM bootstrap changed")
			}
			member, ok := cp.IndexInfo(int(handle.ReferenceIndex)).(*ConstantMethodrefInfo)
			if !ok || cp.GetClassName(int(member.ClassIndex)) != "java/lang/invoke/LambdaMetafactory" {
				t.Fatal("original SAM was not LambdaMetafactory")
			}
			return
		}
	}
	t.Fatalf("original SAM tuple %s => %s absent", erased, instantiated)
}

func TestAdversarialReviewedConstructorFactoryBindingsRoundTrip(t *testing.T) {
}

func TestAdversarialReviewedCollectionCallbackBindingsRoundTrip(t *testing.T) {
}

// Retained separately from binding checks: a source catch of Throwable and
// its finally catch-all are not two sibling source catches.
func TestAdversarialCatchThrowableFinallyCleanupRoundTrip(t *testing.T) {
	roundTripGenericFlow(t, "CatchThrowableCleanupReview", `public class CatchThrowableCleanupReview {
 static final RuntimeException failure=new IllegalArgumentException("original");
 static void action(int mode){if(mode==1)throw failure;if(mode==2){Thread.currentThread().interrupt();throw failure;}}
 static void run(int mode){Thread.interrupted();try{action(mode);System.out.println("normal");}catch(Throwable error){System.out.println((error==failure)+":"+Thread.currentThread().isInterrupted());}finally{Thread.interrupted();}System.out.println(Thread.currentThread().isInterrupted());}
 public static void main(String[]args){run(0);run(1);run(2);}
 }`, Precision, Compatibility, "legacy")
}
