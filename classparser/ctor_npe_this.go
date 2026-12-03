package javaclassparser

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// fixCtorNPECheckBeforeThis drops a requireNonNull idiom that javac emits
// immediately before `this(` / `super(` (`ident.getClass();` or
// `Objects.requireNonNull(ident);`). Those statements make `this()` not the
// first constructor call (illegal before Java 22). Lucene Analyzer$TokenStreamComponents
// is `var1.getClass(); this(var1::setReader,…)`.
// =1.
func fixCtorNPECheckBeforeThis(body string) string {

	body = stripPreludeBeforeCtorCall(body, "this(")
	body = stripPreludeBeforeCtorCall(body, "super(")
	return body
}

// fixCtorDelegationArgumentSpills folds one-use argument locals back into a
// delegating this(...) call. A decompiler may spill an invokespecial argument
// to a source local even though Java requires this(...) to be the first
// constructor statement. We only move an uninterrupted prelude at the start
// of the constructor and require declaration order to match argument order.
// Substitution keeps every expression at its original argument index, so Java
// still evaluates direct calls and restored initializer expressions left to
// right in the same order.
// =1.
func fixCtorDelegationArgumentSpills(body string) string {

	searchEnd := len(body)
	for searchEnd > 0 {
		at := strings.LastIndex(body[:searchEnd], "this(")
		if at < 0 {
			break
		}
		if !javaCodePosition(body, at) {
			searchEnd = at
			continue
		}
		lineStart := strings.LastIndex(body[:at], "\n") + 1
		if strings.TrimSpace(body[lineStart:at]) != "" {
			searchEnd = at
			continue
		}
		open := at + len("this")
		close := enumMatchingDelimiter(body, open, '(', ')')
		if close < 0 {
			searchEnd = at
			continue
		}
		semicolon := close + 1
		for semicolon < len(body) && (body[semicolon] == ' ' || body[semicolon] == '\t' || body[semicolon] == '\r') {
			semicolon++
		}
		if semicolon >= len(body) || body[semicolon] != ';' {
			searchEnd = at
			continue
		}
		blockStart, blockEnd, ok := javaBlockBoundsAt(body, at)
		if !ok {
			searchEnd = at
			continue
		}
		indent := enumLineIndent(body, lineStart)
		var reverse []enumLocalDecl
		var reverseNames []string
		cursor := lineStart
		for cursor > blockStart+1 {
			prevEnd := cursor
			if prevEnd > 0 && body[prevEnd-1] == '\n' {
				prevEnd--
			}
			prevStart := strings.LastIndex(body[:prevEnd], "\n") + 1
			if prevStart <= blockStart {
				break
			}
			if strings.TrimSpace(body[prevStart:prevEnd]) == "" {
				cursor = prevStart
				continue
			}
			decl, name, ok := parseEnumLocalInitializerLine(body, prevStart, prevEnd, indent)
			if !ok {
				break
			}
			reverse = append(reverse, decl)
			reverseNames = append(reverseNames, name)
			cursor = prevStart
		}
		if len(reverse) == 0 {
			searchEnd = at
			continue
		}
		decls := make([]enumLocalDecl, len(reverse))
		names := make([]string, len(reverseNames))
		for i := range reverse {
			decls[i] = reverse[len(reverse)-1-i]
			names[i] = reverseNames[len(reverseNames)-1-i]
		}
		first := decls[0].rangeSpan.start
		if strings.TrimSpace(body[blockStart+1:first]) != "" {
			searchEnd = at
			continue
		}
		methodBody := body[blockStart:blockEnd]
		declared := make(map[string]bool, len(names))
		unique := true
		for i, name := range names {
			if declared[name] || enumIdentifierCount(methodBody, name) != 2 {
				unique = false
				break
			}
			declared[name] = true
			if i+1 < len(decls) && strings.TrimSpace(body[decls[i].rangeSpan.end:decls[i+1].rangeSpan.start]) != "" {
				unique = false
				break
			}
		}
		if !unique {
			searchEnd = at
			continue
		}
		args := splitTopLevelArgs(body[open+1 : close])
		if len(args) == 0 {
			searchEnd = at
			continue
		}
		argTemps := make([]string, len(args))
		ordered := 0
		valid := true
		lastTempArg := -1
		for i, arg := range args {
			for _, token := range enumLocalTokens(arg) {
				if !declared[token] {
					continue
				}
				if strings.TrimSpace(arg) != token || enumIdentifierCount(arg, token) != 1 || ordered >= len(names) || names[ordered] != token || argTemps[i] != "" {
					valid = false
					break
				}
				argTemps[i] = token
				lastTempArg = i
				ordered++
			}
			if !valid {
				break
			}
		}
		if !valid || ordered != len(names) {
			searchEnd = at
			continue
		}
		parameters := ctorParameterNames(body, blockStart)
		for i := 0; i < lastTempArg; i++ {
			if argTemps[i] == "" && !ctorSafeReadOnlyArgument(args[i]) && !ctorParameterArgument(args[i], parameters) {
				valid = false
				break
			}
		}
		if !valid {
			searchEnd = at
			continue
		}
		expanded := make(map[string]string, len(names))
		for i, name := range names {
			for _, token := range enumLocalTokens(decls[i].rhs) {
				if declared[token] {
					valid = false
					break
				}
			}
			if !valid {
				break
			}
			expanded[name] = decls[i].rhs
		}
		if !valid {
			searchEnd = at
			continue
		}
		for i := range args {
			if name := argTemps[i]; name != "" {
				args[i] = expanded[name]
			}
		}
		body = body[:open+1] + strings.Join(args, ",") + body[close:]
		sort.Slice(decls, func(i, j int) bool { return decls[i].rangeSpan.start > decls[j].rangeSpan.start })
		for _, decl := range decls {
			span := decl.rangeSpan
			body = body[:span.start] + body[span.end:]
		}
		searchEnd = first
	}
	return fixCtorDelegationTrailingArgumentSpills(body)
}

