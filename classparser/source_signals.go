package javaclassparser

import (
	"regexp"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/values"
)

// Closure checks can also receive historical/source-only method records. Keep
// their explicit stub sentinel and lexically inspect their emitted diagnostics;
// typed render failures remain authoritative even without diagnostic text.
func (body *dumpedMethods) sourceReconstructionFailed() bool {
	return body == nil || body.isStub || body.bodyCode == "stub" || body.incompleteValue ||
		body.malformedTry || body.hasLeakedExceptionOperand() || legacySourceHasFailureMarker(body.code)
}

func (body *dumpedMethods) hasLeakedExceptionOperand() bool {
	return hasLeakedExceptionSentinel(body.code) || hasLeakedExceptionSentinel(body.initializerCode)
}

// Structured rendering receipts are authoritative for actual generated bodies.
// A legacy source-only closure check must also retain its rejection of bare
// placeholders and generated failure comments, without treating literal data as
// a diagnostic. This is a diagnostic compatibility check, not a syntax proof.
func legacySourceHasFailureMarker(source string) bool {
	if !strings.Contains(source, DecompileStubMarker) && !strings.Contains(source, values.EmptySlotValuePlaceholder) {
		return false
	}
	found := false
	rewriteJavaSourceSegments(source, func(code string) string {
		found = strings.Contains(code, DecompileStubMarker) || strings.Contains(code, values.EmptySlotValuePlaceholder)
		return code
	}, false)
	return found
}

const shieldedJavaTrivia = `(?:[[:space:]]|/\*[^*]*\*/|//[^\r\n]*(?:\r\n?|\n))`

var leakedExceptionAssignSentinel = regexp.MustCompile(
	`(?:^|[^=!<>])=` + shieldedJavaTrivia + `*Exception(?:[\t\v\f\r ]*\n|` + shieldedJavaTrivia + `*;)`,
)

var leakedExceptionReturnThrowSentinel = regexp.MustCompile(
	`(?:^|[^\p{L}\p{N}\p{M}_$.])(?:return|throw)` + shieldedJavaTrivia + `+Exception` + shieldedJavaTrivia + `*;`,
)

var declaredExceptionWordToken = regexp.MustCompile(
	`([\p{L}\p{N}\p{M}_$>\[\]]+)` + shieldedJavaTrivia + `+Exception` + shieldedJavaTrivia + `*(?:[=,);:])`,
)

func declaresIdentifierException(code string) bool {
	for _, m := range declaredExceptionWordToken.FindAllStringSubmatch(code, -1) {
		tok := strings.TrimRight(m[1], ">[]")
		switch tok {
		case "boolean", "byte", "short", "char", "int", "long", "float", "double", "var":
			return true
		}
		if tok != "" && !isJavaKeyword(tok) {
			return true
		}
	}
	return false
}

func isSentinelPreByte(b byte) bool {
	switch b {
	case '=', '/', ' ', '\t', '\n', '\r', '\v', '\f':
		return true
	}
	return false
}

func isSentinelPostByte(b byte) bool {
	switch b {
	case ';', '/', ' ', '\t', '\n', '\r', '\v', '\f':
		return true
	}
	return false
}

// hasPossibleLeakedExceptionSentinel checks the exact boundary characters
// required immediately before and after the literal token "Exception" by both
// leakedExceptionAssignSentinel and leakedExceptionReturnThrowSentinel. Because
// rewriteJavaCode preserves quote/comment delimiter bytes, any match after
// shielding must already satisfy this boundary test in the raw source.
func hasPossibleLeakedExceptionSentinel(src string) bool {
	const needle = "Exception"
	for off := 0; off < len(src); {
		rel := strings.Index(src[off:], needle)
		if rel < 0 {
			return false
		}
		idx := off + rel
		end := idx + len(needle)
		if idx > 0 && end < len(src) && isSentinelPreByte(src[idx-1]) && isSentinelPostByte(src[end]) {
			return true
		}
		off = idx + 1
	}
	return false
}

// Inspect only code tokens. The bare value indicates an unbound handler entry
// unless the method explicitly declared a local or parameter named Exception.
func hasLeakedExceptionSentinel(src string) bool {
	if !hasPossibleLeakedExceptionSentinel(src) {
		return false
	}
	found := false
	rewriteJavaCode(src, func(code string) string {
		if (leakedExceptionAssignSentinel.MatchString(code) || leakedExceptionReturnThrowSentinel.MatchString(code)) &&
			!declaresIdentifierException(code) {
			found = true
		}
		return code
	})
	return found
}
