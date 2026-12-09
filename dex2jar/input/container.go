package input

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/yaklang/javajive/dex2jar/model"
	"github.com/yaklang/javajive/dex2jar/report"
	"github.com/yaklang/javajive/internal/inputkind"
)

// DEXSource is one DEX file discovered in a raw DEX, APK, APKS/XAPK/APKM
// bundle, or Android App Bundle (AAB).
type DEXSource struct {
	Entry         string
	MultidexIndex int
	Canonical     bool
	Data          []byte
}

func bytesReaderAt(data []byte) io.ReaderAt {
	return bytes.NewReader(data)
}

// ParseApplicationWithOptions classifies data and parses every DEX file it
// contains. Identical classes repeated across split APKs or AAB modules are
// collapsed; conflicting definitions are rejected.
func ParseApplicationWithOptions(data []byte, name string, options Options) (*model.Application, inputkind.Kind, error) {
	return ParseApplicationReaderAtWithOptions(bytes.NewReader(data), int64(len(data)), name, options)
}

// ParseApplicationReaderAtWithOptions classifies an io.ReaderAt (such as an
// *os.File) and streams each embedded DEX file directly through the parser one
// at a time without loading the full archive into memory.
func ParseApplicationReaderAtWithOptions(r io.ReaderAt, size int64, name string, options Options) (*model.Application, inputkind.Kind, error) {
	kind, err := inputkind.DetectReaderAt(r, size, name)
	if err != nil {
		return nil, kind, report.New(name, "", "", -1, "input", err)
	}
	builder := newDEXAppBuilder(options, kind == inputkind.APK)
	if err := visitDEXSourcesReaderAt(r, size, name, kind, options, builder.addSource); err != nil {
		return nil, kind, err
	}
	app, err := builder.finish()
	return app, kind, err
}

// CollectDEXSources classifies data and returns every DEX file it contains
// without parsing the DEX payloads.
func CollectDEXSources(data []byte, name string, options Options) ([]DEXSource, inputkind.Kind, error) {
	kind := inputkind.DetectBytes(data, name)
	var sources []DEXSource
	err := visitDEXSourcesReaderAt(bytes.NewReader(data), int64(len(data)), name, kind, options, func(source DEXSource) error {
		sources = append(sources, source)
		return nil
	})
	if err != nil {
		return nil, kind, err
	}
	return sources, kind, nil
}

func visitDEXSourcesReaderAt(r io.ReaderAt, size int64, name string, kind inputkind.Kind, options Options, visit func(DEXSource) error) error {
	switch kind {
	case inputkind.DEX:
		if size > options.maxDEXSize() {
			return report.New("classes.dex", "", "", 0, "input", fmt.Errorf("DEX size %d exceeds limit %d", size, options.maxDEXSize()))
		}
		raw := make([]byte, int(size))
		if size > 0 {
			if _, err := io.ReadFull(io.NewSectionReader(r, 0, size), raw); err != nil {
				return report.New("classes.dex", "", "", 0, "input", err)
			}
		}
		return visit(DEXSource{Entry: "classes.dex", MultidexIndex: 1, Canonical: false, Data: raw})
	case inputkind.APK:
		_, err := visitAPKReader(r, size, "", options, false, visit)
		return err
	case inputkind.APKS, inputkind.XAPK, inputkind.APKM:
		return visitAPKSReader(r, size, kind, options, visit)
	case inputkind.AAB:
		return visitAABReader(r, size, options, visit)
	default:
		return report.New(name, "", "", -1, "input", fmt.Errorf("unsupported DEX input: detected %s", kind))
	}
}

