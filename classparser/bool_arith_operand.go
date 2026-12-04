package javaclassparser

import "strings"

// fixBooleanZeroLiteral rewrites JVM 0/1 boolean rendering on declared
// boolean decompiler locals: `boolean varN = 0`, `varN = 0`, and
// `(varN) == (0)` / `!= (0)`.=1.
func fixBooleanZeroLiteral(body string) string {
	from := 0
	for {
		rel := strings.Index(body[from:], "boolean var")
		if rel < 0 {
			return body
		}
		i := from + rel
		ident, ok, _ := readJavaIdent(body[i+len("boolean "):])
		if !ok || !isDecompilerLocal(ident) {
			from = i + 1
			continue
		}
		methodEnd := nextMemberStart(body, i)
		chunk := body[i:methodEnd]
		newChunk := strings.ReplaceAll(chunk, "boolean "+ident+" = 0;", "boolean "+ident+" = false;")
		newChunk = strings.ReplaceAll(newChunk, "boolean "+ident+" = 1;", "boolean "+ident+" = true;")
		newChunk = strings.ReplaceAll(newChunk, "\t"+ident+" = 0;", "\t"+ident+" = false;")
		newChunk = strings.ReplaceAll(newChunk, "\t"+ident+" = 1;", "\t"+ident+" = true;")
		newChunk = strings.ReplaceAll(newChunk, "("+ident+") == (0)", "("+ident+") == (false)")
		newChunk = strings.ReplaceAll(newChunk, "("+ident+") != (0)", "("+ident+") != (false)")
		if newChunk != chunk {
			body = body[:i] + newChunk + body[methodEnd:]
		}
		from = i + len("boolean var")
	}
}
