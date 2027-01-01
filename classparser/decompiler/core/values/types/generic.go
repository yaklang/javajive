package types

import (
	"fmt"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
)

// JavaParameterizedType represents a parameterized (generic) class type, e.g.
// BiFunction<Integer, Integer, Integer>. It wraps a raw class name and carries
// concrete type arguments recovered from the Signature attribute.
type NestedTypeSegment struct {
	BinaryName string
	TypeArgs   []JavaType
}

type JavaParameterizedType struct {
	OwnerSegments []NestedTypeSegment
	RawClassName  string
	TypeArgs      []JavaType
}

func NewParameterizedType(rawClassName string, typeArgs []JavaType) JavaType {
	return newJavaTypeWrap(&JavaParameterizedType{
		RawClassName: rawClassName,
		TypeArgs:     typeArgs,
	})
}

func (j *JavaParameterizedType) String(funcCtx *class_context.ClassContext) string {
	base := funcCtx.ShortTypeName(j.RawClassName)
	// A member of a raw generic owner is itself raw (JLS 4.8). Applying
	// hidden-formal erasure only to the final segment can invent an owner
	// instantiation from an erased bound, or form an illegal partially raw
	// member. Check the complete original owner path before source spelling.
	if funcCtx.HasRawEraseTypeVars() {
		for _, segment := range j.OwnerSegments {
			for _, arg := range segment.TypeArgs {
				if argRefsRawEraseVar(arg, funcCtx) {
					return base
				}
			}
		}
	}
	if len(j.OwnerSegments) > 1 && funcCtx.DeclarationSourceName != nil {
		if source, known := funcCtx.DeclarationSourceName(j.RawClassName); known {
			parts := make([]string, 0, len(j.OwnerSegments))
			valid := true
			explicitOwner := false
			rootSpelling := ""
			for i, segment := range j.OwnerSegments {
				name := funcCtx.ShortTypeName(segment.BinaryName)
				if i == 0 {
					rootSpelling = name
				}
				if i > 0 {
					parent := j.OwnerSegments[i-1].BinaryName
					inner, ok := strings.CutPrefix(segment.BinaryName, parent+"$")
					if !ok || inner == "" || strings.Contains(inner, ".") {
						valid = false
						break
					}
					name = inner
				}
				if len(segment.TypeArgs) > 0 {
					args := make([]string, len(segment.TypeArgs))
					for k, arg := range segment.TypeArgs {
						args[k] = arg.String(funcCtx)
					}
					name += "<" + strings.Join(args, ", ") + ">"
				}
				parts = append(parts, name)
			}
			if valid {
				expected := j.OwnerSegments[0].BinaryName
				rootBound := false
				if original, known := funcCtx.DeclarationSourceName(expected); known {
					expected = original
					rootBound = original != "" && original == rootSpelling
				}
				for i := 1; i < len(j.OwnerSegments); i++ {
					inner, _ := strings.CutPrefix(j.OwnerSegments[i].BinaryName, j.OwnerSegments[i-1].BinaryName+"$")
					expected += "." + inner
				}
				// A registered lexical name may omit an enclosing prefix. Keep
				// each original owner's arguments on that owner, rather than
				// treating the short child name as a flat generic declaration.
				// Only complete path components and a stable registered root
				// justify this spelling; flat dollar names retain the old view.
				if source != expected {
					valid = rootBound && source != "" && strings.HasSuffix(expected, "."+source)
					explicitOwner = valid
				}
			}
			if valid {
				last := j.OwnerSegments[len(j.OwnerSegments)-1]
				parent := j.OwnerSegments[len(j.OwnerSegments)-2]
				inner, _ := strings.CutPrefix(last.BinaryName, parent.BinaryName+"$")
				if source == inner || strings.HasSuffix(source, "."+inner) {
					if !explicitOwner && funcCtx.LexicalClassName == inner && funcCtx.ClassName == j.RawClassName {
						return parts[len(parts)-1]
					}
					return strings.Join(parts, ".")
				}
			}
		}
	}

	if len(j.TypeArgs) == 0 {
		return base
	}
	// Raw-erase: a flattened non-static inner class that has its OWN formal type parameters cannot also
	// declare the enclosing class's variables (that would break the arity of its `<ownParam>` reference
	// sites), so a parameterization whose DIRECT argument is one of those undeclared enclosing variables
	// is rendered RAW (`Node<K,V>` -> `Node`) -- legal, runtime-identical, and matching the local already
	// emitted raw. Only the THIS-level args are checked: a nested `List<Node<K,V>>` keeps its outer `List`
	// and raw-erases just the inner `Node` (Java permits a raw type as a type argument). The set is empty
	// for every ordinary class, so this is a strict no-op there. See ClassContext.RawEraseTypeVars.
	if funcCtx.HasRawEraseTypeVars() {
		for _, ta := range j.TypeArgs {
			if argRefsRawEraseVar(ta, funcCtx) {
				return base
			}
		}
	}
	parts := make([]string, len(j.TypeArgs))
	for i, ta := range j.TypeArgs {
		parts[i] = ta.String(funcCtx)
	}
	return fmt.Sprintf("%s<%s>", base, strings.Join(parts, ", "))
}

// argRefsRawEraseVar reports whether a parameterized type's direct argument ta is (or, for a bounded
// wildcard, has a bound that is) a bare type-variable name marked for raw-erasure (see
// ClassContext.RawEraseTypeVars). Wildcards are asserted before RawType to avoid the nil-embed panic
// documented on isWildcardType.
func argRefsRawEraseVar(ta JavaType, funcCtx *class_context.ClassContext) bool {
	if ta == nil {
		return false
	}
	if w, ok := ta.(*JavaWildcardType); ok {
		return w.Bound != nil && argRefsRawEraseVar(w.Bound, funcCtx)
	}
	raw := ta.RawType()
	if raw == nil {
		return false
	}
	if w, ok := raw.(*JavaWildcardType); ok {
		return w.Bound != nil && argRefsRawEraseVar(w.Bound, funcCtx)
	}
	if jc, ok := raw.(*JavaClass); ok {
		return funcCtx.RawEraseTypeVar(jc.Name)
	}
	return false
}

func (j *JavaParameterizedType) IsJavaType() {}

var _ javaType = &JavaParameterizedType{}

// AsParameterizedType unwraps t to its *JavaParameterizedType, or (nil,false) if t is not a
// parameterized (generic) class type.
func AsParameterizedType(t JavaType) (*JavaParameterizedType, bool) {
	if t == nil || t.IsArray() {
		return nil, false
	}
	pt, ok := t.RawType().(*JavaParameterizedType)
	return pt, ok
}

// jdkIterableFamily are the JDK single-type-parameter Iterable<E> subtypes whose iterator() returns
// Iterator<E> (the element type threaded unchanged). Concrete impls are included because their slot
// declarations also carry the parameterized type.
var jdkIterableFamily = map[string]bool{
	"java.lang.Iterable":                         true,
	"java.util.Collection":                       true,
	"java.util.List":                             true,
	"java.util.Set":                              true,
	"java.util.SortedSet":                        true,
	"java.util.NavigableSet":                     true,
	"java.util.Queue":                            true,
	"java.util.Deque":                            true,
	"java.util.ArrayList":                        true,
	"java.util.LinkedList":                       true,
	"java.util.Vector":                           true,
	"java.util.Stack":                            true,
	"java.util.HashSet":                          true,
	"java.util.LinkedHashSet":                    true,
	"java.util.TreeSet":                          true,
	"java.util.EnumSet":                          true,
	"java.util.ArrayDeque":                       true,
	"java.util.PriorityQueue":                    true,
	"java.util.AbstractList":                     true,
	"java.util.AbstractSet":                      true,
	"java.util.AbstractQueue":                    true,
	"java.util.AbstractCollection":               true,
	"java.util.concurrent.BlockingQueue":         true,
	"java.util.concurrent.BlockingDeque":         true,
	"java.util.concurrent.TransferQueue":         true,
	"java.util.concurrent.ConcurrentLinkedQueue": true,
	"java.util.concurrent.ConcurrentLinkedDeque": true,
	"java.util.concurrent.ConcurrentSkipListSet": true,
	"java.util.concurrent.CopyOnWriteArrayList":  true,
	"java.util.concurrent.CopyOnWriteArraySet":   true,
	"java.util.concurrent.LinkedBlockingQueue":   true,
	"java.util.concurrent.LinkedBlockingDeque":   true,
	"java.util.concurrent.LinkedTransferQueue":   true,
	"java.util.concurrent.ArrayBlockingQueue":    true,
	"java.util.concurrent.PriorityBlockingQueue": true,
	"java.util.concurrent.SynchronousQueue":      true,
	"java.util.concurrent.DelayQueue":            true,
}

// jdkIteratorFamily are the JDK Iterator<E> types whose next() returns E.
var jdkIteratorFamily = map[string]bool{
	"java.util.Iterator":     true,
	"java.util.ListIterator": true,
}

// jdkListFamily are the JDK List<E> types that declare the index-addressed 2-arg mutators
// set(int, E) / add(int, E). Restricted to List (and its concrete impls): Set/Queue/Deque never
// declare a 2-arg set/add, so this gate keeps the element-type-arg resolution provably List-scoped.
var jdkListFamily = map[string]bool{
	"java.util.List":                            true,
	"java.util.AbstractList":                    true,
	"java.util.AbstractSequentialList":          true,
	"java.util.ArrayList":                       true,
	"java.util.LinkedList":                      true,
	"java.util.Vector":                          true,
	"java.util.Stack":                           true,
	"java.util.concurrent.CopyOnWriteArrayList": true,
}

// jdkDequeFamily are the JDK Deque<E> types that declare the head/tail single-element insertion methods
// addFirst/addLast/offerFirst/offerLast/push(E) -- each taking the receiver's E (type arg 0). Queue's
// add/offer(E) are handled by the jdkIterableFamily gate.
var jdkDequeFamily = map[string]bool{
	"java.util.Deque":                            true,
	"java.util.ArrayDeque":                       true,
	"java.util.LinkedList":                       true,
	"java.util.concurrent.ConcurrentLinkedDeque": true,
	"java.util.concurrent.LinkedBlockingDeque":   true,
}

// isWildcardType reports whether t is a wildcard type argument (`?`, `? extends X`, `? super X`).
// Instantiation skips wildcard receivers: capture-of semantics make the substituted return type
// (e.g. Iterator<? extends X>.next() yields a capture, not a nameable type) unsafe to render.
//
// MUST assert the wildcard DIRECTLY before touching RawType: JavaWildcardType embeds a (nil) JavaType
// interface and does not define RawType itself, so the promoted RawType() dereferences that nil embed
// and panics. A wildcard type arg is stored either bare (*JavaWildcardType, e.g. Recognizer<?,?>) or
// wrapped; check the bare form first, then unwrap the wrapped form via RawType (safe for non-wildcards).
func isWildcardType(t JavaType) bool {
	if t == nil {
		return false
	}
	if _, ok := t.(*JavaWildcardType); ok {
		return true
	}
	raw := t.RawType()
	if raw == nil {
		return false
	}
	_, ok := raw.(*JavaWildcardType)
	return ok
}

// IsJDKIterableFamily reports whether name is a JDK single-type-parameter Iterable<E> subtype (the
// exported view of jdkIterableFamily), used by the wildcard-receiver raw-cast heuristic to restrict the
// Collection<E>.add/offer(E) case to genuine JDK collections.
func IsJDKIterableFamily(name string) bool {
	return jdkIterableFamily[name]
}

// IsWildcardType is the exported form of isWildcardType: it reports whether t is a wildcard type
// argument (`?`, `? extends X`, `? super X`) using the panic-safe assertion order documented on
// isWildcardType. Callers outside this package (e.g. the comparator raw-cast heuristics) use it to
// detect a capture-inducing wildcard receiver.
func IsWildcardType(t JavaType) bool {
	return isWildcardType(t)
}

// lowerBoundedWildcard unwraps t to its *JavaWildcardType iff t is a lower-bounded `? super X` wildcard
// (bare or RawType-wrapped) with a non-nil bound, returning (nil,false) otherwise. A `? super X` is a
// CONSUMER position: a value flowing into a parameter that maps to it is source-cast to X (the lower
// bound), so X is the denotable cast target the resolver re-emits. Unbounded `?` and upper-bounded
// `? extends X` capture to an unnameable CAP# with no such target. The bare form is asserted before
// RawType to avoid the nil-embed panic documented on isWildcardType.
func lowerBoundedWildcard(t JavaType) (*JavaWildcardType, bool) {
	if t == nil {
		return nil, false
	}
	if w, ok := t.(*JavaWildcardType); ok {
		if w.Variant == "super" && w.Bound != nil {
			return w, true
		}
		return nil, false
	}
	if raw := t.RawType(); raw != nil {
		if w, ok := raw.(*JavaWildcardType); ok && w.Variant == "super" && w.Bound != nil {
			return w, true
		}
	}
	return nil, false
}

