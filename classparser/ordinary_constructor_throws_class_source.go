package javaclassparser

import (
	"fmt"
	"strings"
)

// The two concrete writers supply these coordinates. Source spelling never
// discovers a method, a declaration boundary, or permission to edit one.
type ordinaryConstructorMethodSourceSpan struct {
	method *dumpedMethods
	start  int
}

type ordinaryConstructorClassSourceReceipt struct {
	c       *ClassObjectDumper
	current string
	bound   []*dumpedMethods
}

// Bind the completed declarations to the actual class publisher and retain
// their receipts for the final publication check.
func (c *ClassObjectDumper) newOrdinaryConstructorClassSource(source string, methods []*dumpedMethods, spans []ordinaryConstructorMethodSourceSpan) (*ordinaryConstructorClassSourceReceipt, error) {
	s := &ordinaryConstructorClassSourceReceipt{c: c, current: source}
	if !nativeProofWork(c.Work, int64(len(methods))+1) {
		return nil, fmt.Errorf("ordinary constructor class-source inventory budget")
	}
	for _, method := range methods {
		if method != nil && (method.ordinaryConstructorSource != nil || method.genericFunctionalSource != nil || method.constructorLowering != nil || method.constructorBindingSignature != "" || method.constructorAccessDeclaration != nil) {
			s.bound = append(s.bound, method)
		}
	}
	if len(s.bound) == 0 {
		return nil, nil
	}
	if len(spans) != len(methods) {
		return nil, fmt.Errorf("incomplete actual method publisher inventory")
	}
	if !s.closed() {
		return nil, fmt.Errorf("stale ordinary constructor source publication")
	}
	methodEnd := 0
	for i, span := range spans {
		m := span.method
		if m == nil || m != methods[i] || span.start < methodEnd || span.start > len(source) || len(m.code) > len(source)-span.start || source[span.start:span.start+len(m.code)] != m.code || !nativeProofWork(c.Work, int64(len(m.code))+1) {
			return nil, fmt.Errorf("unproved actual class-source method extent")
		}
		methodEnd = span.start + len(m.code)
		if m.ordinaryConstructorSource != nil || m.genericFunctionalSource != nil || m.constructorLowering != nil ||
			m.constructorBindingSignature != "" || !m.hasSourceBodyRange || strings.HasPrefix(m.methodName, "<") ||
			m.sourceRequest.role != methodSourceDeclaration {
			continue
		}
		if m.sourceBodyStart < 0 || m.sourceBodyEnd < m.sourceBodyStart ||
			m.sourceBodyEnd > len(m.code) || m.code[m.sourceBodyStart:m.sourceBodyEnd] != m.bodyCode {
			return nil, fmt.Errorf("stale declaration-writer body extent")
		}
	}
	return s, nil
}