func visitAPKReader(r io.ReaderAt, size int64, prefix string, options Options, allowEmpty bool, visit func(DEXSource) error) (int, error) {
	if size > options.maxAPKSize() {
		return 0, report.New(prefix, "", "", -1, "APK", fmt.Errorf("archive size %d exceeds limit %d", size, options.maxAPKSize()))
	}
	reader, err := zip.NewReader(r, size)
	if err != nil {
		return 0, report.New(prefix, "", "", -1, "APK", err)
	}
	type entry struct {
		index int
		file  *zip.File
	}
	entries := make([]entry, 0)
	seenIndex := make(map[int]string)
	for _, file := range reader.File {
		index, canonical, indexErr := dexEntryIndex(file.Name)
		if indexErr != nil {
			return 0, report.New(qualifiedEntry(prefix, file.Name), "", "", -1, "APK entry", indexErr)
		}
		if !canonical {
			continue
		}
		if previous, exists := seenIndex[index]; exists {
			return 0, report.New(qualifiedEntry(prefix, file.Name), "", "", -1, "APK entry", fmt.Errorf("duplicate multidex index %d also used by %q", index, previous))
		}
		seenIndex[index] = file.Name
		entries = append(entries, entry{index: index, file: file})
	}
	if len(entries) == 0 {
		if allowEmpty {
			return 0, nil
		}
		return 0, report.New(prefix, "", "", -1, "APK", errors.New("no classes*.dex entries"))
	}
	if len(entries) > options.maxDEXFiles() {
		return 0, report.New(prefix, "", "", -1, "APK", fmt.Errorf("DEX file count %d exceeds limit %d", len(entries), options.maxDEXFiles()))
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].index < entries[j].index })
	var totalDEXSize uint64
	for _, item := range entries {
		if item.file.UncompressedSize64 > uint64(options.maxDEXSize()) || item.file.UncompressedSize64 > uint64(math.MaxInt) {
			return 0, report.New(qualifiedEntry(prefix, item.file.Name), "", "", -1, "APK entry", fmt.Errorf("uncompressed size %d exceeds limit", item.file.UncompressedSize64))
		}
		if item.file.UncompressedSize64 > uint64(options.maxTotalDEXSize())-totalDEXSize {
			return 0, report.New(qualifiedEntry(prefix, item.file.Name), "", "", -1, "APK entry", fmt.Errorf("total DEX size exceeds limit %d", options.maxTotalDEXSize()))
		}
		totalDEXSize += item.file.UncompressedSize64
		contents, readErr := readZipEntry(item.file, options.maxDEXSize())
		if readErr != nil {
			return 0, report.New(qualifiedEntry(prefix, item.file.Name), "", "", -1, "APK entry", readErr)
		}
		if err := visit(DEXSource{
			Entry:         qualifiedEntry(prefix, item.file.Name),
			MultidexIndex: item.index,
			Canonical:     true,
			Data:          contents,
		}); err != nil {
			return 0, err
		}
	}
	return len(entries), nil
}

func visitAPKSReader(r io.ReaderAt, size int64, kind inputkind.Kind, options Options, visit func(DEXSource) error) error {
	if size > options.maxAPKSize() {
		return report.New("", "", "", -1, string(kind), fmt.Errorf("container size %d exceeds limit %d", size, options.maxAPKSize()))
	}
	reader, err := zip.NewReader(r, size)
	if err != nil {
		return report.New("", "", "", -1, string(kind), err)
	}
	nested := make([]*zip.File, 0)
	hasUniversal := false
	for _, file := range reader.File {
		if file.FileInfo().IsDir() || !strings.HasSuffix(strings.ToLower(file.Name), ".apk") {
			continue
		}
		nested = append(nested, file)
		if strings.EqualFold(path.Base(file.Name), "universal.apk") {
			hasUniversal = true
		}
	}
	if len(nested) == 0 {
		return report.New("", "", "", -1, string(kind), errors.New("no nested .apk entries"))
	}
	if len(nested) > options.maxNestedAPKs() {
		return report.New("", "", "", -1, string(kind), fmt.Errorf("nested APK count %d exceeds limit %d", len(nested), options.maxNestedAPKs()))
	}
	sort.SliceStable(nested, func(i, j int) bool { return nested[i].Name < nested[j].Name })

	// bundletool's system mode emits one complete APK per device variant under
	// standalones/. They carry the same code, so translate a single variant.
	hasStandalone := false
	for _, file := range nested {
		if strings.HasPrefix(strings.ToLower(path.Clean(file.Name)), "standalones/") {
			hasStandalone = true
			break
		}
	}
	selectedStandalone := ""

	var totalAPKSize uint64
	var totalDEXSize uint64
	dexCount := 0
	for _, file := range nested {
		if hasUniversal && !strings.EqualFold(path.Base(file.Name), "universal.apk") {
			continue
		}
		if !hasUniversal && hasStandalone {
			if !strings.HasPrefix(strings.ToLower(path.Clean(file.Name)), "standalones/") {
				continue
			}
			if selectedStandalone == "" {
				selectedStandalone = file.Name
			}
			if file.Name != selectedStandalone {
				continue
			}
		}
		if file.UncompressedSize64 > uint64(options.maxAPKSize()) || file.UncompressedSize64 > uint64(math.MaxInt) {
			return report.New(file.Name, "", "", -1, string(kind)+" entry", fmt.Errorf("uncompressed APK size %d exceeds limit", file.UncompressedSize64))
		}
		if file.UncompressedSize64 > uint64(options.maxTotalAPKSize())-totalAPKSize {
			return report.New(file.Name, "", "", -1, string(kind)+" entry", fmt.Errorf("total nested APK size exceeds limit %d", options.maxTotalAPKSize()))
		}
		totalAPKSize += file.UncompressedSize64
		raw, readErr := readZipEntry(file, options.maxAPKSize())
		if readErr != nil {
			return report.New(file.Name, "", "", -1, string(kind)+" entry", readErr)
		}
		_, parseErr := visitAPKReader(bytes.NewReader(raw), int64(len(raw)), file.Name, options, true, func(source DEXSource) error {
			totalDEXSize += uint64(len(source.Data))
			if totalDEXSize > uint64(options.maxTotalDEXSize()) {
				return report.New(source.Entry, "", "", -1, string(kind)+" entry", fmt.Errorf("total DEX size exceeds limit %d", options.maxTotalDEXSize()))
			}
			dexCount++
			if dexCount > options.maxDEXFiles() {
				return report.New("", "", "", -1, string(kind), fmt.Errorf("DEX file count %d exceeds limit %d", dexCount, options.maxDEXFiles()))
			}
			return visit(source)
		})
		raw = nil
		if parseErr != nil {
			return parseErr
		}
	}
	if dexCount == 0 {
		return report.New("", "", "", -1, string(kind), errors.New("no classes*.dex entries in nested APKs"))
	}
	return nil
}

