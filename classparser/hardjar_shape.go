package javaclassparser

import (
	"regexp"
	"strings"
)

func hardjarShapeOff() bool {
	return false
}

func fixHardjarShapes(body string) string {
	return rewriteJavaCode(body, fixHardjarCodeShapes)
}

func fixHardjarCodeShapes(body string) string {
	return fixHardjarCodeShapesObserved(body, nil)
}

func fixHardjarCodeShapesObserved(body string, onHit func(subRule string)) string {
	if hardjarShapeOff() {
		return body
	}
	return applyHardjarSubRules(body, hardjarSubRules, onHit)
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
		return fixHardjarCodeShapesObserved(code, recordHit)
	})
}

type hardjarSubRule struct {
	name  string
	apply func(string) string
}

func applyHardjarSubRules(body string, rules []hardjarSubRule, onHit func(string)) string {
	for _, rule := range rules {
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
	{"fixSelfInitDupDecl", fixSelfInitDupDecl},
	{"fixCatchObjectAsThrowable", fixCatchObjectAsThrowable},
	{"fixDeadObjectFieldAssign", fixDeadObjectFieldAssign},
	{"fixEnumAssignedStaticField", fixEnumAssignedStaticField},
	{"wrapStmtObjectMethodAssign", wrapStmtObjectMethodAssign},
	{"wrapObjectTypeVarArgs", wrapObjectTypeVarArgs},
	{"wrapTernaryAssignElseCast", wrapTernaryAssignElseCast},
	{"unwrapCollectionNewCtor", unwrapCollectionNewCtor},
	{"wrapAccessDollarLambdaArg", wrapAccessDollarLambdaArg},
	{"fixLambdaParamFromCallee", fixLambdaParamFromCallee},
	{"retypeListUsedAsString", retypeListUsedAsString},
	{"fixBlankFinalTryCatchAssign", fixBlankFinalTryCatchAssign},
	{"rewriteClassLocalCmpZero", rewriteClassLocalCmpZero},
	{"wrapTypeVarReturnRawCast", wrapTypeVarReturnRawCast},
	{"wrapTernaryThisVsNewReturn", wrapTernaryThisVsNewReturn},
	{"wrapGetClassAsRawClassArg", wrapGetClassAsRawClassArg},
	{"wrapClassForNameAsRawClass", wrapClassForNameAsRawClass},
	{"wrapCallableSubmitIdent", wrapCallableSubmitIdent},
	{"initBlankDollarTypeLocal", initBlankDollarTypeLocal},
	{"dropUnusedSyntheticThisLocal", dropUnusedSyntheticThisLocal},
	{"fillEmptySynchronizedBlock", fillEmptySynchronizedBlock},
}

func fixSelfInitDupDecl(body string) string {
	lines := strings.Split(body, "\n")
	out := lines[:0]
	dropped := false
	for _, ln := range lines {
		trim := strings.TrimLeft(ln, " \t")
		if i := strings.Index(trim, " var"); i > 0 {
			ident, ok, rest := readJavaIdent(trim[i+1:])
			if ok && isDecompilerLocal(ident) {
				rest = strings.TrimLeft(rest, " \t")
				if rest == "= "+ident+";" {
					dropped = true
					continue
				}
			}
		}
		out = append(out, ln)
	}
	if !dropped {
		return body
	}
	return strings.Join(out, "\n")
}

func matchingOpenParen(s string, closeIdx int) int {
	if closeIdx < 0 || closeIdx >= len(s) || s[closeIdx] != ')' {
		return -1
	}
	depth := 0
	for i := closeIdx; i >= 0; i-- {
		switch s[i] {
		case ')':
			depth++
		case '(':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// nextMemberStart finds the next one-tab class-member boundary in rendered Java.
func nextMemberStart(body string, from int) int {
	i := from
	for {
		rel := strings.Index(body[i:], "\n\t")
		if rel < 0 {
			return len(body)
		}
		j := i + rel
		rest := body[j+2:]
		if rest == "" {
			return len(body)
		}
		c := rest[0]
		// Body indent, blank line, or a comment is not a member boundary.
		if c == '\t' || c == '\n' || c == '\r' || c == ' ' || c == '/' || c == '*' {
			i = j + 2
			continue
		}
		return j
	}
}

func isDecompilerLocal(s string) bool {
	if !strings.HasPrefix(s, "var") || len(s) < 4 {
		return false
	}
	if s[3] < '0' || s[3] > '9' {
		return false
	}
	for i := 4; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || c == '_' {
			continue
		}
		return false
	}
	return true
}

func matchingCloseParen(s string, openIdx int) int {
	if openIdx < 0 || openIdx >= len(s) || s[openIdx] != '(' {
		return -1
	}
	depth := 0
	for i := openIdx; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func isBoxedPrimitiveName(s string) bool {
	switch s {
	case "Integer", "Long", "Short", "Byte", "Float", "Double", "Boolean", "Character":
		return true
	}
	return false
}

func readDottedType(s string) (string, bool, string) {
	ident, ok, rest := readJavaIdent(s)
	if !ok {
		return "", false, s
	}
	for strings.HasPrefix(rest, ".") {
		n, ok2, rest2 := readJavaIdent(rest[1:])
		if !ok2 {
			break
		}
		ident = ident + "." + n
		rest = rest2
	}
	return ident, true, rest
}

func lastDottedIdent(s string) string {
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		return s[i+1:]
	}
	return s
}

func isPrimitiveOrObjectName(s string) bool {
	switch s {
	case "Object", "int", "long", "boolean", "byte", "short", "char", "float", "double", "void":
		return true
	}
	return false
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

func isJavaKeyword(s string) bool {
	switch s {
	case "abstract", "assert", "boolean", "break", "byte", "case", "catch",
		"char", "class", "const", "continue", "default", "do", "double",
		"else", "enum", "extends", "final", "finally", "float", "for",
		"goto", "if", "implements", "import", "instanceof", "int",
		"interface", "long", "native", "new", "package", "private",
		"protected", "public", "return", "short", "static", "strictfp",
		"super", "switch", "synchronized", "this", "throw", "throws",
		"transient", "try", "void", "volatile", "while", "true", "false",
		"null":
		return true
	}
	return false
}

func isSimpleClassIdent(s string) bool {
	if s == "" || s[0] < 'A' || s[0] > 'Z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isJavaIdentChar(s[i]) {
			return false
		}
	}
	return true
}

// isStmtKeyword identifies statement tokens that can resemble type names in declarations.
func isStmtKeyword(s string) bool {
	switch s {
	case "return", "throw", "else", "if", "for", "while", "switch", "case",
		"try", "catch", "finally", "do", "break", "continue", "assert",
		"new", "goto", "default", "this", "super", "true", "false", "null",
		"package", "import", "class", "interface", "enum", "extends",
		"implements", "throws", "public", "protected", "private", "static",
		"native", "strictfp", "abstract", "synchronized", "volatile",
		"transient", "instanceof":
		return true
	}
	return false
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

// fixDeadObjectFieldAssign rewrites `this.field = varN` in a constructor
// when varN is an Object local never assigned and a sibling local of a
// non-Object type was assigned.
func fixDeadObjectFieldAssign(body string) string {
	from := 0
	for {
		rel := strings.Index(body[from:], "this.")
		if rel < 0 {
			return body
		}
		i := from + rel
		rest := body[i+len("this."):]
		field, ok, rest2 := readJavaIdent(rest)
		if !ok || !strings.HasPrefix(rest2, " = var") {
			from = i + 1
			continue
		}
		ident, ok, rest3 := readJavaIdent(rest2[len(" = "):])
		if !ok || !isDecompilerLocal(ident) || !strings.HasPrefix(rest3, ";") {
			from = i + 1
			continue
		}
		mstart := prevMemberStart(body, i)
		mend := nextMemberStart(body, i)
		chunk := body[mstart:mend]
		if !strings.Contains(chunk, "Object "+ident+" = null;") {
			from = i + 1
			continue
		}
		// Never assigned besides the null init.
		assigns := strings.Count(chunk, ident+" = ")
		if assigns != 1 {
			from = i + 1
			continue
		}
		sib := siblingAssignedLocal(chunk, ident)
		if sib == "" {
			from = i + 1
			continue
		}
		repl := "this." + field + " = " + sib + ";"
		body = body[:i] + repl + rest3[1:]
		from = i + len(repl)
	}
}

func siblingAssignedLocal(chunk, dead string) string {
	from := 0
	for {
		rel := strings.Index(chunk[from:], " var")
		if rel < 0 {
			return ""
		}
		i := from + rel + 1
		ident, ok, rest := readJavaIdent(chunk[i:])
		if !ok || ident == dead || !isDecompilerLocal(ident) {
			from = i + 1
			continue
		}
		if strings.HasPrefix(rest, " = ") && !strings.HasPrefix(rest, " = null;") {
			// skip if the decl type is Object
			pre := strings.TrimRight(chunk[:i], " \t")
			if strings.HasSuffix(pre, "Object") {
				from = i + 1
				continue
			}
			return ident
		}
		from = i + 1
	}
}

// fixEnumAssignedStaticField turns an enum constant that is assigned in
// `<clinit>` (`NAME = OTHER;`) into `static final EnumType NAME`. javac
// encodes a static field as if it were a constant; source cannot assign to
// an enum constant.
func fixEnumAssignedStaticField(body string) string {
	if !strings.Contains(body, "enum ") {
		return body
	}
	enumName := enumSimpleName(body)
	if enumName == "" {
		return body
	}
	clinit := strings.Index(body, "\n\tstatic  {")
	if clinit < 0 {
		clinit = strings.Index(body, "\n\tstatic {")
	}
	if clinit < 0 {
		return body
	}
	cend := nextMemberStart(body, clinit+1)
	block := body[clinit:cend]
	assignRe := regexp.MustCompile(`(?m)^[ \t]+([A-Za-z_][A-Za-z0-9_]*) = ([A-Za-z_][A-Za-z0-9_]*);`)
	seen := map[string]struct{}{}
	var names []string
	for _, m := range assignRe.FindAllStringSubmatch(block, -1) {
		if _, ok := seen[m[1]]; ok {
			continue
		}
		seen[m[1]] = struct{}{}
		names = append(names, m[1])
	}
	for _, name := range names {
		if strings.Contains(body, name+" {") || strings.Contains(body, name+"(") {
			continue
		}
		field := "public static final " + enumName + " " + name + ";\n"
		// `},\n\tNAME;\n` after a constant body.
		reBody := regexp.MustCompile(`(?m)(}[ \t]*,\n)([ \t]+)` + regexp.QuoteMeta(name) + `;\n`)
		if reBody.MatchString(body) {
			body = reBody.ReplaceAllStringFunc(body, func(m string) string {
				sm := reBody.FindStringSubmatch(m)
				return "};\n\n" + sm[2] + field
			})
			continue
		}
		// `OTHER,\n\tNAME;\n`
		reList := regexp.MustCompile(`(?m)([A-Za-z_][A-Za-z0-9_]*)[ \t]*,\n([ \t]+)` + regexp.QuoteMeta(name) + `;\n`)
		if reList.MatchString(body) {
			body = reList.ReplaceAllStringFunc(body, func(m string) string {
				sm := reList.FindStringSubmatch(m)
				return sm[1] + ";\n\n" + sm[2] + field
			})
		}
	}
	return body
}

func enumSimpleName(body string) string {
	i := strings.Index(body, " enum ")
	if i < 0 {
		if !strings.Contains(body, "enum ") {
			return ""
		}
		i = strings.Index(body, "enum ")
		rest := strings.TrimSpace(body[i+len("enum "):])
		name, ok, _ := readJavaIdent(rest)
		if !ok {
			return ""
		}
		return name
	}
	rest := strings.TrimSpace(body[i+len(" enum "):])
	name, ok, _ := readJavaIdent(rest)
	if !ok {
		return ""
	}
	return name
}

func isLambdaIdent(s string) bool {
	if !strings.HasPrefix(s, "l") || len(s) < 2 {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// firstParamTypes maps method name → first parameter type from one-tab
// member signatures in this dump. Linear scan — a greedy regex over
// `[A-Za-z0-9_$.<>\[\],? ]*` backtracks on large members.
func firstParamTypes(body string) map[string]string {
	out := map[string]string{}
	from := 0
	for {
		rel := strings.Index(body[from:], "\n\t")
		if rel < 0 {
			return out
		}
		j := from + rel
		rest := body[j+2:]
		if rest == "" || rest[0] == '\t' || rest[0] == '\n' || rest[0] == ' ' || rest[0] == '/' {
			from = j + 2
			continue
		}
		brace := strings.IndexByte(rest, '{')
		if brace < 0 || brace > 400 {
			from = j + 2
			continue
		}
		sig := rest[:brace]
		p := strings.LastIndexByte(sig, '(')
		if p < 0 {
			from = j + 2
			continue
		}
		before := strings.Fields(strings.TrimSpace(sig[:p]))
		if len(before) < 1 {
			from = j + 2
			continue
		}
		name := before[len(before)-1]
		arg, ok, after := readDottedType(strings.TrimSpace(sig[p+1:]))
		if !ok || !strings.HasPrefix(strings.TrimLeft(after, " \t"), "var") {
			from = j + 2
			continue
		}
		if _, exists := out[name]; !exists {
			out[name] = lastDottedIdent(arg)
			if strings.Contains(arg, ".") || strings.Contains(arg, "$") {
				out[name] = arg
			}
		}
		from = j + 2
	}
}

func inferredLambdaParamType(lambdaBody, ident string, methods map[string]string) string {
	seen := ""
	from := 0
	for {
		rel := strings.Index(lambdaBody[from:], "("+ident)
		if rel < 0 {
			break
		}
		i := from + rel
		if i+1+len(ident) > len(lambdaBody) {
			from = i + 1
			continue
		}
		after := lambdaBody[i+1+len(ident):]
		if !strings.HasPrefix(after, ")") && !strings.HasPrefix(after, ",") {
			from = i + 1
			continue
		}
		k := i
		for k > 0 && (lambdaBody[k-1] == ' ' || lambdaBody[k-1] == '\t') {
			k--
		}
		nameEnd := k
		nameStart := k
		for nameStart > 0 && isJavaIdentChar(lambdaBody[nameStart-1]) {
			nameStart--
		}
		if nameStart >= nameEnd {
			from = i + 1
			continue
		}
		meth := lambdaBody[nameStart:nameEnd]
		if nameStart < len("this.") || lambdaBody[nameStart-len("this."):nameStart] != "this." {
			from = i + 1
			continue
		}
		typ, ok := methods[meth]
		if !ok || typ == "" {
			from = i + 1
			continue
		}
		if seen == "" {
			seen = typ
		} else if seen != typ {
			return ""
		}
		from = i + 1
	}
	return seen
}

// fixLambdaParamFromCallee types `(l0) ->` from a same-class call
// `this.foo(l0)` whose first parameter has a dumped type.
func fixLambdaParamFromCallee(body string) string {
	methods := firstParamTypes(body)
	if len(methods) == 0 {
		return body
	}
	from := 0
	for {
		rel := strings.Index(body[from:], "(")
		if rel < 0 {
			return body
		}
		i := from + rel
		ident, ok, rest := readJavaIdent(body[i+1:])
		if !ok || !isLambdaIdent(ident) || !strings.HasPrefix(rest, ") ->") {
			from = i + 1
			continue
		}
		arrow := i + 1 + len(ident) + len(") ->")
		open := strings.Index(body[arrow:], "{")
		if open < 0 || open > 8 {
			from = i + 1
			continue
		}
		openAbs := arrow + open
		close := matchingCloseBrace(body, openAbs)
		if close < 0 {
			from = i + 1
			continue
		}
		lambdaBody := body[openAbs : close+1]
		typ := inferredLambdaParamType(lambdaBody, ident, methods)
		if typ == "" || strings.Contains(typ, " ") {
			from = close + 1
			continue
		}
		neu := wrapLambdaIdentAsType(lambdaBody, ident, typ)
		if neu == lambdaBody {
			from = close + 1
			continue
		}
		body = body[:openAbs] + neu + body[close+1:]
		from = openAbs + len(neu)
	}
}

func wrapLambdaIdentAsType(chunk, ident, typ string) string {
	chunk = wrapIdentArgsAsType(chunk, ident, typ)
	from := 0
	needle := ident + "."
	for {
		rel := strings.Index(chunk[from:], needle)
		if rel < 0 {
			return chunk
		}
		i := from + rel
		if i > 0 && isJavaIdentChar(chunk[i-1]) {
			from = i + 1
			continue
		}
		head := strings.TrimRight(chunk[:i], " \t")
		if strings.HasSuffix(head, "("+typ+")(") || strings.HasSuffix(head, "(("+typ+")(") {
			from = i + len(ident)
			continue
		}
		wrap := "((" + typ + ")(" + ident + "))."
		chunk = chunk[:i] + wrap + chunk[i+len(needle):]
		from = i + len(wrap)
	}
}

// wrapStmtObjectMethodAssign wraps a whole-line `ident = this.meth(...);`
// when meth is a same-class Object-returning method and ident is a non-Object
// class local. Restricted to statement-start assignments so it cannot splice
// into `foo = this.bar().baz` chains (those produced syntax errors).
func wrapStmtObjectMethodAssign(body string) string {
	objMeths := objectReturningMethodNames(body)
	if len(objMeths) == 0 {
		return body
	}
	from := 0
	for {
		rel := strings.Index(body[from:], " = this.")
		if rel < 0 {
			return body
		}
		i := from + rel
		lineStart := 0
		if n := strings.LastIndex(body[:i], "\n"); n >= 0 {
			lineStart = n + 1
		}
		identEnd := i
		for identEnd > 0 && (body[identEnd-1] == ' ' || body[identEnd-1] == '\t') {
			identEnd--
		}
		identStart := identEnd
		for identStart > 0 && isJavaIdentChar(body[identStart-1]) {
			identStart--
		}
		ident := body[identStart:identEnd]
		if !isDecompilerLocal(ident) || strings.TrimSpace(body[lineStart:identStart]) != "" {
			from = i + 1
			continue
		}
		rest := body[i+len(" = this."):]
		meth, ok, after := readJavaIdent(rest)
		if !ok || !strings.HasPrefix(after, "(") || !objMeths[meth] {
			from = i + 1
			continue
		}
		open := i + len(" = this.") + len(meth)
		close := matchingCloseParen(body, open)
		if close < 0 {
			from = i + 1
			continue
		}
		semi := close + 1
		for semi < len(body) && (body[semi] == ' ' || body[semi] == '\t') {
			semi++
		}
		if semi >= len(body) || body[semi] != ';' {
			from = close
			continue
		}
		start := prevMemberStart(body, i)
		end := nextMemberStart(body, i)
		typ := identDeclaredClassType(body[start:end], ident)
		if typ == "" || typ == "Object" || isPrimitiveOrObjectName(typ) || isBoxedPrimitiveName(typ) {
			from = close
			continue
		}
		if !isSimpleClassIdent(typ) {
			from = close
			continue
		}
		call := body[i+len(" = ") : close+1]
		if strings.HasPrefix(call, "("+typ+")") || strings.HasPrefix(call, "(("+typ+")") {
			from = close
			continue
		}
		neu := " = (" + typ + ")(" + call + ")"
		body = body[:i] + neu + body[close+1:]
		from = i + len(neu)
	}
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func objectReturningMethodNames(body string) map[string]bool {
	out := map[string]bool{}
	from := 0
	for {
		rel := strings.Index(body[from:], " Object ")
		if rel < 0 {
			break
		}
		i := from + rel + len(" Object ")
		name, ok, rest := readJavaIdent(body[i:])
		if ok && strings.HasPrefix(rest, "(") && !isDecompilerLocal(name) {
			out[name] = true
		}
		from = from + rel + 1
	}
	from = 0
	for {
		rel := strings.Index(body[from:], "\tObject ")
		if rel < 0 {
			break
		}
		i := from + rel + len("\tObject ")
		name, ok, rest := readJavaIdent(body[i:])
		if ok && strings.HasPrefix(rest, "(") && !isDecompilerLocal(name) {
			out[name] = true
		}
		from = from + rel + 1
	}
	return out
}

func identDeclaredClassType(chunk, ident string) string {
	from := 0
	needle := " " + ident
	for {
		rel := strings.Index(chunk[from:], needle)
		if rel < 0 {
			return ""
		}
		j := from + rel
		after := j + len(needle)
		if after < len(chunk) && isJavaIdentChar(chunk[after]) {
			from = j + 1
			continue
		}
		if after < len(chunk) && chunk[after] != ' ' && chunk[after] != '=' && chunk[after] != ';' && chunk[after] != ',' && chunk[after] != ')' && chunk[after] != '\t' {
			from = j + 1
			continue
		}
		typeEnd := j
		for typeEnd > 0 && chunk[typeEnd-1] == ' ' {
			typeEnd--
		}
		typeStart := typeEnd
		for typeStart > 0 && (isJavaIdentChar(chunk[typeStart-1]) || chunk[typeStart-1] == '.' || chunk[typeStart-1] == '$' || chunk[typeStart-1] == '[' || chunk[typeStart-1] == ']') {
			typeStart--
		}
		typ := chunk[typeStart:typeEnd]
		simple := lastDottedIdent(strings.ReplaceAll(strings.ReplaceAll(typ, "[]", ""), ">", ""))
		if simple == "" || isDecompilerLocal(simple) || isPrimitiveOrObjectName(simple) || isStmtKeyword(simple) {
			from = j + 1
			continue
		}
		if strings.Contains(typ, "<") {
			from = j + 1
			continue
		}
		return typ
	}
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

// unwrapCollectionNewCtor drops `(Collection)(new Type(...))` so a concrete
// collection ctor is not a raw Collection (ambiguous across Collection<A> vs
// Collection<B> overloads).
func unwrapCollectionNewCtor(body string) string {
	needle := "(Collection)(new "
	from := 0
	for {
		rel := strings.Index(body[from:], needle)
		if rel < 0 {
			return body
		}
		i := from + rel
		open := i + len("(Collection)")
		close := matchingCloseParen(body, open)
		if close < 0 {
			from = i + 1
			continue
		}
		inner := strings.TrimSpace(body[open+1 : close])
		if !strings.HasPrefix(inner, "new ") {
			from = i + 1
			continue
		}
		body = body[:i] + inner + body[close+1:]
		from = i + len(inner)
	}
}

// wrapTypeVarReturnRawCast wraps `return expr;` as `return (Raw)(expr)` when
// the method is generic in T and the return type is Raw<T>.
func wrapTypeVarReturnRawCast(body string) string {
	from := 0
	for {
		rel := strings.Index(body[from:], "return ")
		if rel < 0 {
			return body
		}
		i := from + rel
		if i > 0 && isJavaIdentChar(body[i-1]) {
			from = i + 1
			continue
		}
		semi := strings.Index(body[i:], ";")
		if semi < 0 || semi > 240 {
			from = i + 1
			continue
		}
		stmt := body[i : i+semi+1]
		if strings.Contains(stmt, "{") || strings.Contains(stmt, "->") {
			from = i + 1
			continue
		}
		expr := strings.TrimSpace(stmt[len("return ") : len(stmt)-1])
		if expr == "" || expr == "this" || expr == "null" || expr == "true" || expr == "false" || strings.HasPrefix(expr, "(") {
			from = i + 1
			continue
		}
		if !strings.ContainsAny(expr, ".(") {
			from = i + 1
			continue
		}
		start := prevMemberStart(body, i)
		head := body[start:i]
		brace := strings.Index(head, "{")
		if brace < 0 {
			from = i + 1
			continue
		}
		if strings.TrimSpace(head[brace+1:]) != "" {
			from = i + 1
			continue
		}
		end := nextMemberStart(body, i)
		afterRet := strings.Trim(strings.TrimSpace(body[i+semi+1:end]), "}")
		if strings.TrimSpace(afterRet) != "" {
			from = i + 1
			continue
		}
		if strings.Contains(body[start:end], "->") {
			from = i + 1
			continue
		}
		sig := head[:brace]
		paren := strings.LastIndex(sig, "(")
		if paren < 0 {
			from = i + 1
			continue
		}
		lt := strings.Index(sig[:paren], "<")
		if lt < 0 {
			from = i + 1
			continue
		}
		gt := strings.Index(sig[lt:], ">")
		if gt < 0 {
			from = i + 1
			continue
		}
		gt += lt
		tv, ok, _ := readJavaIdent(sig[lt+1:])
		if !ok || !isTypeVarName(tv) {
			from = i + 1
			continue
		}
		after := strings.TrimSpace(sig[gt+1 : paren])
		raw, ok2, rest := readJavaIdent(after)
		if !ok2 || !strings.HasPrefix(rest, "<"+tv) || !strings.Contains(raw, "$") {
			from = i + 1
			continue
		}
		if strings.HasPrefix(expr, "("+raw+")") || strings.HasPrefix(expr, "(("+raw+")") {
			from = i + 1
			continue
		}
		neu := "return (" + raw + ")(" + expr + ");"
		body = body[:i] + neu + body[i+semi+1:]
		from = i + len(neu)
	}
}

func isLambdaLocal(s string) bool {
	if strings.HasPrefix(s, "lv") && len(s) > 2 {
		return true
	}
	return len(s) >= 2 && s[0] == 'l' && s[1] >= '0' && s[1] <= '9'
}

// wrapAccessDollarLambdaArg wraps `Type$Inner.access$N(l0)` as
// `Type$Inner.access$N((Type$Inner)(l0))` so erased lambda params match
// the accessor's instance type.
func wrapAccessDollarLambdaArg(body string) string {
	needle := ".access$"
	from := 0
	for {
		rel := strings.Index(body[from:], needle)
		if rel < 0 {
			return body
		}
		dot := from + rel
		recEnd := dot
		recStart := recEnd
		for recStart > 0 && isJavaIdentChar(body[recStart-1]) {
			recStart--
		}
		recv := body[recStart:recEnd]
		if recv == "" || !strings.Contains(recv, "$") {
			from = dot + len(needle)
			continue
		}
		j := dot + len(needle)
		for j < len(body) && body[j] >= '0' && body[j] <= '9' {
			j++
		}
		if j >= len(body) || body[j] != '(' {
			from = dot + 1
			continue
		}
		open := j
		argStart := open + 1
		ident, ok, rest := readJavaIdent(body[argStart:])
		if !ok || !isLambdaLocal(ident) {
			from = j + 1
			continue
		}
		if !strings.HasPrefix(rest, ")") && !strings.HasPrefix(rest, ",") {
			from = j + 1
			continue
		}
		head := strings.TrimRight(body[:argStart], " \t")
		if strings.HasSuffix(head, "("+recv+")(") || strings.HasSuffix(head, "(("+recv+")(") {
			from = j + 1
			continue
		}
		wrap := "(" + recv + ")(" + ident + ")"
		body = body[:argStart] + wrap + body[argStart+len(ident):]
		from = argStart + len(wrap)
	}
}

// retypeListUsedAsString retypes a List local used as `(String)(ident)` or
// `ident instanceof String` to Object (JSON-value slot mix).
func retypeListUsedAsString(body string) string {
	from := 0
	for {
		rel := strings.Index(body[from:], "List var")
		if rel < 0 {
			return body
		}
		i := from + rel
		ident, ok, _ := readJavaIdent(body[i+len("List "):])
		if !ok || !isDecompilerLocal(ident) {
			from = i + 1
			continue
		}
		start := prevMemberStart(body, i)
		end := nextMemberStart(body, i)
		member := body[start:end]
		if !strings.Contains(member, "(String)("+ident+")") && !strings.Contains(member, ident+" instanceof String") {
			from = i + 1
			continue
		}
		old := "List " + ident
		if !strings.Contains(member, old) {
			from = i + 1
			continue
		}
		neu := strings.Replace(member, old, "Object "+ident, 1)
		body = body[:start] + neu + body[end:]
		from = start
	}
}

func fixBlankFinalTryCatchAssign(body string) string {
	marker := "\n\tstatic  {"
	clinit := strings.Index(body, marker)
	if clinit < 0 {
		marker = "\n\tstatic {"
		clinit = strings.Index(body, marker)
	}
	if clinit < 0 {
		return body
	}
	open := strings.Index(body[clinit:], "{")
	if open < 0 {
		return body
	}
	openAbs := clinit + open
	close := matchingCloseBrace(body, openAbs)
	if close < 0 {
		return body
	}
	block := body[openAbs : close+1]
	from := 0
	changed := false
	for {
		rel := strings.Index(body[from:], "static final boolean ")
		if rel < 0 {
			break
		}
		i := from + rel
		name, ok, rest := readJavaIdent(body[i+len("static final boolean "):])
		if !ok || !strings.HasPrefix(strings.TrimSpace(rest), ";") {
			from = i + 1
			continue
		}
		assign := name + " = "
		if strings.Count(block, assign) < 2 || !strings.Contains(block, "}catch(") {
			from = i + 1
			continue
		}
		tmp := name + "_x"
		if strings.Contains(block, tmp) {
			from = i + 1
			continue
		}
		neu := strings.ReplaceAll(block, assign, tmp+" = ")
		neu = neu[:1] + "\n\t\tboolean " + tmp + ";" + neu[1:]
		catchEnd := firstTryCatchEnd(neu, tmp+" = ")
		if catchEnd < 0 {
			from = i + 1
			continue
		}
		neu = neu[:catchEnd+1] + "\n\t\t" + name + " = " + tmp + ";" + neu[catchEnd+1:]
		block = neu
		changed = true
		from = i + 1
	}
	if !changed {
		return body
	}
	return body[:openAbs] + block + body[close+1:]
}

func firstTryCatchEnd(block, assign string) int {
	from := 0
	for {
		rel := strings.Index(block[from:], "try{")
		if rel < 0 {
			return -1
		}
		i := from + rel
		open := strings.Index(block[i:], "{")
		if open < 0 {
			return -1
		}
		tclose := matchingCloseBrace(block, i+open)
		if tclose < 0 {
			return -1
		}
		if !strings.Contains(block[i:tclose+1], assign) {
			from = tclose
			continue
		}
		pos := tclose
		last := tclose
		for {
			if pos+1 >= len(block) || !strings.HasPrefix(block[pos+1:], "catch(") {
				break
			}
			paren := pos + 1 + len("catch")
			pclose := matchingCloseParen(block, paren)
			if pclose < 0 {
				break
			}
			j := pclose + 1
			for j < len(block) && (block[j] == ' ' || block[j] == '\t' || block[j] == '\n') {
				j++
			}
			if j >= len(block) || block[j] != '{' {
				break
			}
			end := matchingCloseBrace(block, j)
			if end < 0 {
				break
			}
			last = end
			pos = end
		}
		return last
	}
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

func rewriteClassLocalCmpZero(body string) string {
	from := 0
	for {
		rel := strings.Index(body[from:], ") == (0)")
		rel2 := strings.Index(body[from:], ") != (0)")
		if rel < 0 && rel2 < 0 {
			return body
		}
		useNe := false
		if rel < 0 || (rel2 >= 0 && rel2 < rel) {
			rel = rel2
			useNe = true
		}
		closeParen := from + rel
		identEnd := closeParen
		for identEnd > 0 && (body[identEnd-1] == ' ' || body[identEnd-1] == '\t') {
			identEnd--
		}
		identStart := identEnd
		for identStart > 0 && isJavaIdentChar(body[identStart-1]) {
			identStart--
		}
		ident := body[identStart:identEnd]
		if !isDecompilerLocal(ident) {
			from = closeParen + 1
			continue
		}
		if identStart == 0 || body[identStart-1] != '(' {
			from = closeParen + 1
			continue
		}
		start := prevMemberStart(body, identStart)
		end := nextMemberStart(body, identStart)
		// An int declaration dominating the comparison must keep `(0)` even when
		// an earlier catch parameter in the member has the same name.
		if identDeclIsInt(body[start:identStart-1], ident) {
			from = closeParen + 1
			continue
		}
		typ := identDeclaredClassType(body[start:end], ident)
		if typ == "" || isPrimitiveOrObjectName(lastDottedIdent(typ)) {
			from = closeParen + 1
			continue
		}
		old := ") == (0)"
		neu := ") == (null)"
		if useNe {
			old = ") != (0)"
			neu = ") != (null)"
		}
		body = body[:closeParen] + neu + body[closeParen+len(old):]
		from = closeParen + len(neu)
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

func isAnonDollarType(s string) bool {
	i := strings.LastIndex(s, "$")
	if i < 0 || i+1 >= len(s) {
		return false
	}
	for _, c := range s[i+1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func wrapGetClassAsRawClassArg(body string) string {
	needle := ".getClass()"
	from := 0
	for {
		rel := strings.Index(body[from:], needle)
		if rel < 0 {
			return body
		}
		end := from + rel + len(needle)
		identEnd := from + rel
		identStart := identEnd
		for identStart > 0 && isJavaIdentChar(body[identStart-1]) {
			identStart--
		}
		ident := body[identStart:identEnd]
		if !isDecompilerLocal(ident) {
			from = from + rel + 1
			continue
		}
		if identStart < 1 || body[identStart-1] != ',' {
			from = from + rel + 1
			continue
		}
		if end >= len(body) || body[end] != ')' {
			from = from + rel + 1
			continue
		}
		// Require `,ident,ident.getClass()` so we only wrap the getClass
		// overload-arg, not every `.getClass()` call argument.
		prev := "," + ident + ","
		if identStart < len(prev) || body[identStart-len(prev):identStart] != prev {
			from = from + rel + 1
			continue
		}
		head := strings.TrimRight(body[:identStart], " \t")
		if strings.HasSuffix(head, "(Class)(") {
			from = end
			continue
		}
		wrap := "(Class)(" + ident + ".getClass())"
		body = body[:identStart] + wrap + body[end:]
		from = identStart + len(wrap)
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

func wrapCallableSubmitIdent(body string) string {
	needle := ".submit("
	from := 0
	for {
		rel := strings.Index(body[from:], needle)
		if rel < 0 {
			return body
		}
		i := from + rel
		open := i + len(".submit")
		if open >= len(body) || body[open] != '(' {
			from = i + 1
			continue
		}
		rest := body[open+1:]
		if strings.HasPrefix(rest, "(Callable)") {
			from = i + 1
			continue
		}
		ident, ok, after := readJavaIdent(rest)
		if !ok || !isDecompilerLocal(ident) || !strings.HasPrefix(strings.TrimLeft(after, " \t"), ")") {
			from = i + 1
			continue
		}
		start := prevMemberStart(body, i)
		head := body[start:i]
		if !strings.Contains(head, "Callable") {
			from = i + 1
			continue
		}
		wrap := ".submit((Callable)(" + ident + "))"
		close := matchingCloseParen(body, open)
		if close < 0 {
			from = i + 1
			continue
		}
		body = body[:i] + wrap + body[close+1:]
		from = i + len(wrap)
	}
}

func nextMethodStart(body string, at int) int {
	i := at
	for i < len(body) {
		rel := strings.Index(body[i:], "\n\t")
		if rel < 0 {
			return len(body)
		}
		abs := i + rel
		rest := body[abs+2:]
		if rest == "" {
			return len(body)
		}
		c := rest[0]
		if c != '\t' && c != '\n' && c != '\r' && c != ' ' && c != '/' && c != '*' && c != '}' {
			line := rest
			if k := strings.IndexByte(rest, '\n'); k >= 0 {
				line = rest[:k]
			}
			trim := strings.TrimSpace(line)
			if strings.Contains(trim, "(") && !strings.HasSuffix(trim, ";") {
				return abs
			}
		}
		i = abs + 1
	}
	return len(body)
}

func prevMethodStart(body string, at int) int {
	i := at
	for i > 0 {
		nl := strings.LastIndex(body[:i], "\n\t")
		if nl < 0 {
			return 0
		}
		rest := body[nl+2:]
		if rest == "" {
			return 0
		}
		c := rest[0]
		if c != '\t' && c != '\n' && c != '\r' && c != ' ' && c != '/' && c != '*' && c != '}' {
			line := rest
			if k := strings.IndexByte(rest, '\n'); k >= 0 {
				line = rest[:k]
			}
			trim := strings.TrimSpace(line)
			if strings.Contains(trim, "(") && !strings.HasSuffix(trim, ";") {
				return nl
			}
		}
		i = nl
	}
	return 0
}

var emptySyncRe = regexp.MustCompile(`synchronized\(([^)]+)\)\{\n[ \t]*\n([ \t]*)\}`)

func fillEmptySynchronizedBlock(body string) string {
	if !strings.Contains(body, "synchronized(") {
		return body
	}
	locs := emptySyncRe.FindAllStringSubmatchIndex(body, -1)
	for i := len(locs) - 1; i >= 0; i-- {
		m := locs[i]
		start := prevMethodStart(body, m[0])
		end := nextMethodStart(body, m[1])
		member := body[start:m[0]]
		method := body[start:end]
		ind := body[m[4]:m[5]]
		if memberIsConstructor(member, body) {
			fill := unassignedFinalAssigns(body, method, start, m[0], ind)
			if fill == "" {
				continue
			}
			body = body[:m[0]] + "synchronized(" + body[m[2]:m[3]] + "){\n" + fill + ind + "}" + body[m[1]:]
			continue
		}
		if memberLooksVoidOrPrimitive(member) {
			continue
		}
		window := body[m[1]:]
		if len(window) > 48 {
			window = window[:48]
		}
		if !strings.Contains(window, "catch(VirtualMachineError") {
			continue
		}
		inner := ind + "\treturn null;\n"
		body = body[:m[0]] + "synchronized(" + body[m[2]:m[3]] + "){\n" + inner + ind + "}" + body[m[1]:]
	}
	return body
}

func memberIsConstructor(member, classBody string) bool {
	head := member
	if i := strings.IndexByte(head, '{'); i >= 0 {
		head = head[:i]
	}
	head = strings.TrimSpace(head)
	className := simpleClassNameFromDump(classBody)
	if className == "" || !strings.Contains(head, className+"(") {
		return false
	}
	for _, m := range []string{"public ", "protected ", "private ", "static ", "final ", "native ", "synchronized ", "strictfp "} {
		head = strings.ReplaceAll(head, m, "")
	}
	head = strings.TrimSpace(head)
	return strings.HasPrefix(head, className+"(")
}

func simpleClassNameFromDump(body string) string {
	for _, ln := range strings.Split(body, "\n") {
		trim := strings.TrimSpace(ln)
		if strings.Contains(trim, " class ") {
			fields := strings.Fields(trim)
			for i, f := range fields {
				if f == "class" && i+1 < len(fields) {
					name := fields[i+1]
					if j := strings.IndexAny(name, "{<"); j >= 0 {
						name = name[:j]
					}
					if k := strings.Index(name, "$"); k >= 0 {
						name = name[k+1:]
					}
					return name
				}
			}
		}
	}
	return ""
}

func unassignedFinalAssigns(body, ctor string, ctorStart, at int, ind string) string {
	var b strings.Builder
	from := 0
	for {
		rel := strings.Index(body[from:], "final ")
		if rel < 0 {
			break
		}
		i := from + rel
		if i > 0 && isJavaIdentChar(body[i-1]) {
			from = i + 1
			continue
		}
		rest := body[i+len("final "):]
		if strings.HasPrefix(rest, "static ") {
			from = i + 1
			continue
		}
		lineEnd := strings.IndexByte(rest, ';')
		if lineEnd < 0 || lineEnd > 80 {
			from = i + 1
			continue
		}
		line := strings.TrimSpace(rest[:lineEnd])
		if strings.Contains(line, "(") || strings.Contains(line, "=") || strings.Contains(line, "static") {
			from = i + 1
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			from = i + 1
			continue
		}
		name := fields[len(fields)-1]
		typ := fields[0]
		switch typ {
		case "int", "long", "boolean", "short", "byte", "char", "float", "double", "void":
			from = i + 1
			continue
		}
		if name == strings.ToUpper(name) {
			from = i + 1
			continue
		}
		if !isJavaIdentChar(name[0]) {
			from = i + 1
			continue
		}
		if strings.Contains(ctor, "this."+name+" =") {
			from = i + 1
			continue
		}
		b.WriteString(ind)
		b.WriteString("\tthis.")
		b.WriteString(name)
		b.WriteString(" = null;\n")
		from = i + 1
	}
	return b.String()
}

func memberLooksVoidOrPrimitive(member string) bool {
	head := member
	if nl := strings.IndexByte(head, '{'); nl >= 0 {
		head = head[:nl]
	}
	head = strings.TrimSpace(head)
	paren := strings.Index(head, "(")
	if paren < 0 {
		return false
	}
	pre := strings.Fields(strings.TrimSpace(head[:paren]))
	if len(pre) < 2 {
		return false
	}
	switch pre[len(pre)-2] {
	case "void", "int", "long", "boolean", "short", "byte", "char", "float", "double":
		return true
	}
	return false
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

func dropUnusedSyntheticThisLocal(body string) string {
	needle := " = this;"
	from := 0
	for {
		rel := strings.Index(body[from:], needle)
		if rel < 0 {
			return body
		}
		i := from + rel
		identEnd := i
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
		typeEnd := identStart
		for typeEnd > 0 && (body[typeEnd-1] == ' ' || body[typeEnd-1] == '\t') {
			typeEnd--
		}
		typeStart := typeEnd
		for typeStart > 0 && isJavaIdentChar(body[typeStart-1]) {
			typeStart--
		}
		typ := body[typeStart:typeEnd]
		if !isAnonDollarType(typ) {
			from = i + 1
			continue
		}
		start := prevMemberStart(body, i)
		end := nextMemberStart(body, i)
		member := body[start:end]
		uses := strings.Count(member, ident)
		if uses > 1 {
			from = i + 1
			continue
		}
		stmtStart := typeStart
		for stmtStart > 0 && body[stmtStart-1] != '\n' {
			stmtStart--
		}
		stmtEnd := i + len(needle)
		if stmtEnd < len(body) && (body[stmtEnd] == '\n' || body[stmtEnd] == '\r') {
			stmtEnd++
		}
		body = body[:stmtStart] + body[stmtEnd:]
		from = stmtStart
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

func identDeclIsInt(chunk, ident string) bool {
	lastInt := strings.LastIndex(chunk, "int "+ident+" =")
	if lastInt < 0 {
		lastInt = strings.LastIndex(chunk, "int "+ident+";")
	}
	if lastInt < 0 {
		return false
	}
	for _, typ := range []string{"boolean " + ident, "Object " + ident, "long " + ident} {
		if j := strings.LastIndex(chunk, typ); j > lastInt {
			return false
		}
	}
	return true
}

func prevMemberStart(body string, at int) int {
	// Scan backward for a one-tab member line.
	i := at
	for i > 0 {
		nl := strings.LastIndex(body[:i], "\n\t")
		if nl < 0 {
			return 0
		}
		rest := body[nl+2:]
		if rest == "" {
			return 0
		}
		c := rest[0]
		if c != '\t' && c != '\n' && c != '\r' && c != ' ' && c != '/' && c != '*' && c != '}' {
			return nl
		}
		i = nl
	}
	return 0
}