// InstantiateJDKMethodReturn returns the generic return type for a small, provably-correct set of JDK
// container methods, instantiated with the receiver's actual type arguments. It is the conservative
// core of Phase 3 generic inference (Bug AH): the JDK signatures are stable API, so substituting the
// receiver's type args is sound, e.g. Iterable<T>.iterator() -> Iterator<T>, Iterator<T>.next() -> T.
// Returns nil (caller keeps the erased descriptor return) for anything not in the table, for raw
// (no-type-arg) receivers, or for wildcard type args. Gated by the caller's legacy option.
func InstantiateJDKMethodReturn(rawClass, method string, argc int, typeArgs []JavaType) JavaType {
	if len(typeArgs) == 0 {
		return nil
	}
	// A producer only depends on the type argument in its return position.  Do
	// not reject a sound result merely because an unrelated input argument is a
	// wildcard (Function<? super K, ? extends V>.apply is the common shape).
	// An upper-bounded result is safely usable as its bound; a lower-bounded or
	// unbounded result is only known to be Object and therefore stays erased.
	producerArg := func(index int) JavaType {
		if index < 0 || index >= len(typeArgs) || typeArgs[index] == nil {
			return nil
		}
		if wildcard, ok := typeArgs[index].(*JavaWildcardType); ok {
			if wildcard == nil || wildcard.Variant != "extends" || wildcard.Bound == nil {
				return nil
			}
			return wildcard.Bound
		}
		if raw, ok := typeArgs[index].RawType().(*JavaWildcardType); ok {
			if raw == nil || raw.Variant != "extends" || raw.Bound == nil {
				return nil
			}
			return raw.Bound
		}
		return typeArgs[index]
	}
	switch {
	case method == "iterator" && argc == 0 && ((len(typeArgs) == 1 && (jdkIterableFamily[rawClass] || rawClass == "java.util.stream.Stream")) || (len(typeArgs) == 2 && rawClass == "java.util.stream.BaseStream")):
		// Iterable<? extends E>.iterator() is Iterator<? extends E>, not
		// Iterator<E>. Preserve the wildcard when T is nested in a generic
		// result; capture conversion only permits collapsing an upper bound when
		// the selected argument is the result itself.
		return NewParameterizedType("java.util.Iterator", []JavaType{typeArgs[0]})
	case method == "spliterator" && argc == 0 && len(typeArgs) == 1 && jdkIterableFamily[rawClass]:
		return NewParameterizedType("java.util.Spliterator", []JavaType{typeArgs[0]})
	case method == "getComparator" && argc == 0 && rawClass == "java.util.Spliterator" && len(typeArgs) == 1:
		if isWildcardType(typeArgs[0]) {
			return NewParameterizedType("java.util.Comparator", []JavaType{&JavaWildcardType{}})
		}
		return NewParameterizedType("java.util.Comparator", []JavaType{&JavaWildcardType{Variant: "super", Bound: typeArgs[0]}})
	case method == "next" && argc == 0 && len(typeArgs) == 1 && jdkIteratorFamily[rawClass]:
		return producerArg(0)
	case method == "get" && argc == 0 && rawClass == "java.util.function.Supplier" && len(typeArgs) == 1:
		return producerArg(0)
	case method == "call" && argc == 0 && rawClass == "java.util.concurrent.Callable" && len(typeArgs) == 1:
		return producerArg(0)
	case method == "apply" && argc == 1 && rawClass == "java.util.function.Function" && len(typeArgs) == 2:
		return producerArg(1)
	case method == "apply" && argc == 2 && rawClass == "java.util.function.BiFunction" && len(typeArgs) == 3:
		return producerArg(2)
	case method == "apply" && argc == 1 && rawClass == "java.util.function.UnaryOperator" && len(typeArgs) == 1:
		return producerArg(0)
	case method == "apply" && argc == 2 && rawClass == "java.util.function.BinaryOperator" && len(typeArgs) == 1:
		return producerArg(0)
	case method == "get" && argc == 1 && len(typeArgs) == 2 && jdkMapFamily[rawClass]:
		return producerArg(1)
	case method == "getOrDefault" && argc == 2 && len(typeArgs) == 2 && jdkMapFamily[rawClass]:
		return producerArg(1)
	case (method == "put" || method == "putIfAbsent" || method == "replace") && argc == 2 && len(typeArgs) == 2 && jdkMapFamily[rawClass]:
		return producerArg(1)
	case method == "remove" && argc == 1 && len(typeArgs) == 2 && jdkMapFamily[rawClass]:
		return producerArg(1)
	case method == "entrySet" && argc == 0 && len(typeArgs) == 2 && jdkMapFamily[rawClass] && !isWildcardType(typeArgs[0]) && !isWildcardType(typeArgs[1]):
		entry := NewParameterizedType("java.util.Map$Entry", []JavaType{typeArgs[0], typeArgs[1]})
		return NewParameterizedType("java.util.Set", []JavaType{entry})
	case method == "keySet" && argc == 0 && len(typeArgs) == 2 && jdkMapFamily[rawClass]:
		return NewParameterizedType("java.util.Set", []JavaType{typeArgs[0]})
	case method == "values" && argc == 0 && len(typeArgs) == 2 && jdkMapFamily[rawClass]:
		return NewParameterizedType("java.util.Collection", []JavaType{typeArgs[1]})
	}
	return nil
}

// jdkMapFamily are the JDK Map<K,V> types whose put/putIfAbsent/replace(K,V) parameters are the
// receiver's type args (param0=K, param1=V). Concrete impls included: their slot/field declarations
// carry the parameterized type too.
var jdkMapFamily = map[string]bool{
	"java.util.Map":                          true,
	"java.util.AbstractMap":                  true,
	"java.util.SortedMap":                    true,
	"java.util.NavigableMap":                 true,
	"java.util.HashMap":                      true,
	"java.util.LinkedHashMap":                true,
	"java.util.TreeMap":                      true,
	"java.util.IdentityHashMap":              true,
	"java.util.WeakHashMap":                  true,
	"java.util.Hashtable":                    true,
	"java.util.concurrent.ConcurrentMap":     true,
	"java.util.concurrent.ConcurrentHashMap": true,
}

// jdkSortedMapFamily are the JDK sorted/navigable Map<K,V> types that additionally declare KEY-typed
// navigation methods (headMap/tailMap/subMap(K...), floorKey/ceilingKey/higherKey/lowerKey(K),
// floor/ceiling/higher/lowerEntry(K)). Their key parameters are the receiver's K (type arg 0); the
// value-returning `get`/`remove`/`containsKey` take Object BY DESIGN and are deliberately excluded.
var jdkSortedMapFamily = map[string]bool{
	"java.util.SortedMap":                         true,
	"java.util.NavigableMap":                      true,
	"java.util.TreeMap":                           true,
	"java.util.concurrent.ConcurrentNavigableMap": true,
	"java.util.concurrent.ConcurrentSkipListMap":  true,
}

// jdkMethodParamTypeArgIndex returns, for a small provably-correct set of JDK generic methods, the
// receiver type-argument index that the parameter at paramIndex resolves to, or -1 when that
// parameter is NOT a receiver type variable (a fixed Object/int position such as Map.get(Object),
// or a method outside the set). The JDK signatures are stable API, so substituting the receiver's
// type args is sound -- this is the parameter analogue of InstantiateJDKMethodReturn. ntype is the
// number of receiver type args, used to disambiguate arities.
func jdkMethodParamTypeArgIndex(rawClass, method string, argc, paramIndex, ntype int) int {
	switch rawClass {
	case "java.util.function.Consumer":
		if method == "accept" && argc == 1 && ntype == 1 && paramIndex == 0 {
			return 0
		}
	case "java.util.function.BiConsumer":
		if method == "accept" && argc == 2 && ntype == 2 && (paramIndex == 0 || paramIndex == 1) {
			return paramIndex
		}
	case "java.util.function.Function":
		// Function<T,R>.apply(T): only the leading type arg is a parameter (R is the return).
		if method == "apply" && argc == 1 && ntype == 2 && paramIndex == 0 {
			return 0
		}
	case "java.util.function.BiFunction":
		// BiFunction<T,U,R>.apply(T,U): the trailing type arg is the return.
		if method == "apply" && argc == 2 && ntype == 3 && (paramIndex == 0 || paramIndex == 1) {
			return paramIndex
		}
	case "java.util.function.UnaryOperator":
		// UnaryOperator<T> extends Function<T,T>: a single type arg.
		if method == "apply" && argc == 1 && ntype == 1 && paramIndex == 0 {
			return 0
		}
	case "java.util.function.BinaryOperator":
		// BinaryOperator<T> extends BiFunction<T,T,T>: both params are the single type arg T.
		if method == "apply" && argc == 2 && ntype == 1 && (paramIndex == 0 || paramIndex == 1) {
			return 0
		}
	case "java.util.function.Predicate":
		if method == "test" && argc == 1 && ntype == 1 && paramIndex == 0 {
			return 0
		}
	case "java.util.function.BiPredicate":
		if method == "test" && argc == 2 && ntype == 2 && (paramIndex == 0 || paramIndex == 1) {
			return paramIndex
		}
	case "java.util.Comparator":
		// Comparator<T>.compare(T, T) erases both arguments to Object. Each source formal still uses
		// the receiver's single type argument.
		if method == "compare" && argc == 2 && ntype == 1 && (paramIndex == 0 || paramIndex == 1) {
			return 0
		}
	}
	// Map<K,V> mutators whose params are exactly (K, V).
	if jdkMapFamily[rawClass] && ntype == 2 && argc == 2 && (paramIndex == 0 || paramIndex == 1) {
		switch method {
		case "put", "putIfAbsent", "replace":
			return paramIndex
		}
	}
	// Navigation methods on SortedMap and NavigableMap recover their key argument from receiver
	// type parameter zero. The boolean inclusivity flags and Object-typed lookup parameters retain
	// their declared types.
	if jdkSortedMapFamily[rawClass] && ntype == 2 {
		switch method {
		case "headMap", "tailMap":
			// SortedMap.headMap(K) [argc 1]; NavigableMap.headMap(K, boolean) [argc 2, only param0=K].
			if paramIndex == 0 && (argc == 1 || argc == 2) {
				return 0
			}
		case "subMap":
			// SortedMap.subMap(K, K) [argc 2: both K]; NavigableMap.subMap(K, boolean, K, boolean)
			// [argc 4: params 0 and 2 = K].
			if argc == 2 && (paramIndex == 0 || paramIndex == 1) {
				return 0
			}
			if argc == 4 && (paramIndex == 0 || paramIndex == 2) {
				return 0
			}
		case "floorKey", "ceilingKey", "higherKey", "lowerKey",
			"floorEntry", "ceilingEntry", "higherEntry", "lowerEntry":
			// NavigableMap key-lookup methods: single K argument.
			if argc == 1 && paramIndex == 0 {
				return 0
			}
		}
	}
	// Collection<E>.add/offer(E): a single type-arg element parameter.
	if (method == "add" || method == "offer") && argc == 1 && ntype == 1 && paramIndex == 0 && jdkIterableFamily[rawClass] {
		return 0
	}
	// The single-argument deque insertion methods consume the receiver's element type, which the
	// descriptor erases to its bound.
	if (method == "addFirst" || method == "addLast" || method == "offerFirst" || method == "offerLast" || method == "push") &&
		argc == 1 && ntype == 1 && paramIndex == 0 && jdkDequeFamily[rawClass] {
		return 0
	}
	// List<E>.set(int, E) and add(int, E) consume the element type in the second argument. Keep
	// the index typed as int.
	if (method == "set" || method == "add") && argc == 2 && ntype == 1 && paramIndex == 1 && jdkListFamily[rawClass] {
		return 0
	}
	// AtomicReference<V> value parameters use the receiver's single type argument. Functional
	// accumulator parameters keep their separate declared target.
	if rawClass == "java.util.concurrent.atomic.AtomicReference" && ntype == 1 {
		switch method {
		case "compareAndSet", "weakCompareAndSet", "weakCompareAndSetPlain":
			if argc == 2 && (paramIndex == 0 || paramIndex == 1) {
				return 0
			}
		case "getAndSet", "set", "lazySet":
			if argc == 1 && paramIndex == 0 {
				return 0
			}
		case "getAndAccumulate", "accumulateAndGet":
			// (V, BinaryOperator<V>): only the leading V param is the receiver's type arg.
			if argc == 2 && paramIndex == 0 {
				return 0
			}
		}
	}
	return -1
}

// InstantiateJDKMethodParam restores generic formal types for recognized platform
// declarations. A lower-bounded wildcard in a consumer position accepts the variable named by
// its lower bound.
func InstantiateJDKMethodParam(rawClass, method string, argc, paramIndex int, typeArgs []JavaType) JavaType {
	instantiated, _ := InstantiateJDKMethodParamInfo(rawClass, method, argc, paramIndex, typeArgs)
	return instantiated
}

// InstantiateJDKMethodParamInfo is InstantiateJDKMethodParam with provenance for the one case where
// source rendering needs more than the resulting type: lowerBound is true when the selected receiver
// argument was `? super X` and the returned type is X. If X is itself parameterized while the argument
// retains only X's raw erasure, javac capture conversion requires an explicit `(X)` cast even though
// the raw classes match. Ordinary concrete receiver arguments do not need that same-erasure cast.
// InstantiateJDKMethodParamInfo is InstantiateJDKMethodParam with provenance for the one case where
// the returned type came from a `? super X` wildcard's lower bound rather than a direct type arg.
func InstantiateJDKMethodParamInfo(rawClass, method string, argc, paramIndex int, typeArgs []JavaType) (instantiated JavaType, lowerBound bool) {
	if len(typeArgs) == 0 {
		return nil, false
	}
	idx := jdkMethodParamTypeArgIndex(rawClass, method, argc, paramIndex, len(typeArgs))
	if idx < 0 || idx >= len(typeArgs) {
		return nil, false
	}
	if isWildcardType(typeArgs[idx]) {
		if wildcard, ok := lowerBoundedWildcard(typeArgs[idx]); ok {
			return wildcard.Bound, true
		}
		return nil, false
	}
	return typeArgs[idx], false
}