func visitAABReader(r io.ReaderAt, size int64, options Options, visit func(DEXSource) error) error {
	if size > options.maxAPKSize() {
		return report.New("", "", "", -1, "aab", fmt.Errorf("container size %d exceeds limit %d", size, options.maxAPKSize()))
	}
	reader, err := zip.NewReader(r, size)
	if err != nil {
		return report.New("", "", "", -1, "aab", err)
	}
	type entry struct {
		module string
		index  int
		file   *zip.File
	}
	entries := make([]entry, 0)
	seen := make(map[string]string)
	for _, file := range reader.File {
		module, index, canonical := inputkind.AABDEX(file.Name)
		if !canonical {
			continue
		}
		key := fmt.Sprintf("%s#%d", module, index)
		if previous, exists := seen[key]; exists {
			return report.New(file.Name, "", "", -1, "aab entry", fmt.Errorf("duplicate module DEX index %d also used by %q", index, previous))
		}
		seen[key] = file.Name
		entries = append(entries, entry{module: module, index: index, file: file})
	}
	if len(entries) == 0 {
		return report.New("", "", "", -1, "aab", errors.New("no <module>/dex/classes*.dex entries"))
	}
	if len(entries) > options.maxDEXFiles() {
		return report.New("", "", "", -1, "aab", fmt.Errorf("DEX file count %d exceeds limit %d", len(entries), options.maxDEXFiles()))
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].module != entries[j].module {
			return entries[i].module < entries[j].module
		}
		return entries[i].index < entries[j].index
	})
	var totalDEXSize uint64
	for _, item := range entries {
		if item.file.UncompressedSize64 > uint64(options.maxDEXSize()) || item.file.UncompressedSize64 > uint64(math.MaxInt) {
			return report.New(item.file.Name, "", "", -1, "aab entry", fmt.Errorf("uncompressed size %d exceeds limit", item.file.UncompressedSize64))
		}
		if item.file.UncompressedSize64 > uint64(options.maxTotalDEXSize())-totalDEXSize {
			return report.New(item.file.Name, "", "", -1, "aab entry", fmt.Errorf("total DEX size exceeds limit %d", options.maxTotalDEXSize()))
		}
		totalDEXSize += item.file.UncompressedSize64
		contents, readErr := readZipEntry(item.file, options.maxDEXSize())
		if readErr != nil {
			return report.New(item.file.Name, "", "", -1, "aab entry", readErr)
		}
		if err := visit(DEXSource{
			Entry:         item.module + "/dex/" + path.Base(item.file.Name),
			MultidexIndex: item.index,
			Canonical:     true,
			Data:          contents,
		}); err != nil {
			return err
		}
	}
	return nil
}

type dexAppBuilder struct {
	options          Options
	strictDuplicates bool
	app              *model.Application
	seen             map[string]*model.Class
	seenEntry        map[string]string
	totalDEXSize     uint64
	sourceCount      int
	firstErr         error
}

func newDEXAppBuilder(options Options, strictDuplicates bool) *dexAppBuilder {
	b := &dexAppBuilder{
		options:          options,
		strictDuplicates: strictDuplicates,
		app:              &model.Application{},
		seenEntry:        make(map[string]string),
	}
	if !strictDuplicates {
		b.seen = make(map[string]*model.Class)
	}
	return b
}

