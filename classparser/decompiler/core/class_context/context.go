package class_context

import (
	"fmt"
	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/fieldbinding"
	coreutils "github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/yaklang/javajive/internal/omap"
	"github.com/yaklang/javajive/internal/utils"
	"github.com/yaklang/javajive/internal/workbudget"
)

// SourceCaptureOperand carries rendering evidence, never executable class bytes.
type SourceCaptureOperand struct {
	Value    any
	Text     string
	Local    bool
	Receiver bool
}
type ClassContext struct {
	// Render-only alpha bindings. Physical JVM symbols remain unchanged in IR.
	StaticFieldAliases map[string]string
	// These read-only observations are installed only while a proved ordinary
	// constructor throws scope renders its final method body. They confer no
	// allocation, access, argument-cast, capture or initialization permission.
	SourceAllocationRender      func(AllocationRenderView) (prefix, suffix string)
	SourceConstructedInvocation func(ConstructedInvocationView)
	// Observation of a completed canonical ordinary method-reference render.
	// The consumer must reopen its original factory; this grants no binding.
	SourceMethodReference func(value any, source string)
	// Installed only by the final ordinary-method publisher after original
	// factory, reaching-definition and generic-signature proofs have closed.
	SourceGenericArgument        func(invocation any, index int) (string, bool)
	SourceGenericReceiver        func(invocation any) (string, bool)
	SourceGenericInvocationBound func(invocation any) bool
	SourceGenericInvocation      func(invocation any, source string, end bool) string
	SourceRendering              *SourceRenderState
	// RetainImplicitConstructorCalls keeps the original no-arg superclass
	// invocation and its PC in proof-only decoding. Normal source rendering
	// may omit this call because javac inserts it, but effect-boundary proofs
	// must observe the actual initialization instruction.
	RetainImplicitConstructorCalls bool
	// QualifiedStaticFields preserves legal qualified reads of own fields in
	// declaration initializers, including forward/self reads during circular
	// initialization. It never changes invocation or lexical-owner binding.
	QualifiedStaticFields bool
	// Lexical member declarations shadow imported, same-package and java.lang
	// simple type names. Bind external types explicitly in their actual scope.
	// LexicalClassName is the current source member declaration, supplied only
	// after original ownership proof. Its enclosing parameters are implicit
	// in a self type, including when an own formal shadows an outer formal.
	LexicalClassName string
	LexicalTypeNames map[string]bool
	// InheritedMemberTypes maps the simple name of every accessible member type
	// inherited from the current class's supertypes to its binary name.
	InheritedMemberTypes map[string]string
	// SourceClassDenotable reports original lexical ownership evidence. An
	// anonymous runtime class has no Java declaration name, even when package
	// access permits its JVM name. Nil/unknown preserves ordinary inference.
	SourceClassDenotable func(binaryName string) (denotable, known bool)
	// Optional lexical-layout proof may exchange both conditional arms. The
	// renderer negates the same condition once, preserving evaluation and effects.
	SourceBranchSwap func(ifSource, elseSource string) bool
	// Original bytecode/source binding may replace a proved enum table selector
	// and all of its labels together. Nil keeps the original integer switch.
	SourceEnumSwitch     func(selector any, labels []int) (string, map[int]string, bool)
	SourceParameterStore func(assignment any) (string, bool)
	// Read-only, exact original member NEW proof; only its enclosing operand
	// may be implicit and thus have no stand-alone source expression.
	SourceMemberImplicitEnclosing func(owner, descriptor string, newPC, pc int, value any) bool
	SourceMemberAllocation        func(owner, descriptor string, newPC, pc int, args []SourceCaptureOperand) (string, bool)
	SourceMemberCandidate         func(owner string) bool
	SourceMethodLocalCandidate    func(owner string) bool
	SourceMethodLocalAllocation   func(owner, descriptor string, newPC, pc int, args []SourceCaptureOperand) (string, bool)
	// Optional descriptor gate runs before operands are rendered. Knowing a
	// lexical class does not prove projection of each of its constructors.
	SourceMemberDescriptorCandidate func(owner, descriptor string) bool
	// Source ownership proofs distinguish value expressions from Java statement expressions.
	// SourceInvocationReceiver separates compiler registration comments from a
	// rendered receiver. javac lowers call arguments before its method select;
	// Java runtime receiver/argument evaluation remains in the original order.
	SourceInvocationReceiver  func(source string) (receiver, registration string)
	SourcePrivateGetter       func(owner, name, descriptor string, pc int, args []any, statement bool) (string, bool)
	SourceMemberDelegation    func(owner, descriptor string, pc int, args []any) (string, bool)
	SourceAnonymousCandidate  func(owner string) bool
	SourceAnonymousAllocation func(owner, descriptor string, newPC, pc int, args []SourceCaptureOperand) (string, bool)
	// Read-only original anonymous parent Signature; querying this certificate may
	// not render a body, publish a declaration, or commit a capture failure.
	SourceAnonymousParentSignature func(owner, descriptor, sourceOwner, methodName, methodDesc string, newPC, pc int) (string, bool)
	// A read-only local producer certificate returns an invocation proof view.
	// It must bind the original STORE, unchanged producer and whole-body write
	// exclusion in this exact source method; it never evaluates the producer.
	SourceLocalInvocation func(value any, sourceOwner, methodName, methodDesc string) (any, bool)
	// SourceLocalGenericReceiver certifies a local's sole source initializer.
	SourceLocalGenericReceiver func(value any) (any, bool)
	SourceCapturedField        func(pc int, name string, receiver bool) (string, bool)
	// A retained source proof has its own method coordinates. It must not
	// resolve this read through a closure over a later live sibling context.
	// The older hook remains available to callers without this scoped resolver.
	SourceCapturedFieldAt      func(source *ClassContext, pc int, name string, receiver bool) (string, bool)
	SourceLexicalCapturedField func(value any, pc int, name string) (string, bool)
	// A speculative type query can precede constructor source preparation.
	// Its proof may be unavailable, but it must never commit a projection or
	// invalidate the family. Rendering retains the separate committing hook.
	SourceLexicalCapturedFieldType func(value any, pc int, name string) bool
	// Only an original enclosing-read/invocation certificate may keep a raw
	// receiver when qualified-this would invent generic substitutions.
	SourceLexicalInvocationReceiver func(call any) (string, bool)
	SourceCaptureStable             func(int, *coreutils.VariableId) bool
	SourceCapturedFieldType         func(pc int, owner, name, descriptor string) any

	// LocalNames supplies scoped source bindings by identity. It does not rename
	// the underlying IR or conflate locals that merely share a JVM slot spelling.
	LocalNames map[*coreutils.VariableId]string
	// Positive declaration evidence for visible source value names.
	SourceValueNameShadow func(string) bool
	// TypeRefsBySimple is the complete set of referenced binary names (slash
	// form) per simple type name, from the constant pool. A referenced type
	// whose package root is a type in scope cannot be spelled fully qualified
	// (JLS 6.5.5.1), so when several referenced types share one simple name it
	// must take the single-type import and the others stay qualified. Being
	// constant-pool based, the decision cannot depend on body render order.
	TypeRefsBySimple map[string][]string
	typeImportOwners map[string]string
	// EnumSyntheticBackingField is the compiler's constant array of the enum
	// being dumped (renamed by an obfuscator when it is not $VALUES). Source
	// regenerates that field, so its proved read-only uses are expressed
	// through the clone factory.
	EnumSyntheticBackingField string
	// RetainUnprovedSource keeps a unique static target's original qualified
	// owner when no javac-legal spelling exists. It never selects another owner.
	RetainUnprovedSource bool
	// Static imports are shared by every declaration in one source unit. A
	// failed binding cannot publish a source unit that silently selects a decoy.
	StaticMethodImports   *StaticMethodImports
	SourceLexicalParent   *ClassContext
	staticImportScopeMemo map[string]bool
	lexicalErasureNoScope map[[2]string]lexicalErasureResult
	lexicalErasureScoped  map[[3]string]lexicalErasureResult
	// CatchEntryNames binds original handler stack values by their exact entry PC.
	// It is scoped to rendering this method/handler, separate from type names.
	CatchEntryNames map[int]string
	// InvocationMetadata supplies complete member and parent tables, never CP-only guesses.
	InvocationMetadata callbinding.Provider
	// OriginalFieldDeclarations is a separate complete, lazy declaration view.
	OriginalFieldDeclarations fieldbinding.Provider
	// PrivateNestBridge returns a source access bridge only for a witnessed
	// original private nestmate invocation. It never widens the target method.
	PrivateNestBridge func(owner, name, descriptor string, kind uint8, pc int) (string, bool)
	// ConstructorInvokeBridge is scoped to a proved pre-initialization source
	// boundary. The receiver and arguments remain evaluated at the caller.
	ConstructorInvokeBridge func(owner, name, descriptor string, kind uint8, pc int) (string, bool)
	// CanonicalRecordAccessor reports whether owner is a separately emitted final
	// record class whose public no-arg accessor method `name()descriptor` is a
	// pure canonical single-GETFIELD reader for its private record component.
	CanonicalRecordAccessor func(ownerInternal, name, descriptor string) bool
	// TraceRewriteVar emits optional variable-rewriting trace diagnostics for this request.
	TraceRewriteVar func(className, methodName, format string, args ...any)
	// Work is the request budget used to cap source construction before allocation.
	Work *workbudget.Budget
	// OutputHeld is retained source bytes already committed in this request's
	// current assembly (statement/method pieces kept for the final compilation
	// unit). It is not intermediate concat fragments.
	OutputHeld int64

	ClassName string
	// BinaryClassName preserves the exact JVM binary internal class name
	// (e.g. from ClassObject.GetClassName()) before SafeIdentifier source
	// sanitization so bytecode/SSA verification matches constant-pool owners
	// containing non-Java characters such as value-class hyphens.
	BinaryClassName string
	FunctionName    string
	// CurrentMethodDesc is the JVM descriptor of the method being rendered. Constructor self-calls
	// can use it to preserve the selected overload.
	CurrentMethodDesc string
	SupperClassName   string
	FunctionType      any
	PackageName       string
	BuildInLibsMap    *omap.OrderedMap[string, []string]
	KeySet            *utils.Set[string]
	Arguments         []string
	IsStatic          bool
	IsVarArgs         bool
	// TypeParams holds the bare names of the type variables in scope for the class being
	// rendered (its formal type parameters, plus any free variables injected on a flattened
	// inner class). It lets renderers tell a type-variable reference (e.g. `T`/`K`/`V`) apart
	// from an ordinary bare-named class so they can, for instance, emit an unchecked cast when
	// a value erased to a bound is returned from a now-type-variable-typed method.
	TypeParams []string
	// ClassTypeParams holds ONLY the class-scope type variables (the class's formal type parameters
	// plus any free variables injected on a flattened inner class) -- it is the CLASS-only subset of
	// TypeParams and, unlike TypeParams, is NEVER extended with a method's own `<T>` parameters while
	// that method is rendered. It lets a renderer recover `this`'s actual parameterization
	// (`C<ClassTypeParams>`) so it can tell the `cast()` reparameterization idiom
	// (`<N1 extends N> C<N1> cast() { return this; }`, where `this` is `C<N>` not `C<N1>`) apart from
	// an identity `return this` (`C<K,V> in class C<K,V>`).
	ClassTypeParams []string
	// InjectedTypeParamBounds maps an INJECTED (flattened inner-class) type variable name to its
	// recovered non-Object bound CLAUSE (e.g. `C` -> `Comparable<?>`), exactly the map the dumper uses to
	// render `<C extends Comparable<?>>` on the flat class header. A variable absent from this map (or a
	// nil map) has the canonical bare `<C>` (Object) bound AS RENDERED. Unlike a class's OWN formal type
	// parameters (whose bounds are parseable from ClassSig), an injected variable is NOT declared in
	// ClassSig, so its boundedness is otherwise unknowable to renderers. Consumed by parameterizedReturnCast
	// (which may only emit an unchecked `X<Object>` -> `X<E>` cast for an UNBOUNDED E, since a bounded one
	// makes that cast inconvertible). Nil for an ordinary (non-inner / own-formal) class.
	InjectedTypeParamBounds map[string]string
	// FieldTypeVars maps a (same-class) field's safe identifier to the bare class-scope type
	// variable it is declared as (e.g. `key` -> `K` for `private final K key;`). It is recovered
	// from each field's generic Signature (`TK;`) once per class. A store into such a field whose
	// right-hand side erased to Object/the bound needs an explicit unchecked `(K)` cast to
	// recompile (bytecode erases the field type to its bound, so `this.key = objExpr` otherwise
	// fails "Object cannot be converted to K"). Empty when the class has no type variables.
	FieldTypeVars map[string]string
	// FieldSignatures maps a (same-class) field's safe identifier to the RAW generic Signature
	// string of a PARAMETERIZED field type (e.g. `function` ->
	// `Ljava/util/function/BiConsumer<TT;TV;>;`). A field access value (getfield) only carries the
	// ERASED descriptor type (raw `BiConsumer`), so an argument flowing into a JDK generic method on
	// that receiver (`this.function.accept(x, y)`) loses the source's `(T)`/`(V)` cast and javac
	// rejects it. Renderers parse this on demand (types.ParseSignature) to recover the receiver's
	// type args. Stored as a string because class_context must not import the types package (cycle).
	// Only parameterized signatures (containing `<`) are recorded; empty when none.
	FieldSignatures map[string]string
	// MethodSignatures maps a same-class method's (name, arity) key (see MethodSigKey) to its raw
	// generic method Signature string (e.g. `tailSet` -> `(TE;)Ljava/util/SortedSet<TE;>;`). A call
	// `this.tailSet(objVal)` on a same-class generic method loses the source's `(E)` argument cast
	// because the descriptor erases the parameter to its bound (Object); javac then rejects
	// "Object cannot be converted to E". Renderers parse this on demand (types.ParseMethodSignatureFull)
	// to recover the formal parameter type and re-emit the cast -- but only for CLASS-scope type
	// variables, never a method-scope `<T>` (not in scope at the call site). Overloads that collide on
	// (name, arity) are dropped to avoid resolving to the wrong signature. Stored as a string because
	// class_context must not import the types package (cycle). Empty when the class has no such method.
	MethodSignatures map[string]string
	// MethodSignaturesByDesc maps a method name and exact descriptor to its Signature. The exact
	// key distinguishes overloads with matching arity.
	MethodSignaturesByDesc map[string]string
	// MethodDescriptors records every non-constructor method name and exact descriptor.
	// Descriptors without a Signature still participate in overload resolution, including null
	// argument binding.
	MethodDescriptors map[string]bool
	// PoolMethodDescriptors records invoke targets from this class's constant pool as
	// MethodDescKey(owner.name, descriptor) with owner in dot form.
	PoolMethodDescriptors map[string]bool
	sameArityOverloadMemo map[string]bool
	// ConstructorSignatures indexes generic constructors by unambiguous arity. A constructor whose
	// Signature omits synthetic parameters is excluded to preserve descriptor parameter positions.
	ConstructorSignatures map[int]string
	// ConstructorSignaturesByDesc maps a same-class constructor's EXACT JVM descriptor to its generic
	// Signature. Arity-keyed ConstructorSignatures drops colliding overloads (MultiKey(K,K) vs
	// MultiKey(K[], boolean) are both arity 2); the descriptor is unique so this(...) can recover
	// `K[]` and re-emit `(K[]) new Object[]{...}`.
	ConstructorSignaturesByDesc map[string]string
	// ClassSig is the raw generic class Signature string of the class currently being rendered (e.g.
	// `<K:Ljava/lang/Object;V:Ljava/lang/Object;>Lcom/foo/Base<TK;TV;>;`). It seeds the unified
	// cross-class generic resolver (types.ResolveInstantiatedParamType) for a `this` receiver: the walk
	// reads this class's parameterized supertypes from it. Empty when the class is non-generic / has no
	// signature. Stored as a string (class_context must not import the types package).
	ClassSig string
	// CurrentMethodSig records the enclosing method's Signature during rendering. A receiver typed
	// as a method formal can inherit parameterized methods through that formal's bound.
	CurrentMethodSig string
	// LexicalTypeParamSignatures retains nearest-first original declarations of
	// formals inherited from a proved enclosing source scope. It does not alter
	// ClassSig or method identity; an own declaration still shadows every outer
	// declaration, even when its bound cannot be proved. Static members start a
	// new class-formal scope and must not receive these declarations.
	LexicalTypeParamSignatures []string
	// RawEraseTypeVars is the set of bare type-variable names that this class REFERENCES but does NOT
	// declare, and which CANNOT be injected onto its declaration. It is populated only for a flattened
	// NON-STATIC inner class that has its OWN formal type parameters (e.g. `Iterator<T>`): such a class
	// also references the enclosing class's variables (`Node<K,V>` fields) but cannot re-declare them
	// without breaking the arity of its `<ownParam>` reference sites (`Iterator<ElementType>`). Rendering
	// `Node<K,V>` verbatim would emit undeclared `K`/`V` (javac "cannot find symbol: class K"); instead
	// any parameterization whose DIRECT argument is one of these names is rendered RAW (`Node<K,V>` ->
	// `Node`) -- legal, runtime-identical, and matching the local already emitted raw. Nil/empty for every
	// ordinary class, so it is a strict no-op there. See dumper (legacy option) and
	// types.JavaParameterizedType.String.
	RawEraseTypeVars map[string]bool
	// StandaloneEraseTypeVars maps enclosing formals that cannot be declared in a flattened unit
	// to their JVM erasures. This applies to bare types in fields, returns, parameters, casts and
	// local declarations.
	StandaloneEraseTypeVars map[string]string
	// SuppressStandaloneErase temporarily disables StandaloneEraseTypeVars while rendering a position
	// where erasing to Object would HURT. Historically used for ABSTRACT method parameters so a
	// no-own-formal sibling override that declares its own K,V still overrode `output(K,V)`. That
	// exception is gone: abstract params now standalone-erase (so Itr itself compiles) and the
	// matching override params are force-erased via ForceParamEraseTypeVars (so $1 still overrides).
	// Kept as a general escape hatch for any remaining render site that must emit the bare name.
	SuppressStandaloneErase bool
	// ForceParamEraseTypeVars applies JVM erasure to bare method parameter formals so overrides
	// agree with their flattened superclass. Fields, return types and nested type arguments retain
	// their source views.
	ForceParamEraseTypeVars map[string]string
	// SiblingClassSig resolves a jar-internal class's generic signature info by binary internal name
	// (slash-separated). It returns the class's raw class Signature and a (name,arity)->method Signature
	// map, or ok=false for JDK/external classes whose bytes are not in the jar. The dumper builds this
	// closure (it owns the byte resolver + parser); the renderer/types packages consume only strings, so
	// the type/class_context packages never import the parser. The field type is intentionally an unnamed
	// func type so its value is directly assignable to types.ClassSigProvider (identical signature)
	// without class_context importing types. Nil when no cross-class resolver is available (single-class
	// decompile); set only on the jar / DecompileWithResolver path.
	SiblingClassSig func(internalName string) (classSig string, methodSigs map[string]string, ok bool)
	// Lambda target equations can also use exact platform declaration bytes.
	// This data-only lookup grants no source ownership, constructor effect or
	// ordinary overload permission. Explicit declarations retain precedence.
	LambdaTargetClassSig func(internalName string) (classSig string, methodSigs map[string]string, ok bool)
	// Flattened source declarations can reintroduce verified enclosing formals.
	// This projection does not alter the original class Signature. It is absent
	// for native nested source and dependency-only declarations.
	SiblingSourceClassFormals func(internalName string) ([]string, bool)
	// Original nonstatic source ownership, from outermost scope to the member.
	// This is absent for flattened declarations and stops at static boundaries.
	SiblingLexicalTypeOwners func(internalName string) ([]string, bool)
	// SiblingSuperTypes resolves direct superclass and interface names from a classfile by
	// internal name. The hierarchy query also works for declarations without a generic Signature.
	SiblingSuperTypes func(internalName string) (supers []string, ok bool)
	// SiblingClassAccessible checks whether a flattened class can be named in
	// this class's package. Unknown external types return known=false.
	SiblingClassAccessible func(internalName string) (accessible, known bool)
	// Named nested dependency types retain their original source ownership.
	// This callback supplies a full source name proved from InnerClasses bytes.
	DeclarationSourceName func(binaryName string) (sourceName string, known bool)
	// SiblingCtorSig resolves a jar-internal class's CONSTRUCTOR generic Signature by binary internal name
	// (slash-form) and DESCRIPTOR argument count. It returns the raw `<init>` Signature string (e.g.
	// `(Lpkg/BaseGraph<TN;>;TN;)V`) or ok=false for JDK/external
	// classes, ambiguous overloads (same arity), or offset-mismatched inner-class ctors (a non-static
	// inner's ctor Signature omits the synthetic leading this$0, so its param count differs from the
	// descriptor -- skipped to avoid mis-indexing). SiblingClassSig deliberately SKIPS <init>; this fills
	// that gap so a `super(...)` call can recover which arguments feed a bare type-variable ctor parameter
	// and re-emit the erased `(N)`/`(C)` cast. The dumper builds this closure (it owns the
	// byte resolver + parser); the type/class_context packages consume only strings. Nil on the single-class
	// path; set only on the jar / DecompileWithResolver path. Kill-switch consumer:
	// legacy option.
	SiblingCtorSig func(internalName string, argc int) (sig string, ok bool)
	// SiblingFieldSig resolves a field's generic Signature by declaring binary name and member.
	// Receiver projection can substitute type arguments from each ancestor until it reaches the
	// declaring class.
	SiblingFieldSig func(internalName, fieldName string) (sig string, ok bool)
	// SamePkgFQNames lists same-package types whose simple names are shadowed by imports under JLS
	// 6.4.1. The dumper collects these conflicts before rendering.
	SamePkgFQNames map[string]bool
	// OnOverloadUnknown records invoke sites whose competing-overload family could
	// not be proven (no same-class/sibling/CP/JDK-family table). It is evidence of
	// missing proof, not a license to invent or drop casts.
	OnOverloadUnknown func(owner, name, descriptor string)
	// OverloadFamilyUnproven is set when an invocation's overload family could not
	// be proven complete, so reconstructed overload selection remains unverified.
	OverloadFamilyUnproven bool
	// SourceBridgeTarget proves an omitted accessibility bridge
	// forwards the same descriptor and original argument categories to its
	// direct superclass. This affects only source signature lookup; original declarations and invoke witnesses stay.
	SourceBridgeTarget func(owner, name, descriptor string) (string, bool)
	// ImplicitLambdaParamIDs tracks VariableIds of lambda formal parameters rendered
	// without explicit types (`(l0) -> ...`) during the active lambda body dump.
	ImplicitLambdaParamIDs map[*coreutils.VariableId]bool

	cachedPkgSrc    string
	cachedPkgPrefix string
}

