package jarwar

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"github.com/yaklang/javajive/classparser"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/internal/filesys"
	"github.com/yaklang/javajive/internal/log"
	"github.com/yaklang/javajive/internal/utils"
	"github.com/yaklang/javajive/internal/workbudget"
)

type JarWar struct {
	// License 存储 JAR/WAR 文件中的许可证信息
	// 通常从 META-INF/LICENSE 文件中读取
	License    string
	ManifestMF JarManifest
	fs         *javaclassparser.JarFS

	bestEffort bool

	// 存储反编译失败的文件列表及原因
	failedDecompiledFiles map[string]struct{}
	failedFileReasons     map[string]string
	failedFilesLock       sync.RWMutex
	createdDirs           sync.Map
}

func NewFromJarFS(fs *javaclassparser.JarFS) (*JarWar, error) {
	// Check jar or war
	if entries, err := fs.ReadDir("WEB-INF/"); err == nil && len(entries) > 0 {
		return &JarWar{
			fs:                    fs,
			failedDecompiledFiles: make(map[string]struct{}),
		}, nil
	} else if manifest, err := fs.ZipFS.ReadFile("META-INF/MANIFEST.MF"); err == nil && len(manifest) > 0 {
		if strings.Contains(string(manifest), "Manifest-Version") {
			result := &JarWar{
				ManifestMF:            ParseJarManifest(string(manifest)),
				fs:                    fs,
				failedDecompiledFiles: make(map[string]struct{}),
			}
			if license, err := fs.ZipFS.ReadFile("META-INF/LICENSE"); err == nil {
				result.License = string(license)
			}

			return result, nil
		}
	}
	// Plain ZIP/JAR/WAR/EAR without standard manifest metadata — still allow decompilation.
	return &JarWar{
		fs:                    fs,
		failedDecompiledFiles: make(map[string]struct{}),
	}, nil
}

func New(compressedFile string) (*JarWar, error) {
	return NewWithAnalysisBudget(compressedFile, 0)
}

// NewWithAnalysisBudget opens an archive with an explicit per-method
// reaching-definition budget. Positive budgets above 1,000,000 opt into the
// large-method graph scaling.
func NewWithAnalysisBudget(compressedFile string, maxAnalysisUpdates int) (*JarWar, error) {
	if utils.GetFirstExistedFile(compressedFile) == "" {
		return nil, fmt.Errorf("file not existed: %s", compressedFile)
	}
	if isJImage(compressedFile) {
		return nil, fmt.Errorf("JImage input is supported by AutoDecompile/DecompileArchive, not New: %s", compressedFile)
	}
	fs, err := javaclassparser.NewJarFSFromLocalWithAnalysisBudget(compressedFile, 0, maxAnalysisUpdates, nil)
	if err != nil {
		return nil, utils.Wrap(err, "failed to create jar fs")
	}
	fsIns, err := NewFromJarFS(fs)
	if err != nil {
		_ = fs.Close()
		return nil, utils.Wrapf(err, "failed to create jarwar")
	}
	return fsIns, nil
}

// Close releases the underlying archive file handle held by the JarFS/ZipFS.
// This is important on Windows, where an open file cannot be deleted by callers.
func (j *JarWar) Close() error {
	if j.fs != nil {
		return j.fs.Close()
	}
	return nil
}

func (j *JarWar) GetStructDump() string {
	return filesys.DumpTreeView(j.fs)
}

type dumpTask struct {
	visiblePath string
	entryPath   string
	outPath     string
	isClass     bool
}

func (j *JarWar) DumpToLocalFileSystem(dir string) error {
	if utils.GetFirstExistedPath(dir) == "" {
		log.Info("output directory not existed, create it, os.MkdirAll")
		err := os.MkdirAll(dir, 0755)
		if err != nil {
			return utils.Wrap(err, "os.MkdirAll failed")
		}
	}

	var tasks []dumpTask
	if err := j.collectDumpTasks(dir, ".", &tasks, &caseFoldPaths{}); err != nil {
		return fmt.Errorf("archive file system dump failed: %w", err)
	}
	if len(tasks) == 0 {
		return nil
	}

	workers := runtime.GOMAXPROCS(0)
	if workers > 8 {
		workers = 8
	}
	if workers < 1 {
		workers = 1
	}
	if len(tasks) <= 1 || workers == 1 {
		for _, task := range tasks {
			if err := j.executeDumpTask(dir, task); err != nil {
				return fmt.Errorf("archive file system dump failed: %w", err)
			}
		}
		return nil
	}
	if workers > len(tasks) {
		workers = len(tasks)
	}

	var nextIdx atomic.Int64
	var failed atomic.Bool
	var errMu sync.Mutex
	var firstErr error
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for {
				if failed.Load() {
					return
				}
				idx := int(nextIdx.Add(1) - 1)
				if idx >= len(tasks) {
					return
				}
				if err := j.executeDumpTask(dir, tasks[idx]); err != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					errMu.Unlock()
					failed.Store(true)
					return
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return fmt.Errorf("archive file system dump failed: %w", firstErr)
	}
	return nil
}

