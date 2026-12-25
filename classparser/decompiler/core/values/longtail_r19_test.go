package values

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/fieldbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLongtailR19StaticInheritedErasedTypeVarSkipsInterfaces(t *testing.T) {
	const desc = "(Ljava/lang/Number;)I"
	meta := map[string]callbinding.Class{
		"java/lang/Object": {Name: "java/lang/Object", Public: true, ParentsComplete: true, MembersComplete: true},
		"demo/Iface":       {Name: "demo/Iface", Public: true, IsInterface: true, Parents: []string{"java/lang/Object"}, ParentsComplete: true, MembersComplete: true},
		"demo/Base":        {Name: "demo/Base", Public: true, Parents: []string{"java/lang/Object"}, ParentsComplete: true, MembersComplete: true},
		"demo/Sub":         {Name: "demo/Sub", Public: true, Parents: []string{"demo/Base", "demo/Iface"}, ParentsComplete: true, MembersComplete: true},
		"demo/OnlyIface":   {Name: "demo/OnlyIface", Public: true, Parents: []string{"java/lang/Object", "demo/Iface"}, ParentsComplete: true, MembersComplete: true},
	}
	sigs := map[string]struct {
		cs string
		ms map[string]string
	}{
		"demo/Base":      {cs: "", ms: map[string]string{class_context.MethodDescKey("compute", desc): "<T:Ljava/lang/Number;>(TT;)I"}},
		"demo/Iface":     {cs: "", ms: map[string]string{class_context.MethodDescKey("compute", desc): "<T:Ljava/lang/Number;>(TT;)I"}},
		"demo/Sub":       {cs: "Ldemo/Base;Ldemo/Iface;", ms: map[string]string{}},
		"demo/OnlyIface": {cs: "Ljava/lang/Object;Ldemo/Iface;", ms: map[string]string{}},
	}
	ctx := &class_context.ClassContext{
		ClassName: "demo.Caller",
		InvocationMetadata: func(n string) (callbinding.Class, bool) {
			c, ok := meta[n]
			return c, ok
		},
		SiblingClassSig: func(n string) (string, map[string]string, bool) {
			s, ok := sigs[n]
			return s.cs, s.ms, ok
		},
	}
	mt, _ := types.ParseMethodDescriptor(desc)
	subCall := &FunctionCallExpression{
		ClassName: "demo.Sub", FunctionName: "compute", Descriptor: desc,
		FuncType: mt.FunctionType(), Kind: InvokeStatic, IsStatic: true,
	}
	if !subCall.calleeParamIsErasedTypeVar(0, ctx) {
		t.Fatal("static call on subclass must find superclass static generic method erased type var")
	}
	ifaceCall := &FunctionCallExpression{
		ClassName: "demo.OnlyIface", FunctionName: "compute", Descriptor: desc,
		FuncType: mt.FunctionType(), Kind: InvokeStatic, IsStatic: true,
	}
	if ifaceCall.calleeParamIsErasedTypeVar(0, ctx) {
		t.Fatal("static call must NOT inherit static method signatures from interfaces (JLS 8.4.8)")
	}
}