func dotToSlash(s string) string {
	i := strings.IndexByte(s, '.')
	if i < 0 {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s))
	for {
		sb.WriteString(s[:i])
		sb.WriteByte('/')
		s = s[i+1:]
		i = strings.IndexByte(s, '.')
		if i < 0 {
			sb.WriteString(s)
			break
		}
	}
	return sb.String()
}

func slashToDot(s string) string {
	i := strings.IndexByte(s, '/')
	if i < 0 {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s))
	for {
		sb.WriteString(s[:i])
		sb.WriteByte('.')
		s = s[i+1:]
		i = strings.IndexByte(s, '/')
		if i < 0 {
			sb.WriteString(s)
			break
		}
	}
	return sb.String()
}

// pkgClassInternal builds `dotToSlash(pkg) + "/" + dotToSlash(className)` in one
// allocation without an intermediate `pkg + "." + className` string.
func pkgClassInternal(pkg, className string) string {
	var sb strings.Builder
	sb.Grow(len(pkg) + 1 + len(className))
	writeReplaced := func(s string) {
		for {
			i := strings.IndexByte(s, '.')
			if i < 0 {
				sb.WriteString(s)
				return
			}
			sb.WriteString(s[:i])
			sb.WriteByte('/')
			s = s[i+1:]
		}
	}
	writeReplaced(pkg)
	sb.WriteByte('/')
	writeReplaced(className)
	return sb.String()
}

