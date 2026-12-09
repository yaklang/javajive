// Package dex2jar translates raw DEX files, APK archives, Android split
// bundles (APKS/XAPK/APKM), and Android App Bundles (AAB) into deterministic
// Java archives using the native, pure-Go translation pipeline.
package dex2jar

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yaklang/javajive/dex2jar/input"
	"github.com/yaklang/javajive/dex2jar/ir"
	"github.com/yaklang/javajive/dex2jar/lower"
	"github.com/yaklang/javajive/dex2jar/model"
	dexreport "github.com/yaklang/javajive/dex2jar/report"
	"github.com/yaklang/javajive/internal/dexparser"
	"github.com/yaklang/javajive/internal/inputkind"
	"github.com/yaklang/javajive/internal/utils"
)

const manifest = "Manifest-Version: 1.0\r\n\r\n"

const (
	maxConversionDiagnostics = 512
	maxDiagnosticsPayload    = 1 << 20
	maxDiagnosticFieldRunes  = 240
)

var archiveTimestamp = time.Date(1980, time.January, 1, 0, 0, 0, 0, time.UTC)

// Options controls DEX and Android container input bounds. Non-positive values
// use defaults.
type Options struct {
	MaxDEXSize      int64
	MaxAPKSize      int64
	MaxTotalDEXSize int64
	// MaxTotalAPKSize bounds the sum of nested APK sizes in APKS/XAPK/APKM
	// containers. Non-positive values use the input package default.
	MaxTotalAPKSize int64
	MaxDEXFiles     int
	// MaxNestedAPKs bounds the number of nested APK entries in a split bundle.
	// Non-positive values use the input package default.
	MaxNestedAPKs int
}

// Report summarizes a successful conversion. The current strict translator
// fails rather than skipping unsupported input, so Warnings is normally zero.
type Report struct {
	DEXFiles          int
	Classes           int
	Methods           int
	TranslatedMethods int
	Warnings          int
}

// FailurePolicy selects strict conversion, recognized method-local stubbing,
// or full class-level recovery. The zero value is strict.
type FailurePolicy string

const (
	FailureStrict                 FailurePolicy = "strict"
	FailureStubUnsupportedMethods FailurePolicy = "stub_unsupported_methods"
	FailureRecover                FailurePolicy = "recover"
)

// ConvertOptions combines existing input bounds with an explicit conversion
// policy without changing the source-compatible Options type.
type ConvertOptions struct {
	Input  Options
	Policy FailurePolicy
}