func (j *JarWar) recordFailedFile(visiblePath string, reason ...string) {
	j.failedFilesLock.Lock()
	if j.failedDecompiledFiles == nil {
		j.failedDecompiledFiles = make(map[string]struct{})
	}
	j.failedDecompiledFiles[visiblePath] = struct{}{}
	if len(reason) > 0 && reason[0] != "" {
		if j.failedFileReasons == nil {
			j.failedFileReasons = make(map[string]string)
		}
		j.failedFileReasons[visiblePath] = reason[0]
	}
	j.failedFilesLock.Unlock()
}

// FailedEntries returns a snapshot of archive entries that failed or panicked
// during best-effort decompilation mapped to their diagnostic reason.
func (j *JarWar) FailedEntries() map[string]string {
	if j == nil {
		return nil
	}
	j.failedFilesLock.RLock()
	defer j.failedFilesLock.RUnlock()
	if len(j.failedDecompiledFiles) == 0 {
		return nil
	}
	out := make(map[string]string, len(j.failedDecompiledFiles))
	for k := range j.failedDecompiledFiles {
		out[k] = j.failedFileReasons[k]
	}
	return out
}

func (j *JarWar) collectDumpTasks(root, directory string, tasks *[]dumpTask, paths *caseFoldPaths) error {
	entries, err := j.fs.ReadDir(directory)
	if err != nil {
		return fmt.Errorf("read archive directory %q: %w", directory, err)
	}
	for _, entry := range entries {
		entryPath := path.Join(directory, javaclassparser.EntryOriginalName(entry))
		info, statErr := j.fs.Stat(entryPath)
		if statErr != nil {
			if j.bestEffort {
				log.Warnf("stat archive entry %q failed: %v", entryPath, statErr)
				j.recordFailedFile(entryPath, statErr.Error())
				continue
			}
			return fmt.Errorf("stat archive entry %q: %w", entryPath, statErr)
		}
		if info.IsDir() {
			outDir := entryPath
			if j.bestEffort {
				outDir = sanitizeBestEffortPath(entryPath)
			} else {
				outDir = disambiguateCaseFoldPath(outDir, paths, true)
			}
			target, joinErr := SafeJoin(root, outDir)
			if joinErr != nil {
				if j.bestEffort {
					log.Warnf("resolve archive directory %q failed: %v", entryPath, joinErr)
					j.recordFailedFile(entryPath, joinErr.Error())
					continue
				}
				return fmt.Errorf("resolve archive directory %q: %w", entryPath, joinErr)
			}
			if !j.bestEffort {
				if mkdirErr := os.MkdirAll(target, 0o755); mkdirErr != nil {
					return fmt.Errorf("create archive directory %q: %w", entryPath, mkdirErr)
				}
			}
			if walkErr := j.collectDumpTasks(root, entryPath, tasks, paths); walkErr != nil {
				if j.bestEffort && !workbudget.Is(walkErr) {
					log.Warnf("walk archive directory %q failed: %v", entryPath, walkErr)
					j.recordFailedFile(entryPath, walkErr.Error())
					continue
				}
				return walkErr
			}
			continue
		}

		isClass := filepath.Ext(entryPath) == ".class"
		outPath := path.Join(directory, entry.Name())
		if isClass {
			outPath = archiveJavaPath(entryPath)
		}
		if j.bestEffort {
			if isClass {
				outPath = sanitizeBestEffortClassPath(outPath)
			} else {
				outPath = sanitizeBestEffortPath(outPath)
			}
		}
		*tasks = append(*tasks, dumpTask{
			visiblePath: entryPath,
			entryPath:   entryPath,
			outPath:     disambiguateCaseFoldPath(outPath, paths, false),
			isClass:     isClass,
		})
	}
	return nil
}