func (f *ClassContext) internalPackagePrefix() string {
	if f.PackageName == "" {
		return ""
	}
	if f.cachedPkgSrc != f.PackageName || f.cachedPkgPrefix == "" {
		f.cachedPkgSrc = f.PackageName
		f.cachedPkgPrefix = dotToSlash(f.PackageName) + "/"
	}
	return f.cachedPkgPrefix
}

// InternalClassName returns the JVM internal class name (slash-separated) for
// bytecode/SSA verification. It prefers BinaryClassName (the raw constant-pool
// name before SafeIdentifier source sanitization) and falls back to ClassName.
func (f *ClassContext) InternalClassName() string {
	if f == nil {
		return ""
	}
	if f.BinaryClassName != "" {
		return dotToSlash(f.BinaryClassName)
	}
	return dotToSlash(f.ClassName)
}

// Original declaration and compiler-bridge evidence follow per request; no process environment overrides apply.

// PreflightOutput rejects a construction fragment of n bytes if it cannot fit
// in MaxOutputBytes together with OutputHeld, or if the derived intermediate
// cap would be exceeded. It does not increment output_bytes.
func (f *ClassContext) PreflightOutput(n int64) error {
	if f == nil || f.Work == nil || !f.Work.RenderGuarded() {
		return nil
	}
	if err := f.Work.Check(); err != nil {
		return err
	}
	if n <= 0 {
		return nil
	}
	held := f.OutputHeld
	if held < 0 {
		held = 0
	}
	if held > math.MaxInt64-n {
		return f.Work.CheckOutput(math.MaxInt64)
	}
	if err := f.Work.CheckOutput(held + n); err != nil {
		return err
	}
	return f.Work.CheckAlloc(n)
}

