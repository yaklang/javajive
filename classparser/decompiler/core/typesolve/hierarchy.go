package typesolve

import (
	"errors"
	"slices"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// HierarchyOracle supplies direct edges using internal names. Superclass
// returns ok=false for missing metadata. IsInterface distinguishes classes
// from interfaces when that information is available.
type HierarchyOracle interface {
	Superclass(internalName string) (string, bool)
	Interfaces(internalName string) []string
	IsInterface(internalName string) (bool, bool)
}

const (
	object          = "java/lang/Object"
	serializable    = "java/io/Serializable"
	cloneable       = "java/lang/Cloneable"
	comparableClass = "java/lang/Comparable"
	number          = "java/lang/Number"
	member          = "java/lang/reflect/Member"
	annotated       = "java/lang/reflect/AnnotatedElement"
	executable      = "java/lang/reflect/Executable"
	accessible      = "java/lang/reflect/AccessibleObject"
	collection      = "java/util/Collection"
	list            = "java/util/List"
)

type hierarchyNode struct {
	parent                       string
	interfaces                   []string
	iface, kindKnown, edgesKnown bool
	// A newer JDK may add interfaces outside the modeled core families.
	openInterfaces bool
}

func class(parent string, interfaces ...string) hierarchyNode {
	return hierarchyNode{parent: parent, interfaces: interfaces, kindKnown: true, edgesKnown: true}
}

func iface(parents ...string) hierarchyNode {
	n := class(object, parents...)
	n.iface = true
	return n
}

func finalCoreClass(name string) bool {
	switch name {
	case "java/lang/String", "java/lang/Byte", "java/lang/Short", "java/lang/Integer",
		"java/lang/Long", "java/lang/Float", "java/lang/Double", "java/lang/Boolean",
		"java/lang/Character", "java/lang/reflect/Method", "java/lang/reflect/Constructor", "java/lang/reflect/Field":
		return true
	}
	return false
}

var coreHierarchy = map[string]hierarchyNode{
	object:                                   class(""),
	serializable:                             iface(),
	cloneable:                                iface(),
	comparableClass:                          iface(),
	"java/lang/CharSequence":                 iface(),
	"java/lang/Runnable":                     iface(),
	"java/lang/String":                       class(object, serializable, comparableClass, "java/lang/CharSequence"),
	number:                                   class(object, serializable),
	"java/lang/Byte":                         class(number, comparableClass),
	"java/lang/Short":                        class(number, comparableClass),
	"java/lang/Integer":                      class(number, comparableClass),
	"java/lang/Long":                         class(number, comparableClass),
	"java/lang/Float":                        class(number, comparableClass),
	"java/lang/Double":                       class(number, comparableClass),
	"java/lang/Boolean":                      class(object, serializable, comparableClass),
	"java/lang/Character":                    class(object, serializable, comparableClass),
	"java/lang/Throwable":                    class(object, serializable),
	"java/lang/Error":                        class("java/lang/Throwable"),
	"java/lang/Exception":                    class("java/lang/Throwable"),
	"java/lang/RuntimeException":             class("java/lang/Exception"),
	"java/lang/ReflectiveOperationException": class("java/lang/Exception"),
	"java/io/IOException":                    class("java/lang/Exception"),
	annotated:                                iface(),
	member:                                   iface(),
	"java/lang/reflect/GenericDeclaration":   iface(annotated),
	accessible:                               class(object, annotated),
	executable:                               class(accessible, member, "java/lang/reflect/GenericDeclaration"),
	"java/lang/reflect/Method":               class(executable),
	"java/lang/reflect/Constructor":          class(executable),
	"java/lang/reflect/Field":                class(accessible, member),
	"java/lang/Iterable":                     iface(),
	collection:                               iface("java/lang/Iterable"),
	list:                                     iface(collection),
	"java/util/Set":                          iface(collection),
	"java/util/Queue":                        iface(collection),
	"java/util/Deque":                        iface("java/util/Queue"),
	"java/util/Map":                          iface(),
	"java/util/RandomAccess":                 iface(),
	"java/util/AbstractCollection":           class(object, collection),
	"java/util/AbstractList":                 class("java/util/AbstractCollection", list),
	"java/util/AbstractSequentialList":       class("java/util/AbstractList"),
	"java/util/ArrayList":                    class("java/util/AbstractList", list, "java/util/RandomAccess", cloneable, serializable),
	"java/util/LinkedList":                   class("java/util/AbstractSequentialList", list, "java/util/Deque", cloneable, serializable),
}

func (s *solver) node(name string) hierarchyNode {
	if n, ok := s.hierarchy[name]; ok {
		return n
	}
	s.work(1)
	n, builtin := coreHierarchy[name]
	if !builtin {
		dotted := strings.ReplaceAll(name, "/", ".")
		if types.IsThrowableRooted(dotted) {
			if parents, known := types.KnownPlatformSuperTypes(dotted); known && len(parents) > 0 {
				n = class(strings.ReplaceAll(parents[0], ".", "/"))
				builtin = true
			}
		}
	}
	n.openInterfaces = builtin && name != object
	if h := s.opts.Hierarchy; h != nil {
		if parent, ok := h.Superclass(name); ok {
			n.parent, n.edgesKnown = parent, true
			n.openInterfaces = false
		}
		if isIface, ok := h.IsInterface(name); ok {
			n.iface, n.kindKnown = isIface, true
		}
		extra := h.Interfaces(name)
		if len(extra) != 0 {
			s.work(len(extra))
			n.interfaces = append(slices.Clone(n.interfaces), extra...)
			s.sortClasses(n.interfaces)
			n.interfaces = slices.Compact(n.interfaces)
		}
	}
	if s.hierarchy == nil {
		s.hierarchy = make(map[string]hierarchyNode)
	}
	s.hierarchy[name] = n
	return n
}

type closure struct {
	names          map[string]bool
	complete       bool
	openInterfaces bool
}

// This also bounds a provider that synthesizes an endless chain of new names
// when the caller hasn't supplied a work limit.
const maxHierarchyNodes = 4096

var errHierarchyLimit = errors.New("analysis_budget_exceeded: typesolve: hierarchy walk limit")

func (s *solver) ancestors(name string) closure {
	if c, ok := s.closures[name]; ok {
		return c
	}
	c := closure{names: map[string]bool{name: true, object: true}, complete: true}
	queue := []string{name}
	for i := 0; i < len(queue); i++ {
		n := s.node(queue[i])
		c.complete = c.complete && n.edgesKnown
		c.openInterfaces = c.openInterfaces || n.openInterfaces
		s.work(1 + len(n.interfaces))
		add := func(edge string) {
			if edge == "" || c.names[edge] {
				return
			}
			if len(c.names) >= maxHierarchyNodes {
				check(errHierarchyLimit)
			}
			c.names[edge] = true
			queue = append(queue, edge)
		}
		add(n.parent)
		if s.caughtClasses[queue[i]] {
			// A verified exception-table entry supplies this edge even when
			// its declaring class is outside the available hierarchy.
			add("java/lang/Throwable")
		}
		for _, edge := range n.interfaces {
			add(edge)
		}
	}
	if s.closures == nil {
		s.closures = make(map[string]closure)
	}
	s.closures[name] = c
	return c
}

func descriptor(name string) string {
	if name == "" || name[0] == '[' {
		return name
	}
	return "L" + name + ";"
}

// component returns an internal name only for a reference component.
func component(array string) string {
	part := array[1:]
	if strings.HasPrefix(part, "[") {
		return part
	}
	if strings.HasPrefix(part, "L") && strings.HasSuffix(part, ";") && len(part) > 2 {
		return part[1 : len(part)-1]
	}
	return ""
}

type relation uint8

const (
	unproved relation = iota
	incompatible
	assignable
)

func (s *solver) subtype(sub, sup string) relation {
	s.work(1)
	if sub == sup || sup == object {
		return assignable
	}
	if strings.HasPrefix(sub, "[") {
		if sup == cloneable || sup == serializable {
			return assignable
		}
		if strings.HasPrefix(sup, "[") {
			a, b := component(sub), component(sup)
			if a != "" && b != "" {
				return s.subtype(a, b)
			}
		}
		return incompatible
	}
	if strings.HasPrefix(sup, "[") {
		return incompatible
	}
	c := s.ancestors(sub)
	if c.names[sup] {
		return assignable
	}
	// The built-in table describes the listed JDK families. In particular
	// it doesn't rule out interfaces added in a different JDK release.
	target := s.node(sup)
	if _, modeled := coreHierarchy[sup]; !modeled && c.openInterfaces && target.iface {
		return unproved
	}
	if c.complete && target.kindKnown {
		return incompatible
	}
	// An unresolved interface edge cannot add a concrete superclass. A
	// complete class chain still rules out an unrelated concrete target.
	if target.kindKnown && !target.iface {
		seen := make(map[string]bool)
		for cur := sub; cur != "" && !seen[cur]; {
			s.work(1)
			seen[cur] = true
			if cur == object {
				return incompatible
			}
			n := s.node(cur)
			if !n.edgesKnown {
				break
			}
			if n.iface {
				return incompatible
			}
			cur = n.parent
		}
	}
	return unproved
}