// Reopen the original method, cache and SSA evidence in the publisher's own
// context. A private copy selects that context without mutating the dumper.
func (s *ordinaryConstructorClassSourceReceipt) closed() bool {
	if s == nil || s.c == nil {
		return false
	}
	for _, m := range s.bound {
		if m == nil || m.sourceDumper != s.c || m.sourceObject != s.c.obj || m.sourceRequest.role != methodSourceDeclaration || m.sourceCacheKey == "" || m.sourceReconstructionFailed() || !s.c.methodParameterNameCacheClosed(m.parameterNameStamp) {
			return false
		}
		cached := s.c.dumpedMethodsSet[m.sourceCacheKey]
		// A trusted retry clones cache containers. The publication identity is
		// the same consumed receipt and unchanged packet, not that container's
		// address. A changed role, body, header or original-name stamp is stale.
		if cached == nil || cached.sourceDumper != m.sourceDumper || cached.sourceObject != m.sourceObject || cached.sourceRequest != m.sourceRequest || cached.sourceCacheKey != m.sourceCacheKey || cached.parameterNameStamp != m.parameterNameStamp || cached.ordinaryConstructorSource != m.ordinaryConstructorSource || cached.genericFunctionalSource != m.genericFunctionalSource || cached.code != m.code || cached.bodyCode != m.bodyCode || cached.methodName != m.methodName || cached.sourceBodyStart != m.sourceBodyStart || cached.sourceBodyEnd != m.sourceBodyEnd || cached.hasSourceBodyRange != m.hasSourceBodyRange || cached.checkedEscape != m.checkedEscape || cached.sourceReconstructionFailed() {
			return false
		}
		if signature := m.constructorBindingSignature; signature != "" {
			if cached.constructorBindingSignature != signature || cached.constructorBindingCode != m.constructorBindingCode || m.constructorBindingCode != m.code || m.member == nil || cached.member != m.member || cached.descriptor != m.descriptor || s.c.options.sourceConstructorLowering == nil || !s.c.reconstructionPhysicalHeader() || m.methodName != "<init>" {
				return false
			}
			if descriptor, valid := sourceBridgeUTF8(s.c.obj, m.member.DescriptorIndex); !valid || descriptor != m.descriptor {
				return false
			}
			if original, proved := constructorEnclosingDeclarationSignature(s.c.obj, m.member, s.c.Work, s.c.nativeAnnotationDeclarationResolver()); !proved || original != signature {
				return false
			}
		}
		if declaration := m.constructorAccessDeclaration; declaration != nil {
			if cached.constructorAccessDeclaration != declaration || cached.member != m.member || cached.descriptor != m.descriptor || !declaration.fresh(s.c, m) {
				return false
			}
			if m.ordinaryConstructorSource == nil && m.genericFunctionalSource == nil && m.constructorLowering == nil && m.constructorBindingSignature == "" {
				continue
			}
		}
		if generic := m.genericFunctionalSource; generic != nil {
			if generic.c != s.c || !generic.finished || generic.active || generic.failed || generic.sourceContext == nil || generic.publishedCode != m.code || generic.sourceBody != m.bodyCode {
				return false
			}
			reader := *s.c
			reader.FuncCtx, reader.CurrentMethod = generic.sourceContext, generic.method
			proof := *generic
			proof.c = &reader
			if !proof.fresh() {
				return false
			}
			if m.ordinaryConstructorSource == nil && m.constructorLowering == nil {
				continue
			}
		}
		if lowering := m.constructorLowering; lowering != nil {
			if cached.constructorLowering != lowering || cached.constructorLoweringCode != m.constructorLoweringCode || m.constructorLoweringCode != m.code || m.methodName != "<init>" || m.descriptor != lowering.descriptor || s.c.constructorLowerings[lowering.descriptor] != lowering || lowering.owner != s.c.obj.GetClassName() {
				return false
			}
			// The executable packet was proved by the typed declaration writer.
			// Preserve that exact publication; FinishClass separately reopens
			// the original bytes and verifies the fresh constructor packet.
			if m.ordinaryConstructorSource == nil {
				continue
			}
		}
		if m.constructorBindingSignature != "" && m.ordinaryConstructorSource == nil {
			continue // The fresh compiled signature/packet is rechecked by FinishClass.
		}
		p := m.ordinaryConstructorSource
		if p == nil || p.c != s.c || !p.finished || p.active || p.failed || p.sourceContext == nil || p.publishedCode != m.code || p.sourceBody != m.bodyCode || len(p.receipts) != 1 {
			return false
		}
		reader := *s.c
		reader.FuncCtx, reader.CurrentMethod = p.sourceContext, p.method
		proof := *p
		proof.c = &reader
		if !proof.namesFresh() {
			return false
		}
		for _, original := range p.receipts {
			if original == nil || original.scope != p {
				return false
			}
			r := *original
			r.scope = &proof
			if !r.fresh() {
				return false
			}
		}
	}
	return true
}

func (s *ordinaryConstructorClassSourceReceipt) finish(source string) bool {
	return s != nil && source == s.current && s.closed()
}

// This checks only that a replacement cannot escape its writer-supplied body
// port. It never infers an invocation type or source permission. Unknown Unicode
// preprocessing/text blocks are rejected rather than guessed from raw bytes.
func ordinaryConstructorBodyScopeClosed(source string) bool {
	if strings.Contains(source, `\u`) || strings.Contains(source, `"""`) {
		return false
	}
	state, ignored := scanNormal, 0
	brace, paren, bracket := 0, 0, 0
	for i := 0; i < len(source); i++ {
		state = scanAdvance(source, &i, state, &ignored)
		if state != scanNormal || i >= len(source) {
			continue
		}
		switch source[i] {
		case '{':
			brace++
		case '}':
			brace--
		case '(':
			paren++
		case ')':
			paren--
		case '[':
			bracket++
		case ']':
			bracket--
		}
		if brace < 0 || paren < 0 || bracket < 0 {
			return false
		}
	}
	return state == scanNormal && brace == 0 && paren == 0 && bracket == 0
}