// ChargeOutput is the construction-site hook: cancel, remaining emitted cap,
// and intermediate cap. It does not accumulate output_bytes.
func (f *ClassContext) ChargeOutput(n int64) error {
	return f.PreflightOutput(n)
}

// CheckAlloc bounds a single intermediate allocation.
func (f *ClassContext) CheckAlloc(n int64) error {
	if f == nil || f.Work == nil || !f.Work.RenderGuarded() {
		return nil
	}
	return f.Work.CheckAlloc(n)
}

// HoldOutput commits n retained bytes into OutputHeld after they are kept for
// the final source.
func (f *ClassContext) HoldOutput(n int64) error {
	if f == nil {
		return nil
	}
	if err := f.PreflightOutput(n); err != nil {
		return err
	}
	if n > 0 {
		if f.OutputHeld > math.MaxInt64-n {
			f.OutputHeld = math.MaxInt64
		} else {
			f.OutputHeld += n
		}
	}
	return nil
}

// FieldSignature returns the raw generic Signature string of a same-class parameterized field, or ""
// when name is not a recorded parameterized field (see FieldSignatures).
func (f *ClassContext) FieldSignature(name string) string {
	if f == nil || name == "" || f.FieldSignatures == nil {
		return ""
	}
	return f.FieldSignatures[name]
}

// MethodSignature returns the raw generic Signature string of a same-class method identified by name
// and arity (number of descriptor parameters == number of call-site arguments), or "" when there is
// no unique such method (see MethodSignatures). Overloads colliding on (name, arity) are deliberately
// dropped at population time so a call site never resolves to the wrong generic signature.
func (f *ClassContext) MethodSignature(name string, argc int) string {
	if f == nil || name == "" || f.MethodSignatures == nil {
		return ""
	}
	return f.MethodSignatures[methodSigKey(name, argc)]
}

// ConstructorSignature returns the raw generic Signature string of a same-class constructor with the
// given argument count, or "" when there is no unique offset-safe such constructor (see
// ConstructorSignatures).
func (f *ClassContext) ConstructorSignature(argc int) string {
	if f == nil || f.ConstructorSignatures == nil {
		return ""
	}
	return f.ConstructorSignatures[argc]
}

// ConstructorSignatureByDesc returns the generic Signature of a same-class constructor identified
// by its EXACT JVM descriptor, or "".
func (f *ClassContext) ConstructorSignatureByDesc(descriptor string) string {
	if f == nil || descriptor == "" || f.ConstructorSignaturesByDesc == nil {
		return ""
	}
	return f.ConstructorSignaturesByDesc[descriptor]
}

// MethodSignatureByDesc looks up an exact JVM method name and descriptor. An absent Signature
// yields the empty string.
func (f *ClassContext) MethodSignatureByDesc(name, descriptor string) string {
	if f == nil || name == "" || descriptor == "" || f.MethodSignaturesByDesc == nil {
		return ""
	}
	return f.MethodSignaturesByDesc[methodDescKey(name, descriptor)]
}

// methodSigKey builds the (name, arity) key used by MethodSignatures.
func methodSigKey(name string, argc int) string {
	return name + "/" + strconv.Itoa(argc)
}

// HasOverloadedSameArity reports whether the same-class method `name` has another method with a
// DIFFERENT descriptor at the same arity as `descriptor`. Used to decide whether a `null` argument at
// this slot is genuinely ambiguous (a second overload takes a different reference type there) and thus
// needs an explicit `(FormalType) null` cast to force javac to pick the bytecode-selected overload.
// Returns false when only one same-arity overload exists (no ambiguity) or when MethodDescriptors is
// unset (single-class path, no sibling info).
func (f *ClassContext) HasOverloadedSameArity(name, descriptor string) bool {
	if f == nil {
		return false
	}
	key := name + "\x00" + descriptor
	if f.sameArityOverloadMemo != nil {
		if v, ok := f.sameArityOverloadMemo[key]; ok {
			return v
		}
	} else {
		f.sameArityOverloadMemo = map[string]bool{}
	}
	v := nameHasSameArityOverload(name, descriptor, f.MethodDescriptors)
	f.sameArityOverloadMemo[key] = v
	return v
}