// fixCtorDelegationTrailingArgumentSpills handles a complementary decompiler
// shape: javac's super(...) is rendered first, while one-use argument arrays
// are rendered as local initializers immediately after it. Moving only a
// contiguous, argument-ordered run back into its exact argument slots restores
// the required first-statement form and Java's left-to-right evaluation order.
func fixCtorDelegationTrailingArgumentSpills(body string) string {
	searchEnd := len(body)
	for searchEnd > 0 {
		at, keyword := lastCtorDelegationCall(body, searchEnd)
		if at < 0 {
			break
		}
		if !javaCodePosition(body, at) {
			searchEnd = at
			continue
		}
		lineStart := strings.LastIndex(body[:at], "\n") + 1
		if strings.TrimSpace(body[lineStart:at]) != "" {
			searchEnd = at
			continue
		}
		open := at + len(keyword)
		close := enumMatchingDelimiter(body, open, '(', ')')
		if close < 0 {
			searchEnd = at
			continue
		}
		semicolon := close + 1
		for semicolon < len(body) && (body[semicolon] == ' ' || body[semicolon] == '\t' || body[semicolon] == '\r') {
			semicolon++
		}
		if semicolon >= len(body) || body[semicolon] != ';' {
			searchEnd = at
			continue
		}
		blockStart, blockEnd, ok := javaBlockBoundsAt(body, at)
		if !ok || strings.TrimSpace(body[blockStart+1:lineStart]) != "" {
			searchEnd = at
			continue
		}
		lineEnd := strings.IndexByte(body[semicolon:], '\n')
		if lineEnd < 0 {
			lineEnd = len(body)
		} else {
			lineEnd += semicolon
		}
		if strings.TrimSpace(body[semicolon+1:lineEnd]) != "" {
			searchEnd = at
			continue
		}
		indent := enumLineIndent(body, lineStart)
		args := splitTopLevelArgs(body[open+1 : close])
		if len(args) == 0 {
			searchEnd = at
			continue
		}
		parameters := ctorParameterNames(body, blockStart)
		argumentTemps := make(map[string]bool)
		argumentTempsKnown := true
		for _, arg := range args {
			tokens, safeReferences := ctorSpillTempTokensWithParameters(arg, parameters)
			if !safeReferences {
				argumentTempsKnown = false
				break
			}
			for _, token := range tokens {
				argumentTemps[token] = true
			}
		}

		var following []enumLocalDecl
		var followingNames []string
		bridgeNames := make(map[string]bool)
		cursor := lineEnd
		if cursor < len(body) && body[cursor] == '\n' {
			cursor++
		}
		// The decompiler may leave harmless constructor scaffolding between the
		// mandatory super(...) call and a spilled argument declaration: a null
		// catch-temp initialization or a synthetic this.field = parameter write.
		// Keep those statements after super, but allow scanning past them so the
		// argument initializer can return to its original pre-super position.
		// Calls, arbitrary assignments, and nonconstant local initializers remain
		// barriers because moving values across them could change evaluation order.
		for argumentTempsKnown && cursor < blockEnd {
			end := strings.IndexByte(body[cursor:], '\n')
			if end < 0 {
				end = blockEnd
			} else {
				end += cursor
			}
			line := strings.TrimSpace(body[cursor:end])
			if line == "" {
				if end >= blockEnd {
					break
				}
				cursor = end + 1
				continue
			}
			if decl, name, ok := parseEnumLocalInitializerLine(body, cursor, end, indent); ok &&
				!argumentTemps[name] && ctorSafeReadOnlyArgument(decl.rhs) {
				bridgeNames[name] = true
				cursor = decl.rangeSpan.end
				continue
			}
			if ctorIsThisFieldParameterWrite(line, parameters) {
				if end >= blockEnd {
					break
				}
				cursor = end + 1
				continue
			}
			break
		}
		for cursor < blockEnd {
			end := strings.IndexByte(body[cursor:], '\n')
			if end < 0 {
				end = blockEnd
			} else {
				end += cursor
			}
			if strings.TrimSpace(body[cursor:end]) == "" {
				if end >= blockEnd {
					break
				}
				cursor = end + 1
				continue
			}
			decl, name, ok := parseEnumLocalInitializerLine(body, cursor, end, indent)
			if !ok {
				break
			}
			following = append(following, decl)
			followingNames = append(followingNames, name)
			cursor = decl.rangeSpan.end
		}
		if len(following) == 0 {
			searchEnd = at
			continue
		}
		available := make(map[string]int, len(followingNames))
		for i, name := range followingNames {
			available[name] = i
		}
		needed := make([]string, 0, len(followingNames))
		argNames := make(map[int][]string)
		seen := make(map[string]bool)
		lastNeededArg := -1
		for i, arg := range args {
			tokens, safeReferences := ctorSpillTempTokensWithParameters(arg, parameters)
			if !safeReferences {
				needed = nil
				break
			}
			for _, token := range tokens {
				if _, isFollowingDecl := available[token]; !isFollowingDecl {
					continue
				}
				if seen[token] || ctorSpillIdentifierCountWithParameters(arg, token, parameters) != 1 {
					needed = nil
					break
				}
				seen[token] = true
				needed = append(needed, token)
				argNames[i] = append(argNames[i], token)
				lastNeededArg = i
			}
			if needed == nil {
				break
			}
		}
		if len(needed) == 0 || len(needed) > len(followingNames) {
			searchEnd = at
			continue
		}
		ordered := true
		for i, name := range needed {
			if followingNames[i] != name || enumIdentifierCount(body[blockStart:blockEnd], name) != 2 {
				ordered = false
				break
			}
			rhsTokens, safeReferences := ctorSpillTempTokensWithParameters(following[i].rhs, parameters)
			if !safeReferences {
				ordered = false
				break
			}
			for _, token := range rhsTokens {
				if seen[token] || bridgeNames[token] {
					ordered = false
					break
				}
			}
			if !ordered {
				break
			}
		}
		methodBody := body[blockStart:blockEnd]
		for _, arg := range args {
			tokens, safeReferences := ctorSpillTempTokensWithParameters(arg, parameters)
			if !safeReferences {
				ordered = false
				break
			}
			for _, token := range tokens {
				_, isContiguous := available[token]
				// Do not partially rewrite a call if it also references a
				// generated local outside the contiguous declaration run.
				if !parameters[token] && !isContiguous && enumIdentifierCount(methodBody, token) > 1 {
					ordered = false
					break
				}
			}
			if !ordered {
				break
			}
		}
		for i := 0; ordered && i < lastNeededArg; i++ {
			if len(argNames[i]) == 0 && !ctorSafeReadOnlyArgumentInConstructor(args[i], parameters) {
				ordered = false
			}
		}
		if !ordered {
			searchEnd = at
			continue
		}
		expanded := append([]string(nil), args...)
		for i := range expanded {
			for _, name := range argNames[i] {
				decl := following[available[name]]
				expanded[i] = replaceCtorSpillIdentifier(expanded[i], name, decl.rhs)
			}
		}
		for i := len(needed) - 1; i >= 0; i-- {
			span := following[i].rangeSpan
			body = body[:span.start] + body[span.end:]
		}
		body = body[:open+1] + strings.Join(expanded, ",") + body[close:]
		searchEnd = at
	}
	return body
}

// ctorSpillTempTokens reads only Java code, not strings, comments, or text
// blocks. A generated varN name can also be a qualified member or method name;
// those shapes are ambiguous without a Java parser, so the spill rewrite
// rejects them instead of replacing the wrong identifier.
func ctorSpillTempTokens(source string) ([]string, bool) {
	return ctorSpillTempTokensWithParameters(source, nil)
}

// Constructor formal parameters are lexically resolved identifiers, even when
// used as a receiver (var1.member) or functional value (var1(...)). The
// generic spill scanner rejects those postfix forms because an unbound varN
// could instead name a generated member. In a constructor argument rewrite we
// know the formal bindings, so ignore those names as spill temporaries while
// retaining the conservative checks for every generated local.
func ctorSpillTempTokensWithParameters(source string, parameters map[string]bool) ([]string, bool) {
	var tokens []string
	var prevPrev, prev byte
	hasLambda := false
	for i := 0; i < len(source); {
		if next, skipped := skipJavaNonCode(source, i); skipped {
			i = next
			continue
		}
		ch := source[i]
		if ch == '-' && i+1 < len(source) && source[i+1] == '>' {
			hasLambda = true
		}
		if isJavaWhitespace(ch) {
			i++
			continue
		}
		if !isEnumIdentStart(ch) {
			prevPrev, prev = prev, ch
			i++
			continue
		}
		start := i
		i++
		for i < len(source) && isEnumIdentPart(source[i]) {
			i++
		}
		name := source[start:i]
		if isEnumTempName(name) {
			if parameters[name] {
				prevPrev, prev = prev, source[i-1]
				continue
			}
			nextAt := nextJavaCodeOffset(source, i)
			next := byte(0)
			if nextAt < len(source) {
				next = source[nextAt]
			}
			next2At := nextJavaCodeOffset(source, nextAt+1)
			next2 := byte(0)
			if next2At < len(source) {
				next2 = source[next2At]
			}
			next3At := nextJavaCodeOffset(source, next2At+1)
			next3 := byte(0)
			if next3At < len(source) {
				next3 = source[next3At]
			}
			unsignedRightShiftAssignment := strings.HasPrefix(source[nextAt:], ">>>=")
			prefixIncrement := (prev == '+' || prev == '-') && prevPrev == prev
			postfixIncrement := (next == '+' || next == '-') && next2 == next
			compoundAssignment := strings.ContainsRune("+-*/%&|^", rune(next)) && next2 == '=' ||
				(next == '<' || next == '>') && next2 == next && next3 == '='
			if prev == '.' || prev == ':' && prevPrev == ':' || prefixIncrement ||
				next == '.' || next == ':' || next == '(' || next == '[' ||
				next == '=' && next2 != '=' || postfixIncrement || compoundAssignment || unsignedRightShiftAssignment {
				return nil, false
			}
			tokens = append(tokens, name)
		}
		prevPrev, prev = prev, source[i-1]
	}
	// A spill referenced from a lambda may represent a value captured when the
	// lambda is created. Substituting its initializer into the lambda body would
	// defer that evaluation until the lambda runs, changing both timing and
	// side-effect behavior. Without binding-aware Java parsing, leave such
	// expressions untouched.
	if hasLambda && len(tokens) > 0 {
		return nil, false
	}
	return tokens, true
}

func ctorSpillIdentifierCount(source, name string) int {
	return ctorSpillIdentifierCountWithParameters(source, name, nil)
}

