package dex2jar

import (
	"maps"
	"strings"
	"unicode/utf8"

	"github.com/yaklang/javajive/dex2jar/model"
)

const r8ObjectDescriptor = "Ljava/lang/Object;"

// Recovery uses the JVMS signature grammar and checks erasures against the
// DEX prototypes before adding attributes that reflection will parse.
type r8SignatureType struct {
	kind      byte
	text      string
	name      string
	component *r8SignatureType
	segments  []string
	arguments [][]*r8SignatureType
}

type r8SignatureFormals struct {
	text       string
	names      []string
	bounds     map[string][]*r8SignatureType
	classBound map[string]bool
}

type r8MethodSignature struct {
	formals    r8SignatureFormals
	body       string
	parameters []*r8SignatureType
	result     *r8SignatureType
	throws     []*r8SignatureType
}

type r8ClassSignature struct {
	formals    r8SignatureFormals
	interfaces []*r8SignatureType
}

type r8SignatureParser struct {
	text string
	at   int
}

func validR8SignatureSize(text string) bool {
	if len(text) == 0 || !utf8.ValidString(text) {
		return false
	}
	size := len(text)
	for _, char := range text {
		switch {
		case char == 0:
			size++
		case char > 0xffff:
			size += 2
		}
	}
	return size <= 65535
}

func (p *r8SignatureParser) peek() byte {
	if p.at == len(p.text) {
		return 0
	}
	return p.text[p.at]
}

func (p *r8SignatureParser) take(c byte) bool {
	if p.peek() != c {
		return false
	}
	p.at++
	return true
}

func (p *r8SignatureParser) identifier() string {
	start := p.at
	for p.at < len(p.text) && !strings.ContainsRune(".;[/<>:\x00", rune(p.peek())) {
		p.at++
	}
	return p.text[start:p.at]
}

func (p *r8SignatureParser) readType(depth int) *r8SignatureType {
	if depth >= 255 {
		return nil
	}
	start := p.at
	t := &r8SignatureType{kind: p.peek()}
	switch t.kind {
	case 'B', 'C', 'D', 'F', 'I', 'J', 'S', 'Z', 'V':
		p.at++
	case 'T':
		p.at++
		t.name = p.identifier()
		if t.name == "" || !p.take(';') {
			return nil
		}
	case '[':
		p.at++
		t.component = p.readType(depth + 1)
		if t.component == nil || t.component.kind == 'V' {
			return nil
		}
	case 'L':
		p.at++
		nameStart := p.at
		for {
			if p.identifier() == "" {
				return nil
			}
			if !p.take('/') {
				break
			}
		}
		t.name = p.text[nameStart:p.at]
		t.segments = append(t.segments, t.name)
		for {
			args, ok := p.typeArguments(depth)
			if !ok {
				return nil
			}
			t.arguments = append(t.arguments, args)
			if !p.take('.') {
				break
			}
			name := p.identifier()
			if name == "" {
				return nil
			}
			t.name += "$" + name
			t.segments = append(t.segments, name)
		}
		if !p.take(';') {
			return nil
		}
	default:
		return nil
	}
	t.text = p.text[start:p.at]
	return t
}

func (p *r8SignatureParser) typeArguments(depth int) ([]*r8SignatureType, bool) {
	if !p.take('<') {
		return nil, true
	}
	var args []*r8SignatureType
	for !p.take('>') {
		if p.take('*') {
			args = append(args, &r8SignatureType{kind: '*', text: "*"})
			continue
		}
		start := p.at
		var wildcard byte
		if p.peek() == '+' || p.peek() == '-' {
			wildcard = p.peek()
			p.at++
		}
		arg := p.readType(depth + 1)
		if !arg.isReference() {
			return nil, false
		}
		if wildcard != 0 {
			arg = &r8SignatureType{kind: wildcard, text: p.text[start:p.at], component: arg}
		}
		args = append(args, arg)
	}
	return args, len(args) != 0
}

func (t *r8SignatureType) isReference() bool {
	return t != nil && (t.kind == 'L' || t.kind == 'T' || t.kind == '[')
}

func (p *r8SignatureParser) formals() (r8SignatureFormals, bool) {
	var formals r8SignatureFormals
	if !p.take('<') {
		return formals, true
	}
	start := p.at
	formals.bounds = make(map[string][]*r8SignatureType)
	formals.classBound = make(map[string]bool)
	for !p.take('>') {
		name := p.identifier()
		if _, exists := formals.bounds[name]; exists || name == "" || !p.take(':') {
			return formals, false
		}
		var bounds []*r8SignatureType
		if p.peek() == 'L' || p.peek() == 'T' || p.peek() == '[' {
			bound := p.readType(0)
			if bound == nil {
				return formals, false
			}
			bounds = append(bounds, bound)
			formals.classBound[name] = true
		}
		for p.take(':') {
			bound := p.readType(0)
			if !bound.isReference() {
				return formals, false
			}
			bounds = append(bounds, bound)
		}
		formals.names = append(formals.names, name)
		formals.bounds[name] = bounds
	}
	formals.text = p.text[start : p.at-1]
	return formals, len(formals.names) != 0
}

