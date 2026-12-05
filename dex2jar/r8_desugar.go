package dex2jar

import (
	"strings"

	"github.com/yaklang/javajive/dex2jar/ir"
	"github.com/yaklang/javajive/dex2jar/model"
)

const (
	r8DexBridge           = uint32(0x0040)
	r8DexAbstract         = uint32(0x0400)
	r8SignatureAnnotation = "Ldalvik/annotation/Signature;"
)

type r8DesugarHierarchy struct {
	classes map[string]*model.Class
	files   map[*model.Class]*model.File
}

func recoverDesugaredSignatures(app *model.Application, hierarchy map[string]*model.Class) {
	h := r8DesugarHierarchy{classes: hierarchy, files: make(map[*model.Class]*model.File, len(hierarchy))}
	var classes []*model.Class
	for _, file := range app.Files {
		if file == nil {
			continue
		}
		for i := range file.Classes {
			class := &file.Classes[i]
			if hierarchy[class.Descriptor] == class {
				h.files[class] = file
				classes = append(classes, class)
			}
		}
	}
	for _, class := range classes {
		if signature := h.functionalClassSignature(class); signature != "" {
			class.Signature = signature
		}
	}
	for _, class := range classes {
		for i := range class.DirectMethods {
			method := &class.DirectMethods[i]
			if method.AccessFlags&r8DexStatic != 0 && strings.HasPrefix(method.Method.Name, "$default$") {
				if signature := h.companionMethodSignature(class, method); signature != "" {
					method.Signature = signature
				}
			}
		}
	}
}

func r8AnnotationSignature(file *model.File, annotations []model.Annotation) (string, bool) {
	for _, annotation := range annotations {
		if annotation.Type != r8SignatureAnnotation {
			continue
		}
		for _, element := range annotation.Elements {
			if element.Name != "value" || element.Value.Type != model.ValueArray {
				continue
			}
			var text strings.Builder
			for _, value := range element.Value.Array {
				if value.Type != model.ValueString || value.Unsigned >= uint64(len(file.Strings)) {
					return "", true
				}
				text.WriteString(file.Strings[value.Unsigned])
			}
			return text.String(), true
		}
		return "", true
	}
	return "", false
}

func (h r8DesugarHierarchy) classSignature(class *model.Class) (r8ClassSignature, bool) {
	file := h.files[class]
	text, annotated := r8AnnotationSignature(file, class.Annotations)
	if !annotated {
		text = class.Signature
	}
	if text == "" {
		var signature r8ClassSignature
		if annotated {
			return signature, false
		}
		for _, desc := range class.Interfaces {
			if iface := r8DescriptorType(desc); iface != nil && iface.kind == 'L' {
				signature.interfaces = append(signature.interfaces, iface)
			} else {
				return signature, false
			}
		}
		return signature, true
	}
	return parseR8ClassSignature(text, class)
}

func r8MemberSignature(file *model.File, class *model.Class, method *model.EncodedMethod) (string, bool) {
	index := method.MethodIndex
	if position, ok := class.MethodAnnotationIndex[index]; ok && position >= 0 && position < len(class.MethodAnnotations) &&
		class.MethodAnnotations[position].MethodIndex == index {
		if text, annotated := r8AnnotationSignature(file, class.MethodAnnotations[position].Annotations); annotated {
			return text, true
		}
	} else {
		for _, entry := range class.MethodAnnotations {
			if entry.MethodIndex == index {
				if text, annotated := r8AnnotationSignature(file, entry.Annotations); annotated {
					return text, true
				}
				break
			}
		}
	}
	return method.Signature, method.Signature != ""
}

func r8Proto(file *model.File, method model.MethodID) (model.Proto, bool) {
	if int(method.ProtoIndex) >= len(file.Protos) {
		return model.Proto{}, false
	}
	return file.Protos[method.ProtoIndex], true
}

