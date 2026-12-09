package input

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/internal/inputkind"
)

func TestCollectContainerEdgeFailures(t *testing.T) {
	noop := func(DEXSource) error { return nil }
	empty := buildAPK(t, nil)
	if _, err := visitAPKReader(bytesReaderAt(empty), int64(len(empty)), "", Options{}, false, noop); err == nil || !strings.Contains(err.Error(), "no classes*.dex entries") {
		t.Fatalf("empty APK error = %v", err)
	}
	notZIP := []byte("not a zip")
	if _, err := visitAPKReader(bytesReaderAt(notZIP), int64(len(notZIP)), "", Options{}, false, noop); err == nil {
		t.Fatal("visitAPKReader accepted a non-ZIP")
	}
	if err := visitAPKSReader(bytesReaderAt(empty), int64(len(empty)), inputkind.APKS, Options{}, noop); err == nil || !strings.Contains(err.Error(), "no nested .apk entries") {
		t.Fatalf("empty bundle error = %v", err)
	}
	if err := visitAPKSReader(bytesReaderAt(notZIP), int64(len(notZIP)), inputkind.APKS, Options{}, noop); err == nil {
		t.Fatal("visitAPKSReader accepted a non-ZIP")
	}

	nestedEmpty := buildAPK(t, []zipEntry{{name: "base.apk", data: empty}})
	if err := visitAPKSReader(bytesReaderAt(nestedEmpty), int64(len(nestedEmpty)), inputkind.APKS, Options{}, noop); err == nil || !strings.Contains(err.Error(), "no classes*.dex entries in nested APKs") {
		t.Fatalf("empty nested APK error = %v", err)
	}
	if err := visitAABReader(bytesReaderAt(empty), int64(len(empty)), Options{}, noop); err == nil || !strings.Contains(err.Error(), "no <module>/dex/classes*.dex entries") {
		t.Fatalf("empty AAB error = %v", err)
	}
	if err := visitAABReader(bytesReaderAt(notZIP), int64(len(notZIP)), Options{}, noop); err == nil {
		t.Fatal("visitAABReader accepted a non-ZIP")
	}
}

func TestParseApplicationPropagatesClassificationFailure(t *testing.T) {
	if _, _, err := ParseApplicationWithOptions([]byte("not an artifact"), "", Options{}); err == nil || !strings.Contains(err.Error(), "unsupported DEX input") {
		t.Fatalf("ParseApplicationWithOptions error = %v", err)
	}
}