// InstantiateJDKMethodParamType returns a recovered full formal type when a JDK
// method parameter is derived from receiver type arguments. Most cases are a
// direct T/K/V and are handled by InstantiateJDKMethodParam. Map's remapping
// functions carry both K and V in nested functional-interface type arguments;
// recovering their formal signatures exposes when a materialized lambda kept
// only the erased types from LambdaMetafactory's instantiated method descriptor.
func InstantiateJDKMethodParamType(rawClass, method string, argc, paramIndex int, typeArgs []JavaType) JavaType {
	// Consumer-taking JDK declarations are target-typed just like Map's
	// remapping functions. Their descriptors expose only raw Consumer, while
	// the receiver fixes the complete source formal. Keep this table bounded to
	// stable JDK declarations whose sole type parameter is threaded unchanged.
	if len(typeArgs) == 1 && !isWildcardType(typeArgs[0]) && argc == 1 && paramIndex == 0 {
		consumer := method == "forEach" && jdkIterableFamily[rawClass] ||
			method == "forEachRemaining" && jdkIteratorFamily[rawClass] ||
			rawClass == "java.util.Spliterator" && (method == "tryAdvance" || method == "forEachRemaining")
		if consumer {
			return NewParameterizedType("java.util.function.Consumer", []JavaType{
				&JavaWildcardType{Variant: "super", Bound: typeArgs[0]},
			})
		}
	}
	if !jdkMapFamily[rawClass] || len(typeArgs) != 2 ||
		isWildcardType(typeArgs[0]) || isWildcardType(typeArgs[1]) {
		return nil
	}
	if method == "forEach" && argc == 1 && paramIndex == 0 {
		return NewParameterizedType("java.util.function.BiConsumer", []JavaType{
			&JavaWildcardType{Variant: "super", Bound: typeArgs[0]},
			&JavaWildcardType{Variant: "super", Bound: typeArgs[1]},
		})
	}
	if method == "computeIfAbsent" && argc == 2 && paramIndex == 1 {
		return NewParameterizedType("java.util.function.Function", []JavaType{
			&JavaWildcardType{Variant: "super", Bound: typeArgs[0]},
			&JavaWildcardType{Variant: "extends", Bound: typeArgs[1]},
		})
	}
	keyValue := (method == "computeIfPresent" || method == "compute") && argc == 2 && paramIndex == 1 ||
		method == "replaceAll" && argc == 1 && paramIndex == 0
	valueValue := method == "merge" && argc == 3 && paramIndex == 2
	if keyValue || valueValue {
		first := typeArgs[0]
		if valueValue {
			first = typeArgs[1]
		}
		return NewParameterizedType("java.util.function.BiFunction", []JavaType{
			&JavaWildcardType{Variant: "super", Bound: first},
			&JavaWildcardType{Variant: "super", Bound: typeArgs[1]},
			&JavaWildcardType{Variant: "extends", Bound: typeArgs[1]},
		})
	}
	return nil
}

// maxSigDepth bounds recursion when parsing adversarial JVM generic signatures.
const maxSigDepth = 256

// ParseSignature parses a JVM Signature attribute string and returns the
// parameterized JavaType. Returns nil if parsing fails.
func ParseSignature(sig string) JavaType {
	t, _, ok := parseSigTypeDepth(sig, 0)
	if !ok {
		return nil
	}
	return t
}

func parseSigType(sig string) (JavaType, string, bool) {
	return parseSigTypeDepth(sig, 0)
}

func parseSigTypeDepth(sig string, depth int) (JavaType, string, bool) {
	if len(sig) == 0 || depth > maxSigDepth {
		return nil, "", false
	}
	switch sig[0] {
	case 'B', 'C', 'D', 'F', 'I', 'J', 'S', 'Z', 'V':
		return NewJavaPrimer(primerForSig(sig[0])), sig[1:], true
	case 'L':
		return parseSigClassTypeDepth(sig, depth+1)
	case 'T':
		end := strings.IndexByte(sig, ';')
		if end < 0 {
			return nil, "", false
		}
		return NewJavaTypeVariable(sig[1:end]), sig[end+1:], true
	case '[':
		dims := 0
		for dims < len(sig) && sig[dims] == '[' {
			dims++
			if dims > maxSigDepth {
				return nil, "", false
			}
		}
		elem, rest, ok := parseSigTypeDepth(sig[dims:], depth+1)
		if !ok {
			return nil, "", false
		}
		res := elem
		for i := 0; i < dims; i++ {
			res = NewJavaArrayType(res)
		}
		return res, rest, true
	default:
		return nil, "", false
	}
}

func parseSigClassTypeDepth(sig string, depth int) (JavaType, string, bool) {
	if depth > maxSigDepth {
		return nil, "", false
	}
	rest := sig[1:]
	hasTypeArgs := false
	lt := strings.IndexByte(rest, '<')
	sc := strings.IndexByte(rest, ';')
	nameEnd := len(rest)
	if lt >= 0 && (sc < 0 || lt < sc) {
		nameEnd = lt
		hasTypeArgs = true
	} else if sc >= 0 {
		nameEnd = sc
	} else {
		return nil, "", false
	}
	// JVMS ClassTypeSignature separates packages with '/' and member-class
	// suffixes with '.'. An unparameterized enclosing class still ends before
	// that suffix; consuming it as a package dot loses the binary '$' identity.
	if dot := strings.IndexByte(rest[:nameEnd], '.'); dot >= 0 {
		nameEnd = dot
		hasTypeArgs = false
	}
	if nameEnd == 0 {
		return nil, "", false
	}
	rawName := SlashToDot(rest[:nameEnd])
	rest = rest[nameEnd:]
	var typeArgs []JavaType
	if hasTypeArgs {
		rest = rest[1:]
		for len(rest) > 0 && rest[0] != '>' {
			// Wildcard type arguments: '*' = "?", '+' = "? extends X", '-' = "? super X".
			// '=' is a CaptureMarker used by javac for capture-of; treat as a plain wildcard.
			if rest[0] == '*' || rest[0] == '=' {
				typeArgs = append(typeArgs, &JavaWildcardType{})
				rest = rest[1:]
				continue
			}
			if rest[0] == '+' || rest[0] == '-' {
				variant := "extends"
				if rest[0] == '-' {
					variant = "super"
				}
				rest = rest[1:]
				ta, remaining, ok := parseSigTypeDepth(rest, depth+1)
				if !ok {
					return nil, "", false
				}
				typeArgs = append(typeArgs, &JavaWildcardType{Variant: variant, Bound: ta})
				rest = remaining
				continue
			}
			ta, remaining, ok := parseSigTypeDepth(rest, depth+1)
			if !ok {
				return nil, "", false
			}
			typeArgs = append(typeArgs, ta)
			rest = remaining
		}
		if len(rest) == 0 || rest[0] != '>' {
			return nil, "", false
		}
		rest = rest[1:]
	}
	var segments []NestedTypeSegment
	hasOwnerArgs := len(typeArgs) > 0
	if len(rest) > 0 && rest[0] == '.' {
		segments = []NestedTypeSegment{{BinaryName: rawName, TypeArgs: append([]JavaType(nil), typeArgs...)}}
		for len(rest) > 0 && rest[0] == '.' {
			innerEnd := 1
			for innerEnd < len(rest) && rest[innerEnd] != ';' && rest[innerEnd] != '<' && rest[innerEnd] != '.' {
				innerEnd++
			}
			innerName := rest[1:innerEnd]
			rawName += "$" + innerName
			rest = rest[innerEnd:]
			if len(rest) > 0 && rest[0] == '<' {
				rest = rest[1:]
				var innerArgs []JavaType
				for len(rest) > 0 && rest[0] != '>' {
					if rest[0] == '*' || rest[0] == '=' {
						innerArgs = append(innerArgs, &JavaWildcardType{})
						rest = rest[1:]
						continue
					}
					if rest[0] == '+' || rest[0] == '-' {
						variant := "extends"
						if rest[0] == '-' {
							variant = "super"
						}
						rest = rest[1:]
						ta, remaining, ok := parseSigTypeDepth(rest, depth+1)
						if !ok {
							return nil, "", false
						}
						innerArgs = append(innerArgs, &JavaWildcardType{Variant: variant, Bound: ta})
						rest = remaining
						continue
					}
					ta, remaining, ok := parseSigTypeDepth(rest, depth+1)
					if !ok {
						return nil, "", false
					}
					innerArgs = append(innerArgs, ta)
					rest = remaining
				}
				if len(rest) > 0 && rest[0] == '>' {
					rest = rest[1:]
				}
				typeArgs = innerArgs
				if len(innerArgs) > 0 {
					hasOwnerArgs = true
				}
				segments = append(segments, NestedTypeSegment{BinaryName: rawName, TypeArgs: append([]JavaType(nil), innerArgs...)})
			} else {
				segments = append(segments, NestedTypeSegment{BinaryName: rawName})
			}
		}
	}
	if len(rest) == 0 || rest[0] != ';' {
		return nil, "", false
	}
	rest = rest[1:]
	if len(typeArgs) > 0 || hasOwnerArgs {
		return newJavaTypeWrap(&JavaParameterizedType{
			RawClassName:  rawName,
			OwnerSegments: segments,
			TypeArgs:      typeArgs,
		}), rest, true
	}
	return newJavaTypeWrap(&JavaClass{Name: rawName}), rest, true
}

// skipSigType validates and skips one JVM signature type using the exact
// grammar of parseSigTypeDepth without allocating any JavaType nodes or slices.
func skipSigType(sig string) (string, bool) {
	return skipSigTypeDepth(sig, 0)
}

func skipSigTypeDepth(sig string, depth int) (string, bool) {
	if len(sig) == 0 || depth > maxSigDepth {
		return "", false
	}
	switch sig[0] {
	case 'B', 'C', 'D', 'F', 'I', 'J', 'S', 'Z', 'V':
		return sig[1:], true
	case 'L':
		return skipSigClassTypeDepth(sig, depth+1)
	case 'T':
		end := strings.IndexByte(sig, ';')
		if end < 0 {
			return "", false
		}
		return sig[end+1:], true
	case '[':
		dims := 0
		for dims < len(sig) && sig[dims] == '[' {
			dims++
			if dims > maxSigDepth {
				return "", false
			}
		}
		return skipSigTypeDepth(sig[dims:], depth+1)
	default:
		return "", false
	}
}

func skipSigClassTypeDepth(sig string, depth int) (string, bool) {
	if depth > maxSigDepth {
		return "", false
	}
	rest := sig[1:]
	hasTypeArgs := false
	lt := strings.IndexByte(rest, '<')
	sc := strings.IndexByte(rest, ';')
	nameEnd := len(rest)
	if lt >= 0 && (sc < 0 || lt < sc) {
		nameEnd = lt
		hasTypeArgs = true
	} else if sc >= 0 {
		nameEnd = sc
	} else {
		return "", false
	}
	if dot := strings.IndexByte(rest[:nameEnd], '.'); dot >= 0 {
		nameEnd = dot
		hasTypeArgs = false
	}
	if nameEnd == 0 {
		return "", false
	}
	rest = rest[nameEnd:]
	if hasTypeArgs {
		rest = rest[1:]
		for len(rest) > 0 && rest[0] != '>' {
			if rest[0] == '*' || rest[0] == '=' {
				rest = rest[1:]
				continue
			}
			if rest[0] == '+' || rest[0] == '-' {
				rest = rest[1:]
			}
			remaining, ok := skipSigTypeDepth(rest, depth+1)
			if !ok {
				return "", false
			}
			rest = remaining
		}
		if len(rest) == 0 || rest[0] != '>' {
			return "", false
		}
		rest = rest[1:]
	}
	for len(rest) > 0 && rest[0] == '.' {
		innerEnd := 1
		for innerEnd < len(rest) && rest[innerEnd] != ';' && rest[innerEnd] != '<' && rest[innerEnd] != '.' {
			innerEnd++
		}
		rest = rest[innerEnd:]
		if len(rest) > 0 && rest[0] == '<' {
			rest = rest[1:]
			for len(rest) > 0 && rest[0] != '>' {
				if rest[0] == '*' || rest[0] == '=' {
					rest = rest[1:]
					continue
				}
				if rest[0] == '+' || rest[0] == '-' {
					rest = rest[1:]
				}
				remaining, ok := skipSigTypeDepth(rest, depth+1)
				if !ok {
					return "", false
				}
				rest = remaining
			}
			if len(rest) > 0 && rest[0] == '>' {
				rest = rest[1:]
			}
		}
	}
	if len(rest) == 0 || rest[0] != ';' {
		return "", false
	}
	return rest[1:], true
}

func primerForSig(c byte) string {
	switch c {
	case 'B':
		return JavaByte
	case 'C':
		return JavaChar
	case 'D':
		return JavaDouble
	case 'F':
		return JavaFloat
	case 'I':
		return JavaInteger
	case 'J':
		return JavaLong
	case 'S':
		return JavaShort
	case 'Z':
		return JavaBoolean
	case 'V':
		return JavaVoid
	}
	return JavaInteger
}

func ParseMethodSignature(sig string) ([]JavaType, JavaType) {
	params, ret, _ := ParseMethodSignatureWithThrows(sig)
	return params, ret
}

// ParseMethodSignatureWithThrows is the same as ParseMethodSignature but also parses any
// `^`-prefixed throws types that follow the return type in a method Signature attribute
// (JVM Signature grammar: `(ParamsType*)ReturnType ^ThrowsType*`). Each throws type is a
// TypeVariableSignature (e.g. `TT;` for `throws T`) or a ClassTypeSignature (e.g.
// `Ljava/io/IOException;`). The throws types are returned as the 3rd return value; nil when
// the signature has no throws clause or parsing fails. ParseMethodSignature delegates here
// and discards the throws types, so existing callers are unaffected.
func ParseMethodSignatureWithThrows(sig string) ([]JavaType, JavaType, []JavaType) {
	if len(sig) == 0 || sig[0] != '(' {
		return nil, nil, nil
	}
	rest := sig[1:]
	var params []JavaType
	for len(rest) > 0 && rest[0] != ')' {
		t, remaining, ok := parseSigType(rest)
		if !ok {
			return nil, nil, nil
		}
		params = append(params, t)
		rest = remaining
	}
	if len(rest) == 0 || rest[0] != ')' {
		return nil, nil, nil
	}
	rest = rest[1:]
	retType, afterRet, ok := parseSigType(rest)
	if !ok {
		return nil, nil, nil
	}
	// Parse throws types: each is introduced by '^' in the Signature grammar.
	rest = afterRet
	var throws []JavaType
	for len(rest) > 0 && rest[0] == '^' {
		rest = rest[1:]
		t, remaining, ok := parseSigType(rest)
		if !ok {
			break
		}
		throws = append(throws, t)
		rest = remaining
	}
	return params, retType, throws
}

