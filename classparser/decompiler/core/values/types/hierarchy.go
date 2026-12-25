package types

import (
	"strings"
)

// hierarchy.go 是 Phase 2 的类型层级/LUB 设施。反编译器此前完全没有类层级查询: 条件表达式/相位合并
// 求公共类型时, MergeTypes 对「两个不同引用类型」只能退回第一臂类型 (types[0]), 于是
//
//	List x = cond ? new ArrayList() : Collections.EMPTY_LIST;  // 误定型 ArrayList -> javac 拒绝
//	Number n = cond ? intVal : longVal;                        // 误定型 Integer -> javac 拒绝
//
// 这里用一张「高频 JDK 类型 -> 直接父类型」小表算最近公共祖先 (least upper bound), 给出能容纳每个臂的
// 声明类型。表是保守的: 任一臂不在表内, 或 LUB 退化到 Object, 都放弃 (回退旧的首臂行为), 把作用面收在
// 我们确切知道层级关系的 JDK 类型上。jar 内自定义类型的层级 (需 resolver 读 super/interfaces) 留待后续
// 阶段按需接入。。

// jdkSuperEdges maps a dot-form FQN to its DIRECT supertypes (superclass first, then key interfaces)
// for the high-frequency JDK families the decompiler must merge. Every chain terminates at
// java.lang.Object, so any two in-table types share at least Object.
var jdkSuperEdges = map[string][]string{
	// Number family (the EnumSchema Integer/Long/BigInteger -> Number LUB).
	"java.lang.Integer":                         {"java.lang.Number", "java.lang.Comparable"},
	"java.lang.Long":                            {"java.lang.Number", "java.lang.Comparable"},
	"java.lang.Short":                           {"java.lang.Number", "java.lang.Comparable"},
	"java.lang.Byte":                            {"java.lang.Number", "java.lang.Comparable"},
	"java.lang.Double":                          {"java.lang.Number", "java.lang.Comparable"},
	"java.lang.Float":                           {"java.lang.Number", "java.lang.Comparable"},
	"java.math.BigInteger":                      {"java.lang.Number", "java.lang.Comparable"},
	"java.math.BigDecimal":                      {"java.lang.Number", "java.lang.Comparable"},
	"java.util.concurrent.atomic.AtomicInteger": {"java.lang.Number"},
	"java.util.concurrent.atomic.AtomicLong":    {"java.lang.Number"},
	"java.lang.Number":                          {"java.lang.Object"},

	// CharSequence family.
	"java.lang.String":        {"java.lang.CharSequence", "java.lang.Comparable"},
	"java.lang.StringBuilder": {"java.lang.CharSequence"},
	"java.lang.StringBuffer":  {"java.lang.CharSequence"},
	"java.lang.CharSequence":  {"java.lang.Object"},

	// The collection hierarchy supplies common source types for local joins.
	"java.util.ArrayList":              {"java.util.AbstractList", "java.util.List", "java.util.RandomAccess"},
	"java.util.LinkedList":             {"java.util.AbstractSequentialList", "java.util.List", "java.util.Deque"},
	"java.util.Vector":                 {"java.util.AbstractList", "java.util.List", "java.util.RandomAccess"},
	"java.util.Stack":                  {"java.util.Vector"},
	"java.util.AbstractList":           {"java.util.AbstractCollection", "java.util.List"},
	"java.util.AbstractSequentialList": {"java.util.AbstractList"},
	"java.util.AbstractCollection":     {"java.util.Collection"},
	"java.util.HashSet":                {"java.util.AbstractSet", "java.util.Set"},
	"java.util.LinkedHashSet":          {"java.util.HashSet", "java.util.Set"},
	"java.util.TreeSet":                {"java.util.AbstractSet", "java.util.SortedSet"},
	"java.util.AbstractSet":            {"java.util.AbstractCollection", "java.util.Set"},
	"java.util.SortedSet":              {"java.util.Set"},
	"java.util.List":                   {"java.util.Collection"},
	"java.util.Set":                    {"java.util.Collection"},
	"java.util.Queue":                  {"java.util.Collection"},
	"java.util.Deque":                  {"java.util.Queue"},
	"java.util.Collection":             {"java.lang.Iterable"},
	"java.lang.Iterable":               {"java.lang.Object"},
	"java.util.RandomAccess":           {"java.lang.Object"},

	// Map family.
	"java.util.HashMap":       {"java.util.AbstractMap", "java.util.Map"},
	"java.util.LinkedHashMap": {"java.util.HashMap", "java.util.Map"},
	"java.util.TreeMap":       {"java.util.AbstractMap", "java.util.SortedMap"},
	"java.util.Hashtable":     {"java.util.Dictionary", "java.util.Map"},
	"java.util.Properties":    {"java.util.Hashtable"},
	"java.util.AbstractMap":   {"java.util.Map"},
	"java.util.SortedMap":     {"java.util.Map"},
	"java.util.Dictionary":    {"java.lang.Object"},
	"java.util.Map":           {"java.lang.Object"},

	// Method, Field and Constructor implement Member and extend AccessibleObject. Use Member for
	// joins that consume the common member accessors.
	"java.lang.reflect.Method":             {"java.lang.reflect.Executable"},
	"java.lang.reflect.Field":              {"java.lang.reflect.Member"},
	"java.lang.reflect.Constructor":        {"java.lang.reflect.Executable"},
	"java.lang.reflect.Executable":         {"java.lang.reflect.Member"},
	"java.lang.reflect.Member":             {"java.lang.Object"},
	"java.lang.Class":                      {"java.lang.reflect.Type", "java.lang.reflect.GenericDeclaration", "java.lang.reflect.AnnotatedElement", "java.io.Serializable"},
	"java.lang.reflect.Type":               {"java.lang.Object"},
	"java.lang.reflect.GenericDeclaration": {"java.lang.reflect.AnnotatedElement"},
	"java.lang.reflect.AnnotatedElement":   {"java.lang.Object"},
	"java.io.Serializable":                 {"java.lang.Object"},

	// Stream decorators preserve a common abstract stream base across assignments to one local.
	"java.io.FilterInputStream":          {"java.io.InputStream"},
	"java.io.BufferedInputStream":        {"java.io.FilterInputStream"},
	"java.io.DataInputStream":            {"java.io.FilterInputStream"},
	"java.io.PushbackInputStream":        {"java.io.FilterInputStream"},
	"java.io.InflaterInputStream":        {"java.io.FilterInputStream"},
	"java.util.zip.InflaterInputStream":  {"java.io.FilterInputStream"},
	"java.util.zip.GZIPInputStream":      {"java.util.zip.InflaterInputStream"},
	"java.util.zip.ZipInputStream":       {"java.util.zip.InflaterInputStream"},
	"java.util.zip.CheckedInputStream":   {"java.io.FilterInputStream"},
	"java.io.ByteArrayInputStream":       {"java.io.InputStream"},
	"java.io.FileInputStream":            {"java.io.InputStream"},
	"java.io.SequenceInputStream":        {"java.io.InputStream"},
	"java.io.ObjectInputStream":          {"java.io.InputStream"},
	"java.io.InputStream":                {"java.lang.Object"},
	"java.io.FilterOutputStream":         {"java.io.OutputStream"},
	"java.io.BufferedOutputStream":       {"java.io.FilterOutputStream"},
	"java.io.DataOutputStream":           {"java.io.FilterOutputStream"},
	"java.io.PrintStream":                {"java.io.FilterOutputStream"},
	"java.util.zip.DeflaterOutputStream": {"java.io.FilterOutputStream"},
	"java.util.zip.GZIPOutputStream":     {"java.util.zip.DeflaterOutputStream"},
	"java.io.ByteArrayOutputStream":      {"java.io.OutputStream"},
	"java.io.FileOutputStream":           {"java.io.OutputStream"},
	"java.io.ObjectOutputStream":         {"java.io.OutputStream"},
	"java.io.OutputStream":               {"java.lang.Object"},
	"java.io.BufferedReader":             {"java.io.Reader"},
	"java.io.InputStreamReader":          {"java.io.Reader"},
	"java.io.FileReader":                 {"java.io.InputStreamReader"},
	"java.io.CharArrayReader":            {"java.io.Reader"},
	"java.io.StringReader":               {"java.io.Reader"},
	"java.io.FilterReader":               {"java.io.Reader"},
	"java.io.PushbackReader":             {"java.io.FilterReader"},
	"java.io.Reader":                     {"java.lang.Object"},
	"java.io.BufferedWriter":             {"java.io.Writer"},
	"java.io.OutputStreamWriter":         {"java.io.Writer"},
	"java.io.FileWriter":                 {"java.io.OutputStreamWriter"},
	"java.io.PrintWriter":                {"java.io.Writer"},
	"java.io.CharArrayWriter":            {"java.io.Writer"},
	"java.io.StringWriter":               {"java.io.Writer"},
	"java.io.FilterWriter":               {"java.io.Writer"},
	"java.io.Writer":                     {"java.lang.Object"},

	// Throwable family: try/catch (and multi-catch) handlers store their caught exception into ONE JVM
	// slot; the post-catch read is a single logical `Throwable`/superclass variable whose type is the
	// LUB of the caught types. Enough of the common exception hierarchy to compute those LUBs (every
	// chain terminates at java.lang.Throwable, then Object).
	"java.lang.Throwable":                              {"java.lang.Object"},
	"java.lang.Exception":                              {"java.lang.Throwable"},
	"java.lang.Error":                                  {"java.lang.Throwable"},
	"java.lang.AssertionError":                         {"java.lang.Error"},
	"java.lang.ThreadDeath":                            {"java.lang.Error"},
	"java.lang.LinkageError":                           {"java.lang.Error"},
	"java.lang.BootstrapMethodError":                   {"java.lang.LinkageError"},
	"java.lang.ClassCircularityError":                  {"java.lang.LinkageError"},
	"java.lang.ClassFormatError":                       {"java.lang.LinkageError"},
	"java.lang.UnsupportedClassVersionError":           {"java.lang.ClassFormatError"},
	"java.lang.ExceptionInInitializerError":            {"java.lang.LinkageError"},
	"java.lang.IncompatibleClassChangeError":           {"java.lang.LinkageError"},
	"java.lang.AbstractMethodError":                    {"java.lang.IncompatibleClassChangeError"},
	"java.lang.IllegalAccessError":                     {"java.lang.IncompatibleClassChangeError"},
	"java.lang.InstantiationError":                     {"java.lang.IncompatibleClassChangeError"},
	"java.lang.NoSuchFieldError":                       {"java.lang.IncompatibleClassChangeError"},
	"java.lang.NoSuchMethodError":                      {"java.lang.IncompatibleClassChangeError"},
	"java.lang.NoClassDefFoundError":                   {"java.lang.LinkageError"},
	"java.lang.UnsatisfiedLinkError":                   {"java.lang.LinkageError"},
	"java.lang.VerifyError":                            {"java.lang.LinkageError"},
	"java.lang.VirtualMachineError":                    {"java.lang.Error"},
	"java.lang.InternalError":                          {"java.lang.VirtualMachineError"},
	"java.lang.OutOfMemoryError":                       {"java.lang.VirtualMachineError"},
	"java.lang.StackOverflowError":                     {"java.lang.VirtualMachineError"},
	"java.lang.UnknownError":                           {"java.lang.VirtualMachineError"},
	"java.lang.RuntimeException":                       {"java.lang.Exception"},
	"java.lang.IllegalArgumentException":               {"java.lang.RuntimeException"},
	"java.lang.IllegalStateException":                  {"java.lang.RuntimeException"},
	"java.lang.NullPointerException":                   {"java.lang.RuntimeException"},
	"java.lang.IndexOutOfBoundsException":              {"java.lang.RuntimeException"},
	"java.lang.ArrayIndexOutOfBoundsException":         {"java.lang.IndexOutOfBoundsException"},
	"java.lang.StringIndexOutOfBoundsException":        {"java.lang.IndexOutOfBoundsException"},
	"java.lang.ClassCastException":                     {"java.lang.RuntimeException"},
	"java.lang.NumberFormatException":                  {"java.lang.IllegalArgumentException"},
	"java.lang.ArithmeticException":                    {"java.lang.RuntimeException"},
	"java.lang.UnsupportedOperationException":          {"java.lang.RuntimeException"},
	"java.lang.SecurityException":                      {"java.lang.RuntimeException"},
	"java.lang.NegativeArraySizeException":             {"java.lang.RuntimeException"},
	"java.lang.ArrayStoreException":                    {"java.lang.RuntimeException"},
	"java.lang.TypeNotPresentException":                {"java.lang.RuntimeException"},
	"java.lang.EnumConstantNotPresentException":        {"java.lang.RuntimeException"},
	"java.util.NoSuchElementException":                 {"java.lang.RuntimeException"},
	"java.util.ConcurrentModificationException":        {"java.lang.RuntimeException"},
	"java.util.EmptyStackException":                    {"java.lang.RuntimeException"},
	"java.util.MissingResourceException":               {"java.lang.RuntimeException"},
	"java.util.regex.PatternSyntaxException":           {"java.lang.IllegalArgumentException"},
	"java.nio.BufferOverflowException":                 {"java.lang.RuntimeException"},
	"java.nio.BufferUnderflowException":                {"java.lang.RuntimeException"},
	"java.util.concurrent.CancellationException":       {"java.lang.IllegalStateException"},
	"java.lang.InterruptedException":                   {"java.lang.Exception"},
	"java.lang.ClassNotFoundException":                 {"java.lang.ReflectiveOperationException"},
	"java.lang.CloneNotSupportedException":             {"java.lang.Exception"},
	"java.lang.ReflectiveOperationException":           {"java.lang.Exception"},
	"java.lang.NoSuchMethodException":                  {"java.lang.ReflectiveOperationException"},
	"java.lang.NoSuchFieldException":                   {"java.lang.ReflectiveOperationException"},
	"java.lang.IllegalAccessException":                 {"java.lang.ReflectiveOperationException"},
	"java.lang.InstantiationException":                 {"java.lang.ReflectiveOperationException"},
	"java.lang.reflect.InvocationTargetException":      {"java.lang.ReflectiveOperationException"},
	"java.io.IOException":                              {"java.lang.Exception"},
	"java.io.FileNotFoundException":                    {"java.io.IOException"},
	"java.io.EOFException":                             {"java.io.IOException"},
	"java.io.InterruptedIOException":                   {"java.io.IOException"},
	"java.io.UTFDataFormatException":                   {"java.io.IOException"},
	"java.io.UnsupportedEncodingException":             {"java.io.IOException"},
	"java.io.ObjectStreamException":                    {"java.io.IOException"},
	"java.nio.channels.ClosedChannelException":         {"java.io.IOException"},
	"java.nio.charset.CharacterCodingException":        {"java.io.IOException"},
	"java.net.SocketException":                         {"java.io.IOException"},
	"java.net.UnknownHostException":                    {"java.io.IOException"},
	"java.net.MalformedURLException":                   {"java.io.IOException"},
	"java.net.ProtocolException":                       {"java.io.IOException"},
	"java.net.SocketTimeoutException":                  {"java.io.InterruptedIOException"},
	"java.io.UncheckedIOException":                     {"java.lang.RuntimeException"},
	"java.util.concurrent.ExecutionException":          {"java.lang.Exception"},
	"java.util.concurrent.TimeoutException":            {"java.lang.Exception"},
	"java.util.concurrent.BrokenBarrierException":      {"java.lang.Exception"},
	"java.security.GeneralSecurityException":           {"java.lang.Exception"},
	"java.security.ProviderException":                  {"java.lang.RuntimeException"},
	"java.security.NoSuchAlgorithmException":           {"java.security.GeneralSecurityException"},
	"java.security.NoSuchProviderException":            {"java.security.GeneralSecurityException"},
	"java.security.KeyException":                       {"java.security.GeneralSecurityException"},
	"java.security.InvalidKeyException":                {"java.security.KeyException"},
	"java.security.SignatureException":                 {"java.security.GeneralSecurityException"},
	"java.security.DigestException":                    {"java.security.GeneralSecurityException"},
	"java.security.KeyStoreException":                  {"java.security.GeneralSecurityException"},
	"java.security.UnrecoverableEntryException":        {"java.security.GeneralSecurityException"},
	"java.security.UnrecoverableKeyException":          {"java.security.UnrecoverableEntryException"},
	"java.security.InvalidAlgorithmParameterException": {"java.security.GeneralSecurityException"},
	"java.security.spec.InvalidKeySpecException":       {"java.security.GeneralSecurityException"},
	"java.security.spec.InvalidParameterSpecException": {"java.security.GeneralSecurityException"},
	"java.security.cert.CertificateException":          {"java.security.GeneralSecurityException"},
	"javax.crypto.BadPaddingException":                 {"java.security.GeneralSecurityException"},
	"javax.crypto.IllegalBlockSizeException":           {"java.security.GeneralSecurityException"},
	"javax.crypto.NoSuchPaddingException":              {"java.security.GeneralSecurityException"},
	"javax.crypto.ShortBufferException":                {"java.security.GeneralSecurityException"},
	"javax.security.auth.DestroyFailedException":       {"java.lang.Exception"},
	"java.sql.SQLException":                            {"java.lang.Exception"},
	"java.text.ParseException":                         {"java.lang.Exception"},
	"java.net.URISyntaxException":                      {"java.lang.Exception"},
	"java.util.zip.DataFormatException":                {"java.lang.Exception"},

	// Interfaces that bottom out at Object.
	"java.lang.Comparable": {"java.lang.Object"},
}