func (b *dexAppBuilder) addSource(source DEXSource) error {
	b.sourceCount++
	if b.sourceCount > b.options.maxDEXFiles() {
		return report.New("", "", "", -1, "input", fmt.Errorf("DEX file count %d exceeds limit %d", b.sourceCount, b.options.maxDEXFiles()))
	}
	if int64(len(source.Data)) > b.options.maxDEXSize() {
		return report.New(source.Entry, "", "", 0, "input", fmt.Errorf("DEX size %d exceeds limit %d", len(source.Data), b.options.maxDEXSize()))
	}
	if uint64(len(source.Data)) > uint64(b.options.maxTotalDEXSize())-b.totalDEXSize {
		return report.New(source.Entry, "", "", 0, "input", fmt.Errorf("total DEX size exceeds limit %d", b.options.maxTotalDEXSize()))
	}
	b.totalDEXSize += uint64(len(source.Data))
	files, err := ParseDEXContainerWithOptions(source.Data, source.Entry, b.options)
	// Parsed model data owns resolved values, not the original DEX byte slice.
	// Drop the source reference promptly so multidex inputs can be reclaimed as
	// parsing advances.
	source.Data = nil
	if err != nil {
		if !b.options.TolerateCorruptDEXEntries {
			return err
		}
		if b.firstErr == nil {
			b.firstErr = err
		}
		b.app.ParseWarnings = append(b.app.ParseWarnings, model.ParseWarning{
			Entry: source.Entry, Code: "dex.corrupt_entry", Action: "skip_dex",
			Feature: "dex_container", Message: err.Error(),
		})
		return nil
	}
	if len(b.app.Files)+len(files) > b.options.maxDEXFiles() {
		return report.New(source.Entry, "", "", -1, "input", fmt.Errorf("DEX file count %d exceeds limit %d", len(b.app.Files)+len(files), b.options.maxDEXFiles()))
	}
	for _, file := range files {
		kept := file.Classes[:0]
		for index := range file.Classes {
			class := &file.Classes[index]
			if prevEntry, exists := b.seenEntry[class.Descriptor]; exists {
				if !b.strictDuplicates && reflect.DeepEqual(*b.seen[class.Descriptor], *class) {
					continue
				}
				if b.options.TolerateCorruptDEXEntries {
					b.app.ParseWarnings = append(b.app.ParseWarnings, model.ParseWarning{
						Entry: file.Entry, Class: class.Descriptor, Code: "dex.duplicate_class",
						Action: "skip_duplicate_class", Feature: "multidex",
						Message: fmt.Sprintf("descriptor already defined in %q", prevEntry),
					})
					continue
				}
				return report.New(file.Entry, class.Descriptor, "", -1, "duplicate class", fmt.Errorf("descriptor already defined in %q", prevEntry))
			}
			if len(kept) != index {
				kept = append(kept, *class)
			} else {
				kept = kept[:len(kept)+1]
			}
			if !b.strictDuplicates {
				b.seen[class.Descriptor] = &kept[len(kept)-1]
			}
			b.seenEntry[class.Descriptor] = file.Entry
		}
		if len(kept) < len(file.Classes) {
			clear(file.Classes[len(kept):])
		}
		file.Classes = kept
		b.app.Files = append(b.app.Files, file)
	}
	return nil
}

func (b *dexAppBuilder) finish() (*model.Application, error) {
	if b.sourceCount == 0 {
		return nil, report.New("", "", "", -1, "input", errors.New("no DEX sources"))
	}
	if len(b.app.Files) == 0 && b.firstErr != nil {
		return nil, b.firstErr
	}
	return b.app, nil
}

// dexEntryIndex parses a root-level canonical classes*.dex name. The bool is
// true when the name matches the canonical pattern, even when the index itself
// is invalid (for example classes01.dex).
func dexEntryIndex(name string) (index int, canonical bool, err error) {
	match := dexEntryPattern.FindStringSubmatch(name)
	if match == nil {
		return 0, false, nil
	}
	index = 1
	if match[1] == "" {
		return index, true, nil
	}
	parsed, parseErr := strconv.ParseInt(match[1], 10, 32)
	if parseErr != nil || parsed < 2 || match[1][0] == '0' {
		if parseErr == nil {
			parseErr = errors.New("index must be canonical and at least 2")
		}
		return 0, true, fmt.Errorf("invalid multidex index: %w", parseErr)
	}
	return int(parsed), true, nil
}

func qualifiedEntry(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "!/" + name
}