func (h r8DesugarHierarchy) companionMethodSignature(class *model.Class, method *model.EncodedMethod) string {
	file := h.files[class]
	if _, exists := r8MemberSignature(file, class, method); exists {
		return ""
	}
	proto, ok := r8Proto(file, method.Method)
	if !ok || len(proto.Parameters) == 0 {
		return ""
	}
	iface := h.classes[proto.Parameters[0]]
	if iface == nil || iface.AccessFlags&r8DexInterface == 0 {
		return ""
	}
	classSig, ok := h.classSignature(iface)
	formals := classSig.formals
	if !ok || len(formals.names) == 0 {
		return ""
	}
	ifaceFile := h.files[iface]
	want := model.Proto{Parameters: proto.Parameters[1:], ReturnType: proto.ReturnType}
	name := strings.TrimPrefix(method.Method.Name, "$default$")
	for i := range iface.VirtualMethods {
		member := &iface.VirtualMethods[i]
		if member.Method.Name != name || member.AccessFlags&(r8DexStatic|r8DexBridge) != 0 {
			continue
		}
		memberProto, ok := r8Proto(ifaceFile, member.Method)
		if !ok || protoSignature(memberProto) != protoSignature(want) {
			continue
		}
		text, exists := r8MemberSignature(ifaceFile, iface, member)
		if !exists {
			// The receiver carries the interface formals even if the remaining
			// types are only known from the erased method prototype.
			text = protoSignature(memberProto)
		}
		sig, ok := parseR8MethodSignature(text, memberProto, formals)
		if !ok {
			return ""
		}
		formalText, args, ok := companionReceiverFormals(formals, sig.formals)
		if !ok {
			return ""
		}
		result := "<" + formalText + sig.formals.text + ">(" +
			parameterizedR8Interface(iface.Descriptor, args) + sig.body[1:]
		if parsed, ok := parseR8MethodSignature(result, proto, r8SignatureFormals{}); ok && h.validMethodTypeArguments(parsed) {
			return result
		}
		return ""
	}
	return ""
}

// The default method can shadow an interface formal. Rename that receiver
// formal in the new declaration and its bounds, preserving the method's scope.
func companionReceiverFormals(owner, member r8SignatureFormals) (string, string, bool) {
	var args strings.Builder
	bindings := make(map[string]*r8SignatureType)
	used := make(map[string]bool, len(owner.names)+len(member.names))
	for _, formals := range []r8SignatureFormals{owner, member} {
		for _, name := range formals.names {
			used[name] = true
		}
	}
	for _, name := range owner.names {
		param := name
		if _, shadows := member.bounds[name]; shadows {
			for used[param] {
				param += "$"
			}
			used[param] = true
			bindings[name] = &r8SignatureType{kind: 'T', name: param, text: "T" + param + ";"}
		}
		args.WriteString("T" + param + ";")
	}
	if len(bindings) == 0 {
		return owner.text, args.String(), true
	}
	var declarations strings.Builder
	for _, name := range owner.names {
		param := name
		if replacement := bindings[name]; replacement != nil {
			param = replacement.name
		}
		declarations.WriteString(param)
		declarations.WriteByte(':')
		for i, bound := range owner.bounds[name] {
			if i != 0 || !owner.classBound[name] {
				declarations.WriteByte(':')
			}
			t := bound.substitute(bindings, 0)
			if t == nil {
				return "", "", false
			}
			declarations.WriteString(t.text)
		}
	}
	return declarations.String(), args.String(), true
}

func parameterizedR8Interface(descriptor, args string) string {
	return strings.TrimSuffix(descriptor, ";") + "<" + args + ">;"
}

