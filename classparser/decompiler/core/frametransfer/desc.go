package frametransfer

func ParseDescriptor(desc string) (args []Type, ret Type, hasRet bool, err error) {
	if desc == "" {
		return nil, Type{}, false, invalidf("empty method descriptor")
	}
	if desc[0] != '(' {
		return nil, Type{}, false, invalidf("bad descriptor %q", desc)
	}
	i := 1
	for i < len(desc) && desc[i] != ')' {
		t, n, e := parseField(desc[i:])
		if e != nil {
			return nil, Type{}, false, e
		}
		args = append(args, t)
		i += n
	}
	if i >= len(desc) || desc[i] != ')' {
		return nil, Type{}, false, invalidf("unterminated descriptor %q", desc)
	}
	i++
	if i >= len(desc) {
		return nil, Type{}, false, invalidf("missing return descriptor")
	}
	if desc[i] == 'V' {
		if i+1 != len(desc) {
			return nil, Type{}, false, invalidf("trailing method descriptor")
		}
		return args, Type{}, false, nil
	}
	t, n, e := parseField(desc[i:])
	if e != nil {
		return nil, Type{}, false, e
	}
	if i+n != len(desc) {
		return nil, Type{}, false, invalidf("trailing method descriptor")
	}
	return args, t, true, nil
}

// ParseDescriptorKinds appends parameter Kinds into dst and returns the parsed
// return Type without allocating a []Type slice for arguments.
func ParseDescriptorKinds(dst []Kind, desc string) (args []Kind, ret Type, hasRet bool, err error) {
	if desc == "" {
		return nil, Type{}, false, invalidf("empty method descriptor")
	}
	if desc[0] != '(' {
		return nil, Type{}, false, invalidf("bad descriptor %q", desc)
	}
	args = dst[:0]
	i := 1
	for i < len(desc) && desc[i] != ')' {
		k, n, e := parseFieldKind(desc[i:])
		if e != nil {
			return nil, Type{}, false, e
		}
		args = append(args, k)
		i += n
	}
	if i >= len(desc) || desc[i] != ')' {
		return nil, Type{}, false, invalidf("unterminated descriptor %q", desc)
	}
	i++
	if i >= len(desc) {
		return nil, Type{}, false, invalidf("missing return descriptor")
	}
	if desc[i] == 'V' {
		if i+1 != len(desc) {
			return nil, Type{}, false, invalidf("trailing method descriptor")
		}
		return args, Type{}, false, nil
	}
	t, n, e := parseField(desc[i:])
	if e != nil {
		return nil, Type{}, false, e
	}
	if i+n != len(desc) {
		return nil, Type{}, false, invalidf("trailing method descriptor")
	}
	return args, t, true, nil
}

// CountDescriptor validates a JVM method descriptor and returns its parameter
// count and whether it returns a value, without heap allocations.
func CountDescriptor(desc string) (argCount int, hasRet bool, err error) {
	if desc == "" {
		return 0, false, invalidf("empty method descriptor")
	}
	if desc[0] != '(' {
		return 0, false, invalidf("bad descriptor %q", desc)
	}
	i := 1
	for i < len(desc) && desc[i] != ')' {
		_, n, e := parseFieldKind(desc[i:])
		if e != nil {
			return 0, false, e
		}
		argCount++
		i += n
	}
	if i >= len(desc) || desc[i] != ')' {
		return 0, false, invalidf("unterminated descriptor %q", desc)
	}
	i++
	if i >= len(desc) {
		return 0, false, invalidf("missing return descriptor")
	}
	if desc[i] == 'V' {
		if i+1 != len(desc) {
			return 0, false, invalidf("trailing method descriptor")
		}
		return argCount, false, nil
	}
	_, n, e := parseFieldKind(desc[i:])
	if e != nil {
		return 0, false, e
	}
	if i+n != len(desc) {
		return 0, false, invalidf("trailing method descriptor")
	}
	return argCount, true, nil
}

func parseFieldKind(s string) (Kind, int, error) {
	if s == "" {
		return Top, 0, invalidf("empty field descriptor")
	}
	switch s[0] {
	case 'B', 'C', 'I', 'S', 'Z':
		return Int, 1, nil
	case 'F':
		return Float, 1, nil
	case 'J':
		return Long, 1, nil
	case 'D':
		return Double, 1, nil
	case 'L':
		end := 1
		for end < len(s) && s[end] != ';' {
			end++
		}
		if end >= len(s) || end == 1 {
			return Top, 0, invalidf("invalid class descriptor")
		}
		return Ref, end + 1, nil
	case '[':
		n := 0
		for n < len(s) && s[n] == '[' {
			n++
		}
		if n >= len(s) {
			return Top, 0, invalidf("bad array descriptor")
		}
		if n > 255 {
			return Top, 0, invalidf("array dimension limit")
		}
		_, used, err := parseFieldKind(s[n:])
		if err != nil {
			return Top, 0, err
		}
		return Ref, n + used, nil
	default:
		return Top, 0, invalidf("unknown field type %c", s[0])
	}
}

func parseField(s string) (Type, int, error) {
	if s == "" {
		return Type{}, 0, invalidf("empty field descriptor")
	}
	switch s[0] {
	case 'B', 'C', 'I', 'S', 'Z':
		return T(Int), 1, nil
	case 'F':
		return T(Float), 1, nil
	case 'J':
		return T(Long), 1, nil
	case 'D':
		return T(Double), 1, nil
	case 'L':
		end := 1
		for end < len(s) && s[end] != ';' {
			end++
		}
		if end >= len(s) || end == 1 {
			return Type{}, 0, invalidf("invalid class descriptor")
		}
		return RefOf(s[1:end]), end + 1, nil
	case '[':
		n := 0
		for n < len(s) && s[n] == '[' {
			n++
		}
		if n >= len(s) {
			return Type{}, 0, invalidf("bad array descriptor")
		}
		if n > 255 {
			return Type{}, 0, invalidf("array dimension limit")
		}
		_, used, err := parseField(s[n:])
		if err != nil {
			return Type{}, 0, err
		}
		return RefOf(s[:n+used]), n + used, nil
	default:
		return Type{}, 0, invalidf("unknown field type %c", s[0])
	}
}

func newArrayClass(atype byte) string {
	switch atype {
	case 4:
		return "[Z"
	case 5:
		return "[C"
	case 6:
		return "[F"
	case 7:
		return "[D"
	case 8:
		return "[B"
	case 9:
		return "[S"
	case 10:
		return "[I"
	case 11:
		return "[J"
	default:
		return "[Ljava/lang/Object;"
	}
}
