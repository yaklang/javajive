package javaclassparser

import "strings"

// methodParamSigKey identifies a method by its name and erased parameter
// descriptor, ignoring the return type. JLS 8.4.2 defines method signature
// equality over exactly these two components.
func methodParamSigKey(name, descriptor string) string {
	end := strings.IndexByte(descriptor, ')')
	if end < 0 {
		return name + "\x00" + descriptor
	}
	return name + "\x00" + descriptor[:end+1]
}
