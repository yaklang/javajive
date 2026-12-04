package core_test

import (
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func requireLocal(t *testing.T, p *core.ActiveSSAPlan, pcs ...uint16) *values.JavaRef {
	t.Helper()
	first := p.LocalBindingAt(pcs[0])
	if first == nil || first.Id == nil {
		t.Fatalf("missing local at %d", pcs[0])
	}
	for _, pc := range pcs[1:] {
		if got := p.LocalBindingAt(pc); got == nil || got.Id != first.Id {
			t.Fatalf("local at %d does not match %d", pc, pcs[0])
		}
	}
	return first
}

func TestReferenceDestinationOwnership(t *testing.T) {
	code := []byte{core.OP_ALOAD_0, core.OP_ASTORE_1, core.OP_ALOAD_0, core.OP_ASTORE_2, core.OP_ALOAD_1, core.OP_POP, core.OP_ALOAD_2, core.OP_ARETURN}
	p := parseSourceLocals(t, code, "(Ljava/lang/String;)Ljava/lang/String;")
	param := requireLocal(t, p, 0, 2)
	a, b := requireLocal(t, p, 1, 4), requireLocal(t, p, 3, 6)
	if !param.IsParam || a.Id == b.Id || a.Id == param.Id || b.Id == param.Id {
		t.Fatal("copy collapsed independent destinations")
	}
	for _, r := range []*values.JavaRef{a, b} {
		if r.SolvedWebIdentity != r.Id || values.ReferenceTypeDescriptor(r.WebDeclType, nil) != "Ljava/lang/String;" {
			t.Fatal("lost canonical identity or type")
		}
	}
}

func TestSharedGenericDefinitionTypes(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		p := parseSourceLocals(t, []byte{core.OP_ILOAD_0, core.OP_IFEQ, 0, 8, core.OP_ALOAD_1, core.OP_ASTORE_3, core.OP_GOTO, 0, 5, core.OP_ALOAD_2, core.OP_ASTORE_3, core.OP_ALOAD_3, core.OP_ARETURN},
			"(ZLjava/util/Iterator;Ljava/util/Iterator;)Ljava/util/Iterator;", func(d *core.Decompiler) {
				generic := types.NewParameterizedType("java.util.Iterator", []types.JavaType{types.NewJavaClass("java.lang.String")})
				d.FunctionType.ParamTypes[1] = generic
				if !mixed {
					d.FunctionType.ParamTypes[2] = generic.Copy()
				}
			})
		r := requireLocal(t, p, 5, 10, 11)
		_, generic := types.AsParameterizedType(r.WebDeclType)
		if generic == mixed {
			t.Fatalf("mixed=%v declaration=%v", mixed, r.WebDeclType)
		}
	}
}

func TestParameterPhiJoinsGenericSignatureWithStores(t *testing.T) {
	for _, mixed := range []bool{true, false} {
		p := parseSourceLocals(t, []byte{core.OP_ILOAD_2, core.OP_IFEQ, 0, 5, core.OP_ALOAD_1, core.OP_ASTORE_0, core.OP_ALOAD_0, core.OP_ARETURN}, "(Ljava/util/List;Ljava/util/List;I)Ljava/util/List;", func(d *core.Decompiler) {
			a, b := "java.lang.String", "java.lang.String"
			if mixed {
				b = "java.lang.Integer"
			}
			d.FunctionType.ParamTypes[0] = types.NewParameterizedType("java.util.List", []types.JavaType{types.NewJavaClass(a)})
			d.FunctionType.ParamTypes[1] = types.NewParameterizedType("java.util.List", []types.JavaType{types.NewJavaClass(b)})
		})
		joined := requireLocal(t, p, 5, 6)
		_, generic := types.AsParameterizedType(joined.WebDeclType)
		if joined.IsParam || generic == mixed {
			t.Fatalf("mixed=%v declaration=%v", mixed, joined.WebDeclType)
		}
	}
}
