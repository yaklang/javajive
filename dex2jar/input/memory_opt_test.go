package input

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yaklang/javajive/internal/inputkind"
)

func TestParseApplicationReaderAtParityAndBounds(t *testing.T) {
	dex1 := buildDEX(t, "Lexample/StreamA;")
	dex2 := buildDEX(t, "Lexample/StreamB;")
	apk := buildAPK(t, []zipEntry{{name: "classes.dex", data: dex1}, {name: "classes2.dex", data: dex2}})
	apks := buildAPK(t, []zipEntry{
		{name: "splits/base.apk", data: buildAPK(t, []zipEntry{{name: "classes.dex", data: dex1}})},
		{name: "splits/feat.apk", data: buildAPK(t, []zipEntry{{name: "classes.dex", data: dex1}, {name: "classes2.dex", data: dex2}})},
	})
	aab := buildAPK(t, []zipEntry{
		{name: "base/dex/classes.dex", data: dex1},
		{name: "feature/dex/classes.dex", data: dex2},
	})

	dir := t.TempDir()
	for _, tc := range []struct {
		name string
		raw  []byte
		want inputkind.Kind
	}{
		{"raw.dex", dex1, inputkind.DEX},
		{"app.apk", apk, inputkind.APK},
		{"bundle.apks", apks, inputkind.APKS},
		{"app.aab", aab, inputkind.AAB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name)
			if err := os.WriteFile(path, tc.raw, 0o644); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				t.Fatal(err)
			}
			fromFile, kindFile, err := ParseApplicationReaderAtWithOptions(f, info.Size(), tc.name, Options{})
			if err != nil {
				t.Fatalf("ParseApplicationReaderAtWithOptions: %v", err)
			}
			fromBytes, kindBytes, err := ParseApplicationWithOptions(tc.raw, tc.name, Options{})
			if err != nil {
				t.Fatalf("ParseApplicationWithOptions: %v", err)
			}
			if kindFile != tc.want || kindBytes != tc.want {
				t.Fatalf("kinds = (%s, %s), want %s", kindFile, kindBytes, tc.want)
			}
			if !reflect.DeepEqual(fromFile, fromBytes) {
				t.Fatalf("ReaderAt and byte parse diverged for %s", tc.name)
			}
		})
	}

	// Exercise bounds errors across streaming DEX/APKS/AAB/dexAppBuilder paths.
	if _, _, err := ParseApplicationReaderAtWithOptions(bytes.NewReader(dex1), int64(len(dex1)), "raw.dex", Options{MaxDEXSize: 8}); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("raw DEX size limit err = %v", err)
	}
	if _, _, err := ParseApplicationReaderAtWithOptions(bytes.NewReader(apks), int64(len(apks)), "bundle.apks", Options{MaxAPKSize: 8}); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("APKS size limit err = %v", err)
	}
	if _, _, err := ParseApplicationReaderAtWithOptions(bytes.NewReader(aab), int64(len(aab)), "app.aab", Options{MaxAPKSize: 8}); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("AAB size limit err = %v", err)
	}
	if _, _, err := ParseApplicationReaderAtWithOptions(bytes.NewReader(aab), int64(len(aab)), "app.aab", Options{MaxDEXFiles: 1}); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("AAB maxDEXFiles err = %v", err)
	}
	if _, _, err := ParseApplicationReaderAtWithOptions(bytes.NewReader(aab), int64(len(aab)), "app.aab", Options{MaxDEXSize: 8}); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("AAB maxDEXSize err = %v", err)
	}
	if _, _, err := ParseApplicationReaderAtWithOptions(bytes.NewReader(aab), int64(len(aab)), "app.aab", Options{MaxTotalDEXSize: int64(len(dex1))}); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("AAB maxTotalDEXSize err = %v", err)
	}
	if _, _, err := ParseApplicationReaderAtWithOptions(bytes.NewReader(apks), int64(len(apks)), "bundle.apks", Options{MaxTotalDEXSize: int64(len(dex1))}); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("APKS maxTotalDEXSize err = %v", err)
	}
	b := newDEXAppBuilder(Options{MaxDEXSize: 8}, true)
	if err := b.addSource(DEXSource{Entry: "classes.dex", Data: dex1}); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("dexAppBuilder maxDEXSize err = %v", err)
	}
	b2 := newDEXAppBuilder(Options{MaxTotalDEXSize: int64(len(dex1))}, true)
	if err := b2.addSource(DEXSource{Entry: "classes.dex", Data: dex1}); err != nil {
		t.Fatalf("dexAppBuilder first source: %v", err)
	}
	if err := b2.addSource(DEXSource{Entry: "classes2.dex", Data: dex2}); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("dexAppBuilder maxTotalDEXSize err = %v", err)
	}
	b3 := newDEXAppBuilder(Options{MaxDEXFiles: 1}, true)
	if err := b3.addSource(DEXSource{Entry: "classes.dex", Data: dex1}); err != nil {
		t.Fatalf("dexAppBuilder first source: %v", err)
	}
	if err := b3.addSource(DEXSource{Entry: "classes2.dex", Data: dex2}); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("dexAppBuilder maxDEXFiles err = %v", err)
	}
}
