package callbinding

import (
	"slices"
	"strings"

	"github.com/yaklang/javajive/internal/workbudget"
)

// SourceOverload describes an accessible declaration in the source lookup.
// Variable arity expansion is considered separately from fixed arity.
type SourceOverload struct {
	Method     Method
	Parameters []string
	Expanded   bool
}

func SourceOverloads(w Witness, receiver, caller string, arity int, provider Provider, work *workbudget.Budget) (target *Method, rivals []SourceOverload, complete bool) {
	if provider == nil || w.Owner == "" || arity < 0 || arity > 255 {
		return nil, nil, false
	}
	want, _, err := Descriptor(w.Desc)
	if err != nil || len(want) != arity {
		return nil, nil, false
	}
	// Search from the receiver when it is more specific than the symbolic
	// owner. The selected declaration must still be reachable from the owner.
	if receiver == "" {
		receiver = w.Owner
	}
	complete = true
	seen := map[string]bool{}
	queue := []string{w.Owner}
	receiverOnly := false
	for len(queue) != 0 || !seen[receiver] {
		if len(queue) == 0 {
			queue = append(queue, receiver)
			receiverOnly = true
		}
		owner := queue[0]
		queue = queue[1:]
		if seen[owner] {
			continue
		}
		if len(seen) >= 128 {
			return nil, nil, false
		}
		seen[owner] = true
		c, known := provider(owner)
		if !known || c.Name != owner {
			complete = false
			continue
		}
		workSize := int64(len(c.Methods)) + int64(len(c.Parents)) + 1
		if workSize > 4096 || work.Charge(workbudget.CounterGraphScans, workSize) != nil {
			return nil, nil, false
		}
		complete = complete && c.MembersComplete && (c.ParentsComplete || w.Name == "<init>")
		for _, m := range c.Methods {
			if m.Name != w.Name || m.Bridge || m.SourceInaccessible || w.Name == "<init>" && m.Static ||
				(!m.Public && !(owner == caller && m.AccessFlagsKnown && m.AccessFlags&2 != 0)) ||
				(m.Static && c.IsInterface && owner != receiver) {
				continue
			}
			ps, _, err := Descriptor(m.Desc)
			if err != nil {
				return nil, nil, false
			}
			if slices.Equal(ps, want) {
				if target == nil && !receiverOnly && m.Desc == w.Desc && m.Static == (w.Kind == Static) {
					copy := m
					target = &copy
				}
				continue
			}
			if len(ps) == arity {
				rivals = append(rivals, SourceOverload{Method: m, Parameters: ps})
			}
			if m.Varargs && len(ps) > 0 && arity >= len(ps)-1 && strings.HasPrefix(ps[len(ps)-1], "[") {
				expanded := make([]string, arity)
				copy(expanded, ps[:len(ps)-1])
				for i := len(ps) - 1; i < arity; i++ {
					expanded[i] = ps[len(ps)-1][1:]
				}
				rivals = append(rivals, SourceOverload{Method: m, Parameters: expanded, Expanded: true})
			}
		}
		if w.Name != "<init>" {
			queue = append(queue, c.Parents...)
		}
	}
	return target, rivals, complete
}

// PrimitiveWidening covers the primitive conversions available in strict
// invocation contexts, including identity.
func PrimitiveWidening(actual, formal string) bool {
	return actual == formal || variableArityPrimitiveWidening(actual, formal)
}