func ctorSpillIdentifierCountWithParameters(source, name string, parameters map[string]bool) int {
	tokens, safe := ctorSpillTempTokensWithParameters(source, parameters)
	if !safe {
		return -1
	}
	count := 0
	for _, token := range tokens {
		if token == name {
			count++
		}
	}
	return count
}

func nextJavaCodeOffset(source string, at int) int {
	for i := at; i < len(source); {
		if next, skipped := skipJavaNonCode(source, i); skipped {
			i = next
			continue
		}
		if isJavaWhitespace(source[i]) {
			i++
			continue
		}
		return i
	}
	return len(source)
}

func isJavaWhitespace(ch byte) bool {
	return ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '\f'
}

func replaceCtorSpillIdentifier(source, target, replacement string) string {
	var out strings.Builder
	for i := 0; i < len(source); {
		if next, skipped := skipJavaNonCode(source, i); skipped {
			out.WriteString(source[i:next])
			i = next
			continue
		}
		if !isEnumIdentStart(source[i]) {
			out.WriteByte(source[i])
			i++
			continue
		}
		start := i
		i++
		for i < len(source) && isEnumIdentPart(source[i]) {
			i++
		}
		name := source[start:i]
		if name == target {
			out.WriteString(replacement)
		} else {
			out.WriteString(name)
		}
	}
	return out.String()
}

func lastCtorDelegationCall(source string, before int) (int, string) {
	if before > len(source) {
		before = len(source)
	}
	thisAt := strings.LastIndex(source[:before], "this(")
	superAt := strings.LastIndex(source[:before], "super(")
	if thisAt > superAt {
		return thisAt, "this"
	}
	if superAt >= 0 {
		return superAt, "super"
	}
	return -1, ""
}

var ctorThisFieldParameterWritePattern = regexp.MustCompile(`^this\.[A-Za-z_$][A-Za-z0-9_$]*\s*=\s*([A-Za-z_$][A-Za-z0-9_$]*)\s*;$`)

func ctorIsThisFieldParameterWrite(line string, parameters map[string]bool) bool {
	matches := ctorThisFieldParameterWritePattern.FindStringSubmatch(strings.TrimSpace(line))
	return len(matches) == 2 && parameters[matches[1]]
}

var ctorCastTypeExpression = regexp.MustCompile(`^(?:boolean|byte|short|char|int|long|float|double|[A-Za-z_$][A-Za-z0-9_.$]*)(?:\s*<[^()]+>)?(?:\s*\[\s*\])*$`)

func ctorSafeReadOnlyArgument(expression string) bool {
	expression = strings.TrimSpace(expression)
	for len(expression) > 1 && expression[0] == '(' && enumMatchingDelimiter(expression, 0, '(', ')') == len(expression)-1 {
		expression = strings.TrimSpace(expression[1 : len(expression)-1])
	}
	if expression == "null" || expression == "true" || expression == "false" || enumMovedNumber.MatchString(expression) {
		return true
	}
	if _, err := strconv.Unquote(expression); err == nil {
		return true
	}
	if len(expression) > 2 && expression[0] == '(' {
		close := enumMatchingDelimiter(expression, 0, '(', ')')
		if close > 0 && close+1 < len(expression) && ctorCastTypeExpression.MatchString(strings.TrimSpace(expression[1:close])) {
			return ctorSafeReadOnlyArgument(expression[close+1:])
		}
	}
	return false
}

// ctorSafeReadOnlyArgumentInConstructor additionally accepts a deliberately
// small conditional-expression grammar over constructor parameters and Java
// literals. This is needed when a pure earlier argument selects a constant
// overload value, e.g. super(flag ? "a" : "b", spilledArray). It does not
// accept method calls, increments, assignments, lambdas, or unknown names.
func ctorSafeReadOnlyArgumentInConstructor(expression string, parameters map[string]bool) bool {
	expression = strings.TrimSpace(expression)
	for len(expression) > 1 && expression[0] == '(' && enumMatchingDelimiter(expression, 0, '(', ')') == len(expression)-1 {
		expression = strings.TrimSpace(expression[1 : len(expression)-1])
	}
	if ctorSafeReadOnlyArgument(expression) || parameters[expression] {
		return true
	}
	if open := strings.IndexByte(expression, '?'); open >= 0 {
		if colon := matchingJavaConditionalColon(expression, open); colon > open {
			return ctorSafeReadOnlyArgumentInConstructor(expression[:open], parameters) &&
				ctorSafeReadOnlyArgumentInConstructor(expression[open+1:colon], parameters) &&
				ctorSafeReadOnlyArgumentInConstructor(expression[colon+1:], parameters)
		}
	}
	return false
}

func matchingJavaConditionalColon(expression string, question int) int {
	depth, nested := 0, 0
	for i := question + 1; i < len(expression); {
		if next, skipped := skipJavaNonCode(expression, i); skipped {
			i = next
			continue
		}
		switch expression[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '?':
			if depth == 0 {
				nested++
			}
		case ':':
			if depth == 0 {
				if nested == 0 {
					return i
				}
				nested--
			}
		}
		i++
	}
	return -1
}

func ctorParameterArgument(expression string, parameters map[string]bool) bool {
	expression = strings.TrimSpace(expression)
	for len(expression) > 1 && expression[0] == '(' && enumMatchingDelimiter(expression, 0, '(', ')') == len(expression)-1 {
		expression = strings.TrimSpace(expression[1 : len(expression)-1])
	}
	return parameters[expression]
}

func ctorParameterNames(source string, blockStart int) map[string]bool {
	parameters := make(map[string]bool)
	if blockStart <= 0 || blockStart > len(source) {
		return parameters
	}
	header := source[:blockStart]
	close := strings.LastIndexByte(header, ')')
	if close < 0 {
		return parameters
	}
	for open := strings.LastIndexByte(header[:close], '('); open >= 0; open = strings.LastIndexByte(header[:open], '(') {
		if enumMatchingDelimiter(header, open, '(', ')') != close || !javaCodePosition(header, open) {
			continue
		}
		for _, name := range enumLocalTokens(header[open+1 : close]) {
			parameters[name] = true
		}
		return parameters
	}
	return parameters
}

func javaCodePosition(source string, target int) bool {
	if target < 0 || target >= len(source) {
		return false
	}
	for i := 0; i <= target; {
		if next, skipped := skipJavaNonCode(source, i); skipped {
			if next > target {
				return false
			}
			i = next
			continue
		}
		if i == target {
			return true
		}
		i++
	}
	return false
}

func javaBlockBoundsAt(source string, at int) (int, int, bool) {
	var stack []int
	for i := 0; i < at; {
		if next, skipped := skipJavaNonCode(source, i); skipped {
			i = next
			continue
		}
		switch source[i] {
		case '{':
			stack = append(stack, i)
		case '}':
			if len(stack) == 0 {
				return 0, 0, false
			}
			stack = stack[:len(stack)-1]
		}
		i++
	}
	if len(stack) == 0 {
		return 0, 0, false
	}
	start := stack[len(stack)-1]
	depth := 0
	for i := start; i < len(source); {
		if next, skipped := skipJavaNonCode(source, i); skipped {
			i = next
			continue
		}
		if source[i] == '{' {
			depth++
		} else if source[i] == '}' {
			depth--
			if depth == 0 {
				return start, i + 1, true
			}
		}
		i++
	}
	return 0, 0, false
}

func skipJavaNonCode(source string, at int) (int, bool) {
	if at < 0 || at >= len(source) {
		return at, false
	}
	if source[at] == '/' && at+1 < len(source) {
		if source[at+1] == '/' {
			end := strings.IndexByte(source[at+2:], '\n')
			if end < 0 {
				return len(source), true
			}
			return at + 2 + end, true
		}
		if source[at+1] == '*' {
			end := strings.Index(source[at+2:], "*/")
			if end < 0 {
				return len(source), true
			}
			return at + 2 + end + 2, true
		}
	}
	if source[at] == '"' && strings.HasPrefix(source[at:], `"""`) {
		for i := at + 3; i < len(source); {
			if source[i] == '\\' {
				i += 2
				continue
			}
			if strings.HasPrefix(source[i:], `"""`) {
				return i + 3, true
			}
			i++
		}
		return len(source), true
	}
	if source[at] == '"' || source[at] == '\'' {
		quote := source[at]
		for i := at + 1; i < len(source); {
			if source[i] == '\\' {
				i += 2
				continue
			}
			if source[i] == quote {
				return i + 1, true
			}
			i++
		}
		return len(source), true
	}
	return at, false
}

