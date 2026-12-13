package core

import (
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// inferDeclaredSamInstantiationRetained is the retained-source (compatibility)
// extension of inferDeclaredSamInstantiation. The strict form binds only class
// variables that occur as BARE SAM parameters/results and rejects every
// declaration whose bounds or SAM tokens are parameterized. A retained source
// still needs the functional target typed, so this form additionally accepts:
//
//   - a SAM token that is a parameterized reference (`Iterable<Tuple2<K,V>>`):
//     its erasure (JVMS 4.3.2 descriptor) must equal both bootstrap
//     descriptors, while variables inside the nested arguments stay unbound;
//   - a variable bound only through nested arguments: it is instantiated with
//     its erased first bound (the only closed instantiation every erased
//     descriptor is compatible with);
//   - a variable with a parameterized bound (`M extends Map<K,V>`) bound to a
//     raw generic class: the class is parameterized with the erased bounds of
//     its own formals so JLS 4.5 bound containment can be checked by javac.
//
// It never replaces a result of the strict form.
func inferDeclaredSamInstantiationRetained(name, classSig, sig, erased, actual string, provider callbinding.Provider, declarations func(string) (string, map[string]string, bool)) types.JavaType {
	formals := types.ClassFormalTypeParamNames(classSig)
	if sig == "" {
		// The SAM is inherited from a JDK functional interface that the jar cannot
		// declare: read it from this interface's own generic super-interface clause.
		sig, _ = jdkFunctionalSamFromClassSignature(classSig)
	}
	if len(formals) == 0 || sig == "" {
		return nil
	}
	body, throws, valid := directSamThrows(sig)
	if !valid || len(throws) != 0 {
		return nil
	}
	erasures := types.ClassFormalTypeParamErasures(classSig)
	known := map[string]bool{}
	for _, f := range formals {
		if known[f] || erasures[f] == "" {
			return nil
		}
		known[f] = true
	}
	declared, ok := relaxedSamTokens(body, true)
	if !ok {
		return nil
	}
	erasedTokens, ok := relaxedSamTokens(erased, false)
	if !ok {
		return nil
	}
	actualTokens, ok := relaxedSamTokens(actual, false)
	if !ok || len(declared) != len(erasedTokens) || len(declared) != len(actualTokens) {
		return nil
	}
	substitutions := map[string]string{}
	for i, token := range declared {
		switch {
		case strings.HasPrefix(token, "T"):
			variable := token[1 : len(token)-1]
			bound := "L" + strings.ReplaceAll(erasures[variable], ".", "/") + ";"
			if !known[variable] || (erasedTokens[i] != bound && erasedTokens[i] != "Ljava/lang/Object;") ||
				!(strings.HasPrefix(actualTokens[i], "L") || strings.HasPrefix(actualTokens[i], "[")) {
				return nil
			}
			if bound != "Ljava/lang/Object;" && (provider == nil || !callbinding.Assignable(actualTokens[i], bound, provider)) {
				return nil
			}
			if prior, exists := substitutions[variable]; exists && prior != actualTokens[i] {
				return nil
			}
			substitutions[variable] = actualTokens[i]
		case strings.HasPrefix(token, "L"):
			erasure := rawSamTokenErasure(token)
			if erasure != actualTokens[i] || (erasedTokens[i] != erasure && erasedTokens[i] != "Ljava/lang/Object;") {
				return nil
			}
		default:
			if token != erasedTokens[i] || token != actualTokens[i] {
				return nil
			}
		}
	}
	bounds := types.FormalTypeParamBounds(classSig)
	// An F-bounded variable (`T extends Bound<T>`) cannot be instantiated from an erased
	// descriptor: the erased class does not satisfy its own recursive bound.
	for f, text := range formalBoundSignatures(classSig) {
		if strings.Contains(text, "T"+f+";") {
			return nil
		}
	}
	args := make([]types.JavaType, len(formals))
	for i, f := range formals {
		desc, bound := substitutions[f]
		if !bound {
			// When an unbound variable occurs inside any parameterized SAM token
			// (parameter such as `Box<R>` or return such as `Iterator<E>`),
			// defaulting to its erased bound (`Object`) makes that token invariant
			// (`Box<Object>` / `Iterator<Object>`) and rejects concrete usages;
			// leave the target raw so javac infers from the surrounding target type.
			if !strings.Contains(body, "T"+f+";") || len(erasures[f]) == 0 {
				return nil
			}
			for _, tok := range declared {
				if strings.Contains(tok, "<") && strings.Contains(tok, "T"+f+";") {
					return nil
				}
			}
			desc = "L" + strings.ReplaceAll(erasures[f], ".", "/") + ";"
		}
		typ, err := types.ParseDescriptor(desc)
		if err != nil || typ == nil {
			return nil
		}
		if bound && bounds[f] != nil && strings.HasPrefix(desc, "L") && declarations != nil {
			if raw, isRaw := types.RawClassFQN(typ); isRaw {
				if _, parameterized := types.AsParameterizedType(typ); !parameterized {
					if sig, _, found := declarations(strings.ReplaceAll(raw, ".", "/")); found {
						if n := len(types.ClassFormalTypeParamNames(sig)); n > 0 {
							inner := types.ClassFormalTypeParamErasures(sig)
							elems := make([]types.JavaType, 0, n)
							for _, formal := range types.ClassFormalTypeParamNames(sig) {
								e := inner[formal]
								if e == "" {
									return nil
								}
								ed, err := types.ParseDescriptor("L" + strings.ReplaceAll(e, ".", "/") + ";")
								if err != nil || ed == nil {
									return nil
								}
								elems = append(elems, ed)
							}
							typ = types.NewParameterizedType(raw, elems)
						}
					}
				}
			}
		}
		args[i] = typ
	}
	return types.NewParameterizedType(name, args)
}

// rawSamTokenErasure strips nested type arguments from a SAM signature token.
func rawSamTokenErasure(token string) string {
	var b strings.Builder
	depth := 0
	for _, r := range token {
		switch {
		case r == '<':
			depth++
		case r == '>':
			depth--
		case depth == 0:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// relaxedSamTokens is directSamTokens admitting balanced `<...>` type
// arguments inside reference tokens. Array-of-variable tokens stay rejected.
func relaxedSamTokens(desc string, variables bool) ([]string, bool) {
	if !strings.HasPrefix(desc, "(") {
		return nil, false
	}
	at := 1
	var result []string
	read := func(allowVoid bool) (string, bool) {
		start := at
		for at < len(desc) && desc[at] == '[' {
			at++
		}
		array := at > start
		if at >= len(desc) {
			return "", false
		}
		switch desc[at] {
		case 'T':
			if !variables || array {
				return "", false
			}
			fallthrough
		case 'L':
			depth := 0
			end := -1
			for i := at; i < len(desc); i++ {
				switch desc[i] {
				case '<':
					depth++
				case '>':
					depth--
				case ';':
					if depth == 0 {
						end = i
					}
				}
				if end >= 0 {
					break
				}
			}
			if end < at+2 {
				return "", false
			}
			at = end + 1
		case 'B', 'C', 'D', 'F', 'I', 'J', 'S', 'Z':
			at++
		case 'V':
			if !allowVoid || array {
				return "", false
			}
			at++
		default:
			return "", false
		}
		return desc[start:at], true
	}
	for at < len(desc) && desc[at] != ')' {
		token, ok := read(false)
		if !ok {
			return nil, false
		}
		result = append(result, token)
	}
	if at >= len(desc) || desc[at] != ')' {
		return nil, false
	}
	at++
	token, ok := read(true)
	if !ok || at != len(desc) {
		return nil, false
	}
	return append(result, token), true
}

// jdkFunctionalSamShapes lists the stable JDK functional interfaces whose
// single abstract method is a pure function of the interface's type arguments:
// SAM name, indexes of the type arguments forming the parameters, and the
// index of the result type argument (-1 void, -2 boolean).
var jdkFunctionalSamShapes = map[string]struct {
	params []int
	result int
}{
	"Ljava/util/function/Function<":       {[]int{0}, 1},
	"Ljava/util/function/BiFunction<":     {[]int{0, 1}, 2},
	"Ljava/util/function/Supplier<":       {nil, 0},
	"Ljava/util/function/Consumer<":       {[]int{0}, -1},
	"Ljava/util/function/BiConsumer<":     {[]int{0, 1}, -1},
	"Ljava/util/function/Predicate<":      {[]int{0}, -2},
	"Ljava/util/function/BiPredicate<":    {[]int{0, 1}, -2},
	"Ljava/util/function/UnaryOperator<":  {[]int{0}, 0},
	"Ljava/util/function/BinaryOperator<": {[]int{0, 0}, 0},
}

// jdkFunctionalSamFromClassSignature builds the generic SAM signature
// `(P...)R` of an interface that directly extends exactly one JDK functional
// interface, by substituting that super-interface's own type arguments.
func jdkFunctionalSamFromClassSignature(classSig string) (string, bool) {
	// Skip the formal type parameter section.
	rest := classSig
	if strings.HasPrefix(rest, "<") {
		depth := 0
		for i, r := range rest {
			if r == '<' {
				depth++
			} else if r == '>' {
				depth--
				if depth == 0 {
					rest = rest[i+1:]
					break
				}
			}
		}
	}
	for prefix, shape := range jdkFunctionalSamShapes {
		at := strings.Index(rest, prefix)
		if at < 0 {
			continue
		}
		body := rest[at+len(prefix):]
		var args []string
		depth, start := 0, 0
		closed := false
		for i := 0; i < len(body) && !closed; i++ {
			switch body[i] {
			case '<':
				depth++
			case '>':
				if depth == 0 {
					closed = true
				} else {
					depth--
				}
			case ';':
				if depth == 0 {
					args = append(args, body[start:i+1])
					start = i + 1
				}
			}
		}
		if !closed {
			return "", false
		}
		var out strings.Builder
		out.WriteByte('(')
		for _, index := range shape.params {
			if index >= len(args) {
				return "", false
			}
			out.WriteString(args[index])
		}
		out.WriteByte(')')
		switch {
		case shape.result == -1:
			out.WriteByte('V')
		case shape.result == -2:
			out.WriteByte('Z')
		case shape.result < len(args):
			out.WriteString(args[shape.result])
		default:
			return "", false
		}
		return out.String(), true
	}
	return "", false
}

// formalBoundSignatures returns, per class formal, the raw Signature text of
// its bounds (everything between `Name:` and the next formal or the closing '>').
func formalBoundSignatures(classSig string) map[string]string {
	out := map[string]string{}
	if !strings.HasPrefix(classSig, "<") {
		return out
	}
	i := 1
	for i < len(classSig) && classSig[i] != '>' {
		colon := strings.IndexByte(classSig[i:], ':')
		if colon <= 0 {
			return out
		}
		name := classSig[i : i+colon]
		i += colon
		start := i
		for i < len(classSig) && classSig[i] == ':' {
			i++
			if i < len(classSig) && (classSig[i] == ':' || classSig[i] == '>') {
				continue
			}
			depth := 0
			for i < len(classSig) {
				c := classSig[i]
				i++
				if c == '<' {
					depth++
				} else if c == '>' {
					depth--
				} else if c == ';' && depth == 0 {
					break
				}
			}
		}
		out[name] = classSig[start:i]
	}
	return out
}
