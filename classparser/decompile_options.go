package javaclassparser

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/internal/workbudget"
)

// DecompileMode selects a source-recovery policy.
type DecompileMode string

// SourceCompilerProfile names the compiler lowering whose anonymous-class and
// access-bridge metadata must be regenerated. A language --release alone does
// not distinguish a native javac8 compiler from modern javac --release 8.
type SourceCompilerProfile string

const (
	ModernJavac  SourceCompilerProfile = "modern-javac"
	NativeJavac8 SourceCompilerProfile = "javac8"
)

func (p SourceCompilerProfile) effective() SourceCompilerProfile {
	if p == "" {
		return ModernJavac
	}
	return p
}

func (p SourceCompilerProfile) validate(sourceVersion int) error {
	switch p {
	case "", ModernJavac:
		return nil
	case NativeJavac8:
		if sourceVersion == 8 {
			return nil
		}
		return fmt.Errorf("javac8 compiler profile requires explicit source version 8")
	default:
		return fmt.Errorf("unknown source compiler profile %q", p)
	}
}

const (
	Precision     DecompileMode = "precision"
	Compatibility DecompileMode = "compatibility"
)

// RegisteredSourceRewriteOrder reports the retired class and method source rewrite registries.
func RegisteredSourceRewriteOrder() (classOrder []string, methodOrder []string) {
	return nil, nil
}

// DecompileOptions is copied at request entry. No process environment is changed.
type DecompileOptions struct {
	// ValidateSyntax is an optional request-local syntax-only validator.
	ValidateSyntax func(context.Context, string) error
	Mode           DecompileMode
	// MaxAnalysisUpdates bounds method-local reaching-definition work; zero uses the default.
	MaxAnalysisUpdates int
	Resolve            func(internalName string) ([]byte, bool)

	// Context is request-scoped cancellation. Nil means no cancel.
	Context context.Context

	// Limits are request-scoped. Zero fields = unlimited.
	// Shared across all methods of the request; not reset per method.
	Limits Limits

	// TargetRelease is the explicit Java release for multi-release JAR
	// selection (JEP 238). Zero means the base tree only (compatible default).
	TargetRelease int

	// Trace enables structured internal decompiler tracing for this request.
	Trace *TraceConfig

	// DisableRewriteScheduler is retained for compatibility with older callers.
	DisableRewriteScheduler bool

	// Work, if non-nil, is the request-scoped budget shared with archive IO.
	// Nil means DecompileWithOptions constructs a new budget from Limits.
	Work *WorkBudget

	// TargetSourceVersion is the Java language level of reconstructed source (8, 11, 17, 21, ...).
	// Zero means derive from the input class-file major (major-44, minimum 8). T17 uses this
	// for lossless-vs-unsupported capability checks. Future majors are not auto-interpreted
	// as the latest known Java semantics.
	TargetSourceVersion int

	// SourceCompiler selects metadata regeneration, not a runtime or a
	// Multi-Release namespace. Empty retains modern javac behavior. javac8
	// requires TargetSourceVersion=8 and an actual javac8 rebuild oracle.
	SourceCompiler SourceCompilerProfile
	// Only a JarSourceArtifact can grant postcompile field metadata recovery.
	// This capability is never constructed by a plain-source public request.
	sourceFieldMetadata       *sourceFieldMetadataAuthority
	sourceLambdaMetadata      *sourceLambdaMetadataAuthority
	sourceConstructorLowering *sourceConstructorLoweringAuthority
	// Header policy for one physical source root. Native ownership readers
	// may retain this exact root's ClassFile access without borrowing any
	// executable lowering authority. Copied lexical child options do not match.
	reconstructionPhysicalRoot *ClassObject

	// RetainUnprovedSource keeps the original member when a javac source
	// certificate fails but the bytecode still has a body or a unique target.
	// Analyzers that only parse the text use it. It does not make the text
	// recompilable and it does not replace a refused body with a compiler factory.
	// The default remains an explicit refusal.
	RetainUnprovedSource bool

	// EnableShadowIR builds a read-only MethodIR snapshot after SemanticCFG.
	// The old printer remains the default source path. Default false.
	EnableShadowIR bool

	// EnableRecoveryEvidence records bounded, request-local observations of
	// existing recovery rules. It grants no additional rewrite permission.
	EnableRecoveryEvidence bool

	// InlineInnerClasses resolves binary inner-class '$' references using
	// InnerClasses / NestMembers attributes and inlines same-compilation-unit
	// member classes (including static nested classes, enums, records, sealed
	// hierarchies, and synthetic enum-switch tables) into the decompiled outer
	// class so single-class source output compiles cleanly with javac.
	InlineInnerClasses bool
}