func stripPreludeBeforeCtorCall(body, call string) string {
	from := 0
	for {
		rel := strings.Index(body[from:], call)
		if rel < 0 {
			return body
		}
		at := from + rel
		j := at
		for j > 0 && (body[j-1] == ' ' || body[j-1] == '\t' || body[j-1] == '\n' || body[j-1] == '\r') {
			j--
		}
		removed := false
		if strings.HasSuffix(body[:j], ".getClass();") {
			start := j - len(".getClass();")
			k := start
			for k > 0 && isJavaIdentChar(body[k-1]) {
				k--
			}
			if k < start {
				body = body[:k] + body[at:]
				from = k + len(call)
				removed = true
			}
		} else if strings.HasSuffix(body[:j], ");") {
			open := strings.LastIndex(body[:j], "Objects.requireNonNull(")
			if open >= 0 && !strings.ContainsAny(body[open:j], "\n") {
				body = body[:open] + body[at:]
				from = open + len(call)
				removed = true
			}
		}
		if !removed {
			from = at + 1
		}
	}
}

// fixEnumClinitIllegalNew moves enum construction back to the constant list.
// javac injects name/ordinal in <clinit>, and array constructor arguments may
// be spilled into a one-use local first. Removing only `CONST = new Enum(...)`
// is insufficient: the source constant must receive the source arguments,
// with any proven one-use local initializer substituted at that argument's
// original position so allocation and side effects keep their order.
// =1.
var enumClinitNewRe = regexp.MustCompile(`(?m)^[ \t]*([A-Za-z_$][A-Za-z0-9_$]*) = new [A-Za-z0-9_.$]+\("([A-Za-z_$][A-Za-z0-9_$]*)",\d+(?:,(.*))?\);\r?\n`)

type enumSourceRange struct{ start, end int }

func fixEnumClinitIllegalNew(body string) string {

	if !strings.Contains(body, "enum ") || !strings.Contains(body, " = new ") {
		return body
	}
	type enumConstantRewrite struct{ name, args string }
	var rewrites []enumConstantRewrite
	var removals []enumSourceRange
	matches := enumClinitNewRe.FindAllStringSubmatchIndex(body, -1)
	for _, match := range matches {
		lhs := body[match[2]:match[3]]
		name := body[match[4]:match[5]]
		if lhs != name && !strings.Contains(body, " "+lhs+" = "+name+";") {
			// An obfuscated enum names its constant by the ctor's string while the
			// field has another identifier. Source can only express that as the
			// constant `name` plus an alias field `lhs = name`; without that
			// alias declaration the assignment is not the same constant.
			continue
		}
		args := ""
		if match[6] >= 0 {
			args = body[match[6]:match[7]]
		}
		blockStart, blockEnd, ok := enumClinitBlockBounds(body, match[0])
		if !ok {
			continue
		}
		indent := enumLineIndent(body, match[0])
		var renderedArgs []string
		var localRemovals []enumSourceRange
		payloadArgs := splitTopLevelArgs(args)
		directArgs, directRemovals, hadDirectLocals, directOK := expandEnumClinitDirectArgumentLocals(body, blockStart, blockEnd, match[0], indent, payloadArgs)
		supported := true
		if directOK && hadDirectLocals {
			renderedArgs = directArgs
			localRemovals = append(localRemovals, directRemovals...)
		} else {
			for _, arg := range payloadArgs {
				if !supported {
					break
				}
				rendered, consumed, ok := expandEnumClinitLocals(body, blockStart, blockEnd, match[0], indent, arg, map[string]bool{})
				if !ok {
					supported = false
					break
				}
				renderedArgs = append(renderedArgs, rendered)
				localRemovals = append(localRemovals, consumed...)
			}
		}
		if !supported {
			// Keep the original illegal expression visible for unsupported cases;
			// silently deleting it would drop constructor arguments and behavior.
			continue
		}
		if args != "" {
			if _, ok := patchEnumConstantArgs(body, name, strings.Join(renderedArgs, ", ")); !ok {
				continue
			}
			rewrites = append(rewrites, enumConstantRewrite{name, strings.Join(renderedArgs, ", ")})
		}
		removals = append(removals, localRemovals...)
		removals = append(removals, enumSourceRange{match[0], match[1]})
	}
	// Match ranges refer to the original body. Removing from right to left keeps
	// every earlier span stable, including a local immediately before its enum
	// constructor assignment.
	sort.Slice(removals, func(i, j int) bool { return removals[i].start > removals[j].start })
	lastStart := len(body) + 1
	for _, removal := range removals {
		if removal.start < 0 || removal.end > len(body) || removal.start >= removal.end || removal.end > lastStart {
			continue
		}
		body = body[:removal.start] + body[removal.end:]
		lastStart = removal.start
	}
	for _, rewrite := range rewrites {
		body, _ = patchEnumConstantArgs(body, rewrite.name, rewrite.args)
	}
	// javac synthesizes $VALUES; it is illegal in enum source. Newer javac
	// commonly materializes the array in a temporary and then assigns that
	// local, so match the assignment rather than only `new Enum[]{...}`.
	body = enumValuesAssignRe.ReplaceAllString(body, "")
	body = foldDexSpilledEnumClinitBlocks(body)
	return body
}

var (
	dexEnumVarRe       = regexp.MustCompile(`^var[0-9]+(?:_[0-9]+)*$`)
	dexEnumConstNameRe = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)
	dexEnumNewRHSRe    = regexp.MustCompile(`^new ([A-Za-z0-9_.$]+)\((.*)\)$`)
	dexEnumIntLitRe    = regexp.MustCompile(`^[0-9]+$`)
	dexEnumStrLitRe    = regexp.MustCompile(`^"([A-Za-z_$][A-Za-z0-9_$]*)"$`)
)

func foldDexSpilledEnumClinitBlocks(body string) string {
	if !strings.Contains(body, "enum ") || !strings.Contains(body, "static") {
		return body
	}
	type clinitSpan struct{ start, end int }
	var spans []clinitSpan
	pos := 0
	for pos < len(body) {
		rel := strings.Index(body[pos:], "static")
		if rel < 0 {
			break
		}
		at := pos + rel
		start, end, ok := enumClinitBlockBounds(body, at)
		if !ok || start < pos {
			pos = at + len("static")
			continue
		}
		if len(spans) == 0 || spans[len(spans)-1].start != start {
			spans = append(spans, clinitSpan{start, end})
		}
		pos = end
	}
	if len(spans) == 0 {
		return body
	}

	type enumConstantRewrite struct{ name, args string }
	var allRewrites []enumConstantRewrite
	// Apply block edits from right to left so earlier byte spans stay stable.
	for i := len(spans) - 1; i >= 0; i-- {
		sp := spans[i]
		replaced, rewrites := foldDexSpilledEnumClinitBlock(body, sp.start, sp.end)
		if replaced != body[sp.start:sp.end] {
			body = body[:sp.start] + replaced + body[sp.end:]
		}
		for _, rw := range rewrites {
			allRewrites = append(allRewrites, enumConstantRewrite{rw.name, rw.args})
		}
	}
	for _, rw := range allRewrites {
		body, _ = patchEnumConstantArgs(body, rw.name, rw.args)
	}
	return body
}

type enumConstantPayloadRewrite struct {
	name, args string
}

type dexPendingEnumNew struct {
	lineIdx       int
	hasTypeDecl   bool
	declPrefix    string
	constName     string
	payloadArgs   []string
	hasPayload    bool
	consumedLines []int
}

type dexMatchedEnumTemp struct {
	varName     string
	hasTypeDecl bool
	declPrefix  string
	constName   string
	indent      string
}

type dexBlockLineMeta struct {
	startInBlock int
	endInBlock   int
	indent       string
	hasAssign    bool
	isPureDef    bool
	lhsVar       string
	hasTypeDecl  bool
	declPrefix   string
	rhs          string
}

