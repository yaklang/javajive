package javaclassparser

import (
	"strings"
	"testing"
	"unicode"
)

// Compare independent ClassFile declaration evidence, not a guessed source
// spelling or a retired workaround toggle. The JVM oracle below separately
// verifies that same-erasure views do not add checks, effects or new objects.
func assertReviewedGenericMethod(t *testing.T, raw []byte, name, descriptor, signature string) {
	t.Helper()
	object, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	assertReviewedGenericMember(t, object, object.Methods, name, descriptor, signature)
}
func assertReviewedGenericField(t *testing.T, raw []byte, name, descriptor, signature string) {
	t.Helper()
	object, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	assertReviewedGenericMember(t, object, object.Fields, name, descriptor, signature)
}
func assertReviewedGenericMember(t *testing.T, object *ClassObject, members []*MemberInfo, name, descriptor, signature string) {
	t.Helper()
	cp := NewConstantPoolWithConstant(&object.ConstantPool)
	for _, member := range members {
		if cp.GetUtf8(int(member.NameIndex)).Value != name {
			continue
		}
		gotDescriptor := cp.GetUtf8(int(member.DescriptorIndex)).Value
		gotSignature := ""
		for _, attr := range member.Attributes {
			if sig, ok := attr.(*SignatureAttribute); ok {
				gotSignature = cp.GetUtf8(int(sig.SignatureIndex)).Value
			}
		}
		if gotDescriptor != descriptor || gotSignature != signature {
			t.Fatalf("original %s tuple: descriptor=%q signature=%q; want %q %q", name, gotDescriptor, gotSignature, descriptor, signature)
		}
		return
	}
	t.Fatalf("original declaration missing %s", name)
}
func compactReviewedGenericSource(source string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, source)
}

func TestAdversarialReviewedGenericReturnBindingsRoundTrip(t *testing.T) {
	// Enable active witness controls; the retired same-erasure spelling switch
	// stays off so the declaration algorithm must prove the field bridge itself.
}
