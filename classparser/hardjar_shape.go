package javaclassparser

import (
	"regexp"
	"strings"
)

func fixHardjarShapes(body string) string {
	return rewriteJavaCode(body, fixHardjarCodeShapes)
}

func fixHardjarCodeShapes(body string) string {
	return applyHardjarSubRules(body, nil)
}

func (c *ClassObjectDumper) fixHardjarShapesObserved(body string) string {
	if c == nil || !c.options.EnableRecoveryEvidence || c.report == nil {
		return fixHardjarShapes(body)
	}
	var ownerName string
	if c.obj != nil {
		ownerName = c.obj.GetClassName()
	}
	recordHit := func(subRule string) {
		if len(c.report.RecoveryEvidence) >= maxRecoveryObservations {
			c.report.RecoveryEvidenceTruncated = true
			return
		}
		c.report.RecoveryEvidence = append(c.report.RecoveryEvidence, RecoveryObligationObservation{
			Schema:       "javajive.recovery-observation/v1",
			Candidate:    "hardjar_shape/" + subRule,
			State:        RecoveryRuleUnproved,
			Obligation:   "compatibility_source_subrewrite",
			Scope:        "class_source/fixHardjarShapes",
			InputHash:    c.report.InputHash,
			Owner:        ownerName,
			DelegationPC: -1,
		})
	}
	return rewriteJavaCode(body, func(code string) string {
		return applyHardjarSubRules(code, recordHit)
	})
}

type hardjarSubRule struct {
	name  string
	apply func(string) string
}

func applyHardjarSubRules(body string, onHit func(string)) string {
	for _, rule := range hardjarSubRules {
		after := rule.apply(body)
		if onHit != nil && after != body {
			onHit(rule.name)
		}
		body = after
	}
	return body
}

// RegisteredHardjarSubRuleOrder returns the execution order of the shape rules.
func RegisteredHardjarSubRuleOrder() []string {
	order := make([]string, 0, len(hardjarSubRules))
	for _, rule := range hardjarSubRules {
		order = append(order, rule.name)
	}
	return order
}

var hardjarSubRules = []hardjarSubRule{
	{"fixCatchObjectAsThrowable", fixCatchObjectAsThrowable},
	{"wrapObjectTypeVarArgs", wrapObjectTypeVarArgs},
	{"wrapTernaryAssignElseCast", wrapTernaryAssignElseCast},
	{"wrapTernaryThisVsNewReturn", wrapTernaryThisVsNewReturn},
	{"wrapClassForNameAsRawClass", wrapClassForNameAsRawClass},
	{"initBlankDollarTypeLocal", initBlankDollarTypeLocal},
}

func fixCatchObjectAsThrowable(body string) string {
	if !strings.Contains(body, "catch(Object var") {
		return body
	}
	from := 0
	for {
		rel := strings.Index(body[from:], "catch(Object var")
		if rel < 0 {
			return body
		}
		i := from + rel
		ident, ok, rest := readJavaIdent(body[i+len("catch(Object "):])
		if !ok || !isDecompilerLocal(ident) || !strings.HasPrefix(rest, "){") {
			from = i + 1
			continue
		}
		body = body[:i] + "catch(Throwable " + ident + rest
		from = i + len("catch(Throwable "+ident)
		// Drop `Object varN = null;` immediately inside the catch.
		dup := "Object " + ident + " = null;"
		if j := strings.Index(body[from:], dup); j >= 0 && j < 24 {
			at := from + j
			body = body[:at] + body[at+len(dup):]
		}
	}
}

