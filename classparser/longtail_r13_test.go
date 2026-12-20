package javaclassparser

import (
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

// TestErasedBridgeSyntheticMethodTypeAnnotationPaths verifies that
// validateTypeAnnotationPaths skips target-type shape checks for erased
// ACC_BRIDGE/ACC_SYNTHETIC methods that lack a generic Signature attribute
// (where compilers copy generic TYPE_USE TYPE_ARGUMENT/WILDCARD paths onto the
// erased bridge descriptor), while continuing to reject invalid type_path steps
// on non-bridge methods and on bridge methods that do carry a Signature.
func TestErasedBridgeSyntheticMethodTypeAnnotationPaths(t *testing.T) {
	makeObj := func(flags uint16, withSig bool) *ClassObject {
		t.Helper()
		cb := classfilebuilder.NewClass("example/BridgeAnno", "java/lang/Object", 0x0021)
		cb.AddMethod(flags, "apply", "(Ljava/lang/Object;)Ljava/lang/Object;").
			Code().
			Load(classfilebuilder.RefLocal, 1).
			Emit(classfilebuilder.ARETURN)
		raw, err := cb.Bytes()
		if err != nil {
			t.Fatalf("Bytes: %v", err)
		}
		obj, err := Parse(raw)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		m := obj.Methods[0]
		if withSig {
			sigIdx := uint16(len(obj.ConstantPool) + 1)
			obj.ConstantPool = append(obj.ConstantPool, &ConstantUtf8Info{Value: "(Ljava/lang/Object;)Ljava/lang/Object;"})
			m.Attributes = append(m.Attributes, &SignatureAttribute{SignatureIndex: sigIdx})
		}
		m.Attributes = append(m.Attributes, &TypeAnnotationsAttribute{
			Name: "RuntimeVisibleTypeAnnotations",
			Annotations: []*TypeAnnotation{
				{
					TargetType:           0x16, // method formal parameter
					FormalParameterIndex: 0,
					TypePath: []TypePathEntry{
						{Kind: 3, ArgumentIndex: 0}, // TYPE_ARGUMENT[0]
						{Kind: 2, ArgumentIndex: 0}, // WILDCARD_BOUND
					},
					Annotation: &AnnotationAttribute{TypeName: "Lexample/Nullable;"},
				},
			},
		})
		return obj
	}

	// 1. Erased ACC_BRIDGE | ACC_SYNTHETIC without Signature: accepted.
	if err := validateTypeAnnotationPaths(makeObj(0x0001|0x0040|0x1000, false)); err != nil {
		t.Fatalf("erased bridge synthetic method unexpectedly rejected: %v", err)
	}
	// 2. Erased ACC_SYNTHETIC without Signature: accepted.
	if err := validateTypeAnnotationPaths(makeObj(0x0001|0x1000, false)); err != nil {
		t.Fatalf("erased synthetic method unexpectedly rejected: %v", err)
	}
	// 3. Ordinary non-bridge, non-synthetic method with invalid TYPE_ARGUMENT path on Object: must fail.
	if err := validateTypeAnnotationPaths(makeObj(0x0001, false)); err == nil {
		t.Fatal("non-bridge method with invalid TYPE_ARGUMENT path on raw Object must fail validation")
	}
	// 4. Bridge method WITH Signature attribute: still validated strictly against its signature.
	if err := validateTypeAnnotationPaths(makeObj(0x0001|0x0040|0x1000, true)); err == nil {
		t.Fatal("bridge method carrying a Signature with invalid TYPE_ARGUMENT path must fail validation")
	}
}

// TestParseResolvedNamedReusesCachedArchiveClass verifies that
// parseResolvedNamed hits the JarFS raw-pointer cache by internal name without
// re-parsing or re-hashing, and safely falls back to parsing when given a
// different byte slice.
func TestParseResolvedNamedReusesCachedArchiveClass(t *testing.T) {
	cb := classfilebuilder.NewClass("example/CacheTarget", "java/lang/Object", 0x0021)
	cb.AddMethod(0x0001, "ping", "()V").Code().Emit(classfilebuilder.RETURN)
	raw, err := cb.Bytes()
	if err != nil {
		t.Fatalf("Bytes: %v", err)
	}
	origObj, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	z := &JarFS{}
	z.storeCachedArchiveClass("example/CacheTarget", origObj, raw, len(raw))
	dumper := &ClassObjectDumper{parsedJar: z}

	got, err := dumper.parseResolvedNamed("example/CacheTarget", raw)
	if err != nil {
		t.Fatalf("parseResolvedNamed(cached): %v", err)
	}
	if got != origObj {
		t.Fatalf("expected cached *ClassObject pointer reuse, got different instance")
	}

	// Copy bytes into a fresh slice to verify hash-cache/fallback path still returns a valid ClassObject.
	copied := append([]byte(nil), raw...)
	gotCopy, err := dumper.parseResolvedNamed("example/CacheTarget", copied)
	if err != nil {
		t.Fatalf("parseResolvedNamed(copied): %v", err)
	}
	if gotCopy == nil || gotCopy.GetClassName() != "example/CacheTarget" {
		t.Fatalf("unexpected fallback ClassObject: %v", gotCopy)
	}
}
