package jarwar

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestWave4SafeJoinWithCacheConfinement(t *testing.T) {
	root := t.TempDir()
	pkgDir := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var verified sync.Map
	// First call populates verified ancestor after full walk.
	p1, err := safeJoinWithCache(root, "a/b/One.java", &verified)
	if err != nil {
		t.Fatalf("first safeJoinWithCache failed: %v", err)
	}
	verified.Store(filepath.Dir(p1), struct{}{})

	// Second call hits fast path for same verified parent dir.
	p2, err := safeJoinWithCache(root, "a/b/Two.java", &verified)
	if err != nil {
		t.Fatalf("cached safeJoinWithCache failed: %v", err)
	}
	if filepath.Dir(p2) != filepath.Dir(p1) {
		t.Fatalf("unexpected cached path %q vs %q", p2, p1)
	}

	// Escape attempts and NUL bytes must still be rejected even with populated cache.
	if _, err := safeJoinWithCache(root, "a/b/../../../escape.java", &verified); err == nil {
		t.Fatal("expected traversal path to be rejected")
	}
	if _, err := safeJoinWithCache(root, "a/b/bad\x00.java", &verified); err == nil {
		t.Fatal("expected NUL path to be rejected")
	}
}