// qualifyShadowedFormalBound qualifies a rendered class/interface bound with its
// package FQN when its simple head name collides with a formal type parameter
// declared in the same `<...>` section (for example a formal literally named
// `Object` shadowing `extends Object`, which javac otherwise rejects with
// "cyclic inheritance involving Object").
func qualifyShadowedFormalBound(boundType JavaType, rendered string, declaredFormals map[string]bool) string {
	if len(declaredFormals) == 0 || boundType == nil || rendered == "" {
		return rendered
	}
	raw, known := RawClassFQN(boundType)
	if !known || !strings.Contains(raw, ".") {
		return rendered
	}
	dot := strings.LastIndexByte(raw, '.')
	simple := raw[dot+1:]
	if !declaredFormals[simple] {
		return rendered
	}
	if rendered == simple {
		return raw
	}
	if strings.HasPrefix(rendered, simple+"<") {
		return raw + rendered[len(simple):]
	}
	return rendered
}

// ParseClassSignature renders a class's formal type parameters and bounds. Using the active
// context records imports for reference types mentioned in the bounds.
func ParseClassSignature(sig string, funcCtx *class_context.ClassContext) string {
	if len(sig) == 0 || sig[0] != '<' {
		return ""
	}
	boundCtx := funcCtx
	if boundCtx == nil {
		boundCtx = &class_context.ClassContext{}
	}
	var declaredFormals map[string]bool
	if names := ClassFormalTypeParamNames(sig); len(names) > 0 {
		declaredFormals = make(map[string]bool, len(names))
		for _, n := range names {
			declaredFormals[n] = true
		}
	}
	rest := sig[1:]
	var params []string
	for len(rest) > 0 && rest[0] != '>' {
		colonIdx := strings.IndexByte(rest, ':')
		if colonIdx < 0 {
			return ""
		}
		typeParamName := rest[:colonIdx]
		rest = rest[colonIdx:]
		var bounds []string
		for len(rest) > 0 && rest[0] == ':' {
			rest = rest[1:] // skip ':'
			// After skipping ':', if the next char is ':' or '>', the class bound is empty
			// (e.g. "<T::Lcomparable;>" means T has no class bound, only an interface bound).
			if len(rest) > 0 && (rest[0] == ':' || rest[0] == '>') {
				continue
			}
			boundType, remaining, ok := parseSigType(rest)
			if !ok {
				return ""
			}
			rest = remaining
			rendered := qualifyShadowedFormalBound(boundType, boundType.String(boundCtx), declaredFormals)
			bounds = append(bounds, rendered)
		}
		if len(bounds) > 0 {
			params = append(params, fmt.Sprintf("%s extends %s", typeParamName, strings.Join(bounds, " & ")))
		} else {
			params = append(params, typeParamName)
		}
	}
	if len(rest) == 0 || rest[0] != '>' {
		return ""
	}
	return "<" + strings.Join(params, ", ") + ">"
}

// ParseClassSignatureSupers parses a class Signature attribute and returns the (possibly generic)
// superclass type followed by the (possibly generic) directly-implemented interface types. The raw
// super_class and Interfaces constant-pool entries are erased; this recovers the type arguments so a
// generic supertype renders as `extends Converter<Integer, Integer>` / `implements Comparator<int[]>`
// instead of the raw form (which fails to override the erased generic methods). Returns (nil, nil) on
// any parse failure so the caller can fall back to the erased names.
func ParseClassSignatureSupers(sig string) (JavaType, []JavaType) {
	rest := sig
	if len(rest) > 0 && rest[0] == '<' {
		r, ok := skipAngleSection(rest)
		if !ok {
			return nil, nil
		}
		rest = r
	}
	sup, rest, ok := parseSigType(rest)
	if !ok {
		return nil, nil
	}
	var ifaces []JavaType
	for len(rest) > 0 {
		it, remaining, ok := parseSigType(rest)
		if !ok {
			return sup, ifaces
		}
		ifaces = append(ifaces, it)
		rest = remaining
	}
	return sup, ifaces
}

// skipAngleSection consumes a leading '<' ... matching '>' run (honoring nested angle brackets) and
// returns the remainder after the matching '>'. Used to skip a class signature's formal type
// parameter section, whose ':' bound syntax parseSigType does not handle.
func skipAngleSection(sig string) (string, bool) {
	if len(sig) == 0 || sig[0] != '<' {
		return sig, false
	}
	depth := 0
	for i := 0; i < len(sig); i++ {
		switch sig[i] {
		case '<':
			depth++
		case '>':
			depth--
			if depth == 0 {
				return sig[i+1:], true
			}
		}
	}
	return "", false
}

// HasClassFormalTypeParams reports whether ClassFormalTypeParamNames(sig) is
// non-empty without allocating a slice or scanning past the first type parameter.
func HasClassFormalTypeParams(sig string) bool {
	if len(sig) < 2 || sig[0] != '<' || sig[1] == '>' {
		return false
	}
	return strings.IndexByte(sig[1:], ':') >= 0
}

// ClassFormalTypeParamNames returns the bare names declared in a leading formal type parameter
// section of a class signature, e.g. "<K:Ljava/lang/Object;V:Ljava/lang/Object;>L..." -> ["K","V"].
// Returns nil when the signature has no leading "<...>" section or cannot be parsed.
func ClassFormalTypeParamNames(sig string) []string {
	if len(sig) == 0 || sig[0] != '<' {
		return nil
	}
	rest := sig[1:]
	var names []string
	for len(rest) > 0 && rest[0] != '>' {
		colonIdx := strings.IndexByte(rest, ':')
		if colonIdx < 0 {
			return names
		}
		if names == nil {
			names = make([]string, 0, 4)
		}
		names = append(names, rest[:colonIdx])
		rest = rest[colonIdx:]
		for len(rest) > 0 && rest[0] == ':' {
			rest = rest[1:]
			if len(rest) > 0 && (rest[0] == ':' || rest[0] == '>') {
				continue
			}
			remaining, ok := skipSigType(rest)
			if !ok {
				return names
			}
			rest = remaining
		}
	}
	return names
}

// TypeParamBound is the recovered bound of a single class formal type parameter: the rendered Java
// bound clause (without the parameter name, e.g. "Comparable<?>" or "Foo & Bar"; empty when the only
// bound is Object) together with the type-variable names the bound references (used as a safety gate
// when reconstructing a flattened inner class's enclosing type variables: a bound may only be re-emitted
// when every variable it references is itself in scope).
type TypeParamBound struct {
	Clause string
	Refs   []string
}

// ClassFormalTypeParamBounds parses a class signature's leading formal type-parameter section and maps
// each type-variable NAME to its recovered bound (see TypeParamBound). It is the bound-carrying analogue
// of ClassFormalTypeParamNames: a flattened non-static inner class loses its enclosing type variables'
// DECLARATIONS, so injecting them as bare `<C>` drops the bound and a `Box<C>` use (where Box needs
// `C extends Comparable`) fails javac with "type argument C is not within bounds of type-variable C".
// Recovering the enclosing class's `<C extends Comparable<?>>` clause fixes it. A sole Object bound
// produces no entry (the canonical bare `<C>`). Bounds render with funcCtx so other-package bound
// classes register an import. Returns nil for a signature without a leading "<...>" section.
func ClassFormalTypeParamBounds(sig string, funcCtx *class_context.ClassContext) map[string]TypeParamBound {
	if len(sig) == 0 || sig[0] != '<' {
		return nil
	}
	if funcCtx == nil {
		funcCtx = &class_context.ClassContext{}
	}
	out := map[string]TypeParamBound{}
	rest := sig[1:]
	for len(rest) > 0 && rest[0] != '>' {
		colonIdx := strings.IndexByte(rest, ':')
		if colonIdx < 0 {
			return out
		}
		name := rest[:colonIdx]
		rest = rest[colonIdx:]
		var bounds []string
		var refs []string
		soleObject := false
		for len(rest) > 0 && rest[0] == ':' {
			rest = rest[1:]
			if len(rest) > 0 && (rest[0] == ':' || rest[0] == '>') {
				continue
			}
			before := rest
			boundType, remaining, ok := parseSigType(rest)
			if !ok {
				return out
			}
			// Record the type variables referenced inside this bound's signature slice so the caller can
			// gate re-emission on all of them being in scope.
			consumed := before[:len(before)-len(remaining)]
			scanTypeVarRefs(consumed, &refs)
			rest = remaining
			rendered := boundType.String(funcCtx)
			raw, known := RawClassFQN(boundType)
			soleObject = len(bounds) == 0 && known && raw == "java.lang.Object"
			bounds = append(bounds, rendered)
		}
		// Object is elidable only as the sole bound. Its first position in an
		// intersection determines erasure even though it adds no subtype fact.
		if soleObject && len(bounds) == 1 {
			bounds = nil
		}
		if len(bounds) > 0 {
			out[name] = TypeParamBound{Clause: strings.Join(bounds, " & "), Refs: refs}
		}
	}
	return out
}

// ClassFormalTypeParamErasures parses a class signature's leading formal type-parameter section and maps
// each type-variable NAME to the ERASURE of its FIRST class/interface bound: the raw, generic-stripped
// DOTTED class name (e.g. `<E::Lcom/foo/InternalEntry<TK;>;>` -> {"E":"com.foo.InternalEntry"}). A
// parameter whose only bound is Object -- or whose first bound is itself a type variable or an array --
// produces NO entry, so the caller defaults it to java.lang.Object. This is the standalone-position
// analogue of ClassFormalTypeParamBounds (which renders the source bound CLAUSE for a re-declared inner
// type parameter); here only the erasure head is needed, to render a flattened inner class's undeclarable
// enclosing type variable used as a STANDALONE type (`E nextEntry;`). Returns nil for a signature without
// a leading "<...>" section.
func ClassFormalTypeParamErasures(sig string) map[string]string {
	if len(sig) == 0 || sig[0] != '<' {
		return nil
	}
	out := map[string]string{}
	rest := sig[1:]
	for len(rest) > 0 && rest[0] != '>' {
		colonIdx := strings.IndexByte(rest, ':')
		if colonIdx < 0 {
			return out
		}
		name := rest[:colonIdx]
		rest = rest[colonIdx:]
		for len(rest) > 0 && rest[0] == ':' {
			rest = rest[1:]
			// An empty class-bound slot (`E::LIface;` has no class bound before the interface bound):
			// skip it and keep scanning for the first concrete bound.
			if len(rest) > 0 && (rest[0] == ':' || rest[0] == '>') {
				continue
			}
			before := rest
			remaining, ok := skipSigType(rest)
			if !ok {
				return out
			}
			if _, done := out[name]; !done {
				if cls, ok := erasureClassName(before[:len(before)-len(remaining)]); ok {
					out[name] = cls
				}
			}
			rest = remaining
		}
	}
	return out
}

// erasureClassName returns the DOTTED raw class name at the head of a single field-type signature slice
// (`Lpkg/Name<args>;` -> "pkg.Name"), or ok=false when the slice is not a plain class type (a type
// variable `T..;`, primitive, or array), whose erasure the caller defaults to java.lang.Object.
func erasureClassName(sig string) (string, bool) {
	if len(sig) == 0 || sig[0] != 'L' {
		return "", false
	}
	end := len(sig)
	for i := 1; i < len(sig); i++ {
		if sig[i] == '<' || sig[i] == ';' {
			end = i
			break
		}
	}
	if end <= 1 {
		return "", false
	}
	return strings.ReplaceAll(sig[1:end], "/", "."), true
}

// scanTypeVarRefs consumes exactly one type signature at sig and appends every TypeVariableSignature
// name (the `T<name>;` form, including those nested inside type arguments and array element types) to
// *out. It mirrors parseSigType's grammar so a `T` is only treated as a type-variable tag when it
// actually starts a type (never when it merely appears inside a class internal name like
// Lcom/example/TestClass;). Returns the remaining string and whether parsing succeeded.
func scanTypeVarRefs(sig string, out *[]string) (string, bool) {
	return scanTypeVarRefsDepth(sig, out, 0)
}

func scanTypeVarRefsDepth(sig string, out *[]string, depth int) (string, bool) {
	if len(sig) == 0 || depth > maxSigDepth {
		return "", false
	}
	switch sig[0] {
	case 'B', 'C', 'D', 'F', 'I', 'J', 'S', 'Z', 'V':
		return sig[1:], true
	case 'T':
		end := strings.IndexByte(sig, ';')
		if end < 0 {
			return "", false
		}
		*out = append(*out, sig[1:end])
		return sig[end+1:], true
	case '[':
		dims := 0
		for dims < len(sig) && sig[dims] == '[' {
			dims++
			if dims > maxSigDepth {
				return "", false
			}
		}
		return scanTypeVarRefsDepth(sig[dims:], out, depth+1)
	case 'L':
		return scanClassTypeVarRefsDepth(sig, out, depth+1)
	default:
		return "", false
	}
}