func TestLongtailR19CalleeParamReferencesMethodTypeVarSuppressesRawCast(t *testing.T) {
	const desc = "(Ldemo/Box;)V"
	meta := map[string]callbinding.Class{
		"java/lang/Object": {Name: "java/lang/Object", Public: true, ParentsComplete: true, MembersComplete: true},
		"demo/Box":         {Name: "demo/Box", Public: true, Parents: []string{"java/lang/Object"}, ParentsComplete: true, MembersComplete: true},
		"demo/SubBox":      {Name: "demo/SubBox", Public: true, Parents: []string{"demo/Box"}, ParentsComplete: true, MembersComplete: true},
		"demo/Other":       {Name: "demo/Other", Public: true, Parents: []string{"java/lang/Object"}, ParentsComplete: true, MembersComplete: true},
		"demo/Util": {
			Name: "demo/Util", Public: true, Parents: []string{"java/lang/Object"}, ParentsComplete: true, MembersComplete: true,
			Methods: []callbinding.Method{{Name: "accept", Desc: desc, Public: true, Static: true, Generic: true}},
		},
	}
	sigs := map[string]map[string]string{
		"demo/Util": {class_context.MethodDescKey("accept", desc): "<T:Ljava/lang/Object;>(Ldemo/Box<TT;>;)V"},
	}
	mt, _ := types.ParseMethodDescriptor(desc)
	call := &FunctionCallExpression{
		ClassName: "demo.Util", FunctionName: "accept", Descriptor: desc,
		FuncType: mt.FunctionType(), Kind: InvokeStatic, IsStatic: true,
	}
	mkCtx := func(retain bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			ClassName:            "demo.Caller",
			RetainUnprovedSource: retain,
			InvocationMetadata:   func(n string) (callbinding.Class, bool) { c, ok := meta[n]; return c, ok },
			SiblingClassSig:      func(n string) (string, map[string]string, bool) { m, ok := sigs[n]; return "", m, ok },
		}
	}
	expectBox := types.NewJavaClass("demo.Box").RawType().(*types.JavaClass)
	subBox := types.NewJavaClass("demo.SubBox").RawType().(*types.JavaClass)
	other := types.NewJavaClass("demo.Other").RawType().(*types.JavaClass)

	if !call.calleeParamReferencesMethodTypeVar(0, subBox, expectBox, mkCtx(true)) {
		t.Fatal("expected true for proven subtype passed to Box<T> method type-var param in RetainUnprovedSource")
	}
	if call.calleeParamReferencesMethodTypeVar(0, other, expectBox, mkCtx(true)) {
		t.Fatal("expected false for unrelated class not assignable to Box")
	}
	if call.calleeParamReferencesMethodTypeVar(0, subBox, expectBox, mkCtx(false)) {
		t.Fatal("expected false in strict Precision mode")
	}
}

func TestLongtailR19SuperCtorArgMatchesSuperTypeArg(t *testing.T) {
	const desc = "(Ldemo/Manager;)V"
	meta := map[string]callbinding.Class{
		"java/lang/Object": {Name: "java/lang/Object", Public: true, ParentsComplete: true, MembersComplete: true},
		"demo/Manager":     {Name: "demo/Manager", Public: true, Parents: []string{"java/lang/Object"}, ParentsComplete: true, MembersComplete: true},
		"demo/StdManager":  {Name: "demo/StdManager", Public: true, Parents: []string{"demo/Manager"}, ParentsComplete: true, MembersComplete: true},
		"demo/Forwarding": {
			Name: "demo/Forwarding", Public: true, Parents: []string{"java/lang/Object"}, ParentsComplete: true, MembersComplete: true,
			Methods: []callbinding.Method{{Name: "<init>", Desc: desc, Public: true}},
		},
	}
	mt, _ := types.ParseMethodDescriptor(desc)
	call := &FunctionCallExpression{
		ClassName: "demo.Forwarding", FunctionName: "<init>", Descriptor: desc,
		FuncType: mt.FunctionType(), Kind: InvokeSpecial, IsSpecialInvoke: true,
	}
	actual := types.NewJavaClass("demo.StdManager").RawType().(*types.JavaClass)
	expect := types.NewJavaClass("demo.Manager").RawType().(*types.JavaClass)

	ctxRetain := &class_context.ClassContext{
		ClassName:            "demo.SubForwarding",
		SupperClassName:      "demo.Forwarding",
		ClassSig:             "Ldemo/Forwarding<Ldemo/StdManager;>;",
		RetainUnprovedSource: true,
		InvocationMetadata:   func(n string) (callbinding.Class, bool) { c, ok := meta[n]; return c, ok },
	}
	if !call.superCtorArgMatchesSuperTypeArg(actual, expect, ctxRetain) {
		t.Fatal("expected super(StdManager) to match extends Forwarding<StdManager> when unambiguous")
	}

	ctxStrict := *ctxRetain
	ctxStrict.RetainUnprovedSource = false
	if call.superCtorArgMatchesSuperTypeArg(actual, expect, &ctxStrict) {
		t.Fatal("expected false in strict Precision mode")
	}

	// Competing constructor overload must preserve explicit cast.
	metaCompete := map[string]callbinding.Class{}
	for k, v := range meta {
		metaCompete[k] = v
	}
	fwd := metaCompete["demo/Forwarding"]
	fwd.Methods = append(fwd.Methods, callbinding.Method{Name: "<init>", Desc: "(Ldemo/StdManager;)V", Public: true})
	metaCompete["demo/Forwarding"] = fwd
	ctxCompete := *ctxRetain
	ctxCompete.InvocationMetadata = func(n string) (callbinding.Class, bool) { c, ok := metaCompete[n]; return c, ok }
	if call.superCtorArgMatchesSuperTypeArg(actual, expect, &ctxCompete) {
		t.Fatal("expected false when competing superclass constructor overload exists")
	}
}