// ConversionDiagnostic is stable, JSON-friendly evidence of one degradation or
// terminal conversion failure.
type ConversionDiagnostic struct {
	Entry      string `json:"entry,omitempty"`
	Class      string `json:"class,omitempty"`
	Method     string `json:"method,omitempty"`
	Descriptor string `json:"descriptor,omitempty"`
	Category   string `json:"category"`
	Action     string `json:"action"`
	Feature    string `json:"feature,omitempty"`
	Code       string `json:"code,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Scope      string `json:"scope,omitempty"`
	Stage      string `json:"stage,omitempty"`
	Severity   string `json:"severity,omitempty"`
	Offset     int64  `json:"offset,omitempty"`
	Op         string `json:"op,omitempty"`
	Artifact   string `json:"artifact,omitempty"`
	Message    string `json:"message"`
}

// DetailedReport describes complete, partial, or failed conversion without
// weakening the existing scalar Report contract.
type DetailedReport struct {
	Status             string                 `json:"status"`
	Summary            Report                 `json:"summary"`
	AttemptedClasses   int                    `json:"attempted_classes"`
	StubbedClasses     int                    `json:"stubbed_classes"`
	OmittedClasses     int                    `json:"omitted_classes"`
	StubbedMethods     int                    `json:"stubbed_methods"`
	DroppedAttributes  int                    `json:"dropped_attributes"`
	Diagnostics        []ConversionDiagnostic `json:"diagnostics,omitempty"`
	diagnosticsOmitted int
}

func appendConversionDiagnostic(detailed *DetailedReport, diagnostic ConversionDiagnostic) {
	if len(detailed.Diagnostics) < maxConversionDiagnostics-1 {
		detailed.Diagnostics = append(detailed.Diagnostics, diagnostic)
		return
	}
	detailed.diagnosticsOmitted++
	newPrio := diagnosticPriority(diagnostic)
	limit := maxConversionDiagnostics - 1
	if len(detailed.Diagnostics) >= limit {
		worstIdx := -1
		worstPrio := newPrio
		for i := limit - 1; i >= 0; i-- {
			if prio := diagnosticPriority(detailed.Diagnostics[i]); prio > worstPrio {
				worstPrio = prio
				worstIdx = i
			}
		}
		if worstIdx >= 0 {
			copy(detailed.Diagnostics[worstIdx:limit-1], detailed.Diagnostics[worstIdx+1:limit])
			detailed.Diagnostics[limit-1] = diagnostic
		}
	}
	truncated := ConversionDiagnostic{
		Category: "recovery", Action: "drop_attribute", Code: "diagnostics.truncated",
		Kind: "resource_limit", Scope: "container", Stage: "collect", Severity: "warning",
		Message: fmt.Sprintf("%d additional conversion diagnostics were omitted to keep collection bounded", detailed.diagnosticsOmitted),
	}
	if len(detailed.Diagnostics) == limit {
		detailed.Diagnostics = append(detailed.Diagnostics, truncated)
		return
	}
	detailed.Diagnostics[len(detailed.Diagnostics)-1] = truncated
}

type jarEntry struct {
	name   string
	data   []byte
	offset int64
	length int
}

type convertedClass struct {
	file     *model.File
	class    *model.Class
	name     string
	result   lower.ClassResult
	spoolOff int64
	spoolLen int
}

// InputKind identifies reverse-toolchain input by content magic.
type InputKind uint8

const (
	InputUnknown InputKind = iota
	InputClass
	InputDEX
	InputZIP
	// InputJMOD identifies a JMOD archive: "JM\x01\x00" followed by a ZIP.
	InputJMOD
	// InputJIMAGE identifies a JDK modular runtime image.
	InputJIMAGE
)

// DetectInputKind classifies supported reverse-toolchain input by content magic.
func DetectInputKind(data []byte) InputKind {
	switch inputkind.DetectMagic(data) {
	case inputkind.DEX:
		return InputDEX
	case inputkind.Class:
		return InputClass
	case inputkind.JMOD:
		return InputJMOD
	case inputkind.JIMAGE:
		return InputJIMAGE
	case inputkind.ZIP:
		return InputZIP
	default:
		return InputUnknown
	}
}

// ContainerKind is the structure-aware classification of an input. It refines
// InputKind for ZIP containers (APK vs APKS vs JAR, and so on).
type ContainerKind string

const (
	ContainerUnknown ContainerKind = "unknown"
	ContainerClass   ContainerKind = "class"
	ContainerDEX     ContainerKind = "dex"
	ContainerJMOD    ContainerKind = "jmod"
	ContainerJImage  ContainerKind = "jimage"
	ContainerJAR     ContainerKind = "jar"
	ContainerWAR     ContainerKind = "war"
	ContainerEAR     ContainerKind = "ear"
	ContainerAAR     ContainerKind = "aar"
	ContainerPAR     ContainerKind = "par"
	ContainerZIP     ContainerKind = "zip"
	ContainerAPK     ContainerKind = "apk"
	ContainerAPKS    ContainerKind = "apks"
	ContainerXAPK    ContainerKind = "xapk"
	ContainerAPKM    ContainerKind = "apkm"
	ContainerAAB     ContainerKind = "aab"
)

// ClassifyInput classifies data by magic, archive structure, and finally the
// supplied name's extension.
func ClassifyInput(data []byte, name string) ContainerKind {
	return ContainerKind(inputkind.DetectBytes(data, name))
}

// ClassifyInputFile classifies a file without loading the whole archive.
func ClassifyInputFile(name string) (ContainerKind, error) {
	kind, err := inputkind.DetectFile(name)
	return ContainerKind(kind), err
}

// IsAndroidContainer reports whether kind is translated by the DEX pipeline.
func IsAndroidContainer(kind ContainerKind) bool {
	return inputkind.IsAndroid(inputkind.Kind(kind))
}

// IsJavaArchiveContainer reports whether kind is exported by the Java archive
// decompiler.
func IsJavaArchiveContainer(kind ContainerKind) bool {
	return inputkind.IsJavaArchive(inputkind.Kind(kind))
}

// DexToJar translates a raw DEX, APK, APKS/XAPK/APKM bundle, or AAB, selected
// by content magic and archive structure. On any parse or translation failure
// it returns no JAR bytes.
func DexToJar(data []byte, options Options) ([]byte, Report, error) {
	jar, detailed, err := DexToJarWithOptions(data, ConvertOptions{Input: options, Policy: FailureStrict})
	return jar, detailed.Summary, err
}

func normalizeFailurePolicy(policy FailurePolicy) (FailurePolicy, error) {
	if policy == "" {
		return FailureStrict, nil
	}
	if policy != FailureStrict && policy != FailureStubUnsupportedMethods && policy != FailureRecover {
		return "", fmt.Errorf("dex2jar: unknown failure policy %q", policy)
	}
	return policy, nil
}

// DexToJarWithOptions translates an input with an explicit failure policy. An
// error always means no JAR bytes; partial success has a nil error and Status
// "partial" with method, class, initializer, and metadata recovery diagnostics.
func DexToJarWithOptions(data []byte, options ConvertOptions) (jar []byte, detailed DetailedReport, err error) {
	detailed.Status = "failed"
	defer func() {
		if recovered := recover(); recovered != nil {
			loc := utils.ConcisePanicLocation(3, 4)
			jar = nil
			detailed.Status = "failed"
			msg := fmt.Sprintf("dex2jar internal panic: %v [%s]", recovered, loc)
			appendConversionDiagnostic(&detailed, ConversionDiagnostic{
				Category: "internal",
				Action:   "failed",
				Severity: "error",
				Message:  msg,
			})
			err = errors.New(msg)
		}
	}()
	policy, policyErr := normalizeFailurePolicy(options.Policy)
	if policyErr != nil {
		return nil, detailed, policyErr
	}
	app, _, err := parseApplicationWithPolicy(data, options.Input, policy)
	if err != nil {
		appendConversionDiagnostic(&detailed, diagnosticFromError(err, "failed", ""))
		return nil, detailed, err
	}
	return applicationToJarWithPolicy(app, policy)
}

// APKToJar translates an APK containing classes*.dex entries.
func APKToJar(data []byte, options Options) (jar []byte, report Report, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			loc := utils.ConcisePanicLocation(3, 4)
			jar = nil
			report = Report{}
			err = fmt.Errorf("dex2jar: internal panic: %v [%s]", recovered, loc)
		}
	}()
	if !hasZIPMagic(data) {
		return nil, Report{}, errors.New("dex2jar: input is not an APK/ZIP archive")
	}
	app, err := input.ParseAPKWithOptions(data, inputOptions(options))
	if err != nil {
		return nil, Report{}, err
	}
	jar, report, err = applicationToJar(app)
	return
}

// DexFileToJarWithOptions converts a file with explicit policy and atomically
// replaces dst only after a complete or explicitly partial JAR is available.
func DexFileToJarWithOptions(src, dst string, options ConvertOptions) (detailed DetailedReport, err error) {
	file, size, err := openInputFile(src, options.Input)
	if err != nil {
		return DetailedReport{Status: "failed"}, err
	}
	defer func() {
		if file != nil {
			_ = file.Close()
		}
	}()
	detailed.Status = "failed"
	defer func() {
		if recovered := recover(); recovered != nil {
			loc := utils.ConcisePanicLocation(3, 4)
			detailed.Status = "failed"
			msg := fmt.Sprintf("dex2jar internal panic: %v [%s]", recovered, loc)
			appendConversionDiagnostic(&detailed, ConversionDiagnostic{
				Category: "internal",
				Action:   "failed",
				Severity: "error",
				Message:  msg,
			})
			err = errors.New(msg)
		}
	}()
	policy, policyErr := normalizeFailurePolicy(options.Policy)
	if policyErr != nil {
		return detailed, policyErr
	}
	app, _, parseErr := parseApplicationReaderAtWithPolicy(file, size, options.Input, policy)
	_ = file.Close()
	file = nil
	if parseErr != nil {
		appendConversionDiagnostic(&detailed, diagnosticFromError(parseErr, "failed", ""))
		return detailed, parseErr
	}
	spool, spoolErr := newJarSpool()
	if spoolErr != nil {
		return detailed, fmt.Errorf("dex2jar: create spool: %w", spoolErr)
	}
	defer spool.close()
	entries, convertedDetailed, convErr := convertApplication(app, policy, lower.ClassWithPolicy, spool)
	// Release the entire parsed DEX model before streaming the sorted JAR entries
	// from the spool so peak heap does not stack AST memory and ZIP output.
	app = nil
	detailed = convertedDetailed
	if convErr != nil {
		return detailed, convErr
	}
	if flushErr := spool.flush(); flushErr != nil {
		detailed.Status = "failed"
		return detailed, fmt.Errorf("dex2jar: flush spool: %w", flushErr)
	}
	if writeErr := atomicWriteJarFromSpool(dst, spool, entries, 0o644); writeErr != nil {
		detailed.Status = "failed"
		return detailed, fmt.Errorf("dex2jar: write %q: %w", dst, writeErr)
	}
	detailed.Status = "complete"
	if detailed.Summary.Warnings > 0 {
		detailed.Status = "partial"
	}
	return detailed, nil
}

// DexFileToJar reads a raw DEX or APK and writes the complete JAR to a
// same-directory temporary file before replacing dst. An existing destination
// is left untouched when conversion or temporary-file writing fails.
func DexFileToJar(src, dst string, options Options) (Report, error) {
	detailed, err := DexFileToJarWithOptions(src, dst, ConvertOptions{Input: options, Policy: FailureStrict})
	return detailed.Summary, err
}

func openInputFile(src string, options Options) (*os.File, int64, error) {
	info, err := os.Stat(src)
	if err != nil {
		return nil, 0, fmt.Errorf("dex2jar: stat %q: %w", src, err)
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("dex2jar: input %q is not a regular file", src)
	}
	file, err := os.Open(src)
	if err != nil {
		return nil, 0, fmt.Errorf("dex2jar: open %q: %w", src, err)
	}
	var magic [8]byte
	read, readErr := io.ReadFull(file, magic[:])
	if readErr != nil && readErr != io.ErrUnexpectedEOF {
		_ = file.Close()
		return nil, 0, fmt.Errorf("dex2jar: read magic from %q: %w", src, readErr)
	}
	if inputkind.IsJImageHeader(magic[:read]) {
		_ = file.Close()
		return nil, 0, fmt.Errorf("dex2jar: unsupported DEX input: detected jimage")
	}
	archiveInput := hasZIPMagic(magic[:read]) || inputkind.IsJMODHeader(magic[:read])
	maxSize := options.MaxDEXSize
	if archiveInput {
		maxSize = options.MaxAPKSize
	}
	if maxSize <= 0 {
		if archiveInput {
			maxSize = input.DefaultMaxAPKSize
		} else {
			maxSize = input.DefaultMaxDEXSize
		}
	}
	if info.Size() > maxSize {
		_ = file.Close()
		return nil, 0, fmt.Errorf("dex2jar: input size %d exceeds limit %d", info.Size(), maxSize)
	}
	return file, info.Size(), nil
}

func inputOptions(options Options) input.Options {
	return input.Options{
		MaxDEXSize:      options.MaxDEXSize,
		MaxAPKSize:      options.MaxAPKSize,
		MaxTotalDEXSize: options.MaxTotalDEXSize,
		MaxTotalAPKSize: options.MaxTotalAPKSize,
		MaxDEXFiles:     options.MaxDEXFiles,
		MaxNestedAPKs:   options.MaxNestedAPKs,
	}
}

func parseApplicationReaderAtWithPolicy(r io.ReaderAt, size int64, options Options, policy FailurePolicy) (*model.Application, ContainerKind, error) {
	inOpts := inputOptions(options)
	if policy == FailureRecover {
		inOpts.TolerateSignatureMismatch = true
		inOpts.TolerateOrphanAnnotationDefault = true
		inOpts.TolerateCorruptDEXEntries = true
	}
	app, kind, err := input.ParseApplicationReaderAtWithOptions(r, size, "", inOpts)
	if err != nil {
		return nil, ContainerKind(kind), err
	}
	return app, ContainerKind(kind), nil
}

func parseApplicationWithPolicy(data []byte, options Options, policy FailurePolicy) (*model.Application, ContainerKind, error) {
	return parseApplicationReaderAtWithPolicy(bytes.NewReader(data), int64(len(data)), options, policy)
}

func applicationToJar(app *model.Application) ([]byte, Report, error) {
	jar, detailed, err := applicationToJarWithPolicy(app, FailureStrict)
	return jar, detailed.Summary, err
}

func applicationToJarWithPolicy(app *model.Application, policy FailurePolicy) ([]byte, DetailedReport, error) {
	return applicationToJarWithLower(app, policy, lower.ClassWithPolicy)
}

type classLowerFunc func(*model.File, *model.Class, lower.ClassOptions, lower.FailurePolicy) (lower.ClassResult, error)

func applicationToJarWithLower(app *model.Application, policy FailurePolicy, lowerFn classLowerFunc) ([]byte, DetailedReport, error) {
	entries, detailed, err := convertApplication(app, policy, lowerFn, nil)
	if err != nil {
		return nil, detailed, err
	}
	jar, err := writeJar(entries)
	if err != nil {
		appendConversionDiagnostic(&detailed, diagnosticFromError(err, "failed", ""))
		return nil, detailed, err
	}
	detailed.Status = "complete"
	if detailed.Summary.Warnings > 0 {
		detailed.Status = "partial"
	}
	return jar, detailed, nil
}

func convertApplication(app *model.Application, policy FailurePolicy, lowerFn classLowerFunc, spool *jarSpool) ([]jarEntry, DetailedReport, error) {
	detailed := DetailedReport{Status: "failed"}
	if app == nil {
		return nil, detailed, errors.New("dex2jar: nil application")
	}
	if lowerFn == nil {
		lowerFn = lower.ClassWithPolicy
	}
	detailed.Summary.DEXFiles = len(app.Files)
	dexparser.ReconcileInnerClasses(app.Files...)
	hierarchy := applicationHierarchy(app)
	seen := make(map[string]string, len(hierarchy))
	converted := make([]convertedClass, 0, len(hierarchy))
	lowerPolicy := lower.Strict
	switch policy {
	case FailureStubUnsupportedMethods:
		lowerPolicy = lower.StubUnsupportedMethods
	case FailureRecover:
		lowerPolicy = lower.Recover
		recoverDesugaredSignatures(app, hierarchy)
		for _, diag := range synthesizeR8InlinedConstructors(app, hierarchy) {
			appendConversionDiagnostic(&detailed, diag)
			detailed.Summary.Warnings++
		}
		for _, diag := range normalizeR8EnumDeclarations(app, hierarchy) {
			appendConversionDiagnostic(&detailed, diag)
			detailed.Summary.Warnings++
		}
	}
	type classJob struct {
		file  *model.File
		class *model.Class
		name  string
	}
	type classJobResult struct {
		result   lower.ClassResult
		spoolOff int64
		spoolLen int
		err      error
		panicVal any
		panicLoc string
	}
	for _, w := range app.ParseWarnings {
		detailed.Summary.Warnings++
		appendConversionDiagnostic(&detailed, ConversionDiagnostic{
			Entry: w.Entry, Class: w.Class, Category: "recovery", Action: w.Action,
			Feature: w.Feature, Code: w.Code, Kind: "structural",
			Scope: "dex", Stage: "parse_dex", Severity: "warning", Message: w.Message,
		})
	}
	jobs := make([]classJob, 0, len(hierarchy))
	for _, file := range app.Files {
		if file == nil {
			if policy == FailureRecover {
				continue
			}
			return nil, detailed, errors.New("dex2jar: application contains a nil DEX file")
		}
		if err := ir.ValidateFile(file); err != nil {
			err = dexreport.New(file.Entry, "", "", 0, "metadata", err)
			if policy == FailureRecover {
				detailed.Summary.Warnings++
				appendConversionDiagnostic(&detailed, diagnosticFromError(err, "skip_dex", ""))
				continue
			}
			appendConversionDiagnostic(&detailed, diagnosticFromError(err, "failed", ""))
			return nil, detailed, err
		}
		for _, w := range file.ParseWarnings {
			detailed.Summary.Warnings++
			if w.Action == "drop_attribute" {
				detailed.DroppedAttributes++
			}
			appendConversionDiagnostic(&detailed, ConversionDiagnostic{
				Entry: w.Entry, Class: w.Class, Category: "recovery", Action: w.Action,
				Feature: w.Feature, Code: w.Code, Kind: "structural",
				Scope: "dex", Stage: "parse_dex", Severity: "warning", Message: w.Message,
			})
		}
		for classIndex := range file.Classes {
			class := &file.Classes[classIndex]
			detailed.AttemptedClasses++
			name, err := classEntryName(class.Descriptor)
			if err != nil {
				err = fmt.Errorf("dex2jar: class %q: %w", class.Descriptor, err)
				if policy == FailureRecover {
					detailed.Summary.Warnings++
					appendConversionDiagnostic(&detailed, ConversionDiagnostic{
						Entry: file.Entry, Class: class.Descriptor, Category: "recovery", Action: "skip_class",
						Stage: "lower", Severity: "warning", Message: err.Error(),
					})
					continue
				}
				appendConversionDiagnostic(&detailed, diagnosticFromError(err, "failed", ""))
				return nil, detailed, err
			}
			if previous, exists := seen[name]; exists {
				err = fmt.Errorf("dex2jar: duplicate output entry %q from %q and %q", name, previous, file.Entry)
				if policy == FailureRecover {
					detailed.Summary.Warnings++
					appendConversionDiagnostic(&detailed, ConversionDiagnostic{
						Entry: file.Entry, Class: class.Descriptor, Category: "recovery", Action: "skip_duplicate_class",
						Stage: "lower", Severity: "warning", Message: err.Error(),
					})
					continue
				}
				appendConversionDiagnostic(&detailed, diagnosticFromError(err, "failed", ""))
				return nil, detailed, err
			}
			seen[name] = file.Entry
			jobs = append(jobs, classJob{file: file, class: class, name: name})
		}
	}
	seen = nil
	results := make([]classJobResult, len(jobs))
	runClassJob := func(job classJob) (res classJobResult) {
		defer func() {
			if r := recover(); r != nil {
				res.panicVal = r
				res.panicLoc = utils.ConcisePanicLocation(3, 4)
			}
		}()
		res.result, res.err = lowerFn(job.file, job.class, lower.ClassOptions{FileValidated: true, Hierarchy: hierarchy}, lowerPolicy)
		if spool != nil && res.err == nil {
			off, length, spoolErr := spool.append(res.result.Bytes)
			if spoolErr != nil {
				res.err = fmt.Errorf("dex2jar: spool %q: %w", job.name, spoolErr)
				res.result.Bytes = nil
				return res
			}
			res.spoolOff = off
			res.spoolLen = length
			res.result.Bytes = nil
			releaseClassCode(job.class)
		}
		return res
	}
	if len(jobs) == 1 {
		results[0] = runClassJob(jobs[0])
	} else if len(jobs) > 1 {
		workers := runtime.GOMAXPROCS(0)
		if workers > 16 {
			workers = 16
		}
		if workers < 1 {
			workers = 1
		}
		if workers > len(jobs) {
			workers = len(jobs)
		}
		var nextIdx atomic.Int64
		var firstFailIdx atomic.Int64
		firstFailIdx.Store(math.MaxInt64)
		recordFirstFail := func(idx int64) {
			for {
				cur := firstFailIdx.Load()
				if idx >= cur {
					return
				}
				if firstFailIdx.CompareAndSwap(cur, idx) {
					return
				}
			}
		}
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			go func() {
				defer wg.Done()
				for {
					idx := int(nextIdx.Add(1) - 1)
					if idx >= len(jobs) {
						return
					}
					if policy != FailureRecover && int64(idx) >= firstFailIdx.Load() {
						return
					}
					res := runClassJob(jobs[idx])
					results[idx] = res
					if (res.panicVal != nil || res.err != nil) && policy != FailureRecover {
						recordFirstFail(int64(idx))
					}
				}
			}()
		}
		wg.Wait()
	}
	for i, job := range jobs {
		res := results[i]
		if res.panicVal != nil {
			msg := fmt.Sprintf("internal panic lowering %s (%s): %v [%s]", job.class.Descriptor, job.file.Entry, res.panicVal, res.panicLoc)
			if policy == FailureRecover {
				detailed.Summary.Warnings++
				appendConversionDiagnostic(&detailed, ConversionDiagnostic{
					Entry: job.file.Entry, Class: job.class.Descriptor,
					Category: "internal", Action: "skip_class_panic", Feature: "lower",
					Code: "dex.lower_panic", Kind: "internal", Scope: "class", Stage: "lower",
					Severity: "error", Message: msg,
				})
				continue
			}
			panic(msg)
		}
		if res.err != nil {
			detailed.AttemptedClasses = i + 1
			detailed.Summary.Classes = i
			appendConversionDiagnostic(&detailed, diagnosticFromError(res.err, "failed", ""))
			return nil, detailed, res.err
		}
		converted = append(converted, convertedClass{
			file: job.file, class: job.class, name: job.name, result: res.result,
			spoolOff: res.spoolOff, spoolLen: res.spoolLen,
		})
	}
	jobs = nil
	results = nil
	if policy == FailureRecover {
		if err := recoverMinimalDependencies(converted, hierarchy, spool); err != nil {
			appendConversionDiagnostic(&detailed, diagnosticFromError(err, "failed", "dependency-closure"))
			return nil, detailed, err
		}
	}
	entries := make([]jarEntry, 0, len(converted)+1)
	for _, item := range converted {
		file, class, name, result := item.file, item.class, item.name, item.result
		if spool != nil {
			entries = append(entries, jarEntry{name: name, offset: item.spoolOff, length: item.spoolLen})
		} else {
			entries = append(entries, jarEntry{name: name, data: result.Bytes})
		}
		detailed.Summary.Classes++
		if result.ClassStubbed {
			detailed.StubbedClasses++
		}
		var recoveredMethods map[string]bool
		for _, recovery := range result.Recoveries {
			detailed.Summary.Warnings++
			if recovery.Action == "drop_attribute" {
				detailed.DroppedAttributes++
			}
			scope := recovery.Scope
			if scope == "" {
				scope = "class"
			}
			appendConversionDiagnostic(&detailed, ConversionDiagnostic{
				Entry: file.Entry, Class: class.Descriptor, Method: recovery.Member,
				Descriptor: recovery.Descriptor, Category: "recovery", Action: recovery.Action,
				Feature: recovery.Feature, Code: recovery.Code, Kind: "structural",
				Scope: scope, Stage: "class_assemble", Severity: "warning", Message: recovery.Message,
			})
			if recovery.Action == "stub_method" || recovery.Action == "stub_initializer" && recovery.Scope == "method" {
				if recoveredMethods == nil {
					recoveredMethods = make(map[string]bool, len(result.Recoveries))
				}
				recoveredMethods[recovery.Member+"\x00"+recovery.Descriptor] = true
			}
		}

		var stubs map[string]bool
		if len(result.StubbedMethods) > 0 {
			stubs = make(map[string]bool, len(result.StubbedMethods))
			for _, stub := range result.StubbedMethods {
				key := stub.Method + "\x00" + stub.Descriptor
				stubs[key] = true
				detailed.StubbedMethods++
				if !result.ClassStubbed && !recoveredMethods[key] {
					detailed.Summary.Warnings++
				}
				if !recoveredMethods[key] {
					appendConversionDiagnostic(&detailed, ConversionDiagnostic{
						Entry: file.Entry, Class: class.Descriptor, Method: stub.Method + stub.Descriptor,
						Descriptor: stub.Descriptor, Category: "unsupported", Action: "stubbed",
						Feature: stub.Feature, Code: "method.unsupported_stub", Kind: "capability",
						Scope: "method", Stage: "lower_method", Severity: "warning", Message: stub.Message,
					})
				}
			}
		}
		countClassMethods(file, class, result.ClassMinimal, stubs, &detailed.Summary)
	}

	if len(detailed.Diagnostics) > 0 {
		payload, diagnostics, marshalErr := encodeConversionDiagnosticsWithOmitted(detailed.Summary, detailed.Diagnostics, detailed.diagnosticsOmitted)
		if marshalErr != nil {
			return nil, detailed, fmt.Errorf("dex2jar: encode diagnostics: %w", marshalErr)
		}
		detailed.Diagnostics = diagnostics
		entries = append(entries, jarEntry{name: "META-INF/javajive/diagnostics.json", data: payload})
	}
	return entries, detailed, nil
}

func countClassMethods(file *model.File, class *model.Class, classMinimal bool, stubs map[string]bool, summary *Report) {
	countSlice := func(methods []model.EncodedMethod) {
		for i := range methods {
			method := &methods[i]
			summary.Methods++
			if method.Code == nil || classMinimal {
				continue
			}
			if len(stubs) == 0 {
				if int(method.Method.ProtoIndex) < len(file.Protos) {
					summary.TranslatedMethods++
				}
				continue
			}
			descriptor, descriptorErr := methodDescriptorForReport(file, method)
			if descriptorErr == nil && !stubs[method.Method.Name+"\x00"+descriptor] {
				summary.TranslatedMethods++
			}
		}
	}
	countSlice(class.DirectMethods)
	countSlice(class.VirtualMethods)
}

func diagnosticPriority(d ConversionDiagnostic) int {
	switch {
	case d.Action == "failed" || d.Severity == "error" || d.Code == "class.minimal_recovery" || d.Action == "stub_class_minimal":
		return 0
	case d.Action == "stub_class" || d.Code == "class.body_recovery":
		return 1
	case d.Action == "stub_method" || d.Action == "stubbed" || d.Action == "stub_initializer" || d.Code == "method.body_stubbed" || d.Code == "method.unsupported_stub":
		return 2
	case d.Code == "diagnostics.truncated":
		return 5
	case d.Action == "drop_attribute" || d.Action == "ignore_header_signature":
		return 3
	case d.Action == "synthesize_ctor" || d.Code == "r8.ctor_synthesized":
		return 4
	default:
		return 3
	}
}

func encodeConversionDiagnostics(summary Report, input []ConversionDiagnostic) ([]byte, []ConversionDiagnostic, error) {
	return encodeConversionDiagnosticsWithOmitted(summary, input, 0)
}

func encodeConversionDiagnosticsWithOmitted(summary Report, input []ConversionDiagnostic, alreadyOmitted int) ([]byte, []ConversionDiagnostic, error) {
	items := input
	if alreadyOmitted > 0 && len(items) > 0 && items[len(items)-1].Code == "diagnostics.truncated" {
		items = items[:len(items)-1]
	}
	ordered := append([]ConversionDiagnostic(nil), items...)
	sort.SliceStable(ordered, func(i, j int) bool {
		return diagnosticPriority(ordered[i]) < diagnosticPriority(ordered[j])
	})
	totalInput := len(ordered) + alreadyOmitted
	diagnostics := make([]ConversionDiagnostic, 0, min(len(ordered), maxConversionDiagnostics))
	for _, diagnostic := range ordered {
		diagnostic.Entry = sanitizeDiagnosticField(diagnostic.Entry)
		diagnostic.Class = sanitizeDiagnosticField(diagnostic.Class)
		diagnostic.Method = sanitizeDiagnosticField(diagnostic.Method)
		diagnostic.Descriptor = sanitizeDiagnosticField(diagnostic.Descriptor)
		diagnostic.Category = sanitizeDiagnosticField(diagnostic.Category)
		diagnostic.Action = sanitizeDiagnosticField(diagnostic.Action)
		diagnostic.Feature = sanitizeDiagnosticField(diagnostic.Feature)
		diagnostic.Code = sanitizeDiagnosticField(diagnostic.Code)
		diagnostic.Kind = sanitizeDiagnosticField(diagnostic.Kind)
		diagnostic.Scope = sanitizeDiagnosticField(diagnostic.Scope)
		diagnostic.Stage = sanitizeDiagnosticField(diagnostic.Stage)
		diagnostic.Severity = sanitizeDiagnosticField(diagnostic.Severity)
		diagnostic.Op = sanitizeDiagnosticField(diagnostic.Op)
		diagnostic.Artifact = sanitizeDiagnosticField(diagnostic.Artifact)
		diagnostic.Message = sanitizeDiagnosticField(diagnostic.Message)
		diagnostics = append(diagnostics, diagnostic)
		if len(diagnostics) == maxConversionDiagnostics-1 {
			break
		}
	}
	omitted := totalInput - len(diagnostics)
	appendTruncation := func(count int) {
		diagnostics = append(diagnostics, ConversionDiagnostic{
			Category: "recovery", Action: "drop_attribute", Code: "diagnostics.truncated",
			Kind: "resource_limit", Scope: "container", Stage: "write", Severity: "warning",
			Message: fmt.Sprintf("%d diagnostics were omitted to keep META-INF/javajive/diagnostics.json bounded", count),
		})
	}
	if omitted > 0 {
		appendTruncation(omitted)
	}
	marshal := func() ([]byte, error) {
		payload, err := json.MarshalIndent(struct {
			Version     int                    `json:"version"`
			Status      string                 `json:"status"`
			Summary     Report                 `json:"summary"`
			Diagnostics []ConversionDiagnostic `json:"diagnostics"`
		}{Version: 1, Status: "partial", Summary: summary, Diagnostics: diagnostics}, "", "  ")
		return append(payload, '\n'), err
	}
	for {
		payload, err := marshal()
		if err != nil || len(payload) <= maxDiagnosticsPayload {
			return payload, diagnostics, err
		}
		if len(diagnostics) <= 1 {
			return nil, nil, fmt.Errorf("minimum diagnostics payload exceeds %d bytes", maxDiagnosticsPayload)
		}
		remove := len(diagnostics) / 4
		if remove < 1 {
			remove = 1
		}
		kept := len(diagnostics) - remove
		if diagnostics[len(diagnostics)-1].Code == "diagnostics.truncated" {
			kept--
		}
		if kept < 0 {
			kept = 0
		}
		diagnostics = diagnostics[:kept]
		appendTruncation(totalInput - kept)
	}
}

func sanitizeDiagnosticField(value string) string {
	value = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(value, "\uFFFD"))
	runes := []rune(strings.TrimSpace(value))
	if len(runes) > maxDiagnosticFieldRunes {
		runes = runes[:maxDiagnosticFieldRunes]
	}
	return string(runes)
}

func methodDescriptorForReport(file *model.File, method *model.EncodedMethod) (string, error) {
	if int(method.Method.ProtoIndex) >= len(file.Protos) {
		return "", fmt.Errorf("proto index out of range")
	}
	proto := file.Protos[method.Method.ProtoIndex]
	var descriptor strings.Builder
	descriptor.WriteByte('(')
	for _, parameter := range proto.Parameters {
		descriptor.WriteString(parameter)
	}
	descriptor.WriteByte(')')
	descriptor.WriteString(proto.ReturnType)
	return descriptor.String(), nil
}

func diagnosticFromError(err error, action, feature string) ConversionDiagnostic {
	out := ConversionDiagnostic{Category: "invalid", Action: action, Feature: feature, Severity: "error", Offset: -1, Message: err.Error()}
	if failure, ok := dexreport.AsFailure(err); ok {
		out.Code = failure.Code
		out.Kind = string(failure.Kind)
		out.Scope = string(failure.Scope)
		out.Stage = string(failure.Stage)
		out.Severity = string(failure.Severity)
		out.Entry = failure.Entry
		out.Class = failure.Class
		out.Method = failure.Member
		out.Descriptor = failure.Descriptor
		out.Offset = failure.Offset
		out.Op = failure.Op
		if failure.Feature != "" {
			out.Feature = failure.Feature
		}
		if action == "" || action == "failed" && failure.Action != "" {
			out.Action = string(failure.Action)
		}
		if failure.Kind == dexreport.KindUnsupported {
			out.Category = "unsupported"
		}
	}
	if dexreport.IsUnsupported(err) {
		out.Category = "unsupported"
		var capability *dexreport.CapabilityError
		if errors.As(err, &capability) {
			out.Feature = capability.Feature
		}
	}
	if diagnostic, ok := dexreport.AsDiagnostic(err); ok {
		if out.Entry == "" {
			out.Entry = diagnostic.Entry
		}
		if out.Class == "" {
			out.Class = diagnostic.Class
		}
		if out.Method == "" {
			out.Method = diagnostic.Method
		}
		if out.Offset < 0 {
			out.Offset = diagnostic.Offset
		}
		if out.Op == "" {
			out.Op = diagnostic.Op
		}
	}
	return out
}

func classEntryName(descriptor string) (string, error) {
	name, err := ir.InternalName(descriptor)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(name, "[") || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return "", fmt.Errorf("invalid class name %q", name)
	}
	start := 0
	for {
		slash := strings.IndexByte(name[start:], '/')
		var component string
		if slash < 0 {
			component = name[start:]
		} else {
			component = name[start : start+slash]
		}
		if component == "" || component == "." || component == ".." {
			return "", fmt.Errorf("invalid class name %q", name)
		}
		if slash < 0 {
			break
		}
		start += slash + 1
	}
	return name + ".class", nil
}

func writeJar(classes []jarEntry) ([]byte, error) {
	// Pre-size the output buffer to the exact uncompressed ZIP size so
	// bytes.Buffer allocates once instead of doubling across tens of megabytes.
	estimated := 22 + 92 + 2*len("META-INF/MANIFEST.MF") + len(manifest)
	for _, entry := range classes {
		estimated += 92 + 2*len(entry.name) + len(entry.data)
	}
	var out bytes.Buffer
	out.Grow(estimated)
	if err := writeJarEntries(&out, nil, classes); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func writeJarEntries(w io.Writer, spool *jarSpool, classes []jarEntry) error {
	writer := zip.NewWriter(w)
	entries := make([]jarEntry, 0, len(classes)+1)
	entries = append(entries, jarEntry{name: "META-INF/MANIFEST.MF", data: []byte(manifest)})
	entries = append(entries, classes...)
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	var copyBuf []byte
	if spool != nil {
		copyBuf = make([]byte, spoolCopyChunkSize)
	}
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Store}
		header.SetModTime(archiveTimestamp)
		header.SetMode(0o644)
		file, err := writer.CreateHeader(header)
		if err != nil {
			_ = writer.Close()
			return fmt.Errorf("dex2jar: create JAR entry %q: %w", entry.name, err)
		}
		if entry.data != nil || entry.length == 0 {
			if _, err := file.Write(entry.data); err != nil {
				_ = writer.Close()
				return fmt.Errorf("dex2jar: write JAR entry %q: %w", entry.name, err)
			}
			continue
		}
		if err := spool.copyRange(file, entry.offset, entry.length, copyBuf); err != nil {
			_ = writer.Close()
			return fmt.Errorf("dex2jar: write JAR entry %q: %w", entry.name, err)
		}
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("dex2jar: finish JAR: %w", err)
	}
	return nil
}

func hasZIPMagic(data []byte) bool {
	return len(data) >= 4 && data[0] == 'P' && data[1] == 'K' &&
		((data[2] == 3 && data[3] == 4) || (data[2] == 5 && data[3] == 6) || (data[2] == 7 && data[3] == 8))
}

func atomicWriteJarFromSpool(path string, spool *jarSpool, entries []jarEntry, mode os.FileMode) (err error) {
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".javajive-dex2jar-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer func() {
		if temp != nil {
			_ = temp.Close()
		}
		if err != nil {
			_ = os.Remove(tempName)
		}
	}()
	if err = temp.Chmod(mode); err != nil {
		return err
	}
	bw := bufio.NewWriterSize(temp, spoolBufferSize)
	if err = writeJarEntries(bw, spool, entries); err != nil {
		return err
	}
	if err = bw.Flush(); err != nil {
		return err
	}
	if err = temp.Sync(); err != nil {
		return err
	}
	if err = temp.Close(); err != nil {
		temp = nil
		return err
	}
	temp = nil
	if err = os.Rename(tempName, path); err != nil {
		return err
	}
	return nil
}

func recoverMinimalDependencies(classes []convertedClass, hierarchy map[string]*model.Class, spool *jarSpool) error {
	hasMinimal := false
	for index := range classes {
		if classes[index].result.ClassMinimal {
			hasMinimal = true
			break
		}
	}
	if !hasMinimal {
		return nil
	}
	// Index reverse hierarchy edges once, then propagate minimal-shell damage with
	// a queue. This preserves fixed-point semantics without repeatedly scanning
	// every class for every newly unsafe dependency.
	reverse := make(map[string][]int)
	for index := range classes {
		class := classes[index].class
		if class.Superclass != "" {
			reverse[class.Superclass] = append(reverse[class.Superclass], index)
		}
		for _, descriptor := range class.Interfaces {
			reverse[descriptor] = append(reverse[descriptor], index)
		}
	}
	unsafeDependency := make(map[string]bool)
	queue := make([]string, 0)
	for index := range classes {
		if classes[index].result.ClassMinimal {
			descriptor := classes[index].class.Descriptor
			if !unsafeDependency[descriptor] {
				unsafeDependency[descriptor] = true
				queue = append(queue, descriptor)
			}
		}
	}
	for head := 0; head < len(queue); head++ {
		for _, index := range reverse[queue[head]] {
			descriptor := classes[index].class.Descriptor
			if unsafeDependency[descriptor] {
				continue
			}
			unsafeDependency[descriptor] = true
			queue = append(queue, descriptor)
		}
	}
	for index := range classes {
		item := &classes[index]
		if item.result.ClassMinimal || !unsafeDependency[item.class.Descriptor] || item.result.ClassStubbed {
			continue
		}
		dependency := ""
		if unsafeDependency[item.class.Superclass] {
			dependency = item.class.Superclass
		} else {
			for _, descriptor := range item.class.Interfaces {
				if unsafeDependency[descriptor] {
					dependency = descriptor
					break
				}
			}
		}
		if dependency == "" {
			return fmt.Errorf("dex2jar: unsafe dependency closure lost the cause for %q", item.class.Descriptor)
		}
		result, err := lower.ClassWithPolicy(item.file, item.class, lower.ClassOptions{
			FileValidated: true, Hierarchy: hierarchy, ForceClassShell: true,
			RecoveryReason: fmt.Sprintf("dependency %s was reduced to a minimal class shell", dependency),
		}, lower.Recover)
		if err != nil {
			return err
		}
		if spool != nil {
			off, length, spoolErr := spool.append(result.Bytes)
			if spoolErr != nil {
				return fmt.Errorf("dex2jar: spool %q: %w", item.name, spoolErr)
			}
			item.spoolOff = off
			item.spoolLen = length
			result.Bytes = nil
		}
		item.result = result
	}
	return nil
}

// applicationHierarchy indexes every class of the application so assignability
// resolves across multidex files, where a superclass often lives in a
// different DEX than its subclass.
func applicationHierarchy(app *model.Application) map[string]*model.Class {
	total := 0
	for _, file := range app.Files {
		if file != nil {
			total += len(file.Classes)
		}
	}
	index := make(map[string]*model.Class, total)
	for _, file := range app.Files {
		if file == nil {
			continue
		}
		for position := range file.Classes {
			class := &file.Classes[position]
			if _, exists := index[class.Descriptor]; !exists {
				index[class.Descriptor] = class
			}
		}
	}
	return index
}
