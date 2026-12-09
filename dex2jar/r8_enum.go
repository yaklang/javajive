package dex2jar

import (
	"fmt"

	"github.com/yaklang/javajive/dex2jar/ir"
	"github.com/yaklang/javajive/dex2jar/model"
)

const (
	r8EnumDexPrivateStaticFinalSynth = uint32(0x101a)
	r8EnumDexVarargs                 = uint32(0x0080)
)

// normalizeR8EnumDeclarations restores private enum constructors and backing arrays when the
// class and reference inventory prove those flags are safe to restore.
func normalizeR8EnumDeclarations(app *model.Application, hierarchy map[string]*model.Class) []ConversionDiagnostic {
	if app == nil {
		return nil
	}
	type enumTarget struct {
		file *model.File
		cls  *model.Class
	}
	// A direct subclass of java.lang.Enum is an enum declaration under JLS 8.1.4 and 8.9. A
	// classfile optimizer may clear ACC_ENUM while rewriting its members.
	var diags []ConversionDiagnostic
	for _, f := range app.Files {
		if f == nil {
			continue
		}
		for ci := range f.Classes {
			cls := &f.Classes[ci]
			if cls.Superclass != "Ljava/lang/Enum;" || cls.AccessFlags&r8DexEnum != 0 || cls.AccessFlags&(0x0200|0x2000) != 0 {
				continue
			}
			cls.AccessFlags |= r8DexEnum
			diags = append(diags, ConversionDiagnostic{
				Entry:    f.Entry,
				Class:    cls.Descriptor,
				Category: "recovery",
				Action:   "restore_enum_flag",
				Feature:  "r8-enum-normalization",
				Code:     "r8.enum_flag_restored",
				Kind:     "recovery",
				Scope:    "class",
				Stage:    "recover",
				Severity: "warning",
				Offset:   -1,
				Message:  fmt.Sprintf("restored ACC_ENUM on %s, whose direct superclass is java.lang.Enum", cls.Descriptor),
			})
		}
	}
	candidates := make(map[string]enumTarget)
	for _, f := range app.Files {
		if f == nil {
			continue
		}
		for ci := range f.Classes {
			cls := &f.Classes[ci]
			if cls.AccessFlags&r8DexEnum == 0 || cls.Superclass != "Ljava/lang/Enum;" {
				continue
			}
			candidates[cls.Descriptor] = enumTarget{file: f, cls: cls}
		}
	}
	if len(candidates) == 0 {
		return diags
	}

	hasSubclass := make(map[string]bool)
	for _, cls := range hierarchy {
		if cls != nil && cls.Superclass != "" {
			hasSubclass[cls.Superclass] = true
		}
	}

	externalFieldRef := make(map[string]bool)
	valuesReadsField := make(map[string]bool)
	externalCtorRef := make(map[string]bool)
	type enumBody struct{ enum, body string }
	constantBodies := make(map[enumBody]bool)

	scanMethods := func(f *model.File, cls *model.Class, methods []model.EncodedMethod) {
		_, isCandidate := candidates[cls.Descriptor]
		for mi := range methods {
			m := &methods[mi]
			if m.Code == nil {
				continue
			}
			isOwnValues := false
			if isCandidate && m.Method.Name == "values" && int(m.Method.ProtoIndex) < len(f.Protos) {
				p := f.Protos[m.Method.ProtoIndex]
				if len(p.Parameters) == 0 && p.ReturnType == "["+cls.Descriptor {
					isOwnValues = true
				}
			}
			isEnumClinit := isCandidate && m.Method.Name == "<clinit>"
			var pendingBodies []enumBody
			var pendingExtFields []string
			var pendingValReads []string
			var pendingExtCtors []string
			err := ir.ScanOpcodeIndices(m.Code, ir.Context{Entry: f.Entry, Class: cls.Descriptor, Method: m.Method.Name}, func(_ uint32, op byte, insIndex uint32) bool {
				switch {
				case op == 0x22 && isEnumClinit:
					if int(insIndex) < len(f.Types) {
						body := f.Types[insIndex].Descriptor
						// Only the declaring enum's initializer supplies evidence
						// for a constant-specific body.
						pendingBodies = append(pendingBodies, enumBody{cls.Descriptor, body})
					}
				case op >= 0x60 && op <= 0x6d:
					if int(insIndex) >= len(f.Fields) {
						return true
					}
					fld := f.Fields[insIndex]
					if _, tracked := candidates[fld.Class]; !tracked {
						return true
					}
					key := fld.Class + "\x00" + fld.Name
					if fld.Class != cls.Descriptor {
						pendingExtFields = append(pendingExtFields, key)
					} else if isOwnValues && op <= 0x66 {
						pendingValReads = append(pendingValReads, key)
					}
				case (op >= 0x6e && op <= 0x72) || (op >= 0x74 && op <= 0x78):
					if int(insIndex) >= len(f.Methods) {
						return true
					}
					callee := f.Methods[insIndex]
					if callee.Name != "<init>" {
						return true
					}
					if _, tracked := candidates[callee.Class]; tracked && callee.Class != cls.Descriptor {
						pendingExtCtors = append(pendingExtCtors, callee.Class)
					}
				}
				return true
			})
			if err != nil {
				continue
			}
			for _, b := range pendingBodies {
				constantBodies[b] = true
			}
			for _, k := range pendingExtFields {
				externalFieldRef[k] = true
			}
			for _, k := range pendingValReads {
				valuesReadsField[k] = true
			}
			for _, k := range pendingExtCtors {
				externalCtorRef[k] = true
			}
		}
	}

	for _, f := range app.Files {
		if f == nil {
			continue
		}
		for ci := range f.Classes {
			cls := &f.Classes[ci]
			scanMethods(f, cls, cls.DirectMethods)
			scanMethods(f, cls, cls.VirtualMethods)
		}
	}

	for _, f := range app.Files {
		if f == nil {
			continue
		}
		for ci := range f.Classes {
			cls := &f.Classes[ci]
			if constantBodies[enumBody{cls.Superclass, cls.Descriptor}] &&
				cls.AccessFlags&r8DexFinal != 0 && cls.AccessFlags&r8DexEnum == 0 {
				cls.AccessFlags |= r8DexEnum
				diags = append(diags, ConversionDiagnostic{
					Entry: f.Entry, Class: cls.Descriptor, Category: "recovery",
					Action: "restore_enum_flag", Feature: "r8-enum-normalization",
					Code: "r8.enum_flag_restored", Kind: "recovery", Scope: "class",
					Stage: "recover", Severity: "warning", Offset: -1,
					Message: fmt.Sprintf("restored ACC_ENUM on constant-specific subclass of %s", cls.Superclass),
				})
			}
			if cls.AccessFlags&r8DexEnum == 0 || cls.Superclass != "Ljava/lang/Enum;" {
				continue
			}

			// 1. Normalize widened $VALUES backing array when provably internal-only.
			arrType := "[" + cls.Descriptor
			annotated := make(map[uint32]bool, len(cls.FieldAnnotations))
			for _, fa := range cls.FieldAnnotations {
				annotated[fa.FieldIndex] = true
			}
			backingCount := 0
			backingIdx := -1
			for fi := range cls.StaticFields {
				sf := &cls.StaticFields[fi]
				if sf.Field.Class != cls.Descriptor || sf.Field.Type != arrType {
					continue
				}
				if (sf.AccessFlags & (r8DexStatic | r8DexFinal)) != (r8DexStatic | r8DexFinal) {
					continue
				}
				if annotated[sf.FieldIndex] {
					continue
				}
				backingCount++
				backingIdx = fi
			}
			if backingCount == 1 && backingIdx >= 0 {
				sf := &cls.StaticFields[backingIdx]
				switch uint16(sf.AccessFlags & 0xffff) {
				case 0x1019, 0x0019, 0x001a:
					key := cls.Descriptor + "\x00" + sf.Field.Name
					if !externalFieldRef[key] && valuesReadsField[key] {
						sf.AccessFlags = r8EnumDexPrivateStaticFinalSynth
						diags = append(diags, ConversionDiagnostic{
							Entry:      f.Entry,
							Class:      cls.Descriptor,
							Method:     sf.Field.Name,
							Descriptor: sf.Field.Type,
							Category:   "recovery",
							Action:     "normalize_enum_backing",
							Feature:    "r8-enum-normalization",
							Code:       "r8.enum_backing_normalized",
							Kind:       "recovery",
							Scope:      "field",
							Stage:      "recover",
							Severity:   "warning",
							Offset:     -1,
							Message:    fmt.Sprintf("restored private synthetic flags on widened enum backing array %s", sf.Field.Name),
						})
					}
				}
			}

			// 2. Normalize widened/synthetic <init> on final enums with zero external refs.
			if cls.AccessFlags&r8DexFinal != 0 && !hasSubclass[cls.Descriptor] && !externalCtorRef[cls.Descriptor] {
				for mi := range cls.DirectMethods {
					m := &cls.DirectMethods[mi]
					if m.Method.Name != "<init>" || int(m.Method.ProtoIndex) >= len(f.Protos) {
						continue
					}
					p := f.Protos[m.Method.ProtoIndex]
					if p.ReturnType != "V" || len(p.Parameters) < 2 || p.Parameters[0] != "Ljava/lang/String;" || p.Parameters[1] != "I" {
						continue
					}
					switch uint16(m.AccessFlags & 0xffff) {
					case 0x0001, 0x1001, 0x0081, 0x1081, 0x1002, 0x1082:
						m.AccessFlags = r8DexPrivate | r8DexConstructor | (m.AccessFlags & r8EnumDexVarargs)
						diags = append(diags, ConversionDiagnostic{
							Entry:      f.Entry,
							Class:      cls.Descriptor,
							Method:     "<init>",
							Descriptor: protoSignature(p),
							Category:   "recovery",
							Action:     "normalize_enum_ctor",
							Feature:    "r8-enum-normalization",
							Code:       "r8.enum_ctor_normalized",
							Kind:       "recovery",
							Scope:      "method",
							Stage:      "recover",
							Severity:   "warning",
							Offset:     -1,
							Message:    fmt.Sprintf("restored private flags on enum constructor %s.<init>%s", cls.Descriptor, protoSignature(p)),
						})
					}
				}
			}
		}
	}
	return diags
}