func (h r8DesugarHierarchy) functionalClassSignature(class *model.Class) string {
	mask := r8DexFinal | r8DexSynthetic
	if class.AccessFlags&(mask|r8DexInterface|r8DexAbstract) != mask || class.Superclass != r8ObjectDescriptor ||
		len(class.Interfaces) == 0 || class.Signature != "" {
		return ""
	}
	file := h.files[class]
	if _, annotated := r8AnnotationSignature(file, class.Annotations); annotated {
		return ""
	}
	iface := class.Interfaces[0]
	methods, ok := h.abstractInterfaceMethods(iface, make(map[string]r8InterfaceMethods), make(map[string]bool))
	if !ok || len(methods.formals.names) == 0 || len(methods.abstract) != 1 {
		return ""
	}
	var sam r8SAM
	for _, method := range methods.abstract {
		sam = method
	}
	formals, samProto := methods.formals, sam.proto
	if len(sam.signature.formals.names) != 0 {
		return ""
	}
	var forwarder *model.EncodedMethod
	for i := range class.VirtualMethods {
		method := &class.VirtualMethods[i]
		if method.AccessFlags&(r8DexStatic|r8DexAbstract|r8DexBridge) == 0 {
			if forwarder != nil {
				return ""
			}
			forwarder = method
		}
	}
	if forwarder == nil || forwarder.Code == nil || forwarder.Method.Name != sam.name {
		return ""
	}
	proto, ok := r8Proto(file, forwarder.Method)
	if !ok || protoSignature(proto) != protoSignature(samProto) {
		// A specialized covariant implementation can use an explicit bridge
		// to implement the erased interface method.
		if !ok || len(proto.Parameters) != len(sam.signature.parameters) || !r8HasSAMBridge(file, class, sam.name, samProto) {
			return ""
		}
	}
	arguments, result, ok := h.forwardingTypes(file, forwarder, proto)
	if !ok {
		return ""
	}
	bindings := make(map[string]string, len(formals.names))
	for _, variable := range formals.names {
		bindings[variable] = ""
	}
	for i, parameter := range sam.signature.parameters {
		if !arguments[i].unify(parameter, samProto.Parameters[i], bindings) {
			return ""
		}
	}
	if !result.unify(sam.signature.result, samProto.ReturnType, bindings) {
		return ""
	}
	var args strings.Builder
	for _, name := range formals.names {
		if bindings[name] == "" {
			return ""
		}
		args.WriteString(bindings[name])
	}
	signature := class.Superclass + parameterizedR8Interface(iface, args.String()) + strings.Join(class.Interfaces[1:], "")
	if parsed, ok := parseR8ClassSignature(signature, class); ok && h.validTypeArguments(parsed.interfaces[0]) {
		return signature
	}
	return ""
}

func (h r8DesugarHierarchy) validMethodTypeArguments(method r8MethodSignature) bool {
	for _, bounds := range method.formals.bounds {
		for _, bound := range bounds {
			if !h.validTypeArguments(bound) {
				return false
			}
		}
	}
	for _, types := range [][]*r8SignatureType{method.parameters, method.throws} {
		for _, t := range types {
			if !h.validTypeArguments(t) {
				return false
			}
		}
	}
	return h.validTypeArguments(method.result)
}

// Check arity where the declaration is available. An external dependency
// may occur in a forwarded method's signature without an input class.
func (h r8DesugarHierarchy) validTypeArguments(t *r8SignatureType) bool {
	if t.component != nil && !h.validTypeArguments(t.component) {
		return false
	}
	var name string
	for i, segment := range t.segments {
		if i != 0 {
			name += "$"
		}
		name += segment
		args := t.arguments[i]
		if len(args) == 0 {
			continue
		}
		descriptor := "L" + name + ";"
		if class := h.classes[descriptor]; class != nil {
			signature, ok := h.classSignature(class)
			if !ok || len(signature.formals.names) != len(args) {
				return false
			}
		} else if sam, ok := r8PlatformFunctionalInterfaces[descriptor]; ok {
			if len(sam.variables) != len(args) {
				return false
			}
		} else if arity, ok := r8StandardTypeArity[descriptor]; ok && arity != len(args) {
			return false
		}
		for _, arg := range args {
			if !h.validTypeArguments(arg) {
				return false
			}
		}
	}
	return true
}