func archiveJavaPath(entry string) string {
	stem := strings.TrimSuffix(entry, path.Ext(entry))
	if strings.HasSuffix(stem, "$-CC") {
		base := path.Base(stem)
		stem = strings.TrimSuffix(stem, base) + class_context.SafeIdentifier(base)
	}
	return stem + ".java"
}

func (j *JarWar) executeDumpTask(root string, task dumpTask) (retErr error) {
	defer func() {
		if r := recover(); r != nil {
			loc := utils.ConcisePanicLocation(3, 4)
			msg := fmt.Sprintf("panic decompiling archive entry %q: %v [%s]", task.entryPath, r, loc)
			j.recordFailedFile(task.visiblePath, msg)
			if j.bestEffort {
				log.Warnf("%s", msg)
				retErr = nil
				return
			}
			retErr = fmt.Errorf("%s", msg)
		}
	}()
	if task.isClass {
		outcome, err := j.fs.ReadClassOutcome(task.entryPath)
		if err != nil {
			j.recordFailedFile(task.visiblePath, err.Error())
			if j.bestEffort && !workbudget.Is(err) {
				log.Warnf("decompile archive entry %q failed: %v", task.entryPath, err)
				return nil
			}
			return fmt.Errorf("decompile archive entry %q: %w", task.entryPath, err)
		}
		if outcome.Folded {
			return nil
		}
		decompiled := outcome.Source
		if err := j.writeFlatFile(root, task.outPath, decompiled); err != nil {
			if j.bestEffort {
				log.Warnf("write archive entry %q failed: %v", task.entryPath, err)
				j.recordFailedFile(task.visiblePath, err.Error())
				return nil
			}
			return fmt.Errorf("write archive entry %q: %w", task.entryPath, err)
		}
		if log.Enabled(log.InfoLevel) {
			var origSize int64
			if info, statErr := j.fs.Stat(task.entryPath); statErr == nil {
				origSize = info.Size()
			}
			lines := bytes.Count(decompiled, []byte{'\n'}) + 1
			log.Infof("Decompiled [%v] - Original size: %d bytes, Decompiled size: %d bytes, Lines of code: %d",
				task.visiblePath, origSize, len(decompiled), lines)
		}
		return nil
	}

	raw, err := j.fs.ReadRawFile(task.entryPath)
	if err != nil {
		if j.bestEffort && !workbudget.Is(err) {
			log.Warnf("read archive entry %q failed: %v", task.entryPath, err)
			j.recordFailedFile(task.visiblePath, err.Error())
			return nil
		}
		return fmt.Errorf("read archive entry %q: %w", task.entryPath, err)
	}
	if err := j.writeFlatFile(root, task.outPath, raw); err != nil {
		if j.bestEffort {
			log.Warnf("write archive entry %q failed: %v", task.entryPath, err)
			j.recordFailedFile(task.visiblePath, err.Error())
			return nil
		}
		return fmt.Errorf("write archive entry %q: %w", task.entryPath, err)
	}
	return nil
}

func (j *JarWar) writeFlatFile(root, name string, data []byte) error {
	var verified *sync.Map
	if j != nil {
		verified = &j.createdDirs
	}
	target, err := safeJoinWithCache(root, name, verified)
	if err != nil {
		return err
	}
	parent := filepath.Dir(target)
	if j == nil {
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	}
	if _, ok := j.createdDirs.Load(parent); !ok {
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return err
		}
		j.createdDirs.Store(parent, struct{}{})
	}
	return os.WriteFile(target, data, 0o644)
}

func writeFlatFile(root, name string, data []byte) error {
	return (*JarWar)(nil).writeFlatFile(root, name, data)
}

func sanitizeBestEffortClassPath(rel string) string {
	slash := strings.ReplaceAll(filepath.ToSlash(rel), "\\", "/")
	slash = strings.TrimPrefix(slash, "./")
	prefix := ""
	rest := slash
	if idx := strings.LastIndex(slash, "!/"); idx >= 0 {
		prefix = sanitizeBestEffortPath(slash[:idx+2])
		rest = slash[idx+2:]
	}
	parts := strings.Split(rest, "/")
	for i := 0; i < len(parts)-1; i++ {
		seg := parts[i]
		if seg == "" || seg == "." || seg == ".." || isBestEffortContainerSegment(seg, i == 0 && prefix == "") {
			continue
		}
		parts[i] = class_context.SafePackageSegment(seg)
	}
	return prefix + sanitizeBestEffortPath(strings.Join(parts, "/"))
}