// PoolHasSameArityOverload is a memoized NameHasSameArityOverload over PoolMethodDescriptors.
func (f *ClassContext) PoolHasSameArityOverload(qualified, descriptor string) bool {
	if f == nil || f.PoolMethodDescriptors == nil {
		return false
	}
	key := "pool\x00" + qualified + "\x00" + descriptor
	if f.sameArityOverloadMemo != nil {
		if v, ok := f.sameArityOverloadMemo[key]; ok {
			return v
		}
	} else {
		f.sameArityOverloadMemo = map[string]bool{}
	}
	v := nameHasSameArityOverload(qualified, descriptor, f.PoolMethodDescriptors)
	f.sameArityOverloadMemo[key] = v
	return v
}

// NameHasSameArityOverload reports whether `keys` contain a different
// same-arity descriptor for `name` than `descriptor`.
func NameHasSameArityOverload(name, descriptor string, keys map[string]bool) bool {
	return NameHasSameArityOverloadMap(name, descriptor, keys)
}

// NameHasSameArityOverloadMap reports whether `keys` contain a different
// same-arity descriptor for `name` than `descriptor`, scanning any string-keyed
// map directly without cloning keys into an intermediate map[string]bool.
func NameHasSameArityOverloadMap[V any](name, descriptor string, keys map[string]V) bool {
	if name == "" || descriptor == "" || keys == nil {
		return false
	}
	return nameHasSameArityOverload(name, descriptor, keys)
}

func nameHasSameArityOverload[V any](name, descriptor string, keys map[string]V) bool {
	argc := descriptorArgc(descriptor)
	for k := range keys {
		if len(k) <= len(name) || k[:len(name)] != name {
			continue
		}
		if k[len(name)] != '(' {
			continue
		}
		otherDesc := k[len(name):]
		if otherDesc == descriptor {
			continue
		}
		if descriptorArgc(otherDesc) == argc {
			return true
		}
	}
	return false
}

// DescriptorArgc counts parameter field descriptors in a JVM method descriptor.
func DescriptorArgc(descriptor string) int {
	return descriptorArgc(descriptor)
}

// descriptorArgc counts the number of parameter field descriptors in a JVM method descriptor string
// (e.g. "(Ljava/lang/Object;I)V" -> 2). A pure-string counterpart of dumper.methodParamFieldDescriptors
// so class_context (which must not import the parser) can compute arity without a cycle.
func descriptorArgc(descriptor string) int {
	open := strings.IndexByte(descriptor, '(')
	closeIdx := strings.IndexByte(descriptor, ')')
	if open < 0 || closeIdx < 0 || closeIdx < open {
		return 0
	}
	params := descriptor[open+1 : closeIdx]
	argc := 0
	for i := 0; i < len(params); {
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
		argc++
	}
	return argc
}

// MethodSigKey is the exported builder for the MethodSignatures key, so the dumper populates the map
// with exactly the key MethodSignature looks up.
func MethodSigKey(name string, argc int) string {
	return methodSigKey(name, argc)
}

// methodDescKey builds the (name, descriptor) key used by MethodSignaturesByDesc.
func methodDescKey(name, descriptor string) string {
	return name + descriptor
}

// MethodDescKey is the exported builder for the MethodSignaturesByDesc key, so the dumper populates the
// map with exactly the key MethodSignatureByDesc looks up.
func MethodDescKey(name, descriptor string) string {
	return methodDescKey(name, descriptor)
}

// FieldTypeVar reports the bare class-scope type variable a same-class field is declared as, or ""
// when name is not a recorded type-variable field (see FieldTypeVars).
func (f *ClassContext) FieldTypeVar(name string) string {
	if f == nil || name == "" || f.FieldTypeVars == nil {
		return ""
	}
	return f.FieldTypeVars[name]
}

// HasRawEraseTypeVars reports whether any undeclared-enclosing type variable must be raw-erased from
// parameterized type-argument render sites in the class currently being rendered (see RawEraseTypeVars).
func (f *ClassContext) HasRawEraseTypeVars() bool {
	return f != nil && len(f.RawEraseTypeVars) > 0
}

// StandaloneEraseTypeVar returns the erasure spelling this class must render for a STANDALONE use of the
// bare enclosing type-variable `name` (a field/param/return/cast/local type), and ok=false when `name` is
// not an undeclarable enclosing variable (so the normal type-variable name is kept). See
// StandaloneEraseTypeVars.
func (f *ClassContext) StandaloneEraseTypeVar(name string) (string, bool) {
	if f == nil || name == "" || f.StandaloneEraseTypeVars == nil || f.SuppressStandaloneErase {
		return "", false
	}
	repl, ok := f.StandaloneEraseTypeVars[name]
	return repl, ok
}

// ForceParamEraseTypeVar returns the erasure spelling a METHOD PARAMETER that is a BARE declared
// type variable must render, so it matches a superclass that standalone-erased the same name.
func (f *ClassContext) ForceParamEraseTypeVar(name string) (string, bool) {
	if f == nil || name == "" || f.ForceParamEraseTypeVars == nil {
		return "", false
	}
	repl, ok := f.ForceParamEraseTypeVars[name]
	return repl, ok
}

// RawEraseTypeVar reports whether the bare type-variable name is one this class references but cannot
// declare, so a parameterization using it as a direct argument must be rendered raw (see RawEraseTypeVars).
func (f *ClassContext) RawEraseTypeVar(name string) bool {
	if f == nil || name == "" || f.RawEraseTypeVars == nil {
		return false
	}
	return f.RawEraseTypeVars[name]
}

// IsTypeParam reports whether name is one of the class-scope type variables (see TypeParams).
func (f *ClassContext) IsTypeParam(name string) bool {
	if f == nil || name == "" {
		return false
	}
	for _, p := range f.TypeParams {
		if p == name {
			return true
		}
	}
	return false
}

var javaKeywords = map[string]struct{}{
	"abstract": {}, "assert": {}, "boolean": {}, "break": {}, "byte": {}, "case": {}, "catch": {},
	"char": {}, "class": {}, "const": {}, "continue": {}, "default": {}, "do": {}, "double": {},
	"else": {}, "enum": {}, "extends": {}, "final": {}, "finally": {}, "float": {}, "for": {},
	"goto": {}, "if": {}, "implements": {}, "import": {}, "instanceof": {}, "int": {}, "interface": {},
	"long": {}, "native": {}, "new": {}, "package": {}, "private": {}, "protected": {}, "public": {},
	"return": {}, "short": {}, "static": {}, "strictfp": {}, "super": {}, "switch": {}, "synchronized": {},
	"this": {}, "throw": {}, "throws": {}, "transient": {}, "try": {}, "void": {}, "volatile": {}, "while": {},
	"true": {}, "false": {}, "null": {}, "_": {},
}

// Java identifiers use Unicode character categories. ASCII-only mangling
// changes otherwise legal JVM member names and breaks linking to original
// producer classes. Ignorable code points are excluded from the stable-name
// view: javac removes them before interning, so preserving them as text would
// not preserve the original symbol. This does not allocate collision-free
// aliases for names that are not directly representable in Java source.
func SafeIdentifier(name string) string {
	if name == "" {
		return "__"
	}
	if isASCIIJavaIdentFast(name) {
		return name
	}
	var b strings.Builder
	for i, r := range name {
		bits := java21IdentifierBits(r)
		valid := bits&1 != 0 || i > 0 && bits&2 != 0
		if valid {
			b.WriteRune(r)
			continue
		}
		if i == 0 && bits&2 != 0 {
			b.WriteByte('_')
			b.WriteRune(r)
			continue
		}
		b.WriteByte('_')
	}
	name = b.String()
	if _, ok := javaKeywords[name]; ok {
		return name + "_"
	}
	return name
}