// scanClassTypeVarRefsDepth consumes one ClassTypeSignature (Lpkg/Name<args>.Inner<args>;) and records the
// type-variable names found in its (possibly nested) type arguments. It does not record the class name
// itself, which is never a type variable.
func scanClassTypeVarRefsDepth(sig string, out *[]string, depth int) (string, bool) {
	if depth > maxSigDepth {
		return "", false
	}
	rest := sig[1:]
	lt := strings.IndexByte(rest, '<')
	sc := strings.IndexByte(rest, ';')
	if lt >= 0 && (sc < 0 || lt < sc) {
		rest = rest[lt:]
	} else if sc >= 0 {
		rest = rest[sc:]
	} else {
		return "", false
	}
	scanArgs := func(r string) (string, bool) {
		r = r[1:] // skip '<'
		for len(r) > 0 && r[0] != '>' {
			switch r[0] {
			case '*':
				r = r[1:]
				continue
			case '+', '-', '=':
				r = r[1:]
				if len(r) > 0 && (r[0] == '>' || r[0] == '*') {
					continue
				}
			}
			remaining, ok := scanTypeVarRefsDepth(r, out, depth+1)
			if !ok {
				return "", false
			}
			r = remaining
		}
		if len(r) == 0 || r[0] != '>' {
			return "", false
		}
		return r[1:], true
	}
	if len(rest) > 0 && rest[0] == '<' {
		r, ok := scanArgs(rest)
		if !ok {
			return "", false
		}
		rest = r
	}
	for len(rest) > 0 && rest[0] == '.' {
		innerEnd := 1
		for innerEnd < len(rest) && rest[innerEnd] != ';' && rest[innerEnd] != '<' && rest[innerEnd] != '.' {
			innerEnd++
		}
		rest = rest[innerEnd:]
		if len(rest) > 0 && rest[0] == '<' {
			r, ok := scanArgs(rest)
			if !ok {
				return "", false
			}
			rest = r
		}
	}
	if len(rest) == 0 || rest[0] != ';' {
		return "", false
	}
	return rest[1:], true
}

// TypeVarRefsInFieldSig returns the type-variable names referenced in a single field type signature,
// in first-seen order (with duplicates preserved; the caller dedups). E.g. "Ljava/util/List<TV;>;"
// -> ["V"]; "TK;" -> ["K"].
func TypeVarRefsInFieldSig(sig string) []string {
	var out []string
	if _, ok := scanTypeVarRefs(sig, &out); !ok {
		return nil
	}
	return out
}

// TypeVarRefsInMethodSig finds references to enclosing formals in method parameters, return
// types and throws clauses. Method-owned formals are excluded.
func TypeVarRefsInMethodSig(sig string) []string {
	rest := sig
	own := map[string]bool{}
	if len(rest) > 0 && rest[0] == '<' {
		// Collect the method's own formal type-parameter names so we can exclude them, then skip the
		// whole `<...>` formal section.
		for _, n := range ClassFormalTypeParamNames(sig) {
			own[n] = true
		}
		r, ok := skipAngleSection(rest)
		if !ok {
			return nil
		}
		rest = r
	}
	if len(rest) == 0 || rest[0] != '(' {
		return nil
	}
	rest = rest[1:] // skip '('
	var raw []string
	// Parameter types until ')'.
	for len(rest) > 0 && rest[0] != ')' {
		remaining, ok := scanTypeVarRefs(rest, &raw)
		if !ok {
			return dedupExcluding(raw, own)
		}
		rest = remaining
	}
	if len(rest) > 0 && rest[0] == ')' {
		rest = rest[1:] // skip ')'
	}
	// Return type, then any throws (each introduced by '^').
	for len(rest) > 0 {
		if rest[0] == '^' {
			rest = rest[1:]
			continue
		}
		remaining, ok := scanTypeVarRefs(rest, &raw)
		if !ok {
			break
		}
		rest = remaining
	}
	return dedupExcluding(raw, own)
}

// TypeVarRefsInMethodParams restricts the enclosing-formal scan to parameter positions, where
// flattened overrides must preserve the superclass method's erasure.
func TypeVarRefsInMethodParams(sig string) []string {
	rest := sig
	own := map[string]bool{}
	if len(rest) > 0 && rest[0] == '<' {
		for _, n := range ClassFormalTypeParamNames(sig) {
			own[n] = true
		}
		r, ok := skipAngleSection(rest)
		if !ok {
			return nil
		}
		rest = r
	}
	if len(rest) == 0 || rest[0] != '(' {
		return nil
	}
	rest = rest[1:] // skip '('
	var raw []string
	for len(rest) > 0 && rest[0] != ')' {
		remaining, ok := scanTypeVarRefs(rest, &raw)
		if !ok {
			break
		}
		rest = remaining
	}
	return dedupExcluding(raw, own)
}

// dedupExcluding returns the first-seen-ordered unique names of raw that are not in exclude.
func dedupExcluding(raw []string, exclude map[string]bool) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range raw {
		if n == "" || exclude[n] || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}

// FreeTypeVarRefsInClassSig returns the type-variable names referenced in the SUPERTYPE portion of a
// class signature (the superclass + interfaces that follow the formal type parameter section), in
// first-seen order. Subtracting ClassFormalTypeParamNames from these yields the "free" variables a
// nested/inner/anonymous class inherits from an enclosing scope.
func FreeTypeVarRefsInClassSig(sig string) []string {
	rest := sig
	if len(rest) > 0 && rest[0] == '<' {
		r, ok := skipAngleSection(rest)
		if !ok {
			return nil
		}
		rest = r
	}
	var out []string
	for len(rest) > 0 {
		remaining, ok := scanTypeVarRefs(rest, &out)
		if !ok {
			break
		}
		rest = remaining
	}
	return out
}

// ParseMethodSignatureTypeParams extracts formal type parameters from a method
// signature, e.g. "<E:Ljava/lang/Object;>(LList<TE;>;)TE;" returns "<E>".
// Returns "" if the method has no type parameters or parsing fails.
func ParseMethodSignatureTypeParams(sig string) string {
	return parseFormalTypeParams(sig, &class_context.ClassContext{})
}

// ParseMethodSignatureTypeParamsCtx is ParseMethodSignatureTypeParams but renders bound types with
// the given render context so that bound classes in other packages register an import and resolve at
// recompile time (the empty-context form only ever produces the bare name).
func ParseMethodSignatureTypeParamsCtx(sig string, funcCtx *class_context.ClassContext) string {
	return parseFormalTypeParams(sig, funcCtx)
}

// parseFormalTypeParams renders a leading formal type-parameter section ("<T:...>") to Java source
// ("<T>", "<T extends Comparable<T>>", "<K, V>"). A sole `extends Object`/`extends java.lang.Object`
// bound is dropped because it is always redundant (every type variable implicitly extends Object) and
// the bare `<T>` form matches what javac and mature decompilers emit. Returns "" when there is no
// leading section or parsing fails.
func parseFormalTypeParams(sig string, funcCtx *class_context.ClassContext) string {
	if len(sig) == 0 || sig[0] != '<' {
		return ""
	}
	if funcCtx == nil {
		funcCtx = &class_context.ClassContext{}
	}
	var declaredFormals map[string]bool
	if names := ClassFormalTypeParamNames(sig); len(names) > 0 {
		declaredFormals = make(map[string]bool, len(names))
		for _, n := range names {
			declaredFormals[n] = true
		}
	}
	rest := sig[1:]
	var params []string
	for len(rest) > 0 && rest[0] != '>' {
		colonIdx := strings.IndexByte(rest, ':')
		if colonIdx < 0 {
			return ""
		}
		typeParamName := rest[:colonIdx]
		rest = rest[colonIdx:]
		var bounds []string
		soleObject := false
		for len(rest) > 0 && rest[0] == ':' {
			rest = rest[1:]
			if len(rest) > 0 && (rest[0] == ':' || rest[0] == '>') {
				continue
			}
			boundType, remaining, ok := parseSigType(rest)
			if !ok {
				return ""
			}
			rest = remaining
			rendered := qualifyShadowedFormalBound(boundType, boundType.String(funcCtx), declaredFormals)
			raw, known := RawClassFQN(boundType)
			soleObject = len(bounds) == 0 && known && raw == "java.lang.Object"
			bounds = append(bounds, rendered)
		}
		if soleObject && len(bounds) == 1 {
			bounds = nil
		}
		if len(bounds) > 0 {
			params = append(params, fmt.Sprintf("%s extends %s", typeParamName, strings.Join(bounds, " & ")))
		} else {
			params = append(params, typeParamName)
		}
	}
	if len(rest) == 0 || rest[0] != '>' {
		return ""
	}
	return "<" + strings.Join(params, ", ") + ">"
}

// ParseMethodSignatureFull parses a method Signature attribute that MAY begin with a formal
// type-parameter section ("<T:...>"), which ParseMethodSignature rejects outright. It returns the
// rendered type-parameter string (e.g. "<T>", "<K, V>"; "" when there are none), the parameter types
// and the return type - the latter two with type variables preserved (TT; -> JavaClass{Name:"T"}).
// Returns ("", nil, nil) on any parse failure. For a signature WITHOUT a leading "<...>" section it is
// exactly ParseMethodSignature, so non-generic methods are unaffected. Bound types in the type-param
// string are rendered with funcCtx so other-package bounds register an import.
func ParseMethodSignatureFull(sig string, funcCtx *class_context.ClassContext) (string, []JavaType, JavaType) {
	tps, params, ret, _ := ParseMethodSignatureFullWithThrows(sig, funcCtx)
	return tps, params, ret
}

// ParseMethodSignatureFullWithThrows is the same as ParseMethodSignatureFull but also returns
// the throws types from the Signature attribute's `^`-prefixed throws clause. See
// ParseMethodSignatureWithThrows for the throws grammar. ParseMethodSignatureFull delegates
// here and discards the throws types.
func ParseMethodSignatureFullWithThrows(sig string, funcCtx *class_context.ClassContext) (string, []JavaType, JavaType, []JavaType) {
	typeParams := ""
	rest := sig
	if len(rest) > 0 && rest[0] == '<' {
		typeParams = parseFormalTypeParams(rest, funcCtx)
		r, ok := skipAngleSection(rest)
		if !ok {
			return "", nil, nil, nil
		}
		rest = r
	}
	params, ret, throws := ParseMethodSignatureWithThrows(rest)
	if ret == nil {
		return "", nil, nil, nil
	}
	return typeParams, params, ret, throws
}

// FormalTypeParamBounds selects the first parameterized bound of each formal
// for receiver recovery.
func FormalTypeParamBounds(sig string) map[string]JavaType {
	var out map[string]JavaType
	valid := walkFormalTypeParamBounds(sig, func(name string, bound JavaType) {
		if _, parameterized := AsParameterizedType(bound); parameterized && out[name] == nil {
			if out == nil {
				out = make(map[string]JavaType)
			}
			out[name] = bound
		}
	})
	if !valid {
		return nil
	}
	return out
}

// DeclaredFormalTypeParamBounds returns every explicit class and interface
// bound in declaration order, including bare classes and dependent formals.
func DeclaredFormalTypeParamBounds(sig string) map[string][]JavaType {
	var out map[string][]JavaType
	valid := walkFormalTypeParamBounds(sig, func(name string, bound JavaType) {
		if out == nil {
			out = make(map[string][]JavaType)
		}
		out[name] = append(out[name], bound)
	})
	if !valid {
		return nil
	}
	return out
}

func walkFormalTypeParamBounds(sig string, visit func(string, JavaType)) bool {
	if len(sig) == 0 || sig[0] != '<' {
		return false
	}
	rest := sig[1:]
	for len(rest) > 0 && rest[0] != '>' {
		colonIdx := strings.IndexByte(rest, ':')
		if colonIdx < 0 {
			return false
		}
		name := rest[:colonIdx]
		rest = rest[colonIdx:]
		for len(rest) > 0 && rest[0] == ':' {
			rest = rest[1:]
			// An empty class-bound (`::`, or `:` immediately before `>`) means the class bound is Object;
			// skip it and keep reading the interface bounds.
			if len(rest) > 0 && (rest[0] == ':' || rest[0] == '>') {
				continue
			}
			boundType, remaining, ok := parseSigType(rest)
			if !ok {
				return false
			}
			rest = remaining
			visit(name, boundType)
		}
	}
	return len(rest) > 0 && rest[0] == '>'
}

// MethodFormalTypeParamNames returns the bare names declared in a method signature's leading formal
// type-parameter section, e.g. "<T:Ljava/lang/Object;>(TT;)TT;" -> ["T"]. Returns nil when there is
// no leading "<...>" section. The grammar of a method's formal type-parameter section is identical to
// a class's, so this delegates to ClassFormalTypeParamNames.
func MethodFormalTypeParamNames(sig string) []string {
	return ClassFormalTypeParamNames(sig)
}

