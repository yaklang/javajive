package javaclassparser

import (
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
	"strconv"
)

// Walk authoritative named-member edges, never dollar-delimited binary names.
// A static declaration starts a new instance/type-variable scope. The bound
// and cycle check apply equally to malformed archives and ordinary input.
func nativeMemberLexicalAncestors(enclosing *ClassObject, objects map[string]*ClassObject, work *workbudget.Budget, families ...*nativeMemberFamily) ([]*ClassObject, bool) {
	if enclosing == nil || len(families) > 1 {
		return nil, false
	}
	var out []*ClassObject
	seen := map[string]bool{}
	for node := enclosing; node != nil; {
		name := node.GetClassName()
		if len(out) >= 64 || seen[name] || !nativeProofWork(work, 1) || objects[name] != node {
			return nil, false
		}
		seen[name] = true
		out = append(out, node)
		owner, _, flags, member := originalMemberOwner(node)
		if !member {
			if len(families) == 1 && families[0] != nil && families[0].methodLocals[name] != nil {
				// A named method-local class has a lexical method edge, not a
				// named-member edge. Only the joint original declaration and
				// constructor packet license crossing it in this type query.
				owner, known := nativeMemberJointMethodLocalOwner(families[0], node, work)
				if !known || owner.declaration == nil || objects[owner.owner] != families[0].lexicalObjects[owner.owner] {
					return nil, false
				}
				if owner.declaration.AccessFlags&8 != 0 {
					return out, true
				}
				node = objects[owner.owner]
				continue
			}
			if parent, method, anonymous := originalAnonymousOwner(node); anonymous {
				original := objects[parent]
				static, known := nativeAnonymousOriginalContext(original, node, method, work)
				if !known {
					return nil, false
				}
				if static {
					return out, true
				}
				node = original
				continue
			}
			if !nativeMemberTopLevelEvidence(node, work) {
				return nil, false
			}
			return out, true
		}
		if flags&8 != 0 {
			return out, true
		}
		node = objects[owner]
		if node == nil {
			return nil, false
		}
	}
	return nil, false
}

func nativeMemberLexicalCaptureField(enclosing *ClassObject, objects map[string]*ClassObject, work *workbudget.Budget) (string, bool) {
	ancestors, ok := nativeMemberLexicalAncestors(enclosing, objects, work)
	if !ok {
		return "", false
	}
	depth := 0
	for _, node := range ancestors {
		_, _, flags, member := originalMemberOwner(node)
		if !member {
			parent, method, anonymous := originalAnonymousOwner(node)
			if !anonymous {
				break
			}
			static, known := nativeAnonymousOriginalContext(objects[parent], node, method, work)
			if !known {
				return "", false
			}
			if static {
				break
			}
		} else if flags&8 != 0 {
			break
		}
		depth++
	}
	return "this$" + strconv.Itoa(depth), true
}

func nativeMemberLexicalTypeScope(enclosing *ClassObject, objects map[string]*ClassObject, work *workbudget.Budget) (map[string]bool, bool) {
	ancestors, ok := nativeMemberLexicalAncestors(enclosing, objects, work)
	if !ok {
		return nil, false
	}
	scope := map[string]bool{}
	// Validate outer declarations before descendants. A nearer declaration
	// shadows an equally spelled outer formal; erased identities are retained
	// separately by the original ClassContext lexical signatures.
	for i := len(ancestors) - 1; i >= 0; i-- {
		obj := ancestors[i]
		if owner, method, anonymous := originalAnonymousOwner(obj); anonymous && method != "" {
			parent := objects[owner]
			if parent == nil || parent.GetClassName() != owner {
				return nil, false
			}
			matches := 0
			for _, declaration := range parent.Methods {
				if declaration == nil || !nativeProofWork(work, 1) {
					return nil, false
				}
				name, nk := sourceBridgeUTF8(parent, declaration.NameIndex)
				desc, dk := sourceBridgeUTF8(parent, declaration.DescriptorIndex)
				if !nk || !dk {
					return nil, false
				}
				if name+desc != method {
					continue
				}
				matches++
				if declaration.AccessFlags&8 != 0 {
					scope = map[string]bool{}
				}
				seenSignature := false
				for _, attr := range declaration.Attributes {
					if signature, ok := attr.(*SignatureAttribute); ok {
						if signature == nil || seenSignature {
							return nil, false
						}
						seenSignature = true
						raw, known := sourceBridgeUTF8(parent, signature.SignatureIndex)
						own, refs, valid := types.SignatureTypeVariableReferences(raw)
						if !known || !valid || !nativeProofWork(work, int64(len(raw))) {
							return nil, false
						}
						for _, formal := range own {
							scope[formal] = true
						}
						for _, formal := range refs {
							if !scope[formal] {
								return nil, false
							}
						}
					}
				}
			}
			if matches != 1 {
				return nil, false
			}
		}
		sig := ""
		found := false
		for _, a := range obj.Attributes {
			if s, ok := a.(*SignatureAttribute); ok {
				if found || s == nil {
					return nil, false
				}
				found = true
				var known bool
				sig, known = sourceBridgeUTF8(obj, s.SignatureIndex)
				if !known || !nativeProofWork(work, int64(len(sig))) {
					return nil, false
				}
			}
		}
		if !found {
			continue
		}
		own, refs, known := types.SignatureTypeVariableReferences(sig)
		if !known {
			return nil, false
		}
		for _, name := range own {
			scope[name] = true
		}
		for _, name := range refs {
			if !scope[name] {
				return nil, false
			}
		}
	}
	return scope, true
}