func isASCIIJavaIdentFast(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 0x80 {
			return false
		}
		start := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b == '$'
		part := start || (b >= '0' && b <= '9')
		if (i == 0 && !start) || (i > 0 && !part) {
			return false
		}
	}
	_, kw := javaKeywords[s]
	return !kw
}

// SafePackageSegment converts a single raw package segment into a deterministic,
// legal Java 21 identifier, using hex Unicode escapes (_uXXXX) for invalid
// code points to avoid collisions across obfuscated package names while leaving
// legal ASCII and Unicode package segments unchanged.
func SafePackageSegment(seg string) string {
	if seg == "" {
		return "__"
	}
	if isASCIIJavaIdentFast(seg) {
		return seg
	}
	if SafeIdentifier(seg) == seg {
		return seg
	}
	if _, kw := javaKeywords[seg]; kw {
		return seg + "_"
	}
	var b strings.Builder
	b.Grow(len(seg))
	for i, r := range seg {
		bits := java21IdentifierBits(r)
		if bits&1 != 0 || (i > 0 && bits&2 != 0) {
			b.WriteRune(r)
			continue
		}
		if i == 0 && bits&2 != 0 {
			b.WriteByte('_')
			b.WriteRune(r)
			continue
		}
		fmt.Fprintf(&b, "_u%04x", r)
	}
	out := b.String()
	if out == "" {
		return "__"
	}
	if _, kw := javaKeywords[out]; kw {
		return out + "_"
	}
	return out
}

func isASCIIJavaPackageFast(pkg string) bool {
	start := 0
	for i := 0; i <= len(pkg); i++ {
		if i == len(pkg) || pkg[i] == '.' {
			if !isASCIIJavaIdentFast(pkg[start:i]) {
				return false
			}
			start = i + 1
		}
	}
	return true
}

// SafePackageName sanitizes each dot-separated segment of a package name for
// Java source emission while preserving valid ASCII and Unicode packages.
func SafePackageName(pkg string) string {
	if pkg == "" {
		return ""
	}
	if isASCIIJavaPackageFast(pkg) {
		return pkg
	}
	if !strings.ContainsRune(pkg, '.') {
		return SafePackageSegment(pkg)
	}
	parts := strings.Split(pkg, ".")
	changed := false
	for i, part := range parts {
		safe := SafePackageSegment(part)
		if safe != part {
			parts[i] = safe
			changed = true
		}
	}
	if !changed {
		return pkg
	}
	return strings.Join(parts, ".")
}

func (f *ClassContext) GetAllImported() []string {
	imports := []string{}
	seen := map[string]struct{}{}
	f.BuildInLibsMap.ForEach(func(pkg string, classes []string) bool {
		if pkg == f.PackageName || pkg == "java.lang" {
			return true
		}
		for _, className := range classes {
			if f.SiblingClassAccessible != nil && pkg != f.PackageName && className != "*" {
				fullBin := strings.ReplaceAll(pkg+"."+className, ".", "/")
				if accessible, known := f.SiblingClassAccessible(fullBin); known && !accessible {
					continue
				}
			}
			// Named external members are referenced through their source owner, which is imported. A
			// flattened archive unit is imported by the same binary name used in its source declaration.
			if strings.Contains(className, "$") {
				// A digit-leading dollar-delimited component denotes an anonymous or local binary name. An
				// empty component can occur in a legal top-level identifier.
				if isAnonymousOrLocalBinaryName(className) {
					fullBin := strings.ReplaceAll(pkg+"."+className, ".", "/")
					if f.SiblingClassAccessible == nil {
						continue
					}
					if accessible, known := f.SiblingClassAccessible(fullBin); !known || !accessible {
						continue
					}
				}
				src, dotOK := binaryNestedNameToSource(className)

				stdlibOrLegacy := f.nestedTypeShouldDot(pkg, className)
				// stdlib nested types import the OUTER class (the reference uses the dotted Outer.Inner
				// spelling); this only applies when the name is dot-splittable (dotOK). A '$'-leading flat
				// unit (dotOK==false) keeps its flat name so the import matches the flat reference.
				if stdlibOrLegacy && dotOK {
					outer := src
					if i := strings.IndexByte(src, '.'); i >= 0 {
						outer = src[:i]
					}
					className = outer
					if f.SiblingClassAccessible != nil && pkg != f.PackageName {
						outerBin := strings.ReplaceAll(pkg+"."+className, ".", "/")
						if accessible, known := f.SiblingClassAccessible(outerBin); known && !accessible {
							continue
						}
					}
				}
				// Keep the flat binary name when the source declaration uses it.
			}
			imp := SafePackageName(pkg) + "." + className
			if _, dup := seen[imp]; dup {
				continue
			}
			seen[imp] = struct{}{}
			imports = append(imports, imp)
		}
		return true
	})
	// Sort imports for determinism: they are registered during dumping in traversal order, and some
	// paths (e.g. the enum DumpWithResolver) register types via Go-map iteration, so the registration
	// order varies run to run. Import order is semantically irrelevant to javac, so a stable lexical
	// sort removes that nondeterminism (and yields tidy alphabetical imports) without any delta impact.
	slices.Sort(imports)
	return imports
}

// ImportedSimpleName returns the package and single-type-import simple name
// that ShortTypeName would bind for a dotted binary type name. For an external
// dotted nested type (e.g. "java.util.Map$Entry"), this returns ("java.util", "Map").
func (f *ClassContext) ImportedSimpleName(dotted string) (string, string) {
	pkg, className := SplitPackageClassName(dotted)
	if className == "" {
		return pkg, ""
	}
	if className != "*" {
		className = SafeIdentifier(className)
	}
	if pkg != "" && strings.Contains(className, "$") && f.nestedTypeShouldDot(pkg, className) {
		if src, ok := binaryNestedNameToSource(className); ok {
			if i := strings.IndexByte(src, '.'); i >= 0 {
				return pkg, src[:i]
			}
			return pkg, src
		}
	}
	return pkg, className
}

func (f *ClassContext) Import(name string) {
	if f.DeclarationSourceName != nil {
		if _, known := f.DeclarationSourceName(name); known {
			return
		}
	}
	if f.KeySet == nil {
		f.KeySet = utils.NewSet[string]()
	}
	if f.BuildInLibsMap == nil {
		f.BuildInLibsMap = omap.NewEmptyOrderedMap[string, []string]()
	}
	pkg, className := SplitPackageClassName(name)
	if pkg == "" || pkg == "java.lang" {
		return
	}
	if className != "*" {
		className = SafeIdentifier(className)
		// External dotted nested types emit `import <pkg>.<outer>;` in GetAllImported.
		// Track and deduplicate by the outer simple name so a nested type like
		// java.util.Map$Entry collides properly with another package's Map
		// instead of emitting duplicate single-type imports for `Map`.
		if strings.Contains(className, "$") && f.nestedTypeShouldDot(pkg, className) {
			if src, ok := binaryNestedNameToSource(className); ok {
				outer := src
				if i := strings.IndexByte(src, '.'); i >= 0 {
					outer = src[:i]
				}
				className = outer
				name = pkg + "." + outer
			}
		}
		if f.KeySet.Has(className) {
			return
		}
		// JLS 7.5.1 forbids importing a non-accessible type from another package.
		if f.SiblingClassAccessible != nil && pkg != f.PackageName {
			fullBin := pkgClassInternal(pkg, className)
			if accessible, known := f.SiblingClassAccessible(fullBin); known && !accessible {
				return
			}
		}
	} else if f.KeySet.Has(className) {
		return
	}
	// One simple name can only bind one type per compilation unit (JLS 7.5.1).
	// When the reference inventory proved that another owner must take that
	// name -- its own qualified spelling is illegal -- this owner must not
	// bind it first and silently steal the reference.
	if owner := f.typeImportOwner(className); owner != "" {
		dotted := slashToDot(name)
		if dotted != owner && dotted != f.ClassName {
			return
		}
	}
	key, ok := f.BuildInLibsMap.Get(pkg)
	if ok {
		if slices.Contains(key, className) || slices.Contains(key, "*") {
			return
		}
	}
	f.BuildInLibsMap.Set(pkg, append(key, className))
	f.KeySet.Add(className)
}