// SubstituteTypeVars instantiates explicit formal references in the declaring
// scope. A concrete class never becomes a variable because its binary name is
// also a substitution key. Parameterized arguments, nested owner arguments,
// arrays and wildcard bounds preserve this distinction recursively. Lexical
// scope and receiver-capture evidence remain the caller's responsibility.
// Pure and nil-safe; unchanged nodes retain their original identity.
func SubstituteTypeVars(t JavaType, sigma map[string]JavaType) JavaType {
	if t == nil || len(sigma) == 0 {
		return t
	}
	if wildcard, ok := t.(*JavaWildcardType); ok {
		if wildcard.Bound == nil {
			return t
		}
		bound := SubstituteTypeVars(wildcard.Bound, sigma)
		if bound == wildcard.Bound {
			return t
		}
		return &JavaWildcardType{Variant: wildcard.Variant, Bound: bound}
	}
	raw := t.RawType()
	switch rt := raw.(type) {
	case *JavaClass:
		if rt.signatureVariable {
			if repl, ok := sigma[rt.Name]; ok && repl != nil {
				return repl
			}
		}
		return t
	case *JavaParameterizedType:
		if len(rt.TypeArgs) == 0 && len(rt.OwnerSegments) == 0 {
			return t
		}
		newArgs := make([]JavaType, len(rt.TypeArgs))
		changed := false
		for i, ta := range rt.TypeArgs {
			sub := SubstituteTypeVars(ta, sigma)
			newArgs[i] = sub
			if sub != ta {
				changed = true
			}
		}
		var segments []NestedTypeSegment
		if rt.OwnerSegments != nil {
			segments = make([]NestedTypeSegment, len(rt.OwnerSegments))
		}
		for i, segment := range rt.OwnerSegments {
			segments[i].BinaryName = segment.BinaryName
			segments[i].TypeArgs = make([]JavaType, len(segment.TypeArgs))
			for k, arg := range segment.TypeArgs {
				sub := SubstituteTypeVars(arg, sigma)
				segments[i].TypeArgs[k] = sub
				changed = changed || sub != arg
			}
		}
		if !changed {
			return t
		}
		return newJavaTypeWrap(&JavaParameterizedType{RawClassName: rt.RawClassName, TypeArgs: newArgs, OwnerSegments: segments})
	case *JavaArrayType:
		elem := rt.JavaType
		sub := SubstituteTypeVars(elem, sigma)
		if sub == elem {
			return t
		}
		return newJavaTypeWrap(&JavaArrayType{JavaType: sub, Dimension: rt.Dimension})
	case *JavaWildcardType:
		if rt.Bound == nil {
			return t
		}
		bound := SubstituteTypeVars(rt.Bound, sigma)
		if bound == rt.Bound {
			return t
		}
		return &JavaWildcardType{Variant: rt.Variant, Bound: bound}
	default:
		return t
	}
}

// TypeHasOutOfScopeTypeVar reports whether t contains any signature-derived
// type variable whose name is not present in allowed.
func TypeHasOutOfScopeTypeVar(t JavaType, allowed map[string]bool) bool {
	if t == nil {
		return false
	}
	if wildcard, ok := t.(*JavaWildcardType); ok {
		return TypeHasOutOfScopeTypeVar(wildcard.Bound, allowed)
	}
	switch rt := t.RawType().(type) {
	case *JavaClass:
		return rt.signatureVariable && !allowed[rt.Name]
	case *JavaParameterizedType:
		for _, ta := range rt.TypeArgs {
			if TypeHasOutOfScopeTypeVar(ta, allowed) {
				return true
			}
		}
		for _, seg := range rt.OwnerSegments {
			for _, ta := range seg.TypeArgs {
				if TypeHasOutOfScopeTypeVar(ta, allowed) {
					return true
				}
			}
		}
		return false
	case *JavaArrayType:
		return TypeHasOutOfScopeTypeVar(rt.JavaType, allowed)
	case *JavaWildcardType:
		return TypeHasOutOfScopeTypeVar(rt.Bound, allowed)
	default:
		return false
	}
}

// ClassSigProvider yields a jar-internal class's raw generic signature info by binary internal name
// (slash-separated, e.g. "pkg/CollectionType"). It returns ok=false for JDK/external
// classes whose bytes are not in the jar (those are covered by the InstantiateJDKMethodParam table).
// The dumper builds the concrete closure (it owns the byte resolver + class parser); the resolver walk
// below consumes only strings, so the lower type/class_context packages never import the parser.
type ClassSigProvider func(internalName string) (classSig string, methodSigs map[string]string, ok bool)

func dotToInternal(name string) string {
	return strings.ReplaceAll(name, ".", "/")
}

func internalToDot(name string) string {
	return strings.ReplaceAll(name, "/", ".")
}

// ResolveInstantiatedParamType recovers the generic type of a callee method's paramIndex-th formal
// parameter at a call site, by walking the receiver class's generic supertype hierarchy and composing
// the type-argument substitution along each `extends/implements Super<...>` edge. It is the unified
// cross-class generic resolver (the root-cause replacement for the same-class / identity-one-level
// special cases): given a receiver static type `recvRaw<recvArgs...>` it finds the most-derived
// declaration of (method, argc) that carries a generic Signature, applies the composed substitution to
// its paramIndex-th formal, and returns the instantiated type -- which the caller's existing argument
// cast logic then re-emits as the source's erased `(K)`/`(Foo)` cast.
//
// SAFETY: returns nil (caller keeps the erased descriptor parameter) unless the instantiated formal is
// DENOTABLE and CASTABLE at the call site -- i.e. a CLASS-scope type variable of the current class
// (funcCtx.IsTypeParam) or a concrete (dotted) class name. A method-scope `<T>` formal, a leftover
// FOREIGN bare type variable (un-substituted because the receiver was raw, or a supertype formal not
// in scope), a wildcard/capture, or a parameterized/array result all yield nil -- emitting `(T)` for a
// non-in-scope variable would not compile, and the erasure blocker bucket is scalar casts only. A JDK
// supertype reached after jar-internal substitution is resolved through the bounded JDK declaration
// table; other external provider misses yield nil. provider==nil disables the walk. Gated upstream by
// legacy option.
func ResolveInstantiatedParamType(funcCtx *class_context.ClassContext, provider ClassSigProvider, recvRaw string, recvArgs []JavaType, method, descriptor string, argc, paramIndex int) JavaType {
	if funcCtx == nil || provider == nil || recvRaw == "" || method == "" || paramIndex < 0 {
		return nil
	}
	// Gate the selected formal AFTER substitution. An unrelated producer
	// argument must not block a consumer: Mapping<? super U, ? extends T>
	// accepts U through apply(A), regardless of its result B. A formal that
	// actually depends on an upper/unbounded capture is still rejected below.
	visited := map[string]bool{}
	return resolveParamWalk(funcCtx, provider, dotToInternal(recvRaw), recvArgs, method, descriptor, argc, paramIndex, visited, nil)
}

// resolveParamWalk performs the depth-first hierarchy walk for ResolveInstantiatedParamType. sigma maps
// the CURRENT node's formal type-parameter names to their actual arguments (in terms of the original
// call site's denotable types). It is rebuilt for each supertype edge by substituting the supertype's
// type arguments through the current sigma.
func resolveParamWalk(funcCtx *class_context.ClassContext, provider ClassSigProvider, internal string, args []JavaType, method, descriptor string, argc, paramIndex int, visited map[string]bool, lexical map[string]JavaType) JavaType {
	if internal == "" || visited[internal] {
		return nil
	}
	visited[internal] = true
	classSig, methodSigs, ok := provider(internal)
	if !ok {
		// A jar-internal hierarchy may terminate at a parameterized JDK
		// declaration (ProtocolStrings -> List<String>). Reuse the bounded JDK
		// method table after composing the arguments along the preceding edges.
		instantiated, _ := InstantiateJDKMethodParamInfo(internalToDot(internal), method, argc, paramIndex, args)
		return instantiated
	}
	// sigma: this node's formal type params -> actual args (positional; raw receiver -> empty sigma).
	formals := instantiatedClassFormals(funcCtx, internal, classSig)
	sigma := map[string]JavaType{}
	for name, typ := range lexical {
		sigma[name] = typ
	}
	for _, name := range formals {
		delete(sigma, name)
	}
	bound := 0
	for i := 0; i < len(formals) && i < len(args); i++ {
		if args[i] != nil {
			sigma[formals[i]] = args[i]
			bound++
		}
	}
	// A raw generic receiver erases its parameterized supertypes as well.
	// Following Child<X> -> Parent<X> with an empty substitution otherwise
	// mistakes the declaration's X for a same-spelled caller type variable.
	// Non-generic subclasses with fixed generic ancestors still resolve below.
	if len(formals) > 0 && bound != len(formals) {
		return nil
	}
	// Most-derived declaration with a generic Signature wins: if THIS class declares (method, argc)
	// generically, it is the binding declaration -- resolve here and stop (do not let an ancestor's
	// signature shadow an override).
	if methodSigs != nil {
		// An exact concrete declaration is authoritative even without a generic
		// Signature. Do not walk past an unparameterized concrete overload and
		// mistake it for an inherited generic method with the same name and arity.
		// buildSiblingClassSig records exact descriptor keys with an empty value
		// for such declarations.
		if descriptor != "" {
			if msig, declared := methodSigs[class_context.MethodDescKey(method, descriptor)]; declared {
				if msig == "" {
					params, _, formals := resolveSourceBridgeSignature(funcCtx, provider, internal, classSig, sigma, method, descriptor, argc, visited)
					if len(params) == argc && paramIndex < len(params) && params[paramIndex] != nil {
						return substituteAndGateParam(funcCtx, params[paramIndex], nil, formals)
					}
					return nil
				}
				if len(lexical) > 0 && !lexicalMethodDescriptorMatches(funcCtx, provider, internal, msig, descriptor) {
					return nil
				}
				if !calleeSignatureVariablesBound(msig, sigma) {
					return nil
				}
				_, params, _ := ParseMethodSignatureFull(msig, funcCtx)
				if paramIndex < len(params) && params[paramIndex] != nil {
					return substituteAndGateParam(funcCtx, params[paramIndex], sigma, MethodFormalTypeParamNames(msig))
				}
				return nil
			}
		}
		// An arity-only signature can belong to a DIFFERENT overload declared
		// here while the descriptor-selected method is inherited. For example,
		// RealFieldElement<T> declares multiply(double), but inherits
		// FieldElement<T>.multiply(T): using multiply/1 for the latter stops the
		// walk at the double formal, then an erased Object/FieldElement cast is
		// invented for the T argument. An exact descriptor always won above;
		// when a competing descriptor exists, walk to the actual declaration.
		msig := methodSigs[class_context.MethodSigKey(method, argc)]
		competingHere := false
		if msig != "" && descriptor != "" {
			competingHere = class_context.NameHasSameArityOverloadMap(method, descriptor, methodSigs)
		}
		if msig != "" && !competingHere {
			if len(lexical) > 0 && !lexicalMethodDescriptorMatches(funcCtx, provider, internal, msig, descriptor) {
				return nil
			}
			if !calleeSignatureVariablesBound(msig, sigma) {
				return nil
			}
			_, params, _ := ParseMethodSignatureFull(msig, funcCtx)
			if paramIndex < len(params) && params[paramIndex] != nil {
				if t := substituteAndGateParam(funcCtx, params[paramIndex], sigma, MethodFormalTypeParamNames(msig)); t != nil {
					return t
				}
			}
			return nil
		}
	}
	// Otherwise walk the (parameterized) supertypes, composing sigma along each edge.
	sup, ifaces := ParseClassSignatureSupers(classSig)
	supers := make([]JavaType, 0, len(ifaces)+1)
	if sup != nil {
		supers = append(supers, sup)
	}
	supers = append(supers, ifaces...)
	for _, st := range supers {
		if substituted, ok := AsParameterizedType(SubstituteTypeVars(st, sigma)); ok && len(substituted.OwnerSegments) > 1 {
			leaf, owners, _, valid := lexicalReceiverBindings(funcCtx, provider, substituted)
			if valid {
				if t := resolveParamWalk(funcCtx, provider, dotToInternal(substituted.RawClassName), leaf, method, descriptor, argc, paramIndex, visited, owners); t != nil {
					return t
				}
			}
			continue
		}

		pt, isPT := st.RawType().(*JavaParameterizedType)
		if !isPT || pt.RawClassName == "" {
			raw, known := RawClassFQN(st)
			parentSig, _, available := provider(dotToInternal(raw))
			if known && available && !HasClassFormalTypeParams(parentSig) {
				if t := resolveParamWalk(funcCtx, provider, dotToInternal(raw), nil, method, descriptor, argc, paramIndex, visited, nil); t != nil {
					return t
				}
			}
			continue
		}
		childArgs := make([]JavaType, len(pt.TypeArgs))
		for i, ta := range pt.TypeArgs {
			childArgs[i] = SubstituteTypeVars(ta, sigma)
		}
		if t := resolveParamWalk(funcCtx, provider, dotToInternal(pt.RawClassName), childArgs, method, descriptor, argc, paramIndex, visited, nil); t != nil {
			return t
		}
	}
	// A class without a Signature attribute can still have raw, non-generic
	// intermediate supertypes. Their names live in the mandatory class-file
	// super/interface tables, exposed separately by SiblingSuperTypes. Only use
	// this fallback when classSig is empty: when a Signature exists it already
	// carries the authoritative parameterized edges and walking them raw would
	// discard type arguments.
	if classSig == "" && funcCtx.SiblingSuperTypes != nil {
		if rawSupers, found := funcCtx.SiblingSuperTypes(internal); found {
			for _, raw := range rawSupers {
				if t := resolveParamWalk(funcCtx, provider, dotToInternal(raw), nil, method, descriptor, argc, paramIndex, visited, nil); t != nil {
					return t
				}
			}
		}
	}
	return nil
}

// ResolveInstantiatedReturnType resolves the generic RETURN type of a call `recv.method(...)` where the
// receiver's static type is `recvRaw<recvArgs>`, by walking the receiver's supertype hierarchy (via
// provider) to the most-derived declaration of (method, argc) and substituting the receiver's actual
// type arguments through the composed type-parameter map. Returns nil when the callee is JDK/external
// (not in jar), declares no generic Signature for (method, argc) anywhere in the hierarchy, or the
// receiver args are unresolvable. Companion of ResolveInstantiatedParamType; used to recover a
// covariant or erased return whose generic Signature is inherited. It applies no
// denotability gate: callers compare the recovered erasure/args and decide the cast themselves.
func ResolveInstantiatedReturnType(funcCtx *class_context.ClassContext, provider ClassSigProvider, recvRaw string, recvArgs []JavaType, method string, argc int) JavaType {
	if funcCtx == nil || provider == nil || recvRaw == "" || method == "" {
		return nil
	}
	visited := map[string]bool{}
	return resolveReturnWalk(funcCtx, provider, dotToInternal(recvRaw), recvArgs, method, argc, visited)
}