func wrapTernaryAssignElseCast(body string) string {
	from := 0
	needle := ") ? ("
	for {
		rel := strings.Index(body[from:], needle)
		if rel < 0 {
			return body
		}
		i := from + rel
		eq := strings.LastIndex(body[:i], " = ")
		if eq < 0 || i-eq > 240 {
			from = i + 1
			continue
		}
		if strings.Contains(body[eq:i], ";") || strings.Contains(body[eq:i], "{") {
			from = i + 1
			continue
		}
		identEnd := eq
		for identEnd > 0 && body[identEnd-1] == ' ' {
			identEnd--
		}
		identStart := identEnd
		for identStart > 0 && isJavaIdentChar(body[identStart-1]) {
			identStart--
		}
		ident := body[identStart:identEnd]
		if !isDecompilerLocal(ident) {
			from = i + 1
			continue
		}
		start := prevMemberStart(body, eq)
		end := nextMemberStart(body, eq)
		// A same-name catch in another scope cannot supply this assignment's type.
		if regexp.MustCompile(`catch\s*\([^)]*\b` + regexp.QuoteMeta(ident) + `\s*\)`).MatchString(body[start:end]) {
			from = i + 1
			continue
		}
		typ := identDeclaredClassType(body[start:end], ident)
		if typ == "" || typ == "Object" || isPrimitiveOrObjectName(typ) || isStmtKeyword(typ) || strings.Contains(typ, ".") || !isSimpleClassIdent(typ) {
			from = i + 1
			continue
		}
		thenOpen := i + len(") ? ")
		if thenOpen >= len(body) || body[thenOpen] != '(' {
			from = i + 1
			continue
		}
		thenClose := matchingCloseParen(body, thenOpen)
		if thenClose < 0 || !strings.HasPrefix(body[thenClose+1:], " : (") {
			from = i + 1
			continue
		}
		elseOpen := thenClose + 1 + len(" : ")
		if elseOpen >= len(body) || body[elseOpen] != '(' {
			from = i + 1
			continue
		}
		elseClose := matchingCloseParen(body, elseOpen)
		if elseClose < 0 {
			from = i + 1
			continue
		}
		// Statement-level assign only: `ident = cond ? then : else;`
		// Nested uses (map.get(ternary), return (cast)(ternary)) stay untouched.
		k := elseClose + 1
		for k < len(body) && (body[k] == ' ' || body[k] == '\t') {
			k++
		}
		if k >= len(body) || body[k] != ';' {
			from = elseClose
			continue
		}
		elseArm := body[elseOpen : elseClose+1]
		if strings.HasPrefix(elseArm, "(("+typ+")") || strings.HasPrefix(elseArm, "("+typ+")") {
			from = elseClose
			continue
		}
		inner := elseArm[1 : len(elseArm)-1]
		if !strings.Contains(inner, "(") {
			from = elseClose
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(inner), "new ") {
			from = elseClose
			continue
		}
		wrap := "((" + typ + ")(" + inner + "))"
		body = body[:elseOpen] + wrap + body[elseClose+1:]
		from = elseOpen + len(wrap)
	}
}

func wrapTernaryThisVsNewReturn(body string) string {
	needle := ") ? (this) : (new "
	from := 0
	for {
		rel := strings.Index(body[from:], needle)
		if rel < 0 {
			return body
		}
		i := from + rel
		start := prevMemberStart(body, i)
		head := body[start:i]
		brace := strings.Index(head, "{")
		if brace < 0 {
			from = i + 1
			continue
		}
		sig := head[:brace]
		paren := strings.LastIndex(sig, "(")
		if paren < 0 {
			from = i + 1
			continue
		}
		nameEnd := paren
		for nameEnd > 0 && (sig[nameEnd-1] == ' ' || sig[nameEnd-1] == '\t') {
			nameEnd--
		}
		nameStart := nameEnd
		for nameStart > 0 && isJavaIdentChar(sig[nameStart-1]) {
			nameStart--
		}
		pre := strings.TrimSpace(sig[:nameStart])
		for strings.HasSuffix(pre, ">") {
			lt := strings.LastIndex(pre, "<")
			if lt < 0 {
				break
			}
			pre = strings.TrimSpace(pre[:lt])
		}
		retEnd := len(pre)
		for retEnd > 0 && (pre[retEnd-1] == ' ' || pre[retEnd-1] == '\t') {
			retEnd--
		}
		retStart := retEnd
		for retStart > 0 && (isJavaIdentChar(pre[retStart-1]) || pre[retStart-1] == '$') {
			retStart--
		}
		ret := pre[retStart:retEnd]
		if ret == "" || ret == "void" || isStmtKeyword(ret) || isPrimitiveOrObjectName(ret) {
			from = i + 1
			continue
		}
		neu := ") ? ((" + ret + ")(this)) : (new "
		if strings.HasPrefix(body[i:], neu) {
			from = i + 1
			continue
		}
		body = body[:i] + neu + body[i+len(needle):]
		from = i + len(neu)
	}
}

