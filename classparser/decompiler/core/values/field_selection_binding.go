package values

import (
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/fieldbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// A store target must never acquire a GETFIELD/boolean-value witness. Its
// separate immutable anchor only identifies the physical field selection.
func (f *RefMember) MarkOriginalFieldWrite(member *JavaClassMember, pc int) {
	if f != nil && f.originalFieldWrite == nil && f.originalFieldRead == nil && member != nil && f.Member == member.Member {
		f.originalFieldWrite = originalRead(member, pc)
		f.OriginPC, f.HasOriginPC = pc, true
	}
}
func (f *RefMember) sourceFieldReceiver(ctx *class_context.ClassContext) JavaValue {
	if f == nil || ctx == nil || ctx.OriginalFieldDeclarations == nil || ctx.InvocationMetadata == nil || isNilJavaValue(f.Object) || !f.HasOriginPC || f.OriginPC < 0 || f.OriginPC > 65535 || class_context.SafeIdentifier(f.Member) != f.Member {
		return nil
	}
	w := f.originalFieldRead
	if w == nil {
		w = f.originalFieldWrite
	}
	if w == nil || w.pc != f.OriginPC || w.name != f.Member {
		return nil
	}
	receiver, known := types.RawClassFQN(f.Object.Type())
	if !known {
		return nil
	}
	receiver = strings.ReplaceAll(receiver, ".", "/")
	owner := strings.ReplaceAll(w.owner, ".", "/")
	caller := strings.ReplaceAll(ctx.ClassName, ".", "/")
	if receiver == owner {
		return nil
	}
	widen := func(a, b string) bool { return callbinding.Assignable("L"+a+";", "L"+b+";", ctx.InvocationMetadata) }
	isDirectThis := false
	if ref, ok := UnpackSoltValue(f.Object).(*JavaRef); ok && ref != nil && ref.IsThis && ref.CustomValue == nil && ref.StackVar == nil && receiver == caller && f.Object.String(ctx) == "this" {
		isDirectThis = true
	}
	if isDirectThis && fieldbinding.SuperSelection(ctx.OriginalFieldDeclarations, widen, caller, owner, w.name, w.descriptor, ctx.Work) {
		if callerDecl, ok := ctx.OriginalFieldDeclarations(caller); ok && callerDecl.Super != "" {
			superType := types.NewJavaClass(strings.ReplaceAll(callerDecl.Super, "/", "."))
			inner := f.Object
			return NewCustomValue(
				func(*class_context.ClassContext) string { return "super" },
				func() types.JavaType { return superType },
				func(oldId, newId *utils.VariableId) { inner.ReplaceVar(oldId, newId) },
			)
		}
	}
	cast, known := fieldbinding.Selection(ctx.OriginalFieldDeclarations, widen, receiver, owner, w.name, w.descriptor, caller, ctx.Work)
	if (!known || cast == "") && ctx.RetainUnprovedSource && isDirectThis && owner != caller {
		if callerDecl, ok := ctx.OriginalFieldDeclarations(caller); ok && callerDecl.Name == caller && callerDecl.Complete && callerDecl.Super != "" {
			callerHidesField := false
			for _, fld := range callerDecl.Fields {
				if fld.Name == w.name {
					callerHidesField = true
					break
				}
			}
			if callerHidesField && (owner == callerDecl.Super || widen(callerDecl.Super, owner)) {
				// Only apply retained external-superclass `super.<field>` recovery when
				// an ancestor field table was absent from the archive; a complete
				// hierarchy that rejected SuperSelection (e.g. private superclass field)
				// must not be overridden.
				if !fieldChainComplete(ctx.OriginalFieldDeclarations, callerDecl.Super) {
					superType := types.NewJavaClass(strings.ReplaceAll(callerDecl.Super, "/", "."))
					inner := f.Object
					return NewCustomValue(
						func(*class_context.ClassContext) string { return "super" },
						func() types.JavaType { return superType },
						func(oldId, newId *utils.VariableId) { inner.ReplaceVar(oldId, newId) },
					)
				}
			}
		}
	}
	if (!known || cast == "") && ctx.RetainUnprovedSource && receiver != owner && widen(receiver, owner) {
		sameClass := owner == caller
		crossPkgSameCallerPkg := internalPackage(owner) == internalPackage(caller) && internalPackage(receiver) != internalPackage(owner)
		if sameClass || crossPkgSameCallerPkg {
			// JLS 6.6.1 / 8.2: a private field declared in `owner` is not inherited by
			// a subclass `receiver`, and a package-private field declared in `owner` is
			// not inherited by a subclass `receiver` in a different package. Accessing
			// either from an authorized caller requires qualifying through `((Owner)(sub)).field`.
			if decl, ok := ctx.OriginalFieldDeclarations(owner); ok && decl.Name == owner {
				for _, fld := range decl.Fields {
					if fld.Name == w.name && fld.Descriptor == w.descriptor && fld.Access&8 == 0 {
						if (sameClass && fld.Access&2 != 0) || (crossPkgSameCallerPkg && fld.Access&7 == 0) {
							cast, known = owner, true
							break
						}
					}
				}
			}
		}
	}
	if !known || cast == "" || !strings.Contains(cast, "/") && ctx.IsTypeParam(cast) {
		return nil
	}
	return &CastExpression{Value: f.Object, TargetType: types.NewJavaClass(strings.ReplaceAll(cast, "/", ".")), Binding: true}
}

func fieldChainComplete(p fieldbinding.Provider, root string) bool {
	if p == nil {
		return false
	}
	queue := []string{root}
	seen := map[string]bool{}
	for len(queue) > 0 && len(seen) < 64 {
		cur := queue[0]
		queue = queue[1:]
		if cur == "" || seen[cur] {
			continue
		}
		seen[cur] = true
		decl, ok := p(cur)
		if !ok || decl.Name != cur || !decl.Complete {
			return false
		}
		if decl.Super != "" {
			queue = append(queue, decl.Super)
		}
		queue = append(queue, decl.Interfaces...)
	}
	return len(queue) == 0
}

func internalPackage(internalName string) string {
	if i := strings.LastIndexByte(internalName, '/'); i >= 0 {
		return internalName[:i]
	}
	return ""
}

// CanCastObjectReceiver reports whether widening this field receiver to java.lang.Object
// still renders a concrete owner cast ((Owner)(recv)).field via objectReceiverFieldCast.
func (f *RefMember) CanCastObjectReceiver(ctx *class_context.ClassContext) bool {
	if f == nil || !f.HasOriginPC || f.OriginPC < 0 || f.OriginPC > 65535 || class_context.SafeIdentifier(f.Member) != f.Member {
		return false
	}
	if isNilJavaValue(f.Object) {
		return false
	}
	w := f.originalFieldRead
	if w == nil {
		w = f.originalFieldWrite
	}
	if w == nil || w.pc != f.OriginPC || w.name != f.Member || w.owner == "" {
		return false
	}
	ref, ok := UnpackSoltValue(f.Object).(*JavaRef)
	if !ok || ref == nil || ref.IsThis || ref.IsParam || ref.CustomValue != nil || ref.StackVar != nil {
		return false
	}
	owner := strings.ReplaceAll(w.owner, "/", ".")
	if owner == "java.lang.Object" || strings.HasPrefix(owner, "[") {
		return false
	}
	if ctx != nil && !strings.Contains(owner, ".") && ctx.IsTypeParam(owner) {
		return false
	}
	return true
}

// objectReceiverFieldCast returns the ShortTypeName cast target when a
// GETFIELD or PUTFIELD accesses a member on a plain local variable whose
// static type is java.lang.Object and whose decoded fieldref owner is a
// distinct concrete reference class (mirroring objectReceiverInvokeCast).
func (f *RefMember) objectReceiverFieldCast(ctx *class_context.ClassContext) string {
	if f == nil || ctx == nil || !f.HasOriginPC || f.OriginPC < 0 || f.OriginPC > 65535 || class_context.SafeIdentifier(f.Member) != f.Member {
		return ""
	}
	if isNilJavaValue(f.Object) {
		return ""
	}
	w := f.originalFieldRead
	if w == nil {
		w = f.originalFieldWrite
	}
	if w == nil || w.pc != f.OriginPC || w.name != f.Member || w.owner == "" {
		return ""
	}
	ref, ok := UnpackSoltValue(f.Object).(*JavaRef)
	if !ok || ref == nil || ref.IsThis || ref.IsParam || ref.CustomValue != nil || ref.StackVar != nil {
		return ""
	}
	rt := ref.Type()
	if rt == nil {
		return ""
	}
	if jc, ok := rt.RawType().(*types.JavaClass); !ok || jc == nil || jc.Name != "java.lang.Object" {
		return ""
	}
	owner := strings.ReplaceAll(w.owner, "/", ".")
	if owner == "java.lang.Object" || strings.HasPrefix(owner, "[") {
		return ""
	}
	if !strings.Contains(owner, ".") && ctx.IsTypeParam(owner) {
		return ""
	}
	return ctx.ShortTypeName(owner)
}

// isCanonicalRecordAccessor reports whether this read-only GETFIELD accesses a
// private record component on a separately emitted final record class whose
// public accessor method is verified to perform the exact same GETFIELD.
func (f *RefMember) isCanonicalRecordAccessor(ctx *class_context.ClassContext) bool {
	if f == nil || ctx == nil || ctx.CanonicalRecordAccessor == nil ||
		f.originalFieldRead == nil || f.originalFieldWrite != nil ||
		!f.HasOriginPC || f.OriginPC < 0 || f.OriginPC > 65535 ||
		class_context.SafeIdentifier(f.Member) != f.Member {
		return false
	}
	w := f.originalFieldRead
	if w.pc != f.OriginPC || w.name != f.Member || w.owner == "" || w.descriptor == "" {
		return false
	}
	ownerInternal := strings.ReplaceAll(w.owner, ".", "/")
	callerInternal := strings.ReplaceAll(ctx.ClassName, ".", "/")
	if ownerInternal == callerInternal {
		return false
	}
	return ctx.CanonicalRecordAccessor(ownerInternal, w.name, w.descriptor)
}