// throwableRootedTypes is the set of hierarchy-table entries whose chain terminates at
// java.lang.Throwable (below Object). isThrowableRooted uses it to gate the Throwable-family
// supertype-arm merge, so widening a caught-exception slot to its LUB never touches a non-exception type.
var throwableRootedTypes = func() map[string]bool {
	roots := map[string]bool{"java.lang.Throwable": true}
	// Fixed-point closure over jdkSuperEdges: a type is Throwable-rooted if any of its supertypes is.
	for changed := true; changed; {
		changed = false
		for name, sups := range jdkSuperEdges {
			if roots[name] {
				continue
			}
			for _, s := range sups {
				if roots[s] {
					roots[name] = true
					changed = true
					break
				}
			}
		}
	}
	return roots
}()

// IsThrowableRooted reports whether the dot-form FQN is a known java.lang.Throwable subtype (per the
// hierarchy table). Used to restrict the exception-catch-slot supertype-arm merge to genuine Throwable
// types, where widening a merged catch variable to its LUB is always safe (its uses are Throwable-level:
// instanceof / cast / getMessage / getCause / rethrow).
// KnownPlatformSuperTypes exposes only the finite canonical platform parent
// table used by the type solver. It supplies ancestry, never a complete method
// declaration table; callers must not use it as invocation/member evidence.
func KnownPlatformSuperTypes(fqn string) ([]string, bool) {
	parents, known := jdkSuperEdges[fqn]
	return append([]string(nil), parents...), known
}