func wrapClassForNameAsRawClass(body string) string {
	needle := "Class.forName("
	from := 0
	for {
		rel := strings.Index(body[from:], needle)
		if rel < 0 {
			return body
		}
		i := from + rel
		if i >= 8 && strings.HasSuffix(body[:i], "(Class)(") {
			from = i + len(needle)
			continue
		}
		j := i
		for j > 0 && (body[j-1] == ' ' || body[j-1] == '\t' || body[j-1] == '\n') {
			j--
		}
		if j == 0 || (body[j-1] != '(' && body[j-1] != ',') {
			from = i + len(needle)
			continue
		}
		head := strings.TrimRight(body[:i], " \t")
		if strings.HasSuffix(head, ")(") {
			from = i + len(needle)
			continue
		}
		// classForNameReturnCast emits a spaced `) (` cast head; an already-cast
		// operand must not gain a second raw (Class) wrap.
		if strings.HasSuffix(head, "(") {
			k := len(head) - 1
			for k > 0 && (head[k-1] == ' ' || head[k-1] == '\t' || head[k-1] == '\n') {
				k--
			}
			if k > 0 && head[k-1] == ')' {
				from = i + len(needle)
				continue
			}
		}
		open := i + len("Class.forName")
		close := matchingCloseParen(body, open)
		if close < 0 {
			from = i + 1
			continue
		}
		after := strings.TrimLeft(body[close+1:], " \t\r\n")
		// A cast inserted inside a postfix receiver changes the expression's
		// result type: (Class)(lookup()).getConstructor() casts the constructor,
		// not lookup(). Leave every member/index receiver to structural rendering.
		if strings.HasPrefix(after, ".") || strings.HasPrefix(after, "[") {
			from = close + 1
			continue
		}
		call := body[i : close+1]
		wrap := "(Class)(" + call + ")"
		body = body[:i] + wrap + body[close+1:]
		from = i + len(wrap)
	}
}

func initBlankDollarTypeLocal(body string) string {
	from := 0
	for {
		rel := strings.Index(body[from:], ";\n")
		if rel < 0 {
			return body
		}
		i := from + rel
		lineStart := strings.LastIndex(body[:i], "\n")
		if lineStart < 0 {
			from = i + 1
			continue
		}
		line := strings.TrimSpace(body[lineStart+1 : i+1])
		if strings.Contains(line, "=") || strings.Contains(line, "(") || !strings.Contains(line, " ") {
			from = i + 1
			continue
		}
		fields := strings.Fields(strings.TrimSuffix(line, ";"))
		if len(fields) != 2 {
			from = i + 1
			continue
		}
		typ, ident := fields[0], fields[1]
		if !strings.Contains(typ, "$") || !isDecompilerLocal(ident) || !isSimpleClassIdent(lastDottedIdent(typ)) {
			from = i + 1
			continue
		}
		// A blank local that is only assigned can compile without an initializer.
		// A read in the member can require initialization.
		start := prevMemberStart(body, i)
		end := nextMemberStart(body, i)
		if !blankDollarLocalHasRead(body[start:end], ident, lineStart+1-start, i+1-start) {
			from = i + 1
			continue
		}
		old := typ + " " + ident + ";"
		if !strings.Contains(body[lineStart:i+1], old) {
			from = i + 1
			continue
		}
		neu := typ + " " + ident + " = null;"
		body = body[:lineStart+1] + strings.Replace(body[lineStart+1:i+1], old, neu, 1) + body[i+1:]
		from = i + len(" = null")
	}
}

// blankDollarLocalHasRead reports whether ident has a read occurrence in member
// outside the declaration range [declFrom,declTo): an occurrence not on the LHS
// of a plain `=` assignment. Word-boundary aware (var2_1 must not match var2_10).
func blankDollarLocalHasRead(member, ident string, declFrom, declTo int) bool {
	from := 0
	for {
		rel := strings.Index(member[from:], ident)
		if rel < 0 {
			return false
		}
		i := from + rel
		occEnd := i + len(ident)
		from = occEnd
		if i > 0 && isJavaIdentChar(member[i-1]) {
			continue
		}
		if occEnd < len(member) && isJavaIdentChar(member[occEnd]) {
			continue
		}
		if i >= declFrom && occEnd <= declTo {
			continue
		}
		j := occEnd
		for j < len(member) && (member[j] == ' ' || member[j] == '\t' || member[j] == '\n' || member[j] == '\r') {
			j++
		}
		if j < len(member) && member[j] == '=' && (j+1 >= len(member) || member[j+1] != '=') {
			continue
		}
		return true
	}
}