func foldDexSpilledEnumClinitBlock(fullBody string, blockStart, blockEnd int) (string, []enumConstantPayloadRewrite) {
	block := fullBody[blockStart:blockEnd]
	rawLines := strings.SplitAfter(block, "\n")
	if len(rawLines) < 3 {
		return block, nil
	}

	// Map byte offsets in block to line indices (skip header at 0 and closing `}` at len-1).
	lineStarts := make([]int, len(rawLines))
	off := 0
	for i, l := range rawLines {
		lineStarts[i] = off
		off += len(l)
	}

	metas := make([]dexBlockLineMeta, len(rawLines))
	nonPureAssigned := make(map[string]bool)
	pureVal := make(map[string]string)
	pendingNew := make(map[string]*dexPendingEnumNew)
	matchedTemp := make(map[int]*dexMatchedEnumTemp)
	removed := make([]bool, len(rawLines))
	var rewrites []enumConstantPayloadRewrite

	clearTracking := func() {
		pureVal = make(map[string]string)
		pendingNew = make(map[string]*dexPendingEnumNew)
	}

	resolvePayload := func(lineIdx int, indent string, rawPayload []string) (string, []int, bool) {
		if len(rawPayload) == 0 {
			return "", nil, true
		}
		allPure := true
		pureResolved := make([]string, len(rawPayload))
		for i, arg := range rawPayload {
			tokens := enumLocalTokens(arg)
			if len(tokens) == 0 {
				pureResolved[i] = strings.TrimSpace(arg)
				continue
			}
			cur := arg
			okArg := true
			for _, tok := range tokens {
				val, known := pureVal[tok]
				if !known {
					okArg = false
					break
				}
				cur = replaceEnumIdentifier(cur, tok, val)
			}
			if !okArg {
				allPure = false
				break
			}
			pureResolved[i] = strings.TrimSpace(cur)
		}
		if allPure {
			return strings.Join(pureResolved, ", "), nil, true
		}

		// Fall back to existing contiguous/immediate stack-spill payload resolution
		// only when every consumed span lands cleanly on surviving lines before lineIdx.
		beforeByte := blockStart + lineStarts[lineIdx]
		var consumed []enumSourceRange
		var renderedArgs []string
		directArgs, directRemovals, hadDirect, directOK := expandEnumClinitDirectArgumentLocals(fullBody, blockStart, blockEnd, beforeByte, indent, rawPayload)
		if directOK && hadDirect {
			renderedArgs = directArgs
			consumed = directRemovals
		} else {
			for _, arg := range rawPayload {
				rendered, more, ok := expandEnumClinitLocals(fullBody, blockStart, blockEnd, beforeByte, indent, arg, map[string]bool{})
				if !ok {
					return "", nil, false
				}
				renderedArgs = append(renderedArgs, rendered)
				consumed = append(consumed, more...)
			}
		}
		var lineIndices []int
		for _, r := range consumed {
			foundIdx := -1
			for li := 1; li < lineIdx; li++ {
				absStart := blockStart + lineStarts[li]
				absEnd := absStart + len(rawLines[li])
				if r.start >= absStart && r.end <= absEnd && !removed[li] {
					foundIdx = li
					break
				}
			}
			if foundIdx < 0 {
				return "", nil, false
			}
			lineIndices = append(lineIndices, foundIdx)
		}
		return strings.Join(renderedArgs, ", "), lineIndices, true
	}

	depth := 0
	for i := 1; i < len(rawLines)-1; i++ {
		raw := rawLines[i]
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		delta, okBraces := enumLineBraceDelta(trimmed)
		if !okBraces || depth != 0 || delta != 0 {
			depth += delta
			clearTracking()
			// Be conservative: any local assigned inside nested control flow might
			// have non-pure/reassigned uses; mark mentioned generated locals unsafe to delete.
			for _, tok := range enumAllIdentTokens(trimmed) {
				if dexEnumVarRe.MatchString(tok) {
					nonPureAssigned[tok] = true
				}
			}
			continue
		}

		indent := enumLineIndent(raw, 0)
		metas[i] = dexBlockLineMeta{
			startInBlock: lineStarts[i],
			endInBlock:   lineStarts[i] + len(raw),
			indent:       indent,
		}

		lhsTarget, hasTypeDecl, declPrefix, rhs, isAssign := parseTopLevelEnumAssign(trimmed)
		if !isAssign {
			for _, tok := range enumAllIdentTokens(trimmed) {
				delete(pendingNew, tok)
			}
			continue
		}

		isGenVar := dexEnumVarRe.MatchString(lhsTarget)
		// Any expression/statement reading a pending enum temp invalidates direct forwarding
		// except `CONST = varTmp;` (handled below) or pure alias copy `T varCopy = varTmp;`.
		if m := dexEnumNewRHSRe.FindStringSubmatch(rhs); m != nil {
			args := splitTopLevelArgs(m[2])
			for _, tok := range enumAllIdentTokens(rhs) {
				delete(pendingNew, tok)
			}
			if len(args) >= 2 {
				strName, okName := resolveSpilledEnumConstName(args[0], pureVal)
				okOrd := resolveSpilledEnumOrdinal(args[1], pureVal)
				if okName && okOrd && (!isGenVar || !hasEnumConstantDeclBefore(fullBody, blockStart, strName)) {
					if !isGenVar && strName == lhsTarget && hasEnumConstantDeclBefore(fullBody, blockStart, lhsTarget) {
						payloadStr, consumedLines, okPayload := resolvePayload(i, indent, args[2:])
						if okPayload {
							if len(args) > 2 {
								rewrites = append(rewrites, enumConstantPayloadRewrite{name: lhsTarget, args: payloadStr})
							}
							removed[i] = true
							for _, cl := range consumedLines {
								removed[cl] = true
							}
							continue
						}
					}
				} else if isGenVar && okName && okOrd && hasEnumConstantDeclBefore(fullBody, blockStart, strName) {
					payloadStr, consumedLines, okPayload := resolvePayload(i, indent, args[2:])
					if okPayload {
						delete(pureVal, lhsTarget)
						pendingNew[lhsTarget] = &dexPendingEnumNew{
							lineIdx:       i,
							hasTypeDecl:   hasTypeDecl,
							declPrefix:    declPrefix,
							constName:     strName,
							payloadArgs:   []string{payloadStr},
							hasPayload:    len(args) > 2,
							consumedLines: consumedLines,
						}
						metas[i].hasAssign = true
						metas[i].lhsVar = lhsTarget
						metas[i].hasTypeDecl = hasTypeDecl
						metas[i].declPrefix = declPrefix
						metas[i].rhs = rhs
						continue
					}
				}
			}
			if isGenVar {
				delete(pureVal, lhsTarget)
				delete(pendingNew, lhsTarget)
				nonPureAssigned[lhsTarget] = true
			}
			continue
		}

		// Check `CONST = varTmp;`
		if !isGenVar && !hasTypeDecl && dexEnumVarRe.MatchString(rhs) && hasEnumConstantDeclBefore(fullBody, blockStart, lhsTarget) {
			if p, ok := pendingNew[rhs]; ok && p.constName == lhsTarget {
				delete(pendingNew, rhs)
				removed[i] = true
				for _, cl := range p.consumedLines {
					removed[cl] = true
				}
				if p.hasPayload && len(p.payloadArgs) > 0 {
					rewrites = append(rewrites, enumConstantPayloadRewrite{name: lhsTarget, args: p.payloadArgs[0]})
				}
				matchedTemp[p.lineIdx] = &dexMatchedEnumTemp{
					varName:     rhs,
					hasTypeDecl: p.hasTypeDecl,
					declPrefix:  p.declPrefix,
					constName:   lhsTarget,
					indent:      metas[p.lineIdx].indent,
				}
				continue
			}
			// Reached unknown/unmatched write using pending new -> invalidate it.
			delete(pendingNew, rhs)
			continue
		}

		// Ordinary assignment to a generated local or non-enum target.
		isPureCopyOfVar := isGenVar && dexEnumVarRe.MatchString(rhs)
		if !isPureCopyOfVar {
			for _, tok := range enumAllIdentTokens(rhs) {
				delete(pendingNew, tok)
			}
		}
		if !isGenVar {
			continue
		}
		delete(pendingNew, lhsTarget)
		metas[i].hasAssign = true
		metas[i].lhsVar = lhsTarget
		metas[i].hasTypeDecl = hasTypeDecl
		metas[i].declPrefix = declPrefix
		metas[i].rhs = rhs
		if isEnumPureLiteral(rhs) {
			pureVal[lhsTarget] = rhs
			metas[i].isPureDef = true
		} else if isPureCopyOfVar {
			if v, ok := pureVal[rhs]; ok {
				pureVal[lhsTarget] = v
			} else {
				delete(pureVal, lhsTarget)
			}
			metas[i].isPureDef = true
		} else {
			delete(pureVal, lhsTarget)
			nonPureAssigned[lhsTarget] = true
		}
	}

	// Fixed-point dead pure-local elimination inside static {}.
	// A matched EnumType varTmp = new EnumType(...) reads nothing once lowered to
	// `EnumType varTmp = CONST;`, and can be deleted iff `varTmp` has zero reads.
	changed := true
	for changed {
		changed = false
		readVars := make(map[string]bool)
		for i := 1; i < len(rawLines)-1; i++ {
			if removed[i] {
				continue
			}
			if matchedTemp[i] != nil {
				// Rewrites to `[Type ]varTmp = CONST;` -> reads only enum constant (not generated locals).
				continue
			}
			m := metas[i]
			if m.hasAssign && m.lhsVar != "" {
				for _, tok := range enumAllIdentTokens(m.rhs) {
					if dexEnumVarRe.MatchString(tok) {
						readVars[tok] = true
					}
				}
				continue
			}
			for _, tok := range enumAllIdentTokens(rawLines[i]) {
				if dexEnumVarRe.MatchString(tok) {
					readVars[tok] = true
				}
			}
		}
		for i := 1; i < len(rawLines)-1; i++ {
			if removed[i] {
				continue
			}
			if mt := matchedTemp[i]; mt != nil {
				if !nonPureAssigned[mt.varName] && !readVars[mt.varName] {
					removed[i] = true
					changed = true
				}
				continue
			}
			m := metas[i]
			if m.hasAssign && m.isPureDef && m.lhsVar != "" && !nonPureAssigned[m.lhsVar] && !readVars[m.lhsVar] {
				removed[i] = true
				changed = true
			}
		}
	}

	var out strings.Builder
	out.Grow(len(block))
	for i, raw := range rawLines {
		if removed[i] {
			continue
		}
		if mt := matchedTemp[i]; mt != nil {
			nl := ""
			if strings.HasSuffix(raw, "\r\n") {
				nl = "\r\n"
			} else if strings.HasSuffix(raw, "\n") {
				nl = "\n"
			}
			if mt.hasTypeDecl && mt.declPrefix != "" {
				out.WriteString(mt.indent + mt.declPrefix + " " + mt.varName + " = " + mt.constName + ";" + nl)
			} else {
				out.WriteString(mt.indent + mt.varName + " = " + mt.constName + ";" + nl)
			}
			continue
		}
		out.WriteString(raw)
	}
	return out.String(), rewrites
}