func IsThrowableRooted(fqn string) bool {
	return throwableRootedTypes[fqn]
}

// jdkInterfaceSet marks which table entries are interfaces, so the LUB tie-break can prefer a concrete
// superclass (Number) over an equally-near interface (Comparable) when both are common ancestors.
var jdkInterfaceSet = map[string]bool{
	"java.lang.Comparable":     true,
	"java.lang.CharSequence":   true,
	"java.lang.Iterable":       true,
	"java.util.Collection":     true,
	"java.util.List":           true,
	"java.util.Set":            true,
	"java.util.SortedSet":      true,
	"java.util.Queue":          true,
	"java.util.Deque":          true,
	"java.util.Map":            true,
	"java.util.SortedMap":      true,
	"java.util.RandomAccess":   true,
	"java.lang.reflect.Member": true,
}

// ancestorDepths returns the BFS distance from `name` to each of its (reflexive) ancestors, or nil if
// `name` is an unknown type (not in the table and not Object). Used to score common ancestors.
func ancestorDepths(name string) map[string]int {
	if name != "java.lang.Object" {
		if _, ok := jdkSuperEdges[name]; !ok {
			return nil
		}
	}
	depth := map[string]int{name: 0}
	queue := []string{name}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, sup := range jdkSuperEdges[cur] {
			if _, seen := depth[sup]; !seen {
				depth[sup] = depth[cur] + 1
				queue = append(queue, sup)
			}
		}
	}
	return depth
}