func isBestEffortContainerSegment(seg string, allowStructuredRoot bool) bool {
	if allowStructuredRoot && seg == structuredSourcesRoot {
		return true
	}
	switch strings.ToUpper(seg) {
	case "WEB-INF", "BOOT-INF", "META-INF":
		return true
	}
	return isArchiveName(seg)
}

func sanitizeBestEffortPath(rel string) string {
	slash := strings.ReplaceAll(filepath.ToSlash(rel), "\\", "/")
	slash = strings.TrimPrefix(slash, "./")
	parts := strings.Split(slash, "/")
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			out = append(out, seg)
			continue
		}
		out = append(out, sanitizeBestEffortSegment(seg))
	}
	return strings.Join(out, "/")
}

func sanitizeBestEffortSegment(seg string) string {
	var b strings.Builder
	b.Grow(len(seg))
	for _, r := range seg {
		if r < 0x20 || strings.ContainsRune(`<>:"|?*`, r) {
			fmt.Fprintf(&b, "_u%04x", r)
			continue
		}
		b.WriteRune(r)
	}
	s := b.String()
	if len(s) > 0 && (s[len(s)-1] == '.' || s[len(s)-1] == ' ') {
		end := len(s)
		for end > 0 && (s[end-1] == '.' || s[end-1] == ' ') {
			end--
		}
		var tb strings.Builder
		tb.WriteString(s[:end])
		for i := end; i < len(s); i++ {
			fmt.Fprintf(&tb, "_u%04x", s[i])
		}
		s = tb.String()
	}
	if s == "" || s == "." || s == ".." {
		return "_"
	}
	stem := s
	if dot := strings.IndexByte(s, '.'); dot >= 0 {
		stem = s[:dot]
	}
	if isWindowsReservedDeviceName(stem) {
		if dot := strings.IndexByte(s, '.'); dot >= 0 {
			s = stem + "_" + s[dot:]
		} else {
			s += "_"
		}
	}
	return s
}

func isWindowsReservedDeviceName(stem string) bool {
	if stem == "" {
		return false
	}
	upper := strings.ToUpper(stem)
	switch upper {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(upper) == 4 && (strings.HasPrefix(upper, "COM") || strings.HasPrefix(upper, "LPT")) {
		d := upper[3]
		return d >= '1' && d <= '9'
	}
	return false
}

type caseFoldPaths struct {
	exactFiles map[string]bool
	used       map[string]bool
	dirs       map[string]string
	next       map[string]int
}

func outputPathFold(path string) string {
	return strings.Map(func(r rune) rune {
		key := unicode.ToUpper(r)
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			key = min(key, unicode.ToUpper(next))
		}
		return key
	}, path)
}

func disambiguateCaseFoldPath(rel string, paths *caseFoldPaths, directory bool) string {
	if paths.used == nil {
		paths.used = make(map[string]bool)
		paths.dirs = make(map[string]string)
		paths.next = make(map[string]int)
		paths.exactFiles = make(map[string]bool)
	}
	if !directory {
		paths.exactFiles[rel] = true
	}
	requested, parent := "", ""
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		requested = path.Join(requested, part)
		isDir := i < len(parts)-1 || directory
		if existing, ok := paths.dirs[requested]; isDir && ok {
			parent = existing
			continue
		}
		candidate := path.Join(parent, part)
		key := outputPathFold(candidate)
		if paths.used[key] {
			n := max(paths.next[parent], 2)
			for ; ; n++ {
				isolation := path.Join(parent, fmt.Sprintf("__case%d", n))
				folded := outputPathFold(isolation)
				if !paths.used[folded] {
					paths.used[folded] = true
					paths.next[parent] = n + 1
					candidate = path.Join(isolation, part)
					key = path.Join(folded, outputPathFold(part))
					break
				}
			}
		}
		paths.used[key] = true
		if isDir {
			paths.dirs[requested] = candidate
		}
		parent = candidate
	}
	return parent
}