func (z *JarFS) nativeMemberOutermostNamedOwner(owner string, work *workbudget.Budget) (string, bool) {
	seen := map[string]bool{}
	for depth := 0; depth < 64; depth++ {
		if seen[owner] || !nativeProofWork(work, 1) {
			return "", false
		}
		seen[owner] = true
		if s := z.lookupSiblingOwnerSummary(owner); s != nil && (s.selfValid || (!s.hasEnclosing && s.topLevelValid)) {
			if p, err := z.boundJarReleaseSelection(); err == nil && !p.hasArchiveByteLimit() {
				if !nativeProofWork(work, 1) || p.work(1) != nil {
					return "", false
				}
				if s.selfValid {
					owner = s.selfOwner
					continue
				}
				if !nativeProofWork(work, s.attrCount) {
					return "", false
				}
				return owner, nativeProofWork(work, s.topLevelWork)
			}
		}
		obj, _, _, valid := z.loadCachedArchiveClass(owner, work)
		if !valid || obj == nil || obj.GetClassName() != owner {
			return "", false
		}
		next, _, _, member := z.originalMemberOwnerCached(obj)
		if !member {
			if enclosing, _, anonymous := originalAnonymousOwner(obj); anonymous {
				// This is discovery only. Suppression still requires the same
				// completed mixed-family source transaction at the top-level root.
				next = enclosing
			} else if localParent, localKnown := z.nativeMemberOriginalLocalParent(obj, work); localKnown {
				next = localParent
			} else {
				return owner, z.nativeMemberTopLevelEvidenceCached(obj, work)
			}
		}
		owner = next
	}
	return "", false
}

// An invalid/ambiguous self row must not be reinterpreted as evidence that a
// declaration is top level. Local and anonymous owners need their own complete
// lexical plan; missing ownership metadata does not start a new named forest.
func nativeMemberTopLevelEvidence(obj *ClassObject, work *workbudget.Budget) bool {
	if obj == nil {
		return false
	}
	for _, attr := range obj.Attributes {
		if !nativeProofWork(work, 1) {
			return false
		}
		if a, ok := attr.(*UnparsedAttribute); ok && a.Name == "EnclosingMethod" {
			return false
		}
		if table, ok := attr.(*InnerClassesAttribute); ok {
			if table == nil {
				return false
			}
			for _, row := range table.Classes {
				if row == nil || !nativeProofWork(work, 1) {
					return false
				}
				name, known := sourceBridgeClassName(obj, row.InnerClassInfoIndex)
				if !known || name == obj.GetClassName() {
					return false
				}
			}
		}
	}
	return true
}

func (z *JarFS) nativeMemberOriginalLocalParent(obj *ClassObject, work *workbudget.Budget) (string, bool) {
	if obj == nil {
		return "", false
	}
	for _, a := range obj.Attributes {
		if !nativeProofWork(work, 1) {
			return "", false
		}
		if e, ok := a.(*UnparsedAttribute); ok && e != nil && e.Name == "EnclosingMethod" && len(e.Info) == 4 {
			owner, ok := sourceBridgeClassName(obj, uint16(e.Info[0])<<8|uint16(e.Info[1]))
			if !ok {
				return "", false
			}
			parent, _, _, valid := z.loadCachedArchiveClass(owner, work)
			if !valid || parent == nil || parent.GetClassName() != owner {
				return "", false
			}
			local, ok := originalMethodLocalOwner(obj, parent, work)
			if !ok || local.owner != owner {
				return "", false
			}
			return owner, true
		}
	}
	return "", false
}