type DecompileDiagnostic struct {
	Code    string `json:"code"`
	Method  string `json:"method,omitempty"`
	Rule    string `json:"rule,omitempty"`
	Message string `json:"message"`
}
type RewriteRecord struct {
	Rule       string `json:"rule"`
	Phase      string `json:"phase"`
	BeforeHash string `json:"before_hash"`
	AfterHash  string `json:"after_hash"`
}
type DecompileResult struct {
	Members                   []MemberRecord                  `json:"members"`
	Shadow                    []core.ShadowObservation        `json:"shadow"`
	Syntax                    ValidationObservation           `json:"syntax"`
	Source                    string                          `json:"source"`
	Mode                      DecompileMode                   `json:"mode"`
	InputHash                 string                          `json:"input_hash"`
	Status                    string                          `json:"status"`
	StubMethods               []string                        `json:"stub_methods"`
	RulesApplied              []RewriteRecord                 `json:"rules_applied"`
	Diagnostics               []DecompileDiagnostic           `json:"diagnostics"`
	EffectiveConfig           *EffectiveConfig                `json:"effective_config,omitempty"`
	ShadowIRHash              string                          `json:"shadow_ir_hash,omitempty"`
	ShadowIRVersion           uint64                          `json:"shadow_ir_version,omitempty"`
	RecoveryEvidence          []RecoveryObligationObservation `json:"recovery_evidence,omitempty"`
	RecoveryEvidenceEnabled   bool                            `json:"recovery_evidence_enabled,omitempty"`
	RecoveryEvidenceTruncated bool                            `json:"recovery_evidence_truncated,omitempty"`
}

// EffectiveConfig is the request-local snapshot of policy actually used.
// complete does not mean compile, JVM verify, or behavioral equivalence.
type EffectiveConfig struct {
	Mode               DecompileMode `json:"mode"`
	MaxAnalysisUpdates int           `json:"max_analysis_updates"`
	TargetRelease      int           `json:"target_release"`
	Limits             Limits        `json:"limits"`
	// DisableRewriteScheduler is retained for compatibility with older callers.
	DisableRewriteScheduler bool                  `json:"disable_rewrite_scheduler,omitempty"`
	Resolver                bool                  `json:"resolver"`
	SourceCompiler          SourceCompilerProfile `json:"source_compiler,omitempty"`
}

func effectiveConfigOf(options DecompileOptions) *EffectiveConfig {
	return &EffectiveConfig{
		Mode:                    options.Mode,
		MaxAnalysisUpdates:      options.MaxAnalysisUpdates,
		TargetRelease:           options.TargetRelease,
		Limits:                  options.Limits,
		DisableRewriteScheduler: options.DisableRewriteScheduler,
		Resolver:                options.Resolve != nil,
		SourceCompiler:          options.SourceCompiler,
	}
}

// DecompileWithOptions provides an explicit policy and degradation evidence.
// Compilation, JVM verification and behavioral equivalence are intentionally
// not success fields here: only an external execution harness can measure them.
func DecompileWithOptions(data []byte, options DecompileOptions) (result DecompileResult, err error) {
	result, _, err = decompileWithBudget(data, options)
	return result, err
}

