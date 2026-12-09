package classfilebuilder

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestConstantPoolFastPathsAndModifiedUTF8Parity(t *testing.T) {
	samples := []string{
		"",
		"java/lang/Object",
		"(Ljava/lang/String;I)V",
		"embedded\x00nul",
		"latin1-\u00e9-\u00ff",
		"cjk-\u4e2d\u6587",
		"emoji-\U0001F600-end",
		"invalid-\xff-bytes",
	}
	p := newConstantPool()
	for _, s := range samples {
		refBytes := modifiedUTF8(utf16.Encode([]rune(s)))
		if gotLen := modifiedUTF8StringLen(s); gotLen != len(refBytes) {
			t.Fatalf("modifiedUTF8StringLen(%q) = %d, want %d", s, gotLen, len(refBytes))
		}
		idx1, err := p.UTF8(s)
		if err != nil {
			t.Fatalf("UTF8(%q) failed: %v", s, err)
		}
		idx2, err := p.UTF8(s)
		if err != nil || idx2 != idx1 {
			t.Fatalf("UTF8(%q) dedup mismatch: %d vs %d (%v)", s, idx1, idx2, err)
		}
		entry, err := p.entry(idx1)
		if err != nil || !bytes.Equal([]byte(entry.text), refBytes) {
			t.Fatalf("UTF8(%q) bytes mismatch: got %x want %x", s, entry.text, refBytes)
		}
		// UTF16 path must deduplicate with the exact same CONSTANT_Utf8 index.
		idx3, err := p.UTF16(utf16.Encode([]rune(s)))
		if err != nil || idx3 != idx1 {
			t.Fatalf("UTF16(%q) index = %d, want %d (err=%v)", s, idx3, idx1, err)
		}
	}

	// Verify typed ref/num maps deduplicate cleanly across all constant kinds.
	c1, err := p.Class("pkg/Demo")
	if err != nil {
		t.Fatal(err)
	}
	c2, err := p.Class("pkg/Demo")
	if err != nil || c1 != c2 {
		t.Fatalf("Class dedup failed: %d vs %d (%v)", c1, c2, err)
	}
	m1, err := p.Methodref("pkg/Demo", "run", "(I)V")
	if err != nil {
		t.Fatal(err)
	}
	m2, err := p.Methodref("pkg/Demo", "run", "(I)V")
	if err != nil || m1 != m2 {
		t.Fatalf("Methodref dedup failed: %d vs %d (%v)", m1, m2, err)
	}
	i1, err := p.Integer(42)
	if err != nil {
		t.Fatal(err)
	}
	i2, err := p.Integer(42)
	if err != nil || i1 != i2 {
		t.Fatalf("Integer dedup failed: %d vs %d (%v)", i1, i2, err)
	}
	l1, err := p.Long(1 << 40)
	if err != nil {
		t.Fatal(err)
	}
	l2, err := p.Long(1 << 40)
	if err != nil || l1 != l2 {
		t.Fatalf("Long dedup failed: %d vs %d (%v)", l1, l2, err)
	}
	d1, err := p.Double(math.Float64bits(3.14159))
	if err != nil {
		t.Fatal(err)
	}
	d2, err := p.Double(math.Float64bits(3.14159))
	if err != nil || d1 != d2 {
		t.Fatalf("Double dedup failed: %d vs %d (%v)", d1, d2, err)
	}
	// Oversized ASCII string rejected without allocating UTF-16 buffers.
	huge := strings.Repeat("a", math.MaxUint16+1)
	if err := validateUTF8Constant(huge, "test"); err == nil {
		t.Fatal("expected validateUTF8Constant to reject >65535 byte string")
	}
	if _, err := p.UTF8(huge); err == nil {
		t.Fatal("expected UTF8 to reject >65535 byte string")
	}
}