// commonSuperName returns the nearest common ancestor (least upper bound) of two dot-FQN types, by
// minimum combined BFS depth. Ties prefer a concrete class over an interface, then the
// lexicographically smaller name for determinism. Returns "" when either type is unknown.
func commonSuperName(a, b string) string {
	if a == b {
		return a
	}
	da := ancestorDepths(a)
	db := ancestorDepths(b)
	if da == nil || db == nil {
		return ""
	}
	best := ""
	bestScore := 1 << 30
	bestIsClass := false
	for anc, d1 := range da {
		d2, ok := db[anc]
		if !ok {
			continue
		}
		score := d1 + d2
		isClass := !jdkInterfaceSet[anc]
		better := false
		switch {
		case best == "":
			better = true
		case score < bestScore:
			better = true
		case score == bestScore:
			if isClass != bestIsClass {
				better = isClass // prefer concrete class
			} else {
				better = anc < best // deterministic tie-break
			}
		}
		if better {
			best, bestScore, bestIsClass = anc, score, isClass
		}
	}
	return best
}

// classNameOf extracts a non-array class FQN from a JavaType, or ("",false) for primitives/arrays/
// non-class types (which have no hierarchy here and must fall back to the legacy merge).
func classNameOf(t JavaType) (string, bool) {
	if t == nil || t.IsArray() {
		return "", false
	}
	if jc, ok := t.RawType().(*JavaClass); ok && jc.Name != "" {
		return jc.Name, true
	}
	if jp, ok := t.RawType().(*JavaPrimer); ok && jp != nil && jp.Name == JavaString {
		return "java.lang.String", true
	}
	return "", false
}

