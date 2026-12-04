package javaclassparser

import "strings"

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