func uniqueCastTypeOfLocal(chunk, ident string) string {
	seen := map[string]struct{}{}
	var order []string
	from := 0
	closeTok := ")(" + ident + ")"
	for {
		rel := strings.Index(chunk[from:], closeTok)
		if rel < 0 {
			break
		}
		closeParen := from + rel
		// Don't treat `(T)(ident.foo)` as a cast of ident: next char after closeTok.
		end := closeParen + len(closeTok)
		if end < len(chunk) && (isJavaIdentChar(chunk[end]) || chunk[end] == '.') {
			from = closeParen + 1
			continue
		}
		open := matchingOpenParen(chunk, closeParen)
		if open < 0 || open == 0 {
			from = closeParen + 1
			continue
		}
		// `((Type)(ident)` or `(Type)(ident)`
		typStart := open + 1
		if open > 0 && chunk[open-1] == '(' {
			typStart = open + 1
		}
		typ, ok, after := readDottedType(chunk[typStart:])
		if !ok || !strings.HasPrefix(after, ")") {
			from = closeParen + 1
			continue
		}
		simple := lastDottedIdent(typ)
		if isDecompilerLocal(simple) || isPrimitiveOrObjectName(simple) {
			from = closeParen + 1
			continue
		}
		if _, exists := seen[simple]; !exists {
			seen[simple] = struct{}{}
			order = append(order, simple)
		}
		from = closeParen + 1
	}
	if len(order) == 1 {
		return order[0]
	}
	return ""
}

func isTypeVarName(s string) bool {
	return len(s) == 1 && s[0] >= 'A' && s[0] <= 'Z'
}

// wrapObjectTypeVarArgs wraps uncast uses of an Object local that is uniquely
// cast to a type variable T (`(T)(varN)`) as method arguments `(T)(varN)`.
func wrapObjectTypeVarArgs(body string) string {
	from := 0
	for {
		rel := objectLocalDeclarationIndex(body[from:])
		if rel < 0 {
			return body
		}
		i := from + rel
		ident, ok, _ := readJavaIdent(body[i+len("Object "):])
		if !ok || !isDecompilerLocal(ident) {
			from = i + 1
			continue
		}
		start := prevMemberStart(body, i)
		end := nextMemberStart(body, i)
		member := body[start:end]
		// The same printed name can belong to a catch parameter in a disjoint
		// scope. Its Throwable uses must not inherit the later Object local's T cast.
		if regexp.MustCompile(`catch\s*\([^)]*\b` + regexp.QuoteMeta(ident) + `\s*\)`).MatchString(member) {
			from = i + 1
			continue
		}
		typ := uniqueCastTypeOfLocal(member, ident)
		if !isTypeVarName(typ) {
			if tv := uniqueAssignedTypeVar(member, ident); isTypeVarName(tv) {
				typ = tv
			} else {
				tv := enclosingTypeVar(body, i)
				if !isTypeVarName(tv) || !objectLocalAssignedFromTypeVarCast(member, ident, tv) {
					from = i + 1
					continue
				}
				typ = tv
			}
		}
		neu := wrapIdentArgsAsType(member, ident, typ)
		if neu != member {
			body = body[:start] + neu + body[end:]
			from = i + 1
			continue
		}
		from = i + 1
	}
}

func objectLocalAssignedFromTypeVarCast(chunk, ident, tv string) bool {
	needle := ident + " = "
	from := 0
	cast := "(" + tv + ")("
	for {
		rel := strings.Index(chunk[from:], needle)
		if rel < 0 {
			return false
		}
		i := from + rel
		if i > 0 && isJavaIdentChar(chunk[i-1]) {
			from = i + 1
			continue
		}
		rest := chunk[i+len(needle):]
		semi := strings.IndexByte(rest, ';')
		if semi < 0 || semi > 400 {
			from = i + 1
			continue
		}
		if strings.Contains(rest[:semi], cast) {
			return true
		}
		from = i + 1
	}
}

func wrapIdentArgsAsType(chunk, ident, typ string) string {
	from := 0
	for {
		rel := strings.Index(chunk[from:], ident)
		if rel < 0 {
			return chunk
		}
		i := from + rel
		if i > 0 && isJavaIdentChar(chunk[i-1]) {
			from = i + 1
			continue
		}
		end := i + len(ident)
		if end < len(chunk) && isJavaIdentChar(chunk[end]) {
			from = end
			continue
		}
		pre := strings.TrimRight(chunk[:i], " \t")
		if strings.HasSuffix(pre, "("+typ+")(") || strings.HasSuffix(pre, "(("+typ+")(") {
			from = end
			continue
		}
		j := i
		for j > 0 && (chunk[j-1] == ' ' || chunk[j-1] == '\t') {
			j--
		}
		if j == 0 || (chunk[j-1] != ',' && chunk[j-1] != '(') {
			from = end
			continue
		}
		k := end
		for k < len(chunk) && (chunk[k] == ' ' || chunk[k] == '\t') {
			k++
		}
		if k >= len(chunk) || (chunk[k] != ',' && chunk[k] != ')') {
			from = end
			continue
		}
		if chunk[k] == ')' {
			after := strings.TrimLeft(chunk[k+1:], " \t")
			if strings.HasPrefix(after, "->") {
				from = end
				continue
			}
		}
		wrap := "(" + typ + ")(" + ident + ")"
		chunk = chunk[:i] + wrap + chunk[end:]
		from = i + len(wrap)
	}
}