var r8StandardTypeArity = map[string]int{
	"Ljava/lang/Object;":            0,
	"Ljava/lang/String;":            0,
	"Ljava/lang/Number;":            0,
	"Ljava/lang/Integer;":           0,
	"Ljava/lang/Iterable;":          1,
	"Ljava/lang/Class;":             1,
	"Ljava/util/Collection;":        1,
	"Ljava/util/Iterator;":          1,
	"Ljava/util/List;":              1,
	"Ljava/util/ArrayList;":         1,
	"Ljava/util/Set;":               1,
	"Ljava/util/HashSet;":           1,
	"Ljava/util/Map;":               2,
	"Ljava/util/HashMap;":           2,
	"Ljava/util/Map$Entry;":         2,
	"Ljava/util/Optional;":          1,
	"Ljava/util/concurrent/Future;": 1,
	"Ljava/util/stream/Stream;":     1,
	"Landroid/util/Pair;":           2,
	"Landroid/util/SparseArray;":    1,
}

func r8HasSAMBridge(file *model.File, class *model.Class, name string, sam model.Proto) bool {
	for _, method := range class.VirtualMethods {
		if method.Method.Name == name && method.AccessFlags&r8DexBridge != 0 && method.Code != nil {
			if proto, ok := r8Proto(file, method.Method); ok && protoSignature(proto) == protoSignature(sam) {
				return true
			}
		}
	}
	return false
}

type r8SAM struct {
	name      string
	proto     model.Proto
	signature r8MethodSignature
}

type r8InterfaceMethods struct {
	formals  r8SignatureFormals
	abstract map[string]r8SAM
}

func (h r8DesugarHierarchy) abstractInterfaceMethods(descriptor string, cache map[string]r8InterfaceMethods, active map[string]bool) (r8InterfaceMethods, bool) {
	if known, ok := cache[descriptor]; ok {
		return known, true
	}
	var methods r8InterfaceMethods
	iface := h.classes[descriptor]
	if iface == nil {
		name, formals, signature, proto, ok := r8PlatformSAM(descriptor)
		if ok {
			methods.formals = formals
			methods.abstract = map[string]r8SAM{name + protoSignature(proto): {name, proto, signature}}
		}
		return methods, ok || descriptor == "Ljava/io/Serializable;" || descriptor == "Ljava/lang/Cloneable;"
	}
	if iface.AccessFlags&r8DexInterface == 0 || active[descriptor] || len(active) >= 32 {
		return methods, false
	}
	signature, ok := h.classSignature(iface)
	if !ok {
		return methods, false
	}
	active[descriptor] = true
	defer delete(active, descriptor)
	methods.formals = signature.formals
	methods.abstract = make(map[string]r8SAM)
	conflicts := make(map[string]bool)
	for _, super := range signature.interfaces {
		parent, ok := h.abstractInterfaceMethods(super.erasure(nil, 0), cache, active)
		if !ok {
			return methods, false
		}
		bindings := r8InterfaceTypeBindings(super, parent.formals)
		if bindings == nil {
			return methods, false
		}
		for key, method := range parent.abstract {
			member, ok := method.substitute(bindings)
			if !ok {
				return methods, false
			}
			if prior, exists := methods.abstract[key]; exists && !prior.sameTypes(member) {
				conflicts[key] = true
			}
			methods.abstract[key] = member
		}
	}
	file := h.files[iface]
	for i := range iface.VirtualMethods {
		method := &iface.VirtualMethods[i]
		if method.AccessFlags&(r8DexPrivate|r8DexStatic|r8DexBridge) != 0 {
			continue
		}
		proto, ok := r8Proto(file, method.Method)
		if !ok {
			return methods, false
		}
		key := method.Method.Name + protoSignature(proto)
		switch key {
		case "equals(Ljava/lang/Object;)Z", "hashCode()I", "toString()Ljava/lang/String;":
			continue
		}
		delete(conflicts, key)
		if method.AccessFlags&r8DexAbstract == 0 {
			delete(methods.abstract, key)
			continue
		}
		text, exists := r8MemberSignature(file, iface, method)
		if !exists {
			text = protoSignature(proto)
		}
		parsed, ok := parseR8MethodSignature(text, proto, methods.formals)
		if !ok {
			return methods, false
		}
		methods.abstract[key] = r8SAM{method.Method.Name, proto, parsed}
	}
	if len(conflicts) != 0 {
		return methods, false
	}
	cache[descriptor] = methods
	return methods, true
}

