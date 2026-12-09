// Package input loads raw DEX files, multidex APK archives, Android split
// bundles (APKS/XAPK/APKM), and Android App Bundles (AAB).
package input

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"math"
	"regexp"

	"github.com/yaklang/javajive/dex2jar/model"
	"github.com/yaklang/javajive/dex2jar/report"
	"github.com/yaklang/javajive/internal/dexparser"
)

const (
	DefaultMaxDEXSize      int64 = 256 << 20
	DefaultMaxAPKSize      int64 = 512 << 20
	DefaultMaxTotalDEXSize int64 = 512 << 20
	DefaultMaxTotalAPKSize int64 = 2 << 30
	DefaultMaxDEXFiles           = 128
	DefaultMaxNestedAPKs         = 512
)

var dexEntryPattern = regexp.MustCompile(`^classes([0-9]*)\.dex$`)

// Options controls bounded input reads. Non-positive values use the defaults.
type Options struct {
	MaxDEXSize      int64
	MaxAPKSize      int64
	MaxTotalDEXSize int64
	// MaxTotalAPKSize bounds the sum of nested APK sizes in APKS/XAPK/APKM
	// containers. Non-positive values use DefaultMaxTotalAPKSize.
	MaxTotalAPKSize int64
	MaxDEXFiles     int
	// MaxNestedAPKs bounds the number of nested APK entries in a split bundle.
	// Non-positive values use DefaultMaxNestedAPKs.
	MaxNestedAPKs int
	// TolerateSignatureMismatch accepts a DEX whose Adler-32 checksum matches
	// even if its SHA-1 signature was left stale by anti-tamper or repackers.
	TolerateSignatureMismatch bool
	// TolerateOrphanAnnotationDefault drops a default attribute when its annotation method is
	// absent.
	TolerateOrphanAnnotationDefault bool
	// TolerateCorruptDEXEntries skips corrupt or duplicate sibling DEX entries
	// in multi-DEX containers when at least one valid DEX file can be parsed.
	TolerateCorruptDEXEntries bool
}

func ParseDEX(data []byte, entry string) (*model.File, error) {
	return ParseDEXWithOptions(data, entry, Options{})
}

func ParseDEXWithOptions(data []byte, entry string, options Options) (*model.File, error) {
	limit := options.maxDEXSize()
	if int64(len(data)) > limit {
		return nil, report.New(entry, "", "", 0, "input", fmt.Errorf("DEX size %d exceeds limit %d", len(data), limit))
	}
	return dexparser.ParseWithOptions(data, entry, dexparser.ParseOptions{
		TolerateSignatureMismatch:       options.TolerateSignatureMismatch,
		TolerateOrphanAnnotationDefault: options.TolerateOrphanAnnotationDefault,
	})
}

func ParseDEXContainer(data []byte, entry string) ([]*model.File, error) {
	return ParseDEXContainerWithOptions(data, entry, Options{})
}

func ParseDEXContainerWithOptions(data []byte, entry string, options Options) ([]*model.File, error) {
	limit := options.maxDEXSize()
	if int64(len(data)) > limit {
		return nil, report.New(entry, "", "", 0, "input", fmt.Errorf("DEX size %d exceeds limit %d", len(data), limit))
	}
	return dexparser.ParseContainerWithOptions(data, entry, dexparser.ParseOptions{
		TolerateSignatureMismatch:       options.TolerateSignatureMismatch,
		TolerateOrphanAnnotationDefault: options.TolerateOrphanAnnotationDefault,
	})
}

func ParseAPK(data []byte) (*model.Application, error) {
	return ParseAPKWithOptions(data, Options{})
}

func ParseAPKWithOptions(data []byte, options Options) (*model.Application, error) {
	builder := newDEXAppBuilder(options, true)
	if _, err := visitAPKReader(bytesReaderAt(data), int64(len(data)), "", options, false, builder.addSource); err != nil {
		return nil, err
	}
	return builder.finish()
}

func readZipEntry(file *zip.File, limit int64) ([]byte, error) {
	if file.UncompressedSize64 > uint64(limit) || file.UncompressedSize64 > uint64(math.MaxInt) {
		return nil, fmt.Errorf("decompressed data exceeds limit %d", limit)
	}
	reader, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	var buf bytes.Buffer
	// Pre-size exact uncompressed size plus bytes.MinRead so Buffer.ReadFrom
	// finishes its trailing EOF probe without triggering a 2x buffer doubling.
	if want := int(file.UncompressedSize64); want > 0 && (want <= 32<<20 || (file.CompressedSize64 > 0 && uint64(want) <= file.CompressedSize64*16)) {
		buf.Grow(want + bytes.MinRead)
	}
	if _, err := buf.ReadFrom(io.LimitReader(reader, limit+1)); err != nil {
		return nil, err
	}
	data := buf.Bytes()
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("decompressed data exceeds limit %d", limit)
	}
	if uint64(len(data)) != file.UncompressedSize64 {
		return nil, fmt.Errorf("uncompressed size mismatch: header=%d actual=%d", file.UncompressedSize64, len(data))
	}
	return data, nil
}

func (o Options) maxDEXSize() int64 {
	if o.MaxDEXSize <= 0 {
		return DefaultMaxDEXSize
	}
	return o.MaxDEXSize
}

func (o Options) maxAPKSize() int64 {
	if o.MaxAPKSize <= 0 {
		return DefaultMaxAPKSize
	}
	return o.MaxAPKSize
}

func (o Options) maxTotalDEXSize() int64 {
	if o.MaxTotalDEXSize <= 0 {
		return DefaultMaxTotalDEXSize
	}
	return o.MaxTotalDEXSize
}

func (o Options) maxTotalAPKSize() int64 {
	if o.MaxTotalAPKSize <= 0 {
		return DefaultMaxTotalAPKSize
	}
	return o.MaxTotalAPKSize
}

func (o Options) maxDEXFiles() int {
	if o.MaxDEXFiles <= 0 {
		return DefaultMaxDEXFiles
	}
	return o.MaxDEXFiles
}

func (o Options) maxNestedAPKs() int {
	if o.MaxNestedAPKs <= 0 {
		return DefaultMaxNestedAPKs
	}
	return o.MaxNestedAPKs
}