func decompileWithBudget(data []byte, options DecompileOptions) (result DecompileResult, budget *workbudget.Budget, err error) {
	options = copyDecompileOptions(options)
	if options.Mode == "" {
		options.Mode = Precision
	}
	result = DecompileResult{
		Mode:                    options.Mode,
		Status:                  "invalid_input",
		EffectiveConfig:         effectiveConfigOf(options),
		RecoveryEvidenceEnabled: options.EnableRecoveryEvidence,
	}
	if options.Mode != Precision && options.Mode != Compatibility {
		return result, nil, fmt.Errorf("unknown decompile mode %q", options.Mode)
	}
	if err := options.SourceCompiler.validate(options.TargetSourceVersion); err != nil {
		return result, nil, err
	}
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("decompile: %v", v)
			if budget != nil && budget.Err() != nil {
				err = budget.Err()
				result.Status = statusForDecompileError(err)
				result.Source = ""
				return
			}
			if result.Status != "invalid_input" {
				result.Status = "unsupported"
			}
		}
	}()
	if options.MaxAnalysisUpdates < 0 {
		return result, nil, fmt.Errorf("negative analysis budget")
	}
	if err := options.Limits.Validate(); err != nil {
		return result, nil, err
	}
	budget = options.Work
	if budget == nil {
		budget = workbudget.New(options.Context, options.Limits)
	}
	if err := budget.CheckContext(options.Context); err != nil {
		result.Status = statusForDecompileError(err)
		return result, budget, err
	}
	// Cancellation and input admission precede hashing and all parser allocations.
	reader, err := NewClassReaderWithBudget(data, budget)
	if err != nil {
		result.Status = statusForDecompileError(err)
		return result, budget, err
	}
	reader.context = options.Context
	result.InputHash = fmt.Sprintf("%x", sha256.Sum256(data))
	obj, err := parseWithReader(reader)
	if err != nil {
		result.Status = StatusClassifies(err)
		if workbudget.Is(err) {
			result.Status = statusForDecompileError(err)
		}
		return result, budget, err
	}
	// Parse remains permissive for unknown versions so structural callers can
	// inspect them. A decompile request, however, must not silently apply
	// Java-21 source semantics to a classfile outside the supported range.
	if err := ValidateSupportedClassMajor(obj.MajorVersion); err != nil {
		result.Status = "unsupported"
		return result, budget, err
	}
	if err := ValidateClassMinor(obj.MajorVersion, obj.MinorVersion); err != nil {
		if strings.Contains(err.Error(), "unsupported_classfile_preview") {
			result.Status = "unsupported"
		} else {
			result.Status = "invalid_input"
		}
		return result, budget, err
	}
	result.Members = newMemberLedger(obj)
	result.Syntax = ValidationObservation{Status: "not_run"}
	defer func() {
		finalizeMemberStatus(&result)
		if err == nil {
			observeSyntax(&result, options)
		}
	}()
	result.Status = "unsupported"
	d := NewClassObjectDumper(obj)
	d.options = options
	d.report = &result
	d.Work = budget
	d.foldSiblingResolver = wrapResolve(options.Context, budget, options.Resolve)
	result.Source, err = d.DumpClass()
	if err == nil {
		if budget != nil && budget.Err() != nil {
			err = budget.Err()
		} else if options.Context != nil && options.Context.Err() != nil {
			err = options.Context.Err()
		}
	}
	if err != nil {
		result.Status = statusForDecompileError(err)
		if result.Status == "resource_limit" || result.Status == "canceled" {
			result.Source = ""
		}
		if result.Status == "complete" || result.Status == "" {
			result.Status = "unsupported"
		}
		applyBootstrapCapabilities(&result, d)
		noteUnsupportedBootstraps(&result, obj)
		return result, budget, err
	}
	result.Status = "complete"
	if d.overloadFamilyUnproven || (d.FuncCtx != nil && d.FuncCtx.OverloadFamilyUnproven) {
		result.Status = "unsupported"
		d.appendDiagnostic(DecompileDiagnostic{
			Code:    "overload_family_unknown",
			Message: "external overload family was not fully resolved; reconstructed binding is unverified",
		})
	}
	if len(result.StubMethods) > 0 || d.typeAnnosUnsupported || d.enumParameterMetadataUnsupported || d.hasCrossingExceptionHandlers {
		if result.Status == "complete" {
			result.Status = "partial"
		}
	}
	applyBootstrapCapabilities(&result, d)
	noteUnsupportedBootstraps(&result, obj)
	if err := budget.CheckContext(options.Context); err != nil {
		result.Status = statusForDecompileError(err)
		result.Source = ""
		return result, budget, err
	}
	return result, budget, nil
}
