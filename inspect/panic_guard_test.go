package inspect

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAnalyzeCorruptAndEdgeInputsNeverPanic(t *testing.T) {
	samples := []struct {
		name string
		data []byte
	}{
		{"empty.bin", nil},
		{"truncated.jmod", []byte("JM\x01\x00")},
		{"corrupt.jmod", []byte("JM\x01\x00not-a-zip")},
		{"corrupt.jimage", []byte{0xda, 0xda, 0xfe, 0xca, 0, 0, 0, 0}},
		{"corrupt.dex", []byte("dex\n039\x00truncated")},
		{"corrupt.apk", []byte("PK\x03\x04corrupt")},
		{"class.class", []byte{0xca, 0xfe, 0xba, 0xbe, 0, 0, 0, 52}},
	}
	for _, tc := range samples {
		rep := AnalyzeWithOptions(tc.data, tc.name, Options{Disassembly: false})
		if rep.SchemaVersion != 1 {
			t.Fatalf("%s: schema_version = %d, want 1", tc.name, rep.SchemaVersion)
		}
		if rep.Status == StatusComplete {
			t.Fatalf("%s: expected non-complete status for malformed/unsupported input, got complete", tc.name)
		}
	}

	// Missing file returns error and StatusFailed cleanly.
	missing := filepath.Join(t.TempDir(), "does-not-exist.apk")
	rep, err := AnalyzeFileWithOptions(missing, Options{Disassembly: false})
	if err == nil || rep.Status != StatusFailed {
		t.Fatalf("missing file: err=%v status=%q", err, rep.Status)
	}

	// Regular corrupt file returns nil error + failed/unsupported report.
	badFile := filepath.Join(t.TempDir(), "bad.apk")
	if err := os.WriteFile(badFile, []byte("PK\x03\x04bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err = AnalyzeFileWithOptions(badFile, Options{Disassembly: false})
	if err != nil || rep.Status != StatusFailed {
		t.Fatalf("bad.apk: err=%v status=%q", err, rep.Status)
	}
}