func TestLongtailR19CrossPackagePackagePrivateFieldReceiverCast(t *testing.T) {
	meta := map[string]callbinding.Class{
		"java/lang/Object": {Name: "java/lang/Object", Public: true, ParentsComplete: true, MembersComplete: true},
		"pkg/a/Owner":      {Name: "pkg/a/Owner", Public: true, Parents: []string{"java/lang/Object"}, ParentsComplete: true, MembersComplete: true},
		"pkg/b/Sub":        {Name: "pkg/b/Sub", Public: true, Parents: []string{"pkg/a/Owner"}, ParentsComplete: true, MembersComplete: true},
		"pkg/a/SameSub":    {Name: "pkg/a/SameSub", Public: true, Parents: []string{"pkg/a/Owner"}, ParentsComplete: true, MembersComplete: true},
	}
	decls := map[string]fieldbinding.Class{
		"pkg/a/Owner": {
			Name: "pkg/a/Owner", Super: "java/lang/Object", Complete: true,
			Fields: []fieldbinding.Field{
				{Name: "pkgField", Descriptor: "I", Access: 0},
				{Name: "pubField", Descriptor: "I", Access: 1},
			},
		},
		"pkg/b/Sub":     {Name: "pkg/b/Sub", Super: "pkg/a/Owner", Complete: true},
		"pkg/a/SameSub": {Name: "pkg/a/SameSub", Super: "pkg/a/Owner", Complete: true},
	}

	mkRef := func(recvCls, fieldName string) *RefMember {
		recv := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass(recvCls))
		recv.Id.SetName("sub")
		rm := NewRefMember(recv, fieldName, types.NewJavaPrimer(types.JavaInteger))
		rm.MarkOriginalFieldWrite(&JavaClassMember{Name: "pkg/a/Owner", Member: fieldName, Description: "I"}, 10)
		return rm
	}
	mkCtx := func(retain bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			ClassName:            "pkg.a.Caller",
			RetainUnprovedSource: retain,
			InvocationMetadata:   func(n string) (callbinding.Class, bool) { c, ok := meta[n]; return c, ok },
			OriginalFieldDeclarations: func(n string) (fieldbinding.Class, bool) {
				c, ok := decls[n]
				return c, ok
			},
		}
	}

	// Cross-package subclass receiver accessing package-private field from Owner's package needs ((Owner)(sub)).pkgField.
	got := mkRef("pkg.b.Sub", "pkgField").String(mkCtx(true))
	if !strings.Contains(got, "((Owner)(sub)).pkgField") && !strings.Contains(got, "((pkg.a.Owner)(sub)).pkgField") {
		t.Fatalf("expected owner cast for cross-package package-private field, got %q", got)
	}
	// Public field does not need cast.
	if pub := mkRef("pkg.b.Sub", "pubField").String(mkCtx(true)); strings.Contains(pub, "Owner") {
		t.Fatalf("public field should not be cast to owner, got %q", pub)
	}
	// Same-package subclass inherits package-private field; no cast needed.
	if same := mkRef("pkg.a.SameSub", "pkgField").String(mkCtx(true)); strings.Contains(same, "Owner") {
		t.Fatalf("same-package subclass inherits package-private field, got %q", same)
	}
	// Strict Precision must remain untouched.
	if strict := mkRef("pkg.b.Sub", "pkgField").String(mkCtx(false)); strings.Contains(strict, "Owner") {
		t.Fatalf("strict Precision mode must not add unproved owner cast, got %q", strict)
	}
}