// nestedTypeShouldDot selects source member spelling for external nested classes. Known
// emitted units keep their flattened names.
func (f *ClassContext) nestedTypeShouldDot(pkg, className string) bool {
	if f == nil {
		return isStdlibNestedDottedPackage(pkg)
	}
	if f.DeclarationSourceName != nil {
		binaryName := pkg + "." + className
		if source, known := f.DeclarationSourceName(binaryName); known {
			return source != binaryName
		}
	}
	if f.SiblingClassAccessible == nil && f.SiblingSuperTypes == nil {
		return isStdlibNestedDottedPackage(pkg)
	}
	// Keep the flattened spelling for same-package units unless declaration metadata supplied a
	// source member name.
	if pkg == f.PackageName {
		return false
	}
	fullBin := pkgClassInternal(pkg, className)
	outerClass := className
	if i := strings.IndexByte(className, '$'); i >= 0 {
		outerClass = className[:i]
	}
	// SiblingClassAccessible is backed by the archive-only resolver, unlike
	// SiblingSuperTypes which also knows JDK/dependency declarations. Only an
	// actual emitted sibling unit may use the flat `Outer$Inner` spelling.
	if f.SiblingClassAccessible != nil {
		if _, known := f.SiblingClassAccessible(fullBin); known {
			return false
		}
		if outerClass != className {
			if _, known := f.SiblingClassAccessible(pkgClassInternal(pkg, outerClass)); known {
				return false
			}
		}
		return true
	}
	// Without the archive-only callback there is no proof that a stdlib outer
	// class is one of the input's own flat units. SiblingSuperTypes may resolve
	// JDK classes from ambient metadata, which must not turn Map$Entry into a
	// flat reference.
	if isStdlibNestedDottedPackage(pkg) {
		return true
	}
	if f.SiblingSuperTypes != nil {
		if _, ok := f.SiblingSuperTypes(fullBin); ok {
			return false
		}
		if outerClass != className {
			if _, ok := f.SiblingSuperTypes(pkgClassInternal(pkg, outerClass)); ok {
				return false
			}
		}
	}
	return true
}

// isStdlibNestedDottedPackage supplies the platform fallback when member metadata is
// unavailable.
func isStdlibNestedDottedPackage(pkg string) bool {
	switch {
	case pkg == "java" || strings.HasPrefix(pkg, "java."):
		return true
	case pkg == "javax" || strings.HasPrefix(pkg, "javax."):
		return true
	case pkg == "jdk" || strings.HasPrefix(pkg, "jdk."):
		return true
	case pkg == "sun" || strings.HasPrefix(pkg, "sun."):
		return true
	case strings.HasPrefix(pkg, "com.sun."):
		return true
	case strings.HasPrefix(pkg, "org.w3c."):
		return true
	case strings.HasPrefix(pkg, "org.xml."):
		return true
	case strings.HasPrefix(pkg, "org.ietf."):
		return true
	case strings.HasPrefix(pkg, "org.omg."):
		return true
	}
	return false
}

func (f *ClassContext) ShortTypeName(name string) string {
	if f.DeclarationSourceName != nil {
		if source, known := f.DeclarationSourceName(name); known {
			// A flat sibling is emitted as its own top-level unit literally
			// named `Outer$Inner` and its source name is that same binary
			// spelling. Returning it verbatim would force a package-qualified
			// reference whose package root a field may obscure (JLS 6.5.5.1),
			// which no source can spell. Fall through to the ordinary
			// same-package shortening so the reference uses the flat simple
			// name, exactly like every other unit in the emitted family. A
			// nested source spelling (Outer.Inner) is still returned as is.
			dottedName := slashToDot(name)
			if source != dottedName {
				if rawPkg, _ := SplitPackageClassName(dottedName); rawPkg != "" {
					if safePkg := SafePackageName(rawPkg); safePkg != rawPkg && strings.HasPrefix(source, rawPkg+".") {
						return safePkg + source[len(rawPkg):]
					}
				}
				return source
			}
		}
	}
	pkg, className := SplitPackageClassName(name)
	className = SafeIdentifier(className)
	if pkg == "" {
		return className
	}
	// A source member reference uses a dotted name and imports the outer declaration. A flattened
	// archive class can be referenced by its emitted binary name.
	dotted := className
	if strings.Contains(className, "$") && f.nestedTypeShouldDot(pkg, className) {
		if src, ok := binaryNestedNameToSource(className); ok {
			dotted = src
		}
	}
	first := dotted
	if idx := strings.IndexByte(dotted, '.'); idx >= 0 {
		first = dotted[:idx]
	}
	if f.LexicalTypeNames[first] || f.IsTypeParam(first) {
		// A qualified class identity and a same-spelled formal are different
		// declarations. Keep the class qualified where shortening would bind
		// to the formal; bare type-variable inputs returned above stay bare.
		return SafePackageName(pkg) + "." + dotted
	}
	if inherited := f.InheritedMemberTypes[first]; inherited != "" && dotToSlash(name) != inherited {
		// A member type inherited from a supertype is in scope throughout the
		// class body and shadows any imported or same-package type of the same
		// simple name (JLS 6.4.1, 8.5). Only the qualified spelling is stable.
		return SafePackageName(pkg) + "." + dotted
	}
	importName := name
	importSimple := className
	if dotted != className {
		importSimple = first
		importName = pkg + "." + first
	}
	if pkg == f.PackageName || pkg == "java.lang" {
		// A same-package (or java.lang) type is normally reachable by its bare simple name with no
		// import. But when this class ALSO references a DIFFERENT-package type of the same simple name,
		// that type gets a single-type-import which SHADOWS the same-package/java.lang one, so the bare
		// name would bind to the wrong type. In that case emit the fully-qualified name instead. The
		// clashing set is precomputed from the constant pool by the dumper (render-order independent).
		if f.SamePkgFQNames != nil && f.SamePkgFQNames[importSimple] {
			// Package a.k is not a package qualifier when type a is in scope.
			// Keep the same-package simple name and leave the foreign type qualified.
			if pkg == f.PackageName && f.packageNameObscured() {
				return dotted
			}
			return SafePackageName(pkg) + "." + dotted
		}
		// Runtime lowering can introduce a platform owner absent from the
		// original CP. Check its declaration identity too, rather than relying
		// on the precomputed inventory of original type references.
		if pkg == "java.lang" && f.InvocationMetadata != nil {
			own := importSimple
			if prefix := f.internalPackagePrefix(); prefix != "" {
				own = prefix + importSimple
			}
			if declaration, known := f.InvocationMetadata(own); known && declaration.Name == own {
				return SafePackageName(pkg) + "." + dotted
			}
		}
		return dotted
	}
	// Several referenced types share this simple name and one of them cannot be
	// spelled fully qualified because its package root is a type in scope (JLS
	// 6.5.5.1). That owner must take the single-type import; every other owner
	// stays fully qualified (legal, or it would be the forced one).
	if owner := f.typeImportOwner(importSimple); owner != "" {
		if owner == importName {
			f.Import(importName)
			return dotted
		}
		return SafePackageName(pkg) + "." + dotted
	}
	if f.SamePkgFQNames != nil && f.SamePkgFQNames[importSimple] && f.packageNameObscured() {
		return SafePackageName(pkg) + "." + dotted
	}
	f.Import(importName)
	if f.BuildInLibsMap == nil {
		f.BuildInLibsMap = omap.NewEmptyOrderedMap[string, []string]()
	}
	libs := f.BuildInLibsMap.GetMust(pkg)
	if len(libs) > 0 && (slices.Contains(libs, importSimple) || libs[0] == "*") {
		return dotted
	}
	//f.BuildInLibsMap.Set(pkg, append(f.BuildInLibsMap.GetMust(pkg), className))
	return SafePackageName(pkg) + "." + dotted
}

