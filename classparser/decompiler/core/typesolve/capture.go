package typesolve

import (
	"slices"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
	"github.com/yaklang/javajive/classparser/decompiler/core/ssabuild"
)

// Options supplies optional method-local evidence and an analysis work budget.
type Options struct {
	Counter      ssabuild.WorkCounter
	Hierarchy    HierarchyOracle
	Captures     map[uint16]CaptureConstraint
	GenericSites map[uint16]GenericSiteConstraint
}

// CaptureConstraint describes the result and/or one operand of an instruction.
// Tokens are method-local identities. Zero means no token. Bounds on the
// same token are conjunctive. Signatures use JVM field-signature syntax.
// SinkOperandIndex indexes SSA uses (receiver first) and defaults to the
// last operand, the value for field stores and single-argument writes.
type CaptureConstraint struct {
	CaptureTokenID         int
	UpperBoundClasses      []string
	UpperBoundSignature    string
	LowerBoundSignature    string
	SinkCaptureTokenID     int
	SinkExpectedDescriptor string
	SinkOperandIndex       *int
}

// GenericSiteConstraint can contribute evidence alongside Captures at the same PC.
type GenericSiteConstraint = CaptureConstraint

type captureBounds struct {
	classes                        []string
	upperSignature, lowerSignature string
	upperDescriptor                string
	prepared                       bool
}

func (s *solver) trackCapture() bool { return len(s.opts.Captures)+len(s.opts.GenericSites) != 0 }

func (s *solver) producer(pc uint16) int {
	a, b := s.opts.Captures[pc].CaptureTokenID, s.opts.GenericSites[pc].CaptureTokenID
	if a != 0 {
		if b != 0 && a != b {
			invalid("different capture identities on one result")
		}
		return a
	}
	return b
}

func mergeSignature(dst *string, value string) {
	if value != "" {
		if *dst != "" && *dst != value {
			invalid("inconsistent signatures for one capture")
		}
		*dst = value
	}
}

// Erase the outer type, retaining array rank and nested-class segments.
// A type variable requires caller-supplied bounds for its nominal erasure.
func signatureClass(sig string) string {
	dims := arrayRank(sig)
	if dims > 255 || dims == len(sig) || strings.Contains(sig, "CAP#") {
		invalid("invalid capture signature")
	}
	base := sig[dims:]
	if base[0] == 'T' && len(base) > 2 && base[len(base)-1] == ';' {
		return ""
	}
	if base[0] != 'L' {
		if dims != 0 && len(base) == 1 && strings.Contains("BCDFIJSZ", base) {
			return sig
		}
		invalid("invalid capture reference signature")
	}
	var erased strings.Builder
	depth := 0
	for i := 1; i < len(base); i++ {
		switch c := base[i]; c {
		case '<':
			depth++
		case '>':
			depth--
			if depth < 0 {
				invalid("unbalanced capture signature")
			}
		case ';':
			if depth == 0 {
				if i != len(base)-1 || erased.Len() == 0 {
					invalid("invalid capture class signature")
				}
				if dims == 0 {
					return erased.String()
				}
				return sig[:dims] + descriptor(erased.String())
			}
		default:
			if depth == 0 {
				if c == '.' {
					c = '$'
				}
				erased.WriteByte(c)
			}
		}
	}
	invalid("unterminated capture class signature")
	return ""
}