func TestLongtailR19CrossPackageNonPublicVirtualCallReceiverCast(t *testing.T) {
	const desc = "()V"
	meta := map[string]callbinding.Class{
		"java/lang/Object": {Name: "java/lang/Object", Public: true, ParentsComplete: true, MembersComplete: true},
		"pkg/a/Owner": {
			Name: "pkg/a/Owner", Public: true, Parents: []string{"java/lang/Object"}, ParentsComplete: true, MembersComplete: true,
			Methods: []callbinding.Method{
				{Name: "protMethod", Desc: desc, AccessFlags: 4, AccessFlagsKnown: true},
				{Name: "pkgMethod", Desc: desc, AccessFlags: 0, AccessFlagsKnown: true},
				{Name: "pubMethod", Desc: desc, Public: true, AccessFlags: 1, AccessFlagsKnown: true},
				{Name: "privMethod", Desc: desc, AccessFlags: 2, AccessFlagsKnown: true},
			},
		},
		"pkg/b/Sub":     {Name: "pkg/b/Sub", Public: true, Parents: []string{"pkg/a/Owner"}, ParentsComplete: true, MembersComplete: true},
		"pkg/a/SameSub": {Name: "pkg/a/SameSub", Public: true, Parents: []string{"pkg/a/Owner"}, ParentsComplete: true, MembersComplete: true},
	}
	mt, _ := types.ParseMethodDescriptor(desc)
	mkCall := func(recvCls, methodName string) *FunctionCallExpression {
		recv := NewJavaRef(utils.NewRootVariableId(), nil, types.NewJavaClass(recvCls))
		recv.Id.SetName("sub")
		return &FunctionCallExpression{
			Object: recv, ClassName: "pkg.a.Owner", FunctionName: methodName, Descriptor: desc,
			FuncType: mt.FunctionType(), Kind: InvokeVirtual,
		}
	}
	mkCtx := func(retain bool) *class_context.ClassContext {
		return &class_context.ClassContext{
			ClassName:            "pkg.a.Caller",
			RetainUnprovedSource: retain,
			InvocationMetadata:   func(n string) (callbinding.Class, bool) { c, ok := meta[n]; return c, ok },
		}
	}

	for _, name := range []string{"protMethod", "pkgMethod"} {
		if cast := mkCall("pkg.b.Sub", name).crossPackageNonPublicOwnerCast(mkCtx(true)); cast == "" {
			t.Fatalf("expected owner cast for cross-package %s", name)
		}
	}
	for _, name := range []string{"pubMethod", "privMethod"} {
		if cast := mkCall("pkg.b.Sub", name).crossPackageNonPublicOwnerCast(mkCtx(true)); cast != "" {
			t.Fatalf("did not expect owner cast for %s, got %q", name, cast)
		}
	}
	if cast := mkCall("pkg.a.SameSub", "protMethod").crossPackageNonPublicOwnerCast(mkCtx(true)); cast != "" {
		t.Fatalf("same-package receiver should not need cast, got %q", cast)
	}
	if cast := mkCall("pkg.b.Sub", "protMethod").crossPackageNonPublicOwnerCast(mkCtx(false)); cast != "" {
		t.Fatalf("strict Precision mode must not add cast, got %q", cast)
	}
}