func enclosingTypeVar(body string, pos int) string {
	if t := methodTypeVarAt(body, pos); isTypeVarName(t) {
		return t
	}
	if t := classTypeVar(body); isTypeVarName(t) {
		return t
	}
	return ""
}

func classTypeVar(body string) string {
	markers := []string{"\npublic class ", "\nclass ", "\npublic static class ", "\nstatic class ", "public class ", "class "}
	best := -1
	for _, m := range markers {
		if i := strings.Index(body, m); i >= 0 && (best < 0 || i < best) {
			best = i + len(m)
		}
	}
	if best < 0 {
		return ""
	}
	rest := body[best:]
	brace := strings.Index(rest, "{")
	if brace < 0 {
		return ""
	}
	header := rest[:brace]
	lt := strings.Index(header, "<")
	if lt < 0 {
		return ""
	}
	ident, ok, _ := readJavaIdent(header[lt+1:])
	if ok && isTypeVarName(ident) {
		return ident
	}
	return ""
}

func methodTypeVarAt(body string, pos int) string {
	start := prevMemberStart(body, pos)
	head := body[start:min(pos, len(body))]
	brace := strings.Index(head, "{")
	if brace < 0 {
		return ""
	}
	sig := head[:brace]
	paren := strings.LastIndex(sig, "(")
	if paren < 0 {
		return ""
	}
	lt := strings.LastIndex(sig[:paren], "<")
	if lt < 0 {
		return ""
	}
	gt := strings.Index(sig[lt:], ">")
	if gt < 0 {
		return ""
	}
	gt += lt
	if gt > paren {
		return ""
	}
	after := strings.TrimSpace(sig[gt+1 : paren])
	first, ok, rest := readJavaIdent(after)
	if !ok {
		return ""
	}
	rest = strings.TrimSpace(rest)
	second, ok2, _ := readJavaIdent(rest)
	if !ok2 || first == "" || second == "" {
		return ""
	}
	ident, ok3, _ := readJavaIdent(sig[lt+1:])
	if ok3 && isTypeVarName(ident) {
		return ident
	}
	return ""
}

func uniqueAssignedTypeVar(chunk, ident string) string {
	seen := ""
	from := 0
	needle := ident + " = "
	for {
		rel := strings.Index(chunk[from:], needle)
		if rel < 0 {
			return seen
		}
		i := from + rel
		if i > 0 && isJavaIdentChar(chunk[i-1]) {
			from = i + 1
			continue
		}
		rest := chunk[i+len(needle):]
		semi := strings.IndexByte(rest, ';')
		if semi < 0 || semi > 400 {
			from = i + 1
			continue
		}
		assign := rest[:semi]
		tvFrom := 0
		for {
			rel2 := strings.Index(assign[tvFrom:], ")(")
			if rel2 < 0 {
				break
			}
			closeParen := tvFrom + rel2
			open := matchingOpenParen(assign, closeParen)
			if open < 0 {
				tvFrom = closeParen + 1
				continue
			}
			tv, ok, after := readJavaIdent(assign[open+1:])
			if !ok || !isTypeVarName(tv) || !strings.HasPrefix(after, ")") {
				tvFrom = closeParen + 1
				continue
			}
			if seen == "" {
				seen = tv
			} else if seen != tv {
				return ""
			}
			tvFrom = closeParen + 1
		}
		from = i + 1
	}
}

// Match the complete `Object` type token so user types ending in Object are excluded.
func objectLocalDeclarationIndex(text string) int {
	from := 0
	for {
		rel := strings.Index(text[from:], "Object var")
		if rel < 0 {
			return -1
		}
		at := from + rel
		if at == 0 || !isJavaIdentChar(text[at-1]) {
			return at
		}
		from = at + len("Object")
	}
}