// RawClassFQN returns the erasure FQN of a class or parameterized type
// (`Constructor<?>` → `java.lang.reflect.Constructor`). Sibling LUB via classNameOf
// still ignores parameterized types (Constructor<?> vs Method used to miss Member);
// the Method|Constructor → Executable merge peels through this helper instead.
func RawClassFQN(t JavaType) (string, bool) {
	if n, ok := classNameOf(t); ok {
		return n, true
	}
	if t == nil || t.IsArray() {
		return "", false
	}
	if p, ok := t.RawType().(*JavaParameterizedType); ok && p.RawClassName != "" {
		return p.RawClassName, true
	}
	return "", false
}

// ReflectExecKind classifies a type as the Method / Constructor / Executable family
// (raw or parameterized, FQN or short name). Empty if none of those.
func ReflectExecKind(t JavaType) string {
	n, ok := RawClassFQN(t)
	if !ok {
		return ""
	}
	if i := strings.IndexByte(n, '<'); i >= 0 {
		n = n[:i]
	}
	switch n {
	case "java.lang.reflect.Executable", "Executable":
		return "Executable"
	case "java.lang.reflect.Constructor", "Constructor":
		return "Constructor"
	case "java.lang.reflect.Method", "Method":
		return "Method"
	}
	return ""
}