// resolveReturnWalk performs the depth-first hierarchy walk for ResolveInstantiatedReturnType, mirroring
// resolveParamWalk but binding the callee's RETURN type. sigma maps the current node's formal
// type-parameter names to their actual arguments (in call-site-denotable terms), recomposed per edge.
func resolveReturnWalk(funcCtx *class_context.ClassContext, provider ClassSigProvider, internal string, args []JavaType, method string, argc int, visited map[string]bool) JavaType {
	if internal == "" || visited[internal] {
		return nil
	}
	visited[internal] = true
	classSig, methodSigs, ok := provider(internal)
	if !ok {
		return nil // JDK / external: not in jar
	}
	formals := instantiatedClassFormals(funcCtx, internal, classSig)
	sigma := map[string]JavaType{}
	for i := 0; i < len(formals) && i < len(args); i++ {
		if args[i] != nil {
			sigma[formals[i]] = args[i]
		}
	}
	// Most-derived declaration with a generic Signature wins (an override binds here; do not let an
	// ancestor's signature shadow it).
	if methodSigs != nil {
		if msig := methodSigs[class_context.MethodSigKey(method, argc)]; msig != "" {
			if !calleeSignatureVariablesBound(msig, sigma) {
				return nil
			}
			if _, _, ret := ParseMethodSignatureFull(msig, funcCtx); ret != nil {
				return SubstituteTypeVars(ret, methodDeclarationSubstitution(msig, sigma))
			}
			return nil
		}
	}
	// Otherwise walk the (parameterized) supertypes, composing sigma along each edge.
	sup, ifaces := ParseClassSignatureSupers(classSig)
	supers := make([]JavaType, 0, len(ifaces)+1)
	if sup != nil {
		supers = append(supers, sup)
	}
	supers = append(supers, ifaces...)
	for _, st := range supers {
		pt, isPT := st.RawType().(*JavaParameterizedType)
		if !isPT || pt.RawClassName == "" {
			raw, known := RawClassFQN(st)
			parentSig, _, available := provider(dotToInternal(raw))
			if known && available && !HasClassFormalTypeParams(parentSig) {
				if t := resolveReturnWalk(funcCtx, provider, dotToInternal(raw), nil, method, argc, visited); t != nil {
					return t
				}
			}
			continue
		}
		childArgs := make([]JavaType, len(pt.TypeArgs))
		for i, ta := range pt.TypeArgs {
			childArgs[i] = SubstituteTypeVars(ta, sigma)
		}
		if t := resolveReturnWalk(funcCtx, provider, dotToInternal(pt.RawClassName), childArgs, method, argc, visited); t != nil {
			return t
		}
	}
	return nil
}

// ResolveInstantiatedSignature resolves BOTH the parameter types and the RETURN type of a call
// `recv.method(...)` at receiver `recvRaw<recvArgs>`, walking the receiver's supertype hierarchy to the
// most-derived declaration of (method, argc) and substituting the receiver's actual type arguments. It
// mirrors ResolveInstantiatedReturnType (no denotability gate) but also returns the formal parameter
// types (substituted), so a caller can detect an UNCHECKED invocation -- a parameterized formal fed a
// raw argument, whose return javac erases to its erasure (JLS 15.12.2.6). Returns (nil, nil) when the
// callee declares no recoverable generic Signature for (method, argc) anywhere in the hierarchy. A
// walk that reaches a stable JDK declaration can return a PARTIAL parameter slice from the bounded
// JDK table while leaving the return nil; no return type is invented at that external boundary.
// MethodSigLookup resolves one target method's signature metadata on internalName
// without requiring callers to materialize a map over every method of internalName.
// When needMethods is false, only classSig and ok are inspected.
type MethodSigLookup func(internalName string, needMethods bool) (classSig, exactSig string, exactDeclared bool, aritySig string, competingSameArity, ok bool)

func methodSigLookupFromClassProvider(provider ClassSigProvider, method, descriptor string, argc int) MethodSigLookup {
	var descKey string
	if descriptor != "" {
		descKey = class_context.MethodDescKey(method, descriptor)
	}
	arityKey := class_context.MethodSigKey(method, argc)
	return func(internal string, needMethods bool) (string, string, bool, string, bool, bool) {
		classSig, methodSigs, ok := provider(internal)
		if !ok || !needMethods || methodSigs == nil {
			return classSig, "", false, "", false, ok
		}
		if descriptor != "" {
			if msig, declared := methodSigs[descKey]; declared {
				return classSig, msig, true, "", false, true
			}
		}
		aritySig := methodSigs[arityKey]
		competing := false
		if aritySig != "" && descriptor != "" {
			competing = class_context.NameHasSameArityOverloadMap(method, descriptor, methodSigs)
		}
		return classSig, "", false, aritySig, competing, true
	}
}

func ResolveInstantiatedSignature(funcCtx *class_context.ClassContext, provider ClassSigProvider, recvRaw string, recvArgs []JavaType, method string, argc int) ([]JavaType, JavaType) {
	if funcCtx == nil || provider == nil || recvRaw == "" || method == "" {
		return nil, nil
	}
	visited := map[string]bool{}
	lookup := methodSigLookupFromClassProvider(provider, method, "", argc)
	params, ret, _ := resolveSignatureWalkLookup(funcCtx, lookup, dotToInternal(recvRaw), recvArgs, method, "", argc, visited, nil)
	return params, ret
}

// ResolveInstantiatedSignatureExact is the descriptor-keyed form of
// ResolveInstantiatedSignature. The JVM descriptor identifies an overload
// uniquely, so this path can retain a generic Signature even when the
// (name,arity) index is deliberately absent because multiple overloads share
// that arity. methodFormals reports the callee's own type parameters; a caller
// using the result as a source declaration target must reject a type that still
// mentions one of those out-of-scope names.
func ResolveInstantiatedSignatureExact(funcCtx *class_context.ClassContext, provider ClassSigProvider, recvRaw string, recvArgs []JavaType, method, descriptor string, argc int) (params []JavaType, ret JavaType, methodFormals []string) {
	return ResolveInstantiatedSignatureWithDeclaration(funcCtx, provider, recvRaw, recvArgs, method, descriptor, argc, nil)
}

// ResolveInstantiatedSignatureExactLookup is the zero-map-allocation counterpart
// of ResolveInstantiatedSignatureExact using MethodSigLookup directly.
func ResolveInstantiatedSignatureExactLookup(funcCtx *class_context.ClassContext, lookup MethodSigLookup, recvRaw string, recvArgs []JavaType, method, descriptor string, argc int) (params []JavaType, ret JavaType, methodFormals []string) {
	return ResolveInstantiatedSignatureWithDeclarationLookup(funcCtx, lookup, recvRaw, recvArgs, method, descriptor, argc, nil)
}

// ResolveInstantiatedSignatureWithDeclaration also reports the selected method
// Signature and the receiver substitutions in that declaration's scope.
func ResolveInstantiatedSignatureWithDeclaration(funcCtx *class_context.ClassContext, provider ClassSigProvider, recvRaw string, recvArgs []JavaType, method, descriptor string, argc int, declaration func(string, map[string]JavaType)) ([]JavaType, JavaType, []string) {
	if funcCtx == nil || provider == nil || recvRaw == "" || method == "" || descriptor == "" {
		return nil, nil, nil
	}
	lookup := methodSigLookupFromClassProvider(provider, method, descriptor, argc)
	return ResolveInstantiatedSignatureWithDeclarationLookup(funcCtx, lookup, recvRaw, recvArgs, method, descriptor, argc, declaration)
}

// ResolveInstantiatedSignatureWithDeclarationLookup resolves the instantiated
// signature using MethodSigLookup without building per-class method maps.
func ResolveInstantiatedSignatureWithDeclarationLookup(funcCtx *class_context.ClassContext, lookup MethodSigLookup, recvRaw string, recvArgs []JavaType, method, descriptor string, argc int, declaration func(string, map[string]JavaType)) ([]JavaType, JavaType, []string) {
	if funcCtx == nil || lookup == nil || recvRaw == "" || method == "" || descriptor == "" {
		return nil, nil, nil
	}
	visited := map[string]bool{}
	return resolveSignatureWalkLookup(funcCtx, lookup, dotToInternal(recvRaw), recvArgs, method, descriptor, argc, visited, declaration)
}

// resolveSignatureWalkLookup performs the depth-first hierarchy walk for ResolveInstantiatedSignature, binding
// both the callee's PARAMETER types and RETURN type. sigma maps the current node's formal
// type-parameter names to their actual arguments (in call-site-denotable terms), recomposed per edge.
func resolveSignatureWalkLookup(funcCtx *class_context.ClassContext, lookup MethodSigLookup, internal string, args []JavaType, method, descriptor string, argc int, visited map[string]bool, declaration func(string, map[string]JavaType)) ([]JavaType, JavaType, []string) {
	if internal == "" || visited[internal] {
		return nil, nil, nil
	}
	visited[internal] = true
	classSig, exactSig, exactDeclared, aritySig, competingHere, ok := lookup(internal, true)
	if !ok {
		// The jar hierarchy may terminate at Map<K,V>/ConcurrentMap<K,V>. The
		// composed args remain authoritative even though the JDK class bytes are
		// outside the sibling provider. Recover only the stable full formals in
		// the bounded JDK table; unknown/fixed positions stay nil and the return
		// stays nil. This is enough for callers that need to restore a raw bridge
		// around an erased functional argument.
		params := make([]JavaType, argc)
		found := false
		for i := range params {
			if p := InstantiateJDKMethodParamType(internalToDot(internal), method, argc, i, args); p != nil {
				params[i] = p
				found = true
			}
		}
		if found {
			return params, nil, nil
		}
		return nil, nil, nil
	}
	formals := instantiatedClassFormals(funcCtx, internal, classSig)
	sigma := map[string]JavaType{}
	for i := 0; i < len(formals) && i < len(args); i++ {
		if args[i] != nil {
			sigma[formals[i]] = args[i]
		}
	}
	// Prefer the exact declaration. An empty descriptor-keyed entry means
	// this class declares the selected overload without a Signature; that
	// declaration is authoritative and the walk must not borrow an
	// ancestor's unrelated generic method.
	if descriptor != "" && exactDeclared {
		if len(formals) > 0 && len(args) != len(formals) {
			return nil, nil, nil
		}
		if exactSig == "" {
			return resolveSourceBridgeSignatureLookup(funcCtx, lookup, internal, classSig, sigma, method, descriptor, argc, visited)
		}
		if !calleeSignatureVariablesBound(exactSig, sigma) {
			return nil, nil, nil
		}
		if _, params, ret := ParseMethodSignatureFull(exactSig, funcCtx); ret != nil {
			// Method formals shadow same-spelled class formals. Never
			// bind a callee's independent <T> to the receiver's class T.
			methodSigma := methodDeclarationSubstitution(exactSig, sigma)
			if declaration != nil {
				declaration(exactSig, methodSigma)
			}
			subParams := make([]JavaType, len(params))
			for i, p := range params {
				subParams[i] = SubstituteTypeVars(p, methodSigma)
			}
			return subParams, SubstituteTypeVars(ret, methodSigma), MethodFormalTypeParamNames(exactSig)
		}
		return nil, nil, nil
	}
	if aritySig != "" && !competingHere {
		if !calleeSignatureVariablesBound(aritySig, sigma) {
			return nil, nil, nil
		}
		if _, params, ret := ParseMethodSignatureFull(aritySig, funcCtx); ret != nil {
			// Method formals shadow same-spelled class formals. Never
			// bind a callee's independent <T> to the receiver's class T.
			methodSigma := methodDeclarationSubstitution(aritySig, sigma)
			if declaration != nil {
				declaration(aritySig, methodSigma)
			}
			subParams := make([]JavaType, len(params))
			for i, p := range params {
				subParams[i] = SubstituteTypeVars(p, methodSigma)
			}
			return subParams, SubstituteTypeVars(ret, methodSigma), MethodFormalTypeParamNames(aritySig)
		}
		return nil, nil, nil
	}
	sup, ifaces := ParseClassSignatureSupers(classSig)
	supers := make([]JavaType, 0, len(ifaces)+1)
	if sup != nil {
		supers = append(supers, sup)
	}
	supers = append(supers, ifaces...)
	for _, st := range supers {
		pt, isPT := st.RawType().(*JavaParameterizedType)
		if !isPT || pt.RawClassName == "" {
			raw, known := RawClassFQN(st)
			parentSig, _, _, _, _, available := lookup(dotToInternal(raw), false)
			if known && available && !HasClassFormalTypeParams(parentSig) {
				if ps, r, fs := resolveSignatureWalkLookup(funcCtx, lookup, dotToInternal(raw), nil, method, descriptor, argc, visited, declaration); len(ps) > 0 || r != nil {
					return ps, r, fs
				}
			}
			continue
		}
		childArgs := make([]JavaType, len(pt.TypeArgs))
		for i, ta := range pt.TypeArgs {
			childArgs[i] = SubstituteTypeVars(ta, sigma)
		}
		if params, ret, methodFormals := resolveSignatureWalkLookup(funcCtx, lookup, dotToInternal(pt.RawClassName), childArgs, method, descriptor, argc, visited, declaration); len(params) > 0 || ret != nil {
			return params, ret, methodFormals
		}
	}
	// A non-generic intermediate class can still inherit the selected method
	// through a raw edge recorded in the mandatory superclass/interface table.
	if classSig == "" && funcCtx.SiblingSuperTypes != nil {
		if rawSupers, found := funcCtx.SiblingSuperTypes(internal); found {
			for _, raw := range rawSupers {
				if params, ret, methodFormals := resolveSignatureWalkLookup(funcCtx, lookup, dotToInternal(raw), nil, method, descriptor, argc, visited, declaration); len(params) > 0 || ret != nil {
					return params, ret, methodFormals
				}
			}
		}
	}
	return nil, nil, nil
}

