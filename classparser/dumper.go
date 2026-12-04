package javaclassparser

import (
	"errors"
	"fmt"

	"io"
	"maps"
	"os"
	"regexp"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	utils2 "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/rewriter"

	"github.com/samber/lo"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/javaliteral"
	"github.com/yaklang/javajive/internal/log"
	"github.com/yaklang/javajive/internal/utils"
	"github.com/yaklang/javajive/internal/workbudget"
)

// cachedCompatibilityRegexp reuses immutable pattern objects across classes
// and methods. Compatibility passes compile constant and name-derived patterns
// inside per-method functions; without this cache a large class recompiles the
// same pattern for every method it visits. The cache is bounded because a
// long-running host can see arbitrarily many derived local names.
var compatibilityRegexpCache sync.Map // string -> *regexp.Regexp
var compatibilityRegexpCacheCount atomic.Int64

const maxCachedCompatibilityRegexps = 1024

func cachedCompatibilityRegexp(pattern string) *regexp.Regexp {
	if cached, ok := compatibilityRegexpCache.Load(pattern); ok {
		return cached.(*regexp.Regexp)
	}
	compiled := regexp.MustCompile(pattern)
	if compatibilityRegexpCacheCount.Load() < maxCachedCompatibilityRegexps {
		actual, loaded := compatibilityRegexpCache.LoadOrStore(pattern, compiled)
		if !loaded {
			compatibilityRegexpCacheCount.Add(1)
		}
		return actual.(*regexp.Regexp)
	}
	return compiled
}

type ClassObjectDumper struct {
	serializableReferenceReady            bool
	serializableReferencePlan             *serializableReferenceProtocol
	serializableReferencePackets          map[int]*serializableReferencePacket
	serializableReferenceEmissions        map[*serializableReferencePacket]*serializableReferenceEmission
	serializableReferenceFingerprintCount int
	serializableReferenceSourceClosed     bool
	compilerReferenceFactorySeen          bool
	methodSourceRequestSerial             uint64
	lambdaMethodSourceBodies              map[*MemberInfo]*lambdaMethodSourceReceipt
	lambdaAnonymousScopes                 map[*nativeAnonymousClass]*lambdaAnonymousSourceScope
	sourceDeclarationAccess               uint16
	sourceDeclarationAccessKnown          bool
	nativeSourceAssertions                *nativeMemberAssertion
	nativeAssertionInitProjection         *nativeMemberAssertion
	nativeStandaloneAssertion             *nativeStandaloneAssertion
	nativeStandaloneAssertionOff          bool
	originalInitializerStatus             map[string]bool
	originalInitializerStatusReady        bool
	nativeMemberLookup                    func(string) *nativeMemberClass
	nativeFreshCaller                     *nativeFreshCallerIdentity
	nativeMemberCalls                     map[string]map[int]*nativeMemberAllocation
	nativeMemberBody                      []statements.Statement
	nativeConstructorEnclosing            *values.JavaRef
	nativeSourceNamesReady                bool
	nativeMemberChecks                    map[string]map[int]bool
	nativeEnumConstantCurrent             *nativeEnumConstantBody
	flatEnumConstantCurrent               *nativeEnumConstantBody
	nativeEnumBacking                     *nativeEnumBackingSource
	rawAssertionStorage                   *sourceAssertionStoragePlan
	constructorLowerings                  map[string]*sourceConstructorLoweringPlan
	nativeCheckedEscapeRecorder           checkedEscapeSourceRecorder
	nativeMemberRoot                      *nativeMemberFamily
	nativeMethodLocalCurrent              *nativeMethodLocalClass
	nativeMethodLocalPlacements           map[statements.Statement][]string
	nativeMemberCurrent                   *nativeMemberClass
	nativeAnonymousLambdaCurrent          *nativeMemberClass
	nativeRegistrationScope               *nativeMemberRegistrationScope
	nativeRenderedMemberNames             []string
	nativeMemberUnitPrefix                string
	nativeAnonymousForest                 *nativeAnonymousForest
	nativeAnonymousBindings               map[string]string
	nativeAnonymousRoot                   *nativeAnonymousFamily
	sourceLambdaMembers                   []sourceLambdaMemberPublication
	sourceConstructorMembers              []sourceConstructorMemberPublication
	sourceFlatEnumBodies                  []sourceFlatEnumPublication
	sourceFlatEnumPackets                 []enumLambdaConstantPacket
	sourceFlatEnumPacketSeal              []enumLambdaConstantPacket
	nativeCaptureFields                   map[string]string
	nativeCapturedReads                   map[string]map[int]string
	nativeTypeParams                      []string
	nativeCaptureFailed                   bool
	nativeCaptureTypes                    map[string]types.JavaType
	nativeOuterContext                    *class_context.ClassContext

	options DecompileOptions
	report  *DecompileResult
	// Survives releaseClassDumpScratch. Completion hooks run after DumpClass
	// returns, when the scratch maps are already gone.
	recordReconstructionOK  bool
	patternReconstructionOK bool
	rewriteSeen             map[string]bool
	// Rewrite scheduler state. The index is valid only for rewriteIndex.source
	// at rewriteEpoch; every accepted source mutation advances the epoch and
	// clears the index. Hash values are SHA-256 over source strings and are
	// reused only while the exact string is in the bounded memo.
	rewriteEpoch          uint64
	rewriteIndex          *rewriteApplicabilityIndex
	rewriteHashes         map[string]string
	rewriteSchedulerStats rewriteSchedulerMetrics
	// rewriteSchedulerDisabled is a test/benchmark override alongside
	// DecompileOptions.DisableRewriteScheduler.
	rewriteSchedulerDisabled bool
	Work                     *workbudget.Budget
	diagTruncated            bool
	// Set by actual degraded output, never by scanning user literals/comments.
	sourceDegraded                  bool
	overloadFamilyUnproven          bool
	reconciledGenericSuperInterface bool
	overloadUnknownSeen             map[string]bool
	// Set only inside one constructor effect proof after checking the exact
	// final receiver and its complete original finalizer ancestry.
	constructorReceiverFinalizerSilent bool
	constructorProfileEvidence         *constructorProfileEvidence
	constructorMotionRefusal           **RecoveryMotionRefusal
	// typeAnnosUnsupported is set when a legal type annotation cannot be
	// placed on a declaration (code-offset/local/inner path).
	typeAnnosUnsupported bool
	// Generated enum factories have no source parameter declarations. Their
	// executable protocol may be proved while original named parameters still
	// require compiler metadata configuration; never report that case complete.
	enumParameterMetadataUnsupported bool

	obj           *ClassObject
	FuncCtx       *class_context.ClassContext
	ClassName     string
	PackageName   string
	CurrentMethod *MemberInfo
	ConstantPool  []ConstantInfo
	deepStack     *utils.Stack[int]
	MethodType    *types.JavaFuncType
	lambdaMethods map[string][]string
	// lambdaCaptureCount records, per synthetic lambda impl method (keyed by name+descriptor),
	// how many leading parameters are captured variables that javac prepended to the impl
	// signature. They are not lambda parameters: DumpMethodWithInitialId drops them from the arrow
	// parameter list and renames them to capture placeholders that the invokedynamic call site
	// resolves to the actual captured values.
	lambdaCaptureCount map[string]int
	// lambdaCaptureTypes records the static types at the invokedynamic call site. A synthetic
	// lambda impl method has no generic Signature and its descriptor erases leading capture
	// parameters (Function<? super T, R> becomes raw Function). Before simulating that hidden
	// method, project same-erasure parameterized capture types back onto those parameters so its
	// body is rendered under the source-level generic contract.
	lambdaCaptureTypes                map[string][]types.JavaType
	nativeLambdaLocalSources          map[string]*nativeLambdaLocalCaptureSource
	nativeLambdaFactorySources        map[*nativeLambdaLocalCaptureSite]*nativeLambdaLocalCaptureSource
	nativeLambdaBodySite              *nativeLambdaLocalCaptureSite
	nativeLambdaCaptureParameterNames map[*MemberInfo][]nativeLambdaCaptureNameDemand
	nativeLambdaFactoryParameterNames map[*MemberInfo]map[string]bool
	nativeLambdaBodyCapturedValues    []values.JavaValue
	lambdaMethodRendering             *lambdaMethodEmission
	// lambdaLocalSeq hands each original lambda implementation a unique id so its locals can be renamed
	// into a private `lv<seq>_<n>` namespace. A lambda arrow body is spliced INLINE into the
	// enclosing method, and Java forbids a local declared in the lambda body from shadowing a
	// local/parameter of the enclosing scope (or a captured variable, which resolves to an
	// enclosing `varN`). The fresh-root id namespace gives lambda locals var0,var1,... that collide
	// with the enclosing method's var0,var1,..., producing "variable varN is already defined".
	// Renaming them per-lambda eliminates the collision; nested lambdas are dumped first and already
	// carry their own `lv<innerseq>` names, so the outer rename (matching only `varN`) never touches
	// them. See renameLambdaBodyLocals.
	lambdaLocalSeq        int
	lambdaLocalNamespaces map[*MemberInfo]int
	// lambdaDepth is the current lexical nesting depth of lambda bodies being dumped. A nested lambda
	// body is rendered EAGERLY while its enclosing lambda's bytecode is still being parsed (the
	// invokedynamic that materialises the inner arrow runs inside the outer's ParseBytesCode), so the
	// enclosing lambda's own parameters are not yet named when the inner picks its parameter names.
	// javac forbids a lambda parameter from shadowing an enclosing lambda parameter ("variable l0 is
	// already defined"), so a flat `l0,l1,...` scheme collides for nested lambdas.
	// Use `l<depth>_<i>` for parameters of lambdas at depth >= 2.
	// nesting strictly increases depth, and two lambdas at the SAME depth are always siblings in
	// DISJOINT scopes (safe to share names). Top-level lambdas (depth 1) keep `l<i>`, so the common
	// case is byte-for-byte unchanged. See DumpMethodWithInitialId. Kill-switch:
	// legacy option restores the flat `l<i>` naming.
	lambdaDepth       int
	fieldDefaultValue map[string]string
	// enumConstantSourceName maps a bytecode ACC_ENUM field to the distinct
	// denotable Enum name string. Empty means the field name is the constant.
	enumConstantSourceName map[string]string
	// enumSyntheticBackingField is the values() array proved by the enum
	// protocol. Source regenerates it as $VALUES, so the original spelling is
	// not emitted.
	enumSyntheticBackingField string
	// descriptorSourceProjection renders a flattened class with missing lexical
	// generic metadata from its original physical descriptors, retaining bridges
	// which a raw supertype cannot regenerate from generic source.
	descriptorSourceProjection bool
	// renderEnumAsClass keeps an ACC_ENUM type's fields and methods when its
	// constant headers are not the javac new/invokespecial protocol. The enum
	// keyword is dropped so the original bodies can be parsed as a class.
	renderEnumAsClass bool
	// enumProvedConstantBodies maps a bytecode constant field to the renamed
	// class that holds its body. enumMarkerDescriptors are the synthetic
	// access bridges those bodies call; source regenerates both.
	enumProvedConstantBodies       map[string]string
	enumConstantBodyMarker         string
	enumMarkerDescriptors          map[string]bool
	interfaceInitializerHelpers    []*dumpedMethods
	interfaceLambdaInitializer     *interfaceLambdaInitializerReceipt
	constructorBoundaryHelpers     []*dumpedMethods
	privateNestOwnPlan             *privateNestPlan
	nestPrivateUsesKnown           bool
	nestPrivateUses                map[nestPrivateUseKey]bool
	dumpedMethodsSet               map[string]*dumpedMethods
	ordinaryConstructorClassSource *ordinaryConstructorClassSourceReceipt
	// Performance hint only; the actual publication spans still prove ownership.
	ordinaryConstructorEmissionSeen bool
	lambdaInitializerFactorySeen    bool // requirement latch; never a source permission
	// aggressive marks that the CURRENT method dump is a second attempt for a method whose
	// conservative decompilation already failed. While set, the decompiler enables higher-risk
	// reconstruction paths (relaxed structuring, node-duplication, synthetic rebuilds). It is
	// toggled per-method by aggressiveRedumpMethod and is otherwise always false, so methods that
	// decompile cleanly on the first pass are never affected (zero regression by construction).
	aggressive bool
	// aggressiveRetried records methods (name+desc) already attempted in aggressive mode, so a
	// method that reaches both degradation points (DumpMethods and degradeInvalidMethods) is
	// re-decompiled at most once; the aggressive path is deterministic, so repeating is pointless.
	aggressiveRetried map[string]bool
	// fieldStoreTotals counts, per field name, how many putfield/putstatic targets it has across
	// ALL of this class's <init> and <clinit> bodies. It is computed lazily (and cached) by a
	// read-only opcode pre-scan and is used to suppress field-initializer hoisting for blank-final
	// fields that are assigned in more than one place (multiple constructors or multiple branches),
	// which would otherwise emit an illegal double assignment to a final field. A nil map means the
	// pre-scan has not run yet; an entry of 0 means "not seen", so callers treat <=1 as hoistable.
	fieldStoreTotals map[string]int
	// methodReturnTypes maps a same-class method name to its rendered return type, used by the
	// generated-local safety net to recover the type of a reference local that only receives its
	// value through an embedded assignment `(v = m(...)) != null`. Names that are overloaded with
	// DIFFERENT return types are omitted (ambiguous). Built lazily and cached.
	methodReturnTypes map[string]string
	// bootstrapReports accumulates T17 invokedynamic/condy dispatch outcomes across methods.
	bootstrapReports []core.DispatchResult
	// recordSkipMethods, when set by TryRecordLayout, suppresses default record members.
	recordSkipMethods map[string]bool
	recordSkipFields  map[string]bool
	recordKeyword     string

	// foldSiblingResolver, when non-nil, resolves a sibling class's raw bytes by its binary internal
	// name (slash form, e.g. "ev/EnumBody$1"). It is the hook that enables enum constant-body
	// CROSS-CLASS folding: a constant-specific class body is compiled by javac into a synthetic
	// `Outer$N` subclass, and the only legal Java is to inline that subclass's members back into the
	// enum constant (`CONST { ...body... }`). The standalone single-class entry (Decompile) leaves
	// this nil, so folding is OFF and per-class output is byte-for-byte unchanged (zero regression by
	// construction); only the multi-class entry (DecompileWithResolver / jar path) sets it.
	foldSiblingResolver func(internalName string) ([]byte, bool)
	// Declaration-only inputs are not members of the flattened output family.
	declarationResolver func(internalName string) ([]byte, bool)
	// Archive lookup preserves declaration identity without proving nested source layout.
	archiveDeclarationResolver func(internalName string) ([]byte, bool)
	// Java8 inner source bodies cannot declare static helper methods.
	sourceInnerClassBody bool
	readOnlyCodeOps      map[*CodeAttribute][]*core.OpCode
}

// readOnlyCodeOpcodes decodes and caches read-only opcodes per CodeAttribute
// for proof passes that inspect bytecode without building statements. Callers
// must never mutate the returned slice or its OpCode elements.
func (c *ClassObjectDumper) readOnlyCodeOpcodes(code *CodeAttribute) ([]*core.OpCode, error) {
	if code == nil {
		return nil, fmt.Errorf("nil code attribute")
	}
	if c != nil && c.readOnlyCodeOps != nil {
		if ops, ok := c.readOnlyCodeOps[code]; ok {
			return ops, nil
		}
	}
	ops, err := core.DecodeOpcodesReadOnly(code.Code)
	if err != nil {
		return nil, err
	}
	if c != nil {
		if c.readOnlyCodeOps == nil {
			c.readOnlyCodeOps = make(map[*CodeAttribute][]*core.OpCode, 8)
		}
		c.readOnlyCodeOps[code] = ops
	}
	return ops, nil
}

func (c *ClassObjectDumper) GetConstructorMethodName() string {
	if c.nativeMethodLocalCurrent != nil {
		return c.nativeMethodLocalCurrent.owner.name
	}
	if c.nativeMemberCurrent != nil {
		return c.nativeMemberCurrent.name
	}
	if c.PackageName == "" {
		return c.ClassName
	}
	after, ok := strings.CutPrefix(c.ClassName, c.PackageName+".")
	if ok {
		return after
	}
	log.Error("GetConstructorMethodName failed")
	return ""
}
func NewClassObjectDumper(obj *ClassObject) *ClassObjectDumper {
	return &ClassObjectDumper{
		obj:                obj,
		ConstantPool:       obj.ConstantPool,
		deepStack:          utils.NewStack[int](),
		lambdaMethods:      map[string][]string{},
		lambdaCaptureCount: map[string]int{},
		lambdaCaptureTypes: map[string][]types.JavaType{},
		fieldDefaultValue:  map[string]string{},
		dumpedMethodsSet:   map[string]*dumpedMethods{},
		aggressiveRetried:  map[string]bool{},
	}
}
func (c *ClassObjectDumper) TabNumber() int {
	return c.deepStack.Peek()
}
func (c *ClassObjectDumper) GetTabString() string {
	return strings.Repeat("\t", c.deepStack.Peek())
}
func (c *ClassObjectDumper) Tab() {
	pre := c.deepStack.Peek()
	if pre == 0 {
		c.deepStack.Push(1)
	} else {
		c.deepStack.Push(pre + 1)
	}
}
func (c *ClassObjectDumper) UnTab() {
	c.deepStack.Pop()
}

// selfInnerClassAccessFlags returns the inner_class_access_flags this class carries in its own
// InnerClasses entry (the entry whose inner_class_info refers to this very class), with ok=false when
// no such entry exists. For a nested type the top-level ClassFile access_flags omit its real
// visibility (a public nested type's own access_flags lack ACC_PUBLIC); the authoritative visibility
// is in the InnerClasses attribute. javap reads exactly this to print `public` for a nested type.
func (c *ClassObjectDumper) selfInnerClassAccessFlags() (uint16, bool) {
	return innerSelfAccessFlags(c.obj)
}

// nestDemotePrivate retains the existing flattened-nest compatibility fallback
// only when the classfile can actually grant peer private access. InnerClasses
// and '$' names are lexical evidence, not VM access permission. Legacy peers
// instead invoke original accessor methods; widening their private fields,
// static methods or constructors changes the original declaration contract.
// =1.
func (c *ClassObjectDumper) nestDemotePrivate() bool {
	if c.obj == nil || c.obj.MajorVersion < 55 ||
		(!hasOriginalNestAttribute(c.obj, "NestHost") && !hasOriginalNestAttribute(c.obj, "NestMembers")) {
		return false
	}
	// A capture view is emitted within a proved original lexical declaration.
	// It has no flattened-sibling access gap to justify widening private fields.
	if c.nativeCaptureFields != nil || c.nativeMethodLocalCurrent != nil || c.nativeMemberCurrent != nil || c.nativeEnumConstantCurrent != nil || c.nativeMemberRoot != nil && c.nativeMemberRoot.owner == c.obj.GetClassName() {
		return false
	}

	if strings.Contains(c.obj.GetClassName(), "$") {
		return true
	}
	return c.enclosesNestedTypes()
}

func (c *ClassObjectDumper) enclosesNestedTypes() bool {
	self := c.obj.GetClassName()
	if self == "" {
		return false
	}
	prefix := self + "$"
	for _, attr := range c.obj.Attributes {
		ic, ok := attr.(*InnerClassesAttribute)
		if !ok {
			continue
		}
		for _, e := range ic.Classes {
			if e == nil {
				continue
			}
			if e.InnerClassInfoIndex != 0 {
				name, err := c.obj.getUtf8(e.InnerClassInfoIndex)
				if err == nil && (name == prefix || strings.HasPrefix(name, prefix)) {
					return true
				}
			}
			if e.OuterClassInfoIndex != 0 {
				outer, err := c.obj.getUtf8(e.OuterClassInfoIndex)
				if err == nil && outer == self {
					return true
				}
			}
		}
	}
	return false
}

// superIsOwnFormalFlattenedSibling reports whether this class's direct superclass is a flattened
// `$`-named SIBLING (same top-level nest) that declares its OWN formal type parameters. That is exactly
// the shape of ConcurrentReferenceHashMap$1..$5 extends ConcurrentReferenceHashMap$Task<T>: the super
// (Task<T>) went through the own-formal raw-erase path (case a) and rendered its method params raw
// (`execute(Reference, Entry)`), so a subclass override rendered with the injected `<K,V>` generics
// (`execute(Reference<K,V>, Entry<K,V>)`) would clash ("same erasure, yet neither overrides"). Erasing
// the subclass's override params to match restores the override. Requires foldSiblingResolver (a
// single-class decompile cannot see the sibling, and there the injection+clash do not both arise the
// same way). A super whose formal-param set is EMPTY (no-own-formal, or a raw JDK class) is rejected:
// it declares+renders those vars generically, so erasing here would instead CREATE a clash.
func (c *ClassObjectDumper) superIsOwnFormalFlattenedSibling() bool {
	if c.foldSiblingResolver == nil {
		return false
	}
	super := c.obj.GetSupperClassName()
	if super == "" || !strings.Contains(super, "$") {
		return false
	}
	self := strings.ReplaceAll(c.obj.GetClassName(), ".", "/")
	// Same top-level nest: both share the substring up to the first '$'.
	topOf := func(n string) string {
		if i := strings.IndexByte(n, '$'); i >= 0 {
			return n[:i]
		}
		return n
	}
	if topOf(self) != topOf(super) {
		return false
	}
	data, ok := c.foldSiblingResolver(super)
	if !ok || len(data) == 0 {
		return false
	}
	sObj, err := c.parseResolved(data)
	if err != nil {
		return false
	}
	if flags, ok := innerSelfAccessFlags(sObj); ok && flags&StaticFlag != 0 {
		return false
	}
	for _, attr := range sObj.Attributes {
		if sa, ok := attr.(*SignatureAttribute); ok {
			if sig, err := sObj.getUtf8(sa.SignatureIndex); err == nil && sig != "" {
				return len(types.ClassFormalTypeParamNames(sig)) > 0
			}
			break
		}
	}
	return false
}

// innerSelfAccessFlags returns the inner_class_access_flags obj carries in the InnerClasses entry that
// refers to obj itself, with ok=false when none exists. Free-function form of selfInnerClassAccessFlags
// so it can also be applied to a sibling class parsed on the fly.
func innerSelfAccessFlags(obj *ClassObject) (uint16, bool) {
	self := obj.GetClassName()
	if self == "" {
		return 0, false
	}
	for _, attr := range obj.Attributes {
		ic, ok := attr.(*InnerClassesAttribute)
		if !ok {
			continue
		}
		for _, e := range ic.Classes {
			if e == nil || e.InnerClassInfoIndex == 0 {
				continue
			}
			name, err := obj.getUtf8(e.InnerClassInfoIndex)
			if err != nil {
				continue
			}
			if name == self {
				return e.InnerClassAccessFlags, true
			}
		}
	}
	return 0, false
}

// computeSamePkgFQNames scans the constant pool for CONSTANT_Class entries and returns the set of
// SafeIdentifier'd simple type names that (a) occur in THIS class's own package AND (b) also occur in
// some OTHER package. Such a same-package type is shadowed by the single-type-import the other-package
// type gets (JLS 7.5.1), so its bare simple name must be rendered fully-qualified. Being constant-pool
// based, the result is independent of body render order (the streaming importer could otherwise decide
// too late). Returns nil (strict no-op) when the kill-switch is set, the pool is unavailable, or no
// cross-package simple-name clash exists -- the common case.=1.
// extractDescriptorClassNames pulls every reference-type internal name out of a JVM descriptor or
// generic Signature string. A reference type is spelled `L<binary/name>;` in a descriptor and
// `L<binary/name>...` (terminated by `;`, `<`, or `.`) inside a generic Signature. Type variables
// (`T...;`), primitives, and array markers are naturally skipped because they do not start with `L`.
// The returned names are slash-separated with no leading `L` / trailing terminator. Over-matching a
// non-descriptor Utf8 (e.g. a string constant that happens to contain `Lfoo/Bar;`) at worst adds a
// harmless extra type to the clash scan.
func extractDescriptorClassNames(s string) []string {
	var out []string
	for i := 0; i < len(s); i++ {
		if s[i] != 'L' {
			continue
		}
		j := i + 1
		for j < len(s) {
			ch := s[j]
			if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') ||
				ch == '_' || ch == '/' || ch == '$' {
				j++
				continue
			}
			break
		}
		// A valid reference type must be terminated by ';', '<' (generic args), or '.' (inner type in
		// a signature) and must contain a package separator to matter for a cross-package clash.
		if j < len(s) && (s[j] == ';' || s[j] == '<' || s[j] == '.') {
			name := s[i+1 : j]
			if strings.Contains(name, "/") {
				out = append(out, name)
			}
		}
		i = j
	}
	return out
}

// forEachReferencedTypeName visits every referenced type of this class. (1)
// CONSTANT_Class entries (new/checkcast/instanceof/method+field owners),
// stripping any array descriptor prefix. (2) EVERY Utf8 entry: method/field
// descriptors and generic Signatures embed referenced types as
// `L<binary-name>;` (or `L<binary-name><...>` in a signature), and a
// same-package type used ONLY as a method return/parameter (e.g. the return
// type of an inherited or cross-class method) appears there but NOT as a
// CONSTANT_Class.
// Scanning both is a superset; over-inclusion only ever FQ-qualifies a
// same-package name that also genuinely occurs in another package, which is
// always legal Java. (3) A zero catch type supplies Throwable even when no CP
// class references it. Nested types keep their `$` (binary) spelling.
func (c *ClassObjectDumper) forEachReferencedTypeName(visit func(binary string)) {
	if c.obj == nil || c.obj.ConstantPoolManager == nil {
		return
	}
	record := func(binary string) {
		// binary is a slash-separated internal name (no leading L / trailing ;), possibly nested
		// (Outer$Inner). It must carry a package ('/') for a cross-package clash to be possible.
		if binary == "" || !strings.Contains(binary, "/") {
			return
		}
		visit(binary)
	}
	for _, ci := range c.obj.ConstantPool {
		switch e := ci.(type) {
		case *ConstantClassInfo:
			u := c.obj.ConstantPoolManager.GetUtf8(int(e.NameIndex))
			if u == nil {
				continue
			}
			bin := u.Value
			for strings.HasPrefix(bin, "[") {
				bin = bin[1:]
			}
			if strings.HasPrefix(bin, "L") && strings.HasSuffix(bin, ";") {
				bin = bin[1 : len(bin)-1]
			}
			if strings.ContainsAny(bin, "[;<") {
				continue
			}
			record(bin)
		case *ConstantUtf8Info:
			for _, name := range extractDescriptorClassNames(e.Value) {
				record(name)
			}
		}
	}
	for _, method := range c.obj.Methods {
		for _, attribute := range method.Attributes {
			if code, ok := attribute.(*CodeAttribute); ok && code != nil {
				for _, entry := range code.ExceptionTable {
					if entry.CatchType == 0 {
						record("java/lang/Throwable")
					}
				}
			}
		}
	}
}

// computeTypeRefsBySimple returns every referenced binary name per simple type
// name, for simple names with more than one owner. class_context uses it to
// pick which owner must take the single-type import when several referenced
// types share one simple name and one of them cannot be spelled fully
// qualified. Constant-pool based, so body render order cannot change it.
// =1.
func (c *ClassObjectDumper) computeTypeRefsBySimple() map[string][]string {

	bySimple := map[string]map[string]struct{}{}
	c.forEachReferencedTypeName(func(binary string) {
		dotted := strings.ReplaceAll(binary, "/", ".")
		_, simple := class_context.SplitPackageClassName(dotted)
		if simple == "" {
			return
		}
		simple = class_context.SafeIdentifier(simple)
		set := bySimple[simple]
		if set == nil {
			set = map[string]struct{}{}
			bySimple[simple] = set
		}
		set[binary] = struct{}{}
	})
	out := map[string][]string{}
	for simple, set := range bySimple {
		if len(set) < 2 {
			continue
		}
		names := make([]string, 0, len(set))
		for binary := range set {
			names = append(names, binary)
		}
		sort.Strings(names)
		out[simple] = names
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (c *ClassObjectDumper) computeSamePkgFQNames() map[string]bool {

	if c.obj == nil || c.obj.ConstantPoolManager == nil {
		return nil
	}
	pkgsBySimple := map[string]map[string]struct{}{}
	c.forEachReferencedTypeName(func(binary string) {
		dotted := strings.ReplaceAll(binary, "/", ".")
		pkg, simple := class_context.SplitPackageClassName(dotted)
		if simple == "" {
			return
		}
		simple = class_context.SafeIdentifier(simple)
		m := pkgsBySimple[simple]
		if m == nil {
			m = map[string]struct{}{}
			pkgsBySimple[simple] = m
		}
		m[pkg] = struct{}{}
	})
	out := map[string]bool{}
	for simple, pkgs := range pkgsBySimple {
		_, hasOwn := pkgs[c.PackageName]
		_, hasLang := pkgs["java.lang"]
		// java.lang is imported implicitly. A same-package declaration can
		// shadow it without appearing in this class's constant pool at all.
		// Resolve that candidate by original class identity before shortening.
		if hasLang && c.PackageName != "java.lang" && c.FuncCtx != nil && c.FuncCtx.InvocationMetadata != nil {
			owner := simple
			if c.PackageName != "" {
				owner = strings.ReplaceAll(c.PackageName, ".", "/") + "/" + simple
			}
			if decl, known := c.FuncCtx.InvocationMetadata(owner); known && decl.Name == owner {
				out[simple] = true
			}
		}
		if !hasOwn && !hasLang {
			continue
		}
		if len(pkgs) > 1 {
			out[simple] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (c *ClassObjectDumper) DumpClass() (rendered string, dumpError error) {
	recoveryComments := javaJiveRecoveryComments(c.obj)
	if recoveryComments != "" {
		defer func() {
			if dumpError != nil || rendered == "" {
				return
			}
			if strings.HasPrefix(rendered, recoveryComments) {
				return
			}
			if err := c.ensureOutput(int64(len(recoveryComments) + len(rendered))); err != nil {
				rendered = ""
				dumpError = err
				return
			}
			rendered = recoveryComments + rendered
		}()
	}
	if projected := c.descriptorProjectionWithoutEnclosingMethod(); projected != nil {
		original := c.obj
		originalProjection := c.descriptorSourceProjection
		c.obj, c.descriptorSourceProjection = projected, true
		defer func() {
			c.obj, c.descriptorSourceProjection = original, originalProjection
			if dumpError == nil {
				rendered = "// Generic Signature projection omitted: EnclosingMethod is absent; original executable descriptors and Code are retained.\n" + rendered
			}
		}()
	}
	// The omitted profile is the public modern-javac alias. Legacy Dump and
	// archive callers must enter the same proof/emission path as options APIs.
	c.options.SourceCompiler = c.options.SourceCompiler.effective()
	if c != nil && c.obj != nil {
		obj := c.obj
		defer func() {
			if v, ok := recordWorkByObj.Load(obj); ok {
				w := v.(*recordWork)
				c.recordReconstructionOK = w.complete
				if dumpError == nil && rendered != "" && w.layout != nil {
					rendered = sanitizeRecordSource(rendered, w)
				}
			}
			if v, ok := patternWorkByObj.Load(obj); ok {
				c.patternReconstructionOK = v.(*patternWork).complete
			}
			releaseClassDumpScratch(obj)
		}()
	}
	if source, committed, err := c.standaloneEnumSwitchSource(); committed || err != nil {
		return source, err
	}
	if source, committed, err := c.standaloneAnonymousSource(); committed || err != nil {
		return source, err
	}
	// accessFlagsVerbose := c.obj.AccessFlagsVerbose
	accessFlagsToCode := c.obj.AccessFlagsToCode

	nonClassKeyword := false
	isInterface := false
	isEnum := false
	isAnnotation := false
	syntheticEnumSubclass := false
	superRawName := strings.Replace(c.obj.GetSupperClassName(), "/", ".", -1)
	for _, k := range c.obj.AccessFlagsVerbose {
		if k == "interface" || k == "enum" || k == "annotation" {
			if k == "interface" {
				isInterface = true
			} else if k == "annotation" {
				isAnnotation = true
			} else if k == "enum" {
				// A genuine enum extends java.lang.Enum directly. Synthetic enum-constant
				// subclasses (e.g. Foo$1) carry ACC_ENUM but extend the enum type itself and
				// cannot be declared with the `enum` keyword; render them as ordinary classes.
				if superRawName != "java.lang.Enum" {
					syntheticEnumSubclass = true
					break
				}
				isEnum = true
			}

			nonClassKeyword = true
			break
		}
	}
	if isEnum {
		initializations, err := c.nativeEnumConstantInitializations()
		if err != nil {
			// Groovy and other non-javac enums assign constants through a runtime
			// call, not new+invokespecial. Refusing drops the whole class. When the
			// caller asked to keep unproved source, render the original members as
			// a class that extends Enum instead of substituting javac's protocol.
			if !c.options.RetainUnprovedSource || isRequestWorkError(err) {
				return "", err
			}
			c.renderEnumAsClass = true
			isEnum = false
			nonClassKeyword = false
		} else if err := c.nativeEnumBackingArrayProtocol(initializations); err != nil {
			if !c.options.RetainUnprovedSource || isRequestWorkError(err) {
				return "", err
			}
			c.renderEnumAsClass = true
			isEnum = false
			nonClassKeyword = false
		} else {
			c.enumConstantSourceName = nil
			for field, plan := range initializations {
				if plan.sourceName != "" && plan.sourceName != field {
					if c.enumConstantSourceName == nil {
						c.enumConstantSourceName = map[string]string{}
					}
					c.enumConstantSourceName[field] = plan.sourceName
				}
			}
		}
	}

	//if len(accessFlagsVerbose) < 1 {
	//	return "", utils.Error("accessFlagsVerbose is empty")
	//}
	accessFlags := accessFlagsToCode
	if syntheticEnumSubclass || c.renderEnumAsClass {
		// Drop the `enum` keyword so the type renders as a normal class.
		accessFlags = strings.TrimSpace(strings.ReplaceAll(accessFlags, "enum", ""))
	}
	name := c.obj.GetClassName()
	splits := strings.Split(name, "/")
	packageName := strings.Join(splits[:len(splits)-1], ".")
	c.PackageName = packageName
	rawClassName := splits[len(splits)-1]
	className := class_context.SafeIdentifier(rawClassName)
	if c.nativeMethodLocalCurrent != nil {
		className = c.nativeMethodLocalCurrent.owner.name
	}
	if c.nativeMemberCurrent != nil {
		className = c.nativeMemberCurrent.name
	}
	// Nested/local/anonymous classes carry a '$' in their binary name (Outer$Inner). Yak emits each
	// such class as a STANDALONE top-level unit literally named `Outer$Inner` and writes it to
	// `Outer$Inner.java` ('$' is a legal Java identifier char), so a `public` modifier IS legal here
	// (Java only requires that a file's public top-level class match the file name). `protected` is
	// illegal at top level and is always dropped (demoted to package-private).
	//
	// Crucially, a nested type's REAL visibility lives in the InnerClasses attribute's
	// inner_class_access_flags, NOT in the (visibility-less) top-level ClassFile access_flags: a public
	// nested type's own access_flags lack ACC_PUBLIC, so the legacy unconditional public-stripping left
	// every public nested type package-private. Cross-package use sites then failed to recompile with
	// `... is defined in an inaccessible class or interface` and `package Outer$Inner does not exist`.
	// Recover ACC_PUBLIC from InnerClasses (this is exactly what javap consults) and keep `public` for a
	// genuinely public nested type.=1 restores legacy stripping.
	if strings.Contains(rawClassName, "$") {
		// `protected` is illegal at top level (a flattened nested unit is emitted as a top-level class),
		// so always drop it.
		accessFlags = strings.TrimSpace(strings.ReplaceAll(accessFlags, "protected", ""))
		innerFlags, isNested := c.selfInnerClassAccessFlags()
		switch {

		// Legacy: strip `public` from every '$'-named class (kept for A/B comparison).

		case !isNested:
			// A top-level class with a literal `$` in its name has no matching InnerClasses entry.
			// Its ClassFile access flags already carry the correct visibility.
		case c.nativeAnonymousIndependentInitializerHeader() || c.nativeMemberIndependentSourceHeader() || c.reconstructionPhysicalHeader():
			// Independent physical reconstruction units and proved static
			// source roots keep ClassFile visibility. Native declarations
			// continue to use their original lexical source protocol.
			if c.obj.AccessFlags&1 == 0 {
				accessFlags = strings.TrimSpace(strings.ReplaceAll(accessFlags, "public", ""))
			}
		case innerFlags&0x0001 == 0x0001:
			// Genuinely nested AND public per InnerClasses: a public nested type's top-level access_flags
			// omit ACC_PUBLIC (real visibility lives in InnerClasses, which is what javap consults), so
			// add `public`.
			if !strings.Contains(accessFlags, "public") {
				accessFlags = strings.TrimSpace("public " + accessFlags)
			}
		case innerFlags&0x0004 == 0x0004:
			// Inheritance lets subclasses in other packages access a protected nested type.
			// Flattening removes that access path. Widen visibility to `public` so the
			// flattened top-level type remains accessible.
			if !strings.Contains(accessFlags, "public") {
				accessFlags = strings.TrimSpace("public " + accessFlags)
			}
		default:
			// Package-private nested only (neither ACC_PUBLIC nor ACC_PROTECTED).
			// Protected with legacy optionset falls here and
			// must stay non-public.=1.
			if innerFlags&0x0004 == 0 {
				if !strings.Contains(accessFlags, "public") {
					accessFlags = strings.TrimSpace("public " + accessFlags)
				}
			} else {
				accessFlags = strings.TrimSpace(strings.ReplaceAll(accessFlags, "public", ""))
			}
		}
	}
	if child := c.nativeMemberCurrent; child != nil {
		for _, v := range []string{"public", "private", "protected"} {
			accessFlags = strings.TrimSpace(strings.ReplaceAll(accessFlags, v, ""))
		}
		if child.static {
			accessFlags = "static " + accessFlags
		}
		switch {
		case child.flags&1 != 0:
			accessFlags = "public " + accessFlags
		case child.flags&2 != 0:
			accessFlags = "private " + accessFlags
		case child.flags&4 != 0:
			accessFlags = "protected " + accessFlags
		}
	}
	if c.nativeMethodLocalCurrent != nil {
		for _, v := range []string{"public", "private", "protected", "static"} {
			accessFlags = strings.TrimSpace(strings.ReplaceAll(accessFlags, v, ""))
		}
	}
	// An omitted empty constructor inherits the declaration we actually emit,
	// not the original ClassFile visibility. Flattening may project that
	// visibility; preserve an explicit constructor when its ABI differs.
	c.sourceDeclarationAccess = 0
	for _, modifier := range strings.Fields(accessFlags) {
		switch modifier {
		case "public":
			c.sourceDeclarationAccess |= 1
		case "private":
			c.sourceDeclarationAccess |= 2
		case "protected":
			c.sourceDeclarationAccess |= 4
		}
	}
	c.sourceDeclarationAccessKnown = true
	// Module declarations have their own source grammar and no ordinary class
	// body. Reconstruct the Module attribute when present; fall back to a
	// synthetic-descriptor comment when the classfile carries no usable bytes.
	if rawClassName == "module-info" {
		if descriptor, ok := c.renderModuleDescriptor(); ok {
			return descriptor, nil
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("// decompiled from a synthetic %s descriptor\n", rawClassName))
		out := sb.String()
		if err := c.ensureOutput(int64(len(out))); err != nil {
			return "", err
		}
		return out, nil
	}
	supperClassName := c.obj.GetSupperClassName()
	supperClassName = strings.Replace(supperClassName, "/", ".", -1)
	// Source headers may name a lexical member, while invocation, field and
	// constructor proofs must retain the original binary declaration identity.
	identityName := class_context.SafeIdentifier(rawClassName)
	if packageName == "" {
		c.ClassName = identityName
	} else {
		c.ClassName = packageName + "." + identityName
	}
	funcCtx := &class_context.ClassContext{
		Work:                 c.Work,
		ClassName:            c.ClassName,
		SupperClassName:      supperClassName,
		PackageName:          c.PackageName,
		StaticMethodImports:  class_context.NewStaticMethodImports(),
		RetainUnprovedSource: c.options.RetainUnprovedSource,
	}
	if outer := c.nativeOuterContext; outer != nil {
		funcCtx.StaticMethodImports = outer.StaticMethodImports
		funcCtx.SourceLexicalParent = outer
		funcCtx.BuildInLibsMap = outer.BuildInLibsMap
		funcCtx.KeySet = outer.KeySet
		funcCtx.SamePkgFQNames = outer.SamePkgFQNames
		if c.nativeMemberCurrent == nil || !c.nativeMemberCurrent.static {
			funcCtx.LexicalTypeParamSignatures = append([]string{outer.CurrentMethodSig, outer.ClassSig}, outer.LexicalTypeParamSignatures...)
		}
	}
	c.FuncCtx = funcCtx
	funcCtx.DeclarationSourceName = c.buildDeclarationSourceNames()
	c.wireNativeAnonymousSource()
	c.wireNativeMemberSource()
	c.wireNativeMethodLocalSource()

	funcCtx.InvocationMetadata = c.buildInvocationMetadata()
	funcCtx.OriginalFieldDeclarations = c.buildFieldBindingMetadata()
	funcCtx.SourceValueNameShadow = c.buildSourceValueNameShadow()
	c.wirePrivateNestBridges()
	c.overloadUnknownSeen = map[string]bool{}
	funcCtx.OnOverloadUnknown = func(owner, name, descriptor string) {
		c.overloadFamilyUnproven = true
		key := owner + "\x00" + name + "\x00" + descriptor
		if c.overloadUnknownSeen[key] {
			return
		}
		c.overloadUnknownSeen[key] = true
		c.appendDiagnostic(DecompileDiagnostic{
			Code:    "overload_family_unknown",
			Message: "invoke " + owner + "." + name + descriptor + " family not proven; binding requires further validation",
		})
	}
	// Wire SiblingSuperTypes BEFORE the class header (`extends` / `implements`) is rendered.
	// ShortTypeName uses it to decide whether an EXTERNAL nested super must be dotted
	// (`InputAccessor$Std` -> `InputAccessor.Std`, `ObjectIdGenerators$PropertyGenerator` ->
	// `ObjectIdGenerators.PropertyGenerator`). The later assignment (method-signature setup)
	// overwrites with a fresh cache of the same provider. Without this, header-time refs stay
	// flat while GetAllImported (after wiring) imports the OUTER class -- javac "cannot find
	// symbol". still applies inside nestedTypeShouldDot.
	funcCtx.SiblingSuperTypes = c.buildSiblingSuperTypes()
	funcCtx.SiblingClassAccessible = c.buildSiblingClassAccessible()
	funcCtx.SiblingClassSig = c.buildSiblingClassSig()
	// Precompute the same-package simple names that must be rendered fully-qualified because the class
	// also references a different-package type of the same simple name (whose import would shadow the
	// same-package one). Constant-pool based, so it is independent of body render order. See
	// ClassContext.SamePkgFQNames.=1.
	funcCtx.SamePkgFQNames = c.computeSamePkgFQNames()
	funcCtx.InheritedMemberTypes = c.computeInheritedMemberTypes()
	if c.nativeOuterContext != nil {
		if funcCtx.SamePkgFQNames == nil {
			funcCtx.SamePkgFQNames = map[string]bool{}
		}
		for name := range c.nativeOuterContext.SamePkgFQNames {
			funcCtx.SamePkgFQNames[name] = true
		}
	}
	// Precompute every simple type name with more than one referenced owner, so
	// ClassContext can decide which owner must take the single-type import when
	// one of them cannot be spelled fully qualified. Constant-pool based, so the
	// decision cannot depend on body render order. Kill-switch:
	// legacy option.
	funcCtx.TypeRefsBySimple = c.computeTypeRefsBySimple()
	// The backing-array protocol proved this enum's compiler array field. Source
	// regenerates it, so its read-only uses render through the clone factory.
	funcCtx.EnumSyntheticBackingField = c.enumSyntheticBackingField
	if err := c.consultResolverForCancel(); err != nil {
		return "", err
	}
	if rawClassName == "package-info" {
		return c.dumpPackageDescriptor()
	}
	buildInLib := []string{
		//c.PackageName + ".*",
		c.ClassName,
		"java.lang.*",
		//"java.io.*",
	}
	for _, s := range buildInLib {
		funcCtx.Import(s)
	}
	// Recover generic supertypes from the class Signature attribute: the raw super_class and
	// Interfaces constant-pool entries are erased, so a class like `Ints$IntConverter extends
	// Converter<Integer, Integer>` or `enum LexicographicalComparator implements Comparator<int[]>`
	// would otherwise render with raw supertypes and fail to override the erased generic methods.
	// Keyed by the raw dotted class name so it can be matched against each erased supertype below.
	//=1 restores the erased supertypes.
	origSuperClassName := supperClassName
	buildSuperHeader := func(superName string) (string, bool) {
		genericSuperByRaw := map[string]string{}
		genericSuperTypeByRaw := map[string]types.JavaType{}
		hadGeneric := false

		for _, attr := range c.obj.Attributes {
			sigAttr, ok := attr.(*SignatureAttribute)
			if !ok {
				continue
			}
			sigStr, err := c.obj.getUtf8(sigAttr.SignatureIndex)
			if err != nil || sigStr == "" {
				break
			}
			sup, sigIfaces := types.ParseClassSignatureSupers(sigStr)
			recordGeneric := func(t types.JavaType) {
				raw := genericSupertypeRawName(t)
				if raw == "" {
					return
				}
				rendered := t.String(funcCtx)
				// Only override when the recovered type actually carries type arguments; a raw
				// supertype in the signature adds nothing and must not shadow the erased name.
				if strings.Contains(rendered, "<") {
					genericSuperByRaw[raw] = rendered
					genericSuperTypeByRaw[raw] = t
					hadGeneric = true
				}
			}
			if sup != nil {
				recordGeneric(sup)
			}
			for _, it := range sigIfaces {
				recordGeneric(it)
			}
			break
		}

		rawSuper := ""
		if superName != "" && superName != "java.lang.Object" && !(isEnum && (superName == "java.lang.Enum" || superName == "Enum")) {
			rawSuper = superName
		}
		ifaces := c.obj.Interfaces
		rawIfaceNames := make([]string, 0, len(ifaces))
		for _, u := range ifaces {
			info, err := c.obj.getConstantInfo(u)
			if err != nil {
				continue
			}
			classInfo := info.(*ConstantClassInfo)
			name, err := c.obj.getUtf8(classInfo.NameIndex)
			if err != nil {
				continue
			}
			rawIfaceName := strings.Replace(name, "/", ".", -1)
			// An annotation type implicitly extends java.lang.annotation.Annotation; emitting it
			// explicitly ("@interface M extends Annotation") is illegal Java, so drop it.
			if isAnnotation && rawIfaceName == "java.lang.annotation.Annotation" {
				continue
			}
			rawIfaceNames = append(rawIfaceNames, rawIfaceName)
		}
		if c.options.RetainUnprovedSource {
			if c.reconcileGenericSuperInterfaces(funcCtx, rawSuper, rawIfaceNames, genericSuperByRaw, genericSuperTypeByRaw) {
				c.reconciledGenericSuperInterface = true
				hadGeneric = len(genericSuperByRaw) > 0
			}
		}

		renderedSuper := ""
		interfaceLists := make([]string, 0, len(rawIfaceNames)+1)
		if superName != "" && superName != "java.lang.Object" {
			if isEnum && (superName == "java.lang.Enum" || superName == "Enum") {
				superName = ""
				renderedSuper = ""
			} else {
				funcCtx.Import(superName)
				superName = funcCtx.ShortTypeName(rawSuper)
				if generic, ok := genericSuperByRaw[rawSuper]; ok {
					superName = generic
				}
				if superName != "" {
					if !isEnum {
						renderedSuper += fmt.Sprintf(" extends %s", superName)
					} else {
						interfaceLists = append(interfaceLists, superName)
					}
				}
			}
		}

		for _, rawIfaceName := range rawIfaceNames {
			name := funcCtx.ShortTypeName(rawIfaceName)
			if generic, ok := genericSuperByRaw[rawIfaceName]; ok {
				name = generic
			}
			if name != "" {
				interfaceLists = append(interfaceLists, name)

			}
		}
		if len(interfaceLists) > 0 {
			if isInterface {
				renderedSuper += fmt.Sprintf(" extends %s", strings.Join(interfaceLists, ", "))
			} else {
				renderedSuper += fmt.Sprintf(" implements %s", strings.Join(interfaceLists, ", "))
			}
		}
		return renderedSuper, hadGeneric
	}
	superStr, hadGenericSuper := buildSuperHeader(origSuperClassName)

	// Extract class-level type parameters from the Signature attribute so that
	// fields/methods referencing type variables (e.g. `T value`) compile. A class
	// without generic parameters or without a Signature attribute yields "".
	classTypeParams := ""
	classSigStr := ""
	for _, attr := range c.obj.Attributes {
		if sigAttr, ok := attr.(*SignatureAttribute); ok {
			if sigStr, err := c.obj.getUtf8(sigAttr.SignatureIndex); err == nil && sigStr != "" {
				classSigStr = sigStr
				// Render the type-variable bounds against the REAL funcCtx so a bound type in a
				// non-java.lang package (java.lang.annotation.Annotation, java.lang.reflect.Type) gets
				// its import registered; a throwaway context loses it and the class header recompiles as
				// "cannot find symbol" for the missing import.
				boundCtx := funcCtx

				if tp := types.ParseClassSignature(sigStr, boundCtx); tp != "" {
					classTypeParams = tp
				}
			}
			break
		}
	}
	// A non-static inner / local / anonymous class inherits type variables from its enclosing scope.
	// Flattening the class into `Outer$Inner` can leave those variables undeclared.
	// Recover referenced type variables from supertype and field signatures and declare
	// them on the flattened class. Local and anonymous classes can also reference
	// enclosing METHOD formals. Original EnclosingMethod ownership and full descriptors establish their
	// lexical binding, including Object-bound shadowing, static cuts and bound dependencies. Only class
	// declarations without a method scope use the older enclosing-class projection. Kill-switch:
	// legacy option.
	//
	// RESTRICTED to classes that declare NO formal type parameters of their own. For such a
	// pure-inherited inner class the flattened reference sites still carry the enclosing type arguments
	// (parseSigClassType keeps the outer args of `LOuter<..>.Inner;`), so injecting the matching free
	// variables is arity-consistent. An inner class that ALSO has its own parameters (e.g.
	// MapMakerInternalMap$HashIterator<T>) renders references with only its own-param arity, so injecting
	// the enclosing variables would make declaration and reference arities disagree ("wrong number of
	// type arguments"); those are left to the future cross-class integral rebuild. A self-contained
	// top-level class references no free variables, so this is a strict no-op for it.
	// classTypeParamNames tracks the bare names of the type variables in scope for this class
	// (its own formal parameters, or the free variables injected on a flattened inner class).
	// It is propagated to the render context so statement renderers can recognize type-variable
	// references (e.g. to emit an unchecked `(T)` cast on an erased return value).
	classTypeParamNames := types.ClassFormalTypeParamNames(classSigStr)
	if c.nativeCaptureFields != nil {
		classTypeParamNames = append(classTypeParamNames, c.nativeTypeParams...)
	}
	var unprovedDroppedFree []string
	if c.nativeCaptureFields == nil && len(classTypeParamNames) == 0 {
		free := flattenedFreeTypeVariables(c.obj, classSigStr, true)
		// Variables are emitted in first-seen (supertype-then-field) order. The canonical enclosing order
		// is NOT recoverable from single-class bytecode (the synthetic this$0 field is erased to the raw
		// enclosing type with no Signature, and InnerClasses carries only names), so a sibling override
		// chain can occasionally bind a variable to a swapped position; that residual is left to the
		// future cross-class integral rebuild.
		//
		// ENCLOSING-ARITY RECONCILIATION: a flattened NON-STATIC inner class's reference sites always
		// carry the FULL enclosing formal-parameter set (javac encodes it as `LOuter<TT;>.Inner;`,
		// which parseSigClassType carries onto the flattened name), but the usage scan above only recovers
		// the SUBSET the inner body actually mentions. So a class that uses K but not V is declared
		// `Inner<K>` yet referenced as `Inner<K, V>`. With neither variable used, the
		// declaration can be bare even when a reference supplies a type argument.
		// When the used set is a SUBSET of the NEAREST generic enclosing class's formal parameters (which
		// is exactly what a singly-nested reference carries), adopt that full ordered set so declaration
		// and reference arities AND order agree. The `free ⊆ encl` guard keeps deeper-nesting and
		// method-level residuals on the existing usage-based path..
		projected, methodBounds, _, methodScope, projectionErr := c.projectFlattenedMethodFormals(free)
		if projectionErr != nil {
			if !c.options.RetainUnprovedSource || isRequestWorkError(projectionErr) {
				return "", projectionErr
			}
			unprovedDroppedFree = free
			methodScope = false
			free = nil
		}
		if methodScope {
			free = projected
		} else if encl := c.enclosingFormalTypeParamsForArity(); len(encl) > 0 && typeNamesSubset(free, encl) {
			free = encl
		}
		if len(free) > 0 {
			// Recover each injected variable's BOUND from its enclosing class so a flattened inner class
			// renders `<C extends Comparable<?>>` instead of the bare `<C>` -- otherwise a `Range<C>` use
			// (Range requires `C extends Comparable`) fails javac with "type argument C is not within
			// bounds of type-variable C". Bounds default to bare names when no enclosing bound is found
			// (single-class decompile, Object bound, or a bound referencing an out-of-scope variable).
			// restores the bare-name behavior.
			bounds := methodBounds
			if !methodScope {
				bounds = c.enclosingTypeParamBounds(free)
			}

			decls := make([]string, len(free))
			for i, n := range free {
				if clause, ok := bounds[n]; ok && clause != "" {
					decls[i] = n + " extends " + clause
				} else {
					decls[i] = n
				}
			}
			classTypeParams = "<" + strings.Join(decls, ", ") + ">"
			classTypeParamNames = free
			// Expose the injected vars' recovered bounds so renderers can tell an unbounded injected `<E>`
			// (safe for an unchecked `X<Object>` -> `X<E>` return cast) from a bounded `<C extends Comparable>`
			// (for which that cast is inconvertible). Only non-Object bounds are present, mirroring the header.
			if c.FuncCtx != nil {
				injected := map[string]string{}
				for _, n := range free {
					if clause, ok := bounds[n]; ok && clause != "" {
						injected[n] = clause
					}
				}
				if len(injected) > 0 {
					c.FuncCtx.InjectedTypeParamBounds = injected
				}
			}
		}
	}
	// RAW-ERASE SET (mirror image of the enclosing-arity injection above, for the case it explicitly
	// leaves out): a flattened NON-STATIC inner class that has its OWN formal type parameters (e.g.
	// `LinkedTreeMap$LinkedTreeMapIterator<T>`) cannot ALSO declare the enclosing class's variables --
	// that would change the arity of its `<ownParam>` reference sites ("wrong number of type arguments").
	// Yet its field/return signatures still mention those enclosing variables (`Node<K,V>`), which would
	// render as undeclared `K`/`V` (javac "cannot find symbol: class K"). Collect exactly those
	// referenced-but-undeclarable variables (every type-variable ref in the class's own supertype + field
	// signatures that is NOT one of its own formal parameters) and mark them for raw-erasure at
	// parameterized type-argument render sites (`Node<K,V>` -> `Node`): legal, runtime-identical, and
	// matching the local var already emitted raw. Derived from THIS class's own bytecode only (no sibling
	// resolver), so it works under single-class decompile too..
	var rawEraseTypeVars map[string]bool
	if ownFormalNames := types.ClassFormalTypeParamNames(classSigStr); c.nativeCaptureFields == nil {
		if flags, ok := c.selfInnerClassAccessFlags(); ok && flags&StaticFlag == 0 {
			own := make(map[string]bool, len(ownFormalNames))
			for _, n := range ownFormalNames {
				own[n] = true
			}
			erase := map[string]bool{}
			addErase := func(n string) {
				if n != "" && !own[n] {
					erase[n] = true
				}
			}
			// A flattened non-static inner class that has its OWN formal type parameters cannot ALSO
			// declare the enclosing class's variables (arity of its `<ownParam>` reference sites), so
			// enclosing variables in its supertype + field signatures are raw-erased at render
			// (`Node<K,V>` -> `Node`). Restricted to own-formal classes: a no-own-formal inner class
			// instead gets those variables DECLARED via the enclosing-arity injection above, so erasing
			// them here would clobber legitimate generics.
			if len(ownFormalNames) > 0 {
				if classSigStr != "" {
					_, refs, valid := types.SignatureTypeVariableReferences(classSigStr)
					if !valid {
						return "", utils.Error("invalid class signature in lexical erasure")
					}
					for _, n := range refs {
						addErase(n)
					}
				}
				for _, field := range c.obj.Fields {
					for _, fattr := range field.Attributes {
						if sa, ok := fattr.(*SignatureAttribute); ok {
							if fs, err := c.obj.getUtf8(sa.SignatureIndex); err == nil && fs != "" {
								for _, n := range types.TypeVarRefsInFieldSig(fs) {
									addErase(n)
								}
							}
							break
						}
					}
				}
			}
			// A flattened inner class can reference enclosing type variables in its METHOD PARAMETER
			// positions. For example, `Task<T>.execute(Reference<K,V>)` can use `K` and `V`
			// from its enclosing class. Raw-erase these parameter positions and preserve
			// the return type.
			//
			// Applies to two shapes:
			//   (a) OWN-FORMAL inner classes (Task<T>): K/V are genuinely undeclarable (arity of its
			//       `<T>` reference sites), so erasing fixes "cannot find symbol".
			//   (b) NO-own-formal inner classes whose SUPERCLASS is a flattened `$`-named SIBLING that
			//        itself erased those parameters may declare K/V via enclosing-arity injection, but
			//       their execute OVERRIDES Task's now-erased execute, so they must erase the same
			//       parameter positions or javac reports "name clash ... same erasure, yet neither
			//       overrides the other".
			// A no-own-formal inner class extending a JDK/library class (e.g.
			// LinkedCaseInsensitiveMap$EntrySet extends AbstractSet, overriding Iterable.forEach(
			// Consumer<? super Entry>)) is EXCLUDED (its super has no `$`), so a genuine JDK-generic
			// override keeps its parameterized parameter and is not broken. Kill-switch
			// legacy option.
			eraseMethodParams := len(ownFormalNames) > 0
			// Case (b): a NO-own-formal flattened class whose SUPERCLASS is an own-formal `$`-named
			// SIBLING (same top-level nest) that itself raw-erased its method params via case (a). The
			// subclass DECLARES the enclosing vars (K/V) via enclosing-arity injection and renders its
			// override with parameterized params (`Reference<K,V>`), while the erased base renders raw
			// (`Reference`) -- same erasure, neither overrides -> javac "name clash". Erasing the
			// subclass's override params to match the base restores the override relation. Gated on the
			// super ACTUALLY being own-formal (so it went through case (a)); a no-own-formal `$` super
			// declares+renders those vars generically, so erasing here would instead CREATE a clash.
			if !eraseMethodParams {
				if c.superIsOwnFormalFlattenedSibling() {
					eraseMethodParams = true
				}
			}
			if eraseMethodParams {
				for _, method := range c.obj.Methods {
					for _, mattr := range method.Attributes {
						if sa, ok := mattr.(*SignatureAttribute); ok {
							if ms, err := c.obj.getUtf8(sa.SignatureIndex); err == nil && ms != "" {
								formals, references, valid := types.SignatureTypeVariableReferences(ms)
								if !valid {
									return "", utils.Error("invalid method signature in lexical erasure")
								}
								if len(ownFormalNames) == 0 {
									references = types.TypeVarRefsInMethodParams(ms)
								}
								local := make(map[string]bool, len(formals))
								for _, n := range formals {
									local[n] = true
								}
								for _, n := range references {
									if !local[n] {
										addErase(n)
									}
								}
							}
							break
						}
					}
				}
			}
			if len(erase) > 0 {
				rawEraseTypeVars = erase
			}
		}
	}
	if c.options.RetainUnprovedSource &&
		c.nativeCaptureFields == nil && c.nativeOuterContext == nil &&
		c.nativeMemberCurrent == nil && c.nativeMethodLocalCurrent == nil {
		declaredClass := make(map[string]bool, len(classTypeParamNames))
		for _, n := range classTypeParamNames {
			declaredClass[n] = true
		}
		addUndeclared := func(n string) {
			if n == "" || declaredClass[n] {
				return
			}
			if rawEraseTypeVars == nil {
				rawEraseTypeVars = map[string]bool{}
			}
			rawEraseTypeVars[n] = true
		}
		for _, n := range unprovedDroppedFree {
			addUndeclared(n)
		}
		if classSigStr != "" {
			if _, refs, valid := types.SignatureTypeVariableReferences(classSigStr); valid {
				for _, n := range refs {
					addUndeclared(n)
				}
			}
		}
		for _, field := range c.obj.Fields {
			for _, fattr := range field.Attributes {
				if sa, ok := fattr.(*SignatureAttribute); ok {
					if fs, err := c.obj.getUtf8(sa.SignatureIndex); err == nil && fs != "" {
						for _, n := range types.TypeVarRefsInFieldSig(fs) {
							addUndeclared(n)
						}
					}
					break
				}
			}
		}
		for _, method := range c.obj.Methods {
			for _, mattr := range method.Attributes {
				if sa, ok := mattr.(*SignatureAttribute); ok {
					if ms, err := c.obj.getUtf8(sa.SignatureIndex); err == nil && ms != "" {
						if formals, refs, valid := types.SignatureTypeVariableReferences(ms); valid {
							local := make(map[string]bool, len(formals))
							for _, f := range formals {
								local[f] = true
							}
							for _, n := range refs {
								if !local[n] {
									addUndeclared(n)
								}
							}
						}
					}
					break
				}
			}
		}
	}
	// STANDALONE-ERASE companion of the raw-erase set: the same undeclarable enclosing variables, used
	// as a STANDALONE type (`E nextEntry;`, `T output(K var0, V var1)`, `advanceTo(E var1)`), have no
	// `<...>` to strip, so raw-erase cannot help and they render as undeclared bare names (javac
	// "cannot find symbol: class K").
	// Render the variable's JVM ERASURE instead: the raw class of its first bound recovered from the
	// enclosing chain (`E extends InternalEntry<..>` -> InternalEntry, so `nextEntry.getNext()` still
	// resolves), defaulting to java.lang.Object for an unbounded variable (or with no resolver, where a
	// bare undeclared name failed anyway). Runtime-identical, and sibling overrides erase to the same
	// signature so the override relation is preserved..
	var standaloneEraseTypeVars map[string]string
	if len(rawEraseTypeVars) > 0 {
		// A variable this class actually DECLARES (own formal params, or enclosing vars injected onto a
		// flattened no-own-formal inner class) is in scope and must NOT be standalone-erased: doing so
		// turns a legitimate `V execute(...)` return into `Object`, breaking the override against the
		// base's `T`(=V) return ("cannot override"). Only genuinely undeclarable enclosing vars (case a,
		// own-formal Task) need standalone erasure. Matters for the case-(b) override-param erasure,
		// whose vars ARE declared here (they are only erased in the override PARAMETER positions).
		declared := map[string]bool{}
		for _, n := range classTypeParamNames {
			declared[n] = true
		}
		bounds, err := c.enclosingTypeParamErasures(rawEraseTypeVars)
		if err != nil {
			if !c.options.RetainUnprovedSource || isRequestWorkError(err) {
				return "", err
			}
			bounds = nil
		}
		standaloneEraseTypeVars = make(map[string]string, len(rawEraseTypeVars))
		for name := range rawEraseTypeVars {
			if declared[name] {
				continue
			}
			if e, ok := bounds[name]; ok && e != "" {
				standaloneEraseTypeVars[name] = e
			} else {
				standaloneEraseTypeVars[name] = "java.lang.Object"
			}
		}
	}
	if c.FuncCtx != nil {
		c.FuncCtx.TypeParams = classTypeParamNames
		c.FuncCtx.RawEraseTypeVars = rawEraseTypeVars
		c.FuncCtx.StandaloneEraseTypeVars = standaloneEraseTypeVars
		if len(rawEraseTypeVars) > 0 && hadGenericSuper {
			superStr, _ = buildSuperHeader(origSuperClassName)
		}
		// Own bounds are rendered only after hidden enclosing bindings have
		// their proved source erasures. Rendering them during signature discovery
		// leaves an out-of-scope outer variable in a physical member's class head.
		if len(standaloneEraseTypeVars) != 0 && len(types.ClassFormalTypeParamNames(classSigStr)) != 0 {
			classTypeParams = types.ParseClassSignature(classSigStr, c.FuncCtx)
		}
		// A no-own-formal subclass that DECLARES the enclosing vars (injected) must still
		// force-erase them in METHOD PARAMETER positions when the own-formal super
		// standalone-erased those same names (Itr.output(Object,Object) vs $1.output(K,V)).
		// Only names that were skipped from StandaloneEraseTypeVars because they are
		// declared here. Gated on the same kill-switch as standalone erase.
		if len(rawEraseTypeVars) > 0 {
			declaredHere := map[string]bool{}
			for _, n := range classTypeParamNames {
				declaredHere[n] = true
			}
			force := map[string]string{}
			bounds, err := c.enclosingTypeParamErasures(rawEraseTypeVars)
			if err != nil {
				if !c.options.RetainUnprovedSource || isRequestWorkError(err) {
					return "", err
				}
				bounds = nil
			}
			for name := range rawEraseTypeVars {
				if !declaredHere[name] {
					continue
				}
				if e, ok := bounds[name]; ok && e != "" {
					force[name] = e
				} else {
					force[name] = "java.lang.Object"
				}
			}
			if len(force) > 0 {
				c.FuncCtx.ForceParamEraseTypeVars = force
			}
		}
		// ClassTypeParams is the CLASS-only snapshot (never extended with a method's own `<T>` while
		// that method renders); it lets typeVarReturnCast recover `this`'s real parameterization.
		c.FuncCtx.ClassTypeParams = classTypeParamNames
		if c.nativeMemberCurrent != nil {
			c.FuncCtx.ClassTypeParams = types.ClassFormalTypeParamNames(classSigStr)
		}
		// Record which same-class fields are declared as a bare class-scope type variable (e.g.
		// `private final K key;`). A store into such a field whose RHS erased to Object/the bound
		// needs an unchecked `(K)` cast to recompile (see AssignStatement.typeVarFieldStoreCast).
		// A type-variable field signature is exactly `T<name>;` (JVMS 4.7.9.1) - matched textually
		// so this never renders a type or touches the import set (no import-order side effects).
		// In the same pass, record PARAMETERIZED field signatures (`Ljava/util/...<...>;`) so a JDK
		// generic method call on a field receiver can recover the receiver's type args
		// (FunctionCallExpression.instantiatedParamType; see FieldSignatures). The signature string
		// is stored verbatim and parsed on demand, so this never renders a type here.
		fieldTypeVars := map[string]string{}
		fieldSignatures := map[string]string{}
		for _, field := range c.obj.Fields {
			name, err := c.obj.getUtf8(field.NameIndex)
			if err != nil || name == "" {
				continue
			}
			for _, attr := range field.Attributes {
				sigAttr, ok := attr.(*SignatureAttribute)
				if !ok {
					continue
				}
				sigStr, err := c.obj.getUtf8(sigAttr.SignatureIndex)
				if err != nil || len(sigStr) < 3 {
					continue
				}
				// Parameterized object field signature (`L...<...>;`): keep verbatim for type-arg
				// recovery at JDK-generic-method call sites on this field receiver.
				if sigStr[0] == 'L' && strings.ContainsRune(sigStr, '<') {
					fieldSignatures[class_context.SafeIdentifier(name)] = sigStr
				}
				if len(classTypeParamNames) == 0 {
					continue
				}
				// Accept `TK;` (bare type var) and `[TK;`/`[[TK;` (array of type var). The stored
				// value is the rendered field type (`K` / `K[]` / `K[][]`) used as the cast target.
				sig := sigStr
				arrayDepth := 0
				for len(sig) > 0 && sig[0] == '[' {
					arrayDepth++
					sig = sig[1:]
				}
				if len(sig) < 3 || sig[0] != 'T' || sig[len(sig)-1] != ';' || strings.ContainsAny(sig, "<>[/") {
					continue
				}
				tv := sig[1 : len(sig)-1]
				if c.FuncCtx.IsTypeParam(tv) {
					fieldTypeVars[class_context.SafeIdentifier(name)] = tv + strings.Repeat("[]", arrayDepth)
				}
			}
		}
		if len(fieldTypeVars) > 0 {
			c.FuncCtx.FieldTypeVars = fieldTypeVars
		}
		if len(fieldSignatures) > 0 {
			c.FuncCtx.FieldSignatures = fieldSignatures
		}
		// Record same-class methods carrying a generic Signature, keyed by (name, arity). A call
		// `this.tailSet(objVal)` on such a method must re-emit the source's `(E)` argument cast that
		// the descriptor erased away (FunctionCallExpression.sameClassMethodParamType). Overloads that
		// collide on (name, arity) are dropped (set to "") so a call never picks the wrong signature.
		methodSignatures := map[string]string{}
		methodSigSeen := map[string]bool{}
		// Descriptor-keyed companion: (name, EXACT descriptor) is unique in the JVM, so unlike the
		// arity-keyed map it keeps same-arity overloads that the arity path must drop as ambiguous, letting
		// a same-class call recover its erased argument cast via its exact descriptor. Kill-switch
		// legacy optiondisables population (so the consumer degrades to the arity path).
		methodSignaturesByDesc := map[string]string{}
		// All-method (name, descriptor) presence set (regardless of Signature), so a renderer can detect
		// genuine overload ambiguity (a second same-arity overload with a different descriptor). Populated
		// for every non-<init>/non-<clinit> method. Kill-switch consumer: legacy option.
		methodDescriptors := map[string]bool{}

		for _, m := range c.obj.Methods {
			name, err := c.obj.getUtf8(m.NameIndex)
			// <init>/<clinit> are NOT recorded: a non-static inner class's constructor Signature OMITS the
			// synthetic leading `this$0` (and outer-capture) parameters, so signature-param indices are
			// OFFSET from the descriptor/argument indices -- recovering a `this(...)` self-call's param type
			// by raw index would mis-cast the synthetic enclosing argument. <clinit> has no call site.
			if err != nil || name == "" || name == "<init>" || name == "<clinit>" {
				continue
			}
			descriptor, err := c.obj.getUtf8(m.DescriptorIndex)
			if err != nil || descriptor == "" {
				continue
			}
			methodDescriptors[class_context.MethodDescKey(name, descriptor)] = true
			for _, attr := range m.Attributes {
				sigAttr, ok := attr.(*SignatureAttribute)
				if !ok {
					continue
				}
				sigStr, err := c.obj.getUtf8(sigAttr.SignatureIndex)
				if err != nil || sigStr == "" || !strings.HasPrefix(sigStr, "(") && !strings.HasPrefix(sigStr, "<") {
					continue
				}

				// (name, descriptor) is unique -- no collision handling needed.
				methodSignaturesByDesc[class_context.MethodDescKey(name, descriptor)] = sigStr

				key := class_context.MethodSigKey(name, len(methodParamFieldDescriptors(descriptor)))
				if methodSigSeen[key] {
					// (name, arity) collision: ambiguous, drop so no call resolves it.
					delete(methodSignatures, key)
					continue
				}
				methodSigSeen[key] = true
				methodSignatures[key] = sigStr
			}
		}
		if len(methodSignaturesByDesc) > 0 {
			c.FuncCtx.MethodSignaturesByDesc = methodSignaturesByDesc
		}
		if len(methodDescriptors) > 0 {
			c.FuncCtx.MethodDescriptors = methodDescriptors
		}
		poolMethodDescriptors := map[string]bool{}
		for _, info := range c.obj.ConstantPool {
			var classIdx, natIdx uint16
			switch m := info.(type) {
			case *ConstantMethodrefInfo:
				classIdx, natIdx = m.ClassIndex, m.NameAndTypeIndex
			case *ConstantInterfaceMethodrefInfo:
				classIdx, natIdx = m.ClassIndex, m.NameAndTypeIndex
			default:
				continue
			}
			cls, err := c.obj.getConstantInfo(classIdx)
			if err != nil {
				continue
			}
			ci, ok := cls.(*ConstantClassInfo)
			if !ok {
				continue
			}
			owner, err := c.obj.getUtf8(ci.NameIndex)
			if err != nil || owner == "" {
				continue
			}
			nat, err := c.obj.getConstantInfo(natIdx)
			if err != nil {
				continue
			}
			ni, ok := nat.(*ConstantNameAndTypeInfo)
			if !ok {
				continue
			}
			mname, err := c.obj.getUtf8(ni.NameIndex)
			desc, err2 := c.obj.getUtf8(ni.DescriptorIndex)
			if err != nil || err2 != nil || mname == "" || desc == "" {
				continue
			}
			ownerDot := strings.ReplaceAll(owner, "/", ".")
			poolMethodDescriptors[class_context.MethodDescKey(ownerDot+"."+mname, desc)] = true
		}
		if len(poolMethodDescriptors) > 0 {
			c.FuncCtx.PoolMethodDescriptors = poolMethodDescriptors
		}
		// Augment with DIRECT-supertype (inherited) generic method signatures so a `this.m(objVal)`
		// call to an inherited generic method recovers its erased `(K)` argument cast too. Same-class
		// signatures (already in methodSignatures/methodSigSeen) always win. Kill-switch
		// legacy option.

		c.collectInheritedThisMethodSignatures(classSigStr, classTypeParamNames, methodSignatures, methodSigSeen)

		if len(methodSignatures) > 0 {
			c.FuncCtx.MethodSignatures = methodSignatures
		}
		// Record same-class CONSTRUCTOR generic signatures keyed by argument count, for the `this(...)`
		// self-call wildcard argument cast (FunctionCallExpression.ctorWildcardArgCast). Kept SEPARATE
		// from methodSignatures (which deliberately skips <init>) so the general same-class method path is
		// untouched. OFFSET GUARD: a non-static inner class's constructor Signature omits the synthetic
		// leading this$0/outer-capture parameters, so its signature-param count is LESS than the descriptor
		// (= call argument) count. Recording it would mis-index arguments.
		// Only record when the two counts MATCH (top-level / static-nested constructors). Overloads
		// colliding on arity are dropped..

		ctorSignatures := map[int]string{}
		ctorSeen := map[int]bool{}
		ctorByDesc := map[string]string{}
		for _, m := range c.obj.Methods {
			name, err := c.obj.getUtf8(m.NameIndex)
			if err != nil || name != "<init>" {
				continue
			}
			descriptor, err := c.obj.getUtf8(m.DescriptorIndex)
			if err != nil || descriptor == "" {
				continue
			}
			descArgc := len(methodParamFieldDescriptors(descriptor))
			for _, attr := range m.Attributes {
				sigAttr, ok := attr.(*SignatureAttribute)
				if !ok {
					continue
				}
				sigStr, err := c.obj.getUtf8(sigAttr.SignatureIndex)
				if err != nil || sigStr == "" || (!strings.HasPrefix(sigStr, "(") && !strings.HasPrefix(sigStr, "<")) {
					continue
				}
				_, sigParams, _ := types.ParseMethodSignatureFull(sigStr, c.FuncCtx)
				// Descriptor-keyed table keeps inner-class ctors whose Signature omits
				// synthetic this$0 (sigParams < descArgc). Consumers align by tail
				// (ctorFormalAt). Arity-keyed table stays offset-safe (counts must match).
				ctorByDesc[descriptor] = sigStr
				if len(sigParams) != descArgc {
					continue
				}
				if ctorSeen[descArgc] {
					delete(ctorSignatures, descArgc)
					continue
				}
				ctorSeen[descArgc] = true
				ctorSignatures[descArgc] = sigStr
			}
		}
		if len(ctorSignatures) > 0 {
			c.FuncCtx.ConstructorSignatures = ctorSignatures
		}
		if len(ctorByDesc) > 0 {
			c.FuncCtx.ConstructorSignaturesByDesc = ctorByDesc
		}

		// Seed the unified cross-class generic resolver (types.ResolveInstantiatedParamType): record this
		// class's own class Signature and install a lazy sibling-signature provider so a call on ANY
		// jar-internal receiver (this / local / field of a parameterized type) can recover its erased
		// argument cast by walking the receiver's generic supertype hierarchy with proper type-argument
		// substitution -- the root-cause generalization of the same-class / identity-one-level special
		// cases. Only wired on the jar / DecompileWithResolver path (foldSiblingResolver != nil).
		c.FuncCtx.ClassSig = classSigStr
		c.wireFlattenedLexicalTypeScopes()
		c.FuncCtx.SiblingClassSig = c.buildSiblingClassSig()
		c.FuncCtx.LambdaTargetClassSig = c.buildLambdaTargetClassSig()
		c.FuncCtx.SiblingSourceClassFormals = c.buildSiblingSourceClassFormals()
		c.FuncCtx.SourceBridgeTarget = c.buildSourceBridgeTargets()
		c.FuncCtx.SiblingSuperTypes = c.buildSiblingSuperTypes()
		c.FuncCtx.SiblingClassAccessible = c.buildSiblingClassAccessible()
		c.FuncCtx.SiblingCtorSig = c.buildSiblingCtorSig()
		c.FuncCtx.SiblingFieldSig = c.buildSiblingFieldSig()
	}
	packageSource := ""
	if packageName != "" {
		packageSource = fmt.Sprintf("package %s;\n\n", class_context.SafePackageName(packageName))
	}
	if className == "" {
		return "", utils.Error("className is empty")
	}

	annoStrs := []string{}
	if nativeMemberDocumentationDeprecated(c.obj, c.Work) {
		annoStrs = append(annoStrs, "/** @deprecated */")
	}
	for _, info := range lo.Filter(c.obj.Attributes, func(item AttributeInfo, index int) bool {
		_, ok := item.(*RuntimeVisibleAnnotationsAttribute)
		return ok
	}) {
		for _, annotation := range info.(*RuntimeVisibleAnnotationsAttribute).Annotations {
			res, err := c.DumpAnnotation(annotation)
			if err != nil {
				return "", utils.Wrap(err, "DumpAnnotation failed")
			}
			annoStrs = append(annoStrs, res)
		}
	}
	if TryRecordLayout != nil {
		if layout := TryRecordLayout(c); layout != nil && layout.Keyword != "" {
			if layout.Components != "" {
				classTypeParams = layout.Components
			}
			if layout.DropExtendsRecord {
				// A record declaration has no explicit `extends Record`, but it
				// may still implement interfaces. Drop only the extends clause;
				// clearing the whole suffix loses `implements Shape` and makes
				// every use of the record as its sealed interface fail javac.
				if idx := strings.Index(superStr, " implements "); idx >= 0 {
					superStr = superStr[idx:]
				} else {
					superStr = ""
				}
			}
			c.recordSkipMethods = layout.SkipMethodKeys
			c.recordSkipFields = layout.SkipFieldNames
			c.recordKeyword = layout.Keyword
		}
	}
	c.prepareNativeStandaloneAssertion()
	c.prepareRawAssertionStorage()
	// Check the actual declaration at publication as well as during planning.
	// Dependency-only views have no source ownership and retain ordinary
	// rendering; a native certificate cannot borrow its broader alphabet.
	nativeNames := c.nativeMemberRoot != nil && c.nativeMemberRoot.owner != "" || c.nativeAnonymousRoot != nil ||
		c.nativeMemberCurrent != nil || c.nativeMethodLocalCurrent != nil || c.nativeEnumConstantCurrent != nil || c.nativeCaptureFields != nil || c.nativeStandaloneAssertion != nil
	if nativeNames && !nativeDeclarationNamesCompatible(c.obj, c.Work) {
		return "", fmt.Errorf("native declaration names are not representable by the source compiler protocol")
	}
	methods, err := c.DumpMethods()
	if err != nil {
		if isRequestWorkError(err) {
			return "", err
		}
		return "", utils.Wrap(err, "DumpMethods failed")
	}
	fields, err := c.DumpFields()
	if err != nil {
		return "", utils.Wrap(err, "DumpFields failed")
	}
	if c.interfaceLambdaInitializer != nil && !c.bindInterfaceLambdaInitializerFields(fields) {
		return "", fmt.Errorf("interface initializer field source packet is unproved")
	}
	if AfterMembersDumped != nil {
		AfterMembersDumped(c)
	}
	// Enum constant-body cross-class folding: when a multi-class resolver is available, recover each
	// constant's synthetic `Outer$N` subclass body and inline it as `CONST { ...body... }`. Computed
	// once (before assemble, which may run twice on the degradation path) so required imports are
	// merged into funcCtx ahead of the import-assembly step below. Empty (nil) on the single-class
	// path, leaving the constant render hook untouched.
	enumConstantBodies, enumFoldErr := c.foldEnumConstantBodies(isEnum)
	if enumFoldErr != nil {
		return "", enumFoldErr
	}
	// Compute member scopes and merge their imports once before assembly.
	members, memberErr := c.renderNativeMembers()
	if memberErr != nil && c.nativeMemberRoot != nil {
		c.nativeMemberRoot.failed = true
	}
	var classKeyword string
	if c.recordKeyword != "" {
		classKeyword = " " + c.recordKeyword
	} else if !nonClassKeyword {
		classKeyword = " class"
	}
	// assemble renders the full compilation unit from the current methods/fields. It is a
	// closure so the syntax safety net can re-render after degrading malformed members.
	var ordinaryMethodSpans []ordinaryConstructorMethodSourceSpan
	assemble := func() string {
		ordinaryMethodSpans = ordinaryMethodSpans[:0]
		// strings.Builder instead of `attrs += ...`: a class with many methods otherwise
		// triggers O(n^2) string concatenation (each += re-copies the whole accumulated
		// body), which profiling flagged as a top dumper allocator. The builder produces
		// the exact same bytes in O(n).
		var attrsB strings.Builder
		if len(fields) > 0 {
			attrsB.WriteString("\n\t// Fields\n")
			enumFields := make([]dumpedFields, 0, len(fields))
			ordinaryFields := make([]string, 0, len(fields))
			for _, field := range fields {
				if isEnum && field.enumConstant {
					enumFields = append(enumFields, field)
					continue
				}
				ordinaryFields = append(ordinaryFields, field.annotations+field.code)
			}
			trackEnumFactories := false
			if isEnum {
				for _, method := range methods {
					trackEnumFactories = trackEnumFactories || method != nil && method.enumLambdaInitializer != nil
				}
			}
			var enumPackets []enumLambdaConstantPacket
			for idx, enumSimple := range enumFields {
				spelling := enumSimple.fieldName
				ann := enumSimple.annotations
				if src := c.enumConstantSourceName[enumSimple.fieldName]; src != "" {
					// The hidden name is the constant. Annotations stay on the
					// bytecode field, which is emitted as the alias below.
					spelling, ann = src, ""
				}
				constStr := ann + spelling
				if args := c.enumConstantArgs(enumSimple.fieldName); args != "" {
					constStr += "(" + args + ")"
				}
				body := enumConstantBodies[enumSimple.fieldName]
				separator := ",\n"
				if idx == len(enumFields)-1 {
					separator = ";\n"
				}
				attrsB.WriteString("\t")
				attrsB.WriteString(constStr)
				attrsB.WriteString(body)
				attrsB.WriteString(separator)
				if trackEnumFactories || len(c.sourceFlatEnumBodies) != 0 {
					cost := int64(len(constStr)+len(body)+3) + int64(len(enumFields))*64
					if c.Work != nil && c.Work.CheckAlloc(cost) != nil {
						return ""
					}
					packet := "\t" + constStr + body + separator
					enumPackets = append(enumPackets, enumLambdaConstantPacket{name: enumSimple.fieldName, source: packet})
				}
			}
			if trackEnumFactories && !c.bindEnumLambdaInitializerPackets(methods, enumPackets) {
				return ""
			}
			if !c.bindFlatEnumPublicationPackets(enumPackets) {
				return ""
			}
			for _, enumSimple := range enumFields {
				src := c.enumConstantSourceName[enumSimple.fieldName]
				if src == "" {
					continue
				}
				attrsB.WriteString("\t")
				attrsB.WriteString(enumSimple.annotations)
				attrsB.WriteString("public static final ")
				attrsB.WriteString(className)
				attrsB.WriteString(" ")
				attrsB.WriteString(enumSimple.fieldName)
				attrsB.WriteString(" = ")
				attrsB.WriteString(src)
				attrsB.WriteString(";\n")
			}
			if isEnum && len(enumFields) == 0 && (len(ordinaryFields) > 0 || len(methods) > 0) {
				// Java requires a separator before enum body declarations when the constant list is empty:
				// `enum E { ; int x; }`.
				attrsB.WriteString("\t;\n")
			}
			for _, ordinaryField := range ordinaryFields {
				attrsB.WriteString("\t")
				attrsB.WriteString(ordinaryField)
				attrsB.WriteString("\n")
			}
		}
		if isEnum && len(fields) == 0 && len(methods) > 0 {
			attrsB.WriteString("\n\t;\n")
		}
		if len(methods) > 0 {
			attrsB.WriteString("\n")
			for _, method := range methods {
				attrsB.WriteString("\t")
				if c.ordinaryConstructorEmissionSeen || len(c.constructorLowerings) != 0 {
					ordinaryMethodSpans = append(ordinaryMethodSpans, ordinaryConstructorMethodSourceSpan{method: method, start: attrsB.Len()})
				}
				attrsB.WriteString(method.code)
				attrsB.WriteString("\n")
			}
		}
		// Owned members already completed their own rendering and recovery.
		// Keep them outside the enclosing class's source-recovery input.
		attrs := attrsB.String()
		result := fmt.Sprintf("%s%s %s%s%s {%s}", accessFlags, classKeyword, className, classTypeParams, superStr, attrs)
		if len(annoStrs) > 0 {
			result = fmt.Sprintf("%s\n%s", strings.Join(annoStrs, "\n"), result)
		}
		var importsB strings.Builder
		for _, s := range funcCtx.GetAllImported() {
			if utils.StringSliceContain(buildInLib, s) {
				continue
			}
			// Import spelling is already normalized by GetAllImported per type kind:
			//   - EXTERNAL stdlib nested type -> reduced to the OUTER class (java.util.Map), no '$';
			//     the body renders the dotted Outer.Inner source spelling against that import.
			//   - SAME-JAR Yak flat unit -> kept as the flat `pkg.Outer$Inner` name; the body renders
			//     the matching flat `Outer$Inner` reference and the import resolves to the sibling
			//     flat unit `Outer$Inner.java` ('$' is a legal identifier char, so `import a.b.C$D;`
			//     is valid Java - verified). Rewriting '$'->'.' here (legacy behaviour, on the false
			//     premise that imports cannot carry '$') turned it into `import pkg.Outer.Inner;`, which
			//     does NOT resolve because Yak's flat `Outer.java` has no nested `Inner` (it is a
			//      separate flat unit).
			// So emit the (already correct) import string verbatim.
			importsB.WriteString("import ")
			importsB.WriteString(s)
			importsB.WriteString(";\n")
		}
		for _, s := range funcCtx.StaticMethodImports.Imports() {
			importsB.WriteString("import static ")
			importsB.WriteString(s)
			importsB.WriteString(";\n")
		}
		if importsB.Len() > 0 {
			importsB.WriteByte('\n')
		}
		importsStr := importsB.String()
		if c.nativeMemberCurrent != nil {
			// Owned declarations keep their original annotation prefix. The
			// assembler knows the exact unit preamble; no class-keyword search
			// through annotation values is necessary to extract the declaration.
			c.nativeMemberUnitPrefix = packageSource + importsStr
		}
		// Offsets come from the actual writers and concatenation, not a Java
		// source search. Annotation/import preambles belong to the frozen frame.
		methodOffset := len(packageSource) + len(importsStr) + len(result) - len(attrs) - 1
		for i := range ordinaryMethodSpans {
			ordinaryMethodSpans[i].start += methodOffset
		}
		return packageSource + importsStr + result
	}

	full := assemble()

	if proposed, known := c.proposeLeadingStaticInitializerOrder(methods); known {
		previous := methods
		methods = proposed
		candidate := assemble()
		if c.native8LambdaSourceIdentitiesClosed(candidate, nil, methods) {
			full = candidate
		} else {
			methods = previous
			full = assemble()
		}
	}

	if proposed, known := c.proposeLexicalLambdaMethodOrder(full, members, methods); known {
		previous := methods
		methods = proposed
		candidate := assemble()
		if c.native8LambdaSourceIdentitiesClosed(candidate, nil, methods) {
			full = candidate
		} else {
			methods = previous
			full = assemble()
		}
	}
	if err := funcCtx.StaticMethodImports.Error(); err != nil {
		if c.Work != nil && c.Work.Err() != nil {
			return "", c.Work.Err()
		}
		c.appendDiagnostic(DecompileDiagnostic{Code: "static_owner_binding_unknown", Method: funcCtx.StaticMethodImports.FailedMethod(), Message: err.Error()})
		// Assembly is rejected as a whole: no declaration was published with
		// an accepted source witness, even if an unrelated method was printable.
		if c.report != nil {
			for i := range c.report.Members {
				c.report.Members[i].State = "unsupported"
				c.report.Members[i].Evidence = "source unit rejected because invocation owner binding was unproved"
			}
		}
		return "", err
	}
	if c.Work != nil {
		if err := c.Work.CheckAlloc(int64(len(full))); err != nil {
			return "", err
		}
	}
	if c.options.Mode == Precision && c.report != nil {
		c.appendDiagnostic(DecompileDiagnostic{Code: "legacy_source_recovery_disabled", Message: "Unproven class-source repairs are disabled. Core structuring and type recovery still require round-trip validation."})
	}
	if c.options.Mode != Precision && EnableDecompileSyntaxValidation && len(full) < 50000 {
		if err := validateJavaSyntax(full); err != nil && !errors.Is(err, ErrSyntaxUnavailable) {
			// The assembled class is not valid Java. Degrade malformed members (using the real
			// class header so interface/enum/constructor context is honored) and re-render, so a
			// single broken method/field cannot make the whole class un-parseable.
			header := fmt.Sprintf("%s%s %s%s", accessFlags, classKeyword, className, superStr)
			methods = c.degradeInvalidMethods(header, methods)
			fields = c.degradeInvalidFields(header, className, isEnum, fields)
			full = assemble()
			if err := validateJavaSyntax(full); err != nil && !isDollarIdentifierValidatorGap(full, err) {
				log.Warnf("decompiled class %s still has syntax errors after degradation: %v", c.ClassName, err)
			}
		}
	}
	c.recordMembers(methods, fields)
	ordinaryClassSource, ordinaryClassErr := c.newOrdinaryConstructorClassSource(full, methods, ordinaryMethodSpans)
	if ordinaryClassErr != nil {
		return "", ordinaryClassErr
	}
	priorOrdinaryClassSource := c.ordinaryConstructorClassSource
	c.ordinaryConstructorClassSource = ordinaryClassSource
	defer func() { c.ordinaryConstructorClassSource = priorOrdinaryClassSource }()
	if c.options.Mode != Precision {
		// Enum-switch projection belongs to the certified original statement
		// protocol. Unproved mapping arrays and integer dispatch remain intact:
		// source spelling cannot establish initializer effects, artifact ownership
		// or the compiler's numbered-helper namespace.
		// Capture snapshots require stable source bindings. Definite assignment
		// is established by original reaching definitions, not guessed defaults.
		full = c.sourceRewrite("fixLambdaLoopCapture", "class_source", full, func(source string) string {
			return fixLambdaLoopCaptureWithStableBindings(source, c.completedLambdaStableSourceBindings(source, methods))
		})
		// removeUnreachableSwitchBreak drops `break;` after a nested switch whose default throws/returns.
		//=1.
		full = c.sourceRewrite("removeUnreachableSwitchBreak", "class_source", full, removeUnreachableSwitchBreak)
		// Restore the erased type-variable cast required by the throws clause.
		full = c.sourceRewrite("fixThrowTypeVarCast", "class_source", full, fixThrowTypeVarCast)
		full = c.sourceRewrite("fixAlreadyCaughtDuplicateCatch", "class_source", full, fixAlreadyCaughtDuplicateCatch)
		full = c.sourceRewrite("fixDupThrowableCatchFinally", "class_source", full, fixDupThrowableCatchFinally)
		full = c.sourceRewrite("fixCtorNPECheckBeforeThis", "class_source", full, fixCtorNPECheckBeforeThis)
		full = c.sourceRewrite("fixCtorDelegationArgumentSpills", "class_source", full, fixCtorDelegationArgumentSpills)
		backingField := c.enumSyntheticBackingField
		full = c.sourceRewrite("fixEnumClinitIllegalNew", "class_source", full, func(source string) string {
			return stripEnumBackingAssignment(fixEnumClinitIllegalNew(source), backingField)
		})
		if backingField != "" && c.nativeEnumBacking != nil && c.nativeEnumBacking.entriesField != "" {
			// Kotlin publishes the same backing array as an EnumEntries view. The
			// backing field is source-erased; values() regenerates an identical
			// declaration-order copy. Shield literals/comments while replacing.
			full = c.sourceRewrite("fixKotlinEnumEntries", "class_source", full, func(source string) string {
				return rewriteJavaCode(source, func(code string) string {
					return strings.ReplaceAll(code, backingField, "values()")
				})
			})
		}
		full = c.sourceRewrite("fixHardjarShapes", "class_source", full, c.fixHardjarShapesObserved)
		full = c.sourceRewrite("fixBooleanZeroLiteral", "class_source", full, fixBooleanZeroLiteral)
		full = c.sourceRewrite("fixObjectUsedAsInt", "class_source", full, fixObjectUsedAsInt)
		full = c.sourceRewrite("fixThrowObjectAsThrowable", "class_source", full, fixThrowObjectAsThrowable)
	}
	if ordinaryClassSource != nil && !ordinaryClassSource.finish(full) {
		return "", fmt.Errorf("ordinary constructor class-source boundary is not closed")
	}
	if len(members) != 0 {
		// Assemble completed lexical declarations only after the enclosing
		// class's recovery. Its metadata cannot justify edits in a child scope.
		open := javaIndexTopBrace(full)
		close := -1
		if open >= 0 {
			close = javaMatchBrace(full, open)
		}
		if open < 0 || close < 0 || strings.TrimSpace(full[close+1:]) != "" {
			if c.nativeMemberRoot != nil {
				c.nativeMemberRoot.failed = true
			}
			return "", fmt.Errorf("member source enclosing boundary unproved")
		}
		memberSource := strings.Join(members, "")
		if err := c.ensureOutput(int64(len(full)) + int64(len(memberSource))); err != nil {
			return "", err
		}
		if c.Work != nil && (!nativeProofWork(c.Work, int64(len(full))) || c.Work.CheckAlloc(int64(len(full))+int64(len(memberSource))) != nil) {
			return "", fmt.Errorf("member source assembly budget")
		}
		if p := c.nativeMemberRoot; p != nil && c.obj.GetClassName() == p.owner {
			p.registrationMethods = c.nativeMemberRegistrationMethods(methods)
			var known bool
			full, known = nativeMemberRegistrationLayout(p, full, members, c.Work, c.nativeRenderedMemberNames)
			if !known {
				p.failed = true
				return "", fmt.Errorf("member accessor registration layout unproved")
			}
		} else {
			if c.nativeMemberRoot != nil && c.nativeMemberCurrent != nil {
				// Keep the actual completed child boundaries for the root's
				// shared compiler-registration schedule. No source-name parser
				// is allowed to infer lexical ownership from dollar spelling.
				c.nativeRegistrationScope = &nativeMemberRegistrationScope{owner: c.obj.GetClassName(), source: full, members: members, memberOwners: c.nativeRenderedMemberNames}
			}
			full = full[:close] + memberSource + full[close:]
		}
	}
	if err := c.ensureOutput(int64(len(full))); err != nil {
		return "", err
	}
	if c.Work != nil && c.Work.Err() != nil {
		return "", c.Work.Err()
	}
	if !c.closeSerializableReferenceSource(full, methods) {
		return "", fmt.Errorf("serializable reference/deserializer source packet is not closed")
	}
	if reordered, closed := c.native8LambdaSourceIdentityLayout(full, members, methods); closed {
		full = reordered
	} else {
		if c.Work != nil && c.Work.Err() != nil {
			return "", c.Work.Err()
		}
		c.appendDiagnostic(DecompileDiagnostic{Code: "bootstrap_unknown", Message: "lambda implementation identities cannot be regenerated from the final source order"})
		if !(c.options.RetainUnprovedSource && c.options.Mode != Precision) {
			return "", fmt.Errorf("lambda implementation source identities are unproved")
		}
	}
	if packet := c.nativeAssertionProtocol(); packet != nil && c.nativeStandaloneAssertion == nil && !packet.pureInitializer && c.nativeAssertionInitProjection != packet {
		return "", fmt.Errorf("assertion initializer source projection incomplete")
	}
	if !c.nativeStandaloneAssertionClosed(full) {
		if c.Work != nil && c.Work.Err() != nil {
			return "", c.Work.Err()
		}
		return c.retryWithoutStandaloneAssertion()
	}
	if c.serializableReferencePlan != nil && !c.closeSerializableReferenceSource(full, methods) {
		return "", fmt.Errorf("final serializable reference source changed after compiler layout")
	}
	c.recordEnumRegeneratedMembers(full, methods)
	if !c.publishPrivateNestCompletion(full, methods) {
		return "", fmt.Errorf("private nest source publication is not closed")
	}
	if !c.publishArtifactLambdaMetadata(full, members, methods) {
		return "", fmt.Errorf("lambda postcompile metadata obligation is not closed")
	}
	if !c.sealArtifactLambdaPublication(full, members) {
		return "", fmt.Errorf("lambda metadata source-family publication is not closed")
	}
	if !c.publishRawAssertionStorage(full) {
		return "", fmt.Errorf("field identity source publication is not closed")
	}
	if !c.publishConstructorLowering(full, methods) {
		return "", fmt.Errorf("constructor lowering source publication is not closed")
	}
	c.recordStandaloneAssertionMembers(full)
	return full, nil
}

type dumpedFields struct {
	enumConstant bool // original ACC_ENUM and physical descriptor, never emitted spelling
	annotations  string
	code         string
	fieldName    string
	modifier     string
	typeName     string
}

func (c *ClassObjectDumper) DumpFields() ([]dumpedFields, error) {
	genuineEnum := c.isGenuineEnum()
	fields := make([]dumpedFields, 0, len(c.obj.Fields))
	for _, field := range c.obj.Fields {
		fieldName, _ := c.obj.getUtf8(field.NameIndex)
		if c.nativeAssertionProtocol() != nil && fieldName == nativeAssertionField {
			continue
		}
		if _, captured := c.nativeCaptureFields[fieldName]; captured {
			continue
		}
		accessFlagsVerbose, accessCode := getFieldAccessFlagsVerbose(field.AccessFlags)
		//if len(accessFlagsVerbose) < 1 {
		//	return nil, utils.Error("fields accessFlagsVerbose is empty")
		//}
		_ = accessFlagsVerbose
		accessFlags := accessCode
		if c.nestDemotePrivateMember(field) {
			accessFlags = strings.TrimSpace(strings.ReplaceAll(accessFlags, "private", ""))
		}
		name, err := c.obj.getUtf8(field.NameIndex)
		if err != nil {
			return nil, err
		}
		renderName := class_context.SafeIdentifier(name)
		if field.AccessFlags&8 != 0 {
			renderName = c.FuncCtx.StaticFieldName(c.obj.GetClassName(), name)
		}
		// The spelling alone is legal for a user field. Only the original
		// generated self-array has the compiler's backing-field identity.
		originalDescriptor, _ := sourceBridgeUTF8(c.obj, field.DescriptorIndex)
		backingSpelling := c.enumSyntheticBackingField
		if backingSpelling == "" {
			backingSpelling = "$VALUES"
		}
		if genuineEnum && name == backingSpelling && field.AccessFlags == 0x101a && originalDescriptor == "[L"+c.obj.GetClassName()+";" {
			continue
		}
		if c.recordSkipFields[name] {
			continue
		}
		descriptor, err := c.obj.getUtf8(field.DescriptorIndex)
		if err != nil {
			return nil, err
		}
		fieldType, err := types.ParseDescriptor(descriptor)
		if err != nil {
			return nil, err
		}

		// Scan the field attributes once to find the Signature (generic) attribute before
		// rendering the type. When a parseable generic signature is present, it overrides the
		// descriptor-derived type to recover erased generics (e.g. List<String> instead of List).
		for _, attr := range field.Attributes {
			if sigAttr, ok := attr.(*SignatureAttribute); ok {
				if sigStr, err := c.obj.getUtf8(sigAttr.SignatureIndex); err == nil && sigStr != "" {
					if sigType := types.ParseSignature(sigStr); sigType != nil {
						fieldType = sigType
					}
				}
			}
		}

		// fieldType.String already registers the needed imports and shortens (or
		// FQN-disambiguates) every class component via ShortTypeName, so the rendered
		// string is the final field type. Re-running Import/ShortTypeName on that whole
		// string corrupts parameterized, array, or primitive-array types.
		lastPacket := fieldType.String(c.FuncCtx)
		lastPacket = c.applyFieldTypeAnnotations(field, fieldType, lastPacket)
		valueLiteral := ""
		annotations := []string{}
		for _, attr := range field.Attributes {
			switch ret := attr.(type) {
			case *ConstantValueAttribute:
				value, err := c.obj.getConstantInfo(ret.ConstantValueIndex)
				if err != nil {
					log.Errorf("getConstantInfo(%d) failed", ret.ConstantValueIndex)
					continue
				}
				switch constVal := value.(type) {
				case *ConstantStringInfo:
					valueLiteral = javaUtf8IndexToStringLiteral(c.obj, constVal.StringIndex)
				case *ConstantIntegerInfo:
					// boolean/char are stored as int constants in the pool; render them
					// in their declared type so the field initializer type-checks
					// (e.g. `boolean B = true` instead of the illegal `boolean B = 1`).
					switch fieldType.String(c.FuncCtx) {
					case types.NewJavaPrimer(types.JavaBoolean).String(c.FuncCtx):
						if constVal.Value == 0 {
							valueLiteral = "false"
						} else {
							valueLiteral = "true"
						}
					default:
						valueLiteral = strconv.Itoa(int(constVal.Value))
					}
				case *ConstantLongInfo:
					valueLiteral = strconv.Itoa(int(constVal.Value))
					if !strings.HasSuffix(valueLiteral, "L") {
						valueLiteral += "L"
					}
				case *ConstantFloatInfo:
					valueLiteral = javaFloatLiteral(constVal.Value)
				case *ConstantDoubleInfo:
					valueLiteral = javaDoubleLiteral(constVal.Value)
				default:
					log.Errorf("when handling for fields unknown constant type: %T", constVal)
				}
			case *SyntheticAttribute:
			// synthetic (compiler-generated) field marker; no diagnostic needed
			case *DeprecatedAttribute:
			// log.Infof("field %s is deprecated", name)
			case *SignatureAttribute:
			case *UnparsedAttribute:
				// Silently ignore unrecognized attributes (RuntimeInvisibleTypeAnnotations,
				// PermittedSubclasses, Record, NestMembers, etc.) rather than flooding logs.
			case *RuntimeVisibleAnnotationsAttribute:
				for _, annotation := range ret.Annotations {
					if c.fieldAnnotationEmittedByType(field, fieldType, annotation, ret.IsInvisible) {
						continue
					}
					source, err := c.DumpAnnotation(annotation)
					if err != nil {
						return nil, err
					}
					annotations = append(annotations, source)
				}

			default:
				// Silently ignore unknown attribute types on fields.
			}
		}

		// ConstantValue initializes only static fields in the JVM. An instance
		// constant is still stored by <init>; if that store was not safely
		// lifted, keep the declaration blank and preserve its bytecode position.
		if valueLiteral != "" && !slices.Contains(accessFlagsVerbose, "static") && c.fieldDefaultValue[name] == "" {
			valueLiteral = ""
		}
		if valueLiteral != "" {
			fields = append(fields, dumpedFields{
				code:      fmt.Sprintf("%s %s %s = %s;", accessFlags, lastPacket, renderName, valueLiteral),
				fieldName: renderName,
				modifier:  accessFlags,
				typeName:  lastPacket,
			})
		} else if slices.Contains(accessFlagsVerbose, "final") && c.fieldDefaultValue[name] != "" {
			// A final field with a captured, hoistable initializer (constant-folded value
			// or a parameter-independent <init>/<clinit> assignment). Emit it inline.
			dumped := dumpedFields{
				code:      fmt.Sprintf("%s %s %s = %s;", accessFlags, lastPacket, renderName, c.fieldDefaultValue[name]),
				fieldName: renderName,
				modifier:  accessFlags,
				typeName:  lastPacket,
			}

			fields = append(fields, dumped)
		} else if c.isInterfaceLike() && slices.Contains(accessFlagsVerbose, "static") && slices.Contains(accessFlagsVerbose, "final") {
			fields = append(fields, dumpedFields{
				code:      fmt.Sprintf("%s %s %s = %s;", accessFlags, lastPacket, renderName, defaultInitializerForFieldType(lastPacket)),
				fieldName: renderName,
				modifier:  accessFlags,
				typeName:  lastPacket,
			})
		} else {
			// No initializer to emit (incl. blank finals assigned in the constructor /
			// static block). A bogus `= 0` here would be illegal for reference types and is
			// unnecessary: definite assignment in <init>/<clinit> keeps blank finals valid.
			fields = append(fields, dumpedFields{
				code:      fmt.Sprintf("%s %s %s;", accessFlags, lastPacket, renderName),
				fieldName: renderName,
				modifier:  accessFlags,
				typeName:  lastPacket,
			})
		}
		// Declaration identity is invariant under source ownership projection.
		// A same-typed ordinary alias is not a newly initialized enum constant.
		fields[len(fields)-1].enumConstant = genuineEnum && field.AccessFlags == 0x4019 && descriptor == "L"+c.obj.GetClassName()+";"
		if len(annotations) != 0 {
			// Keep annotations separate from the declaration: enum constants
			// have a different source spelling but are original field members.
			fields[len(fields)-1].annotations = strings.Join(annotations, " ") + " "
		}
	}
	return fields, nil
}

func defaultInitializerForFieldType(typeName string) string {
	switch strings.TrimSpace(typeName) {
	case "boolean":
		return "false"
	case "byte":
		return "(byte)0"
	case "char":
		return "(char)0"
	case "short":
		return "(short)0"
	case "int":
		return "0"
	case "long":
		return "0L"
	case "float":
		return "0.0F"
	case "double":
		return "0.0D"
	default:
		return "null"
	}
}

// enclosingTypeParamBounds projects original lexical declarations into the
// requested source variables. Ownership rows and static cuts determine scope;
// a dollar-spelled prefix is not evidence. External declarations may provide
// bindings without becoming owned source units. The grammar resolver keeps
// dependent bounds attached to their declaration and rejects hidden binders.
func (c *ClassObjectDumper) enclosingTypeParamBounds(free []string) map[string]string {
	if len(free) == 0 || c.foldSiblingResolver == nil && c.declarationResolver == nil {
		return nil
	}
	scopes, _, valid := c.flattenedMethodLexicalScopesResolved(c.nativeAnnotationDeclarationResolver())
	if !valid {
		return nil
	}
	signatures := make([]string, len(scopes))
	for i, scope := range scopes {
		signatures[i] = scope.Signature
	}
	if !nativeMethodLocalBindingBudget(signatures, "()V", c.Work) {
		return nil
	}
	names, bounds, _, valid := types.ProjectLexicalTypeParameters(scopes, free, c.FuncCtx)
	// This client supplies bounds, not declaration arity. A bound requiring an
	// additional formal cannot be spelled in the already selected declaration.
	if !valid || !typeNamesSubset(names, free) {
		return nil
	}
	return bounds
}

// enclosingTypeParamErasures follows original ownership and static cuts. The
// erasure of a hidden formal still belongs to its declaring environment; a
// source-owned sibling or a dollar-name prefix cannot supply that evidence.
func (c *ClassObjectDumper) enclosingTypeParamErasures(vars map[string]bool) (map[string]string, error) {
	result := map[string]string{}
	if len(vars) == 0 || c.foldSiblingResolver == nil && c.declarationResolver == nil {
		return result, nil
	}
	scopes, _, valid := c.flattenedMethodLexicalScopesResolved(c.nativeAnnotationDeclarationResolver())
	if !valid {
		return nil, fmt.Errorf("unproved original enclosing erasure scope for %s", c.obj.GetClassName())
	}
	names := make([]string, 0, len(vars))
	for name := range vars {
		names = append(names, name)
	}
	slices.Sort(names)
	var signatures []string
	for _, scope := range scopes {
		signatures = append(signatures, scope.Signature)
	}
	if !nativeMethodLocalBindingBudget(signatures, "()V", c.Work) {
		return nil, fmt.Errorf("enclosing erasure scope budget exhausted")
	}
	erasures, valid := types.LexicalTypeParameterErasures(scopes, names)
	if !valid {
		return nil, fmt.Errorf("unbound original enclosing erasure for %s", c.obj.GetClassName())
	}
	for name, descriptor := range erasures {
		result[name] = strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(descriptor, "L"), ";"), "/", ".")
	}
	return result, nil
}

// enclosingFormalTypeParamsForArity recovers the formal type-parameter NAMES of the NEAREST generic
// enclosing class, for a flattened NON-STATIC inner class that itself declares and uses NO type
// variables. Such a class injects nothing via the usage scan, so its flattened declaration has zero
// parameters; yet its reference sites carry the enclosing class's type arguments (a non-static inner's
// generic signatures encode `LOuter<TT;>.Inner;`, which parseSigClassType keeps on the flattened name).
// Re-declaring the enclosing formal parameters makes declaration and reference arities agree.
//
// SAFETY: returns nil unless (a) a cross-class resolver is available, (b) this class is a NON-STATIC
// inner per its own InnerClasses access flags (only those capture enclosing type variables at reference
// sites; static nested classes do not), and (c) some enclosing class on the binary-name `$` chain
// declares at least one formal type parameter. The NEAREST such enclosing class wins, matching
// parseSigClassType (which keeps the innermost non-empty argument list of `LOuter<..>.Mid<..>.Inner;`).
// The injected names may be unused, which is legal; raw reference sites stay valid; an injected arity
// always equals what reference signatures carry, so this cannot create "wrong number of type arguments".
// . No-op under single-class decompile (no resolver).
// typeNamesSubset reports whether every name in sub appears in super_ (set containment). Used to gate
// the enclosing-arity reconciliation: only when the inner class's used type-variable set is a subset of
// the nearest enclosing class's formal parameters is it safe to adopt that full ordered set (a used
// variable from a deeper enclosing scope or a method would NOT be covered, so those stay on the
// usage-based path). An empty sub is trivially a subset.
func typeNamesSubset(sub, super_ []string) bool {
	set := make(map[string]bool, len(super_))
	for _, n := range super_ {
		set[n] = true
	}
	for _, n := range sub {
		if !set[n] {
			return false
		}
	}
	return true
}

func (c *ClassObjectDumper) enclosingFormalTypeParamsForArity() []string {
	if c.foldSiblingResolver == nil {
		return nil
	}
	_, _, flags, member := originalMemberOwner(c.obj)
	if !member || flags&StaticFlag != 0 {
		return nil
	}
	scopes, method, valid := c.flattenedMethodLexicalScopesResolved(c.nativeAnnotationDeclarationResolver())
	if !valid || method {
		return nil
	}
	// The validated path uses InnerClasses/EnclosingMethod identities and
	// stops at every static declaration. Binary-name prefixes do not grant
	// access to an outer binder (including an otherwise unused type formal).
	for i := len(scopes) - 1; i >= 0; i-- {
		if names := types.ClassFormalTypeParamNames(scopes[i].Signature); len(names) > 0 {
			return names
		}
	}
	return nil
}

// genericSupertypeRawName returns the raw dotted class name of a (possibly generic) supertype type
// recovered from a class Signature, so it can be matched against the erased super_class / Interfaces
// names. Returns "" for type variables or anything that is not a class/parameterized type.
func genericSupertypeRawName(t types.JavaType) string {
	if t == nil {
		return ""
	}
	switch r := t.RawType().(type) {
	case *types.JavaParameterizedType:
		return r.RawClassName
	case *types.JavaClass:
		return r.Name
	}
	return ""
}

// collectInheritedThisMethodSignatures augments the same-class MethodSignatures table with the generic
// method signatures of a class's DIRECT supertypes (its superclass + directly-implemented interfaces),
// so a `this.get(objVal)` call to a method DECLARED on a supertype (not the current class) can still
// recover the source's `(K)` argument cast that the descriptor erased away.
//
// SAFETY (identity-mapping only): a supertype's method signature is copied VERBATIM into the current
// class's table only when the current class instantiates that supertype with the IDENTITY type-argument
// mapping -- i.e. `Sub<K,V> implements Super<K,V>` where each argument is a bare type variable whose
// name equals the supertype's corresponding formal parameter name AND is itself a current-class type
// variable. Under identity the supertype method's `(TK;)` uses the very same name K that is in scope on
// the current class, so the verbatim copy is sound and sameClassMethodParamType's `IsTypeParam` check
// remains the cast gate. A renamed/reordered/concrete instantiation (`Sub<X> implements Super<X,String>`)
// is NOT identity and is skipped -- copying verbatim there could cast to the wrong type variable. JDK /
// external supertypes are not in the jar (foldSiblingResolver misses) and are handled by the
// InstantiateJDKMethodParam path instead, so this only ever augments jar-internal supertypes. Only
// DIRECT supertypes are walked (one level); deeper chains are a documented residual. Collisions on
// (name, arity) across supertypes are dropped (set unresolvable) so no call binds the wrong signature.
// .
func (c *ClassObjectDumper) collectInheritedThisMethodSignatures(classSigStr string, classTypeParamNames []string, out map[string]string, seen map[string]bool) {
	if c.foldSiblingResolver == nil || classSigStr == "" || len(classTypeParamNames) == 0 {
		return
	}
	isCurrentTypeVar := func(name string) bool {
		for _, p := range classTypeParamNames {
			if p == name {
				return true
			}
		}
		return false
	}
	sup, ifaces := types.ParseClassSignatureSupers(classSigStr)
	supertypes := make([]types.JavaType, 0, len(ifaces)+1)
	if sup != nil {
		supertypes = append(supertypes, sup)
	}
	supertypes = append(supertypes, ifaces...)
	// Collect inherited signatures into a local map first so the same-class entries in `out`/`seen`
	// are never clobbered (same-class always wins). Keys colliding across multiple supertypes are
	// dropped as ambiguous.
	inherited := map[string]string{}
	dropped := map[string]bool{}
	for _, st := range supertypes {
		// Only a parameterized supertype carries the type arguments needed for the identity check; a
		// raw supertype (no `<...>`) provides no mapping and is skipped.
		pt, ok := st.RawType().(*types.JavaParameterizedType)
		if !ok || len(pt.TypeArgs) == 0 {
			continue
		}
		rawName := pt.RawClassName
		if rawName == "" {
			continue
		}
		data, ok := c.foldSiblingResolver(strings.ReplaceAll(rawName, ".", "/"))
		if !ok || len(data) == 0 {
			continue // JDK / external supertype not in this jar (covered by InstantiateJDKMethodParam)
		}
		sObj, err := c.parseResolved(data)
		if err != nil {
			continue
		}
		supSig := ""
		for _, attr := range sObj.Attributes {
			if sa, ok := attr.(*SignatureAttribute); ok {
				if s, err := sObj.getUtf8(sa.SignatureIndex); err == nil {
					supSig = s
				}
				break
			}
		}
		formalParams := types.ClassFormalTypeParamNames(supSig)
		if len(formalParams) == 0 || len(formalParams) != len(pt.TypeArgs) {
			continue
		}
		// Identity check: every type argument must be a bare type variable whose name equals the
		// supertype's corresponding formal parameter AND is a current-class type variable.
		identity := true
		for i, ta := range pt.TypeArgs {
			jc, ok := ta.RawType().(*types.JavaClass)
			if !ok || jc.Name != formalParams[i] || !isCurrentTypeVar(jc.Name) {
				identity = false
				break
			}
		}
		if !identity {
			continue
		}
		for _, m := range sObj.Methods {
			name, err := sObj.getUtf8(m.NameIndex)
			if err != nil || name == "" || name == "<init>" || name == "<clinit>" {
				continue
			}
			descriptor, err := sObj.getUtf8(m.DescriptorIndex)
			if err != nil || descriptor == "" {
				continue
			}
			for _, attr := range m.Attributes {
				sigAttr, ok := attr.(*SignatureAttribute)
				if !ok {
					continue
				}
				sigStr, err := sObj.getUtf8(sigAttr.SignatureIndex)
				if err != nil || sigStr == "" || (!strings.HasPrefix(sigStr, "(") && !strings.HasPrefix(sigStr, "<")) {
					continue
				}
				key := class_context.MethodSigKey(name, len(methodParamFieldDescriptors(descriptor)))
				if seen[key] {
					continue // declared on the current class: same-class signature wins
				}
				if dropped[key] {
					continue
				}
				if _, exists := inherited[key]; exists {
					// Same (name, arity) on two supertypes: ambiguous, drop so no call binds it.
					delete(inherited, key)
					dropped[key] = true
					continue
				}
				inherited[key] = sigStr
			}
		}
	}
	for k, v := range inherited {
		out[k] = v
		seen[k] = true
	}
}

// buildSiblingClassSig returns a lazy, cached provider of original declaration signature info
// (class Signature + (name,arity)->method Signature map) keyed by binary internal name, for the unified
// cross-class generic resolver (types.ResolveInstantiatedParamType, consumed in
// FunctionCallExpression.resolvedParamType). It reuses the same byte resolver + parse + Signature
// extraction that collectInheritedThisMethodSignatures uses, but exposes ARBITRARY classes (not just
// identity-mapped direct supertypes), so the resolver can walk a full hierarchy with real type-argument
// substitution. Returns nil when no cross-class resolver is available (single-class decompile), which
// disables the resolver walk (callers fall back to the JDK table / same-class paths). Caching keeps the
// per-class-dump cost bounded and the result deterministic (a nil cache entry records a confirmed miss).
func (c *ClassObjectDumper) buildSiblingClassSig() func(internalName string) (string, map[string]string, bool) {
	return c.buildGenericDeclarationSignatures(false)
}

func (c *ClassObjectDumper) buildLambdaTargetClassSig() func(internalName string) (string, map[string]string, bool) {
	return c.buildGenericDeclarationSignatures(true)
}

// Platform bytes are an additional declaration source for lambda target
// equations only. They do not enroll dependency classes, execute methods or
// change the existing ordinary-call signature provider's proof domain.
func (c *ClassObjectDumper) buildGenericDeclarationSignatures(platform bool) func(internalName string) (string, map[string]string, bool) {
	if c == nil || !platform && c.foldSiblingResolver == nil && c.archiveDeclarationResolver == nil && c.declarationResolver == nil {
		return nil
	}
	target := c.options.TargetSourceVersion
	if target == 0 && c.obj != nil {
		target = core.ClassMajorToSourceVersion(c.obj.MajorVersion)
	}
	type entry struct {
		classSig   string
		methodSigs map[string]string
		ok         bool
	}
	cache := map[string]*entry{}
	return func(internal string) (string, map[string]string, bool) {
		if e, hit := cache[internal]; hit {
			return e.classSig, e.methodSigs, e.ok
		}
		e := &entry{}
		cache[internal] = e
		var data []byte
		var ok bool
		if platform && c.obj != nil && c.obj.GetClassName() == internal {
			data, ok = c.obj.Bytes(), true
		}
		if !ok && c.foldSiblingResolver != nil {
			data, ok = c.foldSiblingResolver(internal)
		}
		// Dependencies supply declarations for source binding, never ownership
		// of emitted units. A fixed subclass's source formal can depend on a
		// generic ancestor outside its archive although the invoke is erased.
		if !ok && c.archiveDeclarationResolver != nil {
			data, ok = c.archiveDeclarationResolver(internal)
		}
		if !ok && c.declarationResolver != nil {
			data, ok = c.declarationResolver(internal)
		}
		if !ok && len(data) == 0 && platform {
			data, ok = jdkConstructorClassBytes(internal, target)
		}
		if !ok || len(data) == 0 {
			return "", nil, false
		}
		sObj, err := c.parseResolved(data)
		if err != nil || sObj == nil || sObj.GetClassName() != internal {
			return "", nil, false
		}
		for _, attr := range sObj.Attributes {
			if sa, ok := attr.(*SignatureAttribute); ok {
				if s, err := sObj.getUtf8(sa.SignatureIndex); err == nil {
					e.classSig = s
				}
				break
			}
		}
		if e.classSig == "" {
			// No generic Signature still has a real superclass/interface ABI.
			// Preserve those raw edges; no type arguments are invented.
			if parent := sObj.GetSupperClassName(); parent != "" {
				e.classSig = "L" + strings.ReplaceAll(parent, ".", "/") + ";"
			}
			for _, iface := range sObj.GetInterfacesName() {
				e.classSig += "L" + strings.ReplaceAll(iface, ".", "/") + ";"
			}
		}
		methodSigs := map[string]string{}
		methodSeen := map[string]bool{}
		for _, m := range sObj.Methods {
			name, err := sObj.getUtf8(m.NameIndex)
			if err != nil || name == "" || name == "<clinit>" {
				continue
			}
			descriptor, err := sObj.getUtf8(m.DescriptorIndex)
			if err != nil || descriptor == "" {
				continue
			}
			descKey := class_context.MethodDescKey(name, descriptor)
			if _, exists := methodSigs[descKey]; !exists {
				methodSigs[descKey] = ""
			}
			for _, attr := range m.Attributes {
				sigAttr, ok := attr.(*SignatureAttribute)
				if !ok {
					continue
				}
				sigStr, err := sObj.getUtf8(sigAttr.SignatureIndex)
				if err != nil || sigStr == "" || (!strings.HasPrefix(sigStr, "(") && !strings.HasPrefix(sigStr, "<")) {
					continue
				}
				// Descriptor-keyed entry: UNIQUE per overload, so it survives the arity-key
				// collision drop below and lets an exact-overload lookup (by the call's descriptor)
				// recover the right Signature. Canonical need: SortedLists.binarySearch has two
				// 5-arg overloads (`(List,E,KPB,KAB)` erasure-collides with `(List,Function,K,KPB,KAB)`)
				// whose shared arity key is dropped, leaving calleeParamIsErasedTypeVar unable to see
				// that the 3rd formal is the type variable K -> the spurious `(Comparable)` cast that
				// breaks binarySearch's K inference.
				if name == "<init>" {
					// Synthetic captured/outer parameters may be absent from
					// Signature. Never align constructor arguments by arity
					// or inherit an ancestor's constructor declaration.
					_, ps, _ := types.ParseMethodSignatureFull(sigStr, c.FuncCtx)
					if len(ps) == len(methodParamFieldDescriptors(descriptor)) {
						methodSigs[descKey] = sigStr
					} else if lifted, proved := constructorEnclosingDeclarationSignature(sObj, m, c.Work, c.nativeAnnotationDeclarationResolver()); proved {
						methodSigs[descKey] = lifted
					}
					continue
				}
				methodSigs[descKey] = sigStr
				key := class_context.MethodSigKey(name, len(methodParamFieldDescriptors(descriptor)))
				if methodSeen[key] {
					// (name, arity) collision (overload): ambiguous, drop so no arity-keyed call binds it.
					delete(methodSigs, key)
					continue
				}
				methodSeen[key] = true
				methodSigs[key] = sigStr
			}
		}
		e.methodSigs = methodSigs
		e.ok = true
		return e.classSig, e.methodSigs, true
	}
}

// buildSiblingCtorSig returns a lazy, cached provider of a jar-internal class's CONSTRUCTOR generic
// Signature keyed by DESCRIPTOR argument count. It complements the exact-descriptor constructor entries in buildSiblingClassSig: a `super(...)` call needs the superclass ctor's parameter types WITH type variables
// (e.g. `(BaseGraph<TN;>;TN;)V`) to know which arguments feed a bare type-variable parameter, so the
// erased `(N)` cast can be re-emitted. Only ctors whose Signature parameter count EQUALS the descriptor
// parameter count are recorded, or the original enclosing-port proof supplies a
// separate aligned binding view. Every same-arity overload collision is dropped. Returns nil when no cross-class resolver is available (single-class decompile).
func (c *ClassObjectDumper) buildSiblingCtorSig() func(internalName string, argc int) (string, bool) {
	if c.foldSiblingResolver == nil {
		return nil
	}
	type entry struct {
		ctorSigs map[int]string
		ok       bool
	}
	cache := map[string]*entry{}
	resolver := c.foldSiblingResolver
	return func(internal string, argc int) (string, bool) {
		e, hit := cache[internal]
		if !hit {
			e = &entry{}
			cache[internal] = e
			data, ok := resolver(internal)
			if ok && len(data) > 0 {
				if sObj, err := c.parseResolved(data); err == nil {
					ctorSigs := map[int]string{}
					seen := map[int]bool{}
					for _, m := range sObj.Methods {
						name, err := sObj.getUtf8(m.NameIndex)
						if err != nil || name != "<init>" {
							continue
						}
						descriptor, err := sObj.getUtf8(m.DescriptorIndex)
						if err != nil || descriptor == "" {
							continue
						}
						descArgc := len(methodParamFieldDescriptors(descriptor))
						// Count every constructor, including non-generic rivals.
						if seen[descArgc] {
							delete(ctorSigs, descArgc)
							continue
						}
						seen[descArgc] = true
						for _, attr := range m.Attributes {
							sigAttr, ok := attr.(*SignatureAttribute)
							if !ok {
								continue
							}
							sigStr, err := sObj.getUtf8(sigAttr.SignatureIndex)
							if err != nil || sigStr == "" {
								continue
							}
							// A method Signature may start with `<T:...>` (method-scope type parameters)
							// before the `(...)` parameter list, or directly with `(`. Accept both: a
							// super-constructor with a method-scope type variable can have a
							// Signature starting with `<M:`, which the old `HasPrefix("(")` check silently
							// dropped, making the ctor invisible to calleeParamIsErasedTypeVar and causing
							// a spurious arg cast to the erased first bound.
							if !strings.HasPrefix(sigStr, "(") && !strings.HasPrefix(sigStr, "<") {
								continue
							}
							_, sigParams, _ := types.ParseMethodSignatureFull(sigStr, nil)
							if len(sigParams) != descArgc {
								var proved bool
								sigStr, proved = constructorEnclosingBindingSignature(sObj, m, c.Work, c.nativeAnnotationDeclarationResolver())
								if !proved {
									continue
								}
							}
							ctorSigs[descArgc] = sigStr
						}
					}
					e.ctorSigs = ctorSigs
					e.ok = true
				}
			}
		}
		if !e.ok || e.ctorSigs == nil {
			return "", false
		}
		sig, ok := e.ctorSigs[argc]
		return sig, ok
	}
}

// buildSiblingFieldSig returns a lazy, cached provider of a jar-internal class's FIELD generic Signature
// keyed by field name. It complements buildSiblingClassSig (which carries only class + method
// Signatures): an INHERITED parameterized field's Signature lives in a superclass, absent from the
// current class's FieldSignatures, so `this.<inheritedField>.m(...)` loses the receiver's type
// arguments. Exposing per-class field Signatures lets types.ResolveInstantiatedFieldType walk the
// hierarchy and recover the instantiated field type. Every declared field is recorded
// using its generic Signature when present, otherwise
// its descriptor, which also prevents borrowing a shadowed ancestor field. Returns nil when no cross-class resolver
// is available (single-class decompile). A nil/empty cache entry records a confirmed miss.
func (c *ClassObjectDumper) buildSiblingFieldSig() func(internalName, fieldName string) (string, bool) {
	if c.foldSiblingResolver == nil {
		return nil
	}
	type entry struct {
		fieldSigs map[string]string
		ok        bool
	}
	cache := map[string]*entry{}
	resolver := c.foldSiblingResolver
	return func(internal, fieldName string) (string, bool) {
		e, hit := cache[internal]
		if !hit {
			e = &entry{}
			cache[internal] = e
			data, ok := resolver(internal)
			if ok && len(data) > 0 {
				if sObj, err := c.parseResolved(data); err == nil {
					fieldSigs := map[string]string{}
					for _, fld := range sObj.Fields {
						name, err := sObj.getUtf8(fld.NameIndex)
						if err != nil || name == "" {
							continue
						}
						// A raw redeclaration shadows an inherited generic field too.
						if descriptor, err := sObj.getUtf8(fld.DescriptorIndex); err == nil {
							fieldSigs[name] = descriptor
						}
						for _, attr := range fld.Attributes {
							sigAttr, ok := attr.(*SignatureAttribute)
							if !ok {
								continue
							}
							sigStr, err := sObj.getUtf8(sigAttr.SignatureIndex)
							if err != nil || sigStr == "" {
								continue
							}
							fieldSigs[name] = sigStr
							break
						}
					}
					e.fieldSigs = fieldSigs
					e.ok = true
				}
			}
		}
		if !e.ok || e.fieldSigs == nil {
			return "", false
		}
		sig, ok := e.fieldSigs[fieldName]
		return sig, ok
	}
}

// buildSiblingSuperTypes returns a lazy, cached provider of a jar-internal class's RAW direct supertype
// internal names (slash-form): its super_class followed by its direct interfaces. Unlike
// buildSiblingClassSig (which reads the generic Signature attribute and is empty for non-generic
// classes), it reads the always-present super_class / Interfaces constant-pool entries, so it resolves
// plain class hierarchies too. It powers the cross-class
// subtype/LUB widening (types.CrossClassDirectLUB). Returns nil when no cross-class resolver is
// available (single-class decompile), which disables the widening. A nil/empty cache entry records a
// confirmed miss (JDK/external class not in the jar) so the result is deterministic and bounded.
func (c *ClassObjectDumper) buildSiblingClassAccessible() func(string) (bool, bool) {
	if c.foldSiblingResolver == nil {
		return nil
	}
	self := strings.ReplaceAll(c.obj.GetClassName(), ".", "/")
	pkg := func(s string) string {
		if i := strings.LastIndexByte(s, '/'); i >= 0 {
			return s[:i]
		}
		return ""
	}
	cache := map[string][2]bool{}
	return func(name string) (bool, bool) {
		name = strings.ReplaceAll(name, ".", "/")
		if pkg(name) == pkg(self) {
			return true, true
		}
		if result, ok := cache[name]; ok {
			return result[0], result[1]
		}
		result := [2]bool{}
		defer func() { cache[name] = result }()
		raw, ok := c.foldSiblingResolver(name)
		if !ok {
			return false, false
		}
		obj, err := Parse(raw)
		if err != nil {
			return false, false
		}
		flags := obj.AccessFlags
		if inner, ok := innerSelfAccessFlags(obj); ok {
			flags = inner
		}
		result = [2]bool{flags&0x0001 != 0 || flags&0x0004 != 0, true}
		return result[0], result[1]
	}
}

func (c *ClassObjectDumper) buildSiblingSuperTypes() func(internalName string) ([]string, bool) {
	metadata := c.buildInvocationMetadata()
	target := c.options.TargetSourceVersion
	if target == 0 {
		target = core.ClassMajorToSourceVersion(c.obj.MajorVersion)
	}
	type entry struct {
		supers []string
		ok     bool
	}
	cache := map[string]*entry{}
	return func(internal string) ([]string, bool) {
		if e, hit := cache[internal]; hit {
			return e.supers, e.ok
		}
		e := &entry{}
		cache[internal] = e
		var data []byte
		var ok bool
		if c.foldSiblingResolver != nil {
			data, ok = c.foldSiblingResolver(internal)
		}
		if !ok && c.archiveDeclarationResolver != nil {
			data, ok = c.archiveDeclarationResolver(internal)
		}
		if !ok && c.declarationResolver != nil {
			data, ok = c.declarationResolver(internal)
		}
		if !ok {
			if parents, known := jdkReferenceSupertypes(internal, target); known {
				e.supers, e.ok = parents, true
				return e.supers, true
			}
			// Original dependency and platform declarations constrain a local's
			// type even when those classes do not own emitted source units.
			// Reuse the release-selected declaration provider; a CP reference
			// or a missing parent table cannot certify an inheritance edge.
			if declaration, known := metadata(internal); known && declaration.ParentsComplete {
				e.supers = append([]string(nil), declaration.Parents...)
				e.ok = true
				return e.supers, true
			}
			return nil, false
		}
		sObj, err := c.parseResolved(data)
		if err != nil || sObj == nil || sObj.GetClassName() != internal {
			return nil, false
		}
		var supers []string
		if sup := sObj.GetSupperClassName(); sup != "" {
			supers = append(supers, sup)
		}
		for _, iface := range sObj.GetInterfacesName() {
			if iface != "" {
				supers = append(supers, iface)
			}
		}
		e.supers = supers
		e.ok = true
		return e.supers, true
	}
}

// javaCharLiteralFromCode renders a char annotation value (stored as an int code point) as a valid
// Java char literal: printable ASCII becomes 'x' (with the four chars that need escaping handled),
// everything else becomes a '\uXXXX' escape so the result always compiles.
func javaCharLiteralFromCode(code int) string {
	return values.JavaUnitToCharLiteral(uint16(code))
}

// externalNestedEnumSourceName converts an enum-constant annotation value's binary type name
// `pkg/Outer$Inner` to its Java SOURCE spelling when the enum type is a NESTED type that is NOT a
// decompiled sibling unit -- i.e. an external dependency / JDK nested enum. It returns the dotted
// simple reference (`Outer.Inner`), the outer-class import (`pkg.Outer`), and ok=true.
//
// Same-JAR siblings are emitted and referenced as `Outer$Inner`. The classpath provides
// external nested enums under their original `Outer.Inner` source name. Using their
// binary name in an annotation causes javac to reject the annotation value.
// Resolving the binary name through foldSiblingResolver confirms that it is a decompiled
// sibling (keep flat, ok=false); a miss proves it is external (rewrite to dotted). With no resolver
// (single-class mode) we keep the legacy flat behavior.=1.
func (c *ClassObjectDumper) externalNestedEnumSourceName(internal string) (dottedSimple, outerImport string, ok bool) {

	if !strings.Contains(internal, "$") || c.foldSiblingResolver == nil {
		return "", "", false
	}
	if _, isSibling := c.foldSiblingResolver(internal); isSibling {
		return "", "", false // decompiled sibling -> keep the flat `Outer$Inner` name
	}
	fqcn := strings.ReplaceAll(internal, "/", ".") // pkg.Outer$Inner
	pkg, simple := class_context.SplitPackageClassName(fqcn)
	// Guard anonymous/local segments (Outer$1); never an enum, but stay safe.
	for _, seg := range strings.Split(simple, "$") {
		if seg == "" || (seg[0] >= '0' && seg[0] <= '9') {
			return "", "", false
		}
	}
	dottedSimple = strings.ReplaceAll(simple, "$", ".") // Outer.Inner
	if pkg != "" {
		outerImport = pkg + "." + strings.SplitN(simple, "$", 2)[0] // pkg.Outer
	}
	return dottedSimple, outerImport, true
}

// Annotation values and defaults are declaration references, just like a
// method's return descriptor. Resolve their original enum identity through the
// same source namespace before applying the legacy external-dependency path.
// A binary '$' is a legal top-level identifier; never infer lexical ownership
// by replacing it with a dot. Only a proved declaration binding may do that.
func (c *ClassObjectDumper) formatAnnotationEnumConstant(value any) (string, error) {
	enum, ok := value.(*EnumConstValue)
	if !ok || enum == nil || len(enum.TypeName) <= 2 || enum.TypeName[0] != 'L' || enum.TypeName[len(enum.TypeName)-1] != ';' {
		return "", fmt.Errorf("parse annotation error, invalid enum constant: %T", value)
	}
	internal := enum.TypeName[1 : len(enum.TypeName)-1]
	qualified := strings.ReplaceAll(internal, "/", ".")
	if c.FuncCtx.DeclarationSourceName != nil {
		if source, known := c.FuncCtx.DeclarationSourceName(qualified); known {
			return source + "." + enum.ConstName, nil
		}
	}
	if dotted, outerImport, known := c.externalNestedEnumSourceName(internal); known {
		if outerImport != "" {
			c.FuncCtx.Import(outerImport)
		}
		return dotted + "." + enum.ConstName, nil
	}
	return c.FuncCtx.ShortTypeName(qualified) + "." + enum.ConstName, nil
}

// formatAnnotationElementValue renders a single annotation element_value (the right-hand side of an
// element-value pair, or an AnnotationDefault's default value) into its Java source form. Extracted
// from DumpAnnotation so the annotation-default renderer (`@interface` element `default <value>`)
// can reuse the exact same value formatting.
func (c *ClassObjectDumper) formatAnnotationElementValue(element *ElementValuePairAttribute) (string, error) {
	valStr := ""
	switch element.Tag {
	case 'B', 'C', 'D', 'F', 'I', 'J', 'S', 'Z':
		constant := element.Value.(ConstantInfo)
		switch ret := constant.(type) {
		case *ConstantStringInfo:
			valStr = javaUtf8IndexToStringLiteral(c.obj, ret.StringIndex)
		case *ConstantLongInfo:
			valStr = fmt.Sprintf("%dL", ret.Value)
		case *ConstantIntegerInfo:
			if element.Tag == 'Z' {
				if ret.Value == 0 {
					valStr = "false"
				} else {
					valStr = "true"
				}
			} else if element.Tag == 'C' {
				valStr = javaCharLiteralFromCode(int(ret.Value))
			} else {
				valStr = fmt.Sprintf("%d", ret.Value)
			}
		case *ConstantDoubleInfo:
			valStr = annotationFloatingLiteral(ret.Value, 64)
		case *ConstantFloatInfo:
			valStr = annotationFloatingLiteral(float64(ret.Value), 32)
		default:
			return "", errors.New("parse annotation error, unknown constant type")
		}
	case 's':
		valStr = javaAnnotationStringLiteral(element.Value)
	case 'c':
		descStr, _ := element.Value.(string)
		classTyp, perr := types.ParseDescriptor(descStr)
		if perr != nil || classTyp == nil {
			fallback := strings.TrimSuffix(strings.TrimPrefix(descStr, "L"), ";")
			valStr = strings.Replace(fallback, "/", ".", -1) + ".class"
		} else {
			typeStr := classTyp.String(c.FuncCtx)
			// A PRIMITIVE class literal (void.class / int.class / boolean.class ...) must render the
			// raw keyword: it is never imported and must NOT pass through ShortTypeName -> SafeIdentifier,
			// which appends '_' to every Java keyword ("void" -> "void_"), emitting the uncompilable
			// `void_.class`. Only reference
			// (class) types get imported/short-named. Array types already bypass this branch below.
			// restores the old (broken) path.
			_, isPrimitive := classTyp.RawType().(*types.JavaPrimer)
			primitiveClassLit := isPrimitive
			if !classTyp.IsArray() && !primitiveClassLit {
				c.FuncCtx.Import(typeStr)
				typeStr = c.FuncCtx.ShortTypeName(typeStr)
			}
			valStr = typeStr + ".class"
		}
	case '@':
		annotation := element.Value.(*AnnotationAttribute)
		res, err := c.DumpAnnotation(annotation)
		if err != nil {
			return "", err
		}
		valStr = res
	case '[':
		l := element.Value.([]*ElementValuePairAttribute)
		eleList := []string{}
		for _, e := range l {
			res, err := c.formatAnnotationElementValue(e)
			if err != nil {
				return "", err
			}
			eleList = append(eleList, res)
		}
		valStr = fmt.Sprintf("{%s}", strings.Join(eleList, ", "))
	case 'e':
		return c.formatAnnotationEnumConstant(element.Value)
	default:
		return "", fmt.Errorf("parse annotation error, unknown tag: %c", element.Tag)
	}
	return valStr, nil
}

// annotationElementHasClassLiteral reports whether an annotation default value
// contains a class-literal ('c') tag (directly or as an array element).
func annotationElementHasClassLiteral(ev *ElementValuePairAttribute, depth int) bool {
	if ev == nil || depth > 16 {
		return false
	}
	if ev.Tag == 'c' {
		return true
	}
	if ev.Tag == '[' {
		if elems, ok := ev.Value.([]*ElementValuePairAttribute); ok {
			for _, item := range elems {
				if annotationElementHasClassLiteral(item, depth+1) {
					return true
				}
			}
		}
	}
	return false
}

func annotationMethodHasClassLiteralDefault(method *MemberInfo) bool {
	if method == nil {
		return false
	}
	for _, attr := range method.Attributes {
		if ad, ok := attr.(*AnnotationDefaultAttribute); ok && ad != nil {
			if annotationElementHasClassLiteral(ad.DefaultValue, 0) {
				return true
			}
		}
	}
	return false
}

// eraseAnnotationClassWildcardBounds strips parameterized type arguments inside
// a wildcard Class bound (`Class<? extends P<...>>` -> `Class<? extends P>`) when
// paired with a raw `'c'` class literal AnnotationDefault so the default remains
// assignable under JLS 9.6.1/9.7.
func eraseAnnotationClassWildcardBounds(t types.JavaType) types.JavaType {
	if t == nil {
		return nil
	}
	eraseSingle := func(candidate types.JavaType) (types.JavaType, bool) {
		pt, ok := types.AsParameterizedType(candidate)
		if !ok || pt == nil || pt.RawClassName != "java.lang.Class" || len(pt.TypeArgs) != 1 || pt.TypeArgs[0] == nil {
			return candidate, false
		}
		wc, ok := pt.TypeArgs[0].RawType().(*types.JavaWildcardType)
		if !ok || wc == nil || wc.Variant != "extends" || wc.Bound == nil {
			return candidate, false
		}
		boundPT, ok := types.AsParameterizedType(wc.Bound)
		if !ok || boundPT == nil || boundPT.RawClassName == "" {
			return candidate, false
		}
		return types.NewParameterizedType("java.lang.Class", []types.JavaType{
			&types.JavaWildcardType{
				Variant: "extends",
				Bound:   types.NewJavaClass(boundPT.RawClassName),
			},
		}), true
	}
	if t.IsArray() {
		dims := t.ArrayDim()
		erased, changed := eraseSingle(t.ElementType())
		if !changed || dims <= 0 {
			return t
		}
		res := erased
		for i := 0; i < dims; i++ {
			res = types.NewJavaArrayType(res)
		}
		return res
	}
	erased, _ := eraseSingle(t)
	return erased
}

// annotationElementDefaultClause returns the ` default <value>` suffix for an annotation element
// method (an abstract method of an @interface) when it carries an AnnotationDefault attribute, or
// "" otherwise. Without it javac rejects any use site that omits the element. Kill-switch:
// legacy option.
func (c *ClassObjectDumper) annotationElementDefaultClause(method *MemberInfo) string {
	if method == nil {
		return ""
	}
	for _, attr := range method.Attributes {
		ad, ok := attr.(*AnnotationDefaultAttribute)
		if !ok || ad.DefaultValue == nil {
			continue
		}
		val, err := c.formatAnnotationElementValue(ad.DefaultValue)
		if err != nil || val == "" {
			return ""
		}
		return " default " + val
	}
	return ""
}

func (c *ClassObjectDumper) DumpAnnotation(anno *AnnotationAttribute) (string, error) {
	result := ""

	annoName := anno.TypeName
	typ, err := types.ParseDescriptor(annoName)
	if err != nil {
		return "", fmt.Errorf("parse annotation error, %w", err)
	}
	classIns, ok := typ.RawType().(*types.JavaClass)
	if !ok {
		return "", errors.New("invalid annotation type")
	}
	annoName = c.FuncCtx.ShortTypeName(classIns.Name)
	var parseElement func(element *ElementValuePairAttribute) (string, error)
	parseElement = func(element *ElementValuePairAttribute) (string, error) {
		valStr := ""
		switch element.Tag {
		case 'B', 'C', 'D', 'F', 'I', 'J', 'S', 'Z':
			constant := element.Value.(ConstantInfo)
			switch ret := constant.(type) {
			case *ConstantStringInfo:
				valStr = javaUtf8IndexToStringLiteral(c.obj, ret.StringIndex)
			case *ConstantLongInfo:
				valStr = fmt.Sprintf("%dL", ret.Value)
			case *ConstantIntegerInfo:
				// boolean/char/byte/short/int annotation members ALL store a CONSTANT_Integer in the
				// pool; the element TAG carries the real Java type. Without dispatching on the tag a
				// boolean member emits `1`/`0` (javac: "int cannot be converted to boolean") and a char
				// member emits its code point (`59` instead of `';'`), so the decompiled annotation does
				// not compile. Render by tag.=1 restores raw ints.
				if element.Tag == 'Z' {
					if ret.Value == 0 {
						valStr = "false"
					} else {
						valStr = "true"
					}
				} else if element.Tag == 'C' {
					valStr = javaCharLiteralFromCode(int(ret.Value))
				} else {
					valStr = fmt.Sprintf("%d", ret.Value)
				}
			case *ConstantDoubleInfo:
				valStr = annotationFloatingLiteral(ret.Value, 64)
			case *ConstantFloatInfo:
				valStr = annotationFloatingLiteral(float64(ret.Value), 32)
			default:
				return "", errors.New("parse annotation error, unknown constant type")
			}
		case 's':
			valStr = javaAnnotationStringLiteral(element.Value)
		case 'c':
			// class element value: the raw value is a field descriptor like
			// "Lcom/example/Foo;" or "[I"; render it as a Java class literal "Foo.class".
			descStr, _ := element.Value.(string)
			classTyp, perr := types.ParseDescriptor(descStr)
			if perr != nil || classTyp == nil {
				fallback := strings.TrimSuffix(strings.TrimPrefix(descStr, "L"), ";")
				valStr = strings.Replace(fallback, "/", ".", -1) + ".class"
			} else {
				typeStr := classTyp.String(c.FuncCtx)
				// A PRIMITIVE class literal (void.class / int.class ...) must render the raw keyword:
				// it is never imported and must NOT go through ShortTypeName -> SafeIdentifier, which
				// mangles keywords ("void" -> "void_") into the uncompilable `void_.class`. See the
				// twin branch in formatAnnotationElementValue..
				_, isPrimitive := classTyp.RawType().(*types.JavaPrimer)
				primitiveClassLit := isPrimitive
				if !classTyp.IsArray() && !primitiveClassLit {
					c.FuncCtx.Import(typeStr)
					typeStr = c.FuncCtx.ShortTypeName(typeStr)
				}
				valStr = typeStr + ".class"
			}
		case '@':
			//ele.Value = ParseAnnotation(cp)
			annotation := element.Value.(*AnnotationAttribute)
			res, err := c.DumpAnnotation(annotation)
			if err != nil {
				return "", err
			}
			valStr = res
		case '[':
			//length := reader.readUint16()
			//l := []any{}
			//for k := 0; k < int(length); k++ {
			//	val := ParseAnnotationElementValue(cp)
			//	l = append(l, val)
			//}
			//ele.Value = l
			l := element.Value.([]*ElementValuePairAttribute)
			eleList := []string{}
			for _, e := range l {
				res, err := parseElement(e)
				if err != nil {
					return "", err
				}
				eleList = append(eleList, res)
			}
			valStr = fmt.Sprintf("{%s}", strings.Join(eleList, ", "))
		case 'e':
			return c.formatAnnotationEnumConstant(element.Value)
		default:
			return "", fmt.Errorf("parse annotation error, unknown tag: %c", element.Tag)
		}
		return valStr, nil
	}
	elementStrList := []string{}
	for _, element := range anno.ElementValuePairs {
		str, err := parseElement(element)
		if err != nil {
			return "", err
		}
		elementStrList = append(elementStrList, fmt.Sprintf("%s=%s", element.Name, str))
	}
	result = fmt.Sprintf("@%s(%s)", annoName, strings.Join(elementStrList, ", "))
	return result, nil
}

// normalizeCatchClauseType keeps a catch clause's declared type a legal reference type. A catch
// type must be a subtype of Throwable; when upstream type inference degrades the exception
// variable to a primitive (e.g. "boolean" from a reused slot) or an array, fall back to Throwable
// so the emitted Java stays syntactically valid.
func normalizeCatchClauseType(excType string) string {
	if strings.HasSuffix(excType, "[]") {
		return "Throwable"
	}
	switch excType {
	case "boolean", "byte", "char", "short", "int", "long", "float", "double", "void":
		return "Throwable"
	}
	return excType
}

// mergeNestedSameTypeCatches collapses the decompiler-synthesized "two catch clauses of the same
// type" shape. Java forbids a try from declaring two handlers of the same exception type, but it is
// exactly what javac's try-with-resources / try-catch-finally desugaring produces: an inner handler
// (e.g. the try-with-resources `catch (Throwable t) { primaryExc = t; throw t; }` that records the
// primary exception) whose protected region is itself covered by an outer Throwable cleanup ("any")
// handler. At runtime the inner handler runs first and unconditionally rethrows its caught
// exception, which the outer handler then catches; so the two handlers are sequential, not
// alternative. Reconstruct that ordering by concatenating the first handler's body (minus its
// trailing `throw e`) with the second handler's body, under the first handler's catch variable.
//
// The merge only fires on ADJACENT handlers of the same (normalized) type whose first member ends
// by unconditionally rethrowing its own caught variable. That signature is unique to the synthesized
// illegal shape, so the pass never reorders or merges distinct user-written handlers (which can
// never share a type anyway). Chains of three or more (nested try-with-resources) collapse by
// repeatedly merging the leading pair.
func mergeNestedSameTypeCatches(funcCtx *class_context.ClassContext, exceptions []*values.JavaRef, bodies [][]statements.Statement) ([]*values.JavaRef, [][]statements.Statement) {
	if len(bodies) < 2 || len(exceptions) != len(bodies) {
		return exceptions, bodies
	}
	catchTypeKey := func(ref *values.JavaRef) string {
		if ref == nil {
			return ""
		}
		t := ref.Type()
		if t == nil {
			return "Throwable"
		}
		return normalizeCatchClauseType(t.String(funcCtx))
	}
	// lastMeaningfulStmt returns the rendered text and index of the body's last statement that the
	// dumper would actually emit (MiddleStatement / StackAssignStatement are dropped at render time).
	lastMeaningfulStmt := func(body []statements.Statement) (string, int) {
		for i := len(body) - 1; i >= 0; i-- {
			switch body[i].(type) {
			case *statements.MiddleStatement, *statements.StackAssignStatement:
				continue
			}
			return strings.TrimSpace(body[i].String(funcCtx)), i
		}
		return "", -1
	}
	exc := append([]*values.JavaRef{}, exceptions...)
	bod := append([][]statements.Statement{}, bodies...)
	i := 0
	for i+1 < len(bod) {
		sameType := catchTypeKey(exc[i]) != "" && catchTypeKey(exc[i]) == catchTypeKey(exc[i+1])
		rethrows := false
		var throwIdx int
		varName := ""
		if sameType && exc[i] != nil {
			varName = strings.TrimSpace(exc[i].String(funcCtx))
			lastStr, lastIdx := lastMeaningfulStmt(bod[i])
			if lastIdx >= 0 && varName != "" && lastStr == "throw "+varName && plainCatchRethrowID(bod[i][lastIdx]) == exc[i].Id {
				rethrows = true
				throwIdx = lastIdx
			}
			// Also handle a wrapping rethrow: the catch body's last statement is
			// `throw SomeWrapper.rethrow(varName)` (or any `throw` mentioning varName),
			// which is semantically a rethrow — the finally block (the second same-type
			// handler) must still run. Match any throw statement that mentions the caught
			// variable name.
			if !rethrows && lastIdx >= 0 && varName != "" &&
				strings.HasPrefix(lastStr, "throw ") && lastStr != "throw "+varName && strings.Contains(lastStr, varName) {
				rethrows = true
				throwIdx = lastIdx
			}
		}
		if sameType && rethrows {
			// For a wrapping rethrow (`throw Failable.rethrow(t)`), the first catch's throw
			// statement must be PRESERVED — it declares `throws Throwable` (via the wrapper
			// method's signature), which covers wildcard-capture checked exceptions (CAP#1)
			// that a bare `throw t` does not. Insert the second catch body (the finally
			// cleanup code, minus its own trailing throw) BEFORE the first catch's throw.
			// For a plain `throw t`, the original behavior (drop the throw, append the second
			// body) is correct.
			lastStr, _ := lastMeaningfulStmt(bod[i])
			if strings.HasPrefix(lastStr, "throw ") && strings.Contains(lastStr, varName) &&
				lastStr != "throw "+varName {
				// Wrapping rethrow: keep the first catch's throw, insert second body before it.
				// Strip the second catch body's trailing throw (it's the finally's rethrow,
				// redundant since the first catch already rethrows).
				secondBody := bod[i+1]
				_, secondLastIdx := lastMeaningfulStmt(secondBody)
				if secondLastIdx >= 0 {
					secondThrowStr, _ := lastMeaningfulStmt(secondBody)
					if strings.HasPrefix(secondThrowStr, "throw ") {
						secondBody = append([]statements.Statement{}, secondBody[:secondLastIdx]...)
					}
				}
				merged := append([]statements.Statement{}, bod[i][:throwIdx]...)
				merged = append(merged, secondBody...)
				merged = append(merged, bod[i][throwIdx:]...) // keep the wrapping throw
				bod[i] = merged
			} else {
				// Plain rethrow: drop the throw, append the second body.
				merged := append([]statements.Statement{}, bod[i][:throwIdx]...)
				merged = append(merged, bindCleanupParameter(bod[i+1], exc[i+1], exc[i])...)
				bod[i] = merged
			}
			exc = append(exc[:i+1], exc[i+2:]...)
			bod = append(bod[:i+1], bod[i+2:]...)
			// Do not advance: the merged handler may chain into a further same-type handler.
			continue
		}
		i++
	}
	return exc, bod
}

// isUnconditionalTerminalStatement reports whether st unconditionally transfers control out of
// the current block: return / throw / break / continue (with or without a label). In valid Java
// any sibling statement that follows such a statement at the same nesting level is unreachable and
// is rejected by javac as a compile error. The decompiler occasionally synthesizes a structural
// jump (e.g. a `break;` to leave a loop) right after a real `return`/`throw`; emitting it would
// make the output uncompilable, so callers stop rendering a statement list once this returns true.
func isUnconditionalTerminalStatement(st statements.Statement, funcCtx *class_context.ClassContext) bool {
	switch s := st.(type) {
	case *statements.ReturnStatement:
		return true
	case *statements.CustomStatement:
		if _, known := s.SourceAssignmentForward(); known {
			return false
		}
		if _, known := s.SourceThrowOperand(); known {
			return true
		}
		if _, _, known := s.SourceTransferProtocol(); known {
			return true
		}
		t := strings.TrimSpace(s.String(funcCtx))
		switch {
		case t == "break", t == "continue", t == "return":
			return true
		case strings.HasPrefix(t, "break "), strings.HasPrefix(t, "continue "), strings.HasPrefix(t, "throw "):
			return true
		}
	case *statements.SynchronizedStatement:
		// Releasing the monitor does not add a normal continuation when
		// every body path returns, throws, or transfers to its lexical owner.
		return blockTerminates(s.Body, funcCtx)
	case *statements.DoWhileStatement:
		// An infinite loop (condition is the constant true) that never breaks back to its own
		// successor transfers control away forever, so any sibling after it is unreachable.
		// This is common after CFG structuring: a nested loop's exit is wired straight to the
		// outer loop's `continue LABEL`, leaving the inner do-while(true) with no break and a
		// dangling `continue;` behind it that javac rejects as an unreachable statement.
		if loopConditionIsConstTrue(s.ConditionValue, funcCtx) &&
			!loopBodyHasEscapingBreak(s.Body, s.Label, true, funcCtx) {
			return true
		}
	case *statements.WhileStatement:
		if loopConditionIsConstTrue(s.ConditionValue, funcCtx) &&
			!loopBodyHasEscapingBreak(s.Body, "", true, funcCtx) {
			return true
		}
	}
	return false
}

func needsTrailingIncompleteControlFlowThrow(statementList []statements.Statement, returnType types.JavaType, funcCtx *class_context.ClassContext) bool {
	if returnType == nil || returnType.String(funcCtx) == "void" {
		return false
	}
	for i := len(statementList) - 1; i >= 0; i-- {
		st := statementList[i]
		switch st.(type) {
		case *statements.MiddleStatement, *statements.StackAssignStatement:
			continue
		}
		switch s := st.(type) {
		case *statements.DoWhileStatement:
			return loopConditionIsConstTrue(s.ConditionValue, funcCtx) &&
				loopBodyHasEscapingBreak(s.Body, s.Label, true, funcCtx)
		case *statements.WhileStatement:
			return loopConditionIsConstTrue(s.ConditionValue, funcCtx) &&
				loopBodyHasEscapingBreak(s.Body, "", true, funcCtx)
		case *statements.IfStatement:
			return false
		default:
			return false
		}
	}
	return false
}

// ifElseAllArmsTerminate reports whether both the if-body and else-body of an IfStatement
// unconditionally terminate (return/throw/break/continue on every path). When true, the
// if/else is a complete terminator and no trailing throw is needed. When false (at least one
// arm can fall through), a trailing throw is needed to avoid "missing return statement".
func ifElseAllArmsTerminate(s *statements.IfStatement, funcCtx *class_context.ClassContext) bool {
	if s == nil {
		return false
	}
	ifTerminates := blockTerminates(s.IfBody, funcCtx)
	elseTerminates := len(s.ElseBody) > 0 && blockTerminates(s.ElseBody, funcCtx)
	return ifTerminates && elseTerminates
}

// blockTerminates reports whether a statement list unconditionally transfers control away
// (every path through the block ends in return/throw/break/continue or a terminating if/else).
func blockTerminates(body []statements.Statement, funcCtx *class_context.ClassContext) bool {
	for i := len(body) - 1; i >= 0; i-- {
		st := body[i]
		switch st.(type) {
		case *statements.MiddleStatement, *statements.StackAssignStatement:
			continue
		}
		return stmtTerminates(st, funcCtx)
	}
	return false
}

// stmtTerminates reports whether a single statement unconditionally transfers control away.
func stmtTerminates(st statements.Statement, funcCtx *class_context.ClassContext) bool {
	if st == nil {
		return false
	}
	switch s := st.(type) {
	case *statements.ReturnStatement:
		return true
	case *statements.IfStatement:
		return ifElseAllArmsTerminate(s, funcCtx)
	case *statements.SynchronizedStatement:
		return blockTerminates(s.Body, funcCtx)
	case *statements.TryCatchStatement:
		// A try/catch terminates iff the try body terminates and all catch bodies terminate.
		if !blockTerminates(s.TryBody, funcCtx) {
			return false
		}
		for _, cb := range s.CatchBodies {
			if !blockTerminates(cb, funcCtx) {
				return false
			}
		}
		return true
	case *statements.DoWhileStatement:
		// do-while(true) with no escaping break terminates.
		return loopConditionIsConstTrue(s.ConditionValue, funcCtx) &&
			!loopBodyHasEscapingBreak(s.Body, s.Label, true, funcCtx)
	case *statements.WhileStatement:
		return loopConditionIsConstTrue(s.ConditionValue, funcCtx) &&
			!loopBodyHasEscapingBreak(s.Body, "", true, funcCtx)
	case *statements.SwitchStatement:
		hasDefault, chainTerminal := false, false
		for i := len(s.Cases) - 1; i >= 0; i-- {
			item := s.Cases[i]
			hasDefault = hasDefault || item.IsDefault
			if len(item.Body) > 0 {
				// An unlabeled break (or labelled break targeting this switch)
				// completes the switch normally, while an empty grouped case
				// inherits the following case's flow.
				chainTerminal = blockTerminates(item.Body, funcCtx) && !loopBodyHasEscapingBreak(item.Body, s.Label, true, funcCtx)
			}
			if !chainTerminal {
				return false
			}
		}
		return hasDefault
	}
	// Check for throw/break/continue via rendered text.
	if cs, ok := st.(*statements.CustomStatement); ok {
		t := strings.TrimSpace(cs.String(funcCtx))
		return strings.HasPrefix(t, "throw ") || strings.HasPrefix(t, "break") || strings.HasPrefix(t, "continue")
	}
	return false
}

// loopConditionIsConstTrue reports whether a loop condition is the literal true (an infinite loop).
func loopConditionIsConstTrue(cond values.JavaValue, funcCtx *class_context.ClassContext) bool {
	return cond != nil && strings.TrimSpace(cond.String(funcCtx)) == "true"
}

// loopBodyHasEscapingBreak reports whether body (the body of a loop whose label is loopLabel)
// contains a break that hands control to the statement following THAT loop: an unlabeled `break`
// that is not nested inside a deeper loop or switch, or a `break <loopLabel>` at any depth. continue
// statements and breaks targeting other constructs do not return control to this loop's successor,
// so they are not counted. directlyInLoop becomes false once the walk descends into a nested loop or
// switch, where an unlabeled break belongs to that inner construct instead of to our loop. The
// walker covers every statement kind that can hold a nested break; leaf statements without nested
// bodies cannot contain one.
func loopBodyHasEscapingBreak(body []statements.Statement, loopLabel string, directlyInLoop bool, funcCtx *class_context.ClassContext) bool {
	for _, st := range body {
		switch s := st.(type) {
		case *statements.CustomStatement:
			if _, known := s.SourceAssignmentForward(); known {
				continue
			}
			if _, known := s.SourceThrowOperand(); known {
				continue
			}
			if kind, label, known := s.SourceTransferProtocol(); known {
				if kind == "break" && (label == "" && directlyInLoop || label != "" && label == loopLabel) {
					return true
				}
				continue
			}
			t := strings.TrimSpace(s.String(funcCtx))
			if directlyInLoop && t == "break" {
				return true
			}
			if loopLabel != "" && t == "break "+loopLabel {
				return true
			}
		case *statements.IfStatement:
			if loopBodyHasEscapingBreak(s.IfBody, loopLabel, directlyInLoop, funcCtx) ||
				loopBodyHasEscapingBreak(s.ElseBody, loopLabel, directlyInLoop, funcCtx) {
				return true
			}
		case *statements.TryCatchStatement:
			if loopBodyHasEscapingBreak(s.TryBody, loopLabel, directlyInLoop, funcCtx) {
				return true
			}
			for _, cb := range s.CatchBodies {
				if loopBodyHasEscapingBreak(cb, loopLabel, directlyInLoop, funcCtx) {
					return true
				}
			}
		case *statements.SynchronizedStatement:
			if loopBodyHasEscapingBreak(s.Body, loopLabel, directlyInLoop, funcCtx) {
				return true
			}
		case *statements.DoWhileStatement:
			// Nested loop: an unlabeled break is its own; only `break <loopLabel>` escapes to us.
			if loopBodyHasEscapingBreak(s.Body, loopLabel, false, funcCtx) {
				return true
			}
		case *statements.WhileStatement:
			if loopBodyHasEscapingBreak(s.Body, loopLabel, false, funcCtx) {
				return true
			}
		case *statements.SwitchStatement:
			for _, c := range s.Cases {
				if loopBodyHasEscapingBreak(c.Body, loopLabel, false, funcCtx) {
					return true
				}
			}
		}
	}
	return false
}

func (c *ClassObjectDumper) DumpMethod(methodName, desc string) (*dumpedMethods, error) {
	return c.DumpMethodWithInitialId(methodName, desc, utils2.NewRootVariableId())
}

func (c *ClassObjectDumper) DumpMethodWithInitialId(methodName, desc string, id *utils2.VariableId) (*dumpedMethods, error) {
	return c.dumpMethodWithInitialId(methodName, desc, id, nil)
}

func (c *ClassObjectDumper) dumpMethodWithSourceRequest(methodName, desc string, id *utils2.VariableId, adapter *core.LambdaReferenceAdapter, request methodSourceRequest) (renderedMethod *dumpedMethods, renderErr error) {
	return c.dumpMethodMemberWithSourceRequest(nil, methodName, desc, id, adapter, request)
}

// dumpMethodMemberWithSourceRequest accepts the already selected physical member used by
// DumpMethods. Public/name-based callers pass nil and retain the historical lookup and
// proof path. Keeping the pointer avoids rescanning the full method table for every method
// while preserving the exact MemberInfo identity consumed by source certificates.
func (c *ClassObjectDumper) dumpMethodMemberWithSourceRequest(method *MemberInfo, methodName, desc string, id *utils2.VariableId, adapter *core.LambdaReferenceAdapter, request methodSourceRequest) (renderedMethod *dumpedMethods, renderErr error) {
	if !request.valid() {
		return nil, fmt.Errorf("invalid method source request")
	}
	if request.role == methodSourceLambdaBody && (c == nil || c.obj == nil || c.originalLambdaDeclaration(c.obj.GetClassName(), methodName, desc) != core.LambdaDeclarationSyntheticBody) {
		return nil, fmt.Errorf("lambda source body is not an eligible original synthetic declaration")
	}
	traitId := fmt.Sprintf("name:%s,desc:%s", methodName, desc)
	if request.role == methodSourceLambdaBody {
		traitId += fmt.Sprintf(",source:lambda-body,captures:%d,request:%d", request.captureCount, request.serial)
	}
	if site := c.nativeLambdaBodySite; site != nil {
		// Identical erased helpers can be rendered with distinct source capture
		// types and binders. Never reuse a body from another physical factory.
		traitId += fmt.Sprintf(",factory:%p:%p:%d", site.method, site.code, site.pc)
	}
	if adapter != nil {
		traitId += ",sam:" + adapter.ErasedDescriptor + ",inst:" + adapter.InstantiatedDescriptor
	}
	if v, ok := c.dumpedMethodsSet[traitId]; ok {
		if v != nil && !c.methodParameterNameCacheClosed(v.parameterNameStamp) {
			return nil, fmt.Errorf("cached original parameter-name source packet is stale")
		}
		if c.FuncCtx != nil && c.FuncCtx.SourceRendering != nil && v != nil {
			c.FuncCtx.SourceRendering.IncompleteValue = c.FuncCtx.SourceRendering.IncompleteValue || v.incompleteValue
			c.FuncCtx.SourceRendering.MalformedTry = c.FuncCtx.SourceRendering.MalformedTry || v.malformedTry
		}
		return v, nil
	}
	consumption, consumptionKnown := c.snapshotLambdaSourceConsumption()
	if !consumptionKnown {
		return nil, fmt.Errorf("lambda source consumption snapshot exceeds budget")
	}
	var ownedCacheEntry *dumpedMethods
	// Keep in-progress recursion, but a failed invocation owns no reusable
	// source packet. Nested calls may have completed other cache entries.
	defer func() {
		failure := recover()
		if renderErr == nil && failure == nil && ownedCacheEntry != nil && !c.methodParameterNameCacheClosed(ownedCacheEntry.parameterNameStamp) {
			renderErr = fmt.Errorf("original parameter-name source packet changed while rendering")
			renderedMethod = nil
		}
		if renderErr != nil || failure != nil || ownedCacheEntry != nil && ownedCacheEntry.sourceReconstructionFailed() {
			c.restoreLambdaSourceConsumption(consumption)
			if ownedCacheEntry != nil && c.dumpedMethodsSet[traitId] == ownedCacheEntry {
				delete(c.dumpedMethodsSet, traitId)
			}
		}
		if failure != nil {
			panic(failure)
		}
	}()
	if c.FuncCtx != nil {
		previousCatchEntries := c.FuncCtx.CatchEntryNames
		c.FuncCtx.CatchEntryNames = nil
		defer func() { c.FuncCtx.CatchEntryNames = previousCatchEntries }()
	}
	// DumpMethods already decoded these values for the selected physical member.
	// Seed the fast path from them; the public nil-member path below still resolves
	// and validates the requested name/descriptor through the method table.
	name, descriptor := methodName, desc
	var err error
	var dumped = &dumpedMethods{}
	dumped.sourceRequest = request
	dumped.sourceDumper = c
	dumped.sourceObject = c.obj
	dumped.sourceCacheKey = traitId
	if c.FuncCtx != nil {
		context := c.FuncCtx
		prior := context.SourceRendering
		state := &class_context.SourceRenderState{}
		context.SourceRendering = state
		defer func() {
			dumped.incompleteValue = state.IncompleteValue
			dumped.malformedTry = dumped.malformedTry || state.MalformedTry
			if prior != nil {
				prior.IncompleteValue = prior.IncompleteValue || dumped.incompleteValue
				prior.MalformedTry = prior.MalformedTry || dumped.malformedTry
			}
			context.SourceRendering = prior
		}()
	}

	defer func() {

	}()

	c.dumpedMethodsSet[traitId] = dumped
	ownedCacheEntry = dumped
	if method == nil {
		for _, info := range c.obj.Methods {
			name, err = c.obj.getUtf8(info.NameIndex)
			if err != nil {
				return dumped, utils.Wrapf(err, "getUtf8(%v) failed", info.NameIndex)
			}
			descriptor, err = c.obj.getUtf8(info.DescriptorIndex)
			if err != nil {
				return dumped, utils.Wrapf(err, "getUtf8(%v) failed", info.DescriptorIndex)
			}
			if name == methodName && descriptor == desc {
				method = info
				break
			}
		}
		if method == nil {
			return dumped, fmt.Errorf("method %s not found", methodName)
		}
	}
	// Recursive lambda bodies bypass DumpMethods' declaration bookkeeping.
	// Retain the actual original target for the eventual source-consumption
	// certificate as well as for ordinary declarations.
	dumped.member = method

	isLambda := request.role == methodSourceLambdaBody
	var lambdaMetadata *lambdaParameterMetadata
	var lambdaParameterSource *lambdaParameterBinding
	var lambdaCaptureContext *class_context.ClassContext
	var lambdaCapturedParameters []values.JavaValue
	if isLambda {
		var known bool
		lambdaMetadata, known = c.originalLambdaParameterMetadataAtFactory(method, request.factory, c.Work)
		if !known {
			// The original declaration can be valid while its parameter table
			// cannot be regenerated by the selected source compiler. This is
			// not evidence of malformed metafactory arguments. Resource failure
			// retains its own budget/cancellation path.
			if workErr := c.checkWork(); workErr != nil {
				return nil, workErr
			}
			return nil, fmt.Errorf("%w: unproved lambda parameter metadata regeneration", core.ErrLambdaSourceUnsupported)
		}
		if lambdaMetadata != nil {
			if request.captureCount != lambdaMetadata.factoryCaptureCount() || !lambdaMetadata.factory.same(request.factory) || adapter != nil && (adapter.ErasedDescriptor != lambdaMetadata.samDescriptor || adapter.InstantiatedDescriptor != lambdaMetadata.samDescriptor) {
				return nil, fmt.Errorf("lambda parameter metadata needs its original factory and SAM projection")
			}
			lambdaCaptureContext, lambdaCapturedParameters, known = c.lambdaParameterCaptureContext(lambdaMetadata, request)
			if !known {
				return nil, fmt.Errorf("lambda parameter metadata lacks its original captured parameter identities")
			}
			dumped.parameterNameStamp, known = c.newMethodParameterNameCacheStamp(method, descriptor, lambdaMetadata.names)
			if !known || dumped.parameterNameStamp == nil {
				return nil, fmt.Errorf("lambda parameter metadata cannot be stamped")
			}
			dumped.parameterNameStamp.lambdaParameters = true
			dumped.parameterNameStamp.lambdaFactory = lambdaMetadata.factory
			if c.Work != nil && c.Work.CheckAlloc(int64(len(lambdaMetadata.parentNames))*16) != nil {
				return nil, fmt.Errorf("lambda enclosing parameter stamp exceeds budget")
			}
			dumped.parameterNameStamp.lambdaParentNames = slices.Clone(lambdaMetadata.parentNames)
		}
	}
	// Track lexical lambda nesting so nested-lambda parameters get collision-free names (see
	// c.lambdaDepth). The increment must bracket ParseBytesCode below, because an inner lambda's arrow
	// is materialised eagerly during the outer lambda's bytecode parse.
	if isLambda {
		c.lambdaDepth++
		defer func() { c.lambdaDepth-- }()
	}

	c.FuncCtx.IsStatic = method.AccessFlags&StaticFlag == StaticFlag
	accessFlagsVerbose, accessFlagCode := getMethodAccessFlagsVerbose(method.AccessFlags)

	var isVarArgs bool
	var abstractMethod bool
	var nativeMethod bool
	accessFlagsVerbose = lo.Filter(accessFlagsVerbose, func(item string, index int) bool {
		if item == "varargs" {
			isVarArgs = true
			return false
		}
		if item == "abstract" {
			abstractMethod = true
		} else if item == "native" {
			nativeMethod = true
		}
		return true
	})
	bodylessMethod := abstractMethod || nativeMethod

	accessFlags := accessFlagCode
	// ACC_STRICT is a legal classfile bit on <init>/<clinit>, but `strictfp` is
	// not a constructor or initializer modifier in source (JLS 8.4.1, 8.8.3).
	if name == "<init>" || name == "<clinit>" {
		accessFlags = dropSourceModifier(accessFlags, "strictfp")
	}
	// A private instance method is a nonvirtual target even on a subclass
	// receiver. Widening it creates an override relation that the classfile
	// never had. Constructors and static members do not participate in that
	// dispatch relation; any inaccessible cross-nest instance call needs a
	// separate access bridge rather than changing the original declaration.
	// A proved lexical access family needs the original private constructors;
	// widening them would prevent javac from regenerating its synthetic bridge.
	demotePrivateMethod := c.nestDemotePrivateMember(method) && !isSerializationHookMethod(name) && !(name == "<init>" && c.nativeAnonymousRoot != nil && len(c.nativeAnonymousRoot.bridges) > 0) &&
		(name == "<init>" || method.AccessFlags&StaticFlag != 0 || (c.options.RetainUnprovedSource && c.options.Mode != Precision && c.nestPrivateInstanceMethodSafe(method)))
	if demotePrivateMethod {
		accessFlags = strings.TrimSpace(strings.ReplaceAll(accessFlags, "private", ""))
	}
	methodType, err := types.ParseMethodDescriptor(descriptor)
	if err != nil {
		return dumped, utils.Wrapf(err, "ParseMethodDescriptor(%v) failed", descriptor)
	}
	descriptorParamTypes := slices.Clone(methodType.FunctionType().ParamTypes)
	descriptorParamCount := len(descriptorParamTypes)
	// Override the descriptor-derived method type with generic information from the
	// Signature attribute, if present and parseable. This recovers erased generics on
	// method parameters and return types (e.g. BiFunction<Integer,Integer,Integer> vs raw
	// BiFunction). Falls back silently to the descriptor if the signature cannot be parsed.
	//
	// methodTypeParams is the method's own formal type-parameter section ("<T>", "<K, V>"), rendered
	// from a signature that BEGINS with "<...>" (a generic method like `<T> T checkNotNull(T)`).
	// ParseMethodSignatureFull (unlike the old ParseMethodSignature) does not bail on that leading
	// section, so such a method's params/return are now recovered as the type variables (T) instead of
	// staying erased to Object. The header then emits the `<T>` declaration before the return type.
	methodTypeParams := ""
	var methodTypeParamNames []string
	var methodSigStr string
	var sigThrowsTypes []types.JavaType
	for _, attr := range method.Attributes {
		if sigAttr, ok := attr.(*SignatureAttribute); ok {
			if sigStr, err := c.obj.getUtf8(sigAttr.SignatureIndex); err == nil && sigStr != "" {
				methodSigStr = sigStr

				// Method formals shadow enclosing names before their bounds, header
				// and body are rendered. Remove only the inherited erasure hints;
				// sibling declarations continue to see the original class context.
				restore := maskMethodFormalErasure(c.FuncCtx, types.MethodFormalTypeParamNames(sigStr))
				defer restore()

				tps, sigParams, sigRet, sigThrows := types.ParseMethodSignatureFullWithThrows(sigStr, c.FuncCtx)
				sigThrowsTypes = sigThrows
				// Gate on sigRet (not sigParams): a zero-arg generic method like
				// `()TK;` (Map.Entry.getKey) parses to (nil params, K return). The old
				// `sigParams != nil` guard skipped exactly these, leaving the return type
				// erased to Object so the override of an interface method failed to compile
				// ("return type Object is not compatible with V"). sigRet==nil still means a
				// genuine parse failure, so we fall back to the descriptor as before. Kill-switch
				// legacy optionrestores the legacy sigParams!=nil gate.
				applicable := sigRet != nil

				if applicable {
					mt := methodType.FunctionType()
					// Only override when the param count matches (signature may include
					// formal type parameters that shift the count; skip those for safety).
					if len(sigParams) == len(mt.ParamTypes) {
						if sigParams != nil {
							mt.ParamTypes = sigParams
						}
						mt.ReturnType = sigRet
					} else if c.nativeEnumConstructorSignatureMatches(method, sigStr, descriptor) && len(sigParams) == len(mt.ParamTypes)-2 {
						// Signature omits the two compiler-owned enum slots. Match
						// original erasure before aligning source types onto the
						// descriptor; the original hidden slots stay unchanged.
						aligned := slices.Clone(mt.ParamTypes)
						copy(aligned[2:], sigParams)
						mt.ParamTypes, mt.ReturnType = aligned, sigRet
					} else if name == "<init>" &&
						len(sigParams) == len(mt.ParamTypes)-1 && len(mt.ParamTypes) >= 1 &&
						(c.nativeMemberConstructorHasEnclosingParameter(descriptor) || c.constructorDeclarationHasEnclosingPort(method, sigStr)) {
						// The original member/capture proof identifies the omitted enclosing
						// instance, independently of lexical depth or field spelling. Only
						// then align the declared payload with the physical trailing ports;
						// the complete generic erasure is checked by that same proof.
						aligned := slices.Clone(mt.ParamTypes)
						copy(aligned[1:], sigParams)
						mt.ParamTypes = aligned
						mt.ReturnType = sigRet
					}
				}

				methodTypeParams = tps
				methodTypeParamNames = types.MethodFormalTypeParamNames(sigStr)

			}
			break
		}
	}
	// Synthetic lambda methods encode their captured values only in an erased descriptor; unlike
	// ordinary methods, javac emits no Signature attribute for those hidden parameters. The
	// invokedynamic call site supplies each capture exactly once and therefore carries the
	// authoritative static source type. Reapply only parameterized types whose raw class exactly
	// matches the descriptor parameter. This preserves verifier-level identity while recovering
	// wildcard/type-variable arguments needed to render the lambda body (for example
	// Function<? super T,R>.apply((T) value)). An instance lambda's first dynamic capture is its
	// receiver and maps to `this`, not to a descriptor parameter.
	if isLambda {
		captureTypes := c.lambdaCaptureTypes[name+descriptor]
		captureOffset := 0
		if method.AccessFlags&StaticFlag == 0 && len(captureTypes) > 0 {
			captureOffset = 1
		}
		params := methodType.FunctionType().ParamTypes
		for paramIndex, captureIndex := 0, captureOffset; paramIndex < len(params) && captureIndex < len(captureTypes); paramIndex, captureIndex = paramIndex+1, captureIndex+1 {
			if params[paramIndex] == nil || params[paramIndex].IsArray() || captureTypes[captureIndex] == nil {
				continue
			}
			descriptorClass, ok := params[paramIndex].RawType().(*types.JavaClass)
			if !ok || descriptorClass == nil {
				continue
			}
			if captured, ok := types.AsParameterizedType(captureTypes[captureIndex]); ok && captured != nil && captured.RawClassName != "" {
				if descriptorClass.Name == captured.RawClassName {
					params[paramIndex] = captureTypes[captureIndex].Copy()
				}
				continue
			}
			if c.options.RetainUnprovedSource && c.FuncCtx != nil {
				if tvName, isTV := types.TypeVariableName(captureTypes[captureIndex]); isTV && c.FuncCtx.IsTypeParam(tvName) && !c.FuncCtx.RawEraseTypeVar(tvName) {
					if erasure := values.TypeVarFirstBoundErasure(c.FuncCtx, tvName); erasure != "" && erasure == descriptorClass.Name {
						params[paramIndex] = types.NewJavaTypeVariable(tvName)
					}
				} else if jc, isClass := captureTypes[captureIndex].RawType().(*types.JavaClass); isClass && jc != nil && c.FuncCtx.IsTypeParam(jc.Name) && !c.FuncCtx.RawEraseTypeVar(jc.Name) {
					if erasure := values.TypeVarFirstBoundErasure(c.FuncCtx, jc.Name); erasure != "" && erasure == descriptorClass.Name {
						params[paramIndex] = types.NewJavaTypeVariable(jc.Name)
					}
				}
			}
		}
	}
	// A synthetic access-bridge constructor carries NO Signature attribute, so its parameters stay
	// erased to their descriptor types (Object / raw). Its only body is `this(args...)` forwarding to
	// the private target constructor. When its corresponding parameter is a type
	// variable, the bare `Object` argument fails with "Object cannot be converted to T".
	// Lift the target ctor's GENERIC param types onto the bridge: the bridge erases to the same
	// descriptor (byte-faithful) and its (raw) call sites still type-check. This recurs across every
	// nested class with a private generic ctor reached from its encloser, so the fix is broad.
	//=1.
	// A physical reconstruction preserves the bridge's own declaration,
	// including the absence of Signature. A target's generic invocation view
	// cannot be promoted into a new reflective parameter contract on its caller.
	// A retained native bridge is also an original physical method declaration.
	// Its containing class still has lexical member visibility; only the bridge
	// parameters keep their own descriptor instead of borrowing a target's T.
	retainedConstructor := c.nativeMemberRoot != nil && c.nativeMemberRoot.retainsConstructorBridge(c.nativeMemberRoot.constructorBridges(c.obj.GetClassName())[descriptor])
	if name == "<init>" && !retainedConstructor && !c.reconstructionPhysicalHeader() &&
		c.isSyntheticAccessBridgeCtor(descriptor, method.AccessFlags) {
		c.reTypeSyntheticBridgeCtorParams(descriptor, methodType.FunctionType())
	}
	// Bring the method's own type-variable names into scope for the duration of this method's render
	// so renderers (e.g. typeVarReturnCast) recognize them like class-level ones, then restore the
	// class-scope set afterward so they never leak into sibling members.
	if len(methodTypeParamNames) > 0 && c.FuncCtx != nil {
		savedTypeParams := c.FuncCtx.TypeParams
		c.FuncCtx.TypeParams = append(slices.Clone(savedTypeParams), methodTypeParamNames...)
		defer func() { c.FuncCtx.TypeParams = savedTypeParams }()
	}
	// Record the current method's raw generic Signature so renderers can recover a receiver whose static
	// type is a bare method-scope type variable with a parameterized bound (`C var1` where
	// `<C extends Collection<? super E>>`). Set on entry, restored on exit so it never leaks into sibling
	// members. (the consumer that reads it).
	if c.FuncCtx != nil {
		savedMethodSig := c.FuncCtx.CurrentMethodSig
		nextMethodSig := methodSigStr
		if isLambda && nextMethodSig == "" && c.options.RetainUnprovedSource && strings.HasPrefix(savedMethodSig, "<") {
			if header := leadingTypeParamHeader(savedMethodSig); header != "" {
				// Preserve only the enclosing method's formal type-parameter bounds
				// (`<T:Bound;...>`) so captured `T` receivers inside the lambda body
				// keep their parameterized bounds (e.g. `<T extends Proc<? super K>>`)
				// without leaking the enclosing method's parameters or return type.
				nextMethodSig = header + "()V"
			}
		}
		c.FuncCtx.CurrentMethodSig = nextMethodSig
		defer func() { c.FuncCtx.CurrentMethodSig = savedMethodSig }()
	}
	c.MethodType = methodType.FunctionType()
	if c.options.RetainUnprovedSource &&
		abstractMethod && slices.Contains(c.obj.AccessFlagsVerbose, "annotation") &&
		annotationMethodHasClassLiteralDefault(method) {
		c.MethodType.ReturnType = eraseAnnotationClassWildcardBounds(c.MethodType.ReturnType)
	}
	returnTypeStr := methodType.FunctionType().ReturnType.String(c.FuncCtx)
	if lexical, known := c.nativeMemberImplicitFactoryResultSource(method, methodType.FunctionType().ReturnType); known {
		returnTypeStr = lexical
	}
	returnTypeStr = c.applyReturnTypeAnnotations(method, methodType.FunctionType().ReturnType, returnTypeStr)
	code := ""
	c.Tab()
	c.CurrentMethod = method
	funcCtx := c.FuncCtx
	funcCtx.FunctionName = name
	savedMethodDesc := funcCtx.CurrentMethodDesc
	funcCtx.CurrentMethodDesc = desc
	defer func() { funcCtx.CurrentMethodDesc = savedMethodDesc }()
	savedVarArgs := funcCtx.IsVarArgs
	funcCtx.IsVarArgs = isVarArgs
	defer func() { funcCtx.IsVarArgs = savedVarArgs }()
	//if name != "scope" {
	//	return &dumpedMethods{}, nil
	//}
	//println(name)
	finalFieldMap := map[string]struct{}{}
	finalInitializerKeepsStatus := c.originalFieldInitializerStatuses()
	finalFieldRenderNameToRaw := map[string]string{}
	classStaticInitializersMustHoist := slices.Contains(c.obj.AccessFlagsVerbose, "interface") || slices.Contains(c.obj.AccessFlagsVerbose, "annotation")
	for _, field := range c.obj.Fields {
		var finalFalg uint16 = 0x0010
		if field.AccessFlags&finalFalg == finalFalg {
			rawName := c.obj.ConstantPoolManager.GetUtf8(int(field.NameIndex)).Value
			finalFieldMap[rawName] = struct{}{}
			finalFieldRenderNameToRaw[class_context.SafeIdentifier(rawName)] = rawName
			if field.AccessFlags&8 != 0 {
				finalFieldRenderNameToRaw[c.FuncCtx.StaticFieldName(c.obj.GetClassName(), rawName)] = rawName
			}
		}
	}
	annoStrs := []string{}
	funcCtx.FunctionType = c.MethodType
	var paramsNewStr string
	var originalParameterNames []string
	if !isLambda {
		// A SAM header is a different source declaration from the physical
		// implementation method, including nonsynthetic implementations.
		var parameterNamesKnown bool
		originalParameterNames, parameterNamesKnown = c.originalOrdinaryMethodParameterNames(method, descriptor)
		if !parameterNamesKnown {
			if c.Work != nil && c.Work.Check() != nil {
				return nil, c.Work.Check()
			}
			// Analysis output keeps the member. Slot names are not a source certificate.
			if !c.options.RetainUnprovedSource {
				return nil, fmt.Errorf("unproved original ordinary parameter names")
			}
			originalParameterNames = nil
		}
	}
	if !isLambda {
		var stampKnown bool
		dumped.parameterNameStamp, stampKnown = c.newMethodParameterNameCacheStamp(method, descriptor, originalParameterNames)
		if !stampKnown {
			return nil, fmt.Errorf("original parameter-name source packet cannot be stamped")
		}
	}
	if originalParameterNames != nil {
		previousArguments := funcCtx.Arguments
		previousLocalNames := funcCtx.LocalNames
		if c.Work != nil && c.Work.CheckAlloc(int64(len(previousArguments)+len(originalParameterNames))*16+int64(len(previousLocalNames))*64) != nil {
			return nil, fmt.Errorf("original parameter namespace exceeds budget")
		}
		funcCtx.Arguments = append(slices.Clone(previousArguments), originalParameterNames...)
		funcCtx.LocalNames = maps.Clone(previousLocalNames)
		defer func() {
			funcCtx.Arguments = previousArguments
			funcCtx.LocalNames = previousLocalNames
		}()
	}
	var lambdaParamNames []string
	var lambdaMethodLocalNamespace bool
	var lambdaAdapterPrologue string
	var exceptions string
	var renderedConstructorPlan *constructorSourceBoundary
	var renderedConstructorReceipt *constructorInvocationThrowsReceipt
	for _, attribute := range method.Attributes {
		if exceptionAttr, ok := attribute.(*ExceptionsAttribute); ok {
			exceptions = " throws "
			expList := []string{}
			for _, u := range exceptionAttr.ExceptionIndexTable {
				info, err := c.obj.getConstantInfo(u)
				if err != nil {
					continue
				}
				classInfo := info.(*ConstantClassInfo)
				name, err := c.obj.getUtf8(classInfo.NameIndex)
				if err != nil {
					continue
				}
				name = strings.Replace(name, "/", ".", -1)
				funcCtx.Import(name)
				name = funcCtx.ShortTypeName(name)
				if name != "" {
					expList = append(expList, name)
				}
			}
			exceptions += strings.Join(expList, ", ")
		}
		// When the method has a generic Signature attribute with a `^`-prefixed throws clause that
		// mentions a TYPE VARIABLE (e.g. `<T extends Throwable> void accept(...) throws T`), the
		// ExceptionsAttribute carries only the ERASURE (e.g. `java.lang.Throwable`), which is too
		// broad — the source declared `throws T` so javac could infer `T = InterruptedException`
		// at the call site. Re-emit the Signature-derived throws types, rendered through funcCtx
		// so type variables are denotable and class-typed throws register imports. This only
		// overrides when a throws type IS a type variable; if all Signature throws are concrete
		// classes, they match the ExceptionsAttribute and no override is needed.
		if len(sigThrowsTypes) > 0 {
			hasTypeVar := false
			for _, th := range sigThrowsTypes {
				if th == nil {
					continue
				}
				if jc, ok := th.RawType().(*types.JavaClass); ok && funcCtx.IsTypeParam(jc.Name) {
					hasTypeVar = true
					break
				}
			}
			if hasTypeVar {
				expList := []string{}
				for _, th := range sigThrowsTypes {
					if th == nil {
						continue
					}
					s := th.String(funcCtx)
					if s != "" {
						// Register imports for class-typed throws (type variables are in-scope, no import needed).
						if jc, ok := th.RawType().(*types.JavaClass); ok && !funcCtx.IsTypeParam(jc.Name) {
							funcCtx.Import(jc.Name)
						}
						expList = append(expList, s)
					}
				}
				if len(expList) > 0 {
					exceptions = " throws " + strings.Join(expList, ", ")
				}
			}
		}
		if anno, ok := attribute.(*RuntimeVisibleAnnotationsAttribute); ok {
			for _, annotation := range anno.Annotations {
				res, err := c.DumpAnnotation(annotation)
				if err != nil {
					return dumped, err
				}
				annoStrs = append(annoStrs, res)
			}
		}
		if codeAttr, ok := attribute.(*CodeAttribute); ok {
			priorEnclosing := c.nativeConstructorEnclosing
			c.nativeConstructorEnclosing = nil
			defer func() { c.nativeConstructorEnclosing = priorEnclosing }()
			// Clear a sibling method's source binding before any IR analysis can
			// request provisional text. Install this method's proof only after
			// its complete statement graph and declaration identities are known.
			priorNamesReady := c.nativeSourceNamesReady
			c.nativeSourceNamesReady = false
			defer func() { c.nativeSourceNamesReady = priorNamesReady }()
			priorStable := funcCtx.SourceCaptureStable
			funcCtx.SourceCaptureStable = nil
			defer func() { funcCtx.SourceCaptureStable = priorStable }()
			captureOrder, captureOrderKnown := c.physicalLambdaCaptureOrder(method, descriptor, request)
			if !captureOrderKnown {
				return nil, fmt.Errorf("unproved original physical lambda capture order")
			}
			receiverCapture := request.role == methodSourceLambdaBody && method.AccessFlags&8 == 0 && request.factory.closed() && request.factory.sealed && request.captureCount > 0
			params, statementList, err := parseBytesCodeWithLambdaCaptureOrder(c, codeAttr, id, captureOrder, receiverCapture)
			methodLocalParams := params
			if err != nil {
				return dumped, utils.Wrap(err, "ParseBytesCode failed")
			}
			priorConstructorBridge := funcCtx.ConstructorInvokeBridge
			funcCtx.ConstructorInvokeBridge = nil
			defer func() { funcCtx.ConstructorInvokeBridge = priorConstructorBridge }()
			statementList, regeneratedCapture, nativeConstructorErr := c.prepareNativeMemberConstructor(codeAttr, statementList, params, method)
			if nativeConstructorErr != nil {
				return nil, nativeConstructorErr
			}
			statementList = c.constructorBoundReferenceSource(codeAttr, statementList, params, method)
			constructorPlan, constructorErr := c.planConstructorSourceBoundary(codeAttr, statementList, params, method, regeneratedCapture)
			if constructorErr != nil {
				return nil, constructorErr
			}
			if constructorPlan != nil && (len(constructorPlan.foldedStatements) > 0 || (constructorPlan.retainCarrier && len(constructorPlan.prefix) > 0)) {
				prefixSkip := map[statements.Statement]bool{}
				if constructorPlan.retainCarrier {
					for _, st := range constructorPlan.prefix {
						prefixSkip[st] = true
					}
				}
				filtered := make([]statements.Statement, 0, len(statementList))
				for _, st := range statementList {
					if constructorPlan.foldedStatements[st] || prefixSkip[st] {
						continue
					}
					filtered = append(filtered, st)
				}
				statementList = filtered
			}
			var needsCheckedEscape bool
			var ordinaryThrowsScope *ordinaryConstructorThrowsScope
			var functionalThrowsScope *genericFunctionalThrowsScope
			var escapeErr error
			if request.role == methodSourceDeclaration && !isLambda && adapter == nil {
				functionalThrowsScope = c.genericFunctionalThrowsScope(codeAttr, statementList, method)
				if functionalThrowsScope == nil {
					needsCheckedEscape, ordinaryThrowsScope, escapeErr = c.methodNeedsCheckedEscapeWithOrdinaryConstructors(codeAttr, statementList, method, constructorPlan)
				} else {
					needsCheckedEscape, escapeErr = c.methodNeedsCheckedEscapeAllProof(codeAttr, statementList, method, nil, functionalThrowsScope, constructorPlan)
					if needsCheckedEscape || escapeErr != nil {
						functionalThrowsScope = nil
					}
				}
			} else {
				// A physical declaration's throws boundary is not a SAM body's.
				needsCheckedEscape, escapeErr = c.methodNeedsCheckedEscape(codeAttr, statementList, method, constructorPlan)
			}
			if escapeErr != nil {
				return nil, escapeErr
			}
			renderedConstructorPlan = constructorPlan
			if constructorPlan != nil {
				renderedConstructorReceipt = constructorPlan.throwsReceipt
			}
			dumped.checkedEscape = needsCheckedEscape
			thisRemoved := false
			if len(params) > 0 {
				if v, ok := params[0].(*values.JavaRef); ok && v.IsThis {
					params = params[1:]
					thisRemoved = true
				}
			}
			// For a synthetic lambda body, the leading parameters are captured variables that
			// javac prepended to the impl signature; they are not lambda parameters. Drop them from
			// the arrow list and rename each to a capture placeholder so every body reference resolves
			// to the captured value at the invokedynamic call site (see bootstrap_methods.go). For an
			// instance lambda the receiver was captured as the first dynamic arg but is represented by
			// the impl method's `this` (already stripped above), so its placeholder index is offset.
			samParams := params
			if name == "<init>" && c.nativeMemberCurrent != nil && !c.nativeMemberCurrent.static {
				if len(samParams) < 1 {
					return nil, fmt.Errorf("missing enclosing parameter")
				}
				samParams = samParams[1:]
			}
			if isLambda {
				if n := request.captureCount; n > 0 {
					capArgOffset := 0
					if thisRemoved {
						capArgOffset = 1
					}
					drop := n - capArgOffset
					if drop > 0 && drop <= len(params) {
						for i := 0; i < drop; i++ {
							if ref, ok := params[i].(*values.JavaRef); ok && ref.Id != nil {
								ref.Id.SetName(fmt.Sprintf("\x00LCAP%d\x00", i+capArgOffset))
							}
						}
						samParams = params[drop:]
					}
				}
			}
			// A genuine enum constructor carries two synthetic leading parameters (String
			// name, int ordinal) that javac injects and forbids in source. Drop them from the
			// rendered signature; the synthetic super(name, ordinal) call is stripped from the
			// body below.
			isEnumCtor := name == "<init>" && c.isGenuineEnum()
			if isEnumCtor && len(samParams) >= 2 {
				samParams = samParams[2:]
			}
			var parameterNameBinding *ordinaryMethodParameterNameBinding
			if lambdaMetadata != nil {
				var known bool
				lambdaParameterSource, known = c.bindLambdaParameterMetadata(lambdaMetadata, request, samParams)
				if !known {
					return nil, fmt.Errorf("unproved lambda parameter entry identities")
				}
				lambdaParameterSource.captureContext = lambdaCaptureContext
				lambdaParameterSource.captured = lambdaCapturedParameters
				if !lambdaParameterSource.bindCaptureEntries(params, funcCtx, c.Work) {
					return nil, fmt.Errorf("unproved physical lambda capture entries")
				}
				// A pending binding is not a publication receipt. Its actual
				// capture entries identify forwarded words while this body emits
				// child factories; final arrow/context closure remains mandatory.
				dumped.lambdaParameterBinding = lambdaParameterSource
			}
			if !isLambda {
				var namesBound bool
				parameterNameBinding, namesBound = c.bindOrdinaryMethodParameterNames(method, descriptor, originalParameterNames, samParams)
				if !namesBound {
					if c.Work != nil && c.Work.Check() != nil {
						return nil, c.Work.Check()
					}
					// The retain path already dropped the unproved table. Slot names stay.
					if !c.options.RetainUnprovedSource || originalParameterNames != nil {
						return nil, fmt.Errorf("unproved original parameter entry identities")
					}
				}
			}
			// A lambda body is emitted as an arrow expression `(Type p0, Type p1) -> ...`
			// inline in the enclosing method, so Java requires its parameter names to be unique
			// across the entire method scope (no shadowing). The fresh root namespace gives
			// them var0, var1, ... which can still collide with the enclosing method's own
			// params/locals (var1, var2, ...). Rename each SAM param to an `l<N>` name that the
			// slot-based scheme never generates, eliminating the collision while keeping the body
			// consistent (every body reference shares the same JavaRef/Id).
			if isLambda && lambdaMetadata == nil {
				// A nested lambda (depth>=2) namespaces its parameters by nesting depth so they cannot
				// shadow an enclosing lambda parameter; a top-level lambda keeps the flat `l<i>` name so
				// the overwhelmingly common single-lambda case stays byte-for-byte unchanged.
				nestScope := c.lambdaDepth >= 2
				for i, val := range samParams {
					if ref, ok := val.(*values.JavaRef); ok && ref.Id != nil && !ref.IsThis {
						var name string
						if nestScope {
							name = fmt.Sprintf("l%d_%d", c.lambdaDepth, i)
						} else {
							name = fmt.Sprintf("l%d", i)
						}
						ref.Id.SetName(name)
						lambdaParamNames = append(lambdaParamNames, name)
					}
				}
			}
			ensureUniqueParameterNames(samParams, funcCtx)
			var assertionErr error
			statementList, assertionErr = c.prepareNativeAssertions(name, descriptor, statementList)
			if assertionErr != nil {
				return nil, assertionErr
			}
			statementList = sourceWithoutDeadLocalStores(statementList, params, c.Work)
			if projected, closed := c.prepareNativeCaptureIdentitySnapshots(statementList, params); closed {
				statementList = projected
			} else {
				return nil, fmt.Errorf("original capture identity snapshots are not closed")
			}
			if !c.recordNativeLambdaLocalCaptureBody(method, codeAttr, statementList) {
				return nil, fmt.Errorf("original lambda local capture body is not closed")
			}
			statementList = c.recoverNativeFreshEnclosingTemps(statementList)
			priorMemberBody := c.nativeMemberBody
			c.nativeMemberBody = statementList
			defer func() { c.nativeMemberBody = priorMemberBody }()
			priorLocalInvocation := funcCtx.SourceLocalInvocation
			funcCtx.SourceLocalInvocation = func(value any, sourceOwner, methodName, methodDesc string) (any, bool) {
				if sourceOwner != funcCtx.ClassName || methodName != name || methodDesc != descriptor {
					return nil, false
				}
				ref, known := value.(*values.JavaRef)
				if !known {
					return nil, false
				}
				return c.nativeSourceLocalInvocation(funcCtx, method, codeAttr, statementList, methodLocalParams, ref)
			}
			defer func() { funcCtx.SourceLocalInvocation = priorLocalInvocation }()
			c.prepareNativeCaptureBindings(statementList, params)
			methodLocalDeclarations, localErr := c.prepareNativeMethodLocalDeclarations(statementList, methodLocalParams)
			if localErr != nil {
				return nil, localErr
			}
			if lambdaParameterSource == nil && !c.prepareOrdinaryMethodParameterNamespace(parameterNameBinding, statementList, params) {
				return nil, fmt.Errorf("unproved original parameter namespace")
			}
			if isLambda && lambdaParameterSource == nil && !c.prepareLambdaEnclosingParameterNamespace(statementList, samParams) {
				return nil, fmt.Errorf("unproved enclosing parameter/lambda namespace")
			}
			// Capture planning can constrain a SAM binder after its initial name.
			// Refresh the header from those same declaration IDs after all binding decisions.
			if isLambda {
				if lambdaParameterSource != nil {
					lambdaMethodLocalNamespace = c.prepareLambdaParameterMetadataNamespace(lambdaParameterSource, statementList, samParams)
					if !lambdaMethodLocalNamespace {
						return nil, fmt.Errorf("unproved fixed lambda parameter namespace")
					}
				} else {
					lambdaMethodLocalNamespace = c.prepareNativeLambdaMethodLocalNamespace(statementList, params)
				}
				lambdaParamNames = nil
				for _, v := range samParams {
					if ref, ok := v.(*values.JavaRef); ok && ref != nil && ref.Id != nil && !ref.IsThis {
						lambdaParamNames = append(lambdaParamNames, ref.String(funcCtx))
					}
				}
			}
			if lambdaMethodLocalNamespace && c.nativeCaptureFailed {
				return nil, fmt.Errorf("unproved lambda/local declaration namespace")
			}
			if !isLambda {
				priorArguments := funcCtx.Arguments
				defer func() { funcCtx.Arguments = priorArguments }()
				var storageKnown bool
				samParams, statementList, storageKnown = c.prepareFinalParameterStorage(method, descriptor, codeAttr, samParams, statementList, len(methodLocalDeclarations) != 0)
				if !storageKnown {
					return nil, fmt.Errorf("unproved final parameter definition/storage separation")
				}
				c.nativeMemberBody = statementList
			}
			if !c.ordinaryMethodParameterNamesClosed(parameterNameBinding, samParams) {
				return nil, fmt.Errorf("original parameter names changed in source namespace")
			}
			c.nativeSourceNamesReady = !c.nativeCaptureFailed
			paramsNewStrList := []string{}
			// A lambda arrow parameter whose type is a GENERIC class rendered RAW is best emitted WITHOUT
			// an explicit type: the bytecode only preserves the ERASED impl-method descriptor (e.g.
			// `Predicate` for a SAM `matches(Predicate<String>)`), so `(Predicate l0) -> ...` fails to bind
			// against the parameterized SAM. An implicit `(l0) -> ...` uses the inferred SAM type.
			//
			// But dropping the type is NOT free: when the lambda flows into a RAW-cast generic call (e.g.
			// `Collections.sort((List)(var1), (Integer x, Integer y) -> ...)`), the EXPLICIT concrete param
			// type is what DRIVES the method's type-variable inference (T=Integer); made implicit, T infers
			// to Object and the body's `x.intValue()` no longer resolves (the synthetic round-trip guard).
			// So go implicit only when the erasure would actually mismatch -- i.e. at least one param is a
			// generic-capable class rendered raw -- and keep the explicit type otherwise (concrete types
			// like Integer/String help inference and match exactly).
			//=1 forces explicit-typed lambda parameters.
			if isLambda && adapter != nil {
				paramsNewStrList, lambdaAdapterPrologue, err = lambdaReferenceAdapterParams(adapter, samParams, funcCtx, c.GetTabString())
				if err != nil {
					return dumped, err
				}
				if err := c.holdOutput(int64(len(lambdaAdapterPrologue))); err != nil {
					return dumped, err
				}
			} else if isLambda && c.lambdaParamsShouldBeImplicit(samParams) {
				// Implicit: emit only the (unique) parameter names, letting Java infer their types.
				for _, val := range samParams {
					nm := ""
					if val != nil {
						nm = val.String(c.FuncCtx)
					}
					paramsNewStrList = append(paramsNewStrList, nm)
				}
			} else if !isLambda && name != "<init>" && name != "<clinit>" && len(samParams) != descriptorParamCount {
				paramSlotOffset := 0
				if !funcCtx.IsStatic {
					paramSlotOffset = 1
				}
				for i, pt := range descriptorParamTypes {
					paramName := fmt.Sprintf("var%d", i+paramSlotOffset)
					if i == len(descriptorParamTypes)-1 && isVarArgs && pt.IsArray() {
						paramsNewStrList = append(paramsNewStrList, fmt.Sprintf("%s... %s", renderMethodParamType(pt.ElementType(), c.FuncCtx), paramName))
					} else {
						paramsNewStrList = append(paramsNewStrList, fmt.Sprintf("%s %s", renderMethodParamType(pt, c.FuncCtx), paramName))
					}
				}
			} else {
				// samParams and descriptorParamTypes share the SAME trailing source parameters; any
				// synthetic prefix (enum ctor's String,int) lives only at the FRONT of the descriptor
				// list and was sliced off samParams above, so align them from the tail.
				descTailOffset := descriptorParamCount - len(samParams)
				for i, val := range samParams {
					typ := val.Type()
					if i == len(samParams)-1 && isVarArgs && typ != nil && typ.IsArray() {
						paramsNewStrList = append(paramsNewStrList, fmt.Sprintf("%s... %s", renderMethodParamType(typ.ElementType(), c.FuncCtx), val.String(c.FuncCtx)))
					} else {
						typName := "java.lang.Object"
						if typ != nil {
							typName = renderMethodParamType(typ, c.FuncCtx)
						}
						// A narrow int-category parameter (char/byte/short) whose slot was widened to
						// int by an in-body int reassignment must still be DECLARED with its authoritative
						// descriptor type, or assigning it to a same-typed field/return is a "possible
						// lossy conversion from int to char" javac error. The descriptor supplies the primitive parameter type.
						if !isLambda && descTailOffset >= 0 {
							if dt := paramDescriptorNarrowType(descriptorParamTypes, descTailOffset+i, typ); dt != nil {
								typName = renderMethodParamType(dt, c.FuncCtx)
							}
						}
						paramsNewStrList = append(paramsNewStrList, fmt.Sprintf("%s %s", typName, val.String(c.FuncCtx)))
						// Force-erased params render as Object in the signature; retype the JavaRef so
						// the body sees Object too (otherwise `return var2` stays typed V while the
						// declaration is Object → "Object cannot be converted to V"; $1.output).
						retypeForceErasedParam(val, typ, typName, c.FuncCtx)
					}
				}
			}
			if lambdaParameterSource != nil {
				if !lambdaParameterSource.parametersClosed(funcCtx, c.Work) {
					return nil, fmt.Errorf("original lambda parameter binders changed")
				}
				// Explicit formals regenerate FINAL, including unused parameters.
				// Their erasures were checked against the original entry descriptor.
				paramsNewStrList = nil
				sourceFormals, projected := c.originalLambdaSourceFormals(lambdaParameterSource)
				for i, ref := range lambdaParameterSource.refs {
					formal := ref.Type()
					if projected {
						formal = sourceFormals[i]
					}
					declaration := renderMethodParamType(formal, funcCtx) + " " + ref.String(funcCtx)
					if lambdaMetadata.flags[len(lambdaMetadata.captures)+i]&0x10 != 0 {
						declaration = "final " + declaration
					}
					paramsNewStrList = append(paramsNewStrList, declaration)
				}
			}
			c.MethodType = methodType.FunctionType()
			if !isLambda {
				paramsNewStrList = c.applyParamTypeAnnotations(method, name, descriptor, methodType.FunctionType().ParamTypes, paramsNewStrList)
				paramsNewStrList = c.applyParameterAnnotations(method, name, descriptor, paramsNewStrList)
				var known bool
				paramsNewStrList, known = c.applyOriginalSourceParameterFinality(method, descriptor, paramsNewStrList)
				if !known {
					return nil, fmt.Errorf("unproved original parameter metadata")
				}
			}
			if renderedConstructorReceipt != nil && !renderedConstructorReceipt.bindSourceParameters(constructorPlan, samParams, funcCtx) {
				return nil, fmt.Errorf("unproved constructor invocation parameter source binding")
			}
			paramsNewStr = strings.Join(paramsNewStrList, ", ")

			// Rename locals whose slot-derived names collide across nested scopes (e.g. two
			// nested catch parameters both named var4) so the emitted Java is re-compilable.
			if parameterNameBinding != nil {
				resolveLocalNameCollisions(samParams, statementList)
			} else {
				resolveLocalNameCollisions(params, statementList)
			}
			if !c.ordinaryMethodParameterNamesClosed(parameterNameBinding, samParams) {
				return nil, fmt.Errorf("original parameter declaration names are not closed")
			}
			restoreOrdinaryThrows, ordinaryErr := ordinaryThrowsScope.begin(funcCtx, samParams)
			if ordinaryErr != nil {
				return nil, ordinaryErr
			}
			defer restoreOrdinaryThrows()
			restoreFunctionalThrows, functionalErr := functionalThrowsScope.begin(funcCtx)
			if functionalErr != nil {
				return nil, functionalErr
			}
			defer restoreFunctionalThrows()

			// Per-constructor/<clinit> count of field assignments. A final field is only safe to
			// lift into a field initializer when assigned exactly once in this body; a blank final
			// assigned across multiple branches must keep its in-body assignments (see
			// countConstructorFieldAssignments).
			ctorFieldAssignCount := countConstructorFieldAssignments(statementList, funcCtx.ClassName)
			instanceHoistCandidates := inertConstructorFieldPrefix(statementList, funcCtx.ClassName)
			var staticHoistCandidates map[*statements.AssignStatement]bool
			if funcCtx.FunctionName == "<clinit>" && !classStaticInitializersMustHoist {
				staticHoistCandidates = c.orderedStaticInitializerPrefix(codeAttr, statementList)
			}
			initializerPrefix, initializerErr := c.nativeAnonymousOwnerInitializerPrefix(statementList)
			if initializerErr != nil {
				return nil, initializerErr
			}

			// Cross-constructor/<clinit> totals: a final field assigned exactly once HERE may still
			// be assigned in another overloaded constructor. Hoisting it then double-assigns a final
			// field, so the hoist guards below additionally require the class-wide store count <= 1.
			fieldStoreTotal := c.constructorFieldStoreTotals()

			// Branch layout contributes to the compiler's physical capture
			// discovery. This changes only whole source arms, not IR effects.
			priorBranchSwap := funcCtx.SourceBranchSwap
			if isLambda && len(captureOrder) > 1 {
				offset := 0
				if method.AccessFlags&8 == 0 {
					offset = 1
				}
				funcCtx.SourceBranchSwap = func(left, right string) bool {
					if priorBranchSwap != nil {
						if priorBranchSwap(left, right) {
							return true
						}
						if priorBranchSwap(right, left) {
							return false
						}
					}
					return lambdaCaptureBranchSwap(left, right, len(captureOrder), offset, c.Work)
				}
				defer func() { funcCtx.SourceBranchSwap = priorBranchSwap }()
			}

			sourceCode := "\n"
			hoistableStaticInitLocals := map[string]string{}
			// Contiguous-prefix hoist barrier for <clinit>. The dumper emits every lifted field
			// initializer as a field declaration ABOVE the static{} block, so a <clinit> assignment
			// may only be lifted while every preceding top-level <clinit> statement was also lifted.
			// Once a side-effecting / non-hoistable statement stays in the static block (a loop, a
			// `someField.set(...)` call, a branch), any later field initializer that reads the state
			// those statements produced (e.g. commons-codec URLCodec `WWW_FORM_URL = (BitSet)
			// WWW_FORM_URL_SAFE.clone()` emitted after all the `WWW_FORM_URL_SAFE.set(...)` calls) must
			// stay too: lifting it would reorder the read ahead of the writes AND forward-reference a
			// field declared later. Kept as a blank-final store in the static block instead.
			// staticHoistAllowedHere defaults true so non-<clinit> bodies and the pre-barrier prefix
			// are unaffected. Interfaces/annotations (classStaticInitializersMustHoist) are EXCLUDED:
			// they cannot declare static{} blocks, so every constant initializer MUST be lifted to its
			// declaration and there is no place to leave a deferred store — the barrier only applies to
			// ordinary classes, which can hold blank-final stores in a static block.
			//=1 restores the old behavior.
			clinitHoistBarrierOn := funcCtx.FunctionName == "<clinit>" && !classStaticInitializersMustHoist
			staticHoistBarrierHit := false
			staticHoistAllowedHere := true
			hoistEventCount := 0
			statementSet := utils.NewSet[statements.Statement]()
			statementHasContinuation := normalStatementContinuations(statementList)
			var statementToString func(statement statements.Statement) string
			var statementListToString func(statements []statements.Statement) string
			statementListToString = func(statementList []statements.Statement) string {
				c.Tab()
				defer c.UnTab()
				var res []string
				for i, statement := range statementList {
					if tail, ok := statement.(*statements.ReturnStatement); ok && i > 0 {
						if region, ok := statementList[i-1].(*statements.TryCatchStatement); ok && rewriter.FinallyConsumesSharedReturn(region, tail) {
							continue
						}
					}
					if _, ok := statement.(*statements.MiddleStatement); ok {
						continue
					}
					_, ok := statement.(*statements.StackAssignStatement)
					if ok {
						continue
					}
					// A static initializer block (<clinit> -> `static {}`) cannot contain a `return`
					// statement (javac: "return outside of method"). Source cannot express an early
					// return in a <clinit>, so javac never emits one; a void `return;` sitting at the
					// tail of ANY block (top-level or inside the normal-completion try body) is just
					// the terminal flow-exit opcode. Dropping it preserves semantics and yields legal
					// Java (e.g. commons-codec DaitchMokotoffSoundex's twr <clinit> rendered a bare
					// `return;` inside `try{...}` which javac rejected). Restricting to the block tail
					// avoids enabling any dead trailing siblings. Kill-switch:
					// legacy option. (Bug AC)
					if funcCtx.FunctionName == "<clinit>" {
						if rs, ok := statement.(*statements.ReturnStatement); ok && rs.JavaValue == nil && i == len(statementList)-1 {
							break
						}
					}
					res = append(res, statementToString(statement))
					// Drop unreachable trailing siblings: once an unconditional terminal
					// (return/throw/break/continue) is emitted, anything after it in the same
					// block is dead code that javac would reject (e.g. a synthetic `break;`
					// appended after a `return;` by the loop rewriter).
					if isUnconditionalTerminalStatement(statement, funcCtx) {
						break
					}
				}
				return strings.Join(res, "\n")
			}
			statementToString = func(statement statements.Statement) (statementStr string) {
				if c.Work != nil {
					if err := c.Work.Enter(workbudget.CounterASTDepth); err != nil {
						return ""
					}
					defer c.Work.Leave(workbudget.CounterASTDepth)
				}
				statementSet.Add(statement)
				switch ret := statement.(type) {
				case *catchBoundStatement:
					statementStr = ret.render(funcCtx, func() string {
						return statementListToString([]statements.Statement{ret.statement})
					})
				case *statements.AssignStatement:
					foundFieldInit := false
					blockClinitLambdaHoist := funcCtx.FunctionName == "<clinit>" && !classStaticInitializersMustHoist && c.obj.AccessFlags&0x4000 == 0
					isClinitLambdaRHS := func(val values.JavaValue, rhs string) bool {
						if !blockClinitLambdaHoist {
							return false
						}
						if cv, ok := values.UnpackSoltValue(val).(*values.CustomValue); ok && cv != nil && cv.Flag == "lambda" {
							return true
						}
						return (c.lambdaInitializerFactorySeen || c.compilerReferenceFactorySeen) && (strings.Contains(rhs, "->") || strings.Contains(rhs, "::"))
					}
					if ret.LeftValue != nil && ret.JavaValue != nil && funcCtx.FunctionName == "<clinit>" && classStaticInitializersMustHoist {
						if ref, ok := ret.LeftValue.(*values.JavaRef); ok && !ref.IsThis {
							if rhs := values.ErasedFactoryAssignmentView(ret.JavaValue, values.SourceFieldType(funcCtx, ret.LeftValue), funcCtx).String(funcCtx); staticHoistAllowedHere && canHoistFieldValueInitializer(ret.JavaValue, rhs) {
								hoistableStaticInitLocals[strings.TrimSpace(ref.String(funcCtx))] = rhs
								foundFieldInit = true
								hoistEventCount++
							}
						}
					}
					if v, ok := ret.LeftValue.(*values.RefMember); ok && ret.JavaValue != nil {
						obj := core.UnpackSoltValue(v.Object)
						if v1, ok := obj.(*values.JavaRef); ok && v1.IsThis && (funcCtx.FunctionName == "<init>" || funcCtx.FunctionName == funcCtx.ClassName) {
							if _, ok := finalFieldMap[v.Member]; ok && initializerPrefix == 0 {
								if rhs := values.ErasedFactoryAssignmentView(ret.JavaValue, values.SourceFieldType(funcCtx, ret.LeftValue), funcCtx).String(funcCtx); canHoistFieldValueInitializer(ret.JavaValue, rhs) && finalInitializerKeepsStatus[v.Member] &&
									(!EnableFieldInitHoistGuard || (instanceHoistCandidates[ret] && ctorFieldAssignCount[v.Member] == 1 && crossCtorStoreOK(fieldStoreTotal, v.Member) && !rhsReadsInstanceField(rhs))) {
									foundFieldInit = true
									c.fieldDefaultValue[v.Member] = rhs
								}
							}
						}
					} else if v, ok := ret.LeftValue.(*values.JavaClassMember); ok && ret.JavaValue != nil {
						if (funcCtx.FunctionName == "<clinit>" && classStaticInitializersMustHoist) || v.Name == funcCtx.ClassName {
							if _, ok := finalFieldMap[v.Member]; ok {
								if rhs := values.ErasedFactoryAssignmentView(ret.JavaValue, values.SourceFieldType(funcCtx, ret.LeftValue), funcCtx).String(funcCtx); !isClinitLambdaRHS(ret.JavaValue, rhs) && staticHoistAllowedHere && (funcCtx.FunctionName != "<clinit>" || classStaticInitializersMustHoist || staticHoistCandidates[ret]) && canHoistFieldValueInitializer(ret.JavaValue, rhs) && finalInitializerKeepsStatus[v.Member] &&
									(!EnableFieldInitHoistGuard || (ctorFieldAssignCount[v.Member] <= 1 && crossCtorStoreOK(fieldStoreTotal, v.Member))) {
									foundFieldInit = true
									c.fieldDefaultValue[v.Member] = rhs
									hoistEventCount++
								}
							}
						}
					}
					if !foundFieldInit && ret.LeftValue != nil && ret.JavaValue != nil && funcCtx.FunctionName == "<clinit>" && classStaticInitializersMustHoist {
						lhs := strings.TrimSpace(ret.LeftValue.String(funcCtx))
						if strings.HasPrefix(lhs, c.GetConstructorMethodName()+".") {
							lhs = strings.TrimPrefix(lhs, c.GetConstructorMethodName()+".")
						}
						if rawName, ok := finalFieldRenderNameToRaw[lhs]; ok {
							rhs := ret.JavaValue.String(funcCtx)
							if ref, ok := values.UnpackSoltValue(ret.JavaValue).(*values.JavaRef); ok {
								if localInit, ok := hoistableStaticInitLocals[strings.TrimSpace(ref.String(funcCtx))]; ok {
									rhs = localInit
								}
							}
							if !isClinitLambdaRHS(ret.JavaValue, rhs) && staticHoistAllowedHere && canHoistFieldValueInitializer(ret.JavaValue, rhs) && finalInitializerKeepsStatus[rawName] &&
								(!EnableFieldInitHoistGuard || (ctorFieldAssignCount[rawName] <= 1 && crossCtorStoreOK(fieldStoreTotal, rawName))) {
								foundFieldInit = true
								c.fieldDefaultValue[rawName] = rhs
								hoistEventCount++
							}
						}
					}
					if !foundFieldInit {
						statementStr = c.GetTabString() + statement.String(funcCtx) + ";"
					}
				case *statements.SynchronizedStatement:
					// A field lock desugars to `getfield; dup; astore tmp; monitorenter`; the
					// synthetic temp backs the implicit finally's monitorexit. After the
					// synchronized rewriter removes that monitorexit the temp is dead, but it
					// survives in the monitor position as an inline `tmp = lock` assignment,
					// which references an undeclared variable. Strip it back to the lock
					// expression (safe: the temp has no other use).
					arg := monitorTempAssignRe.ReplaceAllString(ret.Argument.String(funcCtx), "$1")
					statementStr = fmt.Sprintf(c.GetTabString()+"synchronized(%s){\n"+
						"%s\n"+
						c.GetTabString()+"}", arg, statementListToString(ret.Body))
				case *statements.TryCatchStatement:
					if layer, ok := rewriter.RecoverCoveredTypedCatchLayer(ret); ok {
						ret = layer
					}
					tryBody, catchExc, catchBodies := ret.TryBody, ret.Exception, ret.CatchBodies
					finally, haveFinally := rewriter.RecoverCatchAllFinallyForSource(ret)
					if haveFinally && finally.Continuation != nil && statementHasContinuation[statement] {
						// A method-local terminal projection cannot consume an
						// independently owned enclosing continuation or loop edge.
						haveFinally = false
					}
					if haveFinally {
						tryBody, catchExc, catchBodies = finally.TryBody, finally.Exceptions, finally.CatchBodies
					}
					var resourcePrologue string
					if haveFinally {
						for _, declaration := range finally.SourcePrologue {
							// Bind a source-only declaration in the final enclosing
							// namespace. A bare local keeps its existing identity;
							// initialized resource state owns a new Throwable identity.
							store := declaration.(*statements.AssignStatement)
							ref := store.LeftValue.(*values.JavaRef)
							prefix := "jdec$primary$"
							if store.IsDeclare {
								prefix = "jdec$local$"
							}
							name := c.freshSourceLocalName(prefix)
							if funcCtx.LocalNames == nil {
								funcCtx.LocalNames = map[*utils2.VariableId]string{}
							}
							funcCtx.LocalNames[ref.Id] = name
							resourcePrologue += c.GetTabString() + declaration.String(funcCtx) + ";\n"
						}
					}
					statementStr = fmt.Sprintf(c.GetTabString()+"try{\n"+
						"%s\n"+
						c.GetTabString()+"}", statementListToString(tryBody))
					statementStr = resourcePrologue + statementStr
					// Two catch handlers of the SAME type are illegal Java (a try may not declare two
					// handlers of the same exception type), but they are exactly what bytecode emits for
					// try-with-resources / try-catch-finally: a Throwable primaryExc-capture handler whose
					// region is nested inside a Throwable cleanup ("any") handler. Collapse such adjacent
					// pairs back into one handler so the source recompiles. Kill-switch:
					// legacy option restores the raw duplicate-catch output.
					if !haveFinally {
						catchExc, catchBodies = mergeNestedSameTypeCatches(funcCtx, catchExc, catchBodies)
					}
					for i, body := range catchBodies {
						excType := normalizeCatchClauseType(catchExc[i].Type().String(funcCtx))
						// Bind only the original handler stack value, never a type
						// token with the same spelling. Nested handlers restore the
						// enclosing scope after rendering their own entry values.
						previousEntries := funcCtx.CatchEntryNames
						entries := maps.Clone(previousEntries)
						if entries == nil {
							entries = map[int]string{}
						}
						for originalIndex, originalRef := range ret.Exception {
							if originalRef == catchExc[i] && originalIndex < len(ret.Handlers) && ret.Handlers[originalIndex].EntryPC >= 0 {
								entries[ret.Handlers[originalIndex].EntryPC] = catchExc[i].String(funcCtx)
							}
						}
						bodyStr := func() string {
							funcCtx.CatchEntryNames = entries
							defer func() { funcCtx.CatchEntryNames = previousEntries }()
							return statementListToString(body)
						}()
						// An empty catch body in a non-void method can cause "missing return
						// statement" when the catch handler originally had a throw that the
						// TryRewriter dropped. Add `throw new RuntimeException(<var>)` to make
						// the catch terminate. A post-processing pass (fixLoopCatchThrow) later
						// removes throws from empty catches inside loops (where the catch was
						// intentionally empty to swallow and continue). Kill-switch:
						// legacy option.
						if strings.TrimSpace(bodyStr) == "" &&
							!statementHasContinuation[statement] &&
							methodType.FunctionType().ReturnType != nil &&
							methodType.FunctionType().ReturnType.String(funcCtx) != "void" {
							catchVar := catchExc[i].String(funcCtx)
							bodyStr = fmt.Sprintf("%sthrow new RuntimeException(%s);\n", c.GetTabString(), catchVar)
						}
						statementStr += fmt.Sprintf("catch(%s %s){\n"+
							"%s\n"+
							c.GetTabString()+"}", excType, catchExc[i].String(funcCtx), bodyStr)
					}
					haveCatch := len(catchBodies) > 0
					if haveFinally {
						statementStr += fmt.Sprintf("finally{\n%s\n%s}", statementListToString(finally.Cleanup), c.GetTabString())
					}
					if haveFinally && finally.Continuation != nil {
						statementStr += "\n" + statementListToString([]statements.Statement{finally.Continuation})
					}
					if haveFinally && len(finally.SourceEpilogue) > 0 {
						statementStr += "\n" + statementListToString(finally.SourceEpilogue)
					}
					if !haveCatch && !haveFinally {
						body := statementListToString(ret.TryBody)
						if canFlattenNoCatchTry(body, dumped.malformedTry, funcCtx.SourceRendering) {
							// A try without catch/finally has no Java-level effect. Some legacy bytecode
							// patterns (for example an EOFException edge inside a loop with an enclosing
							// IOException handler) can lose the inner handler during CFG structuring while
							// the body itself is still sound. Preserve the executable statements instead of
							// stubbing the method.
							statementStr = body
						} else {
							// A try with no catch/finally is malformed (structuring failed). Emit the
							// internal marker so the method degrades to a stub rather than leaking the
							// broken body that produced this bare try.
							dumped.malformedTry = true
							statementStr += "catch(Exception e) { throw e; /* " + malformedTryNoCatchMarker + " */ }"
						}
					}
				case *statements.WhileStatement:
					statementStr = fmt.Sprintf(c.GetTabString()+"while (%s){\n"+
						"%s\n"+
						c.GetTabString()+"}", values.SimplifyConditionValue(ret.ConditionValue).String(funcCtx), statementListToString(ret.Body))
				case *statements.DoWhileStatement:
					body := statementListToString(ret.Body)
					statementStr = fmt.Sprintf(c.GetTabString()+"do{\n"+
						"%s\n"+
						c.GetTabString()+"} while (%s);", body, values.SimplifyConditionValue(ret.ConditionValue).String(funcCtx))
					if ret.Label != "" {
						statementStr = fmt.Sprintf("%s%s:\n%s", c.GetTabString(), ret.Label, statementStr)
					}
				case *statements.SwitchStatement:
					selector, names, projected := ret.SourceSelection(funcCtx)
					if !projected {
						selector = ret.Value.String(funcCtx)
					}
					getBody := func(caseItems []*statements.CaseItem) string {
						var res []string
						for _, st := range caseItems {
							body := statements.SwitchCaseSource(st.Body, statementListToString(st.Body))
							if st.IsDefault {
								res = append(res, c.GetTabString()+fmt.Sprintf("default:\n%s", body))
								continue
							}
							label := fmt.Sprintf("%d", st.IntValue)
							if projected {
								label = names[st.IntValue]
							}
							res = append(res, c.GetTabString()+fmt.Sprintf("case %s:\n%s", label, body))
						}
						return strings.Join(res, "\n")
					}
					statementStr = fmt.Sprintf(c.GetTabString()+"switch (%s){\n"+
						"%s\n"+
						c.GetTabString()+"}", selector, getBody(ret.Cases))
					if ret.Label != "" {
						statementStr = fmt.Sprintf("%s%s:\n%s", c.GetTabString(), ret.Label, statementStr)
					}
				case *statements.IfStatement:
					if stmt := buildReturnFromEmptyGuardTernary(ret, funcCtx); stmt != "" {
						statementStr = c.GetTabString() + stmt + ";"
						break
					}
					// Only two explicit value returns can become a boolean expression.
					// An empty arm falls through to the following statements; it does
					// not imply a constant true return, even in a boolean method.
					if isBoolReturnIfElse(ret, funcCtx) {
						if stmt := buildBoolReturnFromIfElse(ret, funcCtx); stmt != "" {
							statementStr = c.GetTabString() + stmt + ";"
							break
						}
					}
					condition := values.SimplifyConditionValue(ret.Condition).String(funcCtx)
					left, right := statementListToString(ret.IfBody), statementListToString(ret.ElseBody)
					condition, left, right = funcCtx.OrderSourceConditionalArms(condition, left, right)
					statementStr = fmt.Sprintf(c.GetTabString()+"if (%s){\n%s\n"+c.GetTabString()+"}", condition, left)
					if len(ret.ElseBody) > 0 {
						statementStr += fmt.Sprintf("else{\n%s\n"+c.GetTabString()+"}", right)
					}
				case *statements.ReturnStatement:
					statementStr = c.GetTabString() + statement.String(funcCtx) + ";"
				case *statements.ExpressionStatement:
					if isEnumCtor && len(params) >= 2 {
						if source, ok := enumThisDelegateSource(ret, params[:2], funcCtx); ok {
							statementStr = c.GetTabString() + source + ";"
							break
						}
					}
					if constructorPlan != nil && constructorPlan.omitExplicitSuper {
						if call, ok := values.UnpackSoltValue(ret.Expression).(*values.FunctionCallExpression); ok && call != nil &&
							call.FunctionName == "<init>" && len(call.Arguments) == 0 &&
							strings.ReplaceAll(call.ClassName, ".", "/") == "java/lang/Object" {
							if recv, okR := values.UnpackSoltValue(call.Object).(*values.JavaRef); okR && recv != nil && (recv.IsThis || recv.IsThisAlias) {
								statementStr = ""
								break
							}
						}
					}
					statementStr = c.GetTabString() + statement.String(funcCtx) + ";"
				case *statements.ForStatement:
					datas := []string{}
					datas = append(datas, ret.InitVar.String(funcCtx))
					datas = append(datas, fmt.Sprintf("%s", values.SimplifyConditionValue(ret.Condition.Condition).String(funcCtx)))
					datas = append(datas, ret.EndExp.String(funcCtx))
					var lines []string
					for _, subStatement := range ret.SubStatements {
						lines = append(lines, statementToString(subStatement))
					}
					s := fmt.Sprintf("%sfor(%s; %s; %s) {\n%s\n%s}", c.GetTabString(), datas[0], datas[1], datas[2], strings.Join(lines, "\n"), c.GetTabString())
					statementStr = s
				default:
					statementStr = c.GetTabString() + statement.String(funcCtx) + ";"
				}
				// Attach a local declaration to its exact lexical statement,
				// including nested blocks. Rendering previews do not certify
				// emission; the assembled original method is checked separately.
				if declarations := c.nativeMethodLocalPlacements[statement]; len(declarations) != 0 {
					statementStr = strings.Join(declarations, "\n") + "\n" + statementStr
				}
				return statementStr
			}
			if functionalThrowsScope != nil {
				render := statementToString
				statementToString = func(statement statements.Statement) string {
					if functionalErr != nil {
						return ""
					}
					source, err := functionalThrowsScope.renderStatement(statement, func() string { return render(statement) })
					if err != nil {
						functionalErr = err
					}
					return source
				}
			}
			statementCodes := []string{}
			for _, declaration := range methodLocalDeclarations {
				if err := c.holdOutput(int64(len(declaration) + 1)); err != nil {
					return nil, err
				}
				statementCodes = append(statementCodes, declaration+"\n")
			}
			supperInvokeStr := ""
			enumThisHeader := false
			delegationPC := -1
			if needsCheckedEscape && name == "<init>" {
				delegationPC = constructorDelegationPC(statementList)
				if constructorPlan != nil {
					delegationPC = constructorPlan.pc
				}
			}
			if needsCheckedEscape && name == "<clinit>" {
				staticHoistBarrierHit = true
			}
			lambdaEmission := c.beginLambdaMethodEmission(dumped)
			defer c.endLambdaMethodEmission(lambdaEmission, false)
			priorReferenceObserver := funcCtx.SourceMethodReference
			funcCtx.SourceMethodReference = func(value any, packet string) {
				c.recordOrdinaryReferenceEmission(dumped, codeAttr, funcCtx, value, packet)
			}
			defer func() { funcCtx.SourceMethodReference = priorReferenceObserver }()
			if name == "<clinit>" && classStaticInitializersMustHoist {
				renderInitializer := statementListToString
				if needsCheckedEscape {
					renderInitializer = func(body []statements.Statement) string { return c.wrapCheckedEscapeBody(statementListToString(body)) }
				}
				helpers, initErr := c.renderInterfaceInitializers(statementList, codeAttr, funcCtx, !needsCheckedEscape, renderInitializer)
				if initErr != nil {
					return nil, initErr
				}
				c.interfaceInitializerHelpers = helpers
				statementList = nil
			}
			for i, statement := range statementList {
				if c.nativeMemberSkipCheck(statement) {
					continue
				}
				if constructorPlan != nil && constructorPlan.carrier != "" {
					inPrefix := false
					for _, prefix := range constructorPlan.prefix {
						if statement == prefix {
							inPrefix = true
							break
						}
					}
					if inPrefix {
						continue
					}
				}
				if i == len(statementList)-1 && methodType.FunctionType().ReturnType.String(funcCtx) == "void" {
					if _, ok := statement.(*statements.ReturnStatement); ok {
						continue
					}
				}
				if v, ok := statement.(*statements.ExpressionStatement); ok {
					// Enum THIS delegates have two implicit physical parameters.
					// Preserve their original identity-based projection when moving
					// the header ahead of source-only local declarations.
					if isEnumCtor && len(params) >= 2 {
						if source, known := enumThisDelegateSource(v, params[:2], funcCtx); known {
							supperInvokeStr = c.GetTabString() + source + ";\n"
							enumThisHeader = true
							continue
						}
					}
					// Ordinary THIS and SUPER are source constructor headers. Local
					// declarations have no runtime effect, but Java still forbids
					// placing them before the original initialization delegate.
					if call, ok := values.UnpackSoltValue(v.Expression).(*values.FunctionCallExpression); ok && constructorPlan != nil && constructorPlan.delegate == call {
						if constructorPlan.omitExplicitSuper {
							continue
						}
						delegationSource, err := constructorPlan.renderDelegation(funcCtx)
						if err != nil {
							return nil, err
						}
						if renderedConstructorReceipt != nil && !renderedConstructorReceipt.claimHeader(constructorPlan, call, call.OriginPC, delegationSource, funcCtx) {
							return nil, fmt.Errorf("unconsumed constructor invocation throws source binding")
						}
						supperInvokeStr = c.GetTabString() + delegationSource + ";\n"
						continue
					}
					if v1, ok := v.Expression.(*values.FunctionCallExpression); ok && v1.IsSupperConstructorInvoke(funcCtx) {
						if constructorPlan != nil && constructorPlan.omitExplicitSuper {
							continue
						}
						supperInvokeStr = fmt.Sprintf("%s\n", statementToString(statement))
						if constructorPlan != nil && constructorPlan.delegate == v1 {
							delegationSource, err := constructorPlan.renderDelegation(funcCtx)
							if err != nil {
								return nil, err
							}
							if renderedConstructorReceipt != nil && !renderedConstructorReceipt.claimHeader(constructorPlan, v1, v1.OriginPC, delegationSource, funcCtx) {
								return nil, fmt.Errorf("unconsumed constructor invocation throws source binding")
							}
							supperInvokeStr = c.GetTabString() + delegationSource + ";\n"
						}
						continue
					}
					if v1, ok := v.Expression.(*values.FunctionCallExpression); ok && needsCheckedEscape && name == "<init>" && v1.HasOriginPC && v1.OriginPC == delegationPC {
						supperInvokeStr = fmt.Sprintf("%s\n", statementToString(statement))
						continue
					}
				}
				if clinitHoistBarrierOn {
					// A container cannot be wholly lifted merely because one
					// nested assignment was lifted. Establish the barrier before
					// rendering its protected/conditional body, preserving both
					// handler coverage and the order of dependent static fields.
					switch statement.(type) {
					case *statements.AssignStatement, *statements.MiddleStatement, *statements.StackAssignStatement:
					default:
						staticHoistBarrierHit = true
					}
					staticHoistAllowedHere = !staticHoistBarrierHit
				}
				hoistBefore := hoistEventCount
				statementStr, ordinaryErr := ordinaryThrowsScope.renderStatement(statement, func() string {
					return statementToString(constructorPlan.artifactPreludeStatement(statement))
				})
				if functionalErr != nil {
					return nil, functionalErr
				}
				if ordinaryErr != nil {
					return nil, ordinaryErr
				}
				if clinitHoistBarrierOn && !staticHoistBarrierHit {
					switch statement.(type) {
					case *statements.MiddleStatement, *statements.StackAssignStatement:
						// Structural markers are skipped from the body (see statementListToString);
						// treat them as transparent so they never trip the barrier.
					default:
						// A top-level <clinit> statement that produced no hoist event stays in the
						// static block; from here on nothing may be lifted ahead of it.
						if hoistEventCount == hoistBefore {
							staticHoistBarrierHit = true
						}
					}
				}
				if c.Work != nil && c.Work.Err() != nil {
					return nil, c.Work.Err()
				}
				if statementStr == "" {
					continue
				}
				if i < initializerPrefix {
					if err := c.holdOutput(int64(len(statementStr) + 1)); err != nil {
						return nil, err
					}
					dumped.initializerCode += statementStr + "\n"
					continue
				}
				if err := c.holdOutput(int64(len(statementStr) + 1)); err != nil {
					return nil, err
				}
				statementCodes = append(statementCodes, fmt.Sprintf("%s\n", statementStr))
			}

			c.endLambdaMethodEmission(lambdaEmission, true)
			if isEnumCtor && !enumThisHeader {
				// Java supplies Enum's synthetic SUPER(name, ordinal), while an
				// original THIS delegate remains an explicit source header.
				supperInvokeStr = ""
			}
			if name != "<init>" && name != "<clinit>" &&
				needsTrailingIncompleteControlFlowThrow(statementList, methodType.FunctionType().ReturnType, funcCtx) {
				if c.options.Mode == Precision {
					return nil, fmt.Errorf("unsupported incomplete control flow in %s%s", name, desc)
				}
				if c.report != nil {
					c.report.StubMethods = append(c.report.StubMethods, name+desc)
					c.appendDiagnostic(DecompileDiagnostic{Code: "incomplete_control_flow", Method: name + desc, Message: "Artificial terminator inserted by compatibility recovery."})
				}
				statementCodes = append(statementCodes, fmt.Sprintf("%sthrow new RuntimeException(\"incomplete control flow\");\n", c.GetTabString()))
			}
			if constructorPlan != nil && constructorPlan.packCarrier {
				if supperInvokeStr == "" && !constructorPlan.omitExplicitSuper {
					delegationSource, err := constructorPlan.renderDelegation(funcCtx)
					if err != nil {
						return nil, err
					}
					supperInvokeStr = c.GetTabString() + delegationSource + ";\n"
				}
				escapedInitStr, okPack := constructorPlan.buildPackHelper(c, funcCtx, constructorPlan.packEscapedByID)
				if !okPack {
					return nil, fmt.Errorf("constructor pack carrier helper generation failed")
				}
				supperInvokeStr += escapedInitStr
			}
			if constructorPlan != nil {
				c.constructorBoundaryHelpers = append(c.constructorBoundaryHelpers, constructorPlan.helpers...)
				if len(constructorPlan.helpers) > 0 {
					dumped.checkedEscape = true
				}
			}
			methodBodyCode := strings.Join(statementCodes, "")
			if dumped.initializerCode != "" {
				if constructorPlan != nil && (constructorPlan.carrier != "" || len(constructorPlan.prefix) != 0) || needsCheckedEscape {
					c.nativeAnonymousRoot.failed = true
					return nil, fmt.Errorf("unproved constructor boundary for original instance initializer")
				}
				if err := c.holdOutput(int64(len(c.GetTabString()) + 4)); err != nil {
					return nil, err
				}
				dumped.initializerCode = "{\n" + dumped.initializerCode + c.GetTabString() + "}\n"
			}
			if needsCheckedEscape && !(name == "<clinit>" && classStaticInitializersMustHoist) {
				wrapped := c.wrapCheckedEscapeBody(methodBodyCode)
				if err := c.holdOutput(int64(len(wrapped) - len(methodBodyCode))); err != nil {
					return nil, err
				}
				methodBodyCode = wrapped
			}
			sourceCode += supperInvokeStr + methodBodyCode
			receiverType := ""
			if !funcCtx.IsStatic && name != "<clinit>" {
				receiverType = c.GetConstructorMethodName()
			}
			if c.options.Mode != Precision {
				sourceCode = c.sourceRewrite("hoistSameTypeEscapedLocals", "method_source", sourceCode, hoistSameTypeEscapedLocals)
				methodReturnTypeStr := ""
				if mt := methodType.FunctionType(); mt != nil && mt.ReturnType != nil {
					methodReturnTypeStr = mt.ReturnType.String(funcCtx)
				}
				// Typed declarations remain authoritative even when a printed type
				// contains Unicode or syntax the legacy source scanner cannot parse.
				// This barrier grants no permission to synthesize values or bindings.
				declarationBarriers, declarationErr := rewriter.DeclarationInsertionBarriers(statementList, funcCtx, c.Work)
				if declarationErr != nil {
					return nil, declarationErr
				}
				sourceCode = c.sourceRewrite("addMissingGeneratedLocalDecls", "method_source", sourceCode, func(body string) string {
					return addMissingGeneratedLocalDecls(body, paramsNewStr, receiverType, c.methodReturnTypeByName(), methodReturnTypeStr, c.nativeLexicalCaptures(), declarationBarriers)
				})
			}
			if !c.nativeMethodLocalMethodSourceComplete(name, descriptor, sourceCode) {
				c.nativeMemberRoot.failed = true
				return nil, fmt.Errorf("unproved final method-local source emission")
			}
			if renderedConstructorReceipt != nil && !renderedConstructorReceipt.confirmEmission(constructorPlan, funcCtx, sourceCode, c.GetTabString()) {
				return nil, fmt.Errorf("unproved final constructor invocation throws source emission")
			}
			sourceCode, ordinaryErr = ordinaryThrowsScope.finish(funcCtx, sourceCode)
			if ordinaryErr != nil {
				return nil, ordinaryErr
			}
			dumped.ordinaryConstructorSource = ordinaryThrowsScope
			sourceCode, functionalErr = functionalThrowsScope.finish(funcCtx, sourceCode)
			if functionalErr != nil {
				return nil, functionalErr
			}
			dumped.genericFunctionalSource = functionalThrowsScope
			if !c.recordSerializableReferenceGraph(dumped, method, codeAttr, statementList, sourceCode) {
				return nil, fmt.Errorf("serializable reference method graph is not closed")
			}
			code = sourceCode
		}
	}
	c.UnTab()

	if paramsNewStr == "" && bodylessMethod {
		paramList := []string{}
		// fetch from method type
		paramTypes := methodType.FunctionType().ParamTypes
		parameterNameIDs, namesKnown := c.abstractMethodParameterNameIDs(originalParameterNames, len(paramTypes))
		if !namesKnown {
			return nil, fmt.Errorf("unproved original abstract parameter names")
		}
		// Abstract method parameters now standalone-erase undeclarable enclosing type vars
		// so the flattened unit compiles. Matching no-own-formal sibling overrides force-erase
		// the same names via ForceParamEraseTypeVars so the override relation is preserved.
		// Previously SuppressStandaloneErase kept the bare (undeclared) names, which left
		// the flattened class failing "cannot find symbol: class K".
		for idx, t := range paramTypes {
			typeName := renderMethodParamType(t, funcCtx)
			// 末参为 varargs 时必须渲染成「元素类型 + ...」(如 Feature...), 不能是「数组类型 + ...」
			// (Feature[]...)。后者会被 javac 当成 Feature[] 的 varargs (descriptor [[LFeature;), 与子类
			// 重写的 Feature... (descriptor [LFeature;) 不再 override-equivalent → 子类报「is not abstract
			// and does not override」。
			if isVarArgs && idx == len(paramTypes)-1 && t.IsArray() {
				paramList = append(paramList, fmt.Sprintf("%s... %s", renderMethodParamType(t.ElementType(), funcCtx), parameterNameIDs[idx].String()))
			} else if isVarArgs && idx == len(paramTypes)-1 {
				paramList = append(paramList, fmt.Sprintf("%s... %s", typeName, parameterNameIDs[idx].String()))
			} else {
				paramList = append(paramList, fmt.Sprintf("%s %s", typeName, parameterNameIDs[idx].String()))
			}
		}
		paramList = c.applyParamTypeAnnotations(method, name, descriptor, paramTypes, paramList)
		paramList = c.applyParameterAnnotations(method, name, descriptor, paramList)
		var known bool
		paramList, known = c.applyOriginalSourceParameterFinality(method, descriptor, paramList)
		if !known {
			return nil, fmt.Errorf("unproved original abstract parameter metadata")
		}
		paramsNewStr = strings.Join(paramList, ", ")
	}
	if isLambda {
		code = lambdaAdapterPrologue + code
		// A lambda arrow body is spliced inline into the enclosing method. Lift its own locals into a
		// private `lv<seq>_N` namespace so they never shadow an enclosing local/parameter or a captured
		// variable (Java: "variable varN is already defined in method"). Nested lambda bodies were
		// dumped earlier and already carry their own `lv<innerseq>` names, so this outer rewrite (which
		// only matches `varN`) leaves them untouched.
		if !lambdaMethodLocalNamespace {
			sequence, known := c.lambdaLocalNamespaceID(method)
			if !known {
				return nil, fmt.Errorf("lambda body lacks its original local namespace")
			}
			code = renameLambdaBodyLocals(code, sequence)
		}
		// When EVERY lambda parameter is unused in the body, render them WITHOUT explicit types
		// (implicit `(l0, l1) -> ...`). An explicit parameter type recovered from the impl-method
		// descriptor clashes with a raw target such as `rawMap.computeIfAbsent(k,
		// (Integer l0) -> new ArrayList())`. The raw `Function` SAM is
		// `apply(Object)`, so `(Integer l0)` is rejected as "incompatible parameter types in lambda
		// expression"). Letting javac infer the parameter types from the target is both more faithful
		// (this is the idiomatic source form) and lets the lambda bind. Restricted to the
		// ALL-UNUSED case so a body that references a parameter as a specific type keeps its explicit
		// declaration (no behavioral change, no overload-disambiguation risk).
		//=1.
		if adapter == nil && !lambdaMethodLocalNamespace && len(lambdaParamNames) > 0 && !lambdaParamsUsed(code, lambdaParamNames) {
			paramsNewStr = strings.Join(lambdaParamNames, ", ")
		}
		res := fmt.Sprintf("(%s) -> {%s", paramsNewStr, code)
		res += strings.Repeat("\t", c.TabNumber()) + "}"
		if lambdaParameterSource != nil {
			if !lambdaParameterSource.parametersClosed(c.FuncCtx, c.Work) {
				return nil, fmt.Errorf("rendered lambda parameter binders changed")
			}
			context := *c.FuncCtx
			context.LocalNames = map[*utils2.VariableId]string{}
			for i, ref := range lambdaParameterSource.refs {
				context.LocalNames[ref.Id] = lambdaMetadata.names[len(lambdaMetadata.captures)+i]
			}
			lambdaParameterSource.context = &context
			lambdaParameterSource.arrow = res
			dumped.lambdaParameterBinding = lambdaParameterSource
		}
		captureOrderClosed := true
		if lambdaMetadata != nil {
			captureOrderClosed = lambdaMetadata.captureOrderClosed(res, c.Work)
		} else {
			captures, known := c.physicalLambdaCaptureOrder(method, descriptor, request)
			offset := 0
			if method.AccessFlags&8 == 0 {
				offset = 1
			}
			captureOrderClosed = known && (len(captures) == 0 || lambdaSourceCaptureOrderFrom(res, len(captures), offset, c.Work))
		}
		// The physical capture order of a synthetic lambda body is a javac
		// regeneration detail: it permutes hidden implementation parameters and
		// cannot change what the body computes. Only a request that demands a
		// regenerable receipt (Precision, or no retained-unproved source) refuses it.
		if !captureOrderClosed && (!c.options.RetainUnprovedSource || c.options.Mode == Precision) {
			return nil, fmt.Errorf("lambda source changed original capture registration order")
		}
		dumped.methodName = name
		dumped.code = res
		dumped.bodyCode = code
		return dumped, nil
	}
	if name == "<clinit>" && strings.TrimSpace(code) == "" {
		dumped.methodName = name
		dumped.code = ""
		dumped.bodyCode = code
		return dumped, nil
	}
	methodSourceBuffer := strings.Builder{}
	isInterfaceType := slices.Contains(c.obj.AccessFlagsVerbose, "interface")
	writeAccessFlags := func(buffer io.Writer) {
		if accessFlags != "" {
			methodSourceBuffer.Write([]byte(accessFlags + " "))
		}
		// A non-abstract, non-static, non-private instance method declared in an interface
		// is a default method and must carry the `default` keyword. A private interface
		// method (Java 9+) has a body but is not a default method; `private default` is
		// an illegal modifier combination.
		if isInterfaceType && !bodylessMethod && name != "<init>" && name != "<clinit>" &&
			!strings.Contains(accessFlags, "static") && !strings.Contains(accessFlags, "private") {
			methodSourceBuffer.Write([]byte("default "))
		}
	}
	writeName := func(buffer io.Writer) {
		if name == "<init>" {
			methodSourceBuffer.Write([]byte(c.GetConstructorMethodName()))
		} else {
			methodSourceBuffer.Write([]byte(class_context.SafeIdentifier(name)))
		}
	}
	if name == "<init>" {
		if renderedConstructorReceipt != nil && (renderedConstructorPlan == nil || renderedConstructorPlan.throwsReceipt != renderedConstructorReceipt || !renderedConstructorReceipt.consumed(funcCtx)) {
			return nil, fmt.Errorf("stale constructor invocation throws source binding")
		}
		if exceptions == "" {
			if projected, proved := c.constructorCheckedSuperSource(renderedConstructorPlan, method); proved {
				names := make([]string, len(projected))
				for i, name := range projected {
					dot := strings.ReplaceAll(name, "/", ".")
					funcCtx.Import(dot)
					names[i] = funcCtx.ShortTypeName(dot)
				}
				exceptions = " throws " + strings.Join(names, ", ")
			}
		}
		if exceptions == "" {
			extra, err := c.superCtorCheckedThrows(renderedConstructorPlan)
			if err != nil {
				return nil, err
			}
			if extra != "" {
				exceptions = " throws " + extra
			}
		}
	}
	if name == "<init>" && renderedConstructorPlan != nil && renderedConstructorPlan.packCarrier && !bodylessMethod {
		packCall, carrierFormalDecls := renderedConstructorPlan.packThisDelegationArgs(funcCtx)
		typeParamsPrefix := ""
		if methodTypeParams != "" {
			typeParamsPrefix = methodTypeParams + " "
		}
		carrierCode := "private " + typeParamsPrefix + c.GetConstructorMethodName() + "(" + carrierFormalDecls + ")" + exceptions + " {" + code + strings.Repeat("\t", c.TabNumber()) + "}"
		c.constructorBoundaryHelpers = append(c.constructorBoundaryHelpers, &dumpedMethods{
			methodName:    name,
			code:          carrierCode,
			bodyCode:      code,
			checkedEscape: dumped.checkedEscape,
		})
		code = "\n" + c.GetTabString() + "\tthis(" + packCall + ");\n"
	}
	writeArguments := func(buffer io.Writer) {
		methodSourceBuffer.Write([]byte(fmt.Sprintf("(%s)%s", paramsNewStr, exceptions)))
	}
	// A synthetic access-bridge constructor `C(C$N marker)` whose body decompiled to empty bridges the
	// PRIVATE no-arg ctor `C()` via `this()` (the trailing anonymous marker only disambiguates the
	// signature from `C()`); the decompiler strips that no-arg `this()` delegation. Leaving the body
	// empty makes javac insert an implicit `super()` instead -- which, when the SUPERCLASS's no-arg ctor
	// is private or absent, makes the constructor inaccessible.
	// Emitting the faithful `this()` delegation is correct for BOTH (it re-routes through the same-class
	// no-arg ctor the bridge actually targets). Restricted to MARKER-ONLY bridges (single param) so an
	// arg-forwarding bridge `C(int,C$N){ this(x); }` is never mis-rendered as no-arg `this()`. Kill-switch:
	// legacy option.
	emitBridgeThisCall := name == "<init>" && strings.TrimSpace(code) == "" &&
		c.isSyntheticAccessBridgeCtor(descriptor, method.AccessFlags) &&
		len(methodParamFieldDescriptors(descriptor)) == 1
	writeBlock := func(buffer io.Writer) {
		if abstractMethod {
			// An abstract method of an @interface is an annotation element; if it carries an
			// AnnotationDefault attribute we must re-emit its `default <value>` clause, otherwise
			// any use site that omits the element fails javac ("missing a default value").
			methodSourceBuffer.Write([]byte(c.annotationElementDefaultClause(method) + ";"))
		} else if nativeMethod {
			methodSourceBuffer.WriteByte(';')
		} else if emitBridgeThisCall {
			methodSourceBuffer.Write([]byte(fmt.Sprintf(" {\n%sthis();\n%s}",
				strings.Repeat("\t", c.TabNumber()+1), strings.Repeat("\t", c.TabNumber()))))
		} else if code == "" {
			dumped.sourceBodyStart = methodSourceBuffer.Len() + 2
			dumped.sourceBodyEnd = dumped.sourceBodyStart
			dumped.hasSourceBodyRange = true
			methodSourceBuffer.Write([]byte(" {}"))
		} else {
			methodSourceBuffer.WriteString(" {")
			dumped.sourceBodyStart = methodSourceBuffer.Len()
			methodSourceBuffer.WriteString(code)
			dumped.sourceBodyEnd = methodSourceBuffer.Len()
			dumped.hasSourceBodyRange = true
			methodSourceBuffer.WriteString(strings.Repeat("\t", c.TabNumber()) + "}")
		}
	}
	writeReturnType := func(buffer io.Writer) {
		methodSourceBuffer.Write([]byte(returnTypeStr + " "))
	}
	// writeMethodTypeParams emits a generic method's own formal type-parameter declaration ("<T> ")
	// after the access flags and before the return type, e.g. `public static <T> T checkNotNull(T x)`.
	writeMethodTypeParams := func(buffer io.Writer) {
		if methodTypeParams != "" {
			methodSourceBuffer.Write([]byte(methodTypeParams + " "))
		}
	}
	c.diagnoseUnplacedTypeAnnos(method)
	exceptions = c.applyThrowsTypeAnnotations(method, exceptions)
	methodTypeParams = c.applyTypeParamBoundAnnotations(method, methodTypeParams)
	if !isLambda && name != "<clinit>" {
		if rec := c.applyReceiverTypeAnnotation(method, c.GetConstructorMethodName()); rec != "" {
			if strings.TrimSpace(paramsNewStr) == "" {
				paramsNewStr = rec
			} else {
				paramsNewStr = rec + ", " + paramsNewStr
			}
		}
	}
	var writerSeq []func(io.Writer)
	switch name {
	case "<init>":
		writerSeq = []func(io.Writer){
			writeAccessFlags,
			writeMethodTypeParams,
			writeName,
			writeArguments,
			writeBlock,
		}
	case "<clinit>":
		// JVM access flags on <clinit> are not Java modifiers. Emitting them
		// produced `private static {`, which is not a static initializer.
		writerSeq = []func(io.Writer){
			func(buffer io.Writer) { methodSourceBuffer.WriteString("static ") },
			writeBlock,
		}
	default:
		writerSeq = []func(io.Writer){
			writeAccessFlags,
			writeMethodTypeParams,
			writeReturnType,
			writeName,
			writeArguments,
			writeBlock,
		}
	}
	methodSource := ""
	for _, writer := range writerSeq {
		writer(&methodSourceBuffer)
	}
	methodSource = methodSourceBuffer.String()
	if len(annoStrs) == 0 {
		dumped.code = methodSource
	} else {
		c.Tab()
		annoStr := strings.Join(annoStrs, c.GetTabString()+"\n")
		c.UnTab()
		originCode := annoStr + "\n" + c.GetTabString() + methodSource
		dumped.code = originCode
		if dumped.hasSourceBodyRange {
			prefix := len(annoStr) + 1 + len(c.GetTabString())
			dumped.sourceBodyStart += prefix
			dumped.sourceBodyEnd += prefix
		}
	}
	dumped.methodName = name
	dumped.bodyCode = code
	if graph := dumped.serializableReferences; graph != nil {
		if graph.renderedBody != dumped.bodyCode {
			return nil, fmt.Errorf("serializable reference body changed after its graph was sealed")
		}
		if graph.publishedCode != "" && graph.publishedCode != dumped.code {
			return nil, fmt.Errorf("serializable reference declaration was already published differently")
		}
		// Only this concrete declaration writer seals the method header and
		// body. A later cached-text edit cannot move its factory to a new
		// declaration while retaining the original member/source receipt.
		graph.publishedCode = dumped.code
	}
	if scope := dumped.ordinaryConstructorSource; scope != nil {
		scope.publishedCode = dumped.code
		c.ordinaryConstructorEmissionSeen = true
	}
	if scope := dumped.genericFunctionalSource; scope != nil {
		scope.publishedCode = dumped.code
		c.ordinaryConstructorEmissionSeen = true
	}
	if name == "<init>" && request.role == methodSourceDeclaration && c.options.sourceConstructorLowering != nil && c.reconstructionPhysicalHeader() && !dumped.sourceReconstructionFailed() {
		if signature, proved := constructorEnclosingDeclarationSignature(c.obj, method, c.Work, c.nativeAnnotationDeclarationResolver()); proved {
			// Signature projection owes this exact completed declaration even
			// when Object.<init> needs no executable capture reordering. Enroll
			// its real writer span before any class-wide legacy source rules.
			dumped.constructorBindingSignature = signature
			dumped.constructorBindingCode = dumped.code
			c.ordinaryConstructorEmissionSeen = true
		}
	}
	if renderedConstructorPlan != nil && renderedConstructorPlan.lowering != nil {
		dumped.constructorLowering = renderedConstructorPlan.lowering
		dumped.constructorLoweringCode = dumped.code
		if c.constructorLowerings == nil {
			c.constructorLowerings = map[string]*sourceConstructorLoweringPlan{}
		}
		c.constructorLowerings[renderedConstructorPlan.lowering.descriptor] = renderedConstructorPlan.lowering
	}
	if declaration := c.sealConstructorAccessDeclaration(dumped); declaration != nil {
		dumped.constructorAccessDeclaration = declaration
		c.ordinaryConstructorEmissionSeen = true
	}
	return dumped, nil
}

type dumpedMethods struct {
	privateNestTarget            *privateNestTarget
	privateNestCode              string
	constructorAccessDeclaration *constructorAccessDeclaration
	inheritedBridge              *inheritedBridgePacket
	inheritedBridgeCode          string
	constructorLowering          *sourceConstructorLoweringPlan
	constructorLoweringCode      string
	constructorBindingSignature  string
	constructorBindingCode       string
	serializableReferences       *serializableReferenceMethodGraph
	compilerReference            *lambdaCompilerReference
	lambdaEmission               *lambdaMethodEmission
	enumLambdaInitializer        *enumLambdaInitializerReceipt
	// Only the concrete declaration writer sets these offsets. Class recovery
	// may edit an unsealed body without parsing or reinterpreting its header.
	sourceBodyStart, sourceBodyEnd int
	hasSourceBodyRange             bool
	parameterNameStamp             *methodParameterNameCacheStamp
	lambdaParameterBinding         *lambdaParameterBinding
	sourceRequest                  methodSourceRequest
	sourceDumper                   *ClassObjectDumper
	sourceObject                   *ClassObject
	sourceCacheKey                 string
	incompleteValue                bool
	malformedTry                   bool
	isStub                         bool
	initializerCode                string
	checkedEscape                  bool
	checkedEscapeTemporary         bool
	// A typed ordinary-NEW throws receipt was consumed by this method's final
	// publisher. Class recovery must preserve the complete bound declaration.
	ordinaryConstructorSource *ordinaryConstructorThrowsScope
	genericFunctionalSource   *genericFunctionalThrowsScope
	methodName                string
	code                      string
	bodyCode                  string
	// member/descriptor are retained so the post-decompile syntax safety net can rebuild a
	// stub for a method whose generated body turns out to be un-parseable.
	member     *MemberInfo
	descriptor string
}

// javaFloatLiteral renders a float constant as a valid Java float literal (with the
// mandatory 'F' suffix), handling NaN/Infinity which have no plain literal form.
// localDeclVarId returns the VariableId of a local-variable value (var0, var1, ...),
// or nil for `this`, fields, statics, or values that do not render via their slot id.
func localDeclVarId(v values.JavaValue) *utils2.VariableId {
	if v == nil {
		return nil
	}
	ref, ok := values.UnpackSoltValue(v).(*values.JavaRef)
	if !ok || ref == nil || ref.IsThis || ref.Id == nil {
		return nil
	}
	// CustomValue/StackVar refs do not render via the slot id, so renaming the id would not
	// change the emitted text; skip them.
	if ref.CustomValue != nil || ref.StackVar != nil {
		return nil
	}
	return ref.Id
}

// declareLocalInScope records a local declaration in the current scope, renaming it when its
// generated name (varN, derived from slot depth) already belongs to a *different* variable
// that is still live in an enclosing scope. The JVM reuses local slots, so two distinct
// variables in nested source scopes can collapse to the same varN, which javac rejects
// ("variable varN is already defined"). The rename uses a `_<n>` suffix the decompiler never
// generates, guaranteeing it cannot clash with a real slot name.
func declareLocalInScope(id *utils2.VariableId, live map[string]*utils2.VariableId) {
	if id == nil {
		return
	}
	name := id.String()
	if existing, ok := live[name]; ok && existing != id {
		for i := 1; ; i++ {
			cand := fmt.Sprintf("%s_%d", name, i)
			if _, taken := live[cand]; !taken {
				id.SetName(cand)
				name = cand
				break
			}
		}
	}
	live[name] = id
}

// declareCatchParamInScope registers a catch parameter in its catch-block scope, resolving the two
// distinct ways its generated name can collide with an enclosing local. Java forbids a catch
// parameter from shadowing a variable declared in an enclosing block, yet JVM slot reuse routinely
// gives a catch parameter and an unrelated local the same var<slot> name.
//
//   - Distinct ids, same printed name: the catch parameter owns its VariableId and merely renders the
//     same varN as a still-live enclosing local. declareLocalInScope renames it in place (its own id
//     gets a `_<n>` suffix). This is the common case and matches the pre-existing behavior.
//   - Shared id: slot-reuse variable merging unified the catch slot with an enclosing local that
//     occupies the same JVM slot, so they share ONE VariableId AND, in practice, the same JavaRef
//     OBJECT (the decompiler reuses one ref per slot, repointed in place by the rewriter). Renaming
//     the shared id - or mutating that ref's Id - would rename every other use of the enclosing local
//     too, leaving the clash in place and corrupting unrelated lines. The catch parameter is instead
//     split off by replacing only the exception SLICE ENTRY with a fresh clone ref that carries a new,
//     uniquely-named id. The shared object is left untouched, so the enclosing local is unaffected and
//     only the printed catch-parameter name changes.
func declareCatchParamInScope(exSlot **values.JavaRef, enclosing, inner map[string]*utils2.VariableId) {
	ex := *exSlot
	id := localDeclVarId(ex)
	if id == nil {
		return
	}
	if existing, ok := enclosing[id.String()]; ok && existing == id {
		fresh := &utils2.VariableId{}
		fresh.SetName(freshScopedName(id.String(), enclosing, inner))
		clone := *ex
		clone.Id = fresh
		*exSlot = &clone
		inner[fresh.String()] = fresh
		return
	}
	declareLocalInScope(id, inner)
}

// freshScopedName returns base with the first `_<n>` suffix that is unused in both scope maps.
func freshScopedName(base string, a, b map[string]*utils2.VariableId) string {
	for i := 1; ; i++ {
		cand := fmt.Sprintf("%s_%d", base, i)
		if _, taken := a[cand]; taken {
			continue
		}
		if _, taken := b[cand]; taken {
			continue
		}
		return cand
	}
}

func cloneScope(live map[string]*utils2.VariableId) map[string]*utils2.VariableId {
	out := make(map[string]*utils2.VariableId, len(live)+4)
	for k, v := range live {
		out[k] = v
	}
	return out
}

// resolveLocalNameCollisions walks the method body in lexical-scope order and renames any
// local declaration whose slot-derived name collides with a still-live variable from an
// enclosing scope (see declareLocalInScope). Renaming only fires on a genuine collision, so
// output for the overwhelmingly common non-colliding case is byte-for-byte unchanged. This
// fixes nested catch parameters and reused slots that javac would otherwise reject.
func resolveLocalNameCollisions(params []values.JavaValue, body []statements.Statement) {
	live := map[string]*utils2.VariableId{}
	for _, p := range params {
		if id := localDeclVarId(p); id != nil {
			live[id.String()] = id
		}
	}
	renameStatementsInScope(body, live)
	nameMethodDeclarationIdentities(params, body)
}

// paramDescriptorNarrowType returns the parameter's authoritative descriptor type when that type is a
// narrow integer-category primitive (char/byte/short) but the inferred slot type has been widened to
// int. It returns nil otherwise. The JVM stores char/byte/short locals in int-sized slots and an
// in-body reassignment (e.g. `var2 = 65535`) makes the decompiler infer the slot as int; declaring the
// parameter as int then breaks a same-typed field/return assignment with "possible lossy conversion".
// The method descriptor is the ground truth for a primitive parameter's declared type, so we trust it.
// .
func paramDescriptorNarrowType(descTypes []types.JavaType, idx int, inferred types.JavaType) types.JavaType {

	if idx < 0 || idx >= len(descTypes) || descTypes[idx] == nil || inferred == nil {
		return nil
	}
	dp, ok := descTypes[idx].RawType().(*types.JavaPrimer)
	if !ok {
		return nil
	}
	switch dp.Name {
	case types.JavaChar, types.JavaByte, types.JavaShort:
	default:
		return nil
	}
	ip, ok := inferred.RawType().(*types.JavaPrimer)
	if !ok || ip.Name != types.JavaInteger {
		return nil
	}
	return descTypes[idx]
}

// boxedPrimitiveLambdaParamTypes are the java.lang wrapper classes that appear as lambda parameters
// with NO lost type arguments -- rendering them explicitly always matches the SAM and, crucially, an
// explicit `(Integer l0)` DRIVES a generic call's type-variable inference (Collections.sort's T) that a
// bare `(l0)` would leave as Object. They must therefore stay explicit (see lambdaParamsShouldBeImplicit).
var boxedPrimitiveLambdaParamTypes = map[string]bool{
	"java.lang.Integer":   true,
	"java.lang.Long":      true,
	"java.lang.Short":     true,
	"java.lang.Byte":      true,
	"java.lang.Character": true,
	"java.lang.Boolean":   true,
	"java.lang.Float":     true,
	"java.lang.Double":    true,
}

// lambdaParamsShouldBeImplicit decides whether a lambda arrow renders its parameters WITHOUT explicit
// types. The bytecode only preserves the ERASED impl-method descriptor, so a GENERIC parameter surfaces
// raw (`Predicate` for `Predicate<String>`) and an explicit `(Predicate l0) -> ...` fails to bind
// against the parameterized SAM -- those must go implicit. But a PRIMITIVE or BOXED-primitive parameter
// (`int`, `Integer`) carries no lost type argument: explicit is always assignable AND is what lets a
// generic call infer its type variable (e.g. `Collections.sort((List)(v), (Integer x, Integer y) ->
// ...)` infers T=Integer; made implicit x/y infer Object and `x.intValue()` stops resolving -- the
// synthetic round-trip guard). So go implicit only when at least one parameter is a "real" (generic-
// capable) reference type; keep everything explicit when every parameter is primitive/boxed.
func (c *ClassObjectDumper) lambdaParamsShouldBeImplicit(samParams []values.JavaValue) bool {
	sawGenericCapable := false
	for _, val := range samParams {
		if val == nil {
			continue
		}
		t := val.Type()
		if t == nil {
			continue
		}
		if p, ok := t.RawType().(*types.JavaPrimer); ok {
			switch p.Name {
			case types.JavaByte, types.JavaChar, types.JavaShort, types.JavaInteger,
				types.JavaLong, types.JavaFloat, types.JavaDouble, types.JavaBoolean:
				continue // a genuine primitive lambda param (IntPredicate etc.): explicit is exact
			}
		}
		if fqn, ok := types.ClassFQNOf(t); ok && boxedPrimitiveLambdaParamTypes[fqn] {
			continue // boxed primitive: explicit matches and drives generic inference
		}
		sawGenericCapable = true
	}
	return sawGenericCapable
}

func ensureUniqueParameterNames(params []values.JavaValue, funcCtx *class_context.ClassContext) {
	seen := map[string]bool{}
	for i, p := range params {
		name := ""
		if p != nil {
			name = p.String(funcCtx)
		}
		if name == "" || seen[name] {
			id := localDeclVarId(p)
			if id == nil {
				continue
			}
			base := name
			if base == "" {
				base = fmt.Sprintf("var%d", i)
			}
			for suffix := 1; ; suffix++ {
				candidate := fmt.Sprintf("%s_%d", base, suffix)
				if !seen[candidate] {
					id.SetName(candidate)
					name = candidate
					break
				}
			}
		}
		seen[name] = true
	}
}

func renameStatementsInScope(stmts []statements.Statement, live map[string]*utils2.VariableId) {
	for _, st := range stmts {
		if forward, ok := st.(*statements.CustomStatement); ok {
			if assignment, known := forward.SourceAssignmentForward(); known {
				st = assignment
			}
		}
		switch s := st.(type) {
		case *statements.AssignStatement:
			if (s.IsFirst || s.IsDeclare) && s.ArrayMember == nil {
				declareLocalInScope(localDeclVarId(s.LeftValue), live)
			}
		case *statements.IfStatement:
			renameStatementsInScope(s.IfBody, cloneScope(live))
			renameStatementsInScope(s.ElseBody, cloneScope(live))
		case *statements.DoWhileStatement:
			renameStatementsInScope(s.Body, cloneScope(live))
		case *statements.WhileStatement:
			renameStatementsInScope(s.Body, cloneScope(live))
		case *statements.ForStatement:
			inner := cloneScope(live)
			if s.InitVar != nil {
				renameStatementsInScope([]statements.Statement{s.InitVar}, inner)
			}
			renameStatementsInScope(s.SubStatements, inner)
		case *statements.SwitchStatement:
			// Java switch cases share a single block scope (fallthrough), so declarations in
			// one case are visible to later cases: use one shared inner scope.
			inner := cloneScope(live)
			for _, c := range s.Cases {
				renameStatementsInScope(c.Body, inner)
			}
		case *statements.SynchronizedStatement:
			renameStatementsInScope(s.Body, cloneScope(live))
		case *statements.TryCatchStatement:
			renameStatementsInScope(s.TryBody, cloneScope(live))
			for i, body := range s.CatchBodies {
				inner := cloneScope(live)
				if i < len(s.Exception) && s.Exception[i] != nil {
					declareCatchParamInScope(&s.Exception[i], live, inner)
				}
				renameStatementsInScope(body, inner)
			}
		}
	}
}

// localSlotRefRe matches a decompiler-generated local/parameter reference (var0, var1, ...) INCLUDING
// the collision-renamed form `varN_M` (resolveLocalNameCollisions disambiguates two same-slot-name
// locals as varN / varN_1). `this`, instance fields (this.x), and static members (Class.x) never
// render this way, so a match means the expression depends on a method-scoped value. The `(?:_\d+)*`
// suffix is load-bearing: the bare `\bvar\d+\b` failed to match `var7_1` (the `_` after the digits is
// a word char, so there is no `\b` there), letting a final field assigned from a renamed constructor
// local (`this.hashCode64 = var7_1`) be wrongly lifted to `final long hashCode64 = var7_1;` -> the
// initializer references an out-of-scope local.
var localSlotRefRe = regexp.MustCompile(`\bvar\d+(?:_\d+)*\b`)
var generatedLocalRefRe = regexp.MustCompile(`\bvar\d+(?:_\d+)?\b`)

// lambdaLocalRe captures the numeric tail of a slot-derived local reference (var9, var9_1) so a
// lambda body's own locals can be lifted into a private namespace. It is applied ONLY to a fully
// rendered lambda arrow body, where every other `varN`-shaped token has already been resolved away:
// lambda parameters were renamed to `l0,l1,...`, captured variables to `\x00LCAP%d\x00` placeholders,
// and any nested lambda body already carries its own `lv<seq>_` names. What remains is exactly the
// lambda's own locals, which must not shadow the enclosing scope they are spliced into.
var lambdaLocalRe = regexp.MustCompile(`\bvar(\d+(?:_\d+)?)\b`)

// renameLambdaBodyLocals rewrites a rendered lambda body's own local references from the slot-derived
// `varN` form into a per-lambda `lv<seq>_N` namespace that the enclosing slot/parameter schemes never
// produce. This is the structural fix for "variable varN is already defined in method": an inlined
// lambda arrow body cannot legally declare a local that shadows an enclosing local/parameter or a
// captured variable (which resolves to the enclosing `varN`)..
func renameLambdaBodyLocals(body string, seq int) string {

	prefix := fmt.Sprintf("lv%d_", seq)
	return lambdaLocalRe.ReplaceAllString(body, prefix+"$1")
}

// lambdaParamsUsed reports whether any of the given lambda parameter names (l0,l1,...) appears as a
// word-bounded token in the rendered lambda body. The `lN` names are assigned exclusively to lambda
// parameters (DumpMethodWithInitialId) and the body's own locals were renamed to `lv<seq>_N`, so a
// word-boundary match is unambiguous. Used to decide whether the parameters can be rendered implicitly.
func lambdaParamsUsed(body string, names []string) bool {
	for _, n := range names {
		if utils.WordMatches(body, n) {
			return true
		}
	}
	return false
}

// The optional `(?:\s*\.\.\.)?` after the type recognizes a varargs parameter declaration
// (`int[]... var0`, `String... var1`). Without it the ellipsis broke the `Type varN` match, so a
// varargs parameter was treated as an UNDECLARED local and addMissingGeneratedLocalDecls injected a
// bogus `Object varN = null;` that shadowed the real parameter.
var generatedLocalDeclRe = regexp.MustCompile(`\b(?:boolean|byte|char|short|int|long|float|double|String|[A-Za-z_$][A-Za-z0-9_$.<>?,]*(?:\[\])*)(?:\s*\.\.\.)?\s+(var\d+(?:_\d+)?)\b`)
var mismatchedDoWhileIndexDeclRe = regexp.MustCompile(`int\s+(var\d+(?:_\d+)?)\s*=\s*0;\n(\s*)do\{\n(\s*)if \(\((var\d+)\) <`)

// monitorTempAssignRe matches a dead synthetic monitor temp left in the synchronized()
// argument position, e.g. `var2 = this.lock`, capturing the lock expression itself.
var monitorTempAssignRe = regexp.MustCompile(`^var\d+ = (.+)$`)

// methodReturnTypeByName builds (and caches) a same-class method-name -> rendered-return-type map.
// Constructors and void methods are skipped; a name overloaded with conflicting return types is
// dropped so the safety net never guesses wrong. The return types are read from the authoritative
// method descriptors, not by parsing rendered source.
func (c *ClassObjectDumper) methodReturnTypeByName() map[string]string {
	if c.methodReturnTypes != nil {
		return c.methodReturnTypes
	}
	m := map[string]string{}
	ambiguous := map[string]bool{}
	for _, info := range c.obj.Methods {
		name, err := c.obj.getUtf8(info.NameIndex)
		if err != nil || name == "<init>" || name == "<clinit>" {
			continue
		}
		descriptor, err := c.obj.getUtf8(info.DescriptorIndex)
		if err != nil {
			continue
		}
		mt, perr := types.ParseMethodDescriptor(descriptor)
		if perr != nil || mt == nil {
			continue
		}
		ret := mt.FunctionType().ReturnType.String(c.FuncCtx)
		if ret == "" || ret == "void" {
			continue
		}
		if existing, ok := m[name]; ok && existing != ret {
			ambiguous[name] = true
			continue
		}
		m[name] = ret
	}
	for name := range ambiguous {
		delete(m, name)
	}
	c.methodReturnTypes = m
	return m
}

func addMissingGeneratedLocalDecls(body, params, receiverType string, methodReturnTypes map[string]string, methodReturnType string, lexical ...map[string]bool) string {
	body = repairMismatchedDoWhileIndexDecls(body)

	declared := map[string]bool{}
	for _, names := range lexical {
		for name := range names {
			declared[name] = true
		}
	}
	for _, match := range generatedLocalDeclRe.FindAllStringSubmatch(params+"\n"+body, -1) {
		if len(match) > 1 {
			// `return varN;` / `throw varN;` match generatedLocalDeclRe's type-identifier alternative
			// (the keyword `return` looks like a type token) but are USES, not declarations. Counting
			// them as declarations masked a genuinely-undeclared local whose ONLY definition is an
			// embedded `(varN = expr)` in a condition. Skip keyword-led matches so such
			// a local is recognized as missing and gets a synthesized declaration below.
			if castEscapeTypeKeywords[castEscapeFirstToken(match[0])] {
				continue
			}
			declared[match[1]] = true
		}
	}
	// Every varN token in the rendered parameter list IS, by construction, a declared parameter
	// (the param list contains only `Type varN` pairs; a type's generic args never contain a `var<digits>`
	// token). Relying solely on generatedLocalDeclRe to spot them is brittle: its type prefix cannot match
	// a parameter whose final type token before the name is a wildcard (`Map<?, ?> var2` -> the token `?>`
	// has no leading identifier char) or otherwise carries spaces, so such a parameter looked UNDECLARED
	// and could be shadowed by a synthesized `Object varN = null;`. Mark all
	// parameter slot names declared directly so wildcard-typed parameters are never re-declared.
	for _, name := range generatedLocalRefRe.FindAllString(params, -1) {
		declared[name] = true
	}
	// generatedLocalDeclRe's type token forbids spaces, so a declaration whose type is a
	// multi-argument / wildcard generic (`Foo<K, V, ? extends Bar<K, V, ?>> var4 = ...`) is NOT
	// recognized: the run immediately before `var4` is `?>>`, which does not start with an identifier
	// char, and no earlier start can bridge the internal spaces. The local then looks undeclared and a
	// bogus `Object var4 = null;` is injected that duplicates the real declaration (javac "variable
	// var4 is already defined"). castEscapeDeclLineRe is the
	// space-tolerant, line-anchored declaration matcher used by the escaped-local hoister.
	// Scan each rendered line with it, skipping keyword-led forms like `return varN;`, so such
	// generic declarations are recognized. This is purely additive to `declared`: it can only SUPPRESS
	// a bogus phantom, never inject one.=1.

	for _, ln := range strings.Split(body, "\n") {
		m := castEscapeDeclLineRe.FindStringSubmatch(ln)
		if m == nil {
			continue
		}
		if castEscapeTypeKeywords[castEscapeFirstToken(m[2])] {
			continue
		}
		declared[m[3]] = true
	}

	missing := []string{}
	seen := map[string]bool{}
	for _, name := range generatedLocalVariableCandidates(body) {
		if declared[name] || seen[name] {
			continue
		}
		seen[name] = true
		missing = append(missing, name)
	}
	if len(missing) == 0 {
		return body
	}
	sort.Slice(missing, func(i, j int) bool {
		return missing[i] < missing[j]
	})
	lines := make([]string, 0, len(missing))
	for _, name := range missing {
		typ, zero := "Object", "null"
		if name == "var0" && receiverType != "" {
			typ, zero = receiverType, "this"
		} else if generatedLocalLooksInt(body, name) {
			typ, zero = "int", "0"
		} else if rt := inferGeneratedLocalRefType(body, params, name, methodReturnTypes); rt != "" {
			// A REFERENCE-typed local whose value only arrives through an embedded
			// assignment in a condition ((s = next(...)) != null); without a recovered type the
			// default `Object` makes every member access (s.length()) fail to recompile.
			typ, zero = rt, "null"
		} else if rt := returnedLocalDeclType(body, name, methodReturnType, true); rt != "" {
			// The local is RETURNED (`return varN;`) and the embedded-assign RHS type was not
			// recoverable textually (a cross-class call like DateUtils.parseLocalDateTime12 whose
			// return type no symbol-free scan can resolve). A returned value must be assignable to the
			// method return type, so declaring the local AS that type (initialized null) is always
			// legal and lets the condition's `(varN = expr)` still set it before the return.
			typ, zero = rt, "null"
		}
		lines = append(lines, fmt.Sprintf("\t%s %s = %s;\n", typ, name, zero))
	}
	return "\n" + strings.Join(lines, "") + strings.TrimPrefix(body, "\n")
}

func isWordByteDump(b byte) bool {
	return b == '_' || b == '$' || (b >= '0' && b <= '9') ||
		(b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// prevTokenIsControlKeyword reports whether the last whitespace-stripped token before a name use
// is a Java keyword that takes an EXPRESSION (not a type). Such uses (return x, throw x, if (x),
// while (x), switch (x), assert x, synchronized (x)) are READS of x, not declarations — even though
// the keyword ends in a word char that would otherwise be mistaken for a type token.
func prevTokenIsControlKeyword(lineBefore string) bool {
	tok := ""
	for i := len(lineBefore) - 1; i >= 0; i-- {
		c := lineBefore[i]
		if isWordByteDump(c) {
			tok = string(c) + tok
		} else {
			break
		}
	}
	switch tok {
	case "return", "throw", "if", "else", "while", "for", "do", "switch", "case",
		"break", "continue", "try", "catch", "finally", "synchronized", "assert", "new":
		return true
	}
	return false
}

// methodOrInitBlockStart reports whether ln opens a method/ctor body OR a static/instance
// initializer block (`static {` or a bare `{` at class-member indent). These are the brace-scoped
// regions that contain local variable declarations.
var methodOrInitBlockRe = regexp.MustCompile(`^\t+(?:public|protected|private|static|final|synchronized|abstract|native|default|[\w$<>\[\].,? ]+)\s+\w+\s*\([^;]*\)\s*(?:throws[^{]*)?\{`)

// applyLineBraces walks ln's braces starting from depth and returns the new depth plus whether
// depth hit 0 on a close (method/block ended on this line). Braces inside "strings", 'chars',
// and // comments are ignored so a reconstructed `new StringBuilder("{")` cannot swallow later
// methods.
func applyLineBraces(ln string, depth int) (int, bool) {

	inStr, inChar, escaped := false, false, false
	for i := 0; i < len(ln); i++ {
		c := ln[i]

		if escaped {
			escaped = false
			continue
		}
		if inStr {
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if inChar {
			if c == '\\' {
				escaped = true
			} else if c == '\'' {
				inChar = false
			}
			continue
		}
		if c == '/' && i+1 < len(ln) && ln[i+1] == '/' {
			break
		}
		if c == '"' {
			inStr = true
			continue
		}
		if c == '\'' {
			inChar = true
			continue
		}

		switch c {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return depth, true
			}
		}
	}
	return depth, false
}

// ctorOrMethodRe matches a constructor or method signature (ClassName/void + params + `{`, with
// optional modifiers), used when methodOrInitBlockRe (which requires a return-type token) misses
// constructors (which have no separate return type).
var ctorOrMethodRe = regexp.MustCompile(`^\t+(?:(?:public|protected|private)\s+)?\w[\w$]*(?:<[^>]*>)?\s*\([^;]*\)\s*(?:throws[^{]*)?\{`)

// isMethodOrInitBlockStart reports whether ln opens a method/ctor body OR a static/instance
// initializer block.
func isMethodOrInitBlockStart(ln string) bool {
	ln = leadingTabs(ln) + strings.TrimSpace(maskDeclarationAnnotations(ln))
	if methodOrInitBlockRe.MatchString(ln) {
		return true
	}
	trim := strings.TrimSpace(ln)
	// static initializer: `static {` (with any spacing).
	compact := strings.Join(strings.Fields(trim), "")
	if compact == "static{" {
		return true
	}
	// Constructor or void method without a separate return-type token: `<name>(...){`.
	if ctorOrMethodRe.MatchString(ln) {
		first := trim
		if sp := strings.IndexAny(first, " \t("); sp > 0 {
			first = first[:sp]
		}
		switch first {
		case "if", "while", "for", "switch", "catch", "synchronized", "try", "do", "else", "return":
			return false
		}
		return true
	}
	return false
}

// leadingTabs returns the leading tab run of ln (the indentation).
func leadingTabs(ln string) string {
	i := 0
	for i < len(ln) && ln[i] == '\t' {
		i++
	}
	return ln[:i]
}

func fixLambdaLoopCaptureWithStableBindings(body string, stable map[int]map[string]bool) string {

	lines := strings.Split(body, "\n")
	type methodRange struct{ start, end int }
	var methods []methodRange
	for i := 0; i < len(lines); {
		if !isMethodOrInitBlockStart(strings.TrimRight(lines[i], "\r")) {
			i++
			continue
		}
		depth, end := 0, len(lines)
		for k := i; k < len(lines); k++ {
			var closed bool
			depth, closed = applyLineBraces(lines[k], depth)
			if closed {
				end = k + 1
				break
			}
		}
		methods = append(methods, methodRange{i, end})
		i = end
	}
	// Bottom-up edits keep all unprocessed method coordinates valid.
	changed := false
	for mi := len(methods) - 1; mi >= 0; mi-- {
		mr := methods[mi]
		mlines := lines[mr.start:mr.end]
		type readEdit struct {
			lambdaCaptureRead
			name string
		}
		type insertion struct {
			line, sequence int
			text           string
		}
		var reads []readEdit
		var inserts []insertion
		sequence := 0
		scopeSequences := map[*lambdaCaptureScope]int{}
		scopeAliases := map[*lambdaCaptureScope]map[string]bool{}
		reserved := map[string]bool{}
		for _, line := range lambdaCaptureCodeLines(mlines) {
			for at := 0; at < len(line); {
				if !isWordByteDump(line[at]) {
					at++
					continue
				}
				start := at
				for at < len(line) && isWordByteDump(line[at]) {
					at++
				}
				reserved[line[start:at]] = true
			}
		}
		for _, binding := range lambdaCaptureBindings(mlines) {
			decl, lambda := binding.declaration, binding.lambda
			if stable[mr.start+lambda.open][decl.name] {
				continue
			}
			if lambda.end == 0 {
				continue // An incomplete block cannot prove a bounded capture.
			}
			insertAt := lambda.open
			open := mlines[lambda.open]
			if arrow := strings.Index(open, "->"); arrow >= 0 {
				depth := 0
				for _, c := range open[:arrow] {
					if c == '(' {
						depth++
					} else if c == ')' {
						depth--
					}
				}
				if depth >= 2 {
					if start := findEnclosingStmtStart(mlines, lambda.open, 0); start >= 0 {
						insertAt = start
					}
				}
			}
			if insertAt <= decl.line {
				continue // Never read a declaration before its initialization.
			}
			sequence++
			// Sibling lexical declarations may reuse a name. Number their
			// aliases in their own source scope, so two renders of the same
			// original lambda body remain structurally equal to javac. Alias
			// names must still avoid original identifiers and ancestor aliases.
			name := ""
			for {
				scopeSequences[decl.scope]++
				name = fmt.Sprintf("%s_f%d", decl.name, scopeSequences[decl.scope])
				collision := reserved[name]
				for visible := decl.scope; visible != nil && !collision; visible = visible.parent {
					collision = scopeAliases[visible][name]
				}
				if !collision {
					break
				}
			}
			if scopeAliases[decl.scope] == nil {
				scopeAliases[decl.scope] = map[string]bool{}
			}
			scopeAliases[decl.scope][name] = true
			inserts = append(inserts, insertion{line: insertAt, sequence: sequence,
				text: leadingTabs(mlines[insertAt]) + "final " + decl.typ + " " + name + " = " + decl.name + ";"})
			for _, read := range binding.reads {
				reads = append(reads, readEdit{lambdaCaptureRead: read, name: name})
			}
		}
		// Token offsets refer to the original text. Apply from the right so
		// each exact declaration-bound read remains at its recorded offset.
		sort.Slice(reads, func(i, j int) bool {
			if reads[i].line != reads[j].line {
				return reads[i].line > reads[j].line
			}
			return reads[i].start > reads[j].start
		})
		for _, edit := range reads {
			line := mr.start + edit.line
			ln := lines[line]
			lines[line] = ln[:edit.start] + edit.name + ln[edit.end:]
			changed = true
		}
		sort.Slice(inserts, func(i, j int) bool {
			if inserts[i].line != inserts[j].line {
				return inserts[i].line > inserts[j].line
			}
			return inserts[i].sequence > inserts[j].sequence
		})
		for _, edit := range inserts {
			at := mr.start + edit.line
			lines = append(lines[:at], append([]string{edit.text}, lines[at:]...)...)
			changed = true
		}
	}
	if !changed {
		return body
	}
	return strings.Join(lines, "\n")
}

// findEnclosingStmtStart scans backward from idx (within [methodStart, idx]) to find the first
// line of the statement containing idx: the nearest preceding line at a shallower-or-equal indent
// that immediately follows a statement boundary (`;`/`}`/`{` on the previous non-blank line).
// Returns -1 if not found.
func findEnclosingStmtStart(lines []string, idx, methodStart int) int {
	openIndent := leadingTabs(strings.TrimRight(lines[idx], "\r"))
	for k := idx; k >= methodStart; k-- {
		ln := strings.TrimRight(lines[k], "\r")
		if strings.TrimSpace(ln) == "" {
			continue
		}
		ind := leadingTabs(ln)
		if len(ind) > len(openIndent) {
			continue // deeper — still inside the statement
		}
		// At or shallower than openIndent. Check if the PREVIOUS non-blank line ended a statement.
		prev := -1
		for j := k - 1; j >= methodStart; j-- {
			if strings.TrimSpace(strings.TrimRight(lines[j], "\r")) == "" {
				continue
			}
			prev = j
			break
		}
		if prev < 0 {
			return k // start of method body
		}
		pt := strings.TrimRight(strings.TrimRight(lines[prev], "\r"), " \t")
		if len(pt) > 0 && (pt[len(pt)-1] == ';' || pt[len(pt)-1] == '{' || pt[len(pt)-1] == '}') {
			return k
		}
	}
	return -1
}

// lambdaLineIsStmtStart reports whether the lambda-open line at idx begins a fresh, simple
// statement: (a) the previous non-blank line ends in `;`, `{`, or `}` (a statement boundary), AND
// (b) the lambda-open line itself is a simple expression statement (NOT a `return` or assignment
// whose value is a larger expression containing the lambda). This avoids multi-line argument
// lambdas embedded in return/assignment expressions where inserting a copy breaks structure.
func lambdaLineIsStmtStart(lines []string, idx int) bool {
	openLn := strings.TrimRight(lines[idx], "\r")
	// Reject return-statements whose value is a chained/complex expression.
	trimOpen := strings.TrimSpace(openLn)
	if strings.HasPrefix(trimOpen, "return ") || strings.HasPrefix(trimOpen, "return(") {
		return false
	}
	// Reject continuation lines of a multi-line argument list: lines starting with `})`, `},`, or
	// `,` indicate the lambda is a later argument of a call spanning multiple lines. (The first
	// argument lambda is handled even if deeply nested — its copy inserts at the statement start.)
	if strings.HasPrefix(trimOpen, "})") || strings.HasPrefix(trimOpen, "},") ||
		strings.HasPrefix(trimOpen, "),") || strings.HasPrefix(trimOpen, ",(") {
		return false
	}
	for k := idx - 1; k >= 0; k-- {
		ln := strings.TrimRight(lines[k], "\r")
		if strings.TrimSpace(ln) == "" {
			continue
		}
		t := strings.TrimRight(ln, " \t")
		if len(t) == 0 {
			return true
		}
		c := t[len(t)-1]
		return c == ';' || c == '{' || c == '}'
	}
	return true // start of block
}

// removeUnreachableSwitchBreak removes a `break;` that immediately follows the closing `}` of a
// nested switch whose `default:` clause unconditionally terminates (throw/return). Such a break is
// unreachable (javac: "unreachable statement") and its presence can mask the real control flow,
// producing spurious downstream errors. The detection: a `break;` whose preceding non-blank line is
// a `}` at the same indent, where that `}` closes a switch block whose last label is `default:` with
// a throw/return body.=1.
func removeUnreachableSwitchBreak(body string) string {

	lines := strings.Split(body, "\n")
	breakRe := cachedCompatibilityRegexp(`^(\t+)break;\s*$`)
	var removeIdx []int
	for i := 0; i < len(lines); i++ {
		m := breakRe.FindStringSubmatch(strings.TrimRight(lines[i], "\r"))
		if m == nil {
			continue
		}
		indent := m[1]
		// Find the preceding non-blank line; it must be `indent}` (closing a block at this indent).
		prev := -1
		for j := i - 1; j >= 0; j-- {
			if strings.TrimSpace(strings.TrimRight(lines[j], "\r")) == "" {
				continue
			}
			prev = j
			break
		}
		if prev < 0 {
			continue
		}
		if strings.TrimRight(lines[prev], "\r") != indent+"}" {
			continue
		}
		// Scan backward from `prev` to verify the closed block is a switch whose last label before
		// the closing `}` is `default:` with a throw/return body. Walk the block (brace depth -1).
		depth := -1 // we start at the closing brace
		lastBodyTerm := ""
		for k := prev; k >= 0; k-- {
			ln := strings.TrimRight(lines[k], "\r")
			for b := len(ln) - 1; b >= 0; b-- {
				switch ln[b] {
				case '}':
					depth++
				case '{':
					depth--
				}
			}
			trim := strings.TrimSpace(ln)
			if depth <= 0 {
				// Inside the switch body (depth <= 0 relative to closing brace).
				if strings.HasPrefix(trim, "default:") {
					if lastBodyTerm == "throw" || lastBodyTerm == "return" {
						removeIdx = append(removeIdx, i)
					}
					break
				}
				if strings.HasPrefix(trim, "throw ") || strings.HasPrefix(trim, "return ") || trim == "return;" {
					lastBodyTerm = "throw"
					if strings.HasPrefix(trim, "return") {
						lastBodyTerm = "return"
					}
				}
				if strings.HasPrefix(trim, "switch ") || strings.HasPrefix(trim, "switch(") {
					break
				}
			}
		}
	}
	if len(removeIdx) == 0 {
		return body
	}
	out := lines[:0]
	ri := 0
	for i, ln := range lines {
		if ri < len(removeIdx) && i == removeIdx[ri] {
			ri++
			continue
		}
		out = append(out, ln)
	}
	return strings.Join(out, "\n")
}

var (
	throwTypeVarSignatureRe = regexp.MustCompile(`\)\s*throws\s+([A-Z]\w*)\s*\{`)
	throwTypeVarStatementRe = regexp.MustCompile(`^(\s*)throw\s+(\w+)\s*;\s*$`)
)

// fixThrowTypeVarCast restores an erased cast when a throw must satisfy `throws T`.
func fixThrowTypeVarCast(body string) string {

	lines := strings.Split(body, "\n")
	// Pattern: a method signature line containing `throws <TypeVar>` (a single bare identifier,
	// not a class name), followed by a body containing `throw <var>;` where <var> is a variable
	// of type Throwable (not already cast). We detect the method signature by the `throws T` clause
	// and scan the method body for `throw <var>;`. The regexps are package-level: compiling them
	// inside the per-line loop accounted for most of this pass's allocation on large classes.
	throwsTypeVarRe := throwTypeVarSignatureRe
	type edits struct {
		lineIdx int
		oldText string
		newText string
	}
	var pending []edits
	for i := 0; i < len(lines); i++ {
		ln := strings.TrimRight(lines[i], "\r")
		m := throwsTypeVarRe.FindStringSubmatch(ln)
		if m == nil {
			continue
		}
		typeVar := m[1]
		// Scan the method body for `throw <var>;` (not already cast).
		// The method body starts after the signature line and ends at the matching closing brace.
		depth := 1 // we're inside the method body (the `{` on the signature line opened it)
		for j := i + 1; j < len(lines) && depth > 0; j++ {
			jl := strings.TrimRight(lines[j], "\r")
			trimmed := strings.TrimSpace(jl)
			if trimmed == "" {
				continue
			}
			// Track brace depth.
			for _, ch := range trimmed {
				if ch == '{' {
					depth++
				} else if ch == '}' {
					depth--
				}
			}
			if depth <= 0 {
				break
			}
			// Match `throw <var>;` where <var> is a simple identifier (not already cast).
			tm := throwTypeVarStatementRe.FindStringSubmatch(jl)
			if tm == nil {
				continue
			}
			throwIndent := tm[1]
			varName := tm[2]
			// Only cast if the variable is not the type variable itself (throwing T is fine)
			// and the variable is likely a Throwable-typed parameter/local.
			if varName == typeVar {
				continue
			}
			// Check the variable's type: scan backward for its declaration or parameter.
			// If declared as `Throwable`, the cast is needed. For safety, only apply when the
			// method has a `Throwable` parameter (the typical typeErasure pattern).
			hasThrowableParam := strings.Contains(ln, "Throwable")
			if !hasThrowableParam {
				continue
			}
			pending = append(pending, edits{
				lineIdx: j,
				oldText: jl,
				newText: throwIndent + "throw (" + typeVar + ") " + varName + ";",
			})
		}
	}
	if len(pending) == 0 {
		return body
	}
	for k := len(pending) - 1; k >= 0; k-- {
		e := pending[k]
		lines[e.lineIdx] = e.newText
	}
	return strings.Join(lines, "\n")
}

// retypeForceErasedParam points a parameter JavaRef at java.lang.Object when its rendered
// signature type was force-erased away from the Signature-recovered type variable. The body
// then sees Object (so typeVarReturnCast emits `(V) var2` for $1.output).
func retypeForceErasedParam(val values.JavaValue, original types.JavaType, rendered string, funcCtx *class_context.ClassContext) {
	if funcCtx == nil || len(funcCtx.ForceParamEraseTypeVars) == 0 || val == nil || original == nil {
		return
	}
	if rendered == "" || rendered == original.String(funcCtx) {
		return
	}
	ref, ok := val.(*values.JavaRef)
	if !ok || ref == nil {
		return
	}
	ref.ResetVarType(types.NewJavaClass("java.lang.Object"))
}

// renderMethodParamType renders a method-parameter type, applying ForceParamEraseTypeVars to a
// BARE declared type variable so an override matches a superclass that standalone-erased the
// same name (AbstractMapBasedMultimap$1.output(K,V) -> output(Object,Object)). Parameterized
// types (`Ref<K,V>`) are left to the existing raw-erase path: force-erasing their type arguments
// would produce `Ref<Object,Object>` and clash with a raw super `Ref`.
func renderMethodParamType(t types.JavaType, funcCtx *class_context.ClassContext) string {
	if t == nil {
		return "java.lang.Object"
	}
	if funcCtx != nil {
		if _, isPt := types.AsParameterizedType(t); !isPt {
			if jc, ok := t.RawType().(*types.JavaClass); ok && jc != nil {
				if repl, ok := funcCtx.ForceParamEraseTypeVar(jc.Name); ok && repl != "" {
					return funcCtx.ShortTypeName(repl)
				}
			}
		}
	}
	return t.String(funcCtx)
}

func matchingCloseBrace(s string, openIdx int) int {
	if openIdx < 0 || openIdx >= len(s) || s[openIdx] != '{' {
		return -1
	}
	depth := 0
	for i := openIdx; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// dupCatchRethrowStmt returns the rethrow statement in a duplicate-Throwable
// finally catch: `throw x;`, `throw (Throwable) x;`, or `throw (Throwable) (x);`.
func dupCatchRethrowStmt(name, secondBody string) string {
	cands := []string{
		"throw " + name + ";",
		"throw (Throwable) " + name + ";",
		"throw (Throwable) (" + name + ");",
	}
	for _, c := range cands {
		if strings.Contains(secondBody, c) {
			return c
		}
	}
	return ""
}

// fixDupThrowableCatchFinally rewrites consecutive
//
//	catch(Throwable x){ UNIQUE; COMMON }
//	catch(Throwable x){ COMMON; throw x; }
//
// into catch(Throwable x){ UNIQUE } finally { COMMON }.
// =1.
func fixDupThrowableCatchFinally(body string) string {

	if !strings.Contains(body, "}catch(Throwable ") {
		return body
	}
	for i := 0; i < 8; i++ {
		next := rewriteOneDupThrowableCatch(body)
		if next == body {
			return body
		}
		body = next
	}
	return body
}

func rewriteOneDupThrowableCatch(body string) string {
	const head = "}catch(Throwable "
	from := 0
	for {
		rel := strings.Index(body[from:], head)
		if rel < 0 {
			return body
		}
		i := from + rel
		nameStart := i + len(head)
		nameEndRel := strings.Index(body[nameStart:], "){")
		if nameEndRel < 0 {
			return body
		}
		name := body[nameStart : nameStart+nameEndRel]
		if name == "" || strings.ContainsAny(name, " \t\n") {
			from = i + 1
			continue
		}
		firstBrace := nameStart + nameEndRel + 1
		firstClose := matchingCloseBrace(body, firstBrace)
		if firstClose < 0 {
			from = i + 1
			continue
		}
		after := body[firstClose+1:]
		ws := len(after) - len(strings.TrimLeft(after, " \t\n"))
		rest := after[ws:]
		if !strings.HasPrefix(rest, "catch(Throwable ") {
			from = i + 1
			continue
		}
		name2Start := len("catch(Throwable ")
		name2EndRel := strings.Index(rest[name2Start:], "){")
		if name2EndRel < 0 {
			from = i + 1
			continue
		}
		name2 := rest[name2Start : name2Start+name2EndRel]
		if name2 == "" || strings.ContainsAny(name2, " \t\n") {
			from = i + 1
			continue
		}
		secondHead := "catch(Throwable " + name2 + "){"
		secondBrace := firstClose + 1 + ws + len(secondHead) - 1
		secondClose := matchingCloseBrace(body, secondBrace)
		if secondClose < 0 {
			from = i + 1
			continue
		}
		firstBody := body[firstBrace+1 : firstClose]
		secondBody := body[secondBrace+1 : secondClose]
		throwStmt := dupCatchRethrowStmt(name2, secondBody)
		if throwStmt == "" {
			from = i + 1
			continue
		}
		common := strings.TrimSpace(strings.Replace(secondBody, throwStmt, "", 1))
		if common == "" {
			from = i + 1
			continue
		}
		firstTrim := strings.TrimSpace(firstBody)
		commonTrim := strings.TrimSpace(common)
		// Suffix is the common case (unlock/leave copied to the end of the first
		// catch). AbstractTransformFuture/AbstractCatchingFuture put `return;`
		// AFTER the copied finally statements, so also accept last-occurrence.
		idxCommon := strings.LastIndex(firstTrim, commonTrim)
		if idxCommon < 0 {
			// InterruptibleTask: the copied finally uses different local names, so
			// COMMON is not a substring. Two consecutive catch(Throwable x) is
			// always illegal; drop the second (the first already handles Throwable).
			// Do NOT drop when the first catch is a wrapping rethrow
			// (`throw new RuntimeException(t)`) — that is CatchMergeSeed's
			// unmerged shape (legacy option), not a finally reconstruct.
			if strings.Contains(firstBody, "throw new ") {
				from = i + 1
				continue
			}
			return body[:firstClose+1] + body[secondClose+1:]
		}
		unique := strings.TrimSpace(firstTrim[:idxCommon] + firstTrim[idxCommon+len(commonTrim):])
		indent := "\n\t\t\t"
		neu := "}catch(Throwable " + name + "){\n\t\t\t\t" + unique + "\n\t\t\t}finally{\n\t\t\t\t" + commonTrim + indent + "}"
		return body[:i] + neu + body[secondClose+1:]
	}
}

func readJavaIdent(s string) (string, bool, string) {
	if s == "" {
		return "", false, s
	}
	c := s[0]
	if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_' || c == '$') {
		return "", false, s
	}
	i := 1
	for i < len(s) {
		c = s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '$' {
			i++
			continue
		}
		break
	}
	return s[:i], true, s[i:]
}

// regexpSpaceByte reports whether c belongs to Go regexp's \s class.
func regexpSpaceByte(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\f', '\r':
		return true
	}
	return false
}

// castEscapeDeclLineRe matches a single rendered line that DECLARES a generated local
// (`<type> varN = ...` or `<type> varN;`), capturing the indent (1), the type expression (2), the
// slot name (3) and the `= rhs` / `;` tail (4). The type char class deliberately allows spaces,
// `<>?,` and `[]` so generic and array types (`Map<?, ?> var2`, `int[] var3`) are recognized; it
// excludes `()` and `=` so a cast/return/call line (`return (T) (var2);`, `this.items.add(var8);`)
// can never be mistaken for a declaration.
var castEscapeDeclLineRe = regexp.MustCompile(`^(\s*)([A-Za-z_$][A-Za-z0-9_$.<>?,\[\] ]*?)\s+(var\d+(?:_\d+)?)(\s*[=;].*)$`)

// castEscapeTypeKeywords are leading words that look like a type to castEscapeDeclLineRe but are not:
// `return varN;` / `throw varN;` etc. must be classified as USES, never declarations.
var castEscapeTypeKeywords = map[string]bool{
	"return": true, "throw": true, "new": true, "instanceof": true,
	"else": true, "assert": true, "case": true, "yield": true,
	"break": true, "continue": true,
}

var castEscapeScalarPrimitives = map[string]bool{
	"boolean": true, "byte": true, "char": true, "short": true,
	"int": true, "long": true, "float": true, "double": true,
}

func castEscapeFirstToken(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, " \t<.[("); i >= 0 {
		return s[:i]
	}
	return s
}

func castEscapeLastToken(s string) string {
	fields := strings.Fields(strings.TrimSpace(s))
	if len(fields) == 0 {
		return ""
	}
	return fields[len(fields)-1]
}

// castEscapePrecedingIdentType reports the simple/qualified type identifier that immediately precedes
// a `varN` occurrence when the text before it has the shape `... <identifier> ` (an identifier token
// followed by whitespace, i.e. a `Type varN` declaration: catch parameter, for-init, for-each, or a
// try-with-resources). It returns "" when the preceding run is not such an identifier - a binary
// operator (`a > varN`), an assignment (`= varN`), a comma/paren-delimited argument (`(varN`,
// `, varN`), a cast (`) varN`), or a keyword-led statement (`return varN`) - so genuine reads are
// never mistaken for declarations. A non-empty, non-keyword result marks the slot as carrying an
// unanchored declaration and disqualifies it from the same-type hoist.
func castEscapePrecedingIdentType(pre string) string {
	if pre == "" {
		return ""
	}
	if c := pre[len(pre)-1]; c != ' ' && c != '\t' {
		return ""
	}
	q := strings.TrimRight(pre, " \t")
	i := len(q)
	for i > 0 {
		c := q[i-1]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '$' || c == '.' {
			i--
			continue
		}
		break
	}
	tid := q[i:]
	if tid == "" || castEscapeTypeKeywords[castEscapeFirstToken(tid)] {
		return ""
	}
	return tid
}

// castEscapeClassifyUse classifies a single NON-declaration occurrence of a generated local by the
// text immediately around it: 1 = explicit cast (`(X)(name)`, `(X) (name)`, `(X)name` - the run just
// before name reduces to a closing `)`), 2 = bare assignment LHS (`name = ...`, preceded only by
// whitespace, a single `=`), 0 = anything else (member access `name.f`, index `name[i]`, an uncast
// argument/return, an arithmetic/relational operand) - i.e. a use for which an `Object` declaration
// would be unsound.
func castEscapeClassifyUse(pre, post string) int {
	q := strings.TrimRight(pre, " \t")
	if strings.HasSuffix(q, "(") {
		q = strings.TrimRight(q[:len(q)-1], " \t")
	}
	if strings.HasSuffix(q, ")") {
		return 1
	}
	if strings.TrimLeft(pre, " \t") == "" {
		t := strings.TrimLeft(post, " \t")
		if strings.HasPrefix(t, "=") && !strings.HasPrefix(t, "==") {
			return 2
		}
	}
	return 0
}

// hoistSameTypeEscapedLocals handles a JVM slot declared in nested scopes and read
// after the join. Distinct VarUids can render the same type in each declaration
// even though javac cannot resolve the post-join read.
//
// Hoist `T varN = null;` to method scope and turn each inner declaration into
// `varN = rhs`. The declarations share type `T`, the live ranges are disjoint,
// and each range is assigned before its first read.
//
// The pass requires identical reference types, no bare-assignment definition
// that could belong to a different live range, and a read at a shallower
// indentation than every declaration.
func hoistSameTypeEscapedLocals(body string) string {

	lines := strings.Split(body, "\n")
	declAt := make([]string, len(lines))
	for i, ln := range lines {
		m := castEscapeDeclLineRe.FindStringSubmatch(ln)
		if m == nil {
			continue
		}
		if castEscapeTypeKeywords[castEscapeFirstToken(m[2])] {
			continue
		}
		declAt[i] = m[3]
	}

	type rec struct {
		declDepths  []int
		readDepths  []int
		declType    string
		typeClash   bool
		bareAssign  bool
		foreignDecl bool
	}
	recs := map[string]*rec{}
	get := func(name string) *rec {
		r := recs[name]
		if r == nil {
			r = &rec{}
			recs[name] = r
		}
		return r
	}
	for i, ln := range lines {
		depth := len(ln) - len(strings.TrimLeft(ln, " \t"))
		for _, loc := range generatedLocalRefRe.FindAllStringIndex(ln, -1) {
			name := ln[loc[0]:loc[1]]
			r := get(name)
			if declAt[i] == name {
				tail := strings.TrimLeft(ln[loc[1]:], " \t")
				if strings.HasPrefix(tail, "=") || strings.HasPrefix(tail, ";") {
					typeTok := strings.TrimSpace(castEscapeDeclLineRe.FindStringSubmatch(ln)[2])
					if r.declType == "" {
						r.declType = typeTok
					} else if r.declType != typeTok {
						r.typeClash = true
					}
					r.declDepths = append(r.declDepths, depth)
					continue
				}
			}
			// A `<non-keyword-identifier> varN` shape is a DECLARATION that castEscapeDeclLineRe could
			// not anchor (a catch parameter `catch(EncoderException varN)`, a for-init `for(int varN`,
			// a for-each, or a try-with-resources). It declares a slot-sharing - usually
			// DIFFERENT-typed - variable, so hoisting our type T over it and injecting a top-level decl
			// would duplicate it ("variable varN is already defined", commons-codec StringEncoderComparator
			// catch(EncoderException var4)). Disqualify the name. Genuine reads (member access, indexing,
			// argument, return, arithmetic, cast) never have a non-keyword identifier immediately before
			// the name, so they are unaffected - that is the whole point of the same-type hoist.
			if tid := castEscapePrecedingIdentType(ln[:loc[0]]); tid != "" {
				r.foreignDecl = true
			}
			switch castEscapeClassifyUse(ln[:loc[0]], ln[loc[1]:]) {
			case 2:
				r.bareAssign = true
			default:
				r.readDepths = append(r.readDepths, depth)
			}
		}
	}

	fired := map[string]bool{}
	fireType := map[string]string{}
	for name, r := range recs {
		if r.typeClash || r.bareAssign || r.foreignDecl || len(r.declDepths) == 0 || len(r.readDepths) == 0 {
			continue
		}
		typeTok := r.declType
		if typeTok == "" || castEscapeTypeKeywords[castEscapeFirstToken(typeTok)] {
			continue
		}
		// Reference types only: a scalar primitive would need a typed zero and is handled elsewhere.
		if !strings.Contains(typeTok, "[") && castEscapeScalarPrimitives[castEscapeLastToken(typeTok)] {
			continue
		}
		minDecl := r.declDepths[0]
		for _, d := range r.declDepths[1:] {
			if d < minDecl {
				minDecl = d
			}
		}
		for _, d := range r.readDepths {
			if d < minDecl {
				fired[name] = true
				fireType[name] = typeTok
				break
			}
		}
	}
	if len(fired) == 0 {
		return body
	}

	out := make([]string, 0, len(lines)+len(fired))
	for i, ln := range lines {
		if name := declAt[i]; name != "" && fired[name] {
			m := castEscapeDeclLineRe.FindStringSubmatch(ln)
			if strings.HasPrefix(strings.TrimLeft(m[4], " \t"), "=") {
				out = append(out, m[1]+name+m[4])
			}
			// a bare `T varN;` is dropped: the injected `T varN = null;` carries the slot
			continue
		}
		out = append(out, ln)
	}

	names := make([]string, 0, len(fired))
	for n := range fired {
		names = append(names, n)
	}
	sort.Strings(names)
	insertIdx := 0
	for insertIdx < len(out) && strings.TrimSpace(out[insertIdx]) == "" {
		insertIdx++
	}
	indent := "\t"
	if insertIdx < len(out) {
		if t := strings.TrimSpace(out[insertIdx]); strings.HasPrefix(t, "super(") || strings.HasPrefix(t, "this(") {
			insertIdx++
		}
		if insertIdx < len(out) {
			indent = out[insertIdx][:len(out[insertIdx])-len(strings.TrimLeft(out[insertIdx], " \t"))]
		}
	}
	inject := make([]string, 0, len(names))
	for _, n := range names {
		inject = append(inject, indent+fireType[n]+" "+n+" = null;")
	}
	merged := make([]string, 0, len(out)+len(inject))
	merged = append(merged, out[:insertIdx]...)
	merged = append(merged, inject...)
	merged = append(merged, out[insertIdx:]...)
	return strings.Join(merged, "\n")
}

// repairMismatchedDoWhileIndexDecls repairs the narrow case where the decompiler mis-named the
// declaration of a do-while loop index: `int X = 0;\ndo{\n if ((Y) < ...` where the loop body
// actually iterates on Y, X is a stale name the rest of the body never uses, and Y has no other
// declaration. There the `int X = 0` is the index initializer wearing the wrong name, so renaming
// it to `int Y = 0` makes the source compile.
//
// It must NOT fire on a continued-variable tail loop, where the declaration immediately before the
// do-while is a DIFFERENT, legitimate local than the one the condition tests - e.g.
// `int j = 0; do { if (i < n) { ...; j++; } }` keeps incrementing the outer index `i` while a new
// `j` is initialized first. There Y (`i`/var1) is already declared above and X (`j`/var3) is used
// inside the loop body, so the old unconditional rewrite both dropped `j`'s declaration and aliased
// it onto the already-live `i`, producing a duplicate `int var1 = 0` plus a phantom hoisted
// `int var3 = 0` (Bug C). The two guards below skip exactly that shape: only a genuinely misnamed,
// otherwise-unused declaration of an otherwise-undeclared index is rewritten. Kill-switch:
// legacy option.
func repairMismatchedDoWhileIndexDecls(body string) string {

	return mismatchedDoWhileIndexDeclRe.ReplaceAllStringFunc(body, func(match string) string {
		parts := mismatchedDoWhileIndexDeclRe.FindStringSubmatch(match)
		if len(parts) != 5 || parts[1] == parts[4] {
			return match
		}
		declaredName, indexName := parts[1], parts[4]
		// The loop index Y must be otherwise undeclared: if it already has a declaration
		// (a continued outer index), renaming X to Y would duplicate/alias a live variable.
		if generatedLocalIsDeclared(body, indexName) {
			return match
		}
		// The declared name X must be a stale name used nowhere else: a single occurrence in
		// the whole body is the declaration itself. More than one means X is a real, separate
		// variable (e.g. `j` read/incremented inside the loop) that must keep its declaration.
		if generatedLocalOccurrences(body, declaredName) > 1 {
			return match
		}
		return fmt.Sprintf("int %s = 0;\n%sdo{\n%sif ((%s) <", indexName, parts[2], parts[3], indexName)
	})
}

// generatedLocalIsDeclared reports whether name has any `T name` declaration in body.
func generatedLocalIsDeclared(body, name string) bool {
	for _, match := range generatedLocalDeclRe.FindAllStringSubmatch(body, -1) {
		if len(match) > 1 && match[1] == name {
			return true
		}
	}
	return false
}

// generatedLocalOccurrences counts whole-token references to a generated local name in body.
func generatedLocalOccurrences(body, name string) int {
	return utils.WordCount(body, name)
}

// numericLiteralAt reports whether body at i starts a numeric literal after
// optional whitespace, an optional '(', and an optional '-'. It is the literal
// scan equivalent of `\s*\(?-?\d`.
func numericLiteralAt(body string, i int) bool {
	for i < len(body) && regexpSpaceByte(body[i]) {
		i++
	}
	if i < len(body) && body[i] == '(' {
		i++
	}
	if i < len(body) && body[i] == '-' {
		i++
	}
	return i < len(body) && body[i] >= '0' && body[i] <= '9'
}

// generatedLocalIntSignals checks the five regexp patterns that prove an int
// category: post/prefix increment-decrement, a bare relational or numeric
// equality comparison, and an array index. Scanning avoids compiling and
// caching five distinct regexps per generated-local name.
//
// A bare RELATIONAL comparison (`(v) < n`) is numeric-only in Java -> int
// category for any right operand. A bare EQUALITY comparison (`(v) == X` /
// `(v) != X`) is also valid for REFERENCES, so it only proves int when the
// right operand is a numeric literal (`(0)`, `-1`). A reference comparison such
// as `(v) != (HashMap.class)` or `(v) != (var2)` must NOT be read as int,
// since it may compare a class value with another reference.
func generatedLocalIntSignals(body, name string) bool {
	for _, loc := range utils.WordSpans(body, name, nil) {
		i := loc[1]
		for i < len(body) && regexpSpaceByte(body[i]) {
			i++
		}
		if strings.HasPrefix(body[i:], "++") || strings.HasPrefix(body[i:], "--") {
			return true
		}
		j := loc[0]
		for j > 0 && regexpSpaceByte(body[j-1]) {
			j--
		}
		if j >= 2 && (body[j-2:j] == "++" || body[j-2:j] == "--") {
			return true
		}
	}
	marker := "(" + name + ")"
	for offset := 0; offset < len(body); {
		rel := strings.Index(body[offset:], marker)
		if rel < 0 {
			break
		}
		start := offset + rel
		i := start + len(marker)
		for i < len(body) && regexpSpaceByte(body[i]) {
			i++
		}
		if i < len(body) {
			if body[i] == '<' || body[i] == '>' {
				return true
			}
			if i+1 < len(body) && body[i] == '=' && body[i+1] == '=' && numericLiteralAt(body, i+2) {
				return true
			}
			if i+1 < len(body) && body[i] == '!' && body[i+1] == '=' && numericLiteralAt(body, i+2) {
				return true
			}
		}
		offset = start + 1
	}
	for offset := 0; offset < len(body); {
		rel := strings.IndexByte(body[offset:], '[')
		if rel < 0 {
			break
		}
		start := offset + rel
		i := start + 1
		for i < len(body) && regexpSpaceByte(body[i]) {
			i++
		}
		if strings.HasPrefix(body[i:], name) {
			i += len(name)
			for i < len(body) && regexpSpaceByte(body[i]) {
				i++
			}
			if i < len(body) && body[i] == ']' {
				return true
			}
		}
		offset = start + 1
	}
	return false
}

func generatedLocalLooksInt(body, name string) bool {
	if generatedLocalIntSignals(body, name) {
		return true
	}
	// Embedded-assignment-in-condition form produced by the dup-collapse, e.g.
	// `(var4 = expr) == (0)` / `(var4 = expr) < (n)` (commons-codec Metaphone /
	// MatchRatingApproachEncoder, and the synthetic EmbeddedAssignDecl battery). Such a variable has
	// no ordinary `T v = ...` declaration, so the safety net must synthesize one; without these
	// signals it guessed `Object v = null`, which breaks the int store and any arithmetic read.
	//   - A RELATIONAL comparison (`< > <= >=`) is numeric-only in Java, so the embedded-assign
	//     target is int-category regardless of the right operand.
	//   - An EQUALITY comparison (`== !=`) is numeric ONLY when the right operand is a numeric
	//     literal (`(0)`, `-1`); it must NOT match a reference null-check like
	//     `(o = foo()) != null`, which legitimately compiles with the `Object o = null` default.
	//=1 restores the pre-fix (Object-defaulting) behavior.

	// The embedded-assign RHS must tolerate ONE level of parentheses so the ubiquitous
	// `while ((c = this.read()) != -1)` / `(c = in.read()) < n` idiom is recognised: the RHS is a
	// method call (`this.read()`), whose `()` a bare `[^()]*` cannot span, so it previously fell
	// through to `Object c = null`, which javac rejected as a comparison operand.
	// `[^()]*(?:\([^()]*\)[^()]*)*` matches a RHS with a single
	// call. The int-category guarantees are unchanged: a relational operator is numeric-only in
	// Java regardless of the RHS, and the equality form still requires a NUMERIC-LITERAL right
	// operand (`\(?-?\d`), so a reference null-check `(o = foo()) != null` is still NOT matched.
	quoted := regexp.QuoteMeta(name)
	rhs := `[^()]*(?:\([^()]*\)[^()]*)*`
	for _, pattern := range []string{
		`\(` + quoted + ` = ` + rhs + `\)\s*(?:<|>|<=|>=)`,
		`\(` + quoted + ` = ` + rhs + `\)\s*(?:==|!=)\s*\(?-?\d`,
	} {
		if cachedCompatibilityRegexp(pattern).MatchString(body) {
			return true
		}
	}

	return false
}

// embeddedAssignRHSRe / arrayLoadRHSRe / bareCallRHSRe / typedArrayDeclRe / methodReturnDeclRe back
// inferGeneratedLocalRefType. They are package-level so the regex compiles once.
var arrayLoadRHSRe = regexp.MustCompile(`^([A-Za-z_$][A-Za-z0-9_$]*)\[.+\]$`)
var bareCallRHSRe = regexp.MustCompile(`^([A-Za-z_$][A-Za-z0-9_$]*)\(.*\)$`)

// embeddedAssignRHS returns the right-hand side of the FIRST embedded assignment to name, i.e. the
// balanced expression X in `(name = X)`. It scans with explicit paren-depth tracking because the RHS
// itself may contain parentheses (a method call), which a regex cannot balance.
func embeddedAssignRHS(body, name string) (string, bool) {
	marker := "(" + name + " = "
	idx := strings.Index(body, marker)
	if idx < 0 {
		return "", false
	}
	start := idx + len(marker)
	depth := 1 // the '(' that opened the embedded-assignment group
	for i := start; i < len(body); i++ {
		switch body[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return strings.TrimSpace(body[start:i]), true
			}
		}
	}
	return "", false
}

// declaredArrayElementType returns the element type of an array local/param named arr by reading its
// `T[]... arr` declaration from text, or "" when none is found. For a multi-dimensional array it
// strips exactly one dimension (String[][] arr -> String[]).
func declaredArrayElementType(text, arr string) string {
	re := cachedCompatibilityRegexp(`\b([A-Za-z_$][A-Za-z0-9_$.<>?,]*)\s*((?:\[\s*\])+)\s+` + regexp.QuoteMeta(arr) + `\b`)
	m := re.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	base := m[1]
	dims := strings.Count(m[2], "[")
	if dims <= 1 {
		return base
	}
	return base + strings.Repeat("[]", dims-1)
}

// declaredMethodReturnType returns the declared return type of an in-class method named method by
// matching its `T method(params) {` definition in body, or "" when not found. The trailing `{`
// requirement distinguishes a method DEFINITION from a call site (`return method(...)` has no brace),
// and a leading `.` rules out an instance-call spelled `recv.method(`.
func declaredMethodReturnType(body, method string) string {
	re := cachedCompatibilityRegexp(`(?:^|[^.\w$])([A-Za-z_$][A-Za-z0-9_$.<>?,\[\]]*)\s+` + regexp.QuoteMeta(method) + `\s*\([^;{}]*\)\s*\{`)
	for _, m := range re.FindAllStringSubmatch(body, -1) {
		ret := m[1]
		switch ret {
		case "return", "new", "throw", "else", "instanceof", "case":
			continue
		}
		return ret
	}
	return ""
}

// inferGeneratedLocalRefType recovers the reference type of an undeclared local that only receives
// its value through an embedded assignment in a condition, e.g.
//
//	if ((var4 = next(a, b)) != null) { var4.length(); }     // -> next()'s return type
//	while ((var4 = arr[i]) != null) { ... }                 // -> arr's element type
//
// The dup-collapse drops the standalone `T var4 = ...` declaration, so the string-level safety net
// would default it to `Object` and every member access fails to recompile (`cannot find symbol`).
// The type is recovered using ONLY information already present in the rendered body (the array's own
// declaration / the in-class method's signature), so it needs no symbol table and stays self
// contained. Anything it cannot resolve confidently returns "" so the caller keeps the safe `Object`
// default - so this can only turn a non-compiling unit into a compiling one, never the reverse.
// =1 restores the pre-fix (Object-defaulting) behavior.
// returnedLocalDeclType returns the enclosing method's return type to declare an undeclared local
// `name` with, but ONLY when that local is RETURNED bare (`return name;`) and the return type is a
// usable reference type. Rationale: a returned value must be assignable to the method's declared
// return type (JLS 14.17), so an undeclared local whose value is computed in an embedded condition
// assignment and then returned can be declared with the
// return type initialized to null - the condition's `(name = expr)` assigns it before the return on
// every path that reaches the return. This is the textual last resort after the RHS-type scan
// (inferGeneratedLocalRefType) fails because the value comes from a cross-class call. Returns "" when
// the local is not returned, the return type is void/primitive, or the fix is disabled.
func returnedLocalDeclType(body, name, methodReturnType string, enabled bool) string {
	if !enabled || methodReturnType == "" || methodReturnType == "void" {
		return ""
	}
	if castEscapeScalarPrimitives[methodReturnType] {
		return ""
	}
	if !cachedCompatibilityRegexp(`\breturn\s+` + regexp.QuoteMeta(name) + `\b`).MatchString(body) {
		return ""
	}
	return methodReturnType
}

func inferGeneratedLocalRefType(body, params, name string, methodReturnTypes map[string]string) string {

	rhs, ok := embeddedAssignRHS(body, name)
	if !ok {
		return ""
	}
	// `recv.getClass()` always yields java.lang.Class; the raw `Class` type recompiles for every
	// use (Class comparisons, Class-typed arguments). This is the single most common reference
	// embedded-assign RHS whose type a textual scan can resolve without a symbol table.
	if strings.HasSuffix(rhs, ".getClass()") {
		return "Class"
	}
	if m := arrayLoadRHSRe.FindStringSubmatch(rhs); m != nil {
		return declaredArrayElementType(params+"\n"+body, m[1])
	}
	if m := bareCallRHSRe.FindStringSubmatch(rhs); m != nil {
		// Prefer the authoritative class method table; fall back to an in-body declaration scan
		// (covers methods rendered in the same unit that are not in the descriptor map).
		if methodReturnTypes != nil {
			if ret := methodReturnTypes[m[1]]; ret != "" {
				return ret
			}
		}
		return declaredMethodReturnType(body, m[1])
	}
	return ""
}

// canHoistFieldInitializer reports whether a `final`-field assignment found inside <init>/
// <clinit> may be lifted into a field initializer. A real field initializer cannot reference
// constructor parameters or local variables; the JVM models those as slot locals that the
// decompiler renders as varN. If the right-hand side mentions any such local, lifting it would
// emit illegal Java (e.g. `final String id = var1;` where var1 is a constructor parameter), so
// the assignment is kept in the constructor/static block instead. Erring toward NOT hoisting is
// always safe: `this.f = expr;` / `f = expr;` compiles whether or not it could have been an
// initializer.
func canHoistFieldInitializer(rhs string) bool {
	// Kill-switch: restore the legacy narrow `\bvar\d+\b` matcher (the `_M` hole) so the
	// renamed-local mis-hoist reproduces for the load-bearing test.

	return !localSlotRefRe.MatchString(rhs)
}

// An instance initializer executes just after super and before the constructor
// body. Only literal writes in its initial straight-line prefix can move there
// without evaluating a later call/branch earlier, or exposing a new field value
// to an earlier callback. Retain all other assignments at their JVM position.
func inertConstructorFieldPrefix(body []statements.Statement, owner string) map[*statements.AssignStatement]bool {
	result := map[*statements.AssignStatement]bool{}
	for i, st := range body {
		if middle, ok := st.(*statements.MiddleStatement); ok && (middle.Flag == "start" || middle.Flag == "end") {
			continue
		}
		if expression, ok := st.(*statements.ExpressionStatement); ok && i == 0 {
			if call, ok := values.UnpackSoltValue(expression.Expression).(*values.FunctionCallExpression); ok && call.IsSpecialInvoke && call.FunctionName == "<init>" && strings.ReplaceAll(call.ClassName, ".", "/") != strings.ReplaceAll(owner, ".", "/") {
				continue
			}
		}
		assign, ok := st.(*statements.AssignStatement)
		if !ok || assign.ArrayMember != nil || assign.JavaValue == nil {
			break
		}
		field, ok := assign.LeftValue.(*values.RefMember)
		if !ok {
			break
		}
		receiver, ok := values.UnpackSoltValue(field.Object).(*values.JavaRef)
		if !ok || !receiver.IsThis {
			break
		}
		value := values.UnpackSoltValue(assign.JavaValue)
		if value != values.JavaNull {
			if _, ok := value.(*values.JavaLiteral); !ok {
				break
			}
		}
		result[assign] = true
	}
	return result
}

func canHoistFieldValueInitializer(value values.JavaValue, rhs string) bool {
	if canHoistFieldInitializer(rhs) {
		return true
	}
	if cv, ok := values.UnpackSoltValue(value).(*values.CustomValue); ok && cv.Flag == "lambda" && cv.NoOuterCapture {
		return true
	}
	return false
}

// EnableFieldInitHoistGuard gates the safety guard that prevents a constructor/<clinit> field
// assignment from being wrongly lifted into a field initializer. Set to false to restore the
// legacy (over-eager) hoisting behavior for debugging/regression bisection.
var EnableFieldInitHoistGuard = true

// EnableCrossConstructorHoistGuard gates ONLY the class-wide (cross-constructor) half of the hoist
// guard: a blank final assigned exactly once per constructor body but in several overloaded
// constructors must still not be hoisted. Set to false to drop just this cross-constructor check
// (keeping the per-body guard) for debugging/regression bisection; the BlankFinalMultiCtor battery
// regresses when it is off, proving the check is load-bearing.
var EnableCrossConstructorHoistGuard = true

// crossCtorStoreOK reports whether the class-wide store count permits hoisting field name. When the
// cross-constructor guard is disabled it is a no-op (always true), isolating its effect.
func crossCtorStoreOK(totals map[string]int, name string) bool {
	if !EnableCrossConstructorHoistGuard {
		return true
	}
	return totals[name] <= 1
}

// rhsReadsInstanceField reports whether a candidate field-initializer right-hand side reads
// another instance field via `this.`. A real field initializer may reference earlier-declared
// fields, but the decompiler cannot prove the referenced field already holds its final value at
// initializer time (a blank final assigned later in the constructor still reads its default 0
// here). Lifting such an assignment silently changes the value, so we keep it in the constructor
// body where the referenced field is already assigned — always safe and value-preserving.
func rhsReadsInstanceField(rhs string) bool {
	return strings.Contains(rhs, "this.")
}

// countConstructorFieldAssignments walks a constructor (<init>) or static-initializer (<clinit>)
// body, recursing into every nested block, and counts how many times each field is assigned:
// instance fields via `this.f` and same-class static fields via `Class.f`. A genuine field
// initializer is assigned exactly once (javac copies it into the constructor prologue); a blank
// final assigned across multiple conditional branches is assigned 2+ times. Only a single
// assignment may be lifted into a field initializer — otherwise the remaining branch assignments
// stay in the body and javac rejects the now double-assigned final ("cannot assign a value to
// final variable").
func countConstructorFieldAssignments(stmts []statements.Statement, className string) map[string]int {
	counts := map[string]int{}
	tally := func(st *statements.AssignStatement) {
		if st.LeftValue == nil {
			return
		}
		switch lv := st.LeftValue.(type) {
		case *values.RefMember:
			if ref, ok := core.UnpackSoltValue(lv.Object).(*values.JavaRef); ok && ref.IsThis {
				counts[lv.Member]++
			}
		case *values.JavaClassMember:
			if lv.Name == className {
				counts[lv.Member]++
			}
		}
	}
	var walk func(list []statements.Statement)
	walkOne := func(st statements.Statement) {
		if st != nil {
			walk([]statements.Statement{st})
		}
	}
	walk = func(list []statements.Statement) {
		for _, st := range list {
			switch s := st.(type) {
			case *statements.AssignStatement:
				tally(s)
			case *statements.IfStatement:
				walk(s.IfBody)
				walk(s.ElseBody)
			case *statements.ForStatement:
				walkOne(s.InitVar)
				walk(s.SubStatements)
				walkOne(s.EndExp)
			case *statements.WhileStatement:
				walk(s.Body)
			case *statements.DoWhileStatement:
				walk(s.Body)
			case *statements.TryCatchStatement:
				walk(s.TryBody)
				for _, b := range s.CatchBodies {
					walk(b)
				}
			case *statements.SwitchStatement:
				for _, c := range s.Cases {
					walk(c.Body)
				}
			case *statements.SynchronizedStatement:
				walk(s.Body)
			}
		}
	}
	walk(stmts)
	return counts
}

// constructorFieldStoreTotals returns, per field name, how many putfield/putstatic targets it has
// across EVERY <init> and <clinit> body of this class. The result is computed once via a read-only
// opcode pre-scan (core.Decompiler.CountFieldStores) and cached on the dumper.
//
// This complements the per-body countConstructorFieldAssignments: a blank-final field may be
// assigned exactly once in each of two overloaded constructors (per-body count == 1 in both), yet
// hoisting it into a field initializer is still illegal, because every constructor would then carry
// both the initializer copy and its own assignment, double-assigning a final field. Only a field
// assigned in a single place across the whole class is safe to hoist, so callers gate hoisting on
// this total being <= 1.
//
// The scan is best-effort: if a constructor body fails to parse, its counts are simply skipped, so
// the totals never over-report (they can only under-report), and an under-report degrades to the
// pre-existing per-body guard rather than to an incorrect hoist.
func (c *ClassObjectDumper) constructorFieldStoreTotals() map[string]int {
	if c.fieldStoreTotals != nil {
		return c.fieldStoreTotals
	}
	totals := map[string]int{}
	c.fieldStoreTotals = totals
	if c.obj == nil {
		return totals
	}
	for _, info := range c.obj.Methods {
		name, err := c.obj.getUtf8(info.NameIndex)
		if err != nil || (name != "<init>" && name != "<clinit>") {
			continue
		}
		var codeAttr *CodeAttribute
		for _, attribute := range info.Attributes {
			if ca, ok := attribute.(*CodeAttribute); ok {
				codeAttr = ca
				break
			}
		}
		if codeAttr == nil {
			continue
		}
		func() {
			defer func() { recover() }()
			parser := core.NewDecompiler(codeAttr.Code, func(id int) values.JavaValue {
				return GetValueFromCP(c.ConstantPool, id)
			})
			counts, err := parser.CountFieldStores()
			if err != nil {
				return
			}
			for k, v := range counts {
				totals[k] += v
			}
		}()
	}
	return totals
}

// Annotation elements require constant expressions. Preserve IEEE values and
// primitive width without six-decimal rounding or names that a lexical type
// declaration can shadow. Floating division is a Java constant expression.
func annotationFloatingLiteral(value float64, bits int) string {
	if bits == 32 {
		return javaliteral.Float32(float32(value))
	}
	return javaliteral.Float64(value)
}

func javaFloatLiteral(value float32) string  { return javaliteral.Float32(value) }
func javaDoubleLiteral(value float64) string { return javaliteral.Float64(value) }

// DecompileStubMarker tags a method body that could not be decompiled and was replaced by a
// throwing stub (graceful degradation). Tooling such as the jdsc self-check can scan decompiled
// output for this marker to detect partial results and keep surfacing method-level bugs.
const DecompileStubMarker = "yak-decompiler:"

// malformedTryNoCatchMarker is an internal sentinel emitted when a TryCatchStatement ends up with
// no catch (or finally) handler. That is always a structuring failure -- e.g. a value-producing
// ternary inside the try region confuses the CFG and the catch handler is mis-attributed, leaking
// broken Java like `Exception v = Exception;` that the syntax parser still accepts. Detecting
// the marker degrades the whole method to an honest stub instead of emitting silently-wrong code.
// It never survives into final output because the offending method is re-rendered as a stub.
const malformedTryNoCatchMarker = "yak-decompiler-internal: try without catch handler"

func canFlattenNoCatchTry(body string, malformed bool, state *class_context.SourceRenderState) bool {
	body = strings.TrimSpace(body)
	if body == "" {
		return false
	}
	if malformed || state != nil && (state.IncompleteValue || state.MalformedTry) ||
		hasExceptionSentinel(body) {
		return false
	}
	return true
}

// safeDumpMethod wraps DumpMethod with panic recovery and tab-state restoration so a
// single broken method cannot abort the whole class. DumpMethod uses a non-deferred
// Tab()/UnTab() pair, which leaves the indentation stack unbalanced if it panics midway;
// we rewind it here.
func (c *ClassObjectDumper) safeDumpMethod(name, descriptor string) (res *dumpedMethods, err error) {
	return c.safeDumpMethodMember(nil, name, descriptor)
}

func (c *ClassObjectDumper) safeDumpMethodMember(method *MemberInfo, name, descriptor string) (res *dumpedMethods, err error) {
	tabSaved := c.deepStack.Len()
	defer func() {
		if rec := recover(); rec != nil {
			if os.Getenv("DEC_PANIC_STACK") != "" {
				err = utils.Errorf("panic: %v\n%s", rec, debug.Stack())
			} else {
				err = utils.Errorf("panic: %v", rec)
			}
		}
		for c.deepStack.Len() > tabSaved {
			c.deepStack.Pop()
		}
	}()
	if method == nil {
		return c.DumpMethod(name, descriptor)
	}
	return c.dumpMethodMemberWithSourceRequest(method, name, descriptor, utils2.NewRootVariableId(), nil, methodSourceRequest{role: methodSourceDeclaration})
}

// aggressiveRedumpMethod re-decompiles a SINGLE method in aggressive mode. It is the gated retry at
// the heart of the longtail strategy: it is only ever called after the conservative dump already
// failed/degraded for this method, so methods that decompile cleanly never reach it (zero regression
// by construction). It toggles the per-dumper aggressive flag for the duration, evicts the method's
// cache entry so the re-dump actually re-runs, and returns the fresh result only if it is "clean"
// (no error, no leaked internal placeholder / malformed-try marker). On any failure it restores the
// pre-retry cache entry and returns nil, so the caller falls back to its normal stub degradation.
//
// A method is retried at most once (aggressiveRetried guard): it may reach both degradation points
// (DumpMethods and degradeInvalidMethods), but the aggressive path is deterministic so repeating it
// would only waste work and produce the same outcome.
func (c *ClassObjectDumper) aggressiveRedumpMethod(name, descriptor string) *dumpedMethods {
	traitId := fmt.Sprintf("name:%s,desc:%s", name, descriptor)
	if c.aggressiveRetried[traitId] {
		return nil
	}
	c.aggressiveRetried[traitId] = true

	rollback := c.snapshotRetryState()
	committed := false
	defer func() {
		if !committed {
			rollback()
		}
	}()
	savedAggressive := c.aggressive
	c.aggressive = true
	delete(c.dumpedMethodsSet, traitId)
	defer func() { c.aggressive = savedAggressive }()

	res, err := c.safeDumpMethod(name, descriptor)
	applyLeakedExceptionSentinel(res)
	clean := err == nil && res != nil &&
		!res.incompleteValue && !res.malformedTry && !res.isStub &&
		// A leaked `varN = Exception;` caught-throwable sentinel is broken Java ("cannot find symbol");
		// reject it so the method keeps its honest stub instead of adopting silently-broken output.

		!hasExceptionSentinel(res.code) &&
		// Reject results that are syntactically valid but reference a local before its declaration
		// (a slot-reuse renaming bug). Adopting such a result would replace an honest stub with
		// silently-wrong code; keeping the stub upholds the never-emit-broken-code contract until the
		// underlying data-flow bug is fixed.
		!usesLocalBeforeDeclaration(res.code) &&
		// Reject results containing an empty `{ }` block: in aggressive structuring this is the
		// fingerprint of a dropped statement (the assert-ternary idiom collapsing into an empty if
		// body with a leaked unconditional throw). Such output is valid Java but semantically wrong.
		!containsEmptyControlBlock(res.bodyCode)
	if !clean {
		return nil
	}
	committed = true
	return res
}

// reconstructedPatternMethod builds a declaration shell for a method whose body
// is supplied by T21. It reuses the stub signature builder, but removes the stub
// ledger/diagnostic entries because the emitted body is complete source.
func (c *ClassObjectDumper) reconstructedPatternMethod(method *MemberInfo, name, descriptor, body string) *dumpedMethods {
	stub := c.dumpStubMethod(method, name, descriptor, "pattern switch reconstructed")
	if stub == nil {
		return nil
	}
	methodKey := name + descriptor
	if c.report != nil {
		keptStubs := c.report.StubMethods[:0]
		for _, entry := range c.report.StubMethods {
			if entry != methodKey {
				keptStubs = append(keptStubs, entry)
			}
		}
		c.report.StubMethods = keptStubs
		keptDiagnostics := c.report.Diagnostics[:0]
		for _, diagnostic := range c.report.Diagnostics {
			if diagnostic.Code == "method_stub" && diagnostic.Method == methodKey {
				continue
			}
			keptDiagnostics = append(keptDiagnostics, diagnostic)
		}
		c.report.Diagnostics = keptDiagnostics
		if len(c.report.StubMethods) == 0 {
			c.sourceDegraded = false
		}
	}
	stub.code = replaceMethodBody(stub.code, body)
	stub.bodyCode = body
	stub.isStub = false
	stub.incompleteValue = false
	stub.malformedTry = false
	stub.member = method
	stub.descriptor = descriptor
	return stub
}

// dumpStubMethod builds a syntactically-valid placeholder for a method whose body could
// not be decompiled. It reconstructs the signature purely from the access flags and the
// method descriptor (independent of the bytecode), so a single un-decompilable method
// degrades gracefully instead of failing the entire class. Returns nil when even the
// signature cannot be derived, in which case the caller should drop the method.
func (c *ClassObjectDumper) dumpStubMethod(method *MemberInfo, name, descriptor, reason string) (stub *dumpedMethods) {
	c.sourceDegraded = true
	if c.report != nil {
		c.report.StubMethods = append(c.report.StubMethods, name+descriptor)
		c.appendDiagnostic(DecompileDiagnostic{Code: "method_stub", Method: name + descriptor, Message: reason})
	}
	defer func() {
		if rec := recover(); rec != nil {
			stub = nil
		}
	}()
	methodType, perr := types.ParseMethodDescriptor(descriptor)
	if perr != nil || methodType == nil || methodType.FunctionType() == nil {
		return nil
	}
	ft := methodType.FunctionType()
	funcCtx := c.FuncCtx
	funcCtx.IsStatic = method.AccessFlags&StaticFlag == StaticFlag
	accessFlagsVerbose, accessFlags := getMethodAccessFlagsVerbose(method.AccessFlags)
	if name == "<init>" || name == "<clinit>" {
		accessFlags = dropSourceModifier(accessFlags, "strictfp")
	}
	isVarArgs := slices.Contains(accessFlagsVerbose, "varargs")
	isAbstract := slices.Contains(accessFlagsVerbose, "abstract") || slices.Contains(accessFlagsVerbose, "native")
	isInterface := slices.Contains(c.obj.AccessFlagsVerbose, "interface")

	// Prefer the generic Signature attribute's parameter/return types over the erased descriptor: a stub
	// built from the raw descriptor loses `<...>`, which can break OVERLOAD SPECIFICITY at the stub's call
	// sites. Use the Signature when it starts with '(' and its parameter count
	// matches the descriptor. The stub can reference class-scope type variables.
	paramTypesForRender := ft.ParamTypes
	returnTypeForRender := ft.ReturnType

	for _, attr := range method.Attributes {
		sigAttr, ok := attr.(*SignatureAttribute)
		if !ok {
			continue
		}
		if sigStr, err := c.obj.getUtf8(sigAttr.SignatureIndex); err == nil && strings.HasPrefix(sigStr, "(") {
			if _, sigParams, sigRet := types.ParseMethodSignatureFull(sigStr, funcCtx); sigRet != nil && len(sigParams) == len(ft.ParamTypes) {
				allNonNil := true
				for _, sp := range sigParams {
					if sp == nil {
						allNonNil = false
						break
					}
				}
				if allNonNil {
					paramTypesForRender = sigParams
					returnTypeForRender = sigRet
				}
			}
		}
		break
	}

	paramList := []string{}
	for idx, pt := range paramTypesForRender {
		if isVarArgs && idx == len(paramTypesForRender)-1 && pt.IsArray() {
			paramList = append(paramList, fmt.Sprintf("%s... var%d", pt.ElementType().String(funcCtx), idx))
		} else {
			paramList = append(paramList, fmt.Sprintf("%s var%d", pt.String(funcCtx), idx))
		}
	}
	paramsStr := strings.Join(paramList, ", ")

	// sanitize the failure reason so it can live inside a block comment on one line
	reason = strings.ReplaceAll(reason, "*/", "* /")
	reason = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(reason)
	if len(reason) > 160 {
		reason = reason[:160]
	}

	prefix := ""
	if accessFlags != "" {
		prefix = accessFlags + " "
	}
	// A non-abstract, non-static, non-private interface method is a default method.
	if isInterface && !isAbstract && name != "<clinit>" && !strings.Contains(prefix, "static") && !strings.Contains(prefix, "private") {
		prefix += "default "
	}
	throwBody := fmt.Sprintf(" { throw new RuntimeException(%s); /* %s %s */ }",
		strconv.Quote(DecompileStubMarker+" undecompilable method body"), DecompileStubMarker, reason)

	var src string
	switch name {
	case "<clinit>":
		src = fmt.Sprintf("static { /* %s undecompilable <clinit>: %s */ }", DecompileStubMarker, reason)
	case "<init>":
		src = fmt.Sprintf("%s%s(%s)%s", prefix, c.GetConstructorMethodName(), paramsStr, throwBody)
	default:
		safeName := class_context.SafeIdentifier(name)
		if isAbstract {
			src = fmt.Sprintf("%s%s %s(%s);", prefix, returnTypeForRender.String(funcCtx), safeName, paramsStr)
		} else {
			src = fmt.Sprintf("%s%s %s(%s)%s", prefix, returnTypeForRender.String(funcCtx), safeName, paramsStr, throwBody)
		}
	}
	return &dumpedMethods{methodName: name, code: src, bodyCode: "stub", isStub: true}
}

// isGenuineEnum reports whether this class is a real `enum` declaration (ACC_ENUM and a
// direct java.lang.Enum supertype), as opposed to a synthetic enum-constant subclass.
func (c *ClassObjectDumper) isGenuineEnum() bool {
	if c.renderEnumAsClass {
		return false
	}
	if !slices.Contains(c.obj.AccessFlagsVerbose, "enum") {
		return false
	}
	sup := strings.Replace(c.obj.GetSupperClassName(), "/", ".", -1)
	return sup == "java.lang.Enum"
}

// Enum constructor erasure needs the original typed forwarding packet: exactly
// one unused trailing reference parameter, ordered argument loads, and a call
// to the unique private constructor with the same throws contract. A numeric
// class name cannot prove any of these properties. Regeneration of the complete
// lexical family and its binary identities is checked separately on publication.
func (c *ClassObjectDumper) syntheticEnumConstructorBridges() map[string]*nativeConstructorAccessBridge {
	if !c.isGenuineEnum() {
		return nil
	}
	return c.originalNativeConstructorAccessBridges()
}

// methodParamFieldDescriptors splits a method descriptor's parameter list into raw JVM field
// descriptors (e.g. "(Ljava/lang/String;I[B)V" -> ["Ljava/lang/String;", "I", "[B"]).
func methodParamFieldDescriptors(descriptor string) []string {
	open := strings.IndexByte(descriptor, '(')
	closeIdx := strings.IndexByte(descriptor, ')')
	if open < 0 || closeIdx < 0 || closeIdx < open {
		return nil
	}
	params := descriptor[open+1 : closeIdx]
	var out []string
	for i := 0; i < len(params); {
		start := i
		for i < len(params) && params[i] == '[' {
			i++
		}
		if i >= len(params) {
			break
		}
		if params[i] == 'L' {
			semi := strings.IndexByte(params[i:], ';')
			if semi < 0 {
				break
			}
			i += semi + 1
		} else {
			i++
		}
		out = append(out, params[start:i])
	}
	return out
}

// enumConstantArgs derives the explicit constructor arguments for an enum constant from the
// `new <EnumType>(name, ordinal, args...)` expression captured in <clinit>. The first two
// arguments are the synthetic name/ordinal javac injects; the remainder are the source-level
// arguments (e.g. PLANET(mass, radius)). Returns "" for a plain constant with no extra args.
func (c *ClassObjectDumper) enumConstantArgs(name string) string {
	raw := strings.TrimSpace(c.fieldDefaultValue[name])
	if !strings.HasPrefix(raw, "new ") || !strings.HasSuffix(raw, ")") {
		return ""
	}
	open := strings.Index(raw, "(")
	if open < 0 {
		return ""
	}
	parts := splitTopLevelArgs(raw[open+1 : len(raw)-1])
	if len(parts) <= 2 {
		return ""
	}
	return strings.Join(parts[2:], ", ")
}

// splitTopLevelArgs splits a comma-separated argument list, ignoring commas nested inside
// (), [], {} or string/char literals.
func splitTopLevelArgs(s string) []string {
	var parts []string
	depth := 0
	start := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if ch == '\\' {
				i++
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	if tail := strings.TrimSpace(s[start:]); tail != "" || len(parts) > 0 {
		parts = append(parts, tail)
	}
	return parts
}

// isSyntheticAccessBridgeCtor reports whether a method is the synthetic access-bridge constructor
// javac emits (pre-nestmates) so an enclosing class can reach a nested class's PRIVATE constructor: an
// ACC_SYNTHETIC `<init>` whose LAST parameter is a synthetic anonymous marker class (binary name
// Outer$N, N all digits). A source-declared constructor can never have an anonymous-class parameter
// type, so this shape is unambiguous.
func leadingTypeParamHeader(sig string) string {
	if !strings.HasPrefix(sig, "<") {
		return ""
	}
	depth := 0
	for i := 0; i < len(sig); i++ {
		switch sig[i] {
		case '<':
			depth++
		case '>':
			depth--
			if depth == 0 {
				return sig[:i+1]
			}
		}
	}
	return ""
}

func (c *ClassObjectDumper) isSyntheticAccessBridgeCtor(descriptor string, accessFlags uint16) bool {
	if !isSyntheticMethod(accessFlags) {
		return false
	}
	mt, err := types.ParseMethodDescriptor(descriptor)
	if err != nil || mt == nil || mt.FunctionType() == nil {
		return false
	}
	pts := mt.FunctionType().ParamTypes
	if len(pts) == 0 {
		return false
	}
	cls, ok := pts[len(pts)-1].RawType().(*types.JavaClass)
	if !ok {
		return false
	}
	name := cls.Name
	if i := strings.LastIndexAny(name, "./"); i >= 0 {
		name = name[i+1:]
	}
	d := strings.LastIndexByte(name, '$')
	if d < 0 || d == len(name)-1 {
		return false
	}
	for _, r := range name[d+1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// hasOuterThisField reports whether the class carries a synthetic enclosing-instance field `this$0`,
// which javac emits for every non-static inner (member/local/anonymous) class. Its presence identifies
// a class whose constructor's synthetic FIRST parameter is the outer instance -- and whose generic
// Signature attribute OMITS that leading parameter, so the Signature param list aligns to the TRAILING
// descriptor parameters. Used to safely lift generic constructor param types onto the erased descriptor.
func (c *ClassObjectDumper) hasOuterThisField() bool {
	for _, f := range c.obj.Fields {
		if n, err := c.obj.getUtf8(f.NameIndex); err == nil && n == "this$0" {
			return true
		}
	}
	return false
}

// reTypeSyntheticBridgeCtorParams replaces a synthetic access-bridge constructor's erased parameter
// types with the GENERIC parameter types of the private target constructor it forwards to. The bridge
// (last param is an anonymous marker class) carries no Signature attribute; its non-marker parameters
// therefore render as their erased descriptor types. We locate the unique non-synthetic `<init>` whose
// erased parameter list equals the bridge's leading (marker-stripped) parameters, parse its Signature
// attribute, and adopt those generic types in-place on ft.ParamTypes. The marker parameter is left
// untouched. No-op when no matching target or signature is found (output then stays as before).
func (c *ClassObjectDumper) reTypeSyntheticBridgeCtorParams(bridgeDesc string, ft *types.JavaFuncType) {
	if ft == nil {
		return
	}
	bridgeParams := methodParamFieldDescriptors(bridgeDesc)
	targetArity := len(bridgeParams) - 1 // drop the trailing synthetic marker parameter
	if targetArity <= 0 {
		return
	}
	prefix := bridgeParams[:targetArity]
	for _, m := range c.obj.Methods {
		if isSyntheticMethod(m.AccessFlags) {
			continue
		}
		if n, _ := c.obj.getUtf8(m.NameIndex); n != "<init>" {
			continue
		}
		d, _ := c.obj.getUtf8(m.DescriptorIndex)
		if !slices.Equal(methodParamFieldDescriptors(d), prefix) {
			continue
		}
		for _, attr := range m.Attributes {
			sigAttr, ok := attr.(*SignatureAttribute)
			if !ok {
				continue
			}
			sigStr, e := c.obj.getUtf8(sigAttr.SignatureIndex)
			if e != nil || sigStr == "" {
				return
			}
			_, sigParams, _ := types.ParseMethodSignatureFull(sigStr, c.FuncCtx)
			if len(sigParams) != targetArity {
				return
			}
			for i := 0; i < targetArity && i < len(ft.ParamTypes); i++ {
				if sigParams[i] != nil {
					ft.ParamTypes[i] = sigParams[i]
				}
			}
			return
		}
		return
	}
}

func (c *ClassObjectDumper) DumpMethods() ([]*dumpedMethods, error) {
	c.Tab()
	defer c.UnTab()
	genuineEnum := c.isGenuineEnum()
	enumConstructors := c.syntheticEnumConstructorBridges()
	var result []*dumpedMethods
	// JLS 8.4.2: two methods of one class may not share a name and erased parameter
	// types. The JVM allows them to differ by return type alone, so compilers emit
	// ACC_SYNTHETIC binary-compatibility overloads next to the source method. Source
	// cannot spell the pair; a retained rendering keeps the source-level declaration.
	nonSyntheticParamSigs := map[string]bool{}
	emittedSyntheticParamSigs := map[string]bool{}
	if c.options.RetainUnprovedSource {
		for _, m := range c.obj.Methods {
			if m == nil || isSyntheticMethod(m.AccessFlags) || isBridgeMethod(m.AccessFlags) {
				continue
			}
			mn, e1 := c.obj.getUtf8(m.NameIndex)
			md, e2 := c.obj.getUtf8(m.DescriptorIndex)
			if e1 != nil || e2 != nil || mn == "<init>" || mn == "<clinit>" {
				continue
			}
			nonSyntheticParamSigs[methodParamSigKey(mn, md)] = true
		}
	}
	for _, method := range c.obj.Methods {
		if err := c.checkWork(); err != nil {
			return nil, err
		}
		name, err := c.obj.getUtf8(method.NameIndex)
		if err != nil {
			return nil, utils.Wrapf(err, "getUtf8(%v) failed", method.NameIndex)
		}
		descriptor, err := c.obj.getUtf8(method.DescriptorIndex)
		if err != nil {
			return nil, utils.Wrapf(err, "getUtf8(%v) failed", method.DescriptorIndex)
		}
		if name == "$deserializeLambda$" {
			c.prepareSerializableReferenceProtocol()
			if c.serializableReferencePlan != nil && c.serializableReferencePlan.helper == method {
				// Final publication still requires every original factory's
				// retained graph and emitted source before regeneration is accepted.
				continue
			}
			if c.allowRetainedSerializableLambda(c.Work) && isSyntheticDeserializeLambdaMethod(c.obj, method) {
				continue
			}
		}
		if name == "<init>" && c.nativeEnumConstantCurrent != nil && nativeEnumConstantConstructorOwned(c.nativeMemberRoot, c.obj, descriptor) {
			continue
		}
		if body := c.flatEnumConstantCurrent; name == "<init>" && body != nil && body.object == c.obj && body.descriptor == descriptor {
			// The immutable original forwarding packet was checked before this
			// reader was constructed; enum syntax regenerates that constructor.
			continue
		}
		if c.nativeAssertionProtocol() != nil && c.nativeAssertionProtocol().initializer == method && c.nativeAssertionProtocol().pureInitializer {
			continue
		}
		if local := c.nativeMethodLocalCurrent; local != nil && name == "<init>" && len(local.constructor.delegateParams) != 0 {
			delegation, err := c.nativeMethodLocalDelegationSource(method)
			if err != nil {
				return nil, err
			}
			result = append(result, delegation)
			continue
		}
		if c.nativeCaptureFields != nil && c.nativeMemberCurrent == nil && name == "<init>" || c.nativeAnonymousRoot != nil && c.nativeAnonymousRoot.accessBridgeDescriptor(c.obj, name, descriptor) {
			continue
		}
		if c.nativeMemberCurrent != nil && name == "<init>" && c.nativeMemberCurrent.accessBridges[descriptor] != nil && !c.nativeMemberRoot.retainsConstructorBridge(c.nativeMemberCurrent.accessBridges[descriptor]) {
			continue
		}
		if p := c.nativeMemberRoot; p != nil && c.obj.GetClassName() == p.owner && name == "<init>" && p.rootAccessBridges[descriptor] != nil && !p.retainsConstructorBridge(p.rootAccessBridges[descriptor]) {
			continue
		}
		if p := c.nativeMemberRoot; p != nil && p.getters[nativeMemberGetterKey(c.obj.GetClassName(), name, descriptor)] != nil {
			continue
		}
		if genuineEnum {
			regenerated, err := nativeEnumRegeneratedMethod(c.obj, method, name, descriptor, c.Work)
			if err != nil && c.options.RetainUnprovedSource && !isRequestWorkError(err) && name == "valueOf" && strings.Contains(err.Error(), "does not implement the source compiler protocol") {
				// Keep the handwritten lookup. Deleting it would leave javac's implicit
				// factory, which is a different method. The explicit body is real source.
				regenerated, err = false, nil
			}
			if err != nil {
				return nil, err
			}
			if regenerated || name == "<init>" && enumConstructors[descriptor] != nil {
				if regenerated {
					c.noteEnumRegeneratedParameterMetadata(method, name, descriptor)
				}
				continue
			}
		}
		if c.recordSkipMethods[name+descriptor] || c.recordSkipMethods[name] {
			continue
		}
		// A lambda-body request does not consume an ordinary physical
		// declaration. Only compiler-owned synthetic implementations are
		// regenerated by the arrow expression.
		if v := c.lambdaMethods[name]; isSyntheticMethod(method.AccessFlags) && slices.Contains(v, descriptor) {
			continue
		}
		// Synthetic lambda bodies (javac emits "lambda$...") must never be dumped as
		// standalone methods: they are only valid inlined as lambda expressions.
		// Dumping them here would also poison the method cache with a method-declaration
		// form, breaking later inline rendering at the invokedynamic call site.
		if strings.HasPrefix(name, "lambda$") && isSyntheticMethod(method.AccessFlags) {
			continue
		}
		// Compiler-generated bridge methods (ACC_BRIDGE, instance override bridges) implement
		// covariant returns and generic erasure. They are not source-level declarations; dumping
		// them yields illegal Java (two methods differing only by return type, e.g. `String build()`
		// plus a synthetic `Object build()`). Static methods (e.g. D8/R8 API model outline helpers
		// marked ACC_PUBLIC|ACC_STATIC|ACC_BRIDGE|ACC_SYNTHETIC) never override and must be emitted.
		if isBridgeMethod(method.AccessFlags) && method.AccessFlags&StaticFlag == 0 {
			if c.keepDescriptorProjectionBridge(method) {
				// The physical bridge is required by the descriptor projection;
				// fall through and dump it below.
			} else {
				if inherited := c.inheritedBridgeSource(method); inherited != nil {
					// Several wide descriptors can share the same narrow super
					// target. They need one source override; javac regenerates the
					// complete bridge group from its inherited declarations.
					duplicate := false
					for _, emitted := range result {
						if emitted.inheritedBridge != nil && emitted.methodName == inherited.methodName && emitted.descriptor == inherited.descriptor && emitted.code == inherited.code {
							duplicate = true
							break
						}
					}
					if !duplicate {
						result = append(result, inherited)
					}
				}
				continue
			}
		}
		if c.options.RetainUnprovedSource && method.AccessFlags&StaticFlag == 0 &&
			name != "<init>" && name != "<clinit>" &&
			c.isStrippedCovariantBridge(method, name, descriptor) {
			continue
		}
		if c.options.RetainUnprovedSource && isSyntheticMethod(method.AccessFlags) &&
			name != "<init>" && name != "<clinit>" {
			sigKey := methodParamSigKey(name, descriptor)
			if nonSyntheticParamSigs[sigKey] || emittedSyntheticParamSigs[sigKey] {
				continue
			}
			emittedSyntheticParamSigs[sigKey] = true
		}
		// if name != "isSymlink" {
		// 	continue
		// }
		var res *dumpedMethods
		// Reconstruct a javac pattern-switch body before the legacy method
		// structurer runs. The deconstruction handler otherwise trips the
		// caught-exception sentinel and may exhaust the request output budget
		// before T21 gets a chance to replace the whole body.
		if methodHasTypeSwitch(c.obj, method) {
			if body, ok, _ := reconstructPatternMethod(c, method, name, descriptor); ok {
				res = c.reconstructedPatternMethod(method, name, descriptor, body)
			}
		}
		if res == nil {
			res, err = c.safeDumpMethodMember(method, name, descriptor)
		}
		applyLeakedExceptionSentinel(res)
		if err == nil && res != nil && name == "<clinit>" && c.isInterfaceLike() && isIgnorableAssertionOnlyClinit(res.code) {
			continue
		}
		if err == nil && res != nil && res.incompleteValue {
			// The decompiled body leaked an internal placeholder ("empty slot value"),
			// which means the stack simulation was incomplete and the emitted source is
			// not valid Java. Degrade to a stub instead of producing un-compilable code.
			if os.Getenv("DEBUG_EMPTYSLOT") == "" {
				err = utils.Errorf("incomplete stack simulation: empty stack slot leaked into method body")
			} else {
				log.Errorf("DEBUG_EMPTYSLOT method %s%s:\n%s", name, descriptor, res.code)
			}
		}
		if err == nil && res != nil && res.malformedTry {
			// The try-region structuring failed and produced a try with no catch handler,
			// which means the body is semantically corrupted (e.g. the caught-exception
			// placeholder leaked into the try). Degrade to a stub.
			if os.Getenv("DEBUG_TRYNOCATCH") != "" {
				log.Errorf("DEBUG_TRYNOCATCH method %s%s:\n%s", name, descriptor, res.code)
			}
			err = utils.Errorf("try-region structuring failed: try without catch handler")
		}
		if err == nil && res != nil &&
			hasExceptionSentinel(res.code) {
			// A bare `varN = Exception;` is the fingerprint of a try/finally (or synchronized-region)
			// structuring failure: the handler's caught-throwable stack value could not be bound to a
			// real local, so it rendered as the bare type name `Exception` and failed symbol resolution.
			// The same signal already blocks no-catch-try flattening (canFlattenNoCatchTry).
			// promote it to a full degradation trigger so the method is retried aggressively and, failing
			// that, degraded to an honest compiling stub instead of leaking broken code. Kill-switch:
			// legacy option.
			if os.Getenv("DEBUG_EXCEPTION_SENTINEL") != "" {
				log.Errorf("DEBUG_EXCEPTION_SENTINEL method %s%s:\n%s", name, descriptor, res.code)
			}
			err = utils.Errorf("exception-handler structuring failed: caught-throwable sentinel leaked into method body")
		}
		if err != nil {
			if isRequestWorkError(err) {
				return nil, err
			}
			// Gated aggressive retry: this method failed conservative decompilation (error, leaked
			// empty slot, or malformed try). Re-decompile ONLY this method in aggressive mode and
			// adopt the result if it now produces a clean body. Whole-class syntax validation still
			// runs afterwards, so an aggressive result that is clean-looking but invalid Java is
			// caught and re-degraded at the degradeInvalidMethods stage.
			if retry := c.aggressiveRedumpMethod(name, descriptor); retry != nil {
				log.Infof("aggressive retry recovered method %s%s", name, descriptor)
				res = retry
				err = nil
			}
		}
		if name == "<clinit>" && c.isInterfaceLike() {
			if err != nil {
				c.interfaceInitializerHelpers = c.interfaceInitializerStubs(err)
			} else if c.interfaceLambdaInitializer != nil && c.interfaceLambdaInitializer.parent == res {
				// Keep the original initializer as an internal occurrence owner.
				// It has no source static block; its actual fields own the text.
				result = append(result, res)
			}
			continue
		}
		if err != nil {
			if isRequestWorkError(err) {
				return nil, err
			}
			// Graceful degradation: an un-decompilable method body must not fail the whole
			// class. Emit a stub method (correct signature, throwing body) so the rest of
			// the class still decompiles.
			log.Warnf("decompile method %s%s failed, emitting stub: %v class=%s", name, descriptor, err, c.obj.GetClassName())
			stub := c.dumpStubMethod(method, name, descriptor, err.Error())
			if stub == nil {
				// even the signature could not be derived; drop the method to keep output valid
				log.Warnf("stub for method %s%s could not be built, skipping", name, descriptor)
				continue
			}
			traitId := fmt.Sprintf("name:%s,desc:%s", name, descriptor)
			c.dumpedMethodsSet[traitId] = stub
			res = stub
		}
		accessFlagsVerbose, _ := getMethodAccessFlagsVerbose(method.AccessFlags)
		if name == "<clinit>" && genuineEnum {
			c.recordEnumLambdaInitializer(res)
		}
		if strings.TrimSpace(res.bodyCode) == "" {
			// A synthetic access-bridge constructor whose body decompiled to empty (its `this()`
			// delegation to a trivial no-arg ctor was stripped) must be KEPT, not dropped. javac emits
			// this package-private bridge (pre-nestmates) so an enclosing class can reach a nested
			// class's PRIVATE no-arg constructor; the call site is `new Outer$Inner((Outer$N)null)`.
			// Once nested classes are decompiled as flat top-level `Outer$Inner` units, dropping the
			// bridge leaves that call without a matching constructor. The empty body
			// implicitly calls super() just as the no-arg target did.
			isSynBridgeCtor := name == "<init>" &&
				c.isSyntheticAccessBridgeCtor(descriptor, method.AccessFlags)
			// A genuinely-declared constructor whose body decompiled to just the implicit super()
			// must be KEPT unless it is indistinguishable from the constructor javac auto-generates
			// when a class declares none. Dropping a programmer-declared no-arg ctor while OTHER
			// constructors exist removes it from the API. Dropping the sole non-public constructor
			// widens accessibility. Dropping a parameterized empty-body
			// ctor (`Foo(int){ super(); }`) deletes a real overload. All are semantic regressions
			// the syntax safety net cannot catch.=1.
			keepDeclaredCtor := name == "<init>" && !isSynBridgeCtor &&
				!c.isOmittableDefaultCtor(descriptor, accessFlagsVerbose)
			if isSynBridgeCtor || keepDeclaredCtor || res.initializerCode != "" || res.enumLambdaInitializer != nil {
				// keep res as the empty-body constructor (faithful: empty body == implicit super())
			} else if !slices.Contains(accessFlagsVerbose, "abstract") && !slices.Contains(accessFlagsVerbose, "native") && !slices.Contains(accessFlagsVerbose, "annotation") && !slices.Contains(accessFlagsVerbose, "interface") && !slices.Contains(accessFlagsVerbose, "enum") {
				methodType, perr := types.ParseMethodDescriptor(descriptor)
				descBroken := perr != nil || methodType == nil || methodType.FunctionType() == nil
				isVoid := !descBroken && methodType.FunctionType().ReturnType.String(c.FuncCtx) == "void"
				if descBroken || isVoid {
					// A genuinely-empty void method (its bytecode is just `return`) is a faithful
					// `void f(...) {}` and MUST be emitted, not dropped: dropping silently removes the
					// method from the API and can leave an inherited abstract method without an
					// implementation. A bare return confirms the method is empty.
					// If rendering lost the original body, fall through to the legacy drop.
					if isVoid && methodBodyIsTriviallyEmpty(method) {
						// keep res: renders as the faithful empty-body `void f(...) {}`
					} else {
						continue
					}
				} else {
					stub := c.dumpStubMethod(method, name, descriptor, "empty method body after decompilation")
					if stub == nil {
						continue
					}
					traitId := fmt.Sprintf("name:%s,desc:%s", name, descriptor)
					c.dumpedMethodsSet[traitId] = stub
					res = stub
				}
			}
		}
		// retain identity so the syntax safety net can re-derive a stub if needed
		if res.member == nil {
			res.member = method
		}
		if res.descriptor == "" {
			res.descriptor = descriptor
		}
		if res.initializerCode != "" {
			result = append(result, &dumpedMethods{methodName: "<initializer>", code: res.initializerCode, bodyCode: res.initializerCode})
		}
		result = append(result, res)
	}
	if err := c.checkWork(); err != nil {
		return nil, err
	}
	result = append(result, c.interfaceInitializerHelpers...)
	result = append(result, c.constructorBoundaryHelpers...)
	privateHelpers, err := c.privateNestHelpers()
	if err != nil {
		return nil, err
	}
	result = append(result, privateHelpers...)
	for _, dumped := range c.dumpedMethodsSet {
		if dumped != nil && dumped.checkedEscape {
			helper := c.checkedEscapeHelper()
			if err := c.holdOutput(int64(len(helper.code))); err != nil {
				return nil, err
			}
			result = append(result, helper)
			break
		}
	}
	ordered, known := c.nativeAnonymousMethodOrder(result)
	if !known {
		return nil, fmt.Errorf("original anonymous method registration order unproved")
	}
	return ordered, nil
}

func (c *ClassObjectDumper) isInterfaceLike() bool {
	return slices.Contains(c.obj.AccessFlagsVerbose, "interface") || slices.Contains(c.obj.AccessFlagsVerbose, "annotation")
}

// methodBodyIsTriviallyEmpty reports whether the method's bytecode is a genuinely empty body: only
// `nop` (0x00) padding plus exactly one `return` (0xb1, the void return). Such a method is a faithful
// `void f(...) {}` whose empty decompiled body is correct, so it must be emitted rather than dropped.
// The {nop,return}-only test is sound: any opcode carrying operand bytes (one of which could happen to
// be 0xb1) is itself outside {0x00,0xb1}, so its presence is detected and excludes the method, leaving
// only truly empty bodies. A method that decompiled to empty but has richer bytecode (real content the
// decompiler failed to recover) returns false and keeps the legacy drop behavior.
func methodBodyIsTriviallyEmpty(method *MemberInfo) bool {
	if method == nil {
		return false
	}
	var code []byte
	for _, attr := range method.Attributes {
		if ca, ok := attr.(*CodeAttribute); ok {
			code = ca.Code
			break
		}
	}
	if len(code) == 0 {
		return false
	}
	returns := 0
	for _, b := range code {
		switch b {
		case 0x00: // nop
		case 0xb1: // return (void)
			returns++
		default:
			return false
		}
	}
	return returns == 1
}

// isOmittableDefaultCtor reports whether an empty-body constructor (its body decompiled to just the
// implicit super()) is indistinguishable from the no-arg constructor javac auto-generates when a
// class declares NONE, so dropping it is loss-less (javac regenerates an identical one). This holds
// ONLY when all of the following are true:
//   - it takes no parameters (descriptor "()V") -- javac never auto-generates a parameterized ctor;
//   - it is the class's SOLE constructor -- if other ctors exist, no default is generated, so this
//     no-arg ctor was written explicitly and is part of the public API;
//   - its accessibility matches the emitted declaration's exact access. A
//     private/protected member class has a private/protected implicit ctor,
//     not a package-private one. Preserve an explicit declaration when those
//     contracts differ, even if its body is just the same super() call.
//
// Any empty-body constructor failing these is programmer-declared and MUST be emitted.
func (c *ClassObjectDumper) isOmittableDefaultCtor(descriptor string, ctorAccessVerbose []string) bool {
	if descriptor != "()V" {
		return false
	}
	ctorCount := 0
	var sole *MemberInfo
	for _, m := range c.obj.Methods {
		if n, _ := c.obj.getUtf8(m.NameIndex); n == "<init>" {
			ctorCount++
			sole = m
		}
	}
	if ctorCount != 1 {
		return false
	}
	// An implicit constructor cannot borrow an explicit declaration's
	// annotations, generic formals or thrown-type metadata. Retain the
	// declaration whenever there is more than its ordinary Code attribute.
	for _, attr := range sole.Attributes {
		if _, code := attr.(*CodeAttribute); !code {
			return false
		}
	}
	if slices.Contains(ctorAccessVerbose, "protected") || slices.Contains(ctorAccessVerbose, "private") {
		return false
	}
	if !c.sourceDeclarationAccessKnown {
		return false
	}
	ctorAccess := uint16(0)
	if slices.Contains(ctorAccessVerbose, "public") {
		ctorAccess = 1
	}
	return c.sourceDeclarationAccess&7 == ctorAccess
}

func isIgnorableAssertionOnlyClinit(code string) bool {
	body := strings.TrimSpace(code)
	if !strings.Contains(body, "$assertionsDisabled") {
		return false
	}
	body = strings.TrimPrefix(body, "static")
	body = strings.TrimSpace(body)
	body = strings.TrimPrefix(body, "{")
	body = strings.TrimSuffix(body, "}")
	body = strings.TrimSpace(body)
	body = strings.ReplaceAll(body, "\n", "")
	body = strings.ReplaceAll(body, "\t", "")
	body = strings.ReplaceAll(body, " ", "")
	return body == "" ||
		body == "if(Record$1.$assertionsDisabled){}else{return;}" ||
		strings.HasPrefix(body, "if(") && strings.Contains(body, "$assertionsDisabled)") &&
			strings.HasSuffix(body, "{}else{return;}")
}

func (c *ClassObjectDumper) dumpConstantPool() ([]string, error) {
	result := []string{}
	for _, constant := range c.obj.ConstantPool {
		switch ret := constant.(type) {
		case *ConstantIntegerInfo:
		case *ConstantFloatInfo:
		case *ConstantLongInfo:
		case *ConstantDoubleInfo:
		case *ConstantUtf8Info:
			result = append(result, ret.Value)
		case *ConstantStringInfo:
		case *ConstantClassInfo:
		case *ConstantFieldrefInfo:
		case *ConstantMethodrefInfo:
		case *ConstantInterfaceMethodrefInfo:
		case *ConstantNameAndTypeInfo:
		case *ConstantMethodTypeInfo:
		case *ConstantMethodHandleInfo:
		case *ConstantInvokeDynamicInfo:
		case *ConstantModuleInfo:
		case *ConstantPackageInfo:
		}
	}
	return result, nil
}

// isBoolReturnIfElse proves `if (c) return true; else return v;` before
// rendering `return c || v`. Fallthrough is a control edge, not a value leaf:
// treating an empty arm as true skips its continuation and its side effects.
func isBoolReturnIfElse(ifSt *statements.IfStatement, funcCtx *class_context.ClassContext) bool {
	// Only applies to boolean-returning methods.
	if funcCtx.FunctionType == nil {
		return false
	}
	retType := ""
	if ft, ok := funcCtx.FunctionType.(*types.JavaFuncType); ok {
		retType = ft.ReturnType.String(funcCtx)
	}
	if retType != "boolean" {
		return false
	}
	if len(ifSt.IfBody) != 1 || len(ifSt.ElseBody) != 1 {
		return false
	}
	thenReturn, ok := ifSt.IfBody[0].(*statements.ReturnStatement)
	if !ok || thenReturn.JavaValue == nil {
		return false
	}
	literal, ok := values.UnpackSoltValue(thenReturn.JavaValue).(*values.JavaLiteral)
	if !ok || literal.Data != true {
		return false
	}
	elseReturn, ok := ifSt.ElseBody[0].(*statements.ReturnStatement)
	return ok && elseReturn.JavaValue != nil
}

func buildReturnFromEmptyGuardTernary(ifSt *statements.IfStatement, funcCtx *class_context.ClassContext) string {
	if !isEffectivelyEmptyBody(ifSt.IfBody) || ifSt.Condition == nil {
		return ""
	}
	meaningfulElse := meaningfulStatements(ifSt.ElseBody)
	if len(meaningfulElse) != 1 {
		return ""
	}
	ret, ok := meaningfulElse[0].(*statements.ReturnStatement)
	if !ok || ret.JavaValue == nil {
		return ""
	}
	tern, ok := values.UnpackSoltValue(ret.JavaValue).(*values.TernaryExpression)
	if !ok || tern.Condition == nil || tern.TrueValue == nil || tern.FalseValue == nil {
		return ""
	}
	slot, ok := tern.Condition.(*values.SlotValue)
	if !ok || slot.GetValue() != nil {
		return ""
	}
	guard := values.SimplifyConditionValue(values.NewUnaryExpression(
		ifSt.Condition,
		values.Not,
		types.NewJavaPrimer(types.JavaBoolean),
	))
	return fmt.Sprintf("return (%s) ? (%s) : (%s)", guard.String(funcCtx), tern.TrueValue.String(funcCtx), tern.FalseValue.String(funcCtx))
}

func isEffectivelyEmptyBody(body []statements.Statement) bool {
	return len(meaningfulStatements(body)) == 0
}

func isEffectivelyNoOpBody(body []statements.Statement) bool {
	for _, st := range meaningfulStatements(body) {
		ret, ok := st.(*statements.ReturnStatement)
		if !ok || ret.JavaValue != nil {
			return false
		}
	}
	return true
}

func meaningfulStatements(body []statements.Statement) []statements.Statement {
	var out []statements.Statement
	for _, st := range body {
		switch st.(type) {
		case *statements.MiddleStatement, *statements.StackAssignStatement:
			continue
		default:
			out = append(out, st)
		}
	}
	return out
}

// buildBoolReturnFromIfElse emits `return cond || elseExpr` from the detected if-else pattern.
func buildBoolReturnFromIfElse(ifSt *statements.IfStatement, funcCtx *class_context.ClassContext) string {
	cond := values.SimplifyConditionValue(ifSt.Condition).String(funcCtx)
	// Extract the return expression from the else body.
	lastElse := ifSt.ElseBody[len(ifSt.ElseBody)-1]
	rs := lastElse.(*statements.ReturnStatement)
	elseExpr := rs.JavaValue.String(funcCtx)
	// If the else body has statements before the return, we can't fold into a single
	// expression; fall back to emitting the if-else as-is.
	if len(ifSt.ElseBody) > 1 {
		return "" // signal: caller should use normal rendering
	}
	return fmt.Sprintf("return (%s) || (%s)", cond, elseExpr)
}