func hasEnumConstantDeclBefore(body string, limit int, constName string) bool {
	if limit > len(body) {
		limit = len(body)
	}
	for lineStart := 0; lineStart < limit; {
		lineEnd := strings.IndexByte(body[lineStart:limit], '\n')
		if lineEnd < 0 {
			lineEnd = limit
		} else {
			lineEnd += lineStart
		}
		trimmed := strings.TrimSpace(body[lineStart:lineEnd])
		if strings.HasPrefix(trimmed, constName) {
			pos := len(constName)
			afterName := pos
			for afterName < len(trimmed) && (trimmed[afterName] == ' ' || trimmed[afterName] == '\t') {
				afterName++
			}
			if afterName == len(trimmed) || trimmed[afterName] == ',' || trimmed[afterName] == ';' || trimmed[afterName] == '(' || trimmed[afterName] == '{' {
				return true
			}
		}
		if lineEnd == limit {
			break
		}
		lineStart = lineEnd + 1
	}
	return false
}

func parseTopLevelEnumAssign(trimmed string) (lhsName string, hasTypeDecl bool, declPrefix string, rhs string, ok bool) {
	if !strings.HasSuffix(trimmed, ";") {
		return "", false, "", "", false
	}
	stmt := strings.TrimSpace(trimmed[:len(trimmed)-1])
	eq := -1
	depth := 0
	var quote byte
	for i := 0; i < len(stmt); i++ {
		ch := stmt[i]
		if quote != 0 {
			if ch == '\\' {
				i++
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		switch ch {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ';':
			if depth == 0 {
				return "", false, "", "", false
			}
		case '=':
			if depth == 0 && eq < 0 && i > 0 && stmt[i-1] == ' ' && i+1 < len(stmt) && stmt[i+1] == ' ' {
				eq = i
			} else if depth == 0 && (i == 0 || (stmt[i-1] != '=' && stmt[i-1] != '!' && stmt[i-1] != '<' && stmt[i-1] != '>')) && (i+1 >= len(stmt) || stmt[i+1] != '=') {
				// Reject compound operators like += or unspaced weird forms cleanly.
				if eq < 0 {
					return "", false, "", "", false
				}
			}
		}
	}
	if eq <= 0 {
		return "", false, "", "", false
	}
	lhs := strings.TrimSpace(stmt[:eq])
	rhs = strings.TrimSpace(stmt[eq+1:])
	if lhs == "" || rhs == "" || strings.ContainsAny(lhs, ".[]()") {
		return "", false, "", "", false
	}
	// If lhs ends cleanly with an identifier preceded by space, it's `Type varName`.
	if sp := strings.LastIndexAny(lhs, " \t"); sp >= 0 {
		prefix := strings.TrimSpace(lhs[:sp])
		name := strings.TrimSpace(lhs[sp+1:])
		if prefix == "" || !dexEnumVarRe.MatchString(name) {
			return "", false, "", "", false
		}
		return name, true, prefix, rhs, true
	}
	if !dexEnumConstNameRe.MatchString(lhs) {
		return "", false, "", "", false
	}
	return lhs, false, "", rhs, true
}

func resolveSpilledEnumConstName(arg string, pureVal map[string]string) (string, bool) {
	a := strings.TrimSpace(arg)
	if dexEnumVarRe.MatchString(a) {
		if v, ok := pureVal[a]; ok {
			a = v
		}
	}
	m := dexEnumStrLitRe.FindStringSubmatch(a)
	if m == nil {
		return "", false
	}
	return m[1], true
}

func resolveSpilledEnumOrdinal(arg string, pureVal map[string]string) bool {
	a := strings.TrimSpace(arg)
	if dexEnumVarRe.MatchString(a) {
		if v, ok := pureVal[a]; ok {
			a = v
		}
	}
	return dexEnumIntLitRe.MatchString(a)
}

var enumPureClassLitRe = regexp.MustCompile(`^[A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)*(?:\[\])*\.class$`)
var enumPureBoxValueOfRe = regexp.MustCompile(`^(?:Byte|Short|Integer|Long|Float|Double|Boolean|Character)\.valueOf\((.+)\)$`)
var enumPureCastPrefixRe = regexp.MustCompile(`^\(\s*[A-Za-z_$][\w$.\[\]]*\s*\)\s*\((.+)\)$`)

func isEnumPureLiteral(rhs string) bool {
	return isEnumPureLiteralDepth(rhs, 0)
}

func isEnumPureLiteralDepth(rhs string, depth int) bool {
	if depth > 4 {
		return false
	}
	s := strings.TrimSpace(rhs)
	if s == "" {
		return false
	}
	if s == "null" || s == "true" || s == "false" || enumMovedNumber.MatchString(s) {
		return true
	}

	if s == "Boolean.TRUE" || s == "Boolean.FALSE" || enumPureClassLitRe.MatchString(s) {
		return true
	}
	if m := enumPureBoxValueOfRe.FindStringSubmatch(s); m != nil && isEnumPureLiteralDepth(m[1], depth+1) {
		return true
	}
	if m := enumPureCastPrefixRe.FindStringSubmatch(s); m != nil && isEnumPureLiteralDepth(m[1], depth+1) {
		return true
	}

	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		quote := s[0]
		for i := 1; i < len(s)-1; i++ {
			if s[i] == '\\' {
				i++
				if i >= len(s)-1 {
					return false
				}
				continue
			}
			if s[i] == quote {
				return false
			}
		}
		return true
	}
	return false
}

func enumLineBraceDelta(line string) (int, bool) {
	delta := 0
	var quote byte
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if quote != 0 {
			if ch == '\\' {
				i++
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '/' && i+1 < len(line) && line[i+1] == '/' {
			break
		}
		if ch == '/' && i+1 < len(line) && line[i+1] == '*' {
			end := strings.Index(line[i+2:], "*/")
			if end < 0 {
				return 0, false
			}
			i += end + 3
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '{' {
			delta++
		} else if ch == '}' {
			delta--
		}
	}
	return delta, quote == 0
}

func enumAllIdentTokens(source string) []string {
	var out []string
	var quote byte
	for i := 0; i < len(source); {
		ch := source[i]
		if quote != 0 {
			if ch == '\\' {
				i += 2
				continue
			}
			if ch == quote {
				quote = 0
			}
			i++
			continue
		}
		if ch == '/' && i+1 < len(source) && source[i+1] == '/' {
			if nl := strings.IndexByte(source[i:], '\n'); nl >= 0 {
				i += nl + 1
				continue
			}
			break
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			i++
			continue
		}
		if !isEnumIdentStart(ch) {
			i++
			continue
		}
		start := i
		i++
		for i < len(source) && isEnumIdentPart(source[i]) {
			i++
		}
		out = append(out, source[start:i])
	}
	return out
}

var enumValuesAssignRe = regexp.MustCompile(`(?m)^[ \t]*\$VALUES[ \t]*=[ \t]*[^;\r\n]+;\r?\n?`)

// The backing-array protocol proves this enum's compiler array field, which
// source regenerates. Its original assignment is therefore not source. Javac
// spells the field $VALUES, but an obfuscator can rename it, so strip the
// proved name too -- and only inside a static initializer, so a method's local
// or parameter that happens to share the name is never touched.
func stripEnumBackingAssignment(body, name string) string {
	if name == "" {
		return body
	}
	// Reads of the proved field render as values(). Its clinit store renders
	// the same way (`values() = ...`), which is not a Java assignment. An
	// obfuscated spelling can also survive when the select is not rewritten.
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`(?m)^[ \t]*values\(\)[ \t]*=[ \t]*[^;\r\n]+;\r?\n?`),
	}
	if name != "$VALUES" {
		patterns = append(patterns, regexp.MustCompile(`(?m)^[ \t]*`+regexp.QuoteMeta(name)+`[ \t]*=[ \t]*[^;\r\n]+;\r?\n?`))
	}
	var matches [][]int
	for _, pattern := range patterns {
		matches = append(matches, pattern.FindAllStringIndex(body, -1)...)
	}
	if len(matches) == 0 {
		return body
	}
	var removals []enumSourceRange
	for _, match := range matches {
		start, end, ok := enumClinitBlockBounds(body, match[0])
		if !ok || match[0] < start || match[1] > end {
			continue
		}
		removals = append(removals, enumSourceRange{match[0], match[1]})
	}
	sort.Slice(removals, func(i, j int) bool { return removals[i].start > removals[j].start })
	lastStart := len(body) + 1
	for _, removal := range removals {
		if removal.start < 0 || removal.end > len(body) || removal.start >= removal.end || removal.end > lastStart {
			continue
		}
		body = body[:removal.start] + body[removal.end:]
		lastStart = removal.start
	}
	return body
}

func patchEnumConstantArgs(body, name, args string) (string, bool) {
	if args == "" {
		return body, false
	}
	for lineStart := 0; lineStart < len(body); {
		lineEnd := strings.IndexByte(body[lineStart:], '\n')
		if lineEnd < 0 {
			lineEnd = len(body)
		} else {
			lineEnd += lineStart
		}
		line := body[lineStart:lineEnd]
		trimmed := strings.TrimLeft(line, " \t")
		indent := len(line) - len(trimmed)
		if strings.HasPrefix(trimmed, name) {
			pos := len(name)
			afterName := pos
			for afterName < len(trimmed) && (trimmed[afterName] == ' ' || trimmed[afterName] == '\t') {
				afterName++
			}
			if afterName == len(trimmed) || trimmed[afterName] == ',' || trimmed[afterName] == ';' || trimmed[afterName] == '(' || trimmed[afterName] == '{' {
				constantEnd := pos
				if afterName < len(trimmed) && trimmed[afterName] == '(' {
					close := enumMatchingDelimiter(trimmed, afterName, '(', ')')
					if close < 0 {
						return body, false
					}
					constantEnd = close + 1
				}
				replacement := trimmed[:pos] + "(" + args + ")" + trimmed[constantEnd:]
				return body[:lineStart+indent] + replacement + body[lineEnd:], true
			}
		}
		if lineEnd == len(body) {
			break
		}
		lineStart = lineEnd + 1
	}
	return body, false
}

func enumClinitBlockBounds(body string, at int) (int, int, bool) {
	lineStart := strings.LastIndex(body[:at], "\n") + 1
	for lineStart >= 0 {
		lineEnd := strings.IndexByte(body[lineStart:], '\n')
		if lineEnd < 0 {
			return 0, 0, false
		}
		lineEnd += lineStart
		line := strings.TrimSpace(body[lineStart:lineEnd])
		if strings.HasPrefix(line, "static") && strings.HasSuffix(line, "{") && !strings.Contains(line, "(") {
			close := strings.Index(body[lineEnd:], "\n\t}")
			if close < 0 {
				return 0, 0, false
			}
			return lineStart, lineEnd + close + len("\n\t}"), true
		}
		if lineStart == 0 {
			break
		}
		lineStart = strings.LastIndex(body[:lineStart-1], "\n") + 1
	}
	return 0, 0, false
}

func enumLineIndent(body string, lineStart int) string {
	end := lineStart
	for end < len(body) && (body[end] == ' ' || body[end] == '\t') {
		end++
	}
	return body[lineStart:end]
}

func expandEnumClinitLocals(body string, blockStart, blockEnd, before int, indent, expression string, active map[string]bool) (string, []enumSourceRange, bool) {
	locals := enumLocalTokens(expression)
	var removals []enumSourceRange
	for _, name := range locals {
		if active[name] || enumIdentifierCount(expression, name) != 1 || enumIdentifierCount(body[blockStart:blockEnd], name) != 2 {
			return "", nil, false
		}
		decl, ok := findEnumLocalInitializer(body, blockStart, before, indent, name)
		if !ok {
			return "", nil, false
		}
		active[name] = true
		rhs, nested, ok := expandEnumClinitLocals(body, blockStart, decl.rangeSpan.start, decl.rangeSpan.start, indent, decl.rhs, active)
		delete(active, name)
		if !ok {
			return "", nil, false
		}
		expression = replaceEnumIdentifier(expression, name, rhs)
		removals = append(removals, nested...)
		removals = append(removals, decl.rangeSpan)
	}
	return strings.TrimSpace(expression), removals, true
}

type enumLocalDecl struct {
	rangeSpan enumSourceRange
	rhs       string
}

// expandEnumClinitDirectArgumentLocals expands direct local arguments from a
// compiler-generated enum constructor call. It only moves a run of unique,
// single-use local initializers when their declaration order is identical to
// the constructor argument order and no other statement lies between them.
// This is the shape javac emits when an enum argument stack is spilled into
// locals; preserving that order also preserves side effects inside initializers.
func expandEnumClinitDirectArgumentLocals(body string, blockStart, blockEnd, before int, indent string, args []string) ([]string, []enumSourceRange, bool, bool) {
	names := make([]string, 0, len(args))
	argNames := make(map[int]string)
	seen := make(map[string]bool)
	for i, arg := range args {
		tokens := enumLocalTokens(arg)
		if len(tokens) == 0 {
			continue
		}
		name := strings.TrimSpace(arg)
		if len(tokens) != 1 || name != tokens[0] || seen[name] {
			return nil, nil, true, false
		}
		seen[name] = true
		names = append(names, name)
		argNames[i] = name
	}
	if len(names) == 0 {
		return args, nil, false, true
	}
	if blockStart < 0 || blockEnd > len(body) || before <= blockStart || before > blockEnd {
		return nil, nil, true, false
	}
	block := body[blockStart:blockEnd]
	decls := make(map[string]enumLocalDecl, len(names))
	lastStart := -1
	for _, name := range names {
		if enumIdentifierCount(block, name) != 2 {
			return nil, nil, true, false
		}
		decl, ok := findEnumLocalDeclaration(body, blockStart, before, indent, name)
		if !ok || decl.rangeSpan.start <= lastStart {
			return nil, nil, true, false
		}
		if len(enumLocalTokens(decl.rhs)) != 0 {
			return nil, nil, true, false
		}
		decls[name] = decl
		lastStart = decl.rangeSpan.start
	}

	// The declarations must form one uninterrupted run, in the same order as
	// their arguments. Crossing an arbitrary statement could move a call,
	// assignment, or exception point across enum construction.
	first := decls[names[0]].rangeSpan.start
	expected := 0
	for lineStart := first; lineStart < before; {
		lineEnd := strings.IndexByte(body[lineStart:], '\n')
		if lineEnd < 0 {
			lineEnd = len(body)
		} else {
			lineEnd += lineStart
		}
		if strings.TrimSpace(body[lineStart:lineEnd]) != "" {
			if expected >= len(names) {
				return nil, nil, true, false
			}
			decl, name, ok := parseEnumLocalInitializerLine(body, lineStart, lineEnd, indent)
			if !ok || name != names[expected] || decl.rangeSpan.start != decls[name].rangeSpan.start {
				return nil, nil, true, false
			}
			expected++
		}
		if lineEnd == len(body) {
			break
		}
		lineStart = lineEnd + 1
	}
	if expected != len(names) {
		return nil, nil, true, false
	}

	expanded := append([]string(nil), args...)
	removals := make([]enumSourceRange, 0, len(names))
	for i, name := range argNames {
		decl := decls[name]
		expanded[i] = replaceEnumIdentifier(expanded[i], name, decl.rhs)
		removals = append(removals, decl.rangeSpan)
	}
	return expanded, removals, true, true
}

func findEnumLocalDeclaration(body string, blockStart, before int, indent, name string) (enumLocalDecl, bool) {
	lineStart := strings.IndexByte(body[blockStart:before], '\n')
	if lineStart < 0 {
		return enumLocalDecl{}, false
	}
	lineStart += blockStart + 1
	var found enumLocalDecl
	count := 0
	for lineStart < before {
		lineEnd := strings.IndexByte(body[lineStart:before], '\n')
		if lineEnd < 0 {
			lineEnd = before
		} else {
			lineEnd += lineStart
		}
		decl, candidate, ok := parseEnumLocalInitializerLine(body, lineStart, lineEnd, indent)
		if ok && candidate == name {
			found = decl
			count++
		}
		if lineEnd == before {
			break
		}
		lineStart = lineEnd + 1
	}
	return found, count == 1
}

func parseEnumLocalInitializerLine(body string, lineStart, lineEnd int, indent string) (enumLocalDecl, string, bool) {
	if lineStart < 0 || lineEnd > len(body) || lineStart >= lineEnd || enumLineIndent(body, lineStart) != indent {
		return enumLocalDecl{}, "", false
	}
	line := strings.TrimSpace(body[lineStart:lineEnd])
	if !strings.HasSuffix(line, ";") {
		return enumLocalDecl{}, "", false
	}
	eq := strings.Index(line, " = ")
	if eq < 0 {
		return enumLocalDecl{}, "", false
	}
	lhs := strings.Fields(strings.TrimSpace(line[:eq]))
	if len(lhs) < 2 {
		return enumLocalDecl{}, "", false
	}
	name := lhs[len(lhs)-1]
	if !isEnumTempName(name) {
		return enumLocalDecl{}, "", false
	}
	rhs := strings.TrimSpace(strings.TrimSuffix(line[eq+3:], ";"))
	if rhs == "" {
		return enumLocalDecl{}, "", false
	}
	end := lineEnd
	if end < len(body) && body[end] == '\n' {
		end++
	}
	return enumLocalDecl{rangeSpan: enumSourceRange{lineStart, end}, rhs: rhs}, name, true
}

var enumMovedNumber = regexp.MustCompile(`^[+-]?(?:0[xX][0-9A-Fa-f_]+|0[bB][01_]+|(?:[0-9][0-9_]*)(?:\.[0-9_]*)?(?:[eE][+-]?[0-9_]+)?)(?:[fFdDlL])?$`)

func findEnumLocalInitializer(body string, blockStart, before int, indent, name string) (enumLocalDecl, bool) {
	// A compiler spill immediately before its only constructor consumer is the
	// only shape we move. Even a harmless-looking statement between them may
	// call user code, so do not float the initializer across it.
	lineEnd := before
	for lineEnd > blockStart {
		lineStart := strings.LastIndex(body[blockStart:lineEnd], "\n")
		if lineStart < 0 {
			lineStart = blockStart
		} else {
			lineStart = blockStart + lineStart + 1
		}
		line := strings.TrimSpace(body[lineStart:lineEnd])
		if eq := strings.Index(line, " = "); eq >= 0 && strings.HasSuffix(line, ";") && enumLineIndent(body, lineStart) == indent {
			fields := strings.Fields(strings.TrimSpace(line[:eq]))
			if len(fields) > 0 && fields[len(fields)-1] == name {
				if len(fields) == 1 {
					// A later reassignment means the value at the constructor site is
					// not the declaration initializer, so the source move is unsafe.
					return enumLocalDecl{}, false
				}
				rhs := strings.TrimSpace(strings.TrimSuffix(line[eq+3:], ";"))
				if rhs == "" {
					return enumLocalDecl{}, false
				}
				decl := enumLocalDecl{enumSourceRange{lineStart, lineEnd + 1}, rhs}
				if strings.TrimSpace(body[decl.rangeSpan.end:before]) != "" {
					return enumLocalDecl{}, false
				}
				return decl, true
			}
		}
		if lineStart == blockStart {
			break
		}
		lineEnd = lineStart - 1
	}
	return enumLocalDecl{}, false
}

func enumLocalTokens(expression string) []string {
	var out []string
	var quote byte
	for i := 0; i < len(expression); {
		ch := expression[i]
		if quote != 0 {
			if ch == '\\' {
				i += 2
				continue
			}
			if ch == quote {
				quote = 0
			}
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			i++
			continue
		}
		if !isEnumIdentStart(ch) {
			i++
			continue
		}
		start := i
		i++
		for i < len(expression) && isEnumIdentPart(expression[i]) {
			i++
		}
		token := expression[start:i]
		if isEnumTempName(token) {
			out = append(out, token)
		}
	}
	return out
}

func enumIdentifierCount(source, name string) int {
	count := 0
	for _, token := range enumLocalTokens(source) {
		if token == name {
			count++
		}
	}
	return count
}

func replaceEnumIdentifier(source, target, replacement string) string {
	var out strings.Builder
	var quote byte
	for i := 0; i < len(source); {
		ch := source[i]
		if quote != 0 {
			out.WriteByte(ch)
			if ch == '\\' && i+1 < len(source) {
				i++
				out.WriteByte(source[i])
			} else if ch == quote {
				quote = 0
			}
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			out.WriteByte(ch)
			i++
			continue
		}
		if !isEnumIdentStart(ch) {
			out.WriteByte(ch)
			i++
			continue
		}
		start := i
		i++
		for i < len(source) && isEnumIdentPart(source[i]) {
			i++
		}
		token := source[start:i]
		if token == target {
			out.WriteString(replacement)
		} else {
			out.WriteString(token)
		}
	}
	return out.String()
}

func isEnumTempName(name string) bool {
	if len(name) < 4 || !strings.HasPrefix(name, "var") {
		return false
	}
	for i := 3; i < len(name); i++ {
		if name[i] < '0' || name[i] > '9' {
			return false
		}
	}
	return true
}

func isEnumIdentStart(ch byte) bool {
	return ch == '_' || ch == '$' || ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z'
}
func isEnumIdentPart(ch byte) bool {
	return isEnumIdentStart(ch) || ch >= '0' && ch <= '9'
}

func enumMatchingDelimiter(source string, start int, open, close byte) int {
	depth := 0
	var quote byte
	for i := start; i < len(source); i++ {
		ch := source[i]
		if quote != 0 {
			if ch == '\\' {
				i++
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == open {
			depth++
		} else if ch == close {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// fixBareNestedImports drops `import Outer.Inner;` lines whose first segment
// starts with an uppercase letter. Those are dotted nested types missing their
// package (`import Advice.OnMethodEnter` instead of `import net.bytebuddy.asm.Advice`).
// Real packages are lowercase. Mockito MockMethodAdvice$ForEquals.
// =1.
var bareNestedImportRe = regexp.MustCompile(`(?m)^import [A-Z][A-Za-z0-9_]*(?:\.[A-Z][A-Za-z0-9_]*)+;\n`)

func fixBareNestedImports(body string) string {

	if !strings.Contains(body, "import ") {
		return body
	}
	return bareNestedImportRe.ReplaceAllString(body, "")
}