func r8InterfaceTypeBindings(iface *r8SignatureType, formals r8SignatureFormals) map[string]*r8SignatureType {
	args := iface.arguments[len(iface.arguments)-1]
	if len(args) != 0 && len(args) != len(formals.names) {
		return nil
	}
	bindings := make(map[string]*r8SignatureType, len(formals.names))
	for i, name := range formals.names {
		if len(args) != 0 {
			if !args[i].isReference() {
				return nil
			}
			bindings[name] = args[i]
			continue
		}
		variable := r8SignatureType{kind: 'T', name: name}
		bindings[name] = r8DescriptorType(variable.erasure(formals.bounds, 0))
	}
	return bindings
}

func (m r8SAM) substitute(bindings map[string]*r8SignatureType) (r8SAM, bool) {
	if len(bindings) == 0 || len(m.signature.formals.names) != 0 {
		return m, true
	}
	params := make([]*r8SignatureType, len(m.signature.parameters))
	for i, param := range m.signature.parameters {
		params[i] = param.substitute(bindings, 0)
		if params[i] == nil {
			return m, false
		}
	}
	m.signature.parameters = params
	m.signature.result = m.signature.result.substitute(bindings, 0)
	return m, m.signature.result != nil
}

func (m r8SAM) sameTypes(other r8SAM) bool {
	if m.signature.formals.text != other.signature.formals.text || m.signature.result.text != other.signature.result.text {
		return false
	}
	for i, param := range m.signature.parameters {
		if param.text != other.signature.parameters[i].text {
			return false
		}
	}
	return true
}

var r8PlatformFunctionalInterfaces = map[string]struct {
	name, variables, parameters, result string
}{
	"Ljava/lang/Comparable;":                  {"compareTo", "T", "TT;", "I"},
	"Ljava/util/Comparator;":                  {"compare", "T", "TT;TT;", "I"},
	"Ljava/util/concurrent/Callable;":         {"call", "V", "", "TV;"},
	"Ljava/util/function/BiConsumer;":         {"accept", "TU", "TT;TU;", "V"},
	"Ljava/util/function/BiFunction;":         {"apply", "TUR", "TT;TU;", "TR;"},
	"Ljava/util/function/BinaryOperator;":     {"apply", "T", "TT;TT;", "TT;"},
	"Ljava/util/function/BiPredicate;":        {"test", "TU", "TT;TU;", "Z"},
	"Ljava/util/function/Consumer;":           {"accept", "T", "TT;", "V"},
	"Ljava/util/function/DoubleFunction;":     {"apply", "R", "D", "TR;"},
	"Ljava/util/function/Function;":           {"apply", "TR", "TT;", "TR;"},
	"Ljava/util/function/IntFunction;":        {"apply", "R", "I", "TR;"},
	"Ljava/util/function/LongFunction;":       {"apply", "R", "J", "TR;"},
	"Ljava/util/function/ObjDoubleConsumer;":  {"accept", "T", "TT;D", "V"},
	"Ljava/util/function/ObjIntConsumer;":     {"accept", "T", "TT;I", "V"},
	"Ljava/util/function/ObjLongConsumer;":    {"accept", "T", "TT;J", "V"},
	"Ljava/util/function/Predicate;":          {"test", "T", "TT;", "Z"},
	"Ljava/util/function/Supplier;":           {"get", "T", "", "TT;"},
	"Ljava/util/function/ToDoubleBiFunction;": {"applyAsDouble", "TU", "TT;TU;", "D"},
	"Ljava/util/function/ToDoubleFunction;":   {"applyAsDouble", "T", "TT;", "D"},
	"Ljava/util/function/ToIntBiFunction;":    {"applyAsInt", "TU", "TT;TU;", "I"},
	"Ljava/util/function/ToIntFunction;":      {"applyAsInt", "T", "TT;", "I"},
	"Ljava/util/function/ToLongBiFunction;":   {"applyAsLong", "TU", "TT;TU;", "J"},
	"Ljava/util/function/ToLongFunction;":     {"applyAsLong", "T", "TT;", "J"},
	"Ljava/util/function/UnaryOperator;":      {"apply", "T", "TT;", "TT;"},
}