func resolveSourceBridgeSignature(ctx *class_context.ClassContext, provider ClassSigProvider, owner, classSig string, sigma map[string]JavaType, method, descriptor string, argc int, visited map[string]bool) ([]JavaType, JavaType, []string) {
	return resolveSourceBridgeSignatureLookup(ctx, methodSigLookupFromClassProvider(provider, method, descriptor, argc), owner, classSig, sigma, method, descriptor, argc, visited)
}

// The empty exact entry still blocks ordinary inheritance. A separately
// witnessed omitted bridge can expose its direct parent's source declaration;
// compose that exact superclass edge rather than searching sibling interfaces
// or falling back to an arity-only overload. The callback certifies the exact
// argument loads and invokespecial/return protocol; no runtime cast is added.
func resolveSourceBridgeSignatureLookup(ctx *class_context.ClassContext, lookup MethodSigLookup, owner, classSig string, sigma map[string]JavaType, method, descriptor string, argc int, visited map[string]bool) ([]JavaType, JavaType, []string) {
	if ctx.SourceBridgeTarget == nil || len(sigma) != len(ClassFormalTypeParamNames(classSig)) {
		return nil, nil, nil
	}
	mt, err := ParseMethodDescriptor(descriptor)
	if err != nil || mt.FunctionType() == nil || len(mt.FunctionType().ParamTypes) != argc {
		return nil, nil, nil
	}
	target, proved := ctx.SourceBridgeTarget(owner, method, descriptor)
	if !proved || target == "" || target == owner {
		return nil, nil, nil
	}
	sup, _ := ParseClassSignatureSupers(classSig)
	if sup == nil {
		return nil, nil, nil
	}
	raw, known := RawClassFQN(sup)
	if !known || dotToInternal(raw) != dotToInternal(target) {
		return nil, nil, nil
	}
	var args []JavaType
	if pt, ok := AsParameterizedType(sup); ok {
		if len(pt.OwnerSegments) > 1 {
			return nil, nil, nil
		}
		args = make([]JavaType, len(pt.TypeArgs))
		for i, t := range pt.TypeArgs {
			args[i] = SubstituteTypeVars(t, sigma)
		}
	} else {
		parent, _, _, _, _, ok := lookup(target, false)
		if !ok || HasClassFormalTypeParams(parent) {
			return nil, nil, nil
		}
	}
	params, result, formals := resolveSignatureWalkLookup(ctx, lookup, target, args, method, descriptor, argc, visited, nil)
	if len(params) != argc || len(formals) != 0 {
		return nil, nil, nil
	}
	// A new source formal view must not narrow an original JVM input. This is
	// distinct from the return-only query: a substituted String or Number for
	// an Object input would otherwise insert a new payload CHECKCAST.
	for i, param := range params {
		actual, ak := sourceBridgeParameterErasure(ctx, param, 0)
		original, ok := sourceBridgeParameterErasure(nil, mt.FunctionType().ParamTypes[i], 0)
		if !ak || !ok || actual != original {
			return nil, nil, nil
		}
	}
	actual, ak := sourceBridgeParameterErasure(ctx, result, 0)
	original, ok := sourceBridgeParameterErasure(nil, mt.FunctionType().ReturnType, 0)
	if !ak || !ok || actual != original {
		return nil, nil, nil
	}
	return params, result, formals
}

// FieldSigProvider yields a jar-internal class's FIELD generic Signature by binary internal name and
// field name, or ok=false when the class is JDK/external (bytes not in jar) or the field has no generic
// Signature attribute. The dumper builds the concrete closure (it owns the byte resolver + class
// parser); the walk below consumes only strings, so the lower type/class_context packages never import
// the parser (mirrors ClassSigProvider).
type FieldSigProvider func(internalName, fieldName string) (fieldSig string, ok bool)

// ResolveInstantiatedFieldType projects a receiver through its declared supertypes and
// substitutes class formals into the field's Signature. The receiver's serialized field
// descriptor carries only the erasure.
func ResolveInstantiatedFieldType(funcCtx *class_context.ClassContext, classProvider ClassSigProvider, fieldProvider FieldSigProvider, recvRaw string, recvArgs []JavaType, fieldName string) JavaType {
	if funcCtx == nil || classProvider == nil || fieldProvider == nil || recvRaw == "" || fieldName == "" {
		return nil
	}
	visited := map[string]bool{}
	return resolveFieldWalk(funcCtx, classProvider, fieldProvider, dotToInternal(recvRaw), recvArgs, fieldName, visited, "")
}

// ResolveInstantiatedFieldTypeWithErasure validates the original declaration before
// substituting receiver arguments. Box<String>.value has source type String but
// declaration erasure Object: checking erasure AFTER substitution loses that fact.
// Missing/dependent declaring bounds and malformed Signatures stay unproved.
func ResolveInstantiatedFieldTypeWithErasure(ctx *class_context.ClassContext, classes ClassSigProvider, fields FieldSigProvider, raw string, args []JavaType, name, descriptor string) JavaType {
	if ctx == nil || classes == nil || fields == nil || raw == "" || name == "" || descriptor == "" {
		return nil
	}
	return resolveFieldWalk(ctx, classes, fields, dotToInternal(raw), args, name, map[string]bool{}, descriptor)
}

// resolveFieldWalk performs the depth-first hierarchy walk for ResolveInstantiatedFieldType. sigma maps
// the CURRENT node's formal type-parameter names to their actual arguments (in call-site-denotable
// terms), recomposed per supertype edge. The field, if declared at THIS node with a generic Signature,
// binds and is returned substituted; otherwise the parameterized supertypes are ascended.
func resolveFieldWalk(funcCtx *class_context.ClassContext, classProvider ClassSigProvider, fieldProvider FieldSigProvider, internal string, args []JavaType, fieldName string, visited map[string]bool, expectedErasure string) JavaType {
	if internal == "" || visited[internal] || (expectedErasure != "" && len(visited) >= 64) {
		return nil
	}
	visited[internal] = true
	classSig, _, ok := classProvider(internal)
	if !ok {
		return nil // JDK / external: not in jar
	}
	formals := instantiatedClassFormals(funcCtx, internal, classSig)
	if expectedErasure != "" {
		if len(formals) != len(args) {
			return nil
		}
		for _, arg := range args {
			if arg == nil {
				return nil
			}
		}
	}
	sigma := map[string]JavaType{}
	for i := 0; i < len(formals) && i < len(args); i++ {
		if args[i] != nil {
			sigma[formals[i]] = args[i]
		}
	}
	// The field, if declared HERE with a generic Signature, is the binding declaration -- substitute the
	// composed type-argument map through it and return (a subclass never re-declares an inherited field's
	// generic type, so the most-derived declaration on the walk is authoritative).
	if fsig, ok := fieldProvider(internal, fieldName); ok && fsig != "" {
		if expectedErasure != "" {
			descriptor, _, valid := EraseLexicalMethodSignatureWithThrows(classSig, "("+fsig+")V")
			if !valid || descriptor != "("+expectedErasure+")V" {
				return nil
			}
		}
		if !calleeSignatureVariablesBound(fsig, sigma) {
			return nil
		}
		if ft := ParseSignature(fsig); ft != nil {
			return SubstituteTypeVars(ft, sigma)
		}
	}
	// Otherwise ascend the (parameterized) supertypes, composing sigma along each edge.
	sup, ifaces := ParseClassSignatureSupers(classSig)
	supers := make([]JavaType, 0, len(ifaces)+1)
	if sup != nil {
		supers = append(supers, sup)
	}
	supers = append(supers, ifaces...)
	for _, st := range supers {
		pt, isPT := st.RawType().(*JavaParameterizedType)
		if !isPT || pt.RawClassName == "" {
			// A non-generic parent has no substitution to lose. A raw generic
			// parent remains unresolved: never borrow its unbound names.
			raw, known := RawClassFQN(st)
			parentSig, _, available := classProvider(dotToInternal(raw))
			if known && available && !HasClassFormalTypeParams(parentSig) {
				if t := resolveFieldWalk(funcCtx, classProvider, fieldProvider, dotToInternal(raw), nil, fieldName, visited, expectedErasure); t != nil {
					return t
				}
			}
			continue
		}
		childArgs := make([]JavaType, len(pt.TypeArgs))
		for i, ta := range pt.TypeArgs {
			childArgs[i] = SubstituteTypeVars(ta, sigma)
		}
		if t := resolveFieldWalk(funcCtx, classProvider, fieldProvider, dotToInternal(pt.RawClassName), childArgs, fieldName, visited, expectedErasure); t != nil {
			return t
		}
	}
	return nil
}

// substituteAndGateParam applies sigma to a callee formal parameter type and returns it ONLY when the
// result is denotable and castable at the call site (see ResolveInstantiatedParamType SAFETY). param is
// the pre-substitution formal; methodFormals are the callee's own method-scope type variable names.
func typeMentionsAny(t JavaType, names []string) bool {
	if t == nil || len(names) == 0 {
		return false
	}
	if w, ok := t.(*JavaWildcardType); ok {
		return w != nil && typeMentionsAny(w.Bound, names)
	}
	if pt, ok := AsParameterizedType(t); ok {
		for _, ta := range pt.TypeArgs {
			if typeMentionsAny(ta, names) {
				return true
			}
		}
		return false
	}
	if t.IsArray() {
		if arr, ok := t.RawType().(*JavaArrayType); ok && arr != nil {
			return typeMentionsAny(arr.JavaType, names)
		}
		return false
	}
	if jc, ok := t.RawType().(*JavaClass); ok && jc != nil {
		for _, mf := range names {
			if mf == jc.Name {
				return true
			}
		}
	}
	return false
}

func substituteAndGateParam(funcCtx *class_context.ClassContext, param JavaType, sigma map[string]JavaType, methodFormals []string) JavaType {
	// A method-scope `<T>` formal (whether bare `T`, array `T[]`, or nested in a parameterized type)
	// is not in scope at the call site: a `(T)` or `(T[])` cast there would either fail to compile
	// or silently bind to an unrelated same-spelled type variable on the caller.
	if len(methodFormals) > 0 && typeMentionsAny(param, methodFormals) {
		return nil
	}
	res := SubstituteTypeVars(param, sigma)
	// A lower-bounded wildcard in a consumer formal accepts its lower bound. An in-scope variable
	// provides a denotable cast target with the original erasure.
	if w, isW := lowerBoundedWildcard(res); isW {

		if bjc, okb := w.Bound.RawType().(*JavaClass); okb && funcCtx.IsTypeParam(bjc.Name) {
			return w.Bound
		}
		return nil
	}
	// Any other wildcard (unbounded `?` or upper-bounded `? extends X`) is not a denotable cast target;
	// asserting it before RawType also avoids the nil-embed panic documented on isWildcardType.
	if isWildcardType(res) {
		return nil
	}
	jc, ok := res.RawType().(*JavaClass)
	if !ok {
		// A reference array whose element is an in-scope class type variable (`T[]`, `T...`)
		// is denotable and its cast `(T[])` is an unchecked erasure-identical view of
		// `erasure(T)[]`; the rest (parameterized / primitive / foreign variable) stays nil.
		if res.IsArray() {
			if elem, isArr := res.RawType().(*JavaArrayType); isArr && elem != nil && elem.JavaType != nil {
				if ejc, isClass := elem.JavaType.RawType().(*JavaClass); isClass && ejc != nil && funcCtx.IsTypeParam(ejc.Name) {
					return res
				}
			}
		}
		// Parameterized / array / primitive: the erasure cast bucket is scalar `(K)`/`(Foo)` only, and
		// the downstream cast logic ignores non-*JavaClass expect types anyway. Stay focused.
		return nil
	}
	if funcCtx.IsTypeParam(jc.Name) {
		return res // current-class type variable -> `(K)`
	}
	if strings.Contains(jc.Name, ".") {
		return res // concrete (dotted) class -> `(com.foo.Bar)`
	}
	return nil // leftover foreign bare type variable -> not denotable
}

// Unsubstituted declaration variables retain the callee's identity. The
// caller knowing an equal-spelled name cannot license an inferred type/cast.
// Method formals are introduced by the actual Signature; class formals must
// have a real receiver/hierarchy substitution, including inherited variables.
func calleeSignatureVariablesBound(signature string, sigma map[string]JavaType) bool {
	own, refs, ok := SignatureTypeVariableReferences(signature)
	if !ok {
		return false
	}
	declared := map[string]bool{}
	for _, n := range own {
		declared[n] = true
	}
	for _, n := range refs {
		if !declared[n] && sigma[n] == nil {
			return false
		}
	}
	return true
}

// Receiver arguments bind the declaration actually rendered at this source
// site. Original Signature has no formals for a member using Outer.K; a
// verified flat declaration may redeclare K. Never infer that projection from
// caller spelling or argument count.
func instantiatedClassFormals(ctx *class_context.ClassContext, internal, signature string) []string {
	names := ClassFormalTypeParamNames(signature)
	if len(names) == 0 && ctx != nil && ctx.SiblingSourceClassFormals != nil {
		if projected, known := ctx.SiblingSourceClassFormals(internal); known {
			return projected
		}
	}
	return names
}

// SourceClassFormalNames is the common arity view for a proved source
// declaration. Field and method consumers must use the same projection;
// original member Signatures alone omit enclosing source parameters.
func SourceClassFormalNames(ctx *class_context.ClassContext, internal, signature string) []string {
	return instantiatedClassFormals(ctx, dotToInternal(internal), signature)
}

func methodDeclarationSubstitution(signature string, receiver map[string]JavaType) map[string]JavaType {
	own := MethodFormalTypeParamNames(signature)
	if len(own) == 0 {
		return receiver
	}
	result := make(map[string]JavaType, len(receiver))
	for name, typ := range receiver {
		result[name] = typ
	}
	for _, name := range own {
		delete(result, name)
	}
	return result
}