func (t *r8SignatureType) variablesIn(scope map[string][]*r8SignatureType) bool {
	if t.kind == 'T' {
		_, ok := scope[t.name]
		return ok
	}
	if t.component != nil && !t.component.variablesIn(scope) {
		return false
	}
	for _, segment := range t.arguments {
		for _, argument := range segment {
			if !argument.variablesIn(scope) {
				return false
			}
		}
	}
	return true
}

func (t *r8SignatureType) erasure(scope map[string][]*r8SignatureType, depth int) string {
	if depth >= 255 {
		return ""
	}
	switch t.kind {
	case 'L':
		return "L" + t.name + ";"
	case '[':
		if element := t.component.erasure(scope, depth+1); element != "" {
			return "[" + element
		}
		return ""
	case 'T':
		bounds, exists := scope[t.name]
		if !exists {
			return ""
		}
		if len(bounds) == 0 {
			return r8ObjectDescriptor
		}
		return bounds[0].erasure(scope, depth+1)
	default:
		return t.text
	}
}

func (f r8SignatureFormals) validIn(scope map[string][]*r8SignatureType) bool {
	for name, bounds := range f.bounds {
		for _, bound := range bounds {
			if !bound.variablesIn(scope) {
				return false
			}
		}
		if (&r8SignatureType{kind: 'T', name: name}).erasure(scope, 0) == "" {
			return false
		}
	}
	return true
}

func parseR8ClassSignature(text string, class *model.Class) (r8ClassSignature, bool) {
	var signature r8ClassSignature
	if !validR8SignatureSize(text) {
		return signature, false
	}
	p := r8SignatureParser{text: text}
	formals, ok := p.formals()
	if !ok || !formals.validIn(formals.bounds) {
		return signature, false
	}
	signature.formals = formals
	match := func(descriptor string) *r8SignatureType {
		t := p.readType(0)
		if t != nil && t.kind == 'L' && t.variablesIn(formals.bounds) && t.erasure(nil, 0) == descriptor {
			return t
		}
		return nil
	}
	if match(class.Superclass) == nil {
		return signature, false
	}
	for _, iface := range class.Interfaces {
		t := match(iface)
		if t == nil {
			return signature, false
		}
		signature.interfaces = append(signature.interfaces, t)
	}
	return signature, p.at == len(text)
}

func parseR8MethodSignature(text string, proto model.Proto, owner r8SignatureFormals) (r8MethodSignature, bool) {
	var sig r8MethodSignature
	if !validR8SignatureSize(text) {
		return sig, false
	}
	p := r8SignatureParser{text: text}
	formals, ok := p.formals()
	sig.formals, sig.body = formals, text[p.at:]
	if !ok || !p.take('(') {
		return sig, false
	}
	scope := owner.bounds
	if len(formals.names) != 0 {
		scope = make(map[string][]*r8SignatureType, len(owner.bounds)+len(formals.bounds))
		maps.Copy(scope, owner.bounds)
		maps.Copy(scope, formals.bounds)
		if !formals.validIn(scope) {
			return sig, false
		}
	}
	match := func(descriptor string) *r8SignatureType {
		t := p.readType(0)
		if t != nil && t.variablesIn(scope) && t.erasure(scope, 0) == descriptor {
			return t
		}
		return nil
	}
	for _, descriptor := range proto.Parameters {
		t := match(descriptor)
		if t == nil || t.kind == 'V' {
			return sig, false
		}
		sig.parameters = append(sig.parameters, t)
	}
	if !p.take(')') {
		return sig, false
	}
	sig.result = match(proto.ReturnType)
	if sig.result == nil {
		return sig, false
	}
	for p.take('^') {
		t := p.readType(0)
		if t == nil || (t.kind != 'L' && t.kind != 'T') || !t.variablesIn(scope) {
			return sig, false
		}
		sig.throws = append(sig.throws, t)
	}
	return sig, p.at == len(text)
}

func (t *r8SignatureType) substitute(bindings map[string]*r8SignatureType, depth int) *r8SignatureType {
	if depth >= 255 {
		return nil
	}
	if t.kind == 'T' && bindings[t.name] != nil {
		return bindings[t.name]
	}
	result := *t
	switch t.kind {
	case '[', '+', '-':
		result.component = t.component.substitute(bindings, depth+1)
		if result.component == nil {
			return nil
		}
		result.text = string(t.kind) + result.component.text
	case 'L':
		result.arguments = make([][]*r8SignatureType, len(t.arguments))
		var text strings.Builder
		text.WriteByte('L')
		for i, segment := range t.segments {
			if i != 0 {
				text.WriteByte('.')
			}
			text.WriteString(segment)
			if len(t.arguments[i]) == 0 {
				continue
			}
			text.WriteByte('<')
			for _, arg := range t.arguments[i] {
				argument := arg.substitute(bindings, depth+1)
				if argument == nil || text.Len()+len(argument.text) > 65535 {
					return nil
				}
				result.arguments[i] = append(result.arguments[i], argument)
				text.WriteString(argument.text)
			}
			text.WriteByte('>')
		}
		text.WriteByte(';')
		result.text = text.String()
	}
	return &result
}

func r8DescriptorType(text string) *r8SignatureType {
	p := r8SignatureParser{text: text}
	t := p.readType(0)
	if t != nil && p.at == len(text) && t.erasure(nil, 0) == text && t.variablesIn(nil) {
		return t
	}
	return nil
}
