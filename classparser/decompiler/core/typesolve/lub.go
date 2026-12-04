package typesolve

import (
	"slices"
	"strings"
)

// A producer is either an ordinary lower class or a capture whose value
// satisfies every bound in the group. A join must admit every producer.
type producerBounds []string

func (s *solver) accepts(bounds producerBounds, target string) relation {
	result := incompatible
	for _, b := range bounds {
		switch s.subtype(b, target) {
		case assignable:
			return assignable
		case unproved:
			result = unproved
		}
	}
	return result
}

func (s *solver) satisfies(name string, uppers []string) bool {
	for _, u := range uppers {
		if s.subtype(name, u) != assignable {
			return false
		}
	}
	return true
}

// Enumerate array covariance by lifting element supertypes one dimension
// at a time. Each array itself also implements both marker interfaces.
func (s *solver) superNames(name string) []string {
	if !strings.HasPrefix(name, "[") {
		nodes := s.ancestors(name).names
		s.work(len(nodes))
		names := make([]string, 0, len(nodes))
		for n := range nodes {
			names = append(names, n)
		}
		return names
	}
	names := []string{object, cloneable, serializable}
	if elem := component(name); elem != "" {
		parents := s.superNames(elem)
		s.work(len(parents))
		for _, p := range parents {
			names = append(names, "["+descriptor(p))
		}
	} else {
		names = append(names, name)
	}
	return names
}

func arrayRank(name string) int { return len(name) - len(strings.TrimLeft(name, "[")) }

func (s *solver) candidates(groups []producerBounds) []string {
	var names []string
	for _, bound := range groups[0] {
		names = append(names, s.superNames(bound)...)
	}
	s.sortClasses(names)
	names = slices.Compact(names)
	return slices.DeleteFunc(names, func(name string) bool {
		for _, group := range groups[1:] {
			if s.accepts(group, name) != assignable {
				return true
			}
		}
		return false
	})
}

// Strip a common reference-array dimension before joining. This avoids
// materializing the marker-interface arrays at every rank of a deep array.
func (s *solver) arrayJoin(t *WebType, groups []producerBounds) string {
	rank := arrayRank(groups[0][0])
	if rank == 0 {
		return ""
	}
	s.work(len(groups))
	elements := make([]producerBounds, 0, len(groups))
	for _, group := range groups {
		if len(group) != 1 || arrayRank(group[0]) != rank {
			return ""
		}
		elem := component(group[0])
		if elem == "" {
			return ""
		}
		elements = append(elements, producerBounds{elem})
	}
	var element WebType
	for _, u := range t.UpperClasses {
		if strings.HasPrefix(u, "[") {
			if elem := component(u); elem != "" {
				element.UpperClasses = append(element.UpperClasses, elem)
			}
		}
	}
	s.resolve(&element, elements, object)
	t.AmbiguousIntersection = element.AmbiguousIntersection
	t.RefConflict = t.RefConflict || element.RefConflict
	for _, c := range element.IntersectionClasses {
		t.IntersectionClasses = append(t.IntersectionClasses, "["+descriptor(c))
	}
	s.sortClasses(t.IntersectionClasses)
	return "[" + element.Descriptor
}

// names is sorted. Strict dominance leaves cyclic metadata deterministic.
func (s *solver) minimal(names []string) []string {
	minima := make([]string, 0, len(names))
	for _, a := range names {
		dominated := false
		for _, b := range names {
			if a != b && s.subtype(b, a) == assignable && s.subtype(a, b) != assignable {
				dominated = true
				break
			}
		}
		if !dominated {
			minima = append(minima, a)
		}
	}
	return minima
}

// Among covariant arrays the class preference applies to the leaf type,
// just as it would when solving the element join independently.
func (s *solver) classCandidate(name string) bool {
	for strings.HasPrefix(name, "[") {
		name = component(name)
		if name == "" {
			return true
		}
	}
	n := s.node(name)
	return name != object && n.kindKnown && !n.iface
}

func (s *solver) incompatibleUppers(a, b string) bool {
	ab, ba := s.subtype(a, b), s.subtype(b, a)
	if ab != incompatible || ba != incompatible {
		return false
	}
	arrA, arrB := strings.HasPrefix(a, "["), strings.HasPrefix(b, "[")
	if arrA && arrB {
		x, y := component(a), component(b)
		return x == "" || y == "" || s.incompatibleUppers(x, y)
	}
	if arrA || arrB {
		return true
	}
	x, y := s.node(a), s.node(b)
	return x.kindKnown && y.kindKnown && (!x.iface && !y.iface || finalCoreClass(a) || finalCoreClass(b))
}

func (s *solver) upperConflict(uppers []string) bool {
	for i, a := range uppers {
		for _, b := range uppers[i+1:] {
			if s.incompatibleUppers(a, b) {
				return true
			}
		}
	}
	return false
}

func (s *solver) resolve(t *WebType, groups []producerBounds, fallback string) {
	t.ResolvedClass = s.selectClass(t, groups, fallback)
	t.Descriptor = descriptor(t.ResolvedClass)
	t.SatisfiesUpperBounds = !t.RefConflict && s.satisfies(t.ResolvedClass, t.UpperClasses)
}

func (s *solver) selectClass(t *WebType, groups []producerBounds, fallback string) string {
	uppers := t.UpperClasses
	if len(groups) == 0 {
		if len(uppers) == 0 {
			return fallback
		}
		minima := s.minimal(uppers)
		for _, m := range minima {
			if s.satisfies(m, uppers) {
				return m
			}
		}
		t.RefConflict = s.upperConflict(minima)
		t.AmbiguousIntersection = !t.RefConflict
		t.IntersectionClasses = minima
		return object
	}

	var provedUppers []string
	for _, u := range uppers {
		proved := true
		for _, group := range groups {
			r := s.accepts(group, u)
			proved = proved && r == assignable
			t.RefConflict = t.RefConflict || r == incompatible
		}
		if proved {
			provedUppers = append(provedUppers, u)
		}
	}
	if len(provedUppers) != len(uppers) && !t.RefConflict {
		t.RefConflict = s.upperConflict(uppers)
	}
	if len(groups) == 1 && len(groups[0]) == 1 {
		return groups[0][0]
	}
	if array := s.arrayJoin(t, groups); array != "" {
		return array
	}
	names := s.candidates(groups)
	names = append(names, provedUppers...)
	s.sortClasses(names)
	names = slices.Compact(names)
	var eligible []string
	for _, n := range names {
		if s.satisfies(n, uppers) {
			eligible = append(eligible, n)
		}
	}
	if len(eligible) != 0 {
		names = eligible
	}
	minima := s.minimal(names)
	if len(minima) == 1 {
		return minima[0]
	}
	var classes []string
	for _, n := range minima {
		if s.classCandidate(n) {
			classes = append(classes, n)
		}
	}
	if len(classes) == 1 && s.satisfies(classes[0], uppers) {
		return classes[0]
	}
	t.AmbiguousIntersection = true
	t.IntersectionClasses = minima
	resolved := object
	// Retain an array of Object when the element intersection needs a
	// denotable projection. Otherwise prefer a proved use bound if unique.
	for _, n := range names {
		if rank := arrayRank(n); rank > arrayRank(resolved) && n[rank:] == descriptor(object) {
			resolved = n
		}
	}
	if tight := s.minimal(provedUppers); len(tight) == 1 && !s.satisfies(resolved, tight) {
		resolved = tight[0]
	}
	return resolved
}
