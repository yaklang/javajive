package javaclassparser

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yaklang/javajive/internal/filesys"
	fi "github.com/yaklang/javajive/internal/filesys/filesys_interface"
)

// EntryOriginalName returns the on-disk/archive name of a directory entry
// before any UnifiedFS extension rewriting (e.g. ".class" -> ".java") was
// applied. For non-unified entries it returns entry.Name() unchanged. This
// lets external callers (e.g. yaklang's java_decompiler) recover the ".class"
// name for navigation while still reading the decompiled ".java" content.
func EntryOriginalName(entry fs.DirEntry) string {
	if ude, ok := entry.(*filesys.UnifiedDirEntry); ok {
		return ude.DirEntry.Name()
	}
	return entry.Name()
}

// JarRecursiveParseEnabled reports whether jar recursive parse is enabled.
// nil defaults to true, matching SSA jar_recursive_parse semantics.
func JarRecursiveParseEnabled(enabled *bool) bool {
	if enabled == nil {
		return true
	}
	return *enabled
}

// JarRecursiveParseEnabledFromString parses jar_recursive_parse query values.
// Empty or invalid values default to true.
func JarRecursiveParseEnabledFromString(raw string) bool {
	if raw == "" {
		return true
	}
	enabled, err := strconv.ParseBool(raw)
	if err != nil {
		return true
	}
	return enabled
}

// IsArchiveFile reports whether path points to a Java archive file on disk or inside an archive.
func IsArchiveFile(path string) bool {
	return isArchiveFile(path)
}

// NewExpandedArchiveFileSystemFromLocal opens a local archive (.jar/.war/.ear/.zip)
// and returns an ExpandedZipFS that treats nested archives as directories and
// decompiles .class files on read.
func NewExpandedArchiveFileSystemFromLocal(path string) (fi.FileSystem, error) {
	zipFS, err := filesys.NewZipFSFromLocal(path)
	if err != nil {
		return nil, err
	}
	return NewExpandedZipFS(zipFS, zipFS), nil
}

// NewExpandedArchiveFileSystemFromLocalWithOptions is like
// NewExpandedArchiveFileSystemFromLocal but lets the caller control nested-jar
// recursion.
func NewExpandedArchiveFileSystemFromLocalWithOptions(path string, recursiveParse bool) (fi.FileSystem, error) {
	zipFS, err := filesys.NewZipFSFromLocal(path)
	if err != nil {
		return nil, err
	}
	return NewExpandedZipFSWithOptions(zipFS, zipFS, recursiveParse), nil
}

// NewExpandedArchiveFileSystemFromLocalWithArchiveOptions opens a local archive
// with shared ZipFS/ExpandedZipFS archive budgets, path policy, and TargetRelease.
func NewExpandedArchiveFileSystemFromLocalWithArchiveOptions(path string, recursiveParse bool, opts filesys.ArchiveOptions) (fi.FileSystem, error) {
	zipFS, err := filesys.NewZipFSFromLocalWithOptions(path, filesys.WithArchiveOptions(opts))
	if err != nil {
		return nil, err
	}
	return NewExpandedZipFSWithArchiveOptions(zipFS, zipFS, recursiveParse, opts), nil
}

// NewExpandedLocalFileSystem wraps the OS local filesystem so archive files
// (.jar/.war/.ear/.par/.zip) behave as directories and .class entries are
// served as decompiled Java source.
func NewExpandedLocalFileSystem() fi.FileSystem {
	return NewExpandedLocalFileSystemWithOptions(true)
}

// NewExpandedLocalFileSystemWithOptions is like NewExpandedLocalFileSystem but
// controls nested-jar recursion inside expanded archives.
func NewExpandedLocalFileSystemWithOptions(recursiveParse bool) fi.FileSystem {
	return NewExpandedZipFSWithOptions(filesys.NewLocalFs(), nil, recursiveParse)
}

// NewLocalFileSystemForJarRecursiveParse matches SSA compile semantics for a local
// directory code source: when jarRecursiveParse is false, archives stay opaque files;
// when true, archives are expanded as directories with nested-jar recursion enabled.
func NewLocalFileSystemForJarRecursiveParse(jarRecursiveParse bool) fi.FileSystem {
	if !jarRecursiveParse {
		return filesys.NewLocalFs()
	}
	return NewExpandedLocalFileSystemWithOptions(true)
}

// MaybeWrapExpandedArchiveFS wraps fs when it contains .jar/.war/.zip entries so archives
// are treated as directories (with optional nested-jar recursion).
func MaybeWrapExpandedArchiveFS(fs fi.FileSystem, recursiveParse bool) fi.FileSystem {
	if fs == nil {
		return nil
	}

	var hasArchive bool
	_ = filesys.Recursive(".", filesys.WithFileSystem(fs), filesys.WithFileStat(func(path string, info os.FileInfo) error {
		if info.IsDir() {
			return nil
		}
		if isArchiveFile(path) || strings.EqualFold(filepath.Ext(path), ".class") {
			hasArchive = true
			return filesys.SkipAll
		}
		return nil
	}))
	if !hasArchive {
		return fs
	}

	return NewExpandedZipFSWithOptions(fs, extractZipFSFromFS(fs), recursiveParse)
}

// SetRetainUnprovedSource keeps original members when a javac source certificate
// fails. Jar filesystems opened afterwards inherit it. The default refuses.
func (e *ExpandedZipFS) SetRetainUnprovedSource(enabled bool) {
	if e != nil {
		e.retainUnprovedSource = enabled
	}
}

// RetainsUnprovedSource reports the analysis-source policy for this tree.
func (e *ExpandedZipFS) RetainsUnprovedSource() bool {
	return e != nil && e.retainUnprovedSource
}

// SetDecompileMode configures the source-recovery policy before filesystem access.
func (e *ExpandedZipFS) SetDecompileMode(mode DecompileMode) {
	if e != nil {
		e.decompileMode = mode
	}
}

// DecompileMode returns the configured source-recovery policy.
func (e *ExpandedZipFS) DecompileMode() DecompileMode {
	if e == nil {
		return ""
	}
	return e.decompileMode
}

// SetEnableRecoveryEvidence configures recovery observation before filesystem access.
func (e *ExpandedZipFS) SetEnableRecoveryEvidence(enabled bool) {
	if e != nil {
		e.enableRecoveryEvidence = enabled
	}
}

// RecoveryEvidenceEnabled reports whether recovery observation is enabled.
func (e *ExpandedZipFS) RecoveryEvidenceEnabled() bool {
	return e != nil && e.enableRecoveryEvidence
}

func extractZipFSFromFS(fs fi.FileSystem) *filesys.ZipFS {
	for fs != nil {
		switch v := fs.(type) {
		case *filesys.UnifiedFS:
			fs = v.GetFileSystem()
		case *filesys.ZipFS:
			return v
		default:
			return nil
		}
	}
	return nil
}

func (e *ExpandedZipFS) readArchiveBytes(archivePath string) ([]byte, error) {
	if e.zipFS != nil {
		if data, err := e.zipFS.ReadFile(archivePath); err == nil {
			return data, nil
		}
	}
	// Nested archive path such as test.war/WEB-INF/lib/foo.jar — read from parent archive,
	// not from the host filesystem (that path does not exist on disk).
	if isArchivePath(archivePath) {
		return e.readFileFromArchive(archivePath)
	}
	return e.underlying.ReadFile(archivePath)
}