func r8PlatformSAM(descriptor string) (string, r8SignatureFormals, r8MethodSignature, model.Proto, bool) {
	sam, ok := r8PlatformFunctionalInterfaces[descriptor]
	var proto model.Proto
	var signature r8MethodSignature
	if !ok {
		return "", r8SignatureFormals{}, signature, proto, false
	}
	formals := r8SignatureFormals{names: strings.Split(sam.variables, ""), bounds: make(map[string][]*r8SignatureType)}
	for _, name := range formals.names {
		formals.bounds[name] = nil
	}
	p := r8SignatureParser{text: sam.parameters}
	for p.at < len(p.text) {
		param := p.readType(0)
		signature.parameters = append(signature.parameters, param)
		proto.Parameters = append(proto.Parameters, param.erasure(formals.bounds, 0))
	}
	p = r8SignatureParser{text: sam.result}
	signature.result = p.readType(0)
	proto.ReturnType = signature.result.erasure(formals.bounds, 0)
	return sam.name, formals, signature, proto, true
}

type r8ForwardingEvidence struct {
	cast     *r8SignatureType
	target   *r8SignatureType
	declared *r8SignatureType
}

func (e r8ForwardingEvidence) unify(pattern *r8SignatureType, erased string, bindings map[string]string) bool {
	preferred := e.target
	if e.declared != nil && e.declared.text != erased && (preferred == nil || preferred.erasure(nil, 0) != e.declared.text) {
		return unifyR8SignatureType(pattern, e.declared, bindings)
	}
	if e.cast != nil && (preferred == nil || preferred.erasure(nil, 0) != e.cast.erasure(nil, 0)) {
		preferred = e.cast
	}
	if preferred == nil {
		preferred = e.declared
	}
	return unifyR8SignatureType(pattern, preferred, bindings)
}

func unifyR8SignatureType(pattern, candidate *r8SignatureType, bindings map[string]string) bool {
	if candidate == nil {
		return true
	}
	if pattern.kind == 'T' {
		if !candidate.isReference() || !candidate.variablesIn(nil) {
			return true
		}
		current, exists := bindings[pattern.name]
		if !exists {
			return true
		}
		if current != "" && current != candidate.text {
			return false
		}
		bindings[pattern.name] = candidate.text
		return true
	}
	if pattern.kind != candidate.kind || pattern.name != candidate.name {
		return true
	}
	if pattern.component != nil {
		return unifyR8SignatureType(pattern.component, candidate.component, bindings)
	}
	if len(pattern.arguments) == len(candidate.arguments) {
		for i, arguments := range pattern.arguments {
			actuals := candidate.arguments[i]
			if len(arguments) == len(actuals) {
				for j, argument := range arguments {
					if !unifyR8SignatureType(argument, actuals[j], bindings) {
						return false
					}
				}
			}
		}
	}
	return true
}

func specializeR8Target(method r8MethodSignature, arguments []*r8SignatureType) r8MethodSignature {
	if len(method.formals.names) == 0 {
		return method
	}
	inferred := make(map[string]string, len(method.formals.names))
	for _, formal := range method.formals.names {
		inferred[formal] = ""
	}
	for i, argument := range arguments {
		if !unifyR8SignatureType(method.parameters[i], argument, inferred) {
			return method
		}
	}
	bindings := make(map[string]*r8SignatureType)
	for formal, text := range inferred {
		if text != "" {
			p := r8SignatureParser{text: text}
			bindings[formal] = p.readType(0)
		}
	}
	if len(bindings) == 0 {
		return method
	}
	specialized := method
	specialized.parameters = make([]*r8SignatureType, len(method.parameters))
	for i, param := range method.parameters {
		specialized.parameters[i] = param.substitute(bindings, 0)
		if specialized.parameters[i] == nil {
			return method
		}
	}
	specialized.result = method.result.substitute(bindings, 0)
	if specialized.result == nil {
		return method
	}
	return specialized
}