// binaryNestedNameToSource converts eligible dollar-delimited member names to dotted source
// names. Empty components, digit-leading components, and Java keywords or otherwise
// non-identifier components are ineligible because dotting them yields invalid Java syntax.
// isAnonymousOrLocalBinaryName identifies the digit-leading components that prevent import.
func isAnonymousOrLocalBinaryName(className string) bool {
	for _, p := range strings.Split(className, "$") {
		if p != "" && p[0] >= '0' && p[0] <= '9' {
			return true
		}
	}
	return false
}

func binaryNestedNameToSource(className string) (string, bool) {
	if !strings.Contains(className, "$") {
		return className, false
	}
	parts := strings.Split(className, "$")
	for _, p := range parts {
		if p == "" || SafeIdentifier(p) != p {
			return className, false
		}
	}
	return strings.Join(parts, "."), true
}

func SplitPackageClassName(s string) (string, string) {
	idx := strings.LastIndexByte(s, '.')
	if idx < 0 {
		return "", s
	}
	return s[:idx], s[idx+1:]
}

// CloneForRetry isolates mutable source-rendering state. Resolver functions and the
// monotonic request budget are shared intentionally.
func (f *ClassContext) CloneForRetry() *ClassContext {
	if f == nil {
		return nil
	}
	out := *f
	if f.SourceRendering != nil {
		state := *f.SourceRendering
		out.SourceRendering = &state
	}
	out.Arguments = append([]string(nil), f.Arguments...)
	out.TypeParams = append([]string(nil), f.TypeParams...)
	out.ClassTypeParams = append([]string(nil), f.ClassTypeParams...)
	out.LexicalTypeParamSignatures = append([]string(nil), f.LexicalTypeParamSignatures...)
	out.InjectedTypeParamBounds = maps.Clone(f.InjectedTypeParamBounds)
	out.FieldTypeVars = maps.Clone(f.FieldTypeVars)
	out.FieldSignatures = maps.Clone(f.FieldSignatures)
	out.MethodSignatures = maps.Clone(f.MethodSignatures)
	out.MethodSignaturesByDesc = maps.Clone(f.MethodSignaturesByDesc)
	out.MethodDescriptors = maps.Clone(f.MethodDescriptors)
	out.PoolMethodDescriptors = maps.Clone(f.PoolMethodDescriptors)
	out.sameArityOverloadMemo = maps.Clone(f.sameArityOverloadMemo)
	out.ConstructorSignatures = maps.Clone(f.ConstructorSignatures)
	out.ConstructorSignaturesByDesc = maps.Clone(f.ConstructorSignaturesByDesc)
	out.RawEraseTypeVars = maps.Clone(f.RawEraseTypeVars)
	out.StandaloneEraseTypeVars = maps.Clone(f.StandaloneEraseTypeVars)
	out.ForceParamEraseTypeVars = maps.Clone(f.ForceParamEraseTypeVars)
	out.SamePkgFQNames = maps.Clone(f.SamePkgFQNames)
	out.typeImportOwners = maps.Clone(f.typeImportOwners)
	out.LexicalTypeNames = maps.Clone(f.LexicalTypeNames)
	out.InheritedMemberTypes = maps.Clone(f.InheritedMemberTypes)
	out.StaticMethodImports = f.StaticMethodImports.Clone()
	out.staticImportScopeMemo = maps.Clone(f.staticImportScopeMemo)
	out.ImplicitLambdaParamIDs = maps.Clone(f.ImplicitLambdaParamIDs)
	out.lexicalErasureNoScope = nil
	out.lexicalErasureScoped = nil
	out.BuildInLibsMap = f.BuildInLibsMap.Copy()
	if out.BuildInLibsMap != nil {
		out.BuildInLibsMap.ForEach(func(k string, v []string) bool { out.BuildInLibsMap.Set(k, append([]string(nil), v...)); return true })
	}
	if f.KeySet != nil {
		out.KeySet = utils.NewSet[string](f.KeySet.List())
	}
	return &out
}

const maxLexicalErasureMemoEntries = 4096

type lexicalErasureResult struct {
	erased string
	ok     bool
}

// LookupLexicalMethodErasure retrieves a cached pure signature-erasure result
// keyed strictly by its exact string inputs.
func (f *ClassContext) LookupLexicalMethodErasure(owner, sig, scopesKey string) (string, bool, bool) {
	if f == nil {
		return "", false, false
	}
	if scopesKey == "" {
		if f.lexicalErasureNoScope == nil {
			return "", false, false
		}
		res, hit := f.lexicalErasureNoScope[[2]string{owner, sig}]
		return res.erased, res.ok, hit
	}
	if f.lexicalErasureScoped == nil {
		return "", false, false
	}
	res, hit := f.lexicalErasureScoped[[3]string{owner, sig, scopesKey}]
	return res.erased, res.ok, hit
}

// StoreLexicalMethodErasure records a pure signature-erasure result up to a
// fixed per-context entry cap.
func (f *ClassContext) StoreLexicalMethodErasure(owner, sig, scopesKey, erased string, ok bool) {
	if f == nil {
		return
	}
	if scopesKey == "" {
		if f.lexicalErasureNoScope == nil {
			f.lexicalErasureNoScope = make(map[[2]string]lexicalErasureResult, 16)
		}
		if len(f.lexicalErasureNoScope) < maxLexicalErasureMemoEntries {
			f.lexicalErasureNoScope[[2]string{owner, sig}] = lexicalErasureResult{erased: erased, ok: ok}
		}
		return
	}
	if f.lexicalErasureScoped == nil {
		f.lexicalErasureScoped = make(map[[3]string]lexicalErasureResult, 16)
	}
	if len(f.lexicalErasureScoped) < maxLexicalErasureMemoEntries {
		f.lexicalErasureScoped[[3]string{owner, sig, scopesKey}] = lexicalErasureResult{erased: erased, ok: ok}
	}
}

// PreservesJava8Identifier is a source-certificate check, not a naming repair.
// Native Java8 reconstruction needs the original name to survive both rendering
// and the Java8 compiler alphabet. A renderer accepting a newer Unicode letter
// does not establish compatibility with that older compiler protocol.
func PreservesJava8Identifier(name string) bool {
	if name == "" || SafeIdentifier(name) != name {
		return false
	}
	for i, r := range name {
		bits := java8IdentifierBits(r)
		if i == 0 && bits&1 == 0 || i > 0 && bits&2 == 0 {
			return false
		}
	}
	return true
}