// commonSuperType computes a declared type that accepts every arm: the least upper bound across all
// arms via the JDK hierarchy table. Returns nil (caller keeps the legacy first-arm fallback) when any
// arm is not a known JDK class or when the LUB degrades to Object (avoids widening regressions where
// the result is later dereferenced for a more specific member). Gated by legacy option.
func commonSuperType(arms []JavaType) JavaType {
	return commonSuperTypeVia(arms, nil)
}

func commonSuperTypeVia(arms []JavaType, provider SuperTypeProvider) JavaType {

	if lub, ok, unknown := joinArrayTypes(arms, provider); ok {
		if unknown || lub == nil || isJavaLangObject(lub) {
			return nil
		}
		return lub
	}
	name := ""
	have := false
	for _, t := range arms {
		if isNullType(t) {
			continue
		}
		n, ok := classNameOf(t)
		if !ok {
			if n, ok = RawClassFQN(t); !ok {
				return nil
			}
		}
		if !have {
			name, have = n, true
			continue
		}
		prev := name
		name = commonSuperName(name, n)
		if name == "" && provider != nil {
			if joined := joinNamedWithProvider(prev, n, provider); joined != "" && joined != "java.lang.Object" {
				name = joined
				continue
			}
			return nil
		}
		if name == "" || name == "java.lang.Object" {
			return nil
		}
	}
	if !have || name == "java.lang.Object" || name == "" {
		return nil
	}
	return NewJavaClass(name)
}

func joinNamedWithProvider(a, b string, provider SuperTypeProvider) string {
	if a == "" || b == "" || provider == nil {
		return ""
	}
	got := BridgedCommonSuperType(NewJavaClass(a), NewJavaClass(b), provider)
	n, ok := classNameOf(got)
	if !ok {
		return ""
	}
	return n
}

// CommonSuperType is the exported two-argument LUB used by phi/ternary type merging outside this
// package (Phase 1c phi declaration typing). It returns nil when no useful (sub-Object) LUB exists.
func CommonSuperType(a, b JavaType) JavaType {
	return commonSuperType([]JavaType{a, b})
}

// CommonSuperTypeVia is the provider-aware declaration LUB. Unknown hierarchy
// does not collapse to the first concrete arm.
func CommonSuperTypeVia(a, b JavaType, provider SuperTypeProvider) JavaType {
	return commonSuperTypeVia([]JavaType{a, b}, provider)
}