// forwardingTypes tracks original parameter registers, including aliases,
// and only takes result evidence from an invoke whose result is returned.
func (h r8DesugarHierarchy) forwardingTypes(file *model.File, method *model.EncodedMethod, proto model.Proto) ([]r8ForwardingEvidence, r8ForwardingEvidence, bool) {
	code := method.Code
	var result r8ForwardingEvidence
	if code.RegistersSize < code.InsSize || len(code.Tries) != 0 {
		return nil, result, false
	}
	instructions, err := ir.Decode(code, ir.Context{Entry: file.Entry, Class: method.Method.Class, Method: method.Method.Name})
	if err != nil {
		return nil, result, false
	}
	arguments := make([]r8ForwardingEvidence, len(proto.Parameters))
	origins := make(map[uint16]int)
	results := make(map[uint16]r8ForwardingEvidence)
	allocations := make(map[uint16]*r8SignatureType)
	reg := int(code.RegistersSize-code.InsSize) + 1 // skip this
	for i, desc := range proto.Parameters {
		kind, err := ir.DescriptorCategory(desc)
		if err != nil || reg >= int(code.RegistersSize) {
			return nil, result, false
		}
		origins[uint16(reg)] = i + 1
		arguments[i].declared = r8DescriptorType(desc)
		reg += kind.Words()
	}
	if reg != int(code.RegistersSize) {
		return nil, result, false
	}
	setTarget := func(reg uint16, candidate *r8SignatureType) {
		if original := origins[reg]; original != 0 && candidate != nil {
			argument := &arguments[original-1]
			if argument.target == nil || argument.target.text == r8ObjectDescriptor {
				argument.target = candidate
			}
		}
	}
	var pending *r8SignatureType
	invoked := false
	for i, instruction := range instructions {
		regs := instruction.Regs
		opcode := instruction.Opcode
		if opcode < 0x0a || opcode > 0x0c {
			pending = nil
		}
		switch {
		case opcode == 0x00:
		case opcode >= 0x01 && opcode <= 0x09:
			origins[regs[0]] = origins[regs[1]]
			if value, ok := results[regs[1]]; ok {
				results[regs[0]] = value
			} else {
				delete(results, regs[0])
			}
			if allocation := allocations[regs[1]]; allocation != nil {
				allocations[regs[0]] = allocation
			} else {
				delete(allocations, regs[0])
			}
		case opcode == 0x1f:
			if uint64(instruction.Index) >= uint64(len(file.Types)) {
				return nil, result, false
			}
			cast := r8DescriptorType(file.Types[instruction.Index].Descriptor)
			if !cast.isReference() {
				return nil, result, false
			}
			if origin := origins[regs[0]]; origin != 0 {
				arguments[origin-1].cast = cast
			}
			if value, ok := results[regs[0]]; ok {
				value.cast = cast
				results[regs[0]] = value
			}
		case opcode == 0x22:
			if uint64(instruction.Index) >= uint64(len(file.Types)) {
				return nil, result, false
			}
			t := r8DescriptorType(file.Types[instruction.Index].Descriptor)
			if t == nil || t.kind != 'L' {
				return nil, result, false
			}
			delete(origins, regs[0])
			delete(results, regs[0])
			allocations[regs[0]] = t
		case opcode >= 0x6e && opcode <= 0x72 || opcode >= 0x74 && opcode <= 0x78:
			if uint64(instruction.Index) >= uint64(len(file.Methods)) {
				return nil, result, false
			}
			callee := file.Methods[instruction.Index]
			calleeProto, ok := r8Proto(file, callee)
			if !ok {
				return nil, result, false
			}
			pos := 0
			var constructed *r8SignatureType
			if opcode != 0x71 && opcode != 0x77 {
				if len(regs) == 0 {
					return nil, result, false
				}
				if callee.Name == "<init>" {
					constructed = allocations[regs[0]]
					if (opcode != 0x70 && opcode != 0x76) || constructed == nil || constructed.text != callee.Class || calleeProto.ReturnType != "V" {
						return nil, result, false
					}
				} else {
					setTarget(regs[0], r8DescriptorType(callee.Class))
				}
				pos++
			}
			target := h.forwardedMethodSignature(callee, calleeProto)
			var passed []uint16
			for _, param := range calleeProto.Parameters {
				kind, err := ir.DescriptorCategory(param)
				if err != nil || pos >= len(regs) {
					return nil, result, false
				}
				passed = append(passed, regs[pos])
				pos += kind.Words()
			}
			if pos != len(regs) {
				return nil, result, false
			}
			if len(target.formals.names) != 0 {
				actuals := make([]*r8SignatureType, len(passed))
				for i, reg := range passed {
					previous := results[reg]
					if origin := origins[reg]; origin != 0 {
						previous = arguments[origin-1]
					}
					if previous.cast != nil {
						actuals[i] = previous.cast
					} else if previous.target != nil {
						actuals[i] = previous.target
					} else if previous.declared != nil && previous.declared.text != r8ObjectDescriptor {
						actuals[i] = previous.declared
					}
				}
				target = specializeR8Target(target, actuals)
			}
			for j, register := range passed {
				t := r8DescriptorType(calleeProto.Parameters[j])
				if target.parameters != nil {
					t = target.parameters[j]
				}
				setTarget(register, t)
			}
			if constructed != nil {
				for register, allocation := range allocations {
					if allocation == constructed {
						results[register] = r8ForwardingEvidence{target: constructed}
						delete(allocations, register)
					}
				}
			}
			invoked = true
			pending = target.result
			if pending == nil {
				pending = r8DescriptorType(calleeProto.ReturnType)
			}
		case opcode >= 0x0a && opcode <= 0x0c:
			if pending == nil || pending.kind == 'V' {
				return nil, result, false
			}
			delete(origins, regs[0])
			delete(allocations, regs[0])
			results[regs[0]] = r8ForwardingEvidence{target: pending}
			pending = nil
		case opcode >= 0x0e && opcode <= 0x11:
			if !invoked || i != len(instructions)-1 {
				return nil, result, false
			}
			if opcode == 0x0e {
				return arguments, result, proto.ReturnType == "V"
			}
			result, ok := results[regs[0]]
			result.declared = r8DescriptorType(proto.ReturnType)
			return arguments, result, ok
		case opcode >= 0x12 && opcode <= 0x1c || opcode >= 0x52 && opcode <= 0x58 || opcode >= 0x60 && opcode <= 0x66:
			// Constants and captured fields can supply extra arguments.
			delete(origins, regs[0])
			delete(results, regs[0])
			delete(allocations, regs[0])
		default:
			return nil, result, false
		}
	}
	return nil, result, false
}

func (h r8DesugarHierarchy) forwardedMethodSignature(callee model.MethodID, proto model.Proto) r8MethodSignature {
	class := h.classes[callee.Class]
	if class == nil {
		return r8MethodSignature{}
	}
	file := h.files[class]
	for _, methods := range [][]model.EncodedMethod{class.DirectMethods, class.VirtualMethods} {
		for i := range methods {
			method := &methods[i]
			if method.Method.Name != callee.Name {
				continue
			}
			declared, ok := r8Proto(file, method.Method)
			if !ok || protoSignature(declared) != protoSignature(proto) {
				continue
			}
			text, exists := r8MemberSignature(file, class, method)
			if !exists {
				return r8MethodSignature{}
			}
			signature, ok := h.classSignature(class)
			if ok {
				if signature, ok := parseR8MethodSignature(text, proto, signature.formals); ok {
					return signature
				}
			}
			return r8MethodSignature{}
		}
	}
	return r8MethodSignature{}
}