func (s *solver) genericSite(rec ssabuild.InstructionValues) bool {
	if !s.trackCapture() {
		return false
	}
	token := s.producer(rec.PC)
	if token != 0 {
		if len(rec.Results) != 1 {
			invalid("capture needs one instruction result")
		}
		v := s.origin(rec.Results[0])
		if v.typ.Kind != frametransfer.Ref {
			invalid("capture needs a reference result")
		}
		s.add(v, bound{token: token})
		if s.captures == nil {
			s.captures = make(map[int]*captureBounds)
		}
		if s.captures[token] == nil {
			s.captures[token] = &captureBounds{}
		}
	}
	for _, site := range [...]CaptureConstraint{s.opts.Captures[rec.PC], s.opts.GenericSites[rec.PC]} {
		if token != 0 {
			c := s.captures[token]
			s.work(len(site.UpperBoundClasses) + len(site.UpperBoundSignature) + len(site.LowerBoundSignature))
			for _, name := range site.UpperBoundClasses {
				s.work(len(name))
				if name == "" || strings.Contains(name, "CAP#") || strings.ContainsAny(name, "<>") {
					invalid("non-denotable capture upper class")
				}
				s.method("()" + descriptor(name))
				c.classes = append(c.classes, name)
			}
			mergeSignature(&c.upperSignature, site.UpperBoundSignature)
			mergeSignature(&c.lowerSignature, site.LowerBoundSignature)
		}
		if site.SinkCaptureTokenID == 0 && site.SinkExpectedDescriptor == "" {
			continue
		}
		index := len(rec.Uses) - 1
		if site.SinkOperandIndex != nil {
			index = *site.SinkOperandIndex
		}
		if index < 0 || index >= len(rec.Uses) {
			invalid("capture sink operand out of range")
		}
		v := s.origin(rec.Uses[index])
		if v.typ.Kind != frametransfer.Ref && v.typ.Kind != frametransfer.Null {
			invalid("capture sink needs a reference operand")
		}
		if site.SinkCaptureTokenID != 0 {
			s.add(v, bound{direction: upper, token: site.SinkCaptureTokenID})
		}
		if desc := site.SinkExpectedDescriptor; desc != "" {
			s.method("()" + desc)
			if !callbinding.Reference(desc) || strings.Contains(desc, "CAP#") || strings.ContainsAny(desc, "<>") {
				invalid("invalid capture sink descriptor")
			}
			s.descriptor(v, upper, desc)
		}
	}
	return token != 0
}

func (s *solver) captureClasses(c *captureBounds) []string {
	if !c.prepared {
		if c.upperSignature != "" {
			if n := signatureClass(c.upperSignature); n != "" {
				c.upperDescriptor = descriptor(n)
				s.method("()" + c.upperDescriptor)
				c.classes = append(c.classes, n)
			}
		}
		if len(c.classes) == 0 {
			base := object
			if rank := arrayRank(c.upperSignature); rank != 0 {
				base = c.upperSignature[:rank] + descriptor(object)
			}
			c.classes = []string{base}
		}
		s.sortClasses(c.classes)
		c.classes = slices.Compact(c.classes)
		c.prepared = true
	}
	return c.classes
}

func (s *solver) finishReference(v *variable, t *WebType) {
	groups := make([]producerBounds, 0, len(t.LowerClasses)+len(v.tokens))
	for _, n := range t.LowerClasses {
		groups = append(groups, producerBounds{n})
	}
	s.sortWork(len(v.tokens))
	slices.Sort(v.tokens)
	s.work(len(v.tokens) + len(v.sinks))
	for _, token := range v.tokens {
		bounds := s.captureClasses(s.captures[token])
		groups = append(groups, bounds)
		if s.upperConflict(bounds) {
			t.RefConflict = true
		}
	}
	ordinary := v.hasSeen(bound{ordinary: true})
	if len(v.tokens) == 1 && !ordinary {
		t.CaptureTokenID = v.tokens[0]
		c := s.captures[t.CaptureTokenID]
		t.CaptureUpperSignature, t.CaptureLowerSignature = c.upperSignature, c.lowerSignature
	}
	for _, expected := range v.sinks {
		if t.CaptureTokenID == expected || (len(v.tokens) == 0 && !ordinary && v.hasSeen(bound{null: true})) {
			continue
		}
		if sc := s.captures[expected]; sc != nil && sc.lowerSignature != "" && !strings.ContainsAny(sc.lowerSignature, "<>") && len(groups) > 0 {
			if lowerClass := signatureClass(sc.lowerSignature); lowerClass != "" {
				admissible := true
				for _, g := range groups {
					if s.accepts(g, lowerClass) != assignable {
						admissible = false
						break
					}
				}
				if admissible {
					continue
				}
			}
		}
		t.CaptureConflict = true
	}
	s.resolve(t, groups, v.typ.Class)
	if t.CaptureTokenID != 0 {
		t.CaptureUpperDescriptor = t.Descriptor
		if erased := s.captures[t.CaptureTokenID].upperDescriptor; erased != "" {
			t.CaptureUpperDescriptor = erased
		}
		if t.CaptureUpperSignature == "" {
			t.CaptureUpperSignature = t.Descriptor
		}
	}
}
